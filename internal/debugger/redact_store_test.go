package debugger

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
)

func TestRedactorVariableNames(t *testing.T) {
	t.Parallel()
	r := Redactor{SessionID: "s"}
	require.Equal(t, Redacted, r.Variable("password", "hunter2"))
	require.Equal(t, Redacted, r.Variable("apiKey", `"abc123"`))
	require.Equal(t, Redacted, r.Variable("authToken", "xyz"))
	require.Equal(t, Redacted, r.Variable("DB_PASSWORD", "p"))
	// Facts about emptiness stay visible.
	require.Equal(t, "nil", r.Variable("token", "nil"))
	require.Equal(t, `""`, r.Variable("password", `""`))
	require.Equal(t, "false", r.Variable("authorized", "false"))
	// A counter named after a token is not a secret, a numeric PIN is.
	require.Equal(t, "5", r.Variable("tokenCount", "5"))
	require.Equal(t, Redacted, r.Variable("pin", "1234"))
	require.Equal(t, "42", r.Variable("count", "42"))
	require.Equal(t, "localhost", r.Variable("host", "localhost"))
}

func TestRedactorText(t *testing.T) {
	t.Parallel()
	r := Redactor{SessionID: "s"}
	got := r.Text(`main.Config {Host: "localhost", Password: "hunter2", Token: nil}`)
	require.Contains(t, got, "localhost")
	require.NotContains(t, got, "hunter2")
	require.Contains(t, got, "Token: nil")

	got = r.Text("authorization=Bearer-abcdefghijklmnop")
	require.NotContains(t, got, "abcdefghijklmnop")

	token := "ghp_" + "R7kP2mXq9ZvB4nTc8LwYd1JhS5aGe3UoFiNx"
	got = r.Text("pushing with " + token + " now\nsecond line is fine")
	require.NotContains(t, got, token)
	require.Contains(t, got, "second line is fine")

	require.Equal(t, "plain text 42", r.Text("plain text 42"))
	require.Empty(t, r.Text(""))
}

func TestRedactorHonoursVaultSecrets(t *testing.T) {
	session := "vault-" + t.Name()
	secret := "zq-very-unique-registered-secret-9931"
	// The vault has no unregister; the secret is unique to this test.
	require.NoError(t, vault.Register(session, secret))
	got := Redactor{SessionID: session}.Text("value is " + secret + " ok")
	require.NotContains(t, got, secret)
	require.Contains(t, got, "[REDACTED]")
}

func TestSensitiveExpression(t *testing.T) {
	t.Parallel()
	require.True(t, sensitiveExpression("cfg.Password"))
	require.True(t, sensitiveExpression("os.Getenv(\"API_KEY\")"))
	require.False(t, sensitiveExpression("len(items)"))
}

func TestStoreRoundTripListAndIDValidation(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := Store{Root: root}

	older := &Investigation{
		ID: "dbg-20260101-000000-aaaaaa", Title: "older", Status: StatusFinished, Language: KindGo, Target: "go run .", Dir: root,
		Verdict: &Verdict{Outcome: OutcomeRootCause, Conclusion: "c"}, Limits: Limits{}.WithDefaults(),
	}
	require.NoError(t, s.Save(older))
	time.Sleep(1100 * time.Millisecond) // UpdatedAt has second resolution
	newer := &Investigation{ID: "dbg-20260102-000000-bbbbbb", Title: "newer", Status: StatusActive, Language: KindPython, Target: "pytest", Dir: root, Limits: Limits{}.WithDefaults()}
	newer.Hypotheses = []*Hypothesis{{ID: "h1", Statement: "s", Status: HypothesisOpen}}
	newer.Probes = []*Probe{{ID: "p1", Kind: ProbeLogpoint, File: filepath.Join(root, "a.py"), Line: 3, LogMessage: "x={x}", Hits: 2}}
	exit := 1
	newer.ExitCode = &exit
	require.NoError(t, s.Save(newer))

	got, err := s.Load(newer.ID)
	require.NoError(t, err)
	require.Equal(t, newer.Hypotheses, got.Hypotheses)
	require.Equal(t, newer.Probes, got.Probes)
	require.Equal(t, 1, *got.ExitCode)

	list := s.List()
	require.Len(t, list, 2)
	require.Equal(t, "newer", list[0].Title)
	require.Equal(t, OutcomeRootCause, list[1].Outcome)

	require.FileExists(t, filepath.Join(s.Dir(newer.ID), ReportFile))
	report, err := os.ReadFile(filepath.Join(s.Dir(newer.ID), ReportFile))
	require.NoError(t, err)
	require.Contains(t, string(report), "# Debug investigation: newer")

	_, err = s.Load("../../etc/passwd")
	require.ErrorContains(t, err, "invalid investigation id")
	_, err = s.Load("dbg-20260103-000000-cccccc")
	require.ErrorContains(t, err, "not found")
	require.Error(t, s.Save(&Investigation{ID: "../escape"}))

	// A corrupt file is reported, not a crash.
	require.NoError(t, os.WriteFile(filepath.Join(s.Dir(newer.ID), InvestigationFile), []byte("{not json"), 0o644))
	_, err = s.Load(newer.ID)
	require.ErrorContains(t, err, "corrupt")
	require.Len(t, s.List(), 1, "unreadable entries are skipped")
}

func TestNewInvestigationIDIsValid(t *testing.T) {
	t.Parallel()
	require.True(t, ValidID(newInvestigationID(time.Now())))
	require.False(t, ValidID("dbg-1"))
}

func TestRenderReportCoversAllSections(t *testing.T) {
	t.Parallel()
	exit := 2
	inv := &Investigation{
		ID: "dbg-20260101-000000-aaaaaa", Title: "crash", Goal: "why crash", Language: KindGo, Target: "go test ./pkg", Dir: "/work",
		Status: StatusFinished, CreatedAt: "t0", EndedAt: "t1", Limits: Limits{}.WithDefaults(), Steps: 3, ExitCode: &exit,
		Hypotheses: []*Hypothesis{{ID: "h1", Statement: "nil map", Status: HypothesisConfirmed, Summary: "m is nil", Evidence: []string{"o1"}}},
		Probes:     []*Probe{{ID: "p1", HypothesisID: "h1", Kind: ProbeBreakpoint, File: "/work/a.go", Line: 9, Condition: "i > 2", Expressions: []string{"m"}, Hits: 1, Verified: true}},
		Observations: []*Observation{{
			ID: "o1", Kind: ObsHit, ProbeID: "p1", HypothesisIDs: []string{"h1"}, File: "/work/a.go", Line: 9, Func: "f", Reason: "breakpoint",
			Frames: []FrameRecord{{Index: 0, Name: "f", File: "/work/a.go", Line: 9}}, Locals: []VarRecord{{Name: "i", Value: "3", Type: "int"}},
			Values: []ExprRecord{{Expression: "m", Value: "nil", Type: "map[string]int"}, {Expression: "bad", Error: "no symbol"}},
		}},
		Verdict:       &Verdict{Outcome: OutcomeRootCause, Conclusion: "m never initialised", Evidence: []string{"o1"}},
		ProgramOutput: "boom", PriorFixes: []string{"initialise m"}, Notes: []string{"n"},
	}
	md := RenderReport(inv)
	for _, want := range []string{"# Debug investigation: crash", "root cause found", "m never initialised", "h1: nil map [confirmed]", "| p1 | breakpoint | a.go:9 |", "if `i > 2`", "### o1 (hit)", "`m` = `nil` (map[string]int)", "`bad` failed: no symbol", "- i = `3` (int)", "1. ", "initialise m", "Program exit code: 2", "boom"} {
		require.Contains(t, md, want)
	}
}
