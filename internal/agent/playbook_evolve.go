package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

const playbookEvolveSystemPrompt = `You are a security knowledge engineer maintaining a defensive, authorized-testing playbook library for an AI coding agent.

A playbook is reusable review guidance: a title, description, category, engagement phase, suggested adapters, CWEs, tags, concrete checks, validation steps and optional harmless detection probes. Playbooks are guidance only; a finding is never confirmed without evidence.

Hard rules:
- Stay defensive and scoped to systems the user owns or has written authorization to test.
- Never include destructive commands, weaponised exploits, credential theft, persistence, payload downloads, reverse/bind shells, C2 or remote execution. Probes must be short, harmless detection markers.
- Return exactly one JSON object inside one fenced json block and nothing after it. No commentary.
- The playbook must be a custom playbook: source is ignored and set by the tool.`

func (a *sessionAgent) generateSecurityPlaybook(ctx context.Context, sessionID string, req secops.PlaybookGenerationRequest) (secops.Playbook, error) {
	prompt := buildPlaybookGenerationPrompt(req)
	reply, used, fellBack, err := a.runReviewerWithFallback(ctx, sessionID, a.reviewerModelCandidates(), playbookEvolveSystemPrompt, prompt, nil, nil, 1)
	if err != nil {
		return secops.Playbook{}, fmt.Errorf("playbook generation failed: %w", err)
	}
	if fellBack {
		// A configured reviewer was missing or rejected; keep the working
		// model for later reviews and generation in this session.
		a.adoptReviewerModel(used)
	}
	pb, err := secops.DecodePlaybookJSON(reply)
	if err != nil {
		return secops.Playbook{}, err
	}
	// Fill only the derivable defaults so the deterministic evaluation still
	// sees an honest proposal from the model.
	if pb.BasedOn == "" && req.Suggestion.Kind == secops.SuggestionKindRefine {
		pb.BasedOn = req.Suggestion.PlaybookID
	}
	if pb.Category == "" && req.Source != nil && req.Suggestion.Kind == secops.SuggestionKindRefine {
		pb.Category = req.Source.Category
	}
	if pb.Phase == "" && req.Source != nil && req.Suggestion.Kind == secops.SuggestionKindRefine {
		pb.Phase = req.Source.Phase
	}
	if pb.Phase == "" {
		pb.Phase = secops.PlaybookPhaseTesting
	}
	suggested := req.Suggestion.SuggestedID
	if req.Suggestion.Kind == secops.SuggestionKindRefine {
		suggested = secops.GeneratePlaybookID(req.Suggestion.PlaybookID+"-refined", "pb-custom-playbook")
	}
	if strings.TrimSpace(pb.ID) == "" {
		pb.ID = suggested
	}
	if req.Suggestion.Kind == secops.SuggestionKindRefine && req.Suggestion.PlaybookID != "" && strings.EqualFold(pb.ID, req.Suggestion.PlaybookID) {
		pb.ID = suggested
	}
	if strings.TrimSpace(pb.ID) == "" {
		pb.ID = secops.GeneratePlaybookID(suggested, "pb-custom-playbook")
	}
	return pb, nil
}

func buildPlaybookGenerationPrompt(req secops.PlaybookGenerationRequest) string {
	var b strings.Builder
	b.WriteString("Draft one playbook from the evolution suggestion and evidence below. It will be evaluated deterministically before promotion, so every gate matters: schema, safety, novelty over its source, alignment with the suggestion and concrete guidance.\n\n")

	s := req.Suggestion
	b.WriteString("## Evolution suggestion\n")
	fmt.Fprintf(&b, "kind: %s\n", s.Kind)
	if s.PlaybookID != "" {
		fmt.Fprintf(&b, "source playbook: %s\n", s.PlaybookID)
	}
	if s.SuggestedID != "" {
		fmt.Fprintf(&b, "suggested id: %s\n", s.SuggestedID)
	}
	if s.Category != "" {
		fmt.Fprintf(&b, "category: %s\n", s.Category)
	}
	if len(s.CWEs) > 0 {
		fmt.Fprintf(&b, "cwes: %s\n", strings.Join(s.CWEs, ", "))
	}
	if s.Trials > 0 || s.Wins > 0 || s.Failures > 0 {
		fmt.Fprintf(&b, "stats: trials=%d wins=%d failures=%d\n", s.Trials, s.Wins, s.Failures)
	}
	fmt.Fprintf(&b, "reason: %s\n", s.Reason)
	for _, line := range s.Evidence {
		fmt.Fprintf(&b, "- evidence: %s\n", clipPlaybookPrompt(line, 400))
	}
	b.WriteString("\n")

	if req.Source != nil {
		b.WriteString("## Source playbook (must not be copied unchanged)\n")
		writePlaybookPromptJSON(&b, *req.Source, 12*1024)
		b.WriteString("\n")
	}
	if len(req.Evidence) > 0 {
		b.WriteString("## Recent recorded outcomes\n")
		for _, outcome := range req.Evidence {
			line := fmt.Sprintf("- %s", outcome.Result)
			if outcome.Target != "" {
				line += " on " + outcome.Target
			}
			if outcome.AssetType != "" {
				line += " (" + outcome.AssetType + ")"
			}
			if outcome.Phase != "" {
				line += " phase=" + outcome.Phase
			}
			if outcome.Severity != "" {
				line += " severity=" + outcome.Severity
			}
			if outcome.Note != "" {
				line += " — " + outcome.Note
			}
			b.WriteString(clipPlaybookPrompt(line, 500) + "\n")
		}
		b.WriteString("\n")
	}
	if len(req.Findings) > 0 {
		b.WriteString("## Confirmed findings that motivate this playbook\n")
		for i, f := range req.Findings {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&b, "- %s: %s\n", f.Key, f.Title)
			if f.Target != "" {
				fmt.Fprintf(&b, "  target: %s\n", f.Target)
			}
			if f.Severity != "" {
				fmt.Fprintf(&b, "  severity: %s\n", f.Severity)
			}
			if len(f.CWE) > 0 {
				fmt.Fprintf(&b, "  cwe: %s\n", strings.Join(f.CWE, ", "))
			}
			if f.Impact != "" {
				fmt.Fprintf(&b, "  impact: %s\n", clipPlaybookPrompt(f.Impact, 500))
			}
			if f.Steps != "" {
				fmt.Fprintf(&b, "  steps: %s\n", clipPlaybookPrompt(f.Steps, 500))
			}
			if f.ProofOfConcept != "" {
				fmt.Fprintf(&b, "  poc: %s\n", clipPlaybookPrompt(f.ProofOfConcept, 500))
			}
			if f.Notes != "" {
				fmt.Fprintf(&b, "  notes: %s\n", clipPlaybookPrompt(f.Notes, 400))
			}
		}
		b.WriteString("\n")
	}
	if len(req.Existing) > 0 {
		b.WriteString("## Existing library (avoid duplicate ids and titles)\n")
		for i, existing := range req.Existing {
			if i >= 80 {
				b.WriteString("- ... more playbooks omitted\n")
				break
			}
			fmt.Fprintf(&b, "- %s | %s | %s | %s", existing.ID, existing.Title, existing.Category, existing.Phase)
			if len(existing.CWEs) > 0 {
				fmt.Fprintf(&b, " | %s", strings.Join(existing.CWEs, ","))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	b.WriteString(`## Output contract

Return one fenced json block with a single playbook object:

` + "```json" + `
{
  "id": "pb-...",
  "title": "short title",
  "description": "what this playbook checks and when to use it",
  "category": "Injection | Authorization | API | Engagement | Custom ...",
  "phase": "recon | mapping | testing | validation | reporting",
  "based_on": "source playbook id when refining or deriving",
  "rationale": "evidence-backed reason for this playbook",
  "adapters": ["web", "templates"],
  "cwes": ["CWE-89"],
  "tags": ["sql", "api"],
  "checks": ["concrete check"],
  "validation": ["how to prove or refute the check"],
  "probes": ["short harmless detection marker"]
}
` + "```" + `

Requirements:
- For a refinement, id must be a NEW pb-... id, based_on must equal the source playbook id, category and phase must match the source, the source CWEs should be kept when present, and at least one check, validation step or probe must be genuinely new or sharpened.
- For a new playbook, include a rationale citing the confirmed finding evidence and include every suggested CWE in cwes.
- Checks and validation steps must be concrete and actionable, not restatements of the title.
- Probes are optional short harmless markers; never include destructive or remote-execution content.
`)
	return b.String()
}

func writePlaybookPromptJSON(b *strings.Builder, pb secops.Playbook, maxBytes int) {
	data, err := json.MarshalIndent(pb, "", "  ")
	if err != nil {
		return
	}
	if len(data) > maxBytes {
		data = append(data[:maxBytes], []byte("\n... (truncated)")...)
	}
	b.Write(data)
	b.WriteString("\n")
}

func clipPlaybookPrompt(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
