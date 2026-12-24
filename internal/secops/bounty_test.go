package secops

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScopeExclusionsAndProgramImport(t *testing.T) {
	t.Parallel()
	scope := DefaultScope()
	require.NoError(t, scope.Validate())
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	_, err = scope.AddExclude("secret.example.com")
	require.NoError(t, err)
	require.NoError(t, scope.Check("api.example.com"))
	require.ErrorContains(t, scope.Check("secret.example.com"), "explicitly excluded")
	_, err = scope.AddExclude("secret.example.com")
	require.NoError(t, err)
	removed, err := scope.RemoveExclude("secret.example.com")
	require.NoError(t, err)
	require.True(t, removed)
	require.NoError(t, scope.Check("secret.example.com"))

	imported, err := ParseProgramImport([]byte("*.example.com,api,main API\n!billing.example.com\n# comment\n"), "scope.txt")
	require.NoError(t, err)
	require.Equal(t, "lines", imported.Format)
	require.Len(t, imported.Program.InScope, 1)
	require.Equal(t, "*.example.com", imported.Program.InScope[0].Target)
	require.Equal(t, "api", imported.Program.InScope[0].Type)
	require.Equal(t, "main API", imported.Program.InScope[0].Note)
	require.Equal(t, []string{"billing.example.com"}, imported.Program.OutOfScope)

	structured, err := ParseProgramImport([]byte(`{
  "name": "Acme Bounty",
  "platform": "hackerone",
  "handle": "acme",
  "url": "https://hackerone.com/acme",
  "rate_limit": 7,
  "in_scope": ["acme.example", {"target": "api.acme.example", "type": "api", "note": "v2"}],
  "out_of_scope": ["legacy.acme.example"]
}`), "program.json")
	require.NoError(t, err)
	require.Equal(t, "structured", structured.Format)
	program := structured.Program
	require.Equal(t, "Acme Bounty", program.Name)
	require.Equal(t, 7, program.RateLimit)
	require.Len(t, program.InScope, 2)
	require.Equal(t, "api", program.InScope[1].Type)

	root := t.TempDir()
	store := NewStore(root)
	scope = DefaultScope()
	scope.AllowActive = true
	scope.Note = "engagement-42"
	require.NoError(t, store.SaveScope(scope))
	require.NoError(t, store.SaveProgram(program))
	loaded, err := store.LoadProgram()
	require.NoError(t, err)
	require.Equal(t, "Acme Bounty", loaded.Name)
	synced := ApplyProgramToScope(scope, loaded)
	require.Equal(t, []string{"acme.example", "api.acme.example"}, synced.Targets)
	require.Equal(t, []string{"legacy.acme.example"}, synced.Exclude)
	require.True(t, synced.AllowActive)
	require.Equal(t, "engagement-42", synced.Note)
	require.Equal(t, 7, synced.RateLimit)
	require.NoError(t, synced.Validate())
	require.Error(t, synced.Check("legacy.acme.example"))
	require.NoError(t, synced.Check("api.acme.example"))

	_, err = ParseProgramImport([]byte("!only-out-of-scope.example\n"), "scope.txt")
	require.NoError(t, err)
	_, err = ParseProgramImport([]byte(`{"in_scope": ["bad target with spaces"]}`), "bad.json")
	require.Error(t, err)
}

func TestTriageValidationRetestAndBountyReport(t *testing.T) {
	t.Parallel()
	var expose atomic.Bool
	expose.Store(true)
	mux := http.NewServeMux()
	mux.HandleFunc("/.env", func(w http.ResponseWriter, r *http.Request) {
		if !expose.Load() {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("APP_KEY=base64:abc\nDB_PASSWORD=supersecret\n"))
	})
	mux.HandleFunc("/ssrf", func(w http.ResponseWriter, r *http.Request) {
		if target := r.URL.Query().Get("url"); target != "" {
			if parsed, err := url.Parse(target); err == nil && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost") {
				if resp, getErr := http.Get(target); getErr == nil {
					_ = resp.Body.Close()
				}
			}
		}
		_, _ = w.Write([]byte("fetched"))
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

	// A template finding is confirmed automatically when its native matcher
	// still matches on replay.
	run, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"exposed-env"}})
	require.NoError(t, err)
	require.Len(t, run.Findings, 1)
	finding := run.Findings[0]
	key := FindingKey(run.Target, finding)

	outcome, err := svc.ValidateFinding(context.Background(), ValidateRequest{RunID: run.ID, FindingID: finding.ID, Kind: "auto", Note: "still exposed"})
	require.NoError(t, err)
	require.Equal(t, ValidationConfirmed, outcome.Validation.Status, outcome.Validation.Summary)
	require.Equal(t, StatusConfirmed, outcome.FindingStatus)
	require.Equal(t, TriageConfirmed, outcome.Triage.Status)
	require.Len(t, outcome.Validation.SHA256, 64)
	require.Contains(t, outcome.Validation.Summary, "still exposed")

	impact := "Any visitor can read database credentials and signing keys from the public /.env file."
	steps := "1. GET /.env\n2. Observe APP_KEY and DB_PASSWORD."
	notes := "internal-only note"
	record, err := svc.UpdateTriage(context.Background(), TriageUpdate{
		Key: key, CVSS: "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H",
		Impact: &impact, Steps: &steps, Notes: &notes, CWE: []string{"cwe-538"},
	})
	require.NoError(t, err)
	require.InDelta(t, 9.8, record.CVSSScore, 0.001)
	require.Equal(t, "Critical", record.CVSSRating)
	require.Equal(t, SeverityCritical, record.Severity)
	require.Equal(t, []string{"CWE-538"}, record.CWE)
	require.Len(t, record.Validations, 1)

	reloaded, err := store.LoadRun(run.ID)
	require.NoError(t, err)
	require.Equal(t, StatusConfirmed, reloaded.Findings[0].Status)
	require.Len(t, reloaded.Evidence, 2, "validation evidence must be appended to the run")

	records, err := store.LoadTriage()
	require.NoError(t, err)
	program := Program{Name: "Acme Bounty", Platform: "hackerone", Handle: "acme", URL: "https://hackerone.com/acme"}
	markdown := RenderBountyMarkdown(reloaded, program, records)
	require.Contains(t, markdown, "# Acme Bounty")
	require.Contains(t, markdown, "### 1. [CRITICAL]")
	require.Contains(t, markdown, "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H")
	require.Contains(t, markdown, "9.8 (Critical)")
	require.Contains(t, markdown, impact)
	require.Contains(t, markdown, steps)
	require.Contains(t, markdown, "Evidence E-")
	require.Contains(t, markdown, "Validation History")
	require.NotContains(t, markdown, "supersecret")
	htmlReport, err := RenderBountyHTML(reloaded, program, records)
	require.NoError(t, err)
	require.Contains(t, htmlReport, "<h1>Acme Bounty</h1>")

	// An explicit request expectation confirms, and a failing expectation
	// refutes and rejects the finding.
	confirmed, err := svc.ValidateFinding(context.Background(), ValidateRequest{
		RunID: run.ID, FindingID: finding.ID, Kind: "request", Method: "POST",
		URL: server.URL + "/.env", Body: "probe=1", ExpectStatus: []int{200}, BodyContains: []string{"APP_KEY="}, BodyNotContains: []string{"not-present-marker"},
	})
	require.NoError(t, err)
	require.Equal(t, ValidationConfirmed, confirmed.Validation.Status, confirmed.Validation.Summary)

	expose.Store(false)
	refuted, err := svc.ValidateFinding(context.Background(), ValidateRequest{
		RunID: run.ID, FindingID: finding.ID, Kind: "request", URL: server.URL + "/.env", ExpectStatus: []int{200},
	})
	require.NoError(t, err)
	require.Equal(t, ValidationRefuted, refuted.Validation.Status)
	require.Equal(t, TriageRejected, refuted.Triage.Status)
	require.Equal(t, StatusRejected, refuted.FindingStatus)
	// Rejected findings disappear from the submission report.
	records, err = store.LoadTriage()
	require.NoError(t, err)
	afterReject := RenderBountyMarkdown(reloaded, program, records)
	require.Contains(t, afterReject, "No findings are ready for submission")

	// OOB validation: the target fetches the callback URL, confirming blind
	// SSRF without relying on the response body.
	oobDir := StateDirFor(root) + "/templates"
	require.NoError(t, writeTemplateFile(oobDir, "oob-check.yaml", `id: oob-check
info:
  name: SSRF endpoint responds
  severity: medium
http:
  - method: GET
    path: ["{{BaseURL}}/ssrf"]
    matchers:
      - type: status
        status: [200]
`))
	oobRun, err := svc.Run(context.Background(), Request{Adapter: "templates", Target: server.URL, Active: true, Templates: []string{"oob-check"}})
	require.NoError(t, err)
	require.Len(t, oobRun.Findings, 1)
	oobOutcome, err := svc.ValidateFinding(context.Background(), ValidateRequest{
		RunID: oobRun.ID, FindingID: oobRun.Findings[0].ID, Kind: "oob", Method: "GET",
		URL: server.URL + "/ssrf?url={{CallbackURL}}", WaitMS: 1500, Note: "blind SSRF proof",
	})
	require.NoError(t, err)
	require.Equal(t, ValidationConfirmed, oobOutcome.Validation.Status, oobOutcome.Validation.Summary)
	require.Contains(t, oobOutcome.Validation.Summary, "callback")

	// Retest: with the route still missing, the confirmed exposure is marked
	// fixed and the triage record records the resolving run.
	fixedRecord, err := svc.UpdateTriage(context.Background(), TriageUpdate{Key: key, Status: "confirmed"})
	require.NoError(t, err)
	require.Equal(t, TriageConfirmed, fixedRecord.Status)
	retest, err := svc.Retest(context.Background(), RetestRequest{RunID: run.ID})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, retest.Status)
	require.Len(t, retest.Resolved, 1)
	require.Empty(t, retest.StillPresent)
	records, err = store.LoadTriage()
	require.NoError(t, err)
	require.Equal(t, TriageFixed, records[key].Status)
	require.Equal(t, retest.NewRunID, records[key].ResolvedRunID)
	require.Contains(t, RenderRetestMarkdown(retest), "Resolved (no longer observed)")

	// Out-of-scope validation URLs are refused before any request is sent.
	_, err = svc.ValidateFinding(context.Background(), ValidateRequest{RunID: run.ID, Key: key, Kind: "request", URL: "https://example.org/", ExpectStatus: []int{200}})
	require.ErrorIs(t, err, ErrOutOfScope)
}

func writeTemplateFile(dir, name, content string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
}

func TestValidationRequiresActiveScope(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	scope := DefaultScope()
	_, err := scope.Add("example.com")
	require.NoError(t, err)
	require.NoError(t, store.SaveScope(scope))
	svc := NewService(root)
	// Prepare a fake run directly so validation reaches the scope check.
	run := Run{
		ID: "run-test-1", Adapter: "templates", Target: "https://example.com", Active: true, Status: RunCompleted,
		Findings: []Finding{{ID: "F-1", Title: "Debug panel", Severity: SeverityHigh, Status: StatusUnconfirmed, Tool: "templates", Target: "https://example.com", MatchedAt: "https://example.com/debug"}},
	}
	require.NoError(t, store.SaveRun(run))
	_, err = svc.ValidateFinding(context.Background(), ValidateRequest{RunID: run.ID, FindingID: "F-1", Kind: "request", ExpectStatus: []int{200}})
	require.ErrorIs(t, err, ErrInvalidRun)
	require.Contains(t, err.Error(), "allow_active")
}

func TestInvalidTriageAndCVSSAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store := NewStore(root)
	run := Run{
		ID: "run-test-2", Adapter: "web", Target: "https://example.com", Status: RunCompleted,
		Findings: []Finding{{ID: "F-1", Title: "Missing header", Severity: SeverityLow, Status: StatusUnconfirmed, Tool: "web", Target: "https://example.com", MatchedAt: "https://example.com"}},
	}
	require.NoError(t, store.SaveRun(run))
	svc := NewService(root)
	_, err := svc.UpdateTriage(context.Background(), TriageUpdate{RunID: run.ID, FindingID: "F-1", CVSS: "CVSS:3.1/AV:N/AC:L"})
	require.Error(t, err)
	_, err = svc.UpdateTriage(context.Background(), TriageUpdate{RunID: run.ID, FindingID: "F-1", Status: "maybe"})
	require.Error(t, err)
	_, err = svc.UpdateTriage(context.Background(), TriageUpdate{RunID: run.ID, FindingID: "missing", Status: "confirmed"})
	require.ErrorContains(t, err, "not found")
	note := strings.Repeat("x", 5000)
	_, err = svc.UpdateTriage(context.Background(), TriageUpdate{RunID: run.ID, FindingID: "F-1", Notes: &note})
	require.Error(t, err)
	record, err := svc.UpdateTriage(context.Background(), TriageUpdate{RunID: run.ID, FindingID: "F-1", Status: "duplicate", DuplicateOf: stringPtr("#123")})
	require.NoError(t, err)
	require.Equal(t, TriageDuplicate, record.Status)
	require.Equal(t, "#123", record.DuplicateOf)
	require.Equal(t, StatusRejected, mustLoadRun(t, store, run.ID).Findings[0].Status)
	formatted := fmt.Sprintf("%v", record.Key)
	require.True(t, strings.HasPrefix(formatted, "K-"))
}

func stringPtr(value string) *string { return &value }

func mustLoadRun(t *testing.T, store *Store, id string) Run {
	t.Helper()
	run, err := store.LoadRun(id)
	require.NoError(t, err)
	return run
}
