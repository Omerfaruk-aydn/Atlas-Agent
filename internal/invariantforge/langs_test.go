package invariantforge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const pySource = `import re


def encode(s: str) -> str:
    out = ""
    for ch in s:
        if ch == ",":
            out += "\\c"
        else:
            out += ch
    return out


def decode(s: str) -> str:
    return s.replace("\\c", ",")


def sorted_unique(xs: list[int]) -> list[int]:
    seen = []
    for x in xs:
        if x not in seen:
            seen.append(x)
    return sorted(seen)


def clamp_level(x: int, hi: int = 10) -> int:
    if x < 0:
        return 0
    return x


class Box:
    def size(self, n: int) -> int:
        return n + 1
`

const tsSource = `export function addNumbers(a: number, b: number): number {
  return a + b;
}

export const normalizeName = (s: string): string => {
  const t = s.trim();
  return t.toLowerCase();
};

export const double = (n: number): number => n * 2;

function hidden(x: number): number {
  return x;
}
`

func TestParsePythonFuncs(t *testing.T) {
	t.Parallel()
	fns := parsePythonFuncs("pkg/mod.py", pySource)
	byName := map[string]*Func{}
	for _, f := range fns {
		byName[f.Name] = f
	}
	require.Contains(t, byName, "encode")
	require.Contains(t, byName, "Box.size")
	enc := byName["encode"]
	require.Equal(t, 4, enc.Start)
	require.Equal(t, 11, enc.End)
	require.Equal(t, []Param{{"s", "str"}}, enc.Params)
	require.Equal(t, []string{"str"}, enc.Results)
	require.Equal(t, []Param{{"x", "int"}}, byName["clamp_level"].Params, "defaults are dropped")
	require.Equal(t, "Box", byName["Box.size"].Recv)
	require.Equal(t, []Param{{"n", "int"}}, byName["Box.size"].Params)
	require.Equal(t, "list[int]", byName["sorted_unique"].Params[0].Type)
}

func TestParseTSFuncs(t *testing.T) {
	t.Parallel()
	fns := parseTSFuncs("src/util.ts", tsSource)
	byName := map[string]*Func{}
	for _, f := range fns {
		byName[f.Name] = f
	}
	require.Len(t, fns, 4)
	add := byName["addNumbers"]
	require.True(t, add.Exported)
	require.Equal(t, 1, add.Start)
	require.Equal(t, 3, add.End)
	require.Equal(t, []Param{{"a", "number"}, {"b", "number"}}, add.Params)
	require.Equal(t, []string{"number"}, add.Results)
	norm := byName["normalizeName"]
	require.Equal(t, 5, norm.Start)
	require.Equal(t, 8, norm.End)
	require.Equal(t, 10, byName["double"].Start)
	require.Equal(t, 10, byName["double"].End)
	require.False(t, byName["hidden"].Exported)
}

func TestDerivePythonProducesHypothesisTests(t *testing.T) {
	t.Parallel()
	fns := parsePythonFuncs("pkg/mod.py", pySource)
	byName := map[string]*Func{}
	for _, f := range fns {
		byName[f.Name] = f
	}
	cands := derivePython(byName["encode"], fns, map[string]bool{"encode": true})
	kinds := map[InvariantKind]*candidate{}
	for _, c := range cands {
		kinds[c.Kind] = c
	}
	rt := kinds[KindRoundTrip]
	require.NotNil(t, rt)
	require.Contains(t, rt.Code, "@given(st.text(max_size=20))")
	require.Contains(t, rt.Code, "assert decode(encode(a0)) == a0")
	require.Contains(t, rt.Imports, "from pkg.mod import encode, decode")
	require.Equal(t, []string{"test_forge_EncodeDecodeRoundTrip"}, rt.Tests)
	require.NotNil(t, kinds[KindNoPanic])

	su := derivePython(byName["sorted_unique"], fns, map[string]bool{"sorted_unique": true})
	var sorted *candidate
	for _, c := range su {
		if c.Kind == KindSorted {
			sorted = c
		}
	}
	require.NotNil(t, sorted)
	require.Contains(t, sorted.Code, "sorted(res)")

	cl := derivePython(byName["clamp_level"], fns, map[string]bool{"clamp_level": true})
	var kindList []InvariantKind
	for _, c := range cl {
		kindList = append(kindList, c.Kind)
	}
	require.Contains(t, kindList, KindMonotonic)
	require.Contains(t, kindList, KindIdempotent)

	file, err := renderTestFile(LangPython, "pkg/mod.py", "run1", "", "", []*stateCand{toStateCand(rt)})
	require.NoError(t, err)
	text := string(file)
	require.Contains(t, text, "parents[1]")
	require.Contains(t, text, "from hypothesis import given, settings, strategies as st")
	require.Equal(t, "pkg/test_mod_forge.py", finalTestPath(LangPython, "pkg/mod.py", ""))
}

func TestDeriveTypeScriptProducesFastCheckTests(t *testing.T) {
	t.Parallel()
	fns := parseTSFuncs("src/util.ts", tsSource)
	byName := map[string]*Func{}
	for _, f := range fns {
		byName[f.Name] = f
	}
	cands := deriveTS(byName["addNumbers"], fns, map[string]bool{"addNumbers": true})
	var comm *candidate
	for _, c := range cands {
		if c.Kind == KindCommutative {
			comm = c
		}
	}
	require.NotNil(t, comm)
	require.Contains(t, comm.Code, "fc.assert(")
	require.Contains(t, comm.Code, "expect(addNumbers(a0, a1)).toEqual(addNumbers(a1, a0));")
	require.Contains(t, comm.Imports, "import { addNumbers } from './util';")
	require.Equal(t, []string{"forge AddNumbersCommutative"}, comm.Tests)
	require.Empty(t, deriveTS(byName["hidden"], fns, nil), "unexported functions cannot be imported")

	file, err := renderTestFile(LangTS, "src/util.ts", "run1", "", "vitest", []*stateCand{toStateCand(comm)})
	require.NoError(t, err)
	require.Contains(t, string(file), "import { expect, test } from 'vitest';")
	require.Equal(t, "src/util.forge.test.ts", finalTestPath(LangTS, "src/util.ts", ""))
}

func TestTextMutantsCoverOperators(t *testing.T) {
	t.Parallel()
	fns := parsePythonFuncs("m.py", "def f(a: int, b: int) -> int:\n    total = 0\n    if a >= 3 and b != 2:\n        total = total + a\n    note = \"a >= 3 and b\"\n    return total\n")
	require.Len(t, fns, 1)
	src := "def f(a: int, b: int) -> int:\n    total = 0\n    if a >= 3 and b != 2:\n        total = total + a\n    note = \"a >= 3 and b\"\n    return total\n"
	ms := textMutants(LangPython, src, fns[0], 100)
	ops := map[string]bool{}
	for _, m := range ms {
		ops[m.Operator] = true
		require.NotEqual(t, src, string(m.Source))
	}
	for _, op := range []string{OpComparison, OpBoundary, OpBoolean, OpArithmetic, OpReturn, OpDeletion} {
		require.True(t, ops[op], "missing operator %s in %v", op, ops)
	}
	for _, m := range ms {
		require.NotContains(t, strings.Split(string(m.Source), "\n")[4], "or b", "the string literal line must be untouched")
	}

	ts := "export function f(a: number): boolean {\n  const s = \"a < b\";\n  if (a < 3 && a !== 2) {\n    return true;\n  }\n  return false;\n}\n"
	tf := parseTSFuncs("f.ts", ts)
	require.Len(t, tf, 1)
	tm := textMutants(LangTS, ts, tf[0], 100)
	tops := map[string]bool{}
	for _, m := range tm {
		tops[m.Operator] = true
		require.Equal(t, 1, strings.Count(string(m.Source), "const s = \"a < b\";"), "strings must not be mutated")
	}
	for _, op := range []string{OpComparison, OpBoolean, OpBoundary} {
		require.True(t, tops[op], "missing %s in %v", op, tops)
	}
}

func TestGoMutantsCoverAllOperators(t *testing.T) {
	t.Parallel()
	root := writeFixture(t, map[string]string{"p/p.go": `package p

import "errors"

func F(a, b int) (int, error) {
	total := 0
	for i := 0; i < a; i++ {
		total += b
	}
	if a >= 3 && !(b == 2) {
		total = total - 1
	}
	if total > 100 {
		return 0, errors.New("big")
	}
	println(total)
	return total, nil
}
`})
	pkg, err := parseGoPackage(root, "p")
	require.NoError(t, err)
	require.Len(t, pkg.funcs, 1)
	ms := goMutants(pkg, pkg.funcs[0], 200)
	ops := map[string]bool{}
	for _, m := range ms {
		ops[m.Operator] = true
		require.NotEmpty(t, m.ID)
		require.NotEqual(t, string(pkg.src["p/p.go"]), string(m.Source))
	}
	for _, op := range []string{OpArithmetic, OpComparison, OpBoolean, OpReturn, OpBoundary, OpDeletion} {
		require.True(t, ops[op], "missing operator %s in %v", op, ops)
	}
	for _, m := range ms {
		require.NotContains(t, m.Description, "i++", "for-loop post statements are never deleted")
	}
	limited := goMutants(pkg, pkg.funcs[0], 6)
	require.Len(t, limited, 6)
	seen := map[string]bool{}
	for _, m := range limited {
		seen[m.Operator] = true
	}
	require.GreaterOrEqual(t, len(seen), 4, "sampling spreads over operators")
	again := goMutants(pkg, pkg.funcs[0], 6)
	require.Equal(t, limited, again, "sampling is deterministic")
}

func TestProposalValidation(t *testing.T) {
	t.Parallel()
	fn := stateFunc{Name: "Encode", File: "codec/codec.go", Language: LangGo}
	ok := Proposal{Function: "Encode", Name: "Prop", Code: "func TestForgeProp(t *testing.T) { _ = Encode(\"a\") }"}
	sc, err := buildProposal(ok, fn, "Encode", map[string]bool{}, "")
	require.NoError(t, err)
	require.Equal(t, []string{"TestForgeProp"}, sc.Tests)
	require.Equal(t, "EncodePropAgent", sc.ID)

	for name, p := range map[string]Proposal{
		"badname":  {Name: "bad name!", Code: "func TestForgeX(t *testing.T) { Encode(\"\") }"},
		"empty":    {Name: "X"},
		"syntax":   {Name: "X", Code: "func TestForgeX(t *testing.T) {"},
		"var":      {Name: "X", Code: "var x = 1\nfunc TestForgeX(t *testing.T) { Encode(\"\") }"},
		"badsig":   {Name: "X", Code: "func TestForgeX(t *testing.T, y int) { Encode(\"\") }"},
		"prefix":   {Name: "X", Code: "func TestOther(t *testing.T) { Encode(\"\") }"},
		"imports":  {Name: "X", Code: "func TestForgeX(t *testing.T) { Encode(\"\") }", Imports: []string{"os/exec"}},
		"badimp":   {Name: "X", Code: "func TestForgeX(t *testing.T) { Encode(\"\") }", Imports: []string{"a b\"c"}},
		"inline":   {Name: "X", Code: "import \"os\"\nfunc TestForgeX(t *testing.T) { Encode(\"\") }"},
		"collides": {Name: "X", Code: "func TestForgeTaken(t *testing.T) { Encode(\"\") }"},
	} {
		_, err := buildProposal(p, fn, "Encode", map[string]bool{"TestForgeTaken": true}, "")
		require.Error(t, err, name)
	}
	_, err = buildProposal(Proposal{Name: "X", Code: "func TestForgeX(t *testing.T) {}"}, fn, "Encode", nil, "")
	require.EqualError(t, err, ReasonNotExercising)

	pf := stateFunc{Name: "encode", File: "pkg/mod.py", Language: LangPython}
	psc, err := buildProposal(Proposal{Name: "P", Code: "@given(st.text())\ndef test_forge_p(s):\n    assert encode(s) is not None\n"}, pf, "encode", nil, "")
	require.NoError(t, err)
	require.Equal(t, []string{"test_forge_p"}, psc.Tests)
	require.Contains(t, psc.Imports, "from pkg.mod import encode")
	_, err = buildProposal(Proposal{Name: "P", Code: "def test_forge_p():\n    import subprocess\n    encode('')\n"}, pf, "encode", nil, "")
	require.Error(t, err)

	tf := stateFunc{Name: "addNumbers", File: "src/util.ts", Language: LangTS}
	tsc, err := buildProposal(Proposal{Name: "T", Code: "test('forge commutes', () => { expect(addNumbers(1, 2)).toBe(3); });"}, tf, "addNumbers", nil, "vitest")
	require.NoError(t, err)
	require.Equal(t, []string{"forge commutes"}, tsc.Tests)
}

func TestFileLanguageSkipsTestsAndForgeOutput(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]Language{
		"a/b.go": LangGo, "a/b_test.go": "", "a/b_forge_test.go": "", "m.py": LangPython, "test_m.py": "", "m_test.py": "",
		"x.ts": LangTS, "x.test.ts": "", "x.forge.test.ts": "", "x.d.ts": "", "README.md": "",
	} {
		require.Equal(t, want, fileLanguage(path), path)
	}
}

func TestPythonEndToEndWhenHypothesisIsInstalled(t *testing.T) {
	py, err := findPython()
	if err != nil {
		t.Skip("python not on PATH")
	}
	if err := exec.CommandContext(t.Context(), py, "-c", "import hypothesis, pytest").Run(); err != nil {
		t.Skip("hypothesis and pytest are not installed")
	}
	root := t.TempDir()
	mod := `def encode(s: str) -> str:
    out = ""
    for ch in s:
        if ch == "~":
            out += "~t"
        elif ch == ",":
            out += "~c"
        else:
            out += ch
    return out


def decode(s: str) -> str:
    out = ""
    i = 0
    while i < len(s):
        if s[i] == "~" and i + 1 < len(s):
            out += "," if s[i + 1] == "c" else "~"
            i += 2
        else:
            out += s[i]
            i += 1
    return out
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "codec.py"), []byte(mod), 0o644))
	existing := `from codec import encode, decode


def test_basic():
    assert encode("a,b") == "a~cb"
    assert decode("a~cb") == "a,b"
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "test_codec.py"), []byte(existing), 0o644))
	work := t.TempDir()
	f, err := New(Options{Root: root, Functions: []string{"encode"}, WorkDir: work, MaxMutantsPerFunction: 20, RunTimeout: 60e9})
	require.NoError(t, err)
	rep, err := f.Run(context.Background())
	require.NoError(t, err)
	require.Equal(t, "validated", rep.Status, "%v", rep.Warnings)
	fn := funcResult(t, rep, "encode")
	require.Greater(t, fn.MutantsTotal, 0)
	require.GreaterOrEqual(t, fn.KilledAfter, fn.KilledBefore)
	entries, _ := os.ReadDir(work)
	require.Empty(t, entries)
}

func TestParsePytestSummary(t *testing.T) {
	t.Parallel()
	out := "PASSED pkg/test_m.py::test_a\nFAILED pkg/test_m_forge.py::test_forge_X[a0=1] - assert 1 == 2\nFAILED pkg/test_m.py::test_b\n"
	var res RunResult
	parsePytest(&res, out, 1)
	require.False(t, res.BuildFailed)
	require.Equal(t, []string{"pkg/test_m.py::test_a"}, res.Passed)
	require.ElementsMatch(t, []string{"pkg/test_m_forge.py::test_forge_X", "pkg/test_m.py::test_b"}, res.Failed)
	require.Equal(t, "test_forge_X", testName(LangPython, "pkg/test_m_forge.py::test_forge_X"))

	var collect RunResult
	parsePytest(&collect, "ERROR pkg/test_m.py - SyntaxError: invalid syntax\n", 2)
	require.True(t, collect.BuildFailed, "a collection error means the mutant did not load")
}

func TestParseJSRunReport(t *testing.T) {
	t.Parallel()
	report := `noise before {"numTotalTestSuites":2,"testResults":[` +
		`{"name":"a.test.ts","status":"failed","assertionResults":[{"title":"forge AddCommutative","fullName":"forge AddCommutative","status":"failed"},{"title":"adds","status":"passed"}]},` +
		`{"name":"b.test.ts","status":"failed","message":"SyntaxError","assertionResults":[]}]}`
	var res RunResult
	parseJSRun(&res, []byte(report))
	require.Equal(t, []string{"forge AddCommutative"}, res.Failed)
	require.Equal(t, []string{"adds"}, res.Passed)
	require.True(t, res.BuildFailed, "a suite that failed without running tests is a build failure")

	var bad RunResult
	parseJSRun(&bad, []byte("no json here"))
	require.True(t, bad.BuildFailed)
}
