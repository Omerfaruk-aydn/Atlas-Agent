package harnesstune

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Status is a snapshot of the tuner for one project.
type Status struct {
	Enabled     bool      `json:"enabled"`
	Model       string    `json:"model"`
	AllowTools  bool      `json:"allow_tools"`
	AutoAdopt   bool      `json:"auto_adopt"`
	Running     bool      `json:"running"`
	Interval    string    `json:"interval"`
	NextDue     time.Time `json:"next_due,omitempty"`
	State       State     `json:"state"`
	Profile     Profile   `json:"profile"`
	Pending     *Pending  `json:"pending,omitempty"`
	Cases       int       `json:"corpus_cases"`
	Pinned      []string  `json:"pinned"`
	Budget      Budget    `json:"budget"`
	ProfilePath string    `json:"profile_path"`
}

// Status reports the tuner's configuration, schedule, profile and corpus size
// without spending anything.
func (t *Tuner) Status(ctx context.Context) (Status, error) {
	cfg := t.Config.Resolved()
	store := NewStore(t.Paths.WorkDir)
	profile, err := store.Load()
	if err != nil {
		return Status{}, err
	}
	pending, err := t.Paths.LoadPending()
	if err != nil {
		return Status{}, err
	}
	state := t.Paths.LoadState()
	_, isRunning := running.Load(t.Paths.WorkDir)
	st := Status{
		Enabled: t.Config.IsEnabled(), Model: cfg.Model, AllowTools: cfg.AllowTools, AutoAdopt: t.Config.AutoAdoptEnabled(),
		Running: isRunning, Interval: t.Config.Interval().String(), State: state, Profile: profile, Pending: pending,
		Pinned:      append(append([]string{}, cfg.Pinned...), PinnedByProject(t.Paths.WorkDir)...),
		Budget:      Budget{MaxTokens: cfg.MaxTokens, MaxCostUSD: cfg.MaxCostUSD, MaxDuration: time.Duration(cfg.MaxMinutes) * time.Minute},
		ProfilePath: store.ProfilePath(),
	}
	if st.Enabled {
		if state.LastAttempt.IsZero() {
			st.NextDue = t.now().UTC()
		} else {
			wait := t.Config.Interval()
			if state.LastStatus != "completed" {
				wait = min(wait, failureRetry)
			}
			st.NextDue = state.LastAttempt.Add(wait)
		}
	}
	source := t.Source
	if source == nil {
		source = FailureCorpusSource(t.Paths.DataDir)
	}
	if cases, err := source(ctx); err == nil {
		for _, c := range cases {
			if sameDir(c.WorkingDir, t.Paths.WorkDir) {
				st.Cases++
			}
		}
	}
	return st, nil
}

func formatValue(v any) string {
	if v == nil {
		return "default"
	}
	return fmt.Sprint(v)
}

// FormatOverrides renders a profile's overrides one per line.
func FormatOverrides(o Overrides) string {
	if len(o) == 0 {
		return "  (none: defaults and project configuration apply)\n"
	}
	ids := make([]string, 0, len(o))
	for id := range o {
		ids = append(ids, id)
	}
	sortStrings(ids)
	var sb strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&sb, "  %s = %v\n", id, o[id])
	}
	return sb.String()
}

// FormatDiff renders knob changes.
func FormatDiff(diff []Change) string {
	if len(diff) == 0 {
		return "  (no change)\n"
	}
	var sb strings.Builder
	for _, c := range diff {
		fmt.Fprintf(&sb, "  %s: %s -> %s\n", c.Knob, formatValue(c.From), formatValue(c.To))
	}
	return sb.String()
}

// FormatStatus renders a Status for the terminal or the model.
func FormatStatus(s Status) string {
	var sb strings.Builder
	state := "off"
	if s.Enabled {
		state = "on"
	}
	fmt.Fprintf(&sb, "Harness auto-tuner: %s (model %q, every %s, tools %s, auto-adopt %v)\n", state, s.Model, s.Interval, map[bool]string{true: "allowed", false: "not allowed"}[s.AllowTools], s.AutoAdopt)
	if s.Running {
		sb.WriteString("A tuning run is in progress.\n")
	}
	if !s.NextDue.IsZero() {
		fmt.Fprintf(&sb, "Next scheduled run: %s\n", s.NextDue.Local().Format("2006-01-02 15:04"))
	}
	if !s.State.LastRun.IsZero() || s.State.LastStatus != "" {
		fmt.Fprintf(&sb, "Last run: %s, %s (report %s)\n", s.State.LastRun.Local().Format("2006-01-02 15:04"), s.State.LastStatus, s.State.LastReport)
	}
	fmt.Fprintf(&sb, "Budget per run: %d tokens, $%.2f, %s\n", s.Budget.MaxTokens, s.Budget.MaxCostUSD, s.Budget.MaxDuration)
	fmt.Fprintf(&sb, "Corpus: %d recorded requests for this repository.\n", s.Cases)
	fmt.Fprintf(&sb, "Tuned profile %s (revision %q):\n%s", s.ProfilePath, s.Profile.Revision, FormatOverrides(s.Profile.Overrides))
	if len(s.Pinned) > 0 {
		fmt.Fprintf(&sb, "Pinned knobs (never tuned): %s\n", strings.Join(s.Pinned, ", "))
	}
	if s.Pending != nil {
		fmt.Fprintf(&sb, "Pending proposal from %s: %s\n  %s\nApply it with harness_tune adopt.\n", s.Pending.ReportID, s.Pending.Label, s.Pending.Evidence)
	}
	return sb.String()
}

// FormatReport renders a run report.
func FormatReport(r Report) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Tuning report %s (%s, model %q)\n", r.ID, r.Trigger, r.Model)
	fmt.Fprintf(&sb, "Corpus: %d tasks (%d cases examined, %d from other repositories, %d unreplayable)\n", len(r.Corpus.Tasks), r.Corpus.Considered, r.Corpus.OtherRepository, r.Corpus.Unreplayable)
	fmt.Fprintf(&sb, "Spent: %d tokens, $%.4f, %s over %d agent runs (budget %d tokens, $%.2f, %s)\n", r.Spent.Tokens, r.Spent.CostUSD, r.Spent.Duration.Round(time.Second), r.Spent.Runs, r.Budget.MaxTokens, r.Budget.MaxCostUSD, r.Budget.MaxDuration)
	if r.StoppedBy != "" {
		fmt.Fprintf(&sb, "Stopped: %s\n", r.StoppedBy)
	}
	for _, rec := range r.Evaluations {
		if rec.Evidence == nil {
			fmt.Fprintf(&sb, "- [%s] %s: not evaluated (%s)\n", rec.Variant.Phase, rec.Label, rec.Skipped)
			continue
		}
		c := rec.Evidence.Comparison
		fmt.Fprintf(&sb, "- [%s] %s: %s. pass %.0f%% -> %.0f%%, cost %+.0f%%, latency %+.0f%%, %d better/%d worse of %d tasks, p=%.3f. %s\n",
			rec.Variant.Phase, rec.Label, rec.Decision.Outcome, c.Baseline.PassRate*100, c.Candidate.PassRate*100, c.CostDelta, rec.Evidence.LatencyDeltaPct(), c.Wins, c.Losses, c.PairedTasks, c.SignTestP, rec.Decision.Reason)
	}
	switch w := r.Winner; {
	case w == nil:
		sb.WriteString("Winner: none. The profile is unchanged.\n")
	case w.Confirmed && w.AdoptedID != "":
		fmt.Fprintf(&sb, "Winner: %s, confirmed on a fresh run and adopted (%s).\n", w.Label, w.AdoptedID)
	case w.Confirmed:
		fmt.Fprintf(&sb, "Winner: %s, confirmed on a fresh run. Kept as a pending proposal: use harness_tune adopt.\n", w.Label)
	default:
		fmt.Fprintf(&sb, "Candidate %s was not adopted: %s\n", w.Label, w.NotConfirmed)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&sb, "Note: %s\n", n)
	}
	return sb.String()
}

// FormatHistory renders the log, newest first.
func FormatHistory(h []HistoryEntry) string {
	if len(h) == 0 {
		return "No tuned profile changes yet.\n"
	}
	var sb strings.Builder
	for i := len(h) - 1; i >= 0; i-- {
		e := h[i]
		fmt.Fprintf(&sb, "%s  %s  %s (%s)  revision %s\n%s", e.ID, e.Time.Local().Format("2006-01-02 15:04"), e.Action, e.Source, e.RevisionAfter, FormatDiff(e.Diff))
		if e.Evidence != "" {
			fmt.Fprintf(&sb, "  evidence: %s\n", e.Evidence)
		}
	}
	return sb.String()
}
