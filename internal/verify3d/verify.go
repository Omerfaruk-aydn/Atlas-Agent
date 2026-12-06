package verify3d

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Mode selects which half of the verification runs.
type Mode string

// Verification modes.
const (
	// ModeCheck runs the geometry checks and the visual loop.
	ModeCheck Mode = "check"
	// ModeRender runs only the visual loop.
	ModeRender Mode = "render"
)

// Input is one verification request.
type Input struct {
	Store Store
	// ID names the run folder; empty derives it from the spec name or the
	// model file name.
	ID string
	// ModelPath is the model file to load.
	ModelPath string
	// Source is recorded in the report (file or blender).
	Source string
	Spec   *Spec
	Mode   Mode
	// Views and Size override the spec's visual settings.
	Views []string
	Size  int
	// ExternalRender supplies the picture of a view in place of the native
	// rasterizer (a live Blender render); RendererName labels it.
	ExternalRender func(view string, size int) (image.Image, error)
	RendererName   string
	// NoVisual skips the visual loop in ModeCheck.
	NoVisual bool
	Now      func() time.Time
}

// DefaultID derives a run id.
func DefaultID(spec *Spec, modelPath string) string {
	if spec != nil && SanitizeID(spec.Name) != "" {
		return SanitizeID(spec.Name)
	}
	base := strings.TrimSuffix(filepath.Base(modelPath), filepath.Ext(modelPath))
	if id := SanitizeID(base); id != "" {
		return id
	}
	return "model"
}

// stallRuns is how many runs in a row a check may fail before the report
// tells the agent to change method.
const stallRuns = 3

// Run verifies a model: it loads and measures it, evaluates the spec,
// renders the canonical views, compares them with the accepted baseline and
// writes the report under the store.
func Run(in Input) (*Report, error) {
	now := in.Now
	if now == nil {
		now = time.Now
	}
	spec := in.Spec
	if spec == nil {
		spec = &Spec{}
	}
	if in.Mode == "" {
		in.Mode = ModeCheck
	}
	id := SanitizeID(in.ID)
	if id == "" {
		id = DefaultID(spec, in.ModelPath)
	}
	data, err := os.ReadFile(in.ModelPath)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	mesh, err := Load(in.ModelPath)
	if err != nil {
		return nil, err
	}
	scale, fromUp, err := spec.FileSetup(mesh)
	if err != nil {
		return nil, err
	}
	mesh.Scale(scale)
	mesh.Reorient(fromUp, "z")

	units := spec.Units
	if units == "" {
		units = "m"
	}
	history := in.Store.History(id)
	rep := &Report{
		ID: id, Run: len(history) + 1, CreatedAt: now().UTC(), Model: in.Store.Rel(in.ModelPath), ModelSHA256: hex.EncodeToString(sum[:]),
		Source: firstNonEmpty(in.Source, "file"), Units: units, Geometry: in.Mode == ModeCheck, MeshWarnings: mesh.Warnings,
	}
	baseline, err := in.Store.LoadBaseline(id)
	if err != nil {
		return nil, err
	}

	var analysis *Analysis
	if in.Mode == ModeCheck {
		analysis = Analyze(mesh, Options{})
		rep.Checks = append(rep.Checks, Evaluate(spec, analysis)...)
		trimmed := *analysis
		rep.ComponentCount = len(analysis.Components)
		if len(trimmed.Components) > 50 {
			trimmed.Components = trimmed.Components[:50]
		}
		if len(trimmed.Parts) > 100 {
			trimmed.Parts = trimmed.Parts[:100]
		}
		rep.Stats = &trimmed
		if baseline != nil {
			rep.Checks = append(rep.Checks, baselineDelta(baseline, analysis, units))
		}
	}

	visual := in.Mode == ModeRender || (!in.NoVisual && !spec.Visual.Disabled)
	if visual {
		if err := runVisual(in, spec, mesh, baseline, rep); err != nil {
			return nil, err
		}
	}

	pass, failed, passed := Verdict(rep.Checks)
	rep.Failed, rep.Passed = failed, passed
	rep.Verdict = "pass"
	if !pass {
		rep.Verdict = "fail"
	}
	rep.Notes = append(rep.Notes, stallNotes(history, rep)...)
	if rep.Geometry && len(rep.Checks) == 0 {
		return nil, errors.New("internal error: no checks were produced")
	}
	if err := writeReport(in.Store, spec, rep); err != nil {
		return nil, err
	}
	return rep, nil
}

func runVisual(in Input, spec *Spec, mesh *Mesh, baseline *Baseline, rep *Report) error {
	vs := spec.Visual
	views := in.Views
	if len(views) == 0 {
		views = vs.Views
	}
	if len(views) == 0 {
		views = DefaultViews
	}
	for _, v := range views {
		if _, ok := viewByName(v); !ok {
			return fmt.Errorf("unknown view %q (use %s)", v, strings.Join(ViewNames(), ", "))
		}
	}
	views = SortedViews(views)
	size := in.Size
	if size == 0 {
		size = vs.Size
	}
	renderer := "native"
	if in.ExternalRender != nil {
		renderer = firstNonEmpty(in.RendererName, "external")
	}
	if size == 0 && baseline != nil && baseline.Size > 0 {
		size = baseline.Size
	}
	if size == 0 {
		size = 512
	}
	frame := FrameOf(mesh)
	if baseline != nil && baseline.Renderer == "native" && renderer == "native" && baseline.Frame.Radius > 0 {
		frame = baseline.Frame
	}
	rep.Renderer, rep.RenderSize, rep.Frame, rep.Views = renderer, size, frame, views

	store := in.Store
	id := rep.ID
	// Start the run's pictures clean so stale views never linger.
	for _, folder := range []string{"renders", "diff"} {
		if err := os.RemoveAll(filepath.Join(store.Dir(id), folder)); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(store.Dir(id), "sheet.png"))
	_ = os.Remove(filepath.Join(store.Dir(id), "diff-sheet.png"))

	maxChanged := 0.02
	if vs.MaxChangedRatio != nil {
		maxChanged = *vs.MaxChangedRatio
	}
	maxRegion := 0.01
	if vs.MaxRegionRatio != nil {
		maxRegion = *vs.MaxRegionRatio
	}
	minIoU := vs.MinSilhouetteIoU
	if minIoU == 0 {
		minIoU = 0.85
	}
	comparable := baseline != nil && baseline.Renderer == renderer
	if baseline != nil && !comparable {
		rep.Checks = append(rep.Checks, Check{
			ID: "visual.baseline", Name: "Baseline comparable", Status: StatusInfo,
			Measured: fmt.Sprintf("baseline was rendered by %s, this run by %s", baseline.Renderer, renderer),
			Detail:   "pictures from different renderers are not comparable; accept this run to replace the baseline",
		})
		comparable = false
	}
	if baseline != nil && comparable {
		rep.BaselineRun = baseline.Run
	}
	if baseline == nil {
		rep.Checks = append(rep.Checks, Check{
			ID: "visual.baseline", Name: "Accepted baseline", Status: StatusInfo, Measured: "none yet",
			Detail: "view the contact sheet and, when the model looks right, run accept so later runs are compared with it",
		})
	}

	var sheet, diffs []Labelled
	for _, view := range views {
		var img image.Image
		var err error
		if in.ExternalRender != nil {
			img, err = in.ExternalRender(view, size)
			if err != nil {
				return fmt.Errorf("rendering view %s with %s: %w", view, renderer, err)
			}
		} else {
			v, _ := viewByName(view)
			img = Render(mesh, v, frame, RenderOptions{Size: size})
		}
		if _, err := store.writeImage(id, "renders", view, img); err != nil {
			return err
		}
		sheet = append(sheet, Labelled{Label: view, Image: img})

		// Something must be visible.
		fg := foreground(img)
		on := 0
		for _, b := range fg.on {
			if b {
				on++
			}
		}
		share := float64(on) / float64(max(len(fg.on), 1))
		blank := Check{ID: "visual." + view + ".visible", Name: view + " view shows the model", Measured: fmt.Sprintf("%.1f%% of the picture is model", share*100), Expected: ">= 0.5% of the picture", Status: verdict(share >= 0.005)}
		if blank.Status == StatusFail {
			blank.Hint = "the model is empty, hidden or outside the camera frame in this view"
		}
		rep.Checks = append(rep.Checks, blank)

		if ref, ok := vs.References[view]; ok {
			rep.Checks = append(rep.Checks, referenceCheck(store, view, ref, img, minIoU))
		}

		if !comparable {
			continue
		}
		base := store.BaselineImage(id, view)
		if base == nil {
			rep.Checks = append(rep.Checks, Check{ID: "visual." + view, Name: view + " view against baseline", Status: StatusInfo, Measured: "no accepted picture of this view", Detail: "accept to add it to the baseline"})
			continue
		}
		d := DiffImages(base, img, DiffOptions{DeltaE: vs.DeltaE})
		diffPath, err := store.writeImage(id, "diff", view, d.Diff)
		if err != nil {
			return err
		}
		diffs = append(diffs, Labelled{Label: view + " diff", Image: d.Diff})
		worst := 0.0
		for _, r := range d.Regions {
			worst = math.Max(worst, r.Share)
		}
		ok := d.ChangedRatio <= maxChanged && worst <= maxRegion
		c := Check{
			ID: "visual." + view, Name: view + " view against baseline", Status: verdict(ok), Measured: d.Describe(),
			Expected: fmt.Sprintf("<= %.1f%% of pixels changed and no region over %.1f%%", maxChanged*100, maxRegion*100),
		}
		if !ok {
			c.Hint = fmt.Sprintf("open %s: the red areas differ from the accepted render; fix unintended changes, or accept the run if the change is wanted", store.Rel(diffPath))
		}
		rep.Checks = append(rep.Checks, c)
	}
	sheetPath, err := writeSheet(store, id, "sheet.png", sheet)
	if err != nil {
		return err
	}
	rep.Sheet = sheetPath
	if len(diffs) > 0 {
		if rep.DiffSheet, err = writeSheet(store, id, "diff-sheet.png", diffs); err != nil {
			return err
		}
	}
	return nil
}

func verdict(ok bool) Status {
	if ok {
		return StatusPass
	}
	return StatusFail
}

func writeSheet(store Store, id, name string, items []Labelled) (string, error) {
	data, err := EncodePNG(Sheet(items))
	if err != nil {
		return "", err
	}
	path := filepath.Join(store.Dir(id), name)
	if err := writeFile(path, data); err != nil {
		return "", err
	}
	return store.Rel(path), nil
}

func referenceCheck(store Store, view, ref string, img image.Image, minIoU float64) Check {
	c := Check{ID: "visual." + view + ".reference", Name: view + " silhouette against reference", Expected: fmt.Sprintf("silhouette overlap >= %.0f%%, aspect within 15%%", minIoU*100)}
	path := ref
	if !filepath.IsAbs(path) {
		path = filepath.Join(store.Root, filepath.FromSlash(ref))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		c.Status, c.Measured, c.Detail = StatusFail, "reference unreadable", err.Error()
		return c
	}
	refImg, err := DecodeImage(data)
	if err != nil {
		c.Status, c.Measured, c.Detail = StatusFail, "reference unreadable", ref+": "+err.Error()
		return c
	}
	iou, aspect, ok := SilhouetteMatch(img, refImg)
	if !ok {
		c.Status, c.Measured = StatusFail, "no silhouette found in the render or the reference"
		c.Detail = "the reference needs a plain or transparent background"
		return c
	}
	c.Measured = fmt.Sprintf("overlap %.1f%%, aspect difference %.1f%%", iou*100, aspect*100)
	c.Status = verdict(iou >= minIoU && aspect <= 0.15)
	if c.Status == StatusFail {
		c.Hint = "compare the render with the reference: change the proportions or outline of the model in this view"
	}
	return c
}

func baselineDelta(b *Baseline, a *Analysis, units string) Check {
	c := Check{ID: "baseline_delta", Name: "Change since accepted baseline", Status: StatusInfo, Measured: fmt.Sprintf("baseline run %d", b.Run)}
	var lines []string
	pct := func(now, was float64) string {
		if was == 0 {
			return "n/a"
		}
		return fmt.Sprintf("%+.1f%%", (now-was)/was*100)
	}
	for i, ax := range []string{"x", "y", "z"} {
		if math.Abs(a.Size[i]-b.Stats.Size[i]) > 1e-9*math.Max(1, b.Stats.Size[i]) {
			lines = append(lines, fmt.Sprintf("size %s %s -> %s %s (%s)", ax, num(b.Stats.Size[i]), num(a.Size[i]), units, pct(a.Size[i], b.Stats.Size[i])))
		}
	}
	if a.Triangles != b.Stats.Triangles {
		lines = append(lines, fmt.Sprintf("triangles %d -> %d (%s)", b.Stats.Triangles, a.Triangles, pct(float64(a.Triangles), float64(b.Stats.Triangles))))
	}
	if a.VolumeKnown && b.Stats.VolumeKnown && math.Abs(a.Volume-b.Stats.Volume) > 1e-9*math.Max(1, b.Stats.Volume) {
		lines = append(lines, fmt.Sprintf("volume %s -> %s %s³ (%s)", num(b.Stats.Volume), num(a.Volume), units, pct(a.Volume, b.Stats.Volume)))
	}
	if len(a.Components) != b.Stats.Components {
		lines = append(lines, fmt.Sprintf("pieces %d -> %d", b.Stats.Components, len(a.Components)))
	}
	if len(lines) == 0 {
		c.Detail = "geometry is identical to the baseline"
	} else {
		c.Detail = strings.Join(lines, "; ")
	}
	return c
}

// stallNotes tells the agent when the same check keeps failing.
func stallNotes(history []HistoryEntry, rep *Report) []string {
	var notes []string
	for _, id := range rep.FailedIDs() {
		streak := 1
		for i := len(history) - 1; i >= 0; i-- {
			if !containsString(history[i].Failed, id) {
				break
			}
			streak++
		}
		if streak >= stallRuns {
			notes = append(notes, fmt.Sprintf("%s has failed %d runs in a row: stop nudging the same numbers; change the method (rebuild the part or its construction) and verify again.", id, streak))
		}
	}
	return notes
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func writeReport(store Store, spec *Spec, rep *Report) error {
	dir, err := store.ensure(rep.ID)
	if err != nil {
		return err
	}
	rep.ReportJSON = store.Rel(filepath.Join(dir, "report.json"))
	rep.ReportMarkdown = store.Rel(filepath.Join(dir, "report.md"))
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "report.json"), data); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, "report.md"), []byte(rep.Markdown())); err != nil {
		return err
	}
	if err := store.SaveSpec(rep.ID, spec); err != nil {
		return err
	}
	return store.appendHistory(rep.ID, HistoryEntry{Run: rep.Run, Time: rep.CreatedAt, Verdict: rep.Verdict, Failed: rep.FailedIDs()})
}
