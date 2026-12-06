package verify3d

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// View is a canonical orthographic camera in Z-up world space: the model
// stands on z = 0, x is width, y is depth and the front faces -y.
type View struct {
	Name    string
	Forward Vec3 // Direction the camera looks.
	Up      Vec3 // Hint for the screen's up direction.
}

var canonicalViews = []View{
	{"front", Vec3{0, 1, 0}, Vec3{0, 0, 1}},
	{"back", Vec3{0, -1, 0}, Vec3{0, 0, 1}},
	{"side", Vec3{-1, 0, 0}, Vec3{0, 0, 1}}, // Seen from +x, the right side.
	{"left", Vec3{1, 0, 0}, Vec3{0, 0, 1}},
	{"top", Vec3{0, 0, -1}, Vec3{0, 1, 0}},
	{"bottom", Vec3{0, 0, 1}, Vec3{0, 1, 0}},
	{"iso", isoForward(45, 35.264), Vec3{0, 0, 1}},
	{"iso_back", isoForward(225, 35.264), Vec3{0, 0, 1}},
}

// DefaultViews are rendered when the spec names none.
var DefaultViews = []string{"front", "side", "top", "iso"}

func isoForward(azDeg, elDeg float64) Vec3 {
	az, el := azDeg*math.Pi/180, elDeg*math.Pi/180
	// The camera sits at (sin az, -cos az) * cos el, above the model.
	eye := Vec3{math.Sin(az) * math.Cos(el), -math.Cos(az) * math.Cos(el), math.Sin(el)}
	return eye.Scale(-1).Norm()
}

// ViewNames lists the canonical view names.
func ViewNames() []string {
	out := make([]string, len(canonicalViews))
	for i, v := range canonicalViews {
		out[i] = v.Name
	}
	return out
}

func viewByName(name string) (View, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, v := range canonicalViews {
		if v.Name == name {
			return v, true
		}
	}
	return View{}, false
}

// ViewByName looks up a canonical view.
func ViewByName(name string) (View, bool) { return viewByName(name) }

func (v View) basis() (right, up, forward Vec3) {
	forward = v.Forward.Norm()
	right = forward.Cross(v.Up).Norm()
	up = right.Cross(forward).Norm()
	return right, up, forward
}

// Frame fixes the camera framing: the world point at the picture centre and
// the radius that fits the picture. Rendering a changed model with the frame
// of its accepted baseline keeps growth and shrinkage visible instead of
// being normalized away.
type Frame struct {
	Center Vec3    `json:"center"`
	Radius float64 `json:"radius"`
}

// FrameOf frames the mesh's bounding sphere.
func FrameOf(m *Mesh) Frame {
	lo, hi, ok := m.Bounds()
	if !ok {
		return Frame{Radius: 1}
	}
	c := lo.Add(hi).Scale(0.5)
	return Frame{Center: c, Radius: math.Max(hi.Sub(lo).Len()/2, 1e-9)}
}

// RenderOptions controls the rasterizer.
type RenderOptions struct {
	// Size is the width and height of the picture (default 512).
	Size int
	// Samples is the supersampling factor per axis (default 2).
	Samples int
}

// Background is the colour behind the model.
var Background = color.RGBA{R: 245, G: 245, B: 245, A: 255}

var (
	frontColor = [3]float64{170, 185, 205}
	// Back faces are painted magenta: seeing one from outside means the
	// face is flipped, or the surface is open and the inside is visible.
	backColor = [3]float64{225, 70, 150}
	keyLight  = Vec3{-0.5, -0.6, 0.62}.Norm()
)

// Render draws the mesh from v with a z-buffered, flat-shaded orthographic
// rasterizer. The result is deterministic for the same inputs.
func Render(m *Mesh, v View, f Frame, opt RenderOptions) *image.RGBA {
	size := opt.Size
	if size <= 0 {
		size = 512
	}
	ss := opt.Samples
	if ss <= 0 {
		ss = 2
	}
	w := size * ss
	right, up, forward := v.basis()
	scale := float64(w) / 2 * 0.9 / math.Max(f.Radius, 1e-12)
	depth := make([]float32, w*w)
	for i := range depth {
		depth[i] = float32(math.Inf(1))
	}
	pix := make([]float32, w*w*3)
	bg := [3]float32{float32(Background.R), float32(Background.G), float32(Background.B)}
	for i := 0; i < w*w; i++ {
		copy(pix[i*3:], bg[:])
	}
	type sv struct{ x, y, z float64 }
	proj := make([]sv, len(m.Vertices))
	for i, p := range m.Vertices {
		q := p.Sub(f.Center)
		proj[i] = sv{float64(w)/2 + q.Dot(right)*scale, float64(w)/2 - q.Dot(up)*scale, q.Dot(forward)}
	}
	for _, t := range m.Tris {
		a, b, c := proj[t.V[0]], proj[t.V[1]], proj[t.V[2]]
		if !finite3(a.x, a.y, a.z) || !finite3(b.x, b.y, b.z) || !finite3(c.x, c.y, c.z) {
			continue
		}
		p0, p1, p2 := m.Vertices[t.V[0]], m.Vertices[t.V[1]], m.Vertices[t.V[2]]
		n := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
		if n == (Vec3{}) {
			continue
		}
		base := frontColor
		if n.Dot(forward) > 0 {
			n = n.Scale(-1)
			base = backColor
		}
		light := 0.22 + 0.5*math.Max(0, n.Dot(forward.Scale(-1))) + 0.35*math.Max(0, n.Dot(keyLight))
		light = math.Min(light, 1.05)
		col := [3]float32{float32(base[0] * light), float32(base[1] * light), float32(base[2] * light)}
		area := (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
		if math.Abs(area) < 1e-9 {
			continue
		}
		minX := max(int(math.Floor(math.Min(a.x, math.Min(b.x, c.x)))), 0)
		maxX := min(int(math.Ceil(math.Max(a.x, math.Max(b.x, c.x)))), w-1)
		minY := max(int(math.Floor(math.Min(a.y, math.Min(b.y, c.y)))), 0)
		maxY := min(int(math.Ceil(math.Max(a.y, math.Max(b.y, c.y)))), w-1)
		for y := minY; y <= maxY; y++ {
			py := float64(y) + 0.5
			for x := minX; x <= maxX; x++ {
				px := float64(x) + 0.5
				w0 := ((b.x-px)*(c.y-py) - (b.y-py)*(c.x-px)) / area
				w1 := ((c.x-px)*(a.y-py) - (c.y-py)*(a.x-px)) / area
				w2 := 1 - w0 - w1
				const e = -1e-9
				if w0 < e || w1 < e || w2 < e {
					continue
				}
				z := float32(w0*a.z + w1*b.z + w2*c.z)
				i := y*w + x
				if z < depth[i] {
					depth[i] = z
					copy(pix[i*3:], col[:])
				}
			}
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	inv := 1 / float32(ss*ss)
	for y := range size {
		for x := range size {
			var r, g, b float32
			for sy := range ss {
				for sx := range ss {
					i := ((y*ss+sy)*w + x*ss + sx) * 3
					r += pix[i]
					g += pix[i+1]
					b += pix[i+2]
				}
			}
			o := out.PixOffset(x, y)
			out.Pix[o] = uint8(math.Round(float64(r * inv)))
			out.Pix[o+1] = uint8(math.Round(float64(g * inv)))
			out.Pix[o+2] = uint8(math.Round(float64(b * inv)))
			out.Pix[o+3] = 255
		}
	}
	return out
}

func finite3(a, b, c float64) bool {
	return !math.IsNaN(a+b+c) && !math.IsInf(a+b+c, 0)
}

// Labelled is one picture of a contact sheet.
type Labelled struct {
	Label string
	Image image.Image
}

// Sheet tiles labelled pictures into a grid with the label above each, so a
// reader can tell the views apart in one image.
func Sheet(items []Labelled) *image.RGBA {
	if len(items) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	cols := 2
	if len(items) == 1 {
		cols = 1
	} else if len(items) >= 5 {
		cols = 3
	}
	rows := (len(items) + cols - 1) / cols
	cw, ch := 0, 0
	for _, it := range items {
		b := it.Image.Bounds()
		cw, ch = max(cw, b.Dx()), max(ch, b.Dy())
	}
	const strip, gap = 18, 4
	out := image.NewRGBA(image.Rect(0, 0, cols*cw+(cols+1)*gap, rows*(ch+strip)+(rows+1)*gap))
	fill(out, out.Bounds(), color.RGBA{R: 255, G: 255, B: 255, A: 255})
	for i, it := range items {
		x0 := gap + (i%cols)*(cw+gap)
		y0 := gap + (i/cols)*(ch+strip+gap)
		fill(out, image.Rect(x0, y0, x0+cw, y0+strip), color.RGBA{R: 40, G: 44, B: 52, A: 255})
		d := &font.Drawer{Dst: out, Src: image.NewUniform(color.White), Face: basicfont.Face7x13, Dot: fixed.P(x0+6, y0+13)}
		d.DrawString(it.Label)
		b := it.Image.Bounds()
		for y := range b.Dy() {
			for x := range b.Dx() {
				out.Set(x0+x, y0+strip+y, it.Image.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	}
	return out
}

func fill(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

// EncodePNG encodes an image as PNG.
func EncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeImage decodes PNG, JPEG or GIF data.
func DecodeImage(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("not a PNG, JPEG or GIF image: %w", err)
	}
	return img, nil
}

// SortedViews returns the view names in canonical order, dropping duplicates.
func SortedViews(names []string) []string {
	rank := map[string]int{}
	for i, v := range canonicalViews {
		rank[v.Name] = i
	}
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if _, ok := rank[n]; ok && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i]] < rank[out[j]] })
	return out
}
