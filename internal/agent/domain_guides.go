package agent

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

// threeDGuide is the built-in skill that carries the method for web 3D work.
const threeDGuide = "threejs-worlds"

// blenderGuide is the built-in skill for modelling in Blender.
const blenderGuide = "blender-modeling"

// gameAssetGuide, printGuide and cadGuide are the specialised modelling
// guides. The first two model in Blender with the same live session and
// scripts as blenderGuide; cadGuide models with a CAD kernel in Python.
const (
	gameAssetGuide = "blender-game-assets"
	printGuide     = "blender-3d-print"
	cadGuide       = "cad-mechanical"
)

// isBlenderGuide reports a guide whose work runs in Blender.
func isBlenderGuide(name string) bool {
	return name == blenderGuide || name == gameAssetGuide || name == printGuide
}

// blenderToolsDir is where the Blender guide's scripts are installed in the
// project, inside Atlas's own folder so they never count as the user's
// change.
const blenderToolsDir = tools.BlenderToolsDir

// autoGuideCallPrefix marks an expertise record Atlas loaded on its own,
// rather than through a workflow expertise call. Such a guide has no tool
// result in the history; its body is sent as a system message instead.
const autoGuideCallPrefix = "auto:"

// domainGuide is one guide sent with every request of a turn.
type domainGuide struct {
	name string
	body string
}

// domainGuideSpec is a guide Atlas loads on its own for a recognised kind
// of work, with the evidence kind the completion gate asks for.
type domainGuideSpec struct {
	name    string
	kind    string
	matches func(prompt string) bool
}

// domainGuideSpecs are tried in order; a prompt loads at most one, so the
// specialised guides come before the general ones they refine.
var domainGuideSpecs = []domainGuideSpec{
	{name: printGuide, kind: sceneKindBlender, matches: engineering.Is3DPrintRequest},
	{name: cadGuide, matches: engineering.IsCADRequest},
	{name: gameAssetGuide, kind: sceneKindBlender, matches: engineering.IsGameAssetRequest},
	{name: threeDGuide, kind: sceneKindWeb, matches: engineering.Is3DRequest},
	{name: blenderGuide, kind: sceneKindBlender, matches: engineering.IsBlenderRequest},
}

// specialistsForPrompt adds only the focused guidance relevant to this turn.
// A primary 3D guide must already be active; generic UI terms alone never
// activate these skills. Availability uses the active-skill resolver.
func (a *sessionAgent) specialistsForPrompt(prompt string, guides []domainGuide) []domainGuide {
	if len(guides) == 0 || guideSceneKind(guides) == "" || a.domainGuide == nil {
		return guides
	}
	text := strings.ToLower(prompt)
	text = strings.NewReplacer("ç", "c", "ğ", "g", "ı", "i", "ö", "o", "ş", "s", "ü", "u", "â", "a", "î", "i", "û", "u", "i̇", "i").Replace(text)
	words := " " + strings.Join(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ") + " "
	matches := func(terms ...string) bool {
		for _, term := range terms {
			if strings.Contains(words, " "+term+" ") {
				return true
			}
		}
		return false
	}
	prefix := func(terms ...string) bool {
		for _, word := range strings.Fields(words) {
			for _, term := range terms {
				if strings.HasPrefix(word, term) {
					return true
				}
			}
		}
		return false
	}
	if matches("css", "ui", "arayuz") && !matches("scene", "sahne", "world", "dunya", "mesh", "geometry", "geometri", "model", "3d") {
		return guides
	}
	specs := []struct {
		name  string
		match bool
	}{
		{blenderGuide, guideSceneKind(guides) == sceneKindWeb && (matches("blender", "sculpt", "sculpting", "organic", "retopology", "photogrammetry", "baking", "subdivision", "bevel", "lod", "decimation", "glb", "gltf") || strings.Contains(words, " high poly ") || strings.Contains(words, " hard surface ") || strings.Contains(words, " geometry nodes ") || strings.Contains(words, " uv unwrap ") || prefix("fotogrametri", "retopoloji", "organik", "heykel", "modelle"))},
		{"scene-modeling", matches("model", "mesh", "geometry", "geometri", "architecture", "mimari", "bina", "building", "bevel", "topology", "topoloji", "gltf", "glb", "sculpt", "heykel", "kemer", "arch", "degirmen", "mill", "yapi", "structure") || prefix("modelle", "modeli", "kemer")},
		{"environment-art", matches("environment", "cevre", "doga", "landscape", "terrain", "arazi", "manzara", "forest", "tree", "vegetation", "water", "su", "rain", "river", "sea", "wind", "atmosphere", "waterfall", "selale") || prefix("orman", "agac", "bitki", "yagmur", "nehir", "deniz", "ruzgar", "atmosfer")},
		{"cinematic-lighting", matches("lighting", "light", "lights", "shadow", "exposure", "hdr", "hdri", "bloom", "lens", "cinematic", "photorealistic", "neon", "gunes", "sun", "sunlight") || prefix("isik", "golge", "pozlama", "sinematik", "fotogercekci")},
	}
	for _, spec := range specs {
		if !spec.match {
			continue
		}
		if body, ok := a.domainGuide(spec.name); ok && strings.TrimSpace(body) != "" {
			guides = append(guides, domainGuide{name: spec.name, body: body})
			if isBlenderGuide(spec.name) {
				a.installGuideTools(spec.name)
			}
			if a.skillLoaded != nil {
				a.skillLoaded(spec.name)
			}
		}
	}
	return guides
}

// domainGuidesForTurn decides which domain guides the turn carries. A
// recognised request loads its guide for the session, recorded like a guide
// the model loaded itself, so the model can unload it with workflow
// expertise when the guess was wrong and it is not loaded again. A guide
// loaded once stays for the session's later turns, which are usually
// follow-ups on the same work. Sub-agents have no session record and decide
// from their own prompt.
func (a *sessionAgent) domainGuidesForTurn(ctx context.Context, sessionID, prompt string) []domainGuide {
	if a.domainGuide == nil {
		return nil
	}
	available := func(spec domainGuideSpec) (domainGuide, bool) {
		body, ok := a.domainGuide(spec.name)
		if !ok || strings.TrimSpace(body) == "" {
			return domainGuide{}, false
		}
		return domainGuide{name: spec.name, body: body}, true
	}
	if a.isSubAgent || a.engineering == nil {
		for _, spec := range domainGuideSpecs {
			if g, ok := available(spec); ok && spec.matches(prompt) {
				a.installGuideTools(spec.name)
				return []domainGuide{g}
			}
		}
		return nil
	}
	scope := engineering.GetScope(ctx, sessionID).SessionID
	st, err := a.engineering.Read(ctx, scope)
	if err != nil {
		slog.Warn("Failed to read execution state for domain guides", "session_id", sessionID, "error", err)
		return nil
	}
	// A guide already active in the session stays the session's guide; a
	// follow-up that mentions another domain does not stack a second one.
	var out []domainGuide
	for _, spec := range domainGuideSpecs {
		if g, ok := available(spec); ok {
			if record, seen := autoGuideRecord(st, spec.name); seen && record.Active {
				a.installGuideTools(spec.name)
				out = append(out, g)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, spec := range domainGuideSpecs {
		g, ok := available(spec)
		if !ok {
			continue
		}
		if _, seen := autoGuideRecord(st, spec.name); seen || !spec.matches(prompt) {
			continue
		}
		err = a.engineering.Update(ctx, scope, func(st *engineering.State) error {
			if _, seen := autoGuideRecord(*st, spec.name); seen {
				return nil
			}
			st.Expertise = append(st.Expertise, engineering.ExpertiseRecord{
				Name: spec.name, Source: skills.BuiltinPrefix + spec.name + "/SKILL.md", Hash: engineering.Hash(g.body),
				CallID: autoGuideCallPrefix + spec.name, Active: true,
			})
			return nil
		})
		if err != nil {
			slog.Warn("Failed to record a domain guide", "session_id", sessionID, "guide", spec.name, "error", err)
			continue
		}
		if a.skillLoaded != nil {
			a.skillLoaded(spec.name)
		}
		a.installGuideTools(spec.name)
		return []domainGuide{g}
	}
	return nil
}

// guideSceneKind is the evidence kind of the turn's guides: the first guide
// with a kind wins.
func guideSceneKind(guides []domainGuide) string {
	for _, g := range guides {
		for _, spec := range domainGuideSpecs {
			if spec.name == g.name {
				return spec.kind
			}
		}
	}
	return ""
}

// installGuideTools writes the scripts a guide runs into the project, so a
// shell command can run them; the guide's text names them by these paths.
// The installed copy is brought back to the built-in one whenever the guide
// is sent.
func (a *sessionAgent) installGuideTools(name string) {
	if a.workingDir == "" {
		return
	}
	var err error
	switch {
	case isBlenderGuide(name):
		err = tools.InstallBlenderAssets(a.workingDir)
	case name == cadGuide:
		err = tools.InstallCADAssets(a.workingDir)
	default:
		return
	}
	if err != nil {
		slog.Warn("Failed to install the guide tools", "guide", name, "error", err)
	}
}

// autoGuideRecord finds the latest record of a guide by name, whether Atlas
// or the model loaded it. A guide the model loaded or unloaded itself is the
// model's decision and is not loaded again automatically.
func autoGuideRecord(st engineering.State, name string) (engineering.ExpertiseRecord, bool) {
	for i := len(st.Expertise) - 1; i >= 0; i-- {
		if st.Expertise[i].Name == name {
			r := st.Expertise[i]
			// A guide the model loaded through a tool call is already in
			// the history; sending it again would duplicate it.
			if r.Active && !strings.HasPrefix(r.CallID, autoGuideCallPrefix) {
				r.Active = false
			}
			return r, true
		}
	}
	return engineering.ExpertiseRecord{}, false
}

// sessionUses3D reports whether the session works under the 3D guide.
func (a *sessionAgent) sessionUses3D(ctx context.Context, sessionID string) bool {
	if a.engineering == nil || a.isSubAgent {
		return false
	}
	st, err := a.engineering.Read(ctx, engineering.GetScope(ctx, sessionID).SessionID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(st.Expertise, func(r engineering.ExpertiseRecord) bool {
		return r.Name == threeDGuide && r.Active
	})
}

// sessionUsesBlender reports whether the session works under a Blender
// guide.
func (a *sessionAgent) sessionUsesBlender(ctx context.Context, sessionID string) bool {
	if a.engineering == nil || a.isSubAgent {
		return false
	}
	st, err := a.engineering.Read(ctx, engineering.GetScope(ctx, sessionID).SessionID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(st.Expertise, func(r engineering.ExpertiseRecord) bool {
		return isBlenderGuide(r.Name) && r.Active
	})
}

// withDomainGuides adds the turn's guides after the leading system messages.
// They are constant within a turn and usually for the whole session, so they
// sit before the cache breakpoints and are read from cache after the first
// request.
func withDomainGuides(messages []fantasy.Message, guides []domainGuide) []fantasy.Message {
	if len(guides) == 0 {
		return messages
	}
	at := 0
	for at < len(messages) && messages[at].Role == fantasy.MessageRoleSystem {
		at++
	}
	var sb strings.Builder
	for _, g := range guides {
		base := skills.BuiltinPrefix + g.name + "/"
		work, example := "3D work", base+"references/effects.md, "+base+"references/polish.md, "+base+"references/qa.md"
		switch {
		case g.name == blenderGuide:
			work, example = "Blender modelling", base+"references/surfacing.md, "+base+"references/qa.md; its scripts are installed in "+blenderToolsDir+"/"
		case isBlenderGuide(g.name):
			work, example = "Blender modelling", base+"references/; the Blender scripts are installed in "+blenderToolsDir+"/"
		case g.name == cadGuide:
			work, example = "CAD modelling", base+"assets/atlas_cad_check.py, installed in "+tools.CADToolsDir+"/"
		case g.name == "scene-modeling" || g.name == "environment-art" || g.name == "cinematic-lighting":
			work, example = "focused 3D work", base+"SKILL.md"
		}
		sb.WriteString("<expertise name=\"" + g.name + "\" source=\"" + base + "SKILL.md\" loaded=\"automatically, because this is " + work + "\">\n")
		sb.WriteString(g.body)
		sb.WriteString("\n\nThis guide is already loaded; do not view its SKILL.md again. Files it names live under " + base +
			" (for example " + example + "); view one when a step needs it. " +
			"If the current request is not " + work + ", unload it with workflow expertise_action unload, expertise_name " + g.name + ".\n</expertise>")
	}
	return slices.Insert(slices.Clone(messages), at, fantasy.NewSystemMessage(sb.String()))
}
