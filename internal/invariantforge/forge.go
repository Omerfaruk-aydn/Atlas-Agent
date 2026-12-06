package invariantforge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	defaultMaxFunctions = 8
	defaultMaxMutants   = 24
	defaultTimeout      = 5 * time.Minute
	defaultRunTimeout   = 30 * time.Second
)

// Forge runs the analyze, generate, validate and report stages. A run's
// state lives in .atlas/invariants/<id>/ so the stages can be separate tool
// calls.
type Forge struct {
	opts   Options
	root   string
	runner Runner
	now    func() time.Time
}

// stateFunc is the persisted identity of a changed function.
type stateFunc struct {
	Name      string   `json:"name"`
	File      string   `json:"file"`
	Language  Language `json:"language"`
	Signature string   `json:"signature"`
	Start     int      `json:"start_line"`
	End       int      `json:"end_line"`
	FileHash  string   `json:"file_hash"`
	Callers   []string `json:"callers,omitempty"`
}

// stateCand is the persisted form of a candidate.
type stateCand struct {
	ID      string        `json:"id"`
	Func    string        `json:"function"`
	File    string        `json:"file"`
	Kind    InvariantKind `json:"kind"`
	Desc    string        `json:"description"`
	Source  string        `json:"source"`
	Imports []string      `json:"imports"`
	Code    string        `json:"code"`
	Tests   []string      `json:"tests"`
	Fuzz    []string      `json:"fuzz,omitempty"`
	Status  string        `json:"status"`
	Reason  string        `json:"reason,omitempty"`
}

type runState struct {
	ID         string       `json:"id"`
	Root       string       `json:"root"`
	Base       string       `json:"base"`
	Created    time.Time    `json:"created"`
	TSRunner   string       `json:"ts_runner,omitempty"`
	Functions  []stateFunc  `json:"functions"`
	Candidates []*stateCand `json:"candidates"`
	Warnings   []string     `json:"warnings"`
	Report     *Report      `json:"report,omitempty"`
}

var idRE = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{4}$`)

// New validates the options and returns a Forge.
func New(opts Options) (*Forge, error) {
	if strings.TrimSpace(opts.Root) == "" {
		return nil, errors.New("root is required")
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("root %s is not a directory", root)
	}
	if opts.ID != "" && !idRE.MatchString(opts.ID) {
		return nil, fmt.Errorf("invalid run id %q", opts.ID)
	}
	if opts.MaxFunctions <= 0 {
		opts.MaxFunctions = defaultMaxFunctions
	}
	if opts.MaxMutantsPerFunction <= 0 {
		opts.MaxMutantsPerFunction = defaultMaxMutants
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.RunTimeout <= 0 {
		opts.RunTimeout = defaultRunTimeout
	}
	f := &Forge{opts: opts, root: root, runner: opts.Runner, now: time.Now}
	if f.runner == nil {
		f.runner = ToolchainRunner{}
	}
	for i, p := range f.opts.Paths {
		f.opts.Paths[i] = filepath.ToSlash(p)
	}
	return f, nil
}

func newRunID(now time.Time) string {
	var b [2]byte
	_, _ = rand.Read(b[:])
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

func (f *Forge) runDir(id string) string {
	return filepath.Join(f.root, ".atlas", "invariants", id)
}

func (f *Forge) saveState(st *runState) error {
	dir := f.runDir(st.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeJSONAtomic(filepath.Join(dir, "state.json"), st)
}

func (f *Forge) loadState(id string) (*runState, error) {
	if id == "" {
		return nil, errors.New("run id is required (run analyze first)")
	}
	if !idRE.MatchString(id) {
		return nil, fmt.Errorf("invalid run id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(f.runDir(id), "state.json"))
	if err != nil {
		return nil, fmt.Errorf("run %s not found: %w", id, err)
	}
	var st runState
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("run %s has a corrupt state file: %w", id, err)
	}
	return &st, nil
}

func writeJSONAtomic(p string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(p, append(data, '\n'))
}

func writeFileAtomic(p string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), p); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Analyze detects the changed functions and derives candidate invariants.
// It writes nothing outside .atlas/invariants/<id>/.
func (f *Forge) Analyze(ctx context.Context) (*Report, error) {
	started := f.now()
	ld := newLoaded(f.root)
	var funcs []*Func
	var err error
	if len(f.opts.Functions) > 0 {
		funcs, err = ld.findNamed(f.opts.Functions, f.opts.Paths)
	} else {
		funcs, err = ld.detectChanged(ctx, f.opts)
	}
	if err != nil {
		return nil, err
	}
	st := &runState{ID: f.opts.ID, Root: f.root, Base: f.opts.Base, Created: started}
	if st.ID == "" {
		st.ID = newRunID(started)
	}
	if st.Base == "" {
		st.Base = "HEAD"
	}
	if len(funcs) > f.opts.MaxFunctions {
		st.Warnings = append(st.Warnings, fmt.Sprintf("%d changed functions found; only the first %d are processed (raise max_functions)", len(funcs), f.opts.MaxFunctions))
		funcs = funcs[:f.opts.MaxFunctions]
	}
	if len(funcs) == 0 {
		st.Warnings = append(st.Warnings, "no changed functions in supported files (.go, .py, .ts) were found")
	}

	env := detectEnv(ctx, f.root, funcs)
	st.TSRunner = env.tsRunner
	st.Warnings = append(st.Warnings, env.warnings...)

	changed := map[string]bool{}
	for _, fn := range funcs {
		changed[fn.File+"\x00"+fn.Name] = true
	}
	seen := map[string]bool{}
	for _, fn := range funcs {
		hash, err := fileHash(f.root, fn.File)
		if err != nil {
			return nil, err
		}
		sf := stateFunc{Name: fn.Name, File: fn.File, Language: fn.Lang, Signature: fn.Signature, Start: fn.Start, End: fn.End, FileHash: hash}
		var cands []*candidate
		switch fn.Lang {
		case LangGo:
			pkg, err := ld.goPkg(path.Dir(fn.File))
			if err != nil {
				return nil, err
			}
			sf.Callers = goCallers(ctx, pkg, fn, f.root)
			cands = deriveGo(pkg, fn, pkg.funcs, sameFileNames(changed, fn.File))
			for _, c := range cands {
				f.uniqueGoName(pkg, c)
			}
		case LangPython:
			if env.pyOK {
				all, _ := ld.functionsInFile(fn.File)
				cands = derivePython(fn, all, sameFileNames(changed, fn.File))
			}
		case LangTS:
			if env.tsOK {
				all, _ := ld.functionsInFile(fn.File)
				cands = deriveTS(fn, all, sameFileNames(changed, fn.File))
			}
		}
		st.Functions = append(st.Functions, sf)
		for _, c := range cands {
			key := fn.File + "\x00" + c.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			st.Candidates = append(st.Candidates, toStateCand(c))
		}
	}
	if err := f.saveState(st); err != nil {
		return nil, err
	}
	rep := f.buildReport(st, nil, "analyzed", f.now().Sub(started))
	st.Report = rep
	return rep, f.persistReport(st, rep)
}

func sameFileNames(changed map[string]bool, file string) map[string]bool {
	out := map[string]bool{}
	for k := range changed {
		if f, name, ok := strings.Cut(k, "\x00"); ok && f == file {
			out[name] = true
		}
	}
	return out
}

func fileHash(root, rel string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return "", err
	}
	return sha256hex(data), nil
}

func toStateCand(c *candidate) *stateCand {
	sc := &stateCand{
		ID: c.ID, Func: c.Func.Name, File: c.Func.File, Kind: c.Kind, Desc: c.Desc, Source: c.Source,
		Imports: c.Imports, Code: c.Code, Tests: c.Tests, Status: "candidate",
	}
	for n := range c.Fuzz {
		sc.Fuzz = append(sc.Fuzz, n)
	}
	sort.Strings(sc.Fuzz)
	return sc
}

// uniqueGoName renames the candidate when its generated identifiers already
// exist in the package (for example from an earlier forge run).
func (f *Forge) uniqueGoName(pkg *goPkg, c *candidate) {
	taken := func(id string) bool {
		for _, n := range []string{"TestForge_" + id, "FuzzForge_" + id, "forgeCheck_" + id, "forgeGen_" + id} {
			if pkg.idents[n] {
				return true
			}
		}
		return false
	}
	if !taken(c.ID) {
		return
	}
	for i := 2; ; i++ {
		id := fmt.Sprintf("%s%d", c.ID, i)
		if !taken(id) {
			renameCandidate(c, id)
			return
		}
	}
}

func renameCandidate(c *candidate, id string) {
	old := c.ID
	for _, p := range []string{"TestForge_", "FuzzForge_", "forgeCheck_", "forgeGen_"} {
		c.Code = strings.ReplaceAll(c.Code, p+old, p+id)
	}
	for i, t := range c.Tests {
		c.Tests[i] = strings.ReplaceAll(t, "Forge_"+old, "Forge_"+id)
	}
	fz := map[string]bool{}
	for n := range c.Fuzz {
		fz[strings.ReplaceAll(n, "Forge_"+old, "Forge_"+id)] = true
	}
	c.Fuzz = fz
	c.ID = id
}

// toolEnv describes which optional toolchains are usable.
type toolEnv struct {
	pyOK, tsOK bool
	tsRunner   string
	warnings   []string
}

func detectEnv(ctx context.Context, root string, funcs []*Func) toolEnv {
	var env toolEnv
	var hasPy, hasTS bool
	for _, fn := range funcs {
		hasPy = hasPy || fn.Lang == LangPython
		hasTS = hasTS || fn.Lang == LangTS
	}
	if hasPy {
		if py, err := findPython(); err != nil {
			env.warnings = append(env.warnings, "Python functions skipped: python is not on PATH")
		} else if err := exec.CommandContext(ctx, py, "-c", "import hypothesis, pytest").Run(); err != nil {
			env.warnings = append(env.warnings, "Python functions skipped: hypothesis and pytest must be installed")
		} else {
			env.pyOK = true
		}
	}
	if hasTS {
		data, err := os.ReadFile(filepath.Join(root, "package.json"))
		var pkg struct {
			Deps    map[string]string `json:"dependencies"`
			DevDeps map[string]string `json:"devDependencies"`
		}
		if err == nil {
			_ = json.Unmarshal(data, &pkg)
		}
		has := func(n string) bool { _, a := pkg.Deps[n]; _, b := pkg.DevDeps[n]; return a || b }
		switch {
		case has("vitest"):
			env.tsRunner = "vitest"
		case has("jest"):
			env.tsRunner = "jest"
		}
		switch {
		case env.tsRunner == "":
			env.warnings = append(env.warnings, "TypeScript functions skipped: no vitest or jest in package.json")
		case !has("fast-check"):
			env.warnings = append(env.warnings, "TypeScript functions skipped: fast-check is not a dependency")
		default:
			if _, err := exec.LookPath("npx"); err != nil {
				env.warnings = append(env.warnings, "TypeScript functions skipped: npx is not on PATH")
			} else {
				env.tsOK = true
			}
		}
	}
	return env
}

// Run performs analyze, generate and validate in one call.
func (f *Forge) Run(ctx context.Context) (*Report, error) {
	rep, err := f.Analyze(ctx)
	if err != nil {
		return nil, err
	}
	f.opts.ID = rep.ID
	if _, err := f.Generate(ctx, f.opts.Proposals); err != nil {
		return nil, err
	}
	return f.Validate(ctx)
}

// LoadReport reads the stored report of a run.
func LoadReport(root, id string) (*Report, error) {
	if !idRE.MatchString(id) {
		return nil, fmt.Errorf("invalid run id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(root, ".atlas", "invariants", id, "report.json"))
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// Report returns the stored report for the run set in Options.ID.
func (f *Forge) Report() (*Report, error) {
	if f.opts.ID == "" {
		return nil, errors.New("run id is required")
	}
	return LoadReport(f.root, f.opts.ID)
}

// ListRuns returns the ids of stored runs, newest first.
func ListRuns(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, ".atlas", "invariants"))
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && idRE.MatchString(e.Name()) {
			ids = append(ids, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}
