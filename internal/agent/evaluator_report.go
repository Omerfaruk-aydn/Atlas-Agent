package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

type reviewFinding struct {
	Severity string `json:"severity" description:"Finding severity." enum:"low,medium,high,critical"`
	File     string `json:"file" description:"Project-relative file path, or empty for a general finding."`
	Line     int    `json:"line" description:"One-based source line, or zero for a general finding."`
	Summary  string `json:"summary" description:"Concrete defect requiring correction or evidence-based refutation."`
	Evidence string `json:"evidence" description:"Observed command output or source reference supporting the finding."`
}

type reviewRequirement struct {
	RequirementID string `json:"requirement_id" description:"Requirement ID from the traceability checklist."`
	Status        string `json:"status" description:"Whether the requirement is met, missing or partial." enum:"met,missing,partial"`
	Note          string `json:"note,omitempty" description:"Short evidence or explanation for a non-met status."`
}

type structuredReview struct {
	Verdict      string              `json:"verdict" description:"Pass only with no findings and every checked requirement met; fail requires actionable findings." enum:"pass,fail"`
	Requirements []reviewRequirement `json:"requirements,omitempty" description:"One entry for every requirement_id in the traceability checklist; empty when no checklist was provided."`
	Findings     []reviewFinding     `json:"findings" description:"Evidence-backed defects found during independent review."`
}

const submitReviewToolName = "submit_review"

const structuredReviewFormat = `Finish the review by calling submit_review with this exact verdict contract:
{"verdict":"pass|fail","requirements":[{"requirement_id":"R1","status":"met|missing|partial","note":"short evidence"}],"findings":[{"severity":"low|medium|high|critical","file":"project-relative path or empty for a general finding","line":1,"summary":"concrete defect","evidence":"observed command output or source reference"}]}
A pass requires an empty findings array and every checklist requirement marked met. A fail requires at least one finding with nonempty summary and evidence. When a requirement checklist is included in this review, include one requirements entry for every listed requirement_id and mark missing or partial whenever the code or evidence does not prove it. When no checklist is included, return an empty requirements array. Use line 0 for a general finding. Do not wrap the verdict in Markdown.`

// newSubmitReviewTool gives the provider a typed tool schema instead of
// relying on prose alone. The local decoder remains the final authority.
func newSubmitReviewTool() fantasy.AgentTool {
	return fantasy.NewAgentTool(submitReviewToolName, "Submit the final independent review verdict and evidence-backed findings.", func(ctx context.Context, review structuredReview, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		data, err := json.Marshal(review)
		if err != nil {
			return fantasy.NewTextErrorResponse("Could not encode review verdict"), nil
		}
		if _, err := decodeReview(string(data)); err != nil {
			return fantasy.NewTextErrorResponse("Invalid review verdict: " + err.Error()), nil
		}
		return fantasy.NewTextResponse(string(data)), nil
	})
}

func decodeReview(text string) (structuredReview, error) {
	var r structuredReview
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return r, fmt.Errorf("unexpected trailing review data")
	}
	if (r.Verdict != "pass" && r.Verdict != "fail") || r.Findings == nil || (r.Verdict == "pass") != (len(r.Findings) == 0) || len(r.Findings) > 32 {
		return r, fmt.Errorf("invalid verdict or findings")
	}
	if len(r.Requirements) > 100 {
		return r, fmt.Errorf("too many requirement verdict entries")
	}
	seenRequirements := map[string]bool{}
	for _, req := range r.Requirements {
		id := strings.TrimSpace(req.RequirementID)
		if id == "" || len(id) > 64 || seenRequirements[id] {
			return r, fmt.Errorf("invalid or duplicate requirement_id %q", req.RequirementID)
		}
		seenRequirements[id] = true
		if !strings.Contains("|met|missing|partial|", "|"+req.Status+"|") {
			return r, fmt.Errorf("invalid requirement status %q for %s", req.Status, id)
		}
		if len(req.Note) > 2000 {
			return r, fmt.Errorf("requirement note for %s is too long", id)
		}
		if r.Verdict == "pass" && req.Status != "met" {
			return r, fmt.Errorf("verdict pass is inconsistent with requirement %s marked %s", id, req.Status)
		}
	}
	for _, f := range r.Findings {
		if f.Line < 0 || strings.TrimSpace(f.Summary) == "" || strings.TrimSpace(f.Evidence) == "" || len(f.Summary) > 6000 || len(f.Evidence) > 6000 || !strings.Contains("|low|medium|high|critical|", "|"+f.Severity+"|") {
			return r, fmt.Errorf("incomplete finding")
		}
	}
	return r, nil
}

func (r structuredReview) findingsText() string {
	var out []string
	for _, f := range r.Findings {
		out = append(out, fmt.Sprintf("- [%s] %s:%d %s; evidence: %s", f.Severity, f.File, f.Line, f.Summary, f.Evidence))
	}
	for _, req := range r.Requirements {
		if req.Status == "met" {
			continue
		}
		line := fmt.Sprintf("- [requirement %s] %s", strings.TrimSpace(req.RequirementID), req.Status)
		if note := strings.TrimSpace(req.Note); note != "" {
			line += ": " + note
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// checkRequirementCoverage enforces that a checklist review answered for
// every requirement and did not invent requirement IDs outside the list.
func checkRequirementCoverage(review structuredReview, requiredIDs []string) error {
	if len(requiredIDs) == 0 {
		if len(review.Requirements) > 0 {
			return fmt.Errorf("review reported requirement verdicts without a checklist")
		}
		return nil
	}
	want := make(map[string]bool, len(requiredIDs))
	for _, id := range requiredIDs {
		want[id] = true
	}
	got := make(map[string]bool, len(review.Requirements))
	for _, req := range review.Requirements {
		id := strings.TrimSpace(req.RequirementID)
		if !want[id] {
			return fmt.Errorf("review named requirement %q which is not in the checklist", id)
		}
		got[id] = true
	}
	var missing []string
	for _, id := range requiredIDs {
		if !got[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("review omitted requirement verdicts for: %s", strings.Join(missing, ", "))
	}
	return nil
}
