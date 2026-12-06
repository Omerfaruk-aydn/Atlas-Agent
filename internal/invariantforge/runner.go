package invariantforge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

// RunSpec describes one test run inside a workspace.
type RunSpec struct {
	Dir     string // Workspace root to run in.
	Lang    Language
	Package string   // Go: package directory relative to Dir ("." for the root).
	Filter  []string // Restrict to these test names (empty means all).
	Timeout time.Duration
	// TSRunner is "vitest" or "jest" for TypeScript runs.
	TSRunner string
}

// RunResult is the outcome of a test run, reduced to what mutation needs.
type RunResult struct {
	// BuildFailed reports that the code did not compile (or collect), so no
	// test verdict exists.
	BuildFailed bool
	// Timeout reports that the run hit its deadline.
	Timeout bool
	// Failed and Passed list top-level test names.
	Failed []string
	Passed []string
	// PackageFailed reports a failing package with no failing test, for
	// example a panic in setup code or a killed run.
	PackageFailed bool
	Output        string
}

// Runner executes tests. The default implementation shells out to the
// language's toolchain; tests inject failing runners to check cleanup.
type Runner interface {
	Run(ctx context.Context, spec RunSpec) (RunResult, error)
}

// ToolchainRunner runs go, pytest, and vitest or jest.
type ToolchainRunner struct{}

// Run implements Runner.
func (ToolchainRunner) Run(ctx context.Context, spec RunSpec) (RunResult, error) {
	if spec.Timeout <= 0 {
		spec.Timeout = 30 * time.Second
	}
	switch spec.Lang {
	case LangGo:
		return runGo(ctx, spec)
	case LangPython:
		return runPython(ctx, spec)
	case LangTS:
		return runTS(ctx, spec)
	}
	return RunResult{}, fmt.Errorf("unsupported language %q", spec.Lang)
}

var goCompileRE = regexp.MustCompile(`\.go:\d+:\d+:`)

type goEvent struct {
	Action     string `json:"Action"`
	Package    string `json:"Package"`
	Test       string `json:"Test"`
	Output     string `json:"Output"`
	ImportPath string `json:"ImportPath"`
}

func execCapture(ctx context.Context, dir string, timeout time.Duration, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func runGo(ctx context.Context, spec RunSpec) (RunResult, error) {
	if _, err := exec.LookPath("go"); err != nil {
		return RunResult{}, errors.New("the go toolchain is not on PATH")
	}
	pkg := "./" + strings.TrimPrefix(spec.Package, "./")
	if spec.Package == "" || spec.Package == "." {
		pkg = "."
	}
	args := []string{"test", "-json", "-vet=off", "-count=1", "-timeout", spec.Timeout.String()}
	if len(spec.Filter) > 0 {
		args = append(args, "-run", "^("+strings.Join(spec.Filter, "|")+")$")
	}
	args = append(args, pkg)
	runCtx, cancel := context.WithTimeout(ctx, spec.Timeout+30*time.Second)
	defer cancel()
	stdout, stderr, err := execCapture(runCtx, spec.Dir, spec.Timeout, "go", args...)
	if ctx.Err() != nil {
		return RunResult{}, ctx.Err()
	}
	var res RunResult
	failed, passed := map[string]bool{}, map[string]bool{}
	var out strings.Builder
	buildFail := false
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 0, 256*1024), 4<<20)
	for sc.Scan() {
		var ev goEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if ev.Output != "" && out.Len() < 64<<10 {
			out.WriteString(ev.Output)
		}
		switch ev.Action {
		case "build-fail":
			buildFail = true
		case "pass", "fail", "skip":
			if ev.Test == "" {
				if ev.Action == "fail" {
					res.PackageFailed = true
				}
				continue
			}
			top, _, _ := strings.Cut(ev.Test, "/")
			switch ev.Action {
			case "fail":
				failed[top] = true
			case "pass":
				passed[top] = true
			}
		}
	}
	res.Output = out.String()
	if len(stdout) == 0 && err != nil {
		res.Output = strings.TrimSpace(string(stderr))
		res.BuildFailed = true
	}
	text := res.Output
	if buildFail || strings.Contains(text, "[build failed]") || strings.Contains(text, "[setup failed]") || (res.PackageFailed && len(failed) == 0 && goCompileRE.MatchString(text) && !strings.Contains(text, "panic:")) {
		res.BuildFailed = true
	}
	if strings.Contains(text, "test timed out after") || runCtx.Err() != nil {
		res.Timeout = true
		for _, name := range runningTests(text) {
			failed[name] = true
		}
	}
	for n := range failed {
		res.Failed = append(res.Failed, n)
		delete(passed, n)
	}
	for n := range passed {
		res.Passed = append(res.Passed, n)
	}
	sort.Strings(res.Failed)
	sort.Strings(res.Passed)
	if len(res.Failed) > 0 {
		res.PackageFailed = false
	}
	return res, nil
}

var runningRE = regexp.MustCompile(`(?m)^\s+((?:Test|Fuzz|Example|Benchmark)\w*)(?:/\S*)? \(`)

// runningTests extracts the tests named by a go test timeout panic.
func runningTests(out string) []string {
	i := strings.Index(out, "running tests:")
	if i < 0 {
		return nil
	}
	var names []string
	for _, m := range runningRE.FindAllStringSubmatch(out[i:], -1) {
		names = append(names, m[1])
	}
	return names
}

func findPython() (string, error) {
	for _, n := range []string{"python3", "python", "py"} {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("python is not on PATH")
}

var pytestLineRE = regexp.MustCompile(`(?m)^(FAILED|ERROR|PASSED) (\S+?)(?:\[[^\]]*\])?(?: - .*)?\r?$`)

// parsePytest fills res from pytest's short summary (-rfEp) and exit code.
func parsePytest(res *RunResult, stdout string, exit int) {
	stdout = strings.ReplaceAll(stdout, "\r\n", "\n")
	failed, passed := map[string]bool{}, map[string]bool{}
	for _, m := range pytestLineRE.FindAllStringSubmatch(stdout, -1) {
		switch m[1] {
		case "PASSED":
			passed[m[2]] = true
		case "FAILED":
			failed[m[2]] = true
		case "ERROR":
			res.BuildFailed = true
		}
	}
	switch exit {
	case 2, 3, 4, 5:
		res.BuildFailed = true
	}
	for n := range failed {
		res.Failed = append(res.Failed, n)
	}
	for n := range passed {
		if !failed[n] {
			res.Passed = append(res.Passed, n)
		}
	}
}

func runPython(ctx context.Context, spec RunSpec) (RunResult, error) {
	py, err := findPython()
	if err != nil {
		return RunResult{}, err
	}
	args := []string{"-m", "pytest", "-q", "--tb=no", "-rfEp", "-p", "no:cacheprovider", "--disable-warnings"}
	if len(spec.Filter) > 0 {
		args = append(args, "-k", strings.Join(spec.Filter, " or "))
	}
	runCtx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	stdout, stderr, runErr := execCapture(runCtx, spec.Dir, spec.Timeout, py, args...)
	if ctx.Err() != nil {
		return RunResult{}, ctx.Err()
	}
	res := RunResult{Output: truncate(string(stdout)+string(stderr), 64<<10)}
	if runCtx.Err() != nil {
		res.Timeout = true
	}
	exit := -1
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		exit = exitErr.ExitCode()
	} else if runErr != nil && !res.Timeout {
		return res, runErr
	} else if runErr == nil {
		exit = 0
	}
	parsePytest(&res, string(stdout), exit)
	sort.Strings(res.Failed)
	sort.Strings(res.Passed)
	if res.Timeout && len(res.Failed) == 0 {
		res.PackageFailed = true
	}
	return res, nil
}

type jsRun struct {
	TestResults []struct {
		Name             string `json:"name"`
		Status           string `json:"status"`
		Message          string `json:"message"`
		AssertionResults []struct {
			Title    string `json:"title"`
			FullName string `json:"fullName"`
			Status   string `json:"status"`
		} `json:"assertionResults"`
	} `json:"testResults"`
}

func runTS(ctx context.Context, spec RunSpec) (RunResult, error) {
	npx, err := exec.LookPath("npx")
	if err != nil {
		return RunResult{}, errors.New("npx is not on PATH")
	}
	var args []string
	switch spec.TSRunner {
	case "jest":
		args = []string{"--no-install", "jest", "--json", "--silent"}
		if len(spec.Filter) > 0 {
			args = append(args, "-t", "("+strings.Join(regexQuoteAll(spec.Filter), "|")+")")
		}
	default:
		args = []string{"--no-install", "vitest", "run", "--reporter=json"}
		if len(spec.Filter) > 0 {
			args = append(args, "-t", "("+strings.Join(regexQuoteAll(spec.Filter), "|")+")")
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, spec.Timeout)
	defer cancel()
	stdout, stderr, _ := execCapture(runCtx, spec.Dir, spec.Timeout, npx, args...)
	if ctx.Err() != nil {
		return RunResult{}, ctx.Err()
	}
	res := RunResult{Output: truncate(string(stderr)+string(stdout), 64<<10)}
	if runCtx.Err() != nil {
		res.Timeout = true
		res.PackageFailed = true
		return res, nil
	}
	parseJSRun(&res, stdout)
	return res, nil
}

// parseJSRun fills res from the JSON report of vitest or jest.
func parseJSRun(res *RunResult, stdout []byte) {
	start := bytes.Index(stdout, []byte(`{"numTotalTestSuites"`))
	if start < 0 {
		start = bytes.IndexByte(stdout, '{')
	}
	var run jsRun
	if start < 0 || json.NewDecoder(bytes.NewReader(stdout[start:])).Decode(&run) != nil {
		res.BuildFailed = true
		return
	}
	for _, suite := range run.TestResults {
		if suite.Status == "failed" && len(suite.AssertionResults) == 0 {
			res.BuildFailed = true
		}
		for _, a := range suite.AssertionResults {
			name := a.Title
			if name == "" {
				name = a.FullName
			}
			switch a.Status {
			case "failed":
				res.Failed = append(res.Failed, name)
			case "passed":
				res.Passed = append(res.Passed, name)
			}
		}
	}
	sort.Strings(res.Failed)
	sort.Strings(res.Passed)
}

func regexQuoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = regexp.QuoteMeta(s)
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// testBase returns the test name as it appears in forge bookkeeping: the last
// path element for pytest node ids, the name itself otherwise.
func testBase(name string) string {
	if i := strings.LastIndex(name, "::"); i >= 0 {
		name = name[i+2:]
	}
	return path.Base(name)
}
