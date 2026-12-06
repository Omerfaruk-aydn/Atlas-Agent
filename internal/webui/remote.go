package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
)

func (g *Gateway) registerRemote(api *http.ServeMux) {
	api.HandleFunc("GET /api/workspaces/{id}/remote", g.withHub(g.relayGet("/remote")))
	api.HandleFunc("POST /api/workspaces/{id}/remote/start", g.withHub(g.relayRemoteBody(http.MethodPost, "/remote/start")))
	api.HandleFunc("POST /api/workspaces/{id}/remote/stop", g.withHub(g.relayPost("/remote/stop")))
	api.HandleFunc("POST /api/workspaces/{id}/remote/pair", g.withHub(g.relayPost("/remote/pair")))
	api.HandleFunc("POST /api/workspaces/{id}/remote/pending/{pid}", g.withHub(g.relayRemoteBody(http.MethodPost, "/remote/pending/{pid}")))
	api.HandleFunc("POST /api/workspaces/{id}/remote/devices/{did}/previews", g.withHub(g.relayRemoteBody(http.MethodPost, "/remote/devices/{did}/previews")))
	api.HandleFunc("DELETE /api/workspaces/{id}/remote/devices/{did}", g.withHub(g.relayRemote(http.MethodDelete, "/remote/devices/{did}")))
	api.HandleFunc("DELETE /api/workspaces/{id}/remote/devices", g.withHub(g.relayDelete("/remote/devices")))
}

func remoteUpstreamPath(r *http.Request, h *hub, suffix string) string {
	out := "/workspaces/" + url.PathEscape(h.workspaceID()) + suffix
	for _, name := range []string{"pid", "did"} {
		if val := r.PathValue(name); val != "" {
			out = replacePathParam(out, name, url.PathEscape(val))
		}
	}
	return out
}

func replacePathParam(path, name, value string) string {
	placeholder := "{" + name + "}"
	for i := 0; i+len(placeholder) <= len(path); i++ {
		if path[i:i+len(placeholder)] == placeholder {
			return path[:i] + value + path[i+len(placeholder):]
		}
	}
	return path
}

func (g *Gateway) relayRemote(method, suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		g.relay(w, r, method, remoteUpstreamPath(r, h, suffix), nil, nil)
	}
}

func (g *Gateway) relayRemoteBody(method, suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		var body io.Reader
		if len(data) > 0 {
			body = bytes.NewReader(data)
		}
		g.relay(w, r, method, remoteUpstreamPath(r, h, suffix), nil, body)
	}
}
