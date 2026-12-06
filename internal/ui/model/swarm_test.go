package model

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-widgets/v2/textarea"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/i18n"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/dialog"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspace"
	"github.com/stretchr/testify/require"
)

func TestParseSwarmCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   string
		rest string
		ok   bool
	}{
		{"/swarm", "", true},
		{"  /swarm   ", "", true},
		{"/swarm status", "status", true},
		{"/swarm stop", "stop", true},
		{"/swarm off", "off", true},
		{"/swarm clear", "clear", true},
		{"/swarm none", "none", true},
		{"/swarm fix all lint errors", "fix all lint errors", true},
		{"  /swarm\tship it  ", "ship it", true},
		{"/swarmx foo", "", false},
		{"/swarms", "", false},
		{"/goal ship it", "", false},
		{"please /swarm this", "", false},
		{"", "", false},
	}

	for _, tt := range tests {
		rest, ok := parseSwarmCommand(tt.in)
		require.Equal(t, tt.ok, ok, "input %q", tt.in)
		require.Equal(t, tt.rest, rest, "input %q", tt.in)
	}
}

func TestSwarmStopWordsAndStatusArg(t *testing.T) {
	t.Parallel()

	for _, w := range []string{"stop", "off", "clear", "none", "STOP", "Off"} {
		require.True(t, isSwarmStopWord(w), "expected %q to be a stop word", w)
	}
	for _, w := range []string{"", "status", "fix tests", "stopped"} {
		require.False(t, isSwarmStopWord(w), "expected %q not to be a stop word", w)
	}

	require.True(t, isSwarmStatusArg(""))
	require.True(t, isSwarmStatusArg("status"))
	require.True(t, isSwarmStatusArg("STATUS"))
	require.False(t, isSwarmStatusArg("stop"))
	require.False(t, isSwarmStatusArg("fix tests"))
}

func TestFormatSwarmBoard(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}

	msgs := make([]proto.SwarmMessage, 0, 12)
	for i := 1; i <= 12; i++ {
		text := fmt.Sprintf("update %d", i)
		if i == 12 {
			text = "final\nmultiline update"
		}
		msgs = append(msgs, proto.SwarmMessage{
			Seq:  i,
			Name: "worker-1",
			Text: text,
		})
	}

	status := proto.SwarmStatus{
		Active: true,
		Task:   "Refactor the parser and tests",
		Members: []proto.SwarmMember{
			{Name: "coordinator", State: "working", Since: "2m"},
			{Name: "reviewer", State: "waiting"},
		},
		Workers: []proto.SwarmWorker{
			{ID: "w1", Label: "parser-worker", State: "running"},
			{ID: "w2", State: "done"},
		},
		Messages: msgs,
		Alerts:   []string{"reviewer idle for 5m"},
	}

	got := formatSwarmBoard(com, status)
	require.Contains(t, got, "Task: Refactor the parser and tests")
	require.Contains(t, got, "⚠ reviewer idle for 5m")
	require.Contains(t, got, "coordinator [working] (2m)")
	require.Contains(t, got, "reviewer [waiting]")
	require.Contains(t, got, "parser-worker [running]")
	require.Contains(t, got, "w2 [done]")
	require.NotContains(t, got, "#1 worker-1:")
	require.NotContains(t, got, "#2 worker-1:")
	require.Contains(t, got, "#3 worker-1: update 3")
	require.Contains(t, got, "#12 worker-1: final multiline update")
	require.Contains(t, got, "/swarm stop")
}

func TestFormatSwarmBoardEmptySections(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}

	got := formatSwarmBoard(com, proto.SwarmStatus{Task: "Audit"})
	require.Contains(t, got, "Task: Audit")
	require.Contains(t, got, "Roster: (0)")
	require.Contains(t, got, "Workers: (0)")
	require.Contains(t, got, "None")
	require.NotContains(t, got, "⚠")
}

type swarmSetCall struct {
	sessionID string
	task      string
}

type swarmTestWorkspace struct {
	workspace.Workspace
	createdSessionID string
	setCalls         []swarmSetCall
	setErr           error
	statusCalls      []string
	status           proto.SwarmStatus
	statusErr        error
}

func (w *swarmTestWorkspace) Config() *config.Config {
	return nil
}

func (w *swarmTestWorkspace) CreateSession(context.Context, string) (session.Session, error) {
	id := w.createdSessionID
	if id == "" {
		id = "sess-new"
	}
	return session.Session{ID: id, Title: "New Session"}, nil
}

func (w *swarmTestWorkspace) GetSession(_ context.Context, id string) (session.Session, error) {
	return session.Session{ID: id, Title: "Session"}, nil
}

func (w *swarmTestWorkspace) ListSessionHistory(context.Context, string) ([]history.File, error) {
	return nil, nil
}

func (w *swarmTestWorkspace) FileTrackerListReadFiles(context.Context, string) ([]string, error) {
	return nil, nil
}

func (w *swarmTestWorkspace) SetCurrentSession(context.Context, string) error {
	return nil
}

func (w *swarmTestWorkspace) ListMessages(context.Context, string) ([]message.Message, error) {
	return nil, nil
}

func (w *swarmTestWorkspace) AgentSetSwarm(_ context.Context, sessionID, task string) error {
	w.setCalls = append(w.setCalls, swarmSetCall{sessionID: sessionID, task: task})
	return w.setErr
}

func (w *swarmTestWorkspace) AgentSwarm(_ context.Context, sessionID string) (proto.SwarmStatus, error) {
	w.statusCalls = append(w.statusCalls, sessionID)
	return w.status, w.statusErr
}

func newSwarmTestUI(ws workspace.Workspace) *UI {
	com := common.DefaultCommon(ws)
	ta := textarea.New()
	ta.SetStyles(com.Styles.Editor.Textarea)
	ta.SetVirtualCursor(false)

	return &UI{
		com:      com,
		status:   NewStatus(com, nil),
		chat:     NewChat(com, config.ScrollbarDefault),
		textarea: ta,
		state:    uiLanding,
		focus:    uiFocusEditor,
		width:    120,
		height:   40,
		dialog:   dialog.NewOverlay(),
	}
}

func runBatchMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, runBatchMsgs(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestInterceptSwarmCommandStartOnWelcomeScreen(t *testing.T) {
	t.Parallel()

	ws := &swarmTestWorkspace{createdSessionID: "s-welcome"}
	ui := newSwarmTestUI(ws)
	ui.textarea.SetValue("/swarm build the feature")

	cmd, handled := ui.interceptSwarmCommand("/swarm build the feature")
	require.True(t, handled)
	require.Empty(t, ui.textarea.Value())
	require.NotNil(t, ui.session)
	require.Equal(t, "s-welcome", ui.session.ID)

	var found swarmSetMsg
	var gotSet bool
	for _, msg := range runBatchMsgs(cmd) {
		if sm, ok := msg.(swarmSetMsg); ok {
			found = sm
			gotSet = true
		}
	}
	require.True(t, gotSet)
	require.NoError(t, found.err)
	require.False(t, found.stopping)
	require.Equal(t, []swarmSetCall{{sessionID: "s-welcome", task: "build the feature"}}, ws.setCalls)

	infoCmd := ui.handleSwarmSet(found)
	require.NotNil(t, infoCmd)
	infoMsg, ok := infoCmd().(util.InfoMsg)
	require.True(t, ok)
	require.Equal(t, util.InfoTypeInfo, infoMsg.Type)
	require.Equal(t, "Swarm started.", infoMsg.Msg)
}

func TestInterceptSwarmCommandStopWords(t *testing.T) {
	t.Parallel()

	for _, word := range []string{"stop", "off", "clear", "none"} {
		ws := &swarmTestWorkspace{}
		ui := newSwarmTestUI(ws)
		ui.session = &session.Session{ID: "s1"}

		cmd, handled := ui.interceptSwarmCommand("/swarm " + word)
		require.True(t, handled, word)

		var found swarmSetMsg
		var gotSet bool
		for _, msg := range runBatchMsgs(cmd) {
			if sm, ok := msg.(swarmSetMsg); ok {
				found = sm
				gotSet = true
			}
		}
		require.True(t, gotSet, word)
		require.True(t, found.stopping, word)
		require.Equal(t, []swarmSetCall{{sessionID: "s1", task: ""}}, ws.setCalls, word)

		infoCmd := ui.handleSwarmSet(found)
		require.NotNil(t, infoCmd)
		infoMsg, ok := infoCmd().(util.InfoMsg)
		require.True(t, ok)
		require.Equal(t, "Swarm stopped.", infoMsg.Msg)
	}
}

func TestInterceptSwarmCommandStatusOpensBoardDialog(t *testing.T) {
	t.Parallel()

	for _, input := range []string{"/swarm", "/swarm status"} {
		ws := &swarmTestWorkspace{
			status: proto.SwarmStatus{
				Active: true,
				Task:   "Verify status view",
				Members: []proto.SwarmMember{
					{Name: "coord", State: "working"},
				},
			},
		}
		ui := newSwarmTestUI(ws)
		ui.session = &session.Session{ID: "s1"}

		cmd, handled := ui.interceptSwarmCommand(input)
		require.True(t, handled, input)

		var statusMsg swarmStatusMsg
		var gotStatus bool
		for _, msg := range runBatchMsgs(cmd) {
			if sm, ok := msg.(swarmStatusMsg); ok {
				statusMsg = sm
				gotStatus = true
			}
		}
		require.True(t, gotStatus, input)
		require.Equal(t, []string{"s1"}, ws.statusCalls, input)

		require.Nil(t, ui.handleSwarmStatus(statusMsg))
		require.True(t, ui.dialog.ContainsDialog(dialog.SwarmID), input)
	}
}

func TestInterceptSwarmCommandErrorAndNonMatch(t *testing.T) {
	t.Parallel()

	ws := &swarmTestWorkspace{setErr: errors.New("boom")}
	ui := newSwarmTestUI(ws)
	ui.session = &session.Session{ID: "s1"}

	cmd, handled := ui.interceptSwarmCommand("/swarmx not a command")
	require.False(t, handled)
	require.Nil(t, cmd)

	cmd, handled = ui.interceptSwarmCommand("/swarm do work")
	require.True(t, handled)
	var found swarmSetMsg
	for _, msg := range runBatchMsgs(cmd) {
		if sm, ok := msg.(swarmSetMsg); ok {
			found = sm
		}
	}
	errCmd := ui.handleSwarmSet(found)
	require.NotNil(t, errCmd)
	infoMsg, ok := errCmd().(util.InfoMsg)
	require.True(t, ok)
	require.Equal(t, util.InfoTypeError, infoMsg.Type)
	require.Equal(t, "boom", infoMsg.Msg)
}

func TestFormatSwarmBoardBudgetAndWorkers(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}

	status := proto.SwarmStatus{
		Active:     true,
		MaxWorkers: 4,
		Budget: &proto.SwarmBudget{
			SpentUSD: 1.234, LimitUSD: 5,
			Tokens: 120_000, LimitTokens: 2_000_000,
			Warning: true,
		},
		Workers: []proto.SwarmWorker{
			{ID: "w1", Label: "check", State: "running", Kind: "verifier"},
			{ID: "w2", Label: "build", State: "done", Kind: "author"},
		},
	}
	got := formatSwarmBoard(com, status)
	require.Contains(t, got, "Budget: $1.23 / $5.00 · 120k / 2M tokens · ⚠ near cap")
	require.Contains(t, got, "Workers: (2, limit 4)")
	require.Contains(t, got, "check [running] [verifier]")
	require.Contains(t, got, "build [done]\n")
	require.NotContains(t, got, "no new workers")

	status.Budget = &proto.SwarmBudget{SpentUSD: 2, Tokens: 900, Exhausted: true}
	got = formatSwarmBoard(com, status)
	require.Contains(t, got, "Budget: $2.00 · 900 tokens · ⚠ cap reached, no new workers")

	status.Budget = nil
	require.NotContains(t, formatSwarmBoard(com, status), "Budget:")

	status.Workers = []proto.SwarmWorker{
		{ID: "v1", Label: "review", State: "done", Kind: "verifier", Verdict: "pass"},
		{ID: "v2", Label: "tests", State: "done", Kind: "verifier", Verdict: "changes_required"},
		{ID: "v3", Label: "lint", State: "done", Kind: "verifier", Verdict: "blocked"},
	}
	got = formatSwarmBoard(com, status)
	require.Contains(t, got, "review [done] [verifier: passed]")
	require.Contains(t, got, "tests [done] [verifier: changes required]")
	require.Contains(t, got, "lint [done] [verifier: blocked]")
}

func TestSwarmElapsed(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	require.Equal(t, "45s", swarmElapsed("2026-01-01T11:59:15Z", now))
	require.Equal(t, "3m", swarmElapsed("2026-01-01T11:57:00Z", now))
	require.Equal(t, "1h5m", swarmElapsed("2026-01-01T10:55:00Z", now))
	require.Empty(t, swarmElapsed("garbage", now))
	require.Empty(t, swarmElapsed("", now))
	require.Empty(t, swarmElapsed("2026-01-01T12:00:05Z", now))
}

func TestSwarmWorkerTiming(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	running := proto.SwarmWorker{State: "running", StartedAt: "2026-01-01T11:57:00Z"}
	require.Equal(t, "3m", swarmWorkerTiming(com, running, now))

	running.LastProgress = "2026-01-01T11:59:30Z"
	require.Equal(t, "3m", swarmWorkerTiming(com, running, now))

	running.LastProgress = "2026-01-01T11:55:00Z"
	require.Equal(t, "3m, idle 5m", swarmWorkerTiming(com, running, now))

	done := proto.SwarmWorker{State: "done", StartedAt: "2026-01-01T11:00:00Z", FinishedAt: "2026-01-01T11:12:00Z"}
	require.Equal(t, "12m", swarmWorkerTiming(com, done, now))

	require.Empty(t, swarmWorkerTiming(com, proto.SwarmWorker{State: "done", StartedAt: "2026-01-01T11:00:00Z"}, now))
	require.Empty(t, swarmWorkerTiming(com, proto.SwarmWorker{State: "failed", StartedAt: "x", FinishedAt: "y"}, now))
	require.Empty(t, swarmWorkerTiming(com, proto.SwarmWorker{State: "running", StartedAt: "x"}, now))
}

func TestCompactCount(t *testing.T) {
	t.Parallel()

	for in, want := range map[int64]string{
		-5: "0", 0: "0", 950: "950", 1000: "1k", 1500: "1.5k", 120_000: "120k",
		999_949: "999.9k", 999_950: "1M", 2_000_000: "2M", 2_540_000: "2.5M",
	} {
		require.Equal(t, want, compactCount(in), "input %d", in)
	}
}

func TestFormatSwarmBudgetEdgeCases(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}

	require.Empty(t, formatSwarmBudget(com, nil))
	require.Empty(t, formatSwarmBudget(com, &proto.SwarmBudget{}))
	require.Equal(t, "Budget: $0.50 / $5.00\n", formatSwarmBudget(com, &proto.SwarmBudget{SpentUSD: 0.5, LimitUSD: 5}))
	require.Equal(t, "Budget: 1.5k / 2M tokens\n", formatSwarmBudget(com, &proto.SwarmBudget{Tokens: 1500, LimitTokens: 2_000_000}))
	// Exhausted wins over warning and is shown even without any spend.
	require.Equal(t, "Budget: ⚠ cap reached, no new workers\n", formatSwarmBudget(com, &proto.SwarmBudget{Exhausted: true, Warning: true}))
}

func TestParseGhostUserPersona(t *testing.T) {
	t.Parallel()

	tests := []struct {
		label string
		want  string
	}{
		{"ghost_users:novice (http://localhost:3000)", "novice"},
		{"ghost_users:keyboard_only (https://app.example.com/login)", "keyboard_only"},
		{"ghost_users:screen_reader (http://127.0.0.1:8080)", "screen_reader"},
		{"ghost_users:mobile", "mobile"},
		{"  ghost_users:impatient (http://localhost:5173)  ", "impatient"},
		{"ghost_user:adversarial (http://localhost:3000)", "adversarial"},
		{"ghost_users:custom(http://localhost:3000)", "custom"},
		{"ghost_users: (http://localhost:3000)", ""},
		{"ghost_users:", ""},
		{"regular-worker", ""},
		{"", ""},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, parseGhostUserPersona(tt.label), "label %q", tt.label)
	}
}

func TestFormatSwarmBoardWorkerKindsAndVerdicts(t *testing.T) {
	t.Parallel()

	sty := styles.AtlasPantera()
	com := &common.Common{Styles: &sty}

	status := proto.SwarmStatus{
		Active: true,
		Workers: []proto.SwarmWorker{
			{ID: "r0", Label: "fuzz-api", State: "running", Kind: "red"},
			{ID: "r1", Label: "mut-auth", State: "done", Kind: "red", Verdict: "clean"},
			{ID: "r2", Label: "adv-input", State: "done", Kind: "red", Verdict: "findings"},
			{ID: "r3", Label: "bad-edit", State: "done", Kind: "red", Verdict: "invalid"},
			{ID: "r4", Label: "other-red", State: "done", Kind: "red", Verdict: "custom_verdict"},
			{ID: "g1", Label: "ghost_users:keyboard_only (http://localhost:3000)", State: "running", Kind: "ghost_user"},
			{ID: "g2", Label: "plain-ghost", State: "done", Kind: "ghost_user"},
			{ID: "a1", Label: "builder", State: "done", Kind: "author"},
			{ID: "f1", Label: "future-role", State: "running", Kind: "scout"},
		},
	}

	got := formatSwarmBoard(com, status)
	plain := ansi.Strip(got)

	require.Contains(t, plain, "fuzz-api [running] [red team]\n")
	require.Contains(t, plain, "mut-auth [done] [red team: clean]\n")
	require.Contains(t, plain, "adv-input [done] [red team: findings]\n")
	require.Contains(t, plain, "bad-edit [done] [red team: invalid]\n")
	require.Contains(t, plain, "other-red [done] [red team: custom_verdict]\n")
	require.Contains(t, plain, "ghost_users:keyboard_only (http://localhost:3000) [running] [ghost user: keyboard_only]\n")
	require.Contains(t, plain, "plain-ghost [done] [ghost user]\n")
	require.Contains(t, plain, "builder [done]\n")
	require.Contains(t, plain, "future-role [running]\n")

	// Verify distinct style tokens are applied to red verdicts and ghost_user.
	cleanChip := swarmWorkerChip(com, proto.SwarmWorker{Kind: "red", Verdict: "clean"})
	findingsChip := swarmWorkerChip(com, proto.SwarmWorker{Kind: "red", Verdict: "findings"})
	invalidChip := swarmWorkerChip(com, proto.SwarmWorker{Kind: "red", Verdict: "invalid"})
	ghostChip := swarmWorkerChip(com, proto.SwarmWorker{Kind: "ghost_user", Label: "ghost_users:novice (http://localhost:3000)"})
	require.Equal(t, sty.Swarm.ChipSuccess.Render("[red team: clean]"), cleanChip)
	require.Equal(t, sty.Swarm.ChipWarning.Render("[red team: findings]"), findingsChip)
	require.Equal(t, sty.Swarm.ChipDanger.Render("[red team: invalid]"), invalidChip)
	require.Equal(t, sty.Swarm.ChipInfo.Render("[ghost user: novice]"), ghostChip)
	require.Empty(t, swarmWorkerChip(com, proto.SwarmWorker{Kind: "author"}))
	require.Empty(t, swarmWorkerChip(com, proto.SwarmWorker{Kind: "future_kind"}))

	// Verify Turkish localization for the new kinds and verdicts.
	trSty := styles.AtlasPantera()
	trSty.Locale = i18n.New("tr")
	trCom := &common.Common{Styles: &trSty}
	require.Equal(t, "[kırmızı takım: temiz]", ansi.Strip(swarmWorkerChip(trCom, proto.SwarmWorker{Kind: "red", Verdict: "clean"})))
	require.Equal(t, "[kırmızı takım: bulgular]", ansi.Strip(swarmWorkerChip(trCom, proto.SwarmWorker{Kind: "red", Verdict: "findings"})))
	require.Equal(t, "[kırmızı takım: geçersiz]", ansi.Strip(swarmWorkerChip(trCom, proto.SwarmWorker{Kind: "red", Verdict: "invalid"})))
	require.Equal(t, "[hayalet kullanıcı: mobile]", ansi.Strip(swarmWorkerChip(trCom, proto.SwarmWorker{Kind: "ghost_user", Label: "ghost_users:mobile (http://localhost:3000)"})))
}
