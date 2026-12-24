package debugger

import (
	"context"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Kind names the language a debug adapter serves.
type Kind string

// Supported adapters.
const (
	KindGo     Kind = "go"
	KindPython Kind = "python"
	KindNode   Kind = "node"
)

// ParseKind normalizes a user- or model-supplied language name.
func ParseKind(s string) (Kind, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "go", "golang", "delve", "dlv":
		return KindGo, true
	case "python", "py", "python3", "debugpy":
		return KindPython, true
	case "node", "nodejs", "js", "javascript", "typescript", "ts", "js-debug":
		return KindNode, true
	}
	return "", false
}

// AdapterName is the human name of the adapter that serves k.
func (k Kind) AdapterName() string {
	switch k {
	case KindGo:
		return "Delve (dlv dap)"
	case KindPython:
		return "debugpy"
	case KindNode:
		return "js-debug"
	}
	return string(k)
}

// AdapterMissingError reports that the adapter for a language is not
// installed or not usable. Its message is install guidance meant to be shown
// to the user as is; callers must not treat it as a crash.
type AdapterMissingError struct {
	Kind     Kind
	Adapter  string
	Reason   string
	Guidance string
}

func (e *AdapterMissingError) Error() string {
	msg := fmt.Sprintf("The %s debug adapter for %s is not available", e.Adapter, e.Kind)
	if e.Reason != "" {
		msg += " (" + e.Reason + ")"
	}
	return msg + ". " + e.Guidance
}

// adapterCommand is a resolved adapter process: what to run and with which
// arguments. "{host}" and "{port}" in Args are replaced with the loopback
// address the session reserved for the adapter to listen on.
type adapterCommand struct {
	Path string
	Args []string
	// Python is the interpreter chosen for debugpy, passed to the launch
	// request so the debuggee runs under the same interpreter.
	Python string
}

// debugpyChecks caches "is debugpy importable" per interpreter, because the
// probe spawns a Python process.
var debugpyChecks sync.Map // interpreter path -> error (nil when importable)

// resolveAdapter finds the adapter for kind. cwd is the project directory,
// used to prefer a project virtual environment for Python.
func resolveAdapter(ctx context.Context, kind Kind, opts Options, cwd string) (adapterCommand, error) {
	switch kind {
	case KindGo:
		return resolveDelve(opts)
	case KindPython:
		return resolveDebugpy(ctx, opts, cwd)
	case KindNode:
		return resolveJSDebug(opts)
	}
	return adapterCommand{}, fmt.Errorf("unsupported language %q: supported languages are go, python and node", kind)
}

func resolveDelve(opts Options) (adapterCommand, error) {
	missing := func(reason string) error {
		return &AdapterMissingError{
			Kind: KindGo, Adapter: KindGo.AdapterName(), Reason: reason,
			Guidance: "Install it with `go install github.com/go-delve/delve/cmd/dlv@latest` (it lands in GOPATH/bin) and make sure that directory is on PATH, or set the debugger dlv_path option.",
		}
	}
	path := opts.DlvPath
	if path != "" {
		if _, err := os.Stat(path); err != nil {
			return adapterCommand{}, missing("dlv_path " + path + ": " + err.Error())
		}
		return adapterCommand{Path: path, Args: []string{"dap", "--listen", "{host}:{port}"}}, nil
	}
	if p, err := exec.LookPath("dlv"); err == nil {
		return adapterCommand{Path: p, Args: []string{"dap", "--listen", "{host}:{port}"}}, nil
	}
	for _, dir := range goBinDirs() {
		candidate := filepath.Join(dir, "dlv"+ExeSuffix())
		if _, err := os.Stat(candidate); err == nil {
			return adapterCommand{Path: candidate, Args: []string{"dap", "--listen", "{host}:{port}"}}, nil
		}
	}
	return adapterCommand{}, missing("dlv not found on PATH or in GOPATH/bin")
}

func goBinDirs() []string {
	var dirs []string
	if gobin := os.Getenv("GOBIN"); gobin != "" {
		dirs = append(dirs, gobin)
	}
	if gopath := build.Default.GOPATH; gopath != "" {
		for _, p := range filepath.SplitList(gopath) {
			dirs = append(dirs, filepath.Join(p, "bin"))
		}
	}
	return dirs
}

func resolveDebugpy(ctx context.Context, opts Options, cwd string) (adapterCommand, error) {
	python, err := findPython(opts, cwd)
	if err != nil {
		return adapterCommand{}, err
	}
	if cached, ok := debugpyChecks.Load(python); ok {
		if cerr, _ := cached.(error); cerr != nil {
			return adapterCommand{}, cerr
		}
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		out, runErr := exec.CommandContext(probeCtx, python, "-c", "import debugpy.adapter").CombinedOutput()
		cancel()
		if runErr != nil {
			reason := strings.TrimSpace(lastLine(string(out)))
			if reason == "" {
				reason = runErr.Error()
			}
			merr := &AdapterMissingError{
				Kind: KindPython, Adapter: KindPython.AdapterName(), Reason: reason,
				Guidance: fmt.Sprintf("Install it into the interpreter that runs the project with `%s -m pip install debugpy` (or into the project's virtual environment), or set the debugger python_path option to an interpreter that has it.", python),
			}
			// Only a definite "module missing" answer is cached; a timeout or
			// a transient failure should be retried.
			if strings.Contains(string(out), "No module named") {
				debugpyChecks.Store(python, merr)
			}
			return adapterCommand{}, merr
		}
		debugpyChecks.Store(python, error(nil))
	}
	return adapterCommand{
		Path:   python,
		Args:   []string{"-m", "debugpy.adapter", "--host", "{host}", "--port", "{port}"},
		Python: python,
	}, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// findPython picks the interpreter: explicit option, the active virtual
// environment, a project .venv or venv, then PATH.
func findPython(opts Options, cwd string) (string, error) {
	if opts.PythonPath != "" {
		if _, err := os.Stat(opts.PythonPath); err != nil {
			if p, lerr := exec.LookPath(opts.PythonPath); lerr == nil {
				return p, nil
			}
			return "", &AdapterMissingError{
				Kind: KindPython, Adapter: KindPython.AdapterName(), Reason: "python_path " + opts.PythonPath + " does not exist",
				Guidance: "Fix the debugger python_path option or remove it to auto-detect an interpreter.",
			}
		}
		return opts.PythonPath, nil
	}
	venvBin := "bin"
	exe := "python"
	if runtime.GOOS == "windows" {
		venvBin, exe = "Scripts", "python.exe"
	}
	var venvs []string
	if v := os.Getenv("VIRTUAL_ENV"); v != "" {
		venvs = append(venvs, v)
	}
	if cwd != "" {
		venvs = append(venvs, filepath.Join(cwd, ".venv"), filepath.Join(cwd, "venv"))
	}
	for _, v := range venvs {
		candidate := filepath.Join(v, venvBin, exe)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	names := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		names = []string{"python", "python3", "py"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", &AdapterMissingError{
		Kind: KindPython, Adapter: KindPython.AdapterName(), Reason: "no Python interpreter found on PATH",
		Guidance: "Install Python 3, then `python -m pip install debugpy`, or set the debugger python_path option.",
	}
}

const jsDebugGuidance = "Download a js-debug release (the js-debug-dap-*.tar.gz asset from https://github.com/microsoft/vscode-js-debug/releases), extract it, and point the debugger js_debug_path option (or the ATLAS_JS_DEBUG environment variable) at js-debug/src/dapDebugServer.js. A VS Code installation that includes the JavaScript Debugger extension is detected automatically."

func resolveJSDebug(opts Options) (adapterCommand, error) {
	missing := func(reason string) error {
		return &AdapterMissingError{Kind: KindNode, Adapter: KindNode.AdapterName(), Reason: reason, Guidance: jsDebugGuidance}
	}
	node := opts.NodePath
	if node == "" {
		p, err := exec.LookPath("node")
		if err != nil {
			return adapterCommand{}, &AdapterMissingError{
				Kind: KindNode, Adapter: KindNode.AdapterName(), Reason: "node not found on PATH",
				Guidance: "Install Node.js 18 or newer, or set the debugger node_path option. " + jsDebugGuidance,
			}
		}
		node = p
	}

	explicit := opts.JSDebugPath
	if explicit == "" {
		explicit = os.Getenv("ATLAS_JS_DEBUG")
	}
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return adapterCommand{}, missing("js_debug_path " + explicit + ": " + err.Error())
		}
		return jsDebugCommand(node, explicit), nil
	}
	if p, err := exec.LookPath("js-debug-adapter"); err == nil {
		return adapterCommand{Path: p, Args: []string{"{port}", "{host}"}}, nil
	}
	for _, candidate := range jsDebugCandidates() {
		if _, err := os.Stat(candidate); err == nil {
			return jsDebugCommand(node, candidate), nil
		}
	}
	return adapterCommand{}, missing("dapDebugServer.js not found")
}

func jsDebugCommand(node, path string) adapterCommand {
	if strings.HasSuffix(strings.ToLower(path), ".js") {
		return adapterCommand{Path: node, Args: []string{path, "{port}", "{host}"}}
	}
	return adapterCommand{Path: path, Args: []string{"{port}", "{host}"}}
}

// jsDebugCandidates lists the places a js-debug server is commonly found,
// newest first.
func jsDebugCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var out []string
	out = append(out, filepath.Join(home, ".atlas", "js-debug", "js-debug", "src", "dapDebugServer.js"))
	for _, ext := range []string{".vscode", ".vscode-insiders", ".cursor", ".vscode-oss", ".windsurf"} {
		matches, _ := filepath.Glob(filepath.Join(home, ext, "extensions", "ms-vscode.js-debug-*", "src", "dapDebugServer.js"))
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		out = append(out, matches...)
	}
	return out
}

// AdapterStatus reports whether one adapter is usable, for diagnostics and
// the investigation start message.
type AdapterStatus struct {
	Kind      Kind
	Adapter   string
	Available bool
	Detail    string
}

// CheckAdapters probes every supported adapter without launching anything.
func CheckAdapters(ctx context.Context, opts Options, cwd string) []AdapterStatus {
	var out []AdapterStatus
	for _, k := range []Kind{KindGo, KindPython, KindNode} {
		st := AdapterStatus{Kind: k, Adapter: k.AdapterName()}
		cmd, err := resolveAdapter(ctx, k, opts, cwd)
		if err != nil {
			if detail, ok := NativeStatus(k, opts, LaunchSpec{Kind: k, Request: "launch", Dir: cwd}); ok {
				st.Available = true
				st.Detail = detail + " (no external adapter needed)"
			} else {
				st.Detail = err.Error()
			}
		} else {
			st.Available = true
			st.Detail = cmd.Path
		}
		out = append(out, st)
	}
	return out
}
