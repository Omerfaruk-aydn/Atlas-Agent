package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
	"github.com/stretchr/testify/require"
)

// polishAgent works in a project whose feature list has one feature, done
// or not.
func polishAgent(t *testing.T, done bool) *sessionAgent {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, workplan.Dir), 0o755))
	plan := fmt.Sprintf(`{"goal":"island","verify":[{"name":"serve","command":"python -m http.server"}],"features":[{"id":"scene","title":"Scene","acceptance":"renders","verify":"screenshot","done":%t}]}`, done)
	require.NoError(t, os.WriteFile(filepath.Join(root, workplan.Dir, workplan.PlanFile), []byte(plan), 0o644))
	return &sessionAgent{workingDir: root, evaluatorLedgers: csync.NewMap[string, *evaluatorLedger](), tools: csync.NewSlice[fantasy.AgentTool]()}
}

func editSteps(n int) []fantasy.StepResult {
	steps := make([]fantasy.StepResult, n)
	for i := range steps {
		steps[i] = fantasy.StepResult{Response: fantasy.Response{Content: fantasy.ResponseContent{
			fantasy.ToolResultContent{ToolCallID: fmt.Sprintf("e%d", i), ToolName: "edit", Result: fantasy.ToolResultOutputContentText{Text: "edited"}},
		}}}
	}
	return steps
}

func TestPolishGuardRemindsThenEndsTheTurnAfterCompletion(t *testing.T) {
	t.Parallel()
	a := polishAgent(t, true)
	m := &strategyMonitor{}
	ledger := a.evaluatorLedgerFor("s")

	// Completion is first seen after 5 edits; those keep counting.
	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(5)))
	require.Equal(t, "act:5:0", m.polish.activity(editSteps(5)))
	require.Empty(t, m.takePending())

	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(5+polishEditAllowance)))
	first := m.takePending()
	require.Contains(t, first, "<polish_check>")
	require.NotContains(t, first, "last reminder")
	// Further edits no longer move the progress mark.
	require.Equal(t, m.polish.activity(editSteps(5+polishEditAllowance)), m.polish.activity(editSteps(5+polishEditAllowance+3)))

	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(5+2*polishEditAllowance)))
	require.Contains(t, m.takePending(), "last reminder")
	require.True(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(5+polishStopEdits)))
	require.Contains(t, m.stopped, "polishing finished work")
}

func TestPolishGuardStaysQuietWhileWorkIsOpen(t *testing.T) {
	t.Parallel()
	a := polishAgent(t, false)
	m := &strategyMonitor{}
	ledger := a.evaluatorLedgerFor("s")
	// The plan is first seen at step 1, so the stretch is complete at
	// step planCheckpointSteps+1.
	for n := 1; n <= planCheckpointSteps; n++ {
		require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(n)))
		require.Empty(t, m.takePending(), "step %d", n)
	}
	require.Equal(t, fmt.Sprintf("act:%d:0", planCheckpointSteps+10), m.polish.activity(editSteps(planCheckpointSteps+10)))
	// After a long stretch with no item changing status, one checkpoint.
	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(planCheckpointSteps+1)))
	require.Contains(t, m.takePending(), "<plan_checkpoint>")
	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(planCheckpointSteps+2)))
	require.Empty(t, m.takePending())
	require.Empty(t, m.stopped)
}

func TestPolishGuardIgnoresCompletionWithAFailingCheck(t *testing.T) {
	t.Parallel()
	a := polishAgent(t, true)
	m := &strategyMonitor{}
	ledger := a.evaluatorLedgerFor("s")
	ledger.runs = map[string]evaluatorCommand{"go test": {command: "go test", failed: true}}
	require.False(t, a.watchPolish(t.Context(), m, ledger, "s", editSteps(5+polishStopEdits)))
	require.Empty(t, m.stopped)
	require.False(t, m.polish.complete)
}
