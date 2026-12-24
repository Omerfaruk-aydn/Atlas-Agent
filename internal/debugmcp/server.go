// Package debugmcp exposes Atlas's evidence-backed debug workbench over the
// Model Context Protocol so external agents can use the same bug cases,
// hypotheses, diagnostic runs, git bisect and reports as ATLAS.
package debugmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/debugops"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options configures the debug MCP server.
type Options struct {
	// Root is the workspace whose .atlas/debug state is used.
	Root string
	// AllowWrite permits case mutations and diagnostic runs. Without it the
	// server serves inspection and reference lookups only.
	AllowWrite bool
	// Version is reported as the server implementation version.
	Version string
}

// Server is an MCP server over one workspace's debug lab.
type Server struct {
	root       string
	allowWrite bool
	mcp        *mcp.Server
}

// New builds the debug MCP server and registers its tools.
func New(opts Options) *Server {
	ver := opts.Version
	if ver == "" {
		ver = version.Version
	}
	s := &Server{root: opts.Root, allowWrite: opts.AllowWrite}
	instructions := "Evidence-backed debugging workbench for one workspace (.atlas/debug). " +
		"Workflow: debug_case new -> debug_run analyze/logs/repro/git/bisect/dap/scan/environment/symbolize/minidump -> " +
		"debug_case hypothesis_add/evidence_add/hypothesis_decide/rootcause_set/fix_set -> " +
		"debug_run verify -> debug_case report. Observations and suggestions are not conclusions; " +
		"confirm root causes only with recorded evidence ids and verify fixes against the original reproducer."
	if !opts.AllowWrite {
		instructions += " This server is read-only: mutations and diagnostic runs require starting it with --allow-write."
	}
	s.mcp = mcp.NewServer(&mcp.Implementation{
		Name:    "atlas-debug",
		Title:   "ATLAS Debug",
		Version: ver,
	}, &mcp.ServerOptions{Instructions: instructions})
	s.registerTools()
	return s
}

// Run serves MCP on transport until the client disconnects or ctx ends.
func (s *Server) Run(ctx context.Context, transport mcp.Transport) error {
	return s.mcp.Run(ctx, transport)
}

func (s *Server) service() *debugops.Service { return debugops.NewService(s.root) }

type errorPayload struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func success(v any) (*mcp.CallToolResult, any, error) {
	if text, ok := v.(string); ok {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return failure(err)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: v,
	}, nil, nil
}

func failure(err error) (*mcp.CallToolResult, any, error) {
	if err == nil {
		err = fmt.Errorf("unknown error")
	}
	payload := errorPayload{Error: err.Error(), Code: classifyError(err)}
	encoded, _ := json.Marshal(payload)
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: payload,
	}, nil, nil
}

func classifyError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "allow-write"):
		return "write_disabled"
	case strings.Contains(msg, "not found"):
		return "not_found"
	case strings.Contains(msg, "requires"):
		return "missing_input"
	case strings.Contains(msg, "unknown action"), strings.Contains(msg, "invalid"):
		return "invalid_request"
	}
	return "failed"
}

func toolAnnotations(title string) *mcp.ToolAnnotations {
	falseVal := false
	return &mcp.ToolAnnotations{Title: title, DestructiveHint: &falseVal, OpenWorldHint: &falseVal}
}

// CaseInput is the input for the debug_case tool.
type CaseInput struct {
	Action           string                       `json:"action,omitempty" jsonschema:"list (default), show, runs, run, new, update, note, evidence_add, hypothesis_add, hypothesis_decide, rootcause_set, fix_set, delete, similar, report, reference or dap_list."`
	CaseID           string                       `json:"case_id,omitempty" jsonschema:"Case id (or latest)."`
	RunID            string                       `json:"run_id,omitempty" jsonschema:"Run id (or latest) for action run."`
	Title            string                       `json:"title,omitempty" jsonschema:"Case title."`
	Summary          string                       `json:"summary,omitempty" jsonschema:"Case summary."`
	Status           string                       `json:"status,omitempty" jsonschema:"open, investigating, root_cause_found, fix_proposed, fixed, verified, wontfix or duplicate."`
	Severity         string                       `json:"severity,omitempty" jsonschema:"critical, high, medium, low or info."`
	Language         string                       `json:"language,omitempty" jsonschema:"Language hint."`
	Component        string                       `json:"component,omitempty" jsonschema:"Affected component."`
	Environment      string                       `json:"environment,omitempty" jsonschema:"Environment details."`
	Revision         string                       `json:"revision,omitempty" jsonschema:"Git commit or version."`
	ReproCommand     string                       `json:"repro_command,omitempty" jsonschema:"Reproduction command or request."`
	Trigger          string                       `json:"trigger,omitempty" jsonschema:"Trigger input or sequence."`
	Expected         string                       `json:"expected,omitempty" jsonschema:"Expected behavior."`
	Actual           string                       `json:"actual,omitempty" jsonschema:"Observed behavior."`
	Error            string                       `json:"error,omitempty" jsonschema:"Exact error text or stack trace."`
	Tags             []string                     `json:"tags,omitempty" jsonschema:"Tags for grouping."`
	DuplicateOf      string                       `json:"duplicate_of,omitempty" jsonschema:"Case id this case duplicates."`
	RelatedCases     []string                     `json:"related_cases,omitempty" jsonschema:"Related case ids."`
	Files            []string                     `json:"files,omitempty" jsonschema:"Linked files."`
	Commits          []string                     `json:"commits,omitempty" jsonschema:"Linked commit hashes."`
	URLs             []string                     `json:"urls,omitempty" jsonschema:"Linked URLs."`
	InvestigationIDs []string                     `json:"investigation_ids,omitempty" jsonschema:"Linked DAP investigation ids."`
	Note             string                       `json:"note,omitempty" jsonschema:"Note text for action note."`
	Evidence         *debugops.EvidenceInput      `json:"evidence,omitempty" jsonschema:"Evidence for evidence_add."`
	Hypothesis       *debugops.HypothesisInput    `json:"hypothesis,omitempty" jsonschema:"Hypothesis for hypothesis_add."`
	HypothesisID     string                       `json:"hypothesis_id,omitempty" jsonschema:"Hypothesis id for hypothesis_decide."`
	Decision         *debugops.HypothesisDecision `json:"decision,omitempty" jsonschema:"Decision for hypothesis_decide."`
	RootCause        *debugops.RootCauseInput     `json:"root_cause,omitempty" jsonschema:"Root cause for rootcause_set."`
	Fix              *debugops.FixInput           `json:"fix,omitempty" jsonschema:"Fix for fix_set."`
	Format           string                       `json:"format,omitempty" jsonschema:"Report format: md (default), html or json, or output format."`
	StatusFilter     string                       `json:"status_filter,omitempty" jsonschema:"Filter list by status."`
	SeverityFilter   string                       `json:"severity_filter,omitempty" jsonschema:"Filter list by severity."`
	Query            string                       `json:"query,omitempty" jsonschema:"Search text for list or reference."`
	Topic            string                       `json:"topic,omitempty" jsonschema:"Reference topic id."`
	Limit            int                          `json:"limit,omitempty" jsonschema:"Max items, 1-100."`
}

// RunInput is the input for the debug_run tool.
type RunInput struct {
	Action          string            `json:"action" jsonschema:"analyze, logs, repro, command, git, bisect, scan, environment, dap, verify, symbolize or minidump."`
	CaseID          string            `json:"case_id,omitempty" jsonschema:"Case id to attach evidence to."`
	Text            string            `json:"text,omitempty" jsonschema:"Inline error/stack/log text."`
	File            string            `json:"file,omitempty" jsonschema:"Workspace-relative input file."`
	Language        string            `json:"language,omitempty" jsonschema:"Language hint."`
	Argv            []string          `json:"argv,omitempty" jsonschema:"Executable and arguments for command/repro/bisect/verify."`
	Shell           string            `json:"shell,omitempty" jsonschema:"Shell command when argv is unsuitable."`
	Stdin           string            `json:"stdin,omitempty" jsonschema:"Stdin text."`
	Env             map[string]string `json:"env,omitempty" jsonschema:"Extra environment variables for the child process."`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty" jsonschema:"Timeout per command in seconds (1-300)."`
	ExpectedExit    *int              `json:"expected_exit,omitempty" jsonschema:"Expected exit code for repro/verify."`
	FailureMarker   string            `json:"failure_marker,omitempty" jsonschema:"Literal output marker for repro/verify."`
	Paths           []string          `json:"paths,omitempty" jsonschema:"Files for git suspect analysis."`
	Since           string            `json:"since,omitempty" jsonschema:"Git --since value."`
	Good            string            `json:"good,omitempty" jsonschema:"Known-good revision for bisect."`
	Bad             string            `json:"bad,omitempty" jsonschema:"Known-bad revision for bisect."`
	MaxSteps        int               `json:"max_steps,omitempty" jsonschema:"Max bisect steps (1-32)."`
	InvestigationID string            `json:"investigation_id,omitempty" jsonschema:"DAP investigation id to import."`
	Categories      []string          `json:"categories,omitempty" jsonschema:"Scan category filter."`
	Addresses       []string          `json:"addresses,omitempty" jsonschema:"symbolize: addresses to resolve."`
	Base            uint64            `json:"base,omitempty" jsonschema:"symbolize: module load base for relocated addresses."`
	Note            string            `json:"note,omitempty" jsonschema:"Optional note."`
}

func (s *Server) registerTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "debug_case",
		Description: "Read or update the workspace debug lab (.atlas/debug): bug cases, hashed evidence, " +
			"falsifiable hypotheses, proven root causes, fixes, verification, reports and built-in debugging " +
			"playbooks. Supported verdicts require evidence ids; confirmed root causes require evidence. " +
			"Read actions (list, show, runs, run, similar, report, reference, dap_list) work in read-only mode; " +
			"mutations require --allow-write.",
		Annotations: toolAnnotations("Manage debug cases and reports"),
	}, s.handleCase)

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "debug_run",
		Description: "Run one bounded diagnostic step in the workspace debug lab: analyze stack traces/errors, " +
			"analyze logs, reproduce a failure command, run a command, rank git suspect commits, run automated " +
			"git bisect (always reset), scan for bug-pattern leads, collect an environment snapshot, import a " +
			"debug_investigate DAP investigation, symbolize binaries via native DWARF/Go symbols, parse and " +
			"symbolize minidump crash reports or verify a fix. Requires --allow-write.",
		Annotations: toolAnnotations("Run debug diagnostics"),
	}, s.handleRun)
}

func (s *Server) handleRun(ctx context.Context, _ *mcp.CallToolRequest, in RunInput) (*mcp.CallToolResult, any, error) {
	if !s.allowWrite {
		return failure(fmt.Errorf("debug_run requires the MCP server to be started with --allow-write"))
	}
	kind, err := debugops.NormalizeRunKind(in.Action)
	if err != nil {
		return failure(err)
	}
	svc := s.service()
	outcome, err := svc.Run(ctx, debugops.RunRequest{
		Kind: kind, CaseID: strings.TrimSpace(in.CaseID),
		Text: in.Text, File: in.File, Language: in.Language,
		Argv: in.Argv, Shell: in.Shell, Stdin: in.Stdin, Env: in.Env,
		TimeoutSeconds: in.TimeoutSeconds, ExpectedExit: in.ExpectedExit, FailureMarker: in.FailureMarker,
		Paths: in.Paths, Since: in.Since, Good: in.Good, Bad: in.Bad, MaxSteps: in.MaxSteps,
		InvestigationID: in.InvestigationID, Categories: in.Categories, Note: in.Note,
		Addresses: in.Addresses, Base: in.Base,
	})
	if err != nil {
		return failure(err)
	}
	rendered := debugops.RenderRunMarkdown(outcome.Run, outcome.Case)
	if runes := []rune(rendered); len(runes) > 40000 {
		rendered = string(runes[:40000]) + "\n[truncated]"
	}
	return success(rendered)
}

func (s *Server) handleCase(_ context.Context, _ *mcp.CallToolRequest, in CaseInput) (*mcp.CallToolResult, any, error) {
	svc := s.service()
	store := svc.Store()
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "list"
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	readActions := map[string]bool{"list": true, "cases": true, "show": true, "case": true, "runs": true, "run": true, "similar": true, "report": true, "reference": true, "dap_list": true}
	mutations := map[string]bool{"new": true, "update": true, "note": true, "evidence_add": true, "hypothesis_add": true, "hypothesis_decide": true, "rootcause_set": true, "fix_set": true, "delete": true}
	if !readActions[action] && !mutations[action] {
		return failure(fmt.Errorf("unknown action %q", in.Action))
	}
	if mutations[action] && !s.allowWrite {
		return failure(fmt.Errorf("debug case mutations require the MCP server to be started with --allow-write"))
	}
	switch action {
	case "list", "cases":
		cases, err := store.ListCases(debugops.MaxCasesList)
		if err != nil {
			return failure(err)
		}
		cases = debugops.FilterCases(cases, in.StatusFilter, in.SeverityFilter, "", in.Query)
		if len(cases) > limit {
			cases = cases[:limit]
		}
		return success(map[string]any{"cases": cases, "count": len(cases)})
	case "show", "case":
		id := caseOrDefault(in.CaseID)
		c, err := store.LoadCase(id)
		if err != nil {
			return failure(err)
		}
		runs := []debugops.Run{}
		for i := len(c.Runs) - 1; i >= 0 && len(runs) < 5; i-- {
			if run, runErr := store.LoadRun(c.Runs[i]); runErr == nil {
				runs = append(runs, run)
			}
		}
		return success(map[string]any{"case": c, "runs": runs})
	case "runs":
		caseID := strings.TrimSpace(in.CaseID)
		if strings.EqualFold(caseID, "latest") {
			if c, err := store.LoadCase("latest"); err == nil {
				caseID = c.ID
			}
		}
		runs, err := store.ListRuns(caseID, limit)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"runs": runs, "count": len(runs)})
	case "run":
		runID := strings.TrimSpace(in.RunID)
		if runID == "" {
			runID = "latest"
		}
		run, err := store.LoadRun(runID)
		if err != nil {
			return failure(err)
		}
		var c *debugops.Case
		if loaded, err := store.LoadCase(run.CaseID); err == nil {
			c = loaded
		}
		return success(truncate(debugops.RenderRunMarkdown(run, c), 40000))
	case "report":
		rendered, err := svc.Report(caseOrDefault(in.CaseID), in.Format)
		if err != nil {
			return failure(err)
		}
		return success(truncate(rendered, 40000))
	case "similar":
		cases, err := svc.SimilarCases(in.CaseID, limit)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"similar": cases, "count": len(cases)})
	case "reference":
		if topic := strings.TrimSpace(in.Topic); topic != "" {
			t, ok := debugops.FindTopic(topic)
			if !ok {
				return failure(fmt.Errorf("unknown debug reference topic %q", topic))
			}
			return success(t)
		}
		return success(map[string]any{"topics": debugops.SearchTopics(in.Query, limit)})
	case "dap_list":
		return success(map[string]any{"investigations": debugops.DAPInvestigations(s.root)})
	case "new":
		c, err := svc.CreateCase(debugops.CaseInput{
			Title: in.Title, Summary: in.Summary, Severity: in.Severity, Language: in.Language,
			Component: in.Component, Environment: in.Environment, Revision: in.Revision,
			ReproCommand: in.ReproCommand, Trigger: in.Trigger, Expected: in.Expected,
			Actual: in.Actual, Error: in.Error, Tags: in.Tags, DuplicateOf: in.DuplicateOf,
		})
		if err != nil {
			return failure(err)
		}
		return success(c)
	case "update":
		update := debugops.CaseUpdate{}
		if in.Title != "" {
			v := in.Title
			update.Title = &v
		}
		if in.Summary != "" {
			v := in.Summary
			update.Summary = &v
		}
		if in.Status != "" {
			v := in.Status
			update.Status = &v
		}
		if in.Severity != "" {
			v := in.Severity
			update.Severity = &v
		}
		if in.Language != "" {
			v := in.Language
			update.Language = &v
		}
		if in.Component != "" {
			v := in.Component
			update.Component = &v
		}
		if in.Environment != "" {
			v := in.Environment
			update.Environment = &v
		}
		if in.Revision != "" {
			v := in.Revision
			update.Revision = &v
		}
		if in.ReproCommand != "" {
			v := in.ReproCommand
			update.ReproCommand = &v
		}
		if in.Trigger != "" {
			v := in.Trigger
			update.Trigger = &v
		}
		if in.Expected != "" {
			v := in.Expected
			update.Expected = &v
		}
		if in.Actual != "" {
			v := in.Actual
			update.Actual = &v
		}
		if in.Error != "" {
			v := in.Error
			update.Error = &v
		}
		if in.DuplicateOf != "" {
			v := in.DuplicateOf
			update.DuplicateOf = &v
		}
		if len(in.Tags) > 0 {
			v := in.Tags
			update.Tags = &v
		}
		if len(in.RelatedCases) > 0 {
			v := in.RelatedCases
			update.RelatedCases = &v
		}
		if len(in.Files) > 0 {
			v := in.Files
			update.Files = &v
		}
		if len(in.Commits) > 0 {
			v := in.Commits
			update.Commits = &v
		}
		if len(in.URLs) > 0 {
			v := in.URLs
			update.URLs = &v
		}
		if len(in.InvestigationIDs) > 0 {
			v := in.InvestigationIDs
			update.InvestigationIDs = &v
		}
		c, err := svc.UpdateCase(in.CaseID, update)
		if err != nil {
			return failure(err)
		}
		return success(c)
	case "note":
		c, err := svc.AddNote(in.CaseID, in.Note)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "notes": len(c.Notes)})
	case "evidence_add":
		if in.Evidence == nil {
			return failure(fmt.Errorf("evidence is required for evidence_add"))
		}
		c, ev, err := svc.AddEvidence(in.CaseID, *in.Evidence)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "evidence": ev, "evidence_count": len(c.Evidence)})
	case "hypothesis_add":
		if in.Hypothesis == nil {
			return failure(fmt.Errorf("hypothesis is required for hypothesis_add"))
		}
		c, h, err := svc.AddHypothesis(in.CaseID, *in.Hypothesis)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "hypothesis": h})
	case "hypothesis_decide":
		if in.Decision == nil {
			return failure(fmt.Errorf("decision is required for hypothesis_decide"))
		}
		c, h, err := svc.DecideHypothesis(in.CaseID, in.HypothesisID, *in.Decision)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "hypothesis": h})
	case "rootcause_set":
		if in.RootCause == nil {
			return failure(fmt.Errorf("root_cause is required for rootcause_set"))
		}
		c, rc, err := svc.SetRootCause(in.CaseID, *in.RootCause)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "status": c.Status, "root_cause": rc})
	case "fix_set":
		if in.Fix == nil {
			return failure(fmt.Errorf("fix is required for fix_set"))
		}
		c, fix, err := svc.SetFix(in.CaseID, *in.Fix)
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{"case_id": c.ID, "status": c.Status, "fix": fix})
	case "delete":
		if err := svc.DeleteCase(in.CaseID); err != nil {
			return failure(err)
		}
		return success(map[string]any{"deleted": in.CaseID})
	}
	return failure(fmt.Errorf("unsupported action %q", in.Action))
}

func caseOrDefault(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return "latest"
	}
	return id
}

func truncate(text string, maxRunes int) string {
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "\n[truncated]"
}
