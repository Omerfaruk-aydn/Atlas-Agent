package secops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPresetsAndCreatePlanValidation(t *testing.T) {
	t.Parallel()
	presets := Presets()
	require.Len(t, presets, 5)
	ids := map[string]bool{}
	for _, preset := range presets {
		ids[preset.ID] = true
		require.NotEmpty(t, preset.Adapters)
	}
	require.True(t, ids["web"])
	require.True(t, ids["recon"])
	require.True(t, ids["full"])

	root := t.TempDir()
	store := NewStore(root)
	svc := NewService(root)
	_, err := svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: "example.com"}})
	require.ErrorIs(t, err, ErrScopeEmpty)

	scope := DefaultScope()
	scope.AllowActive = true
	_, err = scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	_, err = svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: "other.example.org"}})
	require.ErrorIs(t, err, ErrOutOfScope)
	_, err = svc.CreatePlan(PlanRequest{Preset: "nope", Request: Request{Target: "example.com"}})
	require.ErrorIs(t, err, ErrInvalidRun)
	_, err = svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: "example.com"}})
	require.ErrorContains(t, err, "requires active=true")

	plan, err := svc.CreatePlan(PlanRequest{Preset: "recon", Request: Request{Target: "example.com"}})
	require.NoError(t, err)
	// Without active confirmation only passive recon adapters are scheduled.
	require.Len(t, plan.Steps, 2)
	require.Equal(t, "dns", plan.Steps[0].Adapter)
	require.Equal(t, "subfinder", plan.Steps[1].Adapter)
	require.Equal(t, PlanPending, plan.Status)
	loaded, err := store.LoadPlan(plan.ID)
	require.NoError(t, err)
	require.Equal(t, plan.ID, loaded.ID)

	_, err = svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: "example.com", Active: true, Cookies: "sid=x"}})
	require.ErrorContains(t, err, "plans do not persist credentials")
	_, err = svc.CreatePlan(PlanRequest{Preset: "web", Request: Request{Target: "example.com", Active: true, Headers: map[string]string{"Authorization": "Bearer x"}}})
	require.ErrorContains(t, err, "plans do not persist credentials")
	_, err = scope.Add("93.184.216.34")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	ipPlan, err := svc.CreatePlan(PlanRequest{Preset: "recon", Request: Request{Target: "93.184.216.34", Active: true}})
	require.NoError(t, err, "IP target skips dns/subfinder")
	require.Len(t, ipPlan.Steps, 3)
	require.Equal(t, "httpx", ipPlan.Steps[0].Adapter)
	require.Equal(t, "crawl", ipPlan.Steps[1].Adapter)
	require.Equal(t, "katana", ipPlan.Steps[2].Adapter)
}

func TestPlanRunsNativeStepsSkipsMissingAndResumes(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.env" {
			_, _ = w.Write([]byte("APP_KEY=abc\nDB_PASSWORD=secret\n"))
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		_, _ = w.Write([]byte("<html><title>ok</title></html>"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add(strings.TrimPrefix(server.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))

	svc := NewService(root)
	plan, err := svc.CreatePlan(PlanRequest{
		Preset: "web", Request: Request{Target: server.URL, Active: true, MaxDurationSeconds: 30},
	})
	require.NoError(t, err)
	require.Len(t, plan.Steps, 3) // web, templates, nuclei

	final, err := svc.RunPlan(context.Background(), plan.ID)
	require.NoError(t, err)
	require.Equal(t, PlanPartial, final.Status, "nuclei is missing and should be skipped")
	byAdapter := map[string]PlanStep{}
	for _, step := range final.Steps {
		byAdapter[step.Adapter] = step
	}
	require.Equal(t, StepCompleted, byAdapter["web"].Status)
	require.NotEmpty(t, byAdapter["web"].RunID)
	require.Equal(t, StepCompleted, byAdapter["templates"].Status)
	require.Equal(t, StepSkipped, byAdapter["nuclei"].Status)
	require.Contains(t, byAdapter["nuclei"].Error, "not installed")
	require.Contains(t, RenderPlanMarkdown(final), "Security plan "+plan.ID)

	// A completed step is kept on resume; a failed step is retried.
	_, err = store.UpdatePlan(plan.ID, func(p *Plan) {
		for i := range p.Steps {
			if p.Steps[i].Adapter == "web" {
				p.Steps[i].Status = StepFailed
				p.Steps[i].RunID = ""
				p.Steps[i].Error = "transient"
			}
		}
	})
	require.NoError(t, err)
	again, err := svc.RunPlan(context.Background(), plan.ID)
	require.NoError(t, err)
	byAdapter = map[string]PlanStep{}
	for _, step := range again.Steps {
		byAdapter[step.Adapter] = step
	}
	require.Equal(t, StepCompleted, byAdapter["web"].Status)
	require.NotEmpty(t, byAdapter["web"].RunID)
}

func TestStrictPlanFailsOnMissingTool(t *testing.T) {
	t.Parallel()
	// Preset content uses only external tools; make them missing on this
	// test runner so every strict step fails.
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	svc := NewService(root)
	svc.runner.LookPath = func(string) (string, error) {
		return "", context.Canceled
	}
	plan, err := svc.CreatePlan(PlanRequest{
		Preset: "content", Strict: true,
		Request: Request{Target: "example.com", Active: true, MaxDurationSeconds: 30},
	})
	require.NoError(t, err)
	final, err := svc.RunPlan(context.Background(), plan.ID)
	require.NoError(t, err)
	require.Equal(t, PlanFailed, final.Status)
	require.Equal(t, StepFailed, final.Steps[0].Status)
	require.Contains(t, final.Steps[0].Error, "not installed")
}

func TestCancelPlanErrorsWhenNotRunning(t *testing.T) {
	t.Parallel()
	svc := NewService(t.TempDir())
	err := svc.CancelPlan("plan-missing")
	require.ErrorContains(t, err, "not running")
}
