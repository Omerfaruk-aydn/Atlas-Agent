package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

// SecurityValidationParams configures a controlled proof request for the
// validate action of security_run.
type SecurityValidationParams struct {
	Kind            string            `json:"kind,omitempty" description:"auto (replay and use native template matchers when possible), request or oob."`
	Method          string            `json:"method,omitempty" description:"HTTP method for the proof request (default GET)."`
	URL             string            `json:"url,omitempty" description:"In-scope URL to request (default: finding matched location). {{CallbackURL}}/{{CallbackHost}} expand with oob."`
	Headers         map[string]string `json:"headers,omitempty" description:"Extra request headers for the proof request (redacted in evidence)."`
	Cookies         string            `json:"cookies,omitempty" description:"Cookie header for the proof request (redacted)."`
	Body            string            `json:"body,omitempty" description:"Request body (POST/PUT/PATCH/DELETE, max 16 KiB)."`
	BodyContains    []string          `json:"body_contains,omitempty" description:"All strings that must appear in the response body for confirmation."`
	BodyNotContains []string          `json:"body_not_contains,omitempty" description:"Strings that must not appear in the response body."`
	Regex           string            `json:"regex,omitempty" description:"Regex that must match the response body."`
	ExpectStatus    []int             `json:"expect_status,omitempty" description:"Acceptable response status codes."`
	OOB             bool              `json:"oob,omitempty" description:"Expand callback placeholders and confirm when a callback arrives."`
	WaitMS          int               `json:"wait_ms,omitempty" description:"OOB wait window in milliseconds (100-10000)."`
	Note            string            `json:"note,omitempty" description:"Note about what this validation proves."`
}

// SecurityTriageParams updates triage metadata for one finding.
type SecurityTriageParams struct {
	Status      string   `json:"status,omitempty" description:"unconfirmed, confirmed, rejected, duplicate or fixed."`
	Severity    string   `json:"severity,omitempty" description:"Severity override: critical, high, medium, low or info."`
	CVSS        string   `json:"cvss,omitempty" description:"CVSS 3.1 base vector (score and severity override are derived)."`
	ClearCVSS   bool     `json:"clear_cvss,omitempty" description:"Remove the stored CVSS vector and score."`
	CWE         []string `json:"cwe,omitempty" description:"CWE identifiers (replaces the list when provided)."`
	Impact      *string  `json:"impact,omitempty" description:"Impact statement for the report (empty string clears)."`
	Steps       *string  `json:"steps,omitempty" description:"Reproduction steps for the report (empty string clears)."`
	Notes       *string  `json:"notes,omitempty" description:"Internal notes (empty string clears)."`
	POC         *string  `json:"poc,omitempty" description:"Proof-of-concept description/commands (empty string clears)."`
	DuplicateOf *string  `json:"duplicate_of,omitempty" description:"Reference of the duplicate finding (empty string clears)."`
	Playbook    *string  `json:"playbook,omitempty" description:"Playbook id that led to this finding; confirming or rejecting records one outcome for learning (empty string clears)."`
}

func runSecurityAuxAction(ctx context.Context, perms permission.Service, root, action string, p SecurityRunParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	switch action {
	case "validate", "retest", "triage":
	default:
		return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use run, validate, retest or triage)", p.Action)), nil
	}
	description := ""
	switch action {
	case "validate":
		description = fmt.Sprintf("Validate finding %s%s in run %s with a scope-gated proof request", strings.TrimSpace(p.FindingID), keySuffix(p.FindingKey), displayRun(p.RunID))
	case "retest":
		description = fmt.Sprintf("Retest security run %s against its target", displayRun(p.RunID))
	case "triage":
		description = fmt.Sprintf("Update triage of finding %s%s in run %s", strings.TrimSpace(p.FindingID), keySuffix(p.FindingKey), displayRun(p.RunID))
	}
	ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
		SessionID:   GetSessionFromContext(ctx),
		Path:        root,
		ToolCallID:  call.ID,
		ToolName:    SecurityRunToolName,
		Action:      "execute",
		Description: description,
		Params:      p,
	})
	if permErr != nil {
		return fantasy.ToolResponse{}, permErr
	}
	if !ok {
		return NewPermissionDeniedResponse(perms), nil
	}
	service := secops.NewService(root)
	switch action {
	case "validate":
		if strings.TrimSpace(p.FindingID) == "" && strings.TrimSpace(p.FindingKey) == "" {
			return fantasy.NewTextErrorResponse("finding_id or finding_key is required for validate"), nil
		}
		req := secops.ValidateRequest{RunID: p.RunID, FindingID: p.FindingID, Key: p.FindingKey}
		if p.Validation != nil {
			v := p.Validation
			req.Kind = v.Kind
			req.Method = v.Method
			req.URL = v.URL
			req.Headers = v.Headers
			req.Cookies = v.Cookies
			req.Body = v.Body
			req.BodyContains = v.BodyContains
			req.BodyNotContains = v.BodyNotContains
			req.Regex = v.Regex
			req.ExpectStatus = v.ExpectStatus
			req.OOB = v.OOB
			req.WaitMS = v.WaitMS
			req.Note = v.Note
		}
		if req.Note == "" {
			req.Note = p.Note
		}
		outcome, err := service.ValidateFinding(ctx, req)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		data, marshalErr := json.MarshalIndent(outcome, "", "  ")
		if marshalErr != nil {
			return fantasy.ToolResponse{}, marshalErr
		}
		text := string(data) + "\n\nValidation verdict: " + outcome.Validation.Status + ". Evidence " + outcome.Validation.EvidenceID + " is attached to the run and the triage record is updated."
		if outcome.Validation.Status == secops.ValidationInconclusive {
			text += " An inconclusive result is not confirmation: refine url, method, contains/regex/status expectations or use oob, or validate manually."
		}
		return fantasy.NewTextResponse(text), nil
	case "retest":
		result, err := service.Retest(ctx, secops.RetestRequest{RunID: p.RunID, Headers: p.Headers, Cookies: p.Cookies, Note: p.Note})
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		text := secops.RenderRetestMarkdown(result)
		meta := SecurityRunResponseMetadata{RunID: result.NewRunID, Adapter: "retest", Status: string(result.Status), Findings: result.TotalNew}
		return fantasy.WithResponseMetadata(fantasy.NewTextResponse(text), meta), nil
	case "triage":
		update := secops.TriageUpdate{RunID: p.RunID, FindingID: p.FindingID, Key: p.FindingKey}
		if p.Triage != nil {
			t := p.Triage
			update.Status = t.Status
			update.Severity = t.Severity
			update.CVSS = t.CVSS
			update.ClearCVSS = t.ClearCVSS
			update.CWE = t.CWE
			update.Impact = t.Impact
			update.Steps = t.Steps
			update.Notes = t.Notes
			update.ProofOfConcept = t.POC
			update.DuplicateOf = t.DuplicateOf
			update.Playbook = t.Playbook
		}
		if update.Status == "" && update.Severity == "" && update.CVSS == "" && !update.ClearCVSS &&
			len(update.CWE) == 0 && update.Impact == nil && update.Steps == nil && update.Notes == nil &&
			update.ProofOfConcept == nil && update.DuplicateOf == nil && update.Playbook == nil {
			return fantasy.NewTextErrorResponse("triage is required for triage action"), nil
		}
		record, err := service.UpdateTriage(ctx, update)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		data, marshalErr := json.MarshalIndent(record, "", "  ")
		if marshalErr != nil {
			return fantasy.ToolResponse{}, marshalErr
		}
		return fantasy.NewTextResponse(string(data)), nil
	}
	return fantasy.NewTextResponse(""), nil
}

func keySuffix(key string) string {
	if strings.TrimSpace(key) == "" {
		return ""
	}
	return " (key " + strings.TrimSpace(key) + ")"
}

func displayRun(runID string) string {
	if strings.TrimSpace(runID) == "" {
		return "latest"
	}
	return strings.TrimSpace(runID)
}
