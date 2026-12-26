package message

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/anthropic"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/google"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openai"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/stringext"
)

type MessageRole string

const (
	Assistant MessageRole = "assistant"
	User      MessageRole = "user"
	System    MessageRole = "system"
	Tool      MessageRole = "tool"
)

// mediaLoadFailedPlaceholder is the text substituted for image data that
// cannot be decoded during session replay.
const mediaLoadFailedPlaceholder = "[Image data could not be loaded]"

type FinishReason string

const (
	FinishReasonEndTurn   FinishReason = "end_turn"
	FinishReasonMaxTokens FinishReason = "max_tokens"
	FinishReasonToolUse   FinishReason = "tool_use"
	FinishReasonCanceled  FinishReason = "canceled"
	FinishReasonError     FinishReason = "error"
	// FinishReasonContentFilter is a provider safety/refusal stop
	// (Anthropic stop_reason=refusal, OpenAI content_filter, etc.).
	// The CLI records the reason and does not add its own text.
	FinishReasonContentFilter FinishReason = "content_filter"

	// Should never happen
	FinishReasonUnknown FinishReason = "unknown"
)

type ContentPart interface {
	isPart()
}

type ReasoningContent struct {
	Thinking         string `json:"thinking"`
	Signature        string `json:"signature"`
	ThoughtSignature string `json:"thought_signature"` // Used for google
	ToolID           string `json:"tool_id"`           // Used for openrouter google models
	// ToolSignatures holds Google thought signatures that belong to a tool
	// call, by tool call ID. A step can carry one for its thinking and one
	// for its first tool call; each must go back with its own part.
	ToolSignatures map[string]string                  `json:"tool_signatures,omitempty"`
	ResponsesData  *openai.ResponsesReasoningMetadata `json:"responses_data"`
	// Provider and Model identify the producer of the opaque reasoning
	// state. Empty for records written before origins were tracked.
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	StartedAt  int64  `json:"started_at,omitempty"`
	FinishedAt int64  `json:"finished_at,omitempty"`
}

func (tc ReasoningContent) String() string {
	return tc.Thinking
}
func (ReasoningContent) isPart() {}

type TextContent struct {
	Text string `json:"text"`
}

func (tc TextContent) String() string {
	return tc.Text
}

func (TextContent) isPart() {}

type ImageURLContent struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

func (iuc ImageURLContent) String() string {
	return iuc.URL
}

func (ImageURLContent) isPart() {}

type BinaryContent struct {
	Path     string
	MIMEType string
	Data     []byte
}

func (bc BinaryContent) String(p catwalk.InferenceProvider) string {
	base64Encoded := base64.StdEncoding.EncodeToString(bc.Data)
	if p == catwalk.InferenceProviderOpenAI {
		return "data:" + bc.MIMEType + ";base64," + base64Encoded
	}
	return base64Encoded
}

func (BinaryContent) isPart() {}

type ToolCall struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Input            string `json:"input"`
	ProviderExecuted bool   `json:"provider_executed"`
	Finished         bool   `json:"finished"`
}

func (ToolCall) isPart() {}

type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	Data       string `json:"data"`
	MIMEType   string `json:"mime_type"`
	Metadata   string `json:"metadata"`
	IsError    bool   `json:"is_error"`
}

func (ToolResult) isPart() {}

type Finish struct {
	Reason  FinishReason `json:"reason"`
	Time    int64        `json:"time"`
	Message string       `json:"message,omitempty"`
	Details string       `json:"details,omitempty"`
	// Fallback is set on the step where the turn moved to another model
	// of the same provider because every account able to serve the
	// selected one was out.
	Fallback *ModelFallback `json:"fallback,omitempty"`
}

func (Finish) isPart() {}

// ModelFallback describes a move to a plan fallback model.
type ModelFallback struct {
	// From and To are the display names of the two models.
	From string `json:"from"`
	To   string `json:"to"`
	// Until is when the first account of From is expected back, as a Unix
	// time; zero when unknown.
	Until int64 `json:"until,omitempty"`
}

// SetFallback records a plan fallback on the message's finish part.
func (m *Message) SetFallback(f *ModelFallback) {
	for i, part := range m.Parts {
		if c, ok := part.(Finish); ok {
			c.Fallback = f
			m.Parts[i] = c
			return
		}
	}
}

// ShellCommand stores a bang-mode shell command and its output as a
// distinct content part so it can be reconstructed on session restore.
type ShellCommand struct {
	Command  string `json:"command"`
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

func (ShellCommand) isPart() {}

// ContinuationContent marks a user-role message that Atlas wrote itself as an
// automatic continuation of the current turn, such as a completion-gate
// send-back. Kind names the gate and Reason is a short explanation for the
// UI; the person never typed this message.
type ContinuationContent struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason,omitempty"`
}

func (ContinuationContent) isPart() {}

// Continuation returns the message's continuation marker, if it has one.
func (m *Message) Continuation() (ContinuationContent, bool) {
	for _, part := range m.Parts {
		if c, ok := part.(ContinuationContent); ok {
			return c, true
		}
	}
	return ContinuationContent{}, false
}

// HasShellCommand reports whether the message contains any ShellCommand parts.
func (m *Message) HasShellCommand() bool {
	for _, part := range m.Parts {
		if _, ok := part.(ShellCommand); ok {
			return true
		}
	}
	return false
}

// ShellCommands returns all ShellCommand parts from the message.
func (m *Message) ShellCommands() []ShellCommand {
	var cmds []ShellCommand
	for _, part := range m.Parts {
		if sc, ok := part.(ShellCommand); ok {
			cmds = append(cmds, sc)
		}
	}
	return cmds
}

type Message struct {
	ID        string
	Role      MessageRole
	SessionID string
	Parts     []ContentPart
	Model     string
	Provider  string
	// CreatedAt and UpdatedAt are Unix seconds, from the database's
	// strftime('%s', 'now') -- not milliseconds, despite what the initial
	// migration's column comment says.
	CreatedAt        int64
	UpdatedAt        int64
	IsSummaryMessage bool
}

func (m *Message) Content() TextContent {
	for _, part := range m.Parts {
		if c, ok := part.(TextContent); ok {
			return c
		}
	}
	return TextContent{}
}

func (m *Message) ReasoningContent() ReasoningContent {
	for _, part := range m.Parts {
		if c, ok := part.(ReasoningContent); ok {
			return c
		}
	}
	return ReasoningContent{}
}

func (m *Message) ImageURLContent() []ImageURLContent {
	imageURLContents := make([]ImageURLContent, 0)
	for _, part := range m.Parts {
		if c, ok := part.(ImageURLContent); ok {
			imageURLContents = append(imageURLContents, c)
		}
	}
	return imageURLContents
}

func (m *Message) BinaryContent() []BinaryContent {
	binaryContents := make([]BinaryContent, 0)
	for _, part := range m.Parts {
		if c, ok := part.(BinaryContent); ok {
			binaryContents = append(binaryContents, c)
		}
	}
	return binaryContents
}

func (m *Message) ToolCalls() []ToolCall {
	toolCalls := make([]ToolCall, 0)
	for _, part := range m.Parts {
		if c, ok := part.(ToolCall); ok {
			toolCalls = append(toolCalls, c)
		}
	}
	return toolCalls
}

func (m *Message) ToolResults() []ToolResult {
	toolResults := make([]ToolResult, 0)
	for _, part := range m.Parts {
		if c, ok := part.(ToolResult); ok {
			toolResults = append(toolResults, c)
		}
	}
	return toolResults
}

func (m *Message) IsFinished() bool {
	for _, part := range m.Parts {
		if _, ok := part.(Finish); ok {
			return true
		}
	}
	return false
}

func (m *Message) FinishPart() *Finish {
	for _, part := range m.Parts {
		if c, ok := part.(Finish); ok {
			return &c
		}
	}
	return nil
}

func (m *Message) FinishReason() FinishReason {
	for _, part := range m.Parts {
		if c, ok := part.(Finish); ok {
			return c.Reason
		}
	}
	return ""
}

// IsErrorLike reports whether the message finished with an error
// banner. A provider content filter is not an Atlas error: the CLI
// leaves that turn alone and does not add its own text.
func (m *Message) IsErrorLike() bool {
	return m.FinishReason() == FinishReasonError
}

func (m *Message) IsThinking() bool {
	if m.ReasoningContent().Thinking != "" && m.Content().Text == "" && !m.IsFinished() {
		return true
	}
	return false
}

func (m *Message) AppendContent(delta string) {
	found := false
	for i, part := range m.Parts {
		if c, ok := part.(TextContent); ok {
			m.Parts[i] = TextContent{Text: c.Text + delta}
			found = true
		}
	}
	if !found {
		m.Parts = append(m.Parts, TextContent{Text: delta})
	}
}

// updateReasoning applies fn to the message's reasoning part, creating one
// when absent and create is true. Every setter goes through here so that
// recording one protocol field never discards another: signatures, Google
// thought signatures and encrypted Responses state all belong to the same
// reasoning block and must survive together.
func (m *Message) updateReasoning(create bool, fn func(*ReasoningContent)) {
	for i, part := range m.Parts {
		if c, ok := part.(ReasoningContent); ok {
			fn(&c)
			m.Parts[i] = c
			return
		}
	}
	if create {
		var c ReasoningContent
		fn(&c)
		m.Parts = append(m.Parts, c)
	}
}

func (m *Message) AppendReasoningContent(delta string) {
	m.updateReasoning(true, func(c *ReasoningContent) {
		if c.StartedAt == 0 && c.Thinking == "" {
			c.StartedAt = time.Now().Unix()
		}
		c.Thinking += delta
	})
}

// AppendThoughtSignature records a Google thought signature. A signature
// is opaque and arrives whole, so a later one for the same part replaces
// it; joining two would corrupt both.
func (m *Message) AppendThoughtSignature(signature string, toolCallID string) {
	m.updateReasoning(true, func(c *ReasoningContent) {
		if toolCallID == "" {
			c.ThoughtSignature = signature
			return
		}
		if c.ToolSignatures == nil {
			c.ToolSignatures = map[string]string{}
		}
		c.ToolSignatures[toolCallID] = signature
	})
}

func (m *Message) AppendReasoningSignature(signature string) {
	m.updateReasoning(true, func(c *ReasoningContent) {
		c.Signature += signature
	})
}

func (m *Message) SetReasoningResponsesData(data *openai.ResponsesReasoningMetadata) {
	m.updateReasoning(false, func(c *ReasoningContent) {
		c.ResponsesData = data
	})
}

// SetReasoningOrigin records which provider and model produced the
// reasoning block. Opaque reasoning state is only replayed to its producer.
func (m *Message) SetReasoningOrigin(provider, model string) {
	m.updateReasoning(false, func(c *ReasoningContent) {
		c.Provider, c.Model = provider, model
	})
}

func (m *Message) FinishThinking() {
	m.updateReasoning(false, func(c *ReasoningContent) {
		if c.FinishedAt == 0 {
			c.FinishedAt = time.Now().Unix()
		}
	})
}

func (m *Message) ThinkingDuration() time.Duration {
	reasoning := m.ReasoningContent()
	if reasoning.StartedAt == 0 {
		return 0
	}

	endTime := reasoning.FinishedAt
	if endTime == 0 {
		endTime = time.Now().Unix()
	}

	return time.Duration(endTime-reasoning.StartedAt) * time.Second
}

func (m *Message) FinishToolCall(toolCallID string) {
	for i, part := range m.Parts {
		if c, ok := part.(ToolCall); ok {
			if c.ID == toolCallID {
				m.Parts[i] = ToolCall{
					ID:       c.ID,
					Name:     c.Name,
					Input:    c.Input,
					Finished: true,
				}
				return
			}
		}
	}
}

func (m *Message) AppendToolCallInput(toolCallID string, inputDelta string) {
	for i, part := range m.Parts {
		if c, ok := part.(ToolCall); ok {
			if c.ID == toolCallID {
				m.Parts[i] = ToolCall{
					ID:       c.ID,
					Name:     c.Name,
					Input:    c.Input + inputDelta,
					Finished: c.Finished,
				}
				return
			}
		}
	}
}

func (m *Message) AddToolCall(tc ToolCall) {
	for i, part := range m.Parts {
		if c, ok := part.(ToolCall); ok {
			if c.ID == tc.ID {
				m.Parts[i] = tc
				return
			}
		}
	}
	m.Parts = append(m.Parts, tc)
}

func (m *Message) SetToolCalls(tc []ToolCall) {
	// remove any existing tool call part it could have multiple
	parts := make([]ContentPart, 0)
	for _, part := range m.Parts {
		if _, ok := part.(ToolCall); ok {
			continue
		}
		parts = append(parts, part)
	}
	m.Parts = parts
	for _, toolCall := range tc {
		m.Parts = append(m.Parts, toolCall)
	}
}

func (m *Message) AddToolResult(tr ToolResult) {
	m.Parts = append(m.Parts, tr)
}

func (m *Message) SetToolResults(tr []ToolResult) {
	for _, toolResult := range tr {
		m.Parts = append(m.Parts, toolResult)
	}
}

// Clone returns a deep copy of the message with an independent Parts slice.
// This prevents race conditions when the message is modified concurrently.
func (m *Message) Clone() Message {
	clone := *m
	clone.Parts = make([]ContentPart, len(m.Parts))
	copy(clone.Parts, m.Parts)
	return clone
}

// ResetStreamedContent removes all parts that were added during streaming
// (text, reasoning, tool calls, finish) so the message is ready for a
// retry. Non-streamed parts (images, binary attachments, tool results,
// shell commands) are preserved.
func (m *Message) ResetStreamedContent() {
	kept := m.Parts[:0]
	for _, part := range m.Parts {
		switch part.(type) {
		case TextContent, ReasoningContent, ToolCall, Finish:
			// Drop streamed parts.
		default:
			kept = append(kept, part)
		}
	}
	m.Parts = kept
}

func (m *Message) AddFinish(reason FinishReason, message, details string) {
	// remove any existing finish part
	for i, part := range m.Parts {
		if _, ok := part.(Finish); ok {
			m.Parts = slices.Delete(m.Parts, i, i+1)
			break
		}
	}
	m.Parts = append(m.Parts, Finish{Reason: reason, Time: time.Now().Unix(), Message: message, Details: details})
}

func (m *Message) AddImageURL(url, detail string) {
	m.Parts = append(m.Parts, ImageURLContent{URL: url, Detail: detail})
}

func (m *Message) AddBinary(mimeType string, data []byte) {
	m.Parts = append(m.Parts, BinaryContent{MIMEType: mimeType, Data: data})
}

func PromptWithTextAttachments(prompt string, attachments []Attachment) string {
	return PromptWithTextAttachmentsLimit(prompt, attachments, 0)
}

// PromptWithTextAttachmentsLimit references on-disk text files larger than
// limit bytes instead of copying their full contents into the prompt. A zero
// limit preserves the original full-content behavior. Pasted text and non-text
// attachments are never converted to path references.
func PromptWithTextAttachmentsLimit(prompt string, attachments []Attachment, limit int) string {
	var sb strings.Builder
	sb.WriteString(prompt)
	addedAttachments := false
	for _, content := range attachments {
		if !content.IsText() {
			continue
		}
		if !addedAttachments {
			sb.WriteString("\n<system_info>The files below have been attached by the user, consider them in your response</system_info>\n")
			addedAttachments = true
		}
		if isPastedText(content) {
			// A long paste is the user's own message, not a file on disk;
			// presented as a file, the agent tries to open it and fails.
			sb.WriteString("<pasted_text note='the user pasted this as part of the message; it is not a file on disk'>\n")
			sb.Write(content.Content)
			sb.WriteString("\n</pasted_text>\n")
			continue
		}
		if limit > 0 && len(content.Content) > limit && content.FilePath != "" {
			preview := content.Content
			if len(preview) > 2048 {
				preview = preview[:2048]
			}
			fmt.Fprintf(&sb, "<file_reference path='%s' size='%d' note='Large attachment reduced to a preview; use the view tool to read the complete file.'>\n%s\n</file_reference>\n", content.FilePath, len(content.Content), strings.ToValidUTF8(string(preview), "�"))
			continue
		}
		if content.FilePath != "" {
			fmt.Fprintf(&sb, "<file path='%s'>\n", content.FilePath)
		} else {
			sb.WriteString("<file>\n")
		}
		sb.WriteString("\n")
		sb.Write(content.Content)
		sb.WriteString("\n</file>\n")
	}
	mediaHeader := false
	for _, content := range attachments {
		if content.IsText() {
			continue
		}
		if !mediaHeader {
			sb.WriteString("\n<system_info>The user attached the following media/files; inspect them with the available tools when needed.</system_info>\n")
			mediaHeader = true
		}
		name := content.FileName
		if name == "" {
			name = content.FilePath
		}
		fmt.Fprintf(&sb, "<attachment name=%q type=%q size=%d/>\n", name, content.MimeType, len(content.Content))
	}
	return sb.String()
}

func (m *Message) ToAIMessage() []fantasy.Message {
	var messages []fantasy.Message
	switch m.Role {
	case User:
		var parts []fantasy.MessagePart
		text := strings.TrimSpace(m.Content().Text)
		var textAttachments []Attachment
		for _, content := range m.BinaryContent() {
			if !strings.HasPrefix(content.MIMEType, "text/") {
				continue
			}
			textAttachments = append(textAttachments, Attachment{
				FilePath: content.Path,
				MimeType: content.MIMEType,
				Content:  content.Data,
			})
		}
		text = PromptWithTextAttachments(text, textAttachments)
		for _, content := range m.BinaryContent() {
			if strings.HasPrefix(content.MIMEType, "text/") {
				continue
			}
			name := content.Path
			if name != "" {
				name = filepath.Base(name)
			}
			if text != "" {
				text += "\n"
			}
			text += AttachmentSummary(name, content.MIMEType, len(content.Data))
		}
		// Include bang-mode shell commands as context for the agent.
		for _, sc := range m.ShellCommands() {
			shellText := fmt.Sprintf("$ %s\n%s\n(exit code %d)", sc.Command, ansi.Strip(sc.Output), sc.ExitCode)
			if text != "" {
				text += "\n\n" + shellText
			} else {
				text = shellText
			}
		}
		if text != "" {
			parts = append(parts, fantasy.TextPart{Text: text})
		}
		for _, content := range m.BinaryContent() {
			// skip text attachements
			if strings.HasPrefix(content.MIMEType, "text/") {
				continue
			}
			parts = append(parts, fantasy.FilePart{
				Filename:  content.Path,
				Data:      content.Data,
				MediaType: content.MIMEType,
			})
		}
		messages = append(messages, fantasy.Message{
			Role:    fantasy.MessageRoleUser,
			Content: parts,
		})
	case Assistant:
		// Parts follow the order the model streamed them (reasoning, text,
		// tool calls) and the text is kept byte for byte: the message built
		// during the turn has that shape, and a reloaded copy that differs
		// changes the request prefix, so a continued turn lost the provider
		// prompt cache from its oldest such message on.
		var parts []fantasy.MessagePart
		text := m.Content().Text
		if strings.TrimSpace(text) == "" {
			text = ""
		}
		reasoning := m.ReasoningContent()
		// Models that omit thinking text still return opaque state (a
		// signature or encrypted item) that must be echoed back.
		if reasoning.Thinking != "" || reasoning.Signature != "" || reasoning.ThoughtSignature != "" || reasoning.ResponsesData != nil {
			reasoningPart := fantasy.ReasoningPart{Text: reasoning.Thinking, ProviderOptions: fantasy.ProviderOptions{}}
			if reasoning.Signature != "" {
				reasoningPart.ProviderOptions[anthropic.Name] = &anthropic.ReasoningOptionMetadata{
					Signature: reasoning.Signature,
				}
			}
			if reasoning.ResponsesData != nil {
				reasoningPart.ProviderOptions[openai.Name] = reasoning.ResponsesData
			}
			if reasoning.ThoughtSignature != "" {
				reasoningPart.ProviderOptions[google.Name] = &google.ReasoningMetadata{
					Signature: reasoning.ThoughtSignature,
					ToolID:    reasoning.ToolID,
				}
			}
			parts = append(parts, reasoningPart)
		}
		if text != "" {
			parts = append(parts, fantasy.TextPart{Text: text})
		}
		// Each tool call's signature goes back as its own reasoning part,
		// in the order of the calls.
		for _, call := range m.ToolCalls() {
			if signature := reasoning.ToolSignatures[call.ID]; signature != "" {
				parts = append(parts, fantasy.ReasoningPart{ProviderOptions: fantasy.ProviderOptions{
					google.Name: &google.ReasoningMetadata{Signature: signature, ToolID: call.ID},
				}})
			}
		}
		for _, call := range m.ToolCalls() {
			parts = append(parts, fantasy.ToolCallPart{
				ToolCallID:       call.ID,
				ToolName:         call.Name,
				Input:            call.Input,
				ProviderExecuted: call.ProviderExecuted,
			})
		}
		messages = append(messages, fantasy.Message{
			Role:    fantasy.MessageRoleAssistant,
			Content: parts,
		})
	case Tool:
		var parts []fantasy.MessagePart
		for _, result := range m.ToolResults() {
			var content fantasy.ToolResultOutputContent
			if result.IsError {
				content = fantasy.ToolResultOutputContentError{
					Error: errors.New(result.Content),
				}
			} else if result.Data != "" {
				if stringext.IsValidBase64(result.Data) {
					content = fantasy.ToolResultOutputContentMedia{
						Data:      result.Data,
						MediaType: result.MIMEType,
						Text:      result.Content,
					}
				} else {
					content = fantasy.ToolResultOutputContentText{
						Text: strings.TrimSpace(result.Content + "\n\n" + mediaLoadFailedPlaceholder),
					}
				}
			} else {
				content = fantasy.ToolResultOutputContentText{
					Text: result.Content,
				}
			}
			parts = append(parts, fantasy.ToolResultPart{
				ToolCallID: result.ToolCallID,
				Output:     content,
			})
		}
		messages = append(messages, fantasy.Message{
			Role:    fantasy.MessageRoleTool,
			Content: parts,
		})
	}
	return messages
}

// isPastedText reports whether a is text the user pasted into the prompt,
// which the UI turns into a "paste_<n>.txt" attachment with no directory.
func isPastedText(a Attachment) bool {
	return a.IsText() && strings.HasPrefix(a.FileName, "paste_") && filepath.Base(a.FilePath) == a.FilePath
}
