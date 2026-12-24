package tools

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/stretchr/testify/require"
)

func TestSecurityResultsTool(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := secops.NewStore(root)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ev1 := secops.Evidence{ID: "E-1", Kind: "http-headers", Source: "web", Summary: "headers", Excerpt: "Authorization: [redacted]", SHA256: secops.HashString("Authorization: [redacted]"), CreatedAt: base}
	ev2 := secops.Evidence{ID: "E-2", Kind: "http-headers", Source: "web", Summary: "csp", Excerpt: "Content-Security-Policy missing", SHA256: secops.HashString("Content-Security-Policy missing"), CreatedAt: base.Add(time.Minute)}
	runA := secops.Run{
		ID: "run-a", Adapter: "web", Target: "https://example.com", Status: secops.RunCompleted, StartedAt: base,
		Findings: []secops.Finding{{ID: "F-1", Title: "Missing HSTS header", Severity: secops.SeverityMedium, Status: secops.StatusUnconfirmed, Tool: "web", Template: "web:hsts", Target: "https://example.com", MatchedAt: "https://example.com", EvidenceIDs: []string{"E-1"}}},
		Evidence: []secops.Evidence{ev1},
	}
	runB := secops.Run{
		ID: "run-b", Adapter: "web", Target: "https://example.com", Status: secops.RunCompleted, StartedAt: base.Add(time.Hour),
		Findings: []secops.Finding{
			{ID: "F-2", Title: "Missing HSTS header", Severity: secops.SeverityMedium, Status: secops.StatusUnconfirmed, Tool: "web", Template: "web:hsts", Target: "https://example.com", MatchedAt: "https://example.com", EvidenceIDs: []string{"E-1"}},
			{ID: "F-3", Title: "Missing Content-Security-Policy", Severity: secops.SeverityMedium, Status: secops.StatusUnconfirmed, Tool: "web", Template: "web:csp", Target: "https://example.com", MatchedAt: "https://example.com", Description: "No CSP header.", EvidenceIDs: []string{"E-2"}},
		},
		Evidence: []secops.Evidence{ev1, ev2},
		Summary:  "Atlas Web Audit completed: 2 finding(s).",
	}
	require.NoError(t, store.SaveRun(runA))
	require.NoError(t, store.SaveRun(runB))
	require.NoError(t, store.SavePlan(secops.Plan{
		ID: "plan-1", Preset: "web", Target: "https://example.com", Active: true, SkipMissing: true,
		Status: secops.PlanCompleted, CreatedAt: base.Add(2 * time.Hour),
		Steps: []secops.PlanStep{
			{ID: "step-1", Adapter: "web", Status: secops.StepCompleted, RunID: "run-b"},
			{ID: "step-2", Adapter: "nuclei", Status: secops.StepSkipped, Error: "nuclei is not installed"},
		},
	}))

	tool := NewSecurityResultsTool(root)

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "1", Name: SecurityResultsToolName, Input: `{"action":"list"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "run-a")
	require.Contains(t, resp.Content, "run-b")
	require.Contains(t, resp.Content, "web")
	require.Contains(t, resp.Content, "findings=2")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "2", Name: SecurityResultsToolName, Input: `{"action":"findings"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "run: run-b")
	require.Contains(t, resp.Content, "Missing Content-Security-Policy")
	require.Contains(t, resp.Content, "sha256=")
	require.Contains(t, resp.Content, "unconfirmed")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "3", Name: SecurityResultsToolName, Input: `{"action":"diff"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Added (1)")
	require.Contains(t, resp.Content, "Removed (0)")
	require.Contains(t, resp.Content, "Unchanged (1)")
	require.Contains(t, resp.Content, "Missing Content-Security-Policy")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "4", Name: SecurityResultsToolName, Input: `{"action":"report","format":"sarif","run_id":"run-b"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "2.1.0")
	require.Contains(t, resp.Content, "Missing HSTS header")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "5", Name: SecurityResultsToolName, Input: `{"action":"report","format":"md"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "# Security run run-b")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "6", Name: SecurityResultsToolName, Input: `{"action":"report","format":"html"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "<!doctype html>")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "7", Name: SecurityResultsToolName, Input: `{"action":"assets"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "# Asset graph")
	require.Contains(t, resp.Content, "https://example.com/")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "8", Name: SecurityResultsToolName, Input: `{"action":"coverage"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "# Coverage matrix")
	require.Contains(t, resp.Content, "https://example.com")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "9", Name: SecurityResultsToolName, Input: `{"action":"templates"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "exposed-env")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "10", Name: SecurityResultsToolName, Input: `{"action":"plans"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "plan-1")
	require.Contains(t, resp.Content, "steps=1/2")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "11", Name: SecurityResultsToolName, Input: `{"action":"plan","plan_id":"plan-1"}`})
	require.NoError(t, err)
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "Security plan plan-1")
	require.Contains(t, resp.Content, "skip")

	resp, err = tool.Run(t.Context(), fantasy.ToolCall{ID: "12", Name: SecurityResultsToolName, Input: `{"action":"bogus"}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
}

func TestSecurityResultsToolWithNoRuns(t *testing.T) {
	t.Parallel()
	tool := NewSecurityResultsTool(t.TempDir())
	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "1", Name: SecurityResultsToolName, Input: `{}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Contains(t, resp.Content, "No security runs recorded yet")
}
