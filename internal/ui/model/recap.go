package model

import (
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
)

// lastAssistantSnippet returns the first line of the last assistant message
// with text, trimmed to a single readable line for the "while you were away"
// recap.
func (m *UI) lastAssistantSnippet() string {
	for i := len(m.sessionMessages) - 1; i >= 0; i-- {
		msg := m.sessionMessages[i]
		if msg.Role != message.Assistant {
			continue
		}
		text := strings.TrimSpace(msg.Content().Text)
		if text == "" {
			continue
		}
		if idx := strings.IndexByte(text, '\n'); idx >= 0 {
			text = text[:idx]
		}
		text = strings.TrimSpace(text)
		if r := []rune(text); len(r) > 140 {
			text = string(r[:140]) + "…"
		}
		return text
	}
	return ""
}
