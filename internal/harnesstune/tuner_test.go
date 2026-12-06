package harnesstune

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/stretchr/testify/require"
)

// fakeEval answers evaluations from a table keyed by a substring of the
// candidate fragment; unmatched candidates tie at equal cost.
type fakeEval struct {
	mu     sync.Mutex
	rules  []fakeRule
	calls  []string
	tokens int64
}

type fakeRule struct {
	contains string
	// answers are used in order, one per call matching the rule; the last one
	// repeats.
	answers []Evidence
}

func (f *fakeEval) eval(ctx context.Context, spec EvalSpec, meter *Meter) (Evidence, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cand := string(spec.Candidate)
	n := 0
	for _, c := range f.calls {
		if c == cand {
			n++
		}
	}
	f.calls = append(f.calls, cand)
	if f.tokens > 0 {
		meter.Add(f.tokens, 0)
		if ctx.Err() != nil {
			return Evidence{}, ctx.Err()
		}
	}
	for _, r := range f.rules {
		if strings.Contains(cand, r.contains) {
			return r.answers[min(n, len(r.answers)-1)], nil
		}
	}
	return tie(), nil
}

func tie() Evidence {
	same := func(task, _ int) bool { return task < 3 }
	return evidenceFor(7, 3, same, same, 1, 1)
}

func win() Evidence  { return evidenceFor(7, 3, no, yes, 1, 1) }
func lose() Evidence { return evidenceFor(7, 3, yes, no, 1, 1) }
func cheaper() Evidence {
	same := func(task, _ int) bool { return task < 3 }
	return evidenceFor(7, 3, same, same, 1, 0.4)
}
func (f *fakeEval) n() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

func newTuner(t *testing.T, cases int, f *fakeEval) (*Tuner, Paths) {
	t.Helper()
	work, fixture := gitFixture(t, cases)
	paths := Paths{WorkDir: work, DataDir: ResolveDataDir(work, "")}
	enabled := true
	return &Tuner{
		Paths:  paths,
		Config: config.HarnessAutotune{Enabled: &enabled, Model: "test/model", MaxVariants: 6, MaxPairs: 1},
		Runner: redRunner,
		Source: func(context.Context) ([]harnessmetrics.Case, error) { return fixture, nil },
		Eval:   f.eval,
		Now:    func() time.Time { return time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC) },
	}, paths
}

func TestRunAdoptsConfirmedWinnerAndLogsIt(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"red_green":true`, answers: []Evidence{win()}}}}
	tuner, paths := newTuner(t, 7, f)
	report, err := tuner.Run(t.Context(), RunOptions{Trigger: "scheduled", Adopt: true})
	require.NoError(t, err)
	require.NotNil(t, report.Winner)
	require.True(t, report.Winner.Confirmed)
	require.NotEmpty(t, report.Winner.AdoptedID)
	require.Equal(t, OutcomeAdopt, report.Winner.Screening.Outcome)
	require.Equal(t, OutcomeAdopt, report.Winner.Confirmation.Outcome)

	profile, err := NewStore(paths.WorkDir).Load()
	require.NoError(t, err)
	require.Equal(t, Overrides{"harness.red_green": true}, profile.Overrides)
	history, err := NewStore(paths.WorkDir).History()
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "scheduled", history[0].Source)
	require.Equal(t, report.ID, history[0].Report)

	saved, err := paths.LoadReport("")
	require.NoError(t, err)
	require.Equal(t, report.ID, saved.ID)
	require.Equal(t, "completed", paths.LoadState().LastStatus)
	require.Contains(t, FormatReport(report), "adopted")
}

func TestRunWithoutAdoptKeepsAPendingProposal(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"victory_audit":true`, answers: []Evidence{win()}}}}
	tuner, paths := newTuner(t, 7, f)
	report, err := tuner.Run(t.Context(), RunOptions{Trigger: "tool"})
	require.NoError(t, err)
	require.True(t, report.Winner.Confirmed)
	require.Empty(t, report.Winner.AdoptedID)
	profile, _ := NewStore(paths.WorkDir).Load()
	require.Empty(t, profile.Overrides, "nothing is written without adoption")

	pending, err := paths.LoadPending()
	require.NoError(t, err)
	require.NotNil(t, pending)
	require.Equal(t, Overrides{"harness.victory_audit": true}, pending.Overrides)

	entry, err := paths.AdoptPending("tool")
	require.NoError(t, err)
	require.Equal(t, report.ID, entry.Report)
	pending, _ = paths.LoadPending()
	require.Nil(t, pending)
	_, err = paths.AdoptPending("tool")
	require.ErrorContains(t, err, "no pending proposal")
}

func TestAdoptPendingRefusesAStaleProposal(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"victory_audit":true`, answers: []Evidence{win()}}}}
	tuner, paths := newTuner(t, 7, f)
	_, err := tuner.Run(t.Context(), RunOptions{})
	require.NoError(t, err)
	_, err = NewStore(paths.WorkDir).Adopt(Overrides{"harness.red_green": true}, "manual", "", "")
	require.NoError(t, err)
	_, err = paths.AdoptPending("tool")
	require.ErrorContains(t, err, "changed since")
}

func TestRunDoesNotAdoptAWinThatDoesNotRepeat(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"red_green":true`, answers: []Evidence{win(), tie()}}}}
	tuner, paths := newTuner(t, 7, f)
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.NotNil(t, report.Winner)
	require.False(t, report.Winner.Confirmed)
	require.Contains(t, report.Winner.NotConfirmed, "did not repeat")
	profile, _ := NewStore(paths.WorkDir).Load()
	require.Empty(t, profile.Overrides)
	pending, _ := paths.LoadPending()
	require.Nil(t, pending)
}

func TestRunNeverAdoptsRegressionsOrLosses(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"options"`, answers: []Evidence{lose()}}}}
	tuner, paths := newTuner(t, 7, f)
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Nil(t, report.Winner)
	require.NotEmpty(t, report.Evaluations)
	for _, rec := range report.Evaluations {
		require.Equal(t, OutcomeRejectLoss, rec.Decision.Outcome)
	}
	profile, _ := NewStore(paths.WorkDir).Load()
	require.Empty(t, profile.Overrides)
	require.Contains(t, FormatReport(report), "profile is unchanged")
}

func TestRunAdoptsACheaperTie(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"evaluator"`, answers: []Evidence{cheaper()}}}}
	tuner, paths := newTuner(t, 7, f)
	tuner.Config.Knobs = []string{"gate.evaluator", "harness.red_green"}
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Equal(t, OutcomeAdoptCheaper, report.Winner.Screening.Outcome)
	profile, _ := NewStore(paths.WorkDir).Load()
	require.Equal(t, Overrides{"gate.evaluator": true}, profile.Overrides)
}

func TestRunEvaluatesPairsOfPromisingVariants(t *testing.T) {
	t.Parallel()
	f := &fakeEval{rules: []fakeRule{{contains: `"options"`, answers: []Evidence{cheaper()}}}}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.Knobs = []string{"harness.red_green", "harness.victory_audit"}
	tuner.Config.MaxVariants, tuner.Config.MaxPairs = 3, 1
	report, err := tuner.Run(t.Context(), RunOptions{})
	require.NoError(t, err)
	var pairs int
	for _, rec := range report.Evaluations {
		if rec.Variant.Phase == PhasePair {
			pairs++
			require.Len(t, rec.Variant.Changes, 2)
		}
	}
	require.Equal(t, 1, pairs)
}

func TestRunIsBoundedByMaxVariantsAndOnlyTriesValidKnobs(t *testing.T) {
	t.Parallel()
	f := &fakeEval{}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.MaxVariants, tuner.Config.MaxPairs = 4, 1
	report, err := tuner.Run(t.Context(), RunOptions{})
	require.NoError(t, err)
	require.LessOrEqual(t, len(report.Evaluations), 4)
	require.LessOrEqual(t, f.n(), 4, "no winner, so no confirmation run either")
	for _, call := range f.calls {
		require.NoError(t, ValidateFragment([]byte(call)), call)
	}
}

func TestRunSkipsPinnedKnobs(t *testing.T) {
	t.Parallel()
	f := &fakeEval{}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.MaxVariants = 40
	tuner.Config.Pinned = []string{"harness.red_green", "gate.evaluator"}
	_, err := tuner.Run(t.Context(), RunOptions{})
	require.NoError(t, err)
	require.NotZero(t, f.n())
	for _, call := range f.calls {
		require.NotContains(t, call, `"red_green"`)
		require.NotContains(t, call, `"disabled_gates":["evaluator"]`)
	}
}

func TestRunStopsWhenTheBudgetIsSpent(t *testing.T) {
	t.Parallel()
	f := &fakeEval{tokens: 500}
	tuner, paths := newTuner(t, 7, f)
	tuner.Config.MaxTokens = 1200
	tuner.Config.MaxVariants = 20
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Less(t, f.n(), 20, "the budget stops the search long before the variant cap")
	require.Equal(t, 1, f.n(), "after one observed evaluation the next would not fit with a confirmation reserve")
	require.LessOrEqual(t, report.Spent.Tokens, int64(1200))
	require.Contains(t, report.Evaluations[len(report.Evaluations)-1].Skipped, "budget")
	require.Equal(t, "completed", paths.LoadState().LastStatus[:9])
}

func TestRunStopsInFlightWhenALimitIsCrossed(t *testing.T) {
	t.Parallel()
	f := &fakeEval{tokens: 5000}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.MaxTokens = 1000
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Len(t, report.Evaluations, 1)
	require.Contains(t, report.Evaluations[0].Skipped, "stopped mid-evaluation")
	require.Contains(t, report.StoppedBy, "token budget")
	require.Nil(t, report.Winner, "a partial evaluation is never used")
	require.Contains(t, FormatReport(report), "Stopped: token budget")
}

func TestRunWithAWinnerButNoBudgetForConfirmationDoesNotAdopt(t *testing.T) {
	t.Parallel()
	f := &fakeEval{tokens: 400, rules: []fakeRule{{contains: `"options"`, answers: []Evidence{win()}}}}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.MaxTokens = 1000
	tuner.Config.MaxVariants = 2
	tuner.Config.MaxPairs = 0
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	if report.Winner != nil {
		require.False(t, report.Winner.Confirmed)
		require.Empty(t, report.Winner.AdoptedID)
	}
}

func TestRunWithTooFewTasksSpendsNothing(t *testing.T) {
	t.Parallel()
	f := &fakeEval{}
	tuner, paths := newTuner(t, 3, f)
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Zero(t, f.n())
	require.Contains(t, report.StoppedBy, "valid tasks")
	require.Equal(t, "not started", paths.LoadState().LastStatus)
	require.Zero(t, report.Spent.Tokens)
}

func TestRunNeedsAModelAndKnownKnobs(t *testing.T) {
	t.Parallel()
	f := &fakeEval{}
	tuner, _ := newTuner(t, 7, f)
	tuner.Config.Model = ""
	report, err := tuner.Run(t.Context(), RunOptions{})
	require.NoError(t, err)
	require.Contains(t, report.StoppedBy, "no model")
	tuner.Config.Model = "m"
	tuner.Config.Knobs = []string{"harness.imaginary"}
	_, err = tuner.Run(t.Context(), RunOptions{})
	require.ErrorContains(t, err, "unknown tuning knobs")
	require.Zero(t, f.n())
}

func TestRunRefusesToRunTwiceAtOnce(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	f := &fakeEval{}
	tuner, _ := newTuner(t, 7, f)
	tuner.Eval = func(ctx context.Context, spec EvalSpec, meter *Meter) (Evidence, error) {
		once.Do(func() { close(started) })
		<-release
		return tie(), nil
	}
	done := make(chan error, 1)
	go func() { _, err := tuner.Run(t.Context(), RunOptions{}); done <- err }()
	<-started
	_, err := tuner.Run(t.Context(), RunOptions{})
	require.ErrorIs(t, err, ErrBusy)
	st, err := tuner.Status(t.Context())
	require.NoError(t, err)
	require.True(t, st.Running)
	close(release)
	require.NoError(t, <-done)
}

func TestRunReportsEvaluationFailuresWithoutAdopting(t *testing.T) {
	t.Parallel()
	f := &fakeEval{}
	tuner, _ := newTuner(t, 7, f)
	tuner.Eval = func(context.Context, EvalSpec, *Meter) (Evidence, error) {
		return Evidence{}, errors.New("provider exploded")
	}
	report, err := tuner.Run(t.Context(), RunOptions{Adopt: true})
	require.NoError(t, err)
	require.Nil(t, report.Winner)
	require.Contains(t, report.Evaluations[0].Skipped, "evaluation failed")
}

func TestStatusReportsScheduleProfileAndCorpus(t *testing.T) {
	t.Parallel()
	tuner, paths := newTuner(t, 7, &fakeEval{})
	_, err := NewStore(paths.WorkDir).Adopt(Overrides{"harness.red_green": true}, "tool", "", "")
	require.NoError(t, err)
	st, err := tuner.Status(t.Context())
	require.NoError(t, err)
	require.True(t, st.Enabled)
	require.Equal(t, 7, st.Cases)
	require.Equal(t, Overrides{"harness.red_green": true}, st.Profile.Overrides)
	text := FormatStatus(st)
	require.Contains(t, text, "harness.red_green = true")
	require.Contains(t, text, "7 recorded requests")
}
