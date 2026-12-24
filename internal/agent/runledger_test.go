package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/runledger"
	"github.com/stretchr/testify/require"
)

func TestRunRecordsDurableLedgerStepsAndVerdict(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{steps: []scriptedStep{{text: "All done."}}}
	a, env, _ := newWorkLoopAgent(t, model)
	dataDir := t.TempDir()
	a.harness = harnessmetrics.New(func() string { return dataDir })
	sess, err := env.sessions.Create(t.Context(), "ledger")
	require.NoError(t, err)

	_, err = a.Run(t.Context(), SessionAgentCall{SessionID: sess.ID, Prompt: "say done", MaxOutputTokens: 1000})
	require.NoError(t, err)

	events, err := runledger.Load(dataDir, sess.ID, 0)
	require.NoError(t, err)
	require.NotEmpty(t, events)
	require.NoError(t, runledger.Verify(events))
	kinds := map[string]int{}
	for _, ev := range events {
		kinds[ev.Kind]++
		if ev.Kind == runledger.KindStep {
			require.Equal(t, "fake-model", ev.Model)
			require.NotEmpty(t, ev.MessageID)
			require.NotEmpty(t, ev.Provider)
		}
	}
	require.Equal(t, 1, kinds[runledger.KindTurnStart])
	require.GreaterOrEqual(t, kinds[runledger.KindStep], 1)
	require.Equal(t, 1, kinds[runledger.KindVerdict])
	require.Equal(t, 1, kinds[runledger.KindTurnEnd])
	view := runledger.BuildReplay(events)
	require.Len(t, view.Turns, 1)
	require.NotEmpty(t, view.Turns[0].Verdict)
}
