package invariantforge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

type funcMetrics struct {
	total, before, after, invalid, skipped int
	survived                               []SurvivedInfo
}

// valOutput accumulates what validation learned, independent of the stored
// candidate states.
type valOutput struct {
	metrics  map[string]*funcMetrics
	added    map[string][]TestAdded
	findings []Finding
	warnings []string
	partial  bool
	dryRun   bool
}

func fkey(file, name string) string { return file + "\x00" + name }

func (o *valOutput) metric(file, name string) *funcMetrics {
	k := fkey(file, name)
	if o.metrics[k] == nil {
		o.metrics[k] = &funcMetrics{}
	}
	return o.metrics[k]
}

// unit is one test run scope: a Go package, or a whole Python/TS project.
type unit struct {
	lang  Language
	dir   string
	funcs []*Func
	cands []*stateCand
	pkg   *goPkg
}

type mutantOutcome struct {
	m     Mutant
	exist bool
	kills map[string]bool // Forge test names that failed.
}

// Validate proves the candidates by mutation testing and installs the ones
// that kill mutants the existing tests did not kill. The project tree is
// only ever touched by the final installation of new test files; every
// mutant lives in a disposable copy that is removed however the run ends.
func (f *Forge) Validate(ctx context.Context) (rep *Report, err error) {
	started := f.now()
	st, err := f.loadState(f.opts.ID)
	if err != nil {
		return nil, err
	}
	ld := newLoaded(f.root)
	byKey := map[string]*Func{}
	for _, sf := range st.Functions {
		hash, err := fileHash(f.root, sf.File)
		if err != nil {
			return nil, err
		}
		if hash != sf.FileHash {
			return nil, fmt.Errorf("%s changed since analyze; run analyze again", sf.File)
		}
		fns, err := ld.functionsInFile(sf.File)
		if err != nil {
			return nil, err
		}
		for _, fn := range fns {
			if fn.Name == sf.Name {
				byKey[fkey(sf.File, sf.Name)] = fn
			}
		}
	}
	vctx, cancel := context.WithTimeout(ctx, f.opts.Timeout)
	defer cancel()
	out := &valOutput{metrics: map[string]*funcMetrics{}, added: map[string][]TestAdded{}, dryRun: f.opts.DryRun}
	defer func() {
		if r := recover(); r != nil {
			rep, err = nil, fmt.Errorf("validation panicked: %v", r)
		}
	}()

	// Group by unit.
	units := map[string]*unit{}
	var order []string
	for _, sf := range st.Functions {
		fn := byKey[fkey(sf.File, sf.Name)]
		if fn == nil {
			continue
		}
		key := string(sf.Language)
		var pkg *goPkg
		dir := ""
		if sf.Language == LangGo {
			dir = path.Dir(sf.File)
			key += ":" + dir
			if pkg, err = ld.goPkg(dir); err != nil {
				return nil, err
			}
		}
		u := units[key]
		if u == nil {
			u = &unit{lang: sf.Language, dir: dir, pkg: pkg}
			units[key] = u
			order = append(order, key)
		}
		u.funcs = append(u.funcs, fn)
	}
	for _, c := range st.Candidates {
		if c.Status == StatusRejected {
			continue
		}
		lang := fileLanguage(c.File)
		key := string(lang)
		if lang == LangGo {
			key += ":" + path.Dir(c.File)
		}
		if u := units[key]; u != nil {
			u.cands = append(u.cands, c)
		}
	}
	for _, key := range order {
		u := units[key]
		if err := f.validateUnit(ctx, vctx, st, u, out); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if vctx.Err() != nil {
				out.partial = true
			}
			out.warnings = append(out.warnings, fmt.Sprintf("%s: %v", describeUnit(u), err))
			for _, c := range u.cands {
				if c.Status == "candidate" {
					c.Status, c.Reason = StatusRejected, ReasonBaselineMissing
				}
			}
		}
	}
	if f.opts.DryRun {
		_ = removeAll(filepath.Join(f.runDir(st.ID), "staged"))
	}
	if err := f.install(st, ld, out); err != nil {
		return nil, err
	}
	status := "validated"
	if out.partial {
		status = "partial"
	}
	rep = f.buildReport(st, out, status, f.now().Sub(started))
	st.Report = rep
	if err := f.saveState(st); err != nil {
		return nil, err
	}
	return rep, f.persistReport(st, rep)
}

func describeUnit(u *unit) string {
	if u.lang == LangGo {
		return "package " + u.dir
	}
	return string(u.lang) + " project"
}

func (u *unit) specFor(ws *workspace, f *Forge, st *runState) RunSpec {
	return RunSpec{Dir: ws.Dir, Lang: u.lang, Package: u.dir, Timeout: f.opts.RunTimeout, TSRunner: st.TSRunner}
}

// candPath is where a candidate lives inside the workspace during validation.
func (u *unit) candPath(c *stateCand) string {
	if u.lang == LangGo {
		return path.Join(path.Dir(c.File), "zz_forge_"+c.ID+"_test.go")
	}
	return finalTestPath(u.lang, c.File, "_"+c.ID)
}

func (f *Forge) validateUnit(ctx, vctx context.Context, st *runState, u *unit, out *valOutput) error {
	for _, fn := range u.funcs {
		out.metric(fn.File, fn.Name)
	}
	parent := f.opts.WorkDir
	if u.lang == LangTS {
		parent = f.runDir(st.ID)
	}
	ws, err := newWorkspace(vctx, f.root, parent, u.lang, u.dir)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := ws.Close(); cerr != nil {
			out.warnings = append(out.warnings, "could not remove the temporary workspace: "+cerr.Error())
		}
	}()
	spec := u.specFor(ws, f, st)

	// run executes the spec and folds a time-budget expiry into partial.
	budgetGone := false
	run := func(s RunSpec) (RunResult, bool, error) {
		res, err := f.runner.Run(vctx, s)
		if err != nil {
			if ctx.Err() != nil {
				return res, false, ctx.Err()
			}
			if vctx.Err() != nil {
				budgetGone = true
				out.partial = true
				return res, false, nil
			}
			return res, false, err
		}
		return res, true, nil
	}

	// 1. The existing tests must be green, or the score means nothing.
	base, ok, err := run(spec)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("time budget exhausted before the baseline run finished")
	}
	if base.BuildFailed || len(base.Failed) > 0 || base.PackageFailed {
		return fmt.Errorf("existing tests do not pass on the original code, so mutation results would be meaningless: %s", firstLinesOf(base.Output, 6))
	}

	// 2. Candidate tests must compile and pass on the original code.
	var live []*stateCand
	if len(u.cands) > 0 {
		pkgName := ""
		if u.pkg != nil {
			pkgName = u.pkg.Name
		}
		write := func(c *stateCand) error {
			data, err := renderTestFile(u.lang, c.File, st.ID, pkgName, st.TSRunner, []*stateCand{c})
			if err != nil {
				return err
			}
			return ws.write(u.candPath(c), data)
		}
		var written []*stateCand
		for _, c := range u.cands {
			if err := write(c); err != nil {
				c.Status, c.Reason = StatusRejected, ReasonCompileError+": "+err.Error()
				continue
			}
			written = append(written, c)
		}
		res, ok, err := run(spec)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("time budget exhausted while checking candidates")
		}
		if res.BuildFailed {
			// Find the culprit(s) one candidate at a time.
			for _, c := range written {
				_ = ws.remove(u.candPath(c))
			}
			var good []*stateCand
			for _, c := range written {
				if err := write(c); err != nil {
					c.Status, c.Reason = StatusRejected, ReasonCompileError+": "+err.Error()
					continue
				}
				s := spec
				s.Filter = c.Tests
				r, ok, err := run(s)
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("time budget exhausted while checking candidates")
				}
				_ = ws.remove(u.candPath(c))
				if r.BuildFailed {
					c.Status, c.Reason = StatusRejected, ReasonCompileError+": "+firstLinesOf(r.Output, 4)
					continue
				}
				good = append(good, c)
			}
			written = good
			for _, c := range written {
				if err := write(c); err != nil {
					return err
				}
			}
			if res, ok, err = run(spec); err != nil {
				return err
			} else if !ok {
				return errors.New("time budget exhausted while checking candidates")
			}
		}
		failedSet := toSet(res.Failed, u.lang)
		passedSet := toSet(res.Passed, u.lang)
		for _, c := range written {
			failed, ran := false, false
			for _, t := range c.Tests {
				failed = failed || failedSet[t]
				ran = ran || passedSet[t] || failedSet[t]
			}
			switch {
			case failed:
				c.Status, c.Reason = StatusRejected, ReasonFailsOnOriginal
				out.findings = append(out.findings, Finding{Function: c.Func, InvariantID: c.ID, Description: c.Desc, Output: firstLinesOf(res.Output, 30)})
				_ = ws.remove(u.candPath(c))
			case !ran:
				c.Status, c.Reason = StatusRejected, ReasonCompileError+": the tests did not run"
				_ = ws.remove(u.candPath(c))
			default:
				live = append(live, c)
			}
		}
	}

	// 3. Mutate the changed functions and record who kills what.
	forgeTests := map[string]bool{}
	for _, c := range live {
		for _, t := range c.Tests {
			forgeTests[t] = true
		}
	}
	var outcomes []*mutantOutcome
	owner := map[*mutantOutcome]*Func{}
	for _, fn := range u.funcs {
		mt := out.metric(fn.File, fn.Name)
		mutants, err := f.mutantsFor(u, fn)
		if err != nil {
			return err
		}
		orig, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(fn.File)))
		if err != nil {
			return err
		}
		for _, m := range mutants {
			if budgetGone || vctx.Err() != nil {
				budgetGone = true
				out.partial = true
				mt.skipped++
				continue
			}
			res, err := f.evalMutant(vctx, ws, spec, orig, m)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if vctx.Err() != nil {
					budgetGone = true
					out.partial = true
					mt.skipped++
					continue
				}
				return err
			}
			if res.BuildFailed {
				mt.invalid++
				continue
			}
			o := &mutantOutcome{m: m, kills: map[string]bool{}}
			for _, name := range res.Failed {
				if forgeTests[testName(u.lang, name)] {
					o.kills[testName(u.lang, name)] = true
				} else {
					o.exist = true
				}
			}
			if len(res.Failed) == 0 && (res.PackageFailed || res.Timeout) {
				o.exist = true
			}
			outcomes = append(outcomes, o)
			owner[o] = fn
		}
	}

	// 4. Keep the smallest set of candidates that kills new mutants.
	candKills := map[string]map[*mutantOutcome]bool{}
	testKills := map[string]map[*mutantOutcome]bool{}
	for _, o := range outcomes {
		for t := range o.kills {
			if testKills[t] == nil {
				testKills[t] = map[*mutantOutcome]bool{}
			}
			testKills[t][o] = true
			for _, c := range live {
				if containsStr(c.Tests, t) {
					if candKills[c.ID] == nil {
						candKills[c.ID] = map[*mutantOutcome]bool{}
					}
					candKills[c.ID][o] = true
				}
			}
		}
	}
	covered := map[*mutantOutcome]bool{}
	selected := map[string]bool{}
	marginal := map[string]map[string]int{} // cand -> test -> new kills.
	for {
		var best *stateCand
		bestGain := 0
		for _, c := range live {
			if selected[c.ID] {
				continue
			}
			gain := 0
			for o := range candKills[c.ID] {
				if !o.exist && !covered[o] {
					gain++
				}
			}
			if gain > bestGain || (gain == bestGain && gain > 0 && best != nil && c.ID < best.ID) {
				best, bestGain = c, gain
			}
		}
		if best == nil || bestGain == 0 {
			break
		}
		selected[best.ID] = true
		fresh := map[*mutantOutcome]bool{}
		for o := range candKills[best.ID] {
			if !o.exist && !covered[o] {
				fresh[o] = true
			}
		}
		marginal[best.ID] = map[string]int{}
		for _, t := range best.Tests {
			for o := range testKills[t] {
				if fresh[o] {
					marginal[best.ID][t]++
				}
			}
		}
		for o := range fresh {
			covered[o] = true
		}
	}
	for _, c := range live {
		switch {
		case selected[c.ID]:
			c.Status, c.Reason = StatusKept, ReasonKilledNew
		case len(outcomes) == 0 && budgetGone:
			c.Status, c.Reason = StatusRejected, ReasonNotRun
		case len(outcomes) == 0:
			c.Status, c.Reason = StatusRejected, ReasonNoMutants
		case len(candKills[c.ID]) == 0:
			c.Status, c.Reason = StatusRejected, ReasonVacuous
		default:
			c.Status, c.Reason = StatusRejected, ReasonRedundant
		}
	}

	// 5. Per-function metrics.
	for _, o := range outcomes {
		fn := owner[o]
		mt := out.metric(fn.File, fn.Name)
		mt.total++
		if o.exist {
			mt.before++
		}
		if o.exist || covered[o] {
			mt.after++
		} else {
			mt.survived = append(mt.survived, SurvivedInfo{ID: o.m.ID, Line: o.m.Line, Operator: o.m.Operator, Description: o.m.Description})
		}
	}
	for _, c := range live {
		if !selected[c.ID] {
			continue
		}
		for _, t := range c.Tests {
			kind := "property"
			if isFuzzName(c, t) {
				kind = "fuzz"
			}
			k := fkey(c.File, c.Func)
			out.added[k] = append(out.added[k], TestAdded{Name: t, InvariantID: c.ID, Kind: kind, NewKills: marginal[c.ID][t]})
		}
	}
	for _, mt := range out.metrics {
		sort.Slice(mt.survived, func(i, j int) bool { return mt.survived[i].Line < mt.survived[j].Line })
	}
	return nil
}

func isFuzzName(c *stateCand, name string) bool { return containsStr(c.Fuzz, name) }

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// testName reduces a runner-reported name to the name used in bookkeeping.
func testName(lang Language, name string) string {
	if lang == LangPython {
		return testBase(name)
	}
	return name
}

func toSet(names []string, lang Language) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[testName(lang, n)] = true
	}
	return m
}

func firstLinesOf(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// mutantsFor generates mutants of one function from the original source.
func (f *Forge) mutantsFor(u *unit, fn *Func) ([]Mutant, error) {
	if fn.Lang == LangGo {
		return goMutants(u.pkg, fn, f.opts.MaxMutantsPerFunction), nil
	}
	data, err := os.ReadFile(filepath.Join(f.root, filepath.FromSlash(fn.File)))
	if err != nil {
		return nil, err
	}
	return textMutants(fn.Lang, string(data), fn, f.opts.MaxMutantsPerFunction), nil
}

// evalMutant writes the mutant into the workspace, runs the tests and
// restores the original file before returning, including when the runner
// panics.
func (f *Forge) evalMutant(ctx context.Context, ws *workspace, spec RunSpec, original []byte, m Mutant) (res RunResult, err error) {
	if err = ws.write(m.File, m.Source); err != nil {
		return res, err
	}
	defer func() {
		if rerr := ws.write(m.File, original); rerr != nil {
			err = errors.Join(err, rerr)
		}
	}()
	return f.runner.Run(ctx, spec)
}

// install writes the kept tests next to the code. Files are created
// exclusively, so an existing test file is never overwritten.
func (f *Forge) install(st *runState, ld *loaded, out *valOutput) error {
	groups := map[string][]*stateCand{}
	var files []string
	for _, c := range st.Candidates {
		if c.Status != StatusKept {
			continue
		}
		if _, ok := groups[c.File]; !ok {
			files = append(files, c.File)
		}
		groups[c.File] = append(groups[c.File], c)
	}
	sort.Strings(files)
	manifest := filepath.Join(f.runDir(st.ID), "installed.json")
	var installed []string
	for _, file := range files {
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
		var rel string
		if f.opts.DryRun {
			rel = finalTestPath(lang, file, "")
			dst := filepath.Join(f.runDir(st.ID), "staged", filepath.FromSlash(rel))
			if err := mkdirAllFor(dst); err != nil {
				return err
			}
			if err := writeFileAtomic(dst, data); err != nil {
				return err
			}
		} else {
			for n := 1; ; n++ {
				suffix := ""
				if n > 1 {
					suffix = fmt.Sprint(n)
				}
				rel = finalTestPath(lang, file, suffix)
				abs := filepath.Join(f.root, filepath.FromSlash(rel))
				fh, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
				if errors.Is(err, os.ErrExist) {
					continue
				}
				if err != nil {
					return err
				}
				_, werr := fh.Write(data)
				if err := errors.Join(werr, fh.Close()); err != nil {
					_ = os.Remove(abs)
					return err
				}
				break
			}
			installed = append(installed, rel)
			if err := writeJSONAtomic(manifest, map[string]any{"run": st.ID, "files": installed}); err != nil {
				return err
			}
		}
		for _, c := range groups[file] {
			k := fkey(c.File, c.Func)
			for i := range out.added[k] {
				if out.added[k][i].InvariantID == c.ID {
					out.added[k][i].File = rel
				}
			}
		}
	}
	if f.opts.DryRun && len(files) > 0 {
		out.warnings = append(out.warnings, "dry run: the kept tests were not installed; see the staged files under .atlas/invariants/"+st.ID+"/staged/")
	}
	return nil
}
