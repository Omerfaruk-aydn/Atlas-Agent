package debugger

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Suggestion is one debuggable command found in a repository.
type Suggestion struct {
	Kind    Kind   `json:"kind"`
	Command string `json:"command"`
	Why     string `json:"why"`
}

// ResolveLaunch turns a user- or model-supplied target into a LaunchSpec
// for the right adapter. target may be a command line the way a developer
// would type it:
//
//	go test ./pkg/parser -run TestParseEmpty
//	go run ./cmd/server --port 8080
//	pytest tests/test_api.py::test_login -x
//	python scripts/migrate.py --dry-run
//	npm run build
//	node server.js
//
// or a bare path (main.go, script.py, app.js, a package directory), a
// pytest node id (tests/test_a.py::test_b), or a Go test name (TestFoo,
// located by searching the repository). extraArgs are appended to the
// program's own arguments. hint forces the language when the target alone
// is ambiguous.
func ResolveLaunch(root, target string, hint Kind, extraArgs []string) (LaunchSpec, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return LaunchSpec{}, err
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return LaunchSpec{}, fmt.Errorf("no debug target given.%s", suggestionText(root))
	}
	toks, err := splitCommand(target)
	if err != nil {
		return LaunchSpec{}, err
	}
	if len(toks) == 0 {
		return LaunchSpec{}, errors.New("empty debug target")
	}

	var spec LaunchSpec
	switch cmdName(toks[0]) {
	case "go":
		spec, err = resolveGoCommand(root, toks[1:], extraArgs)
	case "pytest", "py.test":
		spec, err = pytestSpec(root, toks[1:], extraArgs)
	case "python", "python3", "py":
		spec, err = pythonCommand(root, toks[1:], extraArgs)
	case "npm", "yarn", "pnpm":
		spec, err = packageScriptSpec(root, cmdName(toks[0]), toks[1:], extraArgs)
	case "npx":
		spec, err = npxSpec(root, toks[1:], extraArgs)
	case "jest", "vitest", "mocha":
		spec, err = npxSpec(root, toks, extraArgs)
	case "node", "nodejs":
		spec, err = nodeCommand(root, toks[1:], extraArgs)
	default:
		spec, err = resolveBareTarget(root, toks, hint, extraArgs)
	}
	if err != nil {
		return LaunchSpec{}, err
	}
	if spec.Display == "" {
		spec.Display = target
	}
	return spec, nil
}

// ResolveAttach builds an attach spec for an existing process. Callers are
// responsible for obtaining the user's permission first.
func ResolveAttach(root string, kind Kind, pid int) (LaunchSpec, error) {
	if pid <= 0 {
		return LaunchSpec{}, fmt.Errorf("invalid process id %d", pid)
	}
	root, _ = filepath.Abs(root)
	switch kind {
	case KindGo:
		return LaunchSpec{
			Kind: KindGo, Request: "attach", Dir: root, AdapterID: "atlas-agent", PID: pid,
			Display:   "attach to Go process " + strconv.Itoa(pid),
			Arguments: map[string]any{"mode": "local", "processId": pid},
		}, nil
	case KindPython:
		return LaunchSpec{
			Kind: KindPython, Request: "attach", Dir: root, AdapterID: "debugpy", PID: pid,
			Display:   "attach to Python process " + strconv.Itoa(pid),
			Arguments: map[string]any{"processId": pid, "justMyCode": false},
		}, nil
	}
	return LaunchSpec{}, fmt.Errorf("attaching to a running %s process by PID is not supported; start the program under the debugger with the start action instead", kind)
}

// cmdName reduces an executable token to its lowercase base name without
// extension: "C:\\Python\\python.exe" becomes "python".
func cmdName(tok string) string {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(tok, "\\", "/")))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

// splitCommand splits a command line into words honouring single and double
// quotes. Backslashes are literal (so Windows paths survive) except for an
// escaped quote inside double quotes.
func splitCommand(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inWord := false
	var quote rune
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else if r == '\\' && quote == '"' && i+1 < len(runes) && runes[i+1] == '"' {
				cur.WriteRune('"')
				i++
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in debug target")
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out, nil
}

func absPath(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, filepath.FromSlash(p))
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// ---- Go ----

// goTestFlags maps `go test` flags to the test binary's -test.* flags.
var goTestFlags = map[string]string{
	"run": "-test.run", "v": "-test.v", "count": "-test.count", "timeout": "-test.timeout",
	"short": "-test.short", "bench": "-test.bench", "benchtime": "-test.benchtime", "cpu": "-test.cpu",
	"parallel": "-test.parallel", "failfast": "-test.failfast", "shuffle": "-test.shuffle", "benchmem": "-test.benchmem",
}

var goBoolTestFlags = map[string]bool{"v": true, "short": true, "failfast": true, "benchmem": true}

// goBuildFlags are build flags that take a value ("-tags x") or not
// ("-race"); they go to the compiler through the adapter's buildFlags.
var goBuildFlags = map[string]bool{
	"tags": true, "gcflags": true, "ldflags": true, "mod": true, "trimpath": false, "race": false, "msan": false, "asan": false, "a": false,
}

type goFlagParse struct {
	pkg        string
	testArgs   []string
	buildFlags []string
	progArgs   []string
	positional []string
}

// parseGoFlags splits a `go test` / `go run` argument list.
func parseGoFlags(args []string, testMode bool) (goFlagParse, error) {
	var p goFlagParse
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-args" || a == "--" {
			p.progArgs = append(p.progArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			if testMode {
				p.positional = append(p.positional, a)
				continue
			}
			// go run: first positional is the package/file, the rest are
			// the program's arguments.
			p.positional = append(p.positional, a)
			p.progArgs = append(p.progArgs, args[i+1:]...)
			break
		}
		name := strings.TrimLeft(a, "-")
		val, hasVal := "", false
		if k, v, ok := strings.Cut(name, "="); ok {
			name, val, hasVal = k, v, true
		}
		if testMode {
			if tf, ok := goTestFlags[name]; ok {
				if goBoolTestFlags[name] {
					if hasVal {
						p.testArgs = append(p.testArgs, tf+"="+val)
					} else {
						p.testArgs = append(p.testArgs, tf)
					}
					continue
				}
				if !hasVal {
					if i+1 >= len(args) {
						return p, fmt.Errorf("go test flag -%s needs a value", name)
					}
					i++
					val = args[i]
				}
				p.testArgs = append(p.testArgs, tf+"="+val)
				continue
			}
		}
		if takesVal, ok := goBuildFlags[name]; ok {
			if takesVal && !hasVal {
				if i+1 >= len(args) {
					return p, fmt.Errorf("go flag -%s needs a value", name)
				}
				i++
				val = args[i]
				hasVal = true
			}
			if hasVal {
				p.buildFlags = append(p.buildFlags, "-"+name+"="+val)
			} else {
				p.buildFlags = append(p.buildFlags, "-"+name)
			}
			continue
		}
		return p, fmt.Errorf("unsupported go flag %q: use plain -run, -v, -count, -timeout, -tags and -race, or pass program arguments after -args", a)
	}
	return p, nil
}

func resolveGoCommand(root string, args []string, extra []string) (LaunchSpec, error) {
	if len(args) == 0 {
		return LaunchSpec{}, errors.New("expected `go test ...` or `go run ...`")
	}
	switch args[0] {
	case "test":
		return goTestSpec(root, args[1:], extra)
	case "run":
		return goRunSpec(root, args[1:], extra)
	}
	return LaunchSpec{}, fmt.Errorf("go %s cannot be debugged; use `go test ...` or `go run ...`", args[0])
}

func goTestSpec(root string, args, extra []string) (LaunchSpec, error) {
	p, err := parseGoFlags(args, true)
	if err != nil {
		return LaunchSpec{}, err
	}
	pattern := "."
	switch len(p.positional) {
	case 0:
	case 1:
		pattern = p.positional[0]
	default:
		return LaunchSpec{}, errors.New("a Go debug session covers a single package; give exactly one package")
	}
	dir, err := goPackageDir(root, pattern)
	if err != nil {
		return LaunchSpec{}, err
	}
	if !dirHasTests(dir) {
		return LaunchSpec{}, fmt.Errorf("no _test.go files in %s", dir)
	}
	testArgs := p.testArgs
	if !hasPrefixArg(testArgs, "-test.count") {
		testArgs = append(testArgs, "-test.count=1")
	}
	if !hasPrefixArg(testArgs, "-test.timeout") {
		// The default 10 minute test timeout counts time spent stopped at a
		// breakpoint; a debugging session must not abort a test for that.
		testArgs = append(testArgs, "-test.timeout=30m")
	}
	testArgs = append(testArgs, p.progArgs...)
	testArgs = append(testArgs, extra...)
	return LaunchSpec{
		Kind: KindGo, Request: "launch", Dir: dir, AdapterID: "atlas-agent",
		Display: "go test " + strings.Join(args, " "),
		Arguments: goArguments(map[string]any{
			"mode": "test", "program": dir, "args": testArgs,
		}, p.buildFlags),
	}, nil
}

func goRunSpec(root string, args, extra []string) (LaunchSpec, error) {
	p, err := parseGoFlags(args, false)
	if err != nil {
		return LaunchSpec{}, err
	}
	if len(p.positional) == 0 {
		return LaunchSpec{}, errors.New("go run needs a package directory or .go file")
	}
	prog := p.positional[0]
	var program, dir string
	if strings.HasSuffix(prog, ".go") {
		program = absPath(root, prog)
		if !isFile(program) {
			return LaunchSpec{}, fmt.Errorf("%s does not exist", program)
		}
		dir = filepath.Dir(program)
	} else {
		d, err := goPackageDir(root, prog)
		if err != nil {
			return LaunchSpec{}, err
		}
		program, dir = d, d
	}
	progArgs := append(append([]string{}, p.progArgs...), extra...)
	a := map[string]any{"mode": "debug", "program": program}
	if len(progArgs) > 0 {
		a["args"] = progArgs
	}
	return LaunchSpec{
		Kind: KindGo, Request: "launch", Dir: dir, AdapterID: "atlas-agent",
		Display:   "go run " + strings.Join(args, " "),
		Arguments: goArguments(a, p.buildFlags),
	}, nil
}

func goArguments(a map[string]any, buildFlags []string) map[string]any {
	a["stopOnEntry"] = true
	a["outputMode"] = "remote"
	if len(buildFlags) > 0 {
		a["buildFlags"] = strings.Join(buildFlags, " ")
	}
	return a
}

func hasPrefixArg(args []string, prefix string) bool {
	for _, a := range args {
		if a == prefix || strings.HasPrefix(a, prefix+"=") {
			return true
		}
	}
	return false
}

// goPackageDir resolves a package pattern (./pkg, ., an import path under
// the module, or an absolute directory) to a directory.
func goPackageDir(root, pattern string) (string, error) {
	if strings.Contains(pattern, "...") {
		return "", fmt.Errorf("%q matches many packages; a debug session runs a single package, so name one directory", pattern)
	}
	candidate := absPath(root, pattern)
	if isDir(candidate) {
		return candidate, nil
	}
	if mod := goModulePath(root); mod != "" && (pattern == mod || strings.HasPrefix(pattern, mod+"/")) {
		d := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(pattern, mod), "/")))
		if isDir(d) {
			return d, nil
		}
	}
	return "", fmt.Errorf("package %q not found under %s", pattern, root)
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

func goModulePath(root string) string {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	if m := moduleLine.FindSubmatch(b); m != nil {
		return strings.Trim(string(m[1]), `"`)
	}
	return ""
}

func dirHasTests(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}

var skipWalkDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, ".venv": true, "venv": true,
	"__pycache__": true, "dist": true, "build": true, ".atlas": true,
}

// findGoTest locates the directory holding `func name(` in a _test.go file.
func findGoTest(root, name string) ([]string, error) {
	re := regexp.MustCompile(`(?m)^func\s+` + regexp.QuoteMeta(name) + `\s*\(`)
	var dirs []string
	seen := map[string]bool{}
	count := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipWalkDirs[d.Name()] && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		count++
		if count > 20000 {
			return filepath.SkipAll
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		if re.Match(b) {
			dir := filepath.Dir(path)
			if !seen[dir] {
				seen[dir] = true
				dirs = append(dirs, dir)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(dirs)
	return dirs, nil
}

// ---- Python ----

var pytestNodeID = regexp.MustCompile(`^[^\s:]+\.py(::[^\s]+)+$`)

func pytestSpec(root string, args, extra []string) (LaunchSpec, error) {
	all := append(append([]string{}, args...), extra...)
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		file, _, _ := strings.Cut(a, "::")
		if strings.HasSuffix(file, ".py") && !isFile(absPath(root, file)) {
			return LaunchSpec{}, fmt.Errorf("test file %s does not exist under %s", file, root)
		}
	}
	return pythonLaunch(root, "module", "pytest", all, "pytest "+strings.Join(args, " ")), nil
}

func pythonCommand(root string, args, extra []string) (LaunchSpec, error) {
	// Skip interpreter flags such as -u or -X dev before the script/-m.
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") && args[i] != "-m" {
		i++
	}
	if i >= len(args) {
		return LaunchSpec{}, errors.New("expected a script or -m module after python")
	}
	if args[i] == "-m" {
		if i+1 >= len(args) {
			return LaunchSpec{}, errors.New("python -m needs a module name")
		}
		mod, rest := args[i+1], append(append([]string{}, args[i+2:]...), extra...)
		return pythonLaunch(root, "module", mod, rest, "python -m "+mod+" "+strings.Join(args[i+2:], " ")), nil
	}
	script := absPath(root, args[i])
	if !isFile(script) {
		return LaunchSpec{}, fmt.Errorf("script %s does not exist", script)
	}
	rest := append(append([]string{}, args[i+1:]...), extra...)
	return pythonLaunch(root, "program", script, rest, "python "+strings.Join(args, " ")), nil
}

func pythonLaunch(root, key, value string, args []string, display string) LaunchSpec {
	a := map[string]any{
		key:               value,
		"cwd":             root,
		"console":         "internalConsole",
		"justMyCode":      false,
		"stopOnEntry":     true,
		"redirectOutput":  true,
		"showReturnValue": true,
	}
	if len(args) > 0 {
		a["args"] = args
	}
	return LaunchSpec{Kind: KindPython, Request: "launch", Dir: root, AdapterID: "debugpy", Display: strings.TrimSpace(display), Arguments: a}
}

// ---- Node ----

type packageJSON struct {
	Scripts map[string]string `json:"scripts"`
}

func readPackageJSON(root string) (packageJSON, error) {
	var pj packageJSON
	b, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return pj, fmt.Errorf("no package.json in %s", root)
	}
	if err := json.Unmarshal(b, &pj); err != nil {
		return pj, fmt.Errorf("package.json is not valid JSON: %w", err)
	}
	return pj, nil
}

func nodeLaunch(root string, extra map[string]any, display string) LaunchSpec {
	a := map[string]any{
		"type":                     "pwa-node",
		"request":                  "launch",
		"name":                     "Atlas debug",
		"cwd":                      root,
		"console":                  "internalConsole",
		"stopOnEntry":              true,
		"outputCapture":            "std",
		"autoAttachChildProcesses": true,
		"skipFiles":                []string{"<node_internals>/**"},
	}
	for k, v := range extra {
		a[k] = v
	}
	return LaunchSpec{Kind: KindNode, Request: "launch", Dir: root, AdapterID: "pwa-node", Display: display, Arguments: a, ExpectChild: true}
}

var pmBuiltinScripts = map[string]bool{"test": true, "start": true, "stop": true, "restart": true}

func packageScriptSpec(root, pm string, args, extra []string) (LaunchSpec, error) {
	pj, err := readPackageJSON(root)
	if err != nil {
		return LaunchSpec{}, err
	}
	var script string
	var rest []string
	switch {
	case len(args) == 0:
		return LaunchSpec{}, fmt.Errorf("%s needs a script name; scripts: %s", pm, scriptNames(pj))
	case args[0] == "run" || args[0] == "run-script":
		if len(args) < 2 {
			return LaunchSpec{}, fmt.Errorf("%s run needs a script name; scripts: %s", pm, scriptNames(pj))
		}
		script, rest = args[1], args[2:]
	case pm == "npm" && !pmBuiltinScripts[args[0]]:
		return LaunchSpec{}, fmt.Errorf("npm %s is not a script command; use `npm run <script>` (scripts: %s)", args[0], scriptNames(pj))
	default:
		script, rest = args[0], args[1:]
	}
	if _, ok := pj.Scripts[script]; !ok {
		return LaunchSpec{}, fmt.Errorf("package.json has no %q script; scripts: %s", script, scriptNames(pj))
	}
	rtArgs := []string{"run", script}
	if pm == "yarn" {
		rtArgs = []string{script}
	}
	if pm == "npm" && pmBuiltinScripts[script] && (len(args) > 0 && args[0] == script) {
		rtArgs = []string{script}
	}
	if len(rest) > 0 && rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) > 0 || len(extra) > 0 {
		if pm == "npm" || pm == "pnpm" {
			rtArgs = append(rtArgs, "--")
		}
		rtArgs = append(rtArgs, rest...)
		rtArgs = append(rtArgs, extra...)
	}
	return nodeLaunch(root, map[string]any{"runtimeExecutable": pm, "runtimeArgs": rtArgs},
		pm+" "+strings.Join(args, " ")), nil
}

func scriptNames(pj packageJSON) string {
	if len(pj.Scripts) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(pj.Scripts))
	for n := range pj.Scripts {
		names = append(names, n)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func npxSpec(root string, args, extra []string) (LaunchSpec, error) {
	if len(args) == 0 {
		return LaunchSpec{}, errors.New("npx needs a command")
	}
	all := append(append([]string{}, args...), extra...)
	// Jest runs test files in worker processes by default, where breakpoints
	// in the test process are never hit.
	if args[0] == "jest" && !hasPrefixArg(all, "--runInBand") && !hasPrefixArg(all, "-i") {
		all = append(all, "--runInBand")
	}
	if args[0] == "vitest" && !hasPrefixArg(all, "--no-file-parallelism") && !hasPrefixArg(all, "--pool") {
		all = append(all, "--pool=forks", "--poolOptions.forks.singleFork")
	}
	return nodeLaunch(root, map[string]any{"runtimeExecutable": "npx", "runtimeArgs": all},
		"npx "+strings.Join(args, " ")), nil
}

func nodeCommand(root string, args, extra []string) (LaunchSpec, error) {
	var rtArgs []string
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		rtArgs = append(rtArgs, args[i])
		i++
	}
	if i >= len(args) {
		return LaunchSpec{}, errors.New("expected a script file after node")
	}
	script := absPath(root, args[i])
	if !isFile(script) {
		return LaunchSpec{}, fmt.Errorf("script %s does not exist", script)
	}
	progArgs := append(append([]string{}, args[i+1:]...), extra...)
	a := map[string]any{"program": script}
	if len(rtArgs) > 0 {
		a["runtimeArgs"] = rtArgs
	}
	if len(progArgs) > 0 {
		a["args"] = progArgs
	}
	return nodeLaunch(root, a, "node "+strings.Join(args, " ")), nil
}

// ---- bare targets ----

var goTestName = regexp.MustCompile(`^(Test|Benchmark|Example|Fuzz)[A-Za-z0-9_]*$`)

func resolveBareTarget(root string, toks []string, hint Kind, extra []string) (LaunchSpec, error) {
	first := toks[0]
	rest := append(append([]string{}, toks[1:]...), extra...)

	if pytestNodeID.MatchString(first) {
		return pytestSpec(root, toks, extra)
	}
	switch strings.ToLower(filepath.Ext(first)) {
	case ".py":
		return pythonCommand(root, toks, extra)
	case ".js", ".mjs", ".cjs":
		return nodeCommand(root, toks, extra)
	case ".go":
		if strings.HasSuffix(first, "_test.go") {
			return goTestSpec(root, append([]string{filepath.Dir(absPath(root, first))}, toks[1:]...), extra)
		}
		return goRunSpec(root, toks, extra)
	}
	if goTestName.MatchString(first) {
		dirs, err := findGoTest(root, first)
		if err != nil {
			return LaunchSpec{}, err
		}
		switch len(dirs) {
		case 0:
			return LaunchSpec{}, fmt.Errorf("no Go test named %s found under %s", first, root)
		case 1:
			return goTestSpec(root, append([]string{dirs[0], "-run", "^" + first + "$"}, toks[1:]...), extra)
		default:
			return LaunchSpec{}, fmt.Errorf("go test %s exists in several packages (%s); give the package, e.g. `go test ./pkg -run %s`", first, strings.Join(relAll(root, dirs), ", "), first)
		}
	}
	if p := absPath(root, first); isDir(p) {
		switch {
		case hint == KindPython:
			return LaunchSpec{}, fmt.Errorf("%s is a directory; name a script or a pytest target", first)
		case hint == KindNode || (hint == "" && isFile(filepath.Join(p, "package.json")) && !isFile(filepath.Join(p, "go.mod"))):
			return LaunchSpec{}, fmt.Errorf("%s is a directory; name a script file or `npm run <script>`", first)
		}
		if dirHasGoFiles(p) {
			return goRunSpec(root, append([]string{p}, rest...), nil)
		}
	}
	return LaunchSpec{}, fmt.Errorf("cannot tell how to debug %q: use a command such as `go test ./pkg -run TestX`, `pytest tests/test_a.py::test_b`, `python script.py`, `node app.js` or `npm run <script>`.%s", first, suggestionText(root))
}

func dirHasGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".go") && !strings.HasSuffix(e.Name(), "_test.go") {
			return true
		}
	}
	return false
}

func relAll(root string, dirs []string) []string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		if r, err := filepath.Rel(root, d); err == nil {
			out[i] = "./" + filepath.ToSlash(r)
		} else {
			out[i] = d
		}
	}
	return out
}

// DetectLanguages reports which supported languages a repository uses,
// judged by marker files.
func DetectLanguages(root string) []Kind {
	var out []Kind
	if isFile(filepath.Join(root, "go.mod")) {
		out = append(out, KindGo)
	}
	for _, m := range []string{"pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", "pytest.ini", "tox.ini", "Pipfile"} {
		if isFile(filepath.Join(root, m)) {
			out = append(out, KindPython)
			break
		}
	}
	if isFile(filepath.Join(root, "package.json")) {
		out = append(out, KindNode)
	}
	return out
}

// SuggestLaunches lists debuggable commands inferred from the repository:
// Go packages with tests and main packages, pytest, and package.json
// scripts. It is advisory; ResolveLaunch accepts any command it can parse.
func SuggestLaunches(root string) []Suggestion {
	var out []Suggestion
	for _, k := range DetectLanguages(root) {
		switch k {
		case KindGo:
			if dirHasTests(root) {
				out = append(out, Suggestion{KindGo, "go test . -run <TestName>", "the module root has tests"})
			}
			for _, sub := range []string{"cmd", "internal", "pkg"} {
				entries, _ := os.ReadDir(filepath.Join(root, sub))
				for _, e := range entries {
					if !e.IsDir() {
						continue
					}
					d := filepath.Join(root, sub, e.Name())
					if sub == "cmd" && dirHasGoFiles(d) {
						out = append(out, Suggestion{KindGo, "go run ./cmd/" + e.Name(), "main package"})
					} else if dirHasTests(d) && len(out) < 12 {
						out = append(out, Suggestion{KindGo, "go test ./" + sub + "/" + e.Name() + " -run <TestName>", "package has tests"})
					}
				}
			}
			if dirHasGoFiles(root) {
				out = append(out, Suggestion{KindGo, "go run .", "main package at the module root"})
			}
		case KindPython:
			out = append(out, Suggestion{KindPython, "pytest <file>::<test_name>", "Python project"})
		case KindNode:
			if pj, err := readPackageJSON(root); err == nil {
				names := make([]string, 0, len(pj.Scripts))
				for n := range pj.Scripts {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					out = append(out, Suggestion{KindNode, "npm run " + n, "package.json script: " + pj.Scripts[n]})
				}
			}
		}
	}
	return out
}

func suggestionText(root string) string {
	sugg := SuggestLaunches(root)
	if len(sugg) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(" Candidates found in this repository:")
	for i, s := range sugg {
		if i >= 8 {
			break
		}
		fmt.Fprintf(&b, "\n- %s", s.Command)
	}
	return b.String()
}
