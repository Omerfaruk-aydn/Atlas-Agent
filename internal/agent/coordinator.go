package agent

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/prompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codemap"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/connections"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/schema"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-models/pkg/catwalk"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/discover"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/dots"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/envprobe"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/execution"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/factstore"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnessmetrics"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnesstune"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/history"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/hooks"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/integrations"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/interaction"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/isolation"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/knowledge"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/localapps"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/log"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/memory"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/copilot"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/projectmodel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/question"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sandbox"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secretprompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/support"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/anthropic"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/augment"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/azure"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/bedrock"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/claude"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/coderabbit"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/commandcode"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/factory"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/google"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/jetbrains"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/muse"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openai"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openaicompat"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/opencodecli"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openrouter"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/vercel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/windsurf"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/zed"
	openaisdk "github.com/openai/openai-go/v3/option"
	"github.com/qjebbs/go-jsons"
)

// Coordinator errors.
var (
	errCoderAgentNotConfigured         = errors.New("coder agent not configured")
	errModelProviderNotConfigured      = errors.New("model provider not configured")
	errLargeModelNotSelected           = errors.New("large model not selected")
	errSmallModelNotSelected           = errors.New("small model not selected")
	errLargeModelProviderNotConfigured = errors.New("large model provider not configured")
	errSmallModelProviderNotConfigured = errors.New("small model provider not configured")
	errLargeModelNotFound              = errors.New("large model not found in provider config")
	errSmallModelNotFound              = errors.New("small model not found in provider config")
)

// Copilot models that use the Responses API instead of Chat Completions.
var copilotResponsesModels = map[string]bool{
	"gpt-5.2":       true,
	"gpt-5.2-codex": true,
	"gpt-5.3-codex": true,
	"gpt-5.4":       true,
	"gpt-5.4-mini":  true,
	"gpt-5.5":       true,
	"gpt-5-mini":    true,
	"gpt-5.6-luna":  true,
	"gpt-5.6-terra": true,
	"gpt-5.6-sol":   true,
	"gpt-6-astra":   true,
	"gpt-6.2-astra": true,
	"gpt-6.2-sol":   true,
	"gpt-6-sol":     true,
	"gpt-6.1-sol":   true,
	"gpt-6.1-terra": true,
	"gpt-6-luna":    true,
}

// gatewayModelType follows the gateway's per-model protocol routing.
func gatewayModelType(providerID, modelID string) catwalk.Type {
	if strings.HasPrefix(modelID, "minimax-m3.1-flash") {
		return catwalk.TypeOpenAICompat
	}
	if strings.HasPrefix(modelID, "claude-") ||
		slices.Contains([]string{"qwen3.8-flash", "qwen3.7-max", "qwen3.7-plus", "qwen3.6-plus", "qwen3.5-plus"}, modelID) ||
		providerID == string(catwalk.InferenceProviderOpenCodeGo) &&
			(modelID == "qwen3.8-max" || strings.HasPrefix(modelID, "minimax-")) {
		return catwalk.TypeAnthropic
	}
	if strings.HasPrefix(modelID, "gpt-") ||
		slices.Contains([]string{"grok-4.7", "grok-4.6", "grok-4.5", "grok-build-0.1"}, modelID) ||
		strings.HasPrefix(modelID, "muse-spark-") {
		return catwalk.TypeOpenAI
	}
	if strings.HasPrefix(modelID, "gemini-") {
		return catwalk.TypeGoogle
	}
	return catwalk.TypeOpenAICompat
}

type Coordinator interface {
	WorkflowSnapshot(context.Context, string) (engineering.WorkflowSnapshot, error)
	WorkflowControl(context.Context, string, engineering.WorkflowControl) error
	// INFO: (kujtim) this is not used yet we will use this when we have multiple agents
	// SetMainAgent(string)
	Run(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) (*fantasy.AgentResult, error)
	// RunAccepted runs a call that was already accepted via
	// BeginAccepted on the fire-and-forget dispatch path. The handle is
	// the only carrier of accept-state across the backend.runAgent /
	// Coordinator / sessionAgent.Run layers: it reaches
	// sessionAgent.Run as SessionAgentCall.Accepted, where it is
	// consumed under dispatchMu once the accepted -> (cancel-on-entry |
	// queued | active) transition is chosen.
	RunAccepted(ctx context.Context, accept *AcceptedRun, sessionID, prompt string, attachments ...message.Attachment) (*fantasy.AgentResult, error)
	BeginAccepted(sessionID string) *AcceptedRun
	// StartGoal puts the session into an autonomous run towards goal:
	// it keeps taking turns of its own until the goal is reached, the
	// turn budget runs out, or something stops it. See goal.go.
	StartGoal(ctx context.Context, sessionID, goal string) error
	// ClearGoal ends an autonomous run and forgets the goal.
	ClearGoal(ctx context.Context, sessionID string) error
	// GoalStatus reports the goal a session is working towards and how
	// far into its budget it is. ok is false when no run is active.
	GoalStatus(sessionID string) (goal string, used, budget int, ok bool)
	// StartSwarm puts the session into swarm coordinator mode for task and
	// starts its first coordinator turn asynchronously. See swarm.go.
	StartSwarm(ctx context.Context, sessionID, task string) error
	// StopSwarm ends the session's swarm and cancels its background workers.
	StopSwarm(ctx context.Context, sessionID string) error
	// SwarmStatus reports the swarm state, board roster, background workers,
	// recent board messages, and stall alerts for sessionID.
	SwarmStatus(sessionID string) proto.SwarmStatus
	// ActiveMode returns the currently active session mode name for sessionID
	// (or the most recent session when sessionID is empty). Empty means the
	// ordinary coder prompt.
	ActiveMode(sessionID string) string
	// SageStatus reports Sage mode's effective state for sessionID.
	SageStatus(sessionID string) proto.SageStatus
	// SagePersonas returns the built-in and custom persona catalog.
	SagePersonas() []*sage.Persona
	// InvalidateSage drops the cached persona catalog after an edit.
	InvalidateSage()
	// SetSageOverride pins Sage on/off for one session; nil clears it.
	SetSageOverride(sessionID string, enabled *bool) bool
	// SetSagePinned replaces the session-only persona pins.
	SetSagePinned(sessionID string, names []string)
	// AskSideQuestion answers a question in a separate read-only
	// context without touching the session's history or prompt. It is
	// safe to call while the session is busy. See btw.go.
	AskSideQuestion(ctx context.Context, sessionID, question string) (SideAnswer, error)
	Cancel(sessionID string)
	CancelAll()
	IsSessionBusy(sessionID string) bool
	IsBusy() bool
	QueuedPrompts(sessionID string) int
	QueuedPromptsList(sessionID string) []string
	ClearQueue(sessionID string)
	DequeueLast(sessionID string) (string, bool)
	RemoveQueued(sessionID string, index int) bool
	ReorderQueue(sessionID string, from, to int) bool
	Summarize(context.Context, string) error
	Model() Model
	UpdateModels(ctx context.Context) error
	GenerateTitle(ctx context.Context, sessionID, prompt string)
}

type coordinator struct {
	// subLimiter is the one sub-agent concurrency pool shared by the
	// agent, orchestrate, delegate and debate tools.
	subLimiterMu sync.Mutex
	subLimiter   *concurrencyLimiter
	subLimiterN  int

	oracleBudgets sync.Map
	// harnessTuneSched runs the weekly harness auto-tuner when it is due.
	harnessTuneOnce  sync.Once
	harnessTuneSched *harnesstune.Scheduler
	automationMu     sync.Mutex
	automationCancel context.CancelFunc
	automationDone   chan struct{}
	engineering      *engineering.Store
	// copilotAuto reuses Copilot Auto sessions across rebuilt providers.
	copilotAuto copilot.AutoRouter
	// codeMap keeps each project's code map between calls.
	codeMap  *codemap.Builder
	cfg      *config.ConfigStore
	sessions session.Service
	// goalRuns holds the autonomous run for each session working
	// towards a goal (see goal.go). Absent means the session is
	// taking turns the ordinary way, one per prompt.
	goalRuns *csync.Map[string, *goalRun]
	// swarms holds the active per-session swarm runs (see swarm.go).
	swarms *csync.Map[string, *swarmRun]
	// modesMu guards the discovered mode catalog cache and the per-session
	// automatic mode router (see session_mode.go and auto_mode.go).
	modesMu       sync.RWMutex
	modesCache    []*subagents.Subagent
	modesCacheKey string
	modeRouter    *autoModeRouter
	// sageMu guards the Sage persona catalog cache and per-session Sage
	// router (see sage.go).
	sageMu         sync.RWMutex
	sageCatalog    []*sage.Persona
	sageCatalogKey string
	sageRouter     *sage.Router
	// goalJudge checks the agent's claim that a goal is reached. A nil
	// model means none is available for it, in which case the claim is
	// taken at face value. *csync.Value, not a plain field, so a
	// chat-driven change to the "goal" model role (or to the advisor it
	// falls back to) reaches an autonomous run already in progress -- see
	// UpdateModels.
	goalJudge   *csync.Value[ptrBox[Model]]
	messages    message.Service
	permissions permission.Service
	questions   question.Service
	secrets     secretprompt.Service
	history     history.Service
	filetracker filetracker.Service
	lspManager  *lsp.Manager
	notify      pubsub.Publisher[notify.Notification]
	runComplete pubsub.Publisher[notify.RunComplete]
	interactive bool

	currentAgent SessionAgent
	lifetime     context.Context
	agents       map[string]SessionAgent

	// Skills discovery results (session-start snapshot).
	allSkills    []*skills.Skill // Pre-filter: all discovered after dedup.
	activeSkills []*skills.Skill // Post-filter: active skills only.
	skillTracker *skills.Tracker

	// memory is the bounded prose the agent carries between sessions.
	memory *memory.Store

	// facts is the queryable, in-session fact store -- see
	// internal/factstore and facts.md for how it differs from memory.
	facts *factstore.Store

	// credentials round-robins between a provider's configured API keys
	// (ProviderConfig.APIKey/APIKeys) across session/model builds,
	// persisted to disk so `atlas provider usage` can show it and so
	// rotation survives process restarts. See internal/credentials.
	credentials *credentials.Rotator

	// teams tracks which sub-agents (however deeply nested) share a
	// mailbox for the team_send/team_read tools. See internal/teams.
	teams *teams.Registry

	// integrations and localApps back the integrations and local_app
	// tools; both are nil when the host did not provide them.
	integrations *integrations.Service
	localApps    *localapps.Manager
	support      *support.Service

	readyWg readyGate
}

// readyGate tracks the coordinator's setup work. Several runs wait for it,
// and a setup task may start more setup of its own. Go 1.26 panics if two
// WaitGroup.Wait calls overlap, or if Add happens while a Wait is still
// returning, so this gate waits on a condition instead of WaitGroup.Wait.
type readyGate struct {
	mu      sync.Mutex
	cond    *sync.Cond
	refs    int
	waiting bool
	err     error
}

func (g *readyGate) Go(fn func() error) {
	g.mu.Lock()
	if g.cond == nil {
		g.cond = sync.NewCond(&g.mu)
	}
	for g.waiting && g.refs == 0 {
		g.cond.Wait()
	}
	g.refs++
	g.mu.Unlock()
	go func() {
		err := fn()
		g.mu.Lock()
		defer g.mu.Unlock()
		if err != nil && g.err == nil {
			g.err = err
		}
		g.refs--
		if g.refs == 0 {
			g.cond.Broadcast()
		}
	}()
}

func (g *readyGate) Wait() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cond == nil {
		g.cond = sync.NewCond(&g.mu)
	}
	for g.refs > 0 {
		g.waiting = true
		g.cond.Wait()
		g.waiting = false
	}
	return g.err
}

// CoordinatorOptions holds the dependencies for NewCoordinator. Using a
// struct keeps the constructor self-documenting and avoids a long
// positional parameter list.
type CoordinatorOptions struct {
	Config      *config.ConfigStore
	Sessions    session.Service
	Messages    message.Service
	Permissions permission.Service
	Questions   question.Service
	// Secrets is optional; without it add_provider needs an env var.
	Secrets     secretprompt.Service
	History     history.Service
	FileTracker filetracker.Service
	LSPManager  *lsp.Manager
	Notify      pubsub.Publisher[notify.Notification]
	RunComplete pubsub.Publisher[notify.RunComplete]
	Skills      *skills.Manager
	Interactive bool
	// Integrations and LocalApps are shared with the TUI so the agent and
	// the /integrations and /app screens read the same state. Optional.
	Integrations *integrations.Service
	LocalApps    *localapps.Manager
	// Support is the /support service; remote_support works only on the
	// computer it connected to. Optional.
	Support *support.Service
}

func NewCoordinator(ctx context.Context, opts CoordinatorOptions) (Coordinator, error) {
	if opts.Config != nil {
		if cfg := opts.Config.Config(); cfg != nil && cfg.Options != nil && cfg.Options.Harness.EnvironmentEnabled() {
			// Detect toolchains in the background now, so the first
			// request already sees them.
			envprobe.Start()
		}
	}
	// Skills are pre-discovered by the caller (see app.New /
	// backend.CreateWorkspace) and passed in via the manager. If no
	// manager was provided (legacy callers), fall back to an in-line
	// discovery so the coordinator still works.
	var allSkills, activeSkills []*skills.Skill
	if opts.Skills != nil {
		allSkills = opts.Skills.AllSkills()
		activeSkills = opts.Skills.ActiveSkills()
	} else {
		allSkills, activeSkills = discoverSkills(opts.Config)
	}
	skillTracker := skills.NewTracker(activeSkills)

	c := &coordinator{
		lifetime:     ctx,
		cfg:          opts.Config,
		sessions:     opts.Sessions,
		messages:     opts.Messages,
		permissions:  opts.Permissions,
		questions:    opts.Questions,
		secrets:      opts.Secrets,
		history:      opts.History,
		filetracker:  opts.FileTracker,
		lspManager:   opts.LSPManager,
		notify:       opts.Notify,
		runComplete:  opts.RunComplete,
		agents:       make(map[string]SessionAgent),
		allSkills:    allSkills,
		activeSkills: activeSkills,
		skillTracker: skillTracker,
		memory:       memoryStore(opts.Config),
		facts:        factsStore(opts.Config),
		interactive:  opts.Interactive,
		credentials:  credentials.Load(filepath.Join(opts.Config.Config().Options.DataDirectory, credentials.StateFileName)),
		engineering:  engineering.NewStore(opts.Config.Config().Options.DataDirectory),
		codeMap:      codemap.NewBuilder(filepath.Join(opts.Config.Config().Options.DataDirectory, "codemap")),
		teams:        newTeamRegistry(opts.Config.Config().Options.DataDirectory),
		goalRuns:     csync.NewMap[string, *goalRun](),
		swarms:       csync.NewMap[string, *swarmRun](),
		modeRouter:   newAutoModeRouter(),
		goalJudge:    csync.NewValue(ptrBox[Model]{}),
		integrations: opts.Integrations,
		localApps:    opts.LocalApps,
		support:      opts.Support,
	}

	agentCfg, ok := opts.Config.Config().Agents[config.AgentCoder]
	if !ok {
		return nil, errCoderAgentNotConfigured
	}

	// TODO: make this dynamic when we support multiple agents
	prompt, err := coderPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}

	agent, err := c.buildAgent(ctx, prompt, agentCfg, false)
	if err != nil {
		return nil, err
	}
	c.currentAgent = agent
	c.agents[config.AgentCoder] = agent
	if approvals, ok := c.permissions.(permission.AutoApprovalService); ok {
		if worker, ok := agent.(*sessionAgent); ok {
			approvals.SetAutoApprover(smallModelPermissionApprover{worker: worker})
		}
	}
	if c.stateStore() != nil {
		automationContext, cancel := context.WithCancel(ctx)
		c.automationCancel = cancel
		c.automationDone = make(chan struct{})
		go func() { defer close(c.automationDone); c.automationLoop(automationContext) }()
	}
	return c, nil
}

// Run implements Coordinator.
func (c *coordinator) Run(ctx context.Context, sessionID string, prompt string, attachments ...message.Attachment) (*fantasy.AgentResult, error) {
	return c.run(ctx, nil, sessionID, prompt, attachments...)
}

// RunAccepted implements Coordinator.
func (c *coordinator) RunAccepted(ctx context.Context, accept *AcceptedRun, sessionID string, prompt string, attachments ...message.Attachment) (*fantasy.AgentResult, error) {
	return c.run(ctx, accept, sessionID, prompt, attachments...)
}

// run is the shared implementation behind Run and RunAccepted. When
// accept is non-nil it is threaded onto the SessionAgentCall as
// Accepted so sessionAgent.Run can consume the accept reservation under
// dispatchMu; when nil (the in-process/local path) no accept tracking
// applies.
func (c *coordinator) run(ctx context.Context, accept *AcceptedRun, sessionID string, prompt string, attachments ...message.Attachment) (*fantasy.AgentResult, error) {
	if err := ctx.Err(); err != nil {
		if accept != nil {
			accept.Close()
		}
		return nil, err
	}
	if ctx.Value(tools.ScheduledTurnKey{}) != true {
		var err error
		prompt, err = vault.Ephemeral.CaptureUserPrompt(sessionID, prompt)
		if err != nil {
			if accept != nil {
				accept.Close()
			}
			return nil, fmt.Errorf("prepare supplied credential: %w", err)
		}
	}
	if err := c.readyWg.Wait(); err != nil {
		return nil, err
	}
	if ctx.Value(tools.ScheduledTurnKey{}) == true && c.IsBusy() {
		return nil, ErrAutomationBusy
	}
	if goal, ok := c.resumeGoalRun(ctx, sessionID); ok && !c.IsSessionBusy(sessionID) {
		if err := c.persistGoal(ctx, sessionID, goal, true); err != nil {
			return nil, err
		}
	}

	// Start lazy MCP servers on the first turn that needs them; a turn in
	// flight holds them open so idle close cannot tear them down mid-run.
	releaseMCP := mcp.BeginActivity()
	defer releaseMCP()
	mcp.EnsureStarted(ctx)

	// MCP servers connect asynchronously (see mcp.Initialize).
	//
	// Interactive runs never wait for that to finish: the tool list below
	// is built from whatever is registered right now, servers still
	// connecting are simply absent from this run's palette, and they are
	// picked up by later runs once they register and publish
	// EventToolsListChanged. Blocking here froze the TUI for the duration
	// of the slowest server's connect timeout whenever a prompt was sent
	// before initialization finished — most visibly on the first message.
	//
	// Non-interactive runs get a single shot at the tool palette, so they
	// do wait for initialization to settle — but bounded by InitWaitBudget
	// rather than each server's connect timeout, so a server wedged
	// mid-handshake cannot stall a headless run for minutes. Past the
	// budget the turn proceeds without the stragglers; their tools simply
	// stay absent from this run.
	if !c.interactive {
		if err := mcp.WaitForInitBudget(ctx, mcp.InitWaitBudget); err != nil {
			return nil, fmt.Errorf("failed to wait for MCP initialization: %w", err)
		}
	}

	// refresh models before each run
	ctx, err := c.preparePromptContext(ctx, sessionID, promptIntentText(prompt, attachments))
	if err != nil {
		return nil, fmt.Errorf("prepare task prompt: %w", err)
	}
	if err := c.UpdateModels(ctx); err != nil {
		return nil, fmt.Errorf("failed to update models: %w", err)
	}

	model := c.currentAgent.Model()
	scopeID := ""
	if c.engineering != nil {
		scopeID = engineering.GetScope(ctx, sessionID).SessionID
	}
	var reason string
	model, reason = adaptiveEffort(ctx, c.engineering, scopeID, prompt, c.workBudgetOverride(), model)
	if reason != "" {
		slog.Info("Adapted reasoning effort to the work budget", "session_id", sessionID, "reason", reason)
		key := sessionID + "\x00" + model.ModelCfg.Provider + "\x00" + model.ModelCfg.Model + "\x00effort\x00" + model.ModelCfg.ReasoningEffort
		if _, seen := reportedAdjustments.LoadOrStore(key, true); !seen && c.notify != nil {
			c.notify.Publish(pubsub.CreatedEvent, notify.Notification{SessionID: sessionID, Type: notify.TypeCapabilityNotice, ProviderID: model.ModelCfg.Provider, Message: model.ModelCfg.Provider + "/" + model.ModelCfg.Model + ": " + reason})
		}
	}
	maxTokens := model.CatwalkCfg.DefaultMaxTokens
	if model.ModelCfg.MaxTokens != 0 {
		maxTokens = model.ModelCfg.MaxTokens
	}

	providerCfg, ok := c.cfg.Config().Providers.Get(model.ModelCfg.Provider)
	if !ok {
		return nil, errModelProviderNotConfigured
	}

	mergedOptions, temp, topP, topK, freqPenalty, presPenalty := mergeCallOptions(model, providerCfg)
	c.reportCapabilityAdjustments(sessionID, model, providerCfg)

	if err := c.refreshTokenIfExpired(ctx, providerCfg); err != nil {
		// NOTE(@andreynering): We don't return here because the event handling to ask the user to reauthenticate
		// depends on the flow below. If refresh fails, proceed with the token we have.
		slog.Error("Failed to refresh OAuth2 token. Proceeding with existing token.", "error", err)
	}

	// Coalesce per-attempt RunComplete payloads so only the final
	// outcome reaches subscribers. Without this, the first attempt's
	// failed RunComplete (unauthorized) would race ahead of the
	// retry's success, and `atlas run` would exit on the stale error
	// before ever seeing the retry result. Each attempt's
	// SessionAgentCall.OnComplete hook overwrites latest; we publish
	// exactly once after retries resolve, via PublishMustDeliver, so
	// a momentarily-full subscriber buffer can't silently drop the
	// terminal event.
	var (
		latest    notify.RunComplete
		hasLatest bool
	)
	onComplete := func(rc notify.RunComplete) {
		latest = rc
		hasLatest = true
	}
	// Propagate the caller-supplied RunID (set via agent.WithRunID
	// at the HTTP boundary in backend.SendMessage) onto the
	// SessionAgentCall so the terminal RunComplete event echoes it
	// back. Both attempts in the retry chain reuse the same RunID;
	// the coalesce closure publishes the final outcome under that
	// same correlator.
	runID := RunIDFromContext(ctx)
	run := func() (*fantasy.AgentResult, error) {
		return c.currentAgent.Run(ctx, SessionAgentCall{
			SystemPrompt:      frozenSystemPrompt(ctx),
			IdleOnly:          ctx.Value(tools.ScheduledTurnKey{}) == true,
			QueueContinuation: ctx.Value(queueContinuationKey{}) == true,
			SessionID:         sessionID,
			RunID:             runID,
			Prompt:            prompt,
			Attachments:       attachments,
			MaxOutputTokens:   maxTokens,
			ProviderOptions:   mergedOptions,
			Temperature:       temp,
			TopP:              topP,
			TopK:              topK,
			FrequencyPenalty:  freqPenalty,
			PresencePenalty:   presPenalty,
			OnComplete:        onComplete,
			Accepted:          accept,
			OnAuthRefresh:     c.makeAuthRefreshCallback(providerCfg),
		})
	}
	ctx = withTraceCarrier(ctx)
	beforeLoaded := c.skillTracker.LoadedNames()
	result, originalErr := run()
	logTurnSkillUsage(sessionID, prompt, c.activeSkills, c.skillTracker, beforeLoaded)

	// Notify only if still unauthorized after retry — a successful
	// retry means the user doesn't need to re-authenticate. AWS SSO is
	// handled transparently inside OnAuthRefresh, so it needs no post-run
	// notification here.
	if originalErr != nil && isUnauthorized(originalErr) && c.notify != nil {
		c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
			Type:       notify.TypeReAuthenticate,
			ProviderID: model.ModelCfg.Provider,
		})
	}

	// A session working towards a goal takes its next turn here, once
	// this one has finished and published. See advanceGoal.
	c.advanceGoal(ctx, sessionID, originalErr)

	if hasLatest && c.runComplete != nil {
		c.runComplete.PublishMustDeliver(ctx, pubsub.UpdatedEvent, latest)
		// Signal to the dispatcher (backend.runAgent) that the
		// authoritative terminal RunComplete for this run was already
		// emitted, so it does not publish a duplicate fallback for the
		// error it is about to receive.
		MarkRunCompletePublished(ctx)
	}
	return result, originalErr
}

// effectiveReasoningEffort returns the reasoning effort to apply for provider calls.
// It prefers the user-selected effort when valid, otherwise the model default when
// valid, and finally falls back to the first configured reasoning level.
func effectiveReasoningEffort(model Model) string {
	if !model.CatwalkCfg.CanReason {
		return ""
	}

	if effort := model.ModelCfg.ReasoningEffort; effort != "" && slices.Contains(model.CatwalkCfg.ReasoningLevels, effort) {
		return effort
	}
	if effort := model.CatwalkCfg.DefaultReasoningEffort; effort != "" && slices.Contains(model.CatwalkCfg.ReasoningLevels, effort) {
		return effort
	}
	if len(model.CatwalkCfg.ReasoningLevels) > 0 {
		return model.CatwalkCfg.ReasoningLevels[0]
	}
	return ""
}

func getProviderOptions(model Model, providerCfg config.ProviderConfig) fantasy.ProviderOptions {
	options, _ := resolveProviderOptions(model, providerCfg)
	return options
}

// resolveProviderOptions builds the provider options for a call and reports
// every requested setting that could not be applied as requested. Nothing
// the user configured is dropped silently: an unsupported effort, a setting
// for a model that cannot reason or options the adapter rejects are all
// returned as adjustments with a reason.
func resolveProviderOptions(model Model, providerCfg config.ProviderConfig) (options fantasy.ProviderOptions, adjustments []CapabilityAdjustment) {
	options = fantasy.ProviderOptions{}
	adjustments = reasoningAdjustments(model)
	parsed := func(name string, value fantasy.ProviderOptionsData, err error) {
		if err != nil {
			adjustments = append(adjustments, CapabilityAdjustment{
				Setting: "provider_options", Applied: "none",
				Reason: fmt.Sprintf("%s adapter rejected the merged options: %v", name, err),
			})
			return
		}
		options[name] = value
	}
	providerCfg.Type = adapterType(model, providerCfg)

	cfgOpts := []byte("{}")
	providerCfgOpts := []byte("{}")
	catwalkOpts := []byte("{}")

	if model.ModelCfg.ProviderOptions != nil {
		data, err := json.Marshal(model.ModelCfg.ProviderOptions)
		if err == nil {
			cfgOpts = data
		}
	}

	if providerCfg.ProviderOptions != nil {
		data, err := json.Marshal(providerCfg.ProviderOptions)
		if err == nil {
			providerCfgOpts = data
		}
	}

	if model.CatwalkCfg.Options.ProviderOptions != nil {
		data, err := json.Marshal(model.CatwalkCfg.Options.ProviderOptions)
		if err == nil {
			catwalkOpts = data
		}
	}

	readers := []io.Reader{
		bytes.NewReader(catwalkOpts),
		bytes.NewReader(providerCfgOpts),
		bytes.NewReader(cfgOpts),
	}

	got, err := jsons.Merge(readers)
	if err != nil {
		slog.Error("Could not merge call config", "err", err)
		adjustments = append(adjustments, CapabilityAdjustment{Setting: "provider_options", Applied: "none", Reason: "configured provider options could not be merged: " + err.Error()})
		return options, adjustments
	}

	mergedOptions := make(map[string]any)

	err = json.Unmarshal([]byte(got), &mergedOptions)
	if err != nil {
		slog.Error("Could not create config for call", "err", err)
		adjustments = append(adjustments, CapabilityAdjustment{Setting: "provider_options", Applied: "none", Reason: "configured provider options are not a JSON object: " + err.Error()})
		return options, adjustments
	}

	reasoningEffort := effectiveReasoningEffort(model)
	shouldSetEffort := model.CatwalkCfg.CanReason &&
		reasoningEffort != "" &&
		slices.Contains(model.CatwalkCfg.ReasoningLevels, reasoningEffort)

	switch providerCfg.Type {
	case openai.Name, azure.Name:
		_, hasReasoningEffort := mergedOptions["reasoning_effort"]
		if !hasReasoningEffort && shouldSetEffort {
			mergedOptions["reasoning_effort"] = reasoningEffort
		}
		if openai.IsResponsesModel(model.CatwalkCfg.ID) || providerCfg.ID == string(catwalk.InferenceProviderMetaAPI) || providerCfg.ID == "perplexity-agent" ||
			(providerCfg.ID == string(catwalk.InferenceProviderOpenCodeGo) || providerCfg.ID == string(catwalk.InferenceProviderOpenCodeZen)) {
			if openai.IsResponsesReasoningModel(model.CatwalkCfg.ID) && providerCfg.ID != "perplexity-agent" {
				mergedOptions["reasoning_summary"] = "auto"
				mergedOptions["include"] = []openai.IncludeType{openai.IncludeReasoningEncryptedContent}
			}
			value, err := openai.ParseResponsesOptions(mergedOptions)
			parsed(openai.Name, value, err)
		} else {
			value, err := openai.ParseOptions(mergedOptions)
			parsed(openai.Name, value, err)
		}

	case anthropic.Name, bedrock.Name, claude.Name, muse.Name:
		var (
			_, hasEffort = mergedOptions["effort"]
			_, hasThink  = mergedOptions["thinking"]
			extraBody    = make(map[string]any)
		)

		switch providerCfg.ID {
		case string(catwalk.InferenceProviderAlibabaSingapore), string(catwalk.InferenceProviderAlibabaUS):
			switch {
			case !hasEffort && shouldSetEffort:
				extraBody["reasoning_effort"] = reasoningEffort
			case !hasThink && model.CatwalkCfg.CanReason:
				if model.ModelCfg.Think {
					extraBody["thinking"] = map[string]any{"type": "enabled"}
				} else {
					extraBody["thinking"] = map[string]any{"type": "disabled"}
				}
			}
			mergedOptions["extra_body"] = extraBody

		default:
			switch {
			case !hasEffort && shouldSetEffort:
				mergedOptions["effort"] = reasoningEffort
			case !hasThink && model.ModelCfg.Think:
				mergedOptions["thinking"] = map[string]any{"budget_tokens": 2000}
			}
		}

		value, err := anthropic.ParseOptions(mergedOptions)
		parsed(anthropic.Name, value, err)

	case openrouter.Name:
		_, hasReasoning := mergedOptions["reasoning"]
		if !hasReasoning && shouldSetEffort {
			mergedOptions["reasoning"] = map[string]any{
				"enabled": true,
				"effort":  reasoningEffort,
			}
		}
		value, err := openrouter.ParseOptions(mergedOptions)
		parsed(openrouter.Name, value, err)

	case vercel.Name:
		_, hasReasoning := mergedOptions["reasoning"]
		if !hasReasoning && shouldSetEffort {
			mergedOptions["reasoning"] = map[string]any{
				"enabled": true,
				"effort":  reasoningEffort,
			}
		}
		value, err := vercel.ParseOptions(mergedOptions)
		parsed(vercel.Name, value, err)

	case google.Name:
		_, hasReasoning := mergedOptions["thinking_config"]
		// A model that cannot reason gets no thinking configuration, and an
		// empty level is never sent: both are rejected or ignored upstream.
		if !hasReasoning && model.CatwalkCfg.CanReason && (reasoningEffort != "" || strings.HasPrefix(model.CatwalkCfg.ID, "gemini-2")) {
			if strings.HasPrefix(model.CatwalkCfg.ID, "gemini-2") {
				mergedOptions["thinking_config"] = map[string]any{
					"thinking_budget":  2000,
					"include_thoughts": true,
				}
			} else {
				mergedOptions["thinking_config"] = map[string]any{
					"thinking_level":   reasoningEffort,
					"include_thoughts": true,
				}
			}
		}
		value, err := google.ParseOptions(mergedOptions)
		parsed(google.Name, value, err)

	case antigravity.Name:
		_, hasEffort := mergedOptions["thinking_level"]
		if !hasEffort && shouldSetEffort {
			mergedOptions["thinking_level"] = reasoningEffort
		}
		value, err := antigravity.ParseOptions(mergedOptions)
		parsed(antigravity.Name, value, err)

	case openaicompat.Name:
		extraBody, _ := mergedOptions["extra_body"].(map[string]any)
		if extraBody == nil {
			extraBody = make(map[string]any)
		}

		_, hasReasoningEffort := mergedOptions["reasoning_effort"]
		if !hasReasoningEffort && shouldSetEffort {
			switch providerCfg.ID {
			case string(catwalk.InferenceProviderXiaomi),
				string(catwalk.InferenceProviderXiaomiPlanCN),
				string(catwalk.InferenceProviderXiaomiPlanSGP),
				string(catwalk.InferenceProviderXiaomiPlanAMS):
				// MiMo uses thinking.type rather than reasoning_effort.
			case string(catwalk.InferenceProviderIoNet):
				extraBody["reasoning"] = map[string]string{"effort": reasoningEffort}
			case string(catwalk.InferenceProviderOpenCodeGo), string(catwalk.InferenceProviderOpenCodeZen):
				// MiniMax models use the "thinking" parameter instead of
				// "reasoning_effort". Other models on these providers still
				// use the standard field.
				if !strings.HasPrefix(strings.ToLower(model.CatwalkCfg.ID), "minimax") ||
					strings.HasPrefix(strings.ToLower(model.CatwalkCfg.ID), "minimax-m3.1-flash") {
					mergedOptions["reasoning_effort"] = reasoningEffort
				}
			default:
				mergedOptions["reasoning_effort"] = reasoningEffort
			}
		}

		// "reasoning effort" is a standard OpenAI field, but "thinking" is not.
		// Setting it in the right way for each provider.
		// TODO: Abstract this in Fantasy somehow?
		// TODO: Allow custom providers to specify how to set this?
		switch providerCfg.ID {
		case string(catwalk.InferenceProviderXiaomi),
			string(catwalk.InferenceProviderXiaomiPlanCN),
			string(catwalk.InferenceProviderXiaomiPlanSGP),
			string(catwalk.InferenceProviderXiaomiPlanAMS):
			if _, configured := extraBody["thinking"]; !configured && model.CatwalkCfg.CanReason {
				thinkingType := "disabled"
				// A selected effort takes precedence over the legacy thinking toggle.
				if reasoningEffort != "" && reasoningEffort != "none" || reasoningEffort == "" && model.ModelCfg.Think {
					thinkingType = "enabled"
				}
				extraBody["thinking"] = map[string]any{"type": thinkingType}
			}
		case string(catwalk.InferenceProviderIoNet):
			if _, ok := extraBody["reasoning"]; !ok && model.CatwalkCfg.CanReason {
				if model.ModelCfg.Think {
					extraBody["reasoning"] = map[string]string{"effort": "medium"}
				} else {
					extraBody["reasoning"] = map[string]string{"effort": "none"}
				}
			}

		case string(catwalk.InferenceProviderZAI), string(catwalk.InferenceProviderZAIAPI), string(catwalk.InferenceProviderDeepSeek):
			if model.CatwalkCfg.ID == "glm-5.3-flash" || model.ModelCfg.Think || reasoningEffort != "" {
				extraBody["thinking"] = map[string]any{"type": "enabled"}
			} else {
				extraBody["thinking"] = map[string]any{"type": "disabled"}
			}

		case string(catwalk.InferenceProviderFireworks):
			// NOTE: Fireworks break if we set both `reasoning_effort` and `thinking`.
			if reasoningEffort == "" {
				if model.ModelCfg.Think {
					extraBody["thinking"] = map[string]any{"type": "enabled"}
				} else {
					extraBody["thinking"] = map[string]any{"type": "disabled"}
				}
			}

		case string(catwalk.InferenceProviderBaseten):
			extraBody["chat_template_args"] = map[string]any{
				"enable_thinking": model.ModelCfg.Think || reasoningEffort != "" && reasoningEffort != "none",
			}

		case string(catwalk.InferenceProviderOpenCodeGo), string(catwalk.InferenceProviderOpenCodeZen):
			// MiniMax M3 uses the "thinking" parameter to control reasoning.
			// "reasoning_split" must be true so thinking content is returned
			// in the "reasoning_content" field instead of inline in "content".
			if strings.HasPrefix(strings.ToLower(model.CatwalkCfg.ID), "minimax") {
				if model.CatwalkCfg.CanReason && (model.ModelCfg.Think || reasoningEffort != "") {
					extraBody["thinking"] = map[string]any{"type": "adaptive"}
					extraBody["reasoning_split"] = true
				} else {
					extraBody["thinking"] = map[string]any{"type": "disabled"}
				}
			}

		case string(catwalk.InferenceProviderAlibabaCoding),
			string(catwalk.InferenceProviderAlibabaCodingCN),
			string(catwalk.InferenceProviderAlibabaPlanSGP),
			string(catwalk.InferenceProviderAlibabaPlanCN),
			string(catwalk.InferenceProviderAlibabaTeamSGP),
			string(catwalk.InferenceProviderAlibabaTeamCN),
			string(catwalk.InferenceProviderAlibabaSingapore),
			string(catwalk.InferenceProviderAlibabaUS):
			if model.CatwalkCfg.CanReason {
				if model.CatwalkCfg.ID == "glm-5.3" {
					extraBody["enable_thinking"] = true
				} else if strings.HasPrefix(strings.ToLower(model.CatwalkCfg.ID), "minimax") {
					if _, configured := extraBody["thinking"]; !configured {
						extraBody["thinking"] = map[string]any{"type": "adaptive"}
					}
				} else if _, configured := extraBody["enable_thinking"]; !configured {
					extraBody["enable_thinking"] = model.ModelCfg.Think || reasoningEffort != "" || model.CatwalkCfg.ID == "glm-5.3" || model.CatwalkCfg.ID == "kimi-k2.7-code"
				}
			}
		}

		mergedOptions["extra_body"] = extraBody

		value, err := openaicompat.ParseOptions(mergedOptions)
		parsed(openaicompat.Name, value, err)

	default:
		// Known custom providers (litellm, ollama, omlx) are
		// openai-compat under the hood.
		if discover.IsKnownCustomProvider(string(providerCfg.Type)) {
			value, err := openaicompat.ParseOptions(mergedOptions)
			parsed(openaicompat.Name, value, err)
		}
	}

	return options, adjustments
}

func mergeCallOptions(model Model, cfg config.ProviderConfig) (fantasy.ProviderOptions, *float64, *float64, *int64, *float64, *float64) {
	modelOptions := getProviderOptions(model, cfg)
	temp := cmp.Or(model.ModelCfg.Temperature, model.CatwalkCfg.Options.Temperature)
	topP := cmp.Or(model.ModelCfg.TopP, model.CatwalkCfg.Options.TopP)
	topK := cmp.Or(model.ModelCfg.TopK, model.CatwalkCfg.Options.TopK)
	freqPenalty := cmp.Or(model.ModelCfg.FrequencyPenalty, model.CatwalkCfg.Options.FrequencyPenalty)
	presPenalty := cmp.Or(model.ModelCfg.PresencePenalty, model.CatwalkCfg.Options.PresencePenalty)
	return modelOptions, temp, topP, topK, freqPenalty, presPenalty
}

func (c *coordinator) buildAgent(ctx context.Context, prompt *prompt.Prompt, agent config.Agent, isSubAgent bool) (SessionAgent, error) {
	large, small, largeFallbacks, smallFallbacks, err := c.buildAgentModels(ctx, isSubAgent)
	if err != nil {
		return nil, err
	}
	if isSubAgent {
		// A configured role named after the agent routes its work to that
		// model: "task" puts the generic sub-agent's exploration on a
		// faster or cheaper model without touching the main one.
		if routed, ok := c.roleModelFor(ctx, agent.ID); ok {
			large, largeFallbacks = routed, nil
		}
	}

	var advisorModel *Model
	var advisorTools []fantasy.AgentTool
	var advisorEveryNTurns int
	var advisorNotifyThreshold string
	var escalateModel *Model
	var escalateTools []fantasy.AgentTool
	var escalateThreshold string
	if !isSubAgent {
		advisorModel, advisorTools = c.buildAdvisor(ctx)
		// The goal check reuses the advisor's model unless a "goal"
		// role names its own, so it is built once the advisor is.
		c.goalJudge.Set(ptrBox[Model]{v: c.buildGoalJudgeModel(ctx, advisorModel)})
		if adv := c.cfg.Config().Options.Advisor; adv != nil {
			advisorEveryNTurns = adv.TurnInterval()
			advisorNotifyThreshold = adv.NotifyThreshold()
			if advisorModel != nil {
				escalateModel, escalateTools = c.buildEscalator(ctx, advisorModel, advisorTools)
				escalateThreshold = adv.EscalateSeverityThreshold()
			}
		}
	}

	var compactModel *Model
	var evaluatorModel *Model
	var evaluatorTools []fantasy.AgentTool
	var evaluatorRounds int
	if !isSubAgent {
		compactModel = c.buildCompactModel(ctx)
		evaluatorModel, evaluatorTools, evaluatorRounds = c.buildEvaluator(ctx, large, advisorModel)
	}

	largeProviderCfg, _ := c.cfg.Config().Providers.Get(large.ModelCfg.Provider)
	result := NewSessionAgent(SessionAgentOptions{
		WorkingDir:             c.cfg.WorkingDir(),
		Engineering:            c.engineering,
		TaskContextConfig:      c.cfg,
		LSPManager:             c.lspManager,
		FileTracker:            c.filetracker,
		LargeModel:             large,
		StageModels:            c.buildStageModels(ctx, isSubAgent),
		PhaseRouter:            c.buildPhaseRouter(isSubAgent),
		LargeModelFallbacks:    largeFallbacks,
		FallbackCooldown:       time.Duration(c.cfg.Config().Options.FallbackCooldown) * time.Second,
		FallbackPolicy:         c.cfg.Config().Options.FallbackPolicy,
		SmallModel:             small,
		SmallModelFallbacks:    smallFallbacks,
		SystemPromptPrefix:     largeProviderCfg.SystemPromptPrefix,
		SystemPrompt:           "",
		RemoteContext:          func() string { return c.support.ActiveController().RemoteContext() },
		DomainGuide:            c.domainGuide,
		SkillLoaded:            c.skillTracker.MarkLoaded,
		IsSwarm:                c.isSwarmSession,
		SwarmTask:              c.swarmTask,
		SwarmContext:           c.swarmPromptBlock,
		SwarmStatus:            c.SwarmStatus,
		IsSubAgent:             isSubAgent,
		DisableAutoSummarize:   c.cfg.Config().Options.DisableAutoSummarize,
		CompactModel:           compactModel,
		AutoSummarizeAt:        c.cfg.Config().Options.AutoSummarizeAt,
		MaxProviderRetries:     c.cfg.Config().Options.MaxProviderRetries,
		MaxSessionCost:         c.cfg.Config().Options.MaxSessionCost,
		MaxStepsPerTurn:        c.cfg.Config().Options.MaxStepsPerTurn,
		PromptHooks:            c.hookRunner(hooks.EventUserPromptSubmit),
		SessionStartHooks:      c.hookRunner(hooks.EventSessionStart),
		PreCompactHooks:        c.hookRunner(hooks.EventPreCompact),
		PreInvocationHooks:     c.hookRunner(hooks.EventPreInvocation),
		PostInvocationHooks:    c.hookRunner(hooks.EventPostInvocation),
		PostCompactHooks:       c.hookRunner(hooks.EventPostCompact),
		StopHooks:              c.hookRunner(hooks.EventStop),
		OnProviderExhausted:    c.credentials.Advance,
		ModeOverlay:            c.modeOverlayFor,
		ModeRevision:           c.modeRevisionFor,
		ModeEnvelope:           c.modeEnvelopeFor,
		SagePrepare:            c.sagePrepareTurn,
		SageOverlay:            c.sageOverlayFor,
		SageReasoning:          c.sageReasoningActive,
		AdvisorModel:           advisorModel,
		AdvisorTools:           advisorTools,
		AdvisorEveryNTurns:     advisorEveryNTurns,
		AdvisorNotifyThreshold: advisorNotifyThreshold,
		EscalateModel:          escalateModel,
		EscalateTools:          escalateTools,
		EscalateThreshold:      escalateThreshold,
		EvaluatorModel:         evaluatorModel,
		EvaluatorTools:         evaluatorTools,
		EvaluatorMaxRounds:     evaluatorRounds,
		IsYolo:                 c.permissions.SkipRequests(),
		Permissions:            c.permissions,
		Sessions:               c.sessions,
		Messages:               c.messages,
		Tools:                  nil,
		Notify:                 c.notify,
		RunComplete:            c.runComplete,
	})

	// The readiness goroutines below perform one-time setup — building the
	// system prompt and the initial tool list — whose results the
	// coordinator needs for its whole lifetime, so they must survive the
	// caller's context being canceled. Several entry points build an agent
	// from a short-lived HTTP request context: the server's
	// InitAgent/UpdateAgent handlers, and UpdateModels -> buildTools ->
	// agentTool -> buildAgent for the sub-agent. The tool-list build reads
	// the MCP registry as it stands; servers still connecting are picked up
	// by later runs. WithoutCancel drops cancellation while keeping context
	// values; the work is local and always completes.
	initCtx := context.WithoutCancel(ctx)

	c.readyWg.Go(func() error {
		promptCtx := initCtx
		if !isSubAgent {
			promptCtx = c.withModeSkills(promptCtx)
		}
		systemPrompt, err := prompt.Build(promptCtx, large.Model.Provider(), large.Model.Model(), c.cfg)
		if err != nil {
			return err
		}
		// Only the session the user talks to wears a mode; a sub-agent
		// carries its own instructions already (see agent_tool.go).
		if !isSubAgent {
			systemPrompt = c.withSessionMode(systemPrompt)
			systemPrompt = c.withSourceMemory(initCtx, systemPrompt)
		}
		result.SetSystemPrompt(systemPrompt)
		return nil
	})

	c.readyWg.Go(func() error {
		tools, err := c.buildTools(initCtx, agent, isSubAgent)
		if err != nil {
			return err
		}
		result.SetTools(tools)
		return nil
	})

	if !isSubAgent {
		c.applyRouter(initCtx, result)
		c.applyArbitrage(result)
	}
	return result, nil
}

func (c *coordinator) buildTools(ctx context.Context, agent config.Agent, isSubAgent bool) ([]fantasy.AgentTool, error) {
	if opts := c.cfg.Config().Options; opts != nil {
		// The shell policy's audit log lives with the rest of the session data.
		tools.SetPolicyAuditDir(opts.DataDirectory)
		tools.SetAutoSandbox(opts.AutoSandbox)
	}
	allTools, err := c.assembleTools(ctx, agent, isSubAgent)
	if err != nil {
		return nil, err
	}

	// Build hook runners for the events that have hooks configured.
	preRunner := c.hookRunner(hooks.EventPreToolUse)
	postRunner := c.hookRunner(hooks.EventPostToolUse)

	return c.filterToolsFor(ctx, allTools, agent, preRunner, postRunner, isSubAgent), nil
}

func (c *coordinator) hookRunner(event string) *hooks.Runner {
	configured := c.cfg.Config().Hooks[event]
	if len(configured) == 0 {
		return nil
	}
	runner := hooks.NewRunner(configured, c.cfg.WorkingDir(), c.cfg.WorkingDir())
	runner = runner.WithAgentAction(c.runHookAgent)
	policy := tools.ExecutionPolicy(c.cfg.Config())
	if policy.Mode != "" && policy.Mode != "legacy" {
		runner = runner.WithExecution(execution.Binding{Root: c.cfg.WorkingDir(), Store: c.engineering, Factory: func(ctx context.Context) (execution.Runner, error) {
			current := policy
			if execution.IsReadOnly(ctx) {
				current.ReadOnly = true
			}
			return execution.NewRunner(ctx, current, c.engineering)
		}})
	}
	return runner
}

// assembleTools builds every tool this workspace can offer, before the
// agent's allowlist is applied. It is separate from the filtering so a test
// can see what was built: a tool missing from the allowlist is dropped
// silently, with no error and no log line.
func (c *coordinator) assembleTools(ctx context.Context, agent config.Agent, isSubAgent bool) ([]fantasy.AgentTool, error) {
	var allTools []fantasy.AgentTool
	if slices.Contains(agent.AllowedTools, AgentToolName) {
		agentTool, err := c.agentTool(ctx, func() []string {
			names := []string{}
			for _, tool := range allTools {
				if slices.Contains(agent.AllowedTools, tool.Info().Name) {
					names = append(names, tool.Info().Name)
				}
			}
			return names
		})
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, agentTool, newAgentResultTool(sharedBackgroundRuns, c.swarmBoardMail))
	}

	// The goal tool is how an autonomous run sizes and ends itself, so
	// it belongs only to the session the user is driving -- a sub-agent
	// has no goal of its own to finish.
	if !isSubAgent {
		allTools = append(allTools, c.goalTool(), c.requestPermissionTool())
		if _, oracle := c.cfg.Config().ResolveRole("oracle"); oracle {
			allTools = append(allTools, c.oracleTool())
		} else if _, escalate := c.cfg.Config().ResolveRole("escalate"); escalate {
			allTools = append(allTools, c.oracleTool())
		}
	}

	if slices.Contains(agent.AllowedTools, tools.AgenticFetchToolName) {
		agenticFetchTool, err := c.agenticFetchTool(ctx, nil)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, agenticFetchTool)
	}

	if slices.Contains(agent.AllowedTools, OrchestrateToolName) {
		orchestrateTool, err := c.orchestrateTool(ctx)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, orchestrateTool)
	}

	if slices.Contains(agent.AllowedTools, DebateToolName) {
		debateTool, err := c.debateTool(ctx)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, debateTool)
	}

	if slices.Contains(agent.AllowedTools, DelegateToolName) {
		delegateTool, err := c.delegateTool(ctx)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, delegateTool)
	}

	// The audit tool lets the model request an independent review or an
	// adversarial breaker pass when it judges one useful. Audit mode off
	// removes it together with the automatic gates.
	if !isSubAgent && slices.Contains(agent.AllowedTools, AuditToolName) && (c.cfg.Config().Options == nil || c.cfg.Config().Options.AuditEnabled()) {
		allTools = append(allTools, c.auditTool())
	}

	// Project knowledge is opt-in: the tool exists only when the option is on.
	if opts := c.cfg.Config().Options; opts != nil && opts.Knowledge && slices.Contains(agent.AllowedTools, tools.KnowledgeToolName) {
		allTools = append(allTools, tools.NewKnowledgeTool(knowledge.New(knowledge.DirFor(c.cfg.WorkingDir()), c.cfg.WorkingDir())))
	}

	if slices.Contains(agent.AllowedTools, ScriptToolName) {
		scriptTool, err := c.scriptTool(ctx, func(context.Context) []fantasy.AgentTool {
			return c.filterTools(allTools, agent, nil, nil, isSubAgent)
		})
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, scriptTool)
	}

	if slices.Contains(agent.AllowedTools, VibeToolName) {
		vibeTool, err := c.vibeTool(ctx)
		if err != nil {
			return nil, err
		}
		allTools = append(allTools, vibeTool)
	}

	pathPolicy := tools.NewPathPolicy(c.cfg.Config(), c.cfg.WorkingDir())

	// Get the model name for the agent
	modelID := ""
	if modelCfg, ok := c.cfg.Config().Models[agent.Model]; ok {
		if model := c.cfg.Config().GetModel(modelCfg.Provider, modelCfg.Model); model != nil {
			modelID = model.ID
		}
	}

	logFile := filepath.Join(c.cfg.Config().Options.DataDirectory, "logs", "atlas.log")

	if sb := c.cfg.Config().Options.Sandbox; sb != nil {
		shell.SetSandboxLimits(sb.Enabled, sandbox.Limits{
			MaxProcesses:   uint32(sb.MaxProcessesOrDefault()),
			MaxMemoryBytes: sb.MaxMemoryBytes(),
		})
	}

	allTools = append(
		allTools,
		tools.NewBashTool(c.permissions, c.cfg.WorkingDir(), c.cfg.Config().Options.Attribution, modelID, tools.NewCommandPolicy(c.cfg.Config()), tools.NewBashLimits(c.cfg.Config())),
		tools.NewAtlasInfoTool(c.cfg, c.lspManager, c.allSkills, c.activeSkills, c.skillTracker),
		tools.NewAPIProbeTool(c.cfg.WorkingDir(), c.permissions, urlPolicy(c.cfg)),
		tools.NewMigrationRehearseTool(c.cfg.WorkingDir(), c.permissions),
		tools.NewRehearseTool(c.cfg.WorkingDir(), c.cfg.Config().Options.DataDirectory, c.permissions),
		tools.NewAtlasConfigTool(c.permissions, c.cfg, c.cfg.WorkingDir(), c.secrets),
		tools.NewAtlasLogsTool(logFile),
		tools.NewJobOutputTool(c.cfg.WorkingDir()),
		tools.NewJobKillTool(),
		tools.NewDownloadTool(c.permissions, c.cfg.WorkingDir(), nil, urlPolicy(c.cfg), pathPolicy, c.cfg.Config().Options.MaxDownloadBytes),
		fantasy.RejectUnknownInput(tools.NewEditTool(c.lspManager, c.permissions, c.history, c.filetracker, c.cfg.WorkingDir(), pathPolicy)),
		tools.NewExitPlanModeTool(c.permissions, c.cfg.WorkingDir(), func() string {
			if opts := c.cfg.Config().Options; opts != nil {
				return opts.PlanApproval
			}
			return ""
		}),
		tools.NewWalkthroughTool(c.cfg.WorkingDir()),
		tools.NewIssuesTool(),
		tools.NewImageCompareTool(c.cfg.WorkingDir()),
		tools.NewPDFRenderTool(c.cfg.WorkingDir()),
		fantasy.RejectUnknownInput(tools.NewMultiEditTool(c.lspManager, c.permissions, c.history, c.filetracker, c.cfg.WorkingDir(), pathPolicy)),
		tools.NewFetchTool(c.permissions, c.cfg.WorkingDir(), nil, urlPolicy(c.cfg)),
		tools.NewGlobTool(c.cfg.WorkingDir(), c.cfg.Config().Tools.Glob),
		tools.NewGrepTool(c.cfg.WorkingDir(), c.cfg.Config().Tools.Grep),
		tools.NewLsTool(c.permissions, c.cfg.WorkingDir(), c.cfg.Config().Tools.Ls),
		tools.NewMemoryTool(c.memory, c.permissions),
		tools.NewFactsTool(c.facts, c.permissions),
		tools.NewInspectFileTool(c.cfg.WorkingDir()),
		tools.NewSessionSearchTool(c.messages),
		tools.NewSessionReadTool(c.sessions, c.messages, tools.GetSessionFromContext),
		tools.NewRecallTool(c.messages, tools.GetSessionFromContext),
		tools.NewSkillManageTool(skillDirs(c.cfg), c.allSkills, c.permissions, func() bool {
			_, ok := c.domainGuide(blenderGuide)
			return ok
		}),
		tools.NewUsageTool(c.sessions, c.cfg.Config().Options.MaxSessionCost, c.engineering),
		tools.NewSourcegraphTool(nil),
		tools.NewTodosTool(c.sessions),
		fantasy.RejectUnknownInput(tools.NewDesignCanvasTool(c.cfg.WorkingDir(), c.imageGenerator())),
		fantasy.RejectUnknownInput(tools.NewImageGenerateTool(c.cfg.WorkingDir(), c.imageMaker())),
		tools.NewViewTool(c.lspManager, c.permissions, c.filetracker, c.skillTracker, c.cfg.WorkingDir(), tools.NewViewLimits(c.cfg.Config()), c.cfg.Config().Options.SkillsPaths...),
		tools.NewVideoTool(c.cfg.WorkingDir(), c.permissions, c.cfg.Config().Options.Voice),
		tools.NewBlenderTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewSecurityAuditTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewSecurityScopeTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewSecurityRunTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewSecurityReferenceTool(),
		tools.NewSecurityResultsTool(c.cfg.WorkingDir()),
		tools.NewSecurityPlaybookTool(c.permissions, c.cfg.WorkingDir(), func(ctx context.Context, req secops.PlaybookGenerationRequest) (secops.Playbook, error) {
			worker, ok := c.currentAgent.(*sessionAgent)
			if !ok || worker == nil {
				return secops.Playbook{}, fmt.Errorf("playbook generation is unavailable in this session")
			}
			sessionID := tools.GetSessionFromContext(ctx)
			return worker.generateSecurityPlaybook(ctx, sessionID, req)
		}),
		tools.NewSecurityOpplanTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewDebugCaseTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewDebugRunTool(c.permissions, c.cfg.WorkingDir()),
		tools.NewDebugResultsTool(c.cfg.WorkingDir()),
		tools.NewVerify3DTool(c.cfg.WorkingDir()),
		tools.NewAssets3DTool(c.cfg.WorkingDir(), nil),
		fantasy.RejectUnknownInput(tools.NewWriteTool(c.lspManager, c.permissions, c.history, c.filetracker, c.cfg.WorkingDir(), pathPolicy)),
	)

	if c.integrations != nil {
		allTools = append(allTools, tools.NewIntegrationsTool(c.integrations, c.permissions))
	}
	if c.localApps != nil {
		allTools = append(allTools, tools.NewLocalAppTool(c.localApps, c.permissions))
	}
	if c.cfg.Config().Tools.VoiceCalls.Enabled {
		allTools = append(allTools, tools.NewVoiceCallTools(dialVoiceService, c.permissions)...)
	}
	// swarm_control lets the model enter swarm mode for genuinely parallel
	// work and leave it when finished. The local controller wires start/stop
	// to this coordinator; remote discovery handles status and cross-workspace
	// control. tools.swarm.mode=off hides it; auto/on (default) register it.
	if c.cfg.Config().Tools.Swarm.IsEnabled() {
		allTools = append(allTools, NewSwarmControlToolWithRemote(nil, c.permissions, nil, WithLocalSwarmController(c)))
	}
	allTools = append(allTools, newDesignSyncTools(c.cfg.WorkingDir(), c.permissions)...)
	allTools = append(allTools, newInvariantForgeTools(c.cfg.WorkingDir(), c.permissions)...)
	allTools = append(allTools, newProofTools(c.cfg.WorkingDir(), c.permissions)...)
	allTools = append(allTools, c.newIncidentAutopsyTools()...)
	allTools = append(allTools, tools.NewConnectedAccountTools(connections.New(c.cfg, filepath.Dir(config.GlobalConfigData())))...)
	allTools = append(allTools, tools.NewMailboxTool(filepath.Dir(config.GlobalConfigData())))

	// Question tool is interactive-only and not available to sub-agents.
	if !isSubAgent && c.interactive && ctx.Value(tools.ScheduledTurnKey{}) != true {
		allTools = append(allTools, tools.NewQuestionTool(c.questions, c.permissions))
		allTools = append(allTools, tools.NewEnterPlanModeTool(c.permissions))
	}

	// Browser tool is opt-in: it launches an external Chrome/Chromium
	// process and can reach any URL the permission prompt allows.
	// A dot's workspace is the exception. Its browser is a private
	// profile, not the owner's, and the screen tab has nothing to
	// show unless the tool is there.
	if c.cfg.Config().Tools.Browser.IsEnabled() || dots.IsWorkspace(c.cfg.WorkingDir()) {
		tools.InitCaptchaChain(c.cfg.Config().Tools.Captcha)
		allTools = append(allTools, tools.NewBrowserTool(c.permissions, c.cfg.WorkingDir(), c.cfg.Config().Tools.Browser, &vault.Store{State: c.stateStore(), Namespace: c.platformScope() + "/vault"}))
		if c.ghostUsersAllowed(agent, isSubAgent) {
			ghostTool, err := c.ghostUsersTool(ctx)
			if err != nil {
				return nil, err
			}
			allTools = append(allTools, ghostTool)
		}
	}

	// Debugger tool is opt-in: it launches an external `dlv dap` process
	// and requires Delve installed.
	if c.cfg.Config().Tools.Debugger.IsEnabled() {
		allTools = append(allTools, tools.NewDebuggerTool(c.permissions, c.cfg.Config().Tools.Debugger))
	}

	// Live debugger: hypothesis-driven investigations over DAP (Go, Python,
	// Node) plus debug_ask for voice questions. Opt-in.
	if c.cfg.Config().Tools.LiveDebugger.IsEnabled() && !isSubAgent {
		allTools = append(allTools, NewLiveDebuggerTools(
			c.permissions,
			c.cfg.WorkingDir(),
			c.cfg.Config().Tools.LiveDebugger,
			c.cfg.Config().Tools.Debugger,
		)...)
	}

	if !isSubAgent {
		allTools = append(allTools, NewHarnessTuneTools(c.harnessTuneDeps())...)
		allTools = append(allTools, c.arbitrageTools()...)
	}
	allTools = append(allTools, c.skillRecorderTools(isSubAgent, agent)...)
	allTools = append(allTools, c.supplyChainTools(isSubAgent, agent)...)

	dispatchComputer := func(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		for _, target := range c.filterTools(allTools, agent, c.hookRunner(hooks.EventPreToolUse), c.hookRunner(hooks.EventPostToolUse), isSubAgent) {
			if target.Info().Name == call.Name {
				info := target.Info()
				encoded, _ := json.Marshal(map[string]any{"type": "object", "properties": info.Parameters, "required": info.Required})
				var specification schema.Schema
				if err := json.Unmarshal(encoded, &specification); err != nil {
					return fantasy.ToolResponse{}, err
				}
				var arguments any
				if err := json.Unmarshal([]byte(call.Input), &arguments); err != nil {
					return fantasy.NewTextErrorResponse("Invalid pipeline arguments"), nil
				}
				if err := schema.ValidateAgainstSchema(arguments, specification); err != nil {
					return tools.SchemaViolationResponse(call, err), nil
				}
				return (&guardedTool{AgentTool: target, store: c.engineering, sessions: c.sessions, root: c.cfg.WorkingDir()}).Run(ctx, call)
			}
		}
		return fantasy.NewTextErrorResponse("Tool is disabled or unavailable: " + call.Name), nil
	}
	// Computer-use tool is opt-in: every action moves the user's real
	// desktop. The backend reports unsupported platforms itself, so the
	// tool registers wherever it is enabled and degrades to a clear
	// error off Windows.
	if dotWorkspace := dots.IsWorkspace(c.cfg.WorkingDir()); c.cfg.Config().Tools.Computer.IsEnabled() || dotWorkspace {
		// A dot must not receive the host desktop. Its computer tool
		// drives the private browser recorded in the workspace, and
		// refuses to start when that screen cannot be opened.
		var desk computer.Backend
		if dotWorkspace {
			desk = dots.NewScreenBackend(c.cfg.WorkingDir())
		} else {
			desk = computer.OpenOrNil()
		}
		allTools = append(allTools, tools.NewComputerTool(
			c.permissions,
			c.cfg.WorkingDir(),
			c.cfg.Config().Tools.Computer,
			desk,
			func() bool {
				return dotWorkspace || c.cfg.Config().Tools.Computer.IsEnabled()
			},
			dispatchComputer,
		))
		if !dotWorkspace {
			allTools = append(allTools, tools.NewScreenAnnotateTool(c.permissions, nil))
		}
	}

	// Device tools are opt-in: they reach isolated guests, Android devices
	// and paired computers. Each one checks its own backend per call and
	// reports a missing dependency (adb, virtualization, pairing) instead of
	// falling back to the host desktop.
	if devices := c.cfg.Config().Tools.Devices; devices.IsEnabled() {
		devicesDir := config.GlobalDevicesDir()
		exe, _ := os.Executable()
		allTools = append(
			allTools,
			tools.NewIsolatedDesktopTool(c.permissions, c.cfg.WorkingDir(), devicesDir, isolation.NewManager(devicesDir, exe, nil)),
			tools.NewAndroidTool(c.permissions, c.cfg.WorkingDir(), func() string { return c.cfg.Config().Tools.Devices.ADBPath }),
			tools.NewRemoteNodeTool(c.permissions, c.cfg.WorkingDir(), devicesDir),
			tools.NewScreenMarkTool(c.permissions, config.GlobalMarksDir()),
		)
	}

	// Remote support is always offered (its schema loads on demand): it
	// does nothing until the user connects to another computer with
	// /support, and then works only there.
	allTools = append(allTools, tools.NewRemoteSupportTool(c.permissions, c.cfg.WorkingDir(), c.support.ActiveController))

	// Team tools are opt-in like the others above, even though they have
	// no external footprint: they only matter once sub-agents are in
	// play, so they stay out of the palette otherwise.
	// A session mode that coordinates a team (the orchestrator) or an active
	// per-session swarm turns them on for itself and for every worker it starts.
	if c.cfg.Config().Tools.Teams.IsEnabled() || c.modeUsesTeamBoard() || c.hasActiveSwarm() {
		allTools = append(allTools, tools.NewTeamSendTool(c.teams), tools.NewTeamReadTool(c.teams))
	}

	// Static-analysis tools. Read-only, but each one costs context on
	// every request, so they are behind their own switch and only earn it
	// on a Go codebase being audited.
	if c.cfg.Config().Tools.CodeIntel.IsEnabled() {
		allTools = append(
			allTools,
			tools.NewDeadCodeTool(c.cfg.WorkingDir()),
			tools.NewTypeHierarchyTool(c.cfg.WorkingDir()),
			tools.NewImportGraphTool(c.cfg.WorkingDir()),
			tools.NewImpactAnalysisTool(c.cfg.WorkingDir()),
			tools.NewCodeMetricsTool(c.cfg.WorkingDir()),
			tools.NewTodoScanTool(c.cfg.WorkingDir()),
			tools.NewAPISurfaceTool(c.cfg.WorkingDir()),
			tools.NewAntiPatternScanTool(c.cfg.WorkingDir()),
			tools.NewSecurityScanTool(c.cfg.WorkingDir()),
			tools.NewSecurityVerifyTool(c.cfg.WorkingDir()),
			tools.NewGenerateDocstringTool(c.cfg.WorkingDir()),
			tools.NewGenerateTestsTool(c.cfg.WorkingDir()),
			tools.NewSemanticCodeSearchTool(c.cfg.WorkingDir()),
			tools.NewMetricExportTool(c.cfg.WorkingDir()),
			tools.NewEnvVarAuditTool(c.cfg.WorkingDir()),
		)
	}

	// Quality and security tools, gated the same way and for the same
	// reason: read-only, but not worth their context cost on every
	// request unless asked for.
	if c.cfg.Config().Tools.Quality.IsEnabled() {
		allTools = append(
			allTools,
			tools.NewScanSecretsTool(c.cfg.WorkingDir()),
			tools.NewTestRunTool(c.cfg.WorkingDir()),
			tools.NewCoverageReportTool(c.cfg.WorkingDir()),
			tools.NewLintRunTool(c.cfg.WorkingDir()),
			tools.NewDepAuditTool(c.cfg.WorkingDir()),
			tools.NewDockerBuildExplainTool(c.cfg.WorkingDir()),
			tools.NewK8sManifestLintTool(c.cfg.WorkingDir()),
			tools.NewTerraformLintTool(c.cfg.WorkingDir()),
			tools.NewCICDPipelineDebuggerTool(c.cfg.WorkingDir()),
			tools.NewCloudResourceCostsTool(c.cfg.WorkingDir()),
			tools.NewLogTailTool(c.cfg.WorkingDir()),
		)
	}

	// Read-only git tools. They cannot modify the repository, so they
	// need no approval -- but they still cost context, hence the switch.
	if c.cfg.Config().Tools.Git.IsEnabled() {
		allTools = append(
			allTools,
			tools.NewGitStatusTool(c.cfg.WorkingDir()),
			tools.NewGitLogTool(c.cfg.WorkingDir()),
			tools.NewGitBlameTool(c.cfg.WorkingDir()),
			tools.NewGitDiffTool(c.cfg.WorkingDir()),
			tools.NewGitBranchesTool(c.cfg.WorkingDir()),
			tools.NewChangelogGenTool(c.cfg.WorkingDir()),
			tools.NewPRDescribeTool(c.cfg.WorkingDir()),
			tools.NewPreCommitGuardTool(c.cfg.WorkingDir()),
			tools.NewGitConventionalCommitTool(c.cfg.WorkingDir()),
			tools.NewGitConflictResolverTool(c.cfg.WorkingDir()),
			tools.NewAuditTrailTool(c.cfg.WorkingDir()),
			tools.NewGitCommitSplitTool(c.cfg.WorkingDir()),
			tools.NewGithubPRViewTool(c.cfg.WorkingDir()),
		)
	}

	// Documentation tools. Read-only against Markdown files, gated the
	// same way as CodeIntel and Git: cheap to skip, not worth the
	// context cost on a request unrelated to a repository's docs.
	if c.cfg.Config().Tools.Docs.IsEnabled() {
		allTools = append(
			allTools,
			tools.NewDocIndexTool(c.cfg.WorkingDir()),
		)
	}

	// Add LSP tools if user has configured LSPs or auto_lsp is enabled (nil or true).
	if len(c.cfg.Config().LSP) > 0 || c.cfg.Config().Options.AutoLSP == nil || *c.cfg.Config().Options.AutoLSP {
		allTools = append(
			allTools,
			tools.NewDiagnosticsTool(c.lspManager),
			tools.NewReferencesTool(c.lspManager),
			tools.NewLSPRestartTool(c.lspManager),
			tools.NewSymbolsTool(c.lspManager),
			tools.NewDefinitionTool(c.lspManager),
			tools.NewCallHierarchyTool(c.lspManager),
			tools.NewRenameTool(c.lspManager, c.permissions, c.history, c.filetracker, tools.SemanticEditServices{Root: c.cfg.WorkingDir(), Store: c.engineering}),
			tools.NewLspRenameFileTool(c.lspManager, c.permissions, c.history, c.filetracker, c.cfg.WorkingDir(), tools.SemanticEditServices{Root: c.cfg.WorkingDir(), Store: c.engineering}),
			tools.NewReplaceSymbolTool(c.lspManager, c.permissions, c.history, c.filetracker, tools.SemanticEditServices{Root: c.cfg.WorkingDir(), Store: c.engineering}),
		)
	}
	// Journal recovery does not require an enabled or running language server.
	if c.engineering == nil {
		allTools = append(allTools, tools.NewDesignSystemTool(c.cfg.WorkingDir()))
	}
	if c.engineering != nil {
		allTools = append(allTools, tools.NewLSPEditPlanTool(tools.SemanticEditServices{Root: c.cfg.WorkingDir(), Store: c.engineering, Permissions: c.permissions, History: c.history, Tracker: c.filetracker, Manager: c.lspManager}))
	}

	if len(c.cfg.Config().MCP) > 0 {
		allTools = append(
			allTools,
			tools.NewListMCPResourcesTool(c.cfg, c.permissions),
			tools.NewReadMCPResourceTool(c.cfg, c.permissions),
		)
	}

	if c.engineering != nil {
		invoke := func(callCtx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			// Internal orchestration still uses the agent's allowed tools,
			// hook interception, ordinary permissions and execution accounting.
			for _, target := range c.filterTools(allTools, agent, c.hookRunner(hooks.EventPreToolUse), c.hookRunner(hooks.EventPostToolUse), isSubAgent) {
				if target.Info().Name == call.Name {
					return (&guardedTool{AgentTool: target, store: c.engineering, sessions: c.sessions, root: c.cfg.WorkingDir()}).Run(callCtx, call)
				}
			}
			return fantasy.NewTextErrorResponse("required tool is disabled or unavailable: " + call.Name), nil
		}
		var verificationTools []string
		for _, tool := range allTools {
			if slices.Contains(agent.AllowedTools, tool.Info().Name) {
				verificationTools = append(verificationTools, tool.Info().Name)
			}
		}
		var graphProviders []tools.LSPGraphProvider
		if c.lspManager != nil && (len(c.cfg.Config().LSP) > 0 || c.cfg.Config().Options.AutoLSP == nil || *c.cfg.Config().Options.AutoLSP) && !isSubAgent {
			graphProviders = append(graphProviders, tools.NewLSPGraphProvider(c.cfg.WorkingDir(), c.lspManager))
		}
		allTools = append(allTools, tools.NewProjectMapTool(c.cfg.WorkingDir(), c.engineering, graphProviders...),
			tools.NewWorkspacePulseTool(c.cfg.WorkingDir(), c.engineering, c.lspManager, c.filetracker),
			tools.NewCodeMapTool(c.cfg.WorkingDir(), c.codeMap),
			tools.NewProjectModelTool(projectmodel.NewService(c.cfg.WorkingDir(), c.cfg.Config().Options.DataDirectory, c.codeMap, c.facts), c.permissions),
			tools.NewDesignSystemTool(c.cfg.WorkingDir(), tools.DesignServices{Invoke: invoke, Permissions: c.permissions}),
			tools.NewStressJourneyTool(c.cfg.WorkingDir(), c.engineering, invoke),
			tools.NewTimeLabTool(c.cfg.WorkingDir(), c.engineering, invoke),
			tools.NewDatasetForgeTool(c.cfg.WorkingDir(), c.engineering, invoke),
			tools.NewAssumptionCheckTool(c.cfg.WorkingDir(), c.engineering),
			tools.NewDataBoundaryTool(c.cfg.WorkingDir(), c.engineering),
			tools.NewHandoverTool(c.cfg.WorkingDir(), c.engineering, invoke),
			tools.NewUndoFeatureTool(c.cfg.WorkingDir(), c.engineering, c.permissions),
			tools.NewCLIBridgeTool(tools.CLIBridgeServices{Root: c.cfg.WorkingDir(), Store: c.engineering, Permissions: c.permissions, Invoke: invoke}),
			tools.NewCodeQueryTool(c.cfg.WorkingDir(), invoke),
			tools.NewVerifyTool(c.cfg.WorkingDir(), c.engineering, invoke, verificationTools),
			tools.NewWorktreeTool(c.cfg.WorkingDir(), c.engineering, c.permissions),
			tools.NewUIVerifyTool(c.engineering, invoke, c.cfg.WorkingDir()),
			tools.NewScenarioTool(c.cfg.WorkingDir(), c.engineering, c.permissions, invoke, tools.NewCommandPolicy(c.cfg.Config())), c.workflowTool(invoke), c.planTool(invoke, isSubAgent), c.specTool(invoke, isSubAgent))
		if c.cfg.Config().Tools.Devices.IsEnabled() {
			allTools = append(allTools, tools.NewAppLoopTool(c.cfg.WorkingDir(), filepath.Join(config.GlobalDevicesDir(), "app-loops", engineering.Hash(c.cfg.WorkingDir())[:16]), c.engineering, c.permissions, invoke))
		}
		allTools = append(allTools, tools.NewExperimentTools(c.cfg.WorkingDir(), c.engineering, invoke)...)
		allTools = append(allTools, tools.NewUIAuditTools(c.engineering, invoke)...)
		allTools = append(allTools, tools.NewSelectionTools(c.cfg.WorkingDir(), c.engineering)...)
		allTools = append(allTools, c.requirementTraceTool())
		allTools = append(allTools, tools.NewMutationTestTool(c.cfg.WorkingDir(), c.engineering, invoke))
	}
	allTools = append(allTools, tools.NewToolSearchTool(tools.ToolSearchOptions{
		Palette: func(context.Context) []fantasy.AgentTool {
			return c.filterTools(allTools, agent, nil, nil, isSubAgent)
		},
		Deferred: func(context.Context) bool {
			return c.engineering != nil && c.cfg.Config().Options.DeferToolSchemasEnabled()
		},
		// Discovery is keyed by the calling session, so parallel sub-agents
		// and other sessions never share loaded schemas.
		Load: func(ctx context.Context, names []string) error {
			return tools.DiscoverTools(ctx, c.engineering, tools.GetSessionFromContext(ctx), names)
		},
		Observe:  observeToolSearch(harnessmetrics.New(harnessDataDir(c.cfg, c.cfg.WorkingDir())), isSubAgent),
		Protocol: toolProtocol,
		Skills:   func() []*skills.Skill { return c.activeSkills },
	}))
	if c.stateStore() != nil {
		allTools = append(allTools, tools.NewPlatformTools(c.stateStore(), c.cfg.WorkingDir(), c.platformScope(), c.permissions)...)
	}
	if !isSubAgent {
		allTools = append(allTools, tools.NewAttemptTool(c.cfg.WorkingDir(), c.cfg.Config().Options.DataDirectory, c.permissions, c.cfg.Config))
		allTools = append(allTools, c.modeSwitchTool(func() []string { return agent.AllowedTools }))
		allTools = append(allTools, c.sageControlTool())
	}
	allTools = append(allTools, tools.NewToolPipeline(dispatchComputer, c.engineering))
	return allTools, nil
}

func (c *coordinator) filterTools(allTools []fantasy.AgentTool, agent config.Agent, preRunner, postRunner *hooks.Runner, isSubAgent bool) []fantasy.AgentTool {
	return c.filterToolsFor(context.Background(), allTools, agent, preRunner, postRunner, isSubAgent)
}

func (c *coordinator) filterToolsFor(ctx context.Context, allTools []fantasy.AgentTool, agent config.Agent, preRunner, postRunner *hooks.Runner, isSubAgent bool) []fantasy.AgentTool {
	if !isSubAgent {
		// A mode that is read-only, or that lists its own tools, limits the
		// main session the same way it limits a delegated run of it: the
		// orchestrator mode keeps its coordination tools and loses edit and
		// shell tools, for example. Keep mode_switch available whenever the
		// coder agent allowed it so the agent can still inspect or switch out
		// of a read-only mode.
		keepModeSwitch := slices.Contains(agent.AllowedTools, ModeSwitchToolName)
		keepSageControl := slices.Contains(agent.AllowedTools, SageControlToolName)
		if mode, ok := c.sessionModeFromContext(ctx); ok && (mode.ReadOnly || len(mode.Tools) > 0) {
			agent.AllowedTools = subagentAllowedTools(mode, agent.AllowedTools)
			if keepModeSwitch && !strings.EqualFold(mode.Name, subagents.OrchestratorMode) && !slices.Contains(agent.AllowedTools, ModeSwitchToolName) {
				agent.AllowedTools = append(agent.AllowedTools, ModeSwitchToolName)
			}
			if keepSageControl && !slices.Contains(agent.AllowedTools, SageControlToolName) {
				agent.AllowedTools = append(agent.AllowedTools, SageControlToolName)
			}
			if mode.ReadOnly {
				agent.AllowedMCP = map[string][]string{}
			}
		}
	}
	var filteredTools []fantasy.AgentTool
	for _, tool := range allTools {
		if slices.Contains(agent.AllowedTools, tool.Info().Name) ||
			(tool.Info().Name == GhostUsersToolName && c.ghostUsersAllowed(agent, isSubAgent)) {
			filteredTools = append(filteredTools, tool)
		}
	}

	for _, tool := range tools.GetMCPTools(c.permissions, c.cfg, c.cfg.WorkingDir()) {
		if agent.AllowedMCP == nil {
			// No MCP restrictions
			filteredTools = append(filteredTools, tool)
			continue
		}
		if len(agent.AllowedMCP) == 0 {
			// No MCPs allowed
			slog.Debug("No MCPs allowed", "tool", tool.Name(), "agent", agent.Name)
			break
		}

		for mcp, tools := range agent.AllowedMCP {
			if mcp != tool.MCP() {
				continue
			}
			if len(tools) == 0 || slices.Contains(tools, tool.MCPToolName()) {
				filteredTools = append(filteredTools, tool)
				break
			}
			slog.Debug("MCP not allowed", "tool", tool.Name(), "agent", agent.Name)
		}
	}
	slices.SortFunc(filteredTools, func(a, b fantasy.AgentTool) int {
		return strings.Compare(a.Info().Name, b.Info().Name)
	})

	// Wrap tools with hook interception. Sub-agents (the `agent` task tool,
	// `agentic_fetch`, etc.) only run the hooks that set include_sub_agents,
	// so an ordinary hook is not fired N times per delegated turn. The
	// top-level invocation of the sub-agent tool itself is wrapped from the
	// coder's side either way.
	remoteAcks := tools.NewRemoteGuardAcks()
	remoteTarget := func() (string, string) { return c.support.ActiveController().ActiveRemote() }
	for i, tool := range filteredTools {
		tool = tools.WithRemoteLocalGuard(tool, remoteTarget, remoteAcks)
		tool = tools.WithVoicePolicy(tool)
		filteredTools[i] = tools.WithSecretFilter(tools.WithImageDelivery(tool))
	}
	filteredTools = wrapToolsWithHooks(filteredTools, preRunner, postRunner, isSubAgent)
	for i, tool := range filteredTools {
		// Outside the hooks, so each step of a browser batch is hooked,
		// permission-checked and filtered like a separate call.
		tool = tools.WithBrowserBatch(tool)
		filteredTools[i] = tools.WithExecution(tool, c.cfg, c.engineering)
	}

	// Outside the hook wrapper: a hook that hangs is as much a stall as a
	// tool that hangs, and the timeout should cover both.
	filteredTools = wrapToolsWithTimeout(filteredTools,
		time.Duration(c.cfg.Config().Options.ToolTimeout)*time.Second)

	// A tool error ends the turn in the agent loop; report it to the model
	// instead. Inside the desktop guard so its failure classification and
	// replay control see these failures too.
	filteredTools = wrapToolsWithRecovery(filteredTools)

	// Outermost, shared by the main agent, sub-agents and every nested
	// computer/pipeline dispatch: failure classification, replay control for
	// identical failed calls and visible GUI-to-shell fallback.
	for i, tool := range filteredTools {
		filteredTools[i] = tools.WithDesktopGuard(tool)
	}

	return filteredTools
}

// TODO: when we support multiple agents we need to change this so that we pass in the agent specific model config
// buildAgentModels resolves the large and small models for a session, plus
// the ordered fallback chain configured for the large role (see
// Options.ModelFallbacks). The chain is best-effort: an entry whose
// provider is not configured or whose model is not in that provider's
// catalog is skipped with a warning rather than failing the whole build --
// a broken fallback should not take down the primary model it exists to
// back up.
func (c *coordinator) buildAgentModels(ctx context.Context, isSubAgent bool) (Model, Model, []Model, []Model, error) {
	largeModelCfg, ok := c.cfg.Config().Models[config.SelectedModelTypeLarge]
	if !ok {
		return Model{}, Model{}, nil, nil, errLargeModelNotSelected
	}
	// The small role is optional: resolveSmallSelection honors an
	// explicit usable choice, otherwise picks a free/cheap chat model
	// in one bulk catalog pass, and finally falls back to the large
	// model itself (see small_model.go).
	smallPrimary, smallBackups := resolveSmallSelection(c.cfg.Config(), largeModelCfg)

	largeProviderCfg, ok := c.cfg.Config().Providers.Get(largeModelCfg.Provider)
	if !ok {
		return Model{}, Model{}, nil, nil, errLargeModelProviderNotConfigured
	}

	largeProvider, err := c.buildProvider(largeProviderCfg, largeModelCfg, isSubAgent)
	if err != nil {
		return Model{}, Model{}, nil, nil, err
	}

	var largeCatwalkModel *catwalk.Model

	for _, m := range largeProviderCfg.Models {
		if m.ID == largeModelCfg.Model {
			largeCatwalkModel = &m
		}
	}

	if largeCatwalkModel == nil {
		return Model{}, Model{}, nil, nil, errLargeModelNotFound
	}

	largeModelID := largeModelCfg.Model

	if largeModelCfg.Provider == openrouter.Name && isExactoSupported(largeModelID) {
		largeModelID += ":exacto"
	}

	largeModel, err := largeProvider.LanguageModel(ctx, largeModelID)
	if err != nil {
		return Model{}, Model{}, nil, nil, err
	}

	small, smallFallbacks, err := c.buildSmallModel(ctx, smallPrimary, smallBackups, largeModelCfg, isSubAgent)
	if err != nil {
		return Model{}, Model{}, nil, nil, err
	}

	largeFallbacks := c.buildFallbackChain(ctx, config.SelectedModelTypeLarge, isSubAgent)

	large := Model{
		Model:      largeModel,
		CatwalkCfg: *largeCatwalkModel,
		ModelCfg:   largeModelCfg,
		FlatRate:   largeProviderCfg.FlatRate,
	}

	// An active session mode runs the main session on the model role
	// sharing its name, the same way a named subagent runs on the role
	// its "model" field points at. Sub-agents are excluded: they have
	// already resolved whichever model they were asked for, and a mode
	// worn by the parent session must not follow them down. The large
	// chain is dropped with the override for the same reason it is in
	// buildSubagentSessionAgent -- fallbacks are keyed by large/small,
	// so there is nothing configured to back a role up with.
	if !isSubAgent {
		// Explicit per-run role/model choices must not benchmark a fallback.
		if c.cfg.Overrides().PreserveSelectedModel {
			largeFallbacks = nil
		}
		modeModel, ok, err := c.sessionModeModel(ctx)
		if err != nil {
			return Model{}, Model{}, nil, nil, fmt.Errorf("session mode measured model selection: %w", err)
		}
		if ok {
			large = modeModel
			largeFallbacks = nil
		}
	}
	// A run that must stay on the chosen model gets no plan fallback.
	if isSubAgent || !c.cfg.Overrides().PreserveSelectedModel {
		largeFallbacks = c.withPlanFallbacks(ctx, large, largeFallbacks, isSubAgent)
	}

	return large, small, largeFallbacks, smallFallbacks, nil
}

// buildFallbackChain resolves Options.ModelFallbacks[role] into ready-to-use
// models, in the configured order. Called at the same point as the primary
// model so a fallback that will not build is discovered at session start,
// not mid-conversation when it is actually needed.
func (c *coordinator) buildFallbackChain(ctx context.Context, role config.SelectedModelType, isSubAgent bool) []Model {
	entries := c.cfg.Config().Options.ModelFallbacks[role]
	if len(entries) == 0 {
		return nil
	}

	chain := make([]Model, 0, len(entries))
	for _, modelCfg := range entries {
		providerCfg, ok := c.cfg.Config().Providers.Get(modelCfg.Provider)
		if !ok {
			slog.Warn("Skipping model fallback: provider not configured", "role", role, "provider", modelCfg.Provider)
			continue
		}

		var catwalkModel *catwalk.Model
		for _, m := range providerCfg.Models {
			if m.ID == modelCfg.Model {
				catwalkModel = &m
				break
			}
		}
		if catwalkModel == nil {
			slog.Warn("Skipping model fallback: model not in provider catalog", "role", role, "provider", modelCfg.Provider, "model", modelCfg.Model)
			continue
		}

		provider, err := c.buildProvider(providerCfg, modelCfg, isSubAgent)
		if err != nil {
			slog.Warn("Skipping model fallback: could not build provider", "role", role, "provider", modelCfg.Provider, "error", err)
			continue
		}
		languageModel, err := provider.LanguageModel(ctx, modelCfg.Model)
		if err != nil {
			slog.Warn("Skipping model fallback: could not build model", "role", role, "provider", modelCfg.Provider, "model", modelCfg.Model, "error", err)
			continue
		}

		chain = append(chain, Model{
			Model:      languageModel,
			CatwalkCfg: *catwalkModel,
			ModelCfg:   modelCfg,
			FlatRate:   providerCfg.FlatRate,
		})
	}
	return chain
}

// resolveModel builds a ready-to-use Model for an arbitrary provider/model
// pair, the same way buildAgentModels resolves the large/small models and
// buildFallbackChain resolves a fallback entry. Used by named subagents
// (see agent_tool.go) to run on a model role distinct from the session's
// primary model. Unlike buildFallbackChain, a failure here is returned
// rather than logged and skipped: this is the one model a caller
// explicitly asked for, not an optional chain entry.
func (c *coordinator) resolveModel(ctx context.Context, modelCfg config.SelectedModel, isSubAgent bool) (Model, error) {
	providerCfg, ok := c.cfg.Config().Providers.Get(modelCfg.Provider)
	if !ok {
		return Model{}, fmt.Errorf("provider %q is not configured", modelCfg.Provider)
	}

	var catwalkModel *catwalk.Model
	for _, m := range providerCfg.Models {
		if m.ID == modelCfg.Model {
			catwalkModel = &m
			break
		}
	}
	if catwalkModel == nil {
		return Model{}, fmt.Errorf("model %q is not in provider %q's catalog", modelCfg.Model, modelCfg.Provider)
	}

	provider, err := c.buildProvider(providerCfg, modelCfg, isSubAgent)
	if err != nil {
		return Model{}, fmt.Errorf("building provider %q: %w", modelCfg.Provider, err)
	}
	languageModel, err := provider.LanguageModel(ctx, modelCfg.Model)
	if err != nil {
		return Model{}, fmt.Errorf("building model %q: %w", modelCfg.Model, err)
	}

	return Model{
		Model:      languageModel,
		CatwalkCfg: *catwalkModel,
		ModelCfg:   modelCfg,
		FlatRate:   providerCfg.FlatRate,
	}, nil
}

// advisorToolNames are the only tools built for the advisor -- a
// deliberately small, read-only set (no bash, no edit/write, no MCP) so a
// second model reviewing a turn can inspect the resulting code but cannot
// change anything itself. Mirrors the spirit of resolveReadOnlyTools' list
// without pulling in its network-touching members (lsp_*, sourcegraph):
// the advisor's job is a quick second look, not a deep investigation.
var advisorToolNames = []string{"glob", "grep", "ls", "view"}

// buildAdvisor resolves the "advisor" model role and builds its read-only
// toolset, or returns (nil, nil) when the advisor is disabled or has
// nothing to run on. Never fails buildAgent: a misconfigured advisor is
// logged and the session starts without one, the same posture a broken
// hook script gets.
func (c *coordinator) buildAdvisor(ctx context.Context) (*Model, []fantasy.AgentTool) {
	opts := c.cfg.Config().Options
	if opts == nil || opts.Advisor == nil || !opts.Advisor.Enabled {
		return nil, nil
	}

	roleModel, ok := c.cfg.Config().ResolveRole("advisor")
	if !ok {
		slog.Warn("Advisor is enabled but no \"advisor\" model role is configured; see `atlas models roles`")
		return nil, nil
	}

	model, err := c.resolveModel(ctx, roleModel, true)
	if err != nil {
		slog.Warn("Advisor model failed to build; running without it", "error", err)
		return nil, nil
	}

	tools, err := c.buildTools(ctx, config.Agent{AllowedTools: advisorToolNames}, true)
	if err != nil {
		slog.Warn("Advisor tools failed to build; running without it", "error", err)
		return nil, nil
	}

	return &model, tools
}

// buildEvaluator resolves the completion gate's model -- the "evaluator"
// role, else the advisor's model, else the session's own large model, which
// still reviews independently because it starts from a fresh context -- and
// its read-only toolset. It returns a nil model when the gate is disabled or
// its tools fail to build, and never fails buildAgent. The model is built
// even when the automatic review is off so the model can request an audit or
// breaker pass on its own judgment.
func (c *coordinator) buildEvaluator(ctx context.Context, large Model, advisorModel *Model) (*Model, []fantasy.AgentTool, int) {
	opts := c.cfg.Config().Options
	settings := opts.EvaluatorSettings()
	if opts == nil || !opts.AuditEnabled() || !opts.Harness.GateEnabled("evaluator") {
		return nil, nil, 0
	}
	model := &large
	if roleModel, ok := c.cfg.Config().ResolveRole("evaluator"); ok {
		resolved, err := c.resolveModel(ctx, roleModel, true)
		if err != nil {
			slog.Warn("Evaluator model role failed to build; using the fallback model", "error", err)
		} else {
			model = &resolved
		}
	} else if roleName, ok := differentProviderRole(c.cfg.Config(), large.ModelCfg.Provider, advisorModel); ok {
		roleModel, _ := c.cfg.Config().ResolveRole(roleName)
		resolved, err := c.resolveModel(ctx, roleModel, true)
		if err != nil {
			slog.Warn("Different-provider evaluator failed to build; using the session model", "role", roleName, "error", err)
		} else {
			model = &resolved
		}
	} else {
		slog.Info("No different-provider evaluator is available; using the session model in a fresh context")
	}
	evaluatorTools, err := c.buildTools(ctx, config.Agent{AllowedTools: evaluatorToolNames}, true)
	if err != nil {
		slog.Warn("Evaluator tools failed to build; running without the completion gate", "error", err)
		return nil, nil, 0
	}
	return model, evaluatorTools, settings.Rounds()
}

// buildGoalJudgeModel resolves the model that checks whether a goal has
// been reached: the "goal" role when one is configured, otherwise the
// advisor's model, which is already the session's designated second
// opinion. Returns nil when neither exists, and the agent's own claim
// then ends the run unchecked.
func (c *coordinator) buildGoalJudgeModel(ctx context.Context, advisorModel *Model) *Model {
	roleModel, ok := c.cfg.Config().ResolveRole("goal")
	if !ok {
		return advisorModel
	}
	model, err := c.resolveModel(ctx, roleModel, true)
	if err != nil {
		slog.Warn("Goal model role is configured but failed to build; checking goals with the advisor's model instead", "error", err)
		return advisorModel
	}
	return &model
}

// buildCompactModel resolves the "compact" model role, if configured, so
// summarization (auto or the /summarize command) can run on a different
// -- typically cheaper or faster -- provider/model than the session's own
// large model. Returns nil (summarize falls back to the large model) when
// no "compact" role is configured, or when it fails to build.
func (c *coordinator) buildCompactModel(ctx context.Context) *Model {
	roleModel, ok := c.cfg.Config().ResolveRole("compact")
	if !ok {
		return nil
	}

	model, err := c.resolveModel(ctx, roleModel, true)
	if err != nil {
		slog.Warn("Compact model role is configured but failed to build; summarizing with the session's own model instead", "error", err)
		return nil
	}
	return &model
}

// buildEscalator resolves the "escalate" model role for
// Advisor.AutoEscalate, falling back to the already-built advisor model
// and tools when no dedicated "escalate" role is configured -- so
// AutoEscalate works with zero extra config, and only needs a role added
// when the user actually wants a different (typically stronger) model
// for it. Never fails buildAgent, the same posture buildAdvisor takes:
// a misconfigured escalate role falls back to the advisor model rather
// than leaving AutoEscalate silently without a model to run on.
func (c *coordinator) buildEscalator(ctx context.Context, advisorModel *Model, advisorTools []fantasy.AgentTool) (*Model, []fantasy.AgentTool) {
	opts := c.cfg.Config().Options
	if opts == nil || opts.Advisor == nil || !opts.Advisor.AutoEscalate {
		return nil, nil
	}

	roleModel, ok := c.cfg.Config().ResolveRole("escalate")
	if !ok {
		return advisorModel, advisorTools
	}

	model, err := c.resolveModel(ctx, roleModel, true)
	if err != nil {
		slog.Warn("Escalate model failed to build; falling back to the advisor model", "error", err)
		return advisorModel, advisorTools
	}

	tools, err := c.buildTools(ctx, config.Agent{AllowedTools: advisorToolNames}, true)
	if err != nil {
		slog.Warn("Escalate tools failed to build; falling back to the advisor model", "error", err)
		return advisorModel, advisorTools
	}

	return &model, tools
}

func (c *coordinator) buildAnthropicProvider(baseURL, apiKey string, headers map[string]string, providerID string) (fantasy.Provider, error) {
	var opts []anthropic.Option
	headers = maps.Clone(headers)
	if headers == nil {
		headers = make(map[string]string)
	}

	switch {
	case strings.HasPrefix(apiKey, "Bearer "):
		opts = append(opts, anthropic.WithSkipAuth(true))
		headers["Authorization"] = apiKey
	case providerID == string(catwalk.InferenceProviderMiniMax) || providerID == string(catwalk.InferenceProviderMiniMaxChina) || providerID == "minimax-coding" || providerID == string(catwalk.InferenceProviderMiniMaxMPlan):
		opts = append(opts, anthropic.WithSkipAuth(true))
		headers["Authorization"] = "Bearer " + apiKey
	case apiKey != "":
		// X-Api-Key header
		opts = append(opts, anthropic.WithAPIKey(apiKey))
	}

	if len(headers) > 0 {
		opts = append(opts, anthropic.WithHeaders(headers))
	}

	if baseURL != "" {
		opts = append(opts, anthropic.WithBaseURL(baseURL))
	}

	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, anthropic.WithHTTPClient(httpClient))
	}
	return anthropic.New(opts...)
}

func (c *coordinator) buildOpenaiProvider(providerID, baseURL, apiKey string, headers map[string]string) (fantasy.Provider, error) {
	opts := []openai.Option{
		openai.WithAPIKey(apiKey),
		openai.WithUseResponsesAPI(),
		// Without this the provider carries no name at all, so every
		// OpenAI-shaped provider reported itself as "" and nothing
		// downstream could tell one from another.
		openai.WithName(providerID),
	}
	if providerID == string(catwalk.InferenceProviderOpenCodeGo) || providerID == string(catwalk.InferenceProviderOpenCodeZen) || providerID == string(catwalk.InferenceProviderMetaAPI) || providerID == string(catwalk.InferenceProviderGrokWeb) || providerID == "perplexity-agent" {
		opts = append(opts, openai.WithResponsesAPIFunc(func(string) bool { return true }))
	}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, openai.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, openai.WithHeaders(headers))
	}
	if baseURL != "" {
		opts = append(opts, openai.WithBaseURL(baseURL))
	}
	return openai.New(opts...)
}

func (c *coordinator) buildOpenrouterProvider(_, apiKey string, headers map[string]string) (fantasy.Provider, error) {
	opts := []openrouter.Option{
		openrouter.WithAPIKey(apiKey),
	}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, openrouter.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, openrouter.WithHeaders(headers))
	}
	return openrouter.New(opts...)
}

func (c *coordinator) buildVercelProvider(_, apiKey string, headers map[string]string) (fantasy.Provider, error) {
	opts := []vercel.Option{
		vercel.WithAPIKey(apiKey),
	}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, vercel.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, vercel.WithHeaders(headers))
	}
	return vercel.New(opts...)
}

func (c *coordinator) buildOpenaiCompatProvider(baseURL, apiKey string, headers map[string]string, extraBody map[string]any, providerID string, isSubAgent bool) (fantasy.Provider, error) {
	opts := []openaicompat.Option{
		openaicompat.WithBaseURL(baseURL),
		openaicompat.WithAPIKey(apiKey),
	}

	// Set HTTP client based on provider and debug mode.
	var httpClient *http.Client
	switch providerID {
	case string(catwalk.InferenceProviderCopilot):
		opts = append(
			opts,
			openaicompat.WithUseResponsesAPI(),
			openaicompat.WithResponsesAPIFunc(func(modelID string) bool {
				return copilotResponsesModels[modelID]
			}),
		)
		httpClient = copilot.NewClient(isSubAgent, c.cfg.Config().Options.Debug)
	}
	if httpClient == nil && c.cfg.Config().Options.Debug {
		httpClient = log.NewHTTPClient()
	}
	if httpClient != nil {
		opts = append(opts, openaicompat.WithHTTPClient(httpClient))
	}

	if len(headers) > 0 {
		opts = append(opts, openaicompat.WithHeaders(headers))
	}

	for extraKey, extraValue := range extraBody {
		opts = append(opts, openaicompat.WithSDKOptions(openaisdk.WithJSONSet(extraKey, extraValue)))
	}

	provider, err := openaicompat.New(opts...)
	if err != nil || providerID != string(catwalk.InferenceProviderCopilot) {
		return provider, err
	}
	return &copilotAutoProvider{
		Provider: provider,
		baseURL:  baseURL,
		token:    apiKey,
		client:   httpClient,
		router:   &c.copilotAuto,
		build: func(route copilot.AutoRoute) (fantasy.Provider, error) {
			routed := append(
				slices.Clip(opts),
				openaicompat.WithHeaders(withRouteHeaders(headers, route)),
				openaicompat.WithResponsesAPIFunc(func(modelID string) bool {
					return route.ResponsesOnly || copilotResponsesModels[modelID]
				}),
			)
			return openaicompat.New(routed...)
		},
	}, nil
}

func (c *coordinator) buildAzureProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []azure.Option{
		azure.WithBaseURL(baseURL),
		azure.WithAPIKey(apiKey),
		azure.WithUseResponsesAPI(),
	}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, azure.WithHTTPClient(httpClient))
	}
	if options == nil {
		options = make(map[string]string)
	}
	if apiVersion, ok := options["apiVersion"]; ok {
		opts = append(opts, azure.WithAPIVersion(apiVersion))
	}
	if len(headers) > 0 {
		opts = append(opts, azure.WithHeaders(headers))
	}

	return azure.New(opts...)
}

func (c *coordinator) buildBedrockProvider(apiKey string, headers map[string]string, providerID string) (fantasy.Provider, error) {
	var opts []bedrock.Option
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, bedrock.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, bedrock.WithHeaders(headers))
	}

	switch {
	case apiKey != "":
		opts = append(opts, bedrock.WithAPIKey(apiKey))
	case os.Getenv("AWS_BEARER_TOKEN_BEDROCK") != "":
		opts = append(opts, bedrock.WithAPIKey(os.Getenv("AWS_BEARER_TOKEN_BEDROCK")))
	default:
		// Skip, let the SDK do authentication.
	}

	switch providerID {
	case string(catwalk.InferenceProviderBedrockEurope):
		opts = append(opts, bedrock.WithRegion("eu-west-1"))
	default:
		opts = append(opts, bedrock.WithRegion("us-east-1"))
	}

	return bedrock.New(opts...)
}

func (c *coordinator) buildGoogleProvider(baseURL, apiKey string, headers map[string]string) (fantasy.Provider, error) {
	opts := []google.Option{
		google.WithBaseURL(baseURL),
		google.WithGeminiAPIKey(apiKey),
	}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, google.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, google.WithHeaders(headers))
	}
	return google.New(opts...)
}

func (c *coordinator) buildGoogleVertexProvider(headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []google.Option{}
	if c.cfg.Config().Options.Debug {
		httpClient := log.NewHTTPClient()
		opts = append(opts, google.WithHTTPClient(httpClient))
	}
	if len(headers) > 0 {
		opts = append(opts, google.WithHeaders(headers))
	}

	project := options["project"]
	location := options["location"]

	opts = append(opts, google.WithVertex(project, location))

	return google.New(opts...)
}

func (c *coordinator) buildAntigravityProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []antigravity.Option{
		antigravity.WithAPIKey(apiKey),
		antigravity.WithProject(options["project"]),
	}
	if baseURL != "" {
		opts = append(opts, antigravity.WithBaseURL(baseURL))
	}
	if c.cfg.Config().Options.Debug {
		opts = append(opts, antigravity.WithHTTPClient(log.NewHTTPClient()))
	}
	if len(headers) > 0 {
		opts = append(opts, antigravity.WithHeaders(headers))
	}
	return antigravity.New(opts...)
}

// buildClaudeProvider wires a Claude Pro/Max/Team subscription into a
// fantasy.Provider. The subscription token authenticates against the
// ordinary Anthropic Messages API, so the claude package is a thin
// re-configuration of the anthropic one (Bearer auth plus the OAuth
// beta flag) rather than a separate wire format.
func (c *coordinator) buildClaudeProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []claude.Option{
		claude.WithAccessToken(apiKey),
		claude.WithAccountID(options["account_id"]),
		claude.WithHeaders(headers),
	}
	if baseURL != "" {
		opts = append(opts, claude.WithBaseURL(baseURL))
	}
	return claude.New(opts...)
}

// buildWindsurfProvider wires a Windsurf Pro/Teams subscription into
// a fantasy.Provider for the Codeium/Windsurf backend. Same caveat
// as claude: the request envelope is a TODO.
func (c *coordinator) buildWindsurfProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []windsurf.Option{
		windsurf.WithAccessToken(apiKey),
	}
	if baseURL != "" {
		opts = append(opts, windsurf.WithBaseURL(baseURL))
	}
	return windsurf.New(opts...)
}

// buildJetBrainsProvider wires a JetBrains Pro/Ultimate subscription
// into a fantasy.Provider for the api.jetbrains.ai gateway. Same
// caveat as the other coding-plan providers: the request envelope is
// a TODO.
func (c *coordinator) buildJetBrainsProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []jetbrains.Option{
		jetbrains.WithAccessToken(apiKey),
	}
	if baseURL != "" {
		opts = append(opts, jetbrains.WithBaseURL(baseURL))
	}
	return jetbrains.New(opts...)
}

// buildAugmentProvider wires an Augment Code Pro/Enterprise
// subscription into a fantasy.Provider. Same caveat: envelope TODO.
func (c *coordinator) buildAugmentProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []augment.Option{
		augment.WithAccessToken(apiKey),
		augment.WithAccountID(options["account_id"]),
	}
	if baseURL != "" {
		opts = append(opts, augment.WithBaseURL(baseURL))
	}
	return augment.New(opts...)
}

// buildFactoryProvider wires a Factory AI Droids Pro/Enterprise
// subscription into a fantasy.Provider. Same caveat: envelope TODO.
func (c *coordinator) buildFactoryProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []factory.Option{
		factory.WithAccessToken(apiKey),
		factory.WithAccountID(options["account_id"]),
	}
	if baseURL != "" {
		opts = append(opts, factory.WithBaseURL(baseURL))
	}
	return factory.New(opts...)
}

// buildCodeRabbitProvider wires a CodeRabbit Pro/Enterprise
// subscription into a fantasy.Provider. Same caveat: envelope TODO.
func (c *coordinator) buildCodeRabbitProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []coderabbit.Option{
		coderabbit.WithAccessToken(apiKey),
		coderabbit.WithAccountID(options["account_id"]),
	}
	if baseURL != "" {
		opts = append(opts, coderabbit.WithBaseURL(baseURL))
	}
	return coderabbit.New(opts...)
}

// buildZedProvider wires a Zed Pro subscription into a
// fantasy.Provider. Same caveat: envelope TODO.
func (c *coordinator) buildZedProvider(baseURL, apiKey string, headers map[string]string, options map[string]string) (fantasy.Provider, error) {
	opts := []zed.Option{
		zed.WithAccessToken(apiKey),
		zed.WithAccountID(options["account_id"]),
	}
	if baseURL != "" {
		opts = append(opts, zed.WithBaseURL(baseURL))
	}
	return zed.New(opts...)
}

// buildMuseProvider wires a Meta Muse Code subscription into a
// fantasy.Provider. The apiKey is the minted Model API key the
// login flow stored as the OAuth access token, which the muse
// package sends to Meta's Anthropic-compatible Messages API.
func (c *coordinator) buildMuseProvider(baseURL, apiKey string, headers map[string]string) (fantasy.Provider, error) {
	opts := []muse.Option{
		muse.WithAccessToken(apiKey),
		muse.WithHeaders(headers),
	}
	if baseURL != "" {
		opts = append(opts, muse.WithBaseURL(baseURL))
	}
	if c.cfg.Config().Options.Debug {
		opts = append(opts, muse.WithHTTPClient(log.NewHTTPClient()))
	}
	return muse.New(opts...)
}

// buildCommandCodeProvider wires a Command Code (cmdc) API key into a
// fantasy.Provider that speaks Command Code's proprietary /v1/generate
// streaming endpoint. The apiKey is the Bearer credential the browser
// login flow stored as the provider's plain API key.
func (c *coordinator) buildCommandCodeProvider(baseURL, apiKey string, headers map[string]string, reasoningEffort string) (fantasy.Provider, error) {
	effort := strings.TrimSpace(reasoningEffort)
	if effort == config.ReasoningEffortAuto {
		effort = ""
	}
	opts := []commandcode.Option{
		commandcode.WithAccessToken(apiKey),
		commandcode.WithHeaders(headers),
		commandcode.WithReasoningEffort(effort),
	}
	if baseURL != "" {
		opts = append(opts, commandcode.WithBaseURL(baseURL))
	}
	if c.cfg.Config().Options.Debug {
		opts = append(opts, commandcode.WithHTTPClient(log.NewHTTPClient()))
	}
	return commandcode.New(opts...)
}

func (c *coordinator) isAnthropicThinking(model config.SelectedModel) bool {
	if model.Think {
		return true
	}
	opts, err := anthropic.ParseOptions(model.ProviderOptions)
	return err == nil && opts.Thinking != nil
}

// pickAPIKey returns the API key template to use for providerCfg: the sole
// APIKey when no additional APIKeys are configured, or the credential
// rotator's round-robin pick across APIKey+APIKeys when there are. A nil
// rotator (a coordinator built without NewCoordinator, as some tests do)
// falls back to the plain APIKey, matching pre-rotation behavior.
func (c *coordinator) pickAPIKey(providerCfg config.ProviderConfig) string {
	if c.credentials == nil || len(providerCfg.APIKeys) == 0 {
		return providerCfg.APIKey
	}
	return c.credentials.Pick(providerCfg.ID, credentials.CandidateAPIKeys(providerCfg.APIKey, providerCfg.APIKeys))
}

// buildSingleProvider builds the provider for the one account providerCfg
// authenticates as.
func (c *coordinator) buildSingleProvider(providerCfg config.ProviderConfig, model config.SelectedModel, isSubAgent bool) (fantasy.Provider, error) {
	if reason := catwalk.UnavailableProviderReason(providerCfg.Type, catwalk.InferenceProvider(providerCfg.ID)); reason != "" {
		return nil, fmt.Errorf("provider %s is unavailable: %s", providerCfg.ID, reason)
	}
	headers := maps.Clone(providerCfg.ExtraHeaders)
	if headers == nil {
		headers = make(map[string]string)
	}
	if providerCfg.ID == string(catwalk.InferenceProviderOpenCodeGo) || providerCfg.ID == string(catwalk.InferenceProviderOpenCodeZen) {
		headers = gatewayHeaders(headers)
	}

	// handle special headers for anthropic
	if providerCfg.Type == anthropic.Name && c.isAnthropicThinking(model) {
		if v, ok := headers["anthropic-beta"]; ok {
			headers["anthropic-beta"] = v + ",interleaved-thinking-2025-05-14"
		} else {
			headers["anthropic-beta"] = "interleaved-thinking-2025-05-14"
		}
	}

	apiKey, _ := c.cfg.Resolve(c.pickAPIKey(providerCfg))
	baseURL, _ := c.cfg.Resolve(providerCfg.BaseURL)
	useCLI, err := useNativeCLI(providerCfg, model.Model, baseURL)
	if err != nil {
		return nil, err
	}
	if useCLI {
		return opencodecli.New(opencodecli.Options{ProviderName: providerCfg.ID, Executable: providerCfg.OpenCodeExecutable, Variant: model.ReasoningEffort})
	}

	switch providerCfg.ID {
	case string(catwalk.InferenceProviderOpenCodeGo), string(catwalk.InferenceProviderOpenCodeZen):
		protocol := gatewayModelType(providerCfg.ID, model.Model)
		var canonical bool
		baseURL, canonical = gatewayAPIBase(providerCfg.ID, baseURL, protocol)
		switch protocol {
		case catwalk.TypeAnthropic:
			baseURL = strings.TrimSuffix(baseURL, "/v1")
			return c.buildAnthropicProvider(baseURL, apiKey, headers, providerCfg.ID)
		case catwalk.TypeOpenAI:
			return c.buildOpenaiProvider(providerCfg.ID, baseURL, apiKey, headers)
		case catwalk.TypeGoogle:
			apiVersion := "v1"
			if canonical {
				apiVersion = "v1beta"
			}
			opts := []google.Option{
				google.WithBaseURL(strings.TrimSuffix(baseURL, "/v1")),
				google.WithAPIVersion(apiVersion),
				google.WithGeminiAPIKey(apiKey),
				google.WithHeaders(headers),
				google.WithName(providerCfg.ID),
			}
			if c.cfg.Config().Options.Debug {
				opts = append(opts, google.WithHTTPClient(log.NewHTTPClient()))
			}
			return google.New(opts...)
		}
	}

	switch providerCfg.Type {
	case openai.Name:
		return c.buildOpenaiProvider(providerCfg.ID, baseURL, apiKey, headers)
	case anthropic.Name:
		return c.buildAnthropicProvider(baseURL, apiKey, headers, providerCfg.ID)
	case openrouter.Name:
		return c.buildOpenrouterProvider(baseURL, apiKey, headers)
	case vercel.Name:
		return c.buildVercelProvider(baseURL, apiKey, headers)
	case azure.Name:
		return c.buildAzureProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case bedrock.Name:
		return c.buildBedrockProvider(apiKey, headers, providerCfg.ID)
	case google.Name:
		return c.buildGoogleProvider(baseURL, apiKey, headers)
	case "google-vertex":
		return c.buildGoogleVertexProvider(headers, providerCfg.ExtraParams)
	case antigravity.Name:
		return c.buildAntigravityProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case claude.Name:
		return c.buildClaudeProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case windsurf.Name:
		return c.buildWindsurfProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case jetbrains.Name:
		return c.buildJetBrainsProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case augment.Name:
		return c.buildAugmentProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case factory.Name:
		return c.buildFactoryProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case coderabbit.Name:
		return c.buildCodeRabbitProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case zed.Name:
		return c.buildZedProvider(baseURL, apiKey, headers, providerCfg.ExtraParams)
	case muse.Name:
		return c.buildMuseProvider(baseURL, apiKey, headers)
	case commandcode.Name:
		return c.buildCommandCodeProvider(baseURL, apiKey, headers, model.ReasoningEffort)
	case openaicompat.Name:
		switch providerCfg.ID {
		case string(catwalk.InferenceProviderZAI), string(catwalk.InferenceProviderZAIAPI):
			if providerCfg.ExtraBody == nil {
				providerCfg.ExtraBody = map[string]any{}
			}
			providerCfg.ExtraBody["tool_stream"] = true
		}
		return c.buildOpenaiCompatProvider(baseURL, apiKey, headers, providerCfg.ExtraBody, providerCfg.ID, isSubAgent)
	default:
		// Known custom providers (litellm, ollama, omlx) are
		// openai-compat under the hood.
		if discover.IsKnownCustomProvider(string(providerCfg.Type)) {
			return c.buildOpenaiCompatProvider(baseURL, apiKey, headers, providerCfg.ExtraBody, providerCfg.ID, isSubAgent)
		}
		return nil, fmt.Errorf("provider type not supported: %q", providerCfg.Type)
	}
}

func isExactoSupported(modelID string) bool {
	supportedModels := []string{
		"moonshotai/kimi-k2-0905",
		"deepseek/deepseek-v3.1-terminus",
		"z-ai/glm-4.6",
		"openai/gpt-oss-120b",
		"qwen/qwen3-coder",
	}
	return slices.Contains(supportedModels, modelID)
}

// BeginAccepted reserves an accept slot for sessionID on the active
// agent and returns the ownership handle. It is the fire-and-forget
// dispatch path's only way to mark a run as accepted-but-not-yet-active
// so a cancel arriving before the run registers in activeRequests is not
// lost.
func (c *coordinator) BeginAccepted(sessionID string) *AcceptedRun {
	return c.currentAgent.BeginAccepted(sessionID)
}

func (c *coordinator) Cancel(sessionID string) {
	slog.Info("Canceling the session's turn", "session_id", sessionID)
	c.currentAgent.Cancel(sessionID)
	c.recordInteractionCancel(sessionID)
	// A canceled task must not keep a password the user supplied for it.
	vault.Ephemeral.PurgeSession(sessionID)
}

// recordInteractionCancel remembers, across restarts, that the user
// canceled a conversation whose browser/desktop control is handed to them,
// so returning control later does not restart the canceled task.
func (c *coordinator) recordInteractionCancel(sessionID string) {
	if c.cfg == nil {
		return
	}
	root := c.cfg.WorkingDir()
	if err := interaction.Default.Load(root, sessionID); err != nil {
		slog.Warn("Failed to load interaction state for cancellation", "error", err)
		return
	}
	if !interaction.Default.MarkCanceled(sessionID) {
		return
	}
	if err := interaction.Default.Record(root, sessionID, interaction.Entry{Resource: "control", Action: "cancel", Status: "canceled"}); err != nil {
		slog.Warn("Failed to persist interaction cancellation", "error", err)
	}
}

func (c *coordinator) CancelAll() {
	if c.automationCancel != nil {
		c.automationCancel()
	}
	c.currentAgent.CancelAll()
	if c.automationDone != nil {
		select {
		case <-c.automationDone:
		case <-time.After(5 * time.Second):
			slog.Warn("Automation shutdown timed out; inspect interrupted jobs on restart")
		}
	}
}

func (c *coordinator) ClearQueue(sessionID string) {
	c.currentAgent.ClearQueue(sessionID)
}

func (c *coordinator) IsBusy() bool {
	return c.currentAgent.IsBusy()
}

func (c *coordinator) IsSessionBusy(sessionID string) bool {
	return c.currentAgent.IsSessionBusy(sessionID)
}

func (c *coordinator) Model() Model {
	return c.currentAgent.Model()
}

// UpdateModels reloads every config-derived setting that a chat-driven
// config change (the atlas_config tool) or a /model switch might have
// touched, and pushes it into the already-running agent so an in-progress
// session picks it up on its next turn instead of only after a restart.
// This includes: the large/small models and their fallback chains, the
// tool list, the system prompt, the auto-summarize threshold/flag and
// compact-role model, the per-turn/per-session limits (provider retries,
// session cost cap, step cap), the fallback cooldown, the three hook
// events, the advisor and AutoEscalate settings, and the goal judge model.
// Anything added to config.Options that a session should react to live
// belongs here too -- see the SetSummarizeOptions/SetLimits/SetHooks/
// SetAdvisorOptions/SetEscalateOptions/SetFallbackCooldown calls below for
// the pattern to follow.
func (c *coordinator) UpdateModels(ctx context.Context) error {
	// build the models again so we make sure we get the latest config
	large, small, largeFallbacks, smallFallbacks, err := c.buildAgentModels(ctx, false)
	if err != nil {
		return err
	}
	c.currentAgent.SetModels(large, small, largeFallbacks, smallFallbacks)

	// Re-read the auto-summarize threshold, its enabled flag, and the
	// compact-role model from the live config too. Without this, a
	// chat-driven config change (atlas_config) to any of these three only
	// took effect after the agent was next rebuilt from scratch -- an
	// already-running session kept summarizing against whatever value was
	// in place when it started.
	opts := c.cfg.Config().Options
	c.currentAgent.SetSummarizeOptions(opts.AutoSummarizeAt, opts.DisableAutoSummarize, c.buildCompactModel(ctx))

	// Same reasoning as the summarize options above: these three budget
	// caps were only ever read once, at initial agent construction, so a
	// live edit to max_provider_retries / max_session_cost /
	// max_steps_per_turn never reached a session that was already
	// running.
	c.currentAgent.SetLimits(opts.MaxProviderRetries, opts.MaxSessionCost, opts.MaxStepsPerTurn)
	c.currentAgent.SetFallbackCooldown(time.Duration(opts.FallbackCooldown) * time.Second)

	// Hooks are similarly stale otherwise: adding, removing, or editing a
	// hooks.* entry in atlas.json never reached a session that was
	// already running.
	c.currentAgent.SetHooks(
		c.hookRunner(hooks.EventUserPromptSubmit),
		c.hookRunner(hooks.EventSessionStart),
		c.hookRunner(hooks.EventPreCompact),
	)
	c.currentAgent.SetStopHooks(c.hookRunner(hooks.EventStop))
	if sa, ok := c.currentAgent.(*sessionAgent); ok {
		sa.SetInvocationHooks(c.hookRunner(hooks.EventPreInvocation), c.hookRunner(hooks.EventPostInvocation), c.hookRunner(hooks.EventPostCompact))
	}

	// Advisor and escalation settings had the same gap: toggling the
	// advisor, changing its model role, review cadence, or notify
	// threshold, and the equivalent knobs for AutoEscalate, were all
	// baked in at initial agent construction and never revisited.
	advisorModel, advisorTools := c.buildAdvisor(ctx)
	var advisorEveryNTurns int
	var advisorNotifyThreshold string
	var escalateModel *Model
	var escalateTools []fantasy.AgentTool
	var escalateThreshold string
	if adv := opts.Advisor; adv != nil {
		advisorEveryNTurns = adv.TurnInterval()
		advisorNotifyThreshold = adv.NotifyThreshold()
		if advisorModel != nil {
			escalateModel, escalateTools = c.buildEscalator(ctx, advisorModel, advisorTools)
			escalateThreshold = adv.EscalateSeverityThreshold()
		}
	}
	c.currentAgent.SetAdvisorOptions(advisorModel, advisorTools, advisorEveryNTurns, advisorNotifyThreshold)
	c.currentAgent.SetEscalateOptions(escalateModel, escalateTools, escalateThreshold)
	c.currentAgent.SetEvaluatorOptions(c.buildEvaluator(ctx, large, advisorModel))
	c.applyRouter(ctx, c.currentAgent)
	c.applyArbitrage(c.currentAgent)

	// The goal judge (see judgeGoal) reuses the advisor model just built
	// above unless a "goal" role names its own -- refresh it here too so
	// an autonomous run already in progress picks up a changed "goal"
	// role or advisor on its next check instead of only after a restart.
	c.goalJudge.Set(ptrBox[Model]{v: c.buildGoalJudgeModel(ctx, advisorModel)})

	agentCfg, ok := c.cfg.Config().Agents[config.AgentCoder]
	if !ok {
		return errCoderAgentNotConfigured
	}

	tools, err := c.buildTools(ctx, agentCfg, false)
	if err != nil {
		return err
	}
	c.currentAgent.SetTools(tools)

	// Rebuild the system prompt too: this is how a session-mode switch
	// takes effect without restarting. It is rebuilt unconditionally
	// rather than only when the mode changed, because the prompt is
	// built from the provider and model as well -- so a plain model
	// switch, which is the other caller, was already getting a prompt
	// that no longer matched the model it describes.
	coderSystemPrompt, err := coderPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return err
	}
	systemPrompt, err := coderSystemPrompt.Build(c.withModeSkills(ctx), large.Model.Provider(), large.Model.Model(), c.cfg)
	if err != nil {
		return err
	}
	systemPrompt = c.withSourceMemory(ctx, c.withSessionModeFor(ctx, systemPrompt))
	if snapshot, ok := ctx.Value(promptSnapshotKey{}).(*promptSnapshot); ok {
		snapshot.content = systemPrompt
	}
	c.currentAgent.SetSystemPrompt(systemPrompt)
	return nil
}

func (c *coordinator) QueuedPrompts(sessionID string) int {
	return c.currentAgent.QueuedPrompts(sessionID)
}

func (c *coordinator) QueuedPromptsList(sessionID string) []string {
	return c.currentAgent.QueuedPromptsList(sessionID)
}

func (c *coordinator) DequeueLast(sessionID string) (string, bool) {
	return c.currentAgent.DequeueLast(sessionID)
}

func (c *coordinator) RemoveQueued(sessionID string, index int) bool {
	return c.currentAgent.RemoveQueued(sessionID, index)
}

func (c *coordinator) ReorderQueue(sessionID string, from, to int) bool {
	return c.currentAgent.ReorderQueue(sessionID, from, to)
}

// Handoff creates a linked fresh session without a model call.
func (c *coordinator) Handoff(ctx context.Context, sessionID string) (session.Session, error) {
	worker, ok := c.currentAgent.(interface {
		Handoff(context.Context, string) (session.Session, error)
	})
	if !ok {
		return session.Session{}, errors.New("session handoff is not supported by this agent")
	}
	return worker.Handoff(ctx, sessionID)
}

func (c *coordinator) Summarize(ctx context.Context, sessionID string) error {
	// A configured "compact" model role runs summarization against a
	// different provider/model than the session's own (see
	// buildCompactModel); refresh that provider's token and build its
	// provider options instead when set.
	summarizeModel := c.currentAgent.Model()
	if roleModel, ok := c.cfg.Config().ResolveRole("compact"); ok {
		if model, err := c.resolveModel(ctx, roleModel, true); err == nil {
			summarizeModel = model
		} else {
			slog.Warn("Compact model role is configured but failed to build; summarizing with the session's own model instead", "error", err)
		}
	}

	providerCfg, ok := c.cfg.Config().Providers.Get(summarizeModel.ModelCfg.Provider)
	if !ok {
		return errModelProviderNotConfigured
	}

	if err := c.refreshTokenIfExpired(ctx, providerCfg); err != nil {
		slog.Error("Failed to refresh OAuth2 token before summarize. Proceeding with existing token.", "error", err)
	}

	// Auth failures during summarize flow through fantasy's OnAuthRefresh,
	// the same path used by regular turns.
	return c.currentAgent.Summarize(ctx, sessionID, getProviderOptions(summarizeModel, providerCfg), c.makeAuthRefreshCallback(providerCfg))
}

// GenerateTitle generates a session title using the current agent.
func (c *coordinator) GenerateTitle(ctx context.Context, sessionID, prompt string) {
	if c.currentAgent == nil {
		return
	}
	c.currentAgent.GenerateTitle(ctx, sessionID, prompt)
}

// refreshTokenIfExpired proactively refreshes the OAuth token if it has expired.
func (c *coordinator) refreshTokenIfExpired(ctx context.Context, providerCfg config.ProviderConfig) error {
	if providerCfg.OAuthToken == nil || !providerCfg.OAuthToken.IsExpired() {
		return nil
	}
	slog.Debug("Token needs to be refreshed", "provider", providerCfg.ID)
	return c.refreshOAuth2Token(ctx, providerCfg)
}

// retryAfterUnauthorized attempts to refresh credentials after an auth error
// and returns nil if the request should be retried. For OAuth providers whose
// refresh token is revoked, and for Bedrock providers whose AWS SSO session
// has expired, it triggers interactive re-authentication and blocks until the
// user completes it (or the context is cancelled).
func (c *coordinator) retryAfterUnauthorized(ctx context.Context, providerCfg config.ProviderConfig) error {
	switch {
	case providerCfg.OAuthToken != nil:
		slog.Debug("Received 401. Refreshing token and retrying", "provider", providerCfg.ID)
		if err := c.refreshOAuth2Token(ctx, providerCfg); err != nil {
			// If the refresh token was revoked, trigger interactive
			// re-auth and wait for the user to complete it.
			var exchangeErr *oauth.TokenExchangeError
			if c.notify != nil && errors.As(err, &exchangeErr) && exchangeErr.IsRefreshTokenRevoked() {
				slog.Info("Refresh token revoked, waiting for re-authentication", "provider", providerCfg.ID)
				c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
					Type:       notify.TypeReAuthenticate,
					ProviderID: providerCfg.ID,
				})
				return c.waitForInteractiveReauth(ctx, providerCfg.ID)
			}
			return err
		}
		return nil
	case providerCfg.AWSAuthRefresh != "":
		return c.refreshAWSCredentials(ctx, providerCfg)
	case strings.Contains(providerCfg.APIKeyTemplate, "$"):
		slog.Debug("Received 401. Refreshing API Key template and retrying", "provider", providerCfg.ID)
		return c.refreshApiKeyTemplate(ctx, providerCfg)
	default:
		return nil
	}
}

// errNoInteractiveAuth is returned by an OnAuthRefresh callback when a
// provider needs interactive re-authentication but no notifier is available
// to drive it (e.g. headless runs). Returning it surfaces the original auth
// error rather than retrying.
var errNoInteractiveAuth = errors.New("interactive authentication unavailable")

// waitForInteractiveReauth blocks until interactive re-authentication for the
// provider completes (signalled via SignalAuthComplete) or the context is
// cancelled, then rebuilds models so the next attempt picks up fresh
// credentials. Returns nil when the caller should retry.
func (c *coordinator) waitForInteractiveReauth(ctx context.Context, providerID string) error {
	// Use a detached context with a generous timeout so the wait survives
	// agent run cancellation. The user needs time to complete browser-based
	// authentication.
	waitCtx, waitCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer waitCancel()
	slog.Info("Blocking on WaitForTokenChange", "provider", providerID)
	if waitErr := c.cfg.WaitForTokenChange(waitCtx, providerID); waitErr != nil {
		slog.Info("WaitForTokenChange returned error", "provider", providerID, "error", waitErr)
		return waitErr
	}
	// If the original context was cancelled during the wait, fantasy's retry
	// would fail immediately, so surface the cancellation instead.
	if ctx.Err() != nil {
		slog.Warn("Original context cancelled during auth wait, cannot retry",
			"provider", providerID, "ctx_err", ctx.Err())
		return ctx.Err()
	}
	// Rebuild models so ModelProvider picks up the fresh credentials.
	if updateErr := c.UpdateModels(waitCtx); updateErr != nil {
		slog.Error("Failed to update models after re-authentication", "error", updateErr)
		return updateErr
	}
	slog.Info("Models updated, returning nil to retry", "provider", providerID)
	return nil
}

// isUnauthorized reports whether err is an HTTP 401 from a provider.
func isUnauthorized(err error) bool {
	var providerErr *fantasy.ProviderError
	return errors.As(err, &providerErr) && providerErr.StatusCode == http.StatusUnauthorized
}

// makeAuthRefreshCallback returns an OnAuthRefresh callback for fantasy that
// delegates to the coordinator's existing credential refresh logic. Returns
// nil if no refresh mechanism is configured for the provider.
func (c *coordinator) makeAuthRefreshCallback(providerCfg config.ProviderConfig) func(context.Context, *fantasy.ProviderError) error {
	if providerCfg.OAuthToken == nil &&
		!strings.Contains(providerCfg.APIKeyTemplate, "$") &&
		providerCfg.AWSAuthRefresh == "" {
		return nil
	}
	return func(ctx context.Context, _ *fantasy.ProviderError) error {
		return c.retryAfterUnauthorized(ctx, providerCfg)
	}
}

func (c *coordinator) refreshOAuth2Token(ctx context.Context, providerCfg config.ProviderConfig) error {
	if err := c.cfg.RefreshOAuthToken(ctx, config.ScopeGlobal, providerCfg.ID); err != nil {
		slog.Error("Failed to refresh OAuth token after 401 error", "provider", providerCfg.ID, "error", err)
		return err
	}
	if err := c.UpdateModels(ctx); err != nil {
		return err
	}
	return nil
}

func (c *coordinator) refreshApiKeyTemplate(ctx context.Context, providerCfg config.ProviderConfig) error {
	newAPIKey, err := c.cfg.Resolve(providerCfg.APIKeyTemplate)
	if err != nil {
		// Resolver errors can contain the original credential template.
		slog.Error("Failed to re-resolve API key after 401 error", "provider", providerCfg.ID)
		return err
	}

	providerCfg.APIKey = newAPIKey
	c.cfg.Config().Providers.Set(providerCfg.ID, providerCfg)

	if err := c.UpdateModels(ctx); err != nil {
		return err
	}
	return nil
}

// subAgentParams holds the parameters for running a sub-agent.
type subAgentParams struct {
	PersistentSessionID string
	Agent               SessionAgent
	SessionID           string
	AgentMessageID      string
	ToolCallID          string
	Prompt              string
	SessionTitle        string
	// TimeoutSeconds is the definition's own limit for the run; zero uses
	// the configured or default one.
	TimeoutSeconds int
	// SessionSetup is an optional callback invoked after session creation
	// but before agent execution, for custom session configuration.
	SessionSetup func(sessionID string)
	// BoardName is the handle the sub-agent takes on the team board (what
	// others write after an @). Empty derives it from SessionTitle.
	BoardName string
	// ResultSchema, when set, makes the run return data: the final reply
	// must be JSON matching it, and a reply that is not is sent back to the
	// same sub-agent for correction (see resultSchema).
	ResultSchema *resultSchema
}

// runSubAgent runs a sub-agent and handles session management and cost accumulation.
// It creates a sub-session, runs the agent with the given prompt, and propagates
// the cost to the parent session.
func (c *coordinator) runSubAgent(ctx context.Context, params subAgentParams) (fantasy.ToolResponse, error) {
	if subAgentDepth(ctx) >= MaxSubAgentDepth {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("Sub-agents may be nested %d deep at most; do this part yourself.", MaxSubAgentDepth)), nil
	}
	ctx = withDeeperSubAgent(ctx)
	// A run that owns paths is checked against the checkout itself as well as
	// against the files its edit tools named, so a shell command that wrote
	// elsewhere is noticed too.
	ownership := engineering.GetScope(ctx, "")
	ownershipRoot := ownership.WriteRoot
	if ownershipRoot == "" {
		ownershipRoot = c.cfg.WorkingDir()
	}
	var treeBefore map[string]string
	if len(ownership.OwnedPaths) > 0 {
		treeBefore = treeStamps(ctx, ownershipRoot)
	}
	started := time.Now()
	limit := subAgentTimeout(c.cfg.Config().Options.SubAgentTimeout, params.TimeoutSeconds)
	if limit > 0 {
		var cancelLimit context.CancelFunc
		ctx, cancelLimit = context.WithTimeout(ctx, limit)
		defer cancelLimit()
	}
	if params.PersistentSessionID != "" {
		if c.engineering == nil {
			return fantasy.NewTextErrorResponse("persistent specialists require durable storage"), nil
		}
		release, err := c.engineering.WorkflowLock(ctx, params.PersistentSessionID)
		if err != nil {
			return fantasy.NewTextErrorResponse("specialist is busy: " + err.Error()), nil
		}
		defer release()
	}
	// Create sub-session
	agentToolSessionID := c.sessions.CreateAgentToolSessionID(params.AgentMessageID, params.ToolCallID)
	if params.PersistentSessionID != "" {
		agentToolSessionID = params.PersistentSessionID
	}
	child, err := c.sessions.Get(ctx, agentToolSessionID)
	if params.PersistentSessionID == "" || errors.Is(err, sql.ErrNoRows) {
		child, err = c.sessions.CreateTaskSession(ctx, agentToolSessionID, params.SessionID, params.SessionTitle)
	}
	if err != nil {
		return fantasy.ToolResponse{}, fmt.Errorf("create session: %w", err)
	}
	if child.ParentSessionID != params.SessionID {
		return fantasy.NewTextErrorResponse("specialist session belongs to another parent"), nil
	}
	session := child
	// Approvals the user gave "for this session" reach the sub-agent, and
	// the ones given while it works reach the session that started it.
	if linker, ok := c.permissions.(permission.SessionLinker); ok {
		linker.LinkSession(session.ID, params.SessionID)
		defer linker.UnlinkSession(session.ID)
	}
	previousCost := session.Cost
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := c.updateParentSessionCostDelta(cleanup, session.ID, params.SessionID, previousCost); err != nil {
			slog.Warn("Failed to update parent session cost", "child_session", session.ID, "parent_session", params.SessionID, "error", err)
		}
	}()

	// Call session setup function if provided
	if params.SessionSetup != nil {
		params.SessionSetup(session.ID)
	}

	// Every sub-agent joins its parent's team so team_send/team_read
	// work regardless of whether the tools are registered for this
	// particular agent -- cheap bookkeeping, no goroutines or resources
	// involved (see internal/teams). c.teams is nil in tests that build
	// a coordinator by struct literal instead of NewCoordinator, the
	// same as c.notify/c.runComplete elsewhere in this file.
	if c.teams != nil {
		c.teams.Join(params.SessionID, session.ID)
		// The session that started the work is the team's lead; each
		// sub-agent gets a handle others can @mention. A finished member
		// is marked so the stall monitor never reports it and readers
		// parked on it are woken.
		c.teams.NameIfUnset(params.SessionID, "lead")
		c.teams.SetName(session.ID, boardName(params))
		defer c.teams.MarkDone(session.ID)
	}

	// Get model configuration
	model := params.Agent.Model()
	maxTokens := model.CatwalkCfg.DefaultMaxTokens
	if model.ModelCfg.MaxTokens != 0 {
		maxTokens = model.ModelCfg.MaxTokens
	}

	providerCfg, ok := c.cfg.Config().Providers.Get(model.ModelCfg.Provider)
	if !ok {
		return fantasy.ToolResponse{}, errModelProviderNotConfigured
	}

	// Run the agent
	scope := engineering.GetScope(ctx, params.SessionID)
	taskID := scope.TaskID
	if taskID == "" {
		taskID = "agent-" + engineering.Hash(session.ID)[:32]
	}
	ctx = engineering.WithScope(ctx, scope.SessionID, taskID)
	if c.engineering != nil {
		childContext, cancel := context.WithCancel(ctx)
		defer cancel()
		unregister, err := c.engineering.RegisterRunnerLimit(childContext, scope.SessionID, engineering.LiveRunner{SessionID: session.ID, TaskID: taskID, Title: params.SessionTitle}, cancel, c.cfg.Config().Options.MaxConcurrentSubAgents)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		defer unregister()
		if err := c.engineering.Update(childContext, scope.SessionID, func(st *engineering.State) error {
			run, exists := st.RoleExecutions[taskID]
			if exists && !slices.Contains(run.SessionIDs, session.ID) {
				run.SessionIDs = append(run.SessionIDs, session.ID)
				if len(run.SessionIDs) > 8 {
					run.SessionIDs = run.SessionIDs[len(run.SessionIDs)-8:]
				}
				st.RoleExecutions[taskID] = run
			}
			return nil
		}); err != nil {
			return fantasy.ToolResponse{}, err
		}
		ctx = childContext
	}
	run := func(prompt string) (*fantasy.AgentResult, error) {
		return params.Agent.Run(ctx, SessionAgentCall{
			SessionID:        session.ID,
			Prompt:           prompt,
			MaxOutputTokens:  maxTokens,
			ProviderOptions:  getProviderOptions(model, providerCfg),
			Temperature:      model.ModelCfg.Temperature,
			TopP:             model.ModelCfg.TopP,
			TopK:             model.ModelCfg.TopK,
			FrequencyPenalty: model.ModelCfg.FrequencyPenalty,
			PresencePenalty:  model.ModelCfg.PresencePenalty,
			NonInteractive:   true,
			OnAuthRefresh:    c.makeAuthRefreshCallback(providerCfg),
		})
	}
	firstPrompt := params.Prompt
	if params.ResultSchema != nil {
		firstPrompt += params.ResultSchema.instruction()
	}
	result, err := run(firstPrompt)
	// Notify only if still unauthorized after retry. AWS SSO is handled
	// transparently inside OnAuthRefresh, so it needs no post-run notice.
	if err != nil && isUnauthorized(err) && c.notify != nil {
		c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
			Type:       notify.TypeReAuthenticate,
			ProviderID: model.ModelCfg.Provider,
		})
	}
	if err != nil && limit > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("The sub-agent was stopped after %s without finishing. Split the work into smaller parts, or raise subagent_timeout.", limit.Round(time.Second))), nil
	}
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to generate response: %s", err)), nil
	}

	output := subAgentOutput(result)
	if output == "" {
		return fantasy.NewTextErrorResponse("Sub-agent completed but produced no text output."), nil
	}
	structured := params.ResultSchema != nil
	if structured {
		for attempt := 0; ; attempt++ {
			clean, problems := params.ResultSchema.check(output)
			if problems == "" {
				output = clean
				break
			}
			if attempt >= maxResultSchemaRetries {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("The sub-agent's reply still did not match result_schema after %d attempts.\nProblems:\n%s\nLast reply:\n%s", attempt+1, problems, evaluatorTruncate(output))), nil
			}
			result, err = run(params.ResultSchema.retryPrompt(problems))
			if err != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Failed to generate response: %s", err)), nil
			}
			if output = subAgentOutput(result); output == "" {
				return fantasy.NewTextErrorResponse("Sub-agent completed but produced no text output."), nil
			}
		}
	}
	report := c.reportRun(ctx, session.ID, time.Since(started))
	if len(ownership.OwnedPaths) > 0 {
		touched := slices.Concat(report.FilesChanged, changedBetween(treeBefore, treeStamps(ctx, ownershipRoot)))
		report.OutsideOwned = outsideOwned(touched, ownershipRoot, ownership.OwnedPaths)
		report.OutsideOwned = slices.Compact(slices.Sorted(slices.Values(report.OutsideOwned)))
	}
	// A structured result is data: the run note stays in the metadata so the
	// text a parent parses is only the JSON.
	text := output + report.note()
	if structured {
		text = output
	}
	response := fantasy.NewTextResponse(text)
	return fantasy.WithResponseMetadata(response, AgentResponseMetadata{Run: &report}), nil
}

// reportRun describes a finished sub-agent run from its session. What cannot
// be read is left out: the answer is the product, the report only helps judge it.
func (c *coordinator) reportRun(ctx context.Context, sessionID string, took time.Duration) SubAgentRun {
	read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var run SubAgentRun
	if c.messages != nil {
		if messages, err := c.messages.List(read, sessionID); err == nil {
			run = summarizeRun(messages)
		}
	}
	if finished, err := c.sessions.Get(read, sessionID); err == nil {
		run.PromptTokens, run.CompletionTokens, run.CostUSD = finished.PromptTokens, finished.CompletionTokens, finished.Cost
	}
	run.DurationMs = took.Milliseconds()
	return run
}

func subAgentOutput(result *fantasy.AgentResult) string {
	if result == nil {
		return ""
	}
	return result.Response.Content.Text()
}

// updateParentSessionCost accumulates the cost from a child session to its parent session.
func (c *coordinator) updateParentSessionCost(ctx context.Context, childSessionID, parentSessionID string) error {
	return c.updateParentSessionCostDelta(ctx, childSessionID, parentSessionID, 0)
}

func (c *coordinator) updateParentSessionCostDelta(ctx context.Context, childSessionID, parentSessionID string, previousCost float64) error {
	if c.engineering != nil {
		release, err := c.engineering.WorkflowLock(ctx, "cost:"+parentSessionID)
		if err != nil {
			return err
		}
		defer release()
	}
	childSession, err := c.sessions.Get(ctx, childSessionID)
	if err != nil {
		return fmt.Errorf("get child session: %w", err)
	}

	parentSession, err := c.sessions.Get(ctx, parentSessionID)
	if err != nil {
		return fmt.Errorf("get parent session: %w", err)
	}

	parentSession.Cost += max(0, childSession.Cost-previousCost)

	if _, err := c.sessions.Save(ctx, parentSession); err != nil {
		return fmt.Errorf("save parent session: %w", err)
	}

	return nil
}

// discoverSkills is a thin fallback wrapper used only when no
// skills.Manager has been threaded through to the coordinator. All
// production call sites (backend.CreateWorkspace, setupLocalWorkspace)
// run discovery in advance and pass the results via the manager;
// reaching this path means a caller bypassed both. It deliberately does
// NOT publish to the package-level broker — there are no subscribers in
// that case, so doing so would be misleading without delivering the
// snapshot anywhere useful.
func discoverSkills(cfg *config.ConfigStore) (allSkills, activeSkills []*skills.Skill) {
	opts := cfg.Config().Options
	var paths, disabled []string
	if opts != nil {
		paths = opts.SkillsPaths
		disabled = opts.DisabledSkills
	}
	var resolver func(string) (string, error)
	if r := cfg.Resolver(); r != nil {
		resolver = r.ResolveValue
	}
	allSkills, activeSkills, states := skills.DiscoverFromConfig(skills.DiscoveryConfig{
		SkillsPaths:    paths,
		DisabledSkills: disabled,
		Resolver:       resolver,
	})
	logDiscoveryStats(states, paths, allSkills, activeSkills, disabled)
	return allSkills, activeSkills
}

// logTurnSkillUsage emits a per-turn diagnostic line showing which skills
// (if any) were loaded during this turn and which looked relevant based on
// a cheap keyword match against the user prompt. The goal is to surface
// "should-have-loaded but didn't" situations for later analysis.
//
// Logged at Info level under component=skills; heavy fields are elided when
// there is nothing interesting to report.
func logTurnSkillUsage(
	sessionID string,
	prompt string,
	activeSkills []*skills.Skill,
	tracker *skills.Tracker,
	before []string,
) {
	if tracker == nil || len(activeSkills) == 0 {
		return
	}

	after := tracker.LoadedNames()

	beforeSet := make(map[string]bool, len(before))
	for _, n := range before {
		beforeSet[n] = true
	}
	var loadedThisTurn []string
	for _, n := range after {
		if !beforeSet[n] {
			loadedThisTurn = append(loadedThisTurn, n)
		}
	}

	slog.Info(
		"Skill turn summary",
		"component", "skills",
		"session_id", sessionID,
		"prompt_len", len(prompt),
		"active_total", len(activeSkills),
		"loaded_total", len(after),
		"loaded_this_turn", loadedThisTurn,
	)
}

// logDiscoveryStats emits a single structured log line summarising skill
// discovery for the current session. It is intentionally low-volume: one
// line per session start. Builtin vs user counts are derived from the
// SkillState.Path — builtin states use the "builtin/" embed prefix.
func logDiscoveryStats(
	states []*skills.SkillState,
	userPaths []string,
	allSkills, activeSkills []*skills.Skill,
	disabled []string,
) {
	var builtinOK, builtinErr, userOK, userErr int
	for _, s := range states {
		isBuiltin := strings.HasPrefix(s.Path, "builtin/")
		switch {
		case isBuiltin && s.State == skills.StateNormal:
			builtinOK++
		case isBuiltin && s.State == skills.StateError:
			builtinErr++
		case !isBuiltin && s.State == skills.StateNormal:
			userOK++
		case !isBuiltin && s.State == skills.StateError:
			userErr++
		}
	}

	activeNames := make([]string, 0, len(activeSkills))
	for _, s := range activeSkills {
		activeNames = append(activeNames, s.Name)
	}

	xml := skills.ToCompactPromptXML(activeSkills, 0)

	slog.Info(
		"Skill discovery complete",
		"component", "skills",
		"builtin_ok", builtinOK,
		"builtin_errors", builtinErr,
		"user_ok", userOK,
		"user_errors", userErr,
		"user_paths", len(userPaths),
		"deduped_total", len(allSkills),
		"active", len(activeSkills),
		"disabled", len(disabled),
		"prompt_bytes", len(xml),
		"prompt_tok_est", skills.ApproxTokenCount(xml),
		"active_names", activeNames,
	)
}

// domainGuide returns an active, model-invocable skill's instructions for an
// automatically loaded domain guide. A skill the configuration disabled is
// not active and is never loaded this way.
func (c *coordinator) domainGuide(name string) (string, bool) {
	s, ok := skills.Find(c.activeSkills, name)
	if !ok || s.DisableModelInvocation {
		return "", false
	}
	return s.Instructions, true
}
