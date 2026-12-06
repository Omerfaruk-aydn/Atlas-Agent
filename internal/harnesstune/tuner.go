package harnesstune

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/evaluation"
)

// ErrBusy is returned when a tuning run for the same project is already in
// progress.
var ErrBusy = errors.New("a harness tuning run is already in progress for this project")

var running sync.Map

// Paths locates the project and its Atlas data directory.
type Paths struct {
	// WorkDir is the repository being tuned.
	WorkDir string
	// DataDir is the absolute Atlas data directory (usually <WorkDir>/.atlas).
	DataDir string
}

// ResolveDataDir makes a configured data directory absolute against workDir;
// empty selects <workDir>/.atlas.
func ResolveDataDir(workDir, configured string) string {
	switch {
	case configured == "":
		return filepath.Join(workDir, ".atlas")
	case filepath.IsAbs(configured):
		return configured
	default:
		return filepath.Join(workDir, configured)
	}
}

// TuneDir is the work area of the tuner: the replayable suite, the evaluation
// workspaces, the reports and the state. It never holds the user's sources.
func (p Paths) TuneDir() string { return filepath.Join(p.DataDir, "harness", "tune") }

// SuiteDir holds the replayable tasks.
func (p Paths) SuiteDir() string { return filepath.Join(p.TuneDir(), "suite") }

// ReportsDir holds one JSON report per run.
func (p Paths) ReportsDir() string { return filepath.Join(p.TuneDir(), "reports") }

func (p Paths) statePath() string   { return filepath.Join(p.TuneDir(), "state.json") }
func (p Paths) pendingPath() string { return filepath.Join(p.TuneDir(), "pending.json") }

// EvalSpec is one A/B evaluation: the baseline fragment against the
// candidate fragment over the corpus tasks.
type EvalSpec struct {
	Suite      string
	Tasks      []string
	Model      string
	Repeats    int
	Baseline   json.RawMessage
	Candidate  json.RawMessage
	AllowTools bool
	// Output is where the raw bench records are written.
	Output string
}

// EvalFunc runs one evaluation. The default runs the evaluation engine's
// paired bench; tests replace it.
type EvalFunc func(ctx context.Context, spec EvalSpec, meter *Meter) (Evidence, error)

// Tuner runs the search. Zero values of the optional fields select the real
// implementations.
type Tuner struct {
	Paths  Paths
	Config config.HarnessAutotune
	Policy Policy
	// Capabilities tell the search which optional features exist.
	Capabilities Capabilities
	// Program is the Atlas executable the bench runs.
	Program string
	// Runner replaces process execution (tests).
	Runner evaluation.CommandRunner
	// Source replaces the failure corpus as the origin of cases.
	Source CaseSource
	// Eval replaces the evaluation engine (tests).
	Eval EvalFunc
	Now  func() time.Time
}

// RunOptions control one run.
type RunOptions struct {
	// Trigger says who asked: "scheduled" or "tool".
	Trigger string
	// Adopt writes a confirmed winner to the profile; otherwise it is kept as
	// a pending proposal.
	Adopt bool
}

// EvalRecord is one evaluated variant with its decision.
type EvalRecord struct {
	Variant  Variant         `json:"variant"`
	Label    string          `json:"label"`
	Fragment json.RawMessage `json:"fragment,omitempty"`
	Evidence *Evidence       `json:"evidence,omitempty"`
	Decision Decision        `json:"decision"`
	// Skipped explains a variant that was never evaluated.
	Skipped string `json:"skipped,omitempty"`
}

// Winner is the best eligible variant and what confirmed it.
type Winner struct {
	Variant       Variant   `json:"variant"`
	Label         string    `json:"label"`
	Overrides     Overrides `json:"overrides"`
	Screening     Decision  `json:"screening"`
	Confirmation  *Decision `json:"confirmation,omitempty"`
	ConfirmEvid   *Evidence `json:"confirmation_evidence,omitempty"`
	Confirmed     bool      `json:"confirmed"`
	NotConfirmed  string    `json:"not_confirmed_reason,omitempty"`
	AdoptedID     string    `json:"adopted_history_id,omitempty"`
	PendingReason string    `json:"pending_reason,omitempty"`
}

// Report is the complete record of one run.
type Report struct {
	ID          string       `json:"id"`
	Trigger     string       `json:"trigger"`
	Started     time.Time    `json:"started"`
	Finished    time.Time    `json:"finished"`
	Model       string       `json:"model"`
	Baseline    Overrides    `json:"baseline"`
	Corpus      Corpus       `json:"corpus"`
	Budget      Budget       `json:"budget"`
	Spent       Spent        `json:"spent"`
	StoppedBy   string       `json:"stopped_by,omitempty"`
	Policy      Policy       `json:"policy"`
	Evaluations []EvalRecord `json:"evaluations"`
	Winner      *Winner      `json:"winner,omitempty"`
	Notes       []string     `json:"notes,omitempty"`
}

// Pending is a confirmed winner waiting for the adopt action.
type Pending struct {
	ReportID     string    `json:"report_id"`
	Created      time.Time `json:"created"`
	BaseRevision string    `json:"base_revision"`
	Label        string    `json:"label"`
	Overrides    Overrides `json:"overrides"`
	Evidence     string    `json:"evidence"`
}

// State is the tuner's small persistent memory.
type State struct {
	LastAttempt time.Time      `json:"last_attempt"`
	LastRun     time.Time      `json:"last_run"`
	LastStatus  string         `json:"last_status"`
	LastReport  string         `json:"last_report"`
	Tested      map[string]int `json:"tested,omitempty"`
}

func (t *Tuner) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (t *Tuner) policy() Policy {
	p := t.Policy
	d := DefaultPolicy()
	if p.MinPairedTasks == 0 {
		p.MinPairedTasks = max(d.MinPairedTasks, t.Config.MinTasks)
	}
	if p.MinRepeats == 0 {
		p.MinRepeats = d.MinRepeats
	}
	if p.MinSavingsPct == 0 {
		p.MinSavingsPct = t.Config.MinSavingsP
	}
	if p.MaxLatencyIncreasePct == 0 {
		p.MaxLatencyIncreasePct = d.MaxLatencyIncreasePct
	}
	if p.NoninferiorityMargin == 0 {
		p.NoninferiorityMargin = d.NoninferiorityMargin
	}
	return p
}

// LoadState reads the tuner state.
func (p Paths) LoadState() State {
	var s State
	if data, err := os.ReadFile(p.statePath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

func (p Paths) saveState(s State) error {
	if err := os.MkdirAll(p.TuneDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return engineering.AtomicWrite(p.statePath(), data)
}

// LoadPending returns the pending proposal, if any.
func (p Paths) LoadPending() (*Pending, error) {
	data, err := os.ReadFile(p.pendingPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pending Pending
	if err := json.Unmarshal(data, &pending); err != nil {
		return nil, err
	}
	pending.Overrides = pending.Overrides.Normalize()
	return &pending, nil
}

func (p Paths) savePending(pending *Pending) error {
	if pending == nil {
		if err := os.Remove(p.pendingPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(p.TuneDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(pending, "", "  ")
	if err != nil {
		return err
	}
	return engineering.AtomicWrite(p.pendingPath(), data)
}

// Run executes one tuning run. It spends model tokens inside the budget,
// writes a report, and, only when a confirmed winner exists and opts.Adopt is
// set, updates the tuned profile. A run that cannot start (no model, too few
// tasks) spends nothing and says why in the report.
func (t *Tuner) Run(ctx context.Context, opts RunOptions) (Report, error) {
	cfg := t.Config.Resolved()
	t.Config = cfg
	started := t.now()
	report := Report{
		ID: "t-" + started.UTC().Format("20060102-150405"), Trigger: opts.Trigger, Started: started.UTC(), Model: cfg.Model,
		Budget: Budget{MaxTokens: cfg.MaxTokens, MaxCostUSD: cfg.MaxCostUSD, MaxDuration: time.Duration(cfg.MaxMinutes) * time.Minute},
		Policy: t.policy(),
	}
	if report.Trigger == "" {
		report.Trigger = "tool"
	}
	if _, loaded := running.LoadOrStore(t.Paths.WorkDir, true); loaded {
		return report, ErrBusy
	}
	defer running.Delete(t.Paths.WorkDir)

	state := t.Paths.LoadState()
	state.LastAttempt = started.UTC()
	finish := func(status string, err error) (Report, error) {
		report.Finished = t.now().UTC()
		if err == nil && report.StoppedBy != "" && status == "completed" {
			status = "stopped: " + report.StoppedBy
		}
		state.LastStatus, state.LastReport = status, report.ID
		if err == nil {
			state.LastRun = report.Finished
		}
		if werr := t.writeReport(report); werr != nil {
			err = errors.Join(err, werr)
		}
		if werr := t.Paths.saveState(state); werr != nil {
			err = errors.Join(err, werr)
		}
		return report, err
	}

	if cfg.Model == "" {
		report.StoppedBy = "no model configured (harness_autotune.model)"
		return finish("not started", nil)
	}
	if bad := append(UnknownKnobs(cfg.Knobs), UnknownKnobs(cfg.Pinned)...); len(bad) > 0 {
		return finish("invalid configuration", fmt.Errorf("unknown tuning knobs in harness_autotune: %v", bad))
	}
	if err := EnsureSandbox(t.Paths.WorkDir, t.Paths.TuneDir()); err != nil {
		return finish("unsafe sandbox", err)
	}
	store := NewStore(t.Paths.WorkDir)
	profile, err := store.Load()
	if err != nil {
		return finish("profile unreadable", err)
	}
	report.Baseline = profile.Overrides.Clone()
	baseFrag, err := profile.Overrides.Fragment()
	if err != nil {
		return finish("profile invalid", err)
	}

	corpus, err := BuildCorpus(ctx, CorpusOptions{
		WorkDir: t.Paths.WorkDir, DataDir: t.Paths.DataDir, SuiteDir: t.Paths.SuiteDir(),
		MaxTasks: cfg.MaxTasks, Source: t.Source, Runner: t.Runner,
	})
	report.Corpus = corpus
	if err != nil {
		return finish("corpus failed", err)
	}
	policy := t.policy()
	if len(corpus.Tasks) < max(cfg.MinTasks, policy.MinPairedTasks) {
		report.StoppedBy = fmt.Sprintf("the corpus has %d valid tasks; at least %d are needed for a trustworthy comparison", len(corpus.Tasks), max(cfg.MinTasks, policy.MinPairedTasks))
		return finish("not started", nil)
	}
	if !cfg.AllowTools && t.Eval == nil {
		report.Notes = append(report.Notes, "allow_tools is off: the agent cannot edit or run anything in the evaluation copies, so most tasks will fail for both variants.")
	}

	pinned := append(append([]string{}, cfg.Pinned...), PinnedByProject(t.Paths.WorkDir)...)
	space := SearchSpace{Allowed: cfg.Knobs, Pinned: pinned, Capabilities: t.Capabilities, Tested: state.Tested}
	runCtx, cancel := context.WithTimeout(ctx, report.Budget.MaxDuration)
	defer cancel()
	meter := NewMeter(report.Budget, cancel)
	evalFn := t.Eval
	if evalFn == nil {
		evalFn = t.benchEval
	}
	evalRuns := len(corpus.Tasks) * cfg.Repeats * 2

	evaluate := func(v Variant, label string) EvalRecord {
		rec := EvalRecord{Variant: v, Label: label}
		after := v.Apply(profile.Overrides)
		frag, ferr := after.Fragment()
		if ferr == nil {
			ferr = ValidateFragment(frag)
		}
		switch {
		case ferr != nil:
			rec.Skipped = "invalid variant: " + ferr.Error()
			rec.Decision = Decision{OutcomeInsufficient, rec.Skipped}
			return rec
		case reflect.DeepEqual(after, profile.Overrides) || string(frag) == string(baseFrag):
			rec.Skipped = "identical to the baseline"
			rec.Decision = Decision{OutcomeInsufficient, rec.Skipped}
			return rec
		}
		rec.Fragment = frag
		// Reserve room for a confirmation run as well.
		if ok, why := meter.Affordable(2 * evalRuns); !ok {
			rec.Skipped = why
			rec.Decision = Decision{OutcomeInsufficient, "not evaluated: " + why}
			return rec
		}
		evid, eerr := evalFn(runCtx, EvalSpec{
			Suite: t.Paths.SuiteDir(), Tasks: corpus.Tasks, Model: cfg.Model, Repeats: cfg.Repeats,
			Baseline: baseFrag, Candidate: frag, AllowTools: cfg.AllowTools,
			Output: filepath.Join(t.Paths.TuneDir(), "work", report.ID+"-"+sanitize(label)+".json"),
		}, meter)
		if eerr != nil && runCtx.Err() != nil {
			why := meter.Exceeded()
			if why == "" {
				why = "time budget reached or run cancelled"
			}
			rec.Skipped = "stopped mid-evaluation: " + why
			rec.Decision = Decision{OutcomeInsufficient, rec.Skipped}
			return rec
		}
		if eerr != nil {
			rec.Skipped = "evaluation failed: " + eerr.Error()
			rec.Decision = Decision{OutcomeInsufficient, rec.Skipped}
			return rec
		}
		rec.Evidence = &evid
		rec.Decision = Decide(evid, policy)
		return rec
	}

	reserve := min(cfg.MaxPairs, cfg.MaxVariants-1)
	singles := SingleFactor(profile.Overrides, space, cfg.MaxVariants-reserve)
	if len(singles) == 0 {
		report.Notes = append(report.Notes, "no knob is left to try: every permitted knob is pinned, restricted or already at each tried value")
	}
	tested := map[string]int{}
	for _, v := range singles {
		if runCtx.Err() != nil || meter.Check() != "" {
			break
		}
		rec := evaluate(v, v.Label())
		report.Evaluations = append(report.Evaluations, rec)
		if rec.Evidence != nil {
			for id := range v.Changes {
				tested[id]++
			}
		}
	}
	promising := rankPromising(report.Evaluations)
	pairBudget := min(cfg.MaxPairs, cfg.MaxVariants-len(report.Evaluations))
	for _, v := range Pairwise(promising, max(pairBudget, 0)) {
		if runCtx.Err() != nil || meter.Check() != "" {
			break
		}
		report.Evaluations = append(report.Evaluations, evaluate(v, v.Label()))
	}

	if best, ok := bestEligible(report.Evaluations); ok {
		report.Winner = t.confirm(runCtx, best, profile, baseFrag, corpus, cfg, evalFn, meter, policy, report.ID)
	}
	report.Spent = meter.Spent()
	report.StoppedBy = meter.Exceeded()
	if report.StoppedBy == "" && runCtx.Err() != nil {
		report.StoppedBy = "cancelled"
	}

	if w := report.Winner; w != nil && w.Confirmed {
		evidence := fmt.Sprintf("%s: %s; confirmed on a fresh run: %s", w.Label, w.Screening.Reason, w.Confirmation.Reason)
		pending := &Pending{ReportID: report.ID, Created: t.now().UTC(), BaseRevision: profile.Revision, Label: w.Label, Overrides: w.Overrides, Evidence: evidence}
		if opts.Adopt {
			entry, aerr := store.Adopt(w.Overrides, report.Trigger, report.ID, evidence)
			if aerr != nil {
				w.PendingReason = "adoption failed: " + aerr.Error()
				return finish("adoption failed", aerr)
			}
			w.AdoptedID = entry.ID
			_ = t.Paths.savePending(nil)
		} else {
			w.PendingReason = "awaiting the adopt action"
			if perr := t.Paths.savePending(pending); perr != nil {
				return finish("pending proposal not saved", perr)
			}
		}
	}
	if state.Tested == nil {
		state.Tested = map[string]int{}
	}
	for id, n := range tested {
		state.Tested[id] += n
	}
	return finish("completed", nil)
}

// confirm re-runs the best screened variant on fresh attempts and requires
// the decision to hold. Screening many variants on the same tasks invites a
// lucky winner; an independent second run is what makes adoption honest.
func (t *Tuner) confirm(ctx context.Context, best EvalRecord, profile Profile, baseFrag json.RawMessage, corpus Corpus, cfg config.HarnessAutotune, evalFn EvalFunc, meter *Meter, policy Policy, runID string) *Winner {
	w := &Winner{Variant: best.Variant, Label: best.Label, Overrides: best.Variant.Apply(profile.Overrides), Screening: best.Decision}
	if ok, why := meter.Affordable(len(corpus.Tasks) * cfg.Repeats * 2); !ok {
		w.NotConfirmed = "no budget left for a confirmation run: " + why
		return w
	}
	evid, err := evalFn(ctx, EvalSpec{
		Suite: t.Paths.SuiteDir(), Tasks: corpus.Tasks, Model: cfg.Model, Repeats: cfg.Repeats,
		Baseline: baseFrag, Candidate: best.Fragment, AllowTools: cfg.AllowTools,
		Output: filepath.Join(t.Paths.TuneDir(), "work", runID+"-confirm.json"),
	}, meter)
	if err != nil && ctx.Err() != nil {
		w.NotConfirmed = "the confirmation run was cut short by the budget"
		return w
	}
	if err != nil {
		w.NotConfirmed = "the confirmation run failed: " + err.Error()
		return w
	}
	d := Decide(evid, policy)
	w.Confirmation, w.ConfirmEvid = &d, &evid
	if !d.Outcome.Eligible() {
		w.NotConfirmed = "the win did not repeat: " + d.Reason
		return w
	}
	w.Confirmed = true
	return w
}

// rankPromising returns the single-factor variants worth combining, best
// first: those that are eligible, and those that are not worse and not
// costlier.
func rankPromising(records []EvalRecord) []Variant {
	type scored struct {
		v     Variant
		score float64
	}
	var list []scored
	for _, r := range records {
		if r.Evidence == nil || r.Variant.Phase != PhaseSingle {
			continue
		}
		c := r.Evidence.Comparison
		ok := r.Decision.Outcome.Eligible() ||
			r.Decision.Outcome == OutcomeRejectNoGain && c.Candidate.PassRate >= c.Baseline.PassRate && c.Losses <= c.Wins && r.Evidence.SavingsPct() >= 0
		if ok {
			list = append(list, scored{r.Variant, c.ScoreDelta + r.Evidence.SavingsPct()/10})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	out := make([]Variant, len(list))
	for i, s := range list {
		out[i] = s.v
	}
	return out
}

// bestEligible picks the variant to confirm: clear wins before cheaper ties,
// then the larger paired score gain, then the larger saving.
func bestEligible(records []EvalRecord) (EvalRecord, bool) {
	var eligible []EvalRecord
	for _, r := range records {
		if r.Evidence != nil && r.Decision.Outcome.Eligible() {
			eligible = append(eligible, r)
		}
	}
	if len(eligible) == 0 {
		return EvalRecord{}, false
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		a, b := eligible[i], eligible[j]
		if (a.Decision.Outcome == OutcomeAdopt) != (b.Decision.Outcome == OutcomeAdopt) {
			return a.Decision.Outcome == OutcomeAdopt
		}
		if a.Evidence.Comparison.ScoreDelta != b.Evidence.Comparison.ScoreDelta {
			return a.Evidence.Comparison.ScoreDelta > b.Evidence.Comparison.ScoreDelta
		}
		return a.Evidence.SavingsPct() > b.Evidence.SavingsPct()
	})
	return eligible[0], true
}

func sanitize(label string) string {
	out := make([]rune, 0, len(label))
	for _, r := range label {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			out = append(out, r)
		default:
			out = append(out, '-')
		}
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return string(out)
}

// benchEval runs one paired evaluation with the evaluation engine: the same
// tasks under the baseline and the candidate fragment, interleaved attempt
// by attempt, in disposable workspaces. Statistics come from
// evaluation.CompareVariants.
func (t *Tuner) benchEval(ctx context.Context, spec EvalSpec, meter *Meter) (Evidence, error) {
	if err := os.MkdirAll(filepath.Dir(spec.Output), 0o755); err != nil {
		return Evidence{}, err
	}
	if err := EnsureSandbox(t.Paths.WorkDir, filepath.Dir(spec.Output)); err != nil {
		return Evidence{}, err
	}
	program := t.Program
	if program == "" {
		exe, err := os.Executable()
		if err != nil {
			return Evidence{}, err
		}
		program = exe
	}
	result, err := evaluation.RunImprove(ctx, evaluation.ImproveOptions{
		Suite: spec.Suite, Model: spec.Model, Tasks: spec.Tasks, Repeats: spec.Repeats,
		BaselineConfig: spec.Baseline, CandidateConfig: spec.Candidate, AllowTools: spec.AllowTools,
		Program: program, Output: spec.Output, Runner: meter.Runner(t.Runner),
	})
	evid := Evidence{
		Comparison:         result.Comparison,
		BaselineLatencyMS:  MeanLatencyMS(result.Records, evaluation.ImproveBaseline),
		CandidateLatencyMS: MeanLatencyMS(result.Records, evaluation.ImproveCandidate),
	}
	return evid, err
}

func (t *Tuner) writeReport(r Report) error {
	dir := t.Paths.ReportsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := engineering.AtomicWrite(filepath.Join(dir, r.ID+".json"), data); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names[:max(0, len(names)-50)] {
		_ = os.Remove(filepath.Join(dir, name))
	}
	return nil
}

// LoadReport reads a report by ID; an empty ID returns the latest.
func (p Paths) LoadReport(id string) (Report, error) {
	if id == "" {
		entries, err := os.ReadDir(p.ReportsDir())
		if err != nil {
			return Report{}, errors.New("no tuning report exists yet")
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				names = append(names, strings.TrimSuffix(e.Name(), ".json"))
			}
		}
		if len(names) == 0 {
			return Report{}, errors.New("no tuning report exists yet")
		}
		sort.Strings(names)
		id = names[len(names)-1]
	}
	if filepath.Base(id) != id {
		return Report{}, fmt.Errorf("invalid report id %q", id)
	}
	data, err := os.ReadFile(filepath.Join(p.ReportsDir(), id+".json"))
	if err != nil {
		return Report{}, err
	}
	var r Report
	return r, json.Unmarshal(data, &r)
}

// AdoptPending writes the pending proposal to the profile. It refuses a
// proposal made against a profile revision that has since changed, because
// the evidence no longer describes the baseline.
func (p Paths) AdoptPending(source string) (HistoryEntry, error) {
	pending, err := p.LoadPending()
	if err != nil {
		return HistoryEntry{}, err
	}
	if pending == nil {
		return HistoryEntry{}, errors.New("there is no pending proposal; run a tuning run first")
	}
	store := NewStore(p.WorkDir)
	current, err := store.Load()
	if err != nil {
		return HistoryEntry{}, err
	}
	if current.Revision != pending.BaseRevision {
		return HistoryEntry{}, errors.New("the tuned profile changed since this proposal was made; run a new tuning run")
	}
	entry, err := store.Adopt(pending.Overrides, source, pending.ReportID, pending.Evidence)
	if err != nil {
		return HistoryEntry{}, err
	}
	return entry, p.savePending(nil)
}
