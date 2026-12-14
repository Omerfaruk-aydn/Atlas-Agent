package mobile

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServeTunnel_HostValidationAndURLs(t *testing.T) {
	t.Parallel()

	gw, err := Start(t.Context(), Options{
		StateDir: t.TempDir(),
		Listen:   "127.0.0.1:0",
		Backend:  &fakeBackend{},
	})
	require.NoError(t, err)
	defer func() { _ = gw.Close() }()

	_, port, err := gw.serveTunnel(t.Context(), "demo-test.trycloudflare.com")
	require.NoError(t, err)
	require.True(t, gw.UsesTunnel())
	require.Equal(t, "https://demo-test.trycloudflare.com", gw.TunnelURL())
	require.Equal(t, []string{"https://demo-test.trycloudflare.com"}, gw.URLs())

	pairURL, _ := gw.PairingURL()
	require.Contains(t, pairURL, "https://demo-test.trycloudflare.com/#pair=")

	// Mismatched Host header must be rejected with 421 Misdirected Request.
	reqBad, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	require.NoError(t, err)
	reqBad.Host = "evil.example.com"
	respBad, err := http.DefaultClient.Do(reqBad)
	require.NoError(t, err)
	_ = respBad.Body.Close()
	require.Equal(t, http.StatusMisdirectedRequest, respBad.StatusCode)

	// Matching Host header serves the PWA shell.
	reqOK, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	require.NoError(t, err)
	reqOK.Host = "demo-test.trycloudflare.com"
	respOK, err := http.DefaultClient.Do(reqOK)
	require.NoError(t, err)
	_ = respOK.Body.Close()
	require.Equal(t, http.StatusOK, respOK.StatusCode)
}
