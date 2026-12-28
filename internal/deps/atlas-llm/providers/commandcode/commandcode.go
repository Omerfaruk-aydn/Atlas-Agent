// Package commandcode implements a fantasy.Provider for Command Code's
// proprietary streaming inference endpoint.
//
// Command Code (the cmdc CLI) does not expose an OpenAI- or
// Anthropic-compatible surface. Requests go to POST /v1/generate as a
// newline-delimited JSON event stream. The request body wraps a project
// snapshot ("config") and a "params" object (model, messages, tools,
// system, sampling) and the response emits typed events such as
// text-delta, reasoning-delta, tool-call and finish.
//
// The auth and wire details here were verified against a live endpoint;
// the required identity headers are x-cli-environment, User-Agent "cli"
// and x-command-code-version. Omitting the version header makes the
// server reject the call as "CLI out of date".
package commandcode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/object"
)

// Name is the provider name, matched against catwalk.Type and the
// provider id by the coordinator dispatch.
const Name = "commandcode"

const (
	defaultBaseURL   = "https://api.commandcode.ai"
	generatePath     = "/v1/generate"
	defaultVersion   = "1.96.1"
	defaultUserAgent = "cli"
	environment      = "production"
	defaultMaxTokens = 64000
	// maxTokensLimit is the API's validation ceiling for params.max_tokens.
	// Catalog entries may advertise a larger default_max_tokens (for example
	// DeepSeek's 384000), so requests clamp to this limit instead of failing
	// with a 400.
	maxTokensLimit = 200000
)

// HTTPClient is the subset of http.Client the provider uses; it lets the
// debug logging client be injected.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

type options struct {
	accessToken     string
	baseURL         string
	headers         map[string]string
	httpClient      HTTPClient
	version         string
	reasoningEffort string
}

// Option configures the Command Code provider.
type Option func(*options)

// WithAccessToken sets the Command Code API key (Bearer credential).
func WithAccessToken(tok string) Option { return func(o *options) { o.accessToken = tok } }

// WithBaseURL overrides the API endpoint. Empty keeps the default.
func WithBaseURL(baseURL string) Option { return func(o *options) { o.baseURL = baseURL } }

// WithHeaders adds extra request headers (e.g. a proxy header). The auth
// and identity headers this package sets take precedence.
func WithHeaders(headers map[string]string) Option {
	return func(o *options) { o.headers = headers }
}

// WithHTTPClient overrides the HTTP client, used for debug logging.
func WithHTTPClient(client HTTPClient) Option { return func(o *options) { o.httpClient = client } }

// WithVersion overrides the x-command-code-version header value.
func WithVersion(version string) Option { return func(o *options) { o.version = version } }

// WithReasoningEffort sets the reasoning effort sent with each call. Command
// Code accepts off, low, medium, high, xhigh and max; an empty value leaves
// the model's own default in place.
func WithReasoningEffort(effort string) Option {
	return func(o *options) { o.reasoningEffort = effort }
}

type provider struct{ options options }

// New creates a Command Code provider backed by /v1/generate.
func New(opts ...Option) (fantasy.Provider, error) {
	o := options{
		baseURL:    defaultBaseURL,
		httpClient: http.DefaultClient,
		version:    defaultVersion,
	}
	for _, opt := range opts {
		opt(&o)
	}
	if o.baseURL == "" {
		o.baseURL = defaultBaseURL
	}
	o.baseURL = strings.TrimRight(o.baseURL, "/")
	if o.accessToken == "" {
		return nil, errors.New("commandcode: missing API key; sign in with `atlas login commandcode`")
	}
	if o.httpClient == nil {
		o.httpClient = http.DefaultClient
	}
	if o.version == "" {
		o.version = defaultVersion
	}
	return &provider{options: o}, nil
}

func (*provider) Name() string { return Name }

type languageModel struct {
	modelID string
	options options
}

func (p *provider) LanguageModel(_ context.Context, modelID string) (fantasy.LanguageModel, error) {
	if strings.TrimSpace(modelID) == "" {
		return nil, errors.New("commandcode: empty model id")
	}
	return &languageModel{modelID: modelID, options: p.options}, nil
}

func (m *languageModel) Model() string    { return m.modelID }
func (m *languageModel) Provider() string { return Name }

func (m *languageModel) GenerateObject(ctx context.Context, call fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return object.GenerateWithTool(ctx, m, call)
}

func (m *languageModel) StreamObject(ctx context.Context, call fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return object.StreamWithTool(ctx, m, call)
}

// --- Wire types ---

type wireBody struct {
	Config         wireConfig `json:"config"`
	Memory         any        `json:"memory"`
	Taste          any        `json:"taste"`
	Skills         any        `json:"skills"`
	PermissionMode string     `json:"permissionMode"`
	ThreadID       any        `json:"threadId,omitempty"`
	Mode           string     `json:"mode"`
	PromptCache    any        `json:"promptCache,omitempty"`
	Subagent       any        `json:"subagent"`
	Params         wireParams `json:"params"`
}

type wireConfig struct {
	WorkingDir    string `json:"workingDir"`
	Date          string `json:"date"`
	Environment   string `json:"environment"`
	Structure     []any  `json:"structure"`
	IsGitRepo     bool   `json:"isGitRepo"`
	CurrentBranch string `json:"currentBranch"`
	MainBranch    string `json:"mainBranch"`
	GitStatus     string `json:"gitStatus"`
	RecentCommits []any  `json:"recentCommits"`
}

type wireParams struct {
	Model           string        `json:"model"`
	Messages        []wireMessage `json:"messages"`
	Tools           []wireTool    `json:"tools"`
	System          string        `json:"system,omitempty"`
	MaxTokens       int           `json:"max_tokens"`
	Stream          bool          `json:"stream"`
	Temperature     *float64      `json:"temperature,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
}

type wireMessage struct {
	Role    string        `json:"role"`
	Content []wireContent `json:"content"`
}

type wireContent struct {
	Type       string          `json:"type"`
	Text       string          `json:"text,omitempty"`
	Image      string          `json:"image,omitempty"`
	MimeType   string          `json:"mimeType,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Input      any             `json:"input,omitempty"`
	Output     *wireToolOutput `json:"output,omitempty"`
}

type wireToolOutput struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type wireTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

type wireUsage struct {
	InputTokens       int64 `json:"inputTokens"`
	OutputTokens      int64 `json:"outputTokens"`
	TotalTokens       int64 `json:"totalTokens"`
	ReasoningTokens   int64 `json:"reasoningTokens"`
	CachedInputTokens int64 `json:"cachedInputTokens"`
}

type streamEvent struct {
	Type            string          `json:"type"`
	ID              string          `json:"id"`
	Text            string          `json:"text"`
	Delta           string          `json:"delta"`
	ToolCallID      string          `json:"toolCallId"`
	ToolName        string          `json:"toolName"`
	Input           json.RawMessage `json:"input"`
	Args            json.RawMessage `json:"args"`
	FinishReason    string          `json:"finishReason"`
	RawFinishReason string          `json:"rawFinishReason"`
	Usage           *wireUsage      `json:"usage"`
	TotalUsage      *wireUsage      `json:"totalUsage"`
	Error           json.RawMessage `json:"error"`
}

type toolAcc struct {
	name  string
	input string
	done  bool
}

// --- Request building ---

func (m *languageModel) buildBody(call fantasy.Call) wireBody {
	system, msgs := buildWireMessages(call.Prompt)

	params := wireParams{
		Model:     m.modelID,
		Messages:  msgs,
		Tools:     buildWireTools(call.Tools),
		MaxTokens: defaultMaxTokens,
		Stream:    true,
	}
	if system != "" {
		params.System = system
	}
	if call.MaxOutputTokens != nil && *call.MaxOutputTokens > 0 {
		params.MaxTokens = int(*call.MaxOutputTokens)
	}
	if params.MaxTokens > maxTokensLimit {
		params.MaxTokens = maxTokensLimit
	}
	if call.Temperature != nil {
		params.Temperature = call.Temperature
	}
	if effort := strings.TrimSpace(m.options.reasoningEffort); effort != "" {
		params.ReasoningEffort = effort
	}

	cfg := wireConfig{
		Date:          time.Now().UTC().Format(time.RFC3339),
		Environment:   runtime.GOOS,
		Structure:     []any{},
		RecentCommits: []any{},
	}
	if wd, err := os.Getwd(); err == nil {
		cfg.WorkingDir = wd
	}

	return wireBody{
		Config:         cfg,
		PermissionMode: "default",
		Mode:           "agent",
		Params:         params,
	}
}

func buildWireMessages(prompt fantasy.Prompt) (system string, msgs []wireMessage) {
	msgs = make([]wireMessage, 0, len(prompt))
	var sysParts []string
	toolNames := make(map[string]string)

	for _, msg := range prompt {
		switch msg.Role {
		case fantasy.MessageRoleSystem:
			for _, p := range msg.Content {
				if tp, ok := fantasy.AsMessagePart[fantasy.TextPart](p); ok && tp.Text != "" {
					sysParts = append(sysParts, tp.Text)
				}
			}
		case fantasy.MessageRoleAssistant:
			content := make([]wireContent, 0, len(msg.Content))
			for _, p := range msg.Content {
				if tp, ok := fantasy.AsMessagePart[fantasy.TextPart](p); ok {
					content = append(content, wireContent{Type: "text", Text: tp.Text})
					continue
				}
				if rp, ok := fantasy.AsMessagePart[fantasy.ReasoningPart](p); ok {
					content = append(content, wireContent{Type: "reasoning", Text: rp.Text})
					continue
				}
				if tc, ok := fantasy.AsMessagePart[fantasy.ToolCallPart](p); ok {
					if tc.ProviderExecuted {
						continue
					}
					toolNames[tc.ToolCallID] = tc.ToolName
					content = append(content, wireContent{
						Type:       "tool-call",
						ToolCallID: tc.ToolCallID,
						ToolName:   tc.ToolName,
						Input:      parseToolInput(tc.Input),
					})
				}
			}
			if len(content) > 0 {
				msgs = append(msgs, wireMessage{Role: "assistant", Content: content})
			}
		case fantasy.MessageRoleTool:
			if content := toolResultContents(msg.Content, toolNames); len(content) > 0 {
				msgs = append(msgs, wireMessage{Role: "tool", Content: content})
			}
		default: // user
			var texts []wireContent
			var results []wireContent
			for _, p := range msg.Content {
				if tp, ok := fantasy.AsMessagePart[fantasy.TextPart](p); ok {
					texts = append(texts, wireContent{Type: "text", Text: tp.Text})
					continue
				}
				if fp, ok := fantasy.AsMessagePart[fantasy.FilePart](p); ok {
					texts = append(texts, wireContent{Type: "image", Image: dataURI(fp), MimeType: fp.MediaType})
					continue
				}
				if tr, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](p); ok {
					results = append(results, toolResultContent(tr, toolNames))
				}
			}
			if len(results) > 0 {
				msgs = append(msgs, wireMessage{Role: "tool", Content: results})
			}
			if len(texts) > 0 {
				msgs = append(msgs, wireMessage{Role: "user", Content: texts})
			}
		}
	}
	return strings.Join(sysParts, "\n\n"), msgs
}

func toolResultContents(parts []fantasy.MessagePart, toolNames map[string]string) []wireContent {
	out := make([]wireContent, 0, len(parts))
	for _, p := range parts {
		if tr, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](p); ok {
			out = append(out, toolResultContent(tr, toolNames))
		}
	}
	return out
}

func toolResultContent(tr fantasy.ToolResultPart, toolNames map[string]string) wireContent {
	name := toolNames[tr.ToolCallID]
	if name == "" {
		name = "unknown"
	}
	value := ""
	if out, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](tr.Output); ok {
		value = out.Text
	} else if e, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentError](tr.Output); ok && e.Error != nil {
		value = e.Error.Error()
	}
	return wireContent{
		Type:       "tool-result",
		ToolCallID: tr.ToolCallID,
		ToolName:   name,
		Output:     &wireToolOutput{Type: "text", Value: value},
	}
}

func buildWireTools(tools []fantasy.Tool) []wireTool {
	out := make([]wireTool, 0, len(tools))
	for _, t := range tools {
		switch v := t.(type) {
		case fantasy.FunctionTool:
			out = append(out, wireTool{Name: v.Name, Description: v.Description, InputSchema: v.InputSchema})
		case *fantasy.FunctionTool:
			if v != nil {
				out = append(out, wireTool{Name: v.Name, Description: v.Description, InputSchema: v.InputSchema})
			}
		}
	}
	return out
}

func parseToolInput(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return map[string]any{}
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return s
	}
	return v
}

func dataURI(f fantasy.FilePart) string {
	mt := f.MediaType
	if mt == "" {
		mt = "application/octet-stream"
	}
	return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(f.Data)
}

// --- Transport ---

func (m *languageModel) doRequest(ctx context.Context, body wireBody) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("commandcode: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.options.baseURL+generatePath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	for k, v := range m.options.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+m.options.accessToken)
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("x-cli-environment", environment)
	req.Header.Set("x-command-code-version", m.options.version)

	resp, err := m.options.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("commandcode: request failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return nil, fmt.Errorf("commandcode: generate failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

// --- Streaming ---

func (m *languageModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	resp, err := m.doRequest(ctx, m.buildBody(call))
	if err != nil {
		return nil, err
	}

	return func(yield func(fantasy.StreamPart) bool) {
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		acc := make(map[string]*toolAcc)
		var accOrder []string
		var lastFinish *fantasy.StreamPart
		emittedFinish := false

		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			if bytes.HasPrefix(line, []byte("data:")) {
				line = bytes.TrimSpace(line[len("data:"):])
			}
			if len(line) == 0 || bytes.Equal(line, []byte("[DONE]")) {
				continue
			}

			var ev streamEvent
			if err := json.Unmarshal(line, &ev); err != nil {
				continue
			}

			if ev.Type == "error" || (len(ev.Error) > 0 && string(ev.Error) != "null") {
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: errors.New(streamErrorMessage(ev.Error))}) {
					return
				}
				continue
			}

			switch ev.Type {
			case "text-start":
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextStart, ID: ev.ID}) {
					return
				}
			case "text-delta":
				if d := firstNonEmpty(ev.Text, ev.Delta); d != "" {
					if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: ev.ID, Delta: d}) {
						return
					}
				}
			case "text-end":
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextEnd, ID: ev.ID}) {
					return
				}
			case "reasoning-start":
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeReasoningStart, ID: ev.ID}) {
					return
				}
			case "reasoning-delta":
				if d := firstNonEmpty(ev.Text, ev.Delta); d != "" {
					if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeReasoningDelta, ID: ev.ID, Delta: d}) {
						return
					}
				}
			case "reasoning-end":
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeReasoningEnd, ID: ev.ID}) {
					return
				}
			case "tool-input-start":
				id := firstNonEmpty(ev.ToolCallID, ev.ID)
				if _, ok := acc[id]; !ok {
					acc[id] = &toolAcc{name: ev.ToolName}
					accOrder = append(accOrder, id)
				}
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputStart, ID: id, ToolCallName: ev.ToolName}) {
					return
				}
			case "tool-input-delta":
				id := firstNonEmpty(ev.ToolCallID, ev.ID)
				d := firstNonEmpty(ev.Delta, ev.Text)
				a, ok := acc[id]
				if !ok {
					a = &toolAcc{name: ev.ToolName}
					acc[id] = a
					accOrder = append(accOrder, id)
				}
				a.input += d
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputDelta, ID: id, Delta: d}) {
					return
				}
			case "tool-input-end":
				id := firstNonEmpty(ev.ToolCallID, ev.ID)
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolInputEnd, ID: id}) {
					return
				}
			case "tool-call":
				id := firstNonEmpty(ev.ToolCallID, ev.ID)
				name := ev.ToolName
				input := toolCallInput(ev)
				if a, ok := acc[id]; ok {
					if name == "" {
						name = a.name
					}
					if input == "" {
						input = a.input
					}
					a.done = true
				}
				if input == "" {
					input = "{}"
				}
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolCall, ID: id, ToolCallName: name, ToolCallInput: input}) {
					return
				}
			case "finish":
				fr := mapFinishReason(firstNonEmpty(ev.FinishReason, ev.RawFinishReason))
				if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, Usage: usageFrom(ev.TotalUsage, ev.Usage), FinishReason: fr}) {
					return
				}
				emittedFinish = true
			case "finish-step":
				part := fantasy.StreamPart{
					Type:         fantasy.StreamPartTypeFinish,
					Usage:        usageFrom(ev.Usage, ev.TotalUsage),
					FinishReason: mapFinishReason(firstNonEmpty(ev.FinishReason, ev.RawFinishReason)),
				}
				lastFinish = &part
			default:
				// start, start-step, provider-metadata, file, source.
			}
		}

		// Flush tool calls that only arrived as input deltas (no tool-call event).
		for _, id := range accOrder {
			a := acc[id]
			if a == nil || a.done || a.name == "" || theTrim(a.input) == "" {
				continue
			}
			if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeToolCall, ID: id, ToolCallName: a.name, ToolCallInput: a.input}) {
				return
			}
		}

		if !emittedFinish && lastFinish != nil {
			yield(*lastFinish)
		}
		if err := scanner.Err(); err != nil {
			yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: err})
		}
	}, nil
}

func (m *languageModel) Generate(ctx context.Context, call fantasy.Call) (*fantasy.Response, error) {
	seq, err := m.Stream(ctx, call)
	if err != nil {
		return nil, err
	}

	var text, reasoning strings.Builder
	var toolCalls []fantasy.ToolCallContent
	seenTools := make(map[string]bool)
	var usage fantasy.Usage
	finish := fantasy.FinishReasonUnknown

	for part := range seq {
		switch part.Type {
		case fantasy.StreamPartTypeTextDelta:
			text.WriteString(part.Delta)
		case fantasy.StreamPartTypeReasoningDelta:
			reasoning.WriteString(part.Delta)
		case fantasy.StreamPartTypeToolCall:
			if part.ID != "" && seenTools[part.ID] {
				continue
			}
			if part.ID != "" {
				seenTools[part.ID] = true
			}
			input := strings.TrimSpace(part.ToolCallInput)
			if input == "" {
				input = "{}"
			}
			toolCalls = append(toolCalls, fantasy.ToolCallContent{
				ToolCallID: part.ID,
				ToolName:   part.ToolCallName,
				Input:      input,
			})
		case fantasy.StreamPartTypeFinish:
			usage = part.Usage
			if part.FinishReason != "" {
				finish = part.FinishReason
			}
		case fantasy.StreamPartTypeError:
			if part.Error != nil {
				return nil, part.Error
			}
		}
	}

	content := make(fantasy.ResponseContent, 0, len(toolCalls)+2)
	if reasoning.Len() > 0 {
		content = append(content, fantasy.ReasoningContent{Text: reasoning.String()})
	}
	if text.Len() > 0 {
		content = append(content, fantasy.TextContent{Text: text.String()})
	}
	for _, tc := range toolCalls {
		content = append(content, tc)
	}

	return &fantasy.Response{
		Content:      content,
		FinishReason: finish,
		Usage:        usage,
	}, nil
}

// --- Event helpers ---

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func theTrim(s string) string { return strings.TrimSpace(s) }

func toolCallInput(ev streamEvent) string {
	raw := ev.Input
	if len(raw) == 0 || string(raw) == "null" {
		raw = ev.Args
	}
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return str
		}
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) == nil {
		return buf.String()
	}
	return s
}

func streamErrorMessage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "commandcode: stream error"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s
	}
	var obj struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Message != "" {
			return obj.Message
		}
		if obj.Code != "" {
			return obj.Code
		}
	}
	return strings.TrimSpace(string(raw))
}

func usageFrom(primary, fallback *wireUsage) fantasy.Usage {
	u := primary
	if u == nil {
		u = fallback
	}
	if u == nil {
		return fantasy.Usage{}
	}
	return fantasy.Usage{
		InputTokens:     u.InputTokens,
		OutputTokens:    u.OutputTokens,
		TotalTokens:     u.TotalTokens,
		ReasoningTokens: u.ReasoningTokens,
		CacheReadTokens: u.CachedInputTokens,
	}
}

func mapFinishReason(raw string) fantasy.FinishReason {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stop", "end_turn", "end-turn":
		return fantasy.FinishReasonStop
	case "length", "max_tokens", "max_output_tokens", "model_context_window_exceeded":
		return fantasy.FinishReasonLength
	case "tool_use", "tool-use", "tool_calls", "tool-calls":
		return fantasy.FinishReasonToolCalls
	case "content_filter", "content-filter", "refusal":
		return fantasy.FinishReasonContentFilter
	case "error":
		return fantasy.FinishReasonError
	case "":
		return fantasy.FinishReasonUnknown
	default:
		return fantasy.FinishReasonOther
	}
}
