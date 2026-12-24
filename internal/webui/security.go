package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
)

const maxSecurityGatewayBody = 256 << 10

// relaySecurity forwards one security API request to the Atlas server,
// preserving query parameters and, for mutations, the JSON body. The server
// owns all validation, scope and permission decisions; the gateway only
// authenticates the browser session and relays the response.
func (g *Gateway) relaySecurity(method, suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		query := url.Values{}
		for key, values := range r.URL.Query() {
			for _, value := range values {
				query.Add(key, value)
			}
		}
		var body io.Reader
		if method != http.MethodGet {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSecurityGatewayBody))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid security request")
				return
			}
			if len(data) > 0 {
				body = bytes.NewReader(data)
			}
		}
		g.relay(w, r, method, upstreamPath(r, h, suffix), query, body)
	}
}
