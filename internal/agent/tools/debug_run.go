package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

const DebugRunToolName = "debug_run"

//go:embed debug_run.md
var debugRunDescription string

var debugRunActions = []string{
	"analyze", "logs", "repro", "command", "git", "bisect", "scan", "environment", "dap", "verify",
	"symbolize", "minidump",
}

// DebugRunParams executes one diagnostic run through the workspace debug lab.
type DebugRunParams struct {
	Action          string            `json:"action" description:"analyze (stack/error text or file), logs, repro, command, git, bisect, scan, environment, dap, verify, symbolize (native DWARF/Go symbol lookup) or minidump (native crash dump parse/symbolize)."`
	CaseID          string            `json:"case_id,omitempty" description:"Case id to attach evidence to; omitted for analyze/logs/scan/environment/dap/repro/command auto-creates a case."`
	Text            string            `json:"text,omitempty" description:"analyze/logs: inline error text, stack trace or log excerpt; symbolize: trace text containing 0x addresses to resolve."`
	File            string            `json:"file,omitempty" description:"analyze/logs: workspace-relative text/log file (alternative to text); symbolize: workspace-relative binary (ELF/PE/Mach-O); minidump: workspace-relative .dmp file."`
	Language        string            `json:"language,omitempty" description:"Language hint: go, javascript, typescript, python, java, kotlin, dotnet, rust, c, cpp, ruby, php."`
	Argv            []string          `json:"argv,omitempty" description:"command/repro/bisect/verify: literal executable and arguments (preferred; no shell)."`
	Shell           string            `json:"shell,omitempty" description:"command/repro/bisect/verify: shell command string when argv is not suitable."`
	Stdin           string            `json:"stdin,omitempty" description:"command/repro/bisect/verify: optional stdin text (max 64 KiB)."`
	Env             map[string]string `json:"env,omitempty" description:"command/repro/bisect/verify: extra environment variables for the child process (never stored in records)."`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty" description:"command/repro/bisect/verify: timeout per command, 1-300 (default 60)."`
	ExpectedExit    *int              `json:"expected_exit,omitempty" description:"repro/verify: expected exit code (repro defaults to nonzero failure, verify defaults to 0)."`
	FailureMarker   string            `json:"failure_marker,omitempty" description:"repro/verify: literal output substring that identifies the failure (must be present for repro, absent for verify)."`
	Paths           []string          `json:"paths,omitempty" description:"git: optional files to rank; dap: optional workspace binary paths for native frame symbolization; minidump: optional module search dirs."`
	Since           string            `json:"since,omitempty" description:"git: optional --since date/expression."`
	Good            string            `json:"good,omitempty" description:"bisect: known-good revision (required for bisect)."`
	Bad             string            `json:"bad,omitempty" description:"bisect: known-bad revision (required for bisect)."`
	MaxSteps        int               `json:"max_steps,omitempty" description:"bisect: maximum test steps, 1-32 (default 20)."`
	InvestigationID string            `json:"investigation_id,omitempty" description:"dap: existing debug_investigate investigation id to import."`
	Categories      []string          `json:"categories,omitempty" description:"scan: optional category or rule filter (e.g. concurrency, nil-deref, error-handling)."`
	Addresses       []string          `json:"addresses,omitempty" description:"symbolize: addresses to resolve (0x..., module+0x..., or decimal)."`
	Base            uint64            `json:"base,omitempty" description:"symbolize: load base of a relocated module; addresses are then treated as runtime addresses."`
	Note            string            `json:"note,omitempty" description:"Optional note for the run."`
}

// DebugRunResponseMetadata summarizes the diagnostic run.
type DebugRunResponseMetadata struct {
	Action     string `json:"action"`
	CaseID     string `json:"case_id,omitempty"`
	RunID      string `json:"run_id"`
	Status     string `json:"status"`
	Evidence   int    `json:"evidence"`
	Reproduced *bool  `json:"reproduced,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
}

// NewDebugRunTool builds the diagnostic run tool.
func NewDebugRunTool(perms permission.Service, root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(DebugRunToolName, debugRunDescription, func(ctx context.Context, p DebugRunParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			return fantasy.NewTextErrorResponse("action is required: analyze, logs, repro, command, git, bisect, scan, environment, dap, verify, symbolize or minidump"), nil
		}
		kind, err := debugops.NormalizeRunKind(action)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if msg := validateDebugRunParams(kind, p); msg != "" {
			return fantasy.NewTextErrorResponse(msg), nil
		}
		svc := debugops.NewService(root)
		if id := strings.TrimSpace(p.CaseID); id != "" && !strings.EqualFold(id, "latest") {
			if _, loadErr := svc.Store().LoadCase(id); loadErr != nil {
				return fantasy.NewTextErrorResponse(loadErr.Error()), nil
			}
		}
		if kind == debugops.RunDAP {
			if _, loadErr := debugops.LoadDAPInvestigation(root, p.InvestigationID); loadErr != nil {
				return fantasy.NewTextErrorResponse(loadErr.Error()), nil
			}
		}
		if perms == nil {
			return fantasy.NewTextErrorResponse("permission service is unavailable"), nil
		}
		ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    DebugRunToolName,
			Action:      kind,
			Description: debugRunPermissionDescription(kind, p),
			Params:      p,
		})
		if permErr != nil {
			return fantasy.ToolResponse{}, permErr
		}
		if !ok {
			return NewPermissionDeniedResponse(perms), nil
		}
		req := debugops.RunRequest{
			Kind: kind, CaseID: strings.TrimSpace(p.CaseID), Note: p.Note,
			Text: p.Text, File: p.File, Language: p.Language,
			Argv: p.Argv, Shell: p.Shell, Stdin: p.Stdin, Env: p.Env,
			TimeoutSeconds: p.TimeoutSeconds, ExpectedExit: p.ExpectedExit, FailureMarker: p.FailureMarker,
			Paths: p.Paths, Since: p.Since, Good: p.Good, Bad: p.Bad, MaxSteps: p.MaxSteps,
			InvestigationID: p.InvestigationID, Categories: p.Categories,
			Addresses: p.Addresses, Base: p.Base,
		}
		outcome, runErr := svc.Run(ctx, req)
		if runErr != nil {
			return fantasy.NewTextErrorResponse(runErr.Error()), nil
		}
		rendered := debugops.RenderRunMarkdown(outcome.Run, outcome.Case)
		rendered = truncateDebugText(rendered, 30000)
		meta := DebugRunResponseMetadata{
			Action: kind, CaseID: outcome.Run.CaseID, RunID: outcome.Run.ID, Status: outcome.Run.Status,
			Evidence: len(outcome.Run.EvidenceIDs), Reproduced: outcome.Run.Reproduced, ExitCode: outcome.Run.ExitCode,
		}
		return fantasy.WithResponseMetadata(fantasy.NewTextResponse(rendered), meta), nil
	})
}

func validateDebugRunParams(kind string, p DebugRunParams) string {
	hasText := strings.TrimSpace(p.Text) != ""
	hasFile := strings.TrimSpace(p.File) != ""
	hasCommand := len(p.Argv) > 0 || strings.TrimSpace(p.Shell) != ""
	switch kind {
	case debugops.RunAnalyze, debugops.RunLogs:
		if hasText && hasFile {
			return "provide either text or file, not both"
		}
		if !hasText && !hasFile {
			return kind + " requires text or a workspace-relative file"
		}
	case debugops.RunCommand, debugops.RunRepro:
		if !hasCommand {
			return kind + " requires argv or shell"
		}
	case debugops.RunVerify:
		if strings.TrimSpace(p.CaseID) == "" {
			return "verify requires case_id"
		}
		if !hasCommand {
			return "verify requires argv or shell"
		}
	case debugops.RunGit:
		if strings.TrimSpace(p.CaseID) == "" {
			return "git requires case_id"
		}
	case debugops.RunBisect:
		if strings.TrimSpace(p.CaseID) == "" {
			return "bisect requires case_id"
		}
		if strings.TrimSpace(p.Good) == "" || strings.TrimSpace(p.Bad) == "" {
			return "bisect requires good and bad revisions"
		}
		if !hasCommand {
			return "bisect requires a failure-predicate command (argv or shell)"
		}
	case debugops.RunDAP:
		if strings.TrimSpace(p.InvestigationID) == "" {
			return "dap requires investigation_id"
		}
	case debugops.RunSymbolize:
		if !hasFile {
			return "symbolize requires a workspace-relative binary in file"
		}
		if len(p.Addresses) == 0 && !strings.Contains(strings.ToLower(p.Text), "0x") {
			return "symbolize requires addresses or text containing 0x addresses"
		}
	case debugops.RunMinidump:
		if !hasFile {
			return "minidump requires a workspace-relative .dmp file in file"
		}
		if hasText {
			return "minidump reads the dump from file; do not pass text"
		}
	}
	return ""
}

func debugRunPermissionDescription(kind string, p DebugRunParams) string {
	switch kind {
	case debugops.RunAnalyze, debugops.RunLogs:
		if p.File != "" {
			return fmt.Sprintf("Analyze debug %s from %s", kind, p.File)
		}
		return fmt.Sprintf("Analyze debug %s text", kind)
	case debugops.RunScan:
		return "Scan workspace for bug-pattern leads"
	case debugops.RunEnvironment:
		return "Collect workspace environment snapshot"
	case debugops.RunDAP:
		return "Import DAP investigation " + p.InvestigationID
	case debugops.RunSymbolize:
		return fmt.Sprintf("Symbolize addresses in %s using native DWARF/Go symbols", p.File)
	case debugops.RunMinidump:
		return "Parse and symbolize minidump " + p.File
	case debugops.RunGit:
		return "Rank suspect commits from git history"
	case debugops.RunBisect:
		return fmt.Sprintf("Run git bisect %s..%s with a test command", p.Good, p.Bad)
	case debugops.RunVerify:
		return "Run verification command for debug case"
	default:
		cmd := strings.TrimSpace(p.Shell)
		if len(p.Argv) > 0 {
			cmd = strings.Join(p.Argv, " ")
		}
		if len(cmd) > 160 {
			cmd = cmd[:160] + "…"
		}
		return fmt.Sprintf("Run debug %s command: %s", kind, cmd)
	}
}

func truncateDebugText(text string, maxRunes int) string {
	if maxRunes <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "\n[truncated; use debug_results with a narrower query]"
}
