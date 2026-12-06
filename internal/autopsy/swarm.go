package autopsy

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// SwarmBridge is the narrow interface decoupling internal/autopsy from
// internal/agent's coordinator so autopsy reuses the existing StartSwarm
// machinery and remains unit-testable with fakes.
type SwarmBridge interface {
	StartSwarm(ctx context.Context, sessionID, task string) error
	SwarmStatus(sessionID string) proto.SwarmStatus
	StopSwarm(ctx context.Context, sessionID string) error
}

// SwarmTaskOptions configures the root-cause swarm prompt passed to
// StartSwarm.
type SwarmTaskOptions struct {
	AutopsyID         string
	HypothesisWorkers int
	ExistingTests     []string
	AllowedScope      []string
}

// BuildSwarmTask builds the structured task prompt for Atlas's existing
// StartSwarm coordinator: read-only hypothesis workers, one fixer, and one
// quality_only verifier enforcing the autopsy completion gate.
func BuildSwarmTask(inc Incident, repro ReproductionSummary, opts SwarmTaskOptions) string {
	workers := opts.HypothesisWorkers
	if workers <= 0 {
		workers = 3
	}
	var b strings.Builder
	fmt.Fprintf(&b, "INCIDENT AUTOPSY %s — Root-Cause Investigation & Verified Fix\n\n", opts.AutopsyID)
	fmt.Fprintf(&b, "## Verified Incident\n")
	fmt.Fprintf(&b, "- Format: %s\n", inc.Format)
	fmt.Fprintf(&b, "- Error type: %s\n", inc.ErrorType)
	if inc.Message != "" {
		fmt.Fprintf(&b, "- Message: %s\n", inc.Message)
	}
	fmt.Fprintf(&b, "- Canonical signature: `%s`\n", inc.Signature.Canonical)
	if top, ok := inc.TopRepoFrame(); ok {
		fmt.Fprintf(&b, "- Top in-repo frame: `%s:%d` (%s)\n", top.RepoPath, top.Line, firstNonEmpty(top.Symbol, top.Function))
	}
	if repro.ReproFilePath != "" {
		fmt.Fprintf(&b, "- Verified reproduction file: `%s`\n", repro.ReproFilePath)
	}
	if repro.Command != "" {
		fmt.Fprintf(&b, "- Verified reproduction command: `%s` (confirmed failing with matching signature on attempt %d)\n", repro.Command, repro.VerifiedAttempt)
	}

	b.WriteString("\n## Required Swarm Roles (reuse existing swarm workers)\n")
	fmt.Fprintf(&b, "1. **Hypothesis workers (%d workers, READ-ONLY)**: Spawn up to %d independent read-only investigators. Each worker owns ONE distinct root-cause hypothesis and MUST NOT edit any files. Each worker posts to the team board using tags:\n", workers, workers)
	b.WriteString("   - `[hypothesis] H1: <statement>`\n")
	b.WriteString("   - `[evidence] H1: <file:line and observed proof>`\n")
	b.WriteString("   - `[verdict: confirmed|refuted|inconclusive] H1: <summary>`\n")
	b.WriteString("2. **Fixer worker (author)**: Wait until a hypothesis is confirmed. Apply the minimal root-cause fix and preserve the regression test. Do NOT touch unrelated files.\n")
	b.WriteString("   Post `[root_cause] <file:line> <explanation>` and `[residual_risk] <any remaining risk>` to the team board.\n")
	b.WriteString("3. **Verifier worker (quality_only)**: Run AFTER the fixer finishes. Independently verify ALL completion gate requirements:\n")
	if repro.Command != "" {
		fmt.Fprintf(&b, "   - Reproduction command now PASSES (`%s`).\n", repro.Command)
	} else {
		b.WriteString("   - Reproduction now PASSES.\n")
	}
	if len(opts.ExistingTests) > 0 {
		fmt.Fprintf(&b, "   - Existing tests PASS: %s.\n", strings.Join(opts.ExistingTests, "; "))
	} else {
		b.WriteString("   - Existing project tests PASS.\n")
	}
	if len(opts.AllowedScope) > 0 {
		fmt.Fprintf(&b, "   - No unrelated files changed (allowed scope: %s).\n", strings.Join(opts.AllowedScope, ", "))
	} else {
		b.WriteString("   - No unrelated files changed.\n")
	}
	b.WriteString("\nFinish only when the verifier passes and the lead announces `[done]` on the team board.\n")
	return b.String()
}

// GateInput holds the verification signals evaluated by EvaluateGate.
type GateInput struct {
	ReproExitCode        int
	ExistingTestExits    map[string]int
	ChangedFiles         []string
	AllowedScopePrefixes []string
	ReproFilePath        string
	RequireVerifier      bool
	SwarmStatus          *proto.SwarmStatus
}

// EvaluateGate checks the autopsy completion gate:
//  1. Reproduction now passes (exit code 0).
//  2. All existing tests pass (every check exit code 0).
//  3. No unrelated files were changed outside allowed scope.
//  4. When RequireVerifier is set, an independent swarm verifier finished
//     with verdict "pass" after the last author finished.
func EvaluateGate(in GateInput) GateResult {
	res := GateResult{
		ReproPassed:         in.ReproExitCode == 0,
		ExistingTestsPassed: true,
		NoUnrelatedChanges:  true,
		VerifierPassed:      true,
	}

	if !res.ReproPassed {
		res.Reasons = append(res.Reasons, fmt.Sprintf("reproduction still fails (exit code %d)", in.ReproExitCode))
	}

	if len(in.ExistingTestExits) == 0 {
		res.ExistingTestsPassed = false
		res.Reasons = append(res.Reasons, "no existing test check results recorded")
	} else {
		cmds := make([]string, 0, len(in.ExistingTestExits))
		for cmd := range in.ExistingTestExits {
			cmds = append(cmds, cmd)
		}
		slices.Sort(cmds)
		for _, cmd := range cmds {
			if code := in.ExistingTestExits[cmd]; code != 0 {
				res.ExistingTestsPassed = false
				res.Reasons = append(res.Reasons, fmt.Sprintf("existing test %q failed (exit code %d)", cmd, code))
			}
		}
	}

	if len(in.AllowedScopePrefixes) > 0 || in.ReproFilePath != "" {
		for _, changed := range in.ChangedFiles {
			norm := filepath.ToSlash(strings.TrimPrefix(changed, "./"))
			if norm == "" {
				continue
			}
			if !isFileInAllowedScope(norm, in.ReproFilePath, in.AllowedScopePrefixes) {
				res.NoUnrelatedChanges = false
				res.UnrelatedFiles = append(res.UnrelatedFiles, norm)
			}
		}
		if len(res.UnrelatedFiles) > 0 {
			slices.Sort(res.UnrelatedFiles)
			res.Reasons = append(res.Reasons, fmt.Sprintf("unrelated files changed outside scope: %s", strings.Join(res.UnrelatedFiles, ", ")))
		}
	}

	if in.RequireVerifier {
		if in.SwarmStatus == nil || !swarmVerifierPassed(*in.SwarmStatus) {
			res.VerifierPassed = false
			res.Reasons = append(res.Reasons, "independent swarm verifier has not passed after the last author")
		}
	}

	res.Passed = res.ReproPassed && res.ExistingTestsPassed && res.NoUnrelatedChanges && res.VerifierPassed
	return res
}

// AllowedScopeFromIncident derives the default allowed file-scope prefixes
// from the incident's in-repo frames plus the reproduction file.
func AllowedScopeFromIncident(inc Incident, reproFile string) []string {
	seen := map[string]bool{}
	var prefixes []string
	addDir := func(p string) {
		p = filepath.ToSlash(strings.TrimPrefix(p, "./"))
		if p == "" {
			return
		}
		dir := filepath.ToSlash(filepath.Dir(p))
		if dir == "." {
			if !seen[p] {
				seen[p] = true
				prefixes = append(prefixes, p)
			}
			return
		}
		prefix := dir + "/"
		if !seen[prefix] {
			seen[prefix] = true
			prefixes = append(prefixes, prefix)
		}
	}
	for _, f := range inc.Frames {
		if f.InRepo && f.RepoPath != "" {
			addDir(f.RepoPath)
		}
	}
	if reproFile != "" {
		addDir(reproFile)
	}
	slices.Sort(prefixes)
	return prefixes
}

func isFileInAllowedScope(file, reproFile string, allowed []string) bool {
	if reproFile != "" && strings.EqualFold(file, filepath.ToSlash(strings.TrimPrefix(reproFile, "./"))) {
		return true
	}
	for _, scope := range allowed {
		s := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(scope), "./"))
		if s == "" {
			continue
		}
		if strings.HasSuffix(s, "/") {
			if strings.HasPrefix(file, s) {
				return true
			}
		} else if file == s || strings.HasPrefix(file, s+"/") {
			return true
		}
	}
	return false
}

// swarmVerifierPassed checks whether no worker is running and a verifier
// finished with verdict "pass" after the last finished author.
func swarmVerifierPassed(status proto.SwarmStatus) bool {
	var lastAuthor time.Time
	for _, w := range status.Workers {
		if w.State == "running" {
			return false
		}
		if w.Kind == "author" && w.State == "done" {
			t, err := time.Parse(time.RFC3339, w.FinishedAt)
			if err != nil {
				return false
			}
			if t.After(lastAuthor) {
				lastAuthor = t
			}
		}
	}
	passed := false
	for _, w := range status.Workers {
		if w.Kind != "verifier" {
			continue
		}
		started, err := time.Parse(time.RFC3339, w.StartedAt)
		if err != nil || started.Before(lastAuthor) {
			continue
		}
		if w.State != "done" || !strings.EqualFold(strings.TrimSpace(w.Verdict), "pass") {
			return false
		}
		passed = true
	}
	return passed
}

var (
	hypRe      = regexp.MustCompile(`(?i)^\[hypothesis\]\s*(H\d+)\s*:\s*(.+)$`)
	evidenceRe = regexp.MustCompile(`(?i)^\[evidence\]\s*(H\d+)\s*:\s*(.+)$`)
	verdictRe  = regexp.MustCompile(`(?i)^\[verdict:\s*(confirmed|refuted|inconclusive)\]\s*(H\d+)\s*:\s*(.+)$`)
	rootRe     = regexp.MustCompile(`(?i)^\[root_cause\]\s*(.+)$`)
	riskRe     = regexp.MustCompile(`(?i)^\[residual_risk\]\s*(.+)$`)
)

// ExtractBoardFindings parses structured hypothesis, evidence, verdict,
// root-cause, and residual-risk messages posted to the swarm board.
func ExtractBoardFindings(messages []proto.SwarmMessage) ([]Hypothesis, RootCause, []string) {
	byID := map[string]*Hypothesis{}
	var order []string
	var rootCause RootCause
	var risks []string

	getOrCreate := func(id, owner string) *Hypothesis {
		key := strings.ToUpper(id)
		if h, ok := byID[key]; ok {
			if h.Owner == "" && owner != "" {
				h.Owner = owner
			}
			return h
		}
		h := &Hypothesis{
			ID:      key,
			Owner:   owner,
			Verdict: VerdictPending,
		}
		byID[key] = h
		order = append(order, key)
		return h
	}

	for _, msg := range messages {
		for _, rawLine := range strings.Split(strings.ReplaceAll(msg.Text, "\r\n", "\n"), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" {
				continue
			}
			if m := hypRe.FindStringSubmatch(line); len(m) == 3 {
				h := getOrCreate(m[1], msg.Name)
				h.Statement = strings.TrimSpace(m[2])
				continue
			}
			if m := evidenceRe.FindStringSubmatch(line); len(m) == 3 {
				h := getOrCreate(m[1], msg.Name)
				h.Evidence = append(h.Evidence, strings.TrimSpace(m[2]))
				continue
			}
			if m := verdictRe.FindStringSubmatch(line); len(m) == 4 {
				h := getOrCreate(m[2], msg.Name)
				h.Verdict = HypothesisVerdict(strings.ToLower(m[1]))
				h.Evidence = append(h.Evidence, "Verdict note: "+strings.TrimSpace(m[3]))
				continue
			}
			if m := rootRe.FindStringSubmatch(line); len(m) == 2 {
				text := strings.TrimSpace(m[1])
				rootCause.Summary = text
				rootCause.Explanation = text
				continue
			}
			if m := riskRe.FindStringSubmatch(line); len(m) == 2 {
				risks = append(risks, strings.TrimSpace(m[1]))
			}
		}
	}

	hypotheses := make([]Hypothesis, 0, len(order))
	for _, id := range order {
		hypotheses = append(hypotheses, *byID[id])
	}
	return hypotheses, rootCause, risks
}
