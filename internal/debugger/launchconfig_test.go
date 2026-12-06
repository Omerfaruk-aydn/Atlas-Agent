package debugger

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
}

func goFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":                         "module example.com/app\n\ngo 1.21\n",
		"main.go":                        "package main\n\nfunc main() {}\n",
		"cmd/server/main.go":             "package main\n\nfunc main() {}\n",
		"internal/parser/parser.go":      "package parser\n",
		"internal/parser/parser_test.go": "package parser\n\nimport \"testing\"\n\nfunc TestParseEmpty(t *testing.T) {}\n\nfunc TestShared(t *testing.T) {}\n",
		"internal/store/store_test.go":   "package store\n\nimport \"testing\"\n\nfunc TestShared(t *testing.T) {}\n",
	})
	return root
}

func TestResolveGoTestCommand(t *testing.T) {
	t.Parallel()
	root := goFixture(t)
	spec, err := ResolveLaunch(root, "go test ./internal/parser -run TestParseEmpty -v -tags integration -race", "", nil)
	require.NoError(t, err)
	require.Equal(t, KindGo, spec.Kind)
	require.Equal(t, "launch", spec.Request)
	dir := filepath.Join(root, "internal", "parser")
	require.Equal(t, dir, spec.Dir)
	require.Equal(t, "test", spec.Arguments["mode"])
	require.Equal(t, dir, spec.Arguments["program"])
	args := spec.Arguments["args"].([]string)
	require.Contains(t, args, "-test.run=TestParseEmpty")
	require.Contains(t, args, "-test.v")
	require.Contains(t, args, "-test.count=1")
	require.Contains(t, args, "-test.timeout=30m")
	require.Equal(t, "-tags=integration -race", spec.Arguments["buildFlags"])
	require.Equal(t, true, spec.Arguments["stopOnEntry"])
}

func TestResolveGoTestByBareName(t *testing.T) {
	t.Parallel()
	root := goFixture(t)
	spec, err := ResolveLaunch(root, "TestParseEmpty", "", nil)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "internal", "parser"), spec.Dir)
	require.Contains(t, spec.Arguments["args"], "-test.run=^TestParseEmpty$")

	_, err = ResolveLaunch(root, "TestShared", "", nil)
	require.ErrorContains(t, err, "several packages")
	require.ErrorContains(t, err, "./internal/parser")

	_, err = ResolveLaunch(root, "TestNoSuchThing", "", nil)
	require.ErrorContains(t, err, "no Go test named")
}

func TestResolveGoRunAndErrors(t *testing.T) {
	t.Parallel()
	root := goFixture(t)
	spec, err := ResolveLaunch(root, `go run ./cmd/server --port 8080 "two words"`, "", []string{"-v"})
	require.NoError(t, err)
	require.Equal(t, "debug", spec.Arguments["mode"])
	require.Equal(t, filepath.Join(root, "cmd", "server"), spec.Arguments["program"])
	require.Equal(t, []string{"--port", "8080", "two words", "-v"}, spec.Arguments["args"])

	spec, err = ResolveLaunch(root, "main.go", "", nil)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "main.go"), spec.Arguments["program"])

	_, err = ResolveLaunch(root, "go test ./...", "", nil)
	require.ErrorContains(t, err, "single package")
	_, err = ResolveLaunch(root, "go build ./...", "", nil)
	require.ErrorContains(t, err, "cannot be debugged")
	_, err = ResolveLaunch(root, "go test ./internal/missing", "", nil)
	require.ErrorContains(t, err, "not found")
	_, err = ResolveLaunch(root, "go test ./cmd/server", "", nil)
	require.ErrorContains(t, err, "no _test.go")
	_, err = ResolveLaunch(root, "go test -coverprofile=x ./internal/parser", "", nil)
	require.ErrorContains(t, err, "unsupported go flag")
	_, err = ResolveLaunch(root, "", "", nil)
	require.ErrorContains(t, err, "no debug target")
	require.ErrorContains(t, err, "go run ./cmd/server")
}

func TestResolveGoTestFlagsAndModulePath(t *testing.T) {
	t.Parallel()
	root := goFixture(t)
	spec, err := ResolveLaunch(root, "go test example.com/app/internal/parser -run=TestShared -count 3 -timeout 5m -args -foo", "", nil)
	require.NoError(t, err)
	args := spec.Arguments["args"].([]string)
	require.Contains(t, args, "-test.run=TestShared")
	require.Contains(t, args, "-test.count=3")
	require.Contains(t, args, "-test.timeout=5m")
	require.Equal(t, "-foo", args[len(args)-1])
	require.NotContains(t, args, "-test.count=1")
}

func TestResolvePytestAndPython(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"pyproject.toml":     "[tool.pytest.ini_options]\n",
		"tests/test_api.py":  "def test_login():\n    pass\n",
		"scripts/migrate.py": "print('x')\n",
	})

	spec, err := ResolveLaunch(root, "pytest tests/test_api.py::test_login -x -k login", "", nil)
	require.NoError(t, err)
	require.Equal(t, KindPython, spec.Kind)
	require.Equal(t, "pytest", spec.Arguments["module"])
	require.Equal(t, []string{"tests/test_api.py::test_login", "-x", "-k", "login"}, spec.Arguments["args"])
	require.Equal(t, root, spec.Arguments["cwd"])
	require.Equal(t, false, spec.Arguments["justMyCode"])

	// A bare node id.
	spec, err = ResolveLaunch(root, "tests/test_api.py::test_login", "", nil)
	require.NoError(t, err)
	require.Equal(t, "pytest", spec.Arguments["module"])

	spec, err = ResolveLaunch(root, "python -m pytest tests -q", "", nil)
	require.NoError(t, err)
	require.Equal(t, "pytest", spec.Arguments["module"])
	require.Equal(t, []string{"tests", "-q"}, spec.Arguments["args"])

	spec, err = ResolveLaunch(root, "python scripts/migrate.py --dry-run", "", nil)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "scripts", "migrate.py"), spec.Arguments["program"])
	require.Equal(t, []string{"--dry-run"}, spec.Arguments["args"])

	spec, err = ResolveLaunch(root, `C:\Python311\python.exe -u scripts/migrate.py`, "", nil)
	require.NoError(t, err)
	require.Contains(t, spec.Arguments["program"], "migrate.py")

	_, err = ResolveLaunch(root, "pytest tests/test_missing.py::test_a", "", nil)
	require.ErrorContains(t, err, "does not exist")
	_, err = ResolveLaunch(root, "python nosuch.py", "", nil)
	require.ErrorContains(t, err, "does not exist")
}

func TestResolveNodeCommands(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"package.json": `{"scripts":{"build":"tsc","test":"jest","start":"node server.js"}}`,
		"server.js":    "console.log(1)\n",
	})

	spec, err := ResolveLaunch(root, "npm run build", "", nil)
	require.NoError(t, err)
	require.Equal(t, KindNode, spec.Kind)
	require.True(t, spec.ExpectChild)
	require.Equal(t, "npm", spec.Arguments["runtimeExecutable"])
	require.Equal(t, []string{"run", "build"}, spec.Arguments["runtimeArgs"])
	require.Equal(t, "pwa-node", spec.Arguments["type"])

	spec, err = ResolveLaunch(root, "npm test", "", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"test"}, spec.Arguments["runtimeArgs"])

	spec, err = ResolveLaunch(root, "npm run build -- --watch", "", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"run", "build", "--", "--watch"}, spec.Arguments["runtimeArgs"])

	spec, err = ResolveLaunch(root, "node --max-old-space-size=4096 server.js --port 3000", "", nil)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "server.js"), spec.Arguments["program"])
	require.Equal(t, []string{"--max-old-space-size=4096"}, spec.Arguments["runtimeArgs"])
	require.Equal(t, []string{"--port", "3000"}, spec.Arguments["args"])

	spec, err = ResolveLaunch(root, "server.js", "", nil)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(root, "server.js"), spec.Arguments["program"])

	spec, err = ResolveLaunch(root, "npx jest src/a.test.js -t login", "", nil)
	require.NoError(t, err)
	require.Contains(t, spec.Arguments["runtimeArgs"], "--runInBand", "jest workers would hide breakpoints")

	_, err = ResolveLaunch(root, "npm run deploy", "", nil)
	require.ErrorContains(t, err, "no \"deploy\" script")
	require.ErrorContains(t, err, "build, start, test")
	_, err = ResolveLaunch(root, "npm install", "", nil)
	require.ErrorContains(t, err, "not a script command")
}

func TestResolveAttach(t *testing.T) {
	t.Parallel()
	spec, err := ResolveAttach(t.TempDir(), KindGo, 4242)
	require.NoError(t, err)
	require.Equal(t, "attach", spec.Request)
	require.Equal(t, 4242, spec.PID)
	require.Equal(t, 4242, spec.Arguments["processId"])

	_, err = ResolveAttach(t.TempDir(), KindNode, 4242)
	require.ErrorContains(t, err, "not supported")
	_, err = ResolveAttach(t.TempDir(), KindGo, 0)
	require.ErrorContains(t, err, "invalid process id")
}

func TestSuggestLaunchesAndDetectLanguages(t *testing.T) {
	t.Parallel()
	root := goFixture(t)
	writeFiles(t, root, map[string]string{
		"package.json":     `{"scripts":{"dev":"vite"}}`,
		"requirements.txt": "pytest\n",
	})
	require.ElementsMatch(t, []Kind{KindGo, KindPython, KindNode}, DetectLanguages(root))
	var cmds []string
	for _, s := range SuggestLaunches(root) {
		cmds = append(cmds, s.Command)
	}
	require.Contains(t, cmds, "go run ./cmd/server")
	require.Contains(t, cmds, "go run .")
	require.Contains(t, cmds, "npm run dev")
	require.Contains(t, cmds, "pytest <file>::<test_name>")
}

func TestSplitCommand(t *testing.T) {
	t.Parallel()
	got, err := splitCommand(`a "b c" 'd e' f\g C:\x\y "q\"r"`)
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b c", "d e", `f\g`, `C:\x\y`, `q"r`}, got)
	_, err = splitCommand(`a "b`)
	require.Error(t, err)
}

func TestParseKind(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Kind{"Go": KindGo, "dlv": KindGo, "py": KindPython, "JavaScript": KindNode, "ts": KindNode} {
		k, ok := ParseKind(in)
		require.True(t, ok, in)
		require.Equal(t, want, k)
	}
	_, ok := ParseKind("cobol")
	require.False(t, ok)
}

func TestAdapterMissingErrorsAreGuidance(t *testing.T) {
	t.Parallel()
	// Delve: an explicit path that does not exist.
	_, err := resolveDelve(Options{DlvPath: filepath.Join(t.TempDir(), "no-dlv")})
	var missing *AdapterMissingError
	require.ErrorAs(t, err, &missing)
	require.Contains(t, err.Error(), "go install github.com/go-delve/delve/cmd/dlv@latest")

	// js-debug: explicit path missing.
	_, err = resolveJSDebug(Options{NodePath: os.Args[0], JSDebugPath: filepath.Join(t.TempDir(), "x.js")})
	require.ErrorAs(t, err, &missing)
	require.Contains(t, err.Error(), "dapDebugServer.js")

	// python: a missing interpreter path.
	_, err = findPython(Options{PythonPath: filepath.Join(t.TempDir(), "nopython")}, "")
	require.ErrorAs(t, err, &missing)
	require.Contains(t, err.Error(), "python_path")
}

func TestJSDebugCommandForms(t *testing.T) {
	t.Parallel()
	c := jsDebugCommand("/usr/bin/node", "/x/dapDebugServer.js")
	require.Equal(t, "/usr/bin/node", c.Path)
	require.Equal(t, []string{"/x/dapDebugServer.js", "{port}", "{host}"}, c.Args)
	c = jsDebugCommand("/usr/bin/node", "/x/js-debug-adapter")
	require.Equal(t, "/x/js-debug-adapter", c.Path)
	require.Equal(t, []string{"{port}", "{host}"}, c.Args)
}

func TestResolveAdapterUnsupportedKind(t *testing.T) {
	t.Parallel()
	_, err := resolveAdapter(t.Context(), Kind("rust"), Options{}, "")
	require.ErrorContains(t, err, "unsupported language")
}
