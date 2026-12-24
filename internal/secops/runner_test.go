package secops

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testService(t *testing.T, execFn func(ctx context.Context, binary string, args []string, dir string) (ExecResult, error)) (*Service, *Store) {
	t.Helper()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add("https://example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	svc := NewService(root)
	svc.runner = &Runner{
		LookPath: func(binary string) (string, error) {
			if binary == "nuclei" || binary == "nmap" || binary == "ffuf" {
				return binary, nil
			}
			return "", errors.New("not found")
		},
		Exec: execFn,
		Now:  func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	return svc, store
}

func TestServiceRunNucleiPersistsEvidenceAndReport(t *testing.T) {
	t.Parallel()
	nucleiOutput := `{"template-id":"test-template","matcher-name":"body","matched-at":"https://example.com/login","host":"https://example.com","info":{"name":"Test Finding","severity":"high","tags":["test"],"reference":["https://example.com/ref"],"classification":{"cwe-id":["CWE-89"]}},"request":"GET /login HTTP/1.1","response":"HTTP/1.1 200 OK"}`
	var capturedArgs []string
	svc, store := testService(t, func(_ context.Context, _ string, args []string, _ string) (ExecResult, error) {
		capturedArgs = append([]string(nil), args...)
		return ExecResult{Stdout: []byte(nucleiOutput)}, nil
	})
	run, err := svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "https://example.com/login", Active: true, Severity: []string{"high"}})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	require.Equal(t, "nuclei", run.Adapter)
	require.Len(t, run.Findings, 1)
	require.Equal(t, StatusUnconfirmed, run.Findings[0].Status)
	require.Equal(t, "F-", run.Findings[0].ID[:2])
	require.Len(t, run.Evidence, 1)
	require.Len(t, run.Evidence[0].SHA256, 64)
	require.Equal(t, run.Findings[0].EvidenceIDs[0], run.Evidence[0].ID)
	require.Contains(t, capturedArgs, "-severity")
	require.NotEmpty(t, run.Summary)

	// The run must be reloadable from disk, and listed newest first.
	loaded, err := store.LoadRun(run.ID)
	require.NoError(t, err)
	require.Equal(t, run, loaded)
	list, err := store.ListRuns(10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, 1, list[0].Findings)
	require.Equal(t, 1, list[0].BySeverity["high"])
	latest, err := store.LoadRun("latest")
	require.NoError(t, err)
	require.Equal(t, run.ID, latest.ID)

	md := RenderMarkdown(run)
	require.Contains(t, md, "Test Finding")
	require.Contains(t, md, "Evidence E-")
	rawJSON, err := RenderJSON(run)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(rawJSON, &decoded))
	require.Equal(t, "nuclei", decoded["adapter"])

	sarif, err := RenderSARIF(run)
	require.NoError(t, err)
	var sarifDoc map[string]any
	require.NoError(t, json.Unmarshal(sarif, &sarifDoc))
	require.Equal(t, "2.1.0", sarifDoc["version"])
	runs := sarifDoc["runs"].([]any)
	require.Len(t, runs, 1)
	runObj := runs[0].(map[string]any)
	results := runObj["results"].([]any)
	require.Len(t, results, 1)
	require.Equal(t, "error", results[0].(map[string]any)["level"])
}

func TestServiceRejectsOutOfScopeAndInactive(t *testing.T) {
	t.Parallel()
	svc, store := testService(t, func(context.Context, string, []string, string) (ExecResult, error) {
		t.Fatal("exec must not be called for rejected requests")
		return ExecResult{}, nil
	})
	_, err := svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "https://evil.test", Active: true})
	require.ErrorIs(t, err, ErrOutOfScope)

	_, err = svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "https://example.com"})
	require.ErrorIs(t, err, ErrInvalidRun)

	scope := DefaultScope()
	_, err = scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	_, err = svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "https://example.com", Active: true})
	require.ErrorIs(t, err, ErrInvalidRun)

	_, err = svc.Run(context.Background(), Request{Adapter: "nope", Target: "https://example.com", Active: true})
	require.ErrorIs(t, err, ErrInvalidRun)

	list, err := store.ListRuns(10)
	require.NoError(t, err)
	require.Empty(t, list)
}

func TestServiceFailureIsRecorded(t *testing.T) {
	t.Parallel()
	svc, store := testService(t, func(context.Context, string, []string, string) (ExecResult, error) {
		return ExecResult{Stderr: []byte("boom"), ExitCode: 2}, nil
	})
	run, err := svc.Run(context.Background(), Request{Adapter: "nmap", Target: "example.com", Active: true})
	require.Error(t, err)
	require.Equal(t, RunFailed, run.Status)
	require.Contains(t, run.Error, "exited with code 2")
	loaded, loadErr := store.LoadRun(run.ID)
	require.NoError(t, loadErr)
	require.Equal(t, RunFailed, loaded.Status)
}

func TestServiceMissingToolAndContextTimeout(t *testing.T) {
	t.Parallel()
	svc, _ := testService(t, func(context.Context, string, []string, string) (ExecResult, error) {
		return ExecResult{}, nil
	})
	svc.runner.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	_, err := svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "example.com", Active: true})
	require.ErrorIs(t, err, ErrToolMissing)

	svc.runner.LookPath = func(binary string) (string, error) { return binary, nil }
	svc.runner.Exec = func(ctx context.Context, _ string, _ []string, _ string) (ExecResult, error) {
		<-ctx.Done()
		return ExecResult{}, ctx.Err()
	}
	run, err := svc.Run(context.Background(), Request{Adapter: "nuclei", Target: "example.com", Active: true, MaxDurationSeconds: 5})
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")
	require.Equal(t, RunFailed, run.Status)
}

func TestServiceStartAsync(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	svc, store := testService(t, func(context.Context, string, []string, string) (ExecResult, error) {
		close(done)
		return ExecResult{Stdout: []byte(`{"template-id":"t","info":{"name":"Async","severity":"low"},"matched-at":"https://example.com"}`)}, nil
	})
	queued, err := svc.Start(Request{Adapter: "nuclei", Target: "https://example.com", Active: true})
	require.NoError(t, err)
	require.Equal(t, RunQueued, queued.Status)
	<-done

	require.Eventually(t, func() bool {
		run, loadErr := store.LoadRun(queued.ID)
		return loadErr == nil && run.Status == RunCompleted && len(run.Findings) == 1
	}, 5*time.Second, 10*time.Millisecond)
}

func TestRenderSARIFSeverityMapping(t *testing.T) {
	t.Parallel()
	run := Run{
		ID: "run-1", Adapter: "nuclei", Target: "https://example.com", Status: RunCompleted,
		Findings: []Finding{
			{ID: "F-1", Title: "Low", Severity: SeverityLow, Status: StatusUnconfirmed, Tool: "nuclei"},
			{ID: "F-2", Title: "Medium", Severity: SeverityMedium, Status: StatusUnconfirmed, Tool: "nuclei"},
			{ID: "F-3", Title: "Critical", Severity: SeverityCritical, Status: StatusUnconfirmed, Tool: "nuclei"},
		},
	}
	data, err := RenderSARIF(run)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(data, &doc))
	results := doc["runs"].([]any)[0].(map[string]any)["results"].([]any)
	levels := []string{}
	for _, r := range results {
		levels = append(levels, r.(map[string]any)["level"].(string))
	}
	require.Equal(t, []string{"note", "warning", "error"}, levels)
}
