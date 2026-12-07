package agent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

// Observation masking keeps long sessions from re-sending every old file
// read, log and screenshot on every step. Unlike context_fit, which reduces a
// request only when it is about to overflow the window, masking works on age:
// a tool result older than the most recent keepRecent results keeps its head
// and diagnostic lines, and the rest becomes a marker that names the call so
// the model can repeat it. Persisted history is never changed.
//
// The masked region grows in whole batches rather than one result per step.
// Every step would otherwise rewrite an earlier message and discard the
// provider prompt cache from that point on; with batches the prefix stays
// byte-identical between batch boundaries and caching keeps working.
const (
	// maskMinBytes is the smallest text result worth masking.
	maskMinBytes = 2048
	// maskKeepBytes of a masked text result stay visible.
	maskKeepBytes = 320
	// maskInputBytes bounds the call input quoted in a marker.
	maskInputBytes = 200
	// maskImageBatch is how many screenshots are masked at a time.
	maskImageBatch = 4
	// maskArgMinBytes is the smallest string argument of a finished change
	// worth replacing in the call that sent it.
	maskArgMinBytes = 600
	// subagentMaskMinBytes is the threshold above which stale subagent
	// reports are condensed to a generous summary + recall pointer.
	subagentMaskMinBytes = 12_000
	subagentMaskKeepHead = 1200
)

// inputMaskableTools are the calls whose large string arguments (file
// bodies, replaced text) are already on disk once the call succeeded, so the
// copy kept in the history is pure repetition. Their results stay.
var inputMaskableTools = []string{"write", "edit", "multiedit", "lsp_replace_symbol"}

// unmaskableTools return results that cannot be reproduced by calling the
// tool again (sub-agent reports, answers from the user, delegated research)
// or that carry the session's own plan. They are always sent in full.
var unmaskableTools = []string{
	"agent", "agent_result", "agentic_fetch", "delegate", "debate", "orchestrate",
	"question", "goal", "todos", "memory", "facts", "knowledge", "mailbox",
	"team_read", "submit_review", "vibe", "attempt", "escalate", "skill_manage",
}

// maskReport says what masking changed in one request.
type maskReport struct {
	Text, Images, Inputs  int
	Reasoning, Downscaled int
	SavedBytes            int
	// Settled is how many leading messages masking may have changed; nothing
	// at or after it was touched, and it only moves when a batch boundary
	// does. Every reduction keyed to it changes the request in the same step.
	Settled int
	// AnchorCallID names the tool result that ends the settled region, the
	// stable place for a prompt cache breakpoint.
	AnchorCallID string
}

type resultRef struct {
	msg, part int
}

// maskStaleObservations returns a copy of messages in which tool results
// outside the protected recent window are reduced to markers. keepRecent
// results and keepImages screenshots, counted from the end, stay intact.
func maskStaleObservations(messages []fantasy.Message, keepRecent, keepImages int) ([]fantasy.Message, maskReport) {
	var report maskReport
	if keepRecent <= 0 {
		return messages, report
	}
	calls := map[string]fantasy.ToolCallPart{}
	failed := map[string]bool{}
	var results, images, callRefs []resultRef
	for i, msg := range messages {
		for j, part := range msg.Content {
			if call, ok := toolCallPart(part); ok {
				calls[call.ToolCallID] = call
				callRefs = append(callRefs, resultRef{i, j})
				continue
			}
			if msg.Role != fantasy.MessageRoleTool {
				continue
			}
			result, ok := toolResultPart(part)
			if !ok {
				continue
			}
			results = append(results, resultRef{i, j})
			if _, isErr := result.Output.(fantasy.ToolResultOutputContentError); isErr {
				failed[result.ToolCallID] = true
			}
			if _, isMedia := mediaOutput(result.Output); isMedia {
				images = append(images, resultRef{i, j})
			}
		}
	}
	textCut := batchBoundary(len(results), keepRecent, keepRecent)
	imageCut := batchBoundary(len(images), keepImages, maskImageBatch)
	maskedImage := map[resultRef]bool{}
	for _, ref := range images[:imageCut] {
		maskedImage[ref] = true
	}
	// A capture identical to an earlier one still in the request says only
	// that nothing changed; the later copy becomes a note. Only the newer
	// message changes, so the cached prefix is untouched.
	repeated := map[resultRef]string{}
	seen := map[[32]byte]string{}
	for _, ref := range images[imageCut:] {
		result, _ := toolResultPart(messages[ref.msg].Content[ref.part])
		media, _ := mediaOutput(result.Output)
		sum := sha256.Sum256([]byte(media.Data))
		if first, ok := seen[sum]; ok {
			repeated[ref] = first
			continue
		}
		call, known := calls[result.ToolCallID]
		seen[sum] = callLabel(call, known)
	}
	// Change calls are masked with the results, not in a batch of their own:
	// two independent boundaries would break the prompt cache twice as often.
	textBoundary := 0
	if textCut > 0 {
		textBoundary = results[textCut-1].msg + 1
	}
	callCut := 0
	for callCut < len(callRefs) && callRefs[callCut].msg < textBoundary {
		callCut++
	}
	report.Settled = textBoundary
	if textCut > 0 {
		report.AnchorCallID = resultCallID(messages, results[textCut-1])
	}
	if imageCut > 0 && images[imageCut-1].msg+1 > report.Settled {
		report.Settled = images[imageCut-1].msg + 1
		report.AnchorCallID = resultCallID(messages, images[imageCut-1])
	}
	if textCut == 0 && imageCut == 0 && len(repeated) == 0 {
		return messages, report
	}

	out := slices.Clone(messages)
	cloned := map[int]bool{}
	replace := func(ref resultRef, result fantasy.ToolResultPart) {
		if !cloned[ref.msg] {
			out[ref.msg].Content = slices.Clone(out[ref.msg].Content)
			cloned[ref.msg] = true
		}
		out[ref.msg].Content[ref.part] = result
	}
	for _, ref := range callRefs[:callCut] {
		call, _ := toolCallPart(messages[ref.msg].Content[ref.part])
		if !slices.Contains(inputMaskableTools, call.ToolName) || failed[call.ToolCallID] || len(call.Input) < maskArgMinBytes {
			continue
		}
		masked, ok := maskedArguments(call.Input)
		if !ok {
			continue
		}
		replaceCall(out, cloned, ref, messages[ref.msg].Content[ref.part], masked)
		report.Inputs++
		report.SavedBytes += len(call.Input) - len(masked)
	}
	for n, ref := range results {
		result, _ := toolResultPart(messages[ref.msg].Content[ref.part])
		call, known := calls[result.ToolCallID]
		isSubagentTool := known && isSubagentMaskTool(call.ToolName)
		if known && !isSubagentTool && !maskable(call) {
			continue
		}
		if media, isMedia := mediaOutput(result.Output); isMedia {
			first, isRepeat := repeated[ref]
			if !maskedImage[ref] && !isRepeat {
				continue
			}
			text := strings.TrimSpace(media.Text)
			if text != "" {
				text += "\n"
			}
			if isRepeat {
				text += fmt.Sprintf("[This capture is pixel-identical to the one returned by %s, which is still above: nothing visible changed. The image is not repeated to save context.]", first)
			} else {
				text += fmt.Sprintf("[An earlier %s image from %s was dropped from this request to save context; take a fresh one if you need to see the current state.]", cmpOr(media.MediaType, "image"), callLabel(call, known))
			}
			result.Output = fantasy.ToolResultOutputContentText{Text: text}
			replace(ref, result)
			report.Images++
			report.SavedBytes += len(media.Data)
			continue
		}
		if n >= textCut {
			continue
		}
		text, ok := toolResultText(result.Output)
		if !ok {
			continue
		}
		if isSubagentTool {
			if len(text) < subagentMaskMinBytes {
				continue
			}
			marker := maskedSubagentText(text, callLabel(call, known))
			result.Output = fantasy.ToolResultOutputContentText{Text: marker}
			replace(ref, result)
			report.Text++
			report.SavedBytes += len(text) - len(marker)
			continue
		}
		if len(text) < maskMinBytes {
			continue
		}
		marker := maskedText(text, callLabel(call, known))
		result.Output = fantasy.ToolResultOutputContentText{Text: marker}
		replace(ref, result)
		report.Text++
		report.SavedBytes += len(text) - len(marker)
	}
	return out, report
}

// batchBoundary returns how many of total items, oldest first, are masked
// when keep must stay intact and the boundary moves in steps of batch.
func batchBoundary(total, keep, batch int) int {
	if batch <= 0 {
		batch = 1
	}
	stale := total - keep
	if stale <= 0 {
		return 0
	}
	return stale / batch * batch
}

// maskable reports whether the result of call may be masked.
func maskable(call fantasy.ToolCallPart) bool {
	if slices.Contains(unmaskableTools, call.ToolName) {
		return false
	}
	if call.ToolName == "view" {
		// Skill instructions are loaded with view and must stay in force.
		lower := strings.ToLower(call.Input)
		if strings.Contains(lower, "skill.md") || strings.Contains(call.Input, skills.BuiltinPrefix) {
			return false
		}
	}
	return true
}

// callLabel names a tool call compactly for a marker.
func callLabel(call fantasy.ToolCallPart, known bool) string {
	if !known {
		return "an earlier tool call"
	}
	input := strings.Join(strings.Fields(call.Input), " ")
	var compact map[string]any
	if json.Unmarshal([]byte(call.Input), &compact) == nil {
		// Large content arguments (file bodies, scripts) say nothing useful.
		for key, value := range compact {
			if s, ok := value.(string); ok && len(s) > maskInputBytes/2 {
				compact[key] = fmt.Sprintf("<%d bytes>", len(s))
			}
		}
		// Without HTML escaping, so "<700 bytes>" reads as written.
		var data strings.Builder
		encoder := json.NewEncoder(&data)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(compact); err == nil {
			input = strings.TrimSpace(data.String())
		}
	}
	if len(input) > maskInputBytes {
		input = validPrefix(input, maskInputBytes) + "…"
	}
	return call.ToolName + " " + input
}

// maskedText keeps the start of an output and its diagnostic lines.
func maskedText(text, label string) string {
	head, rest := maskedHead(text)
	return fmt.Sprintf("%s\n[Masked: the remaining %d bytes of this output from %s were left out of this request to save context. Repeat a read-only call if you need them again; never repeat a command that changes state just to see its output.]",
		head, rest, label)
}

// maskedHead returns the start of an output with its diagnostic lines, and
// how many bytes of the output it leaves out.
func maskedHead(text string) (string, int) {
	keep := validPrefix(text, maskKeepBytes)
	var diagnostics strings.Builder
	shown := 0
	for _, line := range strings.Split(text[len(keep):], "\n") {
		lower := strings.ToLower(line)
		if shown < 8 && (strings.Contains(lower, "error") || strings.Contains(lower, "failed") ||
			strings.Contains(lower, "panic") || strings.Contains(lower, "--- fail")) {
			diagnostics.WriteString("\n[diagnostic] " + validPrefix(strings.TrimSpace(line), 240))
			shown++
		}
	}
	return keep + diagnostics.String(), len(text) - len(keep)
}

func toolCallPart(part fantasy.MessagePart) (fantasy.ToolCallPart, bool) {
	switch p := part.(type) {
	case fantasy.ToolCallPart:
		return p, true
	case *fantasy.ToolCallPart:
		if p != nil {
			return *p, true
		}
	}
	return fantasy.ToolCallPart{}, false
}

func mediaOutput(output fantasy.ToolResultOutputContent) (fantasy.ToolResultOutputContentMedia, bool) {
	switch o := output.(type) {
	case fantasy.ToolResultOutputContentMedia:
		return o, true
	case *fantasy.ToolResultOutputContentMedia:
		if o != nil {
			return *o, true
		}
	}
	return fantasy.ToolResultOutputContentMedia{}, false
}

// maskObservations applies the session's masking policy to one step for
// the model that will receive it.
func (a *sessionAgent) maskObservations(sessionID string, messages []fantasy.Message, model Model) ([]fantasy.Message, string, bool) {
	opts := a.harnessOptions()
	if !opts.ObservationMaskingEnabled() {
		return messages, "", false
	}
	if opts.ContextEpochsEnabled() {
		// Condensation replaces batch masking; see context_epoch.go.
		return a.condense(sessionID, messages)
	}
	keep := opts.ObservationRecent()
	masked, report := maskStaleObservations(messages, keep, opts.ScreenshotsKept())
	if opts.ReasoningMaskingEnabled() {
		if placeholder, ok := reasoningMaskFor(model); ok {
			var n, saved int
			masked, n, saved = maskStaleReasoning(masked, keep, placeholder)
			report.Reasoning, report.SavedBytes = n, report.SavedBytes+saved
		}
	}
	if opts.ScreenshotDownscaleEnabled() {
		var n, saved int
		masked, n, saved = downscaleOlderScreenshots(masked, report.Settled)
		report.Downscaled, report.SavedBytes = n, report.SavedBytes+saved
	}
	if report.Text > 0 || report.Images > 0 || report.Inputs > 0 || report.Reasoning > 0 || report.Downscaled > 0 {
		slog.Debug("Masked stale observations", "session_id", sessionID,
			"text_results", report.Text, "images", report.Images, "call_inputs", report.Inputs,
			"reasoning", report.Reasoning, "downscaled", report.Downscaled, "saved_bytes", report.SavedBytes)
	}
	return masked, a.cacheAnchor(sessionID, report.AnchorCallID), false
}

// cacheAnchor picks the tool result that carries the history's prompt cache
// breakpoint. Between batch moves it is the end of the settled region, whose
// prefix never changes. In the step the region grows, the previous anchor
// is kept once: its prefix is still cached, so only the history after it is
// written again instead of everything after the system prompt.
func (a *sessionAgent) cacheAnchor(sessionID, current string) string {
	if current == "" {
		a.cacheAnchors.Delete(sessionID)
		return ""
	}
	previous, _ := a.cacheAnchors.Swap(sessionID, current)
	if id, ok := previous.(string); ok && id != "" && id != current {
		return id
	}
	return current
}

// placeHistoryBreakpoints marks the two history messages that carry prompt
// cache breakpoints: the last conversation message, and the tool result that
// ends the masked region (or, without one, the conversation message before
// the last). Trailing system messages are runtime context that providers
// such as Anthropic move into the system block, so a breakpoint on them
// would leave the history uncached.
func placeHistoryBreakpoints(messages []fantasy.Message, anchor string, options fantasy.ProviderOptions) {
	last := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != fantasy.MessageRoleSystem {
			last = i
			break
		}
	}
	if last < 0 {
		return
	}
	messages[last].ProviderOptions = options
	if at := anchorMessage(messages, anchor); at >= 0 && at != last {
		messages[at].ProviderOptions = options
		return
	}
	for i := last - 1; i >= 0; i-- {
		if messages[i].Role != fantasy.MessageRoleSystem {
			messages[i].ProviderOptions = options
			return
		}
	}
}

// anchorMessage returns the index of the tool message that holds the anchor
// result, or of the last condensed record for condensedAnchor, or -1.
func anchorMessage(messages []fantasy.Message, anchor string) int {
	if anchor == "" {
		return -1
	}
	if anchor == condensedAnchor {
		return lastCondensedRecord(messages)
	}
	for i := range messages {
		if messages[i].Role != fantasy.MessageRoleTool {
			continue
		}
		for _, part := range messages[i].Content {
			if result, ok := toolResultPart(part); ok && result.ToolCallID == anchor {
				return i
			}
		}
	}
	return -1
}

// maskedArguments replaces every long string inside a call's JSON arguments
// with a short note, keeping the structure, short fields and the keys the
// provider needs to read the call back as valid arguments.
func maskedArguments(input string) (string, bool) {
	var args any
	if err := json.Unmarshal([]byte(input), &args); err != nil {
		return "", false
	}
	changed := false
	var walk func(v any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case string:
			if len(t) >= maskArgMinBytes {
				changed = true
				return fmt.Sprintf("[%d bytes sent in this call; they are in the file on disk now. View the file if you need the text again.]", len(t))
			}
		case map[string]any:
			for k, x := range t {
				t[k] = walk(x)
			}
		case []any:
			for i, x := range t {
				t[i] = walk(x)
			}
		}
		return v
	}
	args = walk(args)
	if !changed {
		return "", false
	}
	data, err := json.Marshal(args)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// replaceCall swaps the input of the call at ref in out, which shares its
// message slices with the caller's until a message is first changed.
func replaceCall(out []fantasy.Message, cloned map[int]bool, ref resultRef, original fantasy.MessagePart, input string) {
	if !cloned[ref.msg] {
		out[ref.msg].Content = slices.Clone(out[ref.msg].Content)
		cloned[ref.msg] = true
	}
	switch p := original.(type) {
	case fantasy.ToolCallPart:
		p.Input = input
		out[ref.msg].Content[ref.part] = p
	case *fantasy.ToolCallPart:
		c := *p
		c.Input = input
		out[ref.msg].Content[ref.part] = &c
	}
}

func resultCallID(messages []fantasy.Message, ref resultRef) string {
	result, _ := toolResultPart(messages[ref.msg].Content[ref.part])
	return result.ToolCallID
}

func isSubagentMaskTool(name string) bool {
	switch name {
	case "agent", "delegate", "debate", "orchestrate", "agent_result":
		return true
	default:
		return false
	}
}

func maskedSubagentText(text, label string) string {
	head := safeUTF8Prefix(text, subagentMaskKeepHead)
	rest := len(text) - len(head)
	if rest <= 0 {
		return text
	}
	return fmt.Sprintf("%s\n\n[Older subagent report from %s: %d bytes condensed to save context. Use `recall` if you need the full verbatim report.]", head, label, rest)
}
