package agent

import (
	"fmt"
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// A condensation rewrites everything after its new record in any case, so
// it is the one point where the steps it keeps whole can also be reduced
// without losing any cache. In that request, the large outputs of the older
// kept steps, which the model has already read, keep their start and error
// lines and say how to recall the rest. The two most recent steps stay
// whole, and every request until the next condensation reduces the same
// steps.
//
// The model's own calls and thinking are never reduced in place; both were
// measured on Haiku Lighthouse turns and dropped. A file body replaced by a
// note in the model's own write call was imitated: the model sent the note
// itself as the old_string of an edit and wrote placeholder text into its
// file, and in another turn rewrote the whole file six times over its own
// earlier parts. Leaving long Claude thinking out once its step was answered
// made the model plan again from scratch, thinking for 60K to 104K output
// tokens on five steps in a row; output costs five times input, so the turn
// cost three times as much. Both leave the request only when a condensation
// turns their step into a record line.

const (
	// seenKeepSteps is how many of the most recent steps a condensation
	// leaves unreduced.
	seenKeepSteps = 2
	// trimSeenMinBytes is the smallest seen result a condensation reduces
	// in the steps it keeps.
	trimSeenMinBytes = 8192
)

// reduceKeptSteps reduces the steps that the latest condensation kept
// whole, except the seenKeepSteps most recent steps of that request. It is
// a pure function of the messages and the plan.
func reduceKeptSteps(messages []fantasy.Message, plan epochPlan) []fantasy.Message {
	if plan.boundary <= 0 || plan.firedAt > len(messages) {
		return messages
	}
	starts := stepStarts(messages[:plan.firedAt])
	if len(starts) < seenKeepSteps {
		return messages
	}
	end := starts[len(starts)-seenKeepSteps]
	if end <= plan.boundary {
		return messages
	}
	calls := map[string]fantasy.ToolCallPart{}
	for _, msg := range messages[plan.boundary:end] {
		for _, part := range msg.Content {
			if call, ok := toolCallPart(part); ok {
				calls[call.ToolCallID] = call
			}
		}
	}
	var out []fantasy.Message
	cloned := map[int]bool{}
	for i := plan.boundary; i < end; i++ {
		if messages[i].Role != fantasy.MessageRoleTool {
			continue
		}
		for j, part := range messages[i].Content {
			result, ok := toolResultPart(part)
			if !ok || isErrorResult(result) {
				continue
			}
			call, known := calls[result.ToolCallID]
			if !known || !maskable(call) {
				continue
			}
			text, ok := toolResultText(result.Output)
			if !ok || len(text) < trimSeenMinBytes {
				continue
			}
			if out == nil {
				out = slices.Clone(messages)
			}
			if !cloned[i] {
				out[i].Content = slices.Clone(out[i].Content)
				cloned[i] = true
			}
			result.Output = fantasy.ToolResultOutputContentText{Text: seenMarker(text, call.ToolCallID)}
			out[i].Content[j] = result
		}
	}
	if out == nil {
		return messages
	}
	return out
}

// seenMarker keeps the start and the diagnostic lines of a seen result and
// says how to read the rest.
func seenMarker(text, callID string) string {
	head, rest := maskedHead(text)
	return fmt.Sprintf("%s\n[The remaining %d bytes of this output, which you read when it arrived, are left out to save context. Call recall with call_id %s to read them again.]", head, rest, callID)
}
