package agent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

// sceneEvidenceMinShots is how many screenshots of a 3D scene must follow
// its last change: one frame says nothing about time, growth, night or the
// other side of a model.
const sceneEvidenceMinShots = 2

// sceneMaxImages is how many screenshots the reviewer sees for 3D work, so
// several states or views are judged together.
const sceneMaxImages = 5

// sceneFileExts are files that make up a browser scene. A change to one of
// them makes earlier 3D evidence stale.
var sceneFileExts = []string{".html", ".htm", ".js", ".mjs", ".ts", ".tsx", ".jsx", ".vue", ".svelte", ".glsl", ".wgsl", ".vert", ".frag"}

// Scene evidence kinds: a web scene checked in the browser, or a Blender
// model checked by the QA script and its renders.
const (
	sceneKindWeb     = "web"
	sceneKindBlender = "blender"
)

// blenderEvidenceMinShots is how many images (renders, overlays) of a
// Blender model must be viewed after its last change: one angle hides the
// other sides and the close-ups.
const blenderEvidenceMinShots = 3

// blenderQAScript is the QA script's file name; running it is a check, not
// a change to the model.
const blenderQAScript = "atlas_blender_qa"

// sceneReport is a QA report seen in a tool output: window.__atlas3d.report()
// for a web scene, the ATLAS_MESH_QA line for a Blender model.
type sceneReport struct {
	seq       int
	ok        bool
	failed    []string
	warnings  []string
	details   map[string]string
	calls     int
	triangles int
	// zebra: the Blender QA script rendered zebra images, which show the
	// surface defects a shaded render hides.
	zebra bool
}

// sceneEvidence tracks, for a request under the 3D guide, the last change to
// the scene and the QA reports and screenshots taken since.
type sceneEvidence struct {
	active           bool
	kind             string
	lastEdit         int
	shots            []int
	zebras           []int
	polishEdits      int
	prePolishMetrics *sceneFrameMetrics
	shotMetrics      []sceneShotMetric
	report           *sceneReport
	reportsOK        int
}

// maxImages bounds the screenshots kept for the visual review.
func (l *evaluatorLedger) maxImages() int {
	if l.scene.active {
		return sceneMaxImages
	}
	return evaluatorMaxImages
}

// markSceneWork switches the request's ledger to the evidence of kind. It is
// set for every turn under a domain guide and never cleared within a
// request.
func (a *sessionAgent) markSceneWork(sessionID, kind string) {
	if kind == "" || !a.completionGateActive() || a.evaluatorLedgers == nil {
		return
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok {
		return
	}
	ledger.mu.Lock()
	ledger.scene.active = true
	ledger.scene.kind = kind
	ledger.mu.Unlock()
}

// observe records one tool call's 3D evidence. The ledger's seq has already
// been advanced for an edit, so an edit and the evidence after it compare
// correctly.
func (s *sceneEvidence) observe(l *evaluatorLedger, tc fantasy.ToolCallContent, result fantasy.ToolResultOutputContent, failed bool) {
	if !s.active {
		return
	}
	blender := s.kind == sceneKindBlender
	if slices.Contains(evaluatorFileTools, tc.ToolName) {
		path := evaluatorCallPath(tc)
		if !failed && (isSceneFile(path) && !blender || blender && isBlenderSource(path)) {
			if len(s.shots) > 0 {
				s.polishEdits++
			}
			s.lastEdit = l.seq
		}
		return
	}
	if blender && tc.ToolName == tools.BlenderToolName {
		hadShots := len(s.shots) > 0
		prevEdit := s.lastEdit
		s.observeBlenderTool(l.seq, tc, result, failed)
		if hadShots && s.lastEdit > prevEdit {
			s.polishEdits++
		}
		return
	}
	if failed {
		return
	}
	if tc.ToolName == "bash" {
		command := evaluatorBashCommand(tc.Input)
		if blender {
			if bashChangesBlenderModel(command) {
				s.lastEdit = l.seq
			}
			if text, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](result); ok {
				s.noteReport(l.seq, text.Text)
			}
			return
		}
		if bashWritesSceneFile(command) {
			if len(s.shots) > 0 {
				s.polishEdits++
			}
			s.lastEdit = l.seq
		}
		return
	}
	if media, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](result); ok {
		if strings.HasPrefix(media.MediaType, "image/") {
			s.shots = append(s.shots, l.seq)
			if fm, decoded := analyzeSceneImage(media.MediaType, media.Data); decoded {
				s.shotMetrics = append(s.shotMetrics, sceneShotMetric{seq: l.seq, metrics: fm})
				if s.polishEdits == 0 && s.prePolishMetrics == nil {
					cp := fm
					s.prePolishMetrics = &cp
				}
			}
			if blender && strings.Contains(strings.ToLower(filepath.Base(evaluatorCallPath(tc))), "zebra") {
				s.zebras = append(s.zebras, l.seq)
			}
		}
		if media.Text != "" {
			s.noteReport(l.seq, media.Text)
		}
		return
	}
	if text, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](result); ok {
		s.noteReport(l.seq, text.Text)
	}
}

// observeBlenderTool records a call of the live Blender session tool: an
// exec or restore changes the model (a failed exec only when it says the
// scene changed), qa carries the report, and look, compare and qa return
// images.
func (s *sceneEvidence) observeBlenderTool(seq int, tc fantasy.ToolCallContent, result fantasy.ToolResultOutputContent, failed bool) {
	var in struct {
		Action string `json:"action"`
		Mode   string `json:"mode"`
	}
	_ = json.Unmarshal([]byte(tc.Input), &in)
	text := blenderResultText(result)
	media, isMedia := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](result)
	switch in.Action {
	case "exec", "restore":
		if blenderToolChanges(tc.Input, result, failed) {
			s.lastEdit = seq
		}
		return
	case "qa":
		if !failed {
			s.noteReport(seq, text)
		}
	}
	if failed || !isMedia || !strings.HasPrefix(media.MediaType, "image/") {
		return
	}
	s.shots = append(s.shots, seq)
	if fm, decoded := analyzeSceneImage(media.MediaType, media.Data); decoded {
		s.shotMetrics = append(s.shotMetrics, sceneShotMetric{seq: seq, metrics: fm})
		if s.polishEdits == 0 && s.prePolishMetrics == nil {
			cp := fm
			s.prePolishMetrics = &cp
		}
	}
	if strings.HasPrefix(in.Mode, "zebra") {
		s.zebras = append(s.zebras, seq)
	}
}

func blenderResultText(result fantasy.ToolResultOutputContent) string {
	if media, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentMedia](result); ok {
		return media.Text
	}
	if t, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](result); ok {
		return t.Text
	}
	if e, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentError](result); ok && e.Error != nil {
		return e.Error.Error()
	}
	return ""
}

// blenderToolChanges reports a blender tool call that changed the scene: an
// exec or restore that succeeded, or a failed exec that says the scene
// changed before its error.
func blenderToolChanges(input string, result fantasy.ToolResultOutputContent, failed bool) bool {
	var in struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal([]byte(input), &in)
	if in.Action != "exec" && in.Action != "restore" {
		return false
	}
	return !failed || strings.Contains(blenderResultText(result), "The scene changed before the error")
}

// evaluatorBlenderSummary is the edit line for a live Blender change.
func evaluatorBlenderSummary(input string) string {
	var in struct {
		Action string `json:"action"`
		Code   string `json:"code"`
		Path   string `json:"path"`
		Name   string `json:"name"`
	}
	_ = json.Unmarshal([]byte(input), &in)
	switch {
	case in.Action == "restore":
		return "blender restore " + in.Name
	case in.Path != "":
		return "blender exec " + in.Path
	default:
		return "blender exec: " + strings.Join(strings.Fields(in.Code), " ")
	}
}

func (s *sceneEvidence) noteReport(seq int, text string) {
	parse := parseSceneReport
	if s.kind == sceneKindBlender {
		parse = parseMeshReport
	}
	if r, ok := parse(text); ok {
		r.seq = seq
		s.report = &r
		if r.ok {
			s.reportsOK++
		}
	}
}

// bashWritesSceneFile reports a shell command that writes a scene file:
// a redirect (cat >> index.html <<EOF), tee, or an in-place sed or perl.
// Reading one (grep, wc, cat without a redirect) is not a change.
func bashWritesSceneFile(command string) bool {
	for _, m := range sceneWriteTarget.FindAllStringSubmatch(command, -1) {
		if isSceneFile(m[1]) || isSceneFile(m[2]) {
			return true
		}
	}
	if !inPlaceEdit.MatchString(command) {
		return false
	}
	for _, field := range strings.FieldsFunc(command, func(r rune) bool {
		return r == ' ' || r == '\n' || r == '\t' || r == ';' || r == '|' || r == '&' || r == '"' || r == '\''
	}) {
		if isSceneFile(field) {
			return true
		}
	}
	return false
}

var (
	// sceneWriteTarget captures the file a redirect or tee writes; a
	// descriptor redirect such as 2>/dev/null or 2>&1 names no scene file.
	sceneWriteTarget = regexp.MustCompile(`(?:^|[^0-9&])>>?\s*["']?([^\s"'<>;|&]+)|\btee\s+(?:-a\s+)?["']?([^\s"'<>;|&]+)`)
	inPlaceEdit      = regexp.MustCompile(`\b(?:sed|perl)\s+(?:-[a-zA-Z]*\s+)*-[a-zA-Z]*i`)
)

// isBlenderSource reports a build script of a Blender model. Atlas's own
// copies of the guide's scripts are tools, not the model.
func isBlenderSource(path string) bool {
	slash := filepath.ToSlash(path)
	return strings.EqualFold(filepath.Ext(path), ".py") && !strings.Contains(slash, blenderToolsDir+"/")
}

// bashChangesBlenderModel reports a shell command that changes the model: it
// runs Blender on a build script, or writes a Python file. Running the QA
// script is a check; a command that builds and then checks is the check of
// that build.
func bashChangesBlenderModel(command string) bool {
	lower := strings.ToLower(command)
	if strings.Contains(lower, blenderQAScript) {
		return false
	}
	if strings.Contains(lower, "blender") && strings.Contains(lower, "--python") {
		return true
	}
	for _, m := range sceneWriteTarget.FindAllStringSubmatch(command, -1) {
		if isBlenderSource(m[1]) || isBlenderSource(m[2]) {
			return true
		}
	}
	return false
}

// parseMeshReport finds the last ATLAS_MESH_QA line in a tool output.
func parseMeshReport(text string) (sceneReport, bool) {
	at := strings.LastIndex(text, "ATLAS_MESH_QA ")
	if at < 0 {
		return sceneReport{}, false
	}
	var raw struct {
		Marker  int               `json:"atlas_mesh_qa"`
		OK      *bool             `json:"ok"`
		Failed  []string          `json:"failed"`
		Details map[string]string `json:"details"`
	}
	body := text[at+len("ATLAS_MESH_QA "):]
	if err := json.NewDecoder(strings.NewReader(body)).Decode(&raw); err != nil || raw.Marker != 1 || raw.OK == nil {
		return sceneReport{}, false
	}
	return sceneReport{ok: *raw.OK && len(raw.Failed) == 0, failed: raw.Failed, details: raw.Details, zebra: strings.Contains(body, "zebra_")}, true
}

func isSceneFile(path string) bool {
	return path != "" && slices.Contains(sceneFileExts, strings.ToLower(filepath.Ext(path)))
}

// parseSceneReport finds the QA hook's report in a tool output. The report
// may be the whole output, embedded in other text, or a JSON string holding
// it (an eval that returned JSON.stringify(...)).
func parseSceneReport(text string) (sceneReport, bool) {
	for range 3 {
		if at := strings.Index(text, `"atlas3d"`); at >= 0 {
			if start := strings.LastIndex(text[:at], "{"); start >= 0 {
				var raw struct {
					Atlas3D  int               `json:"atlas3d"`
					OK       *bool             `json:"ok"`
					Failed   []string          `json:"failed"`
					Warnings []string          `json:"warnings"`
					Details  map[string]string `json:"details"`
					Renderer struct {
						Calls     int `json:"calls"`
						Triangles int `json:"triangles"`
					} `json:"renderer"`
				}
				if err := json.NewDecoder(strings.NewReader(text[start:])).Decode(&raw); err == nil && raw.Atlas3D == 1 && raw.OK != nil {
					return sceneReport{
						ok:        *raw.OK && len(raw.Failed) == 0,
						failed:    raw.Failed,
						warnings:  raw.Warnings,
						details:   raw.Details,
						calls:     raw.Renderer.Calls,
						triangles: raw.Renderer.Triangles,
					}, true
				}
			}
		}
		// An escaped report inside a JSON string: unquote and look again.
		quoted := strings.Index(text, `\"atlas3d\"`)
		if quoted < 0 {
			return sceneReport{}, false
		}
		// The string opens at the last unescaped quote before the marker
		// and closes at the next unescaped quote after it; a batch output
		// carries other text and quotes around it.
		open := strings.LastIndex(text[:quoted], `"{`)
		if open < 0 {
			return sceneReport{}, false
		}
		end := -1
		for i := quoted + len(`\"atlas3d\"`); i < len(text); i++ {
			if text[i] == '\\' {
				i++
				continue
			}
			if text[i] == '"' {
				end = i
				break
			}
		}
		var unquoted string
		if end < 0 || json.Unmarshal([]byte(text[open:end+1]), &unquoted) != nil {
			return sceneReport{}, false
		}
		text = unquoted
	}
	return sceneReport{}, false
}

// gaps lists what the 3D evidence still lacks since the scene's last change.
// Nothing is asked when the request did not change a scene file.
func (s *sceneEvidence) gaps() []string {
	if !s.active || s.lastEdit == 0 {
		return nil
	}
	var gaps []string
	blender := s.kind == sceneKindBlender
	switch r := s.report; {
	case (r == nil || r.seq < s.lastEdit) && blender:
		gaps = append(gaps, "Blender evidence: no ATLAS_MESH_QA report since the last change to the model; run the blender tool with action qa "+
			"(args --refs refs --dims L,W,H --require-ref), or save the .blend and run "+
			"blender --background <model>.blend --python "+blenderToolsDir+"/atlas_blender_qa.py -- --refs refs --dims L,W,H --require-ref")
	case r == nil || r.seq < s.lastEdit:
		gaps = append(gaps, "3D evidence: no window.__atlas3d.report() result since the last change to the scene; open the page in the browser and eval it "+
			"(the reference inline QA hook is in atlas://skills/threejs-worlds/references/qa.md if the page has none)")
	case !r.ok:
		var parts []string
		for _, name := range r.failed {
			if d := r.details[name]; d != "" {
				name += " (" + d + ")"
			}
			parts = append(parts, name)
		}
		prefix := "3D evidence"
		if blender {
			prefix = "Blender evidence"
		}
		gaps = append(gaps, prefix+": the QA report fails "+strings.Join(parts, ", ")+"; fix them and report again")
	}
	if r := s.report; r != nil && !blender && r.seq >= s.lastEdit &&
		(r.calls > threejsQABudgetCallsCap || r.triangles > threejsQABudgetTrisCap) {
		gaps = append(gaps, fmt.Sprintf("3D evidence: the QA report renders %d draw calls / %d triangles, above the harness cap (%d calls / %d triangles); merge static meshes and instance repeats instead of raising the QA budget", r.calls, r.triangles, threejsQABudgetCallsCap, threejsQABudgetTrisCap))
	}
	shots := 0
	for _, seq := range s.shots {
		if seq >= s.lastEdit {
			shots++
		}
	}
	if blender && shots < blenderEvidenceMinShots {
		gaps = append(gaps, fmt.Sprintf("Blender evidence: %d image(s) viewed since the last change to the model; render the required views again and view at least %d of them (renders, close-ups, silhouette overlays, the zebra images and the dent map in qa/) next to the references", shots, blenderEvidenceMinShots))
	} else if blender && s.report != nil && s.report.zebra && !slices.ContainsFunc(s.zebras, func(seq int) bool { return seq >= s.lastEdit }) {
		gaps = append(gaps, "Blender evidence: no zebra image viewed since the last change to the model; look with the blender tool in mode zebra, or view qa/zebra_front34.png and the other zebra images: "+
			"the stripes must run in smooth, evenly spaced curves, and every wobble, break or pinch is a surface defect to fix")
	} else if !blender && shots < sceneEvidenceMinShots {
		gaps = append(gaps, fmt.Sprintf("3D evidence: %d screenshot(s) since the last change to the scene; capture at least %d distinct states or views from the evidence matrix and critique them", shots, sceneEvidenceMinShots))
	}

	var postMetrics []sceneShotMetric
	for _, sm := range s.shotMetrics {
		if sm.seq >= s.lastEdit {
			postMetrics = append(postMetrics, sm)
		}
	}
	for i, sm := range postMetrics {
		if reason := sm.metrics.defectReason(); reason != "" {
			gaps = append(gaps, fmt.Sprintf("3D visual check: captured screenshot #%d is defective (%s); fix the scene and re-capture", i+1, reason))
			break
		}
	}
	if len(postMetrics) >= 2 {
		hasDistinctPair := false
		for i := 0; i < len(postMetrics) && !hasDistinctPair; i++ {
			for j := i + 1; j < len(postMetrics); j++ {
				if framesLookDistinct(postMetrics[i].metrics, postMetrics[j].metrics) {
					hasDistinctPair = true
					break
				}
			}
		}
		if !hasDistinctPair {
			gaps = append(gaps, "3D visual check: captured screenshots look pixel-identical (same camera angle/state); capture genuinely distinct views or states before finishing")
		}
	}
	return gaps
}

// summary is the 3D evidence line for the reviewer.
func (s *sceneEvidence) summary() string {
	if !s.active {
		return ""
	}
	if s.report == nil {
		return "no QA report was seen"
	}
	state := "passing"
	if !s.report.ok {
		state = "failing: " + strings.Join(s.report.failed, ", ")
	}
	stale := ""
	if s.report.seq < s.lastEdit {
		stale = " (taken before the last change)"
	}
	base := fmt.Sprintf("latest QA report %s%s; %d image(s), %d post-capture polish pass(es)", state, stale, len(s.shots), s.polishEdits)
	if s.polishEdits > 0 && s.prePolishMetrics != nil && len(s.shotMetrics) > 0 {
		latest := s.shotMetrics[len(s.shotMetrics)-1].metrics
		_, delta := comparePolishDelta(*s.prePolishMetrics, latest)
		base += "; " + delta
	}
	return base
}

// sceneGapLines is the 3D part of the completion decision.
func (a *sessionAgent) sceneGapLines(sessionID string) []string {
	if !a.harnessOptions().GateEnabled("contract") || a.evaluatorLedgers == nil {
		return nil
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok {
		return nil
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	return ledger.scene.gaps()
}

// sceneReviewRubric is added to the reviewer's instructions for 3D work.
const sceneReviewRubric = `This is 3D work (a three.js/WebGL scene, world or model). Act as a strict AAA Art Director and inspect the screenshots together across 5 axes (score mentally 1-10; fail if any axis is < 7/10):
- 1. Silhouette & Form Realism: do hero structures read as crafted multi-layered silhouettes with chamfers, arches, and secondary structural detail, OR do they look like stacked primitive boxes/cylinders/cones ("toy / programmer art")? Are named architectural and landscape elements (gable roofs, dormers, bay windows, arcade, balustrade, tram stop, stepped cascade, pond, layered planting) actually built rather than implied?
- 2. PBR Surface Depth & Named Effects: do materials show genuine micro-detail (matched normal/roughness/AO depth, weathered stone/metal/wood variation), OR flat uniform plastic/2D fillRect cartoons? Are the named effects placed on the correct surfaces (procedural wood grain, tile colour variation, brick offset/mortar, peeling paint, displacement cracks, splatted moss, alpha-cutout foliage, fractal branches, decals wrapped on curved surfaces, clearcoat specular streak, interior-mapped windows)? A close-up capture must prove them.
- 3. Lighting, Reflections & Grounding: is there directional key light + cool fill + real outdoor sky reflections (not grey indoor RoomEnvironment) + contact shadows/AO grounding objects to terrain? Are atmosphere and water alive (atmospheric scattering horizon, volumetric haze, cloud shadows, planar reflection with ripple distortion, flow-map foam, caustics, mist, foam wake/ripples, emissive accents with thresholded bloom) without glow or fog hiding flat geometry?
- 4. Composition & Completeness: foreground/midground/background depth, believable scale, clear focal hierarchy, and every element/state requested by the user visibly rendered in wide and close-up captures.
- 5. Zero Defects: no blank/crushed-black/blown-out areas, no z-fighting, no floating or sunk objects, no stretched textures, no alpha-card sorting halos, no recursion/console errors from planar reflections, no reliance on heavy bloom/fog to hide missing geometry. Specifically reject: white/glowing window quads floating in a dark sky, bright concentric ripple circles painted on wet ground, flat crossed-plane plants, a huge uninterrupted textured wall filling the frame, a camera preset aimed at a blank wall, and a loading/splash or title HUD left over the canvas in the capture.
FAIL the work immediately if the result looks like low-effort programmer art, primitive box/cylinder stacking, flat plastic or untextured surfaces, a "toy set" with no placed named effects, only one wide shot with no close-up, or stopped with 0 polish passes while clear visual flaws remain; name the exact geometry/material/lighting/effect-placement fix needed.`

// blenderReviewRubric is added to the reviewer's instructions for a Blender
// model.
const blenderReviewRubric = `This is a Blender model of an object, judged as a professional 3D modeller would judge a portfolio piece. The images are renders, silhouette overlays (white: model and reference agree, red: model only, cyan: reference only), zebra images (every part rendered as chrome reflecting horizontal stripes) and dent maps (the main surface green where fair, red where dented). Reference images, when the object is real, are in the refs/ folder of the project; view them and compare.
- Identity: would someone recognise the exact object (not just its category) from the front three-quarter and side renders? Name the features that are missing or wrong (nose height, light signature, roof line, shoulder, glass shape, rear).
- Proportions: overall size, wheelbase, overhangs, height of the belt line and roof, wheel size against the body; read the overlays and the QA silhouette numbers.
- Surfaces: one continuous smooth body without faceting, pinching, dents, waves, streaks or visible seams between boxes; real edges rounded and catching highlights; panel gaps even and thin. In the zebra images the stripes must run in smooth, evenly spaced curves: a wobble, bend, break or star-shaped pinch is a surface defect even when the shaded render hides it; red patches in the dent map are dents.
- Parts: lights, glass, grilles and trim set into openings in the body, not laid on the paint (a lens or a black plate on top of the skin, glass over painted window faces, bright seams around a part all mean it is stuck on); light lenses shaped to the body curve, not flat plates; mirrors, handles and wipers shaped and attached; wheels with tyre profile, tread, spokes and brakes, filling the arches with an even gap and resting on the ground.
- Materials and light: paint with clearcoat reflections, tinted glass, rubber, chrome and plastics that read as different materials; no pure black or blown-out areas.
- Request rules: anything the request forbids (logos, lettering) is absent; every required view and close-up exists.
A part that is a primitive standing in for a shaped object (a box mirror, a flat-shaded lens), a silhouette that does not match the reference, or a visible surface defect fails the work when the request asked for a detailed or professional result; name the concrete change, with the part and the view.`

// sceneLedgerActive reports whether the session's current request is 3D work.
func (a *sessionAgent) sceneLedgerActive(sessionID string) bool {
	return a.sceneLedgerKind(sessionID) != ""
}

// sceneLedgerKind is the evidence kind of the session's current request, or
// "" when it is not domain work.
func (a *sessionAgent) sceneLedgerKind(sessionID string) string {
	if a.evaluatorLedgers == nil {
		return ""
	}
	ledger, ok := a.evaluatorLedgers.Get(sessionID)
	if !ok {
		return ""
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if !ledger.scene.active {
		return ""
	}
	if ledger.scene.kind == "" {
		return sceneKindWeb
	}
	return ledger.scene.kind
}
