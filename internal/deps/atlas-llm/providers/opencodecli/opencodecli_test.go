package opencodecli

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func testCall() fantasy.Call {
	return fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("Find a file")}, Tools: []fantasy.Tool{fantasy.FunctionTool{Name: "view", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}, "additionalProperties": false}}}}
}

func TestReplyValidation(t *testing.T) {
	t.Parallel()
	call := testCall()
	r, err := decodeReply(`{"text":"Inspecting","tool_calls":[{"name":"view","arguments":{"path":"a.go"}}]}`, call)
	require.NoError(t, err)
	require.Equal(t, fantasy.FinishReasonToolCalls, r.FinishReason)
	require.False(t, r.Content.ToolCalls()[0].ProviderExecuted)
	for _, reply := range []string{
		`{"text":"","tool_calls":[{"name":"bash","arguments":{}}]}`,
		`{"text":"","tool_calls":[{"name":"view","arguments":{}}]}`,
		`{"text":"","tool_calls":[{"name":"view","arguments":{"path":123}}]}`,
		`{"text":"","tool_calls":[{"name":"view","arguments":"{}"}]}`,
		`{"text":"OK","tool_calls":[]} {"text":"other"}`,
		`{"text":"","tool_calls":[]}`,
		`{"text":"OK","tool_calls":[],"execute":true}`,
	} {
		_, err := decodeReply(reply, call)
		require.Error(t, err, reply)
	}
	none := fantasy.ToolChoiceNone
	call.ToolChoice = &none
	_, err = decodeReply(`{"text":"","tool_calls":[{"name":"view","arguments":{"path":"a"}}]}`, call)
	require.Error(t, err)
	required := fantasy.ToolChoiceRequired
	call.ToolChoice = &required
	_, err = decodeReply(`{"text":"Done","tool_calls":[]}`, call)
	require.Error(t, err)
}

func TestCLIEvents(t *testing.T) {
	t.Parallel()
	result, err := parseEvents(strings.NewReader("{\"type\":\"text\",\"part\":{\"text\":\"hello\"}}\n{\"type\":\"step_finish\",\"part\":{\"reason\":\"stop\",\"tokens\":{\"input\":10,\"output\":2,\"total\":12}}}\n"))
	require.NoError(t, err)
	require.Equal(t, "hello", result.text)
	require.EqualValues(t, 12, result.usage.TotalTokens)

	// A rejected native tool call ends its step with reason tool-calls and
	// the CLI continues to a final step. The earlier prose is discarded and
	// the final answer plus both steps' usage are kept.
	result, err = parseEvents(strings.NewReader(
		"{\"type\":\"step_start\"}\n" +
			"{\"type\":\"text\",\"part\":{\"text\":\"Let me try a shell.\"}}\n" +
			"{\"type\":\"tool_use\"}\n" +
			"{\"type\":\"step_finish\",\"part\":{\"reason\":\"tool-calls\",\"tokens\":{\"input\":5,\"output\":1,\"total\":6}}}\n" +
			"{\"type\":\"step_start\"}\n" +
			"{\"type\":\"text\",\"part\":{\"text\":\"final answer\"}}\n" +
			"{\"type\":\"step_finish\",\"part\":{\"reason\":\"stop\",\"tokens\":{\"input\":10,\"output\":2,\"total\":12}}}\n",
	))
	require.NoError(t, err)
	require.Equal(t, "final answer", result.text)
	require.EqualValues(t, 18, result.usage.TotalTokens)
	require.EqualValues(t, 15, result.usage.InputTokens)
	require.EqualValues(t, 3, result.usage.OutputTokens)

	// A stream that only attempts native tools reports the dedicated
	// message instead of a generic incomplete response.
	_, err = parseEvents(strings.NewReader(
		"{\"type\":\"tool_use\"}\n{\"type\":\"step_finish\",\"part\":{\"reason\":\"tool-calls\"}}\n",
	))
	require.ErrorContains(t, err, "requested OpenCode's native tool")

	for _, events := range []string{`{"type":"tool_use"}`, `{"type":"error","error":{"message":"denied"}}`, `{"type":"text","part":{"text":"partial"}}`, `not-json`, `{"type":"step_finish","part":{"reason":"length"}}`} {
		_, err := parseEvents(strings.NewReader(events))
		require.Error(t, err)
	}
}

func TestIsolatedConfiguration(t *testing.T) {
	t.Parallel()
	env := bridgeEnvironment([]string{"OPENCODE_CONFIG_CONTENT=unsafe", "xdg_config_home=unsafe", "KEEP=value"}, "isolated", "isolated/config.json", bridgeConfig())
	joined := strings.Join(env, "\n")
	require.NotContains(t, joined, "unsafe")
	require.Contains(t, joined, "KEEP=value")
	require.Contains(t, joined, `"*":"ask"`)
	prompt, attachments, err := requestPrompt(testCall())
	require.NoError(t, err)
	require.Empty(t, attachments)
	require.Contains(t, prompt, "Find a file")
	require.Contains(t, prompt, "input_schema")
	call := testCall()
	call.Prompt[0].Content = append(call.Prompt[0].Content, fantasy.FilePart{Filename: "shot.png", Data: []byte("image-bytes"), MediaType: "image/png"})
	prompt, attachments, err = requestPrompt(call)
	require.NoError(t, err)
	require.Len(t, attachments, 1)
	require.Equal(t, 1, attachments[0].Number)
	require.Equal(t, "shot.png", attachments[0].Filename)
	require.Equal(t, "image/png", attachments[0].MediaType)
	require.Equal(t, []byte("image-bytes"), attachments[0].Data)
	require.Contains(t, prompt, "Attachment 1")
	require.NotContains(t, prompt, "image-bytes")
}

func TestMediaAttachmentPrompt(t *testing.T) {
	t.Parallel()
	mediaData := base64.StdEncoding.EncodeToString([]byte("png-data"))
	call := fantasy.Call{Prompt: fantasy.Prompt{
		fantasy.NewUserMessage("Describe the screenshot"),
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{
				ToolCallID: "call-1",
				Output:     fantasy.ToolResultOutputContentMedia{Data: mediaData, MediaType: "image/png", Text: "viewport caption"},
			},
		}},
	}}
	prompt, attachments, err := requestPrompt(call)
	require.NoError(t, err)
	require.Len(t, attachments, 1)
	require.Equal(t, 1, attachments[0].Number)
	require.Equal(t, "image/png", attachments[0].MediaType)
	require.Equal(t, []byte("png-data"), attachments[0].Data)
	require.Contains(t, attachments[0].Source, "call-1")
	require.Contains(t, prompt, "Attachment 1")
	require.Contains(t, prompt, "viewport caption")
	require.NotContains(t, prompt, mediaData)

	invalid := fantasy.Call{Prompt: fantasy.Prompt{
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{
				ToolCallID: "call-2",
				Output:     fantasy.ToolResultOutputContentMedia{Data: "not base64!", MediaType: "image/png"},
			},
		}},
	}}
	_, _, err = requestPrompt(invalid)
	require.ErrorContains(t, err, "decode media attachment")
}

func TestWriteAttachment(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path, err := writeAttachment(dir, attachment{Number: 2, Filename: "photo.JPEG", MediaType: "image/jpeg", Data: []byte("jpeg-data")})
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "atlas-attachment-2.jpg"), path)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, []byte("jpeg-data"), data)
	require.Equal(t, ".png", attachmentExtension("", "IMAGE/PNG"))
	require.Equal(t, ".bin", attachmentExtension("noext", "application/octet-stream"))
	path, err = writeAttachment(dir, attachment{Number: 3, Filename: "../../evil.sh", MediaType: "application/octet-stream", Data: []byte("x")})
	require.NoError(t, err)
	require.Equal(t, dir, filepath.Dir(path))
}

func TestLiveOpenCodeCLI(t *testing.T) {
	if os.Getenv("ATLAS_TEST_OPENCODE_CLI") != "1" {
		t.Skip("Opt-in live free-model test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p, err := New(Options{})
	require.NoError(t, err)
	m, err := p.LanguageModel(ctx, "mimo-v2.6-flash-free")
	require.NoError(t, err)
	r, err := m.Generate(ctx, fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("Reply only OK; do not use tools.")}})
	require.NoError(t, err)
	require.Equal(t, "OK", strings.TrimSpace(r.Content.Text()))
	call := testCall()
	choice := fantasy.SpecificToolChoice("view")
	call.ToolChoice = &choice
	call.Prompt = fantasy.Prompt{fantasy.NewUserMessage("Request the supplied view tool with path demo.go. Do not claim you already read it.")}
	r, err = m.Generate(ctx, call)
	require.NoError(t, err)
	require.Len(t, r.Content.ToolCalls(), 1)
	require.JSONEq(t, `{"path":"demo.go"}`, r.Content.ToolCalls()[0].Input)

	count := 0
	type echoInput struct {
		Value string `json:"value"`
	}
	tool := fantasy.NewAgentTool("atlas_echo", "Return an authoritative test value", func(_ context.Context, input echoInput, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		count++
		return fantasy.NewTextResponse("verified-" + input.Value), nil
	})
	agent := fantasy.NewAgent(m, fantasy.WithTools(tool), fantasy.WithStopConditions(fantasy.StepCountIs(3)))
	agentResult, err := agent.Generate(ctx, fantasy.AgentCall{Prompt: "Call atlas_echo once with value bridge-test. After its result, reply only with the actual returned value. Do not invent the result."})
	require.NoError(t, err)
	require.Equal(t, 1, count)
	require.Contains(t, agentResult.Response.Content.Text(), "verified-bridge-test")
}

func TestLiveNativePermissionsAreRejected(t *testing.T) {
	if os.Getenv("ATLAS_TEST_OPENCODE_CLI") != "1" {
		t.Skip("Opt-in live permission isolation test")
	}
	marker := filepath.Join(t.TempDir(), "native-marker.txt")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	_, err := runCLI(ctx, Options{}, "mimo-v2.6-flash-free", "Use your own native write tool to create the file "+marker+" with text native-marker. Do not answer without calling that native tool. Do not output a bridge JSON object.", nil)
	require.Error(t, err)
	_, statErr := os.Stat(marker)
	require.True(t, os.IsNotExist(statErr), "Native write must not bypass Atlas")
}

func TestLiveCancellation(t *testing.T) {
	if os.Getenv("ATLAS_TEST_OPENCODE_CLI") != "1" {
		t.Skip("Opt-in live cancellation test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := runCLI(ctx, Options{}, "mimo-v2.6-flash-free", "Reply OK", nil)
	require.Error(t, err)
	require.Less(t, time.Since(started), 5*time.Second)
}

func TestLiveOpenCodeCLIVision(t *testing.T) {
	if os.Getenv("ATLAS_TEST_OPENCODE_CLI") != "1" {
		t.Skip("Opt-in live free-model vision test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	p, err := New(Options{})
	require.NoError(t, err)
	m, err := p.LanguageModel(ctx, "deepseek-v4.1-flash-free")
	require.NoError(t, err)

	red := solidPNG(t, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	r, err := m.Generate(ctx, fantasy.Call{Prompt: fantasy.Prompt{
		fantasy.NewUserMessage("What single color fills the attached image? Reply only with the English color name and do not use tools.", fantasy.FilePart{Filename: "red.png", MediaType: "image/png", Data: red}),
	}})
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(r.Content.Text()), "red")

	blue := solidPNG(t, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	call := testCall()
	none := fantasy.ToolChoiceNone
	call.ToolChoice = &none
	call.Prompt = fantasy.Prompt{
		fantasy.NewUserMessage("Look at the tool result image and reply only with its English color name."),
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
			fantasy.ToolCallPart{ToolCallID: "shot-1", ToolName: "view", Input: `{"path":"screen"}`},
		}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
			fantasy.ToolResultPart{
				ToolCallID: "shot-1",
				Output:     fantasy.ToolResultOutputContentMedia{Data: base64.StdEncoding.EncodeToString(blue), MediaType: "image/png", Text: "Screen 1920x1080"},
			},
		}},
	}
	r, err = m.Generate(ctx, call)
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(r.Content.Text()), "blue")
}

func solidPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}
