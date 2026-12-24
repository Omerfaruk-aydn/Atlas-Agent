package engineering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
)

type ContextEntry struct {
	ParentID        string `json:"parent_id,omitempty"`
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Bytes           int    `json:"bytes"`
	EstimatedTokens int    `json:"estimated_tokens"`
	Fingerprint     string `json:"fingerprint"`
	Excluded        bool   `json:"excluded,omitempty"`
}

// ContextManifest records metadata, never raw prompts, credentials or outputs.
// Estimates include serialized message/schema overhead and exclude image cost.
type ContextManifest struct {
	Truncated       bool   `json:"truncated,omitempty"`
	SessionID       string `json:"session_id"`
	Model           string `json:"model"`
	Step            int    `json:"step"`
	CapturedAt      int64  `json:"captured_at"`
	EstimatedTokens int    `json:"estimated_tokens"`
	// TokenMethod names how EstimatedTokens was computed. It is always an
	// estimate; provider-reported usage is recorded on the session.
	TokenMethod string `json:"token_method,omitempty"`
	// ToolCount and ToolBytes describe the tool definitions advertised in
	// this request; DeferredTools counts authorized tools left out of it.
	ToolCount     int            `json:"tool_count"`
	ToolBytes     int            `json:"tool_bytes"`
	DeferredTools int            `json:"deferred_tools,omitempty"`
	Entries       []ContextEntry `json:"entries"`
}

// ContextTokenMethod is the estimator used for manifest token counts.
const ContextTokenMethod = "estimate:utf8_runes_div_4"

type ContextPreferences struct {
	PinnedPaths     []string `json:"pinned_paths,omitempty"`
	ExcludedResults []string `json:"excluded_results,omitempty"`
}

const maxContextPayloadBytes = 8 << 20

// ContextPayloadSystem is one system-role message sent with the request.
type ContextPayloadSystem struct {
	Role string `json:"role,omitempty"`
	Text string `json:"text"`
}

// ContextPayloadTool is one tool definition advertised with the request.
type ContextPayloadTool struct {
	Name            string          `json:"name"`
	Description     string          `json:"description,omitempty"`
	InputSchema     json.RawMessage `json:"input_schema,omitempty"`
	Bytes           int             `json:"bytes,omitempty"`
	EstimatedTokens int             `json:"estimated_tokens,omitempty"`
}

// ContextPayloadPart is one part of a message as it was actually sent in the
// last request, after observation masking, condensation and reasoning
// filtering. Text holds a bounded copy of the sent content for the Raw context
// dialog; Tokens is the estimate of the full part before any display cap.
type ContextPayloadPart struct {
	Kind       string `json:"kind"`
	Text       string `json:"text,omitempty"`
	Tokens     int    `json:"tokens"`
	Chars      int    `json:"chars,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	IsError    bool   `json:"is_error,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	MediaBytes int    `json:"media_bytes,omitempty"`
	Data       string `json:"data,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// ContextPayloadMessage is one message of the last request's wire inventory.
// Persisted history keeps what the user saw; condensed records and masked
// observations only exist here, so the desktop breakdown prices this
// inventory instead of the full stored conversation.
type ContextPayloadMessage struct {
	Role  string               `json:"role"`
	Parts []ContextPayloadPart `json:"parts"`
}

// ContextPayload is the raw system and tool wire content of the last request
// for a session. It backs the Raw context dialog and the context breakdown;
// the message inventory mirrors the request after condensation and masking so
// the displayed cost matches what the provider was actually sent.
type ContextPayload struct {
	SessionID  string                  `json:"session_id"`
	Model      string                  `json:"model"`
	Step       int                     `json:"step"`
	CapturedAt int64                   `json:"captured_at"`
	Truncated  bool                    `json:"truncated,omitempty"`
	System     []ContextPayloadSystem  `json:"system"`
	Tools      []ContextPayloadTool    `json:"tools"`
	Messages   []ContextPayloadMessage `json:"messages,omitempty"`
	// ToolCallTokens and ToolResultTokens hold the estimated tokens of each
	// tool part actually sent in this request, after masking or elision.
	// Persisted history keeps the full results, so the desktop breakdown uses
	// these to match what the model really received instead of the raw text.
	ToolCallTokens   map[string]int `json:"tool_call_tokens,omitempty"`
	ToolResultTokens map[string]int `json:"tool_result_tokens,omitempty"`
}

func validContextPayload(payload ContextPayload) bool {
	if len(payload.System) > 4096 || len(payload.Tools) > 2048 || len(payload.Messages) > 8192 {
		return false
	}
	parts := 0
	for _, message := range payload.Messages {
		parts += len(message.Parts)
		if parts > 32768 {
			return false
		}
	}
	return true
}

// SaveContextPayload stores the raw system and tool content for a session.
func (s *Store) SaveContextPayload(ctx context.Context, id string, payload ContextPayload) error {
	if !validContextPayload(payload) {
		return fmt.Errorf("context payload exceeds entry bounds")
	}
	release, err := s.WorkflowLock(ctx, "context:"+id)
	if err != nil {
		return err
	}
	defer release()
	record, _, err := s.ReadRecord(ctx, contextNamespace(id), "payload")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(data) > maxContextPayloadBytes {
		return fmt.Errorf("context payload exceeds size limit")
	}
	_, err = s.PutRecordStrict(ctx, contextNamespace(id), "payload", record.Revision, data)
	return err
}

// ReadContextPayload loads the last recorded raw system and tool content.
func (s *Store) ReadContextPayload(ctx context.Context, id string) (ContextPayload, error) {
	var payload ContextPayload
	_, data, err := s.ReadRecord(ctx, contextNamespace(id), "payload")
	if err != nil {
		return payload, err
	}
	if len(data) > maxContextPayloadBytes {
		return payload, fmt.Errorf("context payload exceeds bounds")
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return payload, err
	}
	if !validContextPayload(payload) {
		return payload, fmt.Errorf("context payload exceeds entry bounds")
	}
	return payload, nil
}

func contextNamespace(id string) string { return "model-context-" + Hash(id) }

func (s *Store) ReadContext(ctx context.Context, id string) (ContextManifest, ContextPreferences, error) {
	var manifest ContextManifest
	var prefs ContextPreferences
	for key, target := range map[string]any{"manifest": &manifest, "preferences": &prefs} {
		_, data, err := s.ReadRecord(ctx, contextNamespace(id), key)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return manifest, prefs, err
		}
		if err = json.Unmarshal(data, target); err != nil {
			return manifest, prefs, err
		}
	}
	if len(prefs.PinnedPaths) > 16 || len(prefs.ExcludedResults) > 128 || len(manifest.Entries) > 2048 {
		return manifest, prefs, fmt.Errorf("context record exceeds bounds")
	}
	return manifest, prefs, nil
}

func (s *Store) SaveContextManifest(ctx context.Context, id string, manifest ContextManifest) error {
	if len(manifest.Entries) > 2048 {
		return fmt.Errorf("context manifest exceeds 2048 entries")
	}
	release, err := s.WorkflowLock(ctx, "context:"+id)
	if err != nil {
		return err
	}
	defer release()
	record, _, err := s.ReadRecord(ctx, contextNamespace(id), "manifest")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	_, err = s.PutRecordStrict(ctx, contextNamespace(id), "manifest", record.Revision, data)
	return err
}

func (s *Store) ContextControl(ctx context.Context, root, id, action, value string) error {
	if value == "" || len(value) > 512 {
		return fmt.Errorf("context control requires a bounded path or tool result ID")
	}
	release, err := s.WorkflowLock(ctx, "context:"+id)
	if err != nil {
		return err
	}
	defer release()
	manifest, prefs, err := s.ReadContext(ctx, id)
	if err != nil {
		return err
	}
	switch action {
	case "context_pin":
		if _, err := ReadProjectEvidence(ctx, root, value); err != nil {
			return err
		}
		if !slices.Contains(prefs.PinnedPaths, value) {
			prefs.PinnedPaths = append(prefs.PinnedPaths, value)
		}
	case "context_unpin":
		prefs.PinnedPaths = slices.DeleteFunc(prefs.PinnedPaths, func(v string) bool { return v == value })
	case "context_exclude":
		found := false
		for _, entry := range manifest.Entries {
			if entry.Kind == "tool-result" && entry.ID == value {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("only an observed tool result can be excluded; mandatory rules and user messages remain intact")
		}
		if !slices.Contains(prefs.ExcludedResults, value) {
			prefs.ExcludedResults = append(prefs.ExcludedResults, value)
		}
	case "context_include":
		prefs.ExcludedResults = slices.DeleteFunc(prefs.ExcludedResults, func(v string) bool { return v == value })
	default:
		return fmt.Errorf("unknown context control")
	}
	if len(prefs.PinnedPaths) > 16 || len(prefs.ExcludedResults) > 128 {
		return fmt.Errorf("context selection limit reached (16 files, 128 tool results)")
	}
	record, _, err := s.ReadRecord(ctx, contextNamespace(id), "preferences")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	_, err = s.PutRecordStrict(ctx, contextNamespace(id), "preferences", record.Revision, data)
	return err
}

// ContextComponent is the size of one kind of request content.
type ContextComponent struct {
	Kind            string `json:"kind"`
	Count           int    `json:"count"`
	Bytes           int    `json:"bytes"`
	EstimatedTokens int    `json:"estimated_tokens"`
}

// ContextSummary is a content-free breakdown of a recorded request.
type ContextSummary struct {
	SessionID       string             `json:"session_id"`
	Model           string             `json:"model"`
	Step            int                `json:"step"`
	TokenMethod     string             `json:"token_method"`
	Exact           bool               `json:"exact"`
	EstimatedTokens int                `json:"estimated_tokens"`
	ToolCount       int                `json:"tool_count"`
	ToolBytes       int                `json:"tool_bytes"`
	DeferredTools   int                `json:"deferred_tools"`
	Components      []ContextComponent `json:"components"`
	LargestTools    []ContextComponent `json:"largest_tools"`
}

// SummarizeContext groups manifest entries by kind. Instruction sources are
// nested inside system messages and are reported separately without being
// added to the system total twice.
func SummarizeContext(m ContextManifest) ContextSummary {
	out := ContextSummary{
		SessionID: m.SessionID, Model: m.Model, Step: m.Step,
		TokenMethod: m.TokenMethod, EstimatedTokens: m.EstimatedTokens,
		ToolCount: m.ToolCount, ToolBytes: m.ToolBytes, DeferredTools: m.DeferredTools,
	}
	if out.TokenMethod == "" {
		out.TokenMethod = ContextTokenMethod
	}
	byKind := map[string]*ContextComponent{}
	for _, entry := range m.Entries {
		if entry.Excluded {
			continue
		}
		component := byKind[entry.Kind]
		if component == nil {
			component = &ContextComponent{Kind: entry.Kind}
			byKind[entry.Kind] = component
		}
		component.Count++
		component.Bytes += entry.Bytes
		component.EstimatedTokens += entry.EstimatedTokens
		if entry.Kind == "tool-schema" {
			out.LargestTools = append(out.LargestTools, ContextComponent{Kind: entry.Name, Count: 1, Bytes: entry.Bytes, EstimatedTokens: entry.EstimatedTokens})
		}
	}
	for _, component := range byKind {
		out.Components = append(out.Components, *component)
	}
	slices.SortFunc(out.Components, func(a, b ContextComponent) int { return b.Bytes - a.Bytes })
	slices.SortFunc(out.LargestTools, func(a, b ContextComponent) int { return b.Bytes - a.Bytes })
	out.LargestTools = out.LargestTools[:min(len(out.LargestTools), 10)]
	return out
}
