package model

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/dialog"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
)

// A swarm turns the session into a coordinator that runs parallel worker
// agents on a shared team board (backend: internal/agent/swarm.go).
//
// Usage:
//   - "/swarm <task>" starts the swarm and kicks off the coordinator turn.
//   - "/swarm" or "/swarm status" opens the swarm board status dialog.
//   - "/swarm stop" (or off, clear, none) stops the active swarm.

const (
	swarmCommand           = "/swarm"
	swarmControlToolName   = "swarm_control"
	swarmBoardMessageLimit = 10
	// swarmPollInterval is the quiet cadence at which an active swarm badge
	// refreshes worker count/state without opening the board dialog.
	swarmPollInterval = 3 * time.Second
)

var swarmStopWords = []string{"stop", "off", "clear", "none"}

// swarmSetMsg carries the result of Workspace.AgentSetSwarm.
type swarmSetMsg struct {
	stopping bool
	err      error
}

// swarmStatusMsg carries the result of Workspace.AgentSwarm.
type swarmStatusMsg struct {
	status proto.SwarmStatus
	err    error
	// silent marks background poll results: they update the badge cache but
	// never open the board dialog or surface transient info/error toasts.
	silent bool
}

// parseSwarmCommand returns the argument after "/swarm" and whether the line
// is the swarm command. A bare "/swarm" returns ("", true); "/swarmx" is not
// the command and returns ("", false).
func parseSwarmCommand(content string) (string, bool) {
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, swarmCommand) {
		return "", false
	}
	after := trimmed[len(swarmCommand):]
	if after != "" && !isSpace(after[0]) {
		return "", false
	}
	return strings.TrimSpace(after), true
}

func isSwarmStopWord(arg string) bool {
	for _, word := range swarmStopWords {
		if strings.EqualFold(arg, word) {
			return true
		}
	}
	return false
}

func isSwarmStatusArg(arg string) bool {
	return arg == "" || strings.EqualFold(arg, "status")
}

// handleShowSwarm handles picking /swarm from the commands dialog or slash
// completion popup by fetching and showing the current swarm board.
func (m *UI) handleShowSwarm(msg dialog.ActionShowSwarm) tea.Cmd {
	m.dialog.CloseDialog(dialog.CommandsID)

	sessionID := msg.SessionID
	if sessionID == "" && m.hasSession() {
		sessionID = m.session.ID
	}
	if sessionID == "" {
		return util.ReportInfo(fmt.Sprintf(m.com.Text("No active swarm. Type %s followed by a task to start one."), swarmCommand))
	}
	return m.fetchSwarmStatusCmd(sessionID)
}

func (m *UI) fetchSwarmStatusCmd(sessionID string, silent ...bool) tea.Cmd {
	sil := len(silent) > 0 && silent[0]
	ws := m.com.Workspace
	return func() tea.Msg {
		status, err := ws.AgentSwarm(context.Background(), sessionID)
		return swarmStatusMsg{status: status, err: err, silent: sil}
	}
}

// ensureSwarmPollCmd starts the single background poll loop for an active
// swarm. The loop waits, fetches a silent status, and re-arms itself from the
// swarmStatusMsg transition while the swarm stays active. swarmPolling
// prevents parallel loops from manual status fetches plus model start events.
func (m *UI) ensureSwarmPollCmd() tea.Cmd {
	if m.swarmPolling || !m.swarmActive || !m.hasSession() {
		return nil
	}
	m.swarmPolling = true
	sessionID := m.session.ID
	ws := m.com.Workspace
	return func() tea.Msg {
		time.Sleep(swarmPollInterval)
		status, err := ws.AgentSwarm(context.Background(), sessionID)
		return swarmStatusMsg{status: status, err: err, silent: true}
	}
}

// interceptSwarmCommand handles "/swarm ..." typed straight into the editor.
// Reports whether it consumed the prompt.
func (m *UI) interceptSwarmCommand(content string) (tea.Cmd, bool) {
	rest, ok := parseSwarmCommand(content)
	if !ok {
		return nil, false
	}

	prevHeight := m.textarea.Height()
	m.textarea.SetValue("")
	heightCmd := m.handleTextareaHeightChange(prevHeight)

	if isSwarmStatusArg(rest) {
		if !m.hasSession() {
			return tea.Batch(heightCmd, util.ReportInfo(fmt.Sprintf(m.com.Text("No active swarm. Type %s followed by a task to start one."), swarmCommand))), true
		}
		return tea.Batch(heightCmd, m.fetchSwarmStatusCmd(m.session.ID)), true
	}

	if isSwarmStopWord(rest) {
		if !m.hasSession() {
			return tea.Batch(heightCmd, util.ReportInfo(m.com.Text("No active swarm."))), true
		}
		sessionID := m.session.ID
		ws := m.com.Workspace
		return tea.Batch(heightCmd, func() tea.Msg {
			err := ws.AgentSetSwarm(context.Background(), sessionID, "")
			return swarmSetMsg{stopping: true, err: err}
		}), true
	}

	// Starting a swarm on the welcome screen opens the session first, the
	// same way /goal and sending a prompt do.
	loadCmd, err := m.ensureSession()
	if err != nil {
		return tea.Batch(heightCmd, util.ReportError(err)), true
	}
	sessionID := m.session.ID
	task := rest
	ws := m.com.Workspace
	return tea.Batch(loadCmd, heightCmd, func() tea.Msg {
		err := ws.AgentSetSwarm(context.Background(), sessionID, task)
		return swarmSetMsg{stopping: false, err: err}
	}), true
}

func (m *UI) handleSwarmSet(msg swarmSetMsg) tea.Cmd {
	if msg.err != nil {
		return util.ReportError(msg.err)
	}
	if msg.stopping {
		m.swarmActive = false
		m.swarmWorkers = 0
		m.swarmPolling = false
		return util.ReportInfo(m.com.Text("Swarm stopped."))
	}
	m.swarmActive = true
	m.swarmWorkers = 0
	return util.ReportInfo(m.com.Text("Swarm started."))
}

func (m *UI) handleSwarmStatus(msg swarmStatusMsg) tea.Cmd {
	if msg.err != nil {
		// Background polls fail quietly; the transition re-arms the loop
		// while the cached swarm is still active.
		if msg.silent {
			return nil
		}
		return util.ReportError(msg.err)
	}
	s := msg.status
	m.swarmActive = s.Active
	if s.Active {
		m.swarmWorkers = len(s.Workers)
	} else {
		m.swarmWorkers = 0
	}
	if !s.Active && s.Task == "" && len(s.Members) == 0 && len(s.Workers) == 0 && len(s.Messages) == 0 && len(s.Alerts) == 0 {
		return util.ReportInfo(fmt.Sprintf(m.com.Text("No active swarm. Type %s followed by a task to start one."), swarmCommand))
	}

	titleInfo := m.com.Text("inactive")
	if s.Active {
		titleInfo = m.com.Text("active")
	}
	m.dialog.CloseDialog(dialog.SwarmID)
	m.dialog.OpenDialog(dialog.NewSwarmBoard(m.com, titleInfo, formatSwarmBoard(m.com, s)))
	return nil
}

// swarmControlStartStop inspects a published assistant message for a
// swarm_control start or stop_swarm tool call and returns that action. Other
// messages and swarm_control actions (status, list, message, stop_worker)
// return "". It lets the status badge follow model-driven swarm transitions
// from the event stream without a server round trip.
func swarmControlStartStop(msg message.Message) string {
	for _, part := range msg.Parts {
		call, ok := part.(message.ToolCall)
		if !ok || call.Name != swarmControlToolName {
			continue
		}
		var params struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal([]byte(call.Input), &params); err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(params.Action)) {
		case "start":
			return "start"
		case "stop_swarm":
			return "stop_swarm"
		}
	}
	return ""
}

// formatSwarmBoard renders a compact multi-line view of the swarm status:
// task, alerts, roster, workers, and the last 10 board messages.
func formatSwarmBoard(com *common.Common, status proto.SwarmStatus) string {
	var b strings.Builder

	if task := strings.TrimSpace(status.Task); task != "" {
		fmt.Fprintf(&b, "%s %s\n", com.Text("Task:"), task)
	}

	if len(status.Alerts) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%s\n", com.Text("Alerts:"))
		for _, alert := range status.Alerts {
			fmt.Fprintf(&b, "⚠ %s\n", strings.TrimSpace(alert))
		}
	}

	if line := formatSwarmBudget(com, status.Budget); line != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(line)
	}

	if b.Len() > 0 {
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "%s (%d)\n", com.Text("Roster:"), len(status.Members))
	if len(status.Members) == 0 {
		fmt.Fprintf(&b, "  %s\n", com.Text("None"))
	} else {
		for _, member := range status.Members {
			if member.Since != "" {
				fmt.Fprintf(&b, "  %s [%s] (%s)\n", member.Name, member.State, member.Since)
			} else {
				fmt.Fprintf(&b, "  %s [%s]\n", member.Name, member.State)
			}
		}
	}

	now := time.Now()
	if status.MaxWorkers > 0 {
		fmt.Fprintf(&b, "\n%s %s\n", com.Text("Workers:"),
			fmt.Sprintf(com.Text("(%d, limit %d)"), len(status.Workers), status.MaxWorkers))
	} else {
		fmt.Fprintf(&b, "\n%s (%d)\n", com.Text("Workers:"), len(status.Workers))
	}
	if len(status.Workers) == 0 {
		fmt.Fprintf(&b, "  %s\n", com.Text("None"))
	} else {
		for _, worker := range status.Workers {
			label := strings.TrimSpace(worker.Label)
			if label == "" {
				label = worker.ID
			}
			fmt.Fprintf(&b, "  %s [%s]", label, worker.State)
			if chip := swarmWorkerChip(com, worker); chip != "" {
				fmt.Fprintf(&b, " %s", chip)
			}
			if timing := swarmWorkerTiming(com, worker, now); timing != "" {
				fmt.Fprintf(&b, " (%s)", timing)
			}
			b.WriteString("\n")
		}
	}

	fmt.Fprintf(&b, "\n%s\n", com.Text("Board:"))
	if len(status.Messages) == 0 {
		fmt.Fprintf(&b, "  %s\n", com.Text("None"))
	} else {
		start := max(0, len(status.Messages)-swarmBoardMessageLimit)
		for _, msg := range status.Messages[start:] {
			text := strings.Join(strings.Fields(msg.Text), " ")
			fmt.Fprintf(&b, "  #%d %s: %s\n", msg.Seq, msg.Name, text)
		}
	}

	if status.Active {
		b.WriteString("\n" + fmt.Sprintf(com.Text("Type %s stop to end the swarm."), swarmCommand))
	}

	return strings.TrimRight(b.String(), "\n")
}

// parseGhostUserPersona extracts the persona name from a ghost_user worker
// label such as "ghost_users:novice (http://localhost:3000)". Returns "" when
// the label does not carry a persona.
func parseGhostUserPersona(label string) string {
	s := strings.TrimSpace(label)
	var rest string
	switch {
	case strings.HasPrefix(s, "ghost_users:"):
		rest = strings.TrimPrefix(s, "ghost_users:")
	case strings.HasPrefix(s, "ghost_user:"):
		rest = strings.TrimPrefix(s, "ghost_user:")
	default:
		return ""
	}
	rest = strings.TrimSpace(rest)
	if idx := strings.IndexByte(rest, '('); idx >= 0 {
		rest = rest[:idx]
	}
	return strings.TrimSpace(rest)
}

// swarmWorkerChip formats the role chip for a swarm worker, or "" for kinds
// without a badge (such as "author" or unknown future kinds).
func swarmWorkerChip(com *common.Common, worker proto.SwarmWorker) string {
	switch worker.Kind {
	case "verifier":
		if verdict := swarmVerdictLabel(com, worker.Verdict); verdict != "" {
			return fmt.Sprintf("[%s: %s]", com.Text("verifier"), verdict)
		}
		return fmt.Sprintf("[%s]", com.Text("verifier"))
	case "red":
		text := fmt.Sprintf("[%s]", com.Text("red team"))
		if verdict := swarmVerdictLabel(com, worker.Verdict); verdict != "" {
			text = fmt.Sprintf("[%s: %s]", com.Text("red team"), verdict)
		}
		if com == nil || com.Styles == nil {
			return text
		}
		switch worker.Verdict {
		case "clean":
			return com.Styles.Swarm.ChipSuccess.Render(text)
		case "findings":
			return com.Styles.Swarm.ChipWarning.Render(text)
		default:
			return com.Styles.Swarm.ChipDanger.Render(text)
		}
	case "ghost_user":
		text := fmt.Sprintf("[%s]", com.Text("ghost user"))
		if persona := parseGhostUserPersona(worker.Label); persona != "" {
			text = fmt.Sprintf("[%s: %s]", com.Text("ghost user"), persona)
		}
		if com == nil || com.Styles == nil {
			return text
		}
		return com.Styles.Swarm.ChipInfo.Render(text)
	default:
		return ""
	}
}

// swarmVerdictLabel names a worker's verdict, or "" when it has none.
func swarmVerdictLabel(com *common.Common, verdict string) string {
	switch verdict {
	case "":
		return ""
	case "pass":
		return com.Text("passed")
	case "changes_required":
		return com.Text("changes required")
	case "blocked":
		return com.Text("blocked")
	case "clean":
		return com.Text("clean")
	case "findings":
		return com.Text("findings")
	case "invalid":
		return com.Text("invalid")
	}
	return verdict
}

// formatSwarmBudget renders the budget line (with a trailing newline), or ""
// when no budget is set.
func formatSwarmBudget(com *common.Common, budget *proto.SwarmBudget) string {
	if budget == nil {
		return ""
	}
	var usd, tokens string
	if budget.LimitUSD > 0 {
		usd = fmt.Sprintf("$%.2f / $%.2f", budget.SpentUSD, budget.LimitUSD)
	} else if budget.SpentUSD > 0 {
		usd = fmt.Sprintf("$%.2f", budget.SpentUSD)
	}
	if budget.LimitTokens > 0 {
		tokens = fmt.Sprintf(com.Text("%s / %s tokens"), compactCount(budget.Tokens), compactCount(budget.LimitTokens))
	} else if budget.Tokens > 0 {
		tokens = fmt.Sprintf(com.Text("%s tokens"), compactCount(budget.Tokens))
	}
	parts := make([]string, 0, 2)
	for _, p := range []string{usd, tokens} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 && !budget.Warning && !budget.Exhausted {
		return ""
	}
	switch {
	case budget.Exhausted:
		parts = append(parts, "⚠ "+com.Text("cap reached, no new workers"))
	case budget.Warning:
		parts = append(parts, "⚠ "+com.Text("near cap"))
	}
	return fmt.Sprintf("%s %s\n", com.Text("Budget:"), strings.Join(parts, " · "))
}

// compactCount renders a token count as 950, 120k or 2M.
func compactCount(n int64) string {
	switch {
	case n < 0:
		return "0"
	case n >= 999_950:
		return trimCompact(float64(n)/1_000_000) + "M"
	case n >= 1_000:
		return trimCompact(float64(n)/1_000) + "k"
	}
	return fmt.Sprintf("%d", n)
}

func trimCompact(v float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
}

// swarmElapsed returns a short duration like "45s", "3m" or "1h5m" between
// an RFC3339 start and end, or "" if the start cannot be parsed or the span is
// negative.
func swarmElapsed(start string, end time.Time) string {
	t, err := time.Parse(time.RFC3339, start)
	if err != nil {
		return ""
	}
	d := end.Sub(t)
	if d < 0 {
		return ""
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
}

// swarmWorkerTiming returns the timing suffix for a worker row: elapsed time
// for a running worker (plus how long it has been idle once a minute has
// passed without a model step), or the total run time for a finished one.
func swarmWorkerTiming(com *common.Common, w proto.SwarmWorker, now time.Time) string {
	if w.State == "running" {
		elapsed := swarmElapsed(w.StartedAt, now)
		if elapsed == "" {
			return ""
		}
		if last, err := time.Parse(time.RFC3339, w.LastProgress); err == nil && now.Sub(last) >= time.Minute {
			return fmt.Sprintf("%s, %s", elapsed, fmt.Sprintf(com.Text("idle %s"), swarmElapsed(w.LastProgress, now)))
		}
		return elapsed
	}
	if w.FinishedAt == "" {
		return ""
	}
	end, err := time.Parse(time.RFC3339, w.FinishedAt)
	if err != nil {
		return ""
	}
	return swarmElapsed(w.StartedAt, end)
}
