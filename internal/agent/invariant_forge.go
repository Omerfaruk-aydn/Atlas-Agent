package agent

import (
	"context"
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/invariantforge"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

//go:embed templates/invariant_forge_tool.md
var invariantForgeToolDescription string

// InvariantForgeToolName is the name of the invariant forge tool.
const InvariantForgeToolName = "invariant_forge"

// InvariantForgeProposal is one agent-written invariant.
type InvariantForgeProposal struct {
	Function    string   `json:"function" description:"Changed function the property is about (Name or Recv.Name)."`
	Name        string   `json:"name" description:"Short identifier, letters and digits only."`
	Description string   `json:"description,omitempty" description:"The invariant in one sentence."`
	Code        string   `json:"code" description:"Go: TestForge*/FuzzForge* functions (no package clause, no imports). Python: test_forge_* pytest functions using hypothesis. TypeScript: test('forge <name>', ...) calls."`
	Imports     []string `json:"imports,omitempty" description:"Extra Go import paths, Python import lines or TypeScript import statements."`
}

// InvariantForgeParams is the input schema of the invariant_forge tool.
type InvariantForgeParams struct {
	Action                string                   `json:"action" enum:"analyze,generate,validate,report" description:"analyze: detect changed functions and derive invariants. generate: add and stage your proposals. validate: prove tests by mutation testing and install the ones that kill new mutants. report: show a stored report."`
	ID                    string                   `json:"id,omitempty" description:"Run id from analyze. Required for generate and validate; report defaults to the latest run."`
	Base                  string                   `json:"base,omitempty" description:"Git revision to diff against (analyze). Default HEAD."`
	Paths                 []string                 `json:"paths,omitempty" description:"Restrict change detection to these files or directories, relative to the project root (analyze)."`
	Functions             []string                 `json:"functions,omitempty" description:"Analyze these functions instead of consulting git: Name, Recv.Name or path/file.go:Name (analyze)."`
	Proposals             []InvariantForgeProposal `json:"proposals,omitempty" description:"Invariants you wrote (generate)."`
	MaxFunctions          int                      `json:"max_functions,omitempty" description:"Maximum functions to process (default 8)."`
	MaxMutantsPerFunction int                      `json:"max_mutants_per_function,omitempty" description:"Maximum mutants per function (default 24)."`
	TimeoutSeconds        int                      `json:"timeout_seconds,omitempty" description:"Time budget for validate in seconds (default 300)."`
	DryRun                bool                     `json:"dry_run,omitempty" description:"Validate and score but install no test files (validate)."`
}

// InvariantForgeMetadata accompanies the tool response.
type InvariantForgeMetadata struct {
	RunID      string                 `json:"run_id"`
	ReportJSON string                 `json:"report_json"`
	ReportMD   string                 `json:"report_markdown"`
	Report     *invariantforge.Report `json:"report"`
}

// newInvariantForgeTools returns the tools to register on the coder agent.
func newInvariantForgeTools(workingDir string, permissions permission.Service) []fantasy.AgentTool {
	return []fantasy.AgentTool{NewInvariantForgeTool(workingDir, permissions)}
}

// NewInvariantForgeTool builds the invariant_forge tool for a project root.
// permissions may be nil, which disables the confirmation for validate.
func NewInvariantForgeTool(workingDir string, permissions permission.Service) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		InvariantForgeToolName,
		invariantForgeToolDescription,
		func(ctx context.Context, p InvariantForgeParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return runInvariantForge(ctx, workingDir, permissions, p, call)
		},
	)
}

func runInvariantForge(ctx context.Context, root string, permissions permission.Service, p InvariantForgeParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	action := strings.ToLower(strings.TrimSpace(p.Action))
	opts := invariantforge.Options{
		Root: root, Base: p.Base, Paths: p.Paths, Functions: p.Functions, ID: strings.TrimSpace(p.ID),
		MaxFunctions: p.MaxFunctions, MaxMutantsPerFunction: p.MaxMutantsPerFunction, DryRun: p.DryRun,
	}
	if p.TimeoutSeconds > 0 {
		opts.Timeout = time.Duration(min(p.TimeoutSeconds, 3600)) * time.Second
	}
	for _, pr := range p.Proposals {
		opts.Proposals = append(opts.Proposals, invariantforge.Proposal{
			Function: pr.Function, Name: pr.Name, Description: pr.Description, Code: pr.Code, Imports: pr.Imports,
		})
	}
	forge, err := invariantforge.New(opts)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	var rep *invariantforge.Report
	switch action {
	case "analyze":
		opts.ID = ""
		if forge, err = invariantforge.New(opts); err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		rep, err = forge.Analyze(ctx)
	case "generate":
		if opts.ID == "" {
			return fantasy.NewTextErrorResponse("id is required for generate; run analyze first."), nil
		}
		rep, err = forge.Generate(ctx, opts.Proposals)
	case "validate":
		if opts.ID == "" {
			return fantasy.NewTextErrorResponse("id is required for validate; run analyze first."), nil
		}
		if permissions != nil {
			desc := "Run mutation testing on a temporary copy of the project and install the generated property tests next to the code"
			if p.DryRun {
				desc = "Run mutation testing on a temporary copy of the project (dry run, nothing installed)"
			}
			ok, perr := permissions.Request(ctx, permission.CreatePermissionRequest{
				SessionID: tools.GetSessionFromContext(ctx), ToolCallID: call.ID, ToolName: InvariantForgeToolName,
				Action: "validate", Description: desc, Params: p, Path: root,
			})
			if perr != nil {
				return fantasy.NewTextErrorResponse("Running invariant validation requires permission: " + perr.Error()), nil
			}
			if !ok {
				return fantasy.NewTextErrorResponse("The user denied running invariant validation."), nil
			}
		}
		rep, err = forge.Validate(ctx)
	case "report":
		if opts.ID == "" {
			ids := invariantforge.ListRuns(root)
			if len(ids) == 0 {
				return fantasy.NewTextErrorResponse("No invariant forge runs found; run analyze first."), nil
			}
			opts.ID = ids[0]
			if forge, err = invariantforge.New(opts); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
		}
		rep, err = forge.Report()
	default:
		return fantasy.NewTextErrorResponse("action must be one of analyze, generate, validate or report."), nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	runDir := filepath.ToSlash(filepath.Join(".atlas", "invariants", rep.ID))
	meta := InvariantForgeMetadata{RunID: rep.ID, ReportJSON: runDir + "/report.json", ReportMD: runDir + "/report.md", Report: rep}
	return fantasy.WithResponseMetadata(fantasy.NewTextResponse(formatInvariantForgeSummary(action, rep, meta)), meta), nil
}

func formatInvariantForgeSummary(action string, rep *invariantforge.Report, meta InvariantForgeMetadata) string {
	var b strings.Builder
	fmt.Fprintf(&b, "invariant_forge %s: run %s, status %s.\n", action, rep.ID, rep.Status)
	s := rep.Summary
	fmt.Fprintf(&b, "Functions: %d. Invariants: %d. Tests added: %d. Rejected: %d.\n", s.Functions, s.Invariants, s.TestsAdded, s.TestsRejected)
	if s.MutantsTotal > 0 {
		fmt.Fprintf(&b, "Mutation score: %.1f%% -> %.1f%% (delta %+.1f points) over %d mutants.\n", s.ScoreBefore*100, s.ScoreAfter*100, s.ScoreDelta*100, s.MutantsTotal)
	}
	for _, fn := range rep.Functions {
		fmt.Fprintf(&b, "\n%s (%s:%d-%d)\n", fn.Function, fn.File, fn.StartLine, fn.EndLine)
		if fn.MutantsTotal > 0 {
			fmt.Fprintf(&b, "  mutants %d, killed before %d, after %d, survived %d\n", fn.MutantsTotal, fn.KilledBefore, fn.KilledAfter, len(fn.Survived))
		}
		for _, inv := range fn.Invariants {
			line := fmt.Sprintf("  - [%s] %s (%s, %s)", inv.Status, inv.Description, inv.Kind, inv.Source)
			if inv.Reason != "" {
				line += ": " + inv.Reason
			}
			fmt.Fprintln(&b, line)
			if inv.ID != "" && (action == "analyze" || action == "generate") && inv.Status == "candidate" {
				fmt.Fprintf(&b, "      id %s\n", inv.ID)
			}
		}
		for _, t := range fn.TestsAdded {
			fmt.Fprintf(&b, "  + %s in %s (%d new kills)\n", t.Name, t.File, t.NewKills)
		}
		for i, m := range fn.Survived {
			if i == 8 {
				fmt.Fprintf(&b, "  ... and %d more surviving mutants\n", len(fn.Survived)-i)
				break
			}
			fmt.Fprintf(&b, "  ! survived line %d [%s] %s\n", m.Line, m.Operator, m.Description)
		}
	}
	for _, fd := range rep.Findings {
		fmt.Fprintf(&b, "\nFINDING in %s: %s fails on the original code (bug or wrong invariant).\n", fd.Function, fd.Description)
	}
	for _, w := range rep.Warnings {
		fmt.Fprintf(&b, "\nWarning: %s\n", w)
	}
	fmt.Fprintf(&b, "\nReport: %s (markdown: %s)\n", meta.ReportJSON, meta.ReportMD)
	switch action {
	case "analyze":
		b.WriteString("Next: optionally call generate with your own proposals, then validate.\n")
	case "generate":
		b.WriteString("Next: call validate to prove the tests by mutation testing.\n")
	}
	return b.String()
}
