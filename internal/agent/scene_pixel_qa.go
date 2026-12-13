package agent

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"
)

const sceneThumbSize = 16

type sceneFrameMetrics struct {
	meanLuma   float64
	lumaStd    float64
	blackRatio float64
	whiteRatio float64
	edgeEnergy float64
	thumb      [sceneThumbSize * sceneThumbSize]uint8
}

type sceneShotMetric struct {
	seq     int
	metrics sceneFrameMetrics
}

// analyzeSceneImage decodes a PNG or JPEG screenshot (raw bytes or base64,
// optionally prefixed with a data: URL header) and computes luminance,
// clipping ratios, and a 16x16 perceptual thumbnail. Returns (_, false) for
// non-image or synthetic test placeholders.
func analyzeSceneImage(mediaType, rawOrBase64 string) (sceneFrameMetrics, bool) {
	if !strings.HasPrefix(strings.ToLower(mediaType), "image/") || len(rawOrBase64) < 32 {
		return sceneFrameMetrics{}, false
	}
	payload := rawOrBase64
	if comma := strings.Index(payload, ","); strings.HasPrefix(payload, "data:") && comma > 0 {
		payload = payload[comma+1:]
	}
	imgBytes, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		imgBytes = []byte(rawOrBase64)
	}
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return sceneFrameMetrics{}, false
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return sceneFrameMetrics{}, false
	}

	var m sceneFrameMetrics
	var sum, sum2 float64
	var blackCount, whiteCount, count int

	for ty := range sceneThumbSize {
		y0 := b.Min.Y + (ty*h)/sceneThumbSize
		y1 := b.Min.Y + ((ty+1)*h)/sceneThumbSize
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y1 > b.Max.Y {
			y1 = b.Max.Y
		}
		for tx := range sceneThumbSize {
			x0 := b.Min.X + (tx*w)/sceneThumbSize
			x1 := b.Min.X + ((tx+1)*w)/sceneThumbSize
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if x1 > b.Max.X {
				x1 = b.Max.X
			}
			// Sample a tile-varying point within the tile instead of its
			// top-left corner. A fixed stride aliases periodic input (a 1px
			// checker, scan lines) to one constant, which then reads as a
			// flat frame; shifting the phase per tile preserves that detail.
			tileW, tileH := max(1, x1-x0), max(1, y1-y0)
			sx := x0 + (tx+ty)%tileW
			sy := y0 + (tx+2*ty)%tileH
			if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			if sy >= b.Max.Y {
				sy = b.Max.Y - 1
			}
			r, g, bl, _ := img.At(sx, sy).RGBA()
			lum := 0.2126*float64(r>>8) + 0.7152*float64(g>>8) + 0.0722*float64(bl>>8)
			m.thumb[ty*sceneThumbSize+tx] = uint8(math.Round(lum))
			sum += lum
			sum2 += lum * lum
			if lum < 12 {
				blackCount++
			}
			if lum > 245 {
				whiteCount++
			}
			count++
		}
	}

	if count == 0 {
		return sceneFrameMetrics{}, false
	}
	n := float64(count)
	m.meanLuma = sum / n
	variance := max(0.0, sum2/n-m.meanLuma*m.meanLuma)
	m.lumaStd = math.Sqrt(variance)
	m.blackRatio = float64(blackCount) / n
	m.whiteRatio = float64(whiteCount) / n

	var edgeSum float64
	var edgePairs int
	for y := range sceneThumbSize {
		for x := range sceneThumbSize {
			cur := int(m.thumb[y*sceneThumbSize+x])
			if x+1 < sceneThumbSize {
				d := cur - int(m.thumb[y*sceneThumbSize+x+1])
				if d < 0 {
					d = -d
				}
				edgeSum += float64(d)
				edgePairs++
			}
			if y+1 < sceneThumbSize {
				d := cur - int(m.thumb[(y+1)*sceneThumbSize+x])
				if d < 0 {
					d = -d
				}
				edgeSum += float64(d)
				edgePairs++
			}
		}
	}
	if edgePairs > 0 {
		m.edgeEnergy = edgeSum / float64(edgePairs)
	}
	return m, true
}

func (m sceneFrameMetrics) qualityScore() float64 {
	// Exposure balance peaks around mid-tone (128), penalized for heavy clipping.
	exposureScore := max(0.0, 40.0-math.Abs(m.meanLuma-125.0)*0.32)
	clipPenalty := (m.blackRatio + m.whiteRatio) * 45.0
	contrastScore := min(35.0, m.lumaStd*0.65)
	detailScore := min(25.0, m.edgeEnergy*0.85)
	return max(0.0, min(100.0, exposureScore+contrastScore+detailScore-clipPenalty))
}

func comparePolishDelta(before, after sceneFrameMetrics) (improved bool, summary string) {
	bScore := before.qualityScore()
	aScore := after.qualityScore()
	delta := aScore - bScore
	improved = delta >= -1.0 && after.defectReason() == ""
	status := "improved"
	if !improved {
		status = "regressed"
	}
	summary = fmt.Sprintf("visual polish %s (score %.1f -> %.1f, delta %+.1f; lumaStd %.1f->%.1f, edge %.1f->%.1f)",
		status, bScore, aScore, delta, before.lumaStd, after.lumaStd, before.edgeEnergy, after.edgeEnergy)
	return improved, summary
}

func (m sceneFrameMetrics) defectReason() string {
	switch {
	case m.blackRatio >= 0.92:
		return fmt.Sprintf("frame is %.0f%% crushed black (mean luma %.1f) — check lighting/PMREM environment, camera position, or WebGL render loop", m.blackRatio*100, m.meanLuma)
	case m.whiteRatio >= 0.92:
		return fmt.Sprintf("frame is %.0f%% blown-out white (mean luma %.1f) — check exposure, tone mapping, or bloom threshold", m.whiteRatio*100, m.meanLuma)
	case m.lumaStd < 2.5:
		return fmt.Sprintf("frame is flat/blank (luma std %.2f, mean %.1f) — scene geometry may be outside camera frustum or invisible", m.lumaStd, m.meanLuma)
	default:
		return ""
	}
}

func framesLookDistinct(a, b sceneFrameMetrics) bool {
	var totalDiff int
	for i := range a.thumb {
		d := int(a.thumb[i]) - int(b.thumb[i])
		if d < 0 {
			d = -d
		}
		totalDiff += d
	}
	meanDiff := float64(totalDiff) / float64(len(a.thumb))
	return meanDiff >= 2.0
}
