package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// Role-based worker models, escalation and instant fallback for swarms.

const (
	// defaultEscalateAfter is how many failures of one assignment move it to
	// the escalation model when the option is left at zero.
	defaultEscalateAfter = 2
	// defaultEscalateModel is the escalation model when none is configured.
	defaultEscalateModel = "large"
	// providerFailurePrefix starts the text runSubAgent returns when the
	// model run itself failed.
	providerFailurePrefix = "Failed to generate response: "
	// maxAssignmentKeyPrompt bounds the prompt part of an assignment key.
	maxAssignmentKeyPrompt = 120
	// maxTrackedAssignments bounds the in-memory failure table.
	maxTrackedAssignments = 4096
)

// subagentBuildOpts adjusts how a named subagent is built for a swarm.
type subagentBuildOpts struct {
	// modelRef is a model role reference that replaces the subagent's own
	// model. Empty keeps it.
	modelRef string
	// swarm lets a specialist whose model role is unassigned inherit the
	// coordinator's model, as an orchestrator's workers do.
	swarm bool
	// redTeam wraps write/edit/multiedit/patch tools so the worker can only
	// touch test files and fuzz corpora inside the workspace.
	redTeam bool
}

// subagentCacheKey is the cache key of a subagent instance: the name, plus
// the overriding model when there is one.
func subagentCacheKey(name, modelRef string) string {
	if modelRef == "" {
		return name
	}
	return name + "@" + modelRef
}

// swarmAssignments counts failures per assignment, per swarm session.
type swarmAssignments struct {
	mu       sync.Mutex
	failures map[string]int
}

var sharedSwarmAssignments = &swarmAssignments{failures: map[string]int{}}

func assignmentSlot(sessionID, key string) string {
	return sessionID + "\x00" + key
}

func (s *swarmAssignments) count(sessionID, key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures[assignmentSlot(sessionID, key)]
}

// fail records one failure and returns the new count.
func (s *swarmAssignments) fail(sessionID, key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) >= maxTrackedAssignments {
		clear(s.failures)
	}
	slot := assignmentSlot(sessionID, key)
	s.failures[slot]++
	return s.failures[slot]
}

// reset forgets the failures of an assignment that succeeded.
func (s *swarmAssignments) reset(sessionID, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, assignmentSlot(sessionID, key))
}

// swarmAssignmentKey names an assignment so a re-spawn of the same work is
// recognised: the session key, else the owned paths, else the specialist and
// the first line of its prompt. A verifier of the same work counts apart.
func swarmAssignmentKey(params *AgentParams) string {
	var key string
	switch {
	case strings.TrimSpace(params.SessionKey) != "":
		key = "session:" + strings.TrimSpace(params.SessionKey)
	case len(params.OwnedPaths) > 0:
		paths := slices.Clone(params.OwnedPaths)
		slices.Sort(paths)
		key = "paths:" + strings.Join(paths, ",")
	default:
		first, _, _ := strings.Cut(strings.TrimSpace(params.Prompt), "\n")
		first = strings.TrimSpace(first)
		if r := []rune(first); len(r) > maxAssignmentKeyPrompt {
			first = string(r[:maxAssignmentKeyPrompt])
		}
		key = "prompt:" + params.AgentName + "\x00" + first
	}
	if params.QualityOnly {
		key = "verify:" + key
	} else if params.RedTeam {
		key = "red:" + key
	}
	return key
}

// escalationThreshold is how many failures move an assignment to the
// escalation model, or 0 when escalation is off.
func escalationThreshold(opts config.SwarmOptions) int {
	switch {
	case opts.EscalateAfter < 0:
		return 0
	case opts.EscalateAfter == 0:
		return defaultEscalateAfter
	}
	return opts.EscalateAfter
}

// chooseSwarmModelRef decides the model role reference of a worker kind
// ("author", "verifier", or "red"). It returns the reference ("" keeps the
// specialist's own model), the option that supplied it, and whether the
// assignment escalated.
func chooseSwarmModelRef(opts config.SwarmOptions, kind string, failures int) (ref, option string, escalated bool) {
	if limit := escalationThreshold(opts); limit > 0 && failures >= limit {
		ref = strings.TrimSpace(opts.EscalateModel)
		if ref == "" {
			ref = defaultEscalateModel
		}
		return ref, "swarm.escalate_model", true
	}
	switch kind {
	case "verifier":
		return strings.TrimSpace(opts.VerifierModel), "swarm.verifier_model", false
	case swarmWorkerKindRed:
		if ref := strings.TrimSpace(opts.RedTeam.Model); ref != "" {
			return ref, "swarm.red_team.model", false
		}
		return strings.TrimSpace(opts.VerifierModel), "swarm.verifier_model", false
	default:
		return strings.TrimSpace(opts.WorkerModel), "swarm.worker_model", false
	}
}

// applySwarmModel picks the model for a swarm worker and returns a refusal, or "".
func (c *coordinator) applySwarmModel(ctx context.Context, sessionID string, params *AgentParams) string {
	if c == nil || params == nil {
		return ""
	}
	params.assignmentKey = swarmAssignmentKey(params)
	failures := sharedSwarmAssignments.count(sessionID, params.assignmentKey)
	ref, option, escalated := chooseSwarmModelRef(c.swarmOptions(), swarmWorkerKind(*params), failures)
	params.modelOverride, params.escalationNote = "", ""
	if !escalated {
		if picked := c.arbitrageSwarmRef(sessionID, swarmWorkerKind(*params)); picked != "" {
			params.modelOverride = picked
			return ""
		}
	}
	if ref == "" {
		return ""
	}
	if c.cfg != nil && c.cfg.Config() != nil {
		if _, ok := c.cfg.Config().ResolveRole(ref); !ok {
			return fmt.Sprintf("Cannot start the worker: %s is %q, which is not a configured model role. Set it to \"small\", \"large\" or the name of an assigned role (see atlas_config set_role), or clear it.", option, ref)
		}
	}
	params.modelOverride = ref
	if escalated {
		params.escalationNote = fmt.Sprintf(" This assignment failed %d times before, so it runs on the stronger model %q.", failures, ref)
	}
	return ""
}

// providerFailurePhrases are fragments of a provider error that mean the
// model, the account or the plan cannot serve the request, so another model
// may.
var providerFailurePhrases = []string{
	"not supported", "unsupported model", "unknown model", "model_not_found",
	"model not found", "does not exist", "no such model", "unauthorized",
	"unauthorised", "forbidden", "authentication", "invalid api key",
	"invalid_api_key", "permission", "access denied", "not authorized",
	"subscription", "upgrade your plan", "your plan", "quota",
	"insufficient", "billing", "credit balance", "exceeded your current",
	"rate limit", "rate_limit", "resource_exhausted", "usage limit",
	"invalid_argument", "failed_precondition", "permission_denied",
	"unauthenticated",
}

// providerStatusPattern finds a 4xx status in a provider error: "status
// code: 403", "HTTP 404", or a JSON body's "code": 400.
var providerStatusPattern = regexp.MustCompile(`(?i)\b(?:status(?:\s*code)?|http)\s*[:=]?\s*(4\d\d)\b|"code"\s*:\s*"?(4\d\d)\b`)

// providerErrorBody is the JSON error body Google-style APIs (Gemini,
// Antigravity) return: {"error": {"code": 400, "message": ..., "status": ...}}.
type providerErrorBody struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// providerErrorSummary reads a JSON error body as "400 INVALID_ARGUMENT:
// first line of the message", or reports false when msg holds none.
func providerErrorSummary(msg string) (string, bool) {
	start := strings.Index(msg, "{")
	if start < 0 {
		return "", false
	}
	var body providerErrorBody
	if err := json.NewDecoder(strings.NewReader(msg[start:])).Decode(&body); err != nil {
		return "", false
	}
	var parts []string
	if body.Error.Code != 0 {
		parts = append(parts, fmt.Sprint(body.Error.Code))
	}
	if body.Error.Status != "" {
		parts = append(parts, body.Error.Status)
	}
	head := strings.Join(parts, " ")
	text, _, _ := strings.Cut(strings.TrimLeft(strings.TrimSpace(body.Error.Message), "* "), "\n")
	text = strings.TrimSpace(text)
	switch {
	case head != "" && text != "":
		return head + ": " + text, true
	case head != "":
		return head, true
	case text != "":
		return text, true
	}
	return "", false
}

// classifyModelFailure reports whether the text of a failed worker is a
// model or provider error that another model could avoid, with a one-line
// summary of it. Cancellations and anything that is not a failure of the
// model run itself are not.
func classifyModelFailure(text string) (summary string, ok bool) {
	msg, found := strings.CutPrefix(strings.TrimSpace(text), strings.TrimSpace(providerFailurePrefix))
	if !found {
		return "", false
	}
	msg = strings.TrimSpace(msg)
	low := strings.ToLower(msg)
	if strings.Contains(low, "context canceled") || strings.Contains(low, "context cancelled") || strings.Contains(low, "context deadline exceeded") {
		return "", false
	}
	match := providerStatusPattern.MatchString(msg)
	if !match {
		for _, phrase := range providerFailurePhrases {
			if strings.Contains(low, phrase) {
				match = true
				break
			}
		}
	}
	if !match {
		return "", false
	}
	line, ok := providerErrorSummary(msg)
	if !ok {
		line, _, _ = strings.Cut(msg, "\n")
	}
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > 160 {
		line = string(r[:160]) + "..."
	}
	return line, true
}

// totalToolCalls adds up a run's tool calls.
func totalToolCalls(calls map[string]int) int {
	total := 0
	for _, n := range calls {
		total += n
	}
	return total
}

// pickFallbackRef returns the first candidate reference that resolves to a
// model other than the one that failed. failed may be nil when unknown.
func pickFallbackRef(failed *config.SelectedModel, candidates []string, resolve func(string) (config.SelectedModel, bool)) (string, bool) {
	for _, ref := range candidates {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		model, ok := resolve(ref)
		if !ok {
			continue
		}
		if failed != nil && failed.Provider == model.Provider && failed.Model == model.Model {
			continue
		}
		return ref, true
	}
	return "", false
}

// workerToolCalls counts the tool calls a worker's session made. known is
// false when the session cannot be read.
func (c *coordinator) workerToolCalls(ctx context.Context, p agentToolCallParams) (calls int, known bool) {
	if c.messages == nil || c.sessions == nil || p.sessionKey != "" {
		return 0, false
	}
	read, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	messages, err := c.messages.List(read, c.sessions.CreateAgentToolSessionID(p.agentMessageID, p.toolCallID))
	if err != nil {
		return 0, false
	}
	return totalToolCalls(summarizeRun(messages).ToolCalls), true
}

// failedModel is the model a worker ran on, when its instance is cached.
func (p agentToolCallParams) failedModel() *config.SelectedModel {
	if p.subagentInstances == nil || p.agentName == "" {
		return nil
	}
	instance, ok := p.subagentInstances.Get(subagentCacheKey(p.agentName, p.modelOverride))
	if !ok || instance == nil {
		return nil
	}
	cfg := instance.Model().ModelCfg
	return &cfg
}

// modelLabel names the model a reference resolves to.
func (c *coordinator) modelLabel(ref string) string {
	if model, ok := c.cfg.Config().ResolveRole(ref); ok {
		return model.Provider + "/" + model.Model
	}
	return ref
}

// runSwarmWorker runs a worker. Outside a swarm, or for batches, it is
// runAgentMode. In a swarm it records the outcome for escalation and retries
// once on another model when the model failed before any work was done.
func (c *coordinator) runSwarmWorker(ctx context.Context, params AgentParams, p agentToolCallParams) (fantasy.ToolResponse, error) {
	if !p.swarm || c == nil || (params.Mode != "" && params.Mode != "single") {
		return c.runAgentMode(ctx, params, p)
	}
	resp, err := c.runAgentMode(ctx, params, p)
	if ctx.Err() != nil {
		return resp, err
	}
	var fallback string
	if err == nil && resp.IsError {
		if retried, note, ok := c.swarmFallbackRun(ctx, params, p, resp); ok {
			resp, err, fallback = retried.resp, retried.err, note
		}
	}
	if ctx.Err() == nil && params.assignmentKey != "" {
		if err != nil || resp.IsError {
			sharedSwarmAssignments.fail(p.sessionID, params.assignmentKey)
		} else {
			sharedSwarmAssignments.reset(p.sessionID, params.assignmentKey)
		}
	}
	if err != nil {
		return resp, err
	}
	return annotateSwarmResponse(resp, p.resultSchema != nil, fallback, strings.TrimSpace(params.escalationNote)), nil
}

type swarmRetry struct {
	resp fantasy.ToolResponse
	err  error
}

// swarmFallbackRun retries a worker that failed on a model or provider error
// before doing any work, once, on the coordinator's model or the escalation
// model.
func (c *coordinator) swarmFallbackRun(ctx context.Context, params AgentParams, p agentToolCallParams, failed fantasy.ToolResponse) (swarmRetry, string, bool) {
	summary, ok := classifyModelFailure(failed.Content)
	if !ok || c.cfg == nil || c.cfg.Config() == nil {
		return swarmRetry{}, "", false
	}
	if calls, known := c.workerToolCalls(ctx, p); !known || calls > 0 {
		return swarmRetry{}, "", false
	}
	escalate := strings.TrimSpace(c.swarmOptions().EscalateModel)
	ref, ok := pickFallbackRef(p.failedModel(), []string{defaultEscalateModel, escalate}, c.cfg.Config().ResolveRole)
	if !ok {
		return swarmRetry{}, "", false
	}
	retry := p
	retry.modelOverride = ref
	retry.toolCallID = p.toolCallID + "~fallback"
	resp, err := c.runAgentMode(ctx, params, retry)
	note := fmt.Sprintf("Retried on %s after %s.", c.modelLabel(ref), summary)
	return swarmRetry{resp: resp, err: err}, note, true
}

// annotateSwarmResponse puts the fallback and escalation notes in front of a
// worker's answer. A structured answer is data, so its notes go to the
// metadata instead.
func annotateSwarmResponse(resp fantasy.ToolResponse, structured bool, fallback, escalation string) fantasy.ToolResponse {
	if fallback == "" && escalation == "" {
		return resp
	}
	var notes []string
	for _, n := range []string{fallback, escalation} {
		if n != "" {
			notes = append(notes, n)
		}
	}
	if !structured {
		resp.Content = strings.Join(notes, "\n") + "\n" + resp.Content
	}
	if fallback != "" {
		var meta AgentResponseMetadata
		if resp.Metadata != "" {
			_ = json.Unmarshal([]byte(resp.Metadata), &meta)
		}
		meta.Fallback = fallback
		resp = fantasy.WithResponseMetadata(resp, meta)
	}
	return resp
}
