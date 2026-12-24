package webui

import (
	"net/http"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestSageSettingsAndPersonasThroughGateway(t *testing.T) {
	h := newHarness(t)
	b := h.signIn()
	ws := b.open(h.project)

	// Defaults: off, with the built-in persona catalog available.
	var overview proto.SageOverview
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sage"), nil, &overview))
	require.False(t, overview.Settings.Enabled)
	require.False(t, overview.Status.Enabled)
	require.False(t, overview.Status.ConfigEnabled)
	require.True(t, overview.Status.EvidenceGates)
	require.True(t, overview.Status.DecisionRecord)
	require.True(t, overview.Status.ReasoningBoost)
	names := map[string]bool{}
	for _, persona := range overview.Personas {
		names[persona.Name] = true
		require.True(t, persona.Builtin, "expected built-in persona %s", persona.Name)
	}
	for _, want := range []string{"design", "frontend", "backend", "database", "security", "devops", "data-ml", "mobile", "product", "qa", "architecture", "general"} {
		require.True(t, names[want], "missing built-in persona %q", want)
	}

	// Turning Sage on and tuning behavior persists through the gateway.
	status, body := b.raw(http.MethodPost, wsPath(ws.ID, "/sage"), map[string]any{
		"enabled":         true,
		"evidence_gates":  false,
		"decision_record": true,
	})
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sage?session_id=sess-1"), nil, &overview))
	require.True(t, overview.Settings.Enabled)
	require.True(t, overview.Status.Enabled)
	require.False(t, overview.Status.EvidenceGates)
	require.True(t, overview.Status.DecisionRecord)

	// Persona management: disable one, pin another.
	status, body = b.raw(http.MethodPost, wsPath(ws.ID, "/sage"), map[string]any{
		"disabled_personas": []string{"design"},
		"pinned_personas":   []string{"qa"},
	})
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sage"), nil, &overview))
	require.Contains(t, overview.Settings.DisabledPersonas, "design")
	require.Contains(t, overview.Settings.PinnedPersonas, "qa")

	// Empty patch is rejected.
	status, _ = b.raw(http.MethodPost, wsPath(ws.ID, "/sage"), map[string]any{})
	require.Equal(t, http.StatusBadRequest, status)

	// Create a custom project persona and see it in the catalog.
	status, body = b.raw(http.MethodPost, wsPath(ws.ID, "/sage/personas"), map[string]any{
		"name":     "accessibility",
		"title":    "Accessibility specialist",
		"summary":  "Audits WCAG compliance and assistive technology behavior.",
		"triggers": []string{"accessibility", "wcag", "erişilebilirlik"},
		"globs":    []string{"*.tsx"},
		"evidence": []string{"Keyboard and screen reader checks recorded"},
		"playbook": "Think like an accessibility auditor.\n\nAudit focus order and contrast.",
		"scope":    "project",
	})
	require.Equal(t, http.StatusOK, status, body)
	var saved proto.SagePersonaView
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sage"), nil, &overview))
	found := false
	for _, persona := range overview.Personas {
		if persona.Name == "accessibility" {
			found = true
			saved = persona
			require.False(t, persona.Builtin)
			require.Contains(t, persona.Path, ".atlas")
			require.Equal(t, "Accessibility specialist", persona.Title)
		}
	}
	require.True(t, found, "custom persona must appear in the catalog")
	require.Equal(t, "accessibility", saved.Name)

	// Invalid persona is refused.
	status, _ = b.raw(http.MethodPost, wsPath(ws.ID, "/sage/personas"), map[string]any{
		"name": "Bad Name", "title": "x", "summary": "y", "playbook": "z",
	})
	require.NotEqual(t, http.StatusOK, status)

	// Delete the custom persona.
	status, body = b.raw(http.MethodDelete, wsPath(ws.ID, "/sage/personas/accessibility?scope=project"), nil)
	require.Equal(t, http.StatusNoContent, status, body)
	require.Equal(t, http.StatusOK, b.json(http.MethodGet, wsPath(ws.ID, "/sage"), nil, &overview))
	for _, persona := range overview.Personas {
		require.NotEqual(t, "accessibility", persona.Name)
	}
}
