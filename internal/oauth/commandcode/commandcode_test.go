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

func doReq(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	return resp
}

func getURL(t *testing.T, raw string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
	require.NoError(t, err)
	return doReq(t, req)
}

func postURL(t *testing.T, raw, contentType string, body *strings.Reader) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, raw, body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	return doReq(t, req)
}

func postFormURL(t *testing.T, raw string, form url.Values) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, raw, strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doReq(t, req)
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

	resp := getURL(t, callback+"?apiKey=KEY123&userId=u1&userName=Alice&keyName=edge&state="+url.QueryEscape(state))
	defer resp.Body.Close()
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

	resp := getURL(t, callbackURL(t, session)+"?apiKey=K2&state=not-our-state")
	defer resp.Body.Close()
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
	resp := postURL(t, callbackURL(t, session), "application/json", strings.NewReader(body))
	defer resp.Body.Close()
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

	resp := postFormURL(t, callbackURL(t, session), form)
	defer resp.Body.Close()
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

	req, err := http.NewRequestWithContext(t.Context(), http.MethodOptions, callbackURL(t, session), nil)
	require.NoError(t, err)
	req.Header.Set("Origin", "https://commandcode.ai")
	req.Header.Set("Access-Control-Request-Private-Network", "true")

	resp := doReq(t, req)
	defer resp.Body.Close()
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.Equal(t, "https://commandcode.ai", resp.Header.Get("Access-Control-Allow-Origin"))
	require.Equal(t, "true", resp.Header.Get("Access-Control-Allow-Private-Network"))
}

func TestMissingKeyRejected(t *testing.T) {
	t.Parallel()

	session, err := Start(context.Background())
	require.NoError(t, err)
	defer session.Close()

	resp := getURL(t, callbackURL(t, session))
	defer resp.Body.Close()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
