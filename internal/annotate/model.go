// Package annotate draws a non-interactive guide overlay on top of the
// virtual desktop: arrows, lines, circles, rectangles, underlines, step
// badges, spotlight cutouts and text labels. The overlay is click-through,
// never takes focus and tries to stay out of screen captures, so it can stay
// visible while the agent or the person keeps working. Coordinates are
// virtual-screen physical pixels in the same space as internal/computer
// screenshots and pointer input: (0, 0) is the top-left of the full
// virtual-screen capture. Monitor observations use native desktop coordinates
// and report their screen_origin offset.
package annotate

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrUnsupportedPlatform is returned where no overlay backend exists.
// Screen annotations ship Windows-first, like computer-use.
var ErrUnsupportedPlatform = errors.New(
	"screen annotations are currently supported on Windows only",
)

// Validation limits and defaults shared by the tool, the overlay service and
// the MCP server.
const (
	MaxAnnotations    = 32
	MaxTextRunes      = 500
	MaxAutoHideMS     = 600_000
	MaxShapeSpan      = 100_000
	MinStrokeWidth    = 1
	MaxStrokeWidth    = 64
	DefaultStroke     = 4
	DefaultUnderline  = 6
	MinFontSize       = 8
	MaxFontSize       = 200
	DefaultFontSize   = 24
	MaxCircleRadius   = 10_000
	MinCircleRadius   = 2
	DefaultArrowScale = 1.0

	MinBadgeRadius     = 8
	MaxBadgeRadius     = 400
	DefaultBadgeRadius = 18
	MaxBadgeRunes      = 16
	MaxCornerRadius    = 2_000

	DefaultSpotlightCorner = 24
)

// DefaultSpotlightFill is the dim color used when a spotlight omits fill.
const DefaultSpotlightFill = "#00000080"

// Annotation shape types accepted in [Annotation.Type].
const (
	ShapeArrow     = "arrow"
	ShapeLine      = "line"
	ShapeUnderline = "underline"
	ShapeCircle    = "circle"
	ShapeRect      = "rect"
	ShapeText      = "text"
	ShapeBadge     = "badge"
	ShapeSpotlight = "spotlight"
)

// Shapes lists every accepted annotation type.
var Shapes = []string{
	ShapeArrow, ShapeLine, ShapeUnderline, ShapeCircle, ShapeRect, ShapeText,
	ShapeBadge, ShapeSpotlight,
}

// Rect is a rectangle in virtual-screen physical pixels.
type Rect struct {
	X      int `json:"x" jsonschema:"Anchor or start X in virtual-screen physical pixels." description:"Left edge in virtual-screen physical pixels (0 is the left edge of the full virtual-screen capture)."`
	Y      int `json:"y" jsonschema:"Anchor or start Y in virtual-screen physical pixels." description:"Top edge in virtual-screen physical pixels (0 is the top edge of the full virtual-screen capture)."`
	Width  int `json:"width" description:"Virtual screen width in physical pixels."`
	Height int `json:"height" description:"Virtual screen height in physical pixels."`
}

// Empty reports whether r has no area.
func (r Rect) Empty() bool { return r.Width <= 0 || r.Height <= 0 }

// Contains reports whether the point lies inside r. The right and bottom
// edges are exclusive.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.Width && y < r.Y+r.Height
}

// ContainsRect reports whether the rectangle lies entirely inside r.
func (r Rect) ContainsRect(x, y, width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	return x >= r.X && y >= r.Y && x+width <= r.X+r.Width && y+height <= r.Y+r.Height
}

// Annotation is one shape or label. Which fields are required depends on
// Type:
//   - arrow, line, underline: x, y plus end_x, end_y.
//   - circle: center x, y plus radius; optional fill.
//   - rect: top-left x, y plus width, height; optional fill and corner_radius.
//   - text: top-left x, y plus non-empty text; optional font_size.
//   - badge: center x, y plus short non-empty text; radius sets the size.
//   - spotlight: top-left x, y plus width, height; fill is the dim color and
//     corner_radius rounds the cutout.
//
// Color and fill accept #RRGGBB, #RRGGBBAA or a named color: red, green,
// blue, yellow, orange, cyan, magenta, white, black.
type Annotation struct {
	Type         string `json:"type" jsonschema:"Shape type: arrow, line, underline, circle, rect, text, badge, or spotlight." description:"Shape type: arrow, line, underline, circle, rect, text, badge, or spotlight." enum:"arrow,line,underline,circle,rect,text,badge,spotlight"`
	X            int    `json:"x" jsonschema:"Anchor, start or center X in virtual-screen physical pixels." description:"Anchor, start or center X in virtual-screen physical pixels."`
	Y            int    `json:"y" jsonschema:"Anchor, start or center Y in virtual-screen physical pixels." description:"Anchor, start or center Y in virtual-screen physical pixels."`
	EndX         *int   `json:"end_x,omitempty" jsonschema:"End X for arrow, line and underline." description:"End X for arrow, line and underline."`
	EndY         *int   `json:"end_y,omitempty" jsonschema:"End Y for arrow, line and underline." description:"End Y for arrow, line and underline."`
	Width        int    `json:"width,omitempty" jsonschema:"Rectangle width in pixels, for rect and spotlight." description:"Rectangle width in pixels, for rect and spotlight."`
	Height       int    `json:"height,omitempty" jsonschema:"Rectangle height in pixels, for rect and spotlight." description:"Rectangle height in pixels, for rect and spotlight."`
	Radius       int    `json:"radius,omitempty" jsonschema:"Circle or badge radius in pixels." description:"Circle or badge radius in pixels."`
	CornerRadius int    `json:"corner_radius,omitempty" jsonschema:"Corner radius for rect and spotlight; 0 uses a size-based default." description:"Corner radius for rect and spotlight in pixels; 0 uses a size-based default (24 for spotlight)."`
	Text         string `json:"text,omitempty" jsonschema:"Label text for text (up to 500 characters; newlines create lines) or badge (up to 16 characters)." description:"Label text for text (up to 500 characters; newlines create lines) or badge (up to 16 characters)."`
	Color        string `json:"color,omitempty" jsonschema:"Stroke, text or badge color: #RRGGBB, #RRGGBBAA, or a named color. Default red (#ff3b30)." description:"Stroke, text or badge color: #RRGGBB, #RRGGBBAA, or a named color. Default red (#ff3b30)."`
	Fill         string `json:"fill,omitempty" jsonschema:"Optional fill color for rect, circle and spotlight; empty keeps shapes outlined." description:"Optional fill color for rect, circle and spotlight in the same formats; empty keeps shapes outlined."`
	StrokeWidth  int    `json:"stroke_width,omitempty" jsonschema:"Stroke width in pixels, 1-64 (default 4; underline defaults to 6)." description:"Stroke width in pixels, 1-64 (default 4; underline defaults to 6)."`
	FontSize     int    `json:"font_size,omitempty" jsonschema:"Text size in pixels for text, 8-200 (default 24)." description:"Text size in pixels for text, 8-200 (default 24)."`
}

// Request is one Show call: a complete replacement of the current
// annotations. An empty Annotations list hides the overlay.
type Request struct {
	Annotations []Annotation `json:"annotations,omitempty" description:"Annotations to draw, replacing any visible ones. Empty hides the overlay. Maximum 32."`
	AutoHideMS  int          `json:"auto_hide_ms,omitempty" description:"Hide automatically after this many milliseconds; 0 keeps the overlay until hidden or replaced. Maximum 600000."`
}

// State is the overlay's current status.
type State struct {
	Visible    bool `json:"visible" description:"Whether annotations are currently shown."`
	Count      int  `json:"count" description:"Number of annotations currently shown."`
	Bounds     Rect `json:"bounds" description:"Virtual screen rectangle the overlay covers."`
	AutoHideMS int  `json:"auto_hide_ms,omitempty" description:"Remaining auto-hide setting, if any."`
}

// NamedColors maps accepted color names to their opaque RGBA value.
var NamedColors = map[string]string{
	"red": "#ff3b30", "green": "#34c759", "blue": "#0a84ff",
	"yellow": "#ffd60a", "orange": "#ff9f0a", "cyan": "#32ade6",
	"magenta": "#ff2d95", "white": "#ffffff", "black": "#000000",
}

// ParseColor validates a color string and returns the alpha-premultiplied
// RGBA value ready for image drawing. An empty string returns def. Supported
// forms are #RGB, #RRGGBB, #RRGGBBAA and the names in NamedColors; alpha is
// the last pair in the 8-digit hex form.
func ParseColor(s string, def color.RGBA) (color.RGBA, error) {
	raw := strings.ToLower(strings.TrimSpace(s))
	if raw == "" {
		return def, nil
	}
	if hex, ok := NamedColors[raw]; ok {
		raw = hex
	}
	if !strings.HasPrefix(raw, "#") {
		return color.RGBA{}, fmt.Errorf("invalid color %q: use #RRGGBB, #RRGGBBAA or a named color", s)
	}
	digits := raw[1:]
	if len(digits) == 3 {
		digits = string([]byte{digits[0], digits[0], digits[1], digits[1], digits[2], digits[2]})
	}
	if len(digits) != 6 && len(digits) != 8 {
		return color.RGBA{}, fmt.Errorf("invalid color %q: use #RRGGBB or #RRGGBBAA", s)
	}
	values := make([]uint8, len(digits)/2)
	for i := range values {
		n, err := strconv.ParseUint(digits[i*2:i*2+2], 16, 8)
		if err != nil {
			return color.RGBA{}, fmt.Errorf("invalid color %q: %q is not hexadecimal", s, digits[i*2:i*2+2])
		}
		values[i] = uint8(n)
	}
	out := color.RGBA{R: values[0], G: values[1], B: values[2], A: 0xff}
	if len(values) == 4 {
		out.A = values[3]
		if out.A < 0xff {
			out.R = uint8((uint32(out.R)*uint32(out.A) + 127) / 255)
			out.G = uint8((uint32(out.G)*uint32(out.A) + 127) / 255)
			out.B = uint8((uint32(out.B)*uint32(out.A) + 127) / 255)
		}
	}
	return out, nil
}

// DefaultColor returns the default stroke color.
func DefaultColor() color.RGBA { return color.RGBA{R: 0xff, G: 0x3b, B: 0x30, A: 0xff} }

// normalize validates and fills defaults into a copy of a. bounds, when
// non-nil, also enforces that the shape lies inside the virtual screen.
func normalize(a Annotation, index int, bounds *Rect) (Annotation, color.RGBA, *color.RGBA, error) {
	prefix := fmt.Sprintf("annotations[%d]", index)
	a.Type = strings.ToLower(strings.TrimSpace(a.Type))
	switch a.Type {
	case ShapeArrow, ShapeLine, ShapeUnderline:
		if a.EndX == nil || a.EndY == nil {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: %s requires end_x and end_y", prefix, a.Type)
		}
		if absDiff(a.X, *a.EndX) > MaxShapeSpan || absDiff(a.Y, *a.EndY) > MaxShapeSpan {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: %s span exceeds %d pixels", prefix, a.Type, MaxShapeSpan)
		}
		if a.X == *a.EndX && a.Y == *a.EndY {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: %s endpoints must differ", prefix, a.Type)
		}
	case ShapeCircle:
		if a.Radius < MinCircleRadius || a.Radius > MaxCircleRadius {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: circle radius must be between %d and %d", prefix, MinCircleRadius, MaxCircleRadius)
		}
	case ShapeRect:
		if a.Width < 1 || a.Height < 1 || a.Width > MaxShapeSpan || a.Height > MaxShapeSpan {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: rect width and height must be between 1 and %d", prefix, MaxShapeSpan)
		}
		if a.CornerRadius < 0 || a.CornerRadius > MaxCornerRadius {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: corner_radius must be between 0 and %d", prefix, MaxCornerRadius)
		}
	case ShapeSpotlight:
		if a.Width < 1 || a.Height < 1 || a.Width > MaxShapeSpan || a.Height > MaxShapeSpan {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: spotlight width and height must be between 1 and %d", prefix, MaxShapeSpan)
		}
		if a.CornerRadius < 0 || a.CornerRadius > MaxCornerRadius {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: corner_radius must be between 0 and %d", prefix, MaxCornerRadius)
		}
		if a.CornerRadius == 0 {
			a.CornerRadius = DefaultSpotlightCorner
		}
	case ShapeBadge:
		if a.Radius == 0 {
			a.Radius = DefaultBadgeRadius
		}
		if a.Radius < MinBadgeRadius || a.Radius > MaxBadgeRadius {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: badge radius must be between %d and %d", prefix, MinBadgeRadius, MaxBadgeRadius)
		}
		label := strings.TrimSpace(a.Text)
		if label == "" {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: badge requires non-empty text (for example a step number)", prefix)
		}
		if utf8.RuneCountInString(label) > MaxBadgeRunes {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: badge text exceeds %d characters", prefix, MaxBadgeRunes)
		}
	case ShapeText:
		if strings.TrimSpace(a.Text) == "" {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: text requires non-empty text", prefix)
		}
		if utf8.RuneCountInString(a.Text) > MaxTextRunes {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: text exceeds %d characters", prefix, MaxTextRunes)
		}
	default:
		return a, color.RGBA{}, nil, fmt.Errorf("%s: unknown type %q; want one of %s", prefix, a.Type, strings.Join(Shapes, ", "))
	}
	if a.StrokeWidth == 0 {
		if a.Type == ShapeUnderline {
			a.StrokeWidth = DefaultUnderline
		} else {
			a.StrokeWidth = DefaultStroke
		}
	}
	if a.StrokeWidth < MinStrokeWidth || a.StrokeWidth > MaxStrokeWidth {
		return a, color.RGBA{}, nil, fmt.Errorf("%s: stroke_width must be between %d and %d", prefix, MinStrokeWidth, MaxStrokeWidth)
	}
	if a.FontSize == 0 {
		a.FontSize = DefaultFontSize
	}
	if a.FontSize < MinFontSize || a.FontSize > MaxFontSize {
		return a, color.RGBA{}, nil, fmt.Errorf("%s: font_size must be between %d and %d", prefix, MinFontSize, MaxFontSize)
	}
	stroke, err := ParseColor(a.Color, DefaultColor())
	if err != nil {
		return a, color.RGBA{}, nil, fmt.Errorf("%s: %w", prefix, err)
	}
	var fill *color.RGBA
	if strings.TrimSpace(a.Fill) != "" {
		if a.Type != ShapeCircle && a.Type != ShapeRect && a.Type != ShapeSpotlight {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: fill is only supported for circle, rect and spotlight", prefix)
		}
		parsed, err := ParseColor(a.Fill, color.RGBA{})
		if err != nil {
			return a, color.RGBA{}, nil, fmt.Errorf("%s: %w", prefix, err)
		}
		fill = &parsed
	}
	if bounds != nil {
		inside := func(x, y int) error {
			if !bounds.Contains(x, y) {
				return fmt.Errorf("%s: point (%d, %d) is outside the virtual screen %dx%d at (%d, %d)", prefix, x, y, bounds.Width, bounds.Height, bounds.X, bounds.Y)
			}
			return nil
		}
		switch a.Type {
		case ShapeArrow, ShapeLine, ShapeUnderline:
			if err := inside(a.X, a.Y); err != nil {
				return a, color.RGBA{}, nil, err
			}
			if err := inside(*a.EndX, *a.EndY); err != nil {
				return a, color.RGBA{}, nil, err
			}
		case ShapeCircle, ShapeBadge:
			if !bounds.ContainsRect(a.X-a.Radius, a.Y-a.Radius, a.Radius*2, a.Radius*2) {
				return a, color.RGBA{}, nil, fmt.Errorf("%s: %s at (%d, %d) radius %d does not fit the virtual screen %dx%d at (%d, %d)", prefix, a.Type, a.X, a.Y, a.Radius, bounds.Width, bounds.Height, bounds.X, bounds.Y)
			}
		case ShapeRect, ShapeSpotlight:
			if !bounds.ContainsRect(a.X, a.Y, a.Width, a.Height) {
				return a, color.RGBA{}, nil, fmt.Errorf("%s: %s (%d, %d) %dx%d does not fit the virtual screen %dx%d at (%d, %d)", prefix, a.Type, a.X, a.Y, a.Width, a.Height, bounds.Width, bounds.Height, bounds.X, bounds.Y)
			}
		case ShapeText:
			if err := inside(a.X, a.Y); err != nil {
				return a, color.RGBA{}, nil, err
			}
		}
	}
	return a, stroke, fill, nil
}

// Normalize validates req without screen bounds and returns a copy with
// shape defaults filled in. Use this before asking for permission; the
// overlay service repeats validation against the live virtual-screen bounds.
func Normalize(req Request) (Request, error) {
	return normalizeRequest(req, nil)
}

// Validate checks req without screen bounds.
func Validate(req Request) error {
	_, err := normalizeRequest(req, nil)
	return err
}

func normalizeRequest(req Request, bounds *Rect) (Request, error) {
	if req.AutoHideMS < 0 || req.AutoHideMS > MaxAutoHideMS {
		return Request{}, fmt.Errorf("auto_hide_ms must be between 0 and %d", MaxAutoHideMS)
	}
	if len(req.Annotations) > MaxAnnotations {
		return Request{}, fmt.Errorf("too many annotations: %d (maximum %d)", len(req.Annotations), MaxAnnotations)
	}
	out := Request{AutoHideMS: req.AutoHideMS, Annotations: make([]Annotation, 0, len(req.Annotations))}
	for i, a := range req.Annotations {
		normalized, _, _, err := normalize(a, i, bounds)
		if err != nil {
			return Request{}, err
		}
		out.Annotations = append(out.Annotations, normalized)
	}
	return out, nil
}

// absDiff returns the absolute difference of two ints.
func absDiff(a, b int) int {
	d := a - b
	if d < 0 {
		return -d
	}
	return d
}

// clampFloat restricts v to [lo, hi].
func clampFloat(v, lo, hi float64) float64 {
	return math.Max(lo, math.Min(hi, v))
}
