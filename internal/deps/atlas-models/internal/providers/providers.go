// Package providers provides a registry of inference providers.
//
// Every provider config under configs/ is embedded with a single glob, so
// adding or removing a provider config file needs no Go code change and no
// edit to a generated registry. The preferred order below keeps the main
// providers at the top of pickers; any config not named there sorts
// alphabetically after them.
package providers

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

//go:embed configs/*.json
var configsFS embed.FS

// preferredOrder names the providers shown first in pickers. A config whose
// id is not listed here is still loaded and sorted alphabetically after
// these, so forgetting to list a new provider never hides it.
var preferredOrder = []catwalk.InferenceProvider{
	catwalk.InferenceProvider("anthropic"),
	catwalk.InferenceProvider("openai"),
	catwalk.InferenceProvider("gemini"),
	catwalk.InferenceProvider("xiaomi"),
	catwalk.InferenceProvider("alibaba-coding"),
	catwalk.InferenceProvider("alibaba-coding-cn"),
	catwalk.InferenceProvider("alibaba-token-plan-sgp"),
	catwalk.InferenceProvider("alibaba-token-plan-cn"),
	catwalk.InferenceProvider("alibaba-token-plan-team-sgp"),
	catwalk.InferenceProvider("alibaba-token-plan-team-cn"),
	catwalk.InferenceProvider("minimax-m-plan"),
	catwalk.InferenceProvider("zai-api"),
	catwalk.InferenceProvider("xiaomi-token-plan-sgp"),
	catwalk.InferenceProvider("xiaomi-token-plan-ams"),
	catwalk.InferenceProvider("xiaomi-token-plan-cn"),
	catwalk.InferenceProvider("xai"),
	catwalk.InferenceProvider("zai"),
	catwalk.InferenceProvider("kimi-coding"),
	catwalk.InferenceProvider("kimi-coding-global"),
	catwalk.InferenceProvider("kimi-code"),
	catwalk.InferenceProvider("minimax-plan"),
	catwalk.InferenceProvider("minimax-plan-cn"),
	catwalk.InferenceProvider("minimax"),
	catwalk.InferenceProvider("minimax-china"),
	catwalk.InferenceProvider("minimax-coding"),
	catwalk.InferenceProvider("moonshot"),
	catwalk.InferenceProvider("synthetic"),
	catwalk.InferenceProvider("claude"),
	catwalk.InferenceProvider("grok-web"),
	catwalk.InferenceProvider("windsurf"),
	catwalk.InferenceProvider("jetbrains"),
	catwalk.InferenceProvider("augment"),
	catwalk.InferenceProvider("factory"),
	catwalk.InferenceProvider("coderabbit"),
	catwalk.InferenceProvider("zed"),
	catwalk.InferenceProvider("muse"),
	catwalk.InferenceProvider("commandcode"),
	catwalk.InferenceProvider("meta-api"),
	catwalk.InferenceProvider("mistral"),
	catwalk.InferenceProvider("cohere"),
	catwalk.InferenceProvider("amp"),
	catwalk.InferenceProvider("vercel-v0"),
	catwalk.InferenceProvider("bolt"),
	catwalk.InferenceProvider("perplexity"),
	catwalk.InferenceProvider("perplexity-agent"),
	catwalk.InferenceProvider("nebius-us-north1"),
	catwalk.InferenceProvider("phind"),
	catwalk.InferenceProvider("codex-ide"),
	catwalk.InferenceProvider("yi"),
	catwalk.InferenceProvider("aihubmix"),
	catwalk.InferenceProvider("alibaba-singapore"),
	catwalk.InferenceProvider("alibaba-us"),
	catwalk.InferenceProvider("antigravity"),
	catwalk.InferenceProvider("atlascloud"),
	catwalk.InferenceProvider("baseten"),
	catwalk.InferenceProvider("avian"),
	catwalk.InferenceProvider("azure"),
	catwalk.InferenceProvider("bedrock"),
	catwalk.InferenceProvider("bedrock-europe"),
	catwalk.InferenceProvider("bedrock-openai"),
	catwalk.InferenceProvider("cerebras"),
	catwalk.InferenceProvider("chatgpt"),
	catwalk.InferenceProvider("chutes"),
	catwalk.InferenceProvider("copilot"),
	catwalk.InferenceProvider("cortecs"),
	catwalk.InferenceProvider("deepseek"),
	catwalk.InferenceProvider("fireworks"),
	catwalk.InferenceProvider("groq"),
	catwalk.InferenceProvider("huggingface"),
	catwalk.InferenceProvider("ionet"),
	catwalk.InferenceProvider("nebius"),
	catwalk.InferenceProvider("neuralwatt"),
	catwalk.InferenceProvider("nvidia-nim"),
	catwalk.InferenceProvider("opencode-go"),
	catwalk.InferenceProvider("opencode-zen"),
	catwalk.InferenceProvider("openrouter"),
	catwalk.InferenceProvider("qiniucloud"),
	catwalk.InferenceProvider("qiniu-token-plan"),
	catwalk.InferenceProvider("scaleway"),
	catwalk.InferenceProvider("vercel"),
	catwalk.InferenceProvider("venice"),
	catwalk.InferenceProvider("vertexai"),
	catwalk.InferenceProvider("zhipu"),
	catwalk.InferenceProvider("zhipu-coding"),
}

type catalogEntry struct {
	id   catwalk.InferenceProvider
	data []byte
}

var catalogEntries = sync.OnceValue(func() []catalogEntry {
	dirEntries, err := fs.ReadDir(configsFS, "configs")
	if err != nil {
		log.Printf("Error reading embedded provider configs: %v", err)
		return nil
	}
	byID := make(map[catwalk.InferenceProvider][]byte, len(dirEntries))
	for _, dirEntry := range dirEntries {
		if dirEntry.IsDir() {
			continue
		}
		data, err := configsFS.ReadFile("configs/" + dirEntry.Name())
		if err != nil {
			log.Printf("Error reading embedded provider config %s: %v", dirEntry.Name(), err)
			continue
		}
		var probe struct {
			ID catwalk.InferenceProvider `json:"id"`
		}
		if err := json.Unmarshal(data, &probe); err != nil || probe.ID == "" {
			log.Printf("Error loading provider config %s: %v", dirEntry.Name(), err)
			continue
		}
		byID[probe.ID] = data
	}

	entries := make([]catalogEntry, 0, len(byID))
	seen := make(map[catwalk.InferenceProvider]bool, len(byID))
	for _, id := range preferredOrder {
		data, ok := byID[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		entries = append(entries, catalogEntry{id: id, data: data})
	}
	rest := make([]catwalk.InferenceProvider, 0, len(byID)-len(entries))
	for id := range byID {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	for _, id := range rest {
		entries = append(entries, catalogEntry{id: id, data: byID[id]})
	}
	return entries
})

// GetAll returns all registered providers.
func GetAll() []catwalk.Provider {
	entries := catalogEntries()
	providers := make([]catwalk.Provider, 0, len(entries))
	now := time.Now()
	for _, entry := range entries {
		p := loadProviderFromConfig(entry.data)
		if p.ID == "" {
			continue
		}
		if catwalk.UnavailableProviderReason(p.Type, p.ID) == "" {
			providers = append(providers, p.SelectableAt(now))
		}
	}
	return providers
}

var catalogLifecycleRules = sync.OnceValue(func() map[catwalk.InferenceProvider]map[string]catwalk.ModelLifecycle {
	rules := make(map[catwalk.InferenceProvider]map[string]catwalk.ModelLifecycle)
	for _, entry := range catalogEntries() {
		p := loadProviderFromConfig(entry.data)
		if p.ID == "" {
			continue
		}
		for _, m := range p.Models {
			if m.Lifecycle == nil {
				continue
			}
			if rules[p.ID] == nil {
				rules[p.ID] = make(map[string]catwalk.ModelLifecycle)
			}
			rules[p.ID][m.ID] = *m.Lifecycle
		}
	}
	return rules
})

// ApplyLifecycle restores sourced lifecycle rules after saved model overrides
// are merged. This prevents a saved pre-upgrade catalog resurrecting retired
// built-in routes. Callers must not apply it to an unrelated custom host.
func ApplyLifecycle(p catwalk.Provider, now time.Time) catwalk.Provider {
	rules := catalogLifecycleRules()[p.ID]
	if len(rules) == 0 {
		return p
	}
	models := append([]catwalk.Model(nil), p.Models...)
	for i := range models {
		if rule, ok := rules[models[i].ID]; ok {
			models[i].Lifecycle = &rule
		}
	}
	p.Models = models
	return p.SelectableAt(now)
}

func loadProviderFromConfig(configData []byte) catwalk.Provider {
	var p catwalk.Provider
	if err := json.Unmarshal(configData, &p); err != nil {
		log.Printf("Error loading provider config: %v", err)
		return catwalk.Provider{}
	}
	return p
}
