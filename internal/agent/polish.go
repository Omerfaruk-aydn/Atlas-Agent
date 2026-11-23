package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workplan"
)

// Every successful edit counts as progress for the stall detector, so an
// agent that keeps adjusting finished work is never told to stop: measured on
// Grok, one turn made 182 edits in 148 steps and never ended. The polish
// guard closes that gap in two ways. Once the plan is complete and every
// check passes, only a few further edits still count as progress, the agent
// is reminded twice to finish, and a long run of edits after that ends the
// turn. And when many steps pass without any plan item changing status, the
// agent is asked once per stretch to bring the plan up to date, so finished
// items are recorded and the first rule can apply. Neither rule acts while
// work is open: an open item, a failing check or a quality error keeps the
// guard quiet.
const (
	// polishEditAllowance is how many edits after completion still count as
	// progress before the first reminder.
	polishEditAllowance = 8
	// polishStopEdits ends the turn: that many edits after completion.
	polishStopEdits = 3 * polishEditAllowance
	// planCheckpointSteps is how many steps may pass without any plan item
	// changing status before the agent is asked to update the plan.
	planCheckpointSteps = 40
)

// polishGuard is one turn's view of edits made after the work was complete.
type polishGuard struct {
	// complete is set while the plan is complete and every check passes;
	// base is the edit count when that was first observed.
	complete bool
	base     int
	notes    int
	// planMark summarizes item statuses; planSince is the step count at
	// which it last changed and checkpoint the step of the last request.
	planMark   string
	planSince  int
	checkpoint int
}

// activity summarizes turn activity for the stall detector like
// activityMark, except that edits beyond the allowance after completion are
// not counted and the screenshots between them earn no credit.
func (g *polishGuard) activity(steps []fantasy.StepResult) string {
	edits, credit := activityCounts(steps)
	if g.complete && edits > g.base+polishEditAllowance {
		edits, credit = g.base+polishEditAllowance, 0
	}
	return fmt.Sprintf("act:%d:%d", edits, credit)
}

// watchPolish updates the guard after a step. It may queue a reminder for
// the next request and returns true when the turn should end.
func (a *sessionAgent) watchPolish(ctx context.Context, m *strategyMonitor, l *evaluatorLedger, id string, steps []fantasy.StepResult) bool {
	if a.isSubAgent {
		return false
	}
	statuses, open := a.planStatuses(ctx, id)
	l.mu.Lock()
	checksClean := len(l.qualityErrors) == 0
	for _, r := range l.runs {
		if r.failed {
			checksClean = false
		}
	}
	l.mu.Unlock()
	edits, _ := activityCounts(steps)

	m.mu.Lock()
	defer m.mu.Unlock()
	g := &m.polish
	mark := strings.Join(statuses, "|")
	if mark != g.planMark {
		g.planMark, g.planSince = mark, len(steps)
	}
	complete := len(statuses) > 0 && open == 0 && checksClean
	switch {
	case complete && !g.complete:
		g.complete, g.base, g.notes = true, edits, 0
	case !complete:
		g.complete = false
	}
	if g.complete {
		after := edits - g.base
		switch {
		case after >= polishStopEdits:
			m.stopped = fmt.Sprintf("stopped: the plan was complete and every check passed, then %d further edits followed; the turn ends here instead of polishing finished work", after)
			return true
		case after >= 2*polishEditAllowance && g.notes < 2:
			g.notes = 2
			m.pending = polishReminder(after, true)
		case after >= polishEditAllowance && g.notes < 1:
			g.notes = 1
			m.pending = polishReminder(after, false)
		}
		return false
	}
	if len(statuses) > 0 && m.pending == "" && len(steps)-g.planSince >= planCheckpointSteps && len(steps)-g.checkpoint >= planCheckpointSteps {
		g.checkpoint = len(steps)
		m.pending = fmt.Sprintf(`<plan_checkpoint>
%d steps have passed without any plan item changing status. Bring the plan up to date now: mark every item that is finished, with the evidence you already have, and name exactly what remains for each open item. If what remains is only polishing beyond what the request asks for, record the items as done and finish with your report instead of continuing.
</plan_checkpoint>`, len(steps)-g.planSince)
	}
	return false
}

func polishReminder(edits int, final bool) string {
	text := fmt.Sprintf(`<polish_check>
The plan is complete and every check passes, and %d edits have followed since. Further edits are polishing finished work. Finish now with your report, unless a specific requirement of the request is still unmet: then name that requirement and fix only it.`, edits)
	if final {
		text += fmt.Sprintf(" This is the last reminder: at %d edits after completion the turn ends.", polishStopEdits)
	}
	return text + "\n</polish_check>"
}

// planStatuses lists the status of every item of the session's task
// contract and of the project feature list, and counts the open ones.
func (a *sessionAgent) planStatuses(ctx context.Context, id string) ([]string, int) {
	var statuses []string
	open := 0
	if a.engineering != nil {
		if st, err := a.engineering.Read(ctx, engineering.GetScope(ctx, id).SessionID); err == nil && st.Work != nil {
			for _, item := range st.Work.Items {
				statuses = append(statuses, item.ID+":"+item.Status)
				if item.Status == engineering.ItemOpen || item.Status == engineering.ItemImplemented {
					open++
				}
			}
		}
	}
	if a.workingDir != "" {
		if plan, _, err := workplan.Load(a.projectRoot(id)); err == nil && plan != nil {
			for _, feature := range plan.Features {
				statuses = append(statuses, fmt.Sprintf("feature:%s:%t", feature.ID, feature.Done))
				if !feature.Done {
					open++
				}
			}
		}
	}
	slices.Sort(statuses)
	return statuses, open
}

// activityCounts returns the successful edits of the turn and the distinct
// screenshots taken since the last of them, up to shotCreditPerEdit.
func activityCounts(steps []fantasy.StepResult) (edits, credit int) {
	seen := map[[32]byte]bool{}
	for _, step := range steps {
		for _, r := range step.Content.ToolResults() {
			if _, failed := r.Result.(fantasy.ToolResultOutputContentError); failed {
				continue
			}
			if slices.Contains(progressEdits, r.ToolName) {
				edits++
				credit = 0
				clear(seen)
				continue
			}
			if media, ok := mediaOutput(r.Result); ok && credit < shotCreditPerEdit {
				sum := sha256.Sum256([]byte(media.Data))
				if !seen[sum] {
					seen[sum] = true
					credit++
				}
			}
		}
	}
	return edits, credit
}
