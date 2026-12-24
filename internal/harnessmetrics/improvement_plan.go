package harnessmetrics

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// improvementRunsFile keeps the closed-loop A/B history under the harness
// directory so later improvement proposals can cite what was already tried.
const improvementRunsFile = "improvement-runs.jsonl"

// ImprovementRun is the recorded outcome of one A/B bench run. It is
// evidence for later proposals, never an automatic configuration change.
type ImprovementRun struct {
	Time            int64    `json:"time"`
	Suite           string   `json:"suite,omitempty"`
	Model           string   `json:"model,omitempty"`
	CandidateDigest string   `json:"candidate_digest,omitempty"`
	Verdict         string   `json:"verdict"`
	Wins            int      `json:"wins"`
	Losses          int      `json:"losses"`
	Ties            int      `json:"ties"`
	PairedTasks     int      `json:"paired_tasks"`
	ScoreDelta      float64  `json:"score_delta"`
	CostDelta       float64  `json:"cost_delta"`
	TokensDelta     float64  `json:"tokens_delta"`
	Recommendation  string   `json:"recommendation,omitempty"`
	Mined           []string `json:"mined,omitempty"`
}

// SaveImprovementRun appends one A/B outcome to the bounded history under
// root. A missing data directory is an error so callers can choose to skip.
func SaveImprovementRun(root string, run ImprovementRun) error {
	if strings.TrimSpace(root) == "" {
		return errors.New("improvement history needs a data directory")
	}
	if run.Time == 0 {
		run.Time = time.Now().UnixMilli()
	}
	dir := filepath.Join(root, Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	line, err := json.Marshal(run)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(dir, improvementRunsFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(line, '\n'))
	return errors.Join(writeErr, file.Close())
}

// LoadImprovementRuns reads the recorded A/B outcomes, oldest first. A
// missing file yields an empty slice; malformed lines are skipped.
func LoadImprovementRuns(root string) ([]ImprovementRun, error) {
	path := filepath.Join(root, Dir, improvementRunsFile)
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var runs []ImprovementRun
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var run ImprovementRun
		if json.Unmarshal(scanner.Bytes(), &run) != nil || run.Verdict == "" {
			continue
		}
		runs = append(runs, run)
	}
	return runs, scanner.Err()
}

// EvidenceProposal is a typed improvement proposal with the evidence that
// justified it. It is always review-only: ABRequired asks for an A/B bench
// and AutoApply is always false.
type EvidenceProposal struct {
	Cluster       string            `json:"cluster"`
	Kind          string            `json:"kind"`
	Proposal      string            `json:"proposal"`
	EvidenceCases []string          `json:"evidence_cases,omitempty"`
	Occurrences   int               `json:"occurrences,omitempty"`
	GateEvidence  []string          `json:"gate_evidence,omitempty"`
	Metrics       map[string]string `json:"metrics,omitempty"`
	ABRequired    bool              `json:"ab_required"`
	AutoApply     bool              `json:"auto_apply"`
}

// ImprovementPlan is the closed-loop proposal package assembled from the
// failure corpus, retained trace/gate metrics and prior A/B history.
type ImprovementPlan struct {
	Version     int                `json:"version"`
	GeneratedAt int64              `json:"generated_at"`
	CorpusCases int                `json:"corpus_cases"`
	Proposals   []EvidenceProposal `json:"proposals"`
	Gates       []GateSummary      `json:"gates,omitempty"`
	Phases      PhaseStats         `json:"phases,omitempty"`
	Trace       TraceSummary       `json:"trace,omitempty"`
	PriorRuns   []ImprovementRun   `json:"prior_runs,omitempty"`
	Policy      string             `json:"policy"`
}

const improvementPolicy = "No proposal is applied automatically. Export the evidence cases and run an A/B bench only with explicit user approval."

// BuildImprovementPlan turns corpus failures, trace/gate metrics and prior
// A/B runs into review-only proposals. The goal is a closed loop from real
// sessions to measurable evidence: failure clusters become prompt or rule
// candidates, gates that never change an outcome become ablation candidates,
// and phase routing churn becomes a transition-policy tuning candidate.
func BuildImprovementPlan(cases []Case, traces []TraceEvent, runs []ImprovementRun, now time.Time) ImprovementPlan {
	plan := ImprovementPlan{
		Version: 1, GeneratedAt: now.UTC().UnixMilli(), CorpusCases: len(cases),
		Trace: SummarizeTrace(traces), Phases: SummarizePhases(traces), PriorRuns: runs,
		Policy: improvementPolicy,
	}
	gates := SummarizeGates(traces)
	plan.Gates = gates
	add := func(p EvidenceProposal) {
		p.ABRequired = true
		p.AutoApply = false
		plan.Proposals = append(plan.Proposals, p)
	}
	for _, p := range ProposeImprovements(cases) {
		add(EvidenceProposal{
			Cluster: p.Cluster, Kind: p.Kind, Proposal: p.Proposal,
			EvidenceCases: p.EvidenceCases, Occurrences: p.Occurrences,
		})
	}
	for _, candidate := range AblationCandidates(gates) {
		add(EvidenceProposal{
			Cluster: "gate:" + candidate.Name, Kind: "gate_ablation",
			Proposal:     fmt.Sprintf("A/B test disabling gate %q with harness.disabled_gates; in retained traces it never changed an outcome (%s).", candidate.Name, candidate.Reason),
			Occurrences:  countGateTriggered(gates, candidate.Name),
			GateEvidence: []string{candidate.Reason},
			Metrics:      map[string]string{"gate": candidate.Name},
		})
	}
	phases := plan.Phases
	if phases.Decisions >= 10 && (phases.SwitchRate() > 0.4 || phases.NetBenefitUSD < 0) {
		add(EvidenceProposal{
			Cluster: "phase_routing", Kind: "phase_routing",
			Proposal: fmt.Sprintf("Review phase_routing: %d of %d phase decisions switched models (%.0f%%), estimated cache $%.4f and latency $%.4f against saving $%.4f and quality value $%.4f (net $%.4f). Increase min_dwell_steps or per-phase horizon_steps, lower phase_value_usd, or narrow the configured phase roles, then A/B the candidate config.",
				phases.Switches, phases.Decisions, phases.SwitchRate()*100, phases.CachePenaltyUSD, phases.LatencyPenaltyUSD, phases.EstimatedSavingUSD, phases.QualityValueUSD, phases.NetBenefitUSD),
			Occurrences: phases.Decisions,
			Metrics: map[string]string{
				"decisions": fmt.Sprint(phases.Decisions), "switches": fmt.Sprint(phases.Switches),
				"switch_rate":         fmt.Sprintf("%.2f", phases.SwitchRate()),
				"cache_penalty_usd":   fmt.Sprintf("%.6f", phases.CachePenaltyUSD),
				"latency_penalty_usd": fmt.Sprintf("%.6f", phases.LatencyPenaltyUSD),
				"net_benefit_usd":     fmt.Sprintf("%.6f", phases.NetBenefitUSD),
			},
			GateEvidence: []string{fmt.Sprintf("phase decisions=%d switches=%d net=$%.4f", phases.Decisions, phases.Switches, phases.NetBenefitUSD)},
		})
	}
	for _, g := range gates {
		if g.Unverified > 0 || g.Failed > 0 || g.FailOpen > 0 {
			evidence := fmt.Sprintf("gate %s triggered=%d sent_back=%d unverified=%d failed=%d fail_open=%d", g.Name, g.Triggered, g.SentBack, g.Unverified, g.Failed, g.FailOpen)
			add(EvidenceProposal{
				Cluster: "gate_outcome:" + g.Name, Kind: "rule",
				Proposal:     fmt.Sprintf("Review gate %q failures (%d unverified, %d failed, %d fail-open): tighten the evidence or repair contract and A/B the change.", g.Name, g.Unverified, g.Failed, g.FailOpen),
				Occurrences:  g.Unverified + g.Failed + g.FailOpen,
				GateEvidence: []string{evidence},
				Metrics:      map[string]string{"gate": g.Name, "unverified": fmt.Sprint(g.Unverified), "failed": fmt.Sprint(g.Failed)},
			})
		}
	}
	sort.SliceStable(plan.Proposals, func(i, j int) bool {
		if plan.Proposals[i].Kind != plan.Proposals[j].Kind {
			return plan.Proposals[i].Kind < plan.Proposals[j].Kind
		}
		return plan.Proposals[i].Cluster < plan.Proposals[j].Cluster
	})
	return plan
}

func countGateTriggered(gates []GateSummary, name string) int {
	for _, g := range gates {
		if g.Name == name {
			return g.Triggered
		}
	}
	return 0
}

// FormatImprovementPlan renders the plan for terminal output.
func FormatImprovementPlan(plan ImprovementPlan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Improvement plan: %d corpus case(s), %d proposal(s), %d prior A/B run(s)\n",
		plan.CorpusCases, len(plan.Proposals), len(plan.PriorRuns))
	for _, p := range plan.Proposals {
		fmt.Fprintf(&b, "- [%s] %s (cluster %s", p.Kind, p.Proposal, p.Cluster)
		if p.Occurrences > 0 {
			fmt.Fprintf(&b, ", occurrences=%d", p.Occurrences)
		}
		if len(p.EvidenceCases) > 0 {
			fmt.Fprintf(&b, ", cases=%s", strings.Join(p.EvidenceCases, ","))
		}
		b.WriteString(")\n")
	}
	for _, run := range plan.PriorRuns {
		fmt.Fprintf(&b, "prior A/B: %s verdict=%s wins=%d losses=%d ties=%d delta=%+.1f\n",
			time.UnixMilli(run.Time).UTC().Format(time.RFC3339), run.Verdict, run.Wins, run.Losses, run.Ties, run.ScoreDelta)
	}
	b.WriteString(plan.Policy + "\n")
	return b.String()
}
