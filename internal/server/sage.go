package server

import (
	"encoding/json"
	"net/http"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// handleGetWorkspaceSage returns Sage settings, effective session status and
// the persona catalog for the workspace.
func (c *controllerV1) handleGetWorkspaceSage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	overview, err := c.backend.GetSageOverview(id, r.URL.Query().Get("session_id"))
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, overview)
}

// handlePostWorkspaceSagePersona creates or updates a custom Sage persona.
func (c *controllerV1) handlePostWorkspaceSagePersona(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req proto.SagePersonaInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		c.server.logError(r, "Failed to decode Sage persona request", "error", err)
		jsonError(w, http.StatusBadRequest, "failed to decode request")
		return
	}
	view, err := c.backend.SaveSagePersona(id, req)
	if err != nil {
		c.handleError(w, r, err)
		return
	}
	jsonEncode(w, view)
}

// handleDeleteWorkspaceSagePersona removes a custom Sage persona file.
func (c *controllerV1) handleDeleteWorkspaceSagePersona(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := r.PathValue("name")
	if err := c.backend.DeleteSagePersona(id, name, r.URL.Query().Get("scope")); err != nil {
		c.handleError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
