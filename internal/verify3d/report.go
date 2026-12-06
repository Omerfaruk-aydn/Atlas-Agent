package verify3d

import (
	"fmt"
	"strings"
	"time"
)

// Report is the outcome of one verification run.
type Report struct {
	ID          string    `json:"id"`
	Run         int       `json:"run"`
	CreatedAt   time.Time `json:"created_at"`
	Model       string    `json:"model"`
	ModelSHA256 string    `json:"model_sha256"`
	// Source says where the model came from: file, or blender (a live
	// Blender scene exported for the run).
	Source string `json:"source"`
	// Renderer is native (the built-in rasterizer) or blender.
	Renderer   string `json:"renderer,omitempty"`
	RenderSize int    `json:"render_size,omitempty"`
	Frame      Frame  `json:"frame"`
	Units      string `json:"units"`
	// Geometry is false for a render-only run.
	Geometry bool     `json:"geometry_checked"`
	Verdict  string   `json:"verdict"`
	Passed   int      `json:"passed"`
	Failed   int      `json:"failed"`
	Checks   []Check  `json:"checks"`
	Views    []string `json:"views,omitempty"`
	// Sheet and DiffSheet are project-relative paths of contact sheets.
	Sheet     string `json:"sheet,omitempty"`
	DiffSheet string `json:"diff_sheet,omitempty"`
	// Stats is the geometry measurement (components truncated).
	Stats          *Analysis `json:"stats,omitempty"`
	ComponentCount int       `json:"component_count"`
	MeshWarnings   []string  `json:"mesh_warnings,omitempty"`
	Notes          []string  `json:"notes,omitempty"`
	ReportMarkdown string    `json:"report_markdown,omitempty"`
	ReportJSON     string    `json:"report_json,omitempty"`
	BaselineRun    int       `json:"baseline_run,omitempty"`
}

func (r *Report) baseStats() BaseStats {
	if r.Stats == nil {
		return BaseStats{}
	}
	return BaseStats{
		Triangles: r.Stats.Triangles, Size: r.Stats.Size, Volume: r.Stats.Volume, VolumeKnown: r.Stats.VolumeKnown,
		SurfaceArea: r.Stats.SurfaceArea, Components: r.ComponentCount,
	}
}

// FailedIDs lists the ids of failing checks.
func (r *Report) FailedIDs() []string {
	var ids []string
	for _, c := range r.Checks {
		if c.Status == StatusFail {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// Summary is the compact, evaluator-friendly text: a verdict line and one
// line per failing check with measured and expected values.
func (r *Report) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "3D VERIFY %s run %d: %s (%d failed, %d passed)\n", r.ID, r.Run, strings.ToUpper(r.Verdict), r.Failed, r.Passed)
	for _, c := range r.Checks {
		if c.Status != StatusFail {
			continue
		}
		fmt.Fprintf(&b, "FAIL %s: measured %s; expected %s\n", c.ID, c.Measured, c.Expected)
		if c.Detail != "" {
			fmt.Fprintf(&b, "  detail: %s\n", c.Detail)
		}
		if c.Hint != "" {
			fmt.Fprintf(&b, "  fix: %s\n", c.Hint)
		}
	}
	for _, c := range r.Checks {
		if c.Status == StatusSkip || c.Status == StatusInfo {
			fmt.Fprintf(&b, "%s %s: %s\n", strings.ToUpper(string(c.Status)), c.ID, firstNonEmpty(c.Detail, c.Measured))
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "NOTE: %s\n", n)
	}
	return strings.TrimRight(b.String(), "\n")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Markdown renders the full report.
func (r *Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 3D verification: %s\n\n", r.ID)
	fmt.Fprintf(&b, "**Verdict: %s** (%d failed, %d passed) | run %d | %s\n\n", strings.ToUpper(r.Verdict), r.Failed, r.Passed, r.Run, r.CreatedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
	fmt.Fprintf(&b, "- Model: `%s` (sha256 `%s`)\n- Source: %s, renderer: %s, units: %s\n", r.Model, shortSHA(r.ModelSHA256), r.Source, firstNonEmpty(r.Renderer, "none"), r.Units)
	if !r.Geometry {
		b.WriteString("- Render-only run: geometry was not checked.\n")
	}
	b.WriteString("\n## Checks\n\n| Check | Result | Measured | Expected |\n|---|---|---|---|\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", c.ID, strings.ToUpper(string(c.Status)), escapeCell(c.Measured), escapeCell(c.Expected))
	}
	var detail bool
	for _, c := range r.Checks {
		if c.Detail == "" && c.Hint == "" {
			continue
		}
		if !detail {
			b.WriteString("\n## Details\n\n")
			detail = true
		}
		fmt.Fprintf(&b, "- **%s** (%s)", c.ID, strings.ToUpper(string(c.Status)))
		if c.Detail != "" {
			b.WriteString(": " + c.Detail)
		}
		b.WriteString("\n")
		if c.Hint != "" && c.Status == StatusFail {
			b.WriteString("  - Fix: " + c.Hint + "\n")
		}
	}
	if s := r.Stats; s != nil {
		fmt.Fprintf(&b, "\n## Measurements\n\n- Bounding box: %s to %s, size %s\n", vecText(s.Min, ""), vecText(s.Max, ""), vecText(s.Size, " "+r.Units))
		fmt.Fprintf(&b, "- Triangles: %d, vertices: %d (welded %d)\n", s.Triangles, s.Vertices, s.WeldedVertices)
		fmt.Fprintf(&b, "- Surface area: %s %s²", num(s.SurfaceArea), r.Units)
		if s.VolumeKnown {
			fmt.Fprintf(&b, ", volume: %s %s³", num(s.Volume), r.Units)
		} else {
			b.WriteString(", volume: undefined (no closed shell)")
		}
		fmt.Fprintf(&b, "\n- Open edges: %d, non-manifold edges: %d, inconsistent edges: %d, degenerate triangles: %d, flipped faces: %d\n",
			s.BoundaryEdges, s.NonManifoldEdges, s.InconsistentEdges, s.DegenerateTris, s.FlippedFaces)
		fmt.Fprintf(&b, "- Pieces: %d\n", r.ComponentCount)
		for _, p := range s.Parts {
			fmt.Fprintf(&b, "  - part `%s`: %d triangles, size %s\n", p.Name, p.Triangles, vecText(p.Size, " "+r.Units))
		}
	}
	if len(r.Views) > 0 {
		b.WriteString("\n## Renders\n\n")
		fmt.Fprintf(&b, "Views: %s. Contact sheet: `%s`", strings.Join(r.Views, ", "), r.Sheet)
		if r.DiffSheet != "" {
			fmt.Fprintf(&b, "; diffs against baseline run %d: `%s`", r.BaselineRun, r.DiffSheet)
		}
		b.WriteString("\n")
	}
	if len(r.MeshWarnings) > 0 {
		b.WriteString("\n## Loader warnings\n\n")
		for _, w := range r.MeshWarnings {
			b.WriteString("- " + w + "\n")
		}
	}
	if len(r.Notes) > 0 {
		b.WriteString("\n## Notes\n\n")
		for _, n := range r.Notes {
			b.WriteString("- " + n + "\n")
		}
	}
	return b.String()
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func escapeCell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ")
}
