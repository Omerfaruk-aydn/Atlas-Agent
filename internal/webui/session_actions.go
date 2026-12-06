package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// registerSessionActions adds the routes behind the composer's "/rewind",
// "/files" and "/agents" commands. They relay to the Atlas server, which
// does the work; the gateway only adds the workspace and session IDs.
func (g *Gateway) registerSessionActions(api *http.ServeMux) {
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/rewind/preview", g.withHub(g.handleRewind("/rewind/preview")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/rewind/before", g.withHub(g.handleRewind("/rewind/before")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/rewind", g.withHub(g.handleRewind("/rewind")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/side-chat", g.withHub(g.handleSideChat))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/branch", g.withHub(g.handleBranchChat))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/user-messages", g.withHub(g.relayGet("/sessions/{sid}/messages/user")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/files", g.withHub(g.relayGet("/sessions/{sid}/filetracker/files")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/subagents", g.withHub(g.relayGet("/sessions/{sid}/subagents")))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/goal", g.withHub(g.relayGet("/agent/sessions/{sid}/goal")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/goal", g.withHub(g.handleSetGoal))
	api.HandleFunc("GET /api/workspaces/{id}/sessions/{sid}/swarm", g.withHub(g.relayGet("/agent/sessions/{sid}/swarm")))
	api.HandleFunc("POST /api/workspaces/{id}/sessions/{sid}/swarm", g.withHub(g.handleSetSwarm))
}

// maxGoalLen bounds a goal. It is text the user typed, kept in the session.
const maxGoalLen = 4000

// handleSetGoal starts the session's autonomous run towards a goal, or ends
// it when the goal is empty.
func (g *Gateway) handleSetGoal(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.AgentGoalRequest
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if len(req.Goal) > maxGoalLen {
		writeError(w, http.StatusBadRequest, "the goal is too long")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/agent/sessions/" + url.PathEscape(r.PathValue("sid")) + "/goal"
	if err := g.sendJSON(ctx, http.MethodPost, path, nil, req, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// handleSetSwarm starts a swarm on the session with the given task, or stops
// it when the task is empty.
func (g *Gateway) handleSetSwarm(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.AgentSwarmRequest
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	if len(req.Task) > maxGoalLen {
		writeError(w, http.StatusBadRequest, "the swarm task is too long")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/agent/sessions/" + url.PathEscape(r.PathValue("sid")) + "/swarm"
	if err := g.sendJSON(ctx, http.MethodPost, path, nil, req, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// handleRewind forks a session at or just before a user message, or, for the
// preview, reports how many files that would write and delete.
func (g *Gateway) handleRewind(suffix string) func(http.ResponseWriter, *http.Request, *hub) {
	return func(w http.ResponseWriter, r *http.Request, h *hub) {
		var req proto.RewindRequest
		if !decodeJSON(w, r, maxJSONBody, &req) {
			return
		}
		if req.UpToMessageID == "" {
			writeError(w, http.StatusBadRequest, "up_to_message_id is required")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
		defer cancel()
		var out json.RawMessage
		path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/sessions/" + url.PathEscape(r.PathValue("sid")) + suffix
		if err := g.sendJSON(ctx, http.MethodPost, path, nil, req, &out); err != nil {
			if routeMissing(err) {
				writeError(w, http.StatusNotImplemented, "the running Atlas server is an older version")
				return
			}
			writeUpstreamError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(out)
	}
}

// routeMissing reports whether the server has no such route at all, as a
// server still running from an older build answers, rather than a missing
// session or message.
func routeMissing(err error) bool {
	var ue *upstreamError
	return errors.As(err, &ue) && ue.Status == http.StatusNotFound && strings.Contains(ue.Message, "page not found")
}

// handleBranchChat copies the conversation, up to a message, into a chat of
// its own. Files and the source session are left alone.
func (g *Gateway) handleBranchChat(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.BranchRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	req.Plain = true
	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	var out json.RawMessage
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/sessions/" + url.PathEscape(r.PathValue("sid")) + "/branch"
	if err := g.sendJSON(ctx, http.MethodPost, path, nil, req, &out); err != nil {
		if routeMissing(err) {
			writeError(w, http.StatusNotImplemented, "the running Atlas server is an older version")
			return
		}
		writeUpstreamError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out)
}

// handleSideChat forks the session into a side chat that shares its history
// and leaves the session and the files alone.
func (g *Gateway) handleSideChat(w http.ResponseWriter, r *http.Request, h *hub) {
	var req proto.BranchRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	var out json.RawMessage
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/sessions/" + url.PathEscape(r.PathValue("sid")) + "/branch"
	if err := g.sendJSON(ctx, http.MethodPost, path, nil, req, &out); err != nil {
		if routeMissing(err) {
			writeError(w, http.StatusNotImplemented, "the running Atlas server is an older version")
			return
		}
		writeUpstreamError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out)
}
