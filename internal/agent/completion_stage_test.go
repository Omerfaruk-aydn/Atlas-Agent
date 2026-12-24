package agent

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

func TestRunCompletionStagesOrderSkipAndShortCircuit(t *testing.T) {
	t.Parallel()
	var ran []string
	stages := []completionStage{
		{Name: "first", Run: func() (evaluatorDecision, bool) {
			ran = append(ran, "first")
			time.Sleep(time.Millisecond)
			return evaluatorDecision{}, false
		}},
		{Name: "skipped", Skip: func() string { ran = append(ran, "skip-check"); return "no_changes" }},
		{Name: "stop", Run: func() (evaluatorDecision, bool) {
			ran = append(ran, "stop")
			return evaluatorDecision{Continue: "fix it", Review: reviewFailed}, true
		}},
		{Name: "never", Run: func() (evaluatorDecision, bool) {
			ran = append(ran, "never")
			return evaluatorDecision{}, false
		}},
	}
	decision, reports, stopped := runCompletionStages(stages)
	require.True(t, stopped)
	require.Equal(t, "fix it", decision.Continue)
	require.Equal(t, []string{"first", "skip-check", "stop"}, ran)
	require.Len(t, reports, 3)
	require.Equal(t, "first", reports[0].Name)
	require.Equal(t, "pass", reports[0].Outcome)
	require.Equal(t, "skipped", reports[1].Outcome)
	require.Equal(t, "no_changes", reports[1].Reason)
	require.Equal(t, "stop", reports[2].Name)
	require.Equal(t, "send_back", reports[2].Outcome)
	require.Equal(t, "required_work_remaining", reports[2].Reason)
	require.GreaterOrEqual(t, reports[0].DurationMS, int64(0))
}

func TestRunCompletionStagesStopOnSkipReturnsZeroDecision(t *testing.T) {
	t.Parallel()
	decision, reports, stopped := runCompletionStages([]completionStage{{
		Name: "change_detection", StopOnSkip: true,
		Skip: func() string { return "no_changes_for_gate" },
	}})
	require.True(t, stopped)
	require.Equal(t, evaluatorDecision{}, decision)
	require.Len(t, reports, 1)
	require.Equal(t, "skipped", reports[0].Outcome)
	require.Equal(t, "no_changes_for_gate", reports[0].Reason)
}

func TestCompletionStageOutcomeVocabulary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		decision evaluatorDecision
		stop     bool
		outcome  string
		reason   string
	}{
		{"pass", evaluatorDecision{}, false, "pass", ""},
		{"continue", evaluatorDecision{Continue: "x"}, true, "send_back", "required_work_remaining"},
		{"unresolved", evaluatorDecision{Unresolved: "x"}, true, "unresolved", "repair_budget_exhausted"},
		{"unverified", evaluatorDecision{Unverified: "x", Review: reviewUnavailable}, true, "unverified", "unavailable"},
		{"waived", evaluatorDecision{Review: reviewWaived}, true, "skipped", "review_waived"},
		{"reviewed", evaluatorDecision{Review: reviewPassed}, true, "pass", "review_passed"},
		{"failed", evaluatorDecision{Review: reviewFailed}, true, "send_back", "review_failed"},
		{"other", evaluatorDecision{}, true, "failed", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome, reason := completionStageOutcome(tc.decision, tc.stop)
			require.Equal(t, tc.outcome, outcome)
			require.Equal(t, tc.reason, reason)
		})
	}
}

func TestCompletionCheckpointCarriesSpineAndStages(t *testing.T) {
	t.Parallel()
	checkpoint := engineering.CompletionCheckpoint{
		Verdict: "complete",
		Spine: []engineering.RequirementTrace{{
			RequirementID: "R1", Tests: []string{"go test ./..."}, Verdict: "met",
		}},
		Stages: []engineering.CompletionStage{{Name: "evaluator", Outcome: "pass"}},
	}
	require.Len(t, checkpoint.Spine, 1)
	require.Len(t, checkpoint.Stages, 1)
}
