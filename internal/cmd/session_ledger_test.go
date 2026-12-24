package cmd

import (
	"bytes"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/db"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/runledger"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestSessionLedgerReplaysAndVerifies(t *testing.T) {
	dataDir := t.TempDir()
	conn, err := db.Connect(t.Context(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })
	sessions := session.NewService(db.New(conn), conn)
	sess, err := sessions.Create(t.Context(), "ledger replay")
	require.NoError(t, err)

	turn := runledger.Begin(dataDir, sess.ID, 0, "trace-x")
	require.NotNil(t, turn)
	turn.Record(runledger.Event{Kind: runledger.KindTurnStart, Prompt: "say done"})
	turn.Record(runledger.Event{
		Kind: runledger.KindStep, Step: 1, MessageID: "msg-1", Provider: "p", Model: "m", Phase: "implementation",
		InputTokens: 10, OutputTokens: 4, CostUSD: 0.01, DurationMS: 120, FinishReason: "end_turn",
		ToolCalls: []runledger.ToolCall{{Name: "edit", Output: "ok"}},
	})
	turn.Record(runledger.Event{Kind: runledger.KindVerdict, Verdict: "complete", Review: "passed", Rows: []runledger.RequirementRow{{RequirementID: "R1", Status: "verified", Verdict: "met", Tests: []string{"go test ./..."}}}})
	turn.Record(runledger.Event{Kind: runledger.KindTurnEnd, Outcome: "finished", DurationMS: 200})

	var out bytes.Buffer
	c := &cobra.Command{}
	c.Flags().String("data-dir", dataDir, "")
	c.Flags().String("cwd", "", "")
	c.SetContext(t.Context())
	c.SetOut(&out)
	sessionLedgerTurn = 0
	sessionLedgerJSON = false
	t.Cleanup(func() { sessionLedgerTurn, sessionLedgerJSON = 0, false })
	require.NoError(t, runSessionLedger(c, []string{sess.ID}))
	require.Contains(t, out.String(), "TURN 1")
	require.Contains(t, out.String(), "requirement R1")
	require.Contains(t, out.String(), "verdict: complete")
}

func TestSessionLedgerJSONOutput(t *testing.T) {
	dataDir := t.TempDir()
	conn, err := db.Connect(t.Context(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })
	sessions := session.NewService(db.New(conn), conn)
	sess, err := sessions.Create(t.Context(), "ledger json")
	require.NoError(t, err)
	turn := runledger.Begin(dataDir, sess.ID, 0, "")
	turn.Record(runledger.Event{Kind: runledger.KindTurnStart, Prompt: "hello"})
	turn.Record(runledger.Event{Kind: runledger.KindTurnEnd, Outcome: "finished"})

	var out bytes.Buffer
	c := &cobra.Command{}
	c.Flags().String("data-dir", dataDir, "")
	c.Flags().String("cwd", "", "")
	c.SetContext(t.Context())
	c.SetOut(&out)
	sessionLedgerTurn = 0
	sessionLedgerJSON = true
	t.Cleanup(func() { sessionLedgerTurn, sessionLedgerJSON = 0, false })
	require.NoError(t, runSessionLedger(c, []string{sess.ID}))
	require.Contains(t, out.String(), `"turns"`)
	require.Contains(t, out.String(), "hello")
}

func TestSessionBranchResolvesLedgerTurnAndStep(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()
	conn, err := db.Connect(t.Context(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })
	q := db.New(conn)
	sessions := session.NewService(q, conn)
	messages := message.NewService(q)
	_ = history.NewService(q, conn)
	sess, err := sessions.Create(t.Context(), "branch ledger")
	require.NoError(t, err)
	_, err = messages.Create(t.Context(), sess.ID, message.CreateMessageParams{Role: message.User, Parts: []message.ContentPart{message.TextContent{Text: "do work"}}})
	require.NoError(t, err)
	assistant, err := messages.Create(t.Context(), sess.ID, message.CreateMessageParams{Role: message.Assistant, Parts: []message.ContentPart{message.TextContent{Text: "done"}}})
	require.NoError(t, err)

	turn := runledger.Begin(dataDir, sess.ID, 0, "")
	turn.Record(runledger.Event{Kind: runledger.KindTurnStart, Prompt: "do work"})
	turn.Record(runledger.Event{Kind: runledger.KindStep, Step: 1, MessageID: assistant.ID})
	turn.Record(runledger.Event{Kind: runledger.KindTurnEnd, Outcome: "finished"})

	c := &cobra.Command{RunE: runSessionBranch}
	c.Flags().String("data-dir", dataDir, "")
	c.Flags().String("cwd", workDir, "")
	c.Flags().StringVar(&sessionBranchAt, "at", "", "")
	c.Flags().IntVar(&sessionBranchTurn, "turn", 0, "")
	c.Flags().IntVar(&sessionBranchStep, "step", 0, "")
	c.Flags().StringVar(&sessionBranchModel, "model", "", "")
	c.Flags().StringVar(&sessionBranchPrompt, "prompt", "", "")
	c.Flags().BoolVar(&sessionBranchRestoreFiles, "restore-files", false, "")
	c.Flags().BoolVar(&sessionBranchDryRun, "dry-run", false, "")
	c.Flags().BoolVar(&sessionBranchRun, "run", false, "")
	c.SetContext(t.Context())
	var out bytes.Buffer
	c.SetOut(&out)
	sessionBranchTurn, sessionBranchStep, sessionBranchDryRun = 1, 1, true
	require.NoError(t, c.Flags().Set("turn", "1"))
	require.NoError(t, c.Flags().Set("step", "1"))
	require.NoError(t, c.Flags().Set("dry-run", "true"))
	t.Cleanup(func() {
		sessionBranchAt, sessionBranchTurn, sessionBranchStep, sessionBranchDryRun = "", 0, 0, false
		sessionBranchModel, sessionBranchPrompt, sessionBranchRestoreFiles, sessionBranchRun = "", "", false, false
	})
	require.NoError(t, runSessionBranch(c, []string{sess.ID}))
	require.Contains(t, out.String(), "Would create a branch")
}

func TestSessionBranchRequiresAtOrTurn(t *testing.T) {
	defer func() {
		sessionBranchAt, sessionBranchTurn, sessionBranchStep, sessionBranchDryRun, sessionBranchRun = "", 0, 0, false, false
	}()
	c := &cobra.Command{RunE: runSessionBranch}
	c.Flags().String("data-dir", t.TempDir(), "")
	c.Flags().StringVar(&sessionBranchAt, "at", "", "")
	c.Flags().IntVar(&sessionBranchTurn, "turn", 0, "")
	c.Flags().IntVar(&sessionBranchStep, "step", 0, "")
	c.Flags().BoolVar(&sessionBranchDryRun, "dry-run", false, "")
	c.Flags().BoolVar(&sessionBranchRun, "run", false, "")
	c.SetContext(t.Context())
	sessionBranchAt, sessionBranchTurn, sessionBranchStep, sessionBranchDryRun, sessionBranchRun = "", 0, 0, false, false
	require.ErrorContains(t, runSessionBranch(c, []string{"x"}), "--at or --turn is required")
	sessionBranchStep = 2
	require.ErrorContains(t, runSessionBranch(c, []string{"x"}), "--step requires --turn")
	sessionBranchStep = 0
}
