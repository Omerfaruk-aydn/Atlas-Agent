package sage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuiltinPersonasAreValidAndUnique(t *testing.T) {
	t.Parallel()
	list := Builtin()
	require.GreaterOrEqual(t, len(list), 10)
	seen := map[string]bool{}
	for _, p := range list {
		require.True(t, p.Builtin, p.Name)
		require.NoError(t, p.Validate(), p.Name)
		require.False(t, seen[p.Name], "duplicate persona %q", p.Name)
		seen[p.Name] = true
		require.NotEmpty(t, p.Triggers, p.Name)
		require.NotEmpty(t, p.Evidence, p.Name)
	}
	require.True(t, seen[GeneralPersona], "general fallback persona must ship")
	for _, want := range []string{"design", "frontend", "backend", "database", "security", "devops", "data-ml", "mobile", "product", "qa", "architecture"} {
		require.True(t, seen[want], "missing built-in persona %q", want)
	}
}

func TestBuiltinReturnsIndependentCopies(t *testing.T) {
	t.Parallel()
	first := Builtin()
	first[0].Name = "mutated"
	first[0].Triggers[0] = "mutated"
	second := Builtin()
	require.NotEqual(t, "mutated", second[0].Name)
	require.NotEqual(t, "mutated", second[0].Triggers[0])
}

func TestDetectSelectsMultiplePersonas(t *testing.T) {
	t.Parallel()
	list := Builtin()
	matches := Detect(list, Input{
		Prompt: "Build a React settings page with CSS layout and fix the OAuth token authorization bug.",
		Files:  []string{"app/renderer/src/Settings.tsx", "internal/auth/token.go"},
	}, Settings{})
	names := matchNames(matches)
	require.Contains(t, names, "design")
	require.Contains(t, names, "frontend")
	require.Contains(t, names, "security")
	require.LessOrEqual(t, len(matches), MaxActivePersonas)
}

func TestDetectTurkishPrompt(t *testing.T) {
	t.Parallel()
	list := Builtin()
	matches := Detect(list, Input{Prompt: "Bu tablonun tasarımını ve erişilebilirliğini iyileştir, renk paletini düzelt."}, Settings{})
	names := matchNames(matches)
	require.Contains(t, names, "design")
}

func TestDetectFallsBackToGeneral(t *testing.T) {
	t.Parallel()
	matches := Detect(Builtin(), Input{Prompt: "Merhaba, bunu bir düzelt."}, Settings{})
	require.Len(t, matches, 1)
	require.Equal(t, GeneralPersona, matches[0].Persona.Name)
}

func TestDetectRespectsDisabledAndPinned(t *testing.T) {
	t.Parallel()
	list := Builtin()
	off := false
	settings := Settings{
		DisabledPersonas: []string{"design"},
		PinnedPersonas:   []string{"qa"},
		DecisionRecord:   &off,
	}
	matches := Detect(list, Input{Prompt: "Improve the UI layout and CSS theme in this page."}, settings)
	names := matchNames(matches)
	require.NotContains(t, names, "design")
	require.Contains(t, names, "qa")
	require.Equal(t, "qa", names[0], "pinned personas come first")
}

func TestContainsPhraseUsesWordBoundaries(t *testing.T) {
	t.Parallel()
	require.True(t, containsPhrase("build the ui now", "ui"))
	require.False(t, containsPhrase("build the build system", "ui"))
	require.True(t, containsPhrase("tasarımı düzelt", "tasarım"))
	require.True(t, containsPhrase("run the tests now", "test"))
	require.False(t, containsPhrase("tasarımı düzelt", "tasarimi"))
	require.True(t, containsPhrase("sql injection risk", "sql injection"))
}

func TestRouterSelectAndOverrides(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	list := Builtin()

	// Off by default.
	res := r.Select("s1", list, Input{Prompt: "Design the settings UI with CSS."}, Settings{})
	require.False(t, res.Enabled)
	require.False(t, r.State("s1", Settings{}).Enabled)

	// Config enabled selects and records active personas.
	cfg := Settings{Enabled: true}
	res = r.Select("s1", list, Input{Prompt: "Design the settings UI with CSS."}, cfg)
	require.True(t, res.Enabled)
	require.NotEmpty(t, res.Personas)
	state := r.State("s1", cfg)
	require.True(t, state.Enabled)
	require.NotEmpty(t, state.Active)
	rev := state.Revision

	// Selecting the same input again is stable and does not bump the revision.
	res = r.Select("s1", list, Input{Prompt: "Design the settings UI with CSS."}, cfg)
	require.False(t, res.Changed)
	require.Equal(t, rev, r.State("s1", cfg).Revision)

	// Session override can turn it off without touching config.
	off := false
	require.True(t, r.SetOverride("s1", &off))
	res = r.Select("s1", list, Input{Prompt: "Design the settings UI."}, cfg)
	require.False(t, res.Enabled)
	require.False(t, r.State("s1", cfg).Enabled)
	require.Nil(t, r.State("s2", cfg).Override)

	// Clearing override restores the configured default.
	require.True(t, r.SetOverride("s1", nil))
	res = r.Select("s1", list, Input{Prompt: "Design the settings UI."}, cfg)
	require.True(t, res.Enabled)

	// Session pins merge with settings pins.
	r.SetPinned("s1", []string{"security"})
	require.Equal(t, []string{"security"}, r.Pinned("s1"))
	require.Contains(t, r.State("s1", cfg).Pinned, "security")
}

func TestRenderEnvelope(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	list := Builtin()
	settings := Settings{Enabled: true}
	res := r.Select("s1", list, Input{Prompt: "Fix the backend API retry and SQL transaction problem."}, settings)
	envelope := RenderEnvelope(res, settings)
	require.Contains(t, envelope, `<sage mode="expert" personas="`)
	require.Contains(t, envelope, "How you think")
	require.Contains(t, envelope, "<persona name=")
	require.Contains(t, envelope, "<quality_gates>")
	require.Contains(t, envelope, "<decision_record>")
	require.True(t, len(envelope) > 2000)

	// Off renders nothing.
	require.Empty(t, RenderEnvelope(Result{Enabled: false}, settings))

	// Optional blocks can be disabled.
	off := false
	tuned := Settings{Enabled: true, EvidenceGates: &off, DecisionRecord: &off}
	envelope = RenderEnvelope(res, tuned)
	require.NotContains(t, envelope, "<quality_gates>")
	require.NotContains(t, envelope, "<decision_record>")
}

func TestDiscoverProjectOverridesBuiltinAndSaveDelete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	custom := &Persona{
		Name:     "seo",
		Title:    "Technical SEO specialist",
		Summary:  "Improves crawlability, metadata and structured data.",
		Triggers: []string{"seo", "sitemap"},
		Evidence: []string{"Lighthouse or crawl output checked"},
		Playbook: "Think like a technical SEO lead.\n\n## Method\nInspect metadata.",
	}
	path, err := Save(dir, custom)
	require.NoError(t, err)
	require.FileExists(t, path)

	list := Discover([]string{dir})
	got, ok := Find(list, "seo")
	require.True(t, ok)
	require.Contains(t, got.Playbook, "technical SEO lead")
	require.False(t, got.Builtin)

	// A project persona with a built-in name shadows it.
	override := &Persona{
		Name:     "design",
		Title:    "My design persona",
		Summary:  "Custom override.",
		Triggers: []string{"design"},
		Playbook: "Custom design playbook.",
	}
	_, err = Save(dir, override)
	require.NoError(t, err)
	list = Discover([]string{dir})
	got, ok = Find(list, "design")
	require.True(t, ok)
	require.False(t, got.Builtin)
	require.Equal(t, "My design persona", got.Title)

	require.NoError(t, Delete(dir, "seo"))
	_, err = os.Stat(filepath.Join(dir, "seo"+FileExt))
	require.True(t, os.IsNotExist(err))
	require.Error(t, Delete(dir, "missing"))
	require.Error(t, Delete(dir, "../escape"))
}

func TestRenderRoundTrip(t *testing.T) {
	t.Parallel()
	p := &Persona{
		Name:     "round-trip",
		Title:    "Round trip",
		Summary:  "Checks render and parse agree.",
		Triggers: []string{"a", "b c"},
		Globs:    []string{"*.go"},
		Evidence: []string{"go test ./..."},
		Playbook: "Line one.\n\n## Section\nBody.",
	}
	data, err := Render(p)
	require.NoError(t, err)
	back, err := ParseContent(data)
	require.NoError(t, err)
	require.Equal(t, p.Name, back.Name)
	require.Equal(t, p.Title, back.Title)
	require.Equal(t, p.Triggers, back.Triggers)
	require.Equal(t, p.Playbook, back.Playbook)
	require.NoError(t, back.Validate())
}

func matchNames(matches []Match) []string {
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.Persona.Name
	}
	return out
}
