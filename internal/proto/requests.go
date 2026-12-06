package proto

import (
	"encoding/json"
	"fmt"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// ConfigSetRequest represents a request to set a config field.
type ConfigSetRequest struct {
	Scope config.Scope `json:"scope"`
	Key   string       `json:"key"`
	Value any          `json:"value"`
}

// ConfigRemoveRequest represents a request to remove a config field.
type ConfigRemoveRequest struct {
	Scope config.Scope `json:"scope"`
	Key   string       `json:"key"`
}

// ConfigModelRequest represents a request to update the preferred model.
type ConfigModelRequest struct {
	Scope     config.Scope             `json:"scope"`
	ModelType config.SelectedModelType `json:"model_type"`
	Model     config.SelectedModel     `json:"model"`
}

// ConfigCompactRequest represents a request to set compact mode.
type ConfigCompactRequest struct {
	Scope   config.Scope `json:"scope"`
	Enabled bool         `json:"enabled"`
}

// APIKeyKind discriminates the kind of credential carried in a
// ConfigProviderKeyRequest. JSON's `any` loses Go type information, so
// the wire format names the kind explicitly and the server decodes
// APIKey accordingly.
type APIKeyKind string

const (
	// APIKeyKindString is a plain string API key.
	APIKeyKindString APIKeyKind = "string"
	// APIKeyKindOAuth is an oauth.Token credential.
	APIKeyKindOAuth APIKeyKind = "oauth"
)

// ConfigProviderKeyRequest represents a request to set a provider API
// key. APIKey is the raw JSON for the credential; Kind selects the
// concrete Go type APIKey should be decoded into via DecodeAPIKey.
type ConfigProviderKeyRequest struct {
	Scope      config.Scope    `json:"scope"`
	ProviderID string          `json:"provider_id"`
	Kind       APIKeyKind      `json:"kind"`
	APIKey     json.RawMessage `json:"api_key"`
	// AddAccount saves the credential as a further account of the
	// provider instead of replacing the signed-in one.
	AddAccount bool `json:"add_account,omitempty"`
}

// ConfigProviderAccountRequest changes one saved account of a provider.
// Action is "primary" (make it the first account), "remove", "disable" or
// "enable".
type ConfigProviderAccountRequest struct {
	Scope      config.Scope `json:"scope"`
	ProviderID string       `json:"provider_id"`
	Slot       string       `json:"slot"`
	Action     string       `json:"action"`
}

// DecodeAPIKey decodes APIKey into the Go type indicated by Kind. It
// returns a string for APIKeyKindString and a *oauth.Token for
// APIKeyKindOAuth. An unknown kind or malformed payload is reported
// as an error.
func (r ConfigProviderKeyRequest) DecodeAPIKey() (any, error) {
	switch r.Kind {
	case APIKeyKindString:
		var s string
		if err := json.Unmarshal(r.APIKey, &s); err != nil {
			return nil, fmt.Errorf("decode api key string: %w", err)
		}
		return s, nil
	case APIKeyKindOAuth:
		var tok oauth.Token
		if err := json.Unmarshal(r.APIKey, &tok); err != nil {
			return nil, fmt.Errorf("decode api key oauth token: %w", err)
		}
		return &tok, nil
	default:
		return nil, fmt.Errorf("unsupported api key kind %q", r.Kind)
	}
}

// ConfigRefreshOAuthRequest represents a request to refresh an OAuth token.
type ConfigRefreshOAuthRequest struct {
	Scope      config.Scope `json:"scope"`
	ProviderID string       `json:"provider_id"`
}

// Subagent is the wire form of a subagent definition (see
// internal/subagents.Subagent) for the subagent management endpoints.
type Subagent struct {
	Contract      *subagents.RoleContract `json:"contract,omitempty"`
	ReadOnly      bool                    `json:"read_only,omitempty"`
	AllowCommands bool                    `json:"allow_commands,omitempty"`
	Tools         []string                `json:"tools,omitempty"`
	Name          string                  `json:"name"`
	Description   string                  `json:"description"`
	Model         string                  `json:"model,omitempty"`
	Instructions  string                  `json:"instructions"`
	// Path is the file this subagent was loaded from, empty for one not
	// yet saved. Read-only: SaveSubagentRequest ignores it and resolves
	// the destination itself (see workspace.SaveSubagent).
	Path string `json:"path,omitempty"`
}

// SaveSubagentRequest is a request to create or update a subagent.
// UserScope selects the user subagents directory over the project's
// for a new subagent; it is ignored when one by this name already
// exists, which is saved back to wherever it already lives.
type SaveSubagentRequest struct {
	Subagent  Subagent `json:"subagent"`
	UserScope bool     `json:"user_scope"`
}

// ImportCopilotResponse represents the response from importing Copilot credentials.
type ImportCopilotResponse struct {
	Token   any  `json:"token"`
	Success bool `json:"success"`
}

// ProjectNeedsInitResponse represents whether a project needs initialization.
type ProjectNeedsInitResponse struct {
	NeedsInit bool `json:"needs_init"`
}

// ProjectInitPromptResponse represents the project initialization prompt.
type ProjectInitPromptResponse struct {
	Prompt string `json:"prompt"`
}

// AgentInitRequest represents a request to initialize the agent.
type AgentInitRequest struct {
	Interactive bool `json:"interactive"`
}

// AgentGoalRequest sets the goal a session works towards on its own. An
// empty goal ends the run and forgets the goal.
type AgentGoalRequest struct {
	Goal string `json:"goal"`
}

// AgentGoalStatus reports the autonomous run of a session. Active is false
// when none is running.
type AgentGoalStatus struct {
	Active bool   `json:"active"`
	Goal   string `json:"goal,omitempty"`
	Used   int    `json:"used,omitempty"`
	Budget int    `json:"budget,omitempty"`
}

// AgentSwarmRequest starts a swarm on a session with the given task. An empty
// task stops an active swarm.
type AgentSwarmRequest struct {
	Task string `json:"task"`
}

// AgentSwarmMessageRequest posts an owner instruction to an active swarm's
// team board, addressed to the lead.
type AgentSwarmMessageRequest struct {
	Text string `json:"text"`
}

// ActiveSwarm pairs a session ID with its active swarm status.
type ActiveSwarm struct {
	SessionID string      `json:"session_id"`
	Status    SwarmStatus `json:"status"`
}

// SwarmMember describes one agent participating on a swarm's team board.
type SwarmMember struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Since    string `json:"since"`
	LastPost string `json:"last_post,omitempty"`
}

// SwarmWorker describes one background sub-agent worker started by a swarm.
type SwarmWorker struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	State     string `json:"state"`
	StartedAt string `json:"started_at"`
	// Kind is "author" or "verifier" for swarm workers.
	Kind string `json:"kind,omitempty"`
	// FinishedAt is set once the worker has finished.
	FinishedAt string `json:"finished_at,omitempty"`
	// LastProgress is when the worker last showed progress.
	LastProgress string `json:"last_progress,omitempty"`
	// Verdict is a finished verifier's structured verdict: pass,
	// changes_required or blocked.
	Verdict string `json:"verdict,omitempty"`
}

// SwarmMessage is one message on the swarm's shared board.
type SwarmMessage struct {
	Seq  int      `json:"seq"`
	Name string   `json:"name"`
	Text string   `json:"text"`
	Time string   `json:"time"`
	To   []string `json:"to"`
}

// SwarmStatus reports the state of a session's swarm, including board members,
// background workers, recent board messages, and stall alerts.
type SwarmStatus struct {
	Active    bool           `json:"active"`
	Task      string         `json:"task,omitempty"`
	StartedAt string         `json:"started_at,omitempty"`
	Members   []SwarmMember  `json:"members"`
	Workers   []SwarmWorker  `json:"workers"`
	Messages  []SwarmMessage `json:"messages"`
	Alerts    []string       `json:"alerts"`
	// Budget reports the swarm's spend against its caps.
	Budget *SwarmBudget `json:"budget,omitempty"`
	// MaxWorkers is how many workers may run at once right now.
	MaxWorkers int `json:"max_workers,omitempty"`
}

// SwarmBudget reports what a swarm has spent against its configured caps.
type SwarmBudget struct {
	SpentUSD    float64 `json:"spent_usd"`
	LimitUSD    float64 `json:"limit_usd,omitempty"`
	Tokens      int64   `json:"tokens"`
	LimitTokens int64   `json:"limit_tokens,omitempty"`
	// Warning is set once 80% of a cap is used.
	Warning bool `json:"warning,omitempty"`
	// Exhausted is set once a cap is reached; no new workers start.
	Exhausted bool `json:"exhausted,omitempty"`
}

// EmptySwarmStatus returns an inactive SwarmStatus with non-nil slices so JSON
// serialization always emits [] rather than null.
func EmptySwarmStatus() SwarmStatus {
	return SwarmStatus{
		Members:  []SwarmMember{},
		Workers:  []SwarmWorker{},
		Messages: []SwarmMessage{},
		Alerts:   []string{},
	}
}

// AgentSideQuestionRequest asks a question that is answered in a separate
// read-only context and never added to the session.
type AgentSideQuestionRequest struct {
	Question string `json:"question"`
}

// AgentSideQuestionResponse is the answer to a side question. Model names
// the model that wrote it.
type AgentSideQuestionResponse struct {
	Answer string `json:"answer"`
	Model  string `json:"model,omitempty"`
}

// LSPStartRequest represents a request to start an LSP for a path.
type LSPStartRequest struct {
	Path string `json:"path"`
}

// FileTrackerReadRequest represents a request to record a file read.
type FileTrackerReadRequest struct {
	SessionID string `json:"session_id"`
	Path      string `json:"path"`
}

// MCPNameRequest represents a request targeting a named MCP server.
type MCPNameRequest struct {
	Name string `json:"name"`
}

// MCPPendingAuthServer describes an MCP server awaiting OAuth
// authentication, returned to clients so they can prompt the user.
type MCPPendingAuthServer struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// MCPAuthResponse describes the result of an MCP authentication request.
type MCPAuthResponse struct {
	// AuthURL is the OAuth authorization URL the user must visit, when
	// the flow is still in progress.
	AuthURL string `json:"auth_url,omitempty"`
}

// MCPReadResourceRequest represents a request to read an MCP resource.
type MCPReadResourceRequest struct {
	Name string `json:"name"`
	URI  string `json:"uri"`
}

// MCPGetPromptRequest represents a request to get an MCP prompt.
type MCPGetPromptRequest struct {
	ClientID string            `json:"client_id"`
	PromptID string            `json:"prompt_id"`
	Args     map[string]string `json:"args"`
}

// MCPGetPromptResponse represents the response from getting an MCP prompt.
type MCPGetPromptResponse struct {
	Prompt string `json:"prompt"`
}
