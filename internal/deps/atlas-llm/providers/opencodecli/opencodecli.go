// Package opencodecli runs the genuine OpenCode CLI as an inference backend.
// Native tool permissions are rejected by OpenCode's non-interactive runner;
// Atlas tool requests return through the ordinary executor and its hooks.
package opencodecli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/object"
)

const Name = "opencode-cli"

type Options struct {
	ProviderName string
	Executable   string
	Variant      string
}

type provider struct{ options Options }

func New(options Options) (fantasy.Provider, error) {
	if options.ProviderName == "" {
		options.ProviderName = "opencode-zen"
	}
	if strings.ContainsAny(options.Variant, "\x00\r\n") {
		return nil, fmt.Errorf("opencode-cli: invalid reasoning variant")
	}
	return &provider{options: options}, nil
}

func (p *provider) Name() string { return p.options.ProviderName }

func (p *provider) LanguageModel(_ context.Context, modelID string) (fantasy.LanguageModel, error) {
	if modelID == "" || strings.ContainsAny(modelID, "\x00\r\n") {
		return nil, fmt.Errorf("opencode-cli: invalid model identifier")
	}
	return &languageModel{options: p.options, modelID: modelID}, nil
}

type languageModel struct {
	options Options
	modelID string
}

func (m *languageModel) Provider() string { return m.options.ProviderName }
func (m *languageModel) Model() string    { return m.modelID }

func (m *languageModel) Generate(ctx context.Context, call fantasy.Call) (*fantasy.Response, error) {
	prompt, attachments, err := requestPrompt(call)
	if err != nil {
		return nil, err
	}
	result, err := runCLI(ctx, m.options, m.modelID, prompt, attachments)
	if err != nil {
		return nil, err
	}
	response, err := decodeReply(result.text, call)
	if err != nil {
		return nil, err
	}
	response.Usage = result.usage
	if call.MaxOutputTokens != nil || call.Temperature != nil || call.TopP != nil || call.TopK != nil || call.PresencePenalty != nil || call.FrequencyPenalty != nil {
		response.Warnings = append(response.Warnings, fantasy.CallWarning{Type: fantasy.CallWarningTypeUnsupportedSetting, Message: "OpenCode CLI controls sampling and output limits; Atlas sampling overrides are not applied."})
	}
	return response, nil
}

func (m *languageModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	// CLI JSON text events contain completed text parts, not token deltas.
	// Never expose an unvalidated bridge envelope as assistant prose.
	return func(yield func(fantasy.StreamPart) bool) {
		r, err := m.Generate(ctx, call)
		if err != nil {
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: err})
			return
		}
		if len(r.Warnings) > 0 && !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeWarnings, Warnings: r.Warnings}) {
			return
		}
		for _, content := range r.Content {
			switch content := content.(type) {
			case fantasy.TextContent:
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextStart, ID: "text"}) || !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "text", Delta: content.Text}) || !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextEnd, ID: "text"}) {
					return
				}
			case fantasy.ToolCallContent:
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputStart, ID: content.ToolCallID, ToolCallName: content.ToolName}) || !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputDelta, ID: content.ToolCallID, Delta: content.Input}) || !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputEnd, ID: content.ToolCallID}) || !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolCall, ID: content.ToolCallID, ToolCallName: content.ToolName, ToolCallInput: content.Input}) {
					return
				}
			}
		}
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, Usage: r.Usage, FinishReason: r.FinishReason})
	}, nil
}

func (m *languageModel) GenerateObject(ctx context.Context, call fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return object.GenerateWithTool(ctx, m, call)
}

func (m *languageModel) StreamObject(ctx context.Context, call fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return object.StreamWithTool(ctx, m, call)
}

type wireTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"input_schema"`
}

// attachment is an image or file moved out of the JSON request and staged
// as a real file for the CLI's --file flag, since the bridge prompt only
// carries text.
type attachment struct {
	Number    int
	Source    string
	Filename  string
	MediaType string
	Data      []byte
}

type wireAttachment struct {
	Number    int    `json:"number"`
	Source    string `json:"source"`
	Filename  string `json:"filename,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

// maxAttachmentBytes caps the total raw bytes staged for one CLI turn.
const maxAttachmentBytes = 32 << 20

// The CLI receives a complete Atlas turn, avoiding hidden duplicated history.
func requestPrompt(call fantasy.Call) (string, []attachment, error) {
	tools := make([]wireTool, 0, len(call.Tools))
	for _, tool := range call.Tools {
		ft, ok := functionTool(tool)
		if !ok {
			return "", nil, fmt.Errorf("opencode-cli: provider-native tool %q is unsupported; select a direct API model", tool.GetName())
		}
		tools = append(tools, wireTool{Name: ft.Name, Description: ft.Description, Schema: ft.InputSchema})
	}
	var attachments []attachment
	totalAttachmentBytes := 0
	stage := func(source, filename, mediaType string, data []byte) (int, error) {
		totalAttachmentBytes += len(data)
		if totalAttachmentBytes > maxAttachmentBytes {
			return 0, fmt.Errorf("opencode-cli: attachments exceed 32 MiB")
		}
		attachments = append(attachments, attachment{
			Number: len(attachments) + 1, Source: source, Filename: filename, MediaType: mediaType, Data: data,
		})
		return len(attachments), nil
	}
	messages := make(fantasy.Prompt, len(call.Prompt))
	for i, message := range call.Prompt {
		messages[i] = message
		content := make([]fantasy.MessagePart, len(message.Content))
		for j, part := range message.Content {
			content[j] = part
			source := fmt.Sprintf("messages[%d] (%s)", i, message.Role)
			if file, ok := fantasy.AsMessagePart[fantasy.FilePart](part); ok {
				number, err := stage(source, file.Filename, file.MediaType, file.Data)
				if err != nil {
					return "", nil, err
				}
				content[j] = fantasy.TextPart{Text: filePlaceholder(number, file)}
				continue
			}
			result, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](part)
			if !ok {
				continue
			}
			media, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](result.Output)
			if !ok {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(media.Data)
			if err != nil {
				return "", nil, fmt.Errorf("opencode-cli: decode media attachment for tool result %q: %w", result.ToolCallID, err)
			}
			number, err := stage(toolResultSource(i, result.ToolCallID), "", media.MediaType, data)
			if err != nil {
				return "", nil, err
			}
			result.Output = fantasy.ToolResultOutputContentText{Text: mediaPlaceholder(number, result.ToolCallID, media)}
			content[j] = result
		}
		messages[i].Content = content
	}
	wireAttachments := make([]wireAttachment, len(attachments))
	for i, a := range attachments {
		wireAttachments[i] = wireAttachment{Number: a.Number, Source: a.Source, Filename: a.Filename, MediaType: a.MediaType}
	}
	request := struct {
		Messages    fantasy.Prompt      `json:"messages"`
		Tools       []wireTool          `json:"tools"`
		ToolChoice  *fantasy.ToolChoice `json:"tool_choice,omitempty"`
		Attachments []wireAttachment    `json:"attachments,omitempty"`
	}{messages, tools, call.ToolChoice, wireAttachments}
	data, err := json.Marshal(request)
	if err != nil {
		return "", nil, fmt.Errorf("opencode-cli: encode Atlas request: %w", err)
	}
	if len(data) > 16*1024*1024 {
		return "", nil, fmt.Errorf("opencode-cli: Atlas request exceeds 16 MiB")
	}
	return bridgePrompt + "\n\nATLAS_REQUEST_JSON:\n" + string(data), attachments, nil
}

func filePlaceholder(number int, file fantasy.FilePart) string {
	detail := strings.TrimSpace(file.MediaType)
	switch {
	case file.Filename != "" && detail != "":
		detail = fmt.Sprintf("file %q (%s)", file.Filename, detail)
	case file.Filename != "":
		detail = fmt.Sprintf("file %q", file.Filename)
	case detail == "":
		detail = "file"
	}
	return fmt.Sprintf("[Attachment %d attached to this message: %s. Its actual content is attached separately to this message as a file, not embedded in the JSON.]", number, detail)
}

func mediaPlaceholder(number int, toolCallID string, media fantasy.ToolResultOutputContentMedia) string {
	detail := "media"
	if media.MediaType != "" {
		detail = fmt.Sprintf("media (%s)", media.MediaType)
	}
	source := "a tool result"
	if toolCallID != "" {
		source = fmt.Sprintf("the tool result for call %q", toolCallID)
	}
	text := fmt.Sprintf("[Attachment %d attached to this message: %s from %s. Its actual binary content is attached separately to this message as a file, not embedded in the JSON.]", number, detail, source)
	if caption := strings.TrimSpace(media.Text); caption != "" {
		text += "\nCaption: " + caption
	}
	return text
}

func toolResultSource(messageIndex int, toolCallID string) string {
	if toolCallID == "" {
		return fmt.Sprintf("messages[%d] tool result", messageIndex)
	}
	return fmt.Sprintf("messages[%d] tool result %s", messageIndex, toolCallID)
}

func functionTool(tool fantasy.Tool) (fantasy.FunctionTool, bool) {
	switch tool := tool.(type) {
	case fantasy.FunctionTool:
		return tool, true
	case *fantasy.FunctionTool:
		if tool != nil {
			return *tool, true
		}
	}
	return fantasy.FunctionTool{}, false
}

const bridgePrompt = `You are the OpenCode backend for an Atlas conversation. The JSON below contains the complete conversation and the Atlas tool catalog. Follow its system instructions and latest user request. Messages marked tool are actual execution evidence. Do not invent tool results.
Do not use OpenCode's own tools, filesystem, commands, skills, or subagents. Request only the supplied Atlas tools; Atlas will execute them with its permissions and send results on the next turn.
Return exactly one JSON object, without markdown fences or surrounding text:
{"text":"assistant reply or brief progress message","tool_calls":[{"name":"exact supplied tool name","arguments":{}}]}
Arguments must be a JSON object matching the supplied tool schema. For a finished answer use an empty tool_calls array. Obey tool_choice: none forbids tools, required requires at least one, and a specific name requires that exact tool. Text may contain ordinary Markdown inside the JSON string. Never claim that a requested tool has already executed.
Files attached to this message are the real contents of the placeholders listed in request.attachments (matched by number); inspect attached images and files directly instead of looking for their bytes in the JSON.`
