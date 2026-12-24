package workplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writePlan(t *testing.T, root, plan, progress string) {
	t.Helper()
	dir := filepath.Join(root, Dir)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	if plan != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, PlanFile), []byte(plan), 0o644))
	}
	if progress != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, ProgressFile), []byte(progress), 0o644))
	}
}

func TestLoadWithoutPlanIsNotAContract(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePlan(t, root, "", "notes only")
	plan, progress, err := Load(root)
	require.NoError(t, err)
	require.Nil(t, plan)
	require.Empty(t, progress)
	require.Empty(t, PromptBlock(root))
}

// The user's home folder has Atlas's own data folder as its .atlas. A plan
// an earlier request left there belongs to no project, so a chat started in
// that folder must not be held to it.
func TestAPlanInAtlasHomeIsNotAContract(t *testing.T) {
	// Not parallel: it changes the home folder.
	const planJSON = `{"goal":"an old, unrelated job","verify":[{"name":"x","command":"py tools/check.py"}]}`

	// A project, even one with its own .atlas/atlas.db, keeps its contract.
	project := t.TempDir()
	writePlan(t, project, planJSON, "notes")
	require.NoError(t, os.WriteFile(filepath.Join(project, Dir, "atlas.db"), []byte("db"), 0o644))
	kept, _, err := Load(project)
	require.NoError(t, err)
	require.NotNil(t, kept)
	require.False(t, IsAtlasHome(project))

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writePlan(t, home, planJSON, "notes")
	require.True(t, IsAtlasHome(home))
	plan, progress, err := Load(home)
	require.NoError(t, err)
	require.Nil(t, plan)
	require.Empty(t, progress)
	require.Empty(t, PromptBlock(home))
}

func TestRequirementsCoverContractAndFinishedFeatures(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePlan(t, root, `{
		"goal": "Bootable kernel with a shell",
		"verify": [{"name": "unit", "command": "  make   test "}],
		"features": [
			{"id": "F1", "title": "Boots", "verify": "make boot-test", "done": true},
			{"id": "F2", "title": "Timer interrupt", "verify": "make timer-test"},
			{"id": "F3", "title": "Shell", "acceptance": "prompt echoes input", "verify": "make test"}
		]
	}`, "")
	plan, _, err := Load(root)
	require.NoError(t, err)

	got := plan.Requirements()
	require.Len(t, got, 2, "open features do not require their check yet")
	require.Equal(t, "make test", got[0].Command, "commands are normalized")
	require.Equal(t, "make boot-test", got[1].Command)
	require.Contains(t, got[1].Reason, "F1")
	require.Len(t, plan.Open(), 2)
}

func TestLoadRejectsMalformedPlans(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"invalid json":     `{"verify": [`,
		"empty command":    `{"verify": [{"command": "  "}]}`,
		"missing id":       `{"features": [{"title": "x"}]}`,
		"duplicate id":     `{"features": [{"id": "A", "title": "x"}, {"id": "A", "title": "y"}]}`,
		"command too long": `{"verify": [{"command": "` + strings.Repeat("x", maxCommandLen+1) + `"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writePlan(t, root, body, "")
			_, _, err := Load(root)
			require.Error(t, err)
			block := PromptBlock(root)
			require.Contains(t, block, `status="unreadable"`, "a broken contract is reported, not hidden")
		})
	}
}

func TestLoadRejectsOversizedPlan(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePlan(t, root, `{"goal":"`+strings.Repeat("x", maxPlanBytes)+`"}`, "")
	_, _, err := Load(root)
	require.ErrorContains(t, err, "larger than")
}

func TestPromptBlockSummarizesPlanAndProgress(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	var features []string
	for i := range maxShownPending + 3 {
		features = append(features, `{"id": "F`+string(rune('a'+i))+`", "title": "feature"}`)
	}
	progress := strings.Repeat("old line\n", 400) + "Next: wire the timer"
	writePlan(t, root, `{"goal": "Ship it", "verify": [{"command": "go test ./..."}], "features": [`+strings.Join(features, ",")+`]}`, progress)

	block := PromptBlock(root)
	require.Contains(t, block, "Goal: Ship it")
	require.Contains(t, block, "Features: 0 of 11 done.")
	require.Contains(t, block, "… 3 more in the file")
	require.Contains(t, block, "- go test ./...")
	require.Contains(t, block, "Next: wire the timer", "the newest notes are kept")
	require.Less(t, len(block), 3000)
}

func TestPromptBlockAsksForAContractWhenThereIsNone(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writePlan(t, root, `{"goal": "x", "features": [{"id": "A", "title": "a"}]}`, "")
	require.Contains(t, PromptBlock(root), "no verify commands yet")
}

func TestSatisfies(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		ran, required string
		want          bool
	}{
		{"go test ./...", "go test ./...", true},
		{"cd app &&  go   test ./...", "go test ./...", true},
		{"CI=1 npm test 2>&1 | tail -20", "npm test", true},
		{"timeout 60 npm test", "npm test", true},
		{"env CI=1 npm test", "npm test", true},
		{"go test ./... && echo ok", "go test ./...", true},
		{"go test ./... || true", "go test ./...", false},
		{"go test ./...; exit 0", "go test ./...", false},
		{"! go test ./...", "go test ./...", false},
		{"go vet ./...", "go test ./...", false},
		{"anything", "", false},
		// Text inside a heredoc is data, not a command.
		{"cat > check.mjs <<'EOF'\nnode check.mjs\nEOF", "node check.mjs", false},
		{"cat > check.mjs <<EOF\ncd app && node check.mjs\nEOF", "node check.mjs", false},
		{"cat > check.mjs <<'EOF'\nnode check.mjs\nEOF\nnode check.mjs", "node check.mjs", true},
		{"cat > check.mjs <<'EOF'\nnode check.mjs\nEOF\ncd app && node check.mjs", "node check.mjs", true},
		// Quoted strings and comments are not executed as commands.
		{`echo "npm test"`, "npm test", false},
		{`node -e "console.log('npm test')"`, "npm test", false},
		{`grep -n "go test ./..." README.md`, "go test ./...", false},
		{`# npm test`, "npm test", false},
		{"echo ok # npm test", "npm test", false},
		{"echo npm test", "npm test", false},
		// Environment values are part of the required command's contract.
		{"CI=1 npm test", "CI=2 npm test", false},
		{`node --test "tests/a b.test.mjs"`, `node --test "tests/a b.test.mjs"`, true},
		// A required sequence across control operators must keep its shape.
		{"cd app && go test ./...", "cd app && go test ./...", true},
		{"cd app && go test ./...", "cd app ; go test ./...", false},
	} {
		require.Equal(t, tc.want, Satisfies(tc.ran, tc.required), "%q vs %q", tc.ran, tc.required)
	}
}

func TestFeatureVerifyResolvesNamedCheck(t *testing.T) {
	t.Parallel()
	plan := &Plan{
		Verify: []Check{
			{Name: "js-kernel-tests", Command: "node --test tests/skydive.test.mjs"},
			{Name: "lint", Command: "npm run lint"},
		},
		Features: []Feature{
			{ID: "F1", Title: "Tests", Verify: "js-kernel-tests", Done: true},
			{ID: "F2", Title: "Lint", Verify: "npm run lint", Done: true},
			{ID: "F3", Title: "Open", Verify: "js-kernel-tests"},
		},
	}
	reqs := plan.Requirements()
	require.Len(t, reqs, 2, "a named check must not become a duplicate impossible requirement")
	require.Equal(t, "node --test tests/skydive.test.mjs", reqs[0].Command)
	require.Contains(t, reqs[0].Reason, "feature F1 is marked done")
	require.Equal(t, "npm run lint", reqs[1].Command)
	require.Contains(t, reqs[1].Reason, "feature F2 is marked done")
	require.Empty(t, plan.CheckProblems())
}

func TestIsPlanFile(t *testing.T) {
	t.Parallel()

	require.True(t, IsPlanFile(".atlas/work.json"))
	require.True(t, IsPlanFile(filepath.Join("C:", "proj", ".atlas", "progress.md")))
	require.True(t, IsPlanFile("/home/u/p/.atlas/work.json"))
	require.False(t, IsPlanFile("src/work.json"))
	require.False(t, IsPlanFile(".atlas/other.json"))
}

func TestBriefTellsADelegateTheGoalWithoutTheOwnersOrders(t *testing.T) {
	root := t.TempDir()
	require.Empty(t, Brief(root), "no plan, no brief")

	dir := filepath.Join(root, Dir)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	plan := `{"goal":"Ship the importer","features":[{"id":"f1","title":"Parse files","done":true},{"id":"f2","title":"Report errors"}],"verify":[{"command":"go test ./..."}]}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, PlanFile), []byte(plan), 0o644))

	brief := Brief(root)
	require.Contains(t, brief, "<parent_plan>")
	require.Contains(t, brief, "Overall goal: Ship the importer")
	require.Contains(t, brief, "f2: Report errors")
	require.NotContains(t, brief, "f1: Parse files", "finished work is not listed")
	require.NotContains(t, brief, "go test", "the delegate does not own the verification")
	require.NotContains(t, brief, "previewed")
}
