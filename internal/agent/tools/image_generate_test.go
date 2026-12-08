package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func imageGenPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

type fakeMaker struct {
	mu    sync.Mutex
	calls []ImageRequest
	asked []string
	data  []byte
	err   error
}

func (f *fakeMaker) make(ctx context.Context, prompt, aspect, provider string) (ImageResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ImageRequestFrom(ctx))
	f.asked = append(f.asked, prompt+"|"+aspect+"|"+provider)
	if f.err != nil {
		return ImageResult{}, f.err
	}
	return ImageResult{Data: f.data, Mime: "image/png", Provider: "ChatGPT", Account: "me@example.test (Plus)"}, nil
}

func runImageTool(t *testing.T, dir string, maker ImageMaker, params ImageGenerateParams) (fantasy.ToolResponse, ImageGenerateMetadata) {
	t.Helper()
	input, err := json.Marshal(params)
	require.NoError(t, err)
	resp, err := NewImageGenerateTool(dir, maker).Run(t.Context(), fantasy.ToolCall{ID: "c", Name: ImageGenerateToolName, Input: string(input)})
	require.NoError(t, err)
	var meta ImageGenerateMetadata
	if resp.Metadata != "" {
		require.NoError(t, json.Unmarshal([]byte(resp.Metadata), &meta))
	}
	return resp, meta
}

func TestImageGenerateSavesAndShowsThePicture(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	maker := &fakeMaker{data: imageGenPNG(t, 64, 48)}
	resp, meta := runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "A red fox in snow, watercolor", Aspect: "4:3", Quality: "high", Text: true})

	require.False(t, resp.IsError, resp.Content)
	require.Equal(t, "image", resp.Type, "the picture goes back to the model so it can check it")
	require.Equal(t, "image/png", resp.MediaType)
	require.Len(t, meta.Images, 1)
	img := meta.Images[0]
	require.True(t, strings.HasPrefix(img.Path, ".atlas/images/a-red-fox-in-snow-watercolor-"), img.Path)
	require.True(t, strings.HasSuffix(img.Path, ".png"))
	require.Equal(t, 64, img.Width)
	require.Equal(t, 48, img.Height)
	require.Equal(t, "ChatGPT", img.Provider)
	saved, err := os.ReadFile(img.AbsPath)
	require.NoError(t, err)
	require.Equal(t, maker.data, saved)
	require.Contains(t, resp.Content, img.Path)

	require.Equal(t, []string{"A red fox in snow, watercolor|4:3|"}, maker.asked)
	require.True(t, maker.calls[0].Text)
	require.Equal(t, "high", maker.calls[0].Quality)
}

func TestImageGenerateVariantsAndNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	maker := &fakeMaker{data: imageGenPNG(t, 8, 8)}

	_, meta := runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "logo", Path: "art/logo.jpg", Count: 3})
	require.Len(t, meta.Images, 3)
	require.Equal(t, []string{"art/logo-1.png", "art/logo-2.png", "art/logo-3.png"}, []string{meta.Images[0].Path, meta.Images[1].Path, meta.Images[2].Path},
		"the extension follows the real format")

	_, meta = runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "logo", Path: "art/logo-1.png"})
	require.Equal(t, "art/logo-1-2.png", meta.Images[0].Path, "an existing file is kept")

	_, meta = runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "logo", Path: "art/logo-1.png", Overwrite: true})
	require.Equal(t, "art/logo-1.png", meta.Images[0].Path)
}

func TestImageGenerateRefusesBadInput(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	maker := &fakeMaker{data: imageGenPNG(t, 8, 8)}
	for name, params := range map[string]ImageGenerateParams{
		"no prompt":       {},
		"bad aspect":      {Prompt: "x", Aspect: "2:1"},
		"bad quality":     {Prompt: "x", Quality: "ultra"},
		"too many":        {Prompt: "x", Count: 5},
		"bad provider":    {Prompt: "x", Provider: "midjourney"},
		"missing ref":     {Prompt: "x", References: []string{"nope.png"}},
		"outside project": {Prompt: "x", Path: "../escape.png"},
	} {
		resp, _ := runImageTool(t, dir, maker.make, params)
		require.True(t, resp.IsError, name)
	}
	_, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape.png"))
	require.True(t, errors.Is(err, os.ErrNotExist), "nothing is written outside the project")
}

func TestImageGenerateSendsReferences(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ref := imageGenPNG(t, 16, 16)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "photo.png"), ref, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o644))
	maker := &fakeMaker{data: imageGenPNG(t, 8, 8)}

	resp, _ := runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "make it night", References: []string{"photo.png"}, Provider: "Antigravity"})
	require.False(t, resp.IsError, resp.Content)
	require.Len(t, maker.calls[0].References, 1)
	require.Equal(t, ref, maker.calls[0].References[0].Data)
	require.Equal(t, "image/png", maker.calls[0].References[0].Mime)
	require.Equal(t, "make it night|1:1|antigravity", maker.asked[0])

	resp, _ = runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "x", References: []string{"notes.txt"}})
	require.True(t, resp.IsError, "a file that is not a picture is refused")
}

func TestImageGenerateReportsWhyNothingWasMade(t *testing.T) {
	t.Parallel()
	maker := &fakeMaker{err: errors.New("chatgpt: no account can make images now: me (Plus): quota until 15:00")}
	resp, meta := runImageTool(t, t.TempDir(), maker.make, ImageGenerateParams{Prompt: "x", Count: 3})
	require.True(t, resp.IsError)
	require.Contains(t, resp.Content, "quota until 15:00")
	require.Len(t, maker.asked, 1, "a maker that failed is not asked again for the other variants")
	require.Len(t, meta.Failed, 1)

	resp, _ = runImageTool(t, t.TempDir(), nil, ImageGenerateParams{Prompt: "x"})
	require.True(t, resp.IsError)

	notPicture := &fakeMaker{data: []byte("not an image")}
	resp, _ = runImageTool(t, t.TempDir(), notPicture.make, ImageGenerateParams{Prompt: "x"})
	require.True(t, resp.IsError)
}

func TestImageGenerateReportsPinnedProviderMismatch(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// The maker answers as ChatGPT even when antigravity was pinned,
	// simulating a backend fallback. The tool must say so instead of
	// letting the model claim the pinned provider made it.
	maker := &fakeMaker{data: imageGenPNG(t, 8, 8)}
	resp, meta := runImageTool(t, dir, maker.make, ImageGenerateParams{Prompt: "x", Provider: "antigravity"})
	require.False(t, resp.IsError, resp.Content)
	require.Contains(t, resp.Content, "requested antigravity but")
	require.Contains(t, resp.Content, "made it instead")
	require.NotEmpty(t, meta.Failed)

	// Matching provider: no mismatch note.
	makerChat := &fakeMaker{data: imageGenPNG(t, 8, 8)}
	chatMaker := func(ctx context.Context, prompt, aspect, provider string) (ImageResult, error) {
		res, err := makerChat.make(ctx, prompt, aspect, provider)
		res.Provider = "ChatGPT"
		return res, err
	}
	resp, meta = runImageTool(t, dir, chatMaker, ImageGenerateParams{Prompt: "x", Provider: "chatgpt"})
	require.False(t, resp.IsError, resp.Content)
	require.NotContains(t, resp.Content, "made it instead")
	require.Empty(t, meta.Failed)
	require.Equal(t, "x|1:1|chatgpt", makerChat.asked[0])
}

func TestImageGenerateIsCoreTool(t *testing.T) {
	t.Parallel()

	// A picture request must not need a tool_search discovery round-trip
	// first: the schema is advertised from the first step, otherwise the
	// model improvises with the browser when a picture is named.
	require.Contains(t, CoreToolNames, ImageGenerateToolName)
}

func TestImageSlug(t *testing.T) {
	t.Parallel()
	require.Equal(t, "a-cozy-cabin-at-night-under", imageSlug("A cozy cabin, at night under the northern lights"))
	require.Equal(t, "image", imageSlug("!!!"))
	require.Equal(t, "image", imageSlug("日本の風景"))
}
