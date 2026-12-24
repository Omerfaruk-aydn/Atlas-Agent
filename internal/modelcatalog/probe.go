package modelcatalog

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

const (
	// MaxProbeModels bounds how many models one provider endpoint may report.
	MaxProbeModels = 1000
	probeBodyLimit = 4 << 20
)

// ProbeOptions describes one live model-listing request.
type ProbeOptions struct {
	Type      catwalk.Type
	BaseURL   string
	APIKey    string
	Client    *http.Client
	Timeout   time.Duration
	UserAgent string
}

// ModelsEndpoint returns the model-listing URL and authentication headers
// for a provider of the given API type. The API key only ever travels in a
// header, never in the URL, so a transport error quoting the URL cannot leak it.
func ModelsEndpoint(t catwalk.Type, baseURL, apiKey string) (endpoint string, headers map[string]string, ok bool) {
	baseURL = strings.TrimRight(baseURL, "/")
	switch t {
	case catwalk.TypeOpenAI, catwalk.TypeOpenAICompat, catwalk.TypeOpenRouter:
		return baseURL + "/models", map[string]string{"Authorization": "Bearer " + apiKey}, true
	case catwalk.TypeAnthropic:
		return baseURL + "/models", map[string]string{
			"x-api-key":         apiKey,
			"anthropic-version": "2023-06-01",
		}, true
	case catwalk.TypeGoogle:
		return baseURL + "/v1beta/models", map[string]string{"x-goog-api-key": apiKey}, true
	}
	return "", nil, false
}

// SupportsModelListing reports whether Probe knows how to list models for a
// provider type.
func SupportsModelListing(t catwalk.Type) bool {
	switch t {
	case catwalk.TypeOpenAI, catwalk.TypeOpenAICompat, catwalk.TypeOpenRouter, catwalk.TypeAnthropic, catwalk.TypeGoogle:
		return true
	default:
		return false
	}
}

// Probe asks a provider's model-listing endpoint which models it currently
// serves and converts the answer into catalog entries with conservative
// defaults. It tries baseURL and, on a 404 for a base URL without /v1, the
// baseURL+"/v1" fallback once.
func Probe(ctx context.Context, opts ProbeOptions) ([]catwalk.Model, error) {
	if !SupportsModelListing(opts.Type) {
		return nil, fmt.Errorf("provider type %q has no model-listing route", opts.Type)
	}
	baseURL := strings.TrimRight(opts.BaseURL, "/")
	if baseURL == "" {
		return nil, errors.New("provider base URL is empty")
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client := opts.Client
	if client == nil {
		client = newProbeClient()
	}

	try := func(base string) ([]byte, int, error) {
		endpoint, headers, ok := ModelsEndpoint(opts.Type, base, opts.APIKey)
		if !ok {
			return nil, 0, fmt.Errorf("provider type %q has no model-listing route", opts.Type)
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Accept", "application/json")
		if opts.UserAgent != "" {
			req.Header.Set("User-Agent", opts.UserAgent)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, probeBodyLimit+1))
		if err != nil {
			return nil, 0, err
		}
		if len(data) > probeBodyLimit {
			return nil, resp.StatusCode, fmt.Errorf("model list response exceeds %d bytes", probeBodyLimit)
		}
		return data, resp.StatusCode, nil
	}

	body, status, err := try(baseURL)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound && opts.Type != catwalk.TypeGoogle && !strings.HasSuffix(baseURL, "/v1") {
		body, status, err = try(baseURL + "/v1")
		if err != nil {
			return nil, err
		}
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("model listing returned HTTP %d: %s", status, sanitizeSnippet(body))
	}
	models, err := parseProbeModels(opts.Type, body)
	if err != nil {
		return nil, err
	}
	if len(models) > MaxProbeModels {
		return nil, fmt.Errorf("model listing reports %d models, more than the limit of %d", len(models), MaxProbeModels)
	}
	return models, nil
}

func newProbeClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 {
				return errors.New("too many redirects")
			}
			first := via[0].URL
			if !strings.EqualFold(req.URL.Host, first.Host) {
				return errors.New("model-listing endpoint redirected to a different host")
			}
			if first.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("model-listing endpoint downgraded https to http")
			}
			return nil
		},
	}
}

func parseProbeModels(typ catwalk.Type, body []byte) ([]catwalk.Model, error) {
	if typ == catwalk.TypeGoogle {
		return parseGoogleModels(body)
	}
	return parseOpenAIStyleModels(body)
}

type rawProbeModel struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	DisplayName            string `json:"display_name"`
	OwnedBy                string `json:"owned_by"`
	ContextLength          int64  `json:"context_length"`
	ContextWindow          int64  `json:"context_window"`
	ContextWindowTokens    int64  `json:"context_window_tokens"`
	MaxContextLength       int64  `json:"max_context_length"`
	MaxInputTokens         int64  `json:"max_input_tokens"`
	MaxModelLen            int64  `json:"max_model_len"`
	InputTokenLimit        int64  `json:"inputTokenLimit"`
	OutputTokenLimit       int64  `json:"output_token_limit"`
	MaxTokens              int64  `json:"max_tokens"`
	MaxCompletionTokens    int64  `json:"max_completion_tokens"`
	MaxOutputTokens        int64  `json:"max_output_tokens"`
	MaximumOutputTokens    int64  `json:"maximum_output_tokens"`
	DefaultMaxOutputTokens int64  `json:"default_max_output_tokens"`
	MaxOutputLength        int64  `json:"max_output_length"`
	TopProvider            *struct {
		ContextLength       int64 `json:"context_length"`
		MaxCompletionTokens int64 `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Architecture *struct {
		InputModalities []string `json:"input_modalities"`
		Modality        string   `json:"modality"`
	} `json:"architecture"`
	Modalities          json.RawMessage `json:"modalities"`
	InputModalities     []string        `json:"input_modalities"`
	OutputModalities    []string        `json:"output_modalities"`
	SupportedParameters []string        `json:"supported_parameters"`
	SupportsReasoning   bool            `json:"supports_reasoning"`
	SupportsImageInput  bool            `json:"supports_image_input"`
	Capabilities        *struct {
		Limits *struct {
			MaxContextWindowTokens int64 `json:"max_context_window_tokens"`
			MaxOutputTokens        int64 `json:"max_output_tokens"`
		} `json:"limits"`
		Supports *struct {
			Vision bool `json:"vision"`
		} `json:"supports"`
	} `json:"capabilities"`
	Type string `json:"type"`
}

func parseOpenAIStyleModels(body []byte) ([]catwalk.Model, error) {
	var payload struct {
		Data []rawProbeModel `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("response is not a model list: %w", err)
	}
	models := make([]catwalk.Model, 0, len(payload.Data))
	for _, raw := range payload.Data {
		id := strings.TrimSpace(raw.ID)
		if id == "" || !LooksLikeChatModel(id) || nonChatOutputModalities(raw.OutputModalities) {
			continue
		}
		var topContext, topMax int64
		if raw.TopProvider != nil {
			topContext = raw.TopProvider.ContextLength
			topMax = raw.TopProvider.MaxCompletionTokens
		}
		contextWindow := firstPositive(
			raw.ContextLength, raw.ContextWindow, raw.MaxContextLength,
			raw.ContextWindowTokens, raw.MaxInputTokens, raw.MaxModelLen,
			raw.InputTokenLimit, topContext, raw.CapabilityContextWindow(),
		)
		maxTokens := firstPositive(
			raw.MaxCompletionTokens, raw.MaxOutputTokens, raw.MaximumOutputTokens,
			raw.DefaultMaxOutputTokens, raw.MaxTokens, raw.OutputTokenLimit,
			raw.MaxOutputLength, topMax, raw.CapabilityMaxOutput(),
		)
		name := firstNonEmpty(raw.DisplayName, raw.Name, id)
		model := NormalizeDiscovered(catwalk.Model{
			ID:                     id,
			Name:                   name,
			ContextWindow:          contextWindow,
			DefaultMaxTokens:       maxTokens,
			CanReason:              supportsReasoning(raw.SupportedParameters) || raw.SupportsReasoning,
			SupportsImages:         supportsImages(raw),
			DefaultReasoningEffort: "",
		})
		models = append(models, model)
	}
	return models, nil
}

// nonChatOutputModalities reports whether a listing declares a model that
// produces only non-text output (transcription, speech, images). Listings
// that omit the field are never filtered by modality.
func nonChatOutputModalities(modalities []string) bool {
	if len(modalities) == 0 {
		return false
	}
	for _, modality := range modalities {
		if strings.EqualFold(strings.TrimSpace(modality), "text") {
			return false
		}
	}
	return true
}

func (m rawProbeModel) CapabilityContextWindow() int64 {
	if m.Capabilities == nil || m.Capabilities.Limits == nil {
		return 0
	}
	return m.Capabilities.Limits.MaxContextWindowTokens
}

func (m rawProbeModel) CapabilityMaxOutput() int64 {
	if m.Capabilities == nil || m.Capabilities.Limits == nil {
		return 0
	}
	return m.Capabilities.Limits.MaxOutputTokens
}

func supportsReasoning(params []string) bool {
	for _, p := range params {
		switch strings.ToLower(p) {
		case "reasoning", "include_reasoning", "reasoning_effort", "thinking":
			return true
		}
	}
	return false
}

func supportsImages(raw rawProbeModel) bool {
	if raw.SupportsImageInput {
		return true
	}
	if raw.Capabilities != nil && raw.Capabilities.Supports != nil && raw.Capabilities.Supports.Vision {
		return true
	}
	if raw.Architecture != nil {
		for _, m := range raw.Architecture.InputModalities {
			if strings.EqualFold(m, "image") {
				return true
			}
		}
		if strings.Contains(strings.ToLower(raw.Architecture.Modality), "image") {
			return true
		}
	}
	for _, m := range raw.InputModalities {
		if strings.EqualFold(m, "image") {
			return true
		}
	}
	for _, m := range modalityInputs(raw.Modalities) {
		if strings.EqualFold(m, "image") {
			return true
		}
	}
	return false
}

// modalityInputs reads both shapes providers use for a model's modalities:
// OpenRouter's {"input":[...]} object and a plain ["text","image"] array.
func modalityInputs(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var object struct {
		Input []string `json:"input"`
	}
	if json.Unmarshal(raw, &object) == nil {
		return object.Input
	}
	return nil
}

func parseGoogleModels(body []byte) ([]catwalk.Model, error) {
	var payload struct {
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			InputTokenLimit            int64    `json:"inputTokenLimit"`
			OutputTokenLimit           int64    `json:"outputTokenLimit"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("response is not a Google model list: %w", err)
	}
	models := make([]catwalk.Model, 0, len(payload.Models))
	for _, raw := range payload.Models {
		id := strings.TrimPrefix(strings.TrimSpace(raw.Name), "models/")
		if id == "" || !LooksLikeChatModel(id) {
			continue
		}
		if len(raw.SupportedGenerationMethods) > 0 && !containsFold(raw.SupportedGenerationMethods, "generateContent") {
			continue
		}
		model := NormalizeDiscovered(catwalk.Model{
			ID:               id,
			Name:             firstNonEmpty(raw.DisplayName, id),
			ContextWindow:    raw.InputTokenLimit,
			DefaultMaxTokens: raw.OutputTokenLimit,
		})
		models = append(models, model)
	}
	return models, nil
}

func containsFold(values []string, want string) bool {
	for _, v := range values {
		if strings.EqualFold(v, want) {
			return true
		}
	}
	return false
}

func firstPositive(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// DiscoveredModel returns a conservative catalog entry for a model learned
// from a provider listing without metadata. Capabilities stay false until
// curated metadata says otherwise.
func DiscoveredModel(_ string, id string) catwalk.Model {
	return NormalizeDiscovered(catwalk.Model{ID: id, Name: id})
}

// NormalizeDiscovered fills safe defaults for a discovered model whose
// metadata is incomplete.
func NormalizeDiscovered(m catwalk.Model) catwalk.Model {
	if strings.TrimSpace(m.ID) == "" {
		return m
	}
	if strings.TrimSpace(m.Name) == "" {
		m.Name = m.ID
	}
	if m.ContextWindow <= 0 || m.ContextWindow > maxContextWindow {
		m.ContextWindow = 128000
	}
	if m.DefaultMaxTokens <= 0 {
		m.DefaultMaxTokens = min(int64(16384), max(int64(1024), m.ContextWindow/4))
	}
	if m.DefaultMaxTokens > m.ContextWindow {
		m.DefaultMaxTokens = m.ContextWindow
	}
	if m.CostPer1MIn < 0 {
		m.CostPer1MIn = 0
	}
	if m.CostPer1MOut < 0 {
		m.CostPer1MOut = 0
	}
	if m.CostPer1MInCached < 0 {
		m.CostPer1MInCached = 0
	}
	if m.CostPer1MOutCached < 0 {
		m.CostPer1MOutCached = 0
	}
	return m
}

var nonChatTokens = map[string]bool{
	"embed": true, "embedding": true, "embeddings": true,
	"whisper": true, "tts": true, "asr": true, "orpheus": true,
	"transcribe": true, "transcription": true,
	"speech": true, "audio": true, "realtime": true,
	"moderation": true, "moderations": true, "rerank": true, "reranker": true,
	"dall": true, "imagen": true, "image": true, "images": true,
	"sora": true, "veo": true, "aqa": true, "guard": true,
}

// LooksLikeChatModel filters non-conversational entries (embeddings, speech,
// moderation, image/video generators) out of live model listings. It errs on
// including chat models, so a new chat model is never hidden by this filter.
func LooksLikeChatModel(id string) bool {
	lower := strings.ToLower(strings.TrimSpace(id))
	if lower == "" {
		return false
	}
	if strings.Contains(lower, "dall-e") || strings.Contains(lower, "gpt-image") || strings.Contains(lower, "text-moderation") || strings.Contains(lower, "omni-moderation") {
		return false
	}
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	for _, field := range fields {
		if nonChatTokens[field] {
			return false
		}
	}
	return true
}

// MergeDiscovered appends discovered models that are not already present in
// existing or skipped, normalizing them and preserving existing entries.
func MergeDiscovered(existing, discovered []catwalk.Model, skip map[string]bool) ([]catwalk.Model, int) {
	out := append([]catwalk.Model(nil), existing...)
	seen := make(map[string]bool, len(existing)+len(discovered))
	for _, m := range existing {
		seen[m.ID] = true
	}
	added := 0
	for _, m := range discovered {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] || skip[id] {
			continue
		}
		if !LooksLikeChatModel(id) {
			continue
		}
		m.ID = id
		m = NormalizeDiscovered(m)
		seen[id] = true
		out = append(out, m)
		added++
	}
	return out, added
}
