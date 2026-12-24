package speccore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/plancore"
	"github.com/stretchr/testify/require"
)

func validSpec() Spec {
	return Spec{
		ID:          "health-endpoint",
		Title:       "Health endpoint",
		Summary:     "Expose GET /healthz so deployments can probe liveness.",
		Goal:        "A deployment can verify liveness with GET /healthz returning 200.",
		NonGoals:    []string{"Readiness checks for dependencies"},
		Constraints: []string{"Must not require authentication"},
		Owners:      []string{"backend"},
		Requirements: []Requirement{
			{
				ID:         "R1",
				Title:      "Healthz route",
				Text:       "GET /healthz responds with 200 OK and a JSON status body.",
				Priority:   PriorityMust,
				Acceptance: []string{"GET /healthz returns HTTP 200 with {\"status\":\"ok\"}"},
				Verify:     []string{"go test ./internal/health/..."},
				Paths:      []string{"internal/health/health.go"},
			},
			{
				ID:         "R2",
				Title:      "Route registration",
				Text:       "The server router registers /healthz without authentication middleware.",
				Priority:   PriorityShould,
				Acceptance: []string{"/healthz is reachable without a session cookie"},
				Verify:     []string{"go test ./internal/server/... -run TestHealthz"},
				Paths:      []string{"internal/server"},
				DependsOn:  []string{"R1"},
			},
		},
		Decisions: []Decision{
			{
				ID:           "D1",
				Title:        "Dedicated health package",
				Status:       DecisionAccepted,
				Context:      "Several HTTP entrypoints need the same handler.",
				Choice:       "Create internal/health with a small handler.",
				Rationale:    "Avoids import cycles between server and CLI entrypoints.",
				Alternatives: []string{"Inline handler in internal/server: couples CLI probe to server wiring"},
			},
		},
		Verify: []string{"go test ./internal/health/... ./internal/server/..."},
	}
}

func writeLinkedFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func TestCreateDefaultsAndCleanLint(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	in := validSpec()
	in.ID = ""
	created, err := Create(root, in, false)
	require.NoError(t, err)
	require.NotEmpty(t, created.ID)
	require.Equal(t, 1, created.Version)
	require.Equal(t, StatusDraft, created.Status)
	require.NotEmpty(t, created.Digest)
	errs, warns := SplitProblems(Lint(created))
	require.Empty(t, FormatProblems(errs))
	require.Empty(t, FormatProblems(warns))
	require.FileExists(t, SpecPath(root, created.ID))
	require.FileExists(t, markdownPath(root, created.ID))
	loaded, err := Load(root, created.ID)
	require.NoError(t, err)
	require.Equal(t, created.Digest, loaded.Digest)
	dup := validSpec()
	dup.ID = created.ID
	_, err = Create(root, dup, false)
	require.Error(t, err)
	require.Contains(t, err.Error(), "already exists")
}

func TestLintCatchesWeakSpecifications(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	in := validSpec()
	in.ID = "weak"
	in.Requirements[0].Acceptance = []string{"works"}
	in.Requirements[0].Verify = nil
	in.Requirements[0].Inspect = nil
	in.Requirements[0].Paths = []string{"../escape.go"}
	in.Requirements[1].DependsOn = []string{"R9"}
	in.Decisions[0].Rationale = ""
	created, err := Create(root, in, false)
	require.NoError(t, err)
	problems := Lint(created)
	formatted := FormatProblems(problems)
	for _, want := range []string{
		"acceptance[0]", "not observable", "no verification", "depends on unknown requirement", "must stay inside the project", "has no rationale",
	} {
		require.Contains(t, formatted, want)
	}
}

func TestLintRejectsBrokenCommandsAndCycles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	in := validSpec()
	in.ID = "broken"
	in.Requirements[0].DependsOn = []string{"R2"}
	in.Requirements[0].Verify = []string{"npm run dev"}
	in.Verify = []string{"inspect the page manually"}
	created, err := Create(root, in, false)
	require.NoError(t, err)
	formatted := FormatProblems(Lint(created))
	require.Contains(t, formatted, "requirement dependencies form a cycle")
	require.Contains(t, formatted, "starts a server")
	require.Contains(t, formatted, "manual step")
}

func TestReviewApprovalAndReviseLifecycle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec, err := Create(root, validSpec(), false)
	require.NoError(t, err)

	_, err = Approve(root, spec.ID, spec.Digest, "user", ApprovalAlways, "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "passing independent review")

	_, err = RecordReview(root, spec.ID, spec.Digest, VerdictFail, nil, "review")
	require.Error(t, err)
	failed, err := RecordReview(root, spec.ID, spec.Digest, VerdictFail, []string{"R2 misses the unauth requirement"}, "review")
	require.NoError(t, err)
	require.Equal(t, StatusDraft, failed.Status)

	reviewed, err := RecordReview(root, spec.ID, spec.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	require.Equal(t, StatusInReview, reviewed.Status)

	_, err = Approve(root, spec.ID, "sha256:stale", "user", ApprovalAlways, "")
	require.Error(t, err)
	approved, err := Approve(root, spec.ID, spec.Digest, "user", ApprovalAlways, "ship it")
	require.NoError(t, err)
	require.Equal(t, StatusApproved, approved.Status)
	require.True(t, Summary(approved).Approved)

	implementing, err := Implement(root, spec.ID)
	require.NoError(t, err)
	require.Equal(t, StatusImplementing, implementing.Status)

	changed := validSpec()
	changed.Goal = "A deployment can verify liveness with GET /healthz returning 200 and server uptime."
	_, err = Update(root, spec.ID, changed)
	require.Error(t, err)
	require.Contains(t, err.Error(), "use revise")

	revised, err := Revise(root, spec.ID, changed, "Add uptime to the health payload")
	require.NoError(t, err)
	require.Equal(t, 2, revised.Version)
	require.Equal(t, StatusDraft, revised.Status)
	require.Empty(t, revised.Approvals)
	require.Empty(t, revised.Reviews)
	require.Empty(t, revised.Verifications)
	require.Len(t, revised.Revisions, 1)
	require.Equal(t, "Add uptime to the health payload", revised.Revisions[0].Reason)

	versions, err := History(root, spec.ID)
	require.NoError(t, err)
	require.Equal(t, []int{1}, versions)
	old, err := LoadVersion(root, spec.ID, 1)
	require.NoError(t, err)
	require.Equal(t, StatusImplementing, old.Status)
	require.Equal(t, 1, old.Version)

	// An identical definition cannot become a new version.
	_, err = Revise(root, spec.ID, Spec{
		ID: spec.ID, Title: revised.Title, Summary: revised.Summary, Goal: revised.Goal,
		NonGoals: revised.NonGoals, Constraints: revised.Constraints, Owners: revised.Owners,
		Requirements: revised.Requirements, Decisions: revised.Decisions, Verify: revised.Verify,
	}, "no-op")
	require.Error(t, err)
	require.Contains(t, err.Error(), "identical definition digest")
}

func TestTurboApprovalSkipsReview(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec, err := Create(root, validSpec(), false)
	require.NoError(t, err)
	approved, err := Approve(root, spec.ID, spec.Digest, "auto", ApprovalTurbo, "")
	require.NoError(t, err)
	require.Equal(t, StatusApproved, approved.Status)
	ok, reason := AutoProceed(approved)
	require.True(t, ok, reason)
}

func TestVerifyBindsEvidenceAndDetectsDrift(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeLinkedFile(t, root, "internal/health/health.go", "package health\n")
	writeLinkedFile(t, root, "internal/server/server.go", "package server\n")
	spec, err := Create(root, validSpec(), false)
	require.NoError(t, err)
	_, err = RecordReview(root, spec.ID, spec.Digest, VerdictPass, nil, "review")
	require.NoError(t, err)
	_, err = Approve(root, spec.ID, spec.Digest, "user", ApprovalAlways, "")
	require.NoError(t, err)
	_, err = Implement(root, spec.ID)
	require.NoError(t, err)

	report, err := Drift(root, spec)
	require.NoError(t, err)
	require.True(t, report.Unverified)

	_, err = Verify(root, spec.ID, []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./internal/health/...", Result: ResultPass},
	}, "partial", "agent")
	require.Error(t, err)
	require.Contains(t, err.Error(), "missing passing evidence")

	_, err = Verify(root, spec.ID, []Evidence{
		{Kind: EvidenceCommand, Command: "go test ./internal/health/...", Result: ResultFail},
	}, "failed", "agent")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed result")

	evidence := []Evidence{
		{Kind: EvidenceTest, Command: "go test ./internal/health/...", Result: ResultPass, Detail: "ok"},
		{Kind: EvidenceTest, Command: "go test ./internal/server/... -run TestHealthz", Result: ResultPass},
		{Kind: EvidenceCommand, Command: "go test ./internal/health/... ./internal/server/...", Result: ResultPass},
	}
	verified, err := Verify(root, spec.ID, evidence, "verified locally", "agent")
	require.NoError(t, err)
	require.Equal(t, StatusVerified, verified.Status)
	require.Len(t, verified.Verifications, 1)
	require.NotEmpty(t, verified.Verifications[0].Evidence[0].ID)
	require.NotEmpty(t, verified.Verifications[0].Evidence[0].Hash)
	require.Contains(t, verified.Verifications[0].Fingerprints, "internal/health/health.go")
	require.Contains(t, verified.Verifications[0].Fingerprints, "internal/server/server.go")

	spec, err = Load(root, spec.ID)
	require.NoError(t, err)
	report, err = Drift(root, spec)
	require.NoError(t, err)
	require.True(t, report.Verified)
	require.False(t, report.Stale)
	require.Empty(t, report.Items)

	writeLinkedFile(t, root, "internal/health/health.go", "package health\n// changed\n")
	writeLinkedFile(t, root, "internal/server/extra.go", "package server\n")
	require.NoError(t, os.Remove(filepath.Join(root, "internal", "server", "server.go")))
	report, err = Drift(root, spec)
	require.NoError(t, err)
	require.True(t, report.Stale)
	kinds := map[string]string{}
	for _, item := range report.Items {
		kinds[item.Path] = item.Kind
		require.NotEmpty(t, item.RequirementID)
	}
	require.Equal(t, DriftChanged, kinds["internal/health/health.go"])
	require.Equal(t, DriftAdded, kinds["internal/server/extra.go"])
	require.Equal(t, DriftMissing, kinds["internal/server/server.go"])
	require.Contains(t, RenderDrift(report), "drift item")

	// Re-verifying refreshes the snapshot and clears drift.
	writeLinkedFile(t, root, "internal/server/server.go", "package server\n")
	refreshed, err := Verify(root, spec.ID, evidence, "re-verified", "agent")
	require.NoError(t, err)
	require.Len(t, refreshed.Verifications, 2)
	report, err = Drift(root, refreshed)
	require.NoError(t, err)
	require.False(t, report.Stale)
	require.Empty(t, report.Items)
}

func TestSupersedeDeprecateAndList(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first, err := Create(root, validSpec(), false)
	require.NoError(t, err)
	secondInput := validSpec()
	secondInput.ID = "health-endpoint-v2"
	secondInput.Title = "Health endpoint v2"
	secondInput.Supersedes = first.ID
	second, err := Create(root, secondInput, false)
	require.NoError(t, err)
	superseded, err := Supersede(root, first.ID, second.ID, "replaced by v2")
	require.NoError(t, err)
	require.Equal(t, StatusSuperseded, superseded.Status)
	require.Equal(t, second.ID, superseded.SupersededBy)
	replacement, err := Load(root, second.ID)
	require.NoError(t, err)
	require.Equal(t, first.ID, replacement.Supersedes)

	_, err = Supersede(root, first.ID, "missing", "x")
	require.Error(t, err)
	_, err = Deprecate(root, second.ID, "")
	require.Error(t, err)
	deprecated, err := Deprecate(root, second.ID, "no longer needed")
	require.NoError(t, err)
	require.Equal(t, StatusDeprecated, deprecated.Status)

	list, err := List(root)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, first.ID, list[0].ID)
	require.Empty(t, PromptBlock(root), "terminal specs must not be injected into agent context")
}

func TestPromptBlockListsActiveSpecs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec, err := Create(root, validSpec(), false)
	require.NoError(t, err)
	block := PromptBlock(root)
	require.Contains(t, block, spec.ID)
	require.Contains(t, block, "Project specifications")
	require.Contains(t, block, "spec")
}

func TestSeedPlanIsLintCleanAndTraceTracksProgress(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeLinkedFile(t, root, "internal/health/health.go", "package health\n")
	writeLinkedFile(t, root, "internal/server/server.go", "package server\n")
	spec, err := Create(root, validSpec(), false)
	require.NoError(t, err)

	seeded := SeedPlan(spec)
	require.Len(t, seeded.Items, 2)
	require.Len(t, seeded.Requirements, 2)
	require.Contains(t, seeded.Requirements[0].ItemIDs, "I-R1")

	plan, err := plancore.Create(root, seeded, false)
	require.NoError(t, err)
	errs, _ := plancore.SplitProblems(plancore.Lint(plan))
	require.Empty(t, plancore.FormatProblems(errs))

	trace := Trace(spec, plan)
	require.Equal(t, 2, trace.Requirements)
	require.Equal(t, 2, trace.Covered)
	require.Equal(t, 0, trace.Satisfied)
	require.NotEmpty(t, trace.Gaps)

	_, err = plancore.RecordReview(root, plan.Digest, plancore.VerdictPass, nil, "review")
	require.NoError(t, err)
	plan, err = plancore.Approve(root, plan.Digest, "user", plancore.ApprovalAlways, "")
	require.NoError(t, err)
	for _, it := range plan.Items {
		plan, err = plancore.StartItem(root, it.ID)
		require.NoError(t, err)
		current, _, err := plan.Item(it.ID)
		require.NoError(t, err)
		var ev []plancore.Evidence
		for _, cmd := range current.Verify {
			ev = append(ev, plancore.Evidence{Kind: plancore.EvidenceTest, Command: cmd, Result: plancore.ResultPass, Detail: "ok"})
		}
		plan, err = plancore.CompleteItem(root, it.ID, ev, "")
		require.NoError(t, err)
	}
	var proof []plancore.Evidence
	for _, cmd := range plan.Verify {
		proof = append(proof, plancore.Evidence{Kind: plancore.EvidenceCommand, Command: cmd, Result: plancore.ResultPass, Detail: "ok"})
	}
	plan, err = plancore.Finish(root, proof, "done")
	require.NoError(t, err)

	trace = Trace(spec, plan)
	require.Equal(t, 2, trace.Satisfied)
	require.Contains(t, trace.Gaps, "specification has no verification for the current definition")
	require.NotContains(t, strings.Join(trace.Gaps, "\n"), "open plan items")
}
