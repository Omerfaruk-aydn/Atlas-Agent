package verify3d

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"

	xdraw "golang.org/x/image/draw"
)

// DiffOptions tunes DiffImages.
type DiffOptions struct {
	// DeltaE is the CIE76 colour difference above which a pixel counts as
	// changed (default 6; about 2.3 is just noticeable side by side).
	DeltaE float64
	// Block is the side in pixels of the cells used to find changed regions
	// (default 1/32 of the smaller image side, at least 8).
	Block int
	// MinBlockRatio is the share of a cell's pixels that must change for the
	// cell to count, which ignores anti-aliasing noise (default 0.1).
	MinBlockRatio float64
}

// Region is a connected area of changed cells.
type Region struct {
	X0, Y0, X1, Y1 int
	// Where names the area of the picture in words.
	Where string
	// Share is the fraction of the whole picture's pixels that changed
	// inside this region.
	Share float64
	// MeanDeltaE is the average colour difference of the changed pixels.
	MeanDeltaE float64
}

// DiffResult is a perceptual comparison of a candidate against a reference.
type DiffResult struct {
	Width, Height int
	// ChangedRatio is the share of pixels whose colour changed noticeably.
	ChangedRatio float64
	MeanDeltaE   float64
	MaxDeltaE    float64
	// SilhouetteIoU is the overlap of the two foreground shapes in place
	// (1 when identical); -1 when neither picture has a foreground.
	SilhouetteIoU float64
	// Grid is the changed share of each cell of a 4x4 split, top to bottom,
	// left to right.
	Grid    [4][4]float64
	Regions []Region
	// Diff is the candidate faded, with changed pixels in red and the
	// regions outlined.
	Diff *image.RGBA
}

var srgbToLinear = func() [256]float64 {
	var t [256]float64
	for i := range t {
		c := float64(i) / 255
		if c <= 0.04045 {
			t[i] = c / 12.92
		} else {
			t[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return t
}()

func labOf(r, g, b uint8) (float64, float64, float64) {
	lr, lg, lb := srgbToLinear[r], srgbToLinear[g], srgbToLinear[b]
	x := (0.4124564*lr + 0.3575761*lg + 0.1804375*lb) / 0.95047
	y := 0.2126729*lr + 0.7151522*lg + 0.0721750*lb
	z := (0.0193339*lr + 0.1191920*lg + 0.9503041*lb) / 1.08883
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (24389.0/27*t + 16) / 116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

// opaque composites an image onto white and returns RGBA at w x h.
func opaque(img image.Image, w, h int) *image.RGBA {
	b := img.Bounds()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	fill(src, src.Bounds(), color.RGBA{R: 255, G: 255, B: 255, A: 255})
	if b.Dx() == w && b.Dy() == h {
		xdraw.Draw(src, src.Bounds(), img, b.Min, xdraw.Over)
	} else {
		xdraw.ApproxBiLinear.Scale(src, src.Bounds(), img, b, xdraw.Over, nil)
	}
	return src
}

// DiffImages compares candidate to reference after resizing the candidate to
// the reference's size.
func DiffImages(reference, candidate image.Image, opt DiffOptions) DiffResult {
	rb := reference.Bounds()
	w, h := rb.Dx(), rb.Dy()
	res := DiffResult{Width: w, Height: h, SilhouetteIoU: -1}
	if w == 0 || h == 0 {
		return res
	}
	if opt.DeltaE <= 0 {
		opt.DeltaE = 6
	}
	if opt.Block <= 0 {
		opt.Block = max(8, min(w, h)/32)
	}
	if opt.MinBlockRatio <= 0 {
		opt.MinBlockRatio = 0.1
	}
	ref := opaque(reference, w, h)
	cand := opaque(candidate, w, h)
	changed := make([]bool, w*h)
	deltas := make([]float64, w*h)
	var sum float64
	nChanged := 0
	for y := range h {
		for x := range w {
			i := ref.PixOffset(x, y)
			l1, a1, b1 := labOf(ref.Pix[i], ref.Pix[i+1], ref.Pix[i+2])
			l2, a2, b2 := labOf(cand.Pix[i], cand.Pix[i+1], cand.Pix[i+2])
			d := math.Sqrt((l1-l2)*(l1-l2) + (a1-a2)*(a1-a2) + (b1-b2)*(b1-b2))
			sum += d
			res.MaxDeltaE = math.Max(res.MaxDeltaE, d)
			if d > opt.DeltaE {
				changed[y*w+x] = true
				deltas[y*w+x] = d
				nChanged++
			}
		}
	}
	res.ChangedRatio = float64(nChanged) / float64(w*h)
	res.MeanDeltaE = sum / float64(w*h)
	for gy := range 4 {
		for gx := range 4 {
			x0, x1, y0, y1 := gx*w/4, (gx+1)*w/4, gy*h/4, (gy+1)*h/4
			n, c := 0, 0
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					n++
					if changed[y*w+x] {
						c++
					}
				}
			}
			if n > 0 {
				res.Grid[gy][gx] = float64(c) / float64(n)
			}
		}
	}
	res.SilhouetteIoU = maskIoU(foreground(ref), foreground(cand))
	res.Regions = findRegions(changed, deltas, w, h, opt)

	// Diff picture.
	diff := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			i := cand.PixOffset(x, y)
			if changed[y*w+x] {
				diff.SetRGBA(x, y, color.RGBA{R: 230, G: 40, B: 40, A: 255})
				continue
			}
			f := func(v uint8) uint8 { return uint8(190 + int(v)/4) }
			diff.SetRGBA(x, y, color.RGBA{R: f(cand.Pix[i]), G: f(cand.Pix[i+1]), B: f(cand.Pix[i+2]), A: 255})
		}
	}
	for _, r := range res.Regions {
		outline(diff, image.Rect(r.X0, r.Y0, r.X1, r.Y1), color.RGBA{R: 240, G: 190, B: 0, A: 255})
	}
	res.Diff = diff
	return res
}

func outline(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	r = r.Intersect(img.Bounds())
	for x := r.Min.X; x < r.Max.X; x++ {
		img.SetRGBA(x, r.Min.Y, c)
		img.SetRGBA(x, r.Max.Y-1, c)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		img.SetRGBA(r.Min.X, y, c)
		img.SetRGBA(r.Max.X-1, y, c)
	}
}

func findRegions(changed []bool, deltas []float64, w, h int, opt DiffOptions) []Region {
	b := opt.Block
	bw, bh := (w+b-1)/b, (h+b-1)/b
	flag := make([]bool, bw*bh)
	count := make([]int, bw*bh)
	for by := range bh {
		for bx := range bw {
			n, c := 0, 0
			for y := by * b; y < min((by+1)*b, h); y++ {
				for x := bx * b; x < min((bx+1)*b, w); x++ {
					n++
					if changed[y*w+x] {
						c++
					}
				}
			}
			count[by*bw+bx] = c
			flag[by*bw+bx] = n > 0 && float64(c)/float64(n) >= opt.MinBlockRatio
		}
	}
	seen := make([]bool, len(flag))
	var regions []Region
	for start := range flag {
		if !flag[start] || seen[start] {
			continue
		}
		seen[start] = true
		stack := []int{start}
		x0, y0, x1, y1 := w, h, 0, 0
		pixels := 0
		var dsum float64
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			bx, by := cur%bw, cur/bw
			x0, y0 = min(x0, bx*b), min(y0, by*b)
			x1, y1 = max(x1, min((bx+1)*b, w)), max(y1, min((by+1)*b, h))
			pixels += count[cur]
			for y := by * b; y < min((by+1)*b, h); y++ {
				for x := bx * b; x < min((bx+1)*b, w); x++ {
					dsum += deltas[y*w+x]
				}
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := bx+dx, by+dy
					if nx < 0 || ny < 0 || nx >= bw || ny >= bh {
						continue
					}
					ni := ny*bw + nx
					if flag[ni] && !seen[ni] {
						seen[ni] = true
						stack = append(stack, ni)
					}
				}
			}
		}
		r := Region{X0: x0, Y0: y0, X1: x1, Y1: y1, Share: float64(pixels) / float64(w*h)}
		if pixels > 0 {
			r.MeanDeltaE = dsum / float64(pixels)
		}
		r.Where = describeWhere(float64(x0+x1)/2/float64(w), float64(y0+y1)/2/float64(h))
		regions = append(regions, r)
	}
	sort.SliceStable(regions, func(i, j int) bool { return regions[i].Share > regions[j].Share })
	if len(regions) > 8 {
		regions = regions[:8]
	}
	return regions
}

func describeWhere(cx, cy float64) string {
	row := "middle"
	switch {
	case cy < 1.0/3:
		row = "upper"
	case cy > 2.0/3:
		row = "lower"
	}
	col := "centre"
	switch {
	case cx < 1.0/3:
		col = "left"
	case cx > 2.0/3:
		col = "right"
	}
	switch {
	case row == "middle" && col == "centre":
		return "centre"
	case row == "middle":
		return col
	case col == "centre":
		return row + " centre"
	}
	return row + " " + col
}

// Describe renders the comparison for a report.
func (d DiffResult) Describe() string {
	s := fmt.Sprintf("%.2f%% of pixels changed (mean colour difference %.2f, silhouette overlap %.1f%%)", d.ChangedRatio*100, d.MeanDeltaE, d.SilhouetteIoU*100)
	for i, r := range d.Regions {
		if i == 3 {
			s += fmt.Sprintf("; %d more regions", len(d.Regions)-3)
			break
		}
		s += fmt.Sprintf("; %s at (%d,%d)-(%d,%d) covering %.2f%%", r.Where, r.X0, r.Y0, r.X1, r.Y1, r.Share*100)
	}
	return s
}

// mask is a boolean foreground picture.
type mask struct {
	w, h int
	on   []bool
}

// foreground separates the subject from a plain background: transparent
// pixels when the image has alpha, otherwise pixels unlike the top-left
// corner colour.
func foreground(img image.Image) mask {
	b := img.Bounds()
	m := mask{w: b.Dx(), h: b.Dy(), on: make([]bool, b.Dx()*b.Dy())}
	if m.w == 0 || m.h == 0 {
		return m
	}
	hasAlpha := false
	for y := b.Min.Y; y < b.Max.Y && !hasAlpha; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a < 0xffff {
				hasAlpha = true
				break
			}
		}
	}
	var br, bg, bb uint32
	if !hasAlpha {
		br, bg, bb, _ = img.At(b.Min.X, b.Min.Y).RGBA()
	}
	for y := range m.h {
		for x := range m.w {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if hasAlpha {
				m.on[y*m.w+x] = a > 0x1000
				continue
			}
			m.on[y*m.w+x] = absDiff(r, br) > 0x0c00 || absDiff(g, bg) > 0x0c00 || absDiff(bl, bb) > 0x0c00
		}
	}
	return m
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

func maskIoU(a, b mask) float64 {
	if a.w != b.w || a.h != b.h {
		return -1
	}
	inter, union := 0, 0
	for i := range a.on {
		if a.on[i] && b.on[i] {
			inter++
		}
		if a.on[i] || b.on[i] {
			union++
		}
	}
	if union == 0 {
		return -1
	}
	return float64(inter) / float64(union)
}

// bounds returns the tight box of the foreground.
func (m mask) bounds() (image.Rectangle, bool) {
	x0, y0, x1, y1 := m.w, m.h, -1, -1
	for y := range m.h {
		for x := range m.w {
			if m.on[y*m.w+x] {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			}
		}
	}
	if x1 < 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(x0, y0, x1+1, y1+1), true
}

// SilhouetteMatch compares the shapes of two pictures independent of where
// and how large the subject sits: both foregrounds are cropped to their
// bounds and compared as shapes, and the aspect ratios are compared
// separately. ok is false when either picture has no foreground.
func SilhouetteMatch(a, b image.Image) (iou, aspectDiff float64, ok bool) {
	ma, mb := foreground(a), foreground(b)
	ra, oka := ma.bounds()
	rb, okb := mb.bounds()
	if !oka || !okb {
		return 0, 0, false
	}
	const n = 128
	sample := func(m mask, r image.Rectangle, x, y int) bool {
		sx := r.Min.X + (x*r.Dx()+r.Dx()/2)/n
		sy := r.Min.Y + (y*r.Dy()+r.Dy()/2)/n
		return m.on[min(sy, r.Max.Y-1)*m.w+min(sx, r.Max.X-1)]
	}
	inter, union := 0, 0
	for y := range n {
		for x := range n {
			pa, pb := sample(ma, ra, x, y), sample(mb, rb, x, y)
			if pa && pb {
				inter++
			}
			if pa || pb {
				union++
			}
		}
	}
	ar := float64(ra.Dx()) / float64(ra.Dy())
	br := float64(rb.Dx()) / float64(rb.Dy())
	return float64(inter) / float64(max(union, 1)), math.Abs(ar-br) / math.Max(ar, br), true
}
