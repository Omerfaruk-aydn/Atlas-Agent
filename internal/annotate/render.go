package annotate

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	labelMaxWidth    = 720
	labelMargin      = 16
	labelMaxLines    = 20
	spotlightFeather = 26.0
)

// renderCanvas draws annotations onto a transparent RGBA surface covering
// bounds. Coordinates are translated from virtual-screen pixels into canvas
// pixels. The returned image is ready for a layered window once converted to
// premultiplied BGRA.
func renderCanvas(bounds Rect, annotations []Annotation) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, bounds.Width, bounds.Height))
	drawSpotlights(img, bounds, annotations)
	for _, a := range annotations {
		if a.Type == ShapeSpotlight {
			continue
		}
		drawAnnotation(img, bounds, a)
	}
	return img
}

// point is a canvas coordinate for vector rasterization.
type point struct{ x, y float64 }

func drawAnnotation(img *image.RGBA, bounds Rect, a Annotation) {
	stroke, err := ParseColor(a.Color, DefaultColor())
	if err != nil {
		return
	}
	var fill *color.RGBA
	if strings.TrimSpace(a.Fill) != "" {
		if parsed, err := ParseColor(a.Fill, color.RGBA{}); err == nil {
			fill = &parsed
		}
	}
	strokeWidth := float64(a.StrokeWidth)
	if strokeWidth <= 0 {
		strokeWidth = DefaultStroke
		if a.Type == ShapeUnderline {
			strokeWidth = DefaultUnderline
		}
	}
	ox, oy := -float64(bounds.X), -float64(bounds.Y)
	x, y := float64(a.X)+ox, float64(a.Y)+oy
	maxLabelWidth := math.Min(labelMaxWidth, float64(img.Bounds().Dx())*0.58)
	switch a.Type {
	case ShapeLine, ShapeUnderline:
		if a.EndX == nil || a.EndY == nil {
			return
		}
		b := point{float64(*a.EndX) + ox, float64(*a.EndY) + oy}
		drawLineGuide(img, point{x, y}, b, strokeWidth, stroke, a.Type == ShapeUnderline)
	case ShapeArrow:
		if a.EndX == nil || a.EndY == nil {
			return
		}
		b := point{float64(*a.EndX) + ox, float64(*a.EndY) + oy}
		drawArrowGuide(img, point{x, y}, b, strokeWidth, stroke)
	case ShapeCircle:
		drawCircleGuide(img, point{x, y}, float64(a.Radius), strokeWidth, stroke, fill)
	case ShapeRect:
		drawRectGuide(img, x, y, float64(a.Width), float64(a.Height), float64(a.CornerRadius), strokeWidth, stroke, fill)
	case ShapeBadge:
		drawBadge(img, point{x, y}, float64(a.Radius), stroke, a.Text)
	case ShapeText:
		textColor := stroke
		if strings.TrimSpace(a.Color) == "" {
			textColor = defaultTextColor()
		}
		drawTextLabel(img, x, y, a.Text, textColor, stroke, a.FontSize, maxLabelWidth)
	}
}

// drawLineGuide draws a line or highlighter underline with a soft tinted halo,
// a restrained drop shadow and a bright core for contrast on any wallpaper.
func drawLineGuide(img *image.RGBA, a, b point, width float64, col color.RGBA, underline bool) {
	if underline {
		band := math.Max(width, 6)
		fillPolygons(img, withAlpha(col, 68), lineWithCaps(a, b, band*1.9)...)
		fillPolygons(img, withAlpha(col, 140), lineWithCaps(a, b, band*1.38)...)
		fillPolygons(img, withAlpha(col, 226), lineWithCaps(a, b, band)...)
		return
	}
	glow := math.Max(7, width*1.9)
	fillPolygons(img, withAlpha(col, 11), lineWithCaps(a, b, width+glow*2)...)
	fillPolygons(img, withAlpha(col, 20), lineWithCaps(a, b, width+glow)...)
	fillPolygons(img, shadowColor(78), offsetPolygons(lineWithCaps(a, b, width+1.2), 1.5, math.Max(2, width*0.75))...)
	fillPolygons(img, col, lineWithCaps(a, b, width)...)
	if width >= 3 {
		fillPolygons(img, withAlpha(white(), 46), lineWithCaps(a, b, math.Max(1, width*0.18))...)
	}
}

// drawArrowGuide draws a tapered arrow with a swept-back head. The layered
// halo, shadow and core make it readable over both light and dark content.
func drawArrowGuide(img *image.RGBA, a, b point, width float64, col color.RGBA) {
	length := math.Hypot(b.x-a.x, b.y-a.y)
	if length < 0.5 {
		return
	}
	headLen := math.Max(16, width*4.6)
	headHalf := math.Max(9, width*2.9)
	if limit := length * 0.42; headLen > limit {
		scale := math.Max(0.35, limit/headLen)
		headLen *= scale
		headHalf *= scale
	}
	headHalf = math.Min(headHalf, length*0.38)

	glow := math.Max(7, width*1.8)
	fillPolygons(img, withAlpha(col, 11), arrowPolygons(a, b, width+glow*2, headLen+glow*1.5, headHalf+glow*1.5)...)
	fillPolygons(img, withAlpha(col, 20), arrowPolygons(a, b, width+glow*0.9, headLen+glow*0.7, headHalf+glow*0.7)...)
	fillPolygons(img, shadowColor(82), offsetPolygons(arrowPolygons(a, b, width+1.1, headLen, headHalf), 1.6, math.Max(2, width*0.8))...)
	fillPolygons(img, col, arrowPolygons(a, b, width, headLen, headHalf)...)
	if width >= 3 {
		coreEnd := point{a.x + (b.x-a.x)*0.6, a.y + (b.y-a.y)*0.6}
		fillPolygons(img, withAlpha(white(), 44), lineWithCaps(a, coreEnd, math.Max(1, width*0.16))...)
	}
}

// drawCircleGuide draws a focus ring with an optional translucent fill. The
// ring is built from two separate subpaths so it has no seam at 3 o'clock.
func drawCircleGuide(img *image.RGBA, c point, radius, width float64, col color.RGBA, fill *color.RGBA) {
	if radius <= 0 {
		return
	}
	if fill != nil {
		fillPolygons(img, *fill, circlePoints(c.x, c.y, math.Max(0.5, radius-width*0.45)))
	}
	glow := math.Max(7, width*1.9)
	if inner := radius - width - glow; inner > 0.5 {
		fillPolygons(img, withAlpha(col, 11), ringPolygons(c.x, c.y, radius+glow, inner)...)
	}
	if inner := radius - width - glow*0.55; inner > 0.5 {
		fillPolygons(img, withAlpha(col, 20), ringPolygons(c.x, c.y, radius+glow*0.55, inner)...)
	}
	if inner := radius - width - 1; inner > 0.5 {
		fillPolygons(img, shadowColor(76), ringPolygons(c.x, c.y+math.Max(2, width*0.8), radius+1, inner)...)
	}
	fillPolygons(img, col, ringPolygons(c.x, c.y, radius, math.Max(0, radius-width))...)
	if width >= 2 && radius-width > 2 {
		inset := math.Max(0.8, width*0.16)
		fillPolygons(img, withAlpha(white(), 42), ringPolygons(c.x, c.y, radius-inset, math.Max(0, radius-width+inset))...)
	}
}

// drawRectGuide draws a rounded selection rectangle with an optional fill and
// the same layered halo, shadow and inner edge as the other shapes. radius
// <= 0 selects a balanced default based on the rectangle size.
func drawRectGuide(img *image.RGBA, x, y, w, h, radius, width float64, col color.RGBA, fill *color.RGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	if radius <= 0 {
		radius = clampFloat(math.Min(w, h)*0.16, 8, 22)
	}
	radius = clampFloat(radius, 0, math.Min(w, h)/2)
	glow := math.Max(7, width*1.9)
	fillPolygons(img, shadowColor(68), roundedRectPoints(x, y+math.Max(3, width*0.9), w, h, radius))
	if fill != nil {
		fillPolygons(img, *fill, roundedRectPoints(x, y, w, h, radius))
	}
	fillPolygons(img, withAlpha(col, 11), roundedRectOutline(x-glow, y-glow, w+2*glow, h+2*glow, radius+glow, glow*2)...)
	fillPolygons(img, withAlpha(col, 20), roundedRectOutline(x-glow*0.5, y-glow*0.5, w+glow, h+glow, radius+glow*0.5, glow)...)
	fillPolygons(img, col, roundedRectOutline(x, y, w, h, radius, width)...)
	if width >= 3 && w > 2*(width+2) && h > 2*(width+2) {
		inset := width * 0.32
		fillPolygons(img, withAlpha(white(), 36), roundedRectOutline(
			x+inset, y+inset, w-2*inset, h-2*inset, math.Max(2, radius-inset), math.Max(1, width*0.15),
		)...)
	}
}

// drawBadge draws a circular step marker with a colored halo, white rim, soft
// vertical gradient and centered label text. Badges pair well with numbered
// instructions and stand out without competing with the highlighted target.
func drawBadge(img *image.RGBA, c point, radius float64, col color.RGBA, text string) {
	r := math.Max(radius, 4)
	fillPolygons(img, withAlpha(col, 20), circlePoints(c.x, c.y, r+4.5))
	fillPolygons(img, shadowColor(88), circlePoints(c.x, c.y+math.Max(2, r*0.16), r*1.04))
	fillPolygons(img, withAlpha(white(), 58), circlePoints(c.x, c.y, r+1.3))
	fillCircleGradient(img, c.x, c.y, r, lightenColor(col, 0.2), darkenColor(col, 0.12))
	if r > 5 {
		fillPolygons(img, withAlpha(white(), 38), ringPolygons(c.x, c.y, r-1.1, math.Max(0, r-2.3))...)
	}
	drawBadgeText(img, c, r, text)
}

// drawBadgeText centers the first line of text inside a badge, shrinking the
// label when it would overflow the circular body.
func drawBadgeText(img *image.RGBA, c point, r float64, text string) {
	ui := loadUIFont()
	if ui == nil {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if line == "" {
		return
	}
	size := clampFloat(r*1.02, 10, 220)
	face, err := opentype.NewFace(ui, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return
	}
	for font.MeasureString(face, line).Ceil() > int(r*1.52) && size > 9 {
		face.Close()
		size *= 0.88
		face, err = opentype.NewFace(ui, &opentype.FaceOptions{
			Size:    size,
			DPI:     72,
			Hinting: font.HintingFull,
		})
		if err != nil {
			return
		}
	}
	defer face.Close()

	metrics := face.Metrics()
	ascent, descent := metrics.Ascent.Ceil(), metrics.Descent.Ceil()
	width := font.MeasureString(face, line).Ceil()
	x := int(math.Round(c.x)) - width/2
	y := int(math.Round(c.y)) + (ascent-descent)/2
	drawer := &font.Drawer{Dst: img, Face: face}
	drawer.Src = image.NewUniform(shadowColor(135))
	drawer.Dot = fixed.P(x+1, y+1)
	drawer.DrawString(line)
	drawer.Src = image.NewUniform(white())
	drawer.Dot = fixed.P(x, y)
	drawer.DrawString(line)
}

// spotlightHole is one cutout in the dim layer, in canvas coordinates.
type spotlightHole struct {
	x, y, w, h, radius float64
}

// drawSpotlights dims the whole canvas once and cuts every spotlight region
// out of that layer with a feathered rounded edge, so the highlighted area
// stays at full brightness while the rest of the desktop recedes.
func drawSpotlights(img *image.RGBA, bounds Rect, annotations []Annotation) {
	dim, err := ParseColor(DefaultSpotlightFill, color.RGBA{})
	if err != nil {
		return
	}
	var holes []spotlightHole
	ox, oy := -float64(bounds.X), -float64(bounds.Y)
	for _, a := range annotations {
		if a.Type != ShapeSpotlight {
			continue
		}
		if strings.TrimSpace(a.Fill) != "" {
			if parsed, err := ParseColor(a.Fill, dim); err == nil && len(holes) == 0 {
				dim = parsed
			}
		}
		r := float64(a.CornerRadius)
		if r <= 0 {
			r = DefaultSpotlightCorner
		}
		w, h := float64(a.Width), float64(a.Height)
		holes = append(holes, spotlightHole{
			x:      float64(a.X) + ox,
			y:      float64(a.Y) + oy,
			w:      w,
			h:      h,
			radius: clampFloat(r, 0, math.Min(w, h)/2),
		})
	}
	if len(holes) == 0 {
		return
	}
	cw, ch := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	fillPolygons(img, dim, []point{{0, 0}, {cw, 0}, {cw, ch}, {0, ch}})

	mask := image.NewAlpha(img.Bounds())
	const feather = spotlightFeather
	for _, h := range holes {
		cx, cy := h.x+h.w/2, h.y+h.h/2
		hw, hh := h.w/2, h.h/2
		x0 := max(img.Rect.Min.X, int(math.Floor(h.x-feather))-1)
		y0 := max(img.Rect.Min.Y, int(math.Floor(h.y-feather))-1)
		x1 := min(img.Rect.Max.X, int(math.Ceil(h.x+h.w+feather))+1)
		y1 := min(img.Rect.Max.Y, int(math.Ceil(h.y+h.h+feather))+1)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				d := roundedRectSDF(float64(x)+0.5, float64(y)+0.5, cx, cy, hw, hh, h.radius)
				var v uint8
				switch {
				case d <= 0:
					v = 255
				case d < feather:
					v = uint8(math.Round((1 - d/feather) * 255))
				default:
					continue
				}
				if cur := mask.AlphaAt(x, y).A; v > cur {
					mask.SetAlpha(x, y, color.Alpha{A: v})
				}
			}
		}
	}
	applyMaskOut(img, mask)
}

// roundedRectSDF returns the signed distance from (px, py) to a rounded
// rectangle centered at (cx, cy) with half extents hw and hh. Negative values
// are inside.
func roundedRectSDF(px, py, cx, cy, hw, hh, radius float64) float64 {
	r := clampFloat(radius, 0, math.Min(hw, hh))
	qx := math.Abs(px-cx) - hw + r
	qy := math.Abs(py-cy) - hh + r
	ax, ay := math.Max(qx, 0), math.Max(qy, 0)
	return math.Hypot(ax, ay) + math.Min(math.Max(qx, qy), 0) - r
}

// applyMaskOut scales every pixel of img by 1 minus the mask coverage,
// erasing the masked area from the premultiplied RGBA surface.
func applyMaskOut(img *image.RGBA, mask *image.Alpha) {
	b := img.Bounds().Intersect(mask.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := mask.Pix[(y-mask.Rect.Min.Y)*mask.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			a := uint32(row[x-mask.Rect.Min.X])
			if a == 0 {
				continue
			}
			i := img.PixOffset(x, y)
			f := 255 - a
			img.Pix[i+0] = uint8(uint32(img.Pix[i+0]) * f / 255)
			img.Pix[i+1] = uint8(uint32(img.Pix[i+1]) * f / 255)
			img.Pix[i+2] = uint8(uint32(img.Pix[i+2]) * f / 255)
			img.Pix[i+3] = uint8(uint32(img.Pix[i+3]) * f / 255)
		}
	}
}

// fillCircleGradient blends a vertical top-to-bottom gradient inside a circle
// with anti-aliased edges, giving badges a subtle dimensional surface.
func fillCircleGradient(img *image.RGBA, cx, cy, radius float64, top, bottom color.RGBA) {
	if radius <= 0 {
		return
	}
	x0 := max(img.Rect.Min.X, int(math.Floor(cx-radius))-1)
	y0 := max(img.Rect.Min.Y, int(math.Floor(cy-radius))-1)
	x1 := min(img.Rect.Max.X, int(math.Ceil(cx+radius))+1)
	y1 := min(img.Rect.Max.Y, int(math.Ceil(cy+radius))+1)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	mask := image.NewAlpha(image.Rect(x0, y0, x1, y1))
	z := vector.NewRasterizer(x1-x0, y1-y0)
	for i, p := range circlePoints(cx-float64(x0), cy-float64(y0), radius) {
		if i == 0 {
			z.MoveTo(float32(p.x), float32(p.y))
		} else {
			z.LineTo(float32(p.x), float32(p.y))
		}
	}
	z.ClosePath()
	z.Draw(mask, mask.Bounds(), image.NewUniform(color.Alpha{A: 0xff}), image.Point{})
	for y := y0; y < y1; y++ {
		t := clampFloat((float64(y)+0.5-(cy-radius))/(2*radius), 0, 1)
		src := blendColor(top, bottom, t)
		row := mask.Pix[(y-y0)*mask.Stride:]
		for x := x0; x < x1; x++ {
			a := uint32(row[x-x0])
			if a == 0 {
				continue
			}
			i := img.PixOffset(x, y)
			inv := 255 - a
			img.Pix[i+0] = uint8((uint32(src.R)*a)/255 + (uint32(img.Pix[i+0]) * inv / 255))
			img.Pix[i+1] = uint8((uint32(src.G)*a)/255 + (uint32(img.Pix[i+1]) * inv / 255))
			img.Pix[i+2] = uint8((uint32(src.B)*a)/255 + (uint32(img.Pix[i+2]) * inv / 255))
			img.Pix[i+3] = uint8((uint32(src.A)*a)/255 + (uint32(img.Pix[i+3]) * inv / 255))
		}
	}
}

// fillPolygons rasterizes polygons with anti-aliasing into img using a
// non-zero winding fill. Each polygon is a separate subpath, so same-winding
// polygons union cleanly and reversed inner loops cut holes.
func fillPolygons(img *image.RGBA, col color.RGBA, polygons ...[]point) {
	if len(polygons) == 0 || col.A == 0 {
		return
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	nonEmpty := false
	for _, poly := range polygons {
		if len(poly) < 3 {
			continue
		}
		nonEmpty = true
		for _, p := range poly {
			minX, minY = math.Min(minX, p.x), math.Min(minY, p.y)
			maxX, maxY = math.Max(maxX, p.x), math.Max(maxY, p.y)
		}
	}
	if !nonEmpty {
		return
	}
	const margin = 2
	bx0 := max(img.Rect.Min.X, int(math.Floor(minX))-margin)
	by0 := max(img.Rect.Min.Y, int(math.Floor(minY))-margin)
	bx1 := min(img.Rect.Max.X, int(math.Ceil(maxX))+margin)
	by1 := min(img.Rect.Max.Y, int(math.Ceil(maxY))+margin)
	if bx1 <= bx0 || by1 <= by0 {
		return
	}
	w, h := bx1-bx0, by1-by0
	z := vector.NewRasterizer(w, h)
	for _, poly := range polygons {
		if len(poly) < 3 {
			continue
		}
		for i, p := range poly {
			px, py := float32(p.x-float64(bx0)), float32(p.y-float64(by0))
			if i == 0 {
				z.MoveTo(px, py)
			} else {
				z.LineTo(px, py)
			}
		}
		z.ClosePath()
	}
	z.Draw(img, image.Rect(bx0, by0, bx1, by1), image.NewUniform(col), image.Point{})
}

// circlePoints returns a clockwise polygon approximating a circle.
func circlePoints(cx, cy, radius float64) []point {
	steps := int(math.Ceil(radius))
	steps = max(24, min(180, steps))
	out := make([]point, 0, steps)
	for i := range steps {
		angle := 2 * math.Pi * float64(i) / float64(steps)
		out = append(out, point{cx + radius*math.Cos(angle), cy + radius*math.Sin(angle)})
	}
	return out
}

// ringPolygons returns the outer and reversed inner circles as separate
// subpaths. A negative inner radius degenerates to a filled circle.
func ringPolygons(cx, cy, outerRadius, innerRadius float64) [][]point {
	outer := circlePoints(cx, cy, outerRadius)
	if innerRadius <= 0.5 {
		return [][]point{outer}
	}
	return [][]point{outer, reversePoints(circlePoints(cx, cy, innerRadius))}
}

// reversePoints returns a reversed copy of pts.
func reversePoints(pts []point) []point {
	out := make([]point, len(pts))
	for i := range pts {
		out[i] = pts[len(pts)-1-i]
	}
	return out
}

// roundedRectPoints returns a clockwise polygon for a rounded rectangle.
func roundedRectPoints(x, y, w, h, radius float64) []point {
	if w <= 0 || h <= 0 {
		return nil
	}
	r := clampFloat(radius, 0, math.Min(w, h)/2)
	if r < 0.5 {
		return []point{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}
	}
	const arcSteps = 10
	out := make([]point, 0, 4*(arcSteps+1))
	arc := func(cx, cy, startDeg, endDeg float64) {
		for i := 0; i <= arcSteps; i++ {
			angle := (startDeg + (endDeg-startDeg)*float64(i)/arcSteps) * math.Pi / 180
			out = append(out, point{cx + r*math.Cos(angle), cy + r*math.Sin(angle)})
		}
	}
	// Top-left corner ends at angle -90; then sweep clockwise through each
	// corner using screen-coordinate angles (y grows downward).
	arc(x+r, y+r, 180, 270)
	arc(x+w-r, y+r, 270, 360)
	arc(x+w-r, y+h-r, 0, 90)
	arc(x+r, y+h-r, 90, 180)
	return out
}

// roundedRectOutline returns an outer rounded rectangle and a reversed inner
// loop, which rasterizes as a crisp outline of the requested stroke width.
func roundedRectOutline(x, y, w, h, radius, stroke float64) [][]point {
	if w <= 0 || h <= 0 {
		return nil
	}
	innerW, innerH := w-2*stroke, h-2*stroke
	if stroke <= 0 || innerW <= 0.5 || innerH <= 0.5 {
		return [][]point{roundedRectPoints(x, y, w, h, radius)}
	}
	outer := roundedRectPoints(x, y, w, h, radius)
	inner := reversePoints(roundedRectPoints(x+stroke, y+stroke, innerW, innerH, math.Max(0, radius-stroke)))
	return [][]point{outer, inner}
}

// lineWithCaps returns a thick line polygon plus round end caps.
func lineWithCaps(a, b point, width float64) [][]point {
	dx, dy := b.x-a.x, b.y-a.y
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		return [][]point{circlePoints(a.x, a.y, math.Max(width/2, 0.5))}
	}
	half := width / 2
	nx, ny := -dy/length*half, dx/length*half
	body := []point{
		{a.x - nx, a.y - ny},
		{b.x - nx, b.y - ny},
		{b.x + nx, b.y + ny},
		{a.x + nx, a.y + ny},
	}
	return [][]point{body, circlePoints(a.x, a.y, half), circlePoints(b.x, b.y, half)}
}

// taperedLine returns a shaft that grows from startWidth at a to endWidth at
// b, with a round tail cap.
func taperedLine(a, b point, startWidth, endWidth float64) [][]point {
	dx, dy := b.x-a.x, b.y-a.y
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		return [][]point{circlePoints(a.x, a.y, math.Max(startWidth/2, 0.5))}
	}
	ux, uy := dx/length, dy/length
	nx, ny := -uy, ux
	startHalf, endHalf := startWidth/2, endWidth/2
	body := []point{
		{a.x - nx*startHalf, a.y - ny*startHalf},
		{b.x - nx*endHalf, b.y - ny*endHalf},
		{b.x + nx*endHalf, b.y + ny*endHalf},
		{a.x + nx*startHalf, a.y + ny*startHalf},
	}
	return [][]point{body, circlePoints(a.x, a.y, startHalf)}
}

// arrowPolygons returns a tapered shaft and a swept-back head with a shallow
// notch so the silhouette reads as a crafted pointer, not a triangle. Head
// dimensions are passed in so halo passes do not inflate the head outline.
func arrowPolygons(a, b point, width, headLen, headHalf float64) [][]point {
	dx, dy := b.x-a.x, b.y-a.y
	length := math.Hypot(dx, dy)
	if length < 0.5 {
		return nil
	}
	ux, uy := dx/length, dy/length
	headLen = math.Min(math.Max(headLen, 6), length*0.62)
	headHalf = math.Min(math.Max(headHalf, 4), length*0.38)
	base := point{b.x - ux*headLen, b.y - uy*headLen}
	notch := point{b.x - ux*headLen*0.72, b.y - uy*headLen*0.72}
	px, py := -uy*headHalf, ux*headHalf
	head := []point{
		b,
		{base.x + px, base.y + py},
		notch,
		{base.x - px, base.y - py},
	}
	shaftEnd := point{b.x - ux*headLen*0.82, b.y - uy*headLen*0.82}
	return append(taperedLine(a, shaftEnd, width*0.9, width*1.3), head)
}

// uiFont is parsed once from a system UI font, falling back to the bundled
// Go Regular font so labels work on every platform and in tests.
var (
	fontOnce sync.Once
	uiFont   *opentype.Font
)

func loadUIFont() *opentype.Font {
	fontOnce.Do(func() {
		var candidates []string
		if windir := os.Getenv("WINDIR"); windir != "" {
			candidates = append(candidates,
				filepath.Join(windir, "Fonts", "segoeuib.ttf"),
				filepath.Join(windir, "Fonts", "segoeui.ttf"),
				filepath.Join(windir, "Fonts", "arialbd.ttf"),
				filepath.Join(windir, "Fonts", "arial.ttf"),
			)
		}
		for _, path := range candidates {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			if parsed, err := opentype.Parse(data); err == nil {
				uiFont = parsed
				return
			}
		}
		if parsed, err := opentype.Parse(goregular.TTF); err == nil {
			uiFont = parsed
		}
	})
	return uiFont
}

// drawTextLabel draws a glass label with a colored accent bar, soft shadow and
// crisp text at top-left (x, y). The panel is clamped to the canvas so a label
// near an edge stays readable instead of being clipped.
func drawTextLabel(img *image.RGBA, x, y float64, text string, textCol, accent color.RGBA, fontSize int, maxWidth float64) {
	ui := loadUIFont()
	if ui == nil {
		return
	}
	if fontSize <= 0 {
		fontSize = DefaultFontSize
	}
	face, err := opentype.NewFace(ui, &opentype.FaceOptions{
		Size:    float64(fontSize),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return
	}
	defer face.Close()

	canvasW := float64(img.Bounds().Dx())
	canvasH := float64(img.Bounds().Dy())
	maxTextWidth := math.Min(maxWidth, canvasW-2*labelMargin-48)
	if maxTextWidth < 80 {
		maxTextWidth = 80
	}
	lines := wrapText(face, text, maxTextWidth)
	if len(lines) == 0 {
		return
	}

	metrics := face.Metrics()
	ascent := metrics.Ascent.Ceil()
	descent := metrics.Descent.Ceil()
	lineHeight := float64(ascent + descent + max(4, fontSize/5))
	maxText := 0
	for _, line := range lines {
		if w := font.MeasureString(face, line).Ceil(); w > maxText {
			maxText = w
		}
	}
	padX := math.Max(16, float64(fontSize)*0.7)
	padY := math.Max(12, float64(fontSize)*0.48)
	accentW := math.Max(3, float64(fontSize)*0.14)
	accentGap := math.Max(10, float64(fontSize)*0.45)
	boxW := float64(maxText) + 2*padX + accentW + accentGap
	boxH := float64(len(lines))*lineHeight + 2*padY
	radius := clampFloat(float64(fontSize)*0.45, 10, 18)

	margin := float64(labelMargin)
	x = math.Min(math.Max(x, margin), math.Max(margin, canvasW-boxW-margin))
	y = math.Min(math.Max(y, margin), math.Max(margin, canvasH-boxH-margin))

	// Soft shadow, then the dark glass panel.
	fillPolygons(img, shadowColor(72), roundedRectPoints(x, y+math.Max(5, float64(fontSize)*0.22), boxW, boxH, radius))
	fillPolygons(img, labelPanelFill(), roundedRectPoints(x, y, boxW, boxH, radius))

	// A hairline of light along the top edge and a subtle border sell the
	// glass surface without adding visual noise.
	topInset := radius * 0.9
	topLine := []point{
		{x + topInset, y + 1.1},
		{x + boxW - topInset, y + 1.1},
		{x + boxW - topInset, y + 2.1},
		{x + topInset, y + 2.1},
	}
	fillPolygons(img, withAlpha(white(), 22), topLine)
	fillPolygons(img, withAlpha(white(), 26), roundedRectOutline(x, y, boxW, boxH, radius, 1.2)...)

	// Accent bar: a small glow behind a saturated core.
	barX := x + padX
	barY := y + padY
	barH := boxH - 2*padY
	fillPolygons(img, withAlpha(accent, 34), roundedRectPoints(barX-2, barY-2, accentW+4, barH+4, (accentW+4)/2))
	fillPolygons(img, withAlpha(accent, 230), roundedRectPoints(barX, barY, accentW, barH, accentW/2))

	textX := barX + accentW + accentGap
	baseline := y + padY + float64(ascent)
	drawer := &font.Drawer{Dst: img, Face: face}
	for i, line := range lines {
		dotX := int(math.Round(textX))
		dotY := int(math.Round(baseline + float64(i)*lineHeight))
		drawer.Src = image.NewUniform(shadowColor(150))
		drawer.Dot = fixed.P(dotX+1, dotY+2)
		drawer.DrawString(line)
		drawer.Src = image.NewUniform(textCol)
		drawer.Dot = fixed.P(dotX, dotY)
		drawer.DrawString(line)
	}
}

// wrapText splits text on explicit newlines and wraps words to maxWidth. It
// keeps blank lines so callers can space paragraphs deliberately.
func wrapText(face font.Face, text string, maxWidth float64) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		words := strings.Fields(raw)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := words[0]
		for _, word := range words[1:] {
			candidate := line + " " + word
			if maxWidth > 0 && float64(font.MeasureString(face, candidate).Ceil()) > maxWidth {
				out = append(out, line)
				line = word
				continue
			}
			line = candidate
		}
		out = append(out, line)
	}
	if len(out) > labelMaxLines {
		out = out[:labelMaxLines]
	}
	return out
}

func offsetPolygons(polygons [][]point, dx, dy float64) [][]point {
	out := make([][]point, 0, len(polygons))
	for _, poly := range polygons {
		moved := make([]point, len(poly))
		for i, p := range poly {
			moved[i] = point{p.x + dx, p.y + dy}
		}
		out = append(out, moved)
	}
	return out
}

func white() color.RGBA { return color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff} }

func defaultTextColor() color.RGBA {
	return color.RGBA{R: 0xf8, G: 0xfa, B: 0xfc, A: 0xff}
}

func labelPanelFill() color.RGBA {
	return color.RGBA{R: 8, G: 12, B: 22, A: 234}
}

func shadowColor(alpha uint8) color.RGBA {
	return color.RGBA{A: alpha}
}

// withAlpha scales a premultiplied color to the requested opacity.
func withAlpha(c color.RGBA, alpha uint8) color.RGBA {
	if c.A == 0 || alpha == 0 {
		return color.RGBA{}
	}
	a := uint32(c.A) * uint32(alpha) / 255
	return color.RGBA{
		R: uint8(uint32(c.R) * a / uint32(c.A)),
		G: uint8(uint32(c.G) * a / uint32(c.A)),
		B: uint8(uint32(c.B) * a / uint32(c.A)),
		A: uint8(a),
	}
}

// blendColor linearly interpolates two premultiplied colors.
func blendColor(a, b color.RGBA, t float64) color.RGBA {
	t = clampFloat(t, 0, 1)
	mix := func(x, y uint8) uint8 {
		return uint8(math.Round(float64(x)*(1-t) + float64(y)*t))
	}
	return color.RGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: mix(a.A, b.A)}
}

// lightenColor blends c toward white at the same alpha.
func lightenColor(c color.RGBA, t float64) color.RGBA {
	return blendColor(c, color.RGBA{R: c.A, G: c.A, B: c.A, A: c.A}, t)
}

// darkenColor blends c toward black at the same alpha.
func darkenColor(c color.RGBA, t float64) color.RGBA {
	return blendColor(c, color.RGBA{A: c.A}, t)
}
