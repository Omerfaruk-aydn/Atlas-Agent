package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

func imageAccountsProvider() config.ProviderConfig {
	far := time.Now().Add(time.Hour).Unix()
	return config.ProviderConfig{
		ID: "chatgpt", Name: "ChatGPT",
		OAuthToken: &oauth.Token{AccessToken: "first", RefreshToken: "r1", Email: "first@example.test", PlanType: "plus", ExpiresAt: far},
		Accounts: map[string]config.ProviderAccount{
			"account-2": {OAuthToken: &oauth.Token{AccessToken: "second", RefreshToken: "r2", Email: "second@example.test", PlanType: "pro", ExpiresAt: far}},
		},
	}
}

// TestImageAccountsTakeOverWhenQuotaRunsOut: the first account's image
// quota is used up, the second makes the picture in the same call, and the
// next call does not ask the first account again.
func TestImageAccountsTakeOverWhenQuotaRunsOut(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Providers.Set("chatgpt", imageAccountsProvider())
	tracker := credentials.NewAccounts()
	var asked []string
	draw := func(_ context.Context, cfg config.ProviderConfig, _, _ string) ([]byte, string, error) {
		asked = append(asked, cfg.OAuthToken.AccessToken)
		if cfg.OAuthToken.AccessToken == "first" {
			return nil, "", &fantasy.ProviderError{StatusCode: http.StatusTooManyRequests, Message: `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","resets_in_seconds":3600}}`}
		}
		return []byte("png"), "image/png", nil
	}

	res, err := coord.imageFromAccounts(t.Context(), tracker, "chatgpt", draw, "a fox", "1:1")
	require.NoError(t, err)
	require.Equal(t, []byte("png"), res.Data)
	require.Equal(t, "ChatGPT", res.Provider)
	require.Equal(t, "second@example.test (Pro)", res.Account)
	require.Equal(t, []string{"first", "second"}, asked)

	cd, blocked := tracker.Blocked("chatgpt", config.PrimaryAccountSlot, imageQuotaModel)
	require.True(t, blocked)
	require.Equal(t, credentials.ReasonQuota, cd.Reason)
	_, chatBlocked := tracker.Blocked("chatgpt", config.PrimaryAccountSlot, "gpt-6.1-sol")
	require.False(t, chatBlocked, "the image quota does not stop chat on that account")

	asked = nil
	_, err = coord.imageFromAccounts(t.Context(), tracker, "chatgpt", draw, "a fox", "1:1")
	require.NoError(t, err)
	require.Equal(t, []string{"second"}, asked, "the exhausted account waits")
}

func TestImageAccountsReportWhenNoneIsLeft(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Providers.Set("chatgpt", imageAccountsProvider())
	tracker := credentials.NewAccounts()
	draw := func(context.Context, config.ProviderConfig, string, string) ([]byte, string, error) {
		return nil, "", &fantasy.ProviderError{StatusCode: http.StatusTooManyRequests, Message: "You exceeded your current quota"}
	}
	_, err := coord.imageFromAccounts(t.Context(), tracker, "chatgpt", draw, "a fox", "1:1")
	require.ErrorContains(t, err, "no account can make images now")
	require.ErrorContains(t, err, "first@example.test (Plus)")
	require.ErrorContains(t, err, "second@example.test (Pro)")
}

func TestImageAccountsDoNotRotateOnARefusedPrompt(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Providers.Set("chatgpt", imageAccountsProvider())
	tracker := credentials.NewAccounts()
	calls := 0
	draw := func(context.Context, config.ProviderConfig, string, string) ([]byte, string, error) {
		calls++
		return nil, "", &fantasy.ProviderError{StatusCode: http.StatusBadRequest, Message: "Your request was rejected by the safety system"}
	}
	_, err := coord.imageFromAccounts(t.Context(), tracker, "chatgpt", draw, "x", "1:1")
	require.ErrorContains(t, err, "safety system")
	require.Equal(t, 1, calls, "every account would refuse it the same way")
	_, blocked := tracker.Blocked("chatgpt", config.PrimaryAccountSlot, imageQuotaModel)
	require.False(t, blocked)
}

func TestImageProvidersOrder(t *testing.T) {
	t.Setenv("ATLAS_IMAGE_PROVIDER", "")
	require.Equal(t, []string{"chatgpt", "antigravity", "grok-web"}, imageProviders(""))
	require.Equal(t, []string{"grok-web"}, imageProviders("grok"))
	require.Equal(t, []string{"antigravity"}, imageProviders("antigravity"))
	t.Setenv("ATLAS_IMAGE_PROVIDER", "antigravity")
	require.Equal(t, []string{"antigravity"}, imageProviders("auto"))
	require.Equal(t, []string{"chatgpt"}, imageProviders("chatgpt"), "the call's own choice wins")
}

func TestImageHTTPErrorIsClassified(t *testing.T) {
	t.Parallel()
	resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"120"}}, Body: http.NoBody}
	err := imageHTTPError(resp)
	require.Equal(t, failureRateLimit, classifyAccountFailure(err))
	d, ok := reportedReset(err, time.Now())
	require.True(t, ok)
	require.Equal(t, 2*time.Minute, d)
}

// TestGrokImageFallsBackToAModelTheAccountHas drives grokImage against a
// local xAI-shaped server: the first model is not on this account, the
// next one answers, and a reference picture makes the call an edit.
func TestGrokImageFallsBackToAModelTheAccountHas(t *testing.T) {
	t.Parallel()
	png := []byte("\x89PNG\r\n\x1a\nrest")
	var seen []map[string]any
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body)
		paths = append(paths, r.URL.Path)
		require.Equal(t, "Bearer grok-token", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if body["model"] == grokImageModels[0] {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"The model grok-imagine-image-quality does not exist or your team does not have access to it."}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(png) + `"}]}`))
	}))
	defer server.Close()
	cfg := config.ProviderConfig{ID: "grok-web", BaseURL: server.URL + "/v1", OAuthToken: &oauth.Token{AccessToken: "grok-token"}}

	data, mime, err := grokImage(t.Context(), cfg, "a fox", "16:9")
	require.NoError(t, err)
	require.Equal(t, png, data)
	require.Equal(t, "image/png", mime)
	require.Equal(t, []string{"/v1/images/generations", "/v1/images/generations"}, paths)
	require.Equal(t, grokImageModels[1], seen[1]["model"])
	require.Equal(t, "16:9", seen[1]["aspect_ratio"])
	require.Equal(t, "b64_json", seen[1]["response_format"])
	require.Equal(t, "1k", seen[1]["resolution"])

	ctx := tools.WithImageRequest(t.Context(), tools.ImageRequest{Quality: "high", References: []tools.ImageRef{{Data: png, Mime: "image/png"}}})
	paths, seen = nil, nil
	_, _, err = grokImage(ctx, cfg, "make it night", "1:1")
	require.NoError(t, err)
	require.Equal(t, "/v1/images/edits", paths[len(paths)-1])
	last := seen[len(seen)-1]
	require.Equal(t, "2k", last["resolution"])
	image, _ := last["image"].(map[string]any)
	require.Equal(t, "image_url", image["type"])
	require.True(t, strings.HasPrefix(image["url"].(string), "data:image/png;base64,"))
}

func TestGrokImageQuotaIsAnAccountFailure(t *testing.T) {
	t.Parallel()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"You have reached your monthly limit for image generation."}`))
	}))
	defer server.Close()
	cfg := config.ProviderConfig{ID: "grok-web", BaseURL: server.URL + "/v1", OAuthToken: &oauth.Token{AccessToken: "t"}}
	_, _, err := grokImage(t.Context(), cfg, "a fox", "1:1")
	require.Error(t, err)
	require.Equal(t, failureQuota, classifyAccountFailure(err))
	require.Equal(t, 1, calls, "a used-up quota does not try the other models")
}
