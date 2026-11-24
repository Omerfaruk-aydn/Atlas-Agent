package agent

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// Context epochs replace batch masking when the history should stay small
// without disturbing the prompt cache between planned points. Batch masking
// rewrote an older message every few tool results: on providers without
// explicit cache breakpoints (OpenAI, xAI, Gemini) each rewrite re-sent the
// whole history uncached, 35 times in one measured Grok turn, while the
// history itself kept growing past 150K tokens because reasoning, call
// arguments and small results were never reduced.
//
// With epochs the history is append-only between condensations. When the
// part after the last condensation grows past a size threshold, every step
// except the most recent ones is condensed at once into a compact record:
// the user's messages stay verbatim, each older step becomes one line per
// tool call with its outcome, and reasoning, file bodies and tool output are
// left out. Any condensed output can be brought back with the recall tool,
// which reads it from the stored session. Stored history is never changed.
//
// Where condensations happen is a pure function of the messages: a scan
// over the step starts decides, at every past point, whether the request
// sent then condensed, so each later request reproduces the same record
// byte for byte and keeps the cache until the next condensation.
//
// Records are append-only. Each condensation adds one record for the steps
// it condensed and leaves the earlier records as they were, so the cached
// prefix through the previous record is read again and only the new record
// and the steps after it are written. One growing record would be written
// again in full at every condensation.

const (
	// A condensation keeps the most recent steps whole: as many as fit in
	// half the tail threshold, at least epochMinKeepSteps and at most
	// epochKeepSteps. A fixed count was measured to fail: Haiku wrote 50 KB
	// files in single steps, eight whole steps alone exceeded the budget,
	// the condensation could not shrink the history enough and the context
	// reached 237K tokens before it ran.
	epochKeepSteps    = 8
	epochMinKeepSteps = 2
	// epochCooldownSteps is the least number of steps between two
	// condensations, unless the tail is far over budget.
	epochCooldownSteps = 15
	// epochMinShrink is the least share of the history's size a
	// condensation must remove, so it repays the rewrite it causes.
	epochMinShrink = 0.4
	// epochTailTokens is the size of the uncondensed tail, in estimated
	// tokens, that starts a condensation. Providers with explicit cache
	// breakpoints rewrite only the history after the last breakpoint, so
	// condensing there is cheaper and they can wait a little longer.
	epochTailTokens            = 18_000
	epochTailTokensBreakpoints = 25_000
	// epochImageTokens estimates one image's input tokens.
	epochImageTokens = 1600
	// condensedNoteBytes bounds the assistant text kept for one step and
	// condensedOutcomeBytes the outcome line of one call.
	condensedNoteBytes    = 300
	condensedOutcomeBytes = 160
	// condensedReportBytes keeps more of the results that cannot be
	// reproduced by calling the tool again, such as answers from the user.
	condensedReportBytes = 1500
)

// condensedMarker starts every condensed record, so the record can be found
// again to carry a cache breakpoint.
const condensedMarker = "<condensed_steps"

// epochPlan is where the history is condensed for one request.
type epochPlan struct {
	// boundary is the index of the first message kept whole; messages
	// before it, other than system and user messages, are condensed. Zero
	// means nothing is condensed.
	boundary int
	// boundaries holds the boundary set by every condensation so far, in
	// order; the last one is boundary. Each condensation's steps become a
	// record of their own.
	boundaries []int
	// firedAt is the end of the request that set boundary: the steps
	// between boundary and it were sent whole in that request.
	firedAt int
	// fired is set when this request is the one that moved the boundary.
	fired bool
}

// planEpochs scans the step starts of messages and returns the boundary in
// force for a request made of all of them. tailTokens is the threshold.
func planEpochs(messages []fantasy.Message, tailTokens int) epochPlan {
	starts := stepStarts(messages)
	if len(starts) == 0 {
		return epochPlan{}
	}
	raw := make([]int, len(messages)+1)
	digest := make([]int, len(messages)+1)
	for i, msg := range messages {
		raw[i+1] = raw[i] + messageTokens(msg)
		digest[i+1] = digest[i] + condensedTokens(msg)
	}
	// size of a request ending at end with the boundary at b.
	size := func(b, end int) int { return digest[b] + raw[end] - raw[b] }

	plan := epochPlan{}
	lastFire := -epochCooldownSteps
	// points are the requests in order: one before each step start after
	// the first, and the current one at the end.
	points := append(slices.Clone(starts[1:]), len(messages))
	for n, end := range points {
		// stepsBefore is how many steps the request ending at end holds.
		stepsBefore := n + 1
		tail := raw[end] - raw[plan.boundary]
		if tail < tailTokens {
			continue
		}
		urgent := tail >= 3*tailTokens
		if !urgent && stepsBefore-lastFire < epochCooldownSteps {
			continue
		}
		if stepsBefore <= epochMinKeepSteps {
			continue
		}
		next := keptFrom(starts[:stepsBefore], raw, end, tailTokens/2)
		if next <= plan.boundary {
			continue
		}
		before, after := size(plan.boundary, end), size(next, end)
		if float64(after) > (1-epochMinShrink)*float64(before) {
			continue
		}
		plan.boundary, lastFire = next, stepsBefore
		plan.boundaries = append(plan.boundaries, next)
		plan.firedAt = end
		plan.fired = end == len(messages)
	}
	return plan
}

// keptFrom returns the first message kept whole when the request ending at
// end is condensed: the start of the earliest recent step such that the
// steps from it fit in budget tokens, within the step limits.
func keptFrom(starts, raw []int, end, budget int) int {
	n := len(starts)
	from := starts[n-epochMinKeepSteps]
	for keep := epochMinKeepSteps + 1; keep <= epochKeepSteps && keep < n; keep++ {
		candidate := starts[n-keep]
		if raw[end]-raw[candidate] > budget {
			break
		}
		from = candidate
	}
	return from
}

// stepStarts returns the index of every assistant message that begins a
// step: one that does not follow another assistant message. The history
// before such an index ends with complete tool exchanges, so it can be
// condensed without leaving a call without its result.
func stepStarts(messages []fantasy.Message) []int {
	var out []int
	for i, msg := range messages {
		if msg.Role != fantasy.MessageRoleAssistant {
			continue
		}
		if i > 0 && messages[i-1].Role == fantasy.MessageRoleAssistant {
			continue
		}
		out = append(out, i)
	}
	return out
}

// messageTokens estimates the input tokens of one message as sent.
func messageTokens(msg fantasy.Message) int {
	bytes, images := 0, 0
	for _, part := range msg.Content {
		switch p := part.(type) {
		case fantasy.TextPart:
			bytes += len(p.Text)
		case *fantasy.TextPart:
			bytes += len(p.Text)
		case fantasy.ReasoningPart:
			bytes += len(p.Text) + optionsBytes(p.ProviderOptions)
		case *fantasy.ReasoningPart:
			bytes += len(p.Text) + optionsBytes(p.ProviderOptions)
		case fantasy.FilePart, *fantasy.FilePart:
			images++
		default:
			if call, ok := toolCallPart(part); ok {
				bytes += len(call.Input) + len(call.ToolName)
				continue
			}
			if result, ok := toolResultPart(part); ok {
				if media, isMedia := mediaOutput(result.Output); isMedia {
					images++
					bytes += len(media.Text)
					continue
				}
				if text, ok := toolResultText(result.Output); ok {
					bytes += len(text)
				}
			}
		}
	}
	return bytes/4 + images*epochImageTokens
}

// optionsBytes sizes a part's provider data. Reasoning signatures are
// replayed and billed as input: measured on Claude Haiku, signatures were
// 529 KB of a 134-step turn, twice the size of all text, tool input and
// output together, and leaving them out made the tail look half its size.
func optionsBytes(options fantasy.ProviderOptions) int {
	if len(options) == 0 {
		return 0
	}
	data, err := json.Marshal(options)
	if err != nil {
		return 0
	}
	return len(data)
}

// condensedTokens estimates the tokens msg contributes once condensed.
func condensedTokens(msg fantasy.Message) int {
	switch msg.Role {
	case fantasy.MessageRoleSystem, fantasy.MessageRoleUser:
		return messageTokens(msg)
	}
	return condensedEstimate(msg) / 4
}

// condenseHistory returns messages with everything before the last of
// boundaries that is not a system or user message replaced by condensed
// records. A record ends at every boundary and at every system or user
// message, so the steps of each condensation keep a record of their own.
func condenseHistory(messages []fantasy.Message, boundaries ...int) []fantasy.Message {
	if len(boundaries) == 0 {
		return messages
	}
	boundary := boundaries[len(boundaries)-1]
	if boundary <= 0 || boundary > len(messages) {
		return messages
	}
	results := map[string]fantasy.ToolResultPart{}
	for _, msg := range messages[:boundary] {
		for _, part := range msg.Content {
			if result, ok := toolResultPart(part); ok {
				results[result.ToolCallID] = result
			}
		}
	}
	out := make([]fantasy.Message, 0, len(messages)-boundary+8)
	var run []fantasy.Message
	flush := func() {
		if len(run) > 0 {
			out = append(out, fantasy.NewUserMessage(renderRecord(run, results)))
			run = nil
		}
	}
	for i, msg := range messages[:boundary] {
		if slices.Contains(boundaries, i) {
			flush()
		}
		switch msg.Role {
		case fantasy.MessageRoleSystem, fantasy.MessageRoleUser:
			flush()
			out = append(out, msg)
		case fantasy.MessageRoleAssistant:
			run = append(run, msg)
		}
		// Tool messages are folded into the lines of their calls.
	}
	flush()
	return append(out, messages[boundary:]...)
}

// recordLine is one note or call of a condensed record.
type recordLine struct {
	step    int
	note    string
	label   string
	outcome string
	callID  string
}

// fileChanges counts the successful changes made to one file.
type fileChanges struct {
	path   string
	counts map[string]int
	tools  []string
}

// renderRecord condenses a run of assistant messages into one record. Notes
// and calls keep their order. A call repeated with the same arguments is
// listed once, where it was last made, with its count and latest outcome.
// Successful file changes are summarized per file at the end: their content
// is on disk, so the record says only which files changed and how.
func renderRecord(run []fantasy.Message, results map[string]fantasy.ToolResultPart) string {
	var lines []recordLine
	var files []*fileChanges
	byPath := map[string]*fileChanges{}
	for step, msg := range run {
		if text := stepNote(msg); text != "" {
			lines = append(lines, recordLine{step: step, note: text})
		}
		for _, part := range msg.Content {
			call, ok := toolCallPart(part)
			if !ok {
				continue
			}
			result, found := results[call.ToolCallID]
			if path, change := changedFile(call); change && found && !isErrorResult(result) {
				fc := byPath[path]
				if fc == nil {
					fc = &fileChanges{path: path, counts: map[string]int{}}
					byPath[path] = fc
					files = append(files, fc)
				}
				if fc.counts[call.ToolName] == 0 {
					fc.tools = append(fc.tools, call.ToolName)
				}
				fc.counts[call.ToolName]++
				continue
			}
			line := recordLine{step: step, label: callLabel(call, true), callID: call.ToolCallID, outcome: "no result"}
			if found {
				line.outcome = condensedOutcome(call, result)
			}
			lines = append(lines, line)
		}
	}
	last := map[string]int{}
	total := map[string]int{}
	for i, line := range lines {
		if line.note == "" {
			last[line.label] = i
			total[line.label]++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s steps=\"%d\">\nThe harness condensed these %d earlier steps to save context: reasoning, file bodies and tool output are left out, and each call is listed with its outcome. Work from the files on disk, your notes and the steps after this record. To see a condensed output again, call recall with its call_id.\n", condensedMarker, len(run), len(run))
	noteStep := -1
	for i, line := range lines {
		if line.note != "" {
			b.WriteString("- " + line.note + "\n")
			noteStep = line.step
			continue
		}
		if last[line.label] != i {
			continue
		}
		// Calls of a step with a note are listed under it.
		bullet := "- "
		if line.step == noteStep {
			bullet = "  • "
		}
		text := bullet + line.label
		if n := total[line.label]; n > 1 {
			text += fmt.Sprintf(" (%d times, last shown)", n)
		}
		b.WriteString(text + " → " + line.outcome + " [call_id " + line.callID + "]\n")
	}
	if len(files) > 0 {
		b.WriteString("Files changed in these steps (their current content is on disk):\n")
		for _, fc := range files {
			parts := make([]string, 0, len(fc.tools))
			for _, tool := range fc.tools {
				parts = append(parts, fmt.Sprintf("%s ×%d", tool, fc.counts[tool]))
			}
			b.WriteString("- " + fc.path + ": " + strings.Join(parts, ", ") + "\n")
		}
	}
	b.WriteString("</condensed_steps>")
	return b.String()
}

// stepNote returns the visible text of an assistant message, flattened and
// shortened for a record.
func stepNote(msg fantasy.Message) string {
	var note strings.Builder
	for _, part := range msg.Content {
		switch p := part.(type) {
		case fantasy.TextPart:
			note.WriteString(p.Text)
		case *fantasy.TextPart:
			note.WriteString(p.Text)
		}
	}
	text := strings.Join(strings.Fields(note.String()), " ")
	if len(text) > condensedNoteBytes {
		text = validPrefix(text, condensedNoteBytes) + "…"
	}
	return text
}

// condensedEstimate estimates the record bytes msg contributes before its
// results are known: the note and one line per call with room for an
// outcome. A file change counts as its share of the per-file summary.
func condensedEstimate(msg fantasy.Message) int {
	if msg.Role != fantasy.MessageRoleAssistant {
		return 0
	}
	size := 0
	if text := stepNote(msg); text != "" {
		size += len(text) + 3
	}
	for _, part := range msg.Content {
		call, ok := toolCallPart(part)
		if !ok {
			continue
		}
		if path, change := changedFile(call); change {
			size += len(path)/4 + 12
			continue
		}
		size += len(callLabel(call, true)) + condensedOutcomeBytes/2 + len(call.ToolCallID) + 16
	}
	return size
}

// changedFile returns the file a change call writes, for the calls whose
// arguments are on disk once they succeed.
func changedFile(call fantasy.ToolCallPart) (string, bool) {
	if !slices.Contains(inputMaskableTools, call.ToolName) {
		return "", false
	}
	var args map[string]any
	if json.Unmarshal([]byte(call.Input), &args) != nil {
		return "", false
	}
	for _, key := range []string{"file_path", "path", "file", "filename"} {
		if path, ok := args[key].(string); ok && path != "" {
			return path, true
		}
	}
	return "", false
}

func isErrorResult(result fantasy.ToolResultPart) bool {
	switch result.Output.(type) {
	case fantasy.ToolResultOutputContentError, *fantasy.ToolResultOutputContentError:
		return true
	}
	return false
}

// condensedOutcome summarizes one tool result for the record.
func condensedOutcome(call fantasy.ToolCallPart, result fantasy.ToolResultPart) string {
	if media, ok := mediaOutput(result.Output); ok {
		label := cmpOr(media.MediaType, "image")
		if text := firstLine(media.Text); text != "" {
			return label + "; " + text
		}
		return label
	}
	text, _ := toolResultText(result.Output)
	if failure, failed := result.Output.(fantasy.ToolResultOutputContentError); failed {
		if failure.Error != nil {
			text = failure.Error.Error()
		}
		return "error: " + clipOutcome(firstLine(text), condensedOutcomeBytes)
	}
	if !maskable(call) {
		// Answers from the user, sub-agent reports and plans cannot be
		// recreated by calling again, so more of them stays.
		flat := strings.Join(strings.Fields(text), " ")
		if len(flat) > condensedReportBytes {
			flat = validPrefix(flat, condensedReportBytes) + "…"
		}
		return flat
	}
	if slices.Contains(inputMaskableTools, call.ToolName) {
		return "ok"
	}
	lines := strings.Count(strings.TrimRight(text, "\n"), "\n") + 1
	if strings.TrimSpace(text) == "" {
		return "empty"
	}
	summary := clipOutcome(firstLine(text), condensedOutcomeBytes)
	if lines > 1 {
		summary += fmt.Sprintf(" (%d lines)", lines)
	}
	return summary
}

func firstLine(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

func clipOutcome(line string, limit int) string {
	if len(line) <= limit {
		return line
	}
	return validPrefix(line, limit) + "…"
}

// condense applies context epochs to one step's messages. It returns the
// messages to send, the cache anchor and whether this step condensed.
func (a *sessionAgent) condense(sessionID string, messages []fantasy.Message) ([]fantasy.Message, string, bool) {
	threshold := epochTailTokens
	if len(a.getCacheControlOptions()) > 0 {
		threshold = epochTailTokensBreakpoints
	}
	out, anchor, fired := a.condenseWith(messages, threshold)
	if fired {
		slog.Debug("Condensed older steps", "session_id", sessionID, "messages_before", len(messages), "messages_after", len(out))
	}
	return out, anchor, fired
}

// condenseWith condenses messages at the given tail threshold.
func (a *sessionAgent) condenseWith(messages []fantasy.Message, threshold int) ([]fantasy.Message, string, bool) {
	plan := planEpochs(messages, threshold)
	if plan.boundary == 0 {
		return messages, "", false
	}
	messages = reduceKeptSteps(messages, plan)
	return condenseHistory(messages, plan.boundaries...), condensedAnchor, plan.fired
}

// condensedAnchor asks placeHistoryBreakpoints to put the history's stable
// breakpoint on the last condensed record, whose prefix only changes when
// the history is condensed again.
const condensedAnchor = "\x00condensed"

// lastCondensedRecord returns the index of the last condensed record, or -1.
func lastCondensedRecord(messages []fantasy.Message) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != fantasy.MessageRoleUser {
			continue
		}
		for _, part := range messages[i].Content {
			var text string
			switch p := part.(type) {
			case fantasy.TextPart:
				text = p.Text
			case *fantasy.TextPart:
				text = p.Text
			}
			if strings.HasPrefix(text, condensedMarker) {
				return i
			}
		}
	}
	return -1
}
