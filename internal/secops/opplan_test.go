package secops

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOpplanBuildRefreshAndManualControl(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	_, err := store.LoadOpplan()
	require.ErrorIs(t, err, ErrOpplanMissing)

	// Without a scope the plan is a draft with a clear warning.
	draft, err := store.EnsureOpplan("baseline")
	require.NoError(t, err)
	require.Equal(t, OpplanStatusDraft, draft.Status)
	require.False(t, draft.RoE.Authorized)
	require.NotEmpty(t, draft.Progress.Warnings)
	require.Equal(t, "recon-authorization", draft.Objectives[0].ID)

	// Authorize a target with a reference and rebuild.
	scope := DefaultScope()
	scope.AllowActive = true
	scope.RateLimit = 5
	_, err = scope.Add("app.example")
	require.NoError(t, err)
	scope.Note = "authorized by ticket #42"
	require.NoError(t, store.SaveScope(scope))

	plan, err := store.BuildOpplan("Assess app.example")
	require.NoError(t, err)
	require.Equal(t, OpplanStatusActive, plan.Status)
	require.True(t, plan.RoE.Authorized)
	require.Equal(t, "authorized by ticket #42", plan.RoE.Reference)
	require.True(t, plan.RoE.AllowActive)
	require.Equal(t, 5, plan.RoE.RateLimit)
	require.Equal(t, "recon-authorization", plan.Objectives[0].ID)
	require.Equal(t, ObjectiveStatusDone, plan.Objectives[0].Status)
	require.Equal(t, "recon-discovery", plan.Progress.Next[0].ObjectiveID)
	require.Equal(t, "app.example", plan.Progress.Next[0].Target)

	var testObjectives []OpplanObjective
	for _, obj := range plan.Objectives {
		if strings.HasPrefix(obj.ID, "test-") {
			testObjectives = append(testObjectives, obj)
		}
	}
	require.NotEmpty(t, testObjectives)
	for _, obj := range testObjectives {
		require.Equal(t, PlaybookPhaseTesting, obj.Phase)
		require.Equal(t, "app.example", obj.Target)
		require.Equal(t, []string{"map-surface"}, obj.DependsOn)
	}
	var report *OpplanObjective
	for i := range plan.Objectives {
		if plan.Objectives[i].ID == "report" {
			report = &plan.Objectives[i]
		}
	}
	require.NotNil(t, report)
	require.True(t, report.Manual)
	require.Equal(t, ObjectiveStatusPending, report.Status)

	// Recon and mapping runs complete their objectives in order.
	dnsRun := Run{ID: "run-dns", Adapter: "dns", Target: "app.example", Status: RunCompleted, StartedAt: time.Now().UTC()}
	require.NoError(t, store.SaveRun(dnsRun))
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, "recon-discovery"))
	require.Equal(t, ObjectiveStatusActive, objectiveStatus(plan, "map-surface"))
	require.Equal(t, PlaybookPhaseMapping, plan.Progress.CurrentPhase)

	webRun := Run{ID: "run-web", Adapter: "web", Target: "app.example", Status: RunCompleted, StartedAt: time.Now().UTC()}
	require.NoError(t, store.SaveRun(webRun))
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, "map-surface"))
	for _, obj := range plan.Objectives {
		if strings.HasPrefix(obj.ID, "test-") {
			require.Equal(t, ObjectiveStatusActive, obj.Status)
		}
	}

	// Recording a playbook outcome for the target completes its test objective.
	firstTest := testObjectives[0]
	_, err = store.RecordPlaybookOutcome(PlaybookOutcome{
		PlaybookID: firstTest.PlaybookID, Target: "app.example",
		AssetType: "web", Phase: PlaybookPhaseTesting, Result: PlaybookResultConfirmed,
	})
	require.NoError(t, err)
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, firstTest.ID))
	require.Contains(t, objectiveEvidence(plan, firstTest.ID), "playbook "+firstTest.PlaybookID+" outcome confirmed")

	// An untriaged finding blocks validation; triaging it completes validation.
	finding := Finding{
		ID: "F1", Title: "Reflected XSS", Severity: SeverityHigh, Status: StatusUnconfirmed,
		Tool: "templates", Template: "template:xss", Target: "app.example/search", CWE: []string{"CWE-79"},
	}
	runWithFinding := Run{
		ID: "run-find", Adapter: "templates", Target: "app.example", Status: RunCompleted,
		StartedAt: time.Now().UTC(), Findings: []Finding{finding},
	}
	require.NoError(t, store.SaveRun(runWithFinding))
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusActive, objectiveStatus(plan, "validate-findings"))

	key := FindingKey(runWithFinding.Target, finding)
	require.NoError(t, store.SaveTriageRecord(TriageRecord{
		Key: key, RunID: runWithFinding.ID, FindingID: finding.ID, Target: runWithFinding.Target,
		Title: finding.Title, Status: TriageConfirmed, Severity: SeverityHigh, CWE: finding.CWE,
	}))
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, "validate-findings"))
	require.Equal(t, ObjectiveStatusActive, objectiveStatus(plan, "report"))
	nextIDs := make([]string, 0, len(plan.Progress.Next))
	for _, action := range plan.Progress.Next {
		nextIDs = append(nextIDs, action.ObjectiveID)
	}
	require.Contains(t, nextIDs, "report")

	// Marking the manual report objective done and skipping remaining test
	// objectives completes the plan; a refresh keeps manual decisions.
	plan, err = store.UpdateOpplanObjective("report", ObjectiveStatusDone, "report.md generated")
	require.NoError(t, err)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, "report"))
	for _, obj := range plan.Objectives {
		if strings.HasPrefix(obj.ID, "test-") && obj.Status != ObjectiveStatusDone {
			plan, err = store.UpdateOpplanObjective(obj.ID, ObjectiveStatusSkipped, "covered by another test")
			require.NoError(t, err)
		}
	}
	require.Equal(t, OpplanStatusCompleted, plan.Status)
	require.Equal(t, plan.Progress.Total, plan.Progress.Completed)
	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Equal(t, OpplanStatusCompleted, plan.Status)
	require.Equal(t, ObjectiveStatusDone, objectiveStatus(plan, "report"))
	require.Contains(t, objectiveEvidence(plan, "report"), "report.md generated")

	_, err = store.UpdateOpplanObjective("report", "bogus", "")
	require.ErrorContains(t, err, "unknown objective status")
	_, err = store.UpdateOpplanObjective("missing", ObjectiveStatusDone, "")
	require.ErrorContains(t, err, "unknown objective")

	markdown := RenderOpplanMarkdown(plan)
	require.Contains(t, markdown, "# Engagement plan: Assess app.example")
	require.Contains(t, markdown, "## Objectives")
}

func TestOpplanExpiredRoEBlocksTesting(t *testing.T) {
	t.Parallel()
	store := NewStore(t.TempDir())
	scope := DefaultScope()
	_, err := scope.Add("app.example")
	require.NoError(t, err)
	scope.Note = "ticket"
	require.NoError(t, store.SaveScope(scope))
	plan, err := store.BuildOpplan("expiry")
	require.NoError(t, err)
	plan.RoE.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	require.NoError(t, store.saveOpplan(plan))

	plan, err = store.RefreshOpplan()
	require.NoError(t, err)
	require.Contains(t, strings.Join(plan.Progress.Warnings, " "), "authorization window expired")
	require.NotEqual(t, ObjectiveStatusActive, objectiveStatus(plan, "map-surface"))
	for _, obj := range plan.Objectives {
		if obj.Phase == PlaybookPhaseTesting || obj.Phase == PlaybookPhaseValidation || obj.Phase == PlaybookPhaseMapping {
			require.Equal(t, ObjectiveStatusBlocked, obj.Status, obj.ID)
		}
	}
	require.Equal(t, "recon-authorization", plan.Objectives[0].ID)
	require.Equal(t, ObjectiveStatusDone, plan.Objectives[0].Status)
}

func objectiveStatus(plan Opplan, id string) string {
	for _, obj := range plan.Objectives {
		if obj.ID == id {
			return obj.Status
		}
	}
	return ""
}

func objectiveEvidence(plan Opplan, id string) string {
	for _, obj := range plan.Objectives {
		if obj.ID == id {
			return strings.Join(obj.Evidence, "; ")
		}
	}
	return ""
}
