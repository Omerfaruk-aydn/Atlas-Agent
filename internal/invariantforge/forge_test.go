package invariantforge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func requireGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not on PATH")
	}
}

func goTestPasses(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "./...")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return string(out)
}

func TestForgeEndToEndRoundTripKillsNewMutants(t *testing.T) {
	requireGo(t)
	root := codecFixture(t)
	before := snapshot(t, root)
	work := t.TempDir()
	f, err := New(Options{Root: root, Functions: []string{"Encode", "Decode"}, WorkDir: work, MaxMutantsPerFunction: 30, Timeout: 4 * time.Minute})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, "validated", rep.Status, "warnings: %v", rep.Warnings)

	enc := funcResult(t, rep, "Encode")
	require.Greater(t, enc.MutantsTotal, 3)
	require.Greater(t, enc.KilledAfter, enc.KilledBefore, "the round-trip property must kill mutants the two example tests miss")
	require.Greater(t, enc.ScoreDelta, 0.0)
	require.NotEmpty(t, enc.TestsAdded)
	var rt InvariantRecord
	for _, inv := range enc.Invariants {
		if inv.Kind == KindRoundTrip {
			rt = inv
		}
	}
	require.Equal(t, StatusKept, rt.Status, "%+v", enc.Invariants)
	require.Greater(t, rep.Summary.ScoreAfter, rep.Summary.ScoreBefore)
	require.Equal(t, enc.KilledAfter, enc.MutantsTotal-len(enc.Survived))

	// The installed file compiles, is marked, sits next to the code, and the
	// whole module is still green.
	file := enc.TestsAdded[0].File
	require.Equal(t, "codec/codec_forge_test.go", file)
	data, err := os.ReadFile(filepath.Join(root, file))
	require.NoError(t, err)
	require.Contains(t, string(data), "Atlas-Forge: "+rep.ID)
	require.Contains(t, string(data), "FuzzForge_")
	goTestPasses(t, root)

	// Nothing but new test files appeared in the project.
	after := snapshot(t, root)
	for name, content := range before {
		require.Equal(t, content, after[name], name)
	}
	for name := range after {
		if _, existed := before[name]; !existed {
			require.True(t, strings.HasSuffix(name, "_forge_test.go"), name)
		}
	}
	entries, err := os.ReadDir(work)
	require.NoError(t, err)
	require.Empty(t, entries, "temporary workspace must be removed")

	// The report is stored and has the documented shape.
	stored, err := LoadReport(root, rep.ID)
	require.NoError(t, err)
	require.Equal(t, rep.Summary, stored.Summary)
	raw, err := os.ReadFile(filepath.Join(root, ".atlas", "invariants", rep.ID, "report.json"))
	require.NoError(t, err)
	var generic map[string]any
	require.NoError(t, json.Unmarshal(raw, &generic))
	fn := generic["functions"].([]any)[0].(map[string]any)
	for _, key := range []string{"invariants", "tests_added", "mutants_total", "killed_before", "killed_after", "survived"} {
		require.Contains(t, fn, key)
	}
	require.FileExists(t, filepath.Join(root, ".atlas", "invariants", rep.ID, "report.md"))
}

func TestForgeNeverOverwritesExistingTestFile(t *testing.T) {
	requireGo(t)
	root := codecFixture(t)
	existing := filepath.Join(root, "codec", "codec_forge_test.go")
	require.NoError(t, os.WriteFile(existing, []byte("package codec\n\n// Mine.\n"), 0o644))
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: t.TempDir(), MaxMutantsPerFunction: 30})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	got, err := os.ReadFile(existing)
	require.NoError(t, err)
	require.Equal(t, "package codec\n\n// Mine.\n", string(got))
	enc := funcResult(t, rep, "Encode")
	require.NotEmpty(t, enc.TestsAdded, "warnings: %v", rep.Warnings)
	require.Equal(t, "codec/codec_forge2_test.go", enc.TestsAdded[0].File)
	goTestPasses(t, root)
}

func TestForgeSortedPropertyOnCorrectSort(t *testing.T) {
	requireGo(t)
	root := sorterFixture(t, sorterSource)
	f, err := New(Options{Root: root, Functions: []string{"SortedCopy"}, WorkDir: t.TempDir(), MaxMutantsPerFunction: 30})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	fn := funcResult(t, rep, "SortedCopy")
	require.Empty(t, rep.Findings)
	require.Greater(t, fn.MutantsTotal, 0)
	require.GreaterOrEqual(t, fn.KilledAfter, fn.KilledBefore)
	sorted := kindsOf(t, rep, "SortedCopy")[KindSorted]
	require.Equal(t, StatusKept, sorted.Status, "%+v / %v", sorted, rep.Warnings)
	require.Greater(t, fn.KilledAfter, fn.KilledBefore)
	goTestPasses(t, root)
}

func TestForgeReportsInjectedSortBugAsFinding(t *testing.T) {
	requireGo(t)
	buggy := strings.Replace(sorterSource, "j > 0 &&", "j > 1 &&", 1)
	require.NotEqual(t, sorterSource, buggy)
	root := sorterFixture(t, buggy)
	f, err := New(Options{Root: root, Functions: []string{"SortedCopy"}, WorkDir: t.TempDir()})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, rep.Findings, "the sortedness property must fail on the buggy sort")
	require.Equal(t, "SortedCopy", rep.Findings[0].Function)
	require.Contains(t, rep.Findings[0].Output, "not sorted")
	sorted := kindsOf(t, rep, "SortedCopy")[KindSorted]
	require.Equal(t, StatusRejected, sorted.Status)
	require.Equal(t, ReasonFailsOnOriginal, sorted.Reason)
	for name, content := range snapshot(t, root) {
		if strings.HasSuffix(name, "_forge_test.go") {
			require.NotContains(t, content, "SortedCopySorted", "a failing property must not be installed")
		}
	}
}

func TestForgeRejectsVacuousAndNonExercisingProposals(t *testing.T) {
	requireGo(t)
	root := sorterFixture(t, sorterSource)
	f, err := New(Options{Root: root, Functions: []string{"SortedCopy"}, WorkDir: t.TempDir(), MaxMutantsPerFunction: 20})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	f.opts.ID = rep.ID
	_, err = f.Generate(context.Background(), []Proposal{
		{Function: "SortedCopy", Name: "AlwaysTrue", Description: "holds for every mutant", Code: `
func TestForgeAlwaysTrue(t *testing.T) {
	defer func() { _ = recover() }()
	got := SortedCopy([]int{3, 1, 2})
	if len(got) < 0 {
		t.Fatal("impossible")
	}
}
`},
		{Function: "SortedCopy", Name: "NoCall", Description: "never calls the function", Code: `
func TestForgeNoCall(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("math")
	}
}
`},
		{Function: "SortedCopy", Name: "Strong", Description: "sorted ascending with duplicates", Code: `
func TestForgeStrong(t *testing.T) {
	in := []int{5, 3, 3, 9, 0, -2, 7, 3}
	got := SortedCopy(in)
	want := []int{-2, 0, 3, 3, 3, 5, 7, 9}
	if len(got) != len(want) {
		t.Fatalf("length %d", len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v", got)
		}
	}
}
`},
		{Function: "SortedCopy", Name: "Bad", Code: `func helper() {}`},
		{Function: "Nope", Name: "Missing", Code: `func TestForgeMissing(t *testing.T) {}`},
	})
	require.NoError(t, err)
	rep, err = f.Validate(context.Background())
	require.NoError(t, err)
	status := map[string]InvariantRecord{}
	for _, inv := range funcResult(t, rep, "SortedCopy").Invariants {
		status[inv.ID] = inv
	}
	require.Equal(t, StatusRejected, status["SortedCopyAlwaysTrueAgent"].Status)
	require.Equal(t, ReasonVacuous, status["SortedCopyAlwaysTrueAgent"].Reason)
	require.Equal(t, ReasonNotExercising, status["SortedCopyNoCallAgent"].Reason)
	require.Contains(t, status["SortedCopyBadAgent"].Reason, ReasonInvalidProposal)
	// The strong proposal is either kept (it kills new mutants) or redundant
	// with the heuristic sortedness test; it is never vacuous.
	strong := status["SortedCopyStrongAgent"]
	require.NotEqual(t, ReasonVacuous, strong.Reason, "%+v", strong)
}

func TestForgeValidateRefusesChangedSource(t *testing.T) {
	requireGo(t)
	root := codecFixture(t)
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: t.TempDir()})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "codec", "codec.go"), []byte(codecSource+"\n// edited\n"), 0o644))
	f.opts.ID = rep.ID
	_, err = f.Validate(context.Background())
	require.ErrorContains(t, err, "changed since analyze")
}

func TestForgeBaselineRedWarnsInsteadOfScoring(t *testing.T) {
	requireGo(t)
	root := writeFixture(t, map[string]string{
		"codec/codec.go": codecSource,
		"codec/codec_test.go": codecTest + `
func TestAlreadyBroken(t *testing.T) { t.Fatal("red") }
`,
	})
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: t.TempDir()})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, rep.Warnings)
	require.Contains(t, strings.Join(rep.Warnings, "\n"), "existing tests do not pass")
	require.Zero(t, funcResult(t, rep, "Encode").MutantsTotal)
	require.Zero(t, rep.Summary.TestsAdded)
}

// scriptedRunner decides outcomes from the workspace contents so the
// mutation arithmetic can be checked without a toolchain.
type scriptedRunner struct {
	calls   atomic.Int32
	mutants int
	// decide maps the 0-based mutant index to the failing test names.
	decide  func(i int, forge []string) []string
	panicAt int32
	errAt   int32
}

var forgeFuncRE = regexp.MustCompile(`func ((?:Test|Fuzz)Forge_\w+)\(`)

func (r *scriptedRunner) Run(_ context.Context, spec RunSpec) (RunResult, error) {
	n := r.calls.Add(1)
	if r.panicAt != 0 && n == r.panicAt {
		panic("boom")
	}
	if r.errAt != 0 && n == r.errAt {
		return RunResult{}, errors.New("toolchain exploded")
	}
	var forge []string
	var allForge string
	entries, _ := os.ReadDir(filepath.Join(spec.Dir, spec.Package))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "zz_forge_") {
			data, _ := os.ReadFile(filepath.Join(spec.Dir, spec.Package, e.Name()))
			allForge += string(data)
			for _, m := range forgeFuncRE.FindAllStringSubmatch(string(data), -1) {
				forge = append(forge, m[1])
			}
		}
	}
	// Call 1 is the baseline, call 2 checks candidates, then one per mutant.
	if n <= 2 {
		return RunResult{Passed: append([]string{"TestExisting"}, forge...)}, nil
	}
	i := int(n) - 3
	return RunResult{Failed: r.decide(i, forge), Passed: nil}, nil
}

func TestForgeKillDeltaWithScriptedRunner(t *testing.T) {
	t.Parallel()
	root := codecFixture(t)
	work := t.TempDir()
	// Mutants are evaluated in order; the outcome is chosen by index below.
	runner := &scriptedRunner{decide: func(int, []string) []string { return nil }}
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: work, MaxMutantsPerFunction: 16, Runner: runner})
	require.NoError(t, err)
	// Pin the candidate set to the round-trip property.
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	st, err := f.loadState(rep.ID)
	require.NoError(t, err)
	var cands []*stateCand
	for _, c := range st.Candidates {
		if c.Kind == KindRoundTrip {
			cands = append(cands, c)
		}
	}
	require.Len(t, cands, 1)
	require.Equal(t, "EncodeDecodeRoundTrip", cands[0].ID)
	runner.decide = func(i int, forge []string) []string {
		switch i % 4 {
		case 0:
			return []string{"TestExisting"}
		case 1:
			return []string{"TestForge_EncodeDecodeRoundTrip"}
		case 2:
			return []string{"TestExisting", "TestForge_EncodeDecodeRoundTrip"}
		}
		return nil
	}
	st.Candidates = cands
	require.NoError(t, f.saveState(st))
	f.opts.ID = rep.ID
	rep, err = f.Validate(context.Background())
	require.NoError(t, err)

	fn := funcResult(t, rep, "Encode")
	total := fn.MutantsTotal
	require.GreaterOrEqual(t, total, 8)
	require.Zero(t, fn.InvalidMutants)
	var before, forgeOnly, both, survived int
	for i := 0; i < total; i++ {
		switch i % 4 {
		case 0:
			before++
		case 1:
			forgeOnly++
		case 2:
			before++
			both++
		default:
			survived++
		}
	}
	require.Equal(t, before, fn.KilledBefore)
	require.Equal(t, before+forgeOnly, fn.KilledAfter)
	require.Len(t, fn.Survived, survived)
	require.InDelta(t, Score(before+forgeOnly, total)-Score(before, total), fn.ScoreDelta, 0.0001)
	require.Len(t, fn.TestsAdded, 2)
	require.Equal(t, forgeOnly, fn.TestsAdded[0].NewKills)
	require.Equal(t, "property", fn.TestsAdded[0].Kind)
	require.Equal(t, "fuzz", fn.TestsAdded[1].Kind)
	_ = both
}

func TestForgeRestoresAndCleansUpAfterRunnerPanic(t *testing.T) {
	t.Parallel()
	for name, runner := range map[string]*scriptedRunner{
		"panic":  {panicAt: 5, decide: func(int, []string) []string { return nil }},
		"error":  {errAt: 5, decide: func(int, []string) []string { return nil }},
		"panic2": {panicAt: 3, decide: func(int, []string) []string { return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := codecFixture(t)
			before := snapshot(t, root)
			work := t.TempDir()
			f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: work, Runner: runner})
			require.NoError(t, err)
			rep, err := f.Analyze(context.Background())
			require.NoError(t, err)
			f.opts.ID = rep.ID
			rep, err = f.Validate(context.Background())
			if name == "error" {
				require.NoError(t, err, "a toolchain error degrades to a warning")
				require.Contains(t, strings.Join(rep.Warnings, "\n"), "toolchain exploded")
			} else {
				require.ErrorContains(t, err, "panicked")
			}
			require.Equal(t, before, snapshot(t, root), "the project must be byte-identical")
			entries, err := os.ReadDir(work)
			require.NoError(t, err)
			require.Empty(t, entries, "the temporary workspace must be removed")
		})
	}
}

func TestForgeRestoresAfterCancellation(t *testing.T) {
	t.Parallel()
	root := codecFixture(t)
	before := snapshot(t, root)
	work := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	runner := &cancellingRunner{cancel: cancel, after: 4}
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: work, Runner: runner})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	f.opts.ID = rep.ID
	_, err = f.Validate(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, before, snapshot(t, root))
	entries, err := os.ReadDir(work)
	require.NoError(t, err)
	require.Empty(t, entries)
}

type cancellingRunner struct {
	cancel func()
	after  int32
	calls  atomic.Int32
}

func (r *cancellingRunner) Run(ctx context.Context, _ RunSpec) (RunResult, error) {
	if r.calls.Add(1) >= r.after {
		r.cancel()
		return RunResult{}, ctx.Err()
	}
	return RunResult{}, nil
}

func TestForgeTimeBudgetYieldsPartialReport(t *testing.T) {
	t.Parallel()
	root := codecFixture(t)
	work := t.TempDir()
	runner := &slowRunner{}
	f, err := New(Options{Root: root, Functions: []string{"Encode"}, WorkDir: work, Runner: runner, Timeout: 300 * time.Millisecond})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, "partial", rep.Status)
	entries, _ := os.ReadDir(work)
	require.Empty(t, entries)
}

type slowRunner struct{ calls atomic.Int32 }

func (r *slowRunner) Run(ctx context.Context, spec RunSpec) (RunResult, error) {
	r.calls.Add(1)
	select {
	case <-time.After(200 * time.Millisecond):
		return RunResult{Passed: []string{"TestExisting"}}, nil
	case <-ctx.Done():
		return RunResult{}, ctx.Err()
	}
}

func TestChangeDetectionFromGit(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root := codecFixture(t)
	gitRun(t, root, "init", "-q")
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "base")

	// Modify Encode only (a changed line inside its body).
	p := filepath.Join(root, "codec", "codec.go")
	src, err := os.ReadFile(p)
	require.NoError(t, err)
	changed := strings.Replace(string(src), "var out []byte\n\tfor i := 0; i < len(s); i++ {\n\t\tswitch", "var out []byte\n\t// Changed.\n\tfor i := 0; i < len(s); i++ {\n\t\tswitch", 1)
	require.NotEqual(t, string(src), changed)
	require.NoError(t, os.WriteFile(p, []byte(changed), 0o644))
	// And add an untracked file with a new function.
	require.NoError(t, os.WriteFile(filepath.Join(root, "codec", "extra.go"), []byte("package codec\n\nfunc Extra(a int) int { return a * 2 }\n"), 0o644))

	f, err := New(Options{Root: root})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	var names []string
	for _, fn := range rep.Functions {
		names = append(names, fn.Function)
	}
	require.ElementsMatch(t, []string{"Encode", "Extra"}, names)
	enc := funcResult(t, rep, "Encode")
	require.Equal(t, "func Encode(s string) string", enc.Signature)
	require.Equal(t, "go", string(enc.Language))
	require.Equal(t, "codec/codec.go", enc.File)

	// Restricting paths narrows the set.
	f, err = New(Options{Root: root, Paths: []string{"codec/extra.go"}})
	require.NoError(t, err)
	rep, err = f.Analyze(context.Background())
	require.NoError(t, err)
	require.Len(t, rep.Functions, 1)
	require.Equal(t, "Extra", rep.Functions[0].Function)
}

func TestChangeDetectionOutsideGitExplainsItself(t *testing.T) {
	root := codecFixture(t)
	// The temp dir may sit inside some other repository on the developer's
	// machine; stop git from looking above the fixture.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	f, err := New(Options{Root: root})
	require.NoError(t, err)
	_, err = f.Analyze(context.Background())
	require.Error(t, err)
	require.Contains(t, err.Error(), "name the functions explicitly")
}

func TestGoCallersFromCodeGraph(t *testing.T) {
	t.Parallel()
	root := writeFixture(t, map[string]string{"pkg/pkg.go": "package pkg\n\nfunc Helper(a int) int { return a + 1 }\n\nfunc Use(a int) int { return Helper(a) * 2 }\n"})
	f, err := New(Options{Root: root, Functions: []string{"Helper"}})
	require.NoError(t, err)
	rep, err := f.Analyze(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"Use (pkg/pkg.go)"}, funcResult(t, rep, "Helper").Callers)
}

func TestWorkspaceCopiesOnlyNeededGoPackages(t *testing.T) {
	requireGo(t)
	root := writeFixture(t, map[string]string{
		"a/a.go":         "package a\n\nimport \"fixture/b\"\n\nfunc A() int { return b.B() }\n",
		"a/a_test.go":    "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { _ = A() }\n",
		"a/testdata/x":   "data",
		"b/b.go":         "package b\n\nfunc B() int { return 1 }\n",
		"unrelated/u.go": "package unrelated\n",
		"docs/big.md":    "docs",
	})
	ws, err := newWorkspace(context.Background(), root, t.TempDir(), LangGo, "a")
	require.NoError(t, err)
	defer ws.Close()
	require.FileExists(t, filepath.Join(ws.Dir, "go.mod"))
	require.FileExists(t, filepath.Join(ws.Dir, "a", "a.go"))
	require.FileExists(t, filepath.Join(ws.Dir, "a", "testdata", "x"))
	require.FileExists(t, filepath.Join(ws.Dir, "b", "b.go"))
	require.NoFileExists(t, filepath.Join(ws.Dir, "unrelated", "u.go"))
	require.NoFileExists(t, filepath.Join(ws.Dir, "docs", "big.md"))
	dir := ws.Dir
	require.NoError(t, ws.Close())
	require.NoDirExists(t, dir)
	require.NoError(t, ws.Close(), "Close is idempotent")
}

func TestRunGoClassifiesBuildFailuresAndKills(t *testing.T) {
	requireGo(t)
	root := codecFixture(t)
	r := ToolchainRunner{}
	spec := RunSpec{Dir: root, Lang: LangGo, Package: "codec", Timeout: time.Minute}
	res, err := r.Run(context.Background(), spec)
	require.NoError(t, err)
	require.False(t, res.BuildFailed)
	require.Empty(t, res.Failed)
	require.ElementsMatch(t, []string{"TestEncodeBasic", "TestDecodeBasic"}, res.Passed)

	// A failing test.
	require.NoError(t, os.WriteFile(filepath.Join(root, "codec", "codec.go"), []byte(strings.Replace(codecSource, "'\\\\', 'c'", "'\\\\', 'x'", 1)), 0o644))
	res, err = r.Run(context.Background(), spec)
	require.NoError(t, err)
	require.False(t, res.BuildFailed)
	require.Contains(t, res.Failed, "TestEncodeBasic")

	// A compile error.
	require.NoError(t, os.WriteFile(filepath.Join(root, "codec", "codec.go"), []byte(codecSource+"\nfunc broken() int { return \"x\" }\n"), 0o644))
	res, err = r.Run(context.Background(), spec)
	require.NoError(t, err)
	require.True(t, res.BuildFailed)
}
