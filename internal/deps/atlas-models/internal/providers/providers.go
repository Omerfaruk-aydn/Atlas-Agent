// Package providers provides a registry of inference providers
package providers

import (
	_ "embed"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
)

//go:embed configs/aihubmix.json
var aiHubMixConfig []byte

//go:embed configs/alibaba-singapore.json
var alibabaSingaporeConfig []byte

//go:embed configs/alibaba-united-states.json
var alibabaUnitedStatesConfig []byte

//go:embed configs/antigravity.json
var antigravityConfig []byte

//go:embed configs/anthropic.json
var anthropicConfig []byte

//go:embed configs/xiaomi.json
var xiaomiConfig []byte

//go:embed configs/alibaba-coding.json
var alibabaCodingConfig []byte

//go:embed configs/alibaba-coding-cn.json
var alibabaCodingCNConfig []byte

//go:embed configs/alibaba-token-plan-sgp.json
var alibabaTokenPlanSGPConfig []byte

//go:embed configs/alibaba-token-plan-cn.json
var alibabaTokenPlanCNConfig []byte

//go:embed configs/alibaba-token-plan-team-sgp.json
var alibabaTokenPlanTeamSGPConfig []byte

//go:embed configs/alibaba-token-plan-team-cn.json
var alibabaTokenPlanTeamCNConfig []byte

//go:embed configs/minimax-m-plan.json
var miniMaxMPlanConfig []byte

//go:embed configs/zai-api.json
var zaiAPIConfig []byte

//go:embed configs/xiaomi-token-plan-cn.json
var xiaomiPlanCNConfig []byte

//go:embed configs/xiaomi-token-plan-sgp.json
var xiaomiPlanSGPConfig []byte

//go:embed configs/xiaomi-token-plan-ams.json
var xiaomiPlanAMSConfig []byte

//go:embed configs/claude.json
var claudeConfig []byte

//go:embed configs/grok-web.json
var grokWebConfig []byte

//go:embed configs/windsurf.json
var windsurfConfig []byte

//go:embed configs/jetbrains.json
var jetbrainsConfig []byte

//go:embed configs/augment.json
var augmentConfig []byte

//go:embed configs/factory.json
var factoryConfig []byte

//go:embed configs/coderabbit.json
var coderabbitConfig []byte

//go:embed configs/zed.json
var zedConfig []byte

//go:embed configs/muse.json
var museConfig []byte

//go:embed configs/commandcode.json
var commandCodeConfig []byte

//go:embed configs/meta-api.json
var metaAPIConfig []byte

//go:embed configs/minimax-coding.json
var miniMaxCodingConfig []byte

//go:embed configs/mistral.json
var mistralConfig []byte

//go:embed configs/cohere.json
var cohereConfig []byte

//go:embed configs/amp.json
var ampConfig []byte

//go:embed configs/vercel-v0.json
var vercelV0Config []byte

//go:embed configs/bolt.json
var boltConfig []byte

//go:embed configs/perplexity.json
var perplexityConfig []byte

//go:embed configs/perplexity-agent.json
var perplexityAgentConfig []byte

//go:embed configs/nebius-us-north1.json
var nebiusUSNorthConfig []byte

//go:embed configs/phind.json
var phindConfig []byte

//go:embed configs/codex-ide.json
var codexIdeConfig []byte

//go:embed configs/yi.json
var yiConfig []byte

//go:embed configs/atlascloud.json
var atlasCloudConfig []byte

//go:embed configs/baseten.json
var basetenConfig []byte

//go:embed configs/avian.json
var avianConfig []byte

//go:embed configs/azure.json
var azureConfig []byte

//go:embed configs/bedrock-united-states.json
var bedrockUnitedStatesConfig []byte

//go:embed configs/bedrock-europe.json
var bedrockEuropeConfig []byte

//go:embed configs/bedrock-openai.json
var bedrockOpenAIConfig []byte

//go:embed configs/cerebras.json
var cerebrasConfig []byte

//go:embed configs/chatgpt.json
var chatGPTConfig []byte

//go:embed configs/chutes.json
var chutesConfig []byte

//go:embed configs/copilot.json
var copilotConfig []byte

//go:embed configs/cortecs.json
var cortecsConfig []byte

//go:embed configs/deepseek.json
var deepSeekConfig []byte

//go:embed configs/fireworks.json
var fireworksConfig []byte

//go:embed configs/gemini.json
var geminiConfig []byte

//go:embed configs/groq.json
var groqConfig []byte

//go:embed configs/huggingface.json
var huggingFaceConfig []byte

//go:embed configs/ionet.json
var ioNetConfig []byte

//go:embed configs/kimi.json
var kimiCodingConfig []byte

//go:embed configs/kimi-code.json
var kimiCodeConfig []byte

//go:embed configs/kimi-coding-global.json
var kimiCodingGlobalConfig []byte

//go:embed configs/minimax-plan.json
var miniMaxPlanConfig []byte

//go:embed configs/minimax-plan-cn.json
var miniMaxPlanCNConfig []byte

//go:embed configs/minimax.json
var miniMaxConfig []byte

//go:embed configs/moonshot.json
var moonshotConfig []byte

//go:embed configs/minimax-china.json
var miniMaxChinaConfig []byte

//go:embed configs/nebius.json
var nebiusConfig []byte

//go:embed configs/neuralwatt.json
var neuralwattConfig []byte

//go:embed configs/openai.json
var openAIConfig []byte

//go:embed configs/opencode-go.json
var gatewayGoConfig []byte

//go:embed configs/opencode-zen.json
var gatewayZenConfig []byte

//go:embed configs/openrouter.json
var openRouterConfig []byte

//go:embed configs/nvidia-nim.json
var nvidiaNIMConfig []byte

//go:embed configs/qiniucloud.json
var qiniuCloudConfig []byte

//go:embed configs/qiniu-token-plan.json
var qiniuTokenPlanConfig []byte

//go:embed configs/scaleway.json
var scalewayConfig []byte

//go:embed configs/synthetic.json
var syntheticConfig []byte

//go:embed configs/vercel.json
var vercelConfig []byte

//go:embed configs/venice.json
var veniceConfig []byte

//go:embed configs/vertexai.json
var vertexAIConfig []byte

//go:embed configs/xai.json
var xAIConfig []byte

//go:embed configs/zai.json
var zAIConfig []byte

//go:embed configs/zhipu.json
var zhipuConfig []byte

//go:embed configs/zhipu-coding.json
var zhipuCodingConfig []byte

// ProviderFunc is a function that returns a Provider.
type ProviderFunc func() catwalk.Provider

var providerRegistry = []ProviderFunc{
	// Let's keep the main providers at the top.
	anthropicProvider,
	openAIProvider,
	geminiProvider,
	xiaomiProvider,
	alibabaCodingProvider,
	alibabaCodingCNProvider,
	alibabaTokenPlanSGPProvider,
	alibabaTokenPlanCNProvider,
	alibabaTokenPlanTeamSGPProvider,
	alibabaTokenPlanTeamCNProvider,
	miniMaxMPlanProvider,
	zaiAPIProvider,
	xiaomiPlanSGPProvider,
	xiaomiPlanAMSProvider,
	xiaomiPlanCNProvider,
	xAIProvider,
	zAIProvider,
	kimiCodingProvider,
	kimiCodingGlobalProvider,
	kimiCodeProvider,
	miniMaxPlanProvider,
	miniMaxPlanCNProvider,
	miniMaxProvider,
	miniMaxChinaProvider,
	miniMaxCodingProvider,
	moonshotProvider,
	syntheticProvider,
	claudeProvider,
	grokWebProvider,
	windsurfProvider,
	jetbrainsProvider,
	augmentProvider,
	factoryProvider,
	coderabbitProvider,
	zedProvider,
	museProvider,
	commandCodeProvider,
	metaAPIProvider,
	mistralProvider,
	cohereProvider,
	ampProvider,
	vercelV0Provider,
	boltProvider,
	perplexityProvider,
	perplexityAgentProvider,
	nebiusUSNorthProvider,
	phindProvider,
	codexIdeProvider,
	yiProvider,

	// The remaining will be in alphabetical order.
	aiHubMixProvider,
	alibabaSingaporeProvider,
	alibabaUnitedStatesProvider,
	antigravityProvider,
	atlasCloudProvider,
	basetenProvider,
	avianProvider,
	azureProvider,
	bedrockUnitedStatesProvider,
	bedrockEuropeProvider,
	bedrockOpenAIProvider,
	cerebrasProvider,
	chatGPTProvider,
	chutesProvider,
	copilotProvider,
	cortecsProvider,
	deepSeekProvider,
	fireworksProvider,
	groqProvider,
	huggingFaceProvider,
	ioNetProvider,
	nebiusProvider,
	neuralwattProvider,
	nvidiaNIMProvider,
	gatewayGoProvider,
	gatewayZenProvider,
	openRouterProvider,
	qiniuCloudProvider,
	qiniuTokenPlanProvider,
	scalewayProvider,
	vercelProvider,
	veniceProvider,
	vertexAIProvider,
	zhipuProvider,
	zhipuCodingProvider,
}

// GetAll returns all registered providers.
func GetAll() []catwalk.Provider {
	providers := make([]catwalk.Provider, 0, len(providerRegistry))
	now := time.Now()
	for _, providerFunc := range providerRegistry {
		p := providerFunc()
		if catwalk.UnavailableProviderReason(p.Type, p.ID) == "" {
			providers = append(providers, p.SelectableAt(now))
		}
	}
	return providers
}

var catalogLifecycleRules = sync.OnceValue(func() map[catwalk.InferenceProvider]map[string]catwalk.ModelLifecycle {
	rules := make(map[catwalk.InferenceProvider]map[string]catwalk.ModelLifecycle)
	for _, load := range providerRegistry {
		p := load()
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

func bedrockOpenAIProvider() catwalk.Provider {
	return loadProviderFromConfig(bedrockOpenAIConfig)
}

func metaAPIProvider() catwalk.Provider {
	return loadProviderFromConfig(metaAPIConfig)
}

func loadProviderFromConfig(configData []byte) catwalk.Provider {
	var p catwalk.Provider
	if err := json.Unmarshal(configData, &p); err != nil {
		log.Printf("Error loading provider config: %v", err)
		return catwalk.Provider{}
	}
	return p
}

func aiHubMixProvider() catwalk.Provider {
	return loadProviderFromConfig(aiHubMixConfig)
}

func alibabaSingaporeProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaSingaporeConfig)
}

func alibabaUnitedStatesProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaUnitedStatesConfig)
}

func antigravityProvider() catwalk.Provider {
	return loadProviderFromConfig(antigravityConfig)
}

func anthropicProvider() catwalk.Provider {
	return loadProviderFromConfig(anthropicConfig)
}

func xiaomiProvider() catwalk.Provider {
	return loadProviderFromConfig(xiaomiConfig)
}

func alibabaCodingProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaCodingConfig)
}

func alibabaCodingCNProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaCodingCNConfig)
}

func alibabaTokenPlanSGPProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaTokenPlanSGPConfig)
}

func alibabaTokenPlanCNProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaTokenPlanCNConfig)
}

func alibabaTokenPlanTeamSGPProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaTokenPlanTeamSGPConfig)
}

func alibabaTokenPlanTeamCNProvider() catwalk.Provider {
	return loadProviderFromConfig(alibabaTokenPlanTeamCNConfig)
}

func miniMaxMPlanProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxMPlanConfig)
}

func zaiAPIProvider() catwalk.Provider {
	return loadProviderFromConfig(zaiAPIConfig)
}

func xiaomiPlanCNProvider() catwalk.Provider {
	return loadProviderFromConfig(xiaomiPlanCNConfig)
}

func xiaomiPlanSGPProvider() catwalk.Provider {
	return loadProviderFromConfig(xiaomiPlanSGPConfig)
}

func xiaomiPlanAMSProvider() catwalk.Provider {
	return loadProviderFromConfig(xiaomiPlanAMSConfig)
}

func atlasCloudProvider() catwalk.Provider {
	return loadProviderFromConfig(atlasCloudConfig)
}

func basetenProvider() catwalk.Provider {
	return loadProviderFromConfig(basetenConfig)
}

func avianProvider() catwalk.Provider {
	return loadProviderFromConfig(avianConfig)
}

func azureProvider() catwalk.Provider {
	return loadProviderFromConfig(azureConfig)
}

func bedrockUnitedStatesProvider() catwalk.Provider {
	return loadProviderFromConfig(bedrockUnitedStatesConfig)
}

func bedrockEuropeProvider() catwalk.Provider {
	return loadProviderFromConfig(bedrockEuropeConfig)
}

func cerebrasProvider() catwalk.Provider {
	return loadProviderFromConfig(cerebrasConfig)
}

func chatGPTProvider() catwalk.Provider {
	return loadProviderFromConfig(chatGPTConfig)
}

func chutesProvider() catwalk.Provider {
	return loadProviderFromConfig(chutesConfig)
}

func copilotProvider() catwalk.Provider {
	return loadProviderFromConfig(copilotConfig)
}

func cortecsProvider() catwalk.Provider {
	return loadProviderFromConfig(cortecsConfig)
}

func deepSeekProvider() catwalk.Provider {
	return loadProviderFromConfig(deepSeekConfig)
}

func fireworksProvider() catwalk.Provider {
	return loadProviderFromConfig(fireworksConfig)
}

func geminiProvider() catwalk.Provider {
	return loadProviderFromConfig(geminiConfig)
}

func groqProvider() catwalk.Provider {
	return loadProviderFromConfig(groqConfig)
}

func huggingFaceProvider() catwalk.Provider {
	return loadProviderFromConfig(huggingFaceConfig)
}

func ioNetProvider() catwalk.Provider {
	return loadProviderFromConfig(ioNetConfig)
}

func kimiCodingProvider() catwalk.Provider {
	return loadProviderFromConfig(kimiCodingConfig)
}

func kimiCodeProvider() catwalk.Provider {
	return loadProviderFromConfig(kimiCodeConfig)
}

func miniMaxPlanProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxPlanConfig)
}

func miniMaxPlanCNProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxPlanCNConfig)
}

func kimiCodingGlobalProvider() catwalk.Provider {
	return loadProviderFromConfig(kimiCodingGlobalConfig)
}

func miniMaxProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxConfig)
}

func miniMaxCodingProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxCodingConfig)
}

func claudeProvider() catwalk.Provider {
	return loadProviderFromConfig(claudeConfig)
}

func grokWebProvider() catwalk.Provider {
	return loadProviderFromConfig(grokWebConfig)
}

func windsurfProvider() catwalk.Provider {
	return loadProviderFromConfig(windsurfConfig)
}

func jetbrainsProvider() catwalk.Provider {
	return loadProviderFromConfig(jetbrainsConfig)
}

func augmentProvider() catwalk.Provider {
	return loadProviderFromConfig(augmentConfig)
}

func factoryProvider() catwalk.Provider {
	return loadProviderFromConfig(factoryConfig)
}

func coderabbitProvider() catwalk.Provider {
	return loadProviderFromConfig(coderabbitConfig)
}

func zedProvider() catwalk.Provider {
	return loadProviderFromConfig(zedConfig)
}

func museProvider() catwalk.Provider {
	return loadProviderFromConfig(museConfig)
}

func commandCodeProvider() catwalk.Provider {
	return loadProviderFromConfig(commandCodeConfig)
}

func mistralProvider() catwalk.Provider {
	return loadProviderFromConfig(mistralConfig)
}

func cohereProvider() catwalk.Provider {
	return loadProviderFromConfig(cohereConfig)
}

func ampProvider() catwalk.Provider {
	return loadProviderFromConfig(ampConfig)
}

func vercelV0Provider() catwalk.Provider {
	return loadProviderFromConfig(vercelV0Config)
}

func boltProvider() catwalk.Provider {
	return loadProviderFromConfig(boltConfig)
}

func perplexityProvider() catwalk.Provider {
	return loadProviderFromConfig(perplexityConfig)
}

func perplexityAgentProvider() catwalk.Provider {
	return loadProviderFromConfig(perplexityAgentConfig)
}

func nebiusUSNorthProvider() catwalk.Provider {
	return loadProviderFromConfig(nebiusUSNorthConfig)
}

func phindProvider() catwalk.Provider {
	return loadProviderFromConfig(phindConfig)
}

func codexIdeProvider() catwalk.Provider {
	return loadProviderFromConfig(codexIdeConfig)
}

func yiProvider() catwalk.Provider {
	return loadProviderFromConfig(yiConfig)
}

func miniMaxChinaProvider() catwalk.Provider {
	return loadProviderFromConfig(miniMaxChinaConfig)
}

func moonshotProvider() catwalk.Provider {
	return loadProviderFromConfig(moonshotConfig)
}

func nebiusProvider() catwalk.Provider {
	return loadProviderFromConfig(nebiusConfig)
}

func neuralwattProvider() catwalk.Provider {
	return loadProviderFromConfig(neuralwattConfig)
}

func nvidiaNIMProvider() catwalk.Provider {
	return loadProviderFromConfig(nvidiaNIMConfig)
}

func openAIProvider() catwalk.Provider {
	return loadProviderFromConfig(openAIConfig)
}

func gatewayGoProvider() catwalk.Provider {
	return loadProviderFromConfig(gatewayGoConfig)
}

func gatewayZenProvider() catwalk.Provider {
	return loadProviderFromConfig(gatewayZenConfig)
}

func openRouterProvider() catwalk.Provider {
	return loadProviderFromConfig(openRouterConfig)
}

func qiniuCloudProvider() catwalk.Provider {
	return loadProviderFromConfig(qiniuCloudConfig)
}

func qiniuTokenPlanProvider() catwalk.Provider {
	return loadProviderFromConfig(qiniuTokenPlanConfig)
}

func scalewayProvider() catwalk.Provider {
	return loadProviderFromConfig(scalewayConfig)
}

func syntheticProvider() catwalk.Provider {
	return loadProviderFromConfig(syntheticConfig)
}

func vercelProvider() catwalk.Provider {
	return loadProviderFromConfig(vercelConfig)
}

func veniceProvider() catwalk.Provider {
	return loadProviderFromConfig(veniceConfig)
}

func vertexAIProvider() catwalk.Provider {
	return loadProviderFromConfig(vertexAIConfig)
}

func xAIProvider() catwalk.Provider {
	return loadProviderFromConfig(xAIConfig)
}

func zAIProvider() catwalk.Provider {
	return loadProviderFromConfig(zAIConfig)
}

func zhipuProvider() catwalk.Provider {
	return loadProviderFromConfig(zhipuConfig)
}

func zhipuCodingProvider() catwalk.Provider {
	return loadProviderFromConfig(zhipuCodingConfig)
}
