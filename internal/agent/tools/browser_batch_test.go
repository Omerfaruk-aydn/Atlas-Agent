package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

type batchFakeBrowser struct {
	calls []fantasy.ToolCall
	reply func(action string) fantasy.ToolResponse
}

func (s *batchFakeBrowser) Info() fantasy.ToolInfo {
	return fantasy.ToolInfo{
		Name:       BrowserToolName,
		Parameters: map[string]any{"action": map[string]any{"type": "string", "description": "Browser action."}},
		Required:   []string{"action"},
		Contract:   map[string]any{"action": map[string]any{"type": "string"}},
	}
}

func (s *batchFakeBrowser) Run(_ context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	s.calls = append(s.calls, call)
	var in struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal([]byte(call.Input), &in)
	return s.reply(in.Action), nil
}

func (s *batchFakeBrowser) ProviderOptions() fantasy.ProviderOptions   { return nil }
func (s *batchFakeBrowser) SetProviderOptions(fantasy.ProviderOptions) {}

func batchPNG(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestBrowserBatchRunsStepsAndCombinesCaptures(t *testing.T) {
	t.Parallel()
	shot := batchPNG(t, 1200, 700, color.RGBA{0x30, 0x80, 0xc0, 0xff})
	inner := &batchFakeBrowser{reply: func(action string) fantasy.ToolResponse {
		if action == "screenshot" {
			return fantasy.NewImageResponse(shot, "image/png")
		}
		return fantasy.NewTextResponse(action + " output")
	}}
	tool := WithBrowserBatch(inner)

	info := tool.Info()
	require.Contains(t, info.Parameters, "steps")
	require.Nil(t, info.Contract, "the exact contract no longer matches the advertised fields")

	resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "c1", Name: BrowserToolName, Input: `{"action":"batch","steps":[{"action":"navigate","url":"http://localhost:1"},{"action":"console"},{"action":"screenshot"},{"action":"eval","script":"1"},{"action":"screenshot"}]}`})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Len(t, inner.calls, 5)
	require.Equal(t, "c1#1", inner.calls[0].ID)
	require.Equal(t, "image", resp.Type)
	require.Equal(t, "image/jpeg", resp.MediaType)
	require.Contains(t, resp.Content, "5 of 5 step(s) ran")
	require.Contains(t, resp.Content, "contact sheet of the captures from steps 3, 5")
	require.Contains(t, resp.Content, "[2] console (ok)\nconsole output")

	cfg, _, err := image.DecodeConfig(bytes.NewReader(resp.Data))
	require.NoError(t, err)
	require.LessOrEqual(t, cfg.Width, 2*batchSheetCell+3*batchSheetPad)

	var meta browserBatchMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Equal(t, 5, meta.Ran)
	require.True(t, meta.Steps[2].Image)
}

func TestBrowserBatchStopsAtFirstFailure(t *testing.T) {
	t.Parallel()
	inner := &batchFakeBrowser{reply: func(action string) fantasy.ToolResponse {
		if action == "eval" {
			return fantasy.NewTextErrorResponse("ReferenceError: scene is not defined")
		}
		return fantasy.NewTextResponse("ok")
	}}
	resp, err := WithBrowserBatch(inner).Run(t.Context(), fantasy.ToolCall{ID: "c", Input: `{"action":"batch","steps":[{"action":"console"},{"action":"eval","script":"scene"},{"action":"screenshot"}]}`})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Len(t, inner.calls, 2)
	require.Contains(t, resp.Content, "step 2 failed")
	require.Contains(t, resp.Content, "Not run: steps 3-3")
}

func TestBrowserBatchRefusesUnsafeStepsBeforeRunningAny(t *testing.T) {
	t.Parallel()
	inner := &batchFakeBrowser{reply: func(string) fantasy.ToolResponse { return fantasy.NewTextResponse("ok") }}
	tool := WithBrowserBatch(inner)
	for _, input := range []string{
		`{"action":"batch","steps":[{"action":"console"},{"action":"vault_fill"}]}`,
		`{"action":"batch","steps":[{"action":"batch","steps":[]}]}`,
		`{"action":"batch","steps":[]}`,
		`{"action":"batch","steps":[{"url":"x"}]}`,
		`{"action":"batch","steps":[` + strings.Repeat(`{"action":"console"},`, maxBrowserBatchSteps) + `{"action":"console"}]}`,
	} {
		resp, err := tool.Run(t.Context(), fantasy.ToolCall{ID: "c", Input: input})
		require.NoError(t, err)
		require.True(t, resp.IsError, input)
	}
	require.Empty(t, inner.calls)
}

func TestBrowserBatchPassesOrdinaryCallsThrough(t *testing.T) {
	t.Parallel()
	inner := &batchFakeBrowser{reply: func(string) fantasy.ToolResponse { return fantasy.NewTextResponse("plain") }}
	resp, err := WithBrowserBatch(inner).Run(t.Context(), fantasy.ToolCall{ID: "c", Input: `{"action":"console"}`})
	require.NoError(t, err)
	require.Equal(t, "plain", resp.Content)
	require.Equal(t, []string{"task_plan", "screenshot"}, BrowserCallActions(`{"action":"batch","steps":[{"action":"task_plan"},{"action":"Screenshot"}]}`))
}
