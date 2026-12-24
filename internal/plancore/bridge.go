package plancore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// TodoEvidenceFrom converts plan evidence into the session task ledger's
// bounded evidence shape.
func todoEvidenceFrom(ev Evidence) session.TodoEvidence {
	kind := ev.Kind
	switch kind {
	case EvidenceTest, EvidenceDebug, EvidenceCommand, "":
		kind = "command"
	case EvidenceInspection:
		kind = "inspection"
	case EvidenceUser:
		kind = "user"
	default:
		kind = "inspection"
	}
	var detail strings.Builder
	if ev.Command != "" {
		detail.WriteString("$ " + ev.Command)
		if ev.Result != "" {
			detail.WriteString(" => " + ev.Result)
		}
		if ev.Detail != "" {
			detail.WriteString(": ")
		}
	}
	detail.WriteString(ev.Detail)
	if detail.Len() == 0 {
		detail.WriteString("recorded evidence " + ev.ID)
	}
	text := detail.String()
	if len(text) > 4000 {
		text = text[:4000]
	}
	return session.TodoEvidence{Kind: kind, Detail: text}
}

// TodosFromPlan materializes the plan's open and completed items into the
// session task ledger shape so workflow dispatch, ready-wave scheduling and
// task quality gates can work from the same source. Skipped items are
// omitted; dependencies on omitted items are dropped.
func TodosFromPlan(p *Plan) ([]session.Todo, error) {
	if p == nil {
		return nil, nil
	}
	included := map[string]bool{}
	for _, it := range p.Items {
		if it.Status != ItemSkipped {
			included[it.ID] = true
		}
	}
	var todos []session.Todo
	for _, it := range p.Items {
		if it.Status == ItemSkipped {
			continue
		}
		todo := session.Todo{
			ID:                 it.ID,
			Agent:              it.OwnerRole,
			OwnedPaths:         append([]string(nil), it.OwnedPaths...),
			Content:            it.Title,
			ActiveForm:         it.Title,
			AcceptanceCriteria: append([]string(nil), it.Acceptance...),
		}
		if len(todo.AcceptanceCriteria) > 16 {
			todo.AcceptanceCriteria = todo.AcceptanceCriteria[:16]
		}
		for _, dep := range it.DependsOn {
			if included[dep] {
				todo.DependsOn = append(todo.DependsOn, dep)
			}
		}
		switch it.Status {
		case ItemDone:
			todo.Status = session.TodoStatusCompleted
			todo.Verification = "passed"
		case ItemInProgress:
			todo.Status = session.TodoStatusInProgress
			todo.Verification = "pending"
		default:
			todo.Status = session.TodoStatusPending
			todo.Verification = "pending"
		}
		for _, ev := range it.Evidence {
			if len(todo.Evidence) >= 16 {
				break
			}
			todo.Evidence = append(todo.Evidence, todoEvidenceFrom(ev))
		}
		if err := session.ValidateTodo(todo); err != nil {
			return nil, fmt.Errorf("item %s cannot be materialized as a task: %w", it.ID, err)
		}
		todos = append(todos, todo)
	}
	if err := session.ValidateTaskGraph(todos); err != nil {
		return nil, err
	}
	return todos, nil
}

// WorkplanFromPlan projects the plan into the work contract that the harness
// reads at request start and checks at turn end. Done items map to done
// features, skipped items are omitted, and item verify commands become the
// per-feature check.
func WorkplanFromPlan(p *Plan) *workplan.Plan {
	if p == nil {
		return nil
	}
	out := &workplan.Plan{Goal: p.Goal}
	for i, cmd := range p.Verify {
		if len(out.Verify) >= 16 {
			break
		}
		out.Verify = append(out.Verify, workplan.Check{Name: fmt.Sprintf("contract-%d", i+1), Command: cmd})
	}
	for _, it := range p.Items {
		if it.Status == ItemSkipped {
			continue
		}
		feature := workplan.Feature{
			ID:         it.ID,
			Title:      it.Title,
			Acceptance: strings.Join(it.Acceptance, "; "),
			Done:       it.Status == ItemDone,
		}
		if len(it.Verify) > 0 {
			feature.Verify = it.Verify[0]
		}
		out.Features = append(out.Features, feature)
	}
	for _, a := range p.Assumptions {
		if len(out.Assumptions) >= 30 {
			break
		}
		out.Assumptions = append(out.Assumptions, fmt.Sprintf("%s: %s (validate: %s)", a.ID, a.Text, a.ValidateBy))
	}
	return out
}

// ApplyWorkplan writes .atlas/work.json from the plan so the existing
// verification-contract gate enforces the plan's checks. It replaces the
// previous work contract.
func ApplyWorkplan(root string, p *Plan) error {
	if p == nil {
		return fmt.Errorf("no plan to apply")
	}
	if root == "" || workplan.IsAtlasHome(root) {
		return fmt.Errorf("cannot apply a work contract at this location")
	}
	contract := WorkplanFromPlan(p)
	data, err := json.MarshalIndent(contract, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(root, workplan.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Validate through the same parser the harness uses before replacing
	// the file, so a projection bug can never leave an unreadable contract.
	if _, err := workplan.Parse(append(data, '\n')); err != nil {
		return fmt.Errorf("projected work contract is invalid: %w", err)
	}
	path := filepath.Join(dir, workplan.PlanFile)
	tmp, err := os.CreateTemp(dir, ".work-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
