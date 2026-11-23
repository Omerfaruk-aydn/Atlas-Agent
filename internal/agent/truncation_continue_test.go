package agent

import (
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func truncatedResult(reason fantasy.FinishReason) *fantasy.AgentResult {
	step := fantasy.StepResult{}
	step.FinishReason = reason
	return &fantasy.AgentResult{Steps: []fantasy.StepResult{step}}
}

func TestTruncationContinuation(t *testing.T) {
	t.Parallel()
	cut := truncatedResult(fantasy.FinishReasonLength)

	prompt, ok := truncationContinuation(cut, SessionAgentCall{}, false, false, false, false, false)
	require.True(t, ok)
	require.Contains(t, prompt, "several parts")

	// A normal finish, another gate's continuation, a sub-agent, compaction,
	// a stall and a cancel all leave the run alone.
	_, ok = truncationContinuation(truncatedResult(fantasy.FinishReasonStop), SessionAgentCall{}, false, false, false, false, false)
	require.False(t, ok)
	for name, args := range map[string][5]bool{
		"sub-agent":   {true, false, false, false, false},
		"continuing":  {false, true, false, false, false},
		"summarizing": {false, false, true, false, false},
		"stalled":     {false, false, false, true, false},
		"canceled":    {false, false, false, false, true},
	} {
		_, ok = truncationContinuation(cut, SessionAgentCall{}, args[0], args[1], args[2], args[3], args[4])
		require.False(t, ok, name)
	}
	_, ok = truncationContinuation(nil, SessionAgentCall{}, false, false, false, false, false)
	require.False(t, ok)

	// The retries are bounded.
	_, ok = truncationContinuation(cut, SessionAgentCall{truncationRounds: maxTruncationContinuations}, false, false, false, false, false)
	require.False(t, ok)
	_, ok = truncationContinuation(cut, SessionAgentCall{truncationRounds: maxTruncationContinuations - 1}, false, false, false, false, false)
	require.True(t, ok)
}

func TestTruncationByThinkingAsksForShortThinking(t *testing.T) {
	t.Parallel()
	step := fantasy.StepResult{}
	step.FinishReason = fantasy.FinishReasonLength
	step.Content = fantasy.ResponseContent{
		fantasy.ReasoningContent{Text: strings.Repeat("drafting the shader ", 2000)},
		fantasy.TextContent{Text: "Writing it now."},
	}
	prompt, ok := truncationContinuation(&fantasy.AgentResult{Steps: []fantasy.StepResult{step}}, SessionAgentCall{}, false, false, false, false, false)
	require.True(t, ok)
	require.Equal(t, truncationThinkingPrompt, prompt)

	// A reply cut off while writing a tool call gets the ordinary advice.
	step.Content = fantasy.ResponseContent{
		fantasy.ReasoningContent{Text: "short plan"},
		fantasy.ToolCallContent{ToolName: "write", Input: strings.Repeat("x", 5000)},
	}
	prompt, _ = truncationContinuation(&fantasy.AgentResult{Steps: []fantasy.StepResult{step}}, SessionAgentCall{}, false, false, false, false, false)
	require.Equal(t, truncationContinuePrompt, prompt)
}
