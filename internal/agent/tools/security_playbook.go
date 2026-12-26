package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

// SecurityPlaybookToolName is the adaptive security playbook tool.
const SecurityPlaybookToolName = "security_playbook"

//go:embed security_playbook.md
var securityPlaybookDescription string

const maxSecurityPlaybookRunes = 30_000

// SecurityPlaybookDraft carries the fields of a custom playbook. Built-in
// playbooks cannot be edited; derive a new id and set based_on instead.
type SecurityPlaybookDraft struct {
	ID          string   `json:"id,omitempty" description:"Custom playbook id, pb-<lowercase letters, digits, hyphens>."`
	Title       string   `json:"title,omitempty" description:"Short playbook title."`
	Description string   `json:"description,omitempty" description:"What the playbook checks and when to use it."`
	Category    string   `json:"category,omitempty" description:"Category such as Injection, Authorization or Engagement."`
	Phase       string   `json:"phase,omitempty" description:"Engagement phase: recon, mapping, testing, validation or reporting."`
	BasedOn     string   `json:"based_on,omitempty" description:"Source playbook id this one refines or derives from."`
	Rationale   string   `json:"rationale,omitempty" description:"Evidence and reason for creating or updating the playbook."`
	Adapters    []string `json:"adapters,omitempty" description:"Suggested adapters: web, templates, crawl, browser, dns, ports, httpx, nuclei, nmap, ffuf, gobuster, katana, whatweb, nikto, subfinder or script."`
	CWEs        []string `json:"cwes,omitempty" description:"Weakness classes like CWE-89."`
	Tags        []string `json:"tags,omitempty" description:"Discovery tags for context matching."`
	Checks      []string `json:"checks,omitempty" description:"Concrete checks to perform (at least one)."`
	Validation  []string `json:"validation,omitempty" description:"How to prove or refute the checks (at least one)."`
	Probes      []string `json:"probes,omitempty" description:"Optional harmless detection markers for authorized targets."`
}

func (d SecurityPlaybookDraft) playbook() secops.Playbook {
	return secops.Playbook{
		ID:          d.ID,
		Title:       d.Title,
		Description: d.Description,
		Category:    d.Category,
		Phase:       d.Phase,
		BasedOn:     d.BasedOn,
		Rationale:   d.Rationale,
		Adapters:    d.Adapters,
		CWEs:        d.CWEs,
		Tags:        d.Tags,
		Checks:      d.Checks,
		Validation:  d.Validation,
		Probes:      d.Probes,
	}
}

// SecurityPlaybookGenerator drafts a candidate playbook from evidence. The
// coordinator wires it to the reviewer model; tools without a generator can
// still save hand-authored playbooks and promote candidates.
type SecurityPlaybookGenerator func(ctx context.Context, req secops.PlaybookGenerationRequest) (secops.Playbook, error)

// SecurityPlaybookParams is the input of the adaptive security playbook
// tool: list and inspect playbooks, select them with UCB, record outcomes,
// save validated custom playbooks, review evolution suggestions, generate
// and evaluate candidates, promote or reject them, and roll back custom
// versions.
type SecurityPlaybookParams struct {
	Action     string                 `json:"action,omitempty" description:"list (default), show, select, feedback, save, evolve, generate, candidates, promote, reject or rollback."`
	ID         string                 `json:"id,omitempty" description:"Playbook/candidate id for show/feedback/promote/reject/rollback; defaults to playbook.id for save."`
	Suggestion string                 `json:"suggestion,omitempty" description:"Evolution suggestion to generate from: a source pb-... id for refine or suggested pb-... id for create (see action=evolve)."`
	Status     string                 `json:"status,omitempty" description:"Filter candidates by status: candidate, promoted or rejected."`
	Version    int                    `json:"version,omitempty" description:"Archived version number for rollback."`
	Reason     string                 `json:"reason,omitempty" description:"Short reason for reject."`
	Category   string                 `json:"category,omitempty" description:"Filter list by category (case-insensitive)."`
	Phase      string                 `json:"phase,omitempty" description:"Filter list/select and select context: recon, mapping, testing, validation or reporting."`
	Target     string                 `json:"target,omitempty" description:"Engagement target for select/feedback context."`
	AssetType  string                 `json:"asset_type,omitempty" description:"Context asset type: web, api, mobile, source, network, cloud or other."`
	Tags       []string               `json:"tags,omitempty" description:"Select context tags (for example cwe, technology or program asset type)."`
	Limit      int                    `json:"limit,omitempty" description:"Max playbooks for list/select, suggestions for evolve or candidates (default 3 for select, 10 for evolve)."`
	Result     string                 `json:"result,omitempty" description:"Feedback result: confirmed, no_finding, refuted or false_positive."`
	Severity   string                 `json:"severity,omitempty" description:"Optional severity of a confirmed finding for feedback."`
	FindingKey string                 `json:"finding_key,omitempty" description:"Optional triage finding key (K-...) for feedback attribution."`
	Note       string                 `json:"note,omitempty" description:"Optional short context for feedback."`
	Playbook   *SecurityPlaybookDraft `json:"playbook,omitempty" description:"Playbook fields for save."`
}

// NewSecurityPlaybookTool builds the adaptive playbook tool for root. An
// optional generator enables action=generate with the session's reviewer
// model; without one generation returns a clear error.
func NewSecurityPlaybookTool(perms permission.Service, root string, generators ...SecurityPlaybookGenerator) fantasy.AgentTool {
	var generator SecurityPlaybookGenerator
	if len(generators) > 0 {
		generator = generators[0]
	}
	return fantasy.NewAgentTool(SecurityPlaybookToolName, securityPlaybookDescription, func(ctx context.Context, p SecurityPlaybookParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		store := secops.NewStore(root)
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "list"
		}
		switch action {
		case "list", "show", "select", "evolve", "candidates":
		case "feedback", "save", "generate", "promote", "reject", "rollback":
			ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    SecurityPlaybookToolName,
				Action:      "write",
				Description: fmt.Sprintf("Update workspace security playbooks (%s)", action),
				Params:      p,
			})
			if permErr != nil {
				return fantasy.ToolResponse{}, permErr
			}
			if !ok {
				return NewPermissionDeniedResponse(perms), nil
			}
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use list, show, select, feedback, save, evolve, generate, candidates, promote, reject or rollback)", p.Action)), nil
		}
		switch action {
		case "list":
			return securityPlaybookList(store, p), nil
		case "show":
			return securityPlaybookShow(store, p), nil
		case "select":
			return securityPlaybookSelect(store, p), nil
		case "feedback":
			return securityPlaybookFeedback(store, p), nil
		case "save":
			return securityPlaybookSave(store, p), nil
		case "evolve":
			return securityPlaybookEvolve(store, p), nil
		case "generate":
			return securityPlaybookGenerate(ctx, store, generator, p), nil
		case "candidates":
			return securityPlaybookCandidates(store, p), nil
		case "promote":
			return securityPlaybookPromote(store, p), nil
		case "reject":
			return securityPlaybookReject(store, p), nil
		case "rollback":
			return securityPlaybookRollback(store, p), nil
		}
		return fantasy.NewTextResponse(""), nil
	})
}

func securityPlaybookList(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	phase, err := secops.NormalizePlaybookPhase(p.Phase, true)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	library, err := store.LoadPlaybookLibrary()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	state, err := store.LoadPlaybookState()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	category := strings.ToLower(strings.TrimSpace(p.Category))
	shown := 0
	var b strings.Builder
	fmt.Fprintf(&b, "Security playbooks (%d in library):\n", len(library))
	for _, pb := range library {
		if phase != "" && pb.Phase != phase {
			continue
		}
		if category != "" && strings.ToLower(pb.Category) != category {
			continue
		}
		if shown == limit {
			fmt.Fprintf(&b, "... more playbooks omitted; raise limit or filter by phase/category.\n")
			break
		}
		shown++
		stat := state.Stats[pb.ID]
		fmt.Fprintf(&b, "- %s | %s | %s | phase=%s | source=%s | v%d | trials=%d wins=%d failures=%d\n",
			pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version, stat.Trials, stat.Wins, stat.Failures())
	}
	if shown == 0 {
		b.WriteString("No playbook matches the filter.\n")
	}
	b.WriteString("Use action=select with a target/asset_type/phase to rank playbooks, and action=feedback to record outcomes for learning.\n")
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func securityPlaybookShow(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return fantasy.NewTextErrorResponse("id is required for show")
	}
	pb, ok, err := store.FindPlaybook(id)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	if !ok {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown playbook %q; use action=list", id))
	}
	state, err := store.LoadPlaybookState()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	stat := state.Stats[pb.ID]
	var b strings.Builder
	fmt.Fprintf(&b, "id: %s\ntitle: %s\ncategory: %s\nphase: %s\nsource: %s\nversion: %d\n",
		pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version)
	if pb.BasedOn != "" {
		fmt.Fprintf(&b, "based_on: %s\n", pb.BasedOn)
	}
	if pb.Rationale != "" {
		fmt.Fprintf(&b, "rationale: %s\n", pb.Rationale)
	}
	fmt.Fprintf(&b, "description: %s\n", pb.Description)
	if len(pb.Adapters) > 0 {
		fmt.Fprintf(&b, "adapters: %s\n", strings.Join(pb.Adapters, ", "))
	}
	if len(pb.CWEs) > 0 {
		fmt.Fprintf(&b, "cwes: %s\n", strings.Join(pb.CWEs, ", "))
	}
	if len(pb.Tags) > 0 {
		fmt.Fprintf(&b, "tags: %s\n", strings.Join(pb.Tags, ", "))
	}
	writePlaybookItems(&b, "checks", pb.Checks)
	writePlaybookItems(&b, "validation", pb.Validation)
	writePlaybookItems(&b, "probes", pb.Probes)
	fmt.Fprintf(&b, "\nstats: trials=%d wins=%d failures=%d (no_finding=%d refuted=%d false_positive=%d) mean_reward=%.2f\n",
		stat.Trials, stat.Wins, stat.Failures(), stat.NoFindings, stat.Refuted, stat.FalsePositives, stat.MeanReward())
	if revisions, revErr := store.ListPlaybookRevisions(pb.ID); revErr == nil && len(revisions) > 0 {
		fmt.Fprintf(&b, "archived revisions: %v\n", revisions)
	}
	if len(stat.History) > 0 {
		b.WriteString("recent outcomes:\n")
		start := 0
		if len(stat.History) > 5 {
			start = len(stat.History) - 5
		}
		for _, outcome := range stat.History[start:] {
			line := fmt.Sprintf("- %s: %s", outcome.At.UTC().Format("2006-01-02T15:04:05Z"), outcome.Result)
			if outcome.Target != "" {
				line += " on " + outcome.Target
			}
			if outcome.Severity != "" {
				line += " [" + outcome.Severity + "]"
			}
			if outcome.Note != "" {
				line += " — " + outcome.Note
			}
			b.WriteString(line + "\n")
		}
	}
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func writePlaybookItems(b *strings.Builder, label string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", label)
	for _, item := range items {
		fmt.Fprintf(b, "  - %s\n", item)
	}
}

func securityPlaybookSelect(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	limit := p.Limit
	if limit <= 0 {
		limit = 3
	}
	selections, err := store.SelectPlaybooks(secops.PlaybookSelectOptions{
		Target:        p.Target,
		AssetType:     p.AssetType,
		Phase:         p.Phase,
		Tags:          p.Tags,
		Limit:         limit,
		RecordHistory: true,
	})
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Selected %d playbook(s) for target=%q asset_type=%q phase=%q (UCB over recorded outcomes):\n",
		len(selections), strings.TrimSpace(p.Target), strings.TrimSpace(p.AssetType), strings.TrimSpace(p.Phase))
	for i, sel := range selections {
		pb := sel.Playbook
		fmt.Fprintf(&b, "\n%d. %s — %s [%s | phase=%s | %s v%d]\n", i+1, pb.ID, pb.Title, pb.Category, pb.Phase, pb.Source, pb.Version)
		fmt.Fprintf(&b, "   score=%.3f (mean=%.2f exploration=%.2f context=%.2f trials=%d wins=%d) — %s\n",
			sel.Score, sel.MeanReward, sel.Exploration, sel.ContextBoost, sel.Trials, sel.Wins, sel.Reason)
		if len(pb.Adapters) > 0 {
			fmt.Fprintf(&b, "   adapters: %s\n", strings.Join(pb.Adapters, ", "))
		}
		if len(pb.CWEs) > 0 {
			fmt.Fprintf(&b, "   cwes: %s\n", strings.Join(pb.CWEs, ", "))
		}
		fmt.Fprintf(&b, "   description: %s\n", pb.Description)
		writePlaybookItems(&b, "   checks", pb.Checks)
		writePlaybookItems(&b, "   validation", pb.Validation)
		if len(pb.Probes) > 0 {
			writePlaybookItems(&b, "   probes", pb.Probes)
		}
	}
	b.WriteString("\nPlaybooks are guidance, not proof: only report a finding after evidence confirms it. " +
		"After applying one, record the result with action=feedback (id, result=confirmed|no_finding|refuted|false_positive, target) " +
		"or set triage.playbook on the finding so confirming/rejecting it records the outcome automatically.\n")
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func securityPlaybookFeedback(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" && p.Playbook != nil {
		id = strings.ToLower(strings.TrimSpace(p.Playbook.ID))
	}
	if id == "" {
		return fantasy.NewTextErrorResponse("id is required for feedback")
	}
	result, err := secops.ParsePlaybookResult(p.Result)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	stat, err := store.RecordPlaybookOutcome(secops.PlaybookOutcome{
		PlaybookID: id,
		Target:     p.Target,
		AssetType:  p.AssetType,
		Phase:      p.Phase,
		Result:     result,
		Severity:   p.Severity,
		FindingKey: p.FindingKey,
		Note:       p.Note,
	})
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Recorded %s for %s: trials=%d wins=%d failures=%d (no_finding=%d refuted=%d false_positive=%d) mean_reward=%.2f\n",
		result, id, stat.Trials, stat.Wins, stat.Failures(), stat.NoFindings, stat.Refuted, stat.FalsePositives, stat.MeanReward())
	b.WriteString("Outcome saved in .atlas/security/playbooks/state.json; future select calls rank this playbook with the updated UCB score.\n")
	return fantasy.NewTextResponse(b.String())
}

func securityPlaybookSave(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	if p.Playbook == nil {
		return fantasy.NewTextErrorResponse("playbook is required for save")
	}
	pb := p.Playbook.playbook()
	if strings.TrimSpace(pb.ID) == "" {
		pb.ID = strings.TrimSpace(p.ID)
	}
	saved, err := store.SaveCustomPlaybook(pb)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Saved custom playbook %s (v%d): %s [%s | phase=%s]\n", saved.ID, saved.Version, saved.Title, saved.Category, saved.Phase)
	if saved.BasedOn != "" {
		fmt.Fprintf(&b, "based_on: %s\n", saved.BasedOn)
	}
	fmt.Fprintf(&b, "Stored under %s. It is now part of the library for action=list/select and is scored alongside built-in playbooks.\n", store.CustomPlaybooksDir())
	return fantasy.NewTextResponse(b.String())
}

func securityPlaybookEvolve(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	suggestions, err := store.EvolutionSuggestions(p.Limit)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	if len(suggestions) == 0 {
		return fantasy.NewTextResponse("No playbook evolution suggestions yet: record more outcomes with action=feedback (or attribute findings via triage.playbook) and confirm findings with CWEs so gaps become visible.\n")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Playbook evolution suggestions (%d):\n", len(suggestions))
	for i, s := range suggestions {
		fmt.Fprintf(&b, "\n%d. [%s] ", i+1, s.Kind)
		switch s.Kind {
		case secops.SuggestionKindRefine:
			fmt.Fprintf(&b, "%s", s.PlaybookID)
		default:
			fmt.Fprintf(&b, "%s", s.SuggestedID)
		}
		if s.Category != "" {
			fmt.Fprintf(&b, " | category=%s", s.Category)
		}
		if len(s.CWEs) > 0 {
			fmt.Fprintf(&b, " | cwes=%s", strings.Join(s.CWEs, ", "))
		}
		fmt.Fprintf(&b, "\n   reason: %s\n", s.Reason)
		if s.Trials > 0 || s.Wins > 0 || s.Failures > 0 {
			fmt.Fprintf(&b, "   stats: trials=%d wins=%d failures=%d\n", s.Trials, s.Wins, s.Failures)
		}
		for _, line := range s.Evidence {
			fmt.Fprintf(&b, "   evidence: %s\n", line)
		}
	}
	b.WriteString("\nTo act on a suggestion, either draft a playbook with action=generate (suggestion=<id>) " +
		"for deterministic evaluation, or save a validated custom playbook directly with action=save " +
		"(pb-... id, based_on the source playbook, rationale with the evidence, checks, validation and optional probes). " +
		"Built-in ids are reserved; saving an existing custom id increments its version.\n")
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func securityPlaybookGenerate(ctx context.Context, store *secops.Store, generator SecurityPlaybookGenerator, p SecurityPlaybookParams) fantasy.ToolResponse {
	if generator == nil {
		return fantasy.NewTextErrorResponse("playbook generation is unavailable in this session (no reviewer model is wired)")
	}
	suggestion := strings.TrimSpace(p.Suggestion)
	if suggestion == "" {
		suggestion = strings.TrimSpace(p.ID)
	}
	if suggestion == "" {
		return fantasy.NewTextErrorResponse("suggestion is required for generate; run action=evolve to list suggestions")
	}
	req, err := store.BuildPlaybookGenerationRequest(suggestion)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	pb, err := generator(ctx, req)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	candidate, err := store.SavePlaybookCandidate(pb, &req.Suggestion)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Generated candidate %s (status=%s): %s [%s | phase=%s]\n",
		candidate.ID, candidate.Status, candidate.Playbook.Title, candidate.Playbook.Category, candidate.Playbook.Phase)
	fmt.Fprintf(&b, "evaluation: passed=%t score=%.2f\n", candidate.Evaluation.Passed, candidate.Evaluation.Score)
	for _, check := range candidate.Evaluation.Checks {
		status := "pass"
		if !check.Passed {
			status = "FAIL"
		}
		if check.Detail != "" {
			fmt.Fprintf(&b, "- %s: %s — %s\n", check.Name, status, check.Detail)
		} else {
			fmt.Fprintf(&b, "- %s: %s\n", check.Name, status)
		}
	}
	if candidate.Evaluation.Passed {
		fmt.Fprintf(&b, "\nCandidate is stored under .atlas/security/playbooks/candidates and does not affect selection yet. "+
			"Promote it with action=promote id=%s, or reject it with action=reject.\n", candidate.ID)
	} else {
		b.WriteString("\nThe candidate did not pass every evaluation gate so promotion will refuse it. " +
			"Fix the failed checks by regenerating or saving a corrected version (action=save), or reject it with action=reject.\n")
	}
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func securityPlaybookCandidates(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	candidates, err := store.LoadPlaybookCandidates()
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	status := strings.ToLower(strings.TrimSpace(p.Status))
	limit := p.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	var b strings.Builder
	shown := 0
	for _, candidate := range candidates {
		if status != "" && candidate.Status != status {
			continue
		}
		if shown == limit {
			b.WriteString("... more candidates omitted; raise limit or filter by status.\n")
			break
		}
		shown++
		fmt.Fprintf(&b, "- %s | %s | %s | eval passed=%t score=%.2f\n",
			candidate.ID, candidate.Status, candidate.Playbook.Title, candidate.Evaluation.Passed, candidate.Evaluation.Score)
		for _, check := range candidate.Evaluation.Checks {
			if !check.Passed {
				fmt.Fprintf(&b, "  failed %s: %s\n", check.Name, check.Detail)
			}
		}
		if candidate.PromotedVersion > 0 {
			fmt.Fprintf(&b, "  promoted version: v%d\n", candidate.PromotedVersion)
		}
		if candidate.RejectionReason != "" {
			fmt.Fprintf(&b, "  rejection reason: %s\n", candidate.RejectionReason)
		}
	}
	if shown == 0 {
		b.WriteString("No playbook candidates recorded.\n")
	}
	b.WriteString("Candidates never affect selection until action=promote succeeds (all evaluation gates are re-checked against the current library).\n")
	return fantasy.NewTextResponse(truncateSecurityText(b.String(), maxSecurityPlaybookRunes))
}

func securityPlaybookPromote(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return fantasy.NewTextErrorResponse("id is required for promote")
	}
	saved, err := store.PromotePlaybookCandidate(id)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	return fantasy.NewTextResponse(fmt.Sprintf("Promoted candidate %s into the library as custom playbook v%d: %s. "+
		"The previous version (if any) is archived under .atlas/security/playbooks/revisions and can be restored with action=rollback.\n",
		saved.ID, saved.Version, saved.Title))
}

func securityPlaybookReject(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return fantasy.NewTextErrorResponse("id is required for reject")
	}
	if err := store.RejectPlaybookCandidate(id, p.Reason); err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	return fantasy.NewTextResponse(fmt.Sprintf("Rejected candidate %s; it cannot be promoted. Regenerate it to re-evaluate.\n", id))
}

func securityPlaybookRollback(store *secops.Store, p SecurityPlaybookParams) fantasy.ToolResponse {
	id := strings.ToLower(strings.TrimSpace(p.ID))
	if id == "" {
		return fantasy.NewTextErrorResponse("id is required for rollback")
	}
	if p.Version <= 0 {
		return fantasy.NewTextErrorResponse("version is required for rollback; see action=show archived revisions")
	}
	restored, err := store.RollbackCustomPlaybook(id, p.Version)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error())
	}
	return fantasy.NewTextResponse(fmt.Sprintf("Rolled back %s to archived v%d as new version v%d.\n", restored.ID, p.Version, restored.Version))
}
