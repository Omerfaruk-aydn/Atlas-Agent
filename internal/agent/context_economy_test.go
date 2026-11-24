package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func economyRound(id, tool, input string, output fantasy.ToolResultOutputContent) []fantasy.Message {
	return []fantasy.Message{
		{Role: fantasy.MessageRoleAssistant, Content: []fantasy.MessagePart{fantasy.ToolCallPart{ToolCallID: id, ToolName: tool, Input: input}}},
		{Role: fantasy.MessageRoleTool, Content: []fantasy.MessagePart{fantasy.ToolResultPart{ToolCallID: id, Output: output}}},
	}
}

func TestMaskStaleObservationsMasksOldBatchesOnly(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("line of file content\n", 400)
	var msgs []fantasy.Message
	for i := range 25 {
		msgs = append(msgs, economyRound(fmt.Sprint(i), "view", `{"file_path":"a.go"}`, fantasy.ToolResultOutputContentText{Text: big})...)
	}
	out, report := maskStaleObservations(msgs, 10, 2)
	// 25 results, 10 kept: the boundary moves in batches of 10, so 10 are masked.
	require.Equal(t, 10, report.Text)
	first, _ := toolResultPart(out[1].Content[0])
	text, _ := toolResultText(first.Output)
	require.Contains(t, text, "[Masked:")
	require.Contains(t, text, `view {"file_path":"a.go"}`)
	last, _ := toolResultPart(out[len(out)-1].Content[0])
	text, _ = toolResultText(last.Output)
	require.Equal(t, big, text)
	// The input is never modified.
	orig, _ := toolResultPart(msgs[1].Content[0])
	text, _ = toolResultText(orig.Output)
	require.Equal(t, big, text)

	// One more round does not move the boundary: the prefix stays identical.
	more := append(msgs, economyRound("x", "view", `{}`, fantasy.ToolResultOutputContentText{Text: big})...)
	_, again := maskStaleObservations(more, 10, 2)
	require.Equal(t, 10, again.Text)
}

func TestMaskStaleObservationsKeepsIrreproducibleResults(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("x", 5000)
	var msgs []fantasy.Message
	msgs = append(msgs, economyRound("a", "agent", `{}`, fantasy.ToolResultOutputContentText{Text: big})...)
	msgs = append(msgs, economyRound("s", "view", `{"file_path":"skills/x/SKILL.md"}`, fantasy.ToolResultOutputContentText{Text: big})...)
	for i := range 4 {
		msgs = append(msgs, economyRound(fmt.Sprint(i), "grep", `{}`, fantasy.ToolResultOutputContentText{Text: "small"})...)
	}
	_, report := maskStaleObservations(msgs, 2, 2)
	require.Zero(t, report.Text)
}

func TestMaskStaleObservationsImages(t *testing.T) {
	t.Parallel()
	var msgs []fantasy.Message
	for i := range 7 {
		msgs = append(msgs, economyRound(fmt.Sprint(i), "browser", `{"action":"screenshot"}`, fantasy.ToolResultOutputContentMedia{Data: fmt.Sprint("img", i), MediaType: "image/png"})...)
	}
	// A repeat of the newest frame becomes a note.
	msgs = append(msgs, economyRound("r", "browser", `{"action":"screenshot"}`, fantasy.ToolResultOutputContentMedia{Data: "img6", MediaType: "image/png"})...)
	out, report := maskStaleObservations(msgs, 100, 2)
	require.Equal(t, 5, report.Images) // 4 aged out in one batch, 1 repeat.
	last, _ := toolResultPart(out[len(out)-1].Content[0])
	text, _ := toolResultText(last.Output)
	require.Contains(t, text, "pixel-identical")
	kept, _ := toolResultPart(out[len(out)-3].Content[0])
	_, isMedia := mediaOutput(kept.Output)
	require.True(t, isMedia)
}

func TestReadOnlyRun(t *testing.T) {
	t.Parallel()
	ok := fantasy.ToolResultOutputContentText{Text: "ok"}
	msgs := []fantasy.Message{fantasy.NewUserMessage("go")}
	msgs = append(msgs, economyRound("1", "view", `{}`, ok)...)
	msgs = append(msgs, economyRound("2", "grep", `{}`, ok)...)
	require.Equal(t, 2, readOnlyRun(msgs))
	withEdit := append(msgs, economyRound("3", "edit", `{}`, ok)...)
	require.Zero(t, readOnlyRun(withEdit))
	failed := append(msgs, economyRound("4", "view", `{}`, fantasy.ToolResultOutputContentError{Error: fmt.Errorf("no")})...)
	require.Zero(t, readOnlyRun(failed))
	require.Equal(t, "medium", lowerEffort([]string{"low", "medium", "high"}, "high"))
	require.Empty(t, lowerEffort([]string{"none", "high"}, "high"))
	require.Empty(t, lowerEffort([]string{"low", "high"}, "low"))
}

func TestSignatureBoundAdapters(t *testing.T) {
	t.Parallel()
	require.True(t, signatureBoundAdapter("google"))
	require.True(t, signatureBoundAdapter("antigravity"))
	require.False(t, signatureBoundAdapter("openai"))
	require.False(t, signatureBoundAdapter("anthropic"))
}

func TestActivityMarkCountsEditsAndNewScreenshots(t *testing.T) {
	t.Parallel()
	step := func(tool string, out fantasy.ToolResultOutputContent) fantasy.StepResult {
		return fantasy.StepResult{Response: fantasy.Response{Content: fantasy.ResponseContent{
			fantasy.ToolResultContent{ToolCallID: "c", ToolName: tool, Result: out},
		}}}
	}
	img := func(data string) fantasy.ToolResultOutputContent {
		return fantasy.ToolResultOutputContentMedia{Data: data, MediaType: "image/png"}
	}
	ok := fantasy.ToolResultOutputContentText{Text: "ok"}
	base := []fantasy.StepResult{step("edit", ok), step("browser", img("a"))}
	require.Equal(t, "act:1:1", activityMark(base))
	// The same screenshot again is not new work.
	require.Equal(t, "act:1:1", activityMark(append(base, step("browser", img("a")))))
	// A different screenshot is, and a further edit counts and resets the credit.
	require.Equal(t, "act:1:2", activityMark(append(base, step("browser", img("b")))))
	require.Equal(t, "act:2:0", activityMark(append(base, step("edit", ok))))
	// Failed edits are not progress.
	require.Equal(t, "act:0:0", activityMark([]fantasy.StepResult{step("edit", fantasy.ToolResultOutputContentError{Error: fmt.Errorf("x")})}))
}

func TestMaskStaleObservationsMasksOldFileBodiesInChangeCalls(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("const x = 1;\n", 400)
	ok := fantasy.ToolResultOutputContentText{Text: "wrote"}
	var msgs []fantasy.Message
	// A failed write keeps its content: the model may need it to retry.
	msgs = append(msgs, economyRound("bad", "write", fmt.Sprintf(`{"file_path":"x.js","content":%q}`, body), fantasy.ToolResultOutputContentError{Error: fmt.Errorf("denied")})...)
	for i := range 25 {
		msgs = append(msgs, economyRound(fmt.Sprint("w", i), "write", fmt.Sprintf(`{"file_path":"a%d.js","content":%q}`, i, body), ok)...)
	}
	out, report := maskStaleObservations(msgs, 10, 2)
	// 26 calls, 10 kept: the boundary moves in steps of 10, so the 10 oldest
	// are candidates, and the failed one among them is left alone.
	require.Equal(t, 9, report.Inputs)
	masked, _ := toolCallPart(out[2].Content[0])
	require.Contains(t, masked.Input, `"file_path":"a0.js"`)
	require.Contains(t, masked.Input, "bytes sent in this call")
	require.Less(t, len(masked.Input), 300)
	require.True(t, json.Valid([]byte(masked.Input)))
	failedCall, _ := toolCallPart(out[0].Content[0])
	require.NotContains(t, failedCall.Input, "bytes sent in this call")
	require.Greater(t, len(failedCall.Input), len(body))
	newest, _ := toolCallPart(out[len(out)-2].Content[0])
	require.NotContains(t, newest.Input, "bytes sent in this call")
	require.Greater(t, len(newest.Input), len(body))
	// The caller's messages are untouched.
	orig, _ := toolCallPart(msgs[2].Content[0])
	require.NotContains(t, orig.Input, "bytes sent in this call")
	require.Greater(t, len(orig.Input), len(body))
}
