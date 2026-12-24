package debugops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugger"
	"github.com/stretchr/testify/require"
)

// TestDebugopsHelperProcess is re-executed as a small cross-platform child
// process by command, verification and bisect tests.
func TestDebugopsHelperProcess(t *testing.T) {
	if os.Getenv("ATLAS_DEBUGOPS_HELPER") != "1" {
		return
	}
	mode := os.Getenv("ATLAS_HELPER_MODE")
	switch mode {
	case "bisect":
		data, _ := os.ReadFile(os.Getenv("ATLAS_HELPER_FILE"))
		if strings.Contains(string(data), "bad") {
			os.Exit(1)
		}
		os.Exit(0)
	default:
		fmt.Print(os.Getenv("ATLAS_HELPER_OUTPUT"))
		code, _ := strconv.Atoi(os.Getenv("ATLAS_HELPER_EXIT"))
		os.Exit(code)
	}
}

func helperArgv() []string {
	executable, _ := os.Executable()
	return []string{executable, "-test.run=TestDebugopsHelperProcess", "--"}
}

func helperEnv(mode string, exit int, output string, extra ...string) map[string]string {
	env := map[string]string{
		"ATLAS_DEBUGOPS_HELPER": "1",
		"ATLAS_HELPER_MODE":     mode,
		"ATLAS_HELPER_EXIT":     strconv.Itoa(exit),
		"ATLAS_HELPER_OUTPUT":   output,
	}
	for i := 0; i+1 < len(extra); i += 2 {
		env[extra[i]] = extra[i+1]
	}
	return env
}

func TestParseTraceLanguages(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "server.go"), []byte("package main\n\nfunc handle() {\n\tvar p *int\n\t_ = *p\n}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { handle() }\n"), 0o644))
	rootSlash := filepath.ToSlash(root)
	goTrace := fmt.Sprintf(`panic: runtime error: invalid memory address or nil pointer dereference
[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x48f3f1]

goroutine 1 [running]:
main.handle()
	%s/server.go:5 +0x1f
main.main()
	%s/main.go:3 +0x25
`, rootSlash, rootSlash)
	parsed := ParseTrace(goTrace, "", root)
	require.Equal(t, "go", parsed.Language)
	require.Equal(t, "panic", parsed.Exception)
	require.Contains(t, parsed.Message, "nil pointer dereference")
	require.True(t, parsed.Crash)
	require.GreaterOrEqual(t, len(parsed.Frames), 2)
	require.NotEmpty(t, parsed.Frames)
	require.True(t, parsed.Frames[0].Project, "workspace frame should be marked project")
	require.Equal(t, "server.go", parsed.Frames[0].File)
	require.Equal(t, 5, parsed.Frames[0].Line)
	require.Equal(t, "main.handle()", parsed.Frames[0].Func)

	jsTrace := `TypeError: Cannot read properties of undefined (reading 'name')
    at renderUser (/srv/app/src/user.ts:42:15)
    at async Promise.all (index 0)
    at node:internal/process/task_queues:95:5`
	js := ParseTrace(jsTrace, "typescript", root)
	require.Equal(t, "javascript", js.Language)
	require.Equal(t, "TypeError", js.Exception)
	require.Contains(t, js.Message, "Cannot read properties of undefined")
	require.NotEmpty(t, js.Frames)
	require.Equal(t, "renderUser", js.Frames[0].Func)
	require.Equal(t, 42, js.Frames[0].Line)

	pyTrace := `Traceback (most recent call last):
  File "/srv/app/jobs.py", line 18, in run
    value = payload["id"]
KeyError: 'id'`
	py := ParseTrace(pyTrace, "", root)
	require.Equal(t, "python", py.Language)
	require.Equal(t, "KeyError", py.Exception)
	require.NotEmpty(t, py.Frames)
	require.Equal(t, "run", py.Frames[0].Func)
	require.Equal(t, 18, py.Frames[0].Line)

	javaTrace := `Exception in thread "main" java.lang.NullPointerException: Cannot invoke "String.length()" because "s" is null
	at com.acme.UserService.load(UserService.java:88)
	at com.acme.Main.main(Main.java:12)`
	java := ParseTrace(javaTrace, "", root)
	require.Equal(t, "java", java.Language)
	require.Equal(t, "NullPointerException", java.Exception)
	require.NotEmpty(t, java.Frames)
	require.Equal(t, "com.acme.UserService.load", java.Frames[0].Func)
	require.Equal(t, "UserService.java", java.Frames[0].File)
	require.Equal(t, 88, java.Frames[0].Line)

	rustTrace := `thread 'main' panicked at src/main.rs:10:5:
index out of bounds: the len is 2 but the index is 3`
	rust := ParseTrace(rustTrace, "", root)
	require.Equal(t, "rust", rust.Language)
	require.Equal(t, "panic", rust.Exception)
	require.Contains(t, rust.Message, "index out of bounds")
	require.True(t, rust.Crash)
	require.NotEmpty(t, rust.Frames)

	cTrace := `==1234==ERROR: AddressSanitizer: heap-buffer-overflow on address 0x602000000010
    #0 0x4a1b2c in read_value /srv/app/buf.c:27
    #1 0x4a1d3e in main /srv/app/main.c:12`
	cParsed := ParseTrace(cTrace, "", root)
	require.Equal(t, "c", cParsed.Language)
	require.Contains(t, cParsed.Exception, "AddressSanitizer")
	require.True(t, cParsed.Crash)
	require.NotEmpty(t, cParsed.Frames)
	require.Equal(t, 27, cParsed.Frames[0].Line)

	phpTrace := `PHP Fatal error:  Uncaught TypeError: strlen(): Argument #1 ($string) must be of type string, null given in /srv/app/index.php:21
Stack trace:
#0 /srv/app/lib.php(8): loadUser()
#1 {main}`
	php := ParseTrace(phpTrace, "", root)
	require.Equal(t, "php", php.Language)
	require.Equal(t, "TypeError", php.Exception)
	require.NotEmpty(t, php.Frames)
}

func TestParseTraceRubyPHPRustDeep(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	rootSlash := filepath.ToSlash(root)

	// Ruby 3.4 single-quoted frames with namespace-qualified exception.
	rubyTrace := fmt.Sprintf(`%[1]s/lib/cart.rb:42:in 'Cart#total': undefined method 'price' for nil (NoMethodError)
	from %[1]s/lib/cart.rb:18:in 'block in Cart#checkout'
	from %[1]s/app.rb:9:in '<main>'
`, rootSlash)
	ruby := ParseTrace(rubyTrace, "", root)
	require.Equal(t, "ruby", ruby.Language)
	require.Equal(t, "NoMethodError", ruby.Exception)
	require.Contains(t, ruby.Message, "undefined method 'price' for nil")
	require.GreaterOrEqual(t, len(ruby.Frames), 3)
	require.Equal(t, "Cart#total", ruby.Frames[0].Func)
	require.True(t, ruby.Frames[0].Project)
	require.Equal(t, "lib/cart.rb", ruby.Frames[0].File)
	require.Equal(t, 42, ruby.Frames[0].Line)
	require.Equal(t, "block in Cart#checkout", ruby.Frames[1].Func)

	// Legacy backtick quoting and a SyntaxError location.
	rubyLegacy := ParseTrace("app.rb:12:in `run': boom (RuntimeError)\n\tfrom app.rb:20:in `main'", "", root)
	require.Equal(t, "ruby", rubyLegacy.Language)
	require.Equal(t, "RuntimeError", rubyLegacy.Exception)
	require.Equal(t, "run", rubyLegacy.Frames[0].Func)
	require.Len(t, rubyLegacy.Frames, 2)
	rubySyntax := ParseTrace("app.rb:3: syntax error, unexpected end-of-input (SyntaxError)", "", root)
	require.Equal(t, "ruby", rubySyntax.Language)
	require.Equal(t, "SyntaxError", rubySyntax.Exception)
	require.NotEmpty(t, rubySyntax.Frames)
	require.Equal(t, 3, rubySyntax.Frames[0].Line)
	// Only the latest complete exception block is kept.
	rubyMulti := ParseTrace("a.rb:1:in `one': first (RuntimeError)\n\tfrom a.rb:2:in `go'\nb.rb:5:in `two': second (ArgumentError)\n\tfrom b.rb:6:in `go'", "", root)
	require.Equal(t, "ArgumentError", rubyMulti.Exception)
	require.Equal(t, "second", rubyMulti.Message)
	require.Len(t, rubyMulti.Frames, 2)
	require.Equal(t, "b.rb", rubyMulti.Frames[0].File)

	// PHP with throw location, normalized frame functions and thrown marker.
	phpTrace := fmt.Sprintf(`PHP Fatal error:  Uncaught TypeError: strlen(): Argument #1 ($string) must be of type string, null given in %[1]s/index.php:21
Stack trace:
#0 %[1]s/lib.php(8): App\Loader->loadUser(NULL)
#1 [internal function]: array_map('strlen', Array)
#2 %[1]s/index.php(19): App\Loader::boot()
#3 {main}
  thrown in %[1]s/index.php on line 21
`, rootSlash)
	php := ParseTrace(phpTrace, "", root)
	require.Equal(t, "php", php.Language)
	require.Equal(t, "TypeError", php.Exception)
	require.Contains(t, php.Message, "strlen()")
	require.True(t, php.Crash)
	require.NotEmpty(t, php.Frames)
	require.True(t, php.Frames[0].Project)
	require.Equal(t, "index.php", php.Frames[0].File)
	require.Equal(t, 21, php.Frames[0].Line)
	require.Equal(t, "App\\Loader->loadUser", php.Frames[1].Func)
	require.Equal(t, 8, php.Frames[1].Line)
	require.Equal(t, "array_map", php.Frames[2].Func)
	require.Equal(t, "App\\Loader::boot", php.Frames[3].Func)

	// PHP warning location with "on line" and fatal overriding warning.
	phpWarning := ParseTrace("PHP Warning:  Undefined array key \"id\" in /srv/app/view.php on line 14", "", root)
	require.Equal(t, "php", phpWarning.Language)
	require.Equal(t, "Warning", phpWarning.Exception)
	require.Contains(t, phpWarning.Message, "Undefined array key")
	require.NotEmpty(t, phpWarning.Frames)
	require.Equal(t, "/srv/app/view.php", phpWarning.Frames[0].File)
	require.Equal(t, 14, phpWarning.Frames[0].Line)
	require.False(t, phpWarning.Crash)
	phpMixed := ParseTrace("PHP Warning:  Undefined array key \"id\" in /srv/app/view.php on line 14\nPHP Parse error:  syntax error, unexpected token \";\" in /srv/app/view.php on line 22", "", root)
	require.Equal(t, "ParseError", phpMixed.Exception)
	require.True(t, phpMixed.Crash)
	require.Equal(t, 22, phpMixed.Frames[0].Line)

	// Rust old panic format must not fold the message into the file path,
	// and legacy symbol hashes are stripped for comparison stability.
	rustOld := fmt.Sprintf(`thread 'worker' panicked at 'index out of bounds: the len is 2 but the index is 3', %[1]s/src/lib.rs:10:5
stack backtrace:
   0: std::panicking::begin_panic
             at /rustc/abc/library/std/src/panicking.rs:665:5
   1: mycrate::queue::pop::h1a2b3c4d5e6f7089
             at %[1]s/src/lib.rs:10:5
   2: mycrate::worker
             at %[1]s/src/worker.rs:42:9
note: run with `+"`RUST_BACKTRACE=1`"+` environment variable to display a backtrace
`, rootSlash)
	rust := ParseTrace(rustOld, "", root)
	require.Equal(t, "rust", rust.Language)
	require.Equal(t, "panic", rust.Exception)
	require.Contains(t, rust.Message, "index out of bounds")
	require.True(t, rust.Crash)
	require.GreaterOrEqual(t, len(rust.Frames), 4)
	require.Equal(t, "panic", rust.Frames[0].Func)
	require.Equal(t, "src/lib.rs", rust.Frames[0].File)
	require.Equal(t, 10, rust.Frames[0].Line)
	require.Equal(t, "mycrate::queue::pop", rust.Frames[2].Func, "legacy hash must be stripped")
	require.True(t, rust.Frames[2].Project)
	require.Equal(t, "src/lib.rs", rust.Frames[2].File)
	require.Equal(t, "mycrate::worker", rust.Frames[3].Func)
	require.Equal(t, 42, rust.Frames[3].Line)

	// New Rust panic with blank line before message and an inline message.
	rustNew := ParseTrace("thread 'main' panicked at src/main.rs:7:9:\n\nassertion `left == right` failed\nnote: run with `RUST_BACKTRACE=1`", "", root)
	require.Equal(t, "rust", rustNew.Language)
	require.Contains(t, rustNew.Message, "assertion")
	rustInline := ParseTrace("thread 'main' panicked at src/main.rs:7:9: explicit panic", "", root)
	require.Equal(t, "rust", rustInline.Language)
	require.Equal(t, "explicit panic", rustInline.Message)
	require.Equal(t, "src/main.rs", rustInline.Frames[0].File)
	require.Equal(t, 7, rustInline.Frames[0].Line)

	// Signals pick up language-specific null dereference wording.
	require.Equal(t, "nil-deref", Analyze(root, "ruby", rubyTrace).Category)
	require.Equal(t, "nil-deref", Analyze(root, "php", "PHP Fatal error:  Uncaught Error: Call to a member function getName() on null in /srv/app/user.php:9").Category)
	require.Equal(t, "nil-deref", Analyze(root, "php", phpTrace).Category)
	require.Equal(t, "nil-deref", Analyze(root, "rust", "thread 'main' panicked at src/main.rs:4:5:\ncalled `Option::unwrap()` on a `None` value").Category)
}

func TestSignatureStabilityAndDifference(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first := `panic: runtime error: invalid memory address or nil pointer dereference
goroutine 1 [running]:
main.run()
	/old/path/app.go:42 +0x1f`
	second := `panic: runtime error: invalid memory address or nil pointer dereference
goroutine 7 [running]:
main.run()
	/new/place/app.go:99 +0x2b`
	a1 := Analyze(root, "go", first)
	a2 := Analyze(root, "go", second)
	require.NotEmpty(t, a1.Signature)
	require.True(t, strings.HasPrefix(a1.Signature, "B-"))
	require.Equal(t, a1.Signature, a2.Signature, "line numbers, goroutine ids and addresses must not change the signature")

	other := Analyze(root, "go", `panic: runtime error: index out of range [3] with length 2
goroutine 1 [running]:
main.run()
	/old/path/app.go:42 +0x1f`)
	require.NotEqual(t, a1.Signature, other.Signature)

	titleSig := SignatureForCase(root, "go", "", "Login button does nothing", "web")
	require.Equal(t, titleSig, SignatureForCase(root, "go", "", "  login button DOES nothing ", "web"))
	require.NotEqual(t, titleSig, SignatureForCase(root, "go", "", "Logout crashes", "web"))
}

func TestAnalyzeSignalsHypothesesAndSourceContext(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "internal", "api"), 0o755))
	source := "package api\n\nfunc Load(id string) int {\n\tvar user *User\n\treturn user.ID\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "internal", "api", "load.go"), []byte(source), 0o644))
	text := fmt.Sprintf(`panic: runtime error: invalid memory address or nil pointer dereference
goroutine 1 [running]:
api.Load(...)
	%s/internal/api/load.go:5 +0x12
main.main()
	%s/main.go:10 +0x20
`, filepath.ToSlash(root), filepath.ToSlash(root))
	analysis := Analyze(root, "", text)
	require.Equal(t, "go", analysis.Language)
	require.Equal(t, "nil-deref", analysis.Category)
	require.NotEmpty(t, analysis.Signals)
	require.Equal(t, "nil-deref", analysis.Signals[0].Category)
	require.NotEmpty(t, analysis.Suspects)
	require.Equal(t, filepath.ToSlash(filepath.Join("internal", "api", "load.go")), analysis.Suspects[0].File)
	require.NotEmpty(t, analysis.Hypotheses)
	require.NotEmpty(t, analysis.NextSteps)
	require.NotEmpty(t, analysis.SourceContext)
	require.Contains(t, analysis.SourceContext[0].Excerpt, "var user *User")
}

func TestAnalyzeLogsGroupsSignalsAndCorrelations(t *testing.T) {
	t.Parallel()
	logs := `2026-01-02T03:04:05Z INFO server started
2026-01-02T03:04:06Z WARN cache cold
2026-01-02T03:04:10Z ERROR request_id=req-42 dial tcp 10.0.0.5:5432: connect: connection refused
2026-01-02T03:04:11Z ERROR request_id=req-43 dial tcp 10.0.0.5:5432: connect: connection refused
2026-01-02T03:04:12Z ERROR request_id=req-44 context deadline exceeded after 5s
{"level":"fatal","time":"2026-01-02T03:04:13Z","msg":"database is locked","request_id":"req-45"}
`
	analysis := AnalyzeLogs(logs, "")
	require.Equal(t, 6, analysis.Lines)
	require.Equal(t, 3, analysis.Counts["error"])
	require.Equal(t, 1, analysis.Counts["fatal"])
	require.Equal(t, 1, analysis.Counts["warn"])
	require.NotEmpty(t, analysis.Errors)
	require.NotEmpty(t, analysis.Groups)
	require.NotEmpty(t, analysis.Signals)
	require.NotEmpty(t, analysis.Buckets)
	require.NotEmpty(t, analysis.Correlations)
	require.NotEmpty(t, analysis.Signature)
	require.Contains(t, analysis.FirstError, "connection refused")
	require.NotEmpty(t, analysis.Summary)
	foundNetwork := false
	for _, sig := range analysis.Signals {
		if sig.Category == "network" {
			foundNetwork = true
		}
	}
	require.True(t, foundNetwork)
}

func TestRedaction(t *testing.T) {
	t.Parallel()
	input := "\uFEFFAuthorization: Bearer supersecrettoken123\npassword=hunter2\nurl=https://x.test/?token=abc123\nghp_abcdefghijklmnopqrstuvwxyz0123456789\n-----BEGIN RSA PRIVATE KEY-----\nMIIEow==\n-----END RSA PRIVATE KEY-----\nDB_PASSWORD=dbsecret"
	out := Redact(input)
	require.NotContains(t, out, "supersecrettoken123")
	require.NotContains(t, out, "hunter2")
	require.NotContains(t, out, "abc123")
	require.NotContains(t, out, "ghp_abcdefghijklmnopqrstuvwxyz0123456789")
	require.NotContains(t, out, "MIIEow==")
	require.NotContains(t, out, "dbsecret")
	require.Contains(t, out, "[redacted]")
	require.Contains(t, out, "url=")
	require.False(t, strings.HasPrefix(out, "\uFEFF"), "UTF-8 BOM must be stripped")
	bomAnalysis := Analyze("", "go", "\uFEFFpanic: runtime error: invalid memory address or nil pointer dereference\ngoroutine 1 [running]:\nmain.f()\n\t/app/main.go:3 +0x1\n")
	require.Equal(t, "panic", bomAnalysis.Exception)
	require.Equal(t, "nil-deref", bomAnalysis.Category)
}

func TestCaseWorkflowEvidenceHypothesesAndRootCause(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	svc := NewService(root)
	c, err := svc.CreateCase(CaseInput{
		Title:    "Nil dereference in load",
		Summary:  "Handler panics on missing user.",
		Severity: "high",
		Language: "go",
		Error:    "panic: runtime error: invalid memory address or nil pointer dereference",
		Tags:     []string{"api", "API", "regression"},
	})
	require.NoError(t, err)
	require.True(t, ValidCaseID(c.ID))
	require.True(t, strings.HasPrefix(c.Signature, "B-"))
	require.Equal(t, SeverityHigh, c.Severity)
	require.Equal(t, []string{"api", "regression"}, c.Tags)
	require.FileExists(t, filepath.Join(root, StateDir, "cases", c.ID+".json"))

	// Evidence is hashed, redacted and idempotent.
	_, ev, err := svc.AddEvidence(c.ID, EvidenceInput{Kind: "log", Source: "test", Summary: "Server log", Excerpt: "token=secret123\npanic: boom"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(ev.ID, "E-"))
	require.NotContains(t, ev.Excerpt, "secret123")
	require.Len(t, ev.SHA256, 64)
	updated, ev2, err := svc.AddEvidence(c.ID, EvidenceInput{Kind: "log", Source: "test", Summary: "Server log", Excerpt: "token=secret123\npanic: boom"})
	require.NoError(t, err)
	require.Equal(t, ev.ID, ev2.ID)
	require.Len(t, updated.Evidence, 1)

	// Hypothesis verdicts require evidence for supported/refuted.
	_, h, err := svc.AddHypothesis(c.ID, HypothesisInput{Statement: "user pointer is nil", Prediction: "breakpoint shows nil", TestPlan: "inspect Load"})
	require.NoError(t, err)
	require.Equal(t, "h1", h.ID)
	_, _, err = svc.DecideHypothesis(c.ID, h.ID, HypothesisDecision{Status: "supported", Summary: "no evidence"})
	require.Error(t, err)
	updated, decided, err := svc.DecideHypothesis(c.ID, h.ID, HypothesisDecision{Status: "supported", Summary: "log shows nil", EvidenceIDs: []string{ev.ID}})
	require.NoError(t, err)
	require.Equal(t, HypothesisSupported, decided.Status)
	require.Equal(t, 70, decided.Confidence)
	require.Len(t, updated.Evidence[0].HypothesisIDs, 1)

	// Confirming a root cause without evidence fails; with evidence succeeds.
	_, _, err = svc.SetRootCause(c.ID, RootCauseInput{Summary: "confirmed without evidence", Confirmed: true})
	require.NoError(t, err, "existing case evidence is linked automatically when ids are omitted")
	// Verify explicit unknown id fails.
	_, _, err = svc.SetRootCause(c.ID, RootCauseInput{Summary: "bad", Confirmed: true, EvidenceIDs: []string{"E-nope"}})
	require.Error(t, err)

	updated, rc, err := svc.SetRootCause(c.ID, RootCauseInput{
		Summary: "Load dereferences user before checking the fetch error.", Mechanism: "fetchUser returns nil and error; caller ignores error.",
		Category: "nil-deref", File: "internal/api/load.go", Line: 5, Function: "Load",
		Confirmed: true, EvidenceIDs: []string{ev.ID}, CausalChain: []string{"missing user", "error ignored", "dereference"},
	})
	require.NoError(t, err)
	require.True(t, rc.Confirmed)
	require.Equal(t, CaseRootCause, updated.Status)

	updated, fix, err := svc.SetFix(c.ID, FixInput{Summary: "Check fetch error before dereference", Files: []string{"internal/api/load.go"}, Applied: true, RegressionTest: "TestLoadMissingUser"})
	require.NoError(t, err)
	require.True(t, fix.Applied)
	require.Equal(t, CaseFixProposed, updated.Status)

	_, err = svc.AddNote(c.ID, "Observed only with empty session cookie; token=abc should be redacted.")
	require.NoError(t, err)
	loaded, err := svc.Store().LoadCase(c.ID)
	require.NoError(t, err)
	require.NotContains(t, strings.Join(loaded.Notes, " "), "token=abc")
	require.Contains(t, strings.Join(loaded.Notes, " "), "[redacted]")

	// Duplicate status requires duplicate_of.
	dupStatus := "duplicate"
	_, err = svc.UpdateCase(c.ID, CaseUpdate{Status: &dupStatus})
	require.Error(t, err)
	other, err := svc.CreateCase(CaseInput{Title: "Another case"})
	require.NoError(t, err)
	_, err = svc.UpdateCase(c.ID, CaseUpdate{Status: &dupStatus, DuplicateOf: &other.ID})
	require.NoError(t, err)

	// Report formats render.
	report, err := svc.Report(c.ID, "md")
	require.NoError(t, err)
	require.Contains(t, report, "# Debug case: Nil dereference in load")
	require.Contains(t, report, ev.ID)
	require.Contains(t, report, "Root cause")
	htmlReport, err := svc.Report(c.ID, "html")
	require.NoError(t, err)
	require.Contains(t, htmlReport, "<!doctype html>")
	require.Contains(t, htmlReport, "Nil dereference")
	jsonReport, err := svc.Report(c.ID, "json")
	require.NoError(t, err)
	require.Contains(t, jsonReport, `"signature"`)
	overview, err := svc.Overview()
	require.NoError(t, err)
	require.Equal(t, 2, overview.Total)
	require.Greater(t, overview.ReferenceCount, 10)

	require.NoError(t, svc.DeleteCase(other.ID))
	_, err = svc.Store().LoadCase(other.ID)
	require.Error(t, err)
}

func TestRunAnalyzeReproLogsScanEnvironment(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "app.go"), []byte("package src\nfunc Run() { panic(\"bad state\") }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/app\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "probe.py"), []byte("def f(items=[]):\n    return items\n"), 0o644))
	svc := NewService(root)

	// Analyze auto-creates a case and attaches analysis evidence.
	trace := "panic: bad state\ngoroutine 1 [running]:\nexample/src.Run()\n\t" + filepath.ToSlash(filepath.Join(root, "src", "app.go")) + ":2 +0x10\n"
	outcome, err := svc.Run(context.Background(), RunRequest{Kind: "analyze", Text: trace})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, outcome.Run.Status)
	require.NotEmpty(t, outcome.Run.ID)
	require.NotNil(t, outcome.Run.Analysis)
	require.Equal(t, "go", outcome.Run.Analysis.Language)
	require.Equal(t, "panic", outcome.Run.Analysis.Exception)
	require.NotEmpty(t, outcome.Run.EvidenceIDs)
	require.NotNil(t, outcome.Case)
	require.Len(t, outcome.Case.Runs, 1)
	require.Len(t, outcome.Case.Evidence, 1)
	require.Equal(t, CaseInvestigating, outcome.Case.Status)
	caseID := outcome.Case.ID

	// Repro: matching exit and marker with redaction in stored evidence.
	repro, err := svc.Run(context.Background(), RunRequest{
		Kind: "repro", CaseID: caseID,
		Argv: helperArgv(), Env: helperEnv("", 2, "fatal: boom\ntoken=topsecret\n"),
		ExpectedExit: intPtr(2), FailureMarker: "fatal: boom",
	})
	require.NoError(t, err)
	require.NotNil(t, repro.Run.Reproduced)
	require.True(t, *repro.Run.Reproduced)
	require.Equal(t, 2, *repro.Run.ExitCode)
	require.Contains(t, repro.Run.Summary, "Reproduced")
	require.NotEmpty(t, repro.Run.Artifacts)
	reloaded, err := svc.Store().LoadCase(caseID)
	require.NoError(t, err)
	require.NotContains(t, reloaded.Error+reloaded.Evidence[1].Excerpt, "topsecret")
	require.GreaterOrEqual(t, len(reloaded.Artifacts), 1)

	// Repro not matched when marker is absent.
	notRepro, err := svc.Run(context.Background(), RunRequest{
		Kind: "repro", CaseID: caseID,
		Argv: helperArgv(), Env: helperEnv("", 2, "something else"),
		ExpectedExit: intPtr(2), FailureMarker: "fatal: boom",
	})
	require.NoError(t, err)
	require.False(t, *notRepro.Run.Reproduced)
	require.Contains(t, notRepro.Run.Summary, "Not reproduced")

	// Verify fails while the failure signature still appears, passes after.
	verifyFail, err := svc.Run(context.Background(), RunRequest{
		Kind: "verify", CaseID: caseID,
		Argv: helperArgv(), Env: helperEnv("", 1, "panic: bad state\n"),
	})
	require.NoError(t, err)
	require.Equal(t, VerificationFailed, verifyFail.Run.Verification.Status)
	require.Equal(t, CaseInvestigating, verifyFail.Case.Status)
	verifyPass, err := svc.Run(context.Background(), RunRequest{
		Kind: "verify", CaseID: caseID,
		Argv: helperArgv(), Env: helperEnv("", 0, "ok: all green\n"),
	})
	require.NoError(t, err)
	require.Equal(t, VerificationPassed, verifyPass.Run.Verification.Status)
	require.Equal(t, CaseVerified, verifyPass.Case.Status)
	require.NotEmpty(t, verifyPass.Case.ClosedAt)

	// Log run attaches evidence and creates signature.
	logRun, err := svc.Run(context.Background(), RunRequest{Kind: "logs", Text: "2026-01-01T00:00:00Z ERROR connection refused\n2026-01-01T00:00:01Z ERROR connection refused\n"})
	require.NoError(t, err)
	require.NotNil(t, logRun.Run.Logs)
	require.NotEmpty(t, logRun.Run.EvidenceIDs)
	require.NotNil(t, logRun.Case)

	// Scan produces advisory leads including Python mutable default.
	scanRun, err := svc.Run(context.Background(), RunRequest{Kind: "scan", CaseID: caseID})
	require.NoError(t, err)
	require.NotNil(t, scanRun.Run.Scan)
	require.NotEmpty(t, scanRun.Run.Scan.Findings)
	foundMutable := false
	for _, f := range scanRun.Run.Scan.Findings {
		if f.Rule == "py-mutable-default" {
			foundMutable = true
		}
	}
	require.True(t, foundMutable)

	// Environment snapshot includes go.mod and detected go toolchain.
	envRun, err := svc.Run(context.Background(), RunRequest{Kind: "environment", CaseID: caseID})
	require.NoError(t, err)
	require.NotNil(t, envRun.Run.Env)
	require.Contains(t, envRun.Run.Env.Manifests, "go.mod")

	// Reports include runs.
	report, err := svc.Report(caseID, "md")
	require.NoError(t, err)
	require.Contains(t, report, "Diagnostic runs")
	require.Contains(t, report, "Verification")

	// Delete missing case errors.
	require.NoError(t, svc.DeleteCase(caseID))
	_, err = svc.Run(context.Background(), RunRequest{Kind: "verify", CaseID: caseID, Argv: helperArgv(), Env: helperEnv("", 0, "ok")})
	require.Error(t, err)
}

func TestRunReproAutoCaseAndCommandFailure(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	svc := NewService(root)
	outcome, err := svc.Run(context.Background(), RunRequest{
		Kind: "repro", Argv: helperArgv(), Env: helperEnv("", 1, "panic: kaboom\n"),
	})
	require.NoError(t, err)
	require.True(t, *outcome.Run.Reproduced)
	require.NotNil(t, outcome.Case)
	require.Contains(t, outcome.Case.Title, "Repro:")

	// A command that cannot start becomes a failed diagnostic run, not a crash.
	failed, err := svc.Run(context.Background(), RunRequest{Kind: "command", Argv: []string{"definitely-not-a-real-binary-xyz"}})
	require.NoError(t, err)
	require.Equal(t, RunFailed, failed.Run.Status)
	require.NotEmpty(t, failed.Run.Error)
	require.NotNil(t, failed.Case)

	// Shell form works cross-platform.
	shellCmd := "echo hello-shell"
	if runtime.GOOS == "windows" {
		shellCmd = "echo hello-shell"
	}
	shellOut, err := svc.Run(context.Background(), RunRequest{Kind: "command", CaseID: outcome.Case.ID, Shell: shellCmd})
	require.NoError(t, err)
	require.Equal(t, RunCompleted, shellOut.Run.Status)
	require.Contains(t, shellOut.Run.Output, "hello-shell")

	// Validation errors before running.
	_, err = svc.Run(context.Background(), RunRequest{Kind: "bogus"})
	require.Error(t, err)
	_, err = svc.Run(context.Background(), RunRequest{Kind: "analyze"})
	require.Error(t, err)
	_, err = svc.Run(context.Background(), RunRequest{Kind: "analyze", Text: "x", File: "y"})
	require.Error(t, err)
	_, err = svc.Run(context.Background(), RunRequest{Kind: "git"})
	require.Error(t, err)
	_, err = svc.Run(context.Background(), RunRequest{Kind: "bisect", CaseID: outcome.Case.ID})
	require.Error(t, err)
}

func TestGitSuspectsAndBisect(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, string(out))
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.email", "debug@example.test")
	git("config", "user.name", "Debug Test")
	git("config", "commit.gpgsign", "false")
	appPath := filepath.Join(root, "app.go")
	require.NoError(t, os.WriteFile(appPath, []byte("package main\nfunc Run() int { return 1 }\n"), 0o644))
	git("add", "app.go")
	git("commit", "-q", "-m", "initial working version")
	good := git("rev-parse", "HEAD")
	require.NoError(t, os.WriteFile(filepath.Join(root, "README.md"), []byte("# app\n"), 0o644))
	git("add", "README.md")
	git("commit", "-q", "-m", "docs update")
	require.NoError(t, os.WriteFile(appPath, []byte("package main\n// bad: division by zero\nfunc Run() int { return 0 / 0 }\n"), 0o644))
	git("add", "app.go")
	git("commit", "-q", "-m", "introduce division by zero")
	bad := git("rev-parse", "HEAD")
	head := git("rev-parse", "HEAD")

	svc := NewService(root)
	trace := "panic: runtime error: integer divide by zero\ngoroutine 1 [running]:\nmain.Run()\n\t" + filepath.ToSlash(appPath) + ":2 +0x10\n"
	caseObj, err := svc.CreateCase(CaseInput{Title: "Divide by zero in Run", Language: "go", Error: trace})
	require.NoError(t, err)

	gitOutcome, err := svc.Run(ctx, RunRequest{Kind: "git", CaseID: caseObj.ID})
	require.NoError(t, err)
	require.NotNil(t, gitOutcome.Run.Git)
	require.Contains(t, gitOutcome.Run.Git.Files, "app.go")
	require.NotEmpty(t, gitOutcome.Run.Git.Commits)
	require.NotEmpty(t, gitOutcome.Run.Git.Blames)
	require.Equal(t, shortCommit(bad), gitOutcome.Run.Git.Blames[0].Commit)
	require.Contains(t, gitOutcome.Case.Links.Commits, bad)

	bisectOutcome, err := svc.Run(ctx, RunRequest{
		Kind: "bisect", CaseID: caseObj.ID, Good: good, Bad: bad,
		Argv: helperArgv(),
		Env:  helperEnv("bisect", 0, "", "ATLAS_HELPER_FILE", "app.go"),
	})
	require.NoError(t, err)
	require.NotNil(t, bisectOutcome.Run.Bisect)
	require.Equal(t, bad, bisectOutcome.Run.Bisect.Culprit)
	require.True(t, bisectOutcome.Run.Bisect.ResetDone)
	require.NotEmpty(t, bisectOutcome.Run.Bisect.Steps)
	require.Equal(t, "introduce division by zero", bisectOutcome.Run.Bisect.CulpritSubject)
	require.Contains(t, bisectOutcome.Case.Links.Commits, bad)
	// Bisect reset restores the original HEAD.
	require.Equal(t, head, git("rev-parse", "HEAD"))

	// Bisect refuses a dirty working tree.
	require.NoError(t, os.WriteFile(filepath.Join(root, "dirty.txt"), []byte("x"), 0o644))
	_, err = svc.Run(ctx, RunRequest{
		Kind: "bisect", CaseID: caseObj.ID, Good: good, Bad: bad,
		Argv: helperArgv(), Env: helperEnv("bisect", 0, "", "ATLAS_HELPER_FILE", "app.go"),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "uncommitted changes")
}

func TestDAPImportIntoCase(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	inv := &debugger.Investigation{
		ID:       "dbg-20261220-120000-abcdef",
		Title:    "Nil map write in handler",
		Goal:     "Find why /users panics on first request",
		Language: debugger.KindGo,
		Target:   "go test ./internal/api -run TestUsers",
		Dir:      root,
		Status:   debugger.StatusFinished,
		Hypotheses: []*debugger.Hypothesis{
			{ID: "h1", Statement: "users map is initialized after the first write", Status: debugger.HypothesisConfirmed, Summary: "Observed nil map at line 12.", Evidence: []string{"o1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339)},
			{ID: "h2", Statement: "handler is called twice", Status: debugger.HypothesisRefuted, Summary: "Single call in trace.", Evidence: []string{"o1"}, CreatedAt: time.Now().UTC().Format(time.RFC3339)},
		},
		Observations: []*debugger.Observation{
			{ID: "o1", Seq: 1, Kind: debugger.ObsHit, Time: time.Now().UTC().Format(time.RFC3339), File: "internal/api/users.go", Line: 12, Func: "createUser", Reason: "breakpoint", HypothesisIDs: []string{"h1", "h2"}, Locals: []debugger.VarRecord{{Name: "token", Value: "token=supersecret"}}},
		},
		Verdict: &debugger.Verdict{Outcome: debugger.OutcomeRootCause, Conclusion: "The users map is nil because newStore returns before initializing it.", Evidence: []string{"o1"}, Time: time.Now().UTC().Format(time.RFC3339)},
	}
	store := debugger.Store{Root: root}
	require.NoError(t, store.Save(inv))

	svc := NewService(root)
	outcome, err := svc.Run(context.Background(), RunRequest{Kind: "dap", InvestigationID: inv.ID})
	require.NoError(t, err)
	require.NotNil(t, outcome.Run.DAP)
	require.Equal(t, inv.ID, outcome.Run.DAP.InvestigationID)
	require.NotEmpty(t, outcome.Run.DAP.EvidenceIDs)
	require.True(t, strings.HasPrefix(outcome.Run.DAP.EvidenceIDs[0], "E-"))
	require.NotNil(t, outcome.Case)
	require.Equal(t, "go", outcome.Case.Language)
	require.Len(t, outcome.Case.Evidence, 1)
	require.NotContains(t, outcome.Case.Evidence[0].Excerpt, "supersecret")
	require.Len(t, outcome.Case.Hypotheses, 2)
	require.Equal(t, HypothesisSupported, outcome.Case.Hypotheses[0].Status)
	require.Equal(t, HypothesisRefuted, outcome.Case.Hypotheses[1].Status)
	require.NotNil(t, outcome.Case.RootCause)
	require.True(t, outcome.Case.RootCause.Confirmed)
	require.Contains(t, outcome.Case.RootCause.Summary, "newStore")
	require.Contains(t, outcome.Case.Links.InvestigationIDs, inv.ID)
	require.Equal(t, CaseRootCause, outcome.Case.Status)

	_, err = svc.Run(context.Background(), RunRequest{Kind: "dap", InvestigationID: "not-valid"})
	require.Error(t, err)
}

func TestScanSkipsCommentsAndOrdersLeads(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n// panic( should be ignored in comments\nfunc f() { panic(\"x\") }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "b.rs"), []byte("fn f(x: Option<i32>) -> i32 { x.unwrap() }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "c.c"), []byte("void f(char *a) { strcpy(dst, a); }\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("items.forEach(async (x) => x)\n"), 0o644))
	result, err := ScanSource(context.Background(), root, nil, "")
	require.NoError(t, err)
	rules := map[string]int{}
	for _, f := range result.Findings {
		rules[f.Rule]++
		require.NotEqual(t, "node_modules", strings.Split(f.File, "/")[0])
	}
	require.Equal(t, 1, rules["go-panic"])
	require.Equal(t, 1, rules["rust-unwrap"])
	require.Equal(t, 1, rules["c-unsafe-string"])
	require.Equal(t, 0, rules["js-async-foreach"])
	require.Greater(t, result.FilesScanned, 0)
}

func intPtr(v int) *int { return &v }
