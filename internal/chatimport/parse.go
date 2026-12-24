package chatimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var claudeReminderRE = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)

// ParseUpload reads an exported conversation file. The format is detected
// from the content, not trusted from the file extension.
func ParseUpload(filename string, data []byte) (string, []Conversation, error) {
	if len(data) > MaxUploadBytes {
		return "", nil, fmt.Errorf("file is larger than %d MB", MaxUploadBytes>>20)
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	if len(trimmed) == 0 {
		return "", nil, errors.New("the file is empty")
	}
	if json.Valid(trimmed) {
		source, convs, err := parseUploadJSON(trimmed)
		if err == nil {
			return source, nameUploadConversations(filename, convs), nil
		}
		// A single-line JSONL file is also valid JSON: fall through to the
		// line-based parsers before reporting the JSON error.
		if len(bytes.SplitN(trimmed, []byte("\n"), 2)) > 1 {
			return "", nil, err
		}
	}
	source, convs, err := parseUploadJSONL(trimmed)
	if err != nil {
		if json.Valid(trimmed) {
			return "", nil, err
		}
		return "", nil, errors.New("unrecognized chat export format")
	}
	return source, nameUploadConversations(filename, convs), nil
}

func nameUploadConversations(filename string, convs []Conversation) []Conversation {
	base := strings.TrimSuffix(filename, ".json")
	base = strings.TrimSuffix(base, ".jsonl")
	for i := range convs {
		if convs[i].Title == "" {
			title := strings.TrimSpace(base)
			if title == "" {
				title = "Imported chat"
			}
			convs[i].Title = title
		}
		if convs[i].ID == "" {
			convs[i].ID = fmt.Sprintf("upload:%d", i)
		}
	}
	return convs
}

func parseUploadJSON(data []byte) (string, []Conversation, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "", nil, errors.New("empty JSON document")
	}
	switch trimmed[0] {
	case '[':
		convs, err := parseJSONArray(trimmed)
		if err != nil {
			return "", nil, err
		}
		return convs[0].Source, convs, nil
	case '{':
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &fields); err != nil {
			return "", nil, err
		}
		if _, ok := fields["sessions"]; ok {
			convs, err := parseAtlasExport(trimmed)
			if err == nil && len(convs) > 0 {
				return string(SourceAtlasExport), convs, nil
			}
		}
		if raw, ok := fields["conversations"]; ok {
			var list []json.RawMessage
			if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
				first := firstObjectKey(list[0], "chat_messages", "mapping", "messages")
				switch first {
				case "chat_messages":
					convs, err := parseClaudeExport(trimmed)
					if err == nil && len(convs) > 0 {
						return string(SourceClaudeExport), convs, nil
					}
				case "mapping":
					convs, err := parseChatGPTExport(trimmed)
					if err == nil && len(convs) > 0 {
						return string(SourceChatGPTExport), convs, nil
					}
				}
			}
		}
		if _, ok := fields["mapping"]; ok {
			wrapped := append(append([]byte{'['}, trimmed...), ']')
			if convs, err := parseChatGPTExport(wrapped); err == nil && len(convs) > 0 {
				return string(SourceChatGPTExport), convs, nil
			}
		}
		if _, ok := fields["chat_messages"]; ok {
			wrapped := append(append([]byte{'['}, trimmed...), ']')
			if convs, err := parseClaudeExport(wrapped); err == nil && len(convs) > 0 {
				return string(SourceClaudeExport), convs, nil
			}
		}
		if _, ok := fields["messages"]; ok {
			if _, ok := fields["sessionId"]; ok {
				if conv, err := parseGemini(trimmed, "upload:gemini"); err == nil && len(conv.Messages) > 0 {
					return string(SourceGemini), []Conversation{conv}, nil
				}
			}
			if _, ok := fields["startTime"]; ok {
				if conv, err := parseGemini(trimmed, "upload:gemini"); err == nil && len(conv.Messages) > 0 {
					return string(SourceGemini), []Conversation{conv}, nil
				}
			}
			if _, ok := fields["title"]; ok {
				if convs, err := parseAtlasExport(trimmed); err == nil && len(convs) > 0 {
					return string(SourceAtlasExport), convs, nil
				}
			}
		}
	}
	return "", nil, errors.New("unrecognized JSON chat format")
}

func parseJSONArray(data []byte) ([]Conversation, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("the export contains no conversations")
	}
	switch firstObjectKey(items[0], "chat_messages", "mapping", "messages", "sessions") {
	case "chat_messages":
		convs, err := parseClaudeExport(data)
		if err != nil {
			return nil, err
		}
		if len(convs) == 0 {
			return nil, errors.New("the export contains no conversations")
		}
		return convs, nil
	case "mapping":
		convs, err := parseChatGPTExport(data)
		if err != nil {
			return nil, err
		}
		if len(convs) == 0 {
			return nil, errors.New("the export contains no conversations")
		}
		return convs, nil
	case "messages":
		convs, err := parseAtlasExport(data)
		if err != nil {
			return nil, err
		}
		if len(convs) == 0 {
			return nil, errors.New("the export contains no conversations")
		}
		return convs, nil
	default:
		return nil, errors.New("unrecognized conversation export")
	}
}

func firstObjectKey(raw json.RawMessage, wanted ...string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	for _, name := range wanted {
		if _, ok := fields[name]; ok {
			return name
		}
	}
	return ""
}

func parseUploadJSONL(data []byte) (string, []Conversation, error) {
	first := ""
	for line := range linesOf(data) {
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			first = string(line)
			break
		}
	}
	if first == "" {
		return "", nil, errors.New("the file is empty")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(first), &fields) != nil {
		return "", nil, errors.New("unrecognized chat export format")
	}
	for _, key := range []string{"session_meta", "response_item", "event_msg"} {
		if _, ok := fields[key]; ok {
			conv, err := parseCodex(data, "upload:codex")
			if err != nil {
				return "", nil, err
			}
			return string(SourceCodex), []Conversation{conv}, nil
		}
	}
	if _, ok := fields["message"]; ok {
		conv, err := parseClaudeCode(data, "upload:claude-code")
		if err != nil {
			return "", nil, err
		}
		return string(SourceClaudeCode), []Conversation{conv}, nil
	}
	if _, ok := fields["type"]; ok {
		conv, err := parseClaudeCode(data, "upload:claude-code")
		if err == nil && len(conv.Messages) > 0 {
			return string(SourceClaudeCode), []Conversation{conv}, nil
		}
	}
	return "", nil, errors.New("unrecognized chat export format")
}

func linesOf(data []byte) func(func([]byte) bool) {
	return func(yield func([]byte) bool) {
		for len(data) > 0 {
			line := data
			if at := bytes.IndexByte(data, '\n'); at >= 0 {
				line = data[:at]
				data = data[at+1:]
			} else {
				data = nil
			}
			line = bytes.TrimSuffix(line, []byte("\r"))
			if !yield(line) {
				return
			}
		}
	}
}

// --- Claude Code ---

type claudeCodeLine struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	IsMeta      bool            `json:"isMeta"`
	IsSidechain bool            `json:"isSidechain"`
	Cwd         string          `json:"cwd"`
	SessionID   string          `json:"sessionId"`
	Timestamp   string          `json:"timestamp"`
	Summary     string          `json:"summary"`
	CustomTitle string          `json:"customTitle"`
	Title       string          `json:"title"`
	Message     json.RawMessage `json:"message"`
}

func parseClaudeCode(data []byte, id string) (Conversation, error) {
	conv := Conversation{ID: id, Source: string(SourceClaudeCode)}
	var messages []Message
	var customTitle, summary, firstUserTitle string
	for raw := range linesOf(data) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		var line claudeCodeLine
		if json.Unmarshal(raw, &line) != nil {
			continue
		}
		if conv.Cwd == "" && line.Cwd != "" {
			conv.Cwd = line.Cwd
		}
		if line.CustomTitle != "" {
			customTitle = strings.TrimSpace(line.CustomTitle)
		}
		if line.Title != "" && customTitle == "" {
			customTitle = strings.TrimSpace(line.Title)
		}
		switch line.Type {
		case "summary":
			if strings.TrimSpace(line.Summary) != "" {
				summary = strings.TrimSpace(line.Summary)
			}
			continue
		case "custom-title":
			continue
		case "user", "assistant":
		default:
			continue
		}
		if line.IsMeta || line.IsSidechain || len(line.Message) == 0 {
			continue
		}
		var envelope struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(line.Message, &envelope) != nil {
			continue
		}
		text := contentBlocksText(envelope.Content)
		role := RoleUser
		if line.Type == "assistant" || envelope.Role == "assistant" {
			role = RoleAssistant
		} else {
			text = claudeReminderRE.ReplaceAllString(text, "")
			if isClaudeSyntheticUser(text) {
				continue
			}
		}
		text = cleanMessageText(text)
		if text == "" {
			continue
		}
		at := parseTimeMillis(line.Timestamp)
		messages = append(messages, Message{Role: role, Text: text, CreatedAt: at})
		if conv.CreatedAt == 0 && at > 0 {
			conv.CreatedAt = at
		}
		if at > 0 {
			conv.UpdatedAt = at
		}
		if firstUserTitle == "" && role == RoleUser {
			firstUserTitle = titleFrom(text)
		}
	}
	if len(messages) == 0 {
		return Conversation{}, errors.New("no messages found in Claude Code transcript")
	}
	conv.Messages = limitMessages(messages)
	switch {
	case customTitle != "":
		conv.Title = customTitle
	case summary != "":
		conv.Title = summary
	case firstUserTitle != "":
		conv.Title = firstUserTitle
	default:
		conv.Title = "Imported chat"
	}
	return conv, nil
}

func isClaudeSyntheticUser(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "<local-command-caveat>") ||
		strings.HasPrefix(trimmed, "<command-name>") ||
		strings.HasPrefix(trimmed, "<local-command-stdout>") ||
		strings.HasPrefix(trimmed, "Caveat: The messages below were generated")
}

// --- Codex CLI ---

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

func parseCodex(data []byte, id string) (Conversation, error) {
	conv := Conversation{ID: id, Source: string(SourceCodex)}
	var messages, fallback []Message
	var firstUserTitle string
	for raw := range linesOf(data) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		var line codexLine
		if json.Unmarshal(raw, &line) != nil {
			continue
		}
		at := parseTimeMillis(line.Timestamp)
		switch line.Type {
		case "session_meta":
			var meta struct {
				ID        string `json:"id"`
				Timestamp string `json:"timestamp"`
				Cwd       string `json:"cwd"`
			}
			if json.Unmarshal(line.Payload, &meta) == nil {
				if conv.Cwd == "" {
					conv.Cwd = meta.Cwd
				}
				if conv.CreatedAt == 0 {
					conv.CreatedAt = parseTimeMillis(meta.Timestamp)
				}
			}
		case "response_item":
			var item struct {
				Type    string `json:"type"`
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			}
			if json.Unmarshal(line.Payload, &item) != nil || item.Type != "message" {
				continue
			}
			role := Role("")
			switch item.Role {
			case "user":
				role = RoleUser
			case "assistant":
				role = RoleAssistant
			default:
				continue
			}
			var parts []string
			for _, block := range item.Content {
				if strings.TrimSpace(block.Text) != "" {
					parts = append(parts, block.Text)
				}
			}
			text := cleanMessageText(strings.Join(parts, "\n\n"))
			if text == "" || (role == RoleUser && isCodexSyntheticUser(text)) {
				continue
			}
			messages = append(messages, Message{Role: role, Text: text, CreatedAt: at})
			if firstUserTitle == "" && role == RoleUser {
				firstUserTitle = titleFrom(text)
			}
		case "event_msg":
			var event struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if json.Unmarshal(line.Payload, &event) != nil {
				continue
			}
			role := Role("")
			switch event.Type {
			case "user_message":
				role = RoleUser
			case "agent_message":
				role = RoleAssistant
			default:
				continue
			}
			text := cleanMessageText(event.Message)
			if text == "" || (role == RoleUser && isCodexSyntheticUser(text)) {
				continue
			}
			fallback = append(fallback, Message{Role: role, Text: text, CreatedAt: at})
		}
		if at > 0 {
			if conv.CreatedAt == 0 {
				conv.CreatedAt = at
			}
			conv.UpdatedAt = at
		}
	}
	if len(messages) == 0 {
		messages = fallback
	}
	if len(messages) == 0 {
		return Conversation{}, errors.New("no messages found in Codex transcript")
	}
	conv.Messages = limitMessages(messages)
	if firstUserTitle == "" {
		for _, m := range conv.Messages {
			if m.Role == RoleUser {
				firstUserTitle = titleFrom(m.Text)
				break
			}
		}
	}
	conv.Title = firstUserTitle
	if conv.Title == "" {
		conv.Title = "Imported chat"
	}
	return conv, nil
}

func isCodexSyntheticUser(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "<environment_context>") ||
		strings.HasPrefix(trimmed, "<user_instructions>") ||
		strings.HasPrefix(trimmed, "<permissions instructions>") ||
		strings.HasPrefix(trimmed, "# AGENTS.md instructions")
}

// --- Gemini CLI ---

func parseGemini(data []byte, id string) (Conversation, error) {
	var file struct {
		SessionID   string `json:"sessionId"`
		StartTime   string `json:"startTime"`
		LastUpdated string `json:"lastUpdated"`
		Messages    []struct {
			ID        string          `json:"id"`
			Timestamp string          `json:"timestamp"`
			Type      string          `json:"type"`
			Content   json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return Conversation{}, err
	}
	conv := Conversation{
		ID:        id,
		Source:    string(SourceGemini),
		CreatedAt: parseTimeMillis(file.StartTime),
		UpdatedAt: parseTimeMillis(file.LastUpdated),
	}
	var messages []Message
	var firstUserTitle string
	for _, item := range file.Messages {
		role := Role("")
		switch strings.ToLower(item.Type) {
		case "user":
			role = RoleUser
		case "gemini", "model", "assistant":
			role = RoleAssistant
		default:
			continue
		}
		text := cleanMessageText(contentBlocksText(item.Content))
		if text == "" {
			continue
		}
		at := parseTimeMillis(item.Timestamp)
		messages = append(messages, Message{Role: role, Text: text, CreatedAt: at})
		if firstUserTitle == "" && role == RoleUser {
			firstUserTitle = titleFrom(text)
		}
		if at > 0 && conv.UpdatedAt < at {
			conv.UpdatedAt = at
		}
	}
	if len(messages) == 0 {
		return Conversation{}, errors.New("no messages found in Gemini transcript")
	}
	conv.Messages = limitMessages(messages)
	conv.Title = firstUserTitle
	if conv.Title == "" {
		conv.Title = "Imported chat"
	}
	return conv, nil
}

// --- Claude data export (Claude Desktop and Claude web) ---

type claudeExportConversation struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	ChatMessages []struct {
		UUID      string `json:"uuid"`
		Text      string `json:"text"`
		Sender    string `json:"sender"`
		CreatedAt string `json:"created_at"`
		Content   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"chat_messages"`
}

func parseClaudeExport(data []byte) ([]Conversation, error) {
	var list []claudeExportConversation
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty export")
	}
	if trimmed[0] == '{' {
		var wrapper struct {
			Conversations []claudeExportConversation `json:"conversations"`
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return nil, err
		}
		list = wrapper.Conversations
		if len(list) == 0 {
			var single claudeExportConversation
			if err := json.Unmarshal(trimmed, &single); err == nil && len(single.ChatMessages) > 0 {
				list = []claudeExportConversation{single}
			}
		}
	} else if err := json.Unmarshal(trimmed, &list); err != nil {
		return nil, err
	}
	var out []Conversation
	for i, item := range list {
		conv := Conversation{
			ID:        item.UUID,
			Source:    string(SourceClaudeExport),
			Title:     strings.TrimSpace(item.Name),
			CreatedAt: parseTimeMillis(item.CreatedAt),
			UpdatedAt: parseTimeMillis(item.UpdatedAt),
		}
		if conv.ID == "" {
			conv.ID = fmt.Sprintf("claude-export:%d", i)
		}
		for _, msg := range item.ChatMessages {
			role := Role("")
			switch strings.ToLower(msg.Sender) {
			case "human", "user":
				role = RoleUser
			case "assistant":
				role = RoleAssistant
			default:
				continue
			}
			text := strings.TrimSpace(msg.Text)
			if text == "" {
				var parts []string
				for _, block := range msg.Content {
					if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
						parts = append(parts, block.Text)
					}
				}
				text = strings.Join(parts, "\n\n")
			}
			text = cleanMessageText(text)
			if text == "" {
				continue
			}
			at := parseTimeMillis(msg.CreatedAt)
			conv.Messages = append(conv.Messages, Message{Role: role, Text: text, CreatedAt: at})
			if at > 0 {
				if conv.CreatedAt == 0 {
					conv.CreatedAt = at
				}
				if conv.UpdatedAt < at {
					conv.UpdatedAt = at
				}
			}
		}
		if len(conv.Messages) == 0 {
			continue
		}
		conv.Messages = limitMessages(conv.Messages)
		if conv.Title == "" {
			conv.Title = titleFromFirstUser(conv.Messages)
		}
		out = append(out, conv)
	}
	return out, nil
}

// --- ChatGPT data export ---

type chatGPTExportConversation struct {
	Title       string  `json:"title"`
	ID          string  `json:"id"`
	CreateTime  float64 `json:"create_time"`
	UpdateTime  float64 `json:"update_time"`
	CurrentNode string  `json:"current_node"`
	Mapping     map[string]struct {
		ID       string   `json:"id"`
		Parent   *string  `json:"parent"`
		Children []string `json:"children"`
		Message  *struct {
			ID     string `json:"id"`
			Author struct {
				Role string `json:"role"`
			} `json:"author"`
			CreateTime *float64 `json:"create_time"`
			Content    struct {
				ContentType string            `json:"content_type"`
				Parts       []json.RawMessage `json:"parts"`
				Text        string            `json:"text"`
			} `json:"content"`
		} `json:"message"`
	} `json:"mapping"`
}

func parseChatGPTExport(data []byte) ([]Conversation, error) {
	var list []chatGPTExportConversation
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty export")
	}
	if trimmed[0] == '{' {
		wrapper := struct {
			Conversations []chatGPTExportConversation `json:"conversations"`
		}{}
		if err := json.Unmarshal(trimmed, &wrapper); err == nil && len(wrapper.Conversations) > 0 {
			list = wrapper.Conversations
		} else {
			var single chatGPTExportConversation
			if err := json.Unmarshal(trimmed, &single); err == nil && len(single.Mapping) > 0 {
				list = []chatGPTExportConversation{single}
			}
		}
	} else if err := json.Unmarshal(trimmed, &list); err != nil {
		return nil, err
	}
	var out []Conversation
	for i := range list {
		item := &list[i]
		conv := Conversation{
			ID:        item.ID,
			Source:    string(SourceChatGPTExport),
			Title:     strings.TrimSpace(item.Title),
			CreatedAt: millisFromSeconds(item.CreateTime),
			UpdatedAt: millisFromSeconds(item.UpdateTime),
		}
		if conv.ID == "" {
			conv.ID = fmt.Sprintf("chatgpt-export:%d", i)
		}
		chain := chatGPTChain(item)
		for _, nodeID := range chain {
			node, ok := item.Mapping[nodeID]
			if !ok || node.Message == nil {
				continue
			}
			role := Role("")
			switch node.Message.Author.Role {
			case "user":
				role = RoleUser
			case "assistant":
				role = RoleAssistant
			default:
				continue
			}
			text := chatGPTText(node.Message.Content.Parts, node.Message.Content.Text)
			text = cleanMessageText(text)
			if text == "" {
				continue
			}
			at := int64(0)
			if node.Message.CreateTime != nil {
				at = millisFromSeconds(*node.Message.CreateTime)
			}
			conv.Messages = append(conv.Messages, Message{Role: role, Text: text, CreatedAt: at})
			if at > 0 {
				if conv.CreatedAt == 0 {
					conv.CreatedAt = at
				}
				if conv.UpdatedAt < at {
					conv.UpdatedAt = at
				}
			}
		}
		if len(conv.Messages) == 0 {
			continue
		}
		conv.Messages = limitMessages(conv.Messages)
		if conv.Title == "" {
			conv.Title = titleFromFirstUser(conv.Messages)
		}
		out = append(out, conv)
	}
	return out, nil
}

func chatGPTChain(conv *chatGPTExportConversation) []string {
	var chain []string
	seen := map[string]bool{}
	cur := conv.CurrentNode
	if _, ok := conv.Mapping[cur]; !ok {
		cur = ""
	}
	if cur == "" {
		for id, node := range conv.Mapping {
			if node.Message != nil && len(node.Children) == 0 {
				cur = id
				break
			}
		}
	}
	for cur != "" && !seen[cur] {
		seen[cur] = true
		chain = append(chain, cur)
		node, ok := conv.Mapping[cur]
		if !ok || node.Parent == nil || *node.Parent == "" {
			break
		}
		cur = *node.Parent
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

func chatGPTText(parts []json.RawMessage, fallback string) string {
	var out []string
	for _, raw := range parts {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			continue
		}
		for _, key := range []string{"text", "content"} {
			if valueRaw, ok := obj[key]; ok {
				var value string
				if json.Unmarshal(valueRaw, &value) == nil && strings.TrimSpace(value) != "" {
					out = append(out, value)
					break
				}
			}
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return strings.Join(out, "\n\n")
}

// --- Atlas export ---

func parseAtlasExport(data []byte) ([]Conversation, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty export")
	}
	type sessionItem struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Messages []struct {
			Role      string `json:"role"`
			Text      string `json:"text"`
			Content   string `json:"content"`
			CreatedAt int64  `json:"created_at"`
		} `json:"messages"`
	}
	var sessions []sessionItem
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &sessions); err != nil {
			return nil, err
		}
	} else {
		var wrapper struct {
			Format   string        `json:"format"`
			Sessions []sessionItem `json:"sessions"`
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return nil, err
		}
		sessions = wrapper.Sessions
		if len(sessions) == 0 {
			var single sessionItem
			if err := json.Unmarshal(trimmed, &single); err == nil && len(single.Messages) > 0 {
				sessions = []sessionItem{single}
			}
		}
	}
	var out []Conversation
	for i, item := range sessions {
		conv := Conversation{
			ID:     item.ID,
			Source: string(SourceAtlasExport),
			Title:  strings.TrimSpace(item.Title),
		}
		if conv.ID == "" {
			conv.ID = fmt.Sprintf("atlas-export:%d", i)
		}
		for _, msg := range item.Messages {
			role := RoleUser
			if strings.EqualFold(msg.Role, string(RoleAssistant)) {
				role = RoleAssistant
			} else if !strings.EqualFold(msg.Role, string(RoleUser)) {
				continue
			}
			text := cleanMessageText(msg.Text)
			if text == "" {
				text = cleanMessageText(msg.Content)
			}
			if text == "" {
				continue
			}
			at := msg.CreatedAt
			if at > 0 && at < 1e12 {
				at *= 1000
			}
			conv.Messages = append(conv.Messages, Message{Role: role, Text: text, CreatedAt: at})
			if at > 0 {
				if conv.CreatedAt == 0 {
					conv.CreatedAt = at
				}
				if conv.UpdatedAt < at {
					conv.UpdatedAt = at
				}
			}
		}
		if len(conv.Messages) == 0 {
			continue
		}
		conv.Messages = limitMessages(conv.Messages)
		if conv.Title == "" {
			conv.Title = titleFromFirstUser(conv.Messages)
		}
		out = append(out, conv)
	}
	return out, nil
}

// --- Shared helpers ---

func contentBlocksText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, block := range blocks {
			if (block.Type == "" || block.Type == "text" || block.Type == "input_text" || block.Type == "output_text") && strings.TrimSpace(block.Text) != "" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}

func cleanMessageText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > MaxMessageChars {
		text = string(runes[:MaxMessageChars]) + "\n\n…"
	}
	return text
}

func limitMessages(messages []Message) []Message {
	if len(messages) <= MaxMessagesPerConversation {
		return messages
	}
	return messages[len(messages)-MaxMessagesPerConversation:]
}

func titleFromFirstUser(messages []Message) string {
	for _, m := range messages {
		if m.Role == RoleUser {
			if title := titleFrom(m.Text); title != "" {
				return title
			}
		}
	}
	if len(messages) > 0 {
		return titleFrom(messages[0].Text)
	}
	return "Imported chat"
}

func titleFrom(text string) string {
	line := singleLine(text)
	if line == "" {
		return ""
	}
	runes := []rune(line)
	if len(runes) > 80 {
		return strings.TrimSpace(string(runes[:79])) + "…"
	}
	return line
}

func singleLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func parseTimeMillis(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999-07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func millisFromSeconds(seconds float64) int64 {
	if seconds <= 0 {
		return 0
	}
	return int64(seconds * 1000)
}
