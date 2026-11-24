package agent

import (
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// Every step sends the whole context again, so a step saved is worth the
// full context in input tokens. Measured on Lighthouse turns, 61 of 80
// steps made a single call, and 24 of them were a lone read: a file view,
// a search or a listing, often three in a row where one step could have
// sent them together. Browser work showed the same pattern with 20 to 34
// steps of one browser action each, although the browser tool runs a
// known sequence of actions as one batch.
//
// The hint is a line in the step's runtime tail, after the cache
// breakpoints: it changes nothing the provider has cached and is not stored
// in the session.

const (
	// batchingStreak is how many steps in a row with one read each start
	// the read hint, and batchingBrowserStreak the same for browser calls.
	batchingStreak        = 3
	batchingBrowserStreak = 4
	// batchingGap is the least number of steps between two hints.
	batchingGap = 12
)

// loneReadTools are the calls that only read, so several of them that do
// not depend on each other can run in one step.
var loneReadTools = []string{
	"view", "grep", "glob", "ls", "job_output", "fetch", tools.RecallToolName,
	tools.CodeMapToolName, "lsp_references", "lsp_definition", "lsp_diagnostics",
}

const (
	batchingReadHint = "<efficiency_hint>Your last steps each made one read-only call. " +
		"Every step sends the whole context again: when several reads, searches or listings " +
		"do not depend on each other's results, request them together as parallel calls in one step.</efficiency_hint>"
	batchingBrowserHint = "<efficiency_hint>Your last steps each made one browser call. " +
		"When the next few actions are known in advance (for example navigate, wait, then screenshot), " +
		"send them as one browser batch call; keep separate steps only where a result decides the next action.</efficiency_hint>"
)

// batchingHint returns the hint for the step after steps, or "". It is a
// pure function of the steps: a hint is due when a streak reaches its
// length, at most once per streak and never within batchingGap steps of
// the previous hint.
func batchingHint(steps []fantasy.StepResult) string {
	reads, browser := 0, 0
	lastHint := -batchingGap
	hint := ""
	for i, step := range steps {
		hint = ""
		name := loneCall(step)
		reads = extendStreak(reads, slices.Contains(loneReadTools, name))
		browser = extendStreak(browser, name == tools.BrowserToolName)
		if i-lastHint < batchingGap {
			continue
		}
		switch {
		case reads == batchingStreak:
			hint, lastHint = batchingReadHint, i
		case browser == batchingBrowserStreak:
			hint, lastHint = batchingBrowserHint, i
		}
	}
	return hint
}

// loneCall returns the tool name when step made exactly one call.
func loneCall(step fantasy.StepResult) string {
	calls := step.Content.ToolCalls()
	if len(calls) != 1 {
		return ""
	}
	return calls[0].ToolName
}

func extendStreak(n int, ok bool) int {
	if ok {
		return n + 1
	}
	return 0
}

// withBatchingHint appends the hint as the last runtime line of a request.
func withBatchingHint(messages []fantasy.Message, hint string) []fantasy.Message {
	if hint == "" {
		return messages
	}
	return append(messages, fantasy.NewSystemMessage(hint))
}
