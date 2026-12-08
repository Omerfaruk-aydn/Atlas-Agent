package tools

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

//go:embed image_generate.md
var imageGenerateDescription string

// ImageGenerateToolName is the picture-making tool.
const ImageGenerateToolName = "image_generate"

const (
	// imageGenerateMaxCount bounds how many variants one call makes.
	imageGenerateMaxCount = 4
	// imageGenerateMaxRefs and imageGenerateMaxRefBytes bound the pictures
	// sent along as references.
	imageGenerateMaxRefs     = 4
	imageGenerateMaxRefBytes = 20 << 20
	// imageGenerateDir is where pictures go when no path is given.
	imageGenerateDir = ".atlas/images"
)

// ImageResult is one picture made by an ImageMaker.
type ImageResult struct {
	Data []byte
	Mime string
	// Provider and Account say who made it: the provider's name and the
	// account's label with its plan.
	Provider string
	Account  string
	Plan     string
}

// ImageMaker makes one picture. aspect is a ratio such as "16:9"; provider
// is "", "auto", "chatgpt", "antigravity" or "grok". Options
// beyond those ride on the context (see WithImageRequest). The result also
// names the provider that actually made the picture, so a caller that
// asked for a specific one can tell a fallback apart from a match.
type ImageMaker func(ctx context.Context, prompt, aspect, provider string) (ImageResult, error)

// ImageGenerateParams is the input of image_generate.
type ImageGenerateParams struct {
	Prompt     string   `json:"prompt" description:"What to draw, in full: subject, setting, style, light, composition and mood. Quote any words that must appear."`
	Path       string   `json:"path,omitempty" description:"Where to save the picture, relative to the project (extension optional). Default: .atlas/images/<name>.png."`
	Aspect     string   `json:"aspect,omitempty" description:"Shape: 1:1 (default), 4:3, 3:4, 16:9 or 9:16."`
	Quality    string   `json:"quality,omitempty" description:"low, medium (default) or high. high is slower and uses more quota."`
	Text       bool     `json:"text,omitempty" description:"The picture contains words (a poster, a logo, a label). Quote them in the prompt."`
	References []string `json:"references,omitempty" description:"Up to 4 image files to edit or to stay consistent with (a photo to change, a character or style to keep)."`
	Count      int      `json:"count,omitempty" description:"How many variants to make, 1 (default) to 4."`
	Provider   string   `json:"provider,omitempty" description:"Which backend makes the picture. Set antigravity/chatgpt/grok when they name that subscription. Omit or auto only when the person did not name one — auto tries ChatGPT, then Antigravity, then Grok."`
	Overwrite  bool     `json:"overwrite,omitempty" description:"Replace an existing file at path. Without it an existing file is kept and a new name is used."`
}

// GeneratedImage describes one saved picture in the result metadata.
type GeneratedImage struct {
	Path     string `json:"path"`
	AbsPath  string `json:"abs_path"`
	Mime     string `json:"mime"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int    `json:"bytes"`
	Provider string `json:"provider"`
	Account  string `json:"account"`
}

// ImageGenerateMetadata is the metadata of an image_generate result.
type ImageGenerateMetadata struct {
	Prompt string           `json:"prompt"`
	Images []GeneratedImage `json:"images"`
	// Failed lists the variants that could not be made.
	Failed []string `json:"failed,omitempty"`
}

var imageAspects = []string{"1:1", "4:3", "3:4", "16:9", "9:16"}

// providerDisplayName maps a requested provider id to the name its
// results carry, for the pinned-provider mismatch check.
func providerDisplayName(id string) string {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "chatgpt":
		return "ChatGPT"
	case "antigravity":
		return "Antigravity"
	case "grok":
		return "Grok"
	default:
		return id
	}
}

// NewImageGenerateTool builds image_generate for the project at
// workingDir. maker is nil when no picture maker is set up.
func NewImageGenerateTool(workingDir string, maker ImageMaker) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		ImageGenerateToolName,
		imageGenerateDescription,
		func(ctx context.Context, p ImageGenerateParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			if maker == nil {
				return fantasy.NewTextErrorResponse("image generation is not available in this session"), nil
			}
			req, err := p.normalize()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			refs, err := loadImageReferences(workingDir, req.References)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			ctx = WithImageRequest(ctx, ImageRequest{Text: req.Text, References: refs, Quality: req.Quality})

			meta := ImageGenerateMetadata{Prompt: req.Prompt}
			var first ImageResult
			for i := range req.Count {
				if err := ctx.Err(); err != nil {
					return fantasy.ToolResponse{}, err
				}
				res, err := maker(ctx, req.Prompt, req.Aspect, req.Provider)
				if err != nil {
					meta.Failed = append(meta.Failed, err.Error())
					// A provider that failed for every account fails the
					// same way for the next variant.
					break
				}
				saved, err := saveGeneratedImage(workingDir, req, i, res)
				if err != nil {
					meta.Failed = append(meta.Failed, err.Error())
					continue
				}
				if len(meta.Images) == 0 {
					first = res
				}
				meta.Images = append(meta.Images, saved)
			}
			if len(meta.Images) == 0 {
				msg := "No picture was made."
				if len(meta.Failed) > 0 {
					msg += " " + strings.Join(meta.Failed, "; ")
				}
				return fantasy.WithResponseMetadata(fantasy.NewTextErrorResponse(msg), meta), nil
			}
			// A pinned provider must be the one that answered. If the
			// backend fell back to another provider, say so in the report
			// so the model never claims the requested one made it.
			if req.Provider != "" && req.Provider != "auto" && !strings.EqualFold(first.Provider, providerDisplayName(req.Provider)) {
				meta.Failed = append(meta.Failed, fmt.Sprintf("requested %s but %s made it instead", req.Provider, first.Provider))
			}
			resp := fantasy.NewImageResponse(first.Data, first.Mime)
			resp.Content = meta.report()
			return fantasy.WithResponseMetadata(resp, meta), nil
		},
	)
}

// normalize checks the parameters and fills in the defaults.
func (p ImageGenerateParams) normalize() (ImageGenerateParams, error) {
	p.Prompt = strings.TrimSpace(p.Prompt)
	if p.Prompt == "" {
		return p, errors.New("prompt is required: describe the picture")
	}
	if p.Aspect == "" {
		p.Aspect = "1:1"
	}
	if !containsString(imageAspects, p.Aspect) {
		return p, fmt.Errorf("aspect must be one of %s", strings.Join(imageAspects, ", "))
	}
	switch p.Quality {
	case "":
		p.Quality = "medium"
	case "low", "medium", "high":
	default:
		return p, errors.New("quality must be low, medium or high")
	}
	if p.Count == 0 {
		p.Count = 1
	}
	if p.Count < 1 || p.Count > imageGenerateMaxCount {
		return p, fmt.Errorf("count must be between 1 and %d", imageGenerateMaxCount)
	}
	p.Provider = strings.ToLower(strings.TrimSpace(p.Provider))
	switch p.Provider {
	case "", "auto", "chatgpt", "antigravity", "grok":
	default:
		return p, errors.New("provider must be auto, chatgpt, antigravity or grok")
	}
	if len(p.References) > imageGenerateMaxRefs {
		return p, fmt.Errorf("at most %d reference images", imageGenerateMaxRefs)
	}
	return p, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// report is what the model reads about the result.
func (m ImageGenerateMetadata) report() string {
	var b strings.Builder
	if len(m.Images) == 1 {
		b.WriteString("Made 1 picture and showed it in the conversation:\n")
	} else {
		fmt.Fprintf(&b, "Made %d pictures and showed them in the conversation (the first is attached here):\n", len(m.Images))
	}
	for _, img := range m.Images {
		fmt.Fprintf(&b, "- %s (%dx%d, %s via %s)\n", img.Path, img.Width, img.Height, img.Provider, img.Account)
	}
	if len(m.Failed) > 0 {
		fmt.Fprintf(&b, "Not made: %s\n", strings.Join(m.Failed, "; "))
	}
	b.WriteString("Look at the attached picture before you describe it; make it again with a sharper prompt if it misses what was asked.")
	return b.String()
}

// loadImageReferences reads the reference pictures.
func loadImageReferences(workingDir string, paths []string) ([]ImageRef, error) {
	var refs []ImageRef
	for _, p := range paths {
		full := p
		if !filepath.IsAbs(full) {
			full = filepath.Join(workingDir, full)
		}
		info, err := os.Stat(full)
		if err != nil {
			return nil, fmt.Errorf("reference %s: %w", p, err)
		}
		if info.Size() > imageGenerateMaxRefBytes {
			return nil, fmt.Errorf("reference %s is over %d MB", p, imageGenerateMaxRefBytes>>20)
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, fmt.Errorf("reference %s: %w", p, err)
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return nil, fmt.Errorf("reference %s is not a PNG, JPEG, GIF or WebP image", p)
		}
		refs = append(refs, ImageRef{Data: data, Mime: http.DetectContentType(data)})
	}
	return refs, nil
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

// imageSlug makes a short file name from a prompt.
func imageSlug(prompt string) string {
	words := strings.Fields(strings.ToLower(prompt))
	if len(words) > 6 {
		words = words[:6]
	}
	slug := strings.Trim(slugUnsafe.ReplaceAllString(strings.Join(words, "-"), "-"), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	if slug == "" {
		slug = "image"
	}
	return slug
}

// imageExtension is the file extension of a picture's real format.
func imageExtension(data []byte, declared string) (string, string) {
	_, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err == nil {
		switch format {
		case "jpeg":
			return ".jpg", "image/jpeg"
		case "webp":
			return ".webp", "image/webp"
		case "gif":
			return ".gif", "image/gif"
		case "png":
			return ".png", "image/png"
		}
	}
	if declared == "image/jpeg" {
		return ".jpg", declared
	}
	return ".png", "image/png"
}

// saveGeneratedImage writes variant i of a result inside the project.
func saveGeneratedImage(workingDir string, req ImageGenerateParams, i int, res ImageResult) (GeneratedImage, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(res.Data))
	if err != nil {
		return GeneratedImage{}, fmt.Errorf("the provider sent something that is not a picture: %w", err)
	}
	ext, mime := imageExtension(res.Data, res.Mime)

	rel := req.Path
	if rel == "" {
		rel = filepath.Join(imageGenerateDir, imageSlug(req.Prompt)+"-"+time.Now().Format("20060102-150405"))
	} else if e := filepath.Ext(rel); e != "" {
		rel = strings.TrimSuffix(rel, e)
	}
	if req.Count > 1 {
		rel = fmt.Sprintf("%s-%d", rel, i+1)
	}
	rel += ext
	full := rel
	if !filepath.IsAbs(full) {
		full = filepath.Join(workingDir, full)
	}
	full = filepath.Clean(full)
	inside, err := filepath.Rel(filepath.Clean(workingDir), full)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return GeneratedImage{}, fmt.Errorf("path %s is outside the project", req.Path)
	}
	if !req.Overwrite {
		full = freeName(full)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return GeneratedImage{}, err
	}
	if err := os.WriteFile(full, res.Data, 0o644); err != nil {
		return GeneratedImage{}, err
	}
	shown, _ := filepath.Rel(workingDir, full)
	return GeneratedImage{
		Path:     filepath.ToSlash(shown),
		AbsPath:  full,
		Mime:     mime,
		Width:    cfg.Width,
		Height:   cfg.Height,
		Bytes:    len(res.Data),
		Provider: res.Provider,
		Account:  res.Account,
	}, nil
}

// freeName returns path, or path with "-2", "-3", ... before the extension
// when a file already exists there.
func freeName(path string) string {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return path
	}
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s-%d%s", base, n, ext)
		if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate
		}
	}
}
