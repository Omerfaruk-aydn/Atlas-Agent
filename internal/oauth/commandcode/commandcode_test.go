package commandcode

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func callbackURL(t *testing.T, session *Session) string {
	t.Helper()
	u, err := url.Parse(session.AuthURL())
	require.NoError(t, err)
	cb := u.Query().Get("callback")
	require.NotEmpty(t, cb)
	return cb
}

func TestBrowserFlowDeliversCredentials(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)

	authURL, err := url.Parse(session.AuthURL())
	require.NoError(t, err)
	q := authURL.Query()
	state := q.Get("state")
	callback := q.Get("callback")
	require.NotEmpty(t, state)
	require.Equal(t, "redirect", q.Get("mode"))

	resp, err := http.Get(callback + "?apiKey=KEY123&userId=u1&userName=Alice&keyName=edge&state=" + url.QueryEscape(state))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	creds, err := session.Wait(context.Background())
	require.NoError(t, err)
	require.Equal(t, "KEY123", creds.APIKey)
	require.Equal(t, "u1", creds.UserID)
	require.Equal(t, "Alice", creds.UserName)
	require.Equal(t, "edge", creds.KeyName)
}

// TestStateMismatchStillAccepted covers the studio echoing a different state:
// the key is the secret and must not be discarded on a state mismatch.
func TestStateMismatchStillAccepted(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)

	resp, err := http.Get(callbackURL(t, session) + "?apiKey=K2&state=not-our-state")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	creds, err := session.Wait(context.Background())
	require.NoError(t, err)
	require.Equal(t, "K2", creds.APIKey)
}

func TestPostJSONCallbackDelivers(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)

	body := `{"apiKey":"POSTKEY","userId":"u9","userName":"Bob","keyName":"k","state":"s"}`
	resp, err := http.Post(callbackURL(t, session), "application/json", strings.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	creds, err := session.Wait(context.Background())
	require.NoError(t, err)
	require.Equal(t, "POSTKEY", creds.APIKey)
	require.Equal(t, "Bob", creds.UserName)
}

// TestPostFormCallbackDelivers covers the browser's top-level form POST, which
// is what the studio actually sends.
func TestPostFormCallbackDelivers(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)

	form := url.Values{}
	form.Set("apiKey", "FORMKEY")
	form.Set("userId", "u5")
	form.Set("userName", "Cara")
	form.Set("keyName", "k")
	form.Set("state", "whatever")

	resp, err := http.PostForm(callbackURL(t, session), form)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	creds, err := session.Wait(context.Background())
	require.NoError(t, err)
	require.Equal(t, "FORMKEY", creds.APIKey)
	require.Equal(t, "Cara", creds.UserName)
}

func TestOptionsPreflight(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)
	defer session.Close()

	req, err := http.NewRequest(http.MethodOptions, callbackURL(t, session), nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "https://commandcode.ai")
	req.Header.Set("Access-Control-Request-Private-Network", "true")

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.Equal(t, "https://commandcode.ai", resp.Header.Get("Access-Control-Allow-Origin"))
	require.Equal(t, "true", resp.Header.Get("Access-Control-Allow-Private-Network"))
}

func TestMissingKeyRejected(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)
	defer session.Close()

	resp, err := http.Get(callbackURL(t, session))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
