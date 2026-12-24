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

const DebugCaseToolName = "debug_case"

//go:embed debug_case.md
var debugCaseDescription string

var debugCaseActions = []string{
	"new", "update", "note", "evidence_add", "hypothesis_add", "hypothesis_decide",
	"rootcause_set", "fix_set", "delete",
}

// DebugCaseParams mutates the workspace debug case store.
type DebugCaseParams struct {
	Action           string                       `json:"action" description:"new, update, note, evidence_add, hypothesis_add, hypothesis_decide, rootcause_set, fix_set or delete."`
	CaseID           string                       `json:"case_id,omitempty" description:"Case id (case-...) for every action except new; 'latest' loads the newest case."`
	Title            string                       `json:"title,omitempty" description:"new/update: short symptom title."`
	Summary          string                       `json:"summary,omitempty" description:"new/update: context, impact and what is known."`
	Status           string                       `json:"status,omitempty" description:"update: open, investigating, root_cause_found, fix_proposed, fixed, verified, wontfix or duplicate."`
	Severity         string                       `json:"severity,omitempty" description:"new/update: critical, high, medium, low or info."`
	Language         string                       `json:"language,omitempty" description:"new/update: go, javascript, typescript, python, java, kotlin, dotnet, rust, c, cpp, ruby, php, shell or auto."`
	Component        string                       `json:"component,omitempty" description:"new/update: affected package, service, route or component."`
	Environment      string                       `json:"environment,omitempty" description:"new/update: OS/runtime/browser/deployment details."`
	Revision         string                       `json:"revision,omitempty" description:"new/update: git commit or version observed."`
	ReproCommand     string                       `json:"repro_command,omitempty" description:"new/update: command or request that triggers the bug."`
	Trigger          string                       `json:"trigger,omitempty" description:"new/update: input, user action or sequence that triggers the failure."`
	Expected         string                       `json:"expected,omitempty" description:"new/update: expected behavior."`
	Actual           string                       `json:"actual,omitempty" description:"new/update: observed behavior."`
	Error            string                       `json:"error,omitempty" description:"new/update: exact error text or stack trace (redacted before storage)."`
	Tags             []string                     `json:"tags,omitempty" description:"new/update: tags for grouping and search."`
	DuplicateOf      string                       `json:"duplicate_of,omitempty" description:"update: case id this case duplicates (required when status=duplicate)."`
	RelatedCases     []string                     `json:"related_cases,omitempty" description:"update: related case ids."`
	Files            []string                     `json:"files,omitempty" description:"update: linked source files."`
	Commits          []string                     `json:"commits,omitempty" description:"update: linked commit hashes."`
	URLs             []string                     `json:"urls,omitempty" description:"update: linked issue/PR/document URLs."`
	InvestigationIDs []string                     `json:"investigation_ids,omitempty" description:"update: linked debug_investigate investigation ids."`
	Note             string                       `json:"note,omitempty" description:"note: redacted free-text note to append."`
	Evidence         *debugops.EvidenceInput      `json:"evidence,omitempty" description:"evidence_add: kind (stacktrace/log/command/source/git/bisect/dap/scan/environment/test/artifact/note), source, summary, excerpt, artifact, hypothesis_ids."`
	Hypothesis       *debugops.HypothesisInput    `json:"hypothesis,omitempty" description:"hypothesis_add: statement plus optional prediction and test_plan."`
	HypothesisID     string                       `json:"hypothesis_id,omitempty" description:"hypothesis_decide: hypothesis id (h1, h2...)."`
	Decision         *debugops.HypothesisDecision `json:"decision,omitempty" description:"hypothesis_decide: status (supported/refuted/inconclusive/open), confidence 0-100, summary, evidence_ids."`
	RootCause        *debugops.RootCauseInput     `json:"root_cause,omitempty" description:"rootcause_set: summary, mechanism, category, file, line, function, commit, causal_chain, confirmed, evidence_ids."`
	Fix              *debugops.FixInput           `json:"fix,omitempty" description:"fix_set: summary, description, files, commit, regression_test, applied."`
}

// DebugCaseResponseMetadata summarizes the mutated case.
type DebugCaseResponseMetadata struct {
	Action    string `json:"action"`
	CaseID    string `json:"case_id"`
	Signature string `json:"signature,omitempty"`
	Status    string `json:"status,omitempty"`
	Severity  string `json:"severity,omitempty"`
}

// NewDebugCaseTool builds the mutating debug-case tool.
func NewDebugCaseTool(perms permission.Service, root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(DebugCaseToolName, debugCaseDescription, func(ctx context.Context, p DebugCaseParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			return fantasy.NewTextErrorResponse("action is required (new, update, note, evidence_add, hypothesis_add, hypothesis_decide, rootcause_set, fix_set or delete)"), nil
		}
		if !debugActionAllowed(action, debugCaseActions) {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q; use one of: %s", p.Action, strings.Join(debugCaseActions, ", "))), nil
		}
		if msg := validateDebugCaseParams(action, p); msg != "" {
			return fantasy.NewTextErrorResponse(msg), nil
		}
		svc := debugops.NewService(root)
		if action != "new" {
			if _, loadErr := svc.Store().LoadCase(p.CaseID); loadErr != nil {
				return fantasy.NewTextErrorResponse(loadErr.Error()), nil
			}
		}
		if perms == nil {
			return fantasy.NewTextErrorResponse("permission service is unavailable"), nil
		}
		ok, err := perms.Request(ctx, permission.CreatePermissionRequest{
			SessionID:   GetSessionFromContext(ctx),
			Path:        root,
			ToolCallID:  call.ID,
			ToolName:    DebugCaseToolName,
			Action:      action,
			Description: fmt.Sprintf("Update workspace debug case data (%s)", action),
			Params:      p,
		})
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if !ok {
			return NewPermissionDeniedResponse(perms), nil
		}
		caseID := strings.TrimSpace(p.CaseID)
		var (
			updated *debugops.Case
			out     string
		)
		switch action {
		case "new":
			c, createErr := svc.CreateCase(debugops.CaseInput{
				Title: p.Title, Summary: p.Summary, Severity: p.Severity, Language: p.Language,
				Component: p.Component, Environment: p.Environment, Revision: p.Revision,
				ReproCommand: p.ReproCommand, Trigger: p.Trigger, Expected: p.Expected,
				Actual: p.Actual, Error: p.Error, Tags: p.Tags, DuplicateOf: p.DuplicateOf,
			})
			if createErr != nil {
				return fantasy.NewTextErrorResponse(createErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("case: %s\nsignature: %s\nstatus: %s\nseverity: %s\n\n%s\n\nNext: debug_run action analyze (error text/trace), repro (command) or environment; then inspect with debug_results action show.", c.ID, c.Signature, c.Status, c.Severity, c.Title)
		case "update":
			u := debugops.CaseUpdate{
				Summary: strPtrIfSet(p.Summary), Status: strPtrIfSet(p.Status), Severity: strPtrIfSet(p.Severity),
				Language: strPtrIfSet(p.Language), Component: strPtrIfSet(p.Component), Environment: strPtrIfSet(p.Environment),
				Revision: strPtrIfSet(p.Revision), ReproCommand: strPtrIfSet(p.ReproCommand), Trigger: strPtrIfSet(p.Trigger),
				Expected: strPtrIfSet(p.Expected), Actual: strPtrIfSet(p.Actual), Error: strPtrIfSet(p.Error),
			}
			u.Title = strPtrIfSet(p.Title)
			if p.DuplicateOf != "" {
				u.DuplicateOf = &p.DuplicateOf
			}
			if len(p.Tags) > 0 {
				u.Tags = &p.Tags
			}
			if len(p.RelatedCases) > 0 {
				u.RelatedCases = &p.RelatedCases
			}
			if len(p.Files) > 0 {
				u.Files = &p.Files
			}
			if len(p.Commits) > 0 {
				u.Commits = &p.Commits
			}
			if len(p.URLs) > 0 {
				u.URLs = &p.URLs
			}
			if len(p.InvestigationIDs) > 0 {
				u.InvestigationIDs = &p.InvestigationIDs
			}
			c, updateErr := svc.UpdateCase(caseID, u)
			if updateErr != nil {
				return fantasy.NewTextErrorResponse(updateErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("case %s updated: status=%s severity=%s signature=%s evidence=%d hypotheses=%d", c.ID, c.Status, c.Severity, c.Signature, len(c.Evidence), len(c.Hypotheses))
		case "note":
			c, noteErr := svc.AddNote(caseID, p.Note)
			if noteErr != nil {
				return fantasy.NewTextErrorResponse(noteErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("note added to case %s (%d note(s), redacted)", c.ID, len(c.Notes))
		case "evidence_add":
			c, ev, evErr := svc.AddEvidence(caseID, *p.Evidence)
			if evErr != nil {
				return fantasy.NewTextErrorResponse(evErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("evidence: %s\nkind: %s\nsha256: %s\ncase: %s (evidence=%d)\nsummary: %s", ev.ID, ev.Kind, ev.SHA256, c.ID, len(c.Evidence), ev.Summary)
			if ev.Artifact != "" {
				out += "\nartifact: " + ev.Artifact
			}
			out += "\nUse this evidence id when deciding hypotheses (hypothesis_decide evidence_ids) or confirming a root cause."
		case "hypothesis_add":
			c, h, hypErr := svc.AddHypothesis(caseID, *p.Hypothesis)
			if hypErr != nil {
				return fantasy.NewTextErrorResponse(hypErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("hypothesis: %s\nstatement: %s\nstatus: %s\ncase: %s (hypotheses=%d)", h.ID, h.Statement, h.Status, c.ID, len(c.Hypotheses))
		case "hypothesis_decide":
			c, h, decErr := svc.DecideHypothesis(caseID, p.HypothesisID, *p.Decision)
			if decErr != nil {
				return fantasy.NewTextErrorResponse(decErr.Error()), nil
			}
			updated = c
			out = fmt.Sprintf("hypothesis %s: status=%s confidence=%d\ncase: %s\nevidence: %s", h.ID, h.Status, h.Confidence, c.ID, strings.Join(h.EvidenceIDs, ", "))
			if h.Summary != "" {
				out += "\nsummary: " + h.Summary
			}
		case "rootcause_set":
			c, rc, rcErr := svc.SetRootCause(caseID, *p.RootCause)
			if rcErr != nil {
				return fantasy.NewTextErrorResponse(rcErr.Error()), nil
			}
			updated = c
			state := "unconfirmed"
			if rc.Confirmed {
				state = "confirmed"
			}
			out = fmt.Sprintf("root cause recorded (%s) on case %s: %s", state, c.ID, rc.Summary)
			if len(rc.EvidenceIDs) > 0 {
				out += "\nevidence: " + strings.Join(rc.EvidenceIDs, ", ")
			}
			out += fmt.Sprintf("\ncase status: %s", c.Status)
		case "fix_set":
			c, fix, fixErr := svc.SetFix(caseID, *p.Fix)
			if fixErr != nil {
				return fantasy.NewTextErrorResponse(fixErr.Error()), nil
			}
			updated = c
			state := "proposed"
			if fix.Applied {
				state = "applied"
			}
			out = fmt.Sprintf("fix recorded (%s) on case %s: %s\ncase status: %s", state, c.ID, fix.Summary, c.Status)
			out += "\nNext: run debug_run action verify with the original reproducer to confirm the failure is gone."
		case "delete":
			if delErr := svc.DeleteCase(caseID); delErr != nil {
				return fantasy.NewTextErrorResponse(delErr.Error()), nil
			}
			return fantasy.NewTextResponse(fmt.Sprintf("deleted debug case %s and its runs/artifacts", caseID)), nil
		}
		meta := DebugCaseResponseMetadata{Action: action}
		if updated != nil {
			meta.CaseID = updated.ID
			meta.Signature = updated.Signature
			meta.Status = updated.Status
			meta.Severity = updated.Severity
		}
		return fantasy.WithResponseMetadata(fantasy.NewTextResponse(out), meta), nil
	})
}

func validateDebugCaseParams(action string, p DebugCaseParams) string {
	needsCase := action != "new"
	if needsCase && strings.TrimSpace(p.CaseID) == "" {
		return "case_id is required for " + action
	}
	switch action {
	case "new":
		if strings.TrimSpace(p.Title) == "" {
			return "title is required for new"
		}
	case "note":
		if strings.TrimSpace(p.Note) == "" {
			return "note is required for note"
		}
	case "evidence_add":
		if p.Evidence == nil || (strings.TrimSpace(p.Evidence.Summary) == "" && strings.TrimSpace(p.Evidence.Excerpt) == "" && strings.TrimSpace(p.Evidence.Artifact) == "") {
			return "evidence with a summary, excerpt or artifact is required for evidence_add"
		}
	case "hypothesis_add":
		if p.Hypothesis == nil || strings.TrimSpace(p.Hypothesis.Statement) == "" {
			return "hypothesis.statement is required for hypothesis_add"
		}
	case "hypothesis_decide":
		if strings.TrimSpace(p.HypothesisID) == "" {
			return "hypothesis_id is required for hypothesis_decide"
		}
		if p.Decision == nil || strings.TrimSpace(p.Decision.Status) == "" {
			return "decision.status is required for hypothesis_decide"
		}
	case "rootcause_set":
		if p.RootCause == nil || strings.TrimSpace(p.RootCause.Summary) == "" {
			return "root_cause.summary is required for rootcause_set"
		}
	case "fix_set":
		if p.Fix == nil || strings.TrimSpace(p.Fix.Summary) == "" {
			return "fix.summary is required for fix_set"
		}
	}
	return ""
}

func debugActionAllowed(action string, allowed []string) bool {
	for _, item := range allowed {
		if item == action {
			return true
		}
	}
	return false
}

// strPtrIfSet returns a pointer to value only when the caller supplied
// non-empty text. Empty fields leave existing case data unchanged.
func strPtrIfSet(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	v := value
	return &v
}
