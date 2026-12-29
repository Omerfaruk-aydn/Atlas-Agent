package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/prompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codegraph"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/hooks"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// subagentSpawningTools are excluded from a configured subagent's default
// tool set. Without this, giving a named subagent the same tools as the
// primary coding agent would also give it "agent"/"delegate"/"orchestrate"/
// "debate" -- and nothing in this package caps delegation depth, so a
// subagent could spawn itself (or another subagent that spawns it back)
// without limit. A subagent that explicitly lists these in its own "tools"
// front matter still gets them: this default only applies when Tools is
// empty.
var subagentSpawningTools = []string{AgentToolName, DelegateToolName, OrchestrateToolName, DebateToolName, ScriptToolName, VibeToolName, AgentResultToolName, "workflow", "worktree"}

// parentOwnedTools hold the primary agent's durable workflow state and are
// not inherited by sub-agents by default. A sub-agent that explicitly lists
// one still receives it, built read-only where the tool supports that.
var parentOwnedTools = []string{tools.PlanToolName, tools.SpecToolName}

// subagentAllowedTools decides which tools a named subagent gets built
// with. A subagent that lists its own "tools" gets exactly that list --
// the author knows what they need, including recursive delegation if they
// asked for it. Otherwise it defaults to the same tools as the primary
// coding agent (coderTools), minus subagentSpawningTools, so a subagent
// can actually edit files, run commands, and use every other tool the main
// session has -- not just the small read-only search set the generic,
// unnamed task agent uses.
func subagentAllowedTools(sub *subagents.Subagent, coderTools []string) []string {
	if sub.ReadOnly {
		allowed := slices.Clone(subagents.ReadTools)
		requested := coderTools
		if sub.AllowCommands {
			allowed = append(allowed, subagents.CommandTools...)
		}
		if len(sub.Tools) > 0 {
			requested = sub.Tools
		}
		out := []string{}
		for _, name := range requested {
			if slices.Contains(allowed, name) && slices.Contains(coderTools, name) {
				out = append(out, name)
			}
		}
		return out
	}
	if len(sub.Tools) > 0 {
		out := []string{}
		for _, name := range sub.Tools {
			if slices.Contains(coderTools, name) {
				out = append(out, name)
			}
		}
		return out
	}
	out := make([]string, 0, len(coderTools))
	for _, t := range coderTools {
		if slices.Contains(subagentSpawningTools, t) || slices.Contains(parentOwnedTools, t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

//go:embed templates/agent_tool.md
var agentToolDescription string

type AgentParams struct {
	OwnedPaths      []string         `json:"owned_paths,omitempty" description:"Literal relative ownership paths required in architect_edit mode to bound editor writes."`
	SessionKey      string           `json:"session_key,omitempty" description:"Reuse this named specialist's durable conversation within the parent session. Changing its role, tools or workspace starts a new conversation."`
	Mode            string           `json:"mode,omitempty" description:"single (default), batch, or architect_edit."`
	BatchID         string           `json:"batch_id,omitempty" description:"Durable batch identifier. Required in batch mode."`
	Items           []AgentBatchItem `json:"items,omitempty" description:"Batch items with unique IDs and input substituted for {{item}} in prompt."`
	RetryFailed     bool             `json:"retry_failed,omitempty" description:"Retry only failed rows; omit items to load the stored batch definition. Successful and interrupted rows are never replayed."`
	Architect       string           `json:"architect,omitempty" description:"Named read-only architect for architect_edit mode."`
	Editor          string           `json:"editor,omitempty" description:"Named editor for architect_edit mode."`
	TaskType        string           `json:"task_type,omitempty" description:"Structured task type for automatic routing: frontend, backend, test, review, debug, security, architecture, planning, research, docs, refactor, product-design, visual-quality, motion, desktop, browser, document, presentation, data-analysis, template, integration or operations."`
	RequiredTools   []string         `json:"required_tools,omitempty" description:"Tool capabilities the selected specialist must support."`
	ExpectedOutput  string           `json:"expected_output,omitempty" description:"Required role output, e.g. implementation, findings, test-results or plan."`
	QualityOnly     bool             `json:"quality_only,omitempty" description:"Run the named specialist with direct edits, MCP and delegation disabled for independent validation."`
	RedTeam         bool             `json:"red_team,omitempty" description:"Run the named specialist as a red-team attacker: it may only add or modify test files and fuzz corpora and run commands, never edit product code."`
	RunInBackground bool             `json:"run_in_background,omitempty" description:"Start the agent and return at once with an id; read its answer later with agent_result. Single mode only. Use it for work you do not need before your next step, such as a long review or a parallel investigation."`
	WorkspaceID     string           `json:"workspace_id,omitempty" description:"Registered isolated workspace ID; tools are rebuilt with this workspace as their root."`
	Isolation       string           `json:"isolation,omitempty" description:"\"worktree\": run the named specialist in its own fresh Git worktree, so agents running in parallel never write to the same files. Needs agent_name. The agent starts from HEAD (uncommitted changes are not copied). Its answer ends with the workspace id and the files it changed; nothing reaches your checkout until you review the patch with the worktree tool and apply it."`
	ResultSchema    map[string]any   `json:"result_schema,omitempty" description:"JSON Schema the agent's final reply must match. The reply is validated and returned as compact JSON; a reply that does not match is sent back to the same agent up to twice. Use it when you will aggregate or act on the answer in code, for example several agents that must each return {\"verdict\": ..., \"files\": [...]}. Single mode only; keep it under 16 KiB."`
	Prompt          string           `json:"prompt" description:"The task for the agent to perform"`
	// AgentName optionally names a configured subagent (see
	// internal/subagents and `atlas agent list`) to run the task with,
	// instead of the default agent.
	AgentName string `json:"agent_name,omitempty" description:"Name of a configured subagent to hand this task to, instead of the default agent"`
	// Auto, when true and agent_name is empty, forces automatic routing with
	// structured constraints. Even when omitted, an agent_name-less call
	// automatically routes to a high-confidence specialist when one matches.
	Auto bool `json:"auto,omitempty" description:"When true and agent_name is empty, automatically route to whichever configured subagent best matches this prompt and structured constraints. Even when omitted, an agent_name-less call auto-routes on a high-confidence match and falls back to the default agent otherwise. Ignored when agent_name is set."`

	// Swarm-only fields, set by applySwarmModel and never read from the
	// model's JSON.
	modelOverride  string `json:"-"`
	assignmentKey  string `json:"-"`
	escalationNote string `json:"-"`
}

// AgentResponseMetadata reports which agent actually ran, useful only
// for the auto-routing path: agent_name is an explicit choice the
// caller already knows, but an auto-routed call only becomes
// transparent if the response says which subagent it landed on.
type AgentResponseMetadata struct {
	RoutingReason string `json:"routing_reason,omitempty"`
	// RoutedTo is the auto-selected subagent's name, or empty when auto
	// routing was not requested, found no match, or agent_name was set
	// explicitly instead.
	RoutedTo string `json:"routed_to,omitempty"`
	// Run reports what the delegated run did.
	Run *SubAgentRun `json:"run,omitempty"`
	// Fallback says the run was retried on another model in a swarm, and why.
	Fallback string `json:"fallback,omitempty"`
}

const (
	AgentToolName = "agent"
)

func (c *coordinator) agentTool(ctx context.Context, available ...func() []string) (fantasy.AgentTool, error) {
	agentCfg, ok := c.cfg.Config().Agents[config.AgentTask]
	if !ok {
		return nil, errors.New("task agent not configured")
	}
	taskPromptTemplate, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}

	agent, err := c.buildAgent(ctx, taskPromptTemplate, agentCfg, true)
	if err != nil {
		return nil, err
	}

	// Subagents are discovered once per tool build (session start), not
	// per call: discovery reads disk, and a subagent's definition is not
	// expected to change mid-session. Each named subagent's SessionAgent
	// is built lazily on first use and cached for the rest of the
	// session, since building one resolves a provider/model and a system
	// prompt -- worth doing once, not on every call.
	discovered := c.discoverModes()
	subagentInstances := csync.NewMap[string, SessionAgent]()

	// One limiter for the whole coordinator, shared with the orchestrate,
	// delegate and debate tools: the point is to bound the sub-agents
	// running across every tool and every concurrent call.
	limiter := c.sharedSubagentLimiter(c.cfg.Config().Options.MaxConcurrentSubAgents)

	return fantasy.NewParallelAgentTool(
		AgentToolName,
		agentToolDescription+describeConfiguredSubagents(discovered),
		func(ctx context.Context, params AgentParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if params.Prompt == "" {
				return fantasy.NewTextErrorResponse("prompt is required"), nil
			}

			sessionID := tools.GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session id missing from context")
			}

			agentMessageID := tools.GetMessageFromContext(ctx)
			if agentMessageID == "" {
				return fantasy.ToolResponse{}, errors.New("agent message id missing from context")
			}
			if refusal := c.prepareSwarmSpawn(ctx, sessionID, &params); refusal != "" {
				return fantasy.NewTextErrorResponse(refusal), nil
			}

			compiled, err := compileResultSchema(params.ResultSchema)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			if compiled != nil && params.Mode != "" && params.Mode != "single" {
				return fantasy.NewTextErrorResponse("result_schema works with single mode only"), nil
			}

			p := agentToolCallParams{
				isolation:    params.Isolation,
				resultSchema: compiled,
				sessionKey:   params.SessionKey,
				availableTools: func() []string {
					if len(available) > 0 {
						return available[0]()
					}
					return nil
				}(),
				route:             subagents.RouteRequest{Prompt: params.Prompt, TaskType: params.TaskType, RequiredTools: params.RequiredTools, Output: params.ExpectedOutput},
				qualityOnly:       params.QualityOnly,
				redTeam:           params.RedTeam,
				workspaceID:       params.WorkspaceID,
				agentCfg:          agentCfg,
				discovered:        c.discoverModes(),
				subagentInstances: subagentInstances,
				defaultAgent:      agent,
				limiter:           limiter,
				sessionID:         sessionID,
				agentMessageID:    agentMessageID,
				toolCallID:        call.ID,
				agentName:         params.AgentName,
				auto:              params.Auto,
				prompt:            params.Prompt,
				modelOverride:     params.modelOverride,
				swarm:             c.isSwarmSession(sessionID),
			}
			if params.RunInBackground {
				if params.Mode != "" && params.Mode != "single" {
					return fantasy.NewTextErrorResponse("run_in_background works with single mode only"), nil
				}
				id, err := sharedBackgroundRuns.startNamed(ctx, sessionID, workerLabel(params), func(bg context.Context) (fantasy.ToolResponse, error) {
					return c.runSwarmWorker(bg, params, p)
				})
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				if c.isSwarmSession(sessionID) {
					sharedBackgroundRuns.setKind(id, swarmWorkerKind(params))
				}
				return fantasy.NewTextResponse(fmt.Sprintf("Started in the background as %s. Carry on with other work; read its answer with %s (id %q), with wait=true when you have nothing else to do.", id, AgentResultToolName, id) + params.escalationNote), nil
			}
			if c.isSwarmSession(sessionID) && (params.Mode == "" || params.Mode == "single") {
				return c.runTrackedSwarmWorker(ctx, sessionID, params, p)
			}
			return c.runSwarmWorker(ctx, params, p)
		},
	), nil
}

// agentToolCallParams holds everything runAgentToolCall needs to resolve
// which agent a call should run on and run it. Splitting this out of the
// tool closure lets a test drive routing decisions (agent_name, auto)
// against an in-memory discovered list and a pre-populated
// subagentInstances cache, without ever resolving a real model or
// making a network call -- the same trick TestRunOrchestratedAgentHappyPath
// uses for orchestrate.
type agentToolCallParams struct {
	isolation         string
	resultSchema      *resultSchema
	sessionKey        string
	availableTools    []string
	route             subagents.RouteRequest
	qualityOnly       bool
	redTeam           bool
	workspaceID       string
	agentCfg          config.Agent
	discovered        []*subagents.Subagent
	subagentInstances *csync.Map[string, SessionAgent]
	defaultAgent      SessionAgent
	limiter           *concurrencyLimiter
	sessionID         string
	agentMessageID    string
	toolCallID        string
	agentName         string
	auto              bool
	prompt            string
	// modelOverride is a model role reference a swarm picked for this run.
	modelOverride string
	// swarm marks a run started by a swarm coordinator.
	swarm bool
}

// buildOpts are the swarm adjustments to how a subagent is built.
func (p agentToolCallParams) buildOpts() subagentBuildOpts {
	return subagentBuildOpts{modelRef: p.modelOverride, swarm: p.swarm, redTeam: p.redTeam}
}

func (c *coordinator) runAgentToolCall(ctx context.Context, p agentToolCallParams) (fantasy.ToolResponse, error) {
	var persistentID string
	var routingReason string
	var routedTo string
	if p.agentName == "" {
		p.route.Prompt = p.prompt
		if len(p.route.Exclude) == 0 {
			p.route.Exclude = []string{subagents.OrchestratorMode}
		}
		available := p.availableTools
		if coder, ok := c.cfg.Config().Agents[config.AgentCoder]; ok && available == nil {
			available = coder.AllowedTools
		}
		hasStructured := p.route.TaskType != "" || len(p.route.RequiredTools) > 0 || p.route.Output != ""
		if p.auto || hasStructured {
			if matched, ok := subagents.Route(p.discovered, p.route, available); ok {
				p.agentName, routingReason = matched.Name, matched.Reason
				routedTo = matched.Name
			} else if hasStructured {
				return fantasy.NewTextErrorResponse("no specialist satisfies the requested task type, tools and output"), nil
			}
		} else if matched, ok := subagents.AutoRoute(p.discovered, p.prompt, available); ok {
			p.agentName, routingReason = matched.Name, matched.Reason
			routedTo = matched.Name
		}
		p.auto = false
	}
	if p.agentName != "" {
		sub, ok := subagents.Find(p.discovered, p.agentName)
		if !ok {
			return fantasy.NewTextErrorResponse("unknown specialist " + p.agentName), nil
		}
		for _, tool := range p.route.RequiredTools {
			coder := c.cfg.Config().Agents[config.AgentCoder]
			allowed := coder.AllowedTools
			if p.availableTools != nil {
				allowed = p.availableTools
			}
			if !sub.SupportsTool(tool) || !slices.Contains(allowed, tool) {
				return fantasy.NewTextErrorResponse("specialist cannot use required tool " + tool), nil
			}
		}
	}
	if p.qualityOnly && p.redTeam {
		return fantasy.NewTextErrorResponse("red_team and quality_only cannot both be true"), nil
	}
	if p.qualityOnly {
		sub, ok := subagents.Find(p.discovered, p.agentName)
		if !ok {
			return fantasy.NewTextErrorResponse("quality checks require a named specialist"), nil
		}
		copy := *sub
		copy.ReadOnly, copy.AllowCommands = true, true
		copy.Instructions += "\n\nThis invocation is an independent quality check. Inspect the actual implementation and run existing checks. Do not create tests, implement repairs, or execute changes requested by a prior handoff. Missing coverage or concrete defects require changes_required; unavailable checks require blocked. Return the requested JSON report with observed evidence."
		if sub.Contract != nil {
			contract := *sub.Contract
			contract.Responsibilities = []string{"Independently inspect the implementation and execute existing checks without implementing changes."}
			contract.Outputs = []string{"quality-report"}
			contract.Completion = []string{"Acceptance criteria inspected, check results observed and no unresolved defects."}
			contract.IndependentReview = false
			copy.Contract = &contract
		}
		if p.workspaceID == "" {
			built, err := c.buildSubagentSessionAgentWith(ctx, p.agentCfg, &copy, p.buildOpts())
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			p.defaultAgent, p.agentName = built, ""
		} else {
			p.discovered = []*subagents.Subagent{&copy}
		}
	}
	if p.redTeam {
		sub, ok := subagents.Find(p.discovered, p.agentName)
		if !ok {
			return fantasy.NewTextErrorResponse("red_team runs require a named specialist"), nil
		}
		copy := *sub
		copy.ReadOnly, copy.AllowCommands = false, true
		copy.Instructions += redTeamWorkerInstructions(c.swarmOptions().RedTeam)
		if p.workspaceID == "" {
			built, err := c.buildSubagentSessionAgentWith(ctx, p.agentCfg, &copy, p.buildOpts())
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			p.defaultAgent, p.agentName = built, ""
		} else {
			p.discovered = []*subagents.Subagent{&copy}
		}
	}
	isolatedID, refused := c.isolateRun(ctx, p)
	if refused != nil {
		return *refused, nil
	}
	if isolatedID != "" {
		p.workspaceID = isolatedID
	}
	if p.sessionKey != "" {
		if len(p.sessionKey) > 128 || p.qualityOnly || p.redTeam || p.agentName == "" || c.engineering == nil {
			return fantasy.NewTextErrorResponse("session_key requires a named specialist, durable storage, at most 128 characters and a non-quality, non-red-team invocation"), nil
		}
		sub, _ := subagents.Find(p.discovered, p.agentName)
		scope := engineering.GetScope(ctx, p.sessionID)
		scope.TaskID = ""
		identity, err := json.Marshal(struct {
			Role      *subagents.Subagent
			Scope     engineering.Scope
			Tools     []string
			Models    map[config.SelectedModelType]config.SelectedModel
			Workspace string
			Roles     map[string]config.SelectedModel
		}{sub, scope, p.availableTools, c.cfg.Config().Models, p.workspaceID, c.cfg.Config().Options.ModelRoles})
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		persistentID = "specialist-" + engineering.Hash(p.sessionID+"\x00"+p.sessionKey+"\x00"+c.cfg.WorkingDir()+"\x00"+string(identity))
	}
	var integrityRoot string
	if p.redTeam && c.cfg != nil {
		integrityRoot = c.cfg.WorkingDir()
	}
	if p.workspaceID != "" {
		scope := engineering.GetScope(ctx, p.sessionID)
		workspace, err := c.engineering.Workspace(ctx, scope.SessionID, p.workspaceID)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if p.redTeam {
			integrityRoot = workspace.Path
		}
		ctx = engineering.WithScope(ctx, scope.SessionID, scope.TaskID)
		ctx = engineering.WithOwnership(ctx, workspace.Path, scope.OwnedPaths)
		sub, ok := subagents.Find(p.discovered, p.agentName)
		if !ok {
			return fantasy.NewTextErrorResponse("isolated agent calls require a named specialist"), nil
		}
		scoped := c.scopedCoordinator(workspace.Path)
		built, err := scoped.buildSubagentSessionAgentWith(ctx, p.agentCfg, sub, p.buildOpts())
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		p.defaultAgent = built
		p.agentName = ""
		p.auto = false
	}
	runAgent := p.defaultAgent
	sessionTitle := "New Agent Session"

	switch {
	case p.agentName != "":
		resolved, err := c.resolveSubagentWith(ctx, p.agentCfg, p.discovered, p.subagentInstances, p.agentName, p.buildOpts())
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		runAgent = resolved
		sessionTitle = p.agentName + " agent session"
	}

	if err := p.limiter.acquire(ctx); err != nil {
		return fantasy.ToolResponse{}, err
	}
	defer p.limiter.release()
	if persistentID != "" {
		binding, err := json.Marshal(runAgent.Model().ModelCfg)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		persistentID = "specialist-" + engineering.Hash(persistentID+string(binding))
	}
	if c.engineering != nil && engineering.GetScope(ctx, p.sessionID).TaskID == "" {
		cfg := c.cfg
		scope := engineering.GetScope(ctx, p.sessionID)
		if scope.WriteRoot != "" {
			cfg = cfg.Scoped(scope.WriteRoot)
		}
		paths := scope.OwnedPaths
		if len(paths) == 0 {
			paths = []string{"."}
		}
		packet, err := prepareTaskContext(ctx, cfg, c.engineering, session.Todo{Content: p.prompt, OwnedPaths: paths}, codegraph.CodeGraph{})
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		contextText, err := renderTaskContext(ctx, packet)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		p.prompt += contextText
	}

	// The delegate sees what the whole task is for, not the owner's instructions.
	p.prompt += workplan.Brief(c.cfg.WorkingDir())

	ownTimeout := 0
	if p.agentName != "" {
		if named, ok := subagents.Find(p.discovered, p.agentName); ok {
			ownTimeout = named.TimeoutSeconds
		}
	}
	var preRedSnapshot *productSnapshot
	var redStarted time.Time
	if p.redTeam && integrityRoot != "" {
		redStarted = time.Now()
		if snap, snapErr := snapshotProductCode(ctx, integrityRoot); snapErr == nil {
			preRedSnapshot = snap
		}
	}
	resp, err := c.runSubAgent(ctx, subAgentParams{
		PersistentSessionID: persistentID,
		Agent:               runAgent,
		SessionID:           p.sessionID,
		AgentMessageID:      p.agentMessageID,
		ToolCallID:          p.toolCallID,
		Prompt:              p.prompt,
		SessionTitle:        sessionTitle,
		TimeoutSeconds:      ownTimeout,
		ResultSchema:        p.resultSchema,
		BoardName:           p.agentName,
	})
	if err == nil && preRedSnapshot != nil {
		if diff, diffErr := preRedSnapshot.diff(context.WithoutCancel(ctx)); diffErr == nil && !diff.Empty() {
			var excludeID string
			if bg := backgroundRunFrom(ctx); bg != nil {
				excludeID = bg.id
			}
			attributable := !sharedBackgroundRuns.hasConcurrentNonRedWorker(p.sessionID, excludeID, redStarted, time.Now())
			resp.Content += formatRedTeamIntegrityViolation(diff, attributable)
		}
	}
	if err == nil && isolatedID != "" && !resp.IsError {
		resp.Content += c.isolatedFooter(ctx, p.sessionID, isolatedID)
	}
	if err == nil && !resp.IsError && resp.Content != "" {
		wd := ""
		if c.cfg != nil {
			wd = c.cfg.WorkingDir()
		}
		resp.Content = distillSubagentReport(wd, p.agentName, resp.Content)
	}
	if err != nil || routedTo == "" {
		return resp, err
	}
	var meta AgentResponseMetadata
	if resp.Metadata != "" {
		_ = json.Unmarshal([]byte(resp.Metadata), &meta)
	}
	meta.RoutedTo, meta.RoutingReason = routedTo, routingReason
	return fantasy.WithResponseMetadata(resp, meta), nil
}

// resolveSubagent returns the cached SessionAgent for a named subagent,
// building and caching it on first use. Unlike buildAgent (used for the
// generic task agent at session startup, where hiding latency behind
// readyWg goroutines is worth the complexity), this builds synchronously:
// it only runs the first time a given subagent is actually invoked in a
// session, not on every session's startup.
func (c *coordinator) resolveSubagent(
	ctx context.Context,
	taskCfg config.Agent,
	discovered []*subagents.Subagent,
	cache *csync.Map[string, SessionAgent],
	name string,
) (SessionAgent, error) {
	return c.resolveSubagentWith(ctx, taskCfg, discovered, cache, name, subagentBuildOpts{})
}

// resolveSubagentWith is resolveSubagent with swarm build options. An agent
// built on an overriding model is cached under its own key, so it never
// replaces or reuses an instance built on another model.
func (c *coordinator) resolveSubagentWith(
	ctx context.Context,
	taskCfg config.Agent,
	discovered []*subagents.Subagent,
	cache *csync.Map[string, SessionAgent],
	name string,
	opts subagentBuildOpts,
) (SessionAgent, error) {
	key := subagentCacheKey(name, opts.modelRef)
	if cached, ok := cache.Get(key); ok {
		return cached, nil
	}

	sub, ok := subagents.Find(discovered, name)
	if !ok {
		return nil, fmt.Errorf("no subagent named %q is configured; see the list of configured subagents at the end of this tool's description", name)
	}

	built, err := c.buildSubagentSessionAgentWith(ctx, taskCfg, sub, opts)
	if err != nil {
		return nil, err
	}
	cache.Set(key, built)
	return built, nil
}

// buildSubagentSessionAgent builds a dedicated SessionAgent for a named
// subagent: the same tools and defaults as the generic task agent, but with
// the subagent's instructions appended to the system prompt and, if the
// subagent names a model role, running on that model instead of the
// session's primary one.
func (c *coordinator) buildSubagentSessionAgent(ctx context.Context, taskCfg config.Agent, sub *subagents.Subagent) (SessionAgent, error) {
	return c.buildSubagentSessionAgentWith(ctx, taskCfg, sub, subagentBuildOpts{})
}

// subagentNeedsVision reports whether a subagent inspects rendered images or
// screenshots and should therefore run on a vision-capable model when the
// parent session's model is text-only.
func subagentNeedsVision(sub *subagents.Subagent) bool {
	if sub == nil {
		return false
	}
	if strings.EqualFold(sub.Name, "visual-qa") {
		return true
	}
	if sub.Contract == nil {
		return false
	}
	for _, t := range sub.Contract.TaskTypes {
		if strings.EqualFold(t, "visual-qa") || strings.EqualFold(t, "visual-quality") {
			return true
		}
	}
	return false
}

// selectVisionModelForSubagent keeps current when it already supports images.
// Otherwise it searches fallbacks, small/smallFallbacks, recent models, and
// finally available configured providers in deterministic sorted order.
func (c *coordinator) selectVisionModelForSubagent(ctx context.Context, current Model, fallbacks []Model, small Model, smallFallbacks []Model) (Model, []Model, bool) {
	if current.CatwalkCfg.SupportsImages {
		return current, fallbacks, false
	}
	for _, candidate := range fallbacks {
		if candidate.CatwalkCfg.SupportsImages {
			return candidate, c.withPlanFallbacks(ctx, candidate, nil, true), true
		}
	}
	if small.CatwalkCfg.SupportsImages {
		return small, c.withPlanFallbacks(ctx, small, nil, true), true
	}
	for _, candidate := range smallFallbacks {
		if candidate.CatwalkCfg.SupportsImages {
			return candidate, c.withPlanFallbacks(ctx, candidate, nil, true), true
		}
	}
	if c.cfg == nil {
		return current, fallbacks, false
	}
	cfg := c.cfg.Config()
	if cfg == nil {
		return current, fallbacks, false
	}

	tryResolve := func(sel config.SelectedModel) (Model, []Model, bool) {
		if sel.Provider == "" || sel.Model == "" {
			return Model{}, nil, false
		}
		if !cfg.IsModelAvailable(sel.Provider, sel.Model) {
			return Model{}, nil, false
		}
		meta := cfg.GetModel(sel.Provider, sel.Model)
		if meta == nil || !meta.SupportsImages {
			return Model{}, nil, false
		}
		resolved, err := c.resolveModel(ctx, sel, true)
		if err != nil || !resolved.CatwalkCfg.SupportsImages {
			return Model{}, nil, false
		}
		return resolved, c.withPlanFallbacks(ctx, resolved, nil, true), true
	}

	for _, key := range []config.SelectedModelType{config.SelectedModelTypeLarge, config.SelectedModelTypeSmall} {
		for _, sel := range cfg.RecentModels[key] {
			if m, fb, ok := tryResolve(sel); ok {
				return m, fb, true
			}
		}
	}

	if cfg.Providers != nil {
		var providerIDs []string
		for id := range cfg.Providers.Seq2() {
			providerIDs = append(providerIDs, id)
		}
		slices.Sort(providerIDs)
		for _, providerID := range providerIDs {
			p, ok := cfg.Providers.Get(providerID)
			if !ok || p.Disable {
				continue
			}
			var modelIDs []string
			for _, m := range p.Models {
				if m.SupportsImages {
					modelIDs = append(modelIDs, m.ID)
				}
			}
			slices.Sort(modelIDs)
			for _, modelID := range modelIDs {
				if m, fb, ok := tryResolve(config.SelectedModel{Provider: providerID, Model: modelID}); ok {
					return m, fb, true
				}
			}
		}
	}
	return current, fallbacks, false
}

// buildSubagentSessionAgentWith is buildSubagentSessionAgent with swarm
// options: a model role reference that overrides the subagent's own model,
// and the swarm's inheritance of the coordinator's model.
func (c *coordinator) buildSubagentSessionAgentWith(ctx context.Context, taskCfg config.Agent, sub *subagents.Subagent, opts subagentBuildOpts) (SessionAgent, error) {
	large, small, largeFallbacks, smallFallbacks, err := c.buildAgentModels(ctx, true)
	if err != nil {
		return nil, err
	}

	if sub.Model == "" && opts.modelRef == "" {
		// Without an explicit model, a role named after the subagent
		// ("reviewer", "explorer") routes it, so assigning a model to a
		// kind of work needs no edit to every subagent definition.
		if routed, ok := c.roleModelFor(ctx, sub.Name); ok {
			large, largeFallbacks = routed, c.withPlanFallbacks(ctx, routed, nil, true)
		}
	}
	if sub.Model != "" {
		modelCfg, ok := c.cfg.Config().ResolveRole(sub.Model)
		measured, enabled, selectionErr := c.cfg.ResolveMeasuredRole(sub.Model)
		if selectionErr != nil {
			return nil, fmt.Errorf("subagent %q measured model selection: %w", sub.Name, selectionErr)
		}
		if enabled {
			modelCfg, ok = measured, true
		}
		if !ok && sub.FallbackModel != "" {
			// Cheap work runs on the cheap model until the user routes it.
			modelCfg, ok = c.cfg.Config().ResolveRole(sub.FallbackModel)
		}
		// A role model that exists but cannot serve (plan/billing
		// exhausted, no credential) falls back to the session's own
		// model instead of erroring the turn. A role that does not
		// exist at all keeps the hard error below: that is a broken
		// explicit assignment, not an exhausted plan.
		if ok && c.cfg.Config().ModelExists(modelCfg.Provider, modelCfg.Model) &&
			!c.cfg.Config().IsModelAvailable(modelCfg.Provider, modelCfg.Model) {
			slog.Warn("Subagent model role is unavailable; staying on the session's own model",
				"subagent", sub.Name, "role", sub.Model, "provider", modelCfg.Provider, "model", modelCfg.Model)
			ok = false
		}
		// An orchestrator's workers run on the session's model when their
		// role has none: the team would otherwise fail on every specialist
		// the user has not routed yet.
		if !ok && !sub.InheritModel && !c.orchestrating() && !opts.swarm {
			return nil, fmt.Errorf(
				"subagent %q needs the %q model role assigned before it can run; call atlas_config with action \"set_role\" and role %q to assign it a provider and model",
				sub.Name, sub.Model, config.StripRoleReference(sub.Model))
		}
		if ok {
			large, err = c.resolveModel(ctx, modelCfg, true)
			if err != nil {
				return nil, fmt.Errorf("subagent %q: resolving model role %q: %w", sub.Name, sub.Model, err)
			}
			// The role override's own fallback chain, if any, is not modeled
			// here: Options.ModelFallbacks is keyed by "large"/"small", not by
			// custom role name, so there is nothing to look up for it yet.
			// The provider's own plan fallbacks still back it up.
			largeFallbacks = c.withPlanFallbacks(ctx, large, nil, true)
		}
	}

	if opts.modelRef != "" {
		// A swarm's chosen model wins over the subagent's own.
		modelCfg, ok := c.cfg.Config().ResolveRole(opts.modelRef)
		if !ok {
			return nil, fmt.Errorf("subagent %q: swarm model %q is not a configured model role", sub.Name, opts.modelRef)
		}
		large, err = c.resolveModel(ctx, modelCfg, true)
		if err != nil {
			return nil, fmt.Errorf("subagent %q: resolving swarm model %q: %w", sub.Name, opts.modelRef, err)
		}
		largeFallbacks = c.withPlanFallbacks(ctx, large, nil, true)
	}

	if subagentNeedsVision(sub) && !large.CatwalkCfg.SupportsImages {
		if visionModel, visionFallbacks, ok := c.selectVisionModelForSubagent(ctx, large, largeFallbacks, small, smallFallbacks); ok {
			large, largeFallbacks = visionModel, visionFallbacks
			slog.Info("Selected vision-capable model for visual-qa subagent",
				"subagent", sub.Name, "provider", large.ModelCfg.Provider, "model", large.ModelCfg.Model)
		}
	}

	taskSystemPrompt, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	roleCtx := prompt.WithRoleSkills(prompt.WithProtocols(ctx, prompt.SelectProtocols("", sub.Name)), sub.PreferredSkills)
	systemPrompt, err := taskSystemPrompt.Build(roleCtx, large.Model.Provider(), large.Model.Model(), c.cfg)
	if err != nil {
		return nil, err
	}
	if sub.Instructions != "" {
		systemPrompt += "\n\n<subagent name=\"" + sub.Name + "\">\n" + sub.Instructions + "\n</subagent>"
	}
	systemPrompt += sub.RolePrompt()
	// Sage mode propagates to delegated work: the parent session's active
	// personas are inherited and the task text may add more.
	parentSessionID := sessionIDFromContext(ctx)
	if envelope := c.sageEnvelopeForWork(parentSessionID, sub.Name+"\n"+sub.Instructions+"\n"+sub.Description); envelope != "" {
		systemPrompt += "\n\n" + envelope
	}

	subCfg := taskCfg
	if coderCfg, ok := c.cfg.Config().Agents[config.AgentCoder]; ok {
		subCfg.AllowedTools = subagentAllowedTools(sub, coderCfg.AllowedTools)
	}
	// Let a configured subagent reach MCP tools too, same as the primary
	// coding agent (taskCfg has AllowedMCP: map[string][]string{}, which
	// means none) -- a subagent is meant to actually do the work it was
	// defined for, not just search.
	subCfg.AllowedMCP = nil
	if sub.ReadOnly || opts.redTeam {
		subCfg.AllowedMCP = map[string][]string{}
	}
	if len(sub.MCP) > 0 && !opts.redTeam {
		// A listed server gives all of its tools, and only listed servers are used.
		subCfg.AllowedMCP = make(map[string][]string, len(sub.MCP))
		for _, name := range sub.MCP {
			subCfg.AllowedMCP[strings.TrimSpace(name)] = nil
		}
	}
	agentTools, err := c.buildTools(ctx, subCfg, true)
	if err != nil {
		return nil, err
	}
	if opts.redTeam {
		agentTools = wrapRedTeamTools(agentTools, c.cfg.WorkingDir())
	}

	largeProviderCfg, _ := c.cfg.Config().Providers.Get(large.ModelCfg.Provider)
	return NewSessionAgent(SessionAgentOptions{
		WorkingDir:           c.cfg.WorkingDir(),
		DomainGuide:          c.domainGuide,
		Engineering:          c.engineering,
		TaskContextConfig:    c.cfg,
		ReadOnlyExecution:    sub.ReadOnly,
		LargeModel:           large,
		LargeModelFallbacks:  largeFallbacks,
		FallbackCooldown:     time.Duration(c.cfg.Config().Options.FallbackCooldown) * time.Second,
		SmallModel:           small,
		SmallModelFallbacks:  smallFallbacks,
		SystemPromptPrefix:   largeProviderCfg.SystemPromptPrefix,
		SystemPrompt:         systemPrompt,
		IsSubAgent:           true,
		SageReasoning:        func(string) bool { return c.sageReasoningActive(parentSessionID) },
		DisableAutoSummarize: c.cfg.Config().Options.DisableAutoSummarize,
		AutoSummarizeAt:      c.cfg.Config().Options.AutoSummarizeAt,
		MaxProviderRetries:   c.cfg.Config().Options.MaxProviderRetries,
		MaxSessionCost:       c.cfg.Config().Options.MaxSessionCost,
		MaxStepsPerTurn:      subagentStepCap(c.cfg.Config().Options.MaxStepsPerTurn, sub.MaxSteps),
		PromptHooks:          c.hookRunner(hooks.EventUserPromptSubmit),
		StopHooks:            c.hookRunner(hooks.EventSubagentStop),
		OnProviderExhausted:  c.credentials.Advance,
		IsYolo:               c.permissions.SkipRequests(),
		Permissions:          c.permissions,
		Sessions:             c.sessions,
		Messages:             c.messages,
		Tools:                agentTools,
		Notify:               c.notify,
		RunComplete:          c.runComplete,
	}), nil
}
