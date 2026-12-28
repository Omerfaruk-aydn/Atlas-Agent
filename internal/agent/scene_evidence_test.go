package agent

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/stretchr/testify/require"
)

const passingSceneReport = `{"atlas3d":1,"ok":true,"failed":[],"warnings":["detail"],"details":{"detail":"entropy 2.1"},"renderer":{"calls":12}}`

func TestParseSceneReportReadsEveryShape(t *testing.T) {
	t.Parallel()
	r, ok := parseSceneReport(passingSceneReport)
	require.True(t, ok)
	require.True(t, r.ok)

	failing := `{"atlas3d":1,"ok":false,"failed":["geometry"],"details":{"geometry":"broken: shade"}}`
	r, ok = parseSceneReport("eval result:\n" + failing + "\n(2 ms)")
	require.True(t, ok)
	require.False(t, r.ok)
	require.Equal(t, []string{"geometry"}, r.failed)
	require.Equal(t, "broken: shade", r.details["geometry"])

	// An eval that returned JSON.stringify(report) gives a JSON string.
	r, ok = parseSceneReport(strconv.Quote(failing))
	require.True(t, ok)
	require.False(t, r.ok)

	// A browser batch: the report is a JSON string among other steps' text.
	batch := "Batch: 3 of 3 step(s) ran.\n\n[1] console (ok)\nNo console output captured.\n\n[2] eval (ok)\n" +
		strconv.Quote(`{"atlas3d":1,"ok":true,"failed":[],"st":{"pop":4850}}`) +
		"\n\n[3] screenshot (ok)\nClean screenshot.\n[op] {\"op_id\":\"b14\",\"dispatch\":\"none\",\"ok\":true}"
	r, ok = parseSceneReport(batch)
	require.True(t, ok)
	require.True(t, r.ok)

	_, ok = parseSceneReport(`{"ok":true}`)
	require.False(t, ok)
	_, ok = parseSceneReport(`the word "atlas3d" in prose`)
	require.False(t, ok)
}

func sceneStep(calls ...[2]any) fantasy.StepResult {
	var content fantasy.ResponseContent
	for i, c := range calls {
		id := "c" + strconv.Itoa(i)
		tc := c[0].(fantasy.ToolCallContent)
		tc.ToolCallID = id
		content = append(content, tc, fantasy.ToolResultContent{ToolCallID: id, ToolName: tc.ToolName, Result: c[1].(fantasy.ToolResultOutputContent)})
	}
	return fantasy.StepResult{Response: fantasy.Response{Content: content}}
}

func writeCall(path string) [2]any {
	return [2]any{fantasy.ToolCallContent{ToolName: "write", Input: `{"file_path":"` + path + `","content":"x"}`}, fantasy.ToolResultOutputContentText{Text: "ok"}}
}

func evalCall(output string) [2]any {
	return [2]any{fantasy.ToolCallContent{ToolName: "browser", Input: `{"action":"eval"}`}, fantasy.ToolResultOutputContentText{Text: output}}
}

func shotCall() [2]any {
	return [2]any{fantasy.ToolCallContent{ToolName: "browser", Input: `{"action":"screenshot"}`}, fantasy.ToolResultOutputContentMedia{MediaType: "image/png", Data: "AAAA"}}
}

func TestSceneEvidenceGapsFollowTheLastChange(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	require.Empty(t, l.scene.gaps(), "nothing is asked before a scene file changes")

	l.record([]fantasy.StepResult{sceneStep(writeCall("notes.md"))})
	require.Empty(t, l.scene.gaps(), "a non-scene file is not a scene change")

	l.record([]fantasy.StepResult{sceneStep(writeCall("index.html"))})
	gaps := l.scene.gaps()
	require.Len(t, gaps, 2)
	require.Contains(t, gaps[0], "window.__atlas3d.report()")
	require.Contains(t, gaps[1], "0 screenshot(s)")

	l.record([]fantasy.StepResult{sceneStep(evalCall(`{"atlas3d":1,"ok":false,"failed":["lighting"],"details":{"lighting":"ambient only"}}`), shotCall())})
	gaps = l.scene.gaps()
	require.Len(t, gaps, 2)
	require.Contains(t, gaps[0], "lighting (ambient only)")
	require.Contains(t, gaps[1], "1 screenshot(s)")

	l.record([]fantasy.StepResult{sceneStep(evalCall(passingSceneReport), shotCall())})
	require.Empty(t, l.scene.gaps())
	require.Contains(t, l.scene.summary(), "passing")

	// A later change makes the evidence stale again.
	l.record([]fantasy.StepResult{sceneStep(writeCall("src/city.js"))})
	require.Len(t, l.scene.gaps(), 2)
	require.Contains(t, l.scene.summary(), "before the last change")
}

func TestSceneEvidenceRejectsOverBudgetQAReport(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	report := `{"atlas3d":1,"ok":true,"failed":[],"warnings":[],"renderer":{"calls":763,"triangles":165514}}`
	l.record([]fantasy.StepResult{sceneStep(writeCall("index.html"))})
	l.record([]fantasy.StepResult{sceneStep(evalCall(report), shotCall())})
	gaps := l.scene.gaps()
	require.NotEmpty(t, gaps)
	require.Contains(t, gaps[0], "763 draw calls")
	require.Contains(t, gaps[0], "above the harness cap")

	over := `{"atlas3d":1,"ok":true,"failed":[],"warnings":["budget_override"],"renderer":{"calls":12,"triangles":1000}}`
	r, ok := parseSceneReport(over)
	require.True(t, ok)
	require.Equal(t, []string{"budget_override"}, r.warnings)
	require.Equal(t, 12, r.calls)
}

func TestSceneEvidenceAllowsHighTriangleCountsButRejectsOtherFailures(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.scene.active = true
	l.record([]fantasy.StepResult{sceneStep(writeCall("index.html"))})
	report := `{"atlas3d":1,"ok":true,"failed":[],"renderer":{"calls":12,"triangles":1200000}}`
	l.record([]fantasy.StepResult{sceneStep(evalCall(report), shotCall()), sceneStep(shotCall())})
	require.Empty(t, l.scene.gaps())
	require.Equal(t, 1200000, l.scene.report.triangles)
	require.Contains(t, l.scene.summary(), "1200000 triangles")
	failed := `{"atlas3d":1,"ok":false,"failed":["budget"],"details":{"budget":"explicit triangle budget exceeded"},"renderer":{"calls":12,"triangles":1200000}}`
	l.record([]fantasy.StepResult{sceneStep(evalCall(failed))})
	require.Contains(t, strings.Join(l.scene.gaps(), "\n"), "explicit triangle budget exceeded")
}

func TestSceneEvidenceIsInactiveOutsideThreeDWork(t *testing.T) {
	t.Parallel()
	l := &evaluatorLedger{noImages: true}
	l.record([]fantasy.StepResult{sceneStep(writeCall("index.html"))})
	require.Empty(t, l.scene.gaps())
	require.Empty(t, l.scene.summary())
	require.Equal(t, evaluatorMaxImages, l.maxImages())
	l.scene.active = true
	require.Equal(t, sceneMaxImages, l.maxImages())
}

func TestDomainGuidesLoadOnceAndCanBeUnloaded(t *testing.T) {
	t.Parallel()
	store := engineering.NewStore(t.TempDir())
	var loaded []string
	a := &sessionAgent{
		engineering: store,
		domainGuide: func(name string) (string, bool) { return "GUIDE BODY for " + name, name == threeDGuide },
		skillLoaded: func(name string) { loaded = append(loaded, name) },
	}
	ctx := t.Context()

	require.Empty(t, a.domainGuidesForTurn(ctx, "s", "fix the login bug"))
	guides := a.domainGuidesForTurn(ctx, "s", "three.js ile bir şehir yap")
	require.Len(t, guides, 1)
	require.Equal(t, []string{threeDGuide}, loaded)
	require.True(t, a.sessionUses3D(ctx, "s"))

	// A follow-up turn keeps the guide without naming 3D again, and it is
	// recorded once.
	require.Len(t, a.domainGuidesForTurn(ctx, "s", "make the cars faster"), 1)
	st, err := store.Read(ctx, "s")
	require.NoError(t, err)
	require.Len(t, st.Expertise, 1)

	// The model unloads it: it stays unloaded even for a 3D prompt.
	require.NoError(t, store.Update(ctx, "s", func(st *engineering.State) error { st.Expertise[0].Active = false; return nil }))
	require.Empty(t, a.domainGuidesForTurn(ctx, "s", "now add a WebGL sky"))
	require.False(t, a.sessionUses3D(ctx, "s"))

	// A disabled skill is never loaded.
	off := &sessionAgent{engineering: store, domainGuide: func(string) (string, bool) { return "", false }}
	require.Empty(t, off.domainGuidesForTurn(ctx, "other", "three.js scene"))

	// A sub-agent decides from its own prompt and records nothing.
	sub := &sessionAgent{isSubAgent: true, engineering: store, domainGuide: a.domainGuide}
	require.Len(t, sub.domainGuidesForTurn(ctx, "sub", "build the WebGL terrain module"), 1)
	require.Empty(t, sub.domainGuidesForTurn(ctx, "sub", "write the README"))
}

func TestWithDomainGuidesSitsInTheSystemRegion(t *testing.T) {
	t.Parallel()
	msgs := []fantasy.Message{fantasy.NewSystemMessage("base"), fantasy.NewSystemMessage("protocols"), fantasy.NewUserMessage("hi")}
	out := withDomainGuides(msgs, []domainGuide{{name: threeDGuide, body: "BODY"}})
	require.Len(t, out, 4)
	require.Equal(t, fantasy.MessageRoleSystem, out[2].Role)
	text := out[2].Content[0].(fantasy.TextPart).Text
	require.True(t, strings.HasPrefix(text, `<expertise name="threejs-worlds"`))
	require.Contains(t, text, "BODY")
	require.Contains(t, text, "atlas://skills/threejs-worlds/references/qa.md")
	require.Contains(t, text, "unload")
	require.Equal(t, fantasy.MessageRoleUser, out[3].Role)
	require.Len(t, msgs, 3, "the input is not modified")
	require.Equal(t, msgs, withDomainGuides(msgs, nil))
}

func TestBashWritesSceneFile(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{
		"cat >> D:/atlas-tests/afk-city-v4/index.html <<'EOF'\nconst a = 1;\nEOF",
		"cd x; cat > src/city.js <<EOF\nEOF",
		"echo hi | tee -a main.ts",
		"sed -i 's/a/b/' index.html",
		"perl -pi -e 's/a/b/' app.jsx",
	} {
		require.True(t, bashWritesSceneFile(cmd), cmd)
	}
	for _, cmd := range []string{
		"grep -n renderer index.html 2>/dev/null",
		"wc -l index.html 2>&1",
		"cat index.html",
		"echo done > notes.md",
		"sed -n 1,40p index.html",
	} {
		require.False(t, bashWritesSceneFile(cmd), cmd)
	}
}
