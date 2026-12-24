package server

import (
	"errors"
	"net/http"
	"os"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
)

// handleGetWorkspaceSessionContext returns the raw system messages and tool
// definitions captured for the session's last model request.
//
//	@Summary		Get raw context payload
//	@Tags			sessions
//	@Produce		json
//	@Param			id	path		string	true	"Workspace ID"
//	@Param			sid	path		string	true	"Session ID"
//	@Success		200	{object}	engineering.ContextPayload
//	@Failure		404	{object}	proto.Error
//	@Failure		500	{object}	proto.Error
//	@Router			/workspaces/{id}/sessions/{sid}/context [get]
func (c *controllerV1) handleGetWorkspaceSessionContext(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	payload, err := c.backend.ContextPayload(r.Context(), r.PathValue("id"), sid)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			jsonEncode(w, engineering.ContextPayload{
				SessionID: sid,
				System:    []engineering.ContextPayloadSystem{},
				Tools:     []engineering.ContextPayloadTool{},
			})
			return
		}
		c.handleError(w, r, err)
		return
	}
	if payload.System == nil {
		payload.System = []engineering.ContextPayloadSystem{}
	}
	if payload.Tools == nil {
		payload.Tools = []engineering.ContextPayloadTool{}
	}
	jsonEncode(w, payload)
}
