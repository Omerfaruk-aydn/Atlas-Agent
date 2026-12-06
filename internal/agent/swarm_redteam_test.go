package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/stretchr/testify/require"
)

func TestSwarmRedTeamConfigDefaults(t *testing.T) {
	t.Parallel()

	var zero config.SwarmRedTeamOptions
	require.False(t, zero.Enabled)
	require.Equal(t, 2, zero.EffectiveMaxRounds())
	require.Equal(t, []string{"mutation", "fuzz", "adversarial"}, zero.EffectiveTechniques())

	custom := config.SwarmRedTeamOptions{
		Enabled:    true,
		Model:      "large",
		MaxRounds:  4,
		Techniques: []string{" Fuzz ", "ADVERSARIAL", "fuzz", "unknown"},
	}
	require.Equal(t, 4, custom.EffectiveMaxRounds())
	require.Equal(t, []string{"fuzz", "adversarial"}, custom.EffectiveTechniques())

	// Negative max_rounds falls back to default; all-unknown techniques fall back to all.
	fallback := config.SwarmRedTeamOptions{MaxRounds: -3, Techniques: []string{"bogus"}}
	require.Equal(t, 2, fallback.EffectiveMaxRounds())
	require.Equal(t, []string{"mutation", "fuzz", "adversarial"}, fallback.EffectiveTechniques())

	// JSON round-trip on SwarmOptions.
	raw := `{"worker_model":"small","red_team":{"enabled":true,"model":"large","max_rounds":3,"techniques":["mutation"]}}`
	var opts config.SwarmOptions
	require.NoError(t, json.Unmarshal([]byte(raw), &opts))
	require.True(t, opts.RedTeam.Enabled)
	require.Equal(t, "large", opts.RedTeam.Model)
	require.Equal(t, 3, opts.RedTeam.MaxRounds)
	require.Equal(t, []string{"mutation"}, opts.RedTeam.Techniques)
}

func TestSwarmRedTeamWorkerKind(t *testing.T) {
	t.Parallel()

	require.Equal(t, "author", swarmWorkerKind(AgentParams{}))
	require.Equal(t, "verifier", swarmWorkerKind(AgentParams{QualityOnly: true}))
	require.Equal(t, "red", swarmWorkerKind(AgentParams{RedTeam: true}))
	// QualityOnly takes precedence if both are inspected directly.
	require.Equal(t, "verifier", swarmWorkerKind(AgentParams{QualityOnly: true, RedTeam: true}))
}

func TestIsAllowedRedTeamPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := filepath.Join(filepath.Dir(root), "outside_test.go")

	cases := []struct {
		name    string
		target  string
		allowed bool
	}{
		// Go
		{name: "go unit test", target: "internal/agent/swarm_redteam_test.go", allowed: true},
		{name: "go testdata fixture", target: "pkg/parser/testdata/fuzz/FuzzParse/seed1", allowed: true},
		{name: "go product file", target: "internal/agent/swarm.go", allowed: false},
		{name: "go bare suffix", target: "_test.go", allowed: false},

		// JS/TS
		{name: "ts test", target: "web/src/app.test.ts", allowed: true},
		{name: "tsx spec", target: "web/src/button.spec.tsx", allowed: true},
		{name: "js test", target: "lib/util.test.mjs", allowed: true},
		{name: "js __tests__ dir", target: "web/src/__tests__/helper.ts", allowed: true},
		{name: "ts product file", target: "web/src/app.ts", allowed: false},
		{name: "ts bare test ext", target: ".test.ts", allowed: false},

		// Python
		{name: "python test prefix", target: "py/test_auth.py", allowed: true},
		{name: "python test suffix", target: "py/auth_test.py", allowed: true},
		{name: "python tests dir", target: "tests/helpers/factory.py", allowed: true},
		{name: "python product file", target: "py/auth.py", allowed: false},

		// Rust
		{name: "rust tests dir", target: "crates/core/tests/integration.rs", allowed: true},
		{name: "rust product file", target: "crates/core/src/lib.rs", allowed: false},

		// Java/Kotlin
		{name: "java src/test", target: "service/src/test/java/com/acme/FooTest.java", allowed: true},
		{name: "kotlin src/test", target: "src/test/kotlin/AppTest.kt", allowed: true},
		{name: "java src/main", target: "service/src/main/java/com/acme/Foo.java", allowed: false},

		// Fuzz corpora
		{name: "fuzz corpus", target: "fuzz/corpus/target/case1", allowed: true},
		{name: "fuzz product file", target: "fuzz/driver.go", allowed: false},

		// Traversal & escapes
		{name: "parent traversal test", target: "../x_test.go", allowed: false},
		{name: "nested parent traversal", target: "pkg/../../x_test.go", allowed: false},
		{name: "absolute outside workspace", target: outside, allowed: false},
		{name: "absolute inside workspace test", target: filepath.Join(root, "pkg", "a_test.go"), allowed: true},
		{name: "absolute inside workspace product", target: filepath.Join(root, "pkg", "a.go"), allowed: false},
		{name: "git dir refused", target: ".git/tests/evil_test.go", allowed: false},
		{name: "empty path refused", target: "", allowed: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.allowed, isAllowedRedTeamPath(root, tc.target), "target=%q", tc.target)
		})
	}
}

type stubAgentTool struct {
	name  string
	calls atomic.Int32
}

func (s *stubAgentTool) Info() fantasy.ToolInfo                          { return fantasy.ToolInfo{Name: s.name} }
func (s *stubAgentTool) ProviderOptions() fantasy.ProviderOptions        { return nil }
func (s *stubAgentTool) SetProviderOptions(opts fantasy.ProviderOptions) {}
func (s *stubAgentTool) Run(_ context.Context, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
	s.calls.Add(1)
	return fantasy.NewTextResponse("ok"), nil
}

func TestRedTeamToolGuardEnforcesTestOnlyWrites(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	editStub := &stubAgentTool{name: tools.EditToolName}
	writeStub := &stubAgentTool{name: tools.WriteToolName}
	multiStub := &stubAgentTool{name: tools.MultiEditToolName}
	patchStub := &stubAgentTool{name: "apply_patch"}
	bashStub := &stubAgentTool{name: "bash"}

	wrapped := wrapRedTeamTools([]fantasy.AgentTool{editStub, writeStub, multiStub, patchStub, bashStub}, root)
	byName := map[string]fantasy.AgentTool{}
	for _, tool := range wrapped {
		byName[tool.Info().Name] = tool
	}

	// Product edit refused.
	resp, err := byName[tools.EditToolName].Run(t.Context(), fantasy.ToolCall{
		Name:  tools.EditToolName,
		Input: `{"file_path":"internal/pkg/service.go","old_string":"a","new_string":"b"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, editStub.calls.Load())

	// Test edit allowed.
	resp, err = byName[tools.EditToolName].Run(t.Context(), fantasy.ToolCall{
		Name:  tools.EditToolName,
		Input: `{"file_path":"internal/pkg/service_test.go","old_string":"a","new_string":"b"}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, int32(1), editStub.calls.Load())

	// Traversal write refused.
	resp, err = byName[tools.WriteToolName].Run(t.Context(), fantasy.ToolCall{
		Name:  tools.WriteToolName,
		Input: `{"file_path":"../escape_test.go","content":"package p"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, writeStub.calls.Load())

	// Malformed JSON refused (fail-closed).
	resp, err = byName[tools.MultiEditToolName].Run(t.Context(), fantasy.ToolCall{
		Name:  tools.MultiEditToolName,
		Input: `{bad json`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, multiStub.calls.Load())

	// Patch touching one test file and one product file is refused.
	resp, err = byName["apply_patch"].Run(t.Context(), fantasy.ToolCall{
		Name:  "apply_patch",
		Input: `{"patch":"*** Update File: pkg/a_test.go\n*** Update File: pkg/a.go\n"}`,
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, patchStub.calls.Load())

	// Patch touching only test files is allowed.
	resp, err = byName["apply_patch"].Run(t.Context(), fantasy.ToolCall{
		Name:  "apply_patch",
		Input: `{"patch":"*** Add File: pkg/a_test.go\n+package pkg\n"}`,
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, int32(1), patchStub.calls.Load())

	// Non-write tool (bash) passes through unwrapped.
	resp, err = byName["bash"].Run(t.Context(), fantasy.ToolCall{Name: "bash", Input: `{"command":"go test ./..."}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, int32(1), bashStub.calls.Load())
}

func TestSwarmRedTeamSchemaAndParsing(t *testing.T) {
	t.Parallel()

	c := &coordinator{}
	p := &AgentParams{RedTeam: true}
	c.applySwarmResultSchema("s1", p)
	require.Contains(t, p.ResultSchema["properties"], "survived_mutants")
	require.Contains(t, p.ResultSchema["properties"], "findings")

	compiled, err := compileResultSchema(swarmRedTeamSchema())
	require.NoError(t, err)

	validClean := `{"verdict":"clean","findings":[],"survived_mutants":0,"summary":"No bugs found."}`
	_, problems := compiled.check(validClean)
	require.Empty(t, problems)

	validFindings := `{"verdict":"findings","survived_mutants":2,"findings":[` +
		`{"id":"RT-1","technique":"adversarial","severity":"high","file":"pkg/auth.go",` +
		`"test":"pkg/auth_test.go::TestAuthEmptyToken","reproduction":"go test ./pkg -run TestAuthEmptyToken",` +
		`"expected":"returns ErrUnauthorized","actual":"nil error"}]}`
	_, problems = compiled.check(validFindings)
	require.Empty(t, problems)

	for name, bad := range map[string]string{
		"bad verdict":      `{"verdict":"pass","findings":[],"survived_mutants":0}`,
		"bad severity":     `{"verdict":"findings","survived_mutants":0,"findings":[{"id":"RT-1","technique":"fuzz","severity":"blocker","file":"a.go","test":"a_test.go::TestA","reproduction":"go test","expected":"1","actual":"2"}]}`,
		"bad technique":    `{"verdict":"findings","survived_mutants":0,"findings":[{"id":"RT-1","technique":"guess","severity":"low","file":"a.go","test":"a_test.go::TestA","reproduction":"go test","expected":"1","actual":"2"}]}`,
		"negative mutants": `{"verdict":"clean","findings":[],"survived_mutants":-1}`,
		"missing required": `{"verdict":"clean","findings":[]}`,
	} {
		_, problems := compiled.check(bad)
		require.NotEmpty(t, problems, name)
	}

	parsed, ok := parseRedTeamResult("```json\n" + validFindings + "\n```")
	require.True(t, ok)
	require.Equal(t, "findings", parsed.Verdict)
	require.Equal(t, 2, parsed.SurvivedMutants)
	require.Len(t, parsed.Findings, 1)
	require.Equal(t, "RT-1", parsed.Findings[0].ID)

	_, ok = parseRedTeamResult(`{"verdict":"pass"}`)
	require.False(t, ok)
	_, ok = parseRedTeamResult(`not json`)
	require.False(t, ok)

	// backgroundRuns populates Verdict and redTeamRuns for kind "red".
	runs := newBackgroundRuns()
	_, err = runTracked(t.Context(), runs, "s-red", "test: attack", "red", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(validFindings), nil
	})
	require.NoError(t, err)
	workers := runs.workers("s-red")
	require.Len(t, workers, 1)
	require.Equal(t, "red", workers[0].Kind)
	require.Equal(t, "findings", workers[0].Verdict)

	records := runs.redTeamRuns("s-red")
	require.Len(t, records, 1)
	require.Equal(t, "RT-1", records[0].Result.Findings[0].ID)
}

func TestCheckRedTeamTestsPreserved(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}

	write("pkg/auth_test.go", `package pkg

import "testing"

func TestAuthEmpty(t *testing.T) {
	if false {
		t.Fatal("boom")
	}
}

func TestAuthSkipped(t *testing.T) {
	t.Skip("temporarily disabled")
}
`)
	write("web/app.test.ts", `test("handles empty", () => {});
test.skip("skipped case", () => {});
`)
	write("py/test_api.py", `import pytest

def test_ok():
    assert True

@pytest.mark.skip(reason="flaky")
def test_skipped():
    assert False
`)
	write("crates/core/tests/it.rs", `#[test]
fn test_good() {}

#[ignore]
#[test]
fn test_ignored() {}
`)
	write("src/test/java/AppTest.java", `class AppTest {
    @Test
    void testActive() {}

    @Disabled
    @Test
    void testDisabled() {}
}
`)

	// All intact tests pass.
	require.Empty(t, checkRedTeamTestsPreserved(root, []string{
		"pkg/auth_test.go::TestAuthEmpty",
		"web/app.test.ts::handles empty",
		"py/test_api.py::test_ok",
		"crates/core/tests/it.rs::test_good",
		"src/test/java/AppTest.java::testActive",
	}))

	// Deleted / skipped / missing-file / traversal tests are caught.
	violations := checkRedTeamTestsPreserved(root, []string{
		"pkg/auth_test.go::TestAuthSkipped",
		"pkg/auth_test.go::TestDeletedFunc",
		"pkg/missing_test.go::TestGone",
		"web/app.test.ts::skipped case",
		"py/test_api.py::test_skipped",
		"crates/core/tests/it.rs::test_ignored",
		"src/test/java/AppTest.java::testDisabled",
		"../outside_test.go::TestEscape",
	})
	require.Len(t, violations, 8)
	joined := strings.Join(violations, "\n")
	require.Contains(t, joined, "TestAuthSkipped (test skipped)")
	require.Contains(t, joined, "TestDeletedFunc (test deleted)")
	require.Contains(t, joined, "TestGone (file deleted or unreadable)")
	require.Contains(t, joined, "skipped case (test skipped)")
	require.Contains(t, joined, "test_skipped (test skipped)")
	require.Contains(t, joined, "test_ignored (test skipped)")
	require.Contains(t, joined, "testDisabled (test skipped)")
	require.Contains(t, joined, "TestEscape (path outside workspace)")
}

func TestEvaluateSwarmRedTeamAllBranches(t *testing.T) {
	t.Parallel()

	enabled := config.SwarmRedTeamOptions{Enabled: true, MaxRounds: 2}

	// Disabled always passes.
	res := evaluateSwarmRedTeam(verifiedSwarm(), config.SwarmRedTeamOptions{Enabled: false}, nil, "")
	require.True(t, res.Satisfied)
	require.Equal(t, "disabled", res.Reason)

	// Enabled, no authors: passes.
	noAuthors := proto.SwarmStatus{Active: true}
	res = evaluateSwarmRedTeam(noAuthors, enabled, nil, "")
	require.True(t, res.Satisfied)
	require.Equal(t, "no_authors", res.Reason)

	// Enabled, authors done, no red worker: refused.
	res = evaluateSwarmRedTeam(verifiedSwarm(), enabled, nil, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "red_not_run", res.Reason)

	// Enabled, red worker ran BEFORE last author finished: refused.
	earlyRed := verifiedSwarm()
	earlyRed.Workers = append(earlyRed.Workers, proto.SwarmWorker{
		ID: "r0", Kind: "red", State: "done", Verdict: "clean",
		StartedAt: finishTime(12), FinishedAt: finishTime(15),
	})
	res = evaluateSwarmRedTeam(earlyRed, enabled, nil, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "red_not_run", res.Reason)

	// Enabled, red worker still running: refused.
	runningRed := verifiedSwarm()
	runningRed.Workers = append(runningRed.Workers, proto.SwarmWorker{
		ID: "r1", Kind: "red", State: "running", StartedAt: finishTime(21),
	})
	res = evaluateSwarmRedTeam(runningRed, enabled, nil, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "red_running", res.Reason)

	// Enabled, red worker ran after last author with verdict clean: passes.
	cleanRed := verifiedSwarm()
	cleanRed.Workers = append(cleanRed.Workers, proto.SwarmWorker{
		ID: "r1", Kind: "red", State: "done", Verdict: "clean",
		StartedAt: finishTime(21), FinishedAt: finishTime(24),
	})
	res = evaluateSwarmRedTeam(cleanRed, enabled, nil, "")
	require.True(t, res.Satisfied)
	require.Equal(t, "red_clean", res.Reason)

	// Enabled, 1 round with findings (< MaxRounds=2): refused.
	findings1 := verifiedSwarm()
	findings1.Workers = append(findings1.Workers, proto.SwarmWorker{
		ID: "r1", Kind: "red", State: "done", Verdict: "findings",
		StartedAt: finishTime(21), FinishedAt: finishTime(24),
	})
	res = evaluateSwarmRedTeam(findings1, enabled, nil, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "red_findings_unfixed", res.Reason)

	// Enabled, MaxRounds=2 completed with remaining findings RT-1, RT-2:
	// refused when [done] does not list them as open.
	maxed := verifiedSwarm()
	maxed.Workers = append(maxed.Workers,
		proto.SwarmWorker{ID: "r1", Kind: "red", State: "done", Verdict: "findings", StartedAt: finishTime(11), FinishedAt: finishTime(14)},
		proto.SwarmWorker{ID: "r2", Kind: "red", State: "done", Verdict: "findings", StartedAt: finishTime(21), FinishedAt: finishTime(24)},
	)
	runRecords := []redTeamRunRecord{
		{
			WorkerID: "r2",
			Result: redTeamResult{
				Verdict: "findings",
				Findings: []redTeamFinding{
					{ID: "RT-1", Test: "pkg/a_test.go::TestOne"},
					{ID: "RT-2", Test: "pkg/a_test.go::TestTwo"},
				},
			},
		},
	}
	res = evaluateSwarmRedTeam(maxed, enabled, runRecords, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "max_rounds_missing_open_findings", res.Reason)
	require.Contains(t, res.Message, "RT-1")
	require.Contains(t, res.Message, "RT-2")

	// Partial open list (missing RT-2) still refused.
	maxed.Messages[1].Text = "[done] Verified; open: RT-1"
	res = evaluateSwarmRedTeam(maxed, enabled, runRecords, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "max_rounds_missing_open_findings", res.Reason)

	// Full open list in [done] after latest red finishes -> passes!
	maxed.Messages[1].Text = "[done] Verified; open: RT-1, RT-2"
	res = evaluateSwarmRedTeam(maxed, enabled, runRecords, "")
	require.True(t, res.Satisfied)
	require.Equal(t, "max_rounds_open_documented", res.Reason)

	// Deleted red-team test vetoes even a clean red round.
	root := t.TempDir()
	res = evaluateSwarmRedTeam(cleanRed, enabled, runRecords, root)
	require.False(t, res.Satisfied)
	require.Equal(t, "red_tests_tampered", res.Reason)
	require.Contains(t, res.Message, "pkg/a_test.go::TestOne")
}

func TestSwarmCompletionGateWithRedTeamEnabled(t *testing.T) {
	c := newSessionModeCoordinator(t, "")
	c.cfg.Config().Options.Swarm.RedTeam = config.SwarmRedTeamOptions{Enabled: true, MaxRounds: 2}

	status := verifiedSwarm()
	a := &sessionAgent{
		taskContextConfig: c.cfg,
		isSwarm:           func(string) bool { return true },
		swarmStatus:       func(string) proto.SwarmStatus { return status },
	}
	sid := t.Name()

	// Without red run, completion gate sends back twice and marks unresolved on 3rd.
	for range maxSwarmRedTeamSendBacks {
		dec, stop := a.swarmCompletionGate(t.Context(), sid, &evaluatorLedger{})
		require.True(t, stop)
		require.NotEmpty(t, dec.Continue)
		require.Empty(t, dec.Unresolved)
	}
	dec, stop := a.swarmCompletionGate(t.Context(), sid, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, dec.Unresolved)

	// Finish waiver is also refused without red run.
	_, waived := a.swarmFinishWaiver(t.Context(), sid, &evaluatorLedger{})
	require.False(t, waived)

	// Once a clean red worker ran after last author, completion gate waives!
	status.Workers = append(status.Workers, proto.SwarmWorker{
		ID: "r1", Kind: "red", State: "done", Verdict: "clean",
		StartedAt: finishTime(21), FinishedAt: finishTime(24),
	})
	dec, stop = a.swarmCompletionGate(t.Context(), sid, &evaluatorLedger{})
	require.True(t, stop)
	require.Equal(t, reviewWaived, dec.Review)

	// Ablation disables swarm_red_team gate.
	c.cfg.Config().Options.Harness = &config.Harness{DisabledGates: []string{"swarm_red_team"}}
	status = verifiedSwarm()
	dec, stop = a.swarmRedTeamGate(t.Context(), sid+"-ablation", &evaluatorLedger{})
	require.False(t, stop)
	require.Empty(t, dec.Continue)
}

func TestSwarmRedTeamModelChoiceAndFallback(t *testing.T) {
	// Direct model choice precedence: red_team.model -> verifier_model -> specialist's own.
	opts := config.SwarmOptions{
		WorkerModel:   "small",
		VerifierModel: "verify-role",
		RedTeam:       config.SwarmRedTeamOptions{Enabled: true, Model: "red-role"},
	}
	ref, opt, esc := chooseSwarmModelRef(opts, "red", 0)
	require.Equal(t, "red-role", ref)
	require.Equal(t, "swarm.red_team.model", opt)
	require.False(t, esc)

	// Empty red_team.model falls back to verifier_model.
	opts.RedTeam.Model = ""
	ref, opt, esc = chooseSwarmModelRef(opts, "red", 0)
	require.Equal(t, "verify-role", ref)
	require.Equal(t, "swarm.verifier_model", opt)
	require.False(t, esc)

	// Both empty falls back to specialist's own model ("").
	opts.VerifierModel = ""
	ref, _, esc = chooseSwarmModelRef(opts, "red", 0)
	require.Empty(t, ref)
	require.False(t, esc)

	// Escalation applies to red workers after EscalateAfter failures.
	ref, opt, esc = chooseSwarmModelRef(opts, "red", 2)
	require.Equal(t, "large", ref)
	require.Equal(t, "swarm.escalate_model", opt)
	require.True(t, esc)

	// Assignment key keeps red separate from author and verifier.
	authorKey := swarmAssignmentKey(&AgentParams{AgentName: "test", Prompt: "attack"})
	redKey := swarmAssignmentKey(&AgentParams{AgentName: "test", Prompt: "attack", RedTeam: true})
	verifierKey := swarmAssignmentKey(&AgentParams{AgentName: "test", Prompt: "attack", QualityOnly: true})
	require.NotEqual(t, authorKey, redKey)
	require.NotEqual(t, verifierKey, redKey)

	// applySwarmModel refuses unknown red_team.model.
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Options.Swarm = config.SwarmOptions{
		RedTeam: config.SwarmRedTeamOptions{Enabled: true, Model: "ghost"},
	}
	refusal := coord.applySwarmModel(t.Context(), "s-red-refuse", &AgentParams{AgentName: "test", Prompt: "attack", RedTeam: true})
	require.Contains(t, refusal, "swarm.red_team.model")
	require.Contains(t, refusal, `"ghost"`)

	// One-time fallback retry on provider failure works for red workers too.
	f := newSwarmWorkerFixture(t, "red-fallback", failWith(codexError()), succeedWith(`{"verdict":"clean","findings":[],"survived_mutants":0}`))
	f.params.RedTeam = true
	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, int32(1), f.primary.Load())
	require.Equal(t, int32(1), f.backup.Load())
	require.Contains(t, resp.Content, `"verdict":"clean"`)
}

func TestSwarmRedTeamValidationAndPromptBlock(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	ctx := agentToolCallTestContext(t, coord)
	sid := tools.GetSessionFromContext(ctx)

	// Conflict between red_team and quality_only is refused.
	resp, err := coord.runAgentToolCall(ctx, agentToolCallParams{
		discovered:  []*subagents.Subagent{{Name: "test", Description: "d"}},
		agentName:   "test",
		qualityOnly: true,
		redTeam:     true,
		sessionID:   sid,
		prompt:      "attack",
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "cannot both be true")

	// Unnamed red_team call is refused.
	resp, err = coord.runAgentToolCall(ctx, agentToolCallParams{
		discovered: []*subagents.Subagent{{Name: "test", Description: "d"}},
		redTeam:    true,
		sessionID:  sid,
		prompt:     "attack",
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "named specialist")

	// Prompt block appears only when red_team.enabled is true.
	coord.swarms = csync.NewMap[string, *swarmRun]()
	require.NoError(t, coord.StartSwarm(ctx, sid, "ship feature"))
	t.Cleanup(func() { _ = coord.StopSwarm(ctx, sid) })
	require.Empty(t, coord.swarmRedTeamBlock(sid))

	coord.cfg.Config().Options.Swarm.RedTeam = config.SwarmRedTeamOptions{
		Enabled:    true,
		MaxRounds:  3,
		Techniques: []string{"mutation", "fuzz"},
	}
	block := coord.swarmRedTeamBlock(sid)
	require.Contains(t, block, "Red team: ENABLED")
	require.Contains(t, block, "0/3")
	require.Contains(t, block, "mutation, fuzz")
	require.Contains(t, block, "red_team=true")

	// Worker instructions include only enabled techniques.
	instr := redTeamWorkerInstructions(coord.cfg.Config().Options.Swarm.RedTeam)
	require.Contains(t, instr, "NEVER edit product code")
	require.Contains(t, instr, "- mutation:")
	require.Contains(t, instr, "- fuzz:")
	require.NotContains(t, instr, "- adversarial:")
}

func TestSwarmRedTeamSharesBudgetConcurrencyWatchdogAndStop(t *testing.T) {
	coord := newSessionModeCoordinator(t, "")
	coord.swarms = csync.NewMap[string, *swarmRun]()
	ctx := t.Context()
	sid := "swarm-red-controls"
	coord.cfg.Config().Options.Swarm = config.SwarmOptions{
		BudgetUSD:    1.0,
		MaxWorkers:   1,
		StallMinutes: 1,
		RedTeam:      config.SwarmRedTeamOptions{Enabled: true},
	}
	require.NoError(t, coord.StartSwarm(ctx, sid, "test controls"))
	t.Cleanup(func() { _ = coord.StopSwarm(ctx, sid) })

	// 1. Concurrency limit applies to red workers.
	blockCh := make(chan struct{})
	id, err := sharedBackgroundRuns.startNamed(ctx, sid, "test: red attack", func(bg context.Context) (fantasy.ToolResponse, error) {
		select {
		case <-bg.Done():
			return fantasy.ToolResponse{}, bg.Err()
		case <-blockCh:
			return fantasy.NewTextResponse(`{"verdict":"clean","findings":[],"survived_mutants":0}`), nil
		}
	})
	require.NoError(t, err)
	sharedBackgroundRuns.setKind(id, swarmWorkerKindRed)

	refusal := coord.prepareSwarmSpawn(ctx, sid, &AgentParams{
		AgentName:       "test",
		Prompt:          "second red",
		RedTeam:         true,
		RunInBackground: true,
	})
	require.Contains(t, refusal, "worker limit")

	// 2. Watchdog cancels stalled red workers.
	run, ok := sharedBackgroundRuns.get(id, sid)
	require.True(t, ok)
	run.markProgress(time.Now().Add(-5 * time.Minute))
	require.True(t, coord.watchdogTick(sid))
	select {
	case <-run.done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchdog did not cancel stalled red worker")
	}

	// 3. Budget cap refuses new red workers once exhausted.
	recordSessionUsage(sid, "", fantasy.Usage{InputTokens: 100}, 2.0)
	refusal = coord.prepareSwarmSpawn(ctx, sid, &AgentParams{
		AgentName: "test",
		Prompt:    "over budget red",
		RedTeam:   true,
	})
	require.Contains(t, refusal, "budget exhausted")

	// 4. StopSwarm cancels running red workers.
	id2, err := sharedBackgroundRuns.startNamed(ctx, sid, "test: red stop", func(bg context.Context) (fantasy.ToolResponse, error) {
		<-bg.Done()
		return fantasy.ToolResponse{}, bg.Err()
	})
	require.NoError(t, err)
	sharedBackgroundRuns.setKind(id2, swarmWorkerKindRed)
	run2, ok := sharedBackgroundRuns.get(id2, sid)
	require.True(t, ok)
	require.NoError(t, coord.StopSwarm(ctx, sid))
	select {
	case <-run2.done:
	case <-time.After(2 * time.Second):
		t.Fatal("StopSwarm did not cancel running red worker")
	}
	close(blockCh)
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}

func TestProductIntegrityCheckGitRepo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	root := t.TempDir()
	runGit(t, root, "init")
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.log\nbuild/\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "pkg"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "app.go"), []byte("package pkg\nfunc X() int { return 1 }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "del.go"), []byte("package pkg\nfunc Y() int { return 2 }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "app_test.go"), []byte("package pkg\n"), 0o644))
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "init")

	snap, err := snapshotProductCode(t.Context(), root)
	require.NoError(t, err)
	require.True(t, snap.isGit)

	// Allowed changes: editing/adding test files, creating ignored files, and mtime-only touch.
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "app_test.go"), []byte("package pkg\n// updated test\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "new_test.go"), []byte("package pkg\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "ignored.log"), []byte("noise\n"), 0o644))
	future := time.Now().Add(2 * time.Second)
	require.NoError(t, os.Chtimes(filepath.Join(root, "pkg", "app.go"), future, future))

	diff, err := snap.diff(t.Context())
	require.NoError(t, err)
	require.True(t, diff.Empty(), "test files, ignored files, and mtime-only touch must not trigger violation: %+v", diff)

	// Now mutate product code (modify, create, delete) as if via bash.
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "app.go"), []byte("package pkg\nfunc X() int { return 99 }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "pkg", "created.go"), []byte("package pkg\n"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(root, "pkg", "del.go")))

	diff, err = snap.diff(t.Context())
	require.NoError(t, err)
	require.False(t, diff.Empty())
	require.Equal(t, []string{"pkg/created.go"}, diff.Created)
	require.Equal(t, []string{"pkg/app.go"}, diff.Modified)
	require.Equal(t, []string{"pkg/del.go"}, diff.Deleted)

	// Files are NOT auto-reverted.
	data, err := os.ReadFile(filepath.Join(root, "pkg", "app.go"))
	require.NoError(t, err)
	require.Contains(t, string(data), "return 99")

	// Attribution messaging differs when a concurrent non-red worker ran vs did not.
	attrMsg := formatRedTeamIntegrityViolation(diff, true)
	require.Contains(t, attrMsg, redTeamIntegrityViolationHeader)
	require.Contains(t, attrMsg, "attributable to this red-team worker")
	require.Contains(t, attrMsg, "pkg/app.go")
	require.Contains(t, attrMsg, "pkg/created.go")
	require.Contains(t, attrMsg, "pkg/del.go")

	concMsg := formatRedTeamIntegrityViolation(diff, false)
	require.Contains(t, concMsg, "another non-red worker ran concurrently")
}

func TestProductIntegrityCheckNonGitDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.tmp\ncache/\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "cache"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "main.py"), []byte("x = 1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "old.py"), []byte("y = 2\n"), 0o644))

	snap, err := snapshotProductCode(t.Context(), root)
	require.NoError(t, err)
	require.False(t, snap.isGit)

	// Test files and gitignored files do not trigger violations.
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "test_main.py"), []byte("def test_x(): pass\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "scratch.tmp"), []byte("ignored\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cache", "item.bin"), []byte("ignored\n"), 0o644))

	diff, err := snap.diff(t.Context())
	require.NoError(t, err)
	require.True(t, diff.Empty(), "expected empty diff, got %+v", diff)

	// Product changes are detected.
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "main.py"), []byte("x = 42\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "extra.py"), []byte("z = 3\n"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(root, "src", "old.py")))

	diff, err = snap.diff(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"src/extra.py"}, diff.Created)
	require.Equal(t, []string{"src/main.py"}, diff.Modified)
	require.Equal(t, []string{"src/old.py"}, diff.Deleted)
}

func TestRedTeamIntegrityAttributionAndInvalidVerdict(t *testing.T) {
	t.Parallel()

	runs := newBackgroundRuns()
	base := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)
	var tick atomic.Int64
	runs.now = func() time.Time {
		return base.Add(time.Duration(tick.Add(1)) * time.Second)
	}

	// Clean, findings, and integrity-invalidated red workers surface exact Verdict values.
	_, err := runTracked(t.Context(), runs, "s-v", "test: clean", "red", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(`{"verdict":"clean","findings":[],"survived_mutants":0}`), nil
	})
	require.NoError(t, err)
	_, err = runTracked(t.Context(), runs, "s-v", "test: findings", "red", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(`{"verdict":"findings","findings":[{"id":"RT-1","technique":"fuzz","severity":"high","file":"a.go","test":"a_test.go::TestA","reproduction":"go test","expected":"ok","actual":"panic"}],"survived_mutants":0}`), nil
	})
	require.NoError(t, err)
	_, err = runTracked(t.Context(), runs, "s-v", "test: invalid", "red", func(context.Context) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse(`{"verdict":"clean","findings":[],"survived_mutants":0}` + formatRedTeamIntegrityViolation(productIntegrityDiff{Modified: []string{"pkg/a.go"}}, true)), nil
	})
	require.NoError(t, err)

	workers := runs.workers("s-v")
	require.Len(t, workers, 3)
	require.Equal(t, "clean", workers[0].Verdict)
	require.Equal(t, "findings", workers[1].Verdict)
	require.Equal(t, "invalid", workers[2].Verdict)

	// evaluateSwarmRedTeam refuses an invalidated red run even if it claimed "clean"
	// and does not count invalid runs toward max_rounds.
	invalidStatus := verifiedSwarm()
	invalidStatus.Workers = append(invalidStatus.Workers,
		proto.SwarmWorker{ID: "r1", Kind: "red", State: "done", Verdict: "invalid", StartedAt: finishTime(21), FinishedAt: finishTime(22)},
		proto.SwarmWorker{ID: "r2", Kind: "red", State: "done", Verdict: "invalid", StartedAt: finishTime(23), FinishedAt: finishTime(24)},
	)
	res := evaluateSwarmRedTeam(invalidStatus, config.SwarmRedTeamOptions{Enabled: true, MaxRounds: 2}, nil, "")
	require.False(t, res.Satisfied)
	require.Equal(t, "red_invalid", res.Reason)

	// Concurrent non-red worker overlap detection.
	runs2 := newBackgroundRuns()
	t0 := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	runs2.now = func() time.Time { return t0 }
	require.False(t, runs2.hasConcurrentNonRedWorker("s-conc", "r1", t0, t0.Add(10*time.Second)))

	authorDone := make(chan struct{})
	idA, err := runs2.startNamed(t.Context(), "s-conc", "backend: edit", func(context.Context) (fantasy.ToolResponse, error) {
		<-authorDone
		return fantasy.NewTextResponse("done"), nil
	})
	require.NoError(t, err)
	runs2.setKind(idA, "author")
	runs2.now = func() time.Time { return t0.Add(2 * time.Second) }
	require.True(t, runs2.hasConcurrentNonRedWorker("s-conc", "r1", t0.Add(time.Second), t0.Add(5*time.Second)))
	close(authorDone)
}

func TestRedTeamRealBuiltToolListRefusesMutatingTools(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	taskCfg := coord.cfg.Config().Agents[config.AgentTask]
	sub := &subagents.Subagent{Name: "test", Description: "red team specialist"}

	built, err := coord.buildSubagentSessionAgentWith(t.Context(), taskCfg, sub, subagentBuildOpts{swarm: true, redTeam: true})
	require.NoError(t, err)
	sa, ok := built.(*sessionAgent)
	require.True(t, ok)

	realTools := sa.tools.Copy()
	require.NotEmpty(t, realTools)

	builtByName := make(map[string]fantasy.AgentTool, len(realTools))
	for _, tool := range realTools {
		name := tool.Info().Name
		builtByName[name] = tool
		policy := redTeamToolPolicy(name)
		require.NotEqual(t, redTeamToolRefuse, policy, "disallowed tool %q leaked into red worker tool list", name)
		if policy == redTeamToolTestPathsOnly {
			_, isGuarded := tool.(*redTeamToolGuard)
			require.True(t, isGuarded, "write tool %q must be wrapped with redTeamToolGuard", name)
		}
	}

	// Table-driven audit of built-in mutating/non-read-only tools that must be
	// refused for red workers (absent from built tool list AND refused by guard).
	refusedTools := []string{
		tools.DownloadToolName,
		tools.RenameToolName,
		tools.LspRenameFileToolName,
		tools.ReplaceSymbolToolName,
		tools.LSPEditPlanToolName,
		tools.ImageGenerateToolName,
		tools.ImageCompareToolName,
		tools.DesignCanvasToolName,
		tools.PDFRenderToolName,
		"video",
		tools.BlenderToolName,
		tools.TodosToolName,
		tools.GitCommitSplitToolName,
		tools.GitConventionalCommitToolName,
		tools.GitConflictResolverToolName,
		tools.GitBranchesToolName,
		tools.FetchToolName,
		tools.WebFetchToolName,
		tools.WebSearchToolName,
		tools.AgenticFetchToolName,
		tools.AtlasConfigToolName,
		tools.ComputerToolName,
		tools.AndroidToolName,
		tools.BrowserToolName,
		"tool_pipeline",
		"skill_manage",
		"memory",
		"worktree",
	}

	root := t.TempDir()
	for _, name := range refusedTools {
		t.Run("refuse_"+name, func(t *testing.T) {
			require.NotContains(t, builtByName, name, "mutating tool %q must not be present in red worker tool list", name)
			require.Equal(t, redTeamToolRefuse, redTeamToolPolicy(name))
			if name != tools.TodosToolName {
				require.NotEqual(t, permission.CategoryReadOnly, permission.CategoryForTool(name))
			}

			stub := &stubAgentTool{name: name}
			guard := &redTeamToolGuard{inner: stub, workspaceRoot: root}
			resp, runErr := guard.Run(t.Context(), fantasy.ToolCall{Name: name, Input: `{}`})
			require.NoError(t, runErr)
			require.True(t, resp.IsError)
			require.Zero(t, stub.calls.Load())
		})
	}

	// Verify expected allowed tools (bash, read-only tools, guarded edit/write/multiedit).
	for _, allowed := range []string{tools.BashToolName, tools.ViewToolName, tools.LSToolName, tools.GlobToolName, tools.GrepToolName, tools.TeamSendToolName, tools.TeamReadToolName} {
		require.Equal(t, redTeamToolAllow, redTeamToolPolicy(allowed), allowed)
	}
	for _, guarded := range []string{tools.EditToolName, tools.WriteToolName, tools.MultiEditToolName, "patch", "apply_patch"} {
		require.Equal(t, redTeamToolTestPathsOnly, redTeamToolPolicy(guarded), guarded)
	}
}

func TestSwarmRedTeamStateResetOnStartAndStop(t *testing.T) {
	coord := newSessionModeCoordinator(t, "")
	coord.swarms = csync.NewMap[string, *swarmRun]()
	coord.cfg.Config().Options.Swarm.RedTeam = config.SwarmRedTeamOptions{Enabled: true, MaxRounds: 2}

	status := verifiedSwarm()
	a := &sessionAgent{
		taskContextConfig: coord.cfg,
		isSwarm:           func(string) bool { return true },
		swarmStatus:       func(string) proto.SwarmStatus { return status },
	}
	sid := t.Name()

	// Exhaust send-backs in swarm 1.
	for range maxSwarmRedTeamSendBacks {
		dec, stop := a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
		require.True(t, stop)
		require.NotEmpty(t, dec.Continue)
	}
	dec, stop := a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, dec.Unresolved)

	// onSwarmStop clears the send-back counter.
	coord.onSwarmStop(sid)
	dec, stop = a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, dec.Continue)
	require.Empty(t, dec.Unresolved)

	// Exhaust again, then onSwarmStart clears it too.
	_, _ = a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
	dec, _ = a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
	require.NotEmpty(t, dec.Unresolved)

	coord.onSwarmStart(t.Context(), sid)
	dec, stop = a.swarmRedTeamGate(t.Context(), sid, &evaluatorLedger{})
	require.True(t, stop)
	require.NotEmpty(t, dec.Continue)
	require.Empty(t, dec.Unresolved)
}

// The live red/blue run that found this reported Python tests as
// path::Class::method, and the gate took them for deleted tests.
func TestCheckRedTeamTestsPreservedResolvesNestedTestNames(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
	write("tests/test_red.py", "import unittest\n\n\nclass TestSmoke(unittest.TestCase):\n    def test_detects(self):\n        pass\n\n\n@unittest.skip(\"later\")\nclass TestParked(unittest.TestCase):\n    def test_parked(self):\n        pass\n")
	write("pkg/red_test.go", "package pkg\n\nimport \"testing\"\n\nfunc TestSlug(t *testing.T) {\n\tt.Run(\"empty\", func(t *testing.T) {})\n}\n")
	write("web/red.test.ts", "describe('slug', () => {\n  it('keeps ascii', () => {})\n})\n")
	write("src/test/java/RedTest.java", "class RedTest {\n  @Test\n  void keepsAscii() {}\n}\n")

	require.Empty(t, checkRedTeamTestsPreserved(root, []string{
		"tests/test_red.py::TestSmoke::test_detects",
		"tests/test_red.py::TestSmoke.test_detects",
		"tests/test_red.py::test_detects[unicode]",
		"pkg/red_test.go::TestSlug/empty",
		"web/red.test.ts::slug > keeps ascii",
		"src/test/java/RedTest.java::RedTest#keepsAscii",
		"src/test/java/RedTest.java::RedTest.keepsAscii",
	}))

	require.Equal(t, []string{
		"tests/test_red.py::TestGone::test_detects (test deleted)",
		"tests/test_red.py::TestSmoke::test_gone (test deleted)",
		"tests/test_red.py::TestParked::test_parked (test skipped)",
	}, checkRedTeamTestsPreserved(root, []string{
		"tests/test_red.py::TestGone::test_detects",
		"tests/test_red.py::TestSmoke::test_gone",
		"tests/test_red.py::TestParked::test_parked",
	}))
}

func TestSplitRedTeamTestName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ext, name  string
		containers []string
		leaf       string
	}{
		{".py", "TestA::test_b", []string{"TestA"}, "test_b"},
		{".py", "TestA.test_b", []string{"TestA"}, "test_b"},
		{".py", "test_b[case-1]", nil, "test_b"},
		{".go", "TestA/sub case", nil, "TestA"},
		{".rs", "tests::slug::keeps_ascii", []string{"tests", "slug"}, "keeps_ascii"},
		{".ts", "outer > inner > keeps ascii", []string{"outer", "inner"}, "keeps ascii"},
		{".java", "RedTest#keepsAscii", []string{"RedTest"}, "keepsAscii"},
		{".py", "  ", nil, ""},
	}
	for _, tc := range cases {
		containers, leaf := splitRedTeamTestName(tc.ext, tc.name)
		require.Equal(t, tc.containers, containers, tc.name)
		require.Equal(t, tc.leaf, leaf, tc.name)
	}
}
