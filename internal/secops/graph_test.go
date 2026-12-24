package secops

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGraphMergesAssetsEdgesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	base := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	dnsJSON := []byte(`{"type":"A/AAAA","host":"example.com","ipv4":["93.184.216.34"],"ipv6":[]}`)
	dnsRun := Run{
		ID: "run-dns", Adapter: "dns", Target: "example.com", Status: RunCompleted, StartedAt: base,
		Findings: []Finding{
			{ID: "F-1", Tool: "dns", Template: "dns:address", Title: "DNS address records", Severity: SeverityInfo, Status: StatusUnconfirmed, Target: "example.com", MatchedAt: "example.com", EvidenceIDs: []string{"E-1"}},
			{ID: "F-2", Tool: "dns", Template: "dns:cname", Title: "DNS CNAME record", Severity: SeverityInfo, Status: StatusUnconfirmed, Target: "example.com", MatchedAt: "example.com", EvidenceIDs: []string{"E-2"}},
		},
		Evidence: []Evidence{
			{ID: "E-1", Kind: "dns-records", Source: "dns", Excerpt: string(dnsJSON)},
			{ID: "E-2", Kind: "dns-records", Source: "dns", Excerpt: `{"type":"CNAME","host":"example.com","target":"edge.example.net"}`},
		},
	}
	webRun := Run{
		ID: "run-web", Adapter: "web", Target: "https://example.com", Active: true, Status: RunCompleted, StartedAt: base.Add(time.Minute),
		Findings: []Finding{
			{ID: "F-3", Tool: "web", Template: "web:redirect", Title: "HTTP 302 redirect", Severity: SeverityInfo, Status: StatusUnconfirmed, Target: "https://example.com", MatchedAt: "https://example.com/", Description: "Redirects to https://app.example.com/login."},
			{ID: "F-4", Tool: "web", Title: "Missing HSTS header", Severity: SeverityMedium, Status: StatusUnconfirmed, Target: "https://example.com", MatchedAt: "https://example.com/"},
		},
	}
	nmapRun := Run{
		ID: "run-nmap", Adapter: "nmap", Target: "example.com", Active: true, Status: RunCompleted, StartedAt: base.Add(2 * time.Minute),
		Findings: []Finding{
			{ID: "F-5", Tool: "nmap", Template: "tcp/22", Title: "Open tcp/22 (ssh)", Severity: SeverityInfo, Status: StatusUnconfirmed, Target: "example.com", MatchedAt: "example.com (93.184.216.34):22/tcp", Category: "service", Tags: []string{"port", "tcp", "ssh"}},
		},
	}
	require.NoError(t, store.SaveRun(dnsRun))
	require.NoError(t, store.SaveRun(webRun))
	require.NoError(t, store.SaveRun(nmapRun))

	graph, err := store.LoadGraph()
	require.NoError(t, err)
	byValue := map[string]Asset{}
	for _, asset := range graph.Assets {
		byValue[asset.Value] = asset
	}
	require.Contains(t, byValue, "example.com")
	require.Contains(t, byValue, "93.184.216.34")
	require.Contains(t, byValue, "https://example.com/")
	require.Contains(t, byValue, "https://app.example.com/login")
	require.Contains(t, byValue, "example.com:22/tcp")
	require.Equal(t, "ip", byValue["93.184.216.34"].Kind)
	require.Equal(t, "ip", mustAssetByKind(t, graph, "ip", "93.184.216.34").Kind)
	require.Equal(t, "url", mustAssetByKind(t, graph, "url", "https://app.example.com/login").Kind)

	edgeKinds := map[string]bool{}
	for _, edge := range graph.Edges {
		edgeKinds[edge.Kind] = true
	}
	require.True(t, edgeKinds["resolves_to"])
	require.True(t, edgeKinds["cname"])
	require.True(t, edgeKinds["redirects_to"])
	require.True(t, edgeKinds["exposes"])
	require.True(t, edgeKinds["serves"])

	// Re-applying a processed run must not duplicate counters.
	host := mustAssetByKind(t, graph, "host", "example.com")
	before := host.Findings
	require.NoError(t, store.applyRunToGraph(webRun))
	reloaded, err := store.LoadGraph()
	require.NoError(t, err)
	require.Equal(t, before, mustAssetByKind(t, reloaded, "host", "example.com").Findings)

	rebuilt, err := store.RebuildGraph()
	require.NoError(t, err)
	require.Equal(t, len(graph.Assets), len(rebuilt.Assets))
	require.Contains(t, RenderGraphMarkdown(graph, 10), "example.com:22/tcp")
}

func mustAssetByKind(t *testing.T, graph Graph, kind, value string) Asset {
	t.Helper()
	for _, asset := range graph.Assets {
		if asset.Kind == kind && asset.Value == value {
			return asset
		}
	}
	require.Failf(t, "missing asset", "kind=%s value=%s", kind, value)
	return Asset{}
}

func TestCoverageMatrix(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	scope := DefaultScope()
	scope.Targets = []string{"example.com", "*.example.com", "unvisited.example.org"}
	runs := []Run{
		{ID: "run-1", Adapter: "dns", Target: "example.com", Status: RunCompleted, StartedAt: now.Add(-2 * time.Minute), Findings: []Finding{{Title: "a", Severity: SeverityInfo}}},
		{ID: "run-2", Adapter: "web", Target: "https://example.com", Active: true, Status: RunCompleted, StartedAt: now.Add(-time.Minute), Findings: []Finding{{Title: "b", Severity: SeverityHigh}}},
		{ID: "run-3", Adapter: "dns", Target: "api.example.com", Status: RunFailed, Error: "boom", StartedAt: now.Add(-30 * time.Second)},
	}
	report := buildCoverage(runs, scope, []string{"web", "templates", "dns", "nuclei"})
	require.Equal(t, 3, report.TotalRuns)
	require.Equal(t, []string{"unvisited.example.org"}, report.Uncovered)
	require.Len(t, report.Targets, 4, "uncovered scope target is listed as an empty row")
	var apiRow *CoverageRow
	for i := range report.Targets {
		if report.Targets[i].Target == "api.example.com" {
			apiRow = &report.Targets[i]
		}
	}
	require.NotNil(t, apiRow)
	require.Contains(t, apiRow.Missing, "web")
	require.Contains(t, apiRow.Missing, "templates")
	for i := range report.Targets {
		if report.Targets[i].Target == "unvisited.example.org" {
			require.Empty(t, report.Targets[i].Cells)
			require.Contains(t, report.Targets[i].Missing, "web")
		}
	}
	for _, cell := range apiRow.Cells {
		if cell.Adapter == "dns" {
			require.Equal(t, RunFailed, cell.Status)
		}
	}
	md := RenderCoverageMarkdown(report)
	require.Contains(t, md, "unvisited.example.org")
	require.Contains(t, md, "Not yet run (installed)")
}

func TestGraphUpdateAfterNativeRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	scope.AllowActive = true
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	// Add a fake native adapter to test graph refresh without network.
	svc := NewService(root)
	svc.adapters["fake"] = fakeNativeAdapter{result: Result{
		Findings: []Finding{{ID: "F-1", Title: "Fake web finding", Severity: SeverityLow, Template: "fake:one", MatchedAt: "https://example.com/path"}},
		Evidence: []Evidence{{ID: "E-1", Source: "fake", Excerpt: "demo"}},
	}}
	svc.order = append(svc.order, "fake")
	run, err := svc.Run(context.Background(), Request{Adapter: "fake", Target: "example.com", Active: true})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, run.Status)
	graph, err := store.LoadGraph()
	require.NoError(t, err)
	require.NotEmpty(t, graph.Assets)
	found := false
	for _, asset := range graph.Assets {
		if asset.Kind == "url" && asset.Value == "https://example.com/path" {
			found = true
		}
	}
	require.True(t, found)
}

type fakeNativeAdapter struct {
	result Result
	err    error
}

func (f fakeNativeAdapter) Info() ToolInfo {
	return ToolInfo{ID: "fake", Name: "Fake", Description: "fake", Category: "test", Binary: "built-in", Active: true, Native: true}
}
func (f fakeNativeAdapter) SupportsRequestHeaders() bool                { return false }
func (f fakeNativeAdapter) BuildArgs(Request, string) ([]string, error) { return nil, nil }
func (f fakeNativeAdapter) Parse(context.Context, Request, string, []byte, []byte) (Result, error) {
	return Result{}, nil
}
func (f fakeNativeAdapter) Execute(context.Context, Request, func(string) error) (Result, error) {
	return f.result, f.err
}
