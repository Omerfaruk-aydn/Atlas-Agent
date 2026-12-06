package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/stretchr/testify/require"
)

const codexUnsupported = "The 'gpt-5.6-sol' model is not supported when using Codex with a ChatGPT account"

func TestSwarmModelChooseRef(t *testing.T) {
	t.Parallel()

	opts := config.SwarmOptions{WorkerModel: "small", VerifierModel: "large"}

	ref, option, escalated := chooseSwarmModelRef(opts, "author", 0)
	require.Equal(t, "small", ref)
	require.Equal(t, "swarm.worker_model", option)
	require.False(t, escalated)

	ref, option, escalated = chooseSwarmModelRef(opts, "verifier", 1)
	require.Equal(t, "large", ref)
	require.Equal(t, "swarm.verifier_model", option)
	require.False(t, escalated)

	// Default threshold is two failures, default model is large.
	ref, option, escalated = chooseSwarmModelRef(opts, "author", 2)
	require.Equal(t, "large", ref)
	require.Equal(t, "swarm.escalate_model", option)
	require.True(t, escalated)

	// A verifier escalates too, and an explicit model and threshold apply.
	opts.EscalateModel, opts.EscalateAfter = "strong", 3
	ref, _, escalated = chooseSwarmModelRef(opts, "verifier", 2)
	require.Equal(t, "large", ref)
	require.False(t, escalated)
	ref, _, escalated = chooseSwarmModelRef(opts, "verifier", 3)
	require.Equal(t, "strong", ref)
	require.True(t, escalated)

	// Empty options keep the specialist's own model.
	ref, _, escalated = chooseSwarmModelRef(config.SwarmOptions{}, "author", 1)
	require.Empty(t, ref)
	require.False(t, escalated)
}

func TestSwarmModelEscalationThreshold(t *testing.T) {
	t.Parallel()

	require.Equal(t, 2, escalationThreshold(config.SwarmOptions{}))
	require.Equal(t, 5, escalationThreshold(config.SwarmOptions{EscalateAfter: 5}))
	require.Zero(t, escalationThreshold(config.SwarmOptions{EscalateAfter: -1}))

	// A negative threshold never escalates, however many failures.
	ref, _, escalated := chooseSwarmModelRef(config.SwarmOptions{EscalateAfter: -1, WorkerModel: "small"}, "author", 100)
	require.Equal(t, "small", ref)
	require.False(t, escalated)
}

func TestSwarmModelAssignmentKey(t *testing.T) {
	t.Parallel()

	require.Equal(t, "session:api", swarmAssignmentKey(&AgentParams{SessionKey: " api ", OwnedPaths: []string{"x"}, Prompt: "p"}))

	a := swarmAssignmentKey(&AgentParams{OwnedPaths: []string{"b/", "a/"}, Prompt: "one"})
	b := swarmAssignmentKey(&AgentParams{OwnedPaths: []string{"a/", "b/"}, Prompt: "two"})
	require.Equal(t, a, b, "owned paths are order independent and ignore the prompt")

	first := swarmAssignmentKey(&AgentParams{AgentName: "backend", Prompt: "Build the API\nsecond line"})
	same := swarmAssignmentKey(&AgentParams{AgentName: "backend", Prompt: "  Build the API\nother details"})
	require.Equal(t, first, same)
	require.NotEqual(t, first, swarmAssignmentKey(&AgentParams{AgentName: "frontend", Prompt: "Build the API"}))

	long := strings.Repeat("x", 500)
	key := swarmAssignmentKey(&AgentParams{AgentName: "a", Prompt: long})
	require.Equal(t, swarmAssignmentKey(&AgentParams{AgentName: "a", Prompt: long[:120] + "different tail"}), key)

	require.NotEqual(t, first, swarmAssignmentKey(&AgentParams{AgentName: "backend", Prompt: "Build the API", QualityOnly: true}))
}

func TestSwarmModelFailureCounting(t *testing.T) {
	t.Parallel()

	s := &swarmAssignments{failures: map[string]int{}}
	require.Zero(t, s.count("s1", "k"))
	require.Equal(t, 1, s.fail("s1", "k"))
	require.Equal(t, 2, s.fail("s1", "k"))
	require.Zero(t, s.count("s2", "k"), "sessions are counted apart")
	require.Zero(t, s.count("s1", "other"))
	s.reset("s1", "k")
	require.Zero(t, s.count("s1", "k"))

	for i := range maxTrackedAssignments + 5 {
		s.fail("s1", strings.Repeat("a", 1)+string(rune('a'+i%26))+string(rune('A'+i/26%26))+string(rune('0'+i/676)))
	}
	require.LessOrEqual(t, len(s.failures), maxTrackedAssignments)
}

func TestSwarmModelClassifyFailure(t *testing.T) {
	t.Parallel()

	for name, text := range map[string]string{
		"codex model":   "Failed to generate response: " + codexUnsupported,
		"unknown model": "Failed to generate response: unknown model gpt-9",
		"not found":     "Failed to generate response: model_not_found",
		"auth":          "Failed to generate response: Unauthorized: invalid credentials",
		"permission":    "Failed to generate response: you do not have permission to use this model",
		"plan":          "Failed to generate response: upgrade your plan to use this model",
		"quota":         "Failed to generate response: You exceeded your current quota",
		"status code":   "Failed to generate response: request failed, status code: 403",
		"http status":   "Failed to generate response: HTTP 404 from provider",
		"rate":          "Failed to generate response: rate limit reached",
		"json code":     "Failed to generate response: " + geminiSchemaRejection,
		"json status":   `Failed to generate response: {"error": {"status": "PERMISSION_DENIED", "message": "no access"}}`,
	} {
		summary, ok := classifyModelFailure(text)
		require.True(t, ok, name)
		require.NotEmpty(t, summary, name)
		require.NotContains(t, summary, "Failed to generate response", name)
	}

	for name, text := range map[string]string{
		"not a model run":     "Sub-agent completed but produced no text output.",
		"no prefix":           codexUnsupported,
		"cancelled":           "Failed to generate response: context canceled",
		"deadline":            "Failed to generate response: Post \"https://x\": context deadline exceeded",
		"server error":        "Failed to generate response: status code: 500 internal error",
		"unrelated":           "Failed to generate response: the tool exploded",
		"result schema":       "The sub-agent's reply still did not match result_schema after 3 attempts.\nProblems:\nnot supported",
		"empty":               "",
		"timeout stop":        "The sub-agent was stopped after 1m0s without finishing.",
		"number not a status": "Failed to generate response: wrote 404 lines",
		"json server error":   `Failed to generate response: {"error": {"code": 500, "message": "backend error", "status": "INTERNAL"}}`,
	} {
		_, ok := classifyModelFailure(text)
		require.False(t, ok, name)
	}

	summary, ok := classifyModelFailure("Failed to generate response: " + strings.Repeat("quota ", 100) + "\nsecond line")
	require.True(t, ok)
	require.NotContains(t, summary, "\n")
	require.LessOrEqual(t, len([]rune(summary)), 163)
}

// geminiSchemaRejection is the error body Antigravity returned for a tool
// schema whose required list named undefined properties.
const geminiSchemaRejection = `{
  "error": {
    "code": 400,
    "message": "* GenerateContentRequest.tools[0].function_declarations[126].parameters.properties[flow].properties[steps].items.required[0]: property is not defined\n* GenerateContentRequest.tools[0].function_declarations[126].parameters.properties[flow].properties[steps].items.required[1]: property is not defined\n",
    "status": "INVALID_ARGUMENT"
  }
}`

func TestSwarmModelSummarizesJSONErrorBodies(t *testing.T) {
	t.Parallel()
	summary, ok := classifyModelFailure("Failed to generate response: " + geminiSchemaRejection)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(summary, "400 INVALID_ARGUMENT: GenerateContentRequest.tools[0]"), summary)
	require.NotContains(t, summary, "{")

	summary, ok = providerErrorSummary(`{"error": {"status": "PERMISSION_DENIED"}}`)
	require.True(t, ok)
	require.Equal(t, "PERMISSION_DENIED", summary)

	_, ok = providerErrorSummary("plain text, no body")
	require.False(t, ok)
	_, ok = providerErrorSummary(`{"other": 1}`)
	require.False(t, ok)
}

func TestSwarmModelBeforeAnyWork(t *testing.T) {
	t.Parallel()

	require.Zero(t, totalToolCalls(nil))
	require.Zero(t, totalToolCalls(map[string]int{}))
	require.Equal(t, 3, totalToolCalls(map[string]int{"view": 2, "bash": 1}))
}

func TestSwarmModelPickFallbackRef(t *testing.T) {
	t.Parallel()

	models := map[string]config.SelectedModel{
		"large":  {Provider: "p", Model: "big"},
		"strong": {Provider: "p", Model: "stronger"},
		"same":   {Provider: "p", Model: "big"},
	}
	resolve := func(ref string) (config.SelectedModel, bool) {
		m, ok := models[ref]
		return m, ok
	}

	ref, ok := pickFallbackRef(nil, []string{"large", "strong"}, resolve)
	require.True(t, ok)
	require.Equal(t, "large", ref)

	// The escalation model is used when the coordinator's model is what failed.
	ref, ok = pickFallbackRef(&config.SelectedModel{Provider: "p", Model: "big"}, []string{"large", "strong"}, resolve)
	require.True(t, ok)
	require.Equal(t, "strong", ref)

	// Nothing differs from the failed model, or nothing resolves: no retry.
	_, ok = pickFallbackRef(&config.SelectedModel{Provider: "p", Model: "big"}, []string{"large", "same", "", "missing"}, resolve)
	require.False(t, ok)
	_, ok = pickFallbackRef(nil, nil, resolve)
	require.False(t, ok)
}

func TestSwarmModelCacheKey(t *testing.T) {
	t.Parallel()

	require.Equal(t, "backend", subagentCacheKey("backend", ""))
	require.Equal(t, "backend@small", subagentCacheKey("backend", "small"))
	require.NotEqual(t, subagentCacheKey("backend", "small"), subagentCacheKey("backend", "large"))
}

func TestSwarmModelAnnotateResponse(t *testing.T) {
	t.Parallel()

	resp := fantasy.NewTextResponse("answer")
	require.Equal(t, "answer", annotateSwarmResponse(resp, false, "", "").Content)

	got := annotateSwarmResponse(resp, false, "Retried on a/b after boom.", "Escalated.")
	require.Equal(t, "Retried on a/b after boom.\nEscalated.\nanswer", got.Content)
	var meta AgentResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(got.Metadata), &meta))
	require.Equal(t, "Retried on a/b after boom.", meta.Fallback)

	// A structured answer is data and stays untouched.
	got = annotateSwarmResponse(fantasy.NewTextResponse(`{"ok":true}`), true, "Retried on a/b after boom.", "")
	require.JSONEq(t, `{"ok":true}`, got.Content)
	require.NoError(t, json.Unmarshal([]byte(got.Metadata), &meta))
	require.NotEmpty(t, meta.Fallback)

	// Existing metadata is kept.
	withRun := fantasy.WithResponseMetadata(fantasy.NewTextResponse("x"), AgentResponseMetadata{RoutedTo: "backend", Run: &SubAgentRun{Steps: 4}})
	got = annotateSwarmResponse(withRun, false, "Retried.", "")
	require.NoError(t, json.Unmarshal([]byte(got.Metadata), &meta))
	require.Equal(t, "backend", meta.RoutedTo)
	require.Equal(t, 4, meta.Run.Steps)
}

func TestSwarmModelApplyRefusesAnUnknownRef(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Options.Swarm = config.SwarmOptions{WorkerModel: "ghost"}

	params := &AgentParams{AgentName: "backend", Prompt: "build"}
	refusal := coord.applySwarmModel(t.Context(), "swarm-models-refuse", params)
	require.Contains(t, refusal, "swarm.worker_model")
	require.Contains(t, refusal, `"ghost"`)
	require.Empty(t, params.modelOverride)

	coord.cfg.Config().Options.Swarm = config.SwarmOptions{VerifierModel: "ghost"}
	refusal = coord.applySwarmModel(t.Context(), "swarm-models-refuse", &AgentParams{AgentName: "backend", Prompt: "check", QualityOnly: true})
	require.Contains(t, refusal, "swarm.verifier_model")

	// An unset worker model is fine for authors even if the verifier is wrong.
	require.Empty(t, coord.applySwarmModel(t.Context(), "swarm-models-refuse", &AgentParams{AgentName: "backend", Prompt: "build"}))

	coord.cfg.Config().Options.Swarm = config.SwarmOptions{EscalateModel: "ghost"}
	session := "swarm-models-refuse-escalate"
	sharedSwarmAssignments.fail(session, swarmAssignmentKey(&AgentParams{AgentName: "backend", Prompt: "build"}))
	sharedSwarmAssignments.fail(session, swarmAssignmentKey(&AgentParams{AgentName: "backend", Prompt: "build"}))
	refusal = coord.applySwarmModel(t.Context(), session, &AgentParams{AgentName: "backend", Prompt: "build"})
	require.Contains(t, refusal, "swarm.escalate_model")
}

func TestSwarmModelApplyPicksAndEscalates(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Options.ModelRoles = map[string]config.SelectedModel{
		"cheap": {Provider: "role-provider", Model: "role-model"},
	}
	coord.cfg.Config().Options.Swarm = config.SwarmOptions{WorkerModel: "cheap", VerifierModel: "@cheap"}
	session := "swarm-models-apply"

	author := &AgentParams{AgentName: "backend", Prompt: "build the thing"}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, author))
	require.Equal(t, "cheap", author.modelOverride)
	require.NotEmpty(t, author.assignmentKey)
	require.Empty(t, author.escalationNote)

	verifier := &AgentParams{AgentName: "backend", Prompt: "build the thing", QualityOnly: true}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, verifier))
	require.Equal(t, "@cheap", verifier.modelOverride)

	sharedSwarmAssignments.fail(session, author.assignmentKey)
	again := &AgentParams{AgentName: "backend", Prompt: "build the thing"}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, again))
	require.Equal(t, "cheap", again.modelOverride, "one failure is below the default threshold")

	sharedSwarmAssignments.fail(session, author.assignmentKey)
	again = &AgentParams{AgentName: "backend", Prompt: "build the thing"}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, again))
	require.Equal(t, "large", again.modelOverride)
	require.Contains(t, again.escalationNote, "2 times")

	other := &AgentParams{AgentName: "backend", Prompt: "another assignment"}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, other))
	require.Equal(t, "cheap", other.modelOverride, "other assignments are not escalated")

	// Escalation off.
	coord.cfg.Config().Options.Swarm.EscalateAfter = -1
	off := &AgentParams{AgentName: "backend", Prompt: "build the thing"}
	require.Empty(t, coord.applySwarmModel(t.Context(), session, off))
	require.Equal(t, "cheap", off.modelOverride)

	// Empty options leave the model alone but still key the assignment.
	coord.cfg.Config().Options.Swarm = config.SwarmOptions{}
	none := &AgentParams{AgentName: "backend", Prompt: "build the thing"}
	require.Empty(t, coord.applySwarmModel(t.Context(), "swarm-models-apply-empty", none))
	require.Empty(t, none.modelOverride)

	var nilCoord *coordinator
	require.Empty(t, nilCoord.applySwarmModel(t.Context(), session, author))
	require.Empty(t, coord.applySwarmModel(t.Context(), session, nil))
}

func TestSwarmModelBuildOverrideAndInheritance(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Options.ModelRoles = map[string]config.SelectedModel{
		"cheap": {Provider: "role-provider", Model: "role-model"},
	}
	taskCfg := coord.cfg.Config().Agents[config.AgentTask]

	// The override wins over the specialist's own model role.
	built, err := coord.buildSubagentSessionAgentWith(t.Context(), taskCfg,
		&subagents.Subagent{Name: "backend", Description: "d", Model: "large"}, subagentBuildOpts{modelRef: "cheap", swarm: true})
	require.NoError(t, err)
	require.Equal(t, "role-model", built.Model().ModelCfg.Model)

	// Without an override a role-less specialist inherits in a swarm only.
	sub := &subagents.Subagent{Name: "frontend", Description: "d", Model: "@frontend"}
	built, err = coord.buildSubagentSessionAgentWith(t.Context(), taskCfg, sub, subagentBuildOpts{swarm: true})
	require.NoError(t, err)
	require.Equal(t, "mock-model", built.Model().ModelCfg.Model)
	_, err = coord.buildSubagentSessionAgentWith(t.Context(), taskCfg, sub, subagentBuildOpts{})
	require.ErrorContains(t, err, "model role assigned")
	_, err = coord.buildSubagentSessionAgent(t.Context(), taskCfg, sub)
	require.ErrorContains(t, err, "model role assigned")

	// A name-routed role is skipped when a model is forced.
	coord.cfg.Config().Options.ModelRoles["backend"] = config.SelectedModel{Provider: "role-provider", Model: "role-model"}
	built, err = coord.buildSubagentSessionAgentWith(t.Context(), taskCfg,
		&subagents.Subagent{Name: "backend", Description: "d"}, subagentBuildOpts{modelRef: "large", swarm: true})
	require.NoError(t, err)
	require.Equal(t, "mock-model", built.Model().ModelCfg.Model)

	_, err = coord.buildSubagentSessionAgentWith(t.Context(), taskCfg,
		&subagents.Subagent{Name: "backend", Description: "d"}, subagentBuildOpts{modelRef: "ghost"})
	require.ErrorContains(t, err, `swarm model "ghost"`)
}

func TestSwarmModelResolveCachesPerModel(t *testing.T) {
	coord := hermeticSubagentCoordinator(t)
	coord.cfg.Config().Options.ModelRoles = map[string]config.SelectedModel{
		"cheap": {Provider: "role-provider", Model: "role-model"},
	}
	taskCfg := coord.cfg.Config().Agents[config.AgentTask]
	discovered := []*subagents.Subagent{{Name: "backend", Description: "d"}}
	cache := csync.NewMap[string, SessionAgent]()

	plain, err := coord.resolveSubagentWith(t.Context(), taskCfg, discovered, cache, "backend", subagentBuildOpts{swarm: true})
	require.NoError(t, err)
	cheap, err := coord.resolveSubagentWith(t.Context(), taskCfg, discovered, cache, "backend", subagentBuildOpts{modelRef: "cheap", swarm: true})
	require.NoError(t, err)
	require.NotSame(t, plain, cheap)
	require.Equal(t, "mock-model", plain.Model().ModelCfg.Model)
	require.Equal(t, "role-model", cheap.Model().ModelCfg.Model)

	again, err := coord.resolveSubagentWith(t.Context(), taskCfg, discovered, cache, "backend", subagentBuildOpts{modelRef: "cheap"})
	require.NoError(t, err)
	require.Same(t, cheap, again)
	plainAgain, err := coord.resolveSubagent(t.Context(), taskCfg, discovered, cache, "backend")
	require.NoError(t, err)
	require.Same(t, plain, plainAgain)
	_, ok := cache.Get("backend@cheap")
	require.True(t, ok)
}

// swarmWorkerFixture drives runSwarmWorker against two mock instances: the
// one the specialist normally runs on ("backend") and the one a forced
// "large" model uses ("backend@large").
type swarmWorkerFixture struct {
	coord   *coordinator
	ctx     context.Context
	params  AgentParams
	p       agentToolCallParams
	primary *atomic.Int32
	backup  *atomic.Int32
}

func newSwarmWorkerFixture(t *testing.T, name string, primary, backup func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error)) *swarmWorkerFixture {
	t.Helper()
	coord := hermeticSubagentCoordinator(t)
	ctx := agentToolCallTestContext(t, coord)
	f := &swarmWorkerFixture{coord: coord, ctx: ctx, primary: new(atomic.Int32), backup: new(atomic.Int32)}

	first := newMockAgent("mock", 4096, func(c context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
		f.primary.Add(1)
		return primary(c, call)
	})
	first.model.ModelCfg.Model = "role-model"
	second := newMockAgent("mock", 4096, func(c context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
		f.backup.Add(1)
		return backup(c, call)
	})
	second.model.ModelCfg.Model = "mock-model"
	cache := csync.NewMap[string, SessionAgent]()
	cache.Set("backend", first)
	cache.Set("backend@large", second)

	f.params = AgentParams{AgentName: "backend", Prompt: "build the api", assignmentKey: name}
	f.p = agentToolCallParams{
		discovered:        []*subagents.Subagent{{Name: "backend", Description: "d"}},
		subagentInstances: cache,
		limiter:           newConcurrencyLimiter(0),
		sessionID:         tools.GetSessionFromContext(ctx),
		agentMessageID:    "message-1",
		toolCallID:        "call-1",
		agentName:         "backend",
		prompt:            "build the api",
		swarm:             true,
	}
	return f
}

func failWith(err error) func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
	return func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) { return nil, err }
}

func succeedWith(text string) func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
	return func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
		return agentResultWithText(text), nil
	}
}

func codexError() error {
	return &fantasy.ProviderError{Title: "Bad request", Message: codexUnsupported, StatusCode: 400}
}

func TestSwarmModelInstantFallbackRetriesOnce(t *testing.T) {
	f := newSwarmWorkerFixture(t, "fallback-ok", failWith(codexError()), succeedWith("built it"))

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.Equal(t, int32(1), f.primary.Load())
	require.Equal(t, int32(1), f.backup.Load())
	lines := strings.SplitN(resp.Content, "\n", 2)
	require.True(t, strings.HasPrefix(lines[0], "Retried on mock/mock-model after "), lines[0])
	require.Contains(t, lines[0], "gpt-5.6-sol")
	require.Equal(t, "built it", lines[1])

	var meta AgentResponseMetadata
	require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	require.Equal(t, lines[0], meta.Fallback)
	require.Zero(t, sharedSwarmAssignments.count(f.p.sessionID, "fallback-ok"), "a recovered run is not a failure")
}

func TestSwarmModelInstantFallbackNeverRetriesTwice(t *testing.T) {
	f := newSwarmWorkerFixture(t, "fallback-twice", failWith(codexError()), failWith(errors.New("401 unauthorized: status code: 401")))

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Equal(t, int32(1), f.primary.Load())
	require.Equal(t, int32(1), f.backup.Load())
	require.Equal(t, 1, sharedSwarmAssignments.count(f.p.sessionID, "fallback-twice"))
}

func TestSwarmModelNoFallbackForOtherFailures(t *testing.T) {
	for name, fail := range map[string]error{
		"tool style failure": errors.New("the tool exploded"),
		"server error":       errors.New("status code: 500"),
	} {
		f := newSwarmWorkerFixture(t, "no-fallback-"+name, failWith(fail), succeedWith("unused"))
		resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
		require.NoError(t, err, name)
		require.True(t, resp.IsError, name)
		require.Zero(t, f.backup.Load(), name)
		require.Equal(t, 1, sharedSwarmAssignments.count(f.p.sessionID, "no-fallback-"+name), name)
	}
}

func TestSwarmModelNoFallbackAfterToolCalls(t *testing.T) {
	var f *swarmWorkerFixture
	f = newSwarmWorkerFixture(t, "after-work", func(ctx context.Context, call SessionAgentCall) (*fantasy.AgentResult, error) {
		_, err := f.coord.messages.Create(ctx, call.SessionID, message.CreateMessageParams{
			Role:  message.Assistant,
			Parts: []message.ContentPart{message.ToolCall{ID: "t1", Name: "view", Input: `{"file_path":"a.go"}`, Finished: true}},
		})
		require.NoError(t, err)
		return nil, codexError()
	}, succeedWith("unused"))

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, f.backup.Load(), "work had started, so the run is reported, not retried")
	require.Equal(t, 1, sharedSwarmAssignments.count(f.p.sessionID, "after-work"))
}

func TestSwarmModelNoFallbackWhenCancelled(t *testing.T) {
	f := newSwarmWorkerFixture(t, "cancelled", failWith(context.Canceled), succeedWith("unused"))
	ctx, cancel := context.WithCancel(f.ctx)
	f.primary.Store(0)
	cache := f.p.subagentInstances
	first, _ := cache.Get("backend")
	cancelling := newMockAgent("mock", 4096, func(context.Context, SessionAgentCall) (*fantasy.AgentResult, error) {
		cancel()
		return nil, codexError()
	})
	cancelling.model = first.Model()
	cache.Set("backend", cancelling)

	_, err := f.coord.runSwarmWorker(ctx, f.params, f.p)
	require.NoError(t, err)
	require.Zero(t, f.backup.Load())
	require.Zero(t, sharedSwarmAssignments.count(f.p.sessionID, "cancelled"), "a cancel is not a failure")
}

func TestSwarmModelFallbackSkippedWhenNoOtherModel(t *testing.T) {
	f := newSwarmWorkerFixture(t, "same-model", failWith(codexError()), succeedWith("unused"))
	// The specialist already runs on the coordinator's model and no other
	// escalation model exists.
	first, _ := f.p.subagentInstances.Get("backend")
	sa := first.(*mockSessionAgent)
	sa.model.ModelCfg = config.SelectedModel{Provider: "mock", Model: "mock-model"}

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, f.backup.Load())
}

func TestSwarmModelFallbackUsesEscalateModelWhenLargeFailed(t *testing.T) {
	f := newSwarmWorkerFixture(t, "escalate-fallback", failWith(codexError()), succeedWith("done"))
	f.coord.cfg.Config().Options.ModelRoles = map[string]config.SelectedModel{
		"strong": {Provider: "role-provider", Model: "role-model"},
	}
	f.coord.cfg.Config().Options.Swarm = config.SwarmOptions{EscalateModel: "strong"}
	first, _ := f.p.subagentInstances.Get("backend")
	first.(*mockSessionAgent).model.ModelCfg = config.SelectedModel{Provider: "mock", Model: "mock-model"}
	second, _ := f.p.subagentInstances.Get("backend@large")
	f.p.subagentInstances.Set("backend@strong", second)

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.False(t, resp.IsError)
	require.True(t, strings.HasPrefix(resp.Content, "Retried on role-provider/role-model after "), resp.Content)
}

func TestSwarmModelNonSwarmRunsAreUntouched(t *testing.T) {
	f := newSwarmWorkerFixture(t, "non-swarm", failWith(codexError()), succeedWith("unused"))
	f.p.swarm = false

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.True(t, resp.IsError)
	require.Zero(t, f.backup.Load())
	require.Zero(t, sharedSwarmAssignments.count(f.p.sessionID, "non-swarm"))

	// Batches are never retried as a whole either.
	f = newSwarmWorkerFixture(t, "batch", failWith(codexError()), succeedWith("unused"))
	f.params.Mode = "batch"
	_, _ = f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.Zero(t, f.backup.Load())
}

func TestSwarmModelSuccessResetsFailures(t *testing.T) {
	f := newSwarmWorkerFixture(t, "reset", succeedWith("fine"), succeedWith("unused"))
	sharedSwarmAssignments.fail(f.p.sessionID, "reset")

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.Equal(t, "fine", resp.Content)
	require.Zero(t, sharedSwarmAssignments.count(f.p.sessionID, "reset"))
}

func TestSwarmModelEscalationNoteReachesTheAnswer(t *testing.T) {
	f := newSwarmWorkerFixture(t, "note", succeedWith("fine"), succeedWith("unused"))
	f.params.escalationNote = " This assignment failed 2 times before, so it runs on the stronger model \"large\"."

	resp, err := f.coord.runSwarmWorker(f.ctx, f.params, f.p)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(resp.Content, "This assignment failed 2 times before"), resp.Content)
	require.True(t, strings.HasSuffix(resp.Content, "\nfine"))
}
