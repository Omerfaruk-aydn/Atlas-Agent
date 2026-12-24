package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// Red-team workers in /swarm: test-only write enforcement, attack briefs,
// structured finding parsing, deleted/skipped test detection and gate checks.

const (
	// swarmWorkerKindRed identifies a red-team worker in SwarmWorker.Kind.
	swarmWorkerKindRed = "red"
	// maxSwarmRedTeamSendBacks caps how many times the red-team gate sends the
	// coordinator back for the same state before ending as unresolved.
	maxSwarmRedTeamSendBacks = 2

	// redTeamVerdictClean, redTeamVerdictFindings and redTeamVerdictInvalid
	// are the SwarmWorker.Verdict values surfaced for finished red workers.
	redTeamVerdictClean    = "clean"
	redTeamVerdictFindings = "findings"
	redTeamVerdictInvalid  = "invalid"
)

// redTeamFinding is one defect or surviving mutant reported by a red worker.
type redTeamFinding struct {
	ID           string `json:"id"`
	Technique    string `json:"technique"`
	Severity     string `json:"severity"`
	File         string `json:"file"`
	Test         string `json:"test"`
	Reproduction string `json:"reproduction"`
	Expected     string `json:"expected"`
	Actual       string `json:"actual"`
}

// redTeamResult is the structured JSON reply returned by a red-team worker.
type redTeamResult struct {
	Verdict         string           `json:"verdict"`
	Findings        []redTeamFinding `json:"findings"`
	SurvivedMutants int              `json:"survived_mutants"`
	Summary         string           `json:"summary,omitempty"`
}

// redTeamRunRecord associates a finished red worker with its parsed result.
type redTeamRunRecord struct {
	WorkerID   string
	StartedAt  time.Time
	FinishedAt time.Time
	Result     redTeamResult
}

// redTeamVerdict returns the structured verdict for a finished red-team
// worker ("clean", "findings", or "invalid" when the post-run product-code
// integrity check failed), or "" when the reply is not a red-team result.
func redTeamVerdict(content string) string {
	if hasRedTeamIntegrityViolation(content) {
		return redTeamVerdictInvalid
	}
	if res, ok := parseRedTeamResult(content); ok {
		return res.Verdict
	}
	return ""
}

// parseRedTeamResult parses a red-team worker's JSON reply (optionally
// wrapped in a markdown code fence, and optionally followed by a
// product-code integrity violation block).
func parseRedTeamResult(content string) (redTeamResult, bool) {
	invalid := hasRedTeamIntegrityViolation(content)
	raw := content
	if idx := strings.Index(raw, redTeamIntegrityViolationHeader); idx >= 0 {
		raw = raw[:idx]
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		if _, rest, ok := strings.Cut(raw, "\n"); ok {
			if body, _, ok := strings.Cut(rest, "\n```"); ok {
				raw = strings.TrimSpace(body)
			}
		}
	}
	if !strings.HasPrefix(raw, "{") {
		if invalid {
			return redTeamResult{Verdict: redTeamVerdictInvalid}, true
		}
		return redTeamResult{}, false
	}
	var res redTeamResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		if invalid {
			return redTeamResult{Verdict: redTeamVerdictInvalid}, true
		}
		return redTeamResult{}, false
	}
	res.Verdict = strings.ToLower(strings.TrimSpace(res.Verdict))
	if invalid {
		res.Verdict = redTeamVerdictInvalid
		return res, true
	}
	if res.Verdict != redTeamVerdictClean && res.Verdict != redTeamVerdictFindings {
		return redTeamResult{}, false
	}
	return res, true
}

// redTeamRuns returns parsed results for every finished red worker in
// sessionID, oldest first.
func (b *backgroundRuns) redTeamRuns(sessionID string) []redTeamRunRecord {
	if b == nil || sessionID == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	runs := b.sessionRuns(sessionID)
	var out []redTeamRunRecord
	for _, run := range runs {
		if run.kind != swarmWorkerKindRed || !finished(run) || run.cancelled || run.err != nil || run.response.IsError {
			continue
		}
		res, ok := parseRedTeamResult(run.response.Content)
		if !ok {
			continue
		}
		out = append(out, redTeamRunRecord{
			WorkerID:   run.id,
			StartedAt:  run.started.UTC(),
			FinishedAt: run.finished.UTC(),
			Result:     res,
		})
	}
	return out
}

// redTeamWorkerInstructions returns the system instructions appended to a
// red-team worker.
func redTeamWorkerInstructions(opts config.SwarmRedTeamOptions) string {
	techniques := opts.EffectiveTechniques()
	var b strings.Builder
	b.WriteString("\n\nThis invocation is a RED-TEAM attack worker in /swarm. ")
	b.WriteString("Your job is to break the code the author workers just wrote and prove every real defect with a FAILING test.\n")
	b.WriteString("Hard constraints:\n")
	b.WriteString("- NEVER edit product code. You may ONLY create or modify test files and fuzz corpora inside the workspace, and run test/build commands. Writes to non-test paths are enforced and refused.\n")
	b.WriteString("- Every real finding MUST be delivered as a FAILING test left in the working tree (in a test file) AND reported in the structured JSON result.\n")
	b.WriteString("- Do NOT fix bugs yourself and do NOT weaken existing tests.\n")
	b.WriteString("Enabled attack techniques (" + strings.Join(techniques, ", ") + "):\n")
	for _, tech := range techniques {
		switch tech {
		case "mutation":
			b.WriteString("- mutation: Check whether existing tests catch realistic mutations (flipped conditions, off-by-one boundaries, altered return values). Evaluate mutations via reasoning or an isolated scratch copy; NEVER mutate product files in place. Count surviving mutants in survived_mutants and add failing tests for real gaps.\n")
		case "fuzz":
			b.WriteString("- fuzz: For Go packages, add a native Fuzz* test in *_test.go and run `go test -fuzz=<Name> -fuzztime=5s` (keep -fuzztime short). For other languages, write property-based or randomized input tests.\n")
		case "adversarial":
			b.WriteString("- adversarial: Probe empty/zero values, huge payloads, invalid or edge Unicode, negative numbers, nil/null inputs, path traversal, error paths, and concurrency/race conditions (`go test -race` when available).\n")
		}
	}
	b.WriteString("Return the requested JSON report: verdict=\"clean\" when no defects or failing tests remain, or verdict=\"findings\" with every finding's id, technique, severity, file, test (path::name), reproduction, expected, actual, and survived_mutants.")
	return b.String()
}

// swarmRedTeamBlock is the coordinator's per-step red-team status and loop
// instructions when options.swarm.red_team.enabled is true.
func (c *coordinator) swarmRedTeamBlock(sessionID string) string {
	if c == nil || !c.isSwarmSession(sessionID) {
		return ""
	}
	opts := c.swarmOptions().RedTeam
	if !opts.Enabled {
		return ""
	}
	maxRounds := opts.EffectiveMaxRounds()
	techniques := strings.Join(opts.EffectiveTechniques(), ", ")
	completed := 0
	for _, w := range sharedBackgroundRuns.workers(sessionID) {
		if w.Kind == swarmWorkerKindRed && w.State == "done" {
			completed++
		}
	}
	return fmt.Sprintf(
		"Red team: ENABLED (rounds completed: %d/%d; techniques: %s). "+
			"Loop: after authors finish and before the verifier, start a red worker (agent_name \"test\" or \"security\", red_team=true, run_in_background=true). "+
			"Send every finding back to an author (blue) worker to make the failing test pass WITHOUT deleting, skipping, or weakening it, then run red again. "+
			"Stop red rounds once a red worker returns verdict=\"clean\" or %d rounds ran, then run the verifier. "+
			"If finishing after %d rounds with unresolved findings, list every remaining finding ID in [done] as open (e.g. \"[done] ... open: RT-1, RT-2\").",
		completed, maxRounds, techniques, maxRounds, maxRounds,
	)
}

// jsTSExts lists JavaScript and TypeScript file extensions recognized by the
// red-team test-path guard.
var jsTSExts = map[string]bool{
	".js":  true,
	".jsx": true,
	".ts":  true,
	".tsx": true,
	".mjs": true,
	".cjs": true,
	".mts": true,
	".cts": true,
}

// isAllowedRedTeamPath reports whether targetPath is a test file or fuzz
// corpus strictly inside workspaceRoot. Any path escaping workspaceRoot
// (including via ".." or symlinks) or pointing to product code is refused.
func isAllowedRedTeamPath(workspaceRoot, targetPath string) bool {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return false
	}

	rel, ok := resolvePathInsideWorkspace(workspaceRoot, targetPath)
	if !ok {
		return false
	}

	slashRel := filepath.ToSlash(rel)
	parts := strings.Split(slashRel, "/")
	if len(parts) == 0 {
		return false
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return false
		}
	}

	base := parts[len(parts)-1]
	lowerBase := strings.ToLower(base)
	dirs := parts[:len(parts)-1]

	// Directory-based rules across Go, JS/TS, Python, Rust, Java/Kotlin and fuzz corpora.
	for i, d := range dirs {
		ld := strings.ToLower(d)
		switch ld {
		case "testdata", "__tests__", "tests":
			return true
		case "src":
			if i+1 < len(dirs) && strings.EqualFold(dirs[i+1], "test") {
				return true
			}
		case "fuzz":
			if i+1 < len(dirs) && strings.EqualFold(dirs[i+1], "corpus") {
				return true
			}
		}
	}

	// Go: *_test.go
	if strings.HasSuffix(lowerBase, "_test.go") && len(lowerBase) > len("_test.go") {
		return true
	}

	// Python: test_*.py or *_test.py
	if strings.HasSuffix(lowerBase, ".py") {
		if strings.HasPrefix(lowerBase, "test_") && len(lowerBase) > len("test_.py") {
			return true
		}
		if strings.HasSuffix(lowerBase, "_test.py") && len(lowerBase) > len("_test.py") {
			return true
		}
	}

	// JS/TS: *.test.<ext> or *.spec.<ext>
	ext := strings.ToLower(filepath.Ext(lowerBase))
	if jsTSExts[ext] {
		stem := strings.TrimSuffix(lowerBase, ext)
		if (strings.HasSuffix(stem, ".test") && len(stem) > len(".test")) ||
			(strings.HasSuffix(stem, ".spec") && len(stem) > len(".spec")) {
			return true
		}
	}

	return false
}

// resolvePathInsideWorkspace resolves targetPath against workspaceRoot
// (following symlinks on existing ancestors) and returns the clean relative
// path, or ("", false) when targetPath escapes workspaceRoot.
func resolvePathInsideWorkspace(workspaceRoot, targetPath string) (string, bool) {
	cleanedTarget := filepath.Clean(filepath.FromSlash(targetPath))
	if cleanedTarget == "." || cleanedTarget == ".." {
		return "", false
	}

	if strings.TrimSpace(workspaceRoot) == "" {
		if filepath.IsAbs(cleanedTarget) {
			return "", false
		}
		if cleanedTarget == ".." || strings.HasPrefix(cleanedTarget, ".."+string(filepath.Separator)) {
			return "", false
		}
		return cleanedTarget, true
	}

	absRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", false
	}
	if resolvedRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolvedRoot
	}

	full := cleanedTarget
	if !filepath.IsAbs(full) {
		full = filepath.Join(absRoot, full)
	}
	full = filepath.Clean(full)

	resolved := resolveWithMissingSuffix(full)
	rel, err := filepath.Rel(absRoot, resolved)
	if err != nil || rel == "" || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

// resolveWithMissingSuffix resolves symlinks on the deepest existing ancestor
// of path and re-attaches the non-existent suffix segments.
func resolveWithMissingSuffix(path string) string {
	ancestor := path
	var suffix []string
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return path
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return path
	}
	for i := len(suffix) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, suffix[i])
	}
	return resolved
}

// redTeamWriteToolNames lists tool names whose target paths are restricted to
// test files and fuzz corpora for red-team workers.
var redTeamWriteToolNames = map[string]bool{
	tools.EditToolName:      true,
	tools.WriteToolName:     true,
	tools.MultiEditToolName: true,
	"patch":                 true,
	"apply_patch":           true,
}

// redTeamExtraReadOnlyTools are strictly read-only file, git and team-board
// tools whose permission.CategoryForTool is not CategoryReadOnly (for example
// view/ls use CategoryEdit for out-of-workspace read prompting) but that
// never modify workspace files.
var redTeamExtraReadOnlyTools = map[string]bool{
	tools.ViewToolName:      true,
	tools.LSToolName:        true,
	tools.TeamSendToolName:  true,
	tools.TeamReadToolName:  true,
	tools.GitStatusToolName: true,
	tools.GitDiffToolName:   true,
	tools.GitLogToolName:    true,
	tools.GitBlameToolName:  true,
}

type redTeamToolDecision int

const (
	redTeamToolAllow redTeamToolDecision = iota
	redTeamToolTestPathsOnly
	redTeamToolRefuse
)

// redTeamToolPolicy decides whether a red-team worker may invoke toolName.
// Every tool whose permission.CategoryForTool is not CategoryReadOnly is
// refused, except bash (guarded by the post-run product-code integrity
// check), edit/write/multiedit/patch tools (restricted to test paths), and
// strictly read-only file/git/board tools. The todos tool is also refused so
// red workers cannot mutate the coordinator's plan.
func redTeamToolPolicy(toolName string) redTeamToolDecision {
	raw := strings.TrimSpace(toolName)
	lower := strings.ToLower(raw)
	if redTeamWriteToolNames[lower] {
		return redTeamToolTestPathsOnly
	}
	if lower == tools.BashToolName {
		return redTeamToolAllow
	}
	if lower == tools.TodosToolName {
		return redTeamToolRefuse
	}
	if redTeamExtraReadOnlyTools[raw] || redTeamExtraReadOnlyTools[lower] {
		return redTeamToolAllow
	}
	if permission.CategoryForTool(raw) == permission.CategoryReadOnly {
		return redTeamToolAllow
	}
	return redTeamToolRefuse
}

// redTeamToolGuard wraps a fantasy.AgentTool so red-team workers cannot write
// to non-test files or invoke disallowed mutating tools.
type redTeamToolGuard struct {
	inner         fantasy.AgentTool
	workspaceRoot string
}

func (g *redTeamToolGuard) Info() fantasy.ToolInfo {
	return g.inner.Info()
}

func (g *redTeamToolGuard) ProviderOptions() fantasy.ProviderOptions {
	return g.inner.ProviderOptions()
}

func (g *redTeamToolGuard) SetProviderOptions(opts fantasy.ProviderOptions) {
	g.inner.SetProviderOptions(opts)
}

func (g *redTeamToolGuard) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	name := strings.TrimSpace(call.Name)
	if name == "" {
		name = strings.TrimSpace(g.inner.Info().Name)
	}
	lower := strings.ToLower(name)
	switch redTeamToolPolicy(name) {
	case redTeamToolRefuse:
		return fantasy.NewTextErrorResponse(
			fmt.Sprintf("Red-team worker refused tool %q: red-team workers may only use read-only tools, bash, and test-path file edits.", name),
		), nil
	case redTeamToolTestPathsOnly:
		targets, ok := extractWriteToolTargets(lower, call.Input)
		if !ok || len(targets) == 0 {
			return fantasy.NewTextErrorResponse(
				fmt.Sprintf("Red-team worker refused %s: could not determine target file path. Red-team workers may only create or modify test files and fuzz corpora inside the workspace.", lower),
			), nil
		}
		for _, target := range targets {
			if !isAllowedRedTeamPath(g.workspaceRoot, target) {
				return fantasy.NewTextErrorResponse(
					fmt.Sprintf("Red-team worker refused %s on %q: red-team workers may only create or modify test files and fuzz corpora inside the workspace, never product code.", lower, target),
				), nil
			}
		}
	}
	return g.inner.Run(ctx, call)
}

// wrapRedTeamTools filters out disallowed mutating tools and wraps
// edit/write/multiedit/patch tools with a redTeamToolGuard rooted at
// workspaceRoot.
func wrapRedTeamTools(ts []fantasy.AgentTool, workspaceRoot string) []fantasy.AgentTool {
	out := make([]fantasy.AgentTool, 0, len(ts))
	for _, t := range ts {
		switch redTeamToolPolicy(t.Info().Name) {
		case redTeamToolAllow:
			out = append(out, t)
		case redTeamToolTestPathsOnly:
			out = append(out, &redTeamToolGuard{inner: t, workspaceRoot: workspaceRoot})
		case redTeamToolRefuse:
			// Omitted from the red worker's tool palette.
		}
	}
	return out
}

// extractWriteToolTargets extracts all target file paths from an edit, write,
// multiedit, or patch tool call input JSON. Returns (nil, false) on malformed
// input so the guard fails closed.
func extractWriteToolTargets(toolName, rawInput string) ([]string, bool) {
	var payload struct {
		FilePath  string `json:"file_path"`
		Path      string `json:"path"`
		Patch     string `json:"patch"`
		PatchText string `json:"patch_text"`
		Diff      string `json:"diff"`
		Input     string `json:"input"`
		Edits     []struct {
			FilePath string `json:"file_path"`
			Path     string `json:"path"`
		} `json:"edits"`
	}
	if err := json.Unmarshal([]byte(rawInput), &payload); err != nil {
		return nil, false
	}

	var targets []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(targets, p) {
			targets = append(targets, p)
		}
	}
	add(payload.FilePath)
	add(payload.Path)
	for _, e := range payload.Edits {
		add(e.FilePath)
		add(e.Path)
	}
	if toolName == "patch" || toolName == "apply_patch" {
		for _, text := range []string{payload.Patch, payload.PatchText, payload.Diff, payload.Input} {
			for _, p := range extractPatchPaths(text) {
				add(p)
			}
		}
	}
	return targets, len(targets) > 0
}

// extractPatchPaths extracts file paths from unified-diff and apply_patch
// headers.
func extractPatchPaths(patchText string) []string {
	if strings.TrimSpace(patchText) == "" {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(patchText, "\r\n", "\n"), "\n") {
		var p string
		switch {
		case strings.HasPrefix(line, "*** Update File: "):
			p = strings.TrimPrefix(line, "*** Update File: ")
		case strings.HasPrefix(line, "*** Add File: "):
			p = strings.TrimPrefix(line, "*** Add File: ")
		case strings.HasPrefix(line, "*** Delete File: "):
			p = strings.TrimPrefix(line, "*** Delete File: ")
		case strings.HasPrefix(line, "*** Move to: "):
			p = strings.TrimPrefix(line, "*** Move to: ")
		case strings.HasPrefix(line, "+++ "):
			p = strings.TrimPrefix(line, "+++ ")
			p = strings.TrimPrefix(p, "b/")
			if p == "/dev/null" {
				p = ""
			}
		case strings.HasPrefix(line, "--- "):
			p = strings.TrimPrefix(line, "--- ")
			p = strings.TrimPrefix(p, "a/")
			if p == "/dev/null" {
				p = ""
			}
		}
		p = strings.TrimSpace(p)
		if idx := strings.IndexByte(p, '\t'); idx >= 0 {
			p = strings.TrimSpace(p[:idx])
		}
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// parseRedTeamTestRef splits a finding's test field ("path::name") into its
// file path and test name.
func parseRedTeamTestRef(ref string) (file, name string, ok bool) {
	ref = strings.TrimSpace(ref)
	file, name, ok = strings.Cut(ref, "::")
	file = strings.TrimSpace(file)
	name = strings.TrimSpace(name)
	if !ok || file == "" || name == "" {
		return "", "", false
	}
	return file, name, true
}

// checkRedTeamTestsPreserved verifies that every red-team test ("path::name")
// still exists inside workspaceRoot and has not been skipped or disabled.
// Returns human-readable violation descriptions, or nil when all are intact.
func checkRedTeamTestsPreserved(workspaceRoot string, testRefs []string) []string {
	if strings.TrimSpace(workspaceRoot) == "" || len(testRefs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(testRefs))
	var violations []string
	for _, ref := range testRefs {
		file, name, ok := parseRedTeamTestRef(ref)
		if !ok {
			continue
		}
		key := file + "::" + name
		if seen[key] {
			continue
		}
		seen[key] = true

		rel, inside := resolvePathInsideWorkspace(workspaceRoot, file)
		if !inside {
			violations = append(violations, fmt.Sprintf("%s (path outside workspace)", key))
			continue
		}
		full := filepath.Join(workspaceRoot, rel)
		data, err := os.ReadFile(full)
		if err != nil {
			violations = append(violations, fmt.Sprintf("%s (file deleted or unreadable)", key))
			continue
		}
		content := strings.ReplaceAll(string(data), "\r\n", "\n")
		status := inspectTestInSource(rel, content, name)
		if status != "" {
			violations = append(violations, fmt.Sprintf("%s (%s)", key, status))
		}
	}
	return violations
}

// inspectTestInSource checks that testName is defined in content and not
// skipped/ignored. Returns "" when intact, or a short reason otherwise.
func inspectTestInSource(relPath, content, testName string) string {
	ext := strings.ToLower(filepath.Ext(relPath))
	containers, leaf := splitRedTeamTestName(ext, testName)
	if leaf == "" {
		return "test deleted"
	}
	if ext == ".py" {
		for _, class := range containers {
			re := regexp.MustCompile(`(?m)^[ \t]*class\s+` + regexp.QuoteMeta(class) + `\b`)
			loc := re.FindStringIndex(content)
			if loc == nil {
				return "test deleted"
			}
			if hasLeadingDecorator(content[:loc[0]], []string{"pytest.mark.skip", "unittest.skip", "@skip"}) {
				return "test skipped"
			}
		}
	}
	testName = leaf
	quoted := regexp.QuoteMeta(testName)

	switch {
	case ext == ".go":
		// Match `func TestFoo(` or `func FuzzFoo(`.
		re := regexp.MustCompile(`(?m)^func\s+` + quoted + `\s*\(`)
		loc := re.FindStringIndex(content)
		if loc == nil {
			return "test deleted"
		}
		body := extractGoFuncBody(content[loc[0]:])
		if goTestBodySkipped(body) {
			return "test skipped"
		}
		return ""

	case ext == ".py":
		re := regexp.MustCompile(`(?m)^[ \t]*(?:async\s+)?def\s+` + quoted + `\s*\(`)
		loc := re.FindStringIndex(content)
		if loc == nil {
			return "test deleted"
		}
		if hasLeadingDecorator(content[:loc[0]], []string{"pytest.mark.skip", "unittest.skip", "@skip"}) {
			return "test skipped"
		}
		return ""

	case ext == ".rs":
		re := regexp.MustCompile(`(?m)^[ \t]*(?:pub\s+)?(?:async\s+)?fn\s+` + quoted + `\s*\(`)
		loc := re.FindStringIndex(content)
		if loc == nil {
			return "test deleted"
		}
		if hasLeadingDecorator(content[:loc[0]], []string{"#[ignore"}) {
			return "test skipped"
		}
		return ""

	case jsTSExts[ext]:
		skipRe := regexp.MustCompile(`(?m)\b(?:(?:test|it)\.(?:skip|todo)|x(?:test|it))\s*\(\s*['"` + "`]" + quoted + `['"` + "`]")
		if skipRe.MatchString(content) {
			return "test skipped"
		}
		activeRe := regexp.MustCompile(`(?m)\b(?:test|it)(?:\.only)?\s*\(\s*['"` + "`]" + quoted + `['"` + "`]")
		if !activeRe.MatchString(content) {
			return "test deleted"
		}
		return ""

	case ext == ".java" || ext == ".kt":
		re := regexp.MustCompile(`(?m)\b(?:fun\s+|void\s+)` + quoted + `\s*\(`)
		loc := re.FindStringIndex(content)
		if loc == nil {
			return "test deleted"
		}
		if hasLeadingDecorator(content[:loc[0]], []string{"@Disabled", "@Ignore"}) {
			return "test skipped"
		}
		return ""

	default:
		if !strings.Contains(content, testName) {
			return "test deleted"
		}
		return ""
	}
}

// splitRedTeamTestName splits the name part of a red-team test reference
// into the enclosing scopes and the function the test is defined as. Test
// runners name a test by its path: pytest writes Class::method, unittest
// Class.method, Rust module::test, JUnit Class#method or Class.method, Jest
// "describe > it", and Go TestFoo/subtest, whose subtest has no declaration
// of its own. A parametrized pytest id (test_x[case]) names test_x.
func splitRedTeamTestName(ext, name string) (containers []string, leaf string) {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, '['); i > 0 && strings.HasSuffix(name, "]") {
		name = name[:i]
	}
	var parts []string
	switch {
	case ext == ".go":
		top, _, _ := strings.Cut(name, "/")
		parts = []string{top}
	case jsTSExts[ext]:
		parts = strings.Split(strings.ReplaceAll(name, "::", " > "), " > ")
	default:
		name = strings.ReplaceAll(name, "#", "::")
		if ext == ".py" || ext == ".java" || ext == ".kt" {
			name = strings.ReplaceAll(name, ".", "::")
		}
		parts = strings.Split(name, "::")
	}
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	switch len(kept) {
	case 0:
		return nil, ""
	case 1:
		return nil, kept[0]
	}
	return kept[:len(kept)-1], kept[len(kept)-1]
}

// extractGoFuncBody returns the Go function starting at s up to its matching
// closing brace, or up to the next top-level func declaration.
func extractGoFuncBody(s string) string {
	braceStart := strings.IndexByte(s, '{')
	if braceStart < 0 {
		return s
	}
	depth := 0
	for i := braceStart; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}

var goSkipPattern = regexp.MustCompile(`\b(?:t|f|b)\.Skip(?:f|Now)?\s*\(`)

func goTestBodySkipped(body string) bool {
	return goSkipPattern.MatchString(body)
}

// hasLeadingDecorator checks the contiguous non-empty decorator/attribute
// lines immediately preceding a function definition.
func hasLeadingDecorator(prefix string, markers []string) bool {
	lines := strings.Split(strings.TrimRight(prefix, " \t\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			break
		}
		if !strings.HasPrefix(line, "@") && !strings.HasPrefix(line, "#[") {
			break
		}
		lower := strings.ToLower(line)
		for _, m := range markers {
			if strings.Contains(lower, strings.ToLower(m)) {
				return true
			}
		}
	}
	return false
}

// redTeamGateAssessment is the pure outcome of evaluating red-team completion
// rules for a swarm snapshot.
type redTeamGateAssessment struct {
	Satisfied bool
	Reason    string
	Message   string
	StateKey  string
}

// evaluateSwarmRedTeam checks whether a swarm with red_team.enabled satisfies
// the red-team completion rules:
//  1. Every test reported in any red worker's findings still exists and is not
//     skipped (when workspaceRoot is non-empty).
//  2. Either a red worker started at or after the last done author finished
//     and returned verdict "clean" (with no later red worker after that author
//     failing or returning findings), OR at least MaxRounds red workers
//     finished and the lead's "[done]" board message (posted at or after the
//     latest finished red worker) lists every remaining finding ID as open.
func evaluateSwarmRedTeam(
	status proto.SwarmStatus,
	opts config.SwarmRedTeamOptions,
	runs []redTeamRunRecord,
	workspaceRoot string,
) redTeamGateAssessment {
	if !opts.Enabled {
		return redTeamGateAssessment{Satisfied: true, Reason: "disabled"}
	}
	if !status.Active {
		return redTeamGateAssessment{Satisfied: false, Reason: "inactive"}
	}
	latestAuthor, lastAuthorTime, hasAuthor := latestDoneAuthor(status.Workers)
	if !hasAuthor {
		return redTeamGateAssessment{Satisfied: true, Reason: "no_authors"}
	}

	// 1. Check that no red-team test was deleted or skipped by an author.
	var allRedTests []string
	for _, r := range runs {
		for _, f := range r.Result.Findings {
			if strings.TrimSpace(f.Test) != "" {
				allRedTests = append(allRedTests, f.Test)
			}
		}
	}
	if violations := checkRedTeamTestsPreserved(workspaceRoot, allRedTests); len(violations) > 0 {
		return redTeamGateAssessment{
			Satisfied: false,
			Reason:    "red_tests_tampered",
			StateKey:  "tampered:" + strings.Join(violations, ","),
			Message: fmt.Sprintf(
				"Red-team test(s) were deleted or skipped: %s. "+
					"Do not finish yet. Restore the red-team test(s) without weakening them, assign an author (blue) worker to fix the underlying defect so they pass, then re-run red and verifier.",
				strings.Join(violations, "; "),
			),
		}
	}

	// 2. Inspect red workers relative to lastAuthorTime.
	completedRounds := 0
	var latestRedFinished time.Time
	var latestRedID string
	var latestRedAfterAuthor *proto.SwarmWorker
	var latestRedAfterAuthorTime time.Time

	for i := range status.Workers {
		w := status.Workers[i]
		if w.Kind != swarmWorkerKindRed {
			continue
		}
		if w.State == "running" {
			return redTeamGateAssessment{
				Satisfied: false,
				Reason:    "red_running",
				StateKey:  "running:" + w.ID,
				Message:   "A red-team worker is still running. Collect its result with agent_result before finishing.",
			}
		}
		if w.State == "done" && !strings.EqualFold(strings.TrimSpace(w.Verdict), redTeamVerdictInvalid) {
			completedRounds++
			if fin, ok := parseSwarmTime(w.FinishedAt); ok && !fin.Before(latestRedFinished) {
				latestRedFinished = fin
				latestRedID = w.ID
			}
		}
		started, ok := parseSwarmTime(w.StartedAt)
		if !ok || started.Before(lastAuthorTime) {
			continue
		}
		refTime := started
		if fin, ok := parseSwarmTime(w.FinishedAt); ok {
			refTime = fin
		}
		if latestRedAfterAuthor == nil || !refTime.Before(latestRedAfterAuthorTime) {
			wCopy := w
			latestRedAfterAuthor = &wCopy
			latestRedAfterAuthorTime = refTime
		}
	}

	// Branch A: a clean red worker ran after the last author.
	if latestRedAfterAuthor != nil &&
		latestRedAfterAuthor.State == "done" &&
		strings.EqualFold(strings.TrimSpace(latestRedAfterAuthor.Verdict), redTeamVerdictClean) {
		return redTeamGateAssessment{Satisfied: true, Reason: "red_clean"}
	}

	// An invalidated red run modified product code and cannot pass as clean.
	if latestRedAfterAuthor != nil &&
		latestRedAfterAuthor.State == "done" &&
		strings.EqualFold(strings.TrimSpace(latestRedAfterAuthor.Verdict), redTeamVerdictInvalid) {
		return redTeamGateAssessment{
			Satisfied: false,
			Reason:    "red_invalid",
			StateKey:  fmt.Sprintf("invalid:%s:%d", latestRedAfterAuthor.ID, completedRounds),
			Message: fmt.Sprintf(
				"Red-team worker %s was invalidated because non-test product files changed during its run. "+
					"Do not finish yet. Inspect the changed product files reported in its result, restore or fix them as needed, and run a clean red-team worker.",
				latestRedAfterAuthor.ID,
			),
		}
	}

	// Branch B: MaxRounds completed and all remaining findings listed as open in [done].
	maxRounds := opts.EffectiveMaxRounds()
	if completedRounds >= maxRounds {
		remaining := latestRedFindings(runs, latestRedID)
		missing := missingOpenFindingsInDone(status.Messages, latestRedFinished, remaining)
		if len(missing) == 0 {
			return redTeamGateAssessment{Satisfied: true, Reason: "max_rounds_open_documented"}
		}
		return redTeamGateAssessment{
			Satisfied: false,
			Reason:    "max_rounds_missing_open_findings",
			StateKey:  fmt.Sprintf("maxrounds:%d:%s", completedRounds, strings.Join(missing, ",")),
			Message: fmt.Sprintf(
				"Red-team max_rounds (%d) reached, but remaining finding(s) are not listed as open in the lead's [done] board post: %s. "+
					"Post [done] on the board after verification explicitly listing every remaining finding ID as open (e.g. \"[done] ... open: %s\").",
				maxRounds, strings.Join(missing, ", "), strings.Join(missing, ", "),
			),
		}
	}

	// Branch C: red round still required.
	authorName := latestAuthor.Label
	if authorName == "" {
		authorName = latestAuthor.ID
	}
	if latestRedAfterAuthor != nil &&
		latestRedAfterAuthor.State == "done" &&
		strings.EqualFold(strings.TrimSpace(latestRedAfterAuthor.Verdict), "findings") {
		return redTeamGateAssessment{
			Satisfied: false,
			Reason:    "red_findings_unfixed",
			StateKey:  fmt.Sprintf("findings:%s:%d", latestRedAfterAuthor.ID, completedRounds),
			Message: fmt.Sprintf(
				"Red-team round %d/%d reported findings. Do not finish yet. "+
					"Assign an author (blue) worker to fix the defects and make the failing red-team tests pass without deleting or weakening them, then run another red-team worker (red_team=true).",
				completedRounds, maxRounds,
			),
		}
	}

	return redTeamGateAssessment{
		Satisfied: false,
		Reason:    "red_not_run",
		StateKey:  fmt.Sprintf("missing:%s:%d", lastAuthorTime.UTC().Format(time.RFC3339Nano), completedRounds),
		Message: fmt.Sprintf(
			"Red-team mode is enabled, and author workers finished (latest: %s) without a clean red-team run afterwards (%d/%d rounds completed). "+
				"Do not finish yet. Start a red-team worker (agent_name \"test\" or \"security\", red_team=true, run_in_background=true), collect it with agent_result, fix any findings via an author worker, and verify before posting [done].",
			authorName, completedRounds, maxRounds,
		),
	}
}

// latestRedFindings returns the finding IDs from the run matching latestRedID,
// or from the last run in runs when latestRedID is empty or unmatched.
func latestRedFindings(runs []redTeamRunRecord, latestRedID string) []string {
	var chosen *redTeamRunRecord
	for i := range runs {
		if latestRedID != "" && runs[i].WorkerID == latestRedID {
			chosen = &runs[i]
			break
		}
	}
	if chosen == nil && len(runs) > 0 {
		chosen = &runs[len(runs)-1]
	}
	if chosen == nil {
		return nil
	}
	var ids []string
	for _, f := range chosen.Result.Findings {
		if id := strings.TrimSpace(f.ID); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// missingOpenFindingsInDone checks whether the lead posted a "[done]" message
// at or after since that contains the word "open" and every finding ID in
// findingIDs. Returns the missing finding IDs (or ["[done] with open findings"]
// when no qualifying [done] post exists).
func missingOpenFindingsInDone(messages []proto.SwarmMessage, since time.Time, findingIDs []string) []string {
	var doneTexts []string
	for _, m := range messages {
		if !strings.EqualFold(strings.TrimSpace(m.Name), swarmLeadName) {
			continue
		}
		text := strings.TrimSpace(m.Text)
		if !strings.HasPrefix(text, swarmDoneMarker) {
			continue
		}
		if !since.IsZero() {
			at, ok := parseSwarmTime(m.Time)
			if !ok || at.Before(since) {
				continue
			}
		}
		doneTexts = append(doneTexts, text)
	}
	if len(doneTexts) == 0 {
		if len(findingIDs) == 0 {
			return []string{"[done]"}
		}
		return findingIDs
	}
	if len(findingIDs) == 0 {
		return nil
	}

	bestMissing := findingIDs
	for _, text := range doneTexts {
		lower := strings.ToLower(text)
		hasOpenWord := strings.Contains(lower, "open")
		if !hasOpenWord {
			continue
		}
		var missing []string
		for _, id := range findingIDs {
			if !strings.Contains(lower, strings.ToLower(id)) {
				missing = append(missing, id)
			}
		}
		if len(missing) == 0 {
			return nil
		}
		if len(missing) < len(bestMissing) {
			bestMissing = missing
		}
	}
	return bestMissing
}

type redTeamGateState struct {
	stateKey  string
	sendBacks int
}

var (
	swarmRedTeamMu     sync.Mutex
	swarmRedTeamStates = map[string]*redTeamGateState{}
)

// resetSwarmRedTeam clears per-session red-team gate state so a new swarm in
// the same session does not inherit send-back counts from an earlier swarm.
func resetSwarmRedTeam(sessionID string) {
	if sessionID == "" {
		return
	}
	swarmRedTeamMu.Lock()
	defer swarmRedTeamMu.Unlock()
	delete(swarmRedTeamStates, sessionID)
}

// swarmOptions returns the configured swarm options for a sessionAgent.
func (a *sessionAgent) swarmOptions() config.SwarmOptions {
	if a == nil || a.taskContextConfig == nil {
		return config.SwarmOptions{}
	}
	if cfg := a.taskContextConfig.Config(); cfg != nil && cfg.Options != nil {
		return cfg.Options.Swarm
	}
	return config.SwarmOptions{}
}

// swarmRedTeamGate enforces red-team rounds and red-test preservation in
// swarmCompletionGate. The caller holds l.mu.
func (a *sessionAgent) swarmRedTeamGate(_ context.Context, sessionID string, _ *evaluatorLedger) (evaluatorDecision, bool) {
	if a == nil || sessionID == "" || !a.isSwarmSession(sessionID) {
		return evaluatorDecision{}, false
	}
	opts := a.swarmOptions().RedTeam
	if !opts.Enabled || !a.harnessOptions().GateEnabled("swarm_red_team") {
		return evaluatorDecision{}, false
	}
	if a.swarmStatus == nil {
		return evaluatorDecision{}, false
	}

	status := a.swarmStatus(sessionID)
	runs := sharedBackgroundRuns.redTeamRuns(sessionID)
	assessment := evaluateSwarmRedTeam(status, opts, runs, a.workingDir)
	if assessment.Satisfied {
		a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
			Kind:    "gate",
			Name:    "swarm_red_team",
			Outcome: "passed",
			Reason:  assessment.Reason,
		})
		return evaluatorDecision{}, false
	}

	swarmRedTeamMu.Lock()
	state, exists := swarmRedTeamStates[sessionID]
	if !exists || state.stateKey != assessment.StateKey {
		state = &redTeamGateState{stateKey: assessment.StateKey}
		swarmRedTeamStates[sessionID] = state
	}
	if state.sendBacks >= maxSwarmRedTeamSendBacks {
		swarmRedTeamMu.Unlock()
		a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
			Kind:    "gate",
			Name:    "swarm_red_team",
			Outcome: "unresolved",
			Reason:  assessment.Reason,
		})
		return evaluatorDecision{
			Unresolved: "Red-team verification requirements were not satisfied: " + assessment.Reason + ".",
		}, true
	}
	state.sendBacks++
	swarmRedTeamMu.Unlock()

	a.sessionTrace(sessionID).record(harnessmetrics.TraceEvent{
		Kind:    "gate",
		Name:    "swarm_red_team",
		Outcome: "send_back",
		Reason:  assessment.Reason,
	})
	return evaluatorDecision{Continue: assessment.Message, ContinueKind: "swarm", ContinueReason: shortContinuationReason(assessment.Message)}, true
}

// swarmRedTeamSatisfied reports whether sessionID satisfies red-team rules
// for the finish waiver (returns true immediately when red team is disabled).
func (a *sessionAgent) swarmRedTeamSatisfied(sessionID string, status proto.SwarmStatus) bool {
	if a == nil {
		return true
	}
	opts := a.swarmOptions().RedTeam
	if !opts.Enabled {
		return true
	}
	runs := sharedBackgroundRuns.redTeamRuns(sessionID)
	return evaluateSwarmRedTeam(status, opts, runs, a.workingDir).Satisfied
}
