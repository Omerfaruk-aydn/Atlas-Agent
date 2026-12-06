package verify3d

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Range is a numeric requirement: a target with a tolerance, hard limits, or
// both. A bare number in the spec means a target with the default tolerance.
type Range struct {
	Target *float64 `json:"target,omitempty" yaml:"target,omitempty"`
	// Tolerance is the allowed absolute deviation from Target, in spec
	// units. TolerancePct is the same as a percentage of Target. When both
	// are absent the tolerance is DefaultTolerancePct percent.
	Tolerance    *float64 `json:"tolerance,omitempty" yaml:"tolerance,omitempty"`
	TolerancePct *float64 `json:"tolerance_pct,omitempty" yaml:"tolerance_pct,omitempty"`
	Min          *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max          *float64 `json:"max,omitempty" yaml:"max,omitempty"`
}

// DefaultTolerancePct is the tolerance of a Range that names a target only.
const DefaultTolerancePct = 1.0

// UnmarshalJSON accepts a number (a target) or an object.
func (r *Range) UnmarshalJSON(data []byte) error {
	var n float64
	if err := json.Unmarshal(data, &n); err == nil {
		r.Target = &n
		return nil
	}
	type plain Range
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var p plain
	if err := dec.Decode(&p); err != nil {
		return err
	}
	*r = Range(p)
	return nil
}

func (r Range) empty() bool {
	return r.Target == nil && r.Min == nil && r.Max == nil
}

// allowed returns the absolute tolerance around the target.
func (r Range) allowed() float64 {
	switch {
	case r.Target == nil:
		return 0
	case r.Tolerance != nil:
		return *r.Tolerance
	case r.TolerancePct != nil:
		return abs(*r.Target) * *r.TolerancePct / 100
	}
	return abs(*r.Target) * DefaultTolerancePct / 100
}

// Describe renders the requirement for a report.
func (r Range) Describe(unit string) string {
	var parts []string
	if r.Target != nil {
		parts = append(parts, fmt.Sprintf("%s ± %s%s", num(*r.Target), num(r.allowed()), unit))
	}
	if r.Min != nil {
		parts = append(parts, fmt.Sprintf(">= %s%s", num(*r.Min), unit))
	}
	if r.Max != nil {
		parts = append(parts, fmt.Sprintf("<= %s%s", num(*r.Max), unit))
	}
	return strings.Join(parts, ", ")
}

// check reports whether v satisfies the range.
func (r Range) check(v float64) bool {
	const slack = 1e-9
	if r.Target != nil && abs(v-*r.Target) > r.allowed()+slack*max(1, abs(*r.Target)) {
		return false
	}
	if r.Min != nil && v < *r.Min-slack*max(1, abs(*r.Min)) {
		return false
	}
	if r.Max != nil && v > *r.Max+slack*max(1, abs(*r.Max)) {
		return false
	}
	return true
}

// PartSpec requires a named part. Name may use * wildcards and is matched
// case-insensitively. A bare string in the spec means just the name.
type PartSpec struct {
	Name         string           `json:"name" yaml:"name"`
	MinTriangles int              `json:"min_triangles,omitempty" yaml:"min_triangles,omitempty"`
	Dimensions   map[string]Range `json:"dimensions,omitempty" yaml:"dimensions,omitempty"`
}

// UnmarshalJSON accepts a string or an object.
func (p *PartSpec) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		p.Name = s
		return nil
	}
	type plain PartSpec
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var q plain
	if err := dec.Decode(&q); err != nil {
		return err
	}
	*p = PartSpec(q)
	return nil
}

// SymmetrySpec requires mirror symmetry across a plane.
type SymmetrySpec struct {
	// Axis is the axis perpendicular to the mirror plane: x, y or z.
	Axis string `json:"axis" yaml:"axis"`
	// About is "center" (the bounding-box centre, default) or "origin".
	About string `json:"about,omitempty" yaml:"about,omitempty"`
	// Tolerance is how far a mirrored vertex may land from a real one, in
	// spec units (default 1e-4 of the diagonal).
	Tolerance float64 `json:"tolerance,omitempty" yaml:"tolerance,omitempty"`
	// MinRatio is the share of vertices that must have a mirror partner
	// (default 0.98).
	MinRatio float64 `json:"min_ratio,omitempty" yaml:"min_ratio,omitempty"`
}

// VisualSpec configures the render checks.
type VisualSpec struct {
	// Views are the canonical views to render: front, back, side, left,
	// top, bottom, iso, iso_back. Default front, side, top, iso.
	Views []string `json:"views,omitempty" yaml:"views,omitempty"`
	// Size is the width and height of each view in pixels (default 512).
	Size int `json:"size,omitempty" yaml:"size,omitempty"`
	// MaxChangedRatio is the share of pixels allowed to differ from the
	// accepted render of the same view (default 0.02).
	MaxChangedRatio *float64 `json:"max_changed_ratio,omitempty" yaml:"max_changed_ratio,omitempty"`
	// MaxRegionRatio is the share of the picture one changed region may
	// cover before the view fails even when the total is small (default
	// 0.01).
	MaxRegionRatio *float64 `json:"max_region_ratio,omitempty" yaml:"max_region_ratio,omitempty"`
	// DeltaE is the perceptual colour difference (CIE76) above which a pixel
	// counts as changed (default 6).
	DeltaE float64 `json:"delta_e,omitempty" yaml:"delta_e,omitempty"`
	// References maps a view name to a reference image (a mockup or photo,
	// ideally on a plain or transparent background) whose silhouette the
	// render must match.
	References map[string]string `json:"references,omitempty" yaml:"references,omitempty"`
	// MinSilhouetteIoU is the overlap required with a reference silhouette
	// after both are cropped to their bounds (default 0.85).
	MinSilhouetteIoU float64 `json:"min_silhouette_iou,omitempty" yaml:"min_silhouette_iou,omitempty"`
	// Disabled turns the visual checks off.
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
}

// Spec is a declarative 3D requirement list. Every field is optional; a
// check exists only for what the spec states, except the always-on hygiene
// checks described on each field.
type Spec struct {
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Units is the unit of every length in the spec (default m).
	Units string `json:"units,omitempty" yaml:"units,omitempty"`
	// FileUnits is the unit of the model file's coordinates. glTF is always
	// metres; for STL and OBJ the default is Units (no conversion).
	FileUnits string `json:"file_units,omitempty" yaml:"file_units,omitempty"`
	// FileUp is the model file's up axis ("y" or "z"); default y for glTF,
	// z for STL and OBJ. The verifier reports in Z-up space.
	FileUp string `json:"file_up,omitempty" yaml:"file_up,omitempty"`

	// Dimensions constrains the bounding-box size per axis (x width, y
	// depth, z height, Z-up).
	Dimensions map[string]Range `json:"dimensions,omitempty" yaml:"dimensions,omitempty"`
	// OnGround requires the lowest point to sit at z = 0 within GroundTolerance
	// (default 0.1% of the height).
	OnGround        bool    `json:"on_ground,omitempty" yaml:"on_ground,omitempty"`
	GroundTolerance float64 `json:"ground_tolerance,omitempty" yaml:"ground_tolerance,omitempty"`

	MaxTriangles *int `json:"max_triangles,omitempty" yaml:"max_triangles,omitempty"`
	MinTriangles *int `json:"min_triangles,omitempty" yaml:"min_triangles,omitempty"`

	// Watertight requires no open or non-manifold edges. Manifold only
	// forbids non-manifold edges. Printable bundles watertight, consistent
	// winding, no inverted shell and positive volume.
	Watertight *bool `json:"watertight,omitempty" yaml:"watertight,omitempty"`
	Manifold   *bool `json:"manifold,omitempty" yaml:"manifold,omitempty"`
	Printable  *bool `json:"printable,omitempty" yaml:"printable,omitempty"`

	Volume      *Range `json:"volume,omitempty" yaml:"volume,omitempty"`
	SurfaceArea *Range `json:"surface_area,omitempty" yaml:"surface_area,omitempty"`

	// MaxDegenerateFaces defaults to 0.
	MaxDegenerateFaces *int `json:"max_degenerate_faces,omitempty" yaml:"max_degenerate_faces,omitempty"`
	// ConsistentNormals (default true) requires coherent winding, no
	// inverted closed shell and file normals that agree with the winding.
	ConsistentNormals *bool `json:"consistent_normals,omitempty" yaml:"consistent_normals,omitempty"`

	// Components bounds the number of connected pieces; Connected means one.
	MinComponents *int  `json:"min_components,omitempty" yaml:"min_components,omitempty"`
	MaxComponents *int  `json:"max_components,omitempty" yaml:"max_components,omitempty"`
	Connected     *bool `json:"connected,omitempty" yaml:"connected,omitempty"`
	// NoFloatingParts requires every piece's bounding box to lie within
	// FloatTolerance (default 0.1% of the diagonal) of another piece's.
	NoFloatingParts bool    `json:"no_floating_parts,omitempty" yaml:"no_floating_parts,omitempty"`
	FloatTolerance  float64 `json:"float_tolerance,omitempty" yaml:"float_tolerance,omitempty"`
	// NoOverlappingParts forbids pieces whose surfaces cut through each
	// other; MaxOverlapPairs allows a few crossing triangle pairs.
	NoOverlappingParts bool `json:"no_overlapping_parts,omitempty" yaml:"no_overlapping_parts,omitempty"`
	MaxOverlapPairs    int  `json:"max_overlap_pairs,omitempty" yaml:"max_overlap_pairs,omitempty"`

	RequiredParts []PartSpec    `json:"required_parts,omitempty" yaml:"required_parts,omitempty"`
	Symmetry      *SymmetrySpec `json:"symmetry,omitempty" yaml:"symmetry,omitempty"`
	Visual        VisualSpec    `json:"visual,omitempty" yaml:"visual,omitempty"`
}

// ParseSpec reads a spec from JSON or YAML text. Unknown fields are errors,
// so a typo never silently drops a requirement.
func ParseSpec(data []byte) (*Spec, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, errors.New("the spec is empty")
	}
	if data[0] != '{' {
		var generic any
		if err := yaml.Unmarshal(data, &generic); err != nil {
			return nil, fmt.Errorf("the spec is neither JSON nor YAML: %w", err)
		}
		converted, err := json.Marshal(normalizeYAML(generic))
		if err != nil {
			return nil, fmt.Errorf("the spec cannot be converted: %w", err)
		}
		data = converted
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var s Spec
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("invalid spec: %w", err)
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// LoadSpec reads a spec file (.json, .yaml or .yml).
func LoadSpec(path string) (*Spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := ParseSpec(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return s, nil
}

// normalizeYAML turns yaml.v3's map[any]any style values into JSON-ready
// ones.
func normalizeYAML(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalizeYAML(x)
		}
		return t
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[fmt.Sprint(k)] = normalizeYAML(x)
		}
		return out
	case []any:
		for i, x := range t {
			t[i] = normalizeYAML(x)
		}
		return t
	}
	return v
}

// Validate rejects a spec that cannot be evaluated.
func (s *Spec) Validate() error {
	for _, u := range []string{s.Units, s.FileUnits} {
		if u == "" {
			continue
		}
		if _, err := UnitFactor(u, "m"); err != nil {
			return err
		}
	}
	for _, up := range []string{s.FileUp} {
		if up != "" && up != "y" && up != "z" {
			return fmt.Errorf("file_up must be y or z, not %q", up)
		}
	}
	for axis, r := range s.Dimensions {
		if axisIndex(axis) < 0 {
			return fmt.Errorf("dimensions.%s: axis must be x, y or z", axis)
		}
		if r.empty() {
			return fmt.Errorf("dimensions.%s needs a target, min or max", axis)
		}
		if err := r.validate("dimensions." + axis); err != nil {
			return err
		}
	}
	for name, r := range map[string]*Range{"volume": s.Volume, "surface_area": s.SurfaceArea} {
		if r == nil {
			continue
		}
		if r.empty() {
			return fmt.Errorf("%s needs a target, min or max", name)
		}
		if err := r.validate(name); err != nil {
			return err
		}
	}
	for i, p := range s.RequiredParts {
		if strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("required_parts[%d] has no name", i)
		}
		for axis, r := range p.Dimensions {
			if axisIndex(axis) < 0 {
				return fmt.Errorf("required_parts[%d].dimensions.%s: axis must be x, y or z", i, axis)
			}
			if err := r.validate(fmt.Sprintf("required_parts[%d].dimensions.%s", i, axis)); err != nil {
				return err
			}
		}
	}
	if sym := s.Symmetry; sym != nil {
		if axisIndex(sym.Axis) < 0 {
			return fmt.Errorf("symmetry.axis must be x, y or z, not %q", sym.Axis)
		}
		if sym.About != "" && sym.About != "center" && sym.About != "origin" {
			return fmt.Errorf("symmetry.about must be center or origin, not %q", sym.About)
		}
		if sym.MinRatio < 0 || sym.MinRatio > 1 {
			return errors.New("symmetry.min_ratio must be between 0 and 1")
		}
	}
	if s.Connected != nil && *s.Connected && s.MaxComponents != nil && *s.MaxComponents > 1 {
		return errors.New("connected: true contradicts max_components above 1")
	}
	v := s.Visual
	if v.Size != 0 && (v.Size < 64 || v.Size > 2048) {
		return errors.New("visual.size must be between 64 and 2048")
	}
	for _, name := range v.Views {
		if _, ok := viewByName(name); !ok {
			return fmt.Errorf("visual.views: unknown view %q (use %s)", name, strings.Join(ViewNames(), ", "))
		}
	}
	for name := range v.References {
		if _, ok := viewByName(name); !ok {
			return fmt.Errorf("visual.references: unknown view %q", name)
		}
	}
	return nil
}

func (r Range) validate(where string) error {
	if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
		return fmt.Errorf("%s: min is above max", where)
	}
	if r.Tolerance != nil && *r.Tolerance < 0 || r.TolerancePct != nil && *r.TolerancePct < 0 {
		return fmt.Errorf("%s: tolerance cannot be negative", where)
	}
	return nil
}

func axisIndex(a string) int {
	switch strings.ToLower(strings.TrimSpace(a)) {
	case "x":
		return 0
	case "y":
		return 1
	case "z":
		return 2
	}
	return -1
}

// FileSetup resolves the unit scale and up axis for a loaded mesh.
func (s *Spec) FileSetup(m *Mesh) (scale float64, fromUp string, err error) {
	units := s.Units
	if units == "" {
		units = "m"
	}
	fileUnits := s.FileUnits
	if fileUnits == "" {
		fileUnits = m.Units
	}
	if fileUnits == "" {
		fileUnits = units
	}
	if m.Units != "" && s.FileUnits != "" && s.FileUnits != m.Units {
		return 0, "", fmt.Errorf("file_units %q contradicts %s, which always uses %s", s.FileUnits, m.Format, m.Units)
	}
	scale, err = UnitFactor(fileUnits, units)
	if err != nil {
		return 0, "", err
	}
	fromUp = s.FileUp
	if fromUp == "" {
		fromUp = m.Up
	}
	return scale, fromUp, nil
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
