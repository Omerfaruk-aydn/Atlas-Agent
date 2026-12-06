package designsync

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
)

// CompareImages performs a perceptual (CIEDE2000) diff between baseline and
// actual PNG/JPEG images with optional anti-aliasing tolerance, per-region
// reporting, and a highlighted diff PNG.
func CompareImages(baselineBytes, actualBytes []byte, tol DiffTolerance) (*DiffResult, error) {
	tol = tol.Normalize()
	baseImg, _, err := image.Decode(bytes.NewReader(baselineBytes))
	if err != nil {
		return nil, fmt.Errorf("decode baseline image: %w", err)
	}
	actImg, _, err := image.Decode(bytes.NewReader(actualBytes))
	if err != nil {
		return nil, fmt.Errorf("decode actual image: %w", err)
	}
	return CompareDecodedImages(baseImg, actImg, tol)
}

// CompareDecodedImages runs the perceptual diff on already-decoded images.
func CompareDecodedImages(baseImg, actImg image.Image, tol DiffTolerance) (*DiffResult, error) {
	tol = tol.Normalize()
	base := toNRGBA(baseImg)
	act := toNRGBA(actImg)

	bw, bh := base.Bounds().Dx(), base.Bounds().Dy()
	aw, ah := act.Bounds().Dx(), act.Bounds().Dy()
	w := max(bw, aw)
	h := max(bh, ah)
	if w == 0 || h == 0 {
		return nil, fmt.Errorf("cannot diff empty image (%dx%d)", w, h)
	}

	// Pad mismatched dimensions onto a common canvas so dimension drift is
	// clearly surfaced as diff pixels in the overhang regions.
	if bw != w || bh != h {
		base = padNRGBA(base, w, h)
	}
	if aw != w || ah != h {
		act = padNRGBA(act, w, h)
	}

	diffImg := image.NewNRGBA(image.Rect(0, 0, w, h))
	grid := tol.RegionGrid
	if grid < 1 {
		grid = 1
	}
	regions := make([]DiffRegion, grid*grid)
	for gy := 0; gy < grid; gy++ {
		y0 := gy * h / grid
		y1 := (gy + 1) * h / grid
		for gx := 0; gx < grid; gx++ {
			x0 := gx * w / grid
			x1 := (gx + 1) * w / grid
			regions[gy*grid+gx] = DiffRegion{
				Name:        fmt.Sprintf("r%d-c%d", gy, gx),
				X:           x0,
				Y:           y0,
				Width:       x1 - x0,
				Height:      y1 - y0,
				TotalPixels: (x1 - x0) * (y1 - y0),
				Passed:      true,
			}
		}
	}

	totalPixels := w * h
	var (
		diffPixels int
		aaIgnored  int
		maxDeltaE  float64
		sumDeltaE  float64
	)

	for y := 0; y < h; y++ {
		gy := y * grid / h
		if gy >= grid {
			gy = grid - 1
		}
		for x := 0; x < w; x++ {
			gx := x * grid / w
			if gx >= grid {
				gx = grid - 1
			}
			c1 := pixelAt(base, x, y)
			c2 := pixelAt(act, x, y)

			if c1 == c2 {
				diffImg.SetNRGBA(x, y, dimPixel(c1))
				continue
			}

			de := colorDeltaE2000(c1, c2)
			sumDeltaE += de
			if de <= tol.PixelDeltaE {
				diffImg.SetNRGBA(x, y, dimPixel(c1))
				continue
			}

			if tol.IgnoreAntiAliasing && (isAntiAliased(base, act, x, y) || isAntiAliased(act, base, x, y)) {
				aaIgnored++
				diffImg.SetNRGBA(x, y, color.NRGBA{R: 250, G: 204, B: 21, A: 255})
				continue
			}

			diffPixels++
			if de > maxDeltaE {
				maxDeltaE = de
			}
			reg := &regions[gy*grid+gx]
			reg.DiffPixels++
			if de > reg.MaxDeltaE {
				reg.MaxDeltaE = de
			}
			diffImg.SetNRGBA(x, y, color.NRGBA{R: 239, G: 68, B: 68, A: 255})
		}
	}

	diffPct := 100.0 * float64(diffPixels) / float64(totalPixels)
	meanDE := sumDeltaE / float64(totalPixels)
	passed := diffPct <= tol.MaxDiffPercent

	for i := range regions {
		r := &regions[i]
		if r.TotalPixels > 0 {
			r.DiffPercent = round2(100.0 * float64(r.DiffPixels) / float64(r.TotalPixels))
		}
		r.MaxDeltaE = round2(r.MaxDeltaE)
		if tol.MaxRegionDiffPercent > 0 && r.DiffPercent > tol.MaxRegionDiffPercent {
			r.Passed = false
			passed = false
			drawRectOutline(diffImg, r.X, r.Y, r.Width, r.Height, color.NRGBA{R: 220, G: 38, B: 38, A: 255})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, diffImg); err != nil {
		return nil, fmt.Errorf("encode diff png: %w", err)
	}

	return &DiffResult{
		Passed:          passed,
		Width:           w,
		Height:          h,
		TotalPixels:     totalPixels,
		DiffPixels:      diffPixels,
		AAPixelsIgnored: aaIgnored,
		DiffPercent:     round2(diffPct),
		MaxDeltaE:       round2(maxDeltaE),
		MeanDeltaE:      round2(meanDE),
		Regions:         regions,
		DiffPNG:         buf.Bytes(),
	}, nil
}

// isAntiAliased implements Vysniauskas (2009) anti-aliased pixel detection:
// a pixel is anti-aliased when it sits on a high-contrast edge (having both
// darker and lighter neighbors in its 3x3 window, not part of a flat interior)
// and its darkest or brightest neighbor belongs to a uniform region in both images.
func isAntiAliased(img1, img2 *image.NRGBA, x, y int) bool {
	b := img1.Bounds()
	x0, y0 := max(x-1, 0), max(y-1, 0)
	x1, y1 := min(x+1, b.Dx()-1), min(y+1, b.Dy()-1)

	center := pixelAt(img1, x, y)
	centerY := luminanceY(center)

	zeroes := 0
	var minDelta, maxDelta float64
	minX, minY := x, y
	maxX, maxY := x, y

	for ny := y0; ny <= y1; ny++ {
		for nx := x0; nx <= x1; nx++ {
			if nx == x && ny == y {
				continue
			}
			nc := pixelAt(img1, nx, ny)
			delta := luminanceY(nc) - centerY
			if math.Abs(delta) < 1e-4 && nc == center {
				zeroes++
				if zeroes > 2 {
					return false
				}
			} else if delta < minDelta {
				minDelta = delta
				minX, minY = nx, ny
			} else if delta > maxDelta {
				maxDelta = delta
				maxX, maxY = nx, ny
			}
		}
	}

	// Must have both darker and lighter neighbors to be a blended edge pixel.
	if minDelta == 0 || maxDelta == 0 {
		return false
	}

	// If either the darkest or brightest neighbor has >= 3 identical siblings
	// in both images, this pixel is an anti-aliased transition on a real edge.
	return (hasManySiblings(img1, minX, minY) && hasManySiblings(img2, minX, minY)) ||
		(hasManySiblings(img1, maxX, maxY) && hasManySiblings(img2, maxX, maxY))
}

func hasManySiblings(img *image.NRGBA, x, y int) bool {
	b := img.Bounds()
	x0, y0 := max(x-1, 0), max(y-1, 0)
	x1, y1 := min(x+1, b.Dx()-1), min(y+1, b.Dy()-1)
	center := pixelAt(img, x, y)
	zeroes := 0
	for ny := y0; ny <= y1; ny++ {
		for nx := x0; nx <= x1; nx++ {
			if nx == x && ny == y {
				continue
			}
			if pixelAt(img, nx, ny) == center {
				zeroes++
				if zeroes > 2 {
					return true
				}
			}
		}
	}
	return false
}

func luminanceY(c color.NRGBA) float64 {
	return 0.29889531*float64(c.R) + 0.58662247*float64(c.G) + 0.11448223*float64(c.B)
}

func pixelAt(img *image.NRGBA, x, y int) color.NRGBA {
	off := y*img.Stride + x*4
	return color.NRGBA{
		R: img.Pix[off],
		G: img.Pix[off+1],
		B: img.Pix[off+2],
		A: img.Pix[off+3],
	}
}

func dimPixel(c color.NRGBA) color.NRGBA {
	y := uint8(luminanceY(c)*0.25 + 24)
	return color.NRGBA{R: y, G: y, B: y, A: 255}
}

func drawRectOutline(img *image.NRGBA, x, y, w, h int, c color.NRGBA) {
	if w <= 0 || h <= 0 {
		return
	}
	b := img.Bounds()
	x1 := min(x+w-1, b.Dx()-1)
	y1 := min(y+h-1, b.Dy()-1)
	for px := max(x, 0); px <= x1; px++ {
		img.SetNRGBA(px, max(y, 0), c)
		img.SetNRGBA(px, y1, c)
	}
	for py := max(y, 0); py <= y1; py++ {
		img.SetNRGBA(max(x, 0), py, c)
		img.SetNRGBA(x1, py, c)
	}
}

func toNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

func padNRGBA(src *image.NRGBA, w, h int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	for y := 0; y < b.Dy(); y++ {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+b.Dx()*4], src.Pix[y*src.Stride:y*src.Stride+b.Dx()*4])
	}
	return dst
}

// colorDeltaE2000 computes standard CIEDE2000 perceptual color difference
// (in 0..100+ Lab units, where ~2.3 is a Just Noticeable Difference),
// alpha-compositing transparent pixels over white.
func colorDeltaE2000(c1, c2 color.NRGBA) float64 {
	l1, a1, b1 := nrgbaToLab(c1)
	l2, a2, b2 := nrgbaToLab(c2)
	return ciede2000(l1, a1, b1, l2, a2, b2)
}

func nrgbaToLab(c color.NRGBA) (float64, float64, float64) {
	a := float64(c.A) / 255.0
	// Blend over white for consistent opaque Lab conversion.
	r := srgbToLinear((float64(c.R)*a + 255.0*(1-a)) / 255.0)
	g := srgbToLinear((float64(c.G)*a + 255.0*(1-a)) / 255.0)
	b := srgbToLinear((float64(c.B)*a + 255.0*(1-a)) / 255.0)

	// sRGB to XYZ (D65).
	x := (0.4124564*r + 0.3575761*g + 0.1804375*b) / 0.95047
	y := 0.2126729*r + 0.7151522*g + 0.0721750*b
	z := (0.0193339*r + 0.1191920*g + 0.9503041*b) / 1.08883

	fx, fy, fz := labF(x), labF(y), labF(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func srgbToLinear(u float64) float64 {
	if u <= 0.04045 {
		return u / 12.92
	}
	return math.Pow((u+0.055)/1.055, 2.4)
}

func labF(t float64) float64 {
	const d = 6.0 / 29.0
	if t > d*d*d {
		return math.Cbrt(t)
	}
	return t/(3*d*d) + 4.0/29.0
}

func ciede2000(l1, a1, b1, l2, a2, b2 float64) float64 {
	c1 := math.Hypot(a1, b1)
	c2 := math.Hypot(a2, b2)
	cBar := (c1 + c2) / 2.0
	cBar7 := math.Pow(cBar, 7)
	g := 0.5 * (1 - math.Sqrt(cBar7/(cBar7+math.Pow(25, 7))))

	a1p := (1 + g) * a1
	a2p := (1 + g) * a2
	c1p := math.Hypot(a1p, b1)
	c2p := math.Hypot(a2p, b2)

	h1p := hueAngleDeg(b1, a1p)
	h2p := hueAngleDeg(b2, a2p)

	dLp := l2 - l1
	dCp := c2p - c1p

	var dhp float64
	if c1p*c2p != 0 {
		diff := h2p - h1p
		switch {
		case math.Abs(diff) <= 180:
			dhp = diff
		case diff > 180:
			dhp = diff - 360
		default:
			dhp = diff + 360
		}
	}
	dHp := 2 * math.Sqrt(c1p*c2p) * math.Sin(degToRad(dhp/2))

	lBarP := (l1 + l2) / 2.0
	cBarP := (c1p + c2p) / 2.0

	var hBarP float64
	if c1p*c2p == 0 {
		hBarP = h1p + h2p
	} else if math.Abs(h1p-h2p) <= 180 {
		hBarP = (h1p + h2p) / 2.0
	} else if h1p+h2p < 360 {
		hBarP = (h1p + h2p + 360) / 2.0
	} else {
		hBarP = (h1p + h2p - 360) / 2.0
	}

	t := 1 -
		0.17*math.Cos(degToRad(hBarP-30)) +
		0.24*math.Cos(degToRad(2*hBarP)) +
		0.32*math.Cos(degToRad(3*hBarP+6)) -
		0.20*math.Cos(degToRad(4*hBarP-63))

	dThetaTerm := (hBarP - 275) / 25
	dTheta := 30 * math.Exp(-(dThetaTerm * dThetaTerm))
	cBarP7 := math.Pow(cBarP, 7)
	rC := 2 * math.Sqrt(cBarP7/(cBarP7+math.Pow(25, 7)))
	lDiff := lBarP - 50
	lTerm := lDiff * lDiff
	sL := 1 + (0.015*lTerm)/math.Sqrt(20+lTerm)
	sC := 1 + 0.045*cBarP
	sH := 1 + 0.015*cBarP*t
	rT := -math.Sin(degToRad(2*dTheta)) * rC

	termL := dLp / sL
	termC := dCp / sC
	termH := dHp / sH
	return math.Sqrt(termL*termL + termC*termC + termH*termH + rT*termC*termH)
}

func hueAngleDeg(b, ap float64) float64 {
	if b == 0 && ap == 0 {
		return 0
	}
	deg := math.Atan2(b, ap) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	return deg
}

func degToRad(d float64) float64 { return d * math.Pi / 180 }

func round2(v float64) float64 { return math.Round(v*100) / 100 }
