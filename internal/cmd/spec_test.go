package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speccore"
	"github.com/stretchr/testify/require"
)

func runSpecCommand(t *testing.T, root string, args ...string) (string, error) {
	t.Helper()
	command := newSpecCommand()
	command.PersistentFlags().String("cwd", "", "")
	command.PersistentFlags().String("data-dir", "", "")
	var out bytes.Buffer
	command.SetOut(&out)
	command.SetErr(&bytes.Buffer{})
	command.SetArgs(append([]string{"--cwd", root}, args...))
	err := command.ExecuteContext(t.Context())
	return out.String(), err
}

func cliTestSpec() speccore.Spec {
	return speccore.Spec{
		ID:          "health-endpoint",
		Title:       "Health endpoint",
		Summary:     "Expose GET /healthz for liveness probes.",
		Goal:        "GET /healthz returns HTTP 200 with a JSON status body.",
		NonGoals:    []string{"Readiness checks for dependencies"},
		Constraints: []string{"Must not require authentication"},
		Owners:      []string{"backend"},
		Requirements: []speccore.Requirement{
			{
				ID:         "R1",
				Title:      "Healthz route",
				Text:       "GET /healthz responds 200 with JSON.",
				Priority:   speccore.PriorityMust,
				Acceptance: []string{"GET /healthz returns HTTP 200 with {\"status\":\"ok\"}"},
				Verify:     []string{"go test ./internal/health/..."},
				Paths:      []string{"internal/health/health.go"},
			},
		},
		Decisions: []speccore.Decision{
			{ID: "D1", Title: "Dedicated health package", Choice: "internal/health", Rationale: "Avoid import cycles"},
		},
		Verify: []string{"go test ./internal/health/..."},
	}
}

func TestSpecCLIWorkflow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "health"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "health", "health.go"), []byte("package health\n"), 0o644))
	specFile := filepath.Join(root, "spec.json")
	data, err := json.Marshal(cliTestSpec())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(specFile, data, 0o644))

	out, err := runSpecCommand(t, root, "create", "--file", specFile)
	require.NoError(t, err, out)
	require.Contains(t, out, "Specification created as a draft")
	require.Contains(t, out, "spec health-endpoint v1 [draft]")

	out, err = runSpecCommand(t, root, "lint")
	require.NoError(t, err, out)
	require.Contains(t, out, "lint clean")

	out, err = runSpecCommand(t, root, "show", "health-endpoint", "--json")
	require.NoError(t, err, out)
	var shown struct {
		Summary  speccore.StatusSummary `json:"summary"`
		Markdown string                 `json:"markdown"`
		Drift    speccore.DriftReport   `json:"drift"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &shown))
	require.Equal(t, speccore.StatusDraft, shown.Summary.Status)
	require.Contains(t, shown.Markdown, "## Requirements")
	require.True(t, shown.Drift.Unverified)

	out, err = runSpecCommand(t, root, "list")
	require.NoError(t, err, out)
	require.Contains(t, out, "health-endpoint v1 [draft]")

	spec, err := speccore.Load(root, "health-endpoint")
	require.NoError(t, err)
	_, err = speccore.RecordReview(root, spec.ID, spec.Digest, speccore.VerdictPass, nil, "review")
	require.NoError(t, err)

	out, err = runSpecCommand(t, root, "approve", "health-endpoint", "--note", "cli approval")
	require.NoError(t, err, out)
	require.Contains(t, out, "[approved]")

	out, err = runSpecCommand(t, root, "implement", "health-endpoint")
	require.NoError(t, err, out)
	require.Contains(t, out, "[implementing]")

	out, err = runSpecCommand(t, root, "seed-plan", "health-endpoint", "--out", filepath.Join(root, "seeded-plan.json"))
	require.NoError(t, err, out)
	require.Contains(t, out, "Wrote plan skeleton")
	seeded, err := os.ReadFile(filepath.Join(root, "seeded-plan.json"))
	require.NoError(t, err)
	require.Contains(t, string(seeded), "I-R1")

	out, err = runSpecCommand(t, root, "verify", "health-endpoint",
		"--evidence", `{"kind":"test","command":"go test ./internal/health/...","result":"pass","detail":"ok"}`,
		"--by", "cli")
	require.NoError(t, err, out)
	require.Contains(t, out, "[verified]")

	out, err = runSpecCommand(t, root, "drift", "health-endpoint", "--json")
	require.NoError(t, err, out)
	var report speccore.DriftReport
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.True(t, report.Verified)
	require.False(t, report.Stale)

	out, err = runSpecCommand(t, root, "trace", "health-endpoint", "--json")
	require.NoError(t, err, out)
	var trace speccore.TraceResult
	require.NoError(t, json.Unmarshal([]byte(out), &trace))
	require.Equal(t, 1, trace.Requirements)
	require.Equal(t, 0, trace.Covered)

	revised := cliTestSpec()
	revised.Goal = "GET /healthz returns HTTP 200 with a JSON status body including version."
	revisedData, err := json.Marshal(revised)
	require.NoError(t, err)
	revisedFile := filepath.Join(root, "spec-v2.json")
	require.NoError(t, os.WriteFile(revisedFile, revisedData, 0o644))
	out, err = runSpecCommand(t, root, "revise", "health-endpoint", "--file", revisedFile, "--reason", "include version")
	require.NoError(t, err, out)
	require.Contains(t, out, "v2 [draft]")

	out, err = runSpecCommand(t, root, "history", "health-endpoint", "--json")
	require.NoError(t, err, out)
	var history struct {
		CurrentVersion   int   `json:"current_version"`
		ArchivedVersions []int `json:"archived_versions"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &history))
	require.Equal(t, 2, history.CurrentVersion)
	require.Equal(t, []int{1}, history.ArchivedVersions)

	out, err = runSpecCommand(t, root, "history", "health-endpoint", "--version", "1")
	require.NoError(t, err, out)
	require.Contains(t, out, "Status: **verified**")

	// A second spec can supersede the first.
	second := cliTestSpec()
	second.ID = "health-endpoint-v2"
	second.Title = "Health endpoint v2"
	second.Supersedes = "health-endpoint"
	secondFile := filepath.Join(root, "spec-second.json")
	secondData, err := json.Marshal(second)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(secondFile, secondData, 0o644))
	_, err = runSpecCommand(t, root, "create", "--file", secondFile)
	require.NoError(t, err)
	out, err = runSpecCommand(t, root, "supersede", "health-endpoint", "--by", "health-endpoint-v2", "--note", "replaced")
	require.NoError(t, err, out)
	require.Contains(t, out, "[superseded]")

	out, err = runSpecCommand(t, root, "deprecate", "health-endpoint-v2", "--reason", "no longer needed")
	require.NoError(t, err, out)
	require.Contains(t, out, "[deprecated]")
}
