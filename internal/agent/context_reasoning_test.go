package agent

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

type namedModel struct {
	fantasy.LanguageModel
	provider, model string
}

func (m namedModel) Provider() string { return m.provider }
func (m namedModel) Model() string    { return m.model }

func TestReasoningMaskOnlyWhereTextIsUnsigned(t *testing.T) {
	t.Parallel()
	cases := []struct {
		provider, model string
		ok              bool
		placeholder     string
	}{
		{"antigravity", "gemini-4-hydrogen", true, ""},
		{"antigravity", "claude-opus-5-5", false, ""},
		{"openai-compat", "kimi-k3", true, reasoningPlaceholder},
		{"openrouter", "anthropic/claude-sonnet-5-5", false, ""},
		{"openrouter", "google/gemini-4-pro", true, reasoningPlaceholder},
		{"anthropic", "claude-haiku-5-5", false, ""},
		{"claude", "claude-haiku-5-5", false, ""},
		{"google", "gemini-4-pro", false, ""},
	}
	for _, c := range cases {
		placeholder, ok := reasoningMaskFor(Model{Model: namedModel{provider: c.provider, model: c.model}})
		require.Equal(t, c.ok, ok, c.provider+"/"+c.model)
		require.Equal(t, c.placeholder, placeholder, c.provider+"/"+c.model)
	}
	_, ok := reasoningMaskFor(Model{})
	require.False(t, ok)
}

func reasoningSession(steps int) []fantasy.Message {
	msgs := []fantasy.Message{fantasy.NewUserMessage("build it")}
	for i := range steps {
		id := fmt.Sprintf("c%d", i)
		msgs = append(msgs,
			fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
				fantasy.ReasoningPart{Text: strings.Repeat("thinking ", 100), ProviderOptions: fantasy.ProviderOptions{}},
				fantasy.ToolCallPart{ToolCallID: id, ToolName: "view", Input: `{"file_path":"a.go"}`},
			}},
			fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
				fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: "ok"}},
			}},
		)
	}
	return msgs
}

func TestMaskStaleReasoningFollowsTheToolResultBoundary(t *testing.T) {
	t.Parallel()
	msgs := reasoningSession(25)
	out, n, saved := maskStaleReasoning(msgs, 10, reasoningPlaceholder)
	// 25 results, 10 kept, batches of 10: the first 10 results are masked,
	// so the reasoning before result 11 is cut.
	require.Equal(t, 10, n)
	require.Positive(t, saved)
	first, _ := reasoningPart(out[1].Content[0])
	require.Equal(t, reasoningPlaceholder, first.Text)
	kept, _ := reasoningPart(out[len(out)-2].Content[0])
	require.NotEqual(t, reasoningPlaceholder, kept.Text)
	original, _ := reasoningPart(msgs[1].Content[0])
	require.NotEqual(t, reasoningPlaceholder, original.Text, "the caller's history is not changed")

	// One more step inside the same batch keeps the masked prefix identical.
	again, _, _ := maskStaleReasoning(reasoningSession(26), 10, reasoningPlaceholder)
	for i := range 20 {
		require.Equal(t, out[i], again[i])
	}

	short, n, _ := maskStaleReasoning(reasoningSession(15), 10, reasoningPlaceholder)
	require.Zero(t, n)
	require.Equal(t, reasoningSession(15), short)
}

func pngBase64(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 0x80, 0xff})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestDownscaleOlderScreenshotsKeepsTheNewest(t *testing.T) {
	t.Parallel()
	shot := func(id, data string) []fantasy.Message {
		return []fantasy.Message{
			{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolCallID: id, ToolName: "browser", Input: `{"action":"screenshot"}`}}},
			{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentMedia{Data: data, MediaType: "image/png"}}}},
		}
	}
	big, small := pngBase64(t, 1280, 720), pngBase64(t, 400, 300)
	msgs := append(append(append([]fantasy.Message{}, shot("a", big)...), shot("b", small)...), shot("c", big)...)

	out, n, saved := downscaleOlderScreenshots(msgs, len(msgs))
	require.Equal(t, 1, n, "only the older large capture shrinks; small ones and the newest stay")
	require.Positive(t, saved)
	reduced, _ := mediaOutput(out[1].Content[0].(fantasy.ToolResultPart).Output)
	require.Contains(t, []string{"image/jpeg", "image/png"}, reduced.MediaType)
	require.Contains(t, reduced.Text, "Reduced 768x432 copy")
	raw, err := base64.StdEncoding.DecodeString(reduced.Data)
	require.NoError(t, err)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, 768, cfg.Width)

	newest, _ := mediaOutput(out[5].Content[0].(fantasy.ToolResultPart).Output)
	require.Equal(t, big, newest.Data)
	original, _ := mediaOutput(msgs[1].Content[0].(fantasy.ToolResultPart).Output)
	require.Equal(t, big, original.Data, "the caller's history is not changed")

	again, _, _ := downscaleOlderScreenshots(msgs, len(msgs))
	require.Equal(t, out[1], again[1], "the same capture always reduces to the same bytes")
}

func TestCacheAnchorKeepsThePreviousAnchorForTheMoveStep(t *testing.T) {
	t.Parallel()
	a := &sessionAgent{}
	require.Empty(t, a.cacheAnchor("s", ""))
	require.Equal(t, "c9", a.cacheAnchor("s", "c9"))
	require.Equal(t, "c9", a.cacheAnchor("s", "c9"))
	// The settled region grew: the old anchor's prefix is the cached one.
	require.Equal(t, "c9", a.cacheAnchor("s", "c19"))
	require.Equal(t, "c19", a.cacheAnchor("s", "c19"))
}

func TestHistoryBreakpointsSkipTrailingRuntimeContext(t *testing.T) {
	t.Parallel()
	opts := fantasy.ProviderOptions{"x": nil}
	marked := func(msgs []fantasy.Message) []int {
		var out []int
		for i, m := range msgs {
			if m.ProviderOptions != nil {
				out = append(out, i)
			}
		}
		return out
	}
	// reasoningSession(3): user, then (assistant, tool) x3 = indexes 0..6.
	msgs := append(reasoningSession(3), fantasy.NewSystemMessage("<atlas_runtime_outcomes>"))
	placeHistoryBreakpoints(msgs, "c1", opts)
	require.Equal(t, []int{4, 6}, marked(msgs), "the last conversation message and the anchor, never the runtime block")

	msgs = append(reasoningSession(3), fantasy.NewSystemMessage("<atlas_runtime_outcomes>"))
	placeHistoryBreakpoints(msgs, "", opts)
	require.Equal(t, []int{5, 6}, marked(msgs), "without an anchor the two last conversation messages")

	msgs = append(reasoningSession(3), fantasy.NewSystemMessage("tail"))
	placeHistoryBreakpoints(msgs, "c2", opts)
	require.Equal(t, []int{5, 6}, marked(msgs), "an anchor on the last message falls back to the one before")
}

func TestMaskingMovesOneBoundaryForResultsAndCalls(t *testing.T) {
	t.Parallel()
	msgs := []fantasy.Message{fantasy.NewUserMessage("go")}
	for i := range 25 {
		id := fmt.Sprintf("c%d", i)
		msgs = append(msgs,
			fantasy.Message{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{
				fantasy.ToolCallPart{ToolCallID: id, ToolName: "write", Input: fmt.Sprintf(`{"file_path":"f%d","content":%q}`, i, strings.Repeat("x", 2000))},
			}},
			fantasy.Message{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{
				fantasy.ToolResultPart{ToolCallID: id, Output: fantasy.ToolResultOutputContentText{Text: "ok"}},
			}},
		)
	}
	out, report := maskStaleObservations(msgs, 10, 2)
	require.Equal(t, 10, report.Inputs, "calls are masked up to the same boundary as results")
	require.Equal(t, 21, report.Settled)
	require.Equal(t, "c9", report.AnchorCallID)
	for i := report.Settled; i < len(msgs); i++ {
		require.Equal(t, msgs[i], out[i], "nothing after the settled region changes")
	}
}
