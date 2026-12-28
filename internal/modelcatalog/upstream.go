package modelcatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

// DefaultUpstreamURL is the public models.dev catalog used by the scheduled
// catalog-sync workflow to refresh pricing and add newly launched models.
const DefaultUpstreamURL = "https://models.dev/api.json"

const (
	maxUpstreamBytes   = 48 << 20
	maxUpstreamAdds    = 200
	maxUpstreamTimeout = 30 * time.Second
)

// UpstreamSource maps one Atlas provider to a models.dev provider.
type UpstreamSource struct {
	// ProviderID is the provider key in the models.dev API document.
	ProviderID string
	// Metered is true for pay-per-token providers. Only metered providers
	// take prices from upstream; flat-rate plans and OAuth subscriptions
	// keep their zero costs so cost accounting stays truthful.
	Metered bool
	// AddModels appends models upstream knows that the embedded catalog does
	// not. It is false for region- or deployment-gated providers (Bedrock,
	// Azure, Vertex) where a catalog entry does not mean the account can
	// call it.
	AddModels bool
	// Exclude, when set, filters upstream model IDs that do not apply to this
	// provider (for example billed-API-only variants on a subscription plan).
	Exclude func(id string) bool
}

// UpstreamSources maps our provider IDs to models.dev providers. Only
// mappings whose provider and model IDs are the same service are listed; a
// provider not listed here relies on the embedded catalog, a manual catalog
// update and live model discovery.
var UpstreamSources = map[string]UpstreamSource{
	// Metered providers whose upstream listing is the provider's catalog.
	"anthropic":        {ProviderID: "anthropic", Metered: true, AddModels: true},
	"openai":           {ProviderID: "openai", Metered: true, AddModels: true},
	"gemini":           {ProviderID: "google", Metered: true, AddModels: true},
	"xai":              {ProviderID: "xai", Metered: true, AddModels: true},
	"deepseek":         {ProviderID: "deepseek", Metered: true, AddModels: true},
	"groq":             {ProviderID: "groq", Metered: true, AddModels: true},
	"openrouter":       {ProviderID: "openrouter", Metered: true, AddModels: true},
	"mistral":          {ProviderID: "mistral", Metered: true, AddModels: true},
	"cohere":           {ProviderID: "cohere", Metered: true, AddModels: true},
	"cerebras":         {ProviderID: "cerebras", Metered: true, AddModels: true},
	"fireworks":        {ProviderID: "fireworks-ai", Metered: true, AddModels: true},
	"vercel":           {ProviderID: "vercel", Metered: true, AddModels: true},
	"venice":           {ProviderID: "venice", Metered: true, AddModels: true},
	"synthetic":        {ProviderID: "synthetic", Metered: true, AddModels: true},
	"chutes":           {ProviderID: "chutes", Metered: true, AddModels: true},
	"nebius":           {ProviderID: "nebius", Metered: true, AddModels: true},
	"scaleway":         {ProviderID: "scaleway", Metered: true, AddModels: true},
	"aihubmix":         {ProviderID: "aihubmix", Metered: true, AddModels: true},
	"baseten":          {ProviderID: "baseten", Metered: true, AddModels: true},
	"cortecs":          {ProviderID: "cortecs", Metered: true, AddModels: true},
	"neuralwatt":       {ProviderID: "neuralwatt", Metered: true, AddModels: true},
	"opencode-go":      {ProviderID: "opencode-go", Metered: true, AddModels: true},
	"opencode-zen":     {ProviderID: "opencode", Metered: true, AddModels: true},
	"perplexity":       {ProviderID: "perplexity", Metered: true, AddModels: true},
	"perplexity-agent": {ProviderID: "perplexity-agent", Metered: true, AddModels: true},
	"zhipu":            {ProviderID: "zhipuai", Metered: true, AddModels: true},
	"zai-api":          {ProviderID: "zai", Metered: true, AddModels: true},
	"moonshot":         {ProviderID: "moonshotai", Metered: true, AddModels: true},
	"meta-api":         {ProviderID: "meta", Metered: true, AddModels: true},
	"minimax":          {ProviderID: "minimax", Metered: true, AddModels: true},
	"minimax-china":    {ProviderID: "minimax-cn", Metered: true, AddModels: true},
	"xiaomi":           {ProviderID: "xiaomi", Metered: true, AddModels: true},
	"qiniucloud":       {ProviderID: "qiniu-ai", Metered: true, AddModels: true},
	"commandcode":      {ProviderID: "commandcode", Metered: true, AddModels: true},

	// Subscription OAuth providers expose a provider's own API under a
	// separate plan pool. They mirror the matching models.dev provider for
	// metadata and new models, but keep zero costs because the plan is
	// flat-rate. Account model listings narrow the result to entitled models.
	"claude":        {ProviderID: "anthropic", AddModels: true},
	"chatgpt":       {ProviderID: "openai", AddModels: true, Exclude: excludeChatGPTAPIOnly},
	"copilot":       {ProviderID: "github-copilot", AddModels: true},
	"zai":           {ProviderID: "zai-coding-plan", AddModels: true},
	"zhipu-coding":  {ProviderID: "zhipuai-coding-plan", AddModels: true},

	// Metered but region- or deployment-gated: refresh metadata of models we
	// already list, never add a model the user's account may not have.
	"azure":          {ProviderID: "azure", Metered: true, AddModels: false},
	"bedrock":        {ProviderID: "amazon-bedrock", Metered: true, AddModels: false},
	"bedrock-europe": {ProviderID: "amazon-bedrock", Metered: true, AddModels: false},
	"bedrock-openai": {ProviderID: "amazon-bedrock", Metered: true, AddModels: false},
	"vertexai":       {ProviderID: "google-vertex", Metered: true, AddModels: false},

	// Flat-rate coding/token plans and subscriptions: never import upstream
	// prices, but new plan models can be appended with zero cost.
	"alibaba-coding":             {ProviderID: "alibaba-coding-plan", AddModels: true},
	"alibaba-coding-cn":          {ProviderID: "alibaba-coding-plan-cn", AddModels: true},
	"alibaba-token-plan-sgp":     {ProviderID: "alibaba-token-plan", AddModels: true},
	"alibaba-token-plan-cn":      {ProviderID: "alibaba-token-plan-cn", AddModels: true},
	"alibaba-token-plan-team-cn": {ProviderID: "alibaba-token-plan-cn", AddModels: true},
	"xiaomi-token-plan-ams":      {ProviderID: "xiaomi-token-plan-ams", AddModels: true},
	"xiaomi-token-plan-cn":       {ProviderID: "xiaomi-token-plan-cn", AddModels: true},
	"xiaomi-token-plan-sgp":      {ProviderID: "xiaomi-token-plan-sgp", AddModels: true},
	"kimi-code":                  {ProviderID: "kimi-code-plan-global", AddModels: true},
	"kimi-coding":                {ProviderID: "kimi-code-plan-global", AddModels: true},
	"kimi-coding-global":         {ProviderID: "kimi-code-plan-global", AddModels: true},
	"minimax-coding":             {ProviderID: "minimax-coding-plan", AddModels: true},
	"minimax-plan":               {ProviderID: "minimax-coding-plan", AddModels: true},
	"minimax-plan-cn":            {ProviderID: "minimax-cn-coding-plan", AddModels: true},
	"minimax-m-plan":             {ProviderID: "minimax-coding-plan", AddModels: true},
}

// UpstreamModel is one model entry in the models.dev API document.
type UpstreamModel struct {
	ID               string                    `json:"id"`
	Name             string                    `json:"name"`
	Reasoning        bool                      `json:"reasoning"`
	ReasoningOptions []UpstreamReasoningOption `json:"reasoning_options"`
	Attachment       bool                      `json:"attachment"`
	ToolCall         *bool                     `json:"tool_call"`
	Cost             struct {
		Input      float64 `json:"input"`
		Output     float64 `json:"output"`
		CacheRead  float64 `json:"cache_read"`
		CacheWrite float64 `json:"cache_write"`
	} `json:"cost"`
	Limit struct {
		Context int64 `json:"context"`
		Output  int64 `json:"output"`
	} `json:"limit"`
	Modalities *struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
}

// UpstreamReasoningOption is one entry of models.dev reasoning_options
// (a toggle, an effort list or a budget-token control).
type UpstreamReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

// reasoningEffortLevels are the effort values the app understands, ordered
// from least to most effort.
var reasoningEffortLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// upstreamReasoningLevels returns the effort levels declared by models.dev.
// Toggle and budget_tokens options do not imply a fixed effort list.
func upstreamReasoningLevels(um UpstreamModel) []string {
	var raw []string
	for _, option := range um.ReasoningOptions {
		if strings.EqualFold(strings.TrimSpace(option.Type), "effort") {
			raw = append(raw, option.Values...)
		}
	}
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	for _, value := range raw {
		seen[strings.ToLower(strings.TrimSpace(value))] = true
	}
	var levels []string
	for _, known := range reasoningEffortLevels {
		if seen[known] {
			levels = append(levels, known)
		}
	}
	return levels
}

// defaultReasoningEffortFor picks a default from the declared levels:
// medium when offered, else the middle level. This is only a starting
// selection; it never invents levels the source did not declare.
func defaultReasoningEffortFor(levels []string) string {
	if len(levels) == 0 {
		return ""
	}
	for _, level := range levels {
		if level == "medium" {
			return "medium"
		}
	}
	return levels[len(levels)/2]
}

// UpstreamProvider is one provider in the models.dev API document.
type UpstreamProvider struct {
	ID     string                   `json:"id"`
	Name   string                   `json:"name"`
	Models map[string]UpstreamModel `json:"models"`
}

// SyncStats summarizes an upstream merge.
type SyncStats struct {
	MappedProviders int
	UpdatedModels   int
	AddedModels     int
}

// FetchUpstream downloads and parses the models.dev API document.
func FetchUpstream(ctx context.Context, client *http.Client, url string) (map[string]UpstreamProvider, error) {
	if client == nil {
		client = &http.Client{Timeout: maxUpstreamTimeout}
	}
	reqCtx, cancel := context.WithTimeout(ctx, maxUpstreamTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", catalogUserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching upstream catalog: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("upstream catalog returned HTTP %d: %s", resp.StatusCode, sanitizeSnippet(body))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxUpstreamBytes {
		return nil, errors.New("upstream catalog exceeds size limit")
	}
	var providers map[string]UpstreamProvider
	if err := json.Unmarshal(data, &providers); err != nil {
		return nil, fmt.Errorf("invalid upstream catalog JSON: %w", err)
	}
	if len(providers) == 0 {
		return nil, errors.New("upstream catalog has no providers")
	}
	return providers, nil
}

// ApplyUpstream merges metadata from models.dev into a provider list and adds
// chat models that upstream reports but the embedded catalog does not know.
// Existing curated costs are never cleared when upstream has no price.
func ApplyUpstream(base []catwalk.Provider, upstream map[string]UpstreamProvider) ([]catwalk.Provider, SyncStats) {
	var stats SyncStats
	out := make([]catwalk.Provider, len(base))
	for i, p := range base {
		p.Models = append([]catwalk.Model(nil), p.Models...)
		out[i] = p
	}
	for i := range out {
		p := &out[i]
		source, ok := UpstreamSources[string(p.ID)]
		if !ok {
			continue
		}
		up, ok := upstream[source.ProviderID]
		if !ok || len(up.Models) == 0 {
			continue
		}
		stats.MappedProviders++
		index := make(map[string]int, len(p.Models))
		for j, m := range p.Models {
			index[m.ID] = j
		}
		upstreamIDs := make([]string, 0, len(up.Models))
		for id := range up.Models {
			upstreamIDs = append(upstreamIDs, id)
		}
		sort.Strings(upstreamIDs)

		// Update existing models first.
		for _, id := range upstreamIDs {
			um := up.Models[id]
			if um.ID == "" {
				um.ID = id
			}
			idx, exists := index[um.ID]
			if !exists {
				continue
			}
			updated := mergeUpstreamModel(p.Models[idx], um, source.Metered)
			if !modelsEqual(updated, p.Models[idx]) {
				p.Models[idx] = updated
				stats.UpdatedModels++
			}
		}

		// Then append new chat models upstream knows about when the
		// provider exposes its full catalog.
		added := 0
		for _, id := range upstreamIDs {
			if !source.AddModels || added >= maxUpstreamAdds {
				break
			}
			um := up.Models[id]
			if um.ID == "" {
				um.ID = id
			}
			if _, exists := index[um.ID]; exists {
				continue
			}
			if !LooksLikeChatModel(um.ID) || (source.Exclude != nil && source.Exclude(um.ID)) {
				continue
			}
			if um.ToolCall != nil && !*um.ToolCall {
				continue
			}
			model := NormalizeDiscovered(upstreamToModel(um, source.Metered))
			model.SupportsImages = model.SupportsImages || um.Attachment
			model.CanReason = model.CanReason || um.Reasoning
			index[model.ID] = len(p.Models)
			p.Models = append(p.Models, model)
			added++
			stats.AddedModels++
		}
	}
	return out, stats
}

func mergeUpstreamModel(existing catwalk.Model, um UpstreamModel, metered bool) catwalk.Model {
	updated := existing
	if metered {
		if um.Cost.Input > 0 {
			updated.CostPer1MIn = um.Cost.Input
		}
		if um.Cost.Output > 0 {
			updated.CostPer1MOut = um.Cost.Output
		}
		if um.Cost.CacheRead > 0 {
			updated.CostPer1MOutCached = um.Cost.CacheRead
		}
		if um.Cost.CacheWrite > 0 {
			updated.CostPer1MInCached = um.Cost.CacheWrite
		}
	}
	if um.Limit.Context > 0 {
		updated.ContextWindow = um.Limit.Context
	}
	if um.Limit.Output > 0 {
		updated.DefaultMaxTokens = um.Limit.Output
	}
	if um.Reasoning {
		updated.CanReason = true
	}
	if levels := upstreamReasoningLevels(um); len(levels) > 0 {
		updated.CanReason = true
		updated.ReasoningLevels = levels
		if updated.DefaultReasoningEffort == "" || !containsString(levels, updated.DefaultReasoningEffort) {
			updated.DefaultReasoningEffort = defaultReasoningEffortFor(levels)
		}
	}
	if um.Attachment || upstreamSupportsImages(um) {
		updated.SupportsImages = true
	}
	if strings.TrimSpace(updated.Name) == "" || updated.Name == updated.ID {
		if name := strings.TrimSpace(um.Name); name != "" {
			updated.Name = name
		}
	}
	return updated
}

func upstreamToModel(um UpstreamModel, metered bool) catwalk.Model {
	name := strings.TrimSpace(um.Name)
	if name == "" {
		name = um.ID
	}
	model := catwalk.Model{
		ID:               um.ID,
		Name:             name,
		ContextWindow:    um.Limit.Context,
		DefaultMaxTokens: um.Limit.Output,
		CanReason:        um.Reasoning,
		SupportsImages:   um.Attachment || upstreamSupportsImages(um),
	}
	if levels := upstreamReasoningLevels(um); len(levels) > 0 {
		model.CanReason = true
		model.ReasoningLevels = levels
		model.DefaultReasoningEffort = defaultReasoningEffortFor(levels)
	}
	if metered {
		model.CostPer1MIn = um.Cost.Input
		model.CostPer1MOut = um.Cost.Output
		model.CostPer1MInCached = um.Cost.CacheWrite
		model.CostPer1MOutCached = um.Cost.CacheRead
	}
	return model
}

// excludeChatGPTAPIOnly drops models that exist on OpenAI's billed API but
// not in the ChatGPT subscription's model list: enterprise healthcare and
// daybreak variants and the legacy GPT-3.5/GPT-4 families.
func excludeChatGPTAPIOnly(id string) bool {
	return strings.HasSuffix(id, "-healthcare") ||
		strings.HasPrefix(id, "gpt-daybreak-") ||
		strings.HasPrefix(id, "gpt-4") ||
		strings.HasPrefix(id, "gpt-3.5")
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func upstreamSupportsImages(um UpstreamModel) bool {
	if um.Modalities == nil {
		return false
	}
	for _, input := range um.Modalities.Input {
		if strings.EqualFold(input, "image") {
			return true
		}
	}
	return false
}
