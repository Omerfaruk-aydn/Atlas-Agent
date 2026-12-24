package discover

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// httpClient is shared across all discovery and enrichment calls. It
// has a reasonable timeout so individual requests cannot block forever
// even if the caller forgets to set a context deadline.
var httpClient = &http.Client{Timeout: 10 * time.Second}

// stripV1Suffix removes a trailing /v1 from a base URL. Enricher
// endpoints (e.g. Ollama's /api/show, LM Studio's /api/v1/models) are
// served at the server root, not under the OpenAI-compatible /v1
// prefix. Since provider configs typically include /v1 in the base URL
// for chat completions, enrichers must strip it before constructing
// their own request paths.
func stripV1Suffix(baseURL string) string {
	return strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
}

// doRequest builds and executes an authenticated HTTP request using the
// shared client. It resolves variable references in the base URL, API
// key, and extra headers via the provided Resolver. The path is joined
// to the base URL with proper slash handling.
func doRequest(ctx context.Context, method, baseURL, path, apiKey string, extraHeaders map[string]string, resolver Resolver, body any) (*http.Response, error) {
	resolvedBase, _ := resolver.ResolveValue(baseURL)
	resolvedKey, _ := resolver.ResolveValue(apiKey)

	url := strings.TrimRight(resolvedBase, "/") + "/" + strings.TrimLeft(path, "/")

	var reqBody *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshaling request body: %w", err)
		}
		reqBody = bytes.NewReader(data)
	}

	var req *http.Request
	var err error
	if reqBody != nil {
		req, err = http.NewRequestWithContext(ctx, method, url, reqBody)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, url, nil)
	}
	if err != nil {
		return nil, err
	}

	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if resolvedKey != "" {
		req.Header.Set("Authorization", "Bearer "+resolvedKey)
	}
	for k, v := range extraHeaders {
		resolved, err := resolver.ResolveValue(v)
		if err != nil || resolved == "" {
			continue
		}
		req.Header.Set(k, resolved)
	}

	return httpClient.Do(req)
}

// Config holds the provider configuration needed for model discovery.
type Config struct {
	ID           string
	BaseURL      string
	APIKey       string
	ExtraHeaders map[string]string
	// Existing models from config — IDs present in this list are skipped
	// during discovery (user-specified models win).
	ExistingModels []catwalk.Model
}

// Resolver resolves variable references (e.g. $ENV_VAR) in config values.
type Resolver interface {
	ResolveValue(val string) (string, error)
}

type modelsResponse struct {
	Data []discoveredModelEntry `json:"data"`
}

type discoveredModelEntry struct {
	ID                  string   `json:"id"`
	Object              string   `json:"object"`
	Created             int64    `json:"created"`
	OwnedBy             string   `json:"owned_by"`
	Name                string   `json:"name"`
	DisplayName         string   `json:"display_name"`
	ContextWindow       int64    `json:"context_window"`
	ContextLength       int64    `json:"context_length"`
	ContextWindowTokens int64    `json:"context_window_tokens"`
	MaxContextLength    int64    `json:"max_context_length"`
	MaxInputTokens      int64    `json:"max_input_tokens"`
	MaxModelLen         int64    `json:"max_model_len"`
	InputTokenLimit     int64    `json:"inputTokenLimit"`
	MaxTokens           int64    `json:"max_tokens"`
	MaxCompletionTokens int64    `json:"max_completion_tokens"`
	MaxOutputTokens     int64    `json:"max_output_tokens"`
	MaximumOutputTokens int64    `json:"maximum_output_tokens"`
	MaxOutputLength     int64    `json:"max_output_length"`
	OutputTokenLimit    int64    `json:"outputTokenLimit"`
	SupportedParameters []string `json:"supported_parameters"`
	SupportsReasoning   bool     `json:"supports_reasoning"`
	SupportsImageInput  bool     `json:"supports_image_input"`
	InputModalities     []string `json:"input_modalities"`
	Architecture        *struct {
		InputModalities []string `json:"input_modalities"`
	} `json:"architecture"`
	Modalities  json.RawMessage `json:"modalities"`
	TopProvider *struct {
		ContextLength       int64 `json:"context_length"`
		MaxCompletionTokens int64 `json:"max_completion_tokens"`
	} `json:"top_provider"`
}

// DiscoverModels fetches available models from the provider's /models endpoint.
// It uses the provided context for cancellation and timeout; callers should set
// a deadline (e.g. context.WithTimeout) to avoid blocking indefinitely.
// Models whose IDs already appear in cfg.ExistingModels are skipped —
// user-specified models take precedence.
func DiscoverModels(ctx context.Context, cfg Config, resolver Resolver) ([]catwalk.Model, error) {
	resp, err := doRequest(ctx, http.MethodGet, cfg.BaseURL, "/models", cfg.APIKey, cfg.ExtraHeaders, resolver, nil)
	if err != nil {
		return nil, fmt.Errorf("discover models for provider %s: %w", cfg.ID, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("discover models for provider %s: %s", cfg.ID, resp.Status)
	}

	var modelsResp modelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&modelsResp); err != nil {
		return nil, fmt.Errorf("discover models for provider %s: %w", cfg.ID, err)
	}

	// Build set of existing model IDs to skip.
	existing := make(map[string]struct{}, len(cfg.ExistingModels))
	for _, m := range cfg.ExistingModels {
		existing[m.ID] = struct{}{}
	}

	// Start with user-specified models.
	result := make([]catwalk.Model, len(cfg.ExistingModels))
	copy(result, cfg.ExistingModels)

	// NVIDIA's public list includes embeddings and other non-chat models,
	// without capability or token-limit metadata. Keep its verified catalog.
	if cfg.ID == string(catwalk.InferenceProviderNvidiaNIM) {
		return result, nil
	}

	// Append discovered models not already in the list.
	for _, e := range modelsResp.Data {
		e.ID = strings.TrimSpace(e.ID)
		if e.ID == "" {
			continue
		}
		if _, ok := existing[e.ID]; ok {
			continue
		}
		existing[e.ID] = struct{}{}
		var topContext, topMax int64
		if e.TopProvider != nil {
			topContext = e.TopProvider.ContextLength
			topMax = e.TopProvider.MaxCompletionTokens
		}
		name := firstNonEmptyString(e.DisplayName, e.Name, e.ID)
		model := catwalk.Model{
			ID:               e.ID,
			Name:             name,
			ContextWindow:    firstPositiveInt(e.ContextLength, e.ContextWindow, e.MaxContextLength, e.ContextWindowTokens, e.MaxInputTokens, e.MaxModelLen, e.InputTokenLimit, topContext),
			DefaultMaxTokens: firstPositiveInt(e.MaxCompletionTokens, e.MaxOutputTokens, e.MaximumOutputTokens, e.MaxTokens, e.OutputTokenLimit, e.MaxOutputLength, topMax),
			CanReason:        e.SupportsReasoning || hasReasoningParameter(e.SupportedParameters),
			SupportsImages:   e.SupportsImageInput || supportsImageModalities(e),
		}
		result = append(result, model)
	}

	return result, nil
}

func firstPositiveInt(values ...int64) int64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func hasReasoningParameter(params []string) bool {
	for _, param := range params {
		switch strings.ToLower(param) {
		case "reasoning", "include_reasoning", "reasoning_effort", "thinking":
			return true
		}
	}
	return false
}

func supportsImageModalities(e discoveredModelEntry) bool {
	if e.Architecture != nil {
		for _, modality := range e.Architecture.InputModalities {
			if strings.EqualFold(modality, "image") {
				return true
			}
		}
	}
	for _, modality := range e.InputModalities {
		if strings.EqualFold(modality, "image") {
			return true
		}
	}
	var list []string
	if json.Unmarshal(e.Modalities, &list) == nil {
		for _, modality := range list {
			if strings.EqualFold(modality, "image") {
				return true
			}
		}
	}
	var object struct {
		Input []string `json:"input"`
	}
	if json.Unmarshal(e.Modalities, &object) == nil {
		for _, modality := range object.Input {
			if strings.EqualFold(modality, "image") {
				return true
			}
		}
	}
	return false
}
