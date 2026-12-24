package runledger

import (
	"os"
	"sync"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
	"github.com/stretchr/testify/require"
)

func TestLedgerChainRedactionAndTurns(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, vault.Register("ledger-test", "super-secret-ledger-value"))
	turn := Begin(root, "ledger-test", 0, "trace-1")
	require.NotNil(t, turn)
	require.Equal(t, 1, turn.TurnNumber())
	turn.Record(Event{Kind: KindTurnStart, Prompt: "fix the secret super-secret-ledger-value flow"})
	turn.Record(Event{
		Kind: KindStep, Step: 1, MessageID: "msg-1", Provider: "p", Model: "m", Effort: "low", Phase: "implementation",
		ContextTokens: 1200, InputTokens: 100, OutputTokens: 40, CacheReadTokens: 800, CacheWriteTokens: 200, CostUSD: 0.012, DurationMS: 1500, FinishReason: "tool_use",
		ToolCalls: []ToolCall{{CallID: "c1", Name: "edit", Input: `{"cmd":"echo super-secret-ledger-value"}`, Output: "ok super-secret-ledger-value"}},
	})
	turn.Record(Event{Kind: KindVerdict, Verdict: "complete", Review: "passed", Reasons: []string{"ok"}, Rows: []RequirementRow{{RequirementID: "R1", Status: "verified", Verdict: "met", Tests: []string{"go test ./..."}}}})
	turn.Record(Event{Kind: KindTurnEnd, Outcome: "finished", Reason: "done", DurationMS: 2000})

	second := Begin(root, "ledger-test", 0, "trace-2")
	require.Equal(t, 2, second.TurnNumber())
	second.Record(Event{Kind: KindTurnStart, Prompt: "second"})
	second.Record(Event{Kind: KindStep, Step: 1, MessageID: "msg-2", Provider: "p", Model: "m"})
	second.Record(Event{Kind: KindTurnEnd, Outcome: "finished"})

	events, err := Load(root, "ledger-test", 0)
	require.NoError(t, err)
	require.Len(t, events, 7)
	require.NoError(t, Verify(events))
	require.Equal(t, []int{1, 2}, Turns(events))
	turnStart := events[0]
	require.NotContains(t, turnStart.Prompt, "super-secret-ledger-value")
	require.Contains(t, turnStart.Prompt, "[REDACTED]")
	require.NotEmpty(t, turnStart.PromptHash)
	first := events[1]
	require.NotContains(t, first.ToolCalls[0].Input, "super-secret-ledger-value")
	require.Contains(t, first.ToolCalls[0].Input, "[REDACTED]")
	require.NotContains(t, first.ToolCalls[0].Output, "super-secret-ledger-value")
	require.Contains(t, first.ToolCalls[0].Output, "[REDACTED]")
	require.NotEmpty(t, first.ToolCalls[0].OutputHash)

	// Tampering is detected by Verify.
	tampered := append([]Event(nil), events...)
	tampered[2].CostUSD = 99
	require.ErrorContains(t, Verify(tampered), "invalid hash")

	turnOne, err := LoadTurn(root, "ledger-test", 1)
	require.NoError(t, err)
	require.Len(t, turnOne, 4)
	msg, step, err := ResolveStepMessage(events, 1, 1)
	require.NoError(t, err)
	require.Equal(t, "msg-1", msg)
	require.Equal(t, 1, step)
	last, lastStep, err := ResolveStepMessage(events, 2, 0)
	require.NoError(t, err)
	require.Equal(t, "msg-2", last)
	require.Equal(t, 1, lastStep)
	_, _, err = ResolveStepMessage(events, 1, 9)
	require.ErrorContains(t, err, "no ledger step 9")

	view := BuildReplay(events)
	require.Len(t, view.Turns, 2)
	require.Equal(t, 2, view.Steps)
	require.Equal(t, 1, view.ToolCalls)
	require.InDelta(t, 0.012, view.TotalCost, 1e-9)
	require.Equal(t, "complete", view.Turns[0].Verdict)
	require.Len(t, view.Turns[0].Rows, 1)
	text := FormatReplay(view)
	require.Contains(t, text, "TURN 1")
	require.Contains(t, text, "step 1: model=p/m#low phase=implementation")
	require.Contains(t, text, "requirement R1")
	require.Contains(t, text, "verdict: complete")
}

func TestLedgerRotationKeepsChainAndConcurrency(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// Write concurrent turns on one session; the hash chain must remain
	// valid and every event must be present.
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			turn := Begin(root, "concurrent", 0, "")
			turn.Record(Event{Kind: KindTurnStart, Prompt: "p"})
			turn.Record(Event{Kind: KindTurnEnd, Outcome: "finished"})
			_ = n
		}(i)
	}
	wg.Wait()
	events, err := Load(root, "concurrent", 0)
	require.NoError(t, err)
	require.Len(t, events, 8)
	require.NoError(t, Verify(events))

	// A rotation keeps the chain link from the archived generation into the
	// current file.
	path := ledgerPath(root, "rotate")
	turn := Begin(root, "rotate", 0, "")
	turn.Record(Event{Kind: KindTurnStart})
	// Simulate rotation: the current generation becomes the archive and the
	// chain continues into a fresh file.
	require.NoError(t, os.Rename(path, path+".1"))
	turn.Record(Event{Kind: KindTurnEnd, Outcome: "finished"})
	events, err = Load(root, "rotate", 0)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.NoError(t, Verify(events))
}
