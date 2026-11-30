package agent

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/stretchr/testify/require"
)

// poolFake is one account's model: it answers with its name, or with the
// queued errors first.
type poolFake struct {
	name string

	mu     sync.Mutex
	errs   []error
	stream []fantasy.StreamPart
	calls  int
}

func (f *poolFake) next() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if len(f.errs) == 0 {
		return nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return err
}

func (f *poolFake) Generate(context.Context, fantasy.Call) (*fantasy.Response, error) {
	if err := f.next(); err != nil {
		return nil, err
	}
	return &fantasy.Response{Content: fantasy.ResponseContent{fantasy.TextContent{Text: f.name}}}, nil
}

func (f *poolFake) Stream(context.Context, fantasy.Call) (fantasy.StreamResponse, error) {
	if err := f.next(); err != nil {
		return nil, err
	}
	parts := f.stream
	if parts == nil {
		parts = []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, Delta: f.name}, {Type: fantasy.StreamPartTypeFinish}}
	}
	return func(yield func(fantasy.StreamPart) bool) {
		for _, p := range parts {
			if !yield(p) {
				return
			}
		}
	}, nil
}

func (f *poolFake) GenerateObject(context.Context, fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return nil, f.next()
}

func (f *poolFake) StreamObject(context.Context, fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return nil, f.next()
}
func (f *poolFake) Provider() string { return "fake" }
func (f *poolFake) Model() string    { return "m" }

func quotaErr() error {
	return &fantasy.ProviderError{StatusCode: http.StatusTooManyRequests, Message: `{"error":{"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded","details":[{"retryDelay":"3600s"}]}}`}
}

func newTestPool(t *testing.T, tracker *credentials.Accounts, fakes ...*poolFake) *accountPool {
	t.Helper()
	members := make([]*poolMember, len(fakes))
	for i, f := range fakes {
		members[i] = &poolMember{slot: f.name, model: f}
	}
	return newAccountPool(accountPoolDeps{
		providerID: "antigravity",
		modelID:    "m",
		tracker:    tracker,
		build: func(_ context.Context, cred config.Credential) (fantasy.LanguageModel, error) {
			for _, f := range fakes {
				if f.name == cred.Slot {
					return f, nil
				}
			}
			return nil, errors.New("unknown account")
		},
	}, members)
}

func responseText(t *testing.T, r *fantasy.Response) string {
	t.Helper()
	require.NotNil(t, r)
	return r.Content.Text()
}

func TestAccountPoolMovesToTheNextAccountWhenQuotaRunsOut(t *testing.T) {
	t.Parallel()
	tracker := credentials.NewAccounts()
	a := &poolFake{name: "a", errs: []error{quotaErr()}}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, tracker, a, b)

	resp, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err, "the caller never sees the exhausted account")
	require.Equal(t, "b", responseText(t, resp))

	cd, blocked := tracker.Blocked("antigravity", "a", "m")
	require.True(t, blocked)
	require.Equal(t, credentials.ReasonQuota, cd.Reason)
	require.WithinDuration(t, time.Now().Add(time.Hour), cd.Until, time.Minute, "the provider's retryDelay sets the cooldown")

	resp, err = pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "b", responseText(t, resp))
	require.Equal(t, 1, a.calls, "an exhausted account is not asked again while it cools down")

	// A new session (pool) starts on the account that works.
	again := newTestPool(t, tracker, &poolFake{name: "a"}, &poolFake{name: "b"})
	resp, err = again.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "b", responseText(t, resp))
}

func TestAccountPoolReturnsTheErrorWhenEveryAccountIsOut(t *testing.T) {
	t.Parallel()
	tracker := credentials.NewAccounts()
	a := &poolFake{name: "a", errs: []error{quotaErr(), quotaErr()}}
	b := &poolFake{name: "b", errs: []error{quotaErr(), quotaErr()}}
	pool := newTestPool(t, tracker, a, b)

	_, err := pool.Generate(t.Context(), fantasy.Call{})
	var pe *fantasy.ProviderError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, http.StatusTooManyRequests, pe.StatusCode, "the model fallback chain still sees a 429")

	// Every account cools down: one is still tried, in case its quota
	// reset early, but not all of them again.
	_, err = pool.Generate(t.Context(), fantasy.Call{})
	require.Error(t, err)
	require.Equal(t, 3, a.calls+b.calls)
}

func TestAccountPoolDoesNotSwitchOnOtherErrors(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a", errs: []error{&fantasy.ProviderError{StatusCode: http.StatusBadRequest, Message: "invalid tool schema"}}}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, credentials.NewAccounts(), a, b)
	_, err := pool.Generate(t.Context(), fantasy.Call{})
	require.Error(t, err, "a bad request fails the same way on every account")
	require.Zero(t, b.calls)

	a.errs = []error{&fantasy.ProviderError{StatusCode: http.StatusBadRequest, Message: "prompt is too long", ContextTooLargeErr: true}}
	_, err = pool.Generate(t.Context(), fantasy.Call{})
	require.Error(t, err)
	require.Zero(t, b.calls)
}

func TestAccountPoolSwitchesOnAnErrorAtTheStartOfAStream(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a", stream: []fantasy.StreamPart{
		{Type: fantasy.StreamPartTypeWarnings},
		{Type: fantasy.StreamPartTypeError, Error: &fantasy.ProviderError{Message: "You have exhausted your capacity on this model. Your quota will reset after 2h."}},
	}}
	b := &poolFake{name: "b"}
	tracker := credentials.NewAccounts()
	pool := newTestPool(t, tracker, a, b)

	stream, err := pool.Stream(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	var text string
	for part := range stream {
		require.NotEqual(t, fantasy.StreamPartTypeError, part.Type)
		text += part.Delta
	}
	require.Equal(t, "b", text)
	_, blocked := tracker.Blocked("antigravity", "a", "m")
	require.True(t, blocked)
}

func TestAccountPoolKeepsAStreamThatAlreadyStarted(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a", stream: []fantasy.StreamPart{
		{Type: fantasy.StreamPartTypeTextDelta, Delta: "partial"},
		{Type: fantasy.StreamPartTypeError, Error: &fantasy.ProviderError{Message: "quota exceeded"}},
	}}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, credentials.NewAccounts(), a, b)
	stream, err := pool.Stream(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	var types []fantasy.StreamPartType
	for part := range stream {
		types = append(types, part.Type)
	}
	require.Equal(t, []fantasy.StreamPartType{fantasy.StreamPartTypeTextDelta, fantasy.StreamPartTypeError}, types,
		"content already shown is not silently replaced; the retry loop handles it")
	require.Zero(t, b.calls)
}

func TestAccountPoolRefreshesASignedOutAccount(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a", errs: []error{&fantasy.ProviderError{StatusCode: http.StatusUnauthorized, Message: "expired"}}}
	b := &poolFake{name: "b"}
	tracker := credentials.NewAccounts()
	pool := newTestPool(t, tracker, a, b)
	refreshed := 0
	pool.deps.refresh = func(_ context.Context, slot string) (config.Credential, error) {
		refreshed++
		return config.Credential{Slot: slot}, nil
	}
	resp, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "a", responseText(t, resp), "a renewed token answers on the same account")
	require.Equal(t, 1, refreshed)
	require.Zero(t, b.calls)
}

func TestAccountPoolRenewsAnExpiredTokenBeforeTheCall(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a"}
	pool := newTestPool(t, credentials.NewAccounts(), a, &poolFake{name: "b"})
	pool.members[0].cred = config.Credential{Slot: "a", OAuthToken: &oauth.Token{ExpiresAt: time.Now().Add(-time.Hour).Unix()}}
	refreshed := 0
	pool.deps.refresh = func(_ context.Context, slot string) (config.Credential, error) {
		refreshed++
		return config.Credential{Slot: slot, OAuthToken: &oauth.Token{ExpiresAt: time.Now().Add(time.Hour).Unix(), ExpiresIn: 3600}}, nil
	}
	_, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	_, err = pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, 1, refreshed)
}

func TestAccountPoolSkipsAnAccountWithoutTheModelOnlyForThatModel(t *testing.T) {
	t.Parallel()
	tracker := credentials.NewAccounts()
	a := &poolFake{name: "a", errs: []error{&fantasy.ProviderError{StatusCode: http.StatusForbidden, Message: "This Google account's plan may not include gemini-4-carbon."}}}
	pool := newTestPool(t, tracker, a, &poolFake{name: "b"})
	resp, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "b", responseText(t, resp))
	cd, blocked := tracker.Blocked("antigravity", "a", "m")
	require.True(t, blocked)
	require.Equal(t, credentials.ReasonUnsupported, cd.Reason)
	_, blocked = tracker.Blocked("antigravity", "a", "other-model")
	require.False(t, blocked)
}

func TestClassifyAccountFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		want accountFailure
	}{
		{&fantasy.ProviderError{StatusCode: 429, Message: "Too many requests"}, failureRateLimit},
		{&fantasy.ProviderError{StatusCode: 429, Message: "You exceeded your current quota"}, failureQuota},
		{&fantasy.ProviderError{StatusCode: 402, Message: "payment required"}, failureQuota},
		{&fantasy.ProviderError{StatusCode: 403, Message: "monthly limit reached for premium requests"}, failureQuota},
		{&fantasy.ProviderError{StatusCode: 401}, failureAuth},
		{&fantasy.ProviderError{StatusCode: 400, Message: `{"error":{"code":"model_not_supported"}}`}, failureUnsupported},
		{&fantasy.ProviderError{StatusCode: 500, Message: "internal"}, failureOther},
		{&fantasy.ProviderError{StatusCode: 503, Message: "No capacity available"}, failureOther},
		{errors.New("dial tcp: timeout"), failureOther},
		{context.Canceled, failureOther},
	}
	for _, c := range cases {
		require.Equal(t, c.want, classifyAccountFailure(c.err), "%v", c.err)
	}
}

func TestReportedReset(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		err  *fantasy.ProviderError
		want time.Duration
	}{
		{&fantasy.ProviderError{ResponseHeaders: map[string]string{"retry-after": "30"}}, 30 * time.Second},
		{&fantasy.ProviderError{ResponseHeaders: map[string]string{"Retry-After-Ms": "1500"}}, 1500 * time.Millisecond},
		{&fantasy.ProviderError{Message: `"retryDelay": "42s"`}, 42 * time.Second},
		{&fantasy.ProviderError{Message: `"quotaResetDelay": "1h2m3s"`}, time.Hour + 2*time.Minute + 3*time.Second},
		{&fantasy.ProviderError{Message: `"quotaResetTimeStamp": "2026-11-29T15:00:00Z"`}, 3 * time.Hour},
		{&fantasy.ProviderError{Message: "Please try again in 20 minutes."}, 20 * time.Minute},
	}
	for _, c := range cases {
		got, ok := reportedReset(c.err, now)
		require.True(t, ok, c.err.Message)
		require.Equal(t, c.want, got, c.err.Message)
	}
	_, ok := reportedReset(&fantasy.ProviderError{Message: "nothing"}, now)
	require.False(t, ok)

	cd := accountCooldown(failureQuota, &fantasy.ProviderError{Message: `"retryDelay": "99999999s"`}, now)
	require.Equal(t, now.Add(maxCooldown), cd.Until, "a wrong reset time cannot park an account for longer than a week")
}
