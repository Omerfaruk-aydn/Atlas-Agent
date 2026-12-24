package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
	"github.com/stretchr/testify/require"
)

func newSageCoordinator(t *testing.T) *coordinator {
	t.Helper()
	t.Setenv("ATLAS_AGENT_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", t.TempDir())
	env := testEnv(t)
	cfg, err := config.Init(env.workingDir, "", false)
	require.NoError(t, err)
	require.NotNil(t, cfg.Config().Options)
	return &coordinator{cfg: cfg}
}

func runSageControl(t *testing.T, tool fantasy.AgentTool, sessionID string, params SageControlParams) fantasy.ToolResponse {
	t.Helper()
	raw, err := json.Marshal(params)
	require.NoError(t, err)
	ctx := context.WithValue(t.Context(), tools.SessionIDContextKey, sessionID)
	resp, err := tool.Run(ctx, fantasy.ToolCall{
		ID:    "call-sage",
		Name:  SageControlToolName,
		Input: string(raw),
	})
	require.NoError(t, err)
	return resp
}

func TestSageIsOffByDefaultAndConfigEnablesIt(t *testing.T) {
	c := newSageCoordinator(t)
	require.False(t, c.SageStatus("s1").Enabled)
	require.Empty(t, c.sageOverlayFor("s1"))

	c.cfg.Config().Sage.Enabled = true
	require.True(t, c.SageStatus("s1").Enabled)

	c.sagePrepareTurn("s1", "Build a responsive settings page with CSS and fix the OAuth token authorization bug.")
	status := c.SageStatus("s1")
	require.True(t, status.Enabled)
	require.Contains(t, status.Active, "design")
	require.Contains(t, status.Active, "security")
	require.True(t, c.sageReasoningActive("s1"))

	overlay := c.sageOverlayFor("s1")
	require.Contains(t, overlay, `<sage mode="expert" personas="`)
	require.Contains(t, overlay, `<persona name="design"`)
	require.Contains(t, overlay, `<persona name="security"`)
	require.Contains(t, overlay, "<quality_gates>")
	require.Contains(t, overlay, "<decision_record>")
}

func TestSageSessionOverrideAndPins(t *testing.T) {
	c := newSageCoordinator(t)
	c.cfg.Config().Sage.Enabled = true

	require.True(t, c.SetSageOverride("s1", boolPtr(false)))
	require.False(t, c.SageStatus("s1").Enabled)
	require.Empty(t, c.sageOverlayFor("s1"))
	c.sagePrepareTurn("s1", "Build the backend API retry and SQL transaction.")
	require.Empty(t, c.sageOverlayFor("s1"))

	c.SetSageOverride("s1", nil)
	require.True(t, c.SageStatus("s1").Enabled)

	c.SetSagePinned("s1", []string{"qa"})
	c.sagePrepareTurn("s1", "hello there")
	require.Contains(t, c.SageStatus("s1").Active, "qa")
	require.Contains(t, c.sageOverlayFor("s1"), `<persona name="qa"`)
}

func TestSageCustomPersonaFromProjectDir(t *testing.T) {
	c := newSageCoordinator(t)
	c.cfg.Config().Sage.Enabled = true
	dir := filepath.Join(c.cfg.WorkingDir(), ".atlas", "sage")
	_, err := sage.Save(dir, &sage.Persona{
		Name:     "seo",
		Title:    "Technical SEO lead",
		Summary:  "Improves crawlability and metadata.",
		Triggers: []string{"sitemap", "seo"},
		Evidence: []string{"Crawl output reviewed"},
		Playbook: "Think like a technical SEO lead and inspect metadata.",
	})
	require.NoError(t, err)
	c.InvalidateSage()

	c.sagePrepareTurn("s1", "Fix the sitemap and SEO metadata.")
	require.Contains(t, c.SageStatus("s1").Active, "seo")
	require.Contains(t, c.sageOverlayFor("s1"), "Technical SEO lead")
}

func TestSageControlTool(t *testing.T) {
	c := newSageCoordinator(t)
	tool := c.sageControlTool()

	resp := runSageControl(t, tool, "s1", SageControlParams{Action: "status"})
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Sage: OFF")

	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "list"})
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "- design (builtin")
	require.Contains(t, resp.Content, "- security (builtin")

	// Turning on from the tool is a session override and leaves the config default alone.
	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "on", Personas: []string{"backend"}, Reason: "complex migration"})
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "Sage: ON")
	require.True(t, c.SageStatus("s1").Enabled)
	require.False(t, c.cfg.Config().Sage.Enabled, "tool must not rewrite the saved default")
	require.Contains(t, c.SageStatus("s1").Pinned, "backend")
	require.NotNil(t, c.SageStatus("s1").Override)
	require.Contains(t, c.sageOverlayFor("s1"), `<persona name="backend"`)

	// Pinning validates names.
	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "pin", Personas: []string{"nope"}})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "unknown Sage persona")
	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "pin", Personas: []string{"security"}})
	require.False(t, resp.IsError)
	require.Equal(t, []string{"security"}, c.SageStatus("s1").Pinned)

	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "off", Reason: "task done"})
	require.False(t, resp.IsError)
	require.False(t, c.SageStatus("s1").Enabled)

	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "reset"})
	require.False(t, resp.IsError)
	require.Nil(t, c.SageStatus("s1").Override)
	require.Empty(t, c.SageStatus("s1").Pinned)

	resp = runSageControl(t, tool, "s1", SageControlParams{Action: "bogus"})
	require.True(t, resp.IsError)
}

func TestSagePropagatesToDelegatedWork(t *testing.T) {
	c := newSageCoordinator(t)
	c.cfg.Config().Sage.Enabled = true
	c.sagePrepareTurn("parent", "Fix the backend API retry logic and SQL transaction.")
	require.Contains(t, c.SageStatus("parent").Active, "backend")

	envelope := c.sageEnvelopeForWork("parent", "background worker task: tighten error handling")
	require.Contains(t, envelope, `<persona name="backend"`)
	require.Contains(t, envelope, "<quality_gates>")

	// A session with Sage off delegates without the envelope.
	c.SetSageOverride("other", boolPtr(false))
	require.Empty(t, c.sageEnvelopeForWork("other", "write a backend API"))
}

func TestHighestSageEffort(t *testing.T) {
	t.Parallel()
	require.Equal(t, "max", highestSageEffort([]string{"low", "high", "max"}))
	require.Equal(t, "xhigh", highestSageEffort([]string{"xhigh", "medium"}))
	require.Equal(t, "", highestSageEffort([]string{"weird", "other"}))
	require.Equal(t, "low", highestSageEffort([]string{"low", "none"}))
}
