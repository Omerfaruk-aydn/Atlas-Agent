package config

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/copilot"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/kimi"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/speech"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
	"github.com/invopop/jsonschema"
)

const (
	appName = "atlas"
	// legacyAppName is what this program was called before the rebrand. Every
	// on-disk name it produced is still read; see legacy.go for the rule.
	legacyAppName        = "Atlas-Agent"
	defaultDataDirectory = "." + appName
	defaultInitializeAs  = "AGENTS.md"
)

var defaultContextPaths = []string{
	".github/copilot-instructions.md",
	".cursorrules",
	".cursor/rules/",
	"CLAUDE.md",
	"CLAUDE.local.md",
	"GEMINI.md",
	"gemini.md",
	"atlas.md",
	"atlas.local.md",
	"Atlas.md",
	"Atlas.local.md",
	"ATLAS.md",
	"ATLAS.local.md",
	// Kept so a project that already carries a context file under the old
	// name goes on being read.
	"Atlas-Agent.md",
	"Atlas-Agent.local.md",
	"Atlas-Agent.md",
	"Atlas-Agent.local.md",
	"ATLAS-AGENT.md",
	"ATLAS-AGENT.local.md",
	"AGENTS.md",
	"agents.md",
	"Agents.md",
}

type SelectedModelType string

// String returns the string representation of the [SelectedModelType].
func (s SelectedModelType) String() string {
	return string(s)
}

const (
	SelectedModelTypeLarge SelectedModelType = "large"
	SelectedModelTypeSmall SelectedModelType = "small"
)

// Valid reports whether s names a model type an agent can be routed to.
func (s SelectedModelType) Valid() bool {
	return s == SelectedModelTypeLarge || s == SelectedModelTypeSmall
}

const (
	AgentCoder string = "coder"
	AgentTask  string = "task"
)

// ReasoningEffortAuto instructs the agent to choose reasoning effort
// dynamically per turn based on the incoming task complexity.
const ReasoningEffortAuto = "auto"

type SelectedModel struct {
	// The model id as used by the provider API.
	// Required.
	Model string `json:"model" jsonschema:"required,description=The model ID as used by the provider API,example=gpt-4o"`
	// The model provider, same as the key/id used in the providers config.
	// Required.
	Provider string `json:"provider" jsonschema:"required,description=The model provider ID that matches a key in the providers config,example=openai"`

	// Only used by models that use the openai provider and need this set.
	ReasoningEffort string `json:"reasoning_effort,omitempty" jsonschema:"description=Reasoning effort level for OpenAI models that support it,enum=auto,enum=low,enum=medium,enum=high"`

	// Used by anthropic models that can reason to indicate if the model should think.
	Think bool `json:"think,omitempty" jsonschema:"description=Enable thinking mode for Anthropic models that support reasoning"`

	// Overrides the default model configuration.
	MaxTokens        int64    `json:"max_tokens,omitempty" jsonschema:"description=Maximum number of tokens for model responses,maximum=200000,example=4096"`
	Temperature      *float64 `json:"temperature,omitempty" jsonschema:"description=Sampling temperature,minimum=0,maximum=1,example=0.7"`
	TopP             *float64 `json:"top_p,omitempty" jsonschema:"description=Top-p (nucleus) sampling parameter,minimum=0,maximum=1,example=0.9"`
	TopK             *int64   `json:"top_k,omitempty" jsonschema:"description=Top-k sampling parameter"`
	FrequencyPenalty *float64 `json:"frequency_penalty,omitempty" jsonschema:"description=Frequency penalty to reduce repetition"`
	PresencePenalty  *float64 `json:"presence_penalty,omitempty" jsonschema:"description=Presence penalty to increase topic diversity"`

	// Override provider specific options.
	ProviderOptions map[string]any `json:"provider_options,omitempty" jsonschema:"description=Additional provider-specific options for the model"`
}

type ProviderConfig struct {
	// The provider's id.
	ID string `json:"id,omitempty" jsonschema:"description=Unique identifier for the provider,example=openai"`
	// The provider's name, used for display purposes.
	Name string `json:"name,omitempty" jsonschema:"description=Human-readable name for the provider,example=OpenAI"`
	// The provider's API endpoint.
	BaseURL string `json:"base_url,omitempty" jsonschema:"description=Base URL for the provider's API,format=uri,example=https://api.openai.com/v1"`
	// The provider type, e.g. "openai", "anthropic", etc. if empty it defaults to openai.
	Type catwalk.Type `json:"type,omitempty" jsonschema:"description=Provider type that determines the API format,default=openai"`
	// The provider's API key.
	APIKey string `json:"api_key,omitempty" jsonschema:"description=API key for authentication with the provider,example=$OPENAI_API_KEY"`
	// APIKeys lists additional API keys for this same provider -- separate
	// accounts or subscriptions -- rotated in round-robin order across
	// separate sessions/model builds (session affinity: a running session
	// keeps whichever key it started with). When one key's quota runs out
	// mid-turn with no further model fallback configured, the next
	// session or turn against this provider tries the next key in line
	// instead of the one that just got rate-limited.
	APIKeys []string `json:"api_keys,omitempty" jsonschema:"description=Additional API keys for this provider (separate accounts/subscriptions)\\, rotated round-robin across sessions,example=[\"$OPENAI_API_KEY_2\"\\,\"$OPENAI_API_KEY_3\"]"`
	// Accounts holds further signed-in accounts or keys for this same
	// provider, keyed by a stable slot id (see AccountSlot). The top-level
	// api_key/oauth pair stays the first account. When the account in use
	// runs out of quota, requests move to the next one without the user
	// noticing; see internal/agent/account_pool.go.
	Accounts map[string]ProviderAccount `json:"accounts,omitempty" jsonschema:"description=Additional accounts for this provider (separate subscriptions or OAuth sign-ins)\\, used in order when the current one runs out of quota"`
	// AccountStrategy picks how accounts share the load: "sticky" (the
	// default) stays on one account until it runs out, "round_robin"
	// starts each new session on the next account.
	AccountStrategy string `json:"account_strategy,omitempty" jsonschema:"enum=sticky,enum=round_robin,description=How additional accounts share the load,default=sticky"`
	// The original API key template before resolution (for re-resolution on auth errors).
	APIKeyTemplate string `json:"-"`
	// OAuthToken for providers that use OAuth2 authentication.
	OAuthToken *oauth.Token `json:"oauth,omitempty" jsonschema:"description=OAuth2 token for authentication with the provider"`
	// Marks the provider as disabled.
	Disable bool `json:"disable,omitempty" jsonschema:"description=Whether this provider is disabled,default=false"`

	// Custom system prompt prefix.
	SystemPromptPrefix string `json:"system_prompt_prefix,omitempty" jsonschema:"description=Custom prefix to add to system prompts for this provider"`

	// Extra headers to send with each request to the provider. Values
	// run through shell expansion at config-load time, so $VAR and
	// $(cmd) work the same way they do in MCP headers. A header whose
	// value resolves to the empty string (unset bare $VAR under
	// lenient nounset, $(echo), or literal "") is omitted from the
	// outgoing request rather than sent as "Header:".
	ExtraHeaders map[string]string `json:"extra_headers,omitempty" jsonschema:"description=Additional HTTP headers to send with requests"`
	// ExtraBody is merged verbatim into OpenAI-compatible request
	// bodies. String values are NOT shell-expanded: this is a plain
	// JSON passthrough so that arbitrary provider-extension fields
	// (numbers, nested objects, booleans) round-trip without a
	// recursive walker guessing at intent. If you need an env-var-
	// driven value at request time, put it in extra_headers, or in
	// the provider's top-level api_key / base_url, all of which do
	// expand.
	ExtraBody map[string]any `json:"extra_body,omitempty" jsonschema:"description=Additional fields to include in request bodies\\, only works with openai-compatible providers"`

	ProviderOptions map[string]any `json:"provider_options,omitempty" jsonschema:"description=Additional provider-specific options for this provider"`

	// OpenCodeTransport selects direct API or genuine CLI inference for Zen.
	// Auto uses CLI for free models at the official endpoint only.
	OpenCodeTransport  string `json:"opencode_transport,omitempty" jsonschema:"enum=auto,enum=api,enum=cli,description=OpenCode Zen inference transport,default=auto"`
	OpenCodeExecutable string `json:"opencode_executable,omitempty" jsonschema:"description=Optional native executable path for OpenCode CLI"`

	// Used to pass extra parameters to the provider.
	ExtraParams map[string]string `json:"-"`

	// AWSAuthRefresh is a shell command run when Bedrock returns a
	// credential error. Output is discarded to avoid corrupting the TUI.
	AWSAuthRefresh string `json:"aws_auth_refresh,omitempty" jsonschema:"description=Shell command to run when AWS credentials expire (Bedrock only)."`

	// Skip cost accumulation for this provider when using subscription or flat rate billing.
	FlatRate bool `json:"flat_rate,omitempty" jsonschema:"description=Flat-rate mode for this provider"`

	// AutoDiscoverModels controls model discovery via /v1/models endpoint.
	// When Models is empty and this is nil or true, Atlas-Agent auto-discovers
	// models. When true and Models is non-empty, discovered models are
	// merged in (user-specified models take precedence). When false,
	// only explicitly listed models are used.
	AutoDiscoverModels *bool `json:"discover_models,omitempty" jsonschema:"description=Auto-discover models from /v1/models endpoint. When true with existing models they are merged (yours win),default=true"`

	// The provider models
	Models []catwalk.Model `json:"models,omitempty" jsonschema:"description=List of models available from this provider"`

	// AccountModels reports that Models was narrowed to what the signed-in
	// account may use, so pickers must not add catalog models back. It is
	// set at load time and never read from a config file.
	AccountModels bool `json:"account_models,omitempty" jsonschema:"-"`

	// AccountModelIDs lists, per account slot, the models that account's
	// plan may use, for the accounts whose list is known. A provider with
	// several accounts lists in Models every model at least one of them
	// may use. It is set at load time and never read from a config file.
	AccountModelIDs map[string][]string `json:"account_model_ids,omitempty" jsonschema:"-"`
}

// AccountAllows reports whether the account in slot may use modelID. An
// account whose model list is unknown may use every model.
func (c ProviderConfig) AccountAllows(slot, modelID string) bool {
	ids, known := c.AccountModelIDs[slot]
	return !known || slices.Contains(ids, modelID)
}

// ToProvider converts the [ProviderConfig] to a [catwalk.Provider].
func (c *ProviderConfig) ToProvider() catwalk.Provider {
	// Convert config provider to provider.Provider format
	provider := catwalk.Provider{
		Name:   c.Name,
		ID:     catwalk.InferenceProvider(c.ID),
		Models: make([]catwalk.Model, len(c.Models)),
	}

	// Convert models
	for i, model := range c.Models {
		provider.Models[i] = catwalk.Model{
			ID:                     model.ID,
			Name:                   model.Name,
			CostPer1MIn:            model.CostPer1MIn,
			CostPer1MOut:           model.CostPer1MOut,
			CostPer1MInCached:      model.CostPer1MInCached,
			CostPer1MOutCached:     model.CostPer1MOutCached,
			ContextWindow:          model.ContextWindow,
			DefaultMaxTokens:       model.DefaultMaxTokens,
			CanReason:              model.CanReason,
			ReasoningLevels:        model.ReasoningLevels,
			DefaultReasoningEffort: model.DefaultReasoningEffort,
			SupportsImages:         model.SupportsImages,
		}
	}

	return provider
}

func (c *ProviderConfig) SetupGitHubCopilot() {
	maps.Copy(c.ExtraHeaders, copilot.Headers())
}

// SetupChatGPT configures the extra headers a ChatGPT (Codex) OAuth
// session needs against the chatgpt.com backend: the signed-in account id
// so requests are billed against that subscription, and an originator tag
// identifying this client the way the official Codex CLI does.
func (c *ProviderConfig) SetupChatGPT() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraHeaders["chatgpt-account-id"] = c.OAuthToken.AccountID
	}
	c.ExtraHeaders["originator"] = "codex_cli_rs"
}

// SetupKimiCode configures the X-Msh-* identification headers a Kimi Code
// OAuth session sends on every inference request, mirroring the official
// Kimi Code CLI. The OAuth access token itself is the bearer key.
func (c *ProviderConfig) SetupKimiCode() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	maps.Copy(c.ExtraHeaders, kimi.Headers())
}

func init() {
	// The Kimi device id lives next to the global data file.
	kimi.DataDir = func() string { return filepath.Dir(GlobalConfigData()) }
}

// SetupAntigravity records the Cloud project id a signed-in Antigravity
// (Google AI Pro/Ultra) account was assigned or provisioned with, and the
// Client-Metadata/User-Agent headers its Cloud Code backend expects on
// every model request.
func (c *ProviderConfig) SetupAntigravity() {
	if c.OAuthToken == nil {
		return
	}
	// Migrate the legacy Gemini CLI endpoint to Antigravity's model service.
	if c.BaseURL == "https://cloudcode-pa.googleapis.com" {
		c.BaseURL = "https://daily-cloudcode-pa.googleapis.com"
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	c.ExtraParams["project"] = c.OAuthToken.AccountID
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	maps.Copy(c.ExtraHeaders, antigravity.RequestHeaders())
}

// SetupClaude records the account id a signed-in claude.ai
// (Claude Pro/Max/Team) session was authorized against, and the
// headers the claude.ai console backend expects on every model
// request. The actual request envelope is filled in by the
// claude fantasy.Provider (see internal/deps/atlas-llm/providers/
// claude for the TODO list).
func (c *ProviderConfig) SetupClaude() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	// PlanType carries the subscription tier (e.g. "pro", "max",
	// "team") that claude.ai's billing API expects. Surfaced as a
	// header so a future claude envelope can route accordingly.
	if c.OAuthToken.PlanType != "" {
		c.ExtraHeaders["x-claude-plan"] = c.OAuthToken.PlanType
	}
}

// SetupWindsurf records the account id a signed-in Windsurf
// (Codeium Pro/Teams) session was authorized against. The actual
// request envelope is filled in by the windsurf fantasy.Provider.
func (c *ProviderConfig) SetupWindsurf() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
}

// SetupJetBrains records the subscription tier a signed-in JetBrains
// (Pro/Ultimate) account carries, surfaced as a header so the
// jetbrains fantasy.Provider can route to the right model tier.
func (c *ProviderConfig) SetupJetBrains() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraHeaders == nil {
		c.ExtraHeaders = map[string]string{}
	}
	if c.OAuthToken.PlanType != "" {
		c.ExtraHeaders["x-jetbrains-plan"] = c.OAuthToken.PlanType
	}
}

// SetupAugment records the account id a signed-in Augment Code
// session was authorized against. The actual request envelope is a
// TODO in the augment fantasy.Provider.
func (c *ProviderConfig) SetupAugment() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
}

// SetupFactory records the account id a signed-in Factory AI
// Droids session was authorized against. The actual request
// envelope is a TODO in the factory fantasy.Provider.
func (c *ProviderConfig) SetupFactory() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
}

// SetupCodeRabbit records the account id a signed-in CodeRabbit
// session was authorized against. The actual request envelope is a
// TODO in the coderabbit fantasy.Provider.
func (c *ProviderConfig) SetupCodeRabbit() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
}

// SetupZed records the account id a signed-in Zed Pro session was
// authorized against. The actual request envelope is a TODO in the
// zed fantasy.Provider.
func (c *ProviderConfig) SetupZed() {
	if c.OAuthToken == nil {
		return
	}
	if c.ExtraParams == nil {
		c.ExtraParams = map[string]string{}
	}
	if c.OAuthToken.AccountID != "" {
		c.ExtraParams["account_id"] = c.OAuthToken.AccountID
	}
}

type MCPType string

const (
	MCPStdio MCPType = "stdio"
	MCPSSE   MCPType = "sse"
	MCPHttp  MCPType = "http"
)

type MCPConfig struct {
	Command       string            `json:"command,omitempty" jsonschema:"description=Command to execute for stdio MCP servers,example=npx"`
	Env           map[string]string `json:"env,omitempty" jsonschema:"description=Environment variables to set for the MCP server"`
	Args          []string          `json:"args,omitempty" jsonschema:"description=Arguments to pass to the MCP server command"`
	Type          MCPType           `json:"type" jsonschema:"required,description=Type of MCP connection,enum=stdio,enum=sse,enum=http,default=stdio"`
	URL           string            `json:"url,omitempty" jsonschema:"description=URL for HTTP or SSE MCP servers,format=uri,example=http://localhost:3000/mcp"`
	Disabled      bool              `json:"disabled,omitempty" jsonschema:"description=Whether this MCP server is disabled,default=false"`
	DisabledTools []string          `json:"disabled_tools,omitempty" jsonschema:"description=List of tools from this MCP server to disable,example=get-library-doc"`
	EnabledTools  []string          `json:"enabled_tools,omitempty" jsonschema:"description=Allow list of tools from this MCP server,example=get-library-doc"`
	Timeout       int               `json:"timeout,omitempty" jsonschema:"description=Timeout in seconds for MCP server connections,default=10,example=30,example=60,example=120"`

	// Sessionless marks a server that does not maintain an MCP session (it
	// never issues a Mcp-Session-Id). When true, Atlas-Agent omits the
	// tools/prompts/resources list-changed handlers: the go-sdk opens a
	// SEP-2575 "subscriptions/listen" stream whenever any of those handlers
	// is set, and sessionless streamable-HTTP servers (e.g. GitHub MCP)
	// answer that POST with 404 ("session not found"), which the SDK treats
	// as fatal. The cost is no live list-changed notifications from this
	// server.
	//
	// When nil, Atlas-Agent auto-detects a set of known sessionless servers (see
	// IsSessionless); set it explicitly to override that detection.
	Sessionless *bool `json:"sessionless,omitempty" jsonschema:"description=Mark a sessionless MCP server (no Mcp-Session-Id) so Atlas-Agent skips the subscriptions/listen stream it would otherwise reject. Leave unset to auto-detect known sessionless servers (e.g. GitHub MCP),default=false"`

	// Headers are HTTP headers for HTTP/SSE MCP servers. Values run
	// through shell expansion at MCP startup, so $VAR and $(cmd)
	// work. A header whose value resolves to the empty string (unset
	// bare $VAR under lenient nounset, $(echo), or literal "") is
	// omitted from the outgoing request rather than sent as
	// "Header:".
	Headers map[string]string `json:"headers,omitempty" jsonschema:"description=HTTP headers for HTTP/SSE MCP servers"`

	// OAuth enables the MCP OAuth 2.1 authorization flow for HTTP
	// transport servers. When true, the client uses dynamic client
	// registration and opens a browser for the user to authorize.
	// Tokens are persisted automatically. Only supported for type=http.
	OAuth bool `json:"oauth,omitempty" jsonschema:"description=Enable OAuth 2.1 authorization flow for this MCP server (HTTP transport only),default=false"`

	// OAuthClientID is an optional pre-registered OAuth client ID. Set
	// it for servers that do not support dynamic client registration
	// (e.g. GitHub, Slack) and instead issue client credentials when you
	// register an OAuth app. Values run through shell expansion, so
	// $VAR and $(cmd) work.
	OAuthClientID string `json:"oauth_client_id,omitempty" jsonschema:"description=Pre-registered OAuth client ID for servers without dynamic client registration"`

	// OAuthClientSecret is the optional secret paired with
	// OAuthClientID for confidential clients. Values run through shell
	// expansion, so $VAR and $(cmd) work.
	OAuthClientSecret string `json:"oauth_client_secret,omitempty" jsonschema:"description=Pre-registered OAuth client secret paired with oauth_client_id"`

	// OAuthCallbackPort pins the localhost port used for the OAuth
	// redirect listener. Set this when the OAuth provider requires an
	// exact-match callback URL (e.g. GitHub OAuth Apps). When omitted,
	// Atlas-Agent picks the first free port from its default range.
	OAuthCallbackPort int `json:"oauth_callback_port,omitempty" jsonschema:"description=Fixed localhost port for the OAuth callback, required by providers that enforce exact-match redirect URIs"`

	// OAuthScopes optionally restricts the scopes requested during OAuth.
	// When empty, Atlas-Agent requests every scope advertised by the server's
	// protected-resource metadata. Providers that advertise scopes unavailable
	// to a pre-registered client should set the allowed subset explicitly.
	OAuthScopes []string `json:"oauth_scopes,omitempty" jsonschema:"description=Optional OAuth scopes to request; leave empty to use all scopes advertised by the server"`

	// OAuthToken is the persisted OAuth token for this server. It is
	// managed internally and stored in the global data config.
	OAuthToken *oauth.Token `json:"oauth_token,omitempty" jsonschema:"-"`
}

// isOrphanedToken reports whether this entry is a leftover OAuth token
// with no real server config.
func (m MCPConfig) isOrphanedToken() bool {
	return m.Type == "" && m.Command == "" && m.URL == "" && m.OAuthToken != nil
}

type LSPConfig struct {
	Disabled    bool              `json:"disabled,omitempty" jsonschema:"description=Whether this LSP server is disabled,default=false"`
	Command     string            `json:"command,omitempty" jsonschema:"description=Command to execute for the LSP server,example=gopls"`
	Args        []string          `json:"args,omitempty" jsonschema:"description=Arguments to pass to the LSP server command"`
	Env         map[string]string `json:"env,omitempty" jsonschema:"description=Environment variables to set to the LSP server command"`
	FileTypes   []string          `json:"filetypes,omitempty" jsonschema:"description=File types this LSP server handles,example=go,example=mod,example=rs,example=c,example=js,example=ts"`
	RootMarkers []string          `json:"root_markers,omitempty" jsonschema:"description=Files or directories that indicate the project root,example=go.mod,example=package.json,example=Cargo.toml"`
	InitOptions map[string]any    `json:"init_options,omitempty" jsonschema:"description=Initialization options passed to the LSP server during initialize request"`
	Options     map[string]any    `json:"options,omitempty" jsonschema:"description=LSP server-specific settings passed during initialization"`
	Timeout     int               `json:"timeout,omitempty" jsonschema:"description=Timeout in seconds for LSP server initialization,default=30,example=60,example=120"`
}

type TUIOptions struct {
	Language    string `json:"language,omitempty" jsonschema:"description=Interface language,enum=en,enum=tr,enum=de,enum=fr,enum=it,enum=ar,default=en"`
	CompactMode bool   `json:"compact_mode,omitempty" jsonschema:"description=Enable compact mode for the TUI interface,default=false"`
	DiffMode    string `json:"diff_mode,omitempty" jsonschema:"description=Diff mode for the TUI interface,enum=unified,enum=split"`
	// Here we can add themes later or any TUI related options
	//

	Completions Completions `json:"completions,omitzero" jsonschema:"description=Completions UI options"`
	Transparent *bool       `json:"transparent,omitempty" jsonschema:"description=Enable transparent background for the TUI interface,default=false"`
	// ReduceMotion freezes spinner/pulse animation in the TUI transcript
	// (the content stays identical; only motion stops).
	ReduceMotion *bool      `json:"reduce_motion,omitempty" jsonschema:"description=Reduce motion in the TUI chat (freeze spinners and entrance pulses),default=false"`
	Scrollbar    string     `json:"scrollbar,omitempty" jsonschema:"description=Chat scrollbar visibility,enum=default,enum=always,enum=never,default=default"`
	BoxCorners   string     `json:"box_corners,omitempty" jsonschema:"description=Corner style for framed surfaces such as the composer and the landing cards. Leave unset to let Atlas-Agent pick based on the terminal it is running in. Which styles render depends on the terminal font: a font missing a glyph draws a replacement box in its place. 'rounded' needs U+256D-U+2570 and 'arc' needs U+25DC-U+25DF\\, both of which some fonts omit; 'sharp'\\, 'bold' and 'double' come from the widely-supported Box Drawing block.,enum=sharp,enum=rounded,enum=arc,enum=bold,enum=double,enum=bevel"`
	ExitBanner   ExitBanner `json:"exit_banner,omitempty" jsonschema:"description=Exit banner style after quitting Atlas-Agent,enum=default,enum=compact,enum=none,default=default"`
}

// IsTransparent reports whether the TUI draws a transparent background. The
// nil receiver and the unset pointer both mean opaque, so callers can ask
// without unwrapping either.
func (t *TUIOptions) IsTransparent() bool {
	return t != nil && t.Transparent != nil && *t.Transparent
}

// Completions defines options for the completions UI.
type Completions struct {
	MaxDepth *int `json:"max_depth,omitempty" jsonschema:"description=Maximum depth for the ls tool,default=0,example=10"`
	MaxItems *int `json:"max_items,omitempty" jsonschema:"description=Maximum number of items to return for the ls tool,default=1000,example=100"`
}

// Limits returns the configured completion limits. Zero means the user has not
// pinned that limit, and callers fall back to their own built-in cap.
func (c Completions) Limits() (depth, items int) {
	return ptrValOr(c.MaxDepth, 0), ptrValOr(c.MaxItems, 0)
}

// Diff mode options.
const (
	DiffModeUnified = "unified" // Inline unified diffs
	DiffModeSplit   = "split"   // Side-by-side diffs
)

// Scrollbar visibility options.
const (
	ScrollbarDefault = "default" // Auto-hide after 2 seconds
	ScrollbarAlways  = "always"  // Always show when content exceeds viewport
	ScrollbarNever   = "never"   // Never show scrollbar
)

// ExitBanner selects what ATLAS-AGENT prints after the TUI exits.
type ExitBanner string

const (
	// ExitBannerDefault renders the full ASCII art logo with padding. It is
	// also what the zero value and any unrecognized value fall back to.
	ExitBannerDefault ExitBanner = "default"
	// ExitBannerCompact renders only the session and resume lines, with no
	// logo and no padding. With no active session it renders nothing at all,
	// so Atlas-Agent exits silently.
	ExitBannerCompact ExitBanner = "compact"
	// ExitBannerNone renders nothing.
	ExitBannerNone ExitBanner = "none"
)

type Permissions struct {
	AllowedTools []string `json:"allowed_tools,omitempty" jsonschema:"description=List of tools that don't require permission prompts,example=bash,example=view"`
}

type TrailerStyle string

const (
	TrailerStyleNone         TrailerStyle = "none"
	TrailerStyleCoAuthoredBy TrailerStyle = "co-authored-by"
	TrailerStyleAssistedBy   TrailerStyle = "assisted-by"
)

type Attribution struct {
	TrailerStyle  TrailerStyle `json:"trailer_style,omitempty" jsonschema:"description=Style of attribution trailer to add to commits,enum=none,enum=co-authored-by,enum=assisted-by,default=assisted-by"`
	CoAuthoredBy  *bool        `json:"co_authored_by,omitempty" jsonschema:"description=Deprecated: use trailer_style instead"`
	GeneratedWith bool         `json:"generated_with,omitempty" jsonschema:"description=Add Generated with Atlas-Agent line to commit messages and issues and PRs,default=true"`
}

// JSONSchemaExtend marks the co_authored_by field as deprecated in the schema.
func (Attribution) JSONSchemaExtend(schema *jsonschema.Schema) {
	if schema.Properties != nil {
		if prop, ok := schema.Properties.Get("co_authored_by"); ok {
			prop.Deprecated = true
		}
	}
}

type Options struct {
	Voice        speech.DictationOptions `json:"voice,omitzero" jsonschema:"description=Offline microphone dictation using Vosk models or optional Windows recognition; no cloud service"`
	UsageProfile string                  `json:"usage_profile,omitempty" jsonschema:"description=Active named usage profile"`
	OutputStyle  string                  `json:"output_style,omitempty" jsonschema:"description=Response style: default, concise, explanatory, learning, or a project/user output-styles file,enum=default,enum=concise,enum=explanatory,enum=learning"`
	SafeMode     bool                    `json:"-" jsonschema:"-"`
	// WorkBudget fixes the work budget tier instead of deriving it from the
	// request and observed difficulty. Empty or "auto" means derived.
	WorkBudget           string                  `json:"work_budget,omitempty" jsonschema:"description=Work budget tier: auto (default) derives it from the request and observed difficulty; direct, standard or deep fixes it,enum=auto,enum=direct,enum=standard,enum=deep"`
	UsageProfiles        map[string]UsageProfile `json:"usage_profiles,omitempty" jsonschema:"description=Custom usage profiles or overrides for economical, research, implementation, review and ci"`
	WorkflowPaths        []string                `json:"workflow_paths,omitempty" jsonschema:"description=Directories or JSON files containing versioned project workflow recipes"`
	Execution            *Execution              `json:"execution,omitempty" jsonschema:"description=Command isolation policy; does not isolate LSP or MCP"`
	ContextPaths         []string                `json:"context_paths,omitempty" jsonschema:"description=Paths to files containing context information for the AI,example=.cursorrules,example=ATLAS-AGENT.md"`
	GlobalContextPaths   []string                `json:"global_context_paths,omitempty" jsonschema:"description=Paths to files containing global context information for the AI,default=~/.config/Atlas-Agent/ATLAS-AGENT.md,default=~/.config/AGENTS.md"`
	SkillsPaths          []string                `json:"skills_paths,omitempty" jsonschema:"description=Paths to directories containing Agent Skills (folders with SKILL.md files),example=~/.config/atlas/skills,example=./skills"`
	SubagentsPaths       []string                `json:"subagents_paths,omitempty" jsonschema:"description=Paths to directories containing subagent definitions (name.md files with a model role),example=~/.config/atlas/agents,example=./.atlas/agents"`
	TUI                  *TUIOptions             `json:"tui,omitempty" jsonschema:"description=Terminal user interface options"`
	Debug                bool                    `json:"debug,omitempty" jsonschema:"description=Enable debug logging,default=false"`
	DebugLSP             bool                    `json:"debug_lsp,omitempty" jsonschema:"description=Enable debug logging for LSP servers,default=false"`
	DisableAutoSummarize bool                    `json:"disable_auto_summarize,omitempty" jsonschema:"description=Disable automatic conversation summarization,default=false"`
	// MaxSessionCost, if positive, refuses a new prompt once the
	// session's accumulated cost has reached it. The refusal happens
	// before the request is dispatched, so it costs nothing beyond the
	// spend already on the session.
	MaxSessionCost float64 `json:"max_session_cost,omitempty" jsonschema:"description=Refuse a new prompt once a session's accumulated cost (USD) reaches this. Zero or unset means unbounded.,example=5"`
	// AllowedDomains and BlockedDomains govern which hosts the fetch,
	// download, and agentic-fetch tools may reach. Blocked wins over
	// allowed. Matching a domain also matches its subdomains.
	AllowedDomains []string `json:"allowed_domains,omitempty" jsonschema:"description=If set\\, the only domains (and their subdomains) the fetch/download tools may reach,example=docs.example.com"`
	BlockedDomains []string `json:"blocked_domains,omitempty" jsonschema:"description=Domains (and their subdomains) the fetch/download tools may never reach\\, checked before allowed_domains,example=internal.example.com"`
	// AutoSummarizeAt is the fraction of the model's context window that
	// may be used before a turn stops to summarize. Values outside (0,1)
	// keep the built-in thresholds.
	AutoSummarizeAt float64 `json:"auto_summarize_at,omitempty" jsonschema:"description=Summarize once this fraction of the context window is used (0-1 exclusive). Unset keeps the built-in thresholds.,example=0.8"`
	// MaxProviderRetries caps how many times a failed request to the
	// provider is retried before the turn gives up. Unset keeps the
	// provider library's default; 0 disables retries.
	MaxProviderRetries *int `json:"max_provider_retries,omitempty" jsonschema:"description=How many times to retry a failed provider request. Unset keeps the default; 0 disables retries.,example=5"`
	// Knowledge turns on project knowledge: the agent may propose notes, and
	// the ones you approve appear as an index in every session.
	Knowledge bool `json:"knowledge,omitempty" jsonschema:"description=Let the agent propose project notes; approved notes appear as a short index in every session (atlas knowledge approve),default=false"`
	// AutoSandbox lets commands the shell policy would ask about run without a
	// prompt when they run inside the execution sandbox and the risk is one the
	// sandbox contains (privilege use, writes to your shell startup files).
	AutoSandbox bool `json:"auto_sandbox,omitempty" jsonschema:"description=Run commands that would need a prompt for risks the execution sandbox contains (sudo, shell startup files) without asking when the sandbox is on,default=false"`
	// MCPApps allows MCP servers to attach interactive pages (ui:// resources)
	// to their tools. Off by default.
	MCPApps bool `json:"mcp_apps,omitempty" jsonschema:"description=Allow MCP servers to attach interactive ui:// pages to tools; pages are shown in a sandboxed frame,default=false"`
	// PlanApproval sets how exit_plan_mode asks for approval: always (ask every
	// time, the default), auto (small low-risk plans proceed unasked) or turbo
	// (never ask; the plan is still checked against the project).
	PlanApproval string `json:"plan_approval,omitempty" jsonschema:"description=How a plan is approved when the agent leaves plan mode: always asks every time; auto lets small low-risk plans proceed; turbo never asks.,enum=always,enum=auto,enum=turbo,default=always"`
	// MaxConcurrentSubAgents caps how many agent-tool sub-agents run at
	// once. Zero or unset means no limit.
	MaxConcurrentSubAgents int `json:"max_concurrent_subagents,omitempty" jsonschema:"description=Cap how many agent-tool sub-agents run at the same time. Zero or unset means no limit.,example=3"`
	// SubAgentTimeout is the longest, in seconds, one sub-agent run may last.
	// Unset means 30 minutes; a negative value removes the limit. A subagent
	// definition can set its own with timeout_seconds.
	SubAgentTimeout int `json:"subagent_timeout,omitempty" jsonschema:"description=Longest time in seconds one sub-agent run may last. Unset means 1800; negative means no limit.,example=900"`
	// Swarm tunes /swarm: worker models, a spend cap, stall handling and
	// the worker limit.
	Swarm SwarmOptions `json:"swarm,omitzero" jsonschema:"description=Tune /swarm: worker and verifier models, spend cap, stall timeout and worker limit"`
	// IncidentAutopsy tunes the incident_autopsy workflow.
	IncidentAutopsy IncidentAutopsyOptions `json:"incident_autopsy,omitzero" jsonschema:"description=Settings for the incident_autopsy workflow."`
	// SkillCompiler tunes the skill_recorder tool.
	SkillCompiler SkillCompilerOptions `json:"skill_compiler,omitzero" jsonschema:"description=Watch-Me-Once skill recorder\\, compiler\\, deterministic replayer and drift self-healing options"`
	// DesignSync tunes two-way design canvas and code sync.
	DesignSync DesignSyncOptions `json:"design_sync,omitzero" jsonschema:"description=Two-way Design Canvas <-> Live Code sync and Pixel Contract Guard settings"`
	// RestrictWritesToWorkingDir refuses writes outside the working
	// directory outright, before any permission is requested. Off by
	// default: editing a file in a sibling checkout is ordinary work.
	RestrictWritesToWorkingDir bool `json:"restrict_writes_to_working_dir,omitempty" jsonschema:"description=Refuse writes outside the working directory outright,default=false"`
	// MaxDownloadBytes caps what the download tool may write. Zero or
	// unset means no cap beyond the client timeout.
	MaxDownloadBytes int64 `json:"max_download_bytes,omitempty" jsonschema:"description=Refuse a download larger than this many bytes. Zero or unset means no limit.,example=52428800"`
	// AllowedCommands and BlockedCommands adjust the bash tool's built-in
	// list of banned commands. Allowing a command also lifts the
	// subcommand blocks on it (e.g. allowing "npm" permits "npm install
	// -g"), so an allow is the more specific instruction and wins over a
	// block of the same name.
	AllowedCommands []string `json:"allowed_commands,omitempty" jsonschema:"description=Commands to lift from the bash tool's built-in block list (their subcommand blocks are lifted too),example=curl"`
	BlockedCommands []string `json:"blocked_commands,omitempty" jsonschema:"description=Extra commands the bash tool may never run - on top of the built-in block list,example=kubectl"`
	// MaxStepsPerTurn caps how many model/tool-call steps a single turn
	// may take, independent of whether it is repeating itself (that is
	// hasRepeatedToolCalls's job). Zero means unbounded.
	MaxStepsPerTurn int `json:"max_steps_per_turn,omitempty" jsonschema:"description=Stop a turn once it has taken this many model/tool-call steps\\, whether or not it is making progress. Zero or unset means unbounded.,example=50"`
	// ToolTimeout bounds a single tool call, in seconds. Zero or unset
	// means unbounded: a tool call that legitimately takes ten minutes is
	// ordinary work in a large repository.
	ToolTimeout int `json:"tool_timeout,omitempty" jsonschema:"description=Stop a single tool call after this many seconds and tell the model it timed out. Zero or unset means unbounded.,example=300"`
	// DataDirectory is where ATLAS-AGENT keeps per-project state such as
	// the SQLite database and workspace overrides. Relative paths are
	// resolved against the working directory; absolute paths are used
	// verbatim. After defaulting the stored value is always absolute.
	DataDirectory             string       `json:"data_directory,omitempty" jsonschema:"description=Directory for storing application data. Relative paths are resolved against the working directory; absolute paths are used as-is.,default=.atlas,example=.atlas"`
	DisabledTools             []string     `json:"disabled_tools,omitempty" jsonschema:"description=List of built-in tools to disable and hide from the agent,example=bash,example=sourcegraph"`
	DeferToolSchemas          *bool        `json:"defer_tool_schemas,omitempty" jsonschema:"description=Send only core tool schemas initially and load other allowed tools on demand through tool_search. Set false to send every allowed tool schema in every request,default=true"`
	DisableProviderAutoUpdate bool         `json:"disable_provider_auto_update,omitempty" jsonschema:"description=Disable providers auto-update. Atlas Agent ships an embedded provider catalog and uses it by default; enable this flag to opt out and use the catalog as-is,default=true"`
	DisableDefaultProviders   bool         `json:"disable_default_providers,omitempty" jsonschema:"description=Ignore all default/embedded providers. When enabled\\, providers must be fully specified in the config file with base_url\\, models\\, and api_key - no merging with defaults occurs,default=false"`
	Attribution               *Attribution `json:"attribution,omitempty" jsonschema:"description=Attribution settings for generated content"`
	DisableMetrics            bool         `json:"disable_metrics,omitempty" jsonschema:"description=Disable sending metrics,default=false"`
	InitializeAs              string       `json:"initialize_as,omitempty" jsonschema:"description=Name of the context file to create/update during project initialization,default=AGENTS.md,example=AGENTS.md,example=ATLAS-AGENT.md,example=CLAUDE.md,example=docs/LLMs.md"`
	AutoLSP                   *bool        `json:"auto_lsp,omitempty" jsonschema:"description=Automatically setup LSPs based on root markers,default=true"`
	Progress                  *bool        `json:"progress,omitempty" jsonschema:"description=Show indeterminate progress updates during long operations,default=true"`
	Notifications             string       `json:"notifications,omitempty" jsonschema:"description=Notification style to use. Options: auto (default)\\, native\\, osc\\, bell\\, sound\\, disabled. Auto selects based on environment: native for local sessions\\, osc for SSH (with automatic OSC 99/777 detection). Sound plays a distinct sound per event.,enum=auto,enum=native,enum=osc,enum=bell,enum=sound,enum=disabled,default=auto"`
	// NotificationSounds replaces the sound style's built-in sounds with WAV
	// files, keyed by event: permission, question or finished.
	NotificationSounds map[string]string `json:"notification_sounds,omitempty" jsonschema:"description=WAV files that replace the built-in sounds of the sound notification style\\, keyed by event (permission\\, question\\, finished)"`
	DisabledSkills     []string          `json:"disabled_skills,omitempty" jsonschema:"description=List of skill names to disable and hide from the agent,example=crush-config"`
	Memory             *Memory           `json:"memory,omitempty" jsonschema:"description=Bounds on the prose the agent carries between sessions"`
	ProjectModel       *ProjectModel     `json:"project_model,omitempty" jsonschema:"description=Living project model: modules\\, entry points\\, test map\\, ownership and decisions kept under the data directory"`
	// AgentModels overrides which model type (large or small) a built-in
	// agent uses, keyed by agent ID (coder, task). An agent not named here
	// keeps its default. Unknown agent IDs and invalid model types are
	// ignored rather than rejected, since a stale key here should not stop
	// startup over a knob nobody is relying on any more.
	AgentModels map[string]SelectedModelType `json:"agent_models,omitempty" jsonschema:"description=Override which model type (large or small) an agent uses\\, keyed by agent id,example={\"task\":\"small\"}"`
	// ModelFallbacks lists, per model role, alternate provider/model pairs
	// tried in order when the role's primary model answers with a
	// rate-limit or quota error (HTTP 429). The large-model chain applies
	// mid-turn, to the main conversation; the small-model chain applies to
	// background small-model calls that already retry against the large
	// model on failure (e.g. session title generation), inserted ahead of
	// that existing large-model fallback.
	ModelFallbacks map[SelectedModelType][]SelectedModel `json:"model_fallbacks,omitempty" jsonschema:"description=Alternate provider/model pairs to fail over to\\, in order\\, when a model role hits a 429/rate-limit response,example={\"large\":[{\"model\":\"gpt-4o-mini\",\"provider\":\"openai\"}]}"`
	// FallbackCooldown is how many seconds a model fallback chain stays on
	// the model it failed over to before the next turn resets the chain
	// back to the primary. Zero (the default) resets on every turn, which
	// is the existing behavior; a nonzero value avoids retrying a model
	// that is likely still rate-limited from the previous turn.
	FallbackCooldown int             `json:"fallback_cooldown,omitempty" jsonschema:"description=How many seconds a fallback model stays active after a failover before the next turn returns to the primary model. Zero resets every turn.,example=300"`
	FallbackPolicy   *FallbackPolicy `json:"fallback_policy,omitempty" jsonschema:"description=Opt-in policy for transient cross-provider fallback. HTTP 429 fallback remains governed by model_fallbacks."`
	// ModelRoles maps a free-form role name (e.g. "frontend", "research",
	// "review") to a concrete provider/model pair, distinct from the
	// large/small model types. A subagent's Model field can reference one
	// of these by name (with or without a leading "@") so different kinds
	// of work can run on different models without changing the session's
	// primary model. A handful of names are also recognized by built-in
	// features when present: "advisor" and "escalate" (see Advisor below),
	// and "compact", which -- when set -- summarization (auto or
	// /summarize) runs on instead of the session's own model. A role named
	// after a subagent that sets no model of its own, or "task" for the
	// generic sub-agent, routes that agent to the role's model.
	ModelRoles         map[string]SelectedModel      `json:"model_roles,omitempty" jsonschema:"description=Named model roles a subagent's model field can reference by name\\, e.g. \"frontend\" or \"research\". A few names are recognized by built-in features when present: advisor\\, escalate\\, evaluator\\, and compact (used to summarize with a different model than the session's own). A role named after a subagent without its own model\\, or \"task\" for the generic sub-agent\\, routes that agent to the role's model.,example={\"research\":{\"model\":\"o3\",\"provider\":\"openai\"}}"`
	RoleModelSelection map[string]RoleModelSelection `json:"role_model_selection,omitempty" jsonschema:"description=Opt-in role model selection using comparable live evaluation records and explicit candidate policies."`
	// SessionMode pins a specific mode (see internal/subagents' built-in modes,
	// plus any subagent the user or agent has authored) for the main session.
	// Empty or "auto" (the default) automatically selects the best-matching
	// mode per turn with stickiness/hysteresis, falling back to the ordinary
	// coder prompt when confidence is low.
	SessionMode string `json:"session_mode,omitempty" jsonschema:"description=Session specialty mode. Empty or 'auto' (default) automatically selects the best-matching mode per turn and falls back to the ordinary coder prompt when confidence is low. Set an explicit mode name (e.g. review\\, security\\, orchestrator) to pin that mode.,example=auto"`
	// Advisor enables a second model that reviews each finished turn (the
	// user's prompt and the assistant's final response) with read-only
	// tools (glob, grep, ls, view) of its own, and can leave a note that
	// is injected ahead of the session's next prompt. It runs on the
	// "advisor" ModelRoles entry; with none configured, Advisor has
	// nothing to run on and is silently inert even if Enabled is true.
	Advisor *Advisor `json:"advisor,omitempty" jsonschema:"description=A second model that reviews each turn and can leave a note for the next one. Needs a \"advisor\" entry in model_roles to run on."`
	// AuditMode controls automatic completion audits: off, normal or strict.
	// Normal (the default) keeps deterministic checks and lets the model
	// request the independent reviewer or a breaker pass through the audit
	// tool when it judges them useful. Strict also runs the independent
	// reviewer automatically at the end of a turn that changed files. Off
	// disables automatic completion gates and the audit tool.
	AuditMode string `json:"audit_mode,omitempty" jsonschema:"description=Completion audit mode. off disables automatic completion gates and on-demand audits; normal (default) runs deterministic checks and lets the model request an independent review or breaker pass itself; strict also runs the independent reviewer automatically at the end of a turn that changed files.,enum=off,enum=normal,enum=strict,default=normal"`
	// Evaluator gates the end of a turn that changed files on an
	// independent reviewer. Unlike the advisor, which leaves a note for
	// the next prompt, a failing verdict sends the findings straight back
	// to the agent, which keeps working before the user sees the turn as
	// finished. It runs on the "evaluator" model role, then the "advisor"
	// role, then the session's own large model with a fresh context. The
	// automatic send-back is opt-in (off by default); configuring an
	// evaluator block turns it on, and the model can also call the audit
	// tool on demand.
	Evaluator *Evaluator `json:"evaluator,omitempty" jsonschema:"description=An independent reviewer that checks a turn which changed files before it ends. Off unless an evaluator block is configured. A failing verdict sends its findings back to the agent to fix. Runs on the \"evaluator\" model role\\, else the \"advisor\" role\\, else the session's large model."`
	// ProductVerify opens the running web app in Atlas's own browser
	// before web/UI work counts as done. See product_verify.go.
	ProductVerify *ProductVerify `json:"product_verify,omitempty" jsonschema:"description=Product verification for web/UI work: before a turn that changed UI files ends\\, open the locally served app at three viewports\\, check console errors\\, failed requests\\, accessibility and load time\\, drive the flows in .atlas/verify.json and have a vision model review screenshots. Evidenced findings are sent back to the agent. Off by default."`
	// Router picks, step by step, between a fast model and the strong one.
	Router *Router `json:"router,omitempty" jsonschema:"description=Automatic model router. Per agent step it sends reading\\, searching and simple edits to a cheap fast model and design\\, debugging and failing-test work to the strong model\\, using a deterministic heuristic. Off by default."`
	// PhaseRouting tunes the cache- and latency-aware transition policy for
	// phase model roles (exploration, planning, implementation,
	// verification, review). Roles alone opt a phase in; this block only
	// tunes when switching is worth the prompt cache and latency it costs.
	PhaseRouting *PhaseRouting `json:"phase_routing,omitempty" jsonschema:"description=Transition policy for phase model roles (exploration\\, planning\\, implementation\\, verification\\, review). Weighs prompt cache priming and latency against the expected savings and quality value of each phase model."`
	// Catalog configures the live model catalog: remote curated metadata
	// updates and live model discovery from provider model-listing endpoints.
	Catalog *CatalogOptions `json:"catalog,omitempty" jsonschema:"description=Live model catalog. The remote curated model metadata and catalog additions are fetched and merged automatically\\, and configured providers are queried for models missing from the catalog. Both are on by default outside tests."`
	// HarnessAutotune configures the repository-specific harness auto-tuner.
	HarnessAutotune *HarnessAutotune `json:"harness_autotune,omitempty" jsonschema:"description=Repository-specific harness auto-tuner. Mines this repository's failure corpus into replayable tasks\\, A/B tests bounded harness variants on them in disposable copies and adopts a variant into .atlas/tuned.json only when it wins significantly without lowering the success rate. Off by default."`
	// Proof configures proof-carrying change certificates (.atlas-proof.json).
	Proof *Proof `json:"proof,omitempty" jsonschema:"description=Proof-carrying PR certificate settings"`
	// SupplyChain configures the MCP and skill supply-chain shield.
	SupplyChain *SupplyChain `json:"supply_chain,omitempty" jsonschema:"description=MCP and skill supply-chain shield. Pins MCP servers\\, tools\\, skills and modes\\, holds back changed or poisoned ones until the user approves them\\, and scans MCP tool results for prompt injection. On by default."`
	// Arbitrage enables cache- and quota-aware spot-market selection across
	// configured equivalent models and accounts. Off by default (opt-in).
	Arbitrage *Arbitrage `json:"arbitrage,omitempty" jsonschema:"description=Cache- and quota-aware spot-market model arbitrage across equivalent models and accounts. Opt-in (off by default)."`
	// WorkPlan tunes what Atlas does around a work plan (.atlas/work.json)
	// when one exists: reviewing the plan, proving checks can fail,
	// recording checkpoints, an adversarial pass after each finished
	// feature, and remembering verified commands. Each is on by default.
	WorkPlan *WorkPlan `json:"work_plan,omitempty" jsonschema:"description=What Atlas does around a work plan (.atlas/work.json). Every option is on unless set to false."`
	// Harness tunes the general checks Atlas makes around every turn that
	// changed files and the context it gives the model. Each is on by
	// default.
	Harness *Harness `json:"harness,omitempty" jsonschema:"description=General checks around turns that changed files and the context given to the model. Every option is on unless set to false."`

	// Sandbox contains every external process the shell interpreter
	// spawns (bash tool commands, hook commands, scripts they invoke) in
	// a Windows Job Object. See the Sandbox type doc for exactly what
	// this does and does not protect against.
	Sandbox *Sandbox `json:"sandbox,omitempty" jsonschema:"description=Contain shell-spawned processes in an OS-level container. Currently Windows only (Job Objects); a no-op elsewhere."`
}

// FallbackPolicy controls opt-in failover for temporary provider failures.
// A zero MaxProviders permits one additional provider per model chain.
type FallbackPolicy struct {
	OnTransient  bool `json:"on_transient,omitempty" jsonschema:"description=Allow cross-provider fallback for retryable 5xx, request timeout and classified transport failures before stream output.,default=false"`
	MaxProviders int  `json:"max_providers,omitempty" jsonschema:"description=Maximum additional providers used for transient fallback per turn. Zero selects one.,default=1,minimum=0,maximum=4"`
}

// MaxProvidersOrDefault returns the bounded additional-provider budget.
func (p *FallbackPolicy) MaxProvidersOrDefault() int {
	if p == nil || p.MaxProviders <= 0 {
		return 1
	}
	return min(p.MaxProviders, 4)
}

// DeferToolSchemasEnabled reports whether tool schemas outside the core
// palette are loaded on demand through tool_search. Unset means enabled; an
// explicit false in any config layer keeps every allowed schema in every
// request. Read the option through this method, not the field.
func (o *Options) DeferToolSchemasEnabled() bool {
	return o == nil || o.DeferToolSchemas == nil || *o.DeferToolSchemas
}

// Sandbox configures Job Object containment (internal/sandbox) for every
// external process the shell interpreter spawns. This is process
// lifetime and resource containment, not a security boundary: a
// contained process can still read and write any file it has permission
// to and reach the network normally. What it guarantees is that the
// process (and anything it spawns) cannot outlive being cut off, and
// optionally that it cannot fork past a process-count ceiling or exceed
// a per-process memory ceiling. Currently implemented for Windows only
// (Job Objects); enabling it elsewhere is silently inert.
type Sandbox struct {
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Turn on Job Object containment for shell-spawned processes. Windows only for now -- inert elsewhere. This bounds process lifetime and count/memory; it does not restrict filesystem or network access.,default=false"`
	// MaxProcesses caps how many processes may be active in the
	// container at once, as a basic fork-bomb mitigation. 0 (the zero
	// value, via MaxProcessesOrDefault) uses a generous default rather
	// than no limit at all, since "enabled" should mean something even
	// when the user hasn't tuned it.
	MaxProcesses int `json:"max_processes,omitempty" jsonschema:"description=Cap on concurrently active processes inside the container (a fork-bomb ceiling). 0 uses a generous default.,default=256,example=64"`
	// MaxMemoryMB caps the committed memory of any single contained
	// process. 0 means unlimited -- ordinary dev tools (go build, npm
	// install) can legitimately need more memory than a one-size guess
	// would allow, so unlike MaxProcesses this has no default ceiling.
	MaxMemoryMB int `json:"max_memory_mb,omitempty" jsonschema:"description=Memory ceiling (MB) for any single contained process. 0 means unlimited.,example=2048"`
}

// defaultSandboxMaxProcesses is used when Sandbox.Enabled is true but
// MaxProcesses is left at its zero value -- "enabled" should mean some
// containment, not none.
const defaultSandboxMaxProcesses = 256

// MaxProcessesOrDefault returns the configured process-count ceiling, or
// defaultSandboxMaxProcesses for an unset or non-positive value.
func (s Sandbox) MaxProcessesOrDefault() int {
	if s.MaxProcesses > 0 {
		return s.MaxProcesses
	}
	return defaultSandboxMaxProcesses
}

// MaxMemoryBytes returns the configured per-process memory ceiling in
// bytes, or 0 (unlimited) when MaxMemoryMB is unset.
func (s Sandbox) MaxMemoryBytes() uint64 {
	if s.MaxMemoryMB <= 0 {
		return 0
	}
	return uint64(s.MaxMemoryMB) * 1024 * 1024
}

// Advisor holds settings for the optional turn-reviewing second model. See
// Options.Advisor.
type Advisor struct {
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Turn the advisor on. Needs an \"advisor\" model_roles entry to actually run.,default=false"`
	// EveryNTurns reviews only every Nth finished turn instead of all of
	// them, so a chatty session does not double its model spend. 1 (the
	// zero value, via EveryNTurns()) reviews every turn.
	EveryNTurns int `json:"every_n_turns,omitempty" jsonschema:"description=Review only every Nth finished turn instead of every one. 1 (default) reviews every turn.,default=1,example=3"`
	// MinSeverity is the lowest severity that raises a
	// notify.TypeAdvisorNote notification. Every severity above NONE is
	// still queued for the session's next prompt regardless -- this only
	// controls what interrupts the user mid-session versus waiting
	// quietly for the next turn.
	MinSeverity string `json:"min_severity,omitempty" jsonschema:"description=Lowest severity (NIT / CONCERN / BLOCKER) that raises a notification. Every severity is still queued for the next prompt either way.,default=CONCERN,example=BLOCKER"`
	// AutoEscalate runs a second, deeper pass with the "escalate" model
	// role (falling back to the advisor's own model when no "escalate"
	// role is configured) whenever the advisor's severity meets
	// EscalateThreshold, replacing the advisor's one-line note with
	// whatever that second pass produces -- a fuller diagnosis, or a
	// concrete fix description, from a pass explicitly asked to try
	// harder than a quick review. It never changes the turn that was
	// reviewed or delays the user; only the note queued for the next
	// prompt differs.
	AutoEscalate bool `json:"auto_escalate,omitempty" jsonschema:"description=Run a deeper second pass (the \"escalate\" model role, or the advisor's own model if none is set) whenever the advisor's severity meets escalate_threshold, and use its output as the queued note instead of the advisor's one-liner.,default=false"`
	// EscalateThreshold is the minimum severity that triggers
	// AutoEscalate. Defaults to BLOCKER: escalation costs a second model
	// call, so it is reserved for the severity that already means
	// "should be addressed before the work continues."
	EscalateThreshold string `json:"escalate_threshold,omitempty" jsonschema:"description=Lowest severity (NIT / CONCERN / BLOCKER) that triggers auto_escalate.,default=BLOCKER,example=CONCERN"`
}

// TurnInterval returns the configured review cadence, defaulting to 1
// (every turn) for zero or negative values.
func (a Advisor) TurnInterval() int {
	if a.EveryNTurns > 0 {
		return a.EveryNTurns
	}
	return 1
}

// NotifyThreshold returns the configured minimum notify severity,
// defaulting to CONCERN (the advisor's original, pre-configurable
// behavior) for an unset or unrecognized value.
func (a Advisor) NotifyThreshold() string {
	switch strings.ToUpper(a.MinSeverity) {
	case "NIT", "CONCERN", "BLOCKER":
		return strings.ToUpper(a.MinSeverity)
	default:
		return "CONCERN"
	}
}

// EscalateSeverityThreshold returns the configured minimum severity for
// AutoEscalate, defaulting to BLOCKER for an unset or unrecognized
// value.
func (a Advisor) EscalateSeverityThreshold() string {
	switch strings.ToUpper(a.EscalateThreshold) {
	case "NIT", "CONCERN", "BLOCKER":
		return strings.ToUpper(a.EscalateThreshold)
	default:
		return "BLOCKER"
	}
}

// WorkPlan holds the work plan options. See Options.WorkPlan. Except for
// Breaker, a nil pointer field means the default, on.
type WorkPlan struct {
	PlanReview   *bool  `json:"plan_review,omitempty" jsonschema:"description=Have a reviewer critique a new or changed plan once before the work goes on.,default=true"`
	ReviewPolicy string `json:"review_policy,omitempty" jsonschema:"description=Plan review failure policy: optional preserves best-effort review\\, risky requires a valid verdict for plans with risky verification commands\\, required requires every enabled review.,enum=optional,enum=risky,enum=required,default=optional"`
	ProveChecks  *bool  `json:"prove_checks,omitempty" jsonschema:"description=Ask that each finished feature's check be run against the code from before the feature\\, where it must fail.,default=true"`
	Checkpoints  *bool  `json:"checkpoints,omitempty" jsonschema:"description=Record a git checkpoint whenever the contract holds\\, so a check that breaks later comes with the files changed since it last passed.,default=true"`
	Breaker      *bool  `json:"breaker,omitempty" jsonschema:"description=Opt-in after features are finished\\, ask for an adversarial pass that tries to break them.,default=false"`
	LearnRecipes *bool  `json:"learn_recipes,omitempty" jsonschema:"description=Save the commands that verified the work to project memory.,default=true"`
	// FeatureHandoff starts the next feature from the plan and progress
	// notes once a feature is finished and checked, instead of carrying the
	// whole conversation that built it.
	FeatureHandoff *bool `json:"feature_handoff,omitempty" jsonschema:"description=When a feature is finished\\, its checks pass and the progress notes are updated\\, continue the next feature in a fresh context built from the plan\\, the progress notes and the user's messages instead of carrying the whole conversation.,default=true"`
	// AutoPlan asks for a work plan when a request changes many files without
	// one. Zero means the default threshold; a negative value turns it off.
	AutoPlanFiles int `json:"auto_plan_files,omitempty" jsonschema:"description=Ask for a work plan once a request has changed this many files without one. Zero means 6; a negative value turns the request off.,example=6"`
}

// DefaultAutoPlanFiles is how many changed files make a request big enough to
// need a plan.
const DefaultAutoPlanFiles = 6

// AutoPlanThreshold returns how many changed files ask for a plan, or zero
// when the request is off.
func (w *WorkPlan) AutoPlanThreshold() int {
	switch {
	case w == nil || w.AutoPlanFiles == 0:
		return DefaultAutoPlanFiles
	case w.AutoPlanFiles < 0:
		return 0
	default:
		return w.AutoPlanFiles
	}
}

func defaultOn(b *bool) bool { return b == nil || *b }

// PlanReviewEnabled reports whether plans are reviewed.
func (w *WorkPlan) PlanReviewEnabled() bool { return w == nil || defaultOn(w.PlanReview) }

// PlanReviewPolicy returns the validated failure policy. Invalid values fail
// closed to optional's safer sibling, risky, rather than disabling review.
func (w *WorkPlan) PlanReviewPolicy() string {
	if w == nil || w.ReviewPolicy == "" {
		return "optional"
	}
	switch w.ReviewPolicy {
	case "optional", "risky", "required":
		return w.ReviewPolicy
	default:
		return "risky"
	}
}

// ProveChecksEnabled reports whether finished features' checks are probed.
func (w *WorkPlan) ProveChecksEnabled() bool { return w == nil || defaultOn(w.ProveChecks) }

// CheckpointsEnabled reports whether green checkpoints are recorded.
func (w *WorkPlan) CheckpointsEnabled() bool { return w == nil || defaultOn(w.Checkpoints) }

// BreakerEnabled reports whether a breaker pass follows finished features.
// It is opt-in so a request does not keep opening adversarial follow-up
// rounds unless the user asked for one.
func (w *WorkPlan) BreakerEnabled() bool {
	return w != nil && w.Breaker != nil && *w.Breaker
}

// LearnRecipesEnabled reports whether verified commands are remembered.
func (w *WorkPlan) LearnRecipesEnabled() bool { return w == nil || defaultOn(w.LearnRecipes) }

// FeatureHandoffEnabled reports whether a finished feature hands the work
// to a fresh context.
func (w *WorkPlan) FeatureHandoffEnabled() bool { return w == nil || defaultOn(w.FeatureHandoff) }

// Harness holds the harness options. See Options.Harness. A nil Harness
// keeps every option on.
type Harness struct {
	EvaluatorRepair          *bool    `json:"evaluator_repair,omitempty" jsonschema:"description=Allow one extra call to the configured evaluator to repair invalid JSON; otherwise end unverified immediately.,default=false"`
	StallOracle              *bool    `json:"stall_oracle,omitempty" jsonschema:"description=Allow one configured escalator consultation during a stalled approach; adds a model call and requires an explicit escalator model.,default=false"`
	LintFix                  *bool    `json:"lint_fix,omitempty" jsonschema:"description=Check new LSP errors after edits and enforce a configured fast linter. Opt-in; may execute project commands.,default=false"`
	LintCommand              string   `json:"lint_command,omitempty" jsonschema:"description=Optional fast lint shell command run through normal permissions and hooks."`
	LintTimeoutSeconds       int      `json:"lint_timeout_seconds,omitempty" jsonschema:"description=Time budget for each fast lint observation; zero selects 10 seconds.,default=10,minimum=0,maximum=120"`
	VictoryAudit             bool     `json:"victory_audit,omitempty" jsonschema:"description=Before a turn may finish, re-run up to three verification commands the agent reported passing and send the turn back if a fresh run disagrees."`
	CompletionCommands       []string `json:"completion_commands,omitempty" jsonschema:"description=Opt-in build/test/type/secret-scan commands run before paid review through normal permissions and hooks."`
	CompletionTimeoutSeconds int      `json:"completion_timeout_seconds,omitempty" jsonschema:"description=Time budget for each completion check; zero selects 120 seconds and values above 600 are capped.,default=120,minimum=0,maximum=600"`
	RedGreen                 *bool    `json:"red_green,omitempty" jsonschema:"description=Require an observed failing check followed by implementation changes and the same check passing.,default=false"`
	Mutation                 *bool    `json:"mutation,omitempty" jsonschema:"description=Run bounded Go mutations in a disposable project copy before review; never mutate the working source.,default=false"`
	MutationCommand          string   `json:"mutation_command,omitempty" jsonschema:"description=Test command for mutation checks in the disposable copy; empty selects go test -p 1 -count=1 ./... ."`
	MutationMax              int      `json:"mutation_max,omitempty" jsonschema:"description=Maximum deterministic changed-line mutants; zero selects 4.,default=4,minimum=0,maximum=32"`
	MutationTimeoutSeconds   int      `json:"mutation_timeout_seconds,omitempty" jsonschema:"description=Total mutation budget in seconds; zero selects 60.,default=60,minimum=0,maximum=600"`
	FuzzHints                *bool    `json:"fuzz_hints,omitempty" jsonschema:"description=Offer one advisory property/fuzz test hint for changed parser/codec/numeric code.,default=true"`
	NoProgressSteps          int      `json:"no_progress_steps,omitempty" jsonschema:"description=Steps without new verification/file/finding/contract evidence before strategy review; zero selects 8.,default=8,minimum=0,maximum=100"`
	DisabledGates            []string `json:"disabled_gates,omitempty" jsonschema:"description=Opt-in experiment disabling named gates: evaluator\\, contract\\, advisor\\, goal_judge\\, escalator\\, lint_fix\\, mutation\\, open_issues\\, victory_audit\\, background_workers\\, swarm_integration or swarm_finish. Empty preserves configured gate policies."`
	MaxGateContinuations     int      `json:"max_gate_continuations,omitempty" jsonschema:"description=Total automatic completion-gate continuations allowed for one user request across all gates. Zero uses the default of 2; a negative value disables the cap. Once reached\\, remaining findings are reported instead of opening another turn.,default=2,minimum=-1,maximum=20"`
	Trace                    *bool    `json:"trace,omitempty" jsonschema:"description=Record bounded local metadata-only turn traces without model payloads.,default=true"`
	CheckGuard               *bool    `json:"check_guard,omitempty" jsonschema:"description=Send the work back once when a turn weakens its own checks: removed assertions or tests\\, new skip or focus markers\\, new lint suppressions\\, lowered coverage thresholds or loosened plan checks.,default=true"`
	RequestChecklist         *bool    `json:"request_checklist,omitempty" jsonschema:"description=Split a request with several asks into a checklist that survives compaction and is checked item by item before the turn ends.,default=true"`
	ParallelAlternatives     *bool    `json:"parallel_alternatives,omitempty" jsonschema:"description=When a check keeps failing\\, prepare two git worktrees so two different approaches can be tried side by side and the one that passes kept.,default=true"`
	FlakyChecks              *bool    `json:"flaky_checks,omitempty" jsonschema:"description=Tell flaky checks (different results with no code change) apart from real failures and regressions.,default=true"`
	ErrorMemory              *bool    `json:"error_memory,omitempty" jsonschema:"description=Remember how an error was fixed and show it when the same error comes back.,default=true"`
	Environment              *bool    `json:"environment,omitempty" jsonschema:"description=Detect the installed toolchains and their versions once and tell the model.,default=true"`
	DiffHygiene              *bool    `json:"diff_hygiene,omitempty" jsonschema:"description=Before a turn ends\\, flag leftover debug statements\\, conflict markers\\, new TODOs\\, commented-out code\\, likely secrets and large files in the change.,default=true"`
	BudgetLine               *bool    `json:"budget_line,omitempty" jsonschema:"description=Tell the model how full its context is and how many steps the turn has taken.,default=true"`
	BatchingHint             *bool    `json:"batching_hint,omitempty" jsonschema:"description=Remind the model to send independent reads or known browser actions together after a run of single-call steps.,default=true"`
	AttachmentReferenceBytes int      `json:"attachment_reference_bytes,omitempty" jsonschema:"description=Send large on-disk text attachments as path and size with a short preview; zero selects 16384 and -1 disables references.,default=16384,minimum=-1,maximum=10485760"`
	IdleCompactMinutes       int      `json:"idle_compact_minutes,omitempty" jsonschema:"description=Compact large idle sessions after this many minutes; zero disables background compaction.,default=0,minimum=0,maximum=10080"`
	IdleCompactTokens        int64    `json:"idle_compact_tokens,omitempty" jsonschema:"description=Minimum observed prompt and completion tokens before idle compaction; zero selects 32000.,default=32000,minimum=0,maximum=10000000"`
	FailureCorpus            *bool    `json:"failure_corpus,omitempty" jsonschema:"description=Save requests that ended with unmet checks or findings so atlas eval corpus can replay them.,default=true"`
	StrategyHints            *bool    `json:"strategy_hints,omitempty" jsonschema:"description=Suggest the checks that verified similar projects before.,default=true"`
	ObservationMasking       *bool    `json:"observation_masking,omitempty" jsonschema:"description=Replace the bulk of old tool outputs and screenshots in each request with a short marker naming the call\\, so long sessions stop re-sending stale file reads and logs. Stored history is untouched.,default=true"`
	ObservationKeepRecent    int      `json:"observation_keep_recent,omitempty" jsonschema:"description=Most recent tool results always sent in full when observation masking is on; zero selects 10.,default=10,minimum=0,maximum=200"`
	ScreenshotKeep           int      `json:"screenshot_keep,omitempty" jsonschema:"description=Most recent tool screenshots sent as images when observation masking is on; older ones become a text marker. Zero selects 2.,default=2,minimum=0,maximum=50"`
	ReasoningMasking         *bool    `json:"reasoning_masking,omitempty" jsonschema:"description=With observation masking on\\, send old reasoning text as a short marker where the provider replays it as plain text (Antigravity Gemini\\, OpenAI-compatible\\, OpenRouter and Vercel non-Claude models). Signatures are kept; Anthropic thinking is never changed.,default=true"`
	ScreenshotDownscale      *bool    `json:"screenshot_downscale,omitempty" jsonschema:"description=With observation masking on\\, send screenshots inside the already masked part of the history as a 768 px copy (JPEG or PNG\\, whichever is smaller). The newest capture and stored history are untouched.,default=true"`
	CacheReport              *bool    `json:"cache_report,omitempty" jsonschema:"description=Record in the turn trace each step whose request prefix changed (tools\\, system prompt or rewritten history) and so could not reuse the provider prompt cache.,default=true"`
	StableToolArray          *bool    `json:"stable_tool_array,omitempty" jsonschema:"description=With deferred tool schemas\\, advertise every allowed tool from the first step of a turn (tools not yet loaded with a short schema) and keep the tool list unchanged until the turn ends or the history is condensed\\, so loading a tool mid-turn does not invalidate the provider prompt cache. tool_search returns the full instructions instead.,default=true"`
	ContextEpochs            *bool    `json:"context_epochs,omitempty" jsonschema:"description=With observation masking on\\, keep recent steps whole and condense older ones into a compact record only when the uncondensed part has grown past a size threshold\\, instead of masking a batch every few results. Each condensation is one planned prompt cache rewrite; between them the history only grows at its end. Condensed tool output stays retrievable with the recall tool.,default=true"`
	PolishLimit              *bool    `json:"polish_limit,omitempty" jsonschema:"description=Stop counting further edits as progress once the work plan is complete and every check passes\\, so an agent that keeps polishing finished work is asked to finish instead of running on.,default=true"`
	AdaptiveReasoning        *bool    `json:"adaptive_reasoning,omitempty" jsonschema:"description=Lower the reasoning effort one level during runs of successful read-only steps and restore it on the first edit\\, failure or new instruction. Never applied where an effort change would discard the provider prompt cache.,default=true"`
	RewriteGuard             *bool    `json:"rewrite_guard,omitempty" jsonschema:"description=Refuse to rewrite a large existing file in full when most of it would stay the same\\, and ask for targeted edits instead.,default=true"`
}

// ObservationMaskingEnabled reports whether stale tool outputs are masked.
func (h *Harness) ObservationMaskingEnabled() bool {
	return h == nil || defaultOn(h.ObservationMasking)
}

// ObservationRecent returns how many recent tool results stay unmasked.
func (h *Harness) ObservationRecent() int {
	if h == nil || h.ObservationKeepRecent <= 0 {
		return 10
	}
	return h.ObservationKeepRecent
}

// ScreenshotsKept returns how many recent tool images stay images.
func (h *Harness) ScreenshotsKept() int {
	if h == nil || h.ScreenshotKeep <= 0 {
		return 2
	}
	return h.ScreenshotKeep
}

// ReasoningMaskingEnabled reports whether old reasoning text may be masked.
func (h *Harness) ReasoningMaskingEnabled() bool {
	return h.ObservationMaskingEnabled() && (h == nil || defaultOn(h.ReasoningMasking))
}

// ScreenshotDownscaleEnabled reports whether older kept screenshots are
// sent as smaller copies.
func (h *Harness) ScreenshotDownscaleEnabled() bool {
	return h.ObservationMaskingEnabled() && (h == nil || defaultOn(h.ScreenshotDownscale))
}

// CacheReportEnabled reports whether prompt cache breaks are traced.
func (h *Harness) CacheReportEnabled() bool { return h == nil || defaultOn(h.CacheReport) }

// StableToolArrayEnabled reports whether the advertised tool list stays
// fixed between planned refresh points.
func (h *Harness) StableToolArrayEnabled() bool { return h == nil || defaultOn(h.StableToolArray) }

// ContextEpochsEnabled reports whether older steps are condensed at size
// thresholds instead of masked in small batches.
func (h *Harness) ContextEpochsEnabled() bool {
	return h.ObservationMaskingEnabled() && (h == nil || defaultOn(h.ContextEpochs))
}

// PolishLimitEnabled reports whether edits after verified completion stop
// counting as progress.
func (h *Harness) PolishLimitEnabled() bool { return h == nil || defaultOn(h.PolishLimit) }

// AdaptiveReasoningEnabled reports whether effort follows the step kind.
func (h *Harness) AdaptiveReasoningEnabled() bool {
	return h == nil || defaultOn(h.AdaptiveReasoning)
}

// RewriteGuardEnabled reports whether large near-identical rewrites are
// refused in favour of edits.
func (h *Harness) RewriteGuardEnabled() bool { return h == nil || defaultOn(h.RewriteGuard) }

// CompletionTimeout returns a bounded per-command verification budget.
func (h *Harness) CompletionTimeout() time.Duration {
	seconds := 120
	if h != nil && h.CompletionTimeoutSeconds > 0 {
		seconds = min(h.CompletionTimeoutSeconds, 600)
	}
	return time.Duration(seconds) * time.Second
}

// TraceEnabled reports whether local metadata traces are recorded.
func (h *Harness) TraceEnabled() bool { return h == nil || defaultOn(h.Trace) }

// CheckGuardEnabled reports whether weakened checks are flagged.
func (h *Harness) CheckGuardEnabled() bool { return h == nil || defaultOn(h.CheckGuard) }

// RequestChecklistEnabled reports whether requests get a checklist.
func (h *Harness) RequestChecklistEnabled() bool { return h == nil || defaultOn(h.RequestChecklist) }

// ParallelAlternativesEnabled reports whether stuck checks get worktrees
// for alternative approaches.
func (h *Harness) ParallelAlternativesEnabled() bool {
	return h == nil || defaultOn(h.ParallelAlternatives)
}

// FlakyChecksEnabled reports whether flaky checks are detected.
func (h *Harness) FlakyChecksEnabled() bool { return h == nil || defaultOn(h.FlakyChecks) }

// ErrorMemoryEnabled reports whether error fixes are remembered.
func (h *Harness) ErrorMemoryEnabled() bool { return h == nil || defaultOn(h.ErrorMemory) }

// EnvironmentEnabled reports whether installed toolchains are detected.
func (h *Harness) EnvironmentEnabled() bool { return h == nil || defaultOn(h.Environment) }

// DiffHygieneEnabled reports whether the change is scanned for leftovers.
func (h *Harness) DiffHygieneEnabled() bool { return h == nil || defaultOn(h.DiffHygiene) }

// BudgetLineEnabled reports whether the model is told its context use.
func (h *Harness) BudgetLineEnabled() bool { return h == nil || defaultOn(h.BudgetLine) }

// BatchingHintEnabled reports whether runs of single-call steps get a hint
// to batch independent calls.
func (h *Harness) BatchingHintEnabled() bool { return h == nil || defaultOn(h.BatchingHint) }

// AttachmentReferenceLimit returns the text attachment size above which a
// path and preview replace full prompt content. Negative disables references.
func (h *Harness) AttachmentReferenceLimit() int {
	if h == nil || h.AttachmentReferenceBytes == 0 {
		return 16 << 10
	}
	return h.AttachmentReferenceBytes
}

// IdleCompactionPolicy returns the opt-in idle duration and context floor.
func (h *Harness) IdleCompactionPolicy() (idle time.Duration, tokens int64, enabled bool) {
	if h == nil || h.IdleCompactMinutes <= 0 {
		return 0, 0, false
	}
	tokens = h.IdleCompactTokens
	if tokens == 0 {
		tokens = 32_000
	}
	return time.Duration(h.IdleCompactMinutes) * time.Minute, tokens, true
}

// FailureCorpusEnabled reports whether failed requests are saved.
func (h *Harness) FailureCorpusEnabled() bool { return h == nil || defaultOn(h.FailureCorpus) }

// StrategyHintsEnabled reports whether checks from similar projects are
// suggested.
func (h *Harness) StrategyHintsEnabled() bool { return h == nil || defaultOn(h.StrategyHints) }

// Evaluator holds settings for the completion gate. See Options.Evaluator.
type Evaluator struct {
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Kept for configuration compatibility. Automatic completion review is controlled by options.audit_mode (strict); in normal mode the model requests reviews through the audit tool and this block only configures the reviewer.,default=false"`
	// MaxRounds bounds how many times one request can be sent back to the
	// agent. The gate is a quality aid, not a proof of correctness: a
	// reviewer and an agent that keep disagreeing must not loop on the
	// user's money.
	MaxRounds int `json:"max_rounds,omitempty" jsonschema:"description=How many times one request can be sent back for fixes before the turn ends with the remaining findings reported. 0 uses the default.,default=2,example=3"`
}

// Router holds settings for the automatic model router. See Options.Router
// and docs/model-router.md.
type Router struct {
	// Enabled is on unless set to false. The fast model only ever runs
	// read-only steps: a change it attempts is handed to the strong model,
	// so routing lowers cost without letting the cheap model edit.
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn the model router on. The fast model only runs read-only steps; any change it attempts is handed to the strong model.,default=true"`
	// FastRole names the model role cheap steps run on. It may be any
	// model_roles entry or "small"; with no such role the small model is
	// used.
	FastRole string `json:"fast_role,omitempty" jsonschema:"description=Model role for cheap steps (reading\\, searching\\, summarizing\\, simple edits). Defaults to the \"fast\" role\\, then the \"small\" model.,default=fast,example=fast"`
	// StrongRole names the model role demanding steps run on. Empty uses
	// the session's own large model.
	StrongRole string `json:"strong_role,omitempty" jsonschema:"description=Model role for demanding steps. Empty uses the session's large model."`
	// MinDwellSteps is the fewest steps between two switches.
	MinDwellSteps int `json:"min_dwell_steps,omitempty" jsonschema:"description=Fewest steps between two model switches\\, to keep prompt caches warm. 0 uses the default.,default=3,example=4"`
	// DownshiftStreak is how many read-only steps in a row precede a move
	// back to the fast model.
	DownshiftStreak int `json:"downshift_streak,omitempty" jsonschema:"description=Consecutive read-only steps required before moving from the strong to the fast model. 0 uses the default.,default=2"`
	// ErrorStreak is how many failing steps in a row escalate to the strong
	// model.
	ErrorStreak int `json:"error_streak,omitempty" jsonschema:"description=Consecutive steps with failing tool calls that escalate to the strong model. 0 uses the default.,default=2"`
}

// PhaseRouting tunes when a step moves to the model configured for its work
// phase. Provider prompt caches are per model, so every model switch re-reads
// the context uncached; moving between reasoning efforts of the same model
// keeps the cache. The fields mirror modelrouter.PhaseConfig so config stays
// independent of the router package.
type PhaseRouting struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn phase model routing on. Roles named exploration\\, planning\\, implementation\\, verification or review opt a phase in; this switch disables the policy while keeping the roles configured.,default=true"`
	// MinDwellSteps is the fewest model steps between two phase switches.
	MinDwellSteps int `json:"min_dwell_steps,omitempty" jsonschema:"description=Fewest model steps between two phase model switches; keeps a short phase from bouncing the prompt cache. 0 uses the default.,default=2,example=3"`
	// MaxSwitchesPerTurn bounds phase switches in one turn.
	MaxSwitchesPerTurn int `json:"max_switches_per_turn,omitempty" jsonschema:"description=Maximum phase model switches in one turn. 0 uses the default.,default=6"`
	// DefaultHorizonSteps is the assumed remaining steps in a phase.
	DefaultHorizonSteps int `json:"default_horizon_steps,omitempty" jsonschema:"description=Assumed remaining steps in a phase when estimating whether a switch earns back its cache and latency cost. 0 uses the default.,default=3"`
	// HorizonSteps overrides the horizon per phase.
	HorizonSteps map[string]int `json:"horizon_steps,omitempty" jsonschema:"description=Per-phase expected remaining steps\\, keyed by phase name (exploration\\, planning\\, implementation\\, verification\\, review).,example={\"verification\":2}"`
	// ExpectedOutputTokens prices one step's expected reply size.
	ExpectedOutputTokens int64 `json:"expected_output_tokens,omitempty" jsonschema:"description=Expected output tokens per step used to compare model prices. 0 uses the default.,default=800"`
	// LatencyUSDPerMS turns milliseconds of step latency into dollars.
	LatencyUSDPerMS float64 `json:"latency_usd_per_ms,omitempty" jsonschema:"description=Dollar value of one millisecond of step latency when comparing models. 0 uses the default.,default=0.000002,minimum=0"`
	// CrossProviderLatencyMS is the first-step penalty for crossing providers.
	CrossProviderLatencyMS int64 `json:"cross_provider_latency_ms,omitempty" jsonschema:"description=One-off first-step latency penalty in milliseconds for switching to a different provider. 0 uses the default.,default=1500"`
	// CrossProviderCacheScale multiplies the cache priming penalty across providers.
	CrossProviderCacheScale float64 `json:"cross_provider_cache_scale,omitempty" jsonschema:"description=Multiplier on cache priming cost when a switch crosses providers. 0 or below 1 uses the default.,default=1.25,minimum=0"`
	// PhaseValueUSD is the quality value per step of using a phase's role model.
	PhaseValueUSD map[string]float64 `json:"phase_value_usd,omitempty" jsonschema:"description=USD-equivalent quality value per step of using the configured model for a phase. Omitted phases use built-in defaults; an explicit 0 disables the bonus.,example={\"verification\":0.04}"`
	// HysteresisUSD is the minimum net benefit required to switch.
	HysteresisUSD float64 `json:"hysteresis_usd,omitempty" jsonschema:"description=Minimum net benefit in dollars that justifies a phase model switch. 0 accepts any positive benefit.,default=0"`
	// OscillationWindow counts recent model steps for reversal detection.
	OscillationWindow int `json:"oscillation_window,omitempty" jsonschema:"description=How many recent model steps count when detecting the same model pair being switched back and forth. 0 uses the default.,default=6"`
	// OscillationLimit bounds same-pair switches inside the window before
	// the required benefit margin rises.
	OscillationLimit int `json:"oscillation_limit,omitempty" jsonschema:"description=How often the same model pair may switch inside the oscillation window before a larger benefit is required. 0 uses the default.,default=3"`
}

// IsEnabled reports whether the phase routing policy is on. Roles opt in;
// only an explicit false disables the policy.
func (p *PhaseRouting) IsEnabled() bool { return p == nil || defaultOn(p.Enabled) }

// FastRoleName returns the configured fast role, defaulting to "fast".
func (r *Router) FastRoleName() string {
	if r == nil || strings.TrimSpace(r.FastRole) == "" {
		return "fast"
	}
	return strings.TrimSpace(r.FastRole)
}

// IsEnabled reports whether the router is on.
func (r *Router) IsEnabled() bool { return r == nil || defaultOn(r.Enabled) }

// UnmarshalJSON makes a configured evaluator block enabled unless it says
// otherwise, so setting only max_rounds tunes the reviewer instead of turning
// it off. Whether the reviewer runs automatically is decided by
// options.audit_mode, not by this block.
func (e *Evaluator) UnmarshalJSON(data []byte) error {
	type plain Evaluator
	decoded := plain{Enabled: true}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*e = Evaluator(decoded)
	return nil
}

// EvaluatorSettings returns the independent reviewer's settings. With no
// evaluator block the zero settings apply; a block configures the reviewer
// used by the audit tool and by strict audit mode.
func (o *Options) EvaluatorSettings() Evaluator {
	if o == nil || o.Evaluator == nil {
		return Evaluator{Enabled: false}
	}
	return *o.Evaluator
}

// Audit mode values accepted by Options.AuditMode.
const (
	AuditModeOff    = "off"
	AuditModeNormal = "normal"
	AuditModeStrict = "strict"
)

// AuditModeValue returns the validated completion audit mode, defaulting to
// normal for an unset or unrecognized value.
func (o *Options) AuditModeValue() string {
	if o == nil {
		return AuditModeNormal
	}
	switch strings.ToLower(strings.TrimSpace(o.AuditMode)) {
	case AuditModeOff:
		return AuditModeOff
	case AuditModeStrict:
		return AuditModeStrict
	default:
		return AuditModeNormal
	}
}

// AuditEnabled reports whether completion audits (automatic checks and the
// on-demand audit tool) are available.
func (o *Options) AuditEnabled() bool {
	return o.AuditModeValue() != AuditModeOff
}

// EvaluatorAutoEnabled reports whether the independent reviewer runs on its
// own at the end of a turn that changed files. Only strict audit mode turns
// it on; in normal mode the decision belongs to the model through the audit
// tool, even when an evaluator block configures the reviewer.
func (o *Options) EvaluatorAutoEnabled() bool {
	if o == nil {
		return false
	}
	return o.AuditModeValue() == AuditModeStrict
}

// defaultEvaluatorRounds and maxEvaluatorRounds bound Evaluator.MaxRounds.
const (
	defaultEvaluatorRounds = 2
	maxEvaluatorRounds     = 5
)

// Rounds returns the configured round limit, defaulting to 2 for an unset
// value and capped at 5.
func (e Evaluator) Rounds() int {
	switch {
	case e.MaxRounds <= 0:
		return defaultEvaluatorRounds
	case e.MaxRounds > maxEvaluatorRounds:
		return maxEvaluatorRounds
	default:
		return e.MaxRounds
	}
}

// Memory bounds the persistent stores. The bounds matter because their
// contents are prepended to every request: raising them raises the cost of
// every turn. A negative value means unbounded.
type Memory struct {
	ProjectLimit int `json:"project_limit,omitempty" jsonschema:"description=Character limit for the project memory store (MEMORY.md). Negative means unbounded.,default=3200"`
	UserLimit    int `json:"user_limit,omitempty" jsonschema:"description=Character limit for the user profile store (USER.md). Negative means unbounded.,default=2000"`
}

// ProjectModel configures the living project model (see
// docs/project-model.md). The model is built on demand with the
// project_model tool or `project model build`; these options only govern how
// an existing model reaches the system prompt.
type ProjectModel struct {
	Inject          *bool `json:"inject,omitempty" jsonschema:"description=Put a compact summary of the project model into the system prompt when a model exists and the summary is small enough.,default=true"`
	AutoRefresh     *bool `json:"auto_refresh,omitempty" jsonschema:"description=Bring an existing project model up to date when a session starts\\, within a few seconds.,default=true"`
	MaxSummaryBytes int   `json:"max_summary_bytes,omitempty" jsonschema:"description=Largest summary placed in the system prompt. A larger one is left out.,default=2400,minimum=200,maximum=8000"`
}

// InjectEnabled reports whether the summary goes into the system prompt.
func (p *ProjectModel) InjectEnabled() bool { return p == nil || defaultOn(p.Inject) }

// AutoRefreshEnabled reports whether an existing model is refreshed at
// session start.
func (p *ProjectModel) AutoRefreshEnabled() bool { return p == nil || defaultOn(p.AutoRefresh) }

// SummaryBytes is the size limit of the prompt summary.
func (p *ProjectModel) SummaryBytes() int {
	if p == nil || p.MaxSummaryBytes <= 0 {
		return 2400
	}
	return min(max(p.MaxSummaryBytes, 200), 8000)
}

type MCPs map[string]MCPConfig

type MCP struct {
	Name string    `json:"name"`
	MCP  MCPConfig `json:"mcp"`
}

func (m MCPs) Sorted() []MCP {
	sorted := make([]MCP, 0, len(m))
	for k, v := range m {
		sorted = append(sorted, MCP{
			Name: k,
			MCP:  v,
		})
	}
	slices.SortFunc(sorted, func(a, b MCP) int {
		return strings.Compare(a.Name, b.Name)
	})
	return sorted
}

type LSPs map[string]LSPConfig

type LSP struct {
	Name string    `json:"name"`
	LSP  LSPConfig `json:"lsp"`
}

func (l LSPs) Sorted() []LSP {
	sorted := make([]LSP, 0, len(l))
	for k, v := range l {
		sorted = append(sorted, LSP{
			Name: k,
			LSP:  v,
		})
	}
	slices.SortFunc(sorted, func(a, b LSP) int {
		return strings.Compare(a.Name, b.Name)
	})
	return sorted
}

// ResolvedEnv returns m.Env with every value expanded through the
// given resolver. The returned slice is of the form "KEY=value" sorted
// by key so callers get deterministic output; the receiver's Env map is
// not mutated. On the first resolution failure it returns nil and an
// error that identifies the offending key; the inner resolver error is
// already sanitized by ResolveValue and is wrapped with %w so
// errors.Is/As continues to work. Callers are expected to surface it
// (for MCP, via StateError on the status card) rather than silently
// spawn the server with an empty credential.
//
// The resolver choice matters: in server mode pass the shell resolver
// so $VAR / $(cmd) expand; in client mode pass IdentityResolver so the
// template is forwarded verbatim and expansion happens on the server.
func (m MCPConfig) ResolvedEnv(r VariableResolver) ([]string, error) {
	return resolveEnvs(m.Env, r)
}

// ResolvedArgs returns m.Args with every element expanded through the
// given resolver. A fresh slice is allocated; m.Args is never mutated.
// On the first resolution failure it returns nil and an error
// identifying the offending positional index; the inner resolver error
// is already sanitized by ResolveValue and is wrapped with %w so
// errors.Is/As continues to work.
//
// See ResolvedEnv for guidance on picking a resolver.
func (m MCPConfig) ResolvedArgs(r VariableResolver) ([]string, error) {
	if len(m.Args) == 0 {
		return nil, nil
	}
	out := make([]string, len(m.Args))
	for i, a := range m.Args {
		v, err := r.ResolveValue(a)
		if err != nil {
			return nil, fmt.Errorf("arg %d: %w", i, err)
		}
		out[i] = v
	}
	return out, nil
}

// ResolvedURL returns m.URL expanded through the given resolver. The
// receiver is not mutated. Errors from the resolver are already
// sanitized by ResolveValue and are wrapped with %w for errors.Is/As.
//
// URLs run through the same shell-expansion pipeline as the other
// fields, so a literal '$' (e.g. OData query strings containing
// $filter/$select) must be escaped as '\$' or '${DOLLAR:-$}' to avoid
// being interpreted as a variable reference. Same constraint already
// applies to command, args, env, and headers.
//
// See ResolvedEnv for guidance on picking a resolver.
func (m MCPConfig) ResolvedURL(r VariableResolver) (string, error) {
	if m.URL == "" {
		return "", nil
	}
	v, err := r.ResolveValue(m.URL)
	if err != nil {
		return "", fmt.Errorf("url: %w", err)
	}
	return v, nil
}

// knownSessionlessMCPs is the set of MCP endpoint URLs (normalized, no
// trailing slash) that are known not to maintain an MCP session — they
// never issue a Mcp-Session-Id and reject the SEP-2575
// "subscriptions/listen" stream. Add an entry when a server is confirmed to
// behave this way.
var knownSessionlessMCPs = map[string]struct{}{
	"https://api.github.com/mcp":        {},
	"https://api.githubcopilot.com/mcp": {},
}

// IsSessionless reports whether the server should be treated as sessionless.
// An explicit Sessionless value wins; when unset, the resolved URL is matched
// against knownSessionlessMCPs (trailing slash ignored). The URL is resolved
// through r so $VAR-expanded endpoints are detected too; on a resolution
// error the explicit value (or false) is used.
func (m MCPConfig) IsSessionless(r VariableResolver) bool {
	if m.Sessionless != nil {
		return *m.Sessionless
	}
	url, err := m.ResolvedURL(r)
	if err != nil {
		return false
	}
	_, ok := knownSessionlessMCPs[strings.TrimSuffix(url, "/")]
	return ok
}

// ResolvedHeaders returns m.Headers with every value expanded through
// the given resolver. A fresh map is allocated; m.Headers is never
// mutated. On the first resolution failure it returns nil and an error
// identifying the offending header name; the inner resolver error is
// already sanitized by ResolveValue and is wrapped with %w so
// errors.Is/As continues to work.
//
// A header whose value resolves to the empty string (unset bare $VAR
// under lenient nounset, $(echo), or literal "") is omitted from the
// returned map — sending "X-Auth:" with an empty value is rejected by
// some providers and the user's intent in "optional, env-gated
// header" is clearly "absent when the var isn't set."
//
// See ResolvedEnv for guidance on picking a resolver.
func (m MCPConfig) ResolvedHeaders(r VariableResolver) (map[string]string, error) {
	if len(m.Headers) == 0 {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(m.Headers))
	// Sort keys so failures are reported deterministically when more
	// than one header would fail.
	keys := make([]string, 0, len(m.Headers))
	for k := range m.Headers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v, err := r.ResolveValue(m.Headers[k])
		if err != nil {
			return nil, fmt.Errorf("header %s: %w", k, err)
		}
		if v == "" {
			continue
		}
		out[k] = v
	}
	return out, nil
}

// ResolvedArgs returns l.Args with every element expanded through the
// given resolver. A fresh slice is allocated; l.Args is never mutated.
// On the first resolution failure it returns nil and an error
// identifying the offending positional index; the inner resolver error
// is already sanitized by ResolveValue and is wrapped with %w so
// errors.Is/As continues to work.
//
// Empty resolved values are kept (a deliberate "empty positional arg"
// like --flag "" is sometimes valid), matching MCPConfig.ResolvedArgs.
//
// The resolver choice matters: in server mode pass the shell resolver
// so $VAR / $(cmd) expand; in client mode pass IdentityResolver so the
// template is forwarded verbatim.
func (l LSPConfig) ResolvedArgs(r VariableResolver) ([]string, error) {
	if len(l.Args) == 0 {
		return nil, nil
	}
	out := make([]string, len(l.Args))
	for i, a := range l.Args {
		v, err := r.ResolveValue(a)
		if err != nil {
			return nil, fmt.Errorf("arg %d: %w", i, err)
		}
		out[i] = v
	}
	return out, nil
}

// ResolvedEnv returns l.Env with every value expanded through the
// given resolver. A fresh map is allocated; l.Env is never mutated.
// On the first resolution failure it returns nil and an error that
// identifies the offending key; the inner resolver error is already
// sanitized by ResolveValue and is wrapped with %w so errors.Is/As
// continues to work.
//
// Empty resolved values are kept ("FOO=" is a legitimate request;
// opt out via ${VAR:+...}), matching MCPConfig.ResolvedEnv.
//
// Shape note: this returns map[string]string rather than the []string
// shape MCPConfig.ResolvedEnv uses because the consumer
// (powernap.ClientConfig.Environment in internal/lsp/client.go) takes
// a map directly — returning a []string here would only force a
// round-trip back to a map at the call site.
//
// See ResolvedArgs for guidance on picking a resolver.
func (l LSPConfig) ResolvedEnv(r VariableResolver) (map[string]string, error) {
	if len(l.Env) == 0 {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(l.Env))
	// Sort keys so failures are reported deterministically when more
	// than one value would fail.
	keys := make([]string, 0, len(l.Env))
	for k := range l.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v, err := r.ResolveValue(l.Env[k])
		if err != nil {
			return nil, fmt.Errorf("env %q: %w", k, err)
		}
		out[k] = v
	}
	return out, nil
}

type Agent struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// This is the id of the system prompt used by the agent
	Disabled bool `json:"disabled,omitempty"`

	Model SelectedModelType `json:"model" jsonschema:"required,description=The model type to use for this agent,enum=large,enum=small,default=large"`

	// The available tools for the agent
	//  if this is nil, all tools are available
	AllowedTools []string `json:"allowed_tools,omitempty"`

	// this tells us which MCPs are available for this agent
	//  if this is empty all mcps are available
	//  the string array is the list of tools from the AllowedMCP the agent has available
	//  if the string array is nil, all tools from the AllowedMCP are available
	AllowedMCP map[string][]string `json:"allowed_mcp,omitempty"`

	// Overrides the context paths for this agent
	ContextPaths []string `json:"context_paths,omitempty"`
}

type Tools struct {
	Ls       ToolLs       `json:"ls,omitzero"`
	Grep     ToolGrep     `json:"grep,omitzero"`
	Glob     ToolGlob     `json:"glob,omitzero"`
	Bash     ToolBash     `json:"bash,omitzero"`
	View     ToolView     `json:"view,omitzero"`
	Browser  ToolBrowser  `json:"browser,omitzero"`
	Debugger ToolDebugger `json:"debugger,omitzero"`
	// LiveDebugger turns on hypothesis-driven investigations over DAP.
	LiveDebugger ToolLiveDebugger `json:"live_debugger,omitzero"`
	Computer     ToolComputer     `json:"computer,omitzero"`
	Devices      ToolDevices      `json:"devices,omitzero"`
	Teams        ToolTeams        `json:"teams,omitzero"`
	Swarm        ToolSwarm        `json:"swarm,omitzero"`

	CodeIntel ToolCodeIntel `json:"code_intel,omitzero"`
	Quality   ToolQuality   `json:"quality,omitzero"`
	Git       ToolGit       `json:"git,omitzero"`
	Docs      ToolDocs      `json:"docs,omitzero"`

	Captcha ToolCaptcha `json:"captcha,omitzero"`

	// VoiceCalls configures the phone voice assistant served by
	// "atlas phone serve" and the call tools that reach it.
	VoiceCalls ToolVoiceCalls `json:"voice_calls,omitzero" jsonschema:"description=Phone voice assistant (Twilio + ElevenLabs) and the call_owner tools. Off by default."`
}

// ToolVoiceCalls is the phone voice assistant configuration. It is a
// distinct type so the published schema names it apart from the root
// Config; convert with voice.Config(t) to use it.
type ToolVoiceCalls voice.Config

// ToolCaptcha configures the CAPTCHA solver chain the browser tool uses
// with captcha_solve. Image-text and math challenges are solved offline
// or by the model's own vision -- no external API is required. A remote
// token farm is only needed for reCAPTCHA / hCaptcha / Turnstile response
// tokens.
//
// API keys live in this block. A raw key works; "$ENV_VAR" or "${ENV_VAR}"
// expands from the environment at load time, and an OS-level
// ATLAS_CAPTCHA_API_KEY is used when the field is left empty.
type ToolCaptcha struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on CAPTCHA solving for the browser tool (captcha_detect / captcha_solve / captcha_fill).,default=true"`
	// Solvers is the preference order. Recognized names: math, remote.
	// Empty selects math plus remote when a key is configured.
	Solvers []string `json:"solvers,omitempty" jsonschema:"description=Solver order. Recognized names: math, remote. Empty selects the default chain."`
	// RemoteProvider is "2captcha", "capsolver" or "anticaptcha".
	RemoteProvider string `json:"remote_provider,omitempty" jsonschema:"description=Commercial token-farm backend for reCAPTCHA / hCaptcha / Turnstile response tokens: 2captcha, capsolver or anticaptcha. Only needed for those widgets.,example=2captcha"`
	// RemoteAPIKey is the token-farm key. Accepts a raw key or $ENV_VAR.
	RemoteAPIKey string `json:"remote_api_key,omitempty" jsonschema:"description=API key for remote_provider. Write the key directly or reference an environment variable as \\$MY_CAPTCHA_KEY. Only needed for token widgets.,example=$CAPTCHA_API_KEY"`
	// AttemptTimeout bounds a single solver try.
	AttemptTimeout *time.Duration `json:"attempt_timeout,omitempty" jsonschema:"description=How long one solver may run before falling back to showing the challenge image to the model,default=30s,example=45s"`
}

// IsEnabled reports whether CAPTCHA solving should be registered. On by
// default: the local math/OCR solvers are free and offline.
func (t ToolCaptcha) IsEnabled() bool {
	return ptrValOr(t.Enabled, true)
}

// ToolGit configures the read-only git tools -- status, log, blame and
// the like.
//
// Off by default like the other groups. The agent can already reach git
// through the shell; these tools exist because they parse git's
// machine-readable formats into compact answers, cannot modify anything,
// and so need no approval for what is a read.
type ToolGit struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on the read-only git tools (git_status and friends) so the agent can inspect the working tree and history without shelling out.,default=false"`
}

// IsEnabled reports whether the git tools should be registered.
func (t ToolGit) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// ToolQuality configures the code-quality and security tools --
// credential scanning, coverage, linting and the like.
//
// Off by default, on the same reasoning as the other groups: every
// registered tool costs context on every request. Worth turning on for
// any repository that is going to be pushed anywhere public.
type ToolQuality struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on the code-quality and security tools (scan_secrets and friends) so the agent can check a tree for leaked credentials and other quality problems.,default=false"`
}

// IsEnabled reports whether the quality tools should be registered.
func (t ToolQuality) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// ToolCodeIntel configures the static-analysis tools (dead_code and
// friends), which parse Go source with go/ast to answer structural
// questions the LSP tools cannot: what is unreferenced, what implements
// what, how packages depend on each other.
//
// Off by default. Not because they are dangerous -- every one of them is
// read-only -- but because each registered tool costs context on every
// single request, and these only earn that cost on a Go codebase the user
// is actually auditing.
type ToolCodeIntel struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on the Go static-analysis tools (dead_code and friends) so the agent can find unreferenced declarations and other structural facts without compiling the tree.,default=false"`
}

// IsEnabled reports whether the code-intelligence tools should be
// registered.
func (t ToolCodeIntel) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// ToolDocs configures the documentation tools (doc_index and friends),
// which read a tree's Markdown files to answer structural questions --
// what topics exist, where a section lives -- without the agent reading
// every file in full first.
//
// Off by default, the same reasoning as ToolCodeIntel: read-only, but not
// worth its context cost on a request that has nothing to do with a
// repository's documentation.
type ToolDocs struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on the documentation tools (doc_index and friends) so the agent can index and search a tree's Markdown files by heading.,default=false"`
}

// IsEnabled reports whether the documentation tools should be
// registered.
func (t ToolDocs) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// ToolTeams configures the team_send / team_read tools, which let
// sub-agents spawned from the same task (running in parallel or nested
// arbitrarily deep) broadcast short notes to each other via an in-memory
// mailbox. Off by default like the other opt-in tools, even though this
// one has no filesystem/network/process footprint at all -- it only
// matters once sub-agents are in play, so it stays out of the tool
// palette otherwise.
type ToolTeams struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Turn on team_send / team_read so sub-agents spawned by the same task can broadcast short notes to each other while still running.,default=false"`
}

// IsEnabled reports whether the team_send/team_read tools should be
// registered.
func (t ToolTeams) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// Swarm policy modes for the model-driven swarm_control tool.
const (
	SwarmPolicyOff  = "off"
	SwarmPolicyAuto = "auto"
	SwarmPolicyOn   = "on"
)

// ToolSwarm configures model-driven swarm mode through the swarm_control
// tool. "auto" (the default) lets the model enter a parallel swarm for
// hard or parallel work and leave it when done; "on" explicitly enables
// the same tool surface; "off" hides swarm_control so the model cannot
// start or stop swarms itself. Manual /swarm commands are unaffected.
type ToolSwarm struct {
	Mode string `json:"mode,omitempty" jsonschema:"description=Model-driven swarm mode. off hides swarm_control so the model cannot enter swarm mode itself; auto (default) lets it decide by task difficulty; on explicitly enables the same tool surface.,enum=off,enum=auto,enum=on,default=auto"`
}

// Policy normalizes the configured mode to one of off, auto, or on. An
// empty or unrecognized value falls back to auto, the default behavior.
func (t ToolSwarm) Policy() string {
	switch strings.ToLower(strings.TrimSpace(t.Mode)) {
	case SwarmPolicyOff:
		return SwarmPolicyOff
	case SwarmPolicyOn:
		return SwarmPolicyOn
	case SwarmPolicyAuto, "":
		return SwarmPolicyAuto
	default:
		return SwarmPolicyAuto
	}
}

// IsEnabled reports whether the model-facing swarm_control tool should be
// registered. Manual /swarm commands do not depend on this.
func (t ToolSwarm) IsEnabled() bool {
	return t.Policy() != SwarmPolicyOff
}

// ToolDebugger configures the debugger tool, which drives a Go program
// under Delve (`dlv dap`) over the Debug Adapter Protocol. Off by default,
// like the browser tool: it launches an external process and requires
// Delve to be installed. Scoped to Go/Delve only -- there is no claim of
// multi-language support.
type ToolDebugger struct {
	Enabled       *bool          `json:"enabled,omitempty" jsonschema:"description=Turn on the debugger tool so the agent can launch a Go program under Delve: set breakpoints / step / inspect variables. Requires a Delve (dlv) install on PATH (or dlv_path below).,default=false"`
	DlvPath       string         `json:"dlv_path,omitempty" jsonschema:"description=Path to the dlv binary. Empty uses dlv on PATH."`
	ActionTimeout *time.Duration `json:"action_timeout,omitempty" jsonschema:"description=How long a single debugger request (set breakpoints / step / evaluate / etc.) may run before it is aborted. Does not bound continue -- that waits for the program to actually stop.,default=30s,example=1m"`
}

// IsEnabled reports whether the debugger tool should be registered.
func (t ToolDebugger) IsEnabled() bool {
	return ptrValOr(t.Enabled, false)
}

// ToolComputer configures the computer-use tool, which lets the agent
// see the screen and drive the mouse and keyboard. On by default: the
// agent may control the desktop whenever it needs to. Set enabled=false
// (or run /computer-use) to turn it off. Windows only for now; other
// platforms report the tool as unavailable.
type ToolComputer struct {
	Overlay              *bool          `json:"overlay,omitempty" jsonschema:"description=Show a noninteractive Atlas activity overlay during tool execution.,default=true"`
	OverlayReducedMotion bool           `json:"overlay_reduced_motion,omitempty" jsonschema:"description=Disable animated activity effects.,default=false"`
	Enabled              *bool          `json:"enabled,omitempty" jsonschema:"description=Turn on the computer-use tool so the agent can screenshot the screen and click / drag / scroll / type / press keys on the real desktop. When on, actions run without per-action approval; when off, the tool refuses every call. Windows only.,default=true"`
	ActionTimeout        *time.Duration `json:"action_timeout,omitempty" jsonschema:"description=How long a single computer action (screenshot, click, type, etc.) may run before it is aborted.,default=30s,example=1m"`
}

// IsEnabled reports whether the computer-use tool should be registered.
func (t ToolComputer) IsEnabled() bool {
	return ptrValOr(t.Enabled, true)
}

// GetActionTimeout returns the user-defined per-action timeout, or its
// default.
func (t ToolComputer) GetActionTimeout() time.Duration {
	return ptrValOr(t.ActionTimeout, 30*time.Second)
}

// GetActionTimeout returns the user-defined per-action timeout, or its
// default.
func (t ToolDebugger) GetActionTimeout() time.Duration {
	return ptrValOr(t.ActionTimeout, 30*time.Second)
}

// ToolBrowser configures the browser tool, which drives a real
// Chrome/Chromium instance over the Chrome DevTools Protocol. Off by
// default since the user chose it: the tool is offered to the model, but a
// browser process is only launched when a call needs one, and every URL it
// reaches still goes through the permission prompt. Set enabled=false to
// remove it.
type ToolBrowser struct {
	Overlay              *bool          `json:"overlay,omitempty" jsonschema:"description=Show a noninteractive Atlas activity overlay during tool execution.,default=true"`
	OverlayReducedMotion bool           `json:"overlay_reduced_motion,omitempty" jsonschema:"description=Disable animated activity effects.,default=false"`
	Enabled              *bool          `json:"enabled,omitempty" jsonschema:"description=Turn on the browser tool so the agent can navigate / click / type / screenshot / run JavaScript in a real Chrome or Chromium instance. Requires a Chrome or Chromium install on PATH (or executable_path below). On unless set to false.,default=true"`
	ExecutablePath       string         `json:"executable_path,omitempty" jsonschema:"description=Path to a Chrome or Chromium binary. Empty auto-detects an installed browser."`
	Headless             *bool          `json:"headless,omitempty" jsonschema:"description=Run the browser without a visible window,default=true"`
	UseRealProfile       *bool          `json:"use_real_profile,omitempty" jsonschema:"description=Browse as you: copies your own Chrome profile - cookies, saved logins, extensions - into the directory Atlas launches from, so the agent starts already signed in wherever you are. Chrome cannot open the profile it is running on and refuses remote debugging on it, so this is a copy rather than a live view: signing in on one side does not reach the other. Delete the snapshot directory to take the copy again.,default=false"`
	RealProfilePin       string         `json:"real_profile_pin,omitempty" jsonschema:"description=Which Chrome profile use_real_profile copies when you have several. Empty copies the one you browsed with last - pin it if you do not want the profile you last touched deciding who the agent acts as.,example=Default"`
	UserDataDir          string         `json:"user_data_dir,omitempty" jsonschema:"description=Chrome profile directory to launch with. Cookies and logins written here survive between sessions, so the agent browses as a signed-in user instead of a blank profile. Empty uses a throwaway profile. Chrome cannot open a directory another running Chrome already holds, so point this at a directory of its own rather than at your everyday profile."`
	RemoteURL            string         `json:"remote_url,omitempty" jsonschema:"description=DevTools endpoint to drive a long-lived browser through (for example http://127.0.0.1:9222). If nothing is listening there Atlas starts one itself using user_data_dir and executable_path; that browser keeps running after Atlas exits so its logins and tabs survive. Attach to a Chrome you started yourself by giving it the same port. Chrome refuses remote debugging on your everyday profile so this is always a separate one - sign into it once and it stays signed in.,example=http://127.0.0.1:9222"`
	ActionTimeout        *time.Duration `json:"action_timeout,omitempty" jsonschema:"description=How long a single browser action (navigate / click / eval / etc.) may run before it is aborted,default=30s,example=1m"`
	IdleTimeout          *time.Duration `json:"idle_timeout,omitempty" jsonschema:"description=How long an unused browser session is kept open before it is closed automatically,default=10m,example=5m"`
}

// IsEnabled reports whether the browser tool should be registered.
func (t ToolBrowser) IsEnabled() bool {
	return ptrValOr(t.Enabled, true)
}

// UsesRealProfile reports whether new sessions launch from a copy of the
// user's own Chrome profile.
func (t ToolBrowser) UsesRealProfile() bool {
	return ptrValOr(t.UseRealProfile, false)
}

// GetRealProfilePin returns the profile name to copy, or empty for
// whichever the user browsed with last.
func (t ToolBrowser) GetRealProfilePin() string {
	return t.RealProfilePin
}

// GetUserDataDir returns the Chrome profile directory new sessions launch
// with. Empty means chromedp's own throwaway profile.
func (t ToolBrowser) GetUserDataDir() string {
	return t.UserDataDir
}

// GetRemoteURL returns the DevTools endpoint of a browser to attach to
// instead of launching one. Empty means launch.
func (t ToolBrowser) GetRemoteURL() string {
	return t.RemoteURL
}

// IsHeadless reports whether new sessions should run without a visible
// window.
func (t ToolBrowser) IsHeadless() bool {
	return ptrValOr(t.Headless, true)
}

// GetActionTimeout returns the user-defined per-action timeout, or its
// default.
func (t ToolBrowser) GetActionTimeout() time.Duration {
	return ptrValOr(t.ActionTimeout, 30*time.Second)
}

// GetIdleTimeout returns the user-defined session idle timeout, or its
// default.
func (t ToolBrowser) GetIdleTimeout() time.Duration {
	return ptrValOr(t.IdleTimeout, 10*time.Minute)
}

type ToolView struct {
	DefaultReadLimit *int  `json:"default_read_limit,omitempty" jsonschema:"description=Lines the view tool returns when the model does not say,default=200,example=500"`
	MaxLineLength    *int  `json:"max_line_length,omitempty" jsonschema:"description=How much of a single long line survives before it is cut,default=2000,example=500"`
	HashAnchors      *bool `json:"hash_anchors,omitempty" jsonschema:"description=Show a short content hash next to every line so edit can target a line by number instead of reproducing its exact text. Off by default: it adds a few characters to every line view returns in exchange for cheaper and more reliable single-line edits.,default=false"`
}

// Limits returns the user-defined read limit and line length. Zero means
// "unset": the view tool substitutes its own defaults rather than returning
// nothing.
func (t ToolView) Limits() (defaultReadLimit, maxLineLength int) {
	return ptrValOr(t.DefaultReadLimit, 0), ptrValOr(t.MaxLineLength, 0)
}

// HashAnchorsEnabled reports whether view should annotate each line with a
// content hash that edit's anchor_line/anchor_hash mode can target.
func (t ToolView) HashAnchorsEnabled() bool {
	return ptrValOr(t.HashAnchors, false)
}

type ToolBash struct {
	MaxOutputLength     *int `json:"max_output_length,omitempty" jsonschema:"description=Maximum width of the output the bash tool returns before its middle is dropped,default=30000,example=10000"`
	AutoBackgroundAfter *int `json:"auto_background_after,omitempty" jsonschema:"description=Seconds a command may run in the foreground before it becomes a background job,default=60,example=120"`
}

// Limits returns the user-defined output width and auto-background
// threshold. Zero means "unset": the bash tool substitutes its own defaults
// rather than truncating to nothing or backgrounding immediately.
func (t ToolBash) Limits() (maxOutputLength, autoBackgroundAfter int) {
	return ptrValOr(t.MaxOutputLength, 0), ptrValOr(t.AutoBackgroundAfter, 0)
}

type ToolLs struct {
	MaxDepth *int `json:"max_depth,omitempty" jsonschema:"description=Maximum depth for the ls tool,default=0,example=10"`
	MaxItems *int `json:"max_items,omitempty" jsonschema:"description=Maximum number of items to return for the ls tool,default=1000,example=100"`
}

// Limits returns the user-defined max-depth and max-items, or their defaults.
func (t ToolLs) Limits() (depth, items int) {
	return ptrValOr(t.MaxDepth, 0), ptrValOr(t.MaxItems, 0)
}

type ToolGrep struct {
	Timeout *time.Duration `json:"timeout,omitempty" jsonschema:"description=Timeout for the grep tool call,default=5s,example=10s"`
}

// GetTimeout returns the user-defined timeout or the default.
func (t ToolGrep) GetTimeout() time.Duration {
	return ptrValOr(t.Timeout, 5*time.Second)
}

type ToolGlob struct {
	Timeout *time.Duration `json:"timeout,omitempty" jsonschema:"description=Timeout for the glob tool call,default=30s,example=10s"`
}

// GetTimeout returns the user-defined timeout or the default.
func (t ToolGlob) GetTimeout() time.Duration {
	return ptrValOr(t.Timeout, 30*time.Second)
}

// HookConfig defines a user-configured shell command that fires on a hook
// event (e.g. PreToolUse). This is a pure-data struct: matcher compilation
// is owned by hooks.Runner so a JSON round-trip, merge, or reload can't
// silently drop compiled state.
type HookConfig struct {
	// Friendly display name shown in the TUI. Falls back to Command when empty.
	Name string `json:"name,omitempty" jsonschema:"description=Friendly display name shown in the TUI for this hook"`
	// Regex pattern tested against the tool name. Empty means match all.
	Matcher string `json:"matcher,omitempty" jsonschema:"description=Regex pattern tested against the tool name. Empty means match all tools."`
	// Shell command to execute.
	Command string `json:"command,omitempty" jsonschema:"description=Shell command to execute when the hook fires; mutually exclusive with prompt"`
	// OnlyOnError marks a hook configured under OnToolError: it is kept with the
	// PostToolUse hooks but fires only when the tool failed.
	OnlyOnError bool `json:"only_on_error,omitempty" jsonschema:"-"`
	// If narrows a hook further than Matcher: Tool(pattern) fires it only when
	// the call's main argument matches, for example Bash(git push*).
	If       string `json:"if,omitempty" jsonschema:"description=Only fire when the call matches Tool(pattern), for example Bash(git push*) or Edit(src/*.go). * matches any text."`
	Prompt   string `json:"prompt,omitempty" jsonschema:"description=Bounded read-only specialist task; mutually exclusive with command"`
	Agent    string `json:"agent,omitempty" jsonschema:"description=Named specialist for a prompt action"`
	MaxFires int    `json:"max_fires,omitempty" jsonschema:"description=Maximum agent actions per session and hook,default=3,minimum=1,maximum=16"`
	// Timeout in seconds. Default 30.
	Timeout int `json:"timeout,omitempty" jsonschema:"description=Timeout in seconds for the hook command,default=30"`
	// Required makes execution failure, timeout, or unavailable execution fail
	// closed. PreToolUse blocks dispatch; PostToolUse stops the turn because the
	// already-completed tool effect cannot be rolled back.
	Required bool `json:"required,omitempty" jsonschema:"description=Fail closed when this hook cannot execute successfully. PreToolUse blocks the call and PostToolUse stops the turn.,default=false"`
	// IncludeSubAgents also runs this hook for the tool calls of delegated
	// agents. Off by default: an ordinary hook fires for the top-level agent
	// only, so one delegated turn does not trigger it once per inner call.
	IncludeSubAgents bool `json:"include_sub_agents,omitempty" jsonschema:"description=Also run this hook for the tool calls of sub-agents; the payload then carries is_sub_agent,default=false"`
}

// DisplayName returns the hook name for display purposes. It returns Name
// when set, otherwise falls back to Command.
func (h *HookConfig) DisplayName() string {
	if h.Name != "" {
		return h.Name
	}
	if h.Prompt != "" {
		return "agent: " + h.Agent
	}
	return h.Command
}

// TimeoutDuration returns the hook timeout as a time.Duration, defaulting
// to 30s.
func (h *HookConfig) TimeoutDuration() time.Duration {
	if h.Timeout <= 0 {
		return 30 * time.Second
	}
	return time.Duration(h.Timeout) * time.Second
}

// Config holds the configuration for Atlas-Agent.
type Config struct {
	Schema string `json:"$schema,omitempty"`

	// We currently only support large/small as values here.
	Models map[SelectedModelType]SelectedModel `json:"models,omitempty" jsonschema:"description=Model configurations for different model types,example={\"large\":{\"model\":\"gpt-4o\",\"provider\":\"openai\"}}"`

	// Recently used models stored in the data directory config.
	RecentModels map[SelectedModelType][]SelectedModel `json:"recent_models,omitempty" jsonschema:"-"`

	// The providers that are configured
	Providers *csync.Map[string, ProviderConfig] `json:"providers,omitempty" jsonschema:"description=AI provider configurations"`

	MCP MCPs `json:"mcp,omitempty" jsonschema:"description=Model Context Protocol server configurations"`

	LSP LSPs `json:"lsp,omitempty" jsonschema:"description=Language Server Protocol configurations"`

	Options *Options `json:"options,omitempty" jsonschema:"description=General application options"`

	Permissions *Permissions `json:"permissions,omitempty" jsonschema:"description=Permission settings for tool usage"`

	Tools Tools `json:"tools,omitzero" jsonschema:"description=Tool configurations"`

	// Sage is the deep-expertise thinking layer: when enabled, every turn
	// selects the expert personas the work calls for (design, backend,
	// security, ...) and applies a rigorous reasoning, evidence and
	// decision-record protocol. Off by default.
	Sage sage.Settings `json:"sage,omitzero" jsonschema:"description=Deep-expertise thinking layer. Off by default; when enabled it equips every turn with domain personas and a rigorous reasoning, evidence and decision-record protocol, and raises reasoning effort where supported."`

	Hooks map[string][]HookConfig `json:"hooks,omitempty" jsonschema:"description=User-defined shell commands that fire on hook events (e.g. PreToolUse)"`

	// Env is a map of environment variables set on startup.
	Env map[string]string `json:"env,omitempty" jsonschema:"description=Environment variables to set on startup"`

	Agents map[string]Agent `json:"-"`
}

// cloneForWrite returns a copy of c that the store's typed field mutators
// may modify without racing readers of the currently published Config.
//
// Reads of a published Config take no lock beyond the pointer load, so a
// mutator must never write through the live pointer. Instead it clones,
// mutates the clone, and atomically swaps it in. The clone gives fresh
// copies of every field a typed mutator touches in place — Models,
// RecentModels, MCP, and Options (with its nested TUI pointer). Providers
// is a *csync.Map (internally synchronized) and is shared by reference;
// the remaining fields are immutable after load from the mutators'
// standpoint and are likewise shared.
func (c *Config) cloneForWrite() *Config {
	nc := *c
	nc.Models = maps.Clone(c.Models)
	nc.RecentModels = maps.Clone(c.RecentModels)
	nc.MCP = maps.Clone(c.MCP)
	if c.Options != nil {
		opts := *c.Options
		if c.Options.TUI != nil {
			tui := *c.Options.TUI
			opts.TUI = &tui
		}
		nc.Options = &opts
	}
	return &nc
}

// ensureTUI returns c.Options.TUI, allocating Options and TUI as needed so
// callers can assign TUI fields without nil checks.
func (c *Config) ensureTUI() *TUIOptions {
	if c.Options == nil {
		c.Options = &Options{}
	}
	if c.Options.TUI == nil {
		c.Options.TUI = &TUIOptions{}
	}
	return c.Options.TUI
}

func (c *Config) EnabledProviders() []ProviderConfig {
	var enabled []ProviderConfig
	for p := range c.Providers.Seq() {
		if !p.Disable {
			enabled = append(enabled, p)
		}
	}
	return enabled
}

// IsConfigured  return true if at least one provider is configured
func (c *Config) IsConfigured() bool {
	return len(c.EnabledProviders()) > 0
}

func (c *Config) GetModel(provider, model string) *catwalk.Model {
	if providerConfig, ok := c.Providers.Get(provider); ok {
		for _, m := range providerConfig.Models {
			if m.ID == model {
				return &m
			}
		}
	}
	return nil
}

// IsModelAvailable returns true if the provider is enabled, has at
// least one usable credential, and the model exists in its catalog.
// Unlike GetModel, it rejects disabled providers. This is the single
// availability gate for automatic model switching (session restore,
// model roles, subagent routing): a model that cannot actually serve
// must never be switched to automatically, or the turn dies on its
// auth/billing error before the user's chosen model ever runs.
func (c *Config) IsModelAvailable(provider, model string) bool {
	providerConfig, ok := c.Providers.Get(provider)
	if !ok || providerConfig.Disable {
		return false
	}
	if len(providerConfig.Credentials()) == 0 {
		return false
	}
	for _, m := range providerConfig.Models {
		if m.ID == model {
			return true
		}
	}
	return false
}

// ModelExists reports whether provider/model exists in the catalog at
// all, ignoring credentials and billing. It separates a broken
// explicit role assignment (nonexistent — a hard error) from an
// exhausted plan (exists but cannot serve — a graceful fallback).
func (c *Config) ModelExists(provider, model string) bool {
	providerConfig, ok := c.Providers.Get(provider)
	if !ok {
		return false
	}
	for _, m := range providerConfig.Models {
		if m.ID == model {
			return true
		}
	}
	return false
}

// RoleModelUsable reports whether a role's assigned model can actually
// serve right now. False for nonexistent and for unusable models. Role
// routing uses ModelExists alongside it to decide between hard-error
// (broken assignment) and fallback (exhausted plan).
func (c *Config) RoleModelUsable(model SelectedModel) bool {
	return c.IsModelAvailable(model.Provider, model.Model)
}

func (c *Config) GetProviderForModel(modelType SelectedModelType) *ProviderConfig {
	model, ok := c.Models[modelType]
	if !ok {
		return nil
	}
	if providerConfig, ok := c.Providers.Get(model.Provider); ok {
		return &providerConfig
	}
	return nil
}

func (c *Config) GetModelByType(modelType SelectedModelType) *catwalk.Model {
	model, ok := c.Models[modelType]
	if !ok {
		return nil
	}
	return c.GetModel(model.Provider, model.Model)
}

// StripRoleReference strips a leading "@" from a role reference, so a
// subagent's `model: "@research"` and a bare `model: "research"` resolve to
// the same role name.
func StripRoleReference(ref string) string {
	return strings.TrimPrefix(strings.TrimSpace(ref), "@")
}

// ResolveRole resolves a role reference to a concrete provider/model pair.
// name may be "large" or "small" (the built-in model types) or any key in
// Options.ModelRoles; a leading "@" is stripped so "@research" and
// "research" mean the same thing. Reports false if name is empty or names
// nothing configured.
func (c *Config) ResolveRole(name string) (SelectedModel, bool) {
	name = StripRoleReference(name)
	if name == "" {
		return SelectedModel{}, false
	}
	switch SelectedModelType(name) {
	case SelectedModelTypeLarge, SelectedModelTypeSmall:
		model, ok := c.Models[SelectedModelType(name)]
		return model, ok
	}
	if c.Options != nil {
		if model, ok := c.Options.ModelRoles[name]; ok {
			return c.canonicalSelection(model), true
		}
	}
	return c.resolveDirectModel(name)
}

// resolveDirectModel resolves a "provider/model" reference to a model in a
// configured provider's catalog. Model arbitrage uses it to hand a worker the
// route it picked; it never invents a model the catalog does not list.
func (c *Config) resolveDirectModel(ref string) (SelectedModel, bool) {
	provider, model, ok := strings.Cut(ref, "/")
	if !ok || provider == "" || model == "" || c.Providers == nil {
		return SelectedModel{}, false
	}
	pc, ok := c.Providers.Get(provider)
	if !ok || pc.Disable {
		return SelectedModel{}, false
	}
	if !slices.ContainsFunc(pc.Models, func(m catwalk.Model) bool { return m.ID == model }) {
		return SelectedModel{}, false
	}
	return SelectedModel{Provider: provider, Model: model}, true
}

// canonicalSelection maps a role's provider and model to their catalog IDs
// when they were saved as display names or in another letter case, such as
// "Chatgpt" and "GPT-6 Luna" for chatgpt and gpt-6-luna. Anything that does
// not match is returned unchanged.
func (c *Config) canonicalSelection(sel SelectedModel) SelectedModel {
	if c.Providers == nil {
		return sel
	}
	provider, ok := c.Providers.Get(sel.Provider)
	if !ok {
		for id, p := range c.Providers.Seq2() {
			if strings.EqualFold(id, sel.Provider) || strings.EqualFold(p.Name, sel.Provider) {
				provider, ok, sel.Provider = p, true, id
				break
			}
		}
	}
	if !ok {
		return sel
	}
	if slices.ContainsFunc(provider.Models, func(m catwalk.Model) bool { return m.ID == sel.Model }) {
		return sel
	}
	for _, m := range provider.Models {
		if strings.EqualFold(m.ID, sel.Model) || strings.EqualFold(m.Name, sel.Model) {
			sel.Model = m.ID
			break
		}
	}
	return sel
}

func (c *Config) LargeModel() *catwalk.Model {
	model, ok := c.Models[SelectedModelTypeLarge]
	if !ok {
		return nil
	}
	return c.GetModel(model.Provider, model.Model)
}

func (c *Config) SmallModel() *catwalk.Model {
	model, ok := c.Models[SelectedModelTypeSmall]
	if !ok {
		return nil
	}
	return c.GetModel(model.Provider, model.Model)
}

const maxRecentModelsPerType = 5

// allToolNames is the allowlist every agent's tool set is filtered
// through. A tool the coordinator builds but that is missing here is
// silently dropped: it is never offered to the model and nothing says so.
// TestEveryBuiltToolIsAllowed in internal/agent guards against that drift.
func allToolNames() []string {
	return []string{
		"agent",
		"agent_result",
		"bash",
		"goal",
		"atlas_info",
		"atlas_config",
		"atlas_logs",
		"job_output",
		"job_kill",
		"download",
		"edit",
		"exit_plan_mode",
		"enter_plan_mode",
		"image_compare",
		"image_generate",
		"pdf_render",
		"multiedit",
		"lsp_diagnostics",
		"lsp_references",
		"lsp_restart",
		"lsp_symbols",
		"lsp_definition",
		"lsp_call_hierarchy",
		"lsp_rename",
		"lsp_rename_file",
		"lsp_replace_symbol",
		"lsp_edit_plan",
		"fetch",
		"agentic_fetch",
		"orchestrate",
		"debate",
		"delegate",
		"script",
		"vibe",
		"facts",
		"inspect_file",
		"glob",
		"grep",
		"ls",
		"mailbox",
		"memory",
		"question",
		"request_permission",
		"session_read",
		"recall",
		"session_search",
		"issues",
		"knowledge",
		"skill_manage",
		"walkthrough",
		"sourcegraph",
		"todos",
		"design_system",
		"design_canvas",
		"workflow",
		"plan",
		"spec",
		"verify",
		"audit",
		"project_map",
		"project_model",
		"tool_search",
		"code_query",
		"bug_reproduce",
		"repro_minimize",
		"benchmark_compare",
		"failure_history",
		"api_probe",
		"security_scope",
		"security_run",
		"security_reference",
		"security_results",
		"security_playbook",
		"security_opplan",
		"debug_case",
		"debug_run",
		"debug_results",
		"a11y_audit",
		"interaction_audit",
		"visual_diff",
		"context_select",
		"test_select",
		"contract_diff",
		"requirement_trace",
		"migration_rehearse",
		"rehearse",
		"mutation_test",
		"worktree",
		"ui_verify",
		"stress_journey",
		"undo_feature",
		"handover",
		"time_lab",
		"dataset_forge",
		"assumption_check",
		"data_boundary",
		"cli_bridge",
		"scenario",
		"usage",
		"view",
		"video",
		"write",
		"list_mcp_resources",
		"read_mcp_resource",
		// Connected accounts configured in the web connection center.
		"slack",
		"discord",
		"github",
		"notion",
		"google_workspace",
		"outlook",

		// The opt-in tool groups below (see the Tools struct and
		// coordinator.buildTools) are only ever registered when their
		// group is enabled, but still need to be listed here -- an
		// agent's AllowedTools is filtered against this list regardless
		// of whether the tool was actually built, so a name missing here
		// makes the tool silently unusable even after the user turns its
		// group on.
		"browser",
		"debugger",
		"computer",
		"screen_annotate",
		// Devices
		"isolated_desktop",
		"android",
		"remote_node",
		"screen_mark",
		// Remote support works on the computer connected through /support.
		"remote_support",
		"app_loop",
		// Integrations hub and local apps.
		"integrations",
		"local_app",
		"blender",
		"install_security_audit",
		"verify_3d",
		"assets_3d",
		"design_sync",
		"skill_recorder",
		"incident_autopsy",
		"invariant_forge",
		"harness_tune",
		"supply_chain",
		"proof",
		"arbitrage_status",
		"debug_investigate",
		"debug_ask",
		"agent_jobs",
		"task_board",
		"source_memory",
		"attempt",
		"tool_pipeline",
		"team_send",
		"team_read",
		// CodeIntel
		"dead_code",
		"type_hierarchy",
		"import_graph",
		"impact_analysis",
		"code_metrics",
		"todo_scan",
		"api_surface",
		"anti_pattern_scan",
		"security_scan",
		"security_verify",
		"generate_docstring",
		"generate_tests",
		"semantic_code_search",
		"metric_export",
		"env_var_audit",
		// Quality
		"scan_secrets",
		"test_run",
		"coverage_report",
		"lint_run",
		"dep_audit",
		"docker_build_explain",
		"k8s_manifest_lint",
		"terraform_lint",
		"ci_cd_pipeline_debugger",
		"cloud_resource_costs",
		"log_tail",
		// Git
		"git_status",
		"git_log",
		"git_blame",
		"git_diff",
		"git_branches",
		"changelog_gen",
		"pr_describe",
		"pre_commit_guard",
		"git_conventional_commit",
		"git_conflict_resolver",
		"audit_trail",
		"git_commit_split",
		"github_pr_view",
		// Docs
		"doc_index",
		"call_owner",
		"call_status",
		"call_history",
		"call_transcript",
		"site_monitor",
		"swarm_control",
		"mode_switch",
		"sage_control",
	}
}

func resolveAllowedTools(allTools []string, disabledTools []string) []string {
	if disabledTools == nil {
		return allTools
	}
	// filter out disabled tools (exclude mode)
	return filterSlice(allTools, disabledTools, false)
}

func resolveReadOnlyTools(tools []string) []string {
	readOnlyTools := []string{"glob", "grep", "ls", "lsp_call_hierarchy", "lsp_definition", "lsp_symbols", "recall", "session_read", "session_search", "sourcegraph", "usage", "view", "video", "security_reference", "security_results", "debug_results"}
	// filter to only include tools that are in allowedtools (include mode)
	return filterSlice(tools, readOnlyTools, true)
}

func filterSlice(data []string, mask []string, include bool) []string {
	var filtered []string
	for _, s := range data {
		// if include is true, we include items that ARE in the mask
		// if include is false, we include items that are NOT in the mask
		if include == slices.Contains(mask, s) {
			filtered = append(filtered, s)
		}
	}
	return filtered
}

func (c *Config) SetupAgents() {
	allowedTools := c.profileTools(resolveAllowedTools(allToolNames(), c.Options.DisabledTools))

	agents := map[string]Agent{
		AgentCoder: {
			ID:           AgentCoder,
			Name:         "Coder",
			Description:  "An agent that helps with executing coding tasks.",
			Model:        c.agentModel(AgentCoder, SelectedModelTypeLarge),
			ContextPaths: c.Options.ContextPaths,
			AllowedTools: allowedTools,
		},

		AgentTask: {
			ID:           AgentTask,
			Name:         "Task",
			Description:  "An agent that helps with searching for context and finding implementation details.",
			Model:        c.agentModel(AgentTask, SelectedModelTypeLarge),
			ContextPaths: c.Options.ContextPaths,
			AllowedTools: resolveReadOnlyTools(allowedTools),
			// NO MCPs or LSPs by default
			AllowedMCP: map[string][]string{},
		},
	}
	c.Agents = agents
	if profile, ok := c.UsageProfiles()[c.Options.UsageProfile]; ok && profile.ReadOnly {
		for id, agent := range c.Agents {
			agent.AllowedMCP = map[string][]string{}
			c.Agents[id] = agent
		}
	}
}

// agentModel resolves which model type an agent should use: the override in
// Options.AgentModels for id, if one is set and names a real model type,
// otherwise def. This is where a role gets routed to a model tier -- coder
// stays on the large model by default, but a workspace that wants the task
// agent's searches on the small model sets it there instead of here.
func (c *Config) agentModel(id string, def SelectedModelType) SelectedModelType {
	if override, ok := c.Options.AgentModels[id]; ok && override.Valid() {
		return override
	}
	return def
}

func (c *ProviderConfig) TestConnection(resolver VariableResolver) error {
	return c.TestConnectionContext(context.Background(), resolver)
}

// TestConnectionContext validates the provider's credentials with a cheap,
// free request (a model or credit listing, never a completion). It stops
// when ctx ends.
func (c *ProviderConfig) TestConnectionContext(ctx context.Context, resolver VariableResolver) error {
	var (
		providerID = catwalk.InferenceProvider(c.ID)
		testURL    = ""
		headers    = make(map[string]string)
		apiKey, _  = resolver.ResolveValue(c.APIKey)
	)

	switch providerID {
	case catwalk.InferenceProviderMiniMax, catwalk.InferenceProviderMiniMaxChina:
		// NOTE: MiniMax has no good endpoint we can use to validate the API key.
		return nil
	case catwalk.InferenceProviderAlibabaSingapore:
		// NOTE: Alibaba has no good endpoint we can use to validate the API key.
		// Let's at least check the pattern.
		if !strings.HasPrefix(apiKey, "sk-") {
			return fmt.Errorf("invalid API key format for provider %s", c.ID)
		}
		return nil
	}

	switch c.Type {
	case catwalk.TypeOpenAI, catwalk.TypeOpenAICompat, catwalk.TypeOpenRouter:
		baseURL, _ := resolver.ResolveValue(c.BaseURL)
		baseURL = cmp.Or(baseURL, "https://api.openai.com/v1")

		switch providerID {
		case catwalk.InferenceProviderOpenRouter:
			testURL = baseURL + "/credits"
		case catwalk.InferenceProviderOpenCodeGo:
			if strings.Contains(baseURL, "/inference/go/") {
				testURL = baseURL + "/models"
			} else {
				testURL = strings.Replace(baseURL, "/go", "", 1) + "/models"
			}
		default:
			testURL = baseURL + "/models"
		}

		headers["Authorization"] = "Bearer " + apiKey
	case catwalk.TypeAnthropic:
		baseURL, _ := resolver.ResolveValue(c.BaseURL)
		baseURL = cmp.Or(baseURL, "https://api.anthropic.com/v1")

		switch providerID {
		case catwalk.InferenceKimiCoding:
			testURL = baseURL + "/v1/models"
		default:
			testURL = baseURL + "/models"
		}

		headers["x-api-key"] = apiKey
		headers["anthropic-version"] = "2023-06-01"
	case catwalk.TypeGoogle:
		baseURL, _ := resolver.ResolveValue(c.BaseURL)
		baseURL = cmp.Or(baseURL, "https://generativelanguage.googleapis.com")
		testURL = baseURL + "/v1beta/models?key=" + url.QueryEscape(apiKey)
	case catwalk.TypeBedrock:
		// NOTE: Bedrock has a `/foundation-models` endpoint that we could in
		// theory use, but apparently the authorization is region-specific,
		// so it's not so trivial.
		if strings.HasPrefix(apiKey, "ABSK") { // Bedrock API keys
			return nil
		}
		return errors.New("not a valid bedrock api key")
	case catwalk.TypeVercel:
		// NOTE: Vercel does not validate API keys on the `/models` endpoint.
		if strings.HasPrefix(apiKey, "vck_") { // Vercel API keys
			return nil
		}
		return errors.New("not a valid vercel api key")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	client := &http.Client{}
	req, err := http.NewRequestWithContext(ctx, "GET", testURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create request for provider %s: %w", c.ID, err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for k, v := range c.ExtraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to create request for provider %s: %w", c.ID, err)
	}
	defer resp.Body.Close()

	switch providerID {
	case catwalk.InferenceProviderZAI:
		if resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("failed to connect to provider %s: %s", c.ID, resp.Status)
		}
	default:
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("failed to connect to provider %s: %s", c.ID, resp.Status)
		}
	}
	return nil
}

// resolveEnvs expands every value in envs through the given resolver
// and returns a fresh "KEY=value" slice sorted by key. The input map is
// not mutated. On the first resolution failure it returns nil and an
// error identifying the offending variable; the inner resolver error is
// already sanitized by ResolveValue and is wrapped with %w.
func resolveEnvs(envs map[string]string, r VariableResolver) ([]string, error) {
	if len(envs) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(envs))
	for k := range envs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	res := make([]string, 0, len(envs))
	for _, k := range keys {
		v, err := r.ResolveValue(envs[k])
		if err != nil {
			return nil, fmt.Errorf("env %s: %w", k, err)
		}
		res = append(res, fmt.Sprintf("%s=%s", k, v))
	}
	return res, nil
}

func ptrValOr[T any](t *T, el T) T {
	if t == nil {
		return el
	}
	return *t
}
