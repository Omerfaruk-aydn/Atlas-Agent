package invariantforge

import (
	"context"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	proposalNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,40}$`)
	goImportRE     = regexp.MustCompile(`^[A-Za-z0-9_./~-]+$`)
	pyTestDefRE    = regexp.MustCompile(`(?m)^def (test_forge_\w+)\(`)
	tsTestTitleRE  = regexp.MustCompile(`(?m)^\s*test\(\s*['"](forge [^'"]+)['"]`)
	pyImportRE     = regexp.MustCompile(`^(import|from)\s+[\w.]+`)
	tsImportRE     = regexp.MustCompile(`^import\s+.+\s+from\s+['"][^'"]+['"];?$`)
)

var forbiddenGoImports = map[string]bool{"os/exec": true, "syscall": true, "unsafe": true, "plugin": true}

// buildProposal validates an agent proposal and turns it into a candidate.
// The error is returned as the rejection reason; the proposal is then kept
// in the report as a rejected invariant.
func buildProposal(p Proposal, fn stateFunc, bare string, goNames map[string]bool, tsRunner string) (*stateCand, error) {
	sc := &stateCand{
		ID: idPart(strings.ReplaceAll(fn.Name, ".", "_")) + idPart(p.Name) + "Agent", Func: fn.Name, File: fn.File,
		Kind: KindAgent, Desc: strings.TrimSpace(p.Description), Source: "agent", Status: "candidate",
	}
	if sc.Desc == "" {
		sc.Desc = "agent-proposed property of " + fn.Name
	}
	if !proposalNameRE.MatchString(p.Name) {
		return sc, fmt.Errorf("name %q must be 1-41 letters or digits starting with a letter", p.Name)
	}
	if strings.TrimSpace(p.Code) == "" {
		return sc, fmt.Errorf("code is empty")
	}
	switch fn.Language {
	case LangGo:
		return sc, validateGoProposal(sc, p, bare, goNames)
	case LangPython:
		return sc, validatePyProposal(sc, p, fn, bare)
	case LangTS:
		return sc, validateTSProposal(sc, p, fn, bare, tsRunner)
	}
	return sc, fmt.Errorf("unsupported language %q", fn.Language)
}

func validateGoProposal(sc *stateCand, p Proposal, bare string, taken map[string]bool) error {
	for _, imp := range p.Imports {
		if !goImportRE.MatchString(imp) {
			return fmt.Errorf("invalid import path %q", imp)
		}
		if forbiddenGoImports[imp] {
			return fmt.Errorf("import %q is not allowed in generated tests", imp)
		}
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "proposal.go", "package p\n"+p.Code, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("code does not parse: %w", err)
	}
	if len(file.Imports) > 0 {
		return fmt.Errorf("put imports in the imports field, not in code")
	}
	calls := false
	sawTest := false
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			return fmt.Errorf("code may only declare functions")
		}
		name := fd.Name.Name
		if fd.Recv != nil {
			return fmt.Errorf("method %s is not allowed", name)
		}
		switch {
		case strings.HasPrefix(name, "TestForge"):
			if !hasSingleParam(fd, "*testing.T") {
				return fmt.Errorf("%s must have signature func(t *testing.T)", name)
			}
			sawTest = true
			sc.Tests = append(sc.Tests, name)
		case strings.HasPrefix(name, "FuzzForge"):
			if !hasSingleParam(fd, "*testing.F") {
				return fmt.Errorf("%s must have signature func(f *testing.F)", name)
			}
			sawTest = true
			sc.Tests = append(sc.Tests, name)
			sc.Fuzz = append(sc.Fuzz, name)
		case strings.HasPrefix(name, "forge"):
		default:
			return fmt.Errorf("function %s must start with TestForge, FuzzForge or forge", name)
		}
		if taken[name] {
			return fmt.Errorf("function name %s already exists in the package", name)
		}
	}
	if !sawTest {
		return fmt.Errorf("code must define at least one TestForge* or FuzzForge* function")
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			if x.Name == bare {
				calls = true
			}
		case *ast.SelectorExpr:
			if x.Sel.Name == bare {
				calls = true
			}
		}
		return true
	})
	if !calls {
		return fmt.Errorf("%s", ReasonNotExercising)
	}
	imports := append([]string{"testing"}, p.Imports...)
	sc.Imports = dedupSorted(imports)
	sc.Code = strings.TrimSpace(p.Code) + "\n"
	return nil
}

func hasSingleParam(fd *ast.FuncDecl, typ string) bool {
	if fd.Type.Params == nil || len(fd.Type.Params.List) != 1 || len(fd.Type.Params.List[0].Names) > 1 {
		return false
	}
	star, ok := fd.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && "*"+x.Name+"."+sel.Sel.Name == typ
}

var forbiddenDyn = []string{"subprocess", "os.system", "shutil.rmtree", "child_process", "fs.rm", "fs.unlink", "rmSync", "eval(", "exec("}

func validatePyProposal(sc *stateCand, p Proposal, fn stateFunc, bare string) error {
	for _, imp := range p.Imports {
		if !pyImportRE.MatchString(strings.TrimSpace(imp)) {
			return fmt.Errorf("invalid import line %q", imp)
		}
	}
	for _, bad := range forbiddenDyn {
		if strings.Contains(p.Code, bad) {
			return fmt.Errorf("code uses %q, which is not allowed in generated tests", bad)
		}
	}
	m := pyTestDefRE.FindAllStringSubmatch(p.Code, -1)
	if len(m) == 0 {
		return fmt.Errorf("code must define at least one top-level function named test_forge_*")
	}
	for _, x := range m {
		sc.Tests = append(sc.Tests, x[1])
	}
	if !regexp.MustCompile(`\b` + regexp.QuoteMeta(bare) + `\b`).MatchString(p.Code) {
		return fmt.Errorf("%s", ReasonNotExercising)
	}
	mod, _ := pyModule(fn.File)
	sc.Imports = dedupSorted(append([]string{"from hypothesis import given, settings, strategies as st", "from " + mod + " import " + bare}, trimAll(p.Imports)...))
	sc.Code = strings.TrimSpace(p.Code) + "\n"
	return nil
}

func validateTSProposal(sc *stateCand, p Proposal, fn stateFunc, bare, runner string) error {
	for _, imp := range p.Imports {
		if !tsImportRE.MatchString(strings.TrimSpace(imp)) {
			return fmt.Errorf("invalid import statement %q", imp)
		}
	}
	for _, bad := range forbiddenDyn {
		if strings.Contains(p.Code, bad) {
			return fmt.Errorf("code uses %q, which is not allowed in generated tests", bad)
		}
	}
	m := tsTestTitleRE.FindAllStringSubmatch(p.Code, -1)
	if len(m) == 0 {
		return fmt.Errorf("code must contain test('forge <name>', ...) calls")
	}
	for _, x := range m {
		sc.Tests = append(sc.Tests, x[1])
	}
	if !regexp.MustCompile(`\b` + regexp.QuoteMeta(bare) + `\b`).MatchString(p.Code) {
		return fmt.Errorf("%s", ReasonNotExercising)
	}
	imp := "import { " + bare + " } from './" + strings.TrimSuffix(strings.TrimSuffix(path.Base(fn.File), ".tsx"), ".ts") + "';"
	sc.Imports = dedupSorted(append([]string{imp}, trimAll(p.Imports)...))
	sc.Code = strings.TrimSpace(p.Code) + "\n"
	return nil
}

func trimAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.TrimSpace(s)
	}
	return out
}

func dedupSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// finalTestPath is where the kept tests of a source file are installed.
func finalTestPath(lang Language, srcFile, suffix string) string {
	switch lang {
	case LangGo:
		return strings.TrimSuffix(srcFile, ".go") + "_forge" + suffix + "_test.go"
	case LangPython:
		return pyTestPath(srcFile, suffix)
	default:
		return tsTestPath(srcFile, suffix)
	}
}

// renderTestFile renders candidates that belong to one source file into one
// test file. goPkg is the Go package name.
func renderTestFile(lang Language, srcFile, runID, goPkg, tsRunner string, cands []*stateCand) ([]byte, error) {
	var b strings.Builder
	switch lang {
	case LangGo:
		var imports []string
		for _, c := range cands {
			imports = append(imports, c.Imports...)
		}
		fmt.Fprintf(&b, "// Atlas-Forge: %s\n// Property tests whose value was proven by mutation testing: each one kills\n// mutants of %s that the existing tests did not kill.\n\npackage %s\n\nimport (\n", runID, path.Base(srcFile), goPkg)
		for _, imp := range dedupSorted(imports) {
			fmt.Fprintf(&b, "\t%q\n", imp)
		}
		b.WriteString(")\n\n")
		for _, c := range cands {
			b.WriteString(c.Code + "\n")
		}
		out, err := format.Source([]byte(b.String()))
		if err != nil {
			return nil, fmt.Errorf("generated Go does not format: %w", err)
		}
		return out, nil
	case LangPython:
		var imports []string
		for _, c := range cands {
			imports = append(imports, c.Imports...)
		}
		b.WriteString(pyFileHeader(srcFile, runID))
		for _, imp := range dedupSorted(imports) {
			b.WriteString(imp + "\n")
		}
		b.WriteString("\n\n")
		for _, c := range cands {
			b.WriteString(c.Code + "\n\n")
		}
		return []byte(strings.TrimRight(b.String(), "\n") + "\n"), nil
	default:
		var imports []string
		for _, c := range cands {
			imports = append(imports, c.Imports...)
		}
		b.WriteString(tsFileHeader(runID, tsRunner))
		for _, imp := range dedupSorted(imports) {
			b.WriteString(imp + "\n")
		}
		b.WriteString("\n")
		for _, c := range cands {
			b.WriteString(c.Code + "\n")
		}
		return []byte(strings.TrimRight(b.String(), "\n") + "\n"), nil
	}
}

// Generate validates agent proposals, adds them to the run and stages the
// test files under .atlas/invariants/<id>/staged/ for inspection. Nothing is
// written into the project; Validate installs only the proven tests.
func (f *Forge) Generate(ctx context.Context, proposals []Proposal) (*Report, error) {
	started := f.now()
	st, err := f.loadState(f.opts.ID)
	if err != nil {
		return nil, err
	}
	ld := newLoaded(f.root)
	funcByName := map[string]stateFunc{}
	for _, sf := range st.Functions {
		funcByName[sf.Name] = sf
		if i := strings.LastIndex(sf.Name, "."); i >= 0 {
			if _, dup := funcByName[sf.Name[i+1:]]; !dup {
				funcByName[sf.Name[i+1:]] = sf
			}
		}
	}
	// Drop proposals from an earlier Generate call so it is idempotent.
	kept := st.Candidates[:0]
	for _, c := range st.Candidates {
		if c.Source != "agent" {
			kept = append(kept, c)
		}
	}
	st.Candidates = kept
	for _, p := range proposals {
		sf, ok := funcByName[p.Function]
		if !ok {
			st.Candidates = append(st.Candidates, &stateCand{
				ID: "Unknown" + idPart(p.Name) + "Agent", Func: p.Function, Kind: KindAgent, Desc: p.Description, Source: "agent",
				Status: StatusRejected, Reason: ReasonInvalidProposal + ": function " + p.Function + " is not one of the changed functions of this run",
			})
			continue
		}
		bare := sf.Name
		if i := strings.LastIndex(bare, "."); i >= 0 {
			bare = bare[i+1:]
		}
		var goNames map[string]bool
		if sf.Language == LangGo {
			pkg, err := ld.goPkg(path.Dir(sf.File))
			if err != nil {
				return nil, err
			}
			goNames = pkg.idents
			for _, c := range st.Candidates {
				for _, t := range c.Tests {
					goNames[t] = true
				}
			}
		}
		sc, err := buildProposal(p, sf, bare, goNames, st.TSRunner)
		for _, c := range st.Candidates {
			if c.ID == sc.ID && err == nil {
				err = fmt.Errorf("a proposal named %q already exists for %s", p.Name, p.Function)
			}
		}
		if err != nil {
			sc.Status = StatusRejected
			sc.Reason = ReasonInvalidProposal + ": " + err.Error()
			if err.Error() == ReasonNotExercising {
				sc.Reason = ReasonNotExercising
			}
			sc.Code = p.Code
		}
		st.Candidates = append(st.Candidates, sc)
	}
	// Stage the rendered files for inspection.
	if err := f.stage(st, ld); err != nil {
		return nil, err
	}
	if err := f.saveState(st); err != nil {
		return nil, err
	}
	rep := f.buildReport(st, nil, "generated", f.now().Sub(started))
	st.Report = rep
	return rep, f.persistReport(st, rep)
}

func (f *Forge) stage(st *runState, ld *loaded) error {
	groups := map[string][]*stateCand{}
	var keys []string
	for _, c := range st.Candidates {
		if c.Status == StatusRejected {
			continue
		}
		if _, ok := groups[c.File]; !ok {
			keys = append(keys, c.File)
		}
		groups[c.File] = append(groups[c.File], c)
	}
	sort.Strings(keys)
	stageRoot := filepath.Join(f.runDir(st.ID), "staged")
	_ = removeAll(stageRoot)
	for _, file := range keys {
		lang := fileLanguage(file)
		pkgName := ""
		if lang == LangGo {
			pkg, err := ld.goPkg(path.Dir(file))
			if err != nil {
				return err
			}
			pkgName = pkg.Name
		}
		data, err := renderTestFile(lang, file, st.ID, pkgName, st.TSRunner, groups[file])
		if err != nil {
			return err
		}
		dst := filepath.Join(stageRoot, filepath.FromSlash(finalTestPath(lang, file, "")))
		if err := mkdirAllFor(dst); err != nil {
			return err
		}
		if err := writeFileAtomic(dst, data); err != nil {
			return err
		}
	}
	return nil
}
