package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/shell"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skillcompiler"
)

//go:embed templates/skill_recorder_tool.md
var skillRecorderToolDescription string

// SkillRecorderToolName is the tool name registered for Watch-Me-Once skill
// recording, compilation, and deterministic replay.
const SkillRecorderToolName = "skill_recorder"

// SkillRecorderParams is the input schema for the skill_recorder tool.
type SkillRecorderParams struct {
	Action      string            `json:"action" enum:"start,stop,status,compile,list,replay" description:"Action to perform: start, stop, status, compile, list, or replay."`
	Source      string            `json:"source,omitempty" enum:"browser,desktop,terminal,mixed" description:"For start: recording surface (browser, desktop, terminal, or mixed). Defaults to browser."`
	RecordingID string            `json:"recording_id,omitempty" description:"Recording identifier for start (optional), stop (optional), or compile (required)."`
	WorkflowID  string            `json:"workflow_id,omitempty" description:"Workflow identifier for compile (optional) or replay (required)."`
	Name        string            `json:"name,omitempty" description:"Human-readable name for the recording or compiled workflow."`
	Description string            `json:"description,omitempty" description:"For compile: optional description written to the workflow and SKILL.md."`
	WindowID    string            `json:"window_id,omitempty" description:"For desktop start/replay: target Windows UIA window ID."`
	Application string            `json:"application,omitempty" description:"For desktop start: application name for UIA element paths."`
	Params      map[string]string `json:"params,omitempty" description:"For replay: parameter key/value overrides validated against the workflow parameter schema."`
}

// SkillRecorderDeps injects runtime dependencies into skill_recorder.
type SkillRecorderDeps struct {
	WorkingDir     string
	Options        config.SkillCompilerOptions
	BrowserSession func(ctx context.Context, sessionID string) (browser.Session, error)
	BrowserDriver  func(ctx context.Context, sessionID string) (skillcompiler.BrowserDriver, error)
	DesktopBackend computer.AutomationBackend
	DesktopDriver  func(windowID string) skillcompiler.DesktopDriver
	TerminalDriver skillcompiler.TerminalDriver
	VaultProvider  skillcompiler.VaultProvider
	Messages       message.Service
	Recorder       *skillcompiler.RecorderManager
	RepairAgent    skillcompiler.RepairAgent
	Now            func() time.Time
}

// skillRecorderManagers keeps one live RecorderManager per workspace storage
// directory so active recordings survive tool rebuilds across turns.
var skillRecorderManagers sync.Map

func skillRecorderManagerFor(store *skillcompiler.Store, nowFn func() time.Time) *skillcompiler.RecorderManager {
	key := store.BaseDir()
	if existing, ok := skillRecorderManagers.Load(key); ok {
		return existing.(*skillcompiler.RecorderManager)
	}
	created := skillcompiler.NewRecorderManager(store, nowFn)
	actual, _ := skillRecorderManagers.LoadOrStore(key, created)
	return actual.(*skillcompiler.RecorderManager)
}

// CleanupSkillRecording discards any active skill recording owned by sessionID
// in workingDir and removes its persisted active-state file.
func CleanupSkillRecording(ctx context.Context, workingDir string, opts config.SkillCompilerOptions, sessionID string) error {
	opts = opts.WithDefaults()
	store, err := skillcompiler.NewStore(workingDir, opts.StorageDir, opts.WorkflowsDir, opts.SkillsDir)
	if err != nil {
		return err
	}
	if existing, ok := skillRecorderManagers.Load(store.BaseDir()); ok {
		return existing.(*skillcompiler.RecorderManager).CleanupSession(ctx, sessionID)
	}
	return skillcompiler.NewRecorderManager(store, nil).CleanupSession(ctx, sessionID)
}

// newSkillRecorderTools constructs the skill_recorder tool slice for
// registration by the coordinator.
func newSkillRecorderTools(deps SkillRecorderDeps) []fantasy.AgentTool {
	if !deps.Options.IsEnabled() {
		return nil
	}
	return []fantasy.AgentTool{NewSkillRecorderTool(deps)}
}

// NewSkillRecorderTool builds the skill_recorder fantasy.AgentTool.
func NewSkillRecorderTool(deps SkillRecorderDeps) fantasy.AgentTool {
	opts := deps.Options.WithDefaults()
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var (
		store    *skillcompiler.Store
		recorder *skillcompiler.RecorderManager
		replayer *skillcompiler.Replayer
		initErr  error
	)
	if err := opts.Validate(); err != nil {
		initErr = err
	} else {
		store, initErr = skillcompiler.NewStore(deps.WorkingDir, opts.StorageDir, opts.WorkflowsDir, opts.SkillsDir)
		if initErr == nil {
			if deps.Recorder != nil {
				recorder = deps.Recorder
			} else {
				recorder = skillRecorderManagerFor(store, nowFn)
			}
			replayer = skillcompiler.NewReplayer(store)
		}
	}

	return fantasy.NewAgentTool(
		SkillRecorderToolName,
		skillRecorderToolDescription,
		func(ctx context.Context, p SkillRecorderParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if initErr != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("skill_recorder unavailable: %v", initErr)), nil
			}
			sessionID := tools.GetSessionFromContext(ctx)
			action := strings.ToLower(strings.TrimSpace(p.Action))

			switch action {
			case "start":
				return handleSkillRecorderStart(ctx, recorder, deps, sessionID, p)
			case "stop":
				return handleSkillRecorderStop(ctx, recorder, deps, sessionID, p)
			case "status":
				status := recorder.Status()
				return jsonToolResponse(status)
			case "compile":
				return handleSkillRecorderCompile(store, p, nowFn)
			case "list":
				return handleSkillRecorderList(store)
			case "replay":
				return handleSkillRecorderReplay(ctx, replayer, deps, opts, sessionID, p, nowFn)
			default:
				return fantasy.NewTextErrorResponse("action must be one of: start, stop, status, compile, list, replay"), nil
			}
		},
	)
}

func handleSkillRecorderStart(
	ctx context.Context,
	recorder *skillcompiler.RecorderManager,
	deps SkillRecorderDeps,
	sessionID string,
	p SkillRecorderParams,
) (fantasy.ToolResponse, error) {
	source := skillcompiler.SourceKind(strings.ToLower(strings.TrimSpace(p.Source)))
	if source == "" {
		source = skillcompiler.SourceBrowser
	}

	var bSess browser.Session
	if (source == skillcompiler.SourceBrowser || source == skillcompiler.SourceMixed) && deps.BrowserSession != nil {
		var err error
		bSess, err = deps.BrowserSession(ctx, sessionID)
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to attach browser session: %v", err)), nil
		}
	}

	status, err := recorder.Start(ctx, skillcompiler.StartOptions{
		ID:             p.RecordingID,
		Name:           p.Name,
		Source:         source,
		SessionID:      sessionID,
		BrowserSession: bSess,
		DesktopBackend: deps.DesktopBackend,
		WindowID:       p.WindowID,
		Application:    p.Application,
		Messages:       deps.Messages,
	})
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return jsonToolResponse(status)
}

func handleSkillRecorderStop(
	ctx context.Context,
	recorder *skillcompiler.RecorderManager,
	deps SkillRecorderDeps,
	sessionID string,
	p SkillRecorderParams,
) (fantasy.ToolResponse, error) {
	stopOpts := skillcompiler.StopOptions{
		RecordingID: strings.TrimSpace(p.RecordingID),
		Messages:    deps.Messages,
	}
	if deps.BrowserSession != nil {
		st := recorder.Status()
		if st.Active && (st.Source == skillcompiler.SourceBrowser || st.Source == skillcompiler.SourceMixed) {
			if bSess, err := deps.BrowserSession(ctx, sessionID); err == nil && bSess != nil {
				stopOpts.BrowserSession = bSess
			}
		}
	}
	rec, path, err := recorder.StopWithOptions(ctx, stopOpts)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return jsonToolResponse(map[string]any{
		"recording_id": rec.ID,
		"source":       rec.Source,
		"event_count":  len(rec.Events),
		"path":         path,
		"started_at":   rec.StartedAt,
		"stopped_at":   rec.StoppedAt,
	})
}

func handleSkillRecorderCompile(
	store *skillcompiler.Store,
	p SkillRecorderParams,
	nowFn func() time.Time,
) (fantasy.ToolResponse, error) {
	recID := strings.TrimSpace(p.RecordingID)
	if recID == "" {
		return fantasy.NewTextErrorResponse("recording_id is required for compile"), nil
	}
	rec, err := store.LoadRecording(recID)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	res, err := skillcompiler.CompileAndSave(store, rec, skillcompiler.CompileOptions{
		WorkflowID:  strings.TrimSpace(p.WorkflowID),
		Name:        strings.TrimSpace(p.Name),
		Description: strings.TrimSpace(p.Description),
		Now:         nowFn,
	})
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return jsonToolResponse(map[string]any{
		"workflow_id":   res.Workflow.ID,
		"version":       res.Workflow.Version,
		"source":        res.Workflow.Source,
		"step_count":    len(res.Workflow.Steps),
		"parameters":    res.Workflow.Parameters,
		"vault_refs":    res.Workflow.VaultRefs,
		"workflow_path": res.WorkflowAt,
		"recipe_path":   res.RecipeAt,
		"skill_path":    res.SkillAt,
	})
}

func handleSkillRecorderList(store *skillcompiler.Store) (fantasy.ToolResponse, error) {
	recs, err := store.ListRecordings()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	wfs, err := store.ListWorkflows()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	type recSummary struct {
		ID         string                   `json:"id"`
		Name       string                   `json:"name,omitempty"`
		Source     skillcompiler.SourceKind `json:"source"`
		EventCount int                      `json:"event_count"`
		StartedAt  time.Time                `json:"started_at"`
	}
	type wfSummary struct {
		ID          string                   `json:"id"`
		Name        string                   `json:"name"`
		Version     int                      `json:"version"`
		Source      skillcompiler.SourceKind `json:"source"`
		StepCount   int                      `json:"step_count"`
		ParamCount  int                      `json:"param_count"`
		VaultCount  int                      `json:"vault_ref_count"`
		SkillPath   string                   `json:"skill_path,omitempty"`
		RecipePath  string                   `json:"recipe_path,omitempty"`
		Description string                   `json:"description,omitempty"`
	}

	outRecs := make([]recSummary, 0, len(recs))
	for _, r := range recs {
		outRecs = append(outRecs, recSummary{
			ID:         r.ID,
			Name:       r.Name,
			Source:     r.Source,
			EventCount: len(r.Events),
			StartedAt:  r.StartedAt,
		})
	}
	outWFs := make([]wfSummary, 0, len(wfs))
	for _, w := range wfs {
		outWFs = append(outWFs, wfSummary{
			ID:          w.ID,
			Name:        w.Name,
			Version:     w.Version,
			Source:      w.Source,
			StepCount:   len(w.Steps),
			ParamCount:  len(w.Parameters),
			VaultCount:  len(w.VaultRefs),
			SkillPath:   w.SkillPath,
			RecipePath:  w.RecipePath,
			Description: w.Description,
		})
	}

	return jsonToolResponse(map[string]any{
		"recordings": outRecs,
		"workflows":  outWFs,
	})
}

func handleSkillRecorderReplay(
	ctx context.Context,
	replayer *skillcompiler.Replayer,
	deps SkillRecorderDeps,
	opts config.SkillCompilerOptions,
	sessionID string,
	p SkillRecorderParams,
	nowFn func() time.Time,
) (fantasy.ToolResponse, error) {
	wfID := strings.TrimSpace(p.WorkflowID)
	if wfID == "" {
		return fantasy.NewTextErrorResponse("workflow_id is required for replay"), nil
	}

	var bDriver skillcompiler.BrowserDriver
	if deps.BrowserDriver != nil {
		var err error
		bDriver, err = deps.BrowserDriver(ctx, sessionID)
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("browser driver unavailable: %v", err)), nil
		}
	} else if deps.BrowserSession != nil {
		if sess, err := deps.BrowserSession(ctx, sessionID); err == nil && sess != nil {
			bDriver = skillcompiler.NewBrowserDriver(sess)
		}
	}

	var dDriver skillcompiler.DesktopDriver
	if deps.DesktopDriver != nil {
		dDriver = deps.DesktopDriver(p.WindowID)
	} else if deps.DesktopBackend != nil {
		dDriver = skillcompiler.NewDesktopDriver(deps.DesktopBackend, p.WindowID)
	}

	var tDriver skillcompiler.TerminalDriver
	if opts.AllowTerminalReplay {
		if deps.TerminalDriver != nil {
			tDriver = deps.TerminalDriver
		} else if deps.WorkingDir != "" {
			tDriver = shellTerminalDriver{workingDir: deps.WorkingDir}
		}
	}

	var repair skillcompiler.RepairAgent
	if opts.ShouldAutoRepair() {
		repair = deps.RepairAgent
	}

	report, err := replayer.Replay(ctx, wfID, skillcompiler.ReplayOptions{
		Params:    p.Params,
		SessionID: sessionID,
		Browser:   bDriver,
		Desktop:   dDriver,
		Terminal:  tDriver,
		Vault:     deps.VaultProvider,
		Repair:    repair,
		Now:       nowFn,
	})
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	return jsonToolResponse(report)
}

func jsonToolResponse(v any) (fantasy.ToolResponse, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fantasy.ToolResponse{}, err
	}
	return fantasy.NewTextResponse(string(data)), nil
}

type shellTerminalDriver struct {
	workingDir string
}

func (d shellTerminalDriver) RunCommand(ctx context.Context, command string) error {
	sh := shell.NewShell(&shell.Options{WorkingDir: d.workingDir})
	_, stderr, err := sh.Exec(ctx, command)
	if err != nil {
		if msg := strings.TrimSpace(stderr); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}
