package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ui/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/util"
)

// queueEditor is implemented by workspaces that can mutate the queued
// prompts. The base Workspace interface predates queue edits, so the UI
// feature-detects rather than widening that interface (which every test
// double would then have to implement).
type queueEditor interface {
	AgentDequeueLast(sessionID string) (string, bool)
	AgentRemoveQueued(sessionID string, index int) bool
	AgentReorderQueue(sessionID string, from, to int) bool
}

func (m *UI) queueEditor() (queueEditor, bool) {
	if m.com == nil || m.com.Workspace == nil {
		return nil, false
	}
	qe, ok := m.com.Workspace.(queueEditor)
	return qe, ok
}

// takeBackQueued pops the most recently queued prompt back into the editor,
// preserving any draft already there. It trims the local queue optimistically
// and then reconciles with the server.
func (m *UI) takeBackQueued() tea.Cmd {
	if !m.hasSession() || m.promptQueue == 0 {
		return nil
	}
	qe, ok := m.queueEditor()
	if !ok {
		return nil
	}
	prompt, ok := qe.AgentDequeueLast(m.session.ID)
	if !ok || prompt == "" {
		return nil
	}
	prevHeight := m.textarea.Height()
	existing := m.textarea.Value()
	if strings.TrimSpace(existing) != "" {
		existing += "\n"
	}
	m.textarea.SetValue(existing + prompt)

	if n := len(m.promptQueueItems); n > 0 {
		m.promptQueueItems = m.promptQueueItems[:n-1]
	}
	if m.promptQueue > 0 {
		m.promptQueue--
	}
	m.invalidatePromptQueue()
	m.updateLayoutAndSize()
	return tea.Batch(m.handleTextareaHeightChange(prevHeight), m.dispatchPromptQueueRefresh())
}

// removeQueuedAt drops the queued prompt at index. It optimistically trims
// the local list so the pill updates immediately.
func (m *UI) removeQueuedAt(index int) tea.Cmd {
	if !m.hasSession() || index < 0 || index >= len(m.promptQueueItems) {
		return nil
	}
	qe, ok := m.queueEditor()
	if !ok {
		return nil
	}
	if !qe.AgentRemoveQueued(m.session.ID, index) {
		return m.dispatchPromptQueueRefresh()
	}
	items := make([]string, 0, len(m.promptQueueItems)-1)
	items = append(items, m.promptQueueItems[:index]...)
	items = append(items, m.promptQueueItems[index+1:]...)
	m.promptQueueItems = items
	m.promptQueue = len(items)
	m.invalidatePromptQueue()
	m.updateLayoutAndSize()
	return m.dispatchPromptQueueRefresh()
}

// clearQueuedPrompt empties the queue and updates the pill immediately.
func (m *UI) clearQueuedPrompt() tea.Cmd {
	if !m.hasSession() || m.promptQueue == 0 {
		return nil
	}
	m.com.Workspace.AgentClearQueue(m.session.ID)
	m.promptQueue = 0
	m.promptQueueItems = nil
	m.promptQueueCheckedAt = time.Now()
	m.invalidatePromptQueue()
	m.updateLayoutAndSize()
	return m.dispatchPromptQueueRefresh()
}

// showQueueList reports the queued prompts as a transient status message.
func (m *UI) showQueueList() tea.Cmd {
	if len(m.promptQueueItems) == 0 {
		return util.ReportInfo(m.com.Text("No queued prompts."))
	}
	lines := make([]string, len(m.promptQueueItems))
	for i, item := range m.promptQueueItems {
		lines[i] = fmt.Sprintf("%d. %s", i+1, strings.ReplaceAll(item, "\n", " "))
	}
	return util.ReportInfo(strings.Join(lines, "  ·  "))
}

// interceptQueueEditCommand handles the queue-editing subcommands of
// "/queue": take, clear, remove N, move A B, and list. Any other "/queue"
// argument falls through to the normal queue-a-prompt behaviour. It returns
// true when it handled the input so sendMessage does not start a turn.
func (m *UI) interceptQueueEditCommand(content string) (tea.Cmd, bool) {
	trimmed := strings.TrimSpace(content)
	if trimmed != "/queue" && !strings.HasPrefix(trimmed, "/queue ") {
		return nil, false
	}
	fields := strings.Fields(strings.TrimPrefix(trimmed, "/queue"))
	if len(fields) == 0 {
		return nil, false
	}
	switch fields[0] {
	case "take", "pop", "undo":
		if len(fields) > 1 {
			return nil, false
		}
		return m.takeBackQueued(), true
	case "clear":
		if len(fields) > 1 {
			return nil, false
		}
		return m.clearQueuedPrompt(), true
	case "remove", "rm":
		if len(fields) != 2 {
			return util.ReportWarn(m.com.Text("usage: /queue remove <n>")), true
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil || n < 1 {
			return util.ReportWarn(m.com.Text("usage: /queue remove <n>")), true
		}
		return m.removeQueuedAt(n - 1), true
	case "move", "mv":
		if len(fields) != 3 {
			return util.ReportWarn(m.com.Text("usage: /queue move <from> <to>")), true
		}
		from, err1 := strconv.Atoi(fields[1])
		to, err2 := strconv.Atoi(fields[2])
		if err1 != nil || err2 != nil || from < 1 || to < 1 {
			return util.ReportWarn(m.com.Text("usage: /queue move <from> <to>")), true
		}
		return m.moveQueued(from-1, to-1), true
	case "list", "ls":
		if len(fields) > 1 {
			return nil, false
		}
		return m.showQueueList(), true
	}
	return nil, false
}

// moveQueued moves a queued prompt from one position to another.
func (m *UI) moveQueued(from, to int) tea.Cmd {
	if !m.hasSession() || from < 0 || from >= len(m.promptQueueItems) || to < 0 || to >= len(m.promptQueueItems) || from == to {
		return nil
	}
	qe, ok := m.queueEditor()
	if !ok {
		return nil
	}
	if !qe.AgentReorderQueue(m.session.ID, from, to) {
		return m.dispatchPromptQueueRefresh()
	}
	items := make([]string, len(m.promptQueueItems))
	copy(items, m.promptQueueItems)
	moved := items[from]
	items = append(items[:from], items[from+1:]...)
	items = append(items[:to], append([]string{moved}, items[to:]...)...)
	m.promptQueueItems = items
	m.invalidatePromptQueue()
	return m.dispatchPromptQueueRefresh()
}
