package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"time"
)

const maxDebugGatewayBody = 2 << 20

// debugRelayTimeout allows synchronous diagnostic runs (commands, bisect)
// to finish while still bounding stuck upstream requests.
const debugRelayTimeout = 4 * time.Minute

// relayDebug forwards one debug API request to the Atlas server, preserving
// query parameters and JSON bodies. The server owns validation, redaction,
// bounds and persistence; the gateway only authenticates the browser session.
func (g *Gateway) relayDebug(method, suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		query := url.Values{}
		for key, values := range r.URL.Query() {
			for _, value := range values {
				query.Add(key, value)
			}
		}
		var body io.Reader
		if method != http.MethodGet {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDebugGatewayBody))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid debug request")
				return
			}
			if len(data) > 0 {
				body = bytes.NewReader(data)
			}
		}
		g.relayWithTimeout(w, r, method, upstreamPath(r, h, suffix), query, body, debugRelayTimeout)
	}
}
