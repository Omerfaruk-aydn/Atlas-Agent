package webui

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
)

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
