package agent

import "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"

// A reply that stops at the model's output limit used to end the turn: the
// provider reports "length", any tool call in the reply is discarded unrun,
// and nothing told the model or the user. A model that tries to write one
// very large file in a single call hits this every time. The turn now
// resumes with an instruction to work in smaller pieces, a bounded number of
// times, so a hopeless loop still ends.

// maxTruncationContinuations bounds how often one request is resumed after
// truncation.
const maxTruncationContinuations = 3

const truncationContinuePrompt = "Your last reply was cut off at the output limit before it finished, so anything it was writing or calling was discarded and did not run. Continue the work without repeating what is already done. Do not emit one huge reply or file in a single call: write a large file in several parts (create it with the first section, then add each next section with write and append set to true), keeping every call well under the output limit."

// truncationContinuation reports whether the finished run should resume
// because its last step hit the output limit, and the prompt to resume with.
// It never overrides a continuation another gate already asked for, and it
// leaves canceled, compacting and stalled runs alone.
func truncationContinuation(result *fantasy.AgentResult, call SessionAgentCall, subAgent, alreadyContinuing, summarizing, stalled, canceled bool) (string, bool) {
	if result == nil || len(result.Steps) == 0 || subAgent || alreadyContinuing || summarizing || stalled || canceled {
		return "", false
	}
	if result.Steps[len(result.Steps)-1].FinishReason != fantasy.FinishReasonLength {
		return "", false
	}
	if call.truncationRounds >= maxTruncationContinuations {
		return "", false
	}
	if reasoningFilledLimit(result.Steps[len(result.Steps)-1]) {
		return truncationThinkingPrompt, true
	}
	return truncationContinuePrompt, true
}

// truncationThinkingPrompt answers a reply whose thinking used up the output
// limit. A model that drafts a whole file in its reasoning hits the limit
// before any tool call starts, and the generic advice to write in parts
// does not reach the cause; measured on Claude Haiku it repeated the same
// 50K-character draft on every resume.
const truncationThinkingPrompt = "Your last reply was cut off at the output limit while you were still thinking: the thinking itself used up the whole limit, so nothing was written or run. Do not draft code or file contents in your thinking. Think only briefly about the next step, then write the code directly with tool calls: create a large file with its first part, then add each next part with write and append set to true, keeping every call well under the output limit."

// reasoningFilledLimit reports whether a truncated step spent its output on
// reasoning rather than on text or tool input.
func reasoningFilledLimit(step fantasy.StepResult) bool {
	reasoning := len(step.Content.ReasoningText())
	other := len(step.Content.Text())
	for _, call := range step.Content.ToolCalls() {
		other += len(call.Input)
	}
	return reasoning > 0 && reasoning > 4*other
}
