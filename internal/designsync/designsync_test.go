package designsync

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func makeTestDesign(t *testing.T, root, name string) (*design.Store, *design.Doc) {
	t.Helper()
	store := design.NewStore(root)
	doc := design.New("Hero Card")
	card := &design.Node{
		ID:     "card1",
		Type:   design.TypeFrame,
		Name:   "Hero Card",
		X:      0,
		Y:      0,
		Width:  400,
		Height: 240,
		Fills:  []design.Paint{{Type: "solid", Color: "#FFFFFF"}},
		Radius: &design.Radius{Corners: [4]float64{12, 12, 12, 12}},
		Layout: &design.Layout{Dir: "column", Gap: 16, Pad: design.Pad{24, 24, 24, 24}, Main: "start", Cross: "start"},
		Children: []*design.Node{
			{
				ID:     "title1",
				Type:   design.TypeText,
				Name:   "Title",
				X:      24,
				Y:      24,
				Width:  320,
				Height: 36,
				Text:   strPtr("Ship Faster"),
				Fills:  []design.Paint{{Type: "solid", Color: "#111827"}},
				Font:   &design.Font{Family: "Inter", Size: 28, Weight: 700},
			},
			{
				ID:     "cta1",
				Type:   design.TypeText,
				Name:   "CTA Label",
				X:      24,
				Y:      76,
				Width:  160,
				Height: 24,
				Text:   strPtr("Get Started"),
				Fills:  []design.Paint{{Type: "solid", Color: "#2563EB"}},
				Font:   &design.Font{Family: "Inter", Size: 16, Weight: 600},
			},
		},
	}
	doc.Pages[0].Children = []*design.Node{card}
	_, err := store.Save(name, doc, "", true)
	require.NoError(t, err)
	return store, doc
}

func TestMappingRoundTripAndUnsupportedFramework(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	_, doc := makeTestDesign(t, root, "hero")

	// Generate synced React TSX + CSS via GenerateSyncedCode.
	code, err := GenerateSyncedCode(doc, "card1", true)
	require.NoError(t, err)
	require.Contains(t, code.Markup, `data-atlas-id="card1"`)
	require.Contains(t, code.Markup, `data-atlas-id="title1"`)
	require.Contains(t, code.Markup, `data-atlas-id="cta1"`)

	tsxPath := filepath.Join(root, "src", "HeroCard.tsx")
	cssPath := filepath.Join(root, "src", "HeroCard.css")
	require.NoError(t, os.MkdirAll(filepath.Dir(tsxPath), 0o755))
	require.NoError(t, os.WriteFile(tsxPath, []byte(code.Markup), 0o644))
	require.NoError(t, os.WriteFile(cssPath, []byte(code.CSS), 0o644))

	engine := NewEngine(root)
	res, err := engine.Link(LinkOptions{
		DesignFile: "hero",
		Files:      []string{"src/HeroCard.tsx", "src/HeroCard.css"},
		AppURL:     "http://127.0.0.1:5173",
	})
	require.NoError(t, err)
	require.Equal(t, FrameworkReact, res.Framework)
	require.Equal(t, 3, res.MappedNodes)

	manifest, err := engine.LoadManifest("hero")
	require.NoError(t, err)
	require.Len(t, manifest.Entries, 3)

	// Unsupported framework (.vue) must be reported and never modified.
	vuePath := filepath.Join(root, "src", "App.vue")
	vueOrig := "<template><div>Hello</div></template>\n"
	require.NoError(t, os.WriteFile(vuePath, []byte(vueOrig), 0o644))

	unsupRes, err := engine.Link(LinkOptions{
		DesignFile: "hero",
		Files:      []string{"src/App.vue"},
	})
	require.ErrorIs(t, err, ErrUnsupportedFramework)
	require.NotNil(t, unsupRes)
	require.Len(t, unsupRes.UnsupportedFiles, 1)
	require.Equal(t, ".vue", unsupRes.UnsupportedFiles[0].Ext)

	gotVue, err := os.ReadFile(vuePath)
	require.NoError(t, err)
	require.Equal(t, vueOrig, string(gotVue))
}

func TestPatchMinimalityAndFormattingPreserved(t *testing.T) {
	t.Parallel()
	cssSrc := "/* Header comment */\n.hero-title {\n    /* keep this comment */\n    color: #111827;\n    font-size: 28px;\n    letter-spacing: 0.5px;\n}\n\n.unrelated {\n    display: grid;\n}\n"
	patched, changed, edits := PatchCSS(cssSrc, map[string]map[string]string{
		".hero-title": {
			"color":     "#2563eb",
			"font-size": "28.0px", // Equivalent after normalization -> no edit.
		},
	})
	require.Equal(t, 1, edits)
	require.Equal(t, []string{".hero-title:color"}, changed)
	require.Contains(t, patched, "/* Header comment */")
	require.Contains(t, patched, "/* keep this comment */")
	require.Contains(t, patched, "    color: #2563eb;")
	require.Contains(t, patched, "    font-size: 28px;")
	require.Contains(t, patched, ".unrelated {\n    display: grid;\n}")

	// TSX with arrow functions, TypeScript generics, and comments must remain intact.
	tsxSrc := `// Component header
export function Hero({ onClick }: { onClick: () => void }) {
  const items: Array<string> = [];
  return (
    <div data-atlas-id="card1" className="hero-card" onClick={() => onClick()}>
      {/* Title node */}
      <p data-atlas-id="title1" className="hero-title">{"Ship Faster"}</p>
    </div>
  );
}
`
	patchedTSX, changedTSX, tsxEdits := PatchMarkupText(tsxSrc, FrameworkReact, map[string]string{
		"title1": "Build Smarter",
	}, nil)
	require.Equal(t, 1, tsxEdits)
	require.Equal(t, []string{"title1:text"}, changedTSX)
	require.Contains(t, patchedTSX, `onClick={() => onClick()}`)
	require.Contains(t, patchedTSX, `const items: Array<string> = [];`)
	require.Contains(t, patchedTSX, `{/* Title node */}`)
	require.Contains(t, patchedTSX, `<p data-atlas-id="title1" className="hero-title">{"Build Smarter"}</p>`)
}

func TestTwoWaySyncAndConflictDetection(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, doc := makeTestDesign(t, root, "landing")

	htmlSrc := `<!doctype html>
<html>
<body>
  <div data-atlas-id="card1" class="hero-card-card1">
    <p data-atlas-id="title1" class="title-title1">Ship Faster</p>
    <p data-atlas-id="cta1" class="cta-label-cta1">Get Started</p>
  </div>
</body>
</html>
`
	cssSrc := `.hero-card-card1 {
  width: 400px;
  height: 240px;
  background: #ffffff;
  border-radius: 12px;
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 24px 24px 24px 24px;
}
.title-title1 {
  color: #111827;
  font-family: 'Inter', sans-serif;
  font-size: 28px;
  font-weight: 700;
}
.cta-label-cta1 {
  color: #2563eb;
  font-size: 16px;
  font-weight: 600;
}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(htmlSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "styles.css"), []byte(cssSrc), 0o644))

	engine := NewEngine(root)
	_, err := engine.Link(LinkOptions{
		DesignFile: "landing",
		Files:      []string{"index.html", "styles.css"},
	})
	require.NoError(t, err)

	// 1. Canvas -> Code push.
	doc, rev, err := store.Load("landing")
	require.NoError(t, err)
	titleNode := doc.Find("title1").Node
	titleNode.Text = strPtr("Launch Today")
	titleNode.Fills[0].Color = "#DC2626"
	titleNode.Font.Size = 32
	_, err = store.Save("landing", doc, rev, false)
	require.NoError(t, err)

	pushRes, err := engine.PushCanvas(PushOptions{DesignFile: "landing"})
	require.NoError(t, err)
	require.False(t, pushRes.NoOp)
	require.NotEmpty(t, pushRes.Patches)

	gotHTML, err := os.ReadFile(filepath.Join(root, "index.html"))
	require.NoError(t, err)
	require.Contains(t, string(gotHTML), ">Launch Today</p>")
	gotCSS, err := os.ReadFile(filepath.Join(root, "styles.css"))
	require.NoError(t, err)
	require.Contains(t, string(gotCSS), "color: #dc2626;")
	require.Contains(t, string(gotCSS), "font-size: 32px;")

	// 2. Uncommitted user edit causes conflict on subsequent canvas push.
	userEditedCSS := string(gotCSS)
	userEditedCSS = string(bytes.Replace([]byte(userEditedCSS), []byte("color: #dc2626;"), []byte("color: #059669;"), 1))
	require.NoError(t, os.WriteFile(filepath.Join(root, "styles.css"), []byte(userEditedCSS), 0o644))

	doc, rev, err = store.Load("landing")
	require.NoError(t, err)
	doc.Find("title1").Node.Fills[0].Color = "#7C3AED"
	_, err = store.Save("landing", doc, rev, false)
	require.NoError(t, err)

	conflictRes, err := engine.PushCanvas(PushOptions{DesignFile: "landing", Force: false})
	require.ErrorIs(t, err, ErrConflict)
	require.NotEmpty(t, conflictRes.Conflicts)
	// User's edit must NOT have been overwritten.
	afterConflictCSS, err := os.ReadFile(filepath.Join(root, "styles.css"))
	require.NoError(t, err)
	require.Contains(t, string(afterConflictCSS), "color: #059669;")

	// 3. Code -> Canvas pull reflects user's edit into design doc.
	pullRes, err := engine.PullCode(PullOptions{DesignFile: "landing"})
	require.NoError(t, err)
	require.Contains(t, pullRes.UpdatedNodes, "title1")

	docAfterPull, _, err := store.Load("landing")
	require.NoError(t, err)
	require.Equal(t, "#059669", docAfterPull.Find("title1").Node.Fills[0].Color)
}

func TestWatcherLoopPrevention(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	store, _ := makeTestDesign(t, root, "looptest")

	htmlSrc := `<div data-atlas-id="card1" class="card"><p data-atlas-id="title1" class="title">Ship Faster</p></div>` + "\n"
	cssSrc := ".title {\n  color: #111827;\n  font-size: 28px;\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(htmlSrc), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "styles.css"), []byte(cssSrc), 0o644))

	engine := NewEngine(root)
	_, err := engine.Link(LinkOptions{
		DesignFile: "looptest",
		Files:      []string{"index.html", "styles.css"},
	})
	require.NoError(t, err)

	w := NewWatcher(engine, "looptest", 50*time.Millisecond)

	// Initial poll is a no-op.
	ev, err := w.PollOnce()
	require.NoError(t, err)
	require.Empty(t, ev.Action)

	// Edit source code -> watcher pulls into canvas once, then next poll does NOT echo push.
	editedHTML := `<div data-atlas-id="card1" class="card"><p data-atlas-id="title1" class="title">Edited In Code</p></div>` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(editedHTML), 0o644))

	ev, err = w.PollOnce()
	require.NoError(t, err)
	require.Equal(t, "pull_code", ev.Action)
	require.Equal(t, OriginCode, ev.Origin)

	// Next poll must NOT echo a push_canvas!
	ev2, err := w.PollOnce()
	require.NoError(t, err)
	require.Empty(t, ev2.Action)

	// Verify design doc received the code edit.
	doc, rev, err := store.Load("looptest")
	require.NoError(t, err)
	require.Equal(t, "Edited In Code", doc.Find("title1").Node.TextValue())

	// Edit canvas -> watcher pushes to code once, then next poll does NOT echo pull.
	doc.Find("title1").Node.Text = strPtr("Edited On Canvas")
	_, err = store.Save("looptest", doc, rev, false)
	require.NoError(t, err)

	ev3, err := w.PollOnce()
	require.NoError(t, err)
	require.Equal(t, "push_canvas", ev3.Action)
	require.Equal(t, OriginCanvas, ev3.Origin)

	ev4, err := w.PollOnce()
	require.NoError(t, err)
	require.Empty(t, ev4.Action)

	gotHTML, err := os.ReadFile(filepath.Join(root, "index.html"))
	require.NoError(t, err)
	require.Contains(t, string(gotHTML), "Edited On Canvas")
}

func encodeSolidBoxPNG(t *testing.T, w, h int, bg, fg color.NRGBA, box image.Rectangle, aaEdge bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, bg)
		}
	}
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			img.SetNRGBA(x, y, fg)
		}
	}
	if aaEdge {
		// Add a 1px anti-aliased blend right along the vertical edges of the box.
		blend := color.NRGBA{
			R: uint8((int(bg.R) + int(fg.R)) / 2),
			G: uint8((int(bg.G) + int(fg.G)) / 2),
			B: uint8((int(bg.B) + int(fg.B)) / 2),
			A: 255,
		}
		for y := box.Min.Y + 1; y < box.Max.Y-1; y++ {
			img.SetNRGBA(box.Min.X, y, blend)
			img.SetNRGBA(box.Max.X-1, y, blend)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestPerceptualDiffSyntheticImages(t *testing.T) {
	t.Parallel()
	bg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	fg := color.NRGBA{R: 37, G: 99, B: 235, A: 255}
	box := image.Rect(20, 20, 60, 60)

	basePNG := encodeSolidBoxPNG(t, 100, 100, bg, fg, box, false)
	aaPNG := encodeSolidBoxPNG(t, 100, 100, bg, fg, box, true)
	shiftedPNG := encodeSolidBoxPNG(t, 100, 100, bg, fg, image.Rect(30, 20, 70, 60), false)

	tol := DefaultTolerance()

	// 1. Identical images pass with 0% diff.
	resSame, err := CompareImages(basePNG, basePNG, tol)
	require.NoError(t, err)
	require.True(t, resSame.Passed)
	require.Equal(t, 0, resSame.DiffPixels)
	require.Equal(t, 0.0, resSame.DiffPercent)
	require.NotEmpty(t, resSame.DiffPNG)

	// 2. AA-only edge noise passes and counts AA pixels ignored.
	resAA, err := CompareImages(basePNG, aaPNG, tol)
	require.NoError(t, err)
	require.True(t, resAA.Passed, "anti-aliasing edge noise should be tolerated")
	require.Greater(t, resAA.AAPixelsIgnored, 0)
	require.Equal(t, 0, resAA.DiffPixels)

	// 3. Real 10px shift fails and pinpoints failing regions.
	resShift, err := CompareImages(basePNG, shiftedPNG, tol)
	require.NoError(t, err)
	require.False(t, resShift.Passed)
	require.Greater(t, resShift.DiffPixels, 100)
	require.Greater(t, resShift.DiffPercent, tol.MaxDiffPercent)

	failingRegions := 0
	for _, r := range resShift.Regions {
		if !r.Passed {
			failingRegions++
		}
	}
	require.Greater(t, failingRegions, 0)

	// Diff PNG must be valid PNG with matching dimensions.
	diffDecoded, err := png.Decode(bytes.NewReader(resShift.DiffPNG))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 100, 100), diffDecoded.Bounds())
}

type fakeCapturer struct {
	pngByViewport map[string][]byte
}

func (f *fakeCapturer) CaptureURL(_ context.Context, _ string, vp Viewport) ([]byte, error) {
	return f.pngByViewport[vp.Name], nil
}

func TestContractStorageAndCheck(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	makeTestDesign(t, root, "contract-demo")

	bg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	fg := color.NRGBA{R: 17, G: 24, B: 39, A: 255}
	baseDesktop := encodeSolidBoxPNG(t, 120, 80, bg, fg, image.Rect(10, 10, 50, 50), false)
	driftedDesktop := encodeSolidBoxPNG(t, 120, 80, bg, fg, image.Rect(30, 10, 70, 50), false)

	cap := &fakeCapturer{pngByViewport: map[string][]byte{"desktop": baseDesktop}}
	engine := NewEngine(root)
	engine.Capturer = cap

	vps := []Viewport{{Name: "desktop", Width: 120, Height: 80}}
	contracts, err := engine.ApproveContract(context.Background(), ApproveContractOptions{
		DesignFile: "contract-demo",
		Viewports:  vps,
		AppURL:     "http://127.0.0.1:4173",
	})
	require.NoError(t, err)
	require.Len(t, contracts, 1)
	require.Equal(t, "desktop", contracts[0].Viewport.Name)

	// Check against matching render -> PASS.
	passReport, err := engine.CheckContract(context.Background(), CheckContractOptions{
		DesignFile: "contract-demo",
		AppURL:     "http://127.0.0.1:4173",
	})
	require.NoError(t, err)
	require.True(t, passReport.Passed)
	require.Len(t, passReport.Viewports, 1)
	require.True(t, passReport.Viewports[0].Passed)

	// Check against drifted render -> FAIL.
	cap.pngByViewport["desktop"] = driftedDesktop
	failReport, err := engine.CheckContract(context.Background(), CheckContractOptions{
		DesignFile: "contract-demo",
		AppURL:     "http://127.0.0.1:4173",
	})
	require.NoError(t, err)
	require.False(t, failReport.Passed)
	require.False(t, failReport.Viewports[0].Passed)
	require.FileExists(t, filepath.Join(root, filepath.FromSlash(failReport.Viewports[0].DiffImagePath)))

	// Persisted last check is loadable.
	last, err := engine.LoadLastCheck("contract-demo", failReport.PageID)
	require.NoError(t, err)
	require.NotNil(t, last)
	require.False(t, last.Passed)
}
