package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/designsync"
	"github.com/stretchr/testify/require"
)

type stubSyncCapturer struct {
	png []byte
}

func (s *stubSyncCapturer) CaptureURL(_ context.Context, _ string, _ designsync.Viewport) ([]byte, error) {
	return s.png, nil
}

func solidTestPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestDesignSyncToolActions(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	store := design.NewStore(root)
	doc := design.New("App")
	txt := "Hello"
	doc.Pages[0].Children = []*design.Node{
		{
			ID:     "h1",
			Type:   design.TypeText,
			Name:   "Heading",
			Width:  200,
			Height: 32,
			Text:   &txt,
			Fills:  []design.Paint{{Type: "solid", Color: "#111111"}},
			Font:   &design.Font{Family: "Inter", Size: 24, Weight: 700},
		},
	}
	_, err := store.Save("app", doc, "", true)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(`<p data-atlas-id="h1" class="heading">Hello</p>`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "app.css"), []byte(".heading {\n  color: #111111;\n  font-size: 24px;\n}\n"), 0o644))

	cap := &stubSyncCapturer{png: solidTestPNG(t, color.NRGBA{R: 20, G: 30, B: 40, A: 255})}
	engine := designsync.NewEngine(root)
	engine.Capturer = cap
	tool := NewDesignSyncToolWithEngine(engine, nil)

	runTool := func(params DesignSyncParams) fantasy.ToolResponse {
		raw, mErr := json.Marshal(params)
		require.NoError(t, mErr)
		resp, rErr := tool.Run(context.Background(), fantasy.ToolCall{ID: "c1", Name: DesignSyncToolName, Input: string(raw)})
		require.NoError(t, rErr)
		return resp
	}

	// 1. Link
	resp := runTool(DesignSyncParams{
		Action:     "link",
		DesignFile: "app",
		Files:      []string{"index.html", "app.css"},
		AppURL:     "http://127.0.0.1:5173",
	})
	require.False(t, resp.IsError, resp.Content)

	// 2. Status
	resp = runTool(DesignSyncParams{Action: "status", DesignFile: "app"})
	require.False(t, resp.IsError, resp.Content)
	var status designsync.StatusReport
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &status))
	require.True(t, status.Linked)
	require.Equal(t, "synced", status.State)

	// 3. Push canvas
	doc, rev, err := store.Load("app")
	require.NoError(t, err)
	updatedTxt := "Updated Title"
	doc.Find("h1").Node.Text = &updatedTxt
	_, err = store.Save("app", doc, rev, false)
	require.NoError(t, err)

	resp = runTool(DesignSyncParams{Action: "push_canvas", DesignFile: "app"})
	require.False(t, resp.IsError, resp.Content)

	// 4. Pull code
	require.NoError(t, os.WriteFile(filepath.Join(root, "index.html"), []byte(`<p data-atlas-id="h1" class="heading">From Code</p>`+"\n"), 0o644))
	resp = runTool(DesignSyncParams{Action: "pull_code", DesignFile: "app"})
	require.False(t, resp.IsError, resp.Content)

	// 5. Approve contract
	resp = runTool(DesignSyncParams{
		Action:     "approve_contract",
		DesignFile: "app",
		Viewports:  []designsync.Viewport{{Name: "desktop", Width: 64, Height: 64}},
	})
	require.False(t, resp.IsError, resp.Content)

	// 6. Check contract (pass)
	resp = runTool(DesignSyncParams{Action: "check_contract", DesignFile: "app"})
	require.False(t, resp.IsError, resp.Content)
	var checkRep designsync.ContractCheckReport
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &checkRep))
	require.True(t, checkRep.Passed)

	// 7. Check contract (fail when app drifts)
	cap.png = solidTestPNG(t, color.NRGBA{R: 220, G: 40, B: 40, A: 255})
	resp = runTool(DesignSyncParams{Action: "check_contract", DesignFile: "app"})
	require.True(t, resp.IsError)
	require.NoError(t, json.Unmarshal([]byte(resp.Content), &checkRep))
	require.False(t, checkRep.Passed)
}
