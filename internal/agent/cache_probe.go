package agent

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"log/slog"
	"sort"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
)

// Prompt caching only pays when each request starts with the bytes of the
// one before it. A changed tool list, a rewritten system prompt or an edited
// old message silently turns the rest of the request into uncached input,
// and nothing in the usage numbers says why. The cache probe fingerprints
// what is sent on every main-loop model call, finds the first segment that
// differs from the previous call and records it in the turn trace, so
// `atlas eval trace` shows each break, its cause and how much it cost.
//
// Cache markers (provider options on messages and tools) are left out of the
// fingerprint: they move every step by design and are not part of the cached
// content.

// cacheProbe remembers the last request of one session.
type cacheProbe struct {
	mu        sync.Mutex
	model     string
	tools     [32]byte
	toolSigs  []toolSig
	messages  [][32]byte
	sizes     []int
	roles     []fantasy.MessageRole
	parts     [][]partSig
	cacheRead int64
	known     bool
}

// cacheBreak describes where a request stopped matching the previous one.
type cacheBreak struct {
	Reason string
	// Segment names the first differing part (a role and part kind).
	Segment string
	// Index is the first differing message, -1 for tools or model.
	Index int
	// LostBytes approximates the previously cacheable bytes after the break.
	LostBytes int
}

func (a *sessionAgent) cacheProbeFor(sessionID string) *cacheProbe {
	if !a.harnessOptions().CacheReportEnabled() {
		return nil
	}
	probe, _ := a.cacheProbes.LoadOrStore(sessionID, &cacheProbe{})
	return probe.(*cacheProbe)
}

// observe records call and reports how it differs from the previous call.
func (p *cacheProbe) observe(model string, call fantasy.Call) (cacheBreak, bool) {
	if p == nil {
		return cacheBreak{}, false
	}
	tools := toolsFingerprint(call.Tools)
	toolSigs := toolSignatures(call.Tools)
	messages := make([][32]byte, len(call.Prompt))
	sizes := make([]int, len(call.Prompt))
	roles := make([]fantasy.MessageRole, len(call.Prompt))
	parts := make([][]partSig, len(call.Prompt))
	for i, msg := range call.Prompt {
		messages[i], sizes[i] = messageFingerprint(msg)
		roles[i] = msg.Role
		parts[i] = partSigs(msg)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	prevModel, prevTools, prevToolSigs, prevMessages, prevSizes, prevRoles, prevParts, known := p.model, p.tools, p.toolSigs, p.messages, p.sizes, p.roles, p.parts, p.known
	p.model, p.tools, p.toolSigs, p.messages, p.sizes, p.roles, p.parts, p.known = model, tools, toolSigs, messages, sizes, roles, parts, true
	if !known {
		return cacheBreak{}, false
	}
	total := 0
	for _, n := range prevSizes {
		total += n
	}
	switch {
	case prevModel != model:
		return cacheBreak{Reason: "model_changed", Segment: model, Index: -1, LostBytes: total}, true
	case prevTools != tools:
		return cacheBreak{Reason: "tools_changed", Segment: "tools " + toolDifference(prevToolSigs, toolSigs), Index: -1, LostBytes: total}, true
	}
	for i := range min(len(prevMessages), len(messages)) {
		if prevMessages[i] == messages[i] {
			continue
		}
		lost := 0
		for _, n := range prevSizes[i:] {
			lost += n
		}
		reason := "history_rewritten"
		switch {
		case i < leadingSystem(roles):
			reason = "system_changed"
		case onlyRuntimeContext(prevRoles[i:]):
			// Runtime context (work state, outcomes, budget) is appended as
			// trailing system messages and replaced every step by design;
			// the history before it still matched.
			reason = "dynamic_tail"
		}
		segment := messageSegment(call.Prompt[i])
		if reason == "history_rewritten" && prevRoles[i] == roles[i] {
			segment += " " + partDifference(prevParts[i], parts[i])
		}
		return cacheBreak{Reason: reason, Segment: segment, Index: i, LostBytes: lost}, true
	}
	if len(messages) < len(prevMessages) {
		lost := 0
		for _, n := range prevSizes[len(messages):] {
			lost += n
		}
		return cacheBreak{Reason: "history_shortened", Segment: "compaction", Index: len(messages), LostBytes: lost}, true
	}
	return cacheBreak{}, false
}

// settle records the cache tokens a call read and reports a miss the
// request itself does not explain: the provider evicted or never kept the
// prefix (TTL, routing to another replica, a prefix below its minimum).
func (p *cacheProbe) settle(cacheRead int64, explained bool) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	previous := p.cacheRead
	p.cacheRead = cacheRead
	return !explained && previous > 0 && cacheRead == 0
}

func recordCacheBreak(trace *turnTrace, sessionID string, b cacheBreak) {
	trace.record(harnessmetrics.TraceEvent{Kind: "cache_break", Name: b.Segment, Reason: b.Reason, Bytes: b.LostBytes, Estimated: true})
	slog.Debug("Prompt cache prefix changed", "session_id", sessionID, "reason", b.Reason, "segment", b.Segment, "message", b.Index, "lost_bytes", b.LostBytes)
}

func toolsFingerprint(tools []fantasy.Tool) [32]byte {
	h := sha256.New()
	for _, tool := range tools {
		switch t := tool.(type) {
		case fantasy.FunctionTool:
			writeField(h, t.Name)
			writeField(h, t.Description)
			writeJSON(h, t.InputSchema)
		default:
			writeField(h, tool.GetName())
			writeField(h, string(tool.GetType()))
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

// toolSig fingerprints one tool definition, so a changed list can say which
// tool changed and how.
type toolSig struct {
	name        string
	description [8]byte
	schema      [8]byte
}

func toolSignatures(tools []fantasy.Tool) []toolSig {
	out := make([]toolSig, 0, len(tools))
	for _, tool := range tools {
		sig := toolSig{name: tool.GetName()}
		if t, ok := tool.(fantasy.FunctionTool); ok {
			sum := sha256.Sum256([]byte(t.Description))
			copy(sig.description[:], sum[:8])
			data, _ := json.Marshal(t.InputSchema)
			sum = sha256.Sum256(data)
			copy(sig.schema[:], sum[:8])
		}
		out = append(out, sig)
	}
	return out
}

// toolDifference names the first tool that differs between two lists: one
// added or removed, a changed description or schema, or a new order.
func toolDifference(prev, next []toolSig) string {
	names := func(sigs []toolSig) map[string]bool {
		out := make(map[string]bool, len(sigs))
		for _, sig := range sigs {
			out[sig.name] = true
		}
		return out
	}
	before, after := names(prev), names(next)
	for _, sig := range next {
		if !before[sig.name] {
			return "+" + sig.name
		}
	}
	for _, sig := range prev {
		if !after[sig.name] {
			return "-" + sig.name
		}
	}
	for i := range min(len(prev), len(next)) {
		switch {
		case prev[i].name != next[i].name:
			return "order at " + next[i].name
		case prev[i].description != next[i].description:
			return next[i].name + " description"
		case prev[i].schema != next[i].schema:
			return next[i].name + " schema"
		}
	}
	return "metadata"
}

// messageFingerprint hashes what a provider caches of msg and returns an
// approximate byte size for the cost of losing it.
func messageFingerprint(msg fantasy.Message) ([32]byte, int) {
	h := sha256.New()
	size := 0
	writeField(h, string(msg.Role))
	for _, part := range msg.Content {
		writeField(h, string(part.GetType()))
		switch p := part.(type) {
		case fantasy.TextPart:
			writeField(h, p.Text)
			size += len(p.Text)
		case fantasy.ReasoningPart:
			writeField(h, p.Text)
			// Signatures are replayed content, not cache markers.
			writeJSON(h, p.ProviderOptions)
			size += len(p.Text)
		case fantasy.ToolCallPart:
			writeField(h, p.ToolCallID)
			writeField(h, p.ToolName)
			writeField(h, p.Input)
			size += len(p.Input)
		case fantasy.ToolResultPart:
			writeField(h, p.ToolCallID)
			data, _ := json.Marshal(p.Output)
			writeField(h, string(data))
			size += len(data)
		case fantasy.FilePart:
			writeField(h, p.Filename)
			writeField(h, p.MediaType)
			sum := sha256.Sum256(p.Data)
			h.Write(sum[:])
			size += len(p.Data)
		default:
			data, _ := json.Marshal(part)
			writeField(h, string(data))
			size += len(data)
		}
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, size
}

func messageSegment(msg fantasy.Message) string {
	kinds := map[string]bool{}
	for _, part := range msg.Content {
		kinds[string(part.GetType())] = true
	}
	names := make([]string, 0, len(kinds))
	for k := range kinds {
		names = append(names, k)
	}
	sort.Strings(names)
	segment := string(msg.Role)
	for i, k := range names {
		if i == 0 {
			segment += ":"
		} else {
			segment += ","
		}
		segment += k
	}
	return segment
}

func writeField(h hash.Hash, s string) {
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(s)))
	h.Write(n[:])
	h.Write([]byte(s))
}

func writeJSON(h hash.Hash, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	writeField(h, string(data))
}

func leadingSystem(roles []fantasy.MessageRole) int {
	n := 0
	for n < len(roles) && roles[n] == fantasy.MessageRoleSystem {
		n++
	}
	return n
}

func onlyRuntimeContext(roles []fantasy.MessageRole) bool {
	for _, role := range roles {
		if role != fantasy.MessageRoleSystem {
			return false
		}
	}
	return len(roles) > 0
}

// partSig fingerprints one message part, keeping its content apart from the
// provider metadata riding on it, so a break can say which of them changed.
type partSig struct {
	kind          string
	content, opts [8]byte
}

func partSigs(msg fantasy.Message) []partSig {
	out := make([]partSig, 0, len(msg.Content))
	for _, part := range msg.Content {
		sig := partSig{kind: string(part.GetType())}
		var content any = part
		switch p := part.(type) {
		case fantasy.TextPart:
			content = p.Text
		case fantasy.ReasoningPart:
			content = p.Text
		case fantasy.ToolCallPart:
			content = [3]string{p.ToolCallID, p.ToolName, p.Input}
		case fantasy.ToolResultPart:
			content = [2]any{p.ToolCallID, p.Output}
		case fantasy.FilePart:
			content = [3]any{p.Filename, p.MediaType, sha256.Sum256(p.Data)}
		}
		data, _ := json.Marshal(content)
		sum := sha256.Sum256(data)
		copy(sig.content[:], sum[:8])
		opts, _ := json.Marshal(part.Options())
		sum = sha256.Sum256(opts)
		copy(sig.opts[:], sum[:8])
		out = append(out, sig)
	}
	return out
}

// partDifference names the first part of a message that changed and how:
// its content, its provider metadata (signatures), or the part list itself.
func partDifference(prev, next []partSig) string {
	for j := range min(len(prev), len(next)) {
		switch {
		case prev[j].kind != next[j].kind:
			return fmt.Sprintf("part %d kind %s->%s", j, prev[j].kind, next[j].kind)
		case prev[j].content != next[j].content:
			return fmt.Sprintf("part %d %s content", j, next[j].kind)
		case prev[j].opts != next[j].opts:
			return fmt.Sprintf("part %d %s metadata", j, next[j].kind)
		}
	}
	if len(prev) != len(next) {
		return fmt.Sprintf("parts %d->%d", len(prev), len(next))
	}
	return "message metadata"
}
