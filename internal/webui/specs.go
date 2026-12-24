package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"time"
)

const specGatewayBody = 640 << 10

// registerSpecs relays the living specification API to the shared server.
func (g *Gateway) registerSpecs(api *http.ServeMux) {
	api.HandleFunc("GET /api/workspaces/{id}/specs", g.withHub(g.relaySpecs(http.MethodGet, "/specs")))
	api.HandleFunc("POST /api/workspaces/{id}/specs", g.withHub(g.relaySpecs(http.MethodPost, "/specs")))
	api.HandleFunc("GET /api/workspaces/{id}/specs/{sid}", g.withHub(g.relaySpecs(http.MethodGet, "/specs/{sid}")))
	api.HandleFunc("PUT /api/workspaces/{id}/specs/{sid}", g.withHub(g.relaySpecs(http.MethodPut, "/specs/{sid}")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/review", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/review")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/approve", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/approve")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/implement", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/implement")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/verify", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/verify")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/revise", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/revise")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/supersede", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/supersede")))
	api.HandleFunc("POST /api/workspaces/{id}/specs/{sid}/deprecate", g.withHub(g.relaySpecs(http.MethodPost, "/specs/{sid}/deprecate")))
	api.HandleFunc("GET /api/workspaces/{id}/specs/{sid}/drift", g.withHub(g.relaySpecs(http.MethodGet, "/specs/{sid}/drift")))
	api.HandleFunc("GET /api/workspaces/{id}/specs/{sid}/trace", g.withHub(g.relaySpecs(http.MethodGet, "/specs/{sid}/trace")))
	api.HandleFunc("GET /api/workspaces/{id}/specs/{sid}/history", g.withHub(g.relaySpecs(http.MethodGet, "/specs/{sid}/history")))
	api.HandleFunc("GET /api/workspaces/{id}/specs/{sid}/seed-plan", g.withHub(g.relaySpecs(http.MethodGet, "/specs/{sid}/seed-plan")))
}

func (g *Gateway) relaySpecs(method, suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		query := url.Values{}
		for key, values := range r.URL.Query() {
			for _, value := range values {
				query.Add(key, value)
			}
		}
		var body io.Reader
		if method != http.MethodGet {
			data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, specGatewayBody))
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid specification request")
				return
			}
			if len(data) > 0 {
				body = bytes.NewReader(data)
			}
		}
		g.relayWithTimeout(w, r, method, upstreamPath(r, h, suffix), query, body, 60*time.Second)
	}
}
