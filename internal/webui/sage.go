package webui

import (
	"context"
	"net/http"
	"net/url"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

func (g *Gateway) sageOverview(ctx context.Context, h *hub, sessionID string) (proto.SageOverview, error) {
	q := url.Values{}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	var out proto.SageOverview
	err := g.getJSON(ctx, "/workspaces/"+url.PathEscape(h.workspaceID())+"/sage", q, &out)
	return out, err
}

// handleSageGet returns Sage settings, the session's effective status and the
// persona catalog.
func (g *Gateway) handleSageGet(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	out, err := g.sageOverview(ctx, h, r.URL.Query().Get("session_id"))
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSageUpdate patches the global Sage settings, one config field per
// supplied key, then returns the refreshed overview.
func (g *Gateway) handleSageUpdate(w http.ResponseWriter, r *http.Request, h *hub) {
	var patch proto.SageSettingsPatch
	if !decodeJSON(w, r, maxJSONBody, &patch) {
		return
	}
	if patch.Enabled == nil && patch.EvidenceGates == nil && patch.DecisionRecord == nil &&
		patch.ReasoningBoost == nil && patch.DisabledPersonas == nil && patch.PinnedPersonas == nil {
		writeError(w, http.StatusBadRequest, "at least one Sage setting is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*upstreamTimeout)
	defer cancel()
	id := url.PathEscape(h.workspaceID())
	apply := func(key string, value any) error {
		return g.sendJSON(ctx, http.MethodPost, "/workspaces/"+id+"/config/set", nil, proto.ConfigSetRequest{
			Scope: config.ScopeGlobal,
			Key:   key,
			Value: value,
		}, nil)
	}
	if patch.Enabled != nil {
		if err := apply("sage.enabled", *patch.Enabled); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if patch.EvidenceGates != nil {
		if err := apply("sage.evidence_gates", *patch.EvidenceGates); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if patch.DecisionRecord != nil {
		if err := apply("sage.decision_record", *patch.DecisionRecord); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if patch.ReasoningBoost != nil {
		if err := apply("sage.reasoning_boost", *patch.ReasoningBoost); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if patch.DisabledPersonas != nil {
		if err := apply("sage.disabled_personas", *patch.DisabledPersonas); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	if patch.PinnedPersonas != nil {
		if err := apply("sage.pinned_personas", *patch.PinnedPersonas); err != nil {
			writeUpstreamError(w, err)
			return
		}
	}
	out, err := g.sageOverview(ctx, h, r.URL.Query().Get("session_id"))
	if err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSagePersonaSave creates or updates a custom persona.
func (g *Gateway) handleSagePersonaSave(w http.ResponseWriter, r *http.Request, h *hub) {
	var in proto.SagePersonaInput
	if !decodeJSON(w, r, 1<<20, &in) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	var out proto.SagePersonaView
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/sage/personas"
	if err := g.sendJSON(ctx, http.MethodPost, path, nil, in, &out); err != nil {
		writeUpstreamError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleSagePersonaDelete removes a custom persona.
func (g *Gateway) handleSagePersonaDelete(w http.ResponseWriter, r *http.Request, h *hub) {
	ctx, cancel := context.WithTimeout(r.Context(), upstreamTimeout)
	defer cancel()
	q := url.Values{}
	if scope := r.URL.Query().Get("scope"); scope != "" {
		q.Set("scope", scope)
	}
	path := "/workspaces/" + url.PathEscape(h.workspaceID()) + "/sage/personas/" + url.PathEscape(r.PathValue("name"))
	if err := g.sendJSON(ctx, http.MethodDelete, path, q, nil, nil); err != nil {
		writeUpstreamError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
