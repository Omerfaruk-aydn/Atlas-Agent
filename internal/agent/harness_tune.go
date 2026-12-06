package agent

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnesstune"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

//go:embed templates/harness_tune_tool.md
var harnessTuneDescription string

// HarnessTuneToolName is the name of the harness auto-tuner tool.
const HarnessTuneToolName = "harness_tune"

// HarnessTuneParams is the input schema of the harness_tune tool.
type HarnessTuneParams struct {
	Action   string `json:"action" description:"One of status, run, history, adopt, rollback."`
	Adopt    bool   `json:"adopt,omitempty" description:"run only: write a confirmed winner to the tuned profile right away instead of keeping it as a pending proposal."`
	Wait     bool   `json:"wait,omitempty" description:"run only: block until the run finishes instead of running in the background."`
	Revision string `json:"revision,omitempty" description:"rollback only: a revision or history id from history to restore, or \"none\" to clear every tuned override. Empty undoes the latest adoption."`
	// The budget fields can only lower the configured budget.
	MaxCostUSD float64 `json:"max_cost_usd,omitempty" description:"run only: money budget in USD for this run; cannot exceed the configured budget."`
	MaxTokens  int64   `json:"max_tokens,omitempty" description:"run only: token budget for this run; cannot exceed the configured budget."`
	MaxMinutes int     `json:"max_minutes,omitempty" description:"run only: wall-clock budget in minutes for this run; cannot exceed the configured budget."`
}

// HarnessTuneDeps are the dependencies of the tool and the scheduler.
type HarnessTuneDeps struct {
	// WorkDir is the repository; DataDir is the resolved Atlas data directory.
	WorkDir string
	DataDir func() string
	// Autotune returns the current auto-tuner configuration (may be nil).
	Autotune func() *config.HarnessAutotune
	// Capabilities reports which optional features the configuration has.
	Capabilities func() harnesstune.Capabilities
	// Program is the Atlas executable the bench runs; empty selects the
	// running binary.
	Program     string
	Permissions permission.Service
	Runs        *backgroundRuns
	// Tuner lets tests replace the engine; nil builds the real one.
	Tuner func(cfg config.HarnessAutotune) *harnesstune.Tuner
}

func (d HarnessTuneDeps) paths() harnesstune.Paths {
	data := ""
	if d.DataDir != nil {
		data = d.DataDir()
	}
	return harnesstune.Paths{WorkDir: d.WorkDir, DataDir: harnesstune.ResolveDataDir(d.WorkDir, data)}
}

func (d HarnessTuneDeps) tuner() *harnesstune.Tuner {
	var cfg config.HarnessAutotune
	if d.Autotune != nil {
		cfg = d.Autotune().Resolved()
	} else {
		cfg = (*config.HarnessAutotune)(nil).Resolved()
	}
	if d.Tuner != nil {
		return d.Tuner(cfg)
	}
	var caps harnesstune.Capabilities
	if d.Capabilities != nil {
		caps = d.Capabilities()
	}
	return &harnesstune.Tuner{Paths: d.paths(), Config: cfg, Capabilities: caps, Program: d.Program}
}

// HarnessTuneCapabilities derives the optional capabilities of a
// configuration, so the search skips knobs that cannot change anything.
func HarnessTuneCapabilities(cfg *config.Config) harnesstune.Capabilities {
	caps := harnesstune.Capabilities{}
	if cfg == nil || cfg.Options == nil {
		return caps
	}
	roles := cfg.Options.ModelRoles
	_, caps[harnesstune.CapAdvisor] = roles["advisor"]
	_, caps[harnesstune.CapEscalator] = roles["escalate"]
	_, fast := roles[cfg.Options.Router.FastRoleName()]
	_, small := cfg.Models[config.SelectedModelTypeSmall]
	caps[harnesstune.CapRouter] = fast || small
	return caps
}

// NewHarnessTuneTools returns the harness_tune tool.
func NewHarnessTuneTools(deps HarnessTuneDeps) []fantasy.AgentTool {
	if deps.Runs == nil {
		deps.Runs = sharedBackgroundRuns
	}
	return []fantasy.AgentTool{fantasy.NewAgentTool(HarnessTuneToolName, harnessTuneDescription,
		func(ctx context.Context, p HarnessTuneParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return runHarnessTune(ctx, deps, p, call)
		})}
}

func (d HarnessTuneDeps) approve(ctx context.Context, call fantasy.ToolCall, action, description string, params any) (bool, error) {
	if d.Permissions == nil {
		return true, nil
	}
	return d.Permissions.Request(ctx, permission.CreatePermissionRequest{
		SessionID: tools.GetSessionFromContext(ctx), ToolCallID: call.ID, ToolName: HarnessTuneToolName,
		Action: action, Description: description, Params: params, Path: d.WorkDir,
	})
}

func runHarnessTune(ctx context.Context, d HarnessTuneDeps, p HarnessTuneParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	action := strings.ToLower(strings.TrimSpace(p.Action))
	paths := d.paths()
	store := harnesstune.NewStore(d.WorkDir)
	switch action {
	case "status":
		st, err := d.tuner().Status(ctx)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(harnesstune.FormatStatus(st)), nil

	case "history":
		h, err := store.History()
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(harnesstune.FormatHistory(h)), nil

	case "adopt", "rollback":
		ok, err := d.approve(ctx, call, action, fmt.Sprintf("Change the tuned harness profile of %s (%s)", d.WorkDir, action), p)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if !ok {
			return fantasy.NewTextErrorResponse("The user denied this change to the tuned profile."), nil
		}
		var entry harnesstune.HistoryEntry
		if action == "adopt" {
			entry, err = paths.AdoptPending("tool")
		} else {
			entry, err = store.Rollback(strings.TrimSpace(p.Revision), "tool")
		}
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(fmt.Sprintf("%s done (revision %s). Changes:\n%s\nRoll back with harness_tune rollback.", action, entry.RevisionAfter, harnesstune.FormatDiff(entry.Diff))), nil

	case "run":
		return startHarnessTuneRun(ctx, d, p, call)
	}
	return fantasy.NewTextErrorResponse("Action must be one of status, run, history, adopt, or rollback."), nil
}

func startHarnessTuneRun(ctx context.Context, d HarnessTuneDeps, p HarnessTuneParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	tuner := d.tuner()
	cfg := tuner.Config
	if cfg.Model == "" {
		return fantasy.NewTextErrorResponse("No model is configured for tuning. Set harness_autotune.model (provider/model) first."), nil
	}
	// A call may only lower the configured budget.
	if p.MaxTokens > 0 {
		cfg.MaxTokens = min(cfg.MaxTokens, p.MaxTokens)
	}
	if p.MaxCostUSD > 0 {
		cfg.MaxCostUSD = min(cfg.MaxCostUSD, p.MaxCostUSD)
	}
	if p.MaxMinutes > 0 {
		cfg.MaxMinutes = min(cfg.MaxMinutes, p.MaxMinutes)
	}
	tuner.Config = cfg
	ok, err := d.approve(ctx, call, "run", fmt.Sprintf("Run a harness tuning experiment on %s with model %s. Budget: %d tokens, $%.2f, %d minutes, in disposable copies.", d.WorkDir, cfg.Model, cfg.MaxTokens, cfg.MaxCostUSD, cfg.MaxMinutes), p)
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	if !ok {
		return fantasy.NewTextErrorResponse("The user denied the tuning run."), nil
	}
	exec := func(runCtx context.Context) (fantasy.ToolResponse, error) {
		report, err := tuner.Run(runCtx, harnesstune.RunOptions{Trigger: "tool", Adopt: p.Adopt})
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("Tuning failed: %v\n\n%s", err, harnesstune.FormatReport(report))), nil
		}
		return fantasy.NewTextResponse(harnesstune.FormatReport(report)), nil
	}
	if p.Wait {
		return exec(ctx)
	}
	sessionID := tools.GetSessionFromContext(ctx)
	id, err := d.Runs.startNamed(ctx, sessionID, "harness_tune run", exec)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return fantasy.NewTextResponse(fmt.Sprintf("Started a tuning run in the background as %s. It stays within %d tokens, $%.2f and %d minutes. Check, wait for the report, or cancel with %s (id %q).", id, cfg.MaxTokens, cfg.MaxCostUSD, cfg.MaxMinutes, AgentResultToolName, id)), nil
}

// NewHarnessTuneScheduler returns the weekly scheduler for the project. Call
// its Tick from the coordinator's automation loop; it starts a background run
// only when the tuner is enabled, due, and the coordinator is idle.
func NewHarnessTuneScheduler(deps HarnessTuneDeps, busy func() bool) *harnesstune.Scheduler {
	return &harnesstune.Scheduler{
		Paths:  deps.paths(),
		Config: deps.Autotune,
		Busy:   busy,
		Now:    time.Now,
		Run: func(ctx context.Context) error {
			tuner := deps.tuner()
			_, err := tuner.Run(ctx, harnesstune.RunOptions{Trigger: "scheduled", Adopt: tuner.Config.AutoAdoptEnabled()})
			return err
		},
	}
}
