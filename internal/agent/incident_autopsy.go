package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/autopsy"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/rehearsal"
)

//go:embed templates/incident_autopsy_tool.md
var incidentAutopsyToolDescription string

// IncidentAutopsyToolName is the tool name registered on the coder agent.
const IncidentAutopsyToolName = "incident_autopsy"

// IncidentAutopsyParams is the input schema for the incident_autopsy tool.
type IncidentAutopsyParams struct {
	Action            string   `json:"action" enum:"start,status,report,cancel" description:"Action to perform: start, status, report, or cancel."`
	AutopsyID         string   `json:"autopsy_id,omitempty" description:"Autopsy run ID (required for status, report, and cancel)."`
	IncidentText      string   `json:"incident_text,omitempty" description:"For start: pasted stack trace, structured JSON log, Sentry event, or HAR JSON."`
	IncidentFile      string   `json:"incident_file,omitempty" description:"For start: path to a file containing the production failure payload."`
	ReproFilePath     string   `json:"repro_file_path,omitempty" description:"For start: optional project-relative path of a minimal failing reproduction test or script to write inside the rehearsal copy."`
	ReproFileContent  string   `json:"repro_file_content,omitempty" description:"For start: content of repro_file_path."`
	ReproCommand      string   `json:"repro_command,omitempty" description:"For start: command executed inside the rehearsal copy to reproduce the failure."`
	ExistingTests     []string `json:"existing_tests,omitempty" description:"For start: existing test commands that the completion gate requires to pass."`
	AllowedScope      []string `json:"allowed_scope,omitempty" description:"For start: optional list of allowed file/directory prefixes for the fix."`
	MaxReproAttempts  int      `json:"max_repro_attempts,omitempty" description:"For start: bounded reproduction attempts (default 3, max 10)."`
	HypothesisWorkers int      `json:"hypothesis_workers,omitempty" description:"For start: number of read-only hypothesis workers in the root-cause swarm (default 3, max 6)."`
	StartSwarm        *bool    `json:"start_swarm,omitempty" description:"For start: whether to launch the root-cause swarm automatically once reproduction is verified (default true)."`
}

// IncidentAutopsyMetadata accompanies the tool's compact summary response.
type IncidentAutopsyMetadata struct {
	AutopsyID      string `json:"autopsy_id"`
	Status         string `json:"status"`
	Format         string `json:"format,omitempty"`
	Flagged        bool   `json:"flagged,omitempty"`
	Verified       bool   `json:"verified,omitempty"`
	SwarmSessionID string `json:"swarm_session_id,omitempty"`
	ReportJSONPath string `json:"report_json_path,omitempty"`
	ReportMDPath   string `json:"report_markdown_path,omitempty"`
}

// coordinatorAutopsyServices keeps one autopsy.Service per coordinator without
// adding a field to the shared coordinator struct.
var coordinatorAutopsyServices sync.Map

// autopsyOptions returns the configured incident_autopsy options.
func (c *coordinator) autopsyOptions() config.IncidentAutopsyOptions {
	if c.cfg != nil {
		if cfg := c.cfg.Config(); cfg != nil && cfg.Options != nil {
			return cfg.Options.IncidentAutopsy
		}
	}
	return config.IncidentAutopsyOptions{}
}

// toolSwarmBridge adapts coordinator for tool-initiated swarm starts so
// incident_autopsy can launch its root-cause swarm from inside an active turn
// without relaxing the user-facing busy-turn guard on Coordinator.StartSwarm.
type toolSwarmBridge struct {
	c *coordinator
}

func (b toolSwarmBridge) StartSwarm(ctx context.Context, sessionID, task string) error {
	return b.c.startSwarmFromTool(ctx, sessionID, task)
}

func (b toolSwarmBridge) SwarmStatus(sessionID string) proto.SwarmStatus {
	return b.c.SwarmStatus(sessionID)
}

func (b toolSwarmBridge) StopSwarm(ctx context.Context, sessionID string) error {
	return b.c.StopSwarm(ctx, sessionID)
}

func (c *coordinator) autopsyService() *autopsy.Service {
	if existing, ok := coordinatorAutopsyServices.Load(c); ok {
		svc := existing.(*autopsy.Service)
		// Tools are rebuilt when the configuration changes; keep the
		// options current.
		svc.SetOptions(c.autopsyOptions())
		return svc
	}
	var root, dataDir string
	if c.cfg != nil {
		root = c.cfg.WorkingDir()
		if cfg := c.cfg.Config(); cfg != nil {
			dataDir = cfg.Options.DataDirectory
		}
	}
	svc := autopsy.NewService(root, dataDir, c.autopsyOptions())
	svc.Swarm = toolSwarmBridge{c: c}
	actual, _ := coordinatorAutopsyServices.LoadOrStore(c, svc)
	return actual.(*autopsy.Service)
}

// newIncidentAutopsyTools builds the incident_autopsy tool wired to the
// coordinator's existing swarm machinery.
func (c *coordinator) newIncidentAutopsyTools() []fantasy.AgentTool {
	return []fantasy.AgentTool{
		NewIncidentAutopsyTool(c.autopsyService()),
	}
}

// NewIncidentAutopsyTool builds the incident_autopsy tool backed by svc.
func NewIncidentAutopsyTool(svc *autopsy.Service) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		IncidentAutopsyToolName,
		incidentAutopsyToolDescription,
		func(ctx context.Context, params IncidentAutopsyParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if svc == nil {
				return fantasy.NewTextErrorResponse("incident_autopsy service is not configured"), nil
			}
			action := strings.ToLower(strings.TrimSpace(params.Action))
			switch action {
			case "start":
				return handleAutopsyStart(ctx, svc, params)
			case "status":
				return handleAutopsyStatus(svc, params.AutopsyID)
			case "report":
				return handleAutopsyReport(svc, params.AutopsyID)
			case "cancel":
				return handleAutopsyCancel(ctx, svc, params.AutopsyID)
			default:
				return fantasy.NewTextErrorResponse("action must be one of: start, status, report, cancel"), nil
			}
		},
	)
}

func handleAutopsyStart(ctx context.Context, svc *autopsy.Service, p IncidentAutopsyParams) (fantasy.ToolResponse, error) {
	startSwarm := true
	if p.StartSwarm != nil {
		startSwarm = *p.StartSwarm
	}
	var cand *autopsy.ReproCandidate
	if strings.TrimSpace(p.ReproCommand) != "" || strings.TrimSpace(p.ReproFilePath) != "" {
		cand = &autopsy.ReproCandidate{
			File: rehearsal.File{
				Path:    strings.TrimSpace(p.ReproFilePath),
				Content: p.ReproFileContent,
			},
			Command:     strings.TrimSpace(p.ReproCommand),
			Description: "caller-supplied reproduction",
		}
	}
	sessionID := tools.GetSessionFromContext(ctx)
	rep, err := svc.Start(ctx, autopsy.StartRequest{
		SessionID:         sessionID,
		IncidentText:      p.IncidentText,
		IncidentFile:      p.IncidentFile,
		ReproCandidate:    cand,
		ExistingTests:     p.ExistingTests,
		AllowedScope:      p.AllowedScope,
		MaxReproAttempts:  p.MaxReproAttempts,
		HypothesisWorkers: p.HypothesisWorkers,
		StartSwarm:        startSwarm,
	})
	if err != nil && rep == nil {
		return fantasy.NewTextErrorResponse("Failed to start incident autopsy: " + err.Error()), nil
	}
	return autopsyResponse(formatAutopsySummary(rep), rep), nil
}

func handleAutopsyStatus(svc *autopsy.Service, id string) (fantasy.ToolResponse, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return fantasy.NewTextErrorResponse("autopsy_id is required for action=status"), nil
	}
	rep, err := svc.Status(id)
	if err != nil {
		return fantasy.NewTextErrorResponse("Failed to load autopsy status: " + err.Error()), nil
	}
	return autopsyResponse(formatAutopsySummary(rep), rep), nil
}

func handleAutopsyReport(svc *autopsy.Service, id string) (fantasy.ToolResponse, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return fantasy.NewTextErrorResponse("autopsy_id is required for action=report"), nil
	}
	rep, err := svc.Status(id)
	if err != nil {
		return fantasy.NewTextErrorResponse("Failed to load autopsy report: " + err.Error()), nil
	}
	return autopsyResponse(autopsy.RenderMarkdown(*rep), rep), nil
}

func handleAutopsyCancel(ctx context.Context, svc *autopsy.Service, id string) (fantasy.ToolResponse, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return fantasy.NewTextErrorResponse("autopsy_id is required for action=cancel"), nil
	}
	rep, err := svc.Cancel(ctx, id)
	if err != nil {
		return fantasy.NewTextErrorResponse("Failed to cancel autopsy: " + err.Error()), nil
	}
	return autopsyResponse(formatAutopsySummary(rep), rep), nil
}

func autopsyResponse(text string, rep *autopsy.Report) fantasy.ToolResponse {
	meta := IncidentAutopsyMetadata{
		AutopsyID:      rep.ID,
		Status:         string(rep.Status),
		Format:         string(rep.Incident.Format),
		Flagged:        rep.Incident.Flagged,
		Verified:       rep.Reproduction.Verified,
		SwarmSessionID: rep.SwarmSessionID,
		ReportJSONPath: rep.ReportJSONPath,
		ReportMDPath:   rep.ReportMDPath,
	}
	resp := fantasy.NewTextResponse(text)
	if raw, err := json.Marshal(meta); err == nil {
		resp.Metadata = string(raw)
	}
	return resp
}

func formatAutopsySummary(rep *autopsy.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Incident Autopsy %s [%s]\n", rep.ID, rep.Status)
	fmt.Fprintf(&b, "- Format: %s (flagged=%t)\n", rep.Incident.Format, rep.Incident.Flagged)
	if rep.Incident.Signature.Canonical != "" {
		fmt.Fprintf(&b, "- Signature: %s\n", rep.Incident.Signature.Canonical)
	}
	fmt.Fprintf(&b, "- Reproduction verified: %t (%d/%d attempts)\n",
		rep.Reproduction.Verified, len(rep.Reproduction.Attempts), rep.Reproduction.MaxAttempts)
	if rep.SwarmSessionID != "" {
		fmt.Fprintf(&b, "- Swarm session: %s\n", rep.SwarmSessionID)
	}
	if len(rep.Hypotheses) > 0 {
		fmt.Fprintf(&b, "- Hypotheses recorded: %d\n", len(rep.Hypotheses))
	}
	if rep.RootCause.Summary != "" {
		fmt.Fprintf(&b, "- Root cause: %s\n", rep.RootCause.Summary)
	}
	if rep.Error != "" {
		fmt.Fprintf(&b, "- Error: %s\n", rep.Error)
	}
	if rep.ReportMDPath != "" {
		fmt.Fprintf(&b, "- Report (Markdown): %s\n", rep.ReportMDPath)
	}
	if rep.ReportJSONPath != "" {
		fmt.Fprintf(&b, "- Report (JSON): %s\n", rep.ReportJSONPath)
	}
	return b.String()
}
