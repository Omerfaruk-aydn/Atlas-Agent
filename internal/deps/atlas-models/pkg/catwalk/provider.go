package catwalk

// Type represents the type of AI provider.
type Type string

// UnavailableProviderReason reports unsupported adapters and built-in connections.
func UnavailableProviderReason(t Type, ids ...InferenceProvider) string {
	for _, id := range ids {
		switch id {
		case "amp", "bolt", "phind":
			return "no verified model-inference endpoint is available for this built-in connection"
		case "codex-ide":
			return "use openai for API-key billing or chatgpt for Codex account sign-in"
		case InferenceProviderAlibabaTeamSGP:
			return "the published Team Plan is Beijing-only; use the verified China connection or a custom endpoint confirmed by your subscription"
		}
	}
	switch t {
	case TypeWindsurf, TypeJetBrains, TypeAugment,
		TypeFactory, TypeCodeRabbit, TypeZed:
		return "model calls are not implemented for this account provider"
	default:
		return ""
	}
}

// All the supported AI provider types.
const (
	TypeOpenAI       Type = "openai"
	TypeOpenAICompat Type = "openai-compat"
	TypeOpenRouter   Type = "openrouter"
	TypeVercel       Type = "vercel"
	TypeAnthropic    Type = "anthropic"
	TypeGoogle       Type = "google"
	TypeAzure        Type = "azure"
	TypeBedrock      Type = "bedrock"
	TypeVertexAI     Type = "google-vertex"
	TypeAntigravity  Type = "antigravity"
	TypeClaude       Type = "claude"
	TypeWindsurf     Type = "windsurf"
	TypeJetBrains    Type = "jetbrains"
	TypeAugment      Type = "augment"
	TypeFactory      Type = "factory"
	TypeCodeRabbit   Type = "coderabbit"
	TypeZed          Type = "zed"
	TypeMuse         Type = "muse"
	TypeCommandCode  Type = "commandcode"
)

// Coding-plan provider types: these are the custom protocol adapters
// Atlas-Agent ships for subscription plans whose public API is either
// not documented (claude.ai console, codeium-backed
// Windsurf) or routed through a JWT exchange (JetBrains AI). Each one
// is implemented as its own fantasy.Provider under
// internal/deps/atlas-llm/providers/<name> and wired into the
// coordinator by Type. Adding a new coding plan = (1) add a Type
// constant, (2) implement a provider package, (3) add a case to
// buildProvider in coordinator.go, (4) add a login subcommand.

// InferenceProvider represents the inference provider identifier.
type InferenceProvider string

// All the inference providers supported by the system.
const (
	InferenceProviderOpenAI           InferenceProvider = "openai"
	InferenceProviderAnthropic        InferenceProvider = "anthropic"
	InferenceProviderSynthetic        InferenceProvider = "synthetic"
	InferenceProviderGemini           InferenceProvider = "gemini"
	InferenceProviderAzure            InferenceProvider = "azure"
	InferenceProviderBedrock          InferenceProvider = "bedrock"
	InferenceProviderBedrockEurope    InferenceProvider = "bedrock-europe"
	InferenceProviderBedrockOpenAI    InferenceProvider = "bedrock-openai"
	InferenceProviderVertexAI         InferenceProvider = "vertexai"
	InferenceProviderXAI              InferenceProvider = "xai"
	InferenceProviderZAI              InferenceProvider = "zai"
	InferenceProviderDeepSeek         InferenceProvider = "deepseek"
	InferenceProviderXiaomi           InferenceProvider = "xiaomi"
	InferenceProviderAlibabaCoding    InferenceProvider = "alibaba-coding"
	InferenceProviderAlibabaCodingCN  InferenceProvider = "alibaba-coding-cn"
	InferenceProviderAlibabaPlanSGP   InferenceProvider = "alibaba-token-plan-sgp"
	InferenceProviderAlibabaPlanCN    InferenceProvider = "alibaba-token-plan-cn"
	InferenceProviderAlibabaTeamSGP   InferenceProvider = "alibaba-token-plan-team-sgp"
	InferenceProviderAlibabaTeamCN    InferenceProvider = "alibaba-token-plan-team-cn"
	InferenceProviderMiniMaxMPlan     InferenceProvider = "minimax-m-plan"
	InferenceProviderZAIAPI           InferenceProvider = "zai-api"
	InferenceProviderXiaomiPlanCN     InferenceProvider = "xiaomi-token-plan-cn"
	InferenceProviderXiaomiPlanSGP    InferenceProvider = "xiaomi-token-plan-sgp"
	InferenceProviderXiaomiPlanAMS    InferenceProvider = "xiaomi-token-plan-ams"
	InferenceProviderZhipu            InferenceProvider = "zhipu"
	InferenceProviderZhipuCoding      InferenceProvider = "zhipu-coding"
	InferenceProviderGROQ             InferenceProvider = "groq"
	InferenceProviderOpenRouter       InferenceProvider = "openrouter"
	InferenceProviderCerebras         InferenceProvider = "cerebras"
	InferenceProviderVenice           InferenceProvider = "venice"
	InferenceProviderChutes           InferenceProvider = "chutes"
	InferenceProviderHuggingFace      InferenceProvider = "huggingface"
	InferenceAIHubMix                 InferenceProvider = "aihubmix"
	InferenceKimiCoding               InferenceProvider = "kimi-coding"
	InferenceKimiCodingGlobal         InferenceProvider = "kimi-coding-global"
	InferenceProviderKimiCode         InferenceProvider = "kimi-code"
	InferenceProviderMiniMaxPlan      InferenceProvider = "minimax-plan"
	InferenceProviderMiniMaxPlanCN    InferenceProvider = "minimax-plan-cn"
	InferenceProviderCopilot          InferenceProvider = "copilot"
	InferenceProviderChatGPT          InferenceProvider = "chatgpt"
	InferenceProviderAntigravity      InferenceProvider = "antigravity"
	InferenceProviderClaude           InferenceProvider = "claude"
	InferenceProviderGrokWeb          InferenceProvider = "grok-web"
	InferenceProviderWindsurf         InferenceProvider = "windsurf"
	InferenceProviderJetBrains        InferenceProvider = "jetbrains"
	InferenceProviderAugment          InferenceProvider = "augment"
	InferenceProviderFactory          InferenceProvider = "factory"
	InferenceProviderCodeRabbit       InferenceProvider = "coderabbit"
	InferenceProviderZed              InferenceProvider = "zed"
	InferenceProviderMuse             InferenceProvider = "muse"
	InferenceProviderMetaAPI          InferenceProvider = "meta-api"
	InferenceProviderPerplexityAgent  InferenceProvider = "perplexity-agent"
	InferenceProviderCortecs          InferenceProvider = "cortecs"
	InferenceProviderVercel           InferenceProvider = "vercel"
	InferenceProviderMiniMax          InferenceProvider = "minimax"
	InferenceProviderMiniMaxChina     InferenceProvider = "minimax-china"
	InferenceProviderIoNet            InferenceProvider = "ionet"
	InferenceProviderQiniuCloud       InferenceProvider = "qiniucloud"
	InferenceProviderQiniuTokenPlan   InferenceProvider = "qiniu-token-plan"
	InferenceProviderAvian            InferenceProvider = "avian"
	InferenceProviderNebius           InferenceProvider = "nebius"
	InferenceProviderNebiusUSNorth1   InferenceProvider = "nebius-us-north1"
	InferenceProviderNeuralwatt       InferenceProvider = "neuralwatt"
	InferenceProviderOpenCodeZen      InferenceProvider = "opencode-zen"
	InferenceProviderOpenCodeGo       InferenceProvider = "opencode-go"
	InferenceProviderAlibabaSingapore InferenceProvider = "alibaba-singapore"
	InferenceProviderAlibabaUS        InferenceProvider = "alibaba-us"
	InferenceProviderFireworks        InferenceProvider = "fireworks"
	InferenceProviderBaseten          InferenceProvider = "baseten"
	InferenceProviderMoonshot         InferenceProvider = "moonshot"
	InferenceProviderAtlasCloud       InferenceProvider = "atlascloud"
	InferenceProviderNvidiaNIM        InferenceProvider = "nvidia-nim"
	InferenceProviderCommandCode      InferenceProvider = "commandcode"
)

// Provider represents an AI provider configuration.
type Provider struct {
	Name                string            `json:"name"`
	ID                  InferenceProvider `json:"id"`
	APIKey              string            `json:"api_key,omitempty"`
	APIEndpoint         string            `json:"api_endpoint,omitempty"`
	Type                Type              `json:"type,omitempty"`
	DefaultLargeModelID string            `json:"default_large_model_id,omitempty"`
	DefaultSmallModelID string            `json:"default_small_model_id,omitempty"`
	Models              []Model           `json:"models,omitempty"`
	DefaultHeaders      map[string]string `json:"default_headers,omitempty"`
}

// ModelOptions stores extra options for models.
type ModelOptions struct {
	Temperature      *float64       `json:"temperature,omitempty"`
	TopP             *float64       `json:"top_p,omitempty"`
	TopK             *int64         `json:"top_k,omitempty"`
	FrequencyPenalty *float64       `json:"frequency_penalty,omitempty"`
	PresencePenalty  *float64       `json:"presence_penalty,omitempty"`
	ProviderOptions  map[string]any `json:"provider_options,omitempty"`
}

// Model represents an AI model configuration.
type Model struct {
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	CostPer1MIn            float64  `json:"cost_per_1m_in"`
	CostPer1MOut           float64  `json:"cost_per_1m_out"`
	CostPer1MInCached      float64  `json:"cost_per_1m_in_cached"`
	CostPer1MOutCached     float64  `json:"cost_per_1m_out_cached"`
	ContextWindow          int64    `json:"context_window"`
	DefaultMaxTokens       int64    `json:"default_max_tokens"`
	CanReason              bool     `json:"can_reason"`
	ReasoningLevels        []string `json:"reasoning_levels,omitempty"`
	DefaultReasoningEffort string   `json:"default_reasoning_effort,omitempty"`
	SupportsImages         bool     `json:"supports_attachments"`
	// Free marks a model the provider gives away (no per-token charge and
	// no plan required). It is display-only: the terminal appends "(FREE)"
	// to the model's name for it.
	Free      bool            `json:"free,omitempty"`
	Options   ModelOptions    `json:"options,omitzero"`
	Lifecycle *ModelLifecycle `json:"lifecycle,omitempty"`
}

// KnownProviders returns all the known inference providers.
func KnownProviders() []InferenceProvider {
	return []InferenceProvider{
		InferenceProviderOpenAI,
		InferenceProviderDeepSeek,
		InferenceProviderXiaomi,
		InferenceProviderAlibabaCoding,
		InferenceProviderAlibabaCodingCN,
		InferenceProviderAlibabaPlanSGP,
		InferenceProviderAlibabaPlanCN,
		InferenceProviderAlibabaTeamSGP,
		InferenceProviderAlibabaTeamCN,
		InferenceProviderMiniMaxMPlan,
		InferenceProviderZAIAPI,
		InferenceProviderXiaomiPlanCN,
		InferenceProviderXiaomiPlanSGP,
		InferenceProviderXiaomiPlanAMS,
		InferenceProviderSynthetic,
		InferenceProviderAnthropic,
		InferenceProviderGemini,
		InferenceProviderAzure,
		InferenceProviderBedrock,
		InferenceProviderBedrockEurope,
		InferenceProviderBedrockOpenAI,
		InferenceProviderMetaAPI,
		InferenceProviderPerplexityAgent,
		InferenceProviderVertexAI,
		InferenceProviderXAI,
		InferenceProviderZAI,
		InferenceProviderZhipu,
		InferenceProviderZhipuCoding,
		InferenceProviderGROQ,
		InferenceProviderOpenRouter,
		InferenceProviderCerebras,
		InferenceProviderVenice,
		InferenceProviderChutes,
		InferenceProviderHuggingFace,
		InferenceAIHubMix,
		InferenceKimiCoding,
		InferenceKimiCodingGlobal,
		InferenceProviderCopilot,
		InferenceProviderChatGPT,
		InferenceProviderCortecs,
		InferenceProviderVercel,
		InferenceProviderMiniMax,
		InferenceProviderMiniMaxChina,
		InferenceProviderQiniuCloud,
		InferenceProviderQiniuTokenPlan,
		InferenceProviderAvian,
		InferenceProviderNebius,
		InferenceProviderNebiusUSNorth1,
		InferenceProviderNeuralwatt,
		InferenceProviderOpenCodeZen,
		InferenceProviderOpenCodeGo,
		InferenceProviderFireworks,
		InferenceProviderBaseten,
		InferenceProviderMoonshot,
		InferenceProviderAtlasCloud,
		InferenceProviderNvidiaNIM,
		InferenceProviderCommandCode,
	}
}

// KnownProviderTypes returns all the known inference providers types.
func KnownProviderTypes() []Type {
	return []Type{
		TypeOpenAI,
		TypeOpenAICompat,
		TypeOpenRouter,
		TypeVercel,
		TypeAnthropic,
		TypeGoogle,
		TypeAzure,
		TypeBedrock,
		TypeVertexAI,
		TypeAntigravity,
		TypeClaude,
		TypeWindsurf,
		TypeJetBrains,
		TypeAugment,
		TypeFactory,
		TypeCodeRabbit,
		TypeZed,
		TypeMuse,
		TypeCommandCode,
	}
}
