package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
)

type computerUseState struct {
	Enabled bool `json:"enabled"`
	Runtime bool `json:"runtime"`
}

func (g *Gateway) handleGetComputerUse(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var state computerUseState
	if err := g.getJSON(ctx, upstreamPath(r, h, "/computer-use"), nil, &state); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (g *Gateway) handlePostComputerUse(w http.ResponseWriter, r *http.Request, h *hub) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid computer-use request")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid computer-use request")
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	g.changeComputerUse(w, r, h, req)
}

func (g *Gateway) handleDeleteComputerUse(w http.ResponseWriter, r *http.Request, h *hub) {
	g.changeComputerUse(w, r, h, nil)
}

func (g *Gateway) changeComputerUse(w http.ResponseWriter, r *http.Request, h *hub, body any) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var state computerUseState
	if err := g.sendJSON(ctx, r.Method, upstreamPath(r, h, "/computer-use"), nil, body, &state); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}
