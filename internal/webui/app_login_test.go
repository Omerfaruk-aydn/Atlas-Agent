package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/accountlogin"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

func TestAccountLoginStoresTheToken(t *testing.T) {
	h := newHarness(t)
	h.gw.logins.supported = func(string) bool { return true }
	finish := make(chan struct{})
	h.gw.logins.start = func(context.Context, string) (*accountlogin.Session, error) {
		return accountlogin.NewSession("https://example.test/device", "ABCD-1234", func(ctx context.Context, progress func(string)) (*oauth.Token, error) {
			progress("waiting for the browser")
			select {
			case <-finish:
				return &oauth.Token{AccessToken: "access", RefreshToken: "refresh"}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}), nil
	}
	b := h.signIn()
	ws := b.open(h.project)
	path := "/api/workspaces/" + ws.ID + "/providers/fake/login"

	var view loginView
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, path, map[string]any{}, &view))
	require.Equal(t, loginWaiting, view.State)
	require.Equal(t, "https://example.test/device", view.URL)
	require.Equal(t, "ABCD-1234", view.UserCode)

	close(finish)
	require.Eventually(t, func() bool {
		var now loginView
		b.json(http.MethodGet, path, nil, &now)
		return now.State != loginWaiting
	}, 10*time.Second, 20*time.Millisecond)

	var done loginView
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, path, nil, &done))
	require.Equal(t, loginDone, done.State, done.Error)
	require.Empty(t, done.URL)
}

func TestAccountLoginReportsAFailedWait(t *testing.T) {
	h := newHarness(t)
	h.gw.logins.start = func(context.Context, string) (*accountlogin.Session, error) {
		return accountlogin.NewSession("https://example.test", "", func(context.Context, func(string)) (*oauth.Token, error) {
			return nil, errors.New("access denied")
		}), nil
	}
	b := h.signIn()
	ws := b.open(h.project)
	path := "/api/workspaces/" + ws.ID + "/providers/chatgpt/login"

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, path, map[string]any{}, nil))
	require.Eventually(t, func() bool {
		var now loginView
		b.json(http.MethodGet, path, nil, &now)
		return now.State == loginFailed && now.Error == "access denied"
	}, 10*time.Second, 20*time.Millisecond)
}

func TestAccountLoginCancelStopsTheFlow(t *testing.T) {
	h := newHarness(t)
	stopped := make(chan struct{})
	h.gw.logins.start = func(context.Context, string) (*accountlogin.Session, error) {
		return accountlogin.NewSession("https://example.test", "", func(ctx context.Context, _ func(string)) (*oauth.Token, error) {
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		}), nil
	}
	b := h.signIn()
	ws := b.open(h.project)
	path := "/api/workspaces/" + ws.ID + "/providers/claude/login"

	require.Equal(t, http.StatusOK, b.json(http.MethodPost, path, map[string]any{}, nil))
	require.Equal(t, http.StatusNoContent, b.json(http.MethodDelete, path, nil, nil))
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the sign-in kept running after it was cancelled")
	}
	require.Equal(t, http.StatusNotFound, b.json(http.MethodGet, path, nil, nil))
}

func TestAccountLoginRefusesAKeyProvider(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)
	require.Equal(t, http.StatusBadRequest, b.json(http.MethodPost, "/api/workspaces/"+ws.ID+"/providers/groq/login", map[string]any{}, nil))
}

// TestAccountLoginAddKeepsTheSignedInAccount drives the desktop app's
// "Add account" flow end to end through the real server: the second
// sign-in becomes a further account instead of replacing the first, even
// when both tokens carry the same project id and no email.
func TestAccountLoginAddKeepsTheSignedInAccount(t *testing.T) {
	h := newHarness(t)
	h.gw.logins.supported = func(string) bool { return true }
	tokens := make(chan *oauth.Token, 2)
	h.gw.logins.start = func(context.Context, string) (*accountlogin.Session, error) {
		return accountlogin.NewSession("https://example.test", "", func(context.Context, func(string)) (*oauth.Token, error) {
			return <-tokens, nil
		}), nil
	}
	b := h.signIn()
	ws := b.open(h.project)
	path := "/api/workspaces/" + ws.ID + "/providers/fake/login"
	signIn := func(p string, tok *oauth.Token) {
		tokens <- tok
		require.Equal(t, http.StatusOK, b.json(http.MethodPost, p, map[string]any{}, nil))
		require.Eventually(t, func() bool {
			var now loginView
			b.json(http.MethodGet, path, nil, &now)
			return now.State == loginDone
		}, 10*time.Second, 20*time.Millisecond)
	}
	far := time.Now().Add(time.Hour).Unix()
	signIn(path, &oauth.Token{AccessToken: "pro-access", RefreshToken: "pro-refresh", AccountID: "aicode-consumers", PlanType: "g1-pro-tier", ExpiresAt: far, ExpiresIn: 3600})
	signIn(path+"?add=1", &oauth.Token{AccessToken: "free-access", RefreshToken: "free-refresh", AccountID: "aicode-consumers", PlanType: "free-tier", ExpiresAt: far, ExpiresIn: 3600})

	data, err := os.ReadFile(config.GlobalConfigData())
	require.NoError(t, err)
	var saved struct {
		Providers map[string]struct {
			OAuth    *oauth.Token `json:"oauth"`
			Accounts map[string]struct {
				OAuth *oauth.Token `json:"oauth"`
			} `json:"accounts"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(data, &saved))
	ag := saved.Providers["fake"]
	require.NotNil(t, ag.OAuth)
	require.Equal(t, "pro-access", ag.OAuth.AccessToken, "the first account is kept")
	require.Contains(t, ag.Accounts, "account-2")
	require.Equal(t, "free-access", ag.Accounts["account-2"].OAuth.AccessToken)

	// The second account can be made the main one; the two trade places.
	providers := "/api/workspaces/" + ws.ID + "/providers"
	require.Equal(t, http.StatusOK, b.json(http.MethodPost, providers+"/fake/accounts/account-2", map[string]any{"action": "primary"}, nil))
	data, err = os.ReadFile(config.GlobalConfigData())
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &saved))
	ag = saved.Providers["fake"]
	require.Equal(t, "free-access", ag.OAuth.AccessToken, "the free account is now the main one")
	require.Equal(t, "pro-access", ag.Accounts["account-2"].OAuth.AccessToken)

	require.Equal(t, http.StatusBadRequest, b.json(http.MethodPost, providers+"/fake/accounts/account-2", map[string]any{"action": "explode"}, nil))
	require.NotEqual(t, http.StatusOK, b.json(http.MethodPost, providers+"/fake/accounts/account-9", map[string]any{"action": "primary"}, nil))
}

func TestProviderAccountsListsPlansAndTheMainAccount(t *testing.T) {
	t.Parallel()
	pc := config.ProviderConfig{
		APIKey:     "pro",
		OAuthToken: &oauth.Token{AccessToken: "pro", Email: "pro@example.test", PlanType: "g1-pro-tier"},
		Accounts: map[string]config.ProviderAccount{
			"account-2": {APIKey: "free", OAuthToken: &oauth.Token{AccessToken: "free", Email: "free@example.test", PlanType: "free-tier"}},
			"account-3": {Disable: true, OAuthToken: &oauth.Token{AccessToken: "off", Email: "off@example.test", PlanType: "g1-ultra-tier"}},
		},
	}
	require.Equal(t, []providerAccount{
		{Slot: config.PrimaryAccountSlot, Label: "pro@example.test", Plan: "Pro", Kind: "sign-in", Primary: true},
		{Slot: "account-2", Label: "free@example.test", Plan: "Free", Kind: "sign-in"},
		{Slot: "account-3", Label: "off@example.test", Plan: "Ultra", Kind: "sign-in", Disabled: true},
	}, providerAccounts(pc))
}
