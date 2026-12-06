package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/prompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/dots"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/hooks"
)

//go:embed templates/ghost_users_tool.md
var ghostUsersToolDescription string

// GhostUsersToolName is the tool name registered on the coder agent when the
// browser tool is available.
const GhostUsersToolName = "ghost_users"

const (
	ghostUsersDefaultMaxSteps    = 40
	ghostUsersMinSteps           = 5
	ghostUsersMaxSteps           = 100
	ghostUsersDefaultConcurrency = 4
)

// ghostPersonaReadOnlyTools is the explicit allowlist of non-browser
// read-only workspace tools a ghost persona sub-agent may receive. Write,
// edit, shell, download, and sub-agent spawning tools are never included.
var ghostPersonaReadOnlyTools = []string{
	"view",
	"glob",
	"grep",
	"ls",
	"inspect_file",
	"image_compare",
	"lsp_symbols",
	"lsp_definition",
	"lsp_references",
	"git_status",
	"git_diff",
	"git_log",
}

// GhostUsersParams is the input schema for the ghost_users tool.
type GhostUsersParams struct {
	URL                string         `json:"url" description:"Target application URL to test (http://, https://, or file://). Must be a URL named by the user or a localhost/127.0.0.1/file URL."`
	Personas           []string       `json:"personas,omitempty" description:"Persona names to run (novice, impatient, keyboard_only, screen_reader, mobile, adversarial, or \"custom: <description>\"). Defaults to [novice, impatient, keyboard_only, mobile]."`
	Goals              []string       `json:"goals,omitempty" description:"Optional user goals to attempt (e.g. \"sign up\", \"find pricing\"). When omitted, each persona explores the main flows."`
	MaxStepsPerPersona int            `json:"max_steps_per_persona,omitempty" description:"Maximum tool/model steps per persona sub-agent (default 40, range 5-100)."`
	Viewport           *GhostViewport `json:"viewport,omitempty" description:"Optional viewport override applied to all personas instead of their default device profile."`
	Background         bool           `json:"background,omitempty" description:"Run in the background and return a run ID immediately; check status, wait for completion, or cancel via agent_result."`
}

// GhostUsersResponseMetadata accompanies the tool's compact summary response.
type GhostUsersResponseMetadata struct {
	RunID          string   `json:"run_id"`
	URL            string   `json:"url"`
	Personas       []string `json:"personas"`
	ReportMarkdown string   `json:"report_markdown"`
	ReportJSON     string   `json:"report_json"`
	TotalFindings  int      `json:"total_findings"`
}

// ghostUsersValidated holds normalized, validated parameters for a run.
type ghostUsersValidated struct {
	URL      string
	Personas []GhostPersona
	Goals    []string
	MaxSteps int
}

// validateGhostUsersURL ensures only http, https, or file URLs are accepted.
func validateGhostUsersURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("url is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid url %q: %w", trimmed, err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
		if strings.TrimSpace(parsed.Host) == "" {
			return "", fmt.Errorf("url %q must include a host", trimmed)
		}
		return trimmed, nil
	case "file":
		if strings.TrimSpace(parsed.Path) == "" {
			return "", fmt.Errorf("file url %q must include a path", trimmed)
		}
		return trimmed, nil
	default:
		if scheme == "" {
			return "", fmt.Errorf("url %q must include a scheme (http://, https://, or file://)", trimmed)
		}
		return "", fmt.Errorf("unsupported url scheme %q; only http, https, and file URLs are allowed", scheme)
	}
}

// validateGhostUsersParams validates all ghost_users tool arguments.
func validateGhostUsersParams(params GhostUsersParams) (ghostUsersValidated, error) {
	targetURL, err := validateGhostUsersURL(params.URL)
	if err != nil {
		return ghostUsersValidated{}, err
	}

	maxSteps := params.MaxStepsPerPersona
	if maxSteps == 0 {
		maxSteps = ghostUsersDefaultMaxSteps
	} else if maxSteps < ghostUsersMinSteps || maxSteps > ghostUsersMaxSteps {
		return ghostUsersValidated{}, fmt.Errorf("max_steps_per_persona %d is out of range (%d-%d)", maxSteps, ghostUsersMinSteps, ghostUsersMaxSteps)
	}

	personas, err := ResolveGhostPersonas(params.Personas, params.Viewport)
	if err != nil {
		return ghostUsersValidated{}, err
	}

	goals := make([]string, 0, len(params.Goals))
	for _, g := range params.Goals {
		if trimmed := strings.TrimSpace(g); trimmed != "" {
			goals = append(goals, trimmed)
		}
	}

	return ghostUsersValidated{
		URL:      targetURL,
		Personas: personas,
		Goals:    goals,
		MaxSteps: maxSteps,
	}, nil
}

// ghostPersonaAllowedTools computes the strict tool allowlist for a ghost
// persona sub-agent: the browser tool plus read-only workspace tools that
// are also allowed on the parent coder agent.
func ghostPersonaAllowedTools(coderAllowed []string) []string {
	out := make([]string, 0, len(ghostPersonaReadOnlyTools)+1)
	if slices.Contains(coderAllowed, tools.BrowserToolName) {
		out = append(out, tools.BrowserToolName)
	}
	for _, name := range ghostPersonaReadOnlyTools {
		if slices.Contains(coderAllowed, name) {
			out = append(out, name)
		}
	}
	return out
}

// ghostScreenshotRecorder captures PNG images returned by a persona's
// browser tool and persists them under <workdir>/.atlas/ghost-users/<run-id>/<persona>/.
type ghostScreenshotRecorder struct {
	workDir    string
	runDir     string
	personaDir string
	seq        atomic.Int32
	mu         sync.Mutex
	paths      []string
}

func newGhostScreenshotRecorder(workDir, runDir, personaDir string) *ghostScreenshotRecorder {
	return &ghostScreenshotRecorder{
		workDir:    workDir,
		runDir:     runDir,
		personaDir: personaDir,
	}
}

func (r *ghostScreenshotRecorder) Save(data []byte, mediaType string) (workRel string, err error) {
	if len(data) == 0 {
		return "", nil
	}
	if err := os.MkdirAll(r.personaDir, 0o755); err != nil {
		return "", fmt.Errorf("creating persona screenshot directory: %w", err)
	}
	ext := ".png"
	if strings.Contains(strings.ToLower(mediaType), "jpeg") || strings.Contains(strings.ToLower(mediaType), "jpg") {
		ext = ".jpg"
	}
	n := r.seq.Add(1)
	fullPath := filepath.Join(r.personaDir, fmt.Sprintf("shot-%03d%s", n, ext))
	if err := os.WriteFile(fullPath, data, 0o644); err != nil {
		return "", fmt.Errorf("writing screenshot %s: %w", fullPath, err)
	}
	runRel := relativeScreenshotPath(r.workDir, r.runDir, fullPath)
	r.mu.Lock()
	if runRel != "" {
		r.paths = append(r.paths, runRel)
	}
	r.mu.Unlock()

	if rel, err := filepath.Rel(r.workDir, fullPath); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel), nil
	}
	return filepath.ToSlash(fullPath), nil
}

func (r *ghostScreenshotRecorder) Paths() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.paths)
}

// ghostBrowserCaptureTool wraps a persona sub-agent's browser tool so that
// every image response (screenshot / capture_region) is persisted to the
// persona's evidence folder and its path is surfaced back to the persona.
type ghostBrowserCaptureTool struct {
	fantasy.AgentTool
	recorder *ghostScreenshotRecorder
}

func (t *ghostBrowserCaptureTool) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	resp, err := t.AgentTool.Run(ctx, call)
	if err != nil || resp.IsError || t.recorder == nil {
		return resp, err
	}
	if resp.Type == "image" && len(resp.Data) > 0 {
		if savedPath, saveErr := t.recorder.Save(resp.Data, resp.MediaType); saveErr == nil && savedPath != "" {
			if strings.TrimSpace(resp.Content) != "" {
				resp.Content += "\n"
			}
			resp.Content += "Saved screenshot: " + savedPath
		}
	}
	return resp, nil
}

func wrapGhostPersonaTools(agentTools []fantasy.AgentTool, recorder *ghostScreenshotRecorder) []fantasy.AgentTool {
	if recorder == nil {
		return agentTools
	}
	wrapped := make([]fantasy.AgentTool, len(agentTools))
	for i, tool := range agentTools {
		if tool.Info().Name == tools.BrowserToolName {
			wrapped[i] = &ghostBrowserCaptureTool{AgentTool: tool, recorder: recorder}
			continue
		}
		wrapped[i] = tool
	}
	return wrapped
}

// buildGhostPersonaPrompt constructs the task prompt for a single persona
// sub-agent, including viewport setup, goals, screenshot instructions, and
// strict safety guardrails.
func buildGhostPersonaPrompt(persona GhostPersona, targetURL string, goals []string, screenshotDirRel string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are running a UX evaluation session as persona %q (%s).\n\n", persona.ID, persona.Name)
	fmt.Fprintf(&b, "Target URL: %s\n", targetURL)
	fmt.Fprintf(&b, "Viewport profile: %dx%d (mobile=%v, device_scale_factor=%.1f)\n",
		persona.Viewport.Width, persona.Viewport.Height, persona.Viewport.Mobile, persona.Viewport.DeviceScaleFactor)
	fmt.Fprintf(&b, "Screenshot folder: %s\n\n", screenshotDirRel)

	b.WriteString("## Persona Behavior\n")
	b.WriteString(persona.Instructions)
	b.WriteString("\n\n")

	b.WriteString("## Goals\n")
	if len(goals) > 0 {
		for i, g := range goals {
			fmt.Fprintf(&b, "%d. %s\n", i+1, g)
		}
	} else {
		b.WriteString("No specific goals were provided. Explore the application's primary user flows: landing experience, navigation, forms/interactions, key CTAs, and error/empty states.\n")
	}

	b.WriteString("\n## Execution & Evidence Instructions\n")
	fmt.Fprintf(&b, "1. First, set the browser viewport via `browser` action `cdp` with `cdp_method: \"Emulation.setDeviceMetricsOverride\"` and `cdp_params: {\"width\": %d, \"height\": %d, \"deviceScaleFactor\": %.1f, \"mobile\": %v}` (if CDP emulation is unsupported on the driver, note it and continue).\n",
		persona.Viewport.Width, persona.Viewport.Height, persona.Viewport.DeviceScaleFactor, persona.Viewport.Mobile)
	fmt.Fprintf(&b, "2. Navigate to %s and test the app strictly in character.\n", targetURL)
	b.WriteString("3. Whenever you discover a UX bug, call `browser` with `action: \"screenshot\"` (use `annotate: false` for clean visual evidence). The tool automatically saves the PNG into your screenshot folder and prints `Saved screenshot: <path>` — copy that exact path into `findings[].screenshot`.\n")
	b.WriteString("4. Check `browser` action `console` for runtime errors when something behaves unexpectedly.\n")
	b.WriteString("5. When finished, close your browser session with `browser` action `close`.\n\n")

	b.WriteString("## Mandatory Safety Rules\n")
	b.WriteString("- NEVER enter real credentials, API keys, personal data, or real payment/card details. Use obvious synthetic test data only (e.g., `ghost.tester@example.com`, `Ghost Tester`, `TestPass123!`).\n")
	b.WriteString("- STOP immediately before any real payment, purchase, account deletion, outbound email/message, or other irreversible action; record what you observed up to that point instead.\n")
	b.WriteString("- Stay within the target application and its direct flows; do not browse unrelated external websites.\n")
	return b.String()
}

// ghostPersonaRunRequest carries everything needed to execute one persona.
type ghostPersonaRunRequest struct {
	Persona      GhostPersona
	TargetURL    string
	Goals        []string
	MaxSteps     int
	RunID        string
	RunDir       string
	PersonaDir   string
	SessionID    string
	MessageID    string
	ToolCallID   string
	ResultSchema *resultSchema
	Prompt       string
}

// ghostPersonaRunResult is the outcome of one persona's execution.
type ghostPersonaRunResult struct {
	Output      GhostPersonaOutput
	Screenshots []string
	Cancelled   bool
	Err         error
}

// ghostPersonaRunner is the injectable execution seam used by ghost_users.
// Production wires it to coordinator.runGhostPersonaSubAgent; unit tests
// inject a deterministic fake runner.
type ghostPersonaRunner func(ctx context.Context, req ghostPersonaRunRequest) ghostPersonaRunResult

type ghostUsersToolDeps struct {
	workDir string
	limiter *concurrencyLimiter
	runs    *backgroundRuns
	now     func() time.Time
	runner  ghostPersonaRunner
}

// ghostUsersTool builds the ghost_users AgentTool for the coder agent.
func (c *coordinator) ghostUsersTool(ctx context.Context) (fantasy.AgentTool, error) {
	taskCfg, ok := c.cfg.Config().Agents[config.AgentTask]
	if !ok {
		return nil, errors.New("task agent not configured")
	}
	var opts *config.Options
	if opts = c.cfg.Config().Options; opts == nil {
		opts = &config.Options{}
	}
	limiter := c.sharedSubagentLimiter(opts.MaxConcurrentSubAgents)
	deps := ghostUsersToolDeps{
		workDir: c.cfg.WorkingDir(),
		limiter: limiter,
		runs:    sharedBackgroundRuns,
		now:     time.Now,
		runner: func(runCtx context.Context, req ghostPersonaRunRequest) ghostPersonaRunResult {
			return c.runGhostPersonaSubAgent(runCtx, taskCfg, limiter, sharedBackgroundRuns, req)
		},
	}
	return newGhostUsersTool(deps)
}

// newGhostUsersTool constructs the ghost_users tool from explicit
// dependencies so tests can drive the full tool lifecycle without a real
// browser or LLM.
func newGhostUsersTool(deps ghostUsersToolDeps) (fantasy.AgentTool, error) {
	compiledSchema, err := compileResultSchema(ghostPersonaResultSchema())
	if err != nil {
		return nil, fmt.Errorf("compiling ghost_users result schema: %w", err)
	}
	if deps.now == nil {
		deps.now = time.Now
	}
	if deps.runs == nil {
		deps.runs = sharedBackgroundRuns
	}
	if deps.limiter == nil {
		deps.limiter = newConcurrencyLimiter(ghostUsersDefaultConcurrency)
	}

	return fantasy.NewAgentTool(
		GhostUsersToolName,
		ghostUsersToolDescription,
		func(ctx context.Context, params GhostUsersParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			validated, err := validateGhostUsersParams(params)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			sessionID := tools.GetSessionFromContext(ctx)
			if sessionID == "" {
				return fantasy.ToolResponse{}, errors.New("session id missing from context")
			}
			agentMessageID := tools.GetMessageFromContext(ctx)
			if agentMessageID == "" {
				return fantasy.ToolResponse{}, errors.New("agent message id missing from context")
			}

			exec := func(runCtx context.Context) (fantasy.ToolResponse, error) {
				return executeGhostUsersRun(runCtx, deps, compiledSchema, validated, sessionID, agentMessageID, call.ID)
			}

			if params.Background {
				label := fmt.Sprintf("ghost_users: %s (%d personas)", validated.URL, len(validated.Personas))
				id, err := deps.runs.startNamed(ctx, sessionID, label, exec)
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return fantasy.NewTextResponse(fmt.Sprintf(
					"Started ghost_users in the background as %s (%d personas against %s). Check status, wait for the report, or cancel with %s (id %q).",
					id, len(validated.Personas), validated.URL, AgentResultToolName, id,
				)), nil
			}

			return exec(ctx)
		},
	), nil
}

func executeGhostUsersRun(
	ctx context.Context,
	deps ghostUsersToolDeps,
	compiledSchema *resultSchema,
	validated ghostUsersValidated,
	sessionID, messageID, toolCallID string,
) (fantasy.ToolResponse, error) {
	startedAt := deps.now().UTC()
	runID := newGhostRunID(startedAt)
	runDir, err := ghostRunDir(deps.workDir, runID)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to create run directory: %v", err)), nil
	}

	results := make([]ghostPersonaRunResult, len(validated.Personas))
	var wg sync.WaitGroup

	for i, persona := range validated.Personas {
		personaDir, dirErr := ghostPersonaDir(runDir, persona.ID)
		if dirErr != nil {
			results[i] = ghostPersonaRunResult{Err: dirErr}
			continue
		}
		if err := os.MkdirAll(personaDir, 0o755); err != nil {
			results[i] = ghostPersonaRunResult{Err: fmt.Errorf("creating persona directory: %w", err)}
			continue
		}
		shotDirRel := filepath.ToSlash(filepath.Join(".atlas", "ghost-users", runID, persona.ID))
		req := ghostPersonaRunRequest{
			Persona:      persona,
			TargetURL:    validated.URL,
			Goals:        validated.Goals,
			MaxSteps:     validated.MaxSteps,
			RunID:        runID,
			RunDir:       runDir,
			PersonaDir:   personaDir,
			SessionID:    sessionID,
			MessageID:    messageID,
			ToolCallID:   fmt.Sprintf("%s-ghost-%s", toolCallID, persona.ID),
			ResultSchema: compiledSchema,
			Prompt:       buildGhostPersonaPrompt(persona, validated.URL, validated.Goals, shotDirRel),
		}

		wg.Add(1)
		go func(idx int, r ghostPersonaRunRequest) {
			defer wg.Done()
			if err := deps.limiter.acquire(ctx); err != nil {
				results[idx] = ghostPersonaRunResult{
					Cancelled: errors.Is(err, context.Canceled),
					Err:       err,
				}
				return
			}
			defer deps.limiter.release()
			results[idx] = deps.runner(ctx, r)
		}(i, req)
	}
	wg.Wait()

	finishedAt := deps.now().UTC()
	personaReports := make([]GhostPersonaReport, len(validated.Personas))
	rawFindings := make([]GhostFinding, 0)
	personaNames := make([]string, len(validated.Personas))

	for i, persona := range validated.Personas {
		personaNames[i] = persona.ID
		res := results[i]
		rep := GhostPersonaReport{
			ID:             persona.ID,
			Name:           persona.Name,
			Viewport:       persona.Viewport,
			Status:         "completed",
			GoalsCompleted: res.Output.GoalsCompleted,
			GoalsFailed:    res.Output.GoalsFailed,
			Summary:        res.Output.Summary,
			Screenshots:    res.Screenshots,
		}
		if rep.GoalsCompleted == nil {
			rep.GoalsCompleted = []string{}
		}
		if rep.GoalsFailed == nil {
			rep.GoalsFailed = []string{}
		}
		if res.Err != nil {
			if res.Cancelled || errors.Is(res.Err, context.Canceled) {
				rep.Status = "cancelled"
			} else {
				rep.Status = "failed"
			}
			rep.Error = res.Err.Error()
		} else {
			rep.FindingCount = len(res.Output.Findings)
			for _, f := range res.Output.Findings {
				if strings.TrimSpace(f.Persona) == "" {
					f.Persona = persona.ID
				}
				if strings.TrimSpace(f.URL) == "" {
					f.URL = validated.URL
				}
				rawFindings = append(rawFindings, f)
			}
		}
		personaReports[i] = rep
	}

	mergedFindings := aggregateGhostFindings(deps.workDir, runDir, rawFindings)
	report := GhostReport{
		RunID:      runID,
		URL:        validated.URL,
		StartedAt:  startedAt.Format(time.RFC3339),
		FinishedAt: finishedAt.Format(time.RFC3339),
		Goals:      validated.Goals,
		Summary:    buildGhostReportSummary(len(rawFindings), mergedFindings),
		Personas:   personaReports,
		Findings:   mergedFindings,
	}

	mdPath, jsonPath, err := writeGhostReports(runDir, report)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	relOrAbs := func(p string) string {
		if rel, rErr := filepath.Rel(deps.workDir, p); rErr == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(p)
	}
	summaryText := formatGhostToolResponse(deps.workDir, report, mdPath, jsonPath)
	meta := GhostUsersResponseMetadata{
		RunID:          runID,
		URL:            validated.URL,
		Personas:       personaNames,
		ReportMarkdown: relOrAbs(mdPath),
		ReportJSON:     relOrAbs(jsonPath),
		TotalFindings:  report.Summary.TotalFindings,
	}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(summaryText), meta), nil
}

// runGhostPersonaSubAgent builds an isolated, read-only+browser SessionAgent
// for one persona, tracks it in the shared background runs registry, and
// executes it with the enforced JSON result schema.
func (c *coordinator) runGhostPersonaSubAgent(
	ctx context.Context,
	taskCfg config.Agent,
	_ *concurrencyLimiter,
	runs *backgroundRuns,
	req ghostPersonaRunRequest,
) ghostPersonaRunResult {
	recorder := newGhostScreenshotRecorder(c.cfg.WorkingDir(), req.RunDir, req.PersonaDir)
	personaAgent, err := c.buildGhostPersonaAgent(ctx, taskCfg, req.Persona, req.MaxSteps, recorder)
	if err != nil {
		return ghostPersonaRunResult{Err: fmt.Errorf("building persona %q agent: %w", req.Persona.ID, err)}
	}

	label := fmt.Sprintf("ghost_users:%s (%s)", req.Persona.ID, req.TargetURL)
	resp, runErr := runTracked(ctx, runs, req.SessionID, label, "ghost_user", func(bg context.Context) (fantasy.ToolResponse, error) {
		return c.runSubAgent(bg, subAgentParams{
			Agent:          personaAgent,
			SessionID:      req.SessionID,
			AgentMessageID: req.MessageID,
			ToolCallID:     req.ToolCallID,
			Prompt:         req.Prompt,
			SessionTitle:   fmt.Sprintf("Ghost user: %s", req.Persona.ID),
			ResultSchema:   req.ResultSchema,
		})
	})
	if runErr != nil {
		return ghostPersonaRunResult{
			Screenshots: recorder.Paths(),
			Cancelled:   errors.Is(runErr, context.Canceled),
			Err:         runErr,
		}
	}
	if resp.IsError {
		return ghostPersonaRunResult{
			Screenshots: recorder.Paths(),
			Err:         errors.New(strings.TrimSpace(resp.Content)),
		}
	}

	parsed, parseErr := parseGhostPersonaOutput(resp.Content, req.Persona.ID)
	if parseErr != nil {
		return ghostPersonaRunResult{
			Screenshots: recorder.Paths(),
			Err:         parseErr,
		}
	}
	return ghostPersonaRunResult{
		Output:      parsed,
		Screenshots: recorder.Paths(),
	}
}

// buildGhostPersonaAgent constructs a SessionAgent restricted strictly to
// the browser tool (wrapped to capture screenshots) plus read-only tools.
func (c *coordinator) buildGhostPersonaAgent(
	ctx context.Context,
	taskCfg config.Agent,
	persona GhostPersona,
	maxSteps int,
	recorder *ghostScreenshotRecorder,
) (SessionAgent, error) {
	large, small, largeFallbacks, smallFallbacks, err := c.buildAgentModels(ctx, true)
	if err != nil {
		return nil, err
	}

	taskSystemPrompt, err := taskPrompt(prompt.WithWorkingDir(c.cfg.WorkingDir()))
	if err != nil {
		return nil, err
	}
	systemPrompt, err := taskSystemPrompt.Build(ctx, large.Model.Provider(), large.Model.Model(), c.cfg)
	if err != nil {
		return nil, err
	}
	systemPrompt += "\n\n<ghost_persona id=\"" + persona.ID + "\">\n" +
		persona.Instructions +
		"\n\nYou have browser access and read-only workspace tools only. Never attempt to edit project files or run shell commands. Never enter real credentials or payment data; use synthetic test values only and stop before irreversible actions.\n</ghost_persona>"

	coderAllowed := []string{tools.BrowserToolName}
	if coderCfg, ok := c.cfg.Config().Agents[config.AgentCoder]; ok {
		coderAllowed = coderCfg.AllowedTools
	}
	subCfg := taskCfg
	subCfg.AllowedTools = ghostPersonaAllowedTools(coderAllowed)
	subCfg.AllowedMCP = map[string][]string{}

	agentTools, err := c.buildTools(ctx, subCfg, true)
	if err != nil {
		return nil, err
	}
	agentTools = wrapGhostPersonaTools(agentTools, recorder)

	largeProviderCfg, _ := c.cfg.Config().Providers.Get(large.ModelCfg.Provider)
	return NewSessionAgent(SessionAgentOptions{
		WorkingDir:           c.cfg.WorkingDir(),
		DomainGuide:          c.domainGuide,
		Engineering:          c.engineering,
		TaskContextConfig:    c.cfg,
		ReadOnlyExecution:    true,
		LargeModel:           large,
		LargeModelFallbacks:  largeFallbacks,
		FallbackCooldown:     time.Duration(c.cfg.Config().Options.FallbackCooldown) * time.Second,
		SmallModel:           small,
		SmallModelFallbacks:  smallFallbacks,
		SystemPromptPrefix:   largeProviderCfg.SystemPromptPrefix,
		SystemPrompt:         systemPrompt,
		IsSubAgent:           true,
		DisableAutoSummarize: c.cfg.Config().Options.DisableAutoSummarize,
		AutoSummarizeAt:      c.cfg.Config().Options.AutoSummarizeAt,
		MaxProviderRetries:   c.cfg.Config().Options.MaxProviderRetries,
		MaxSessionCost:       c.cfg.Config().Options.MaxSessionCost,
		MaxStepsPerTurn:      subagentStepCap(c.cfg.Config().Options.MaxStepsPerTurn, maxSteps),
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

// ghostUsersAllowed reports whether the ghost_users tool should be exposed
// for the given agent configuration. It requires the coder (non-sub-agent)
// context, browser availability, agent delegation capability, and that
// ghost_users is not explicitly disabled.
func (c *coordinator) ghostUsersAllowed(agent config.Agent, isSubAgent bool) bool {
	if isSubAgent {
		return false
	}
	cfg := c.cfg.Config()
	if opts := cfg.Options; opts != nil && slices.Contains(opts.DisabledTools, GhostUsersToolName) {
		return false
	}
	if !(cfg.Tools.Browser.IsEnabled() || dots.IsWorkspace(c.cfg.WorkingDir())) {
		return false
	}
	return slices.Contains(agent.AllowedTools, AgentToolName) &&
		slices.Contains(agent.AllowedTools, tools.BrowserToolName)
}
