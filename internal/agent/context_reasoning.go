package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/antigravity"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openaicompat"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/openrouter"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm/providers/vercel"
	xdraw "golang.org/x/image/draw"
)

// Two more reductions ride on observation masking.
//
// Old reasoning. Some providers replay every earlier thought as plain text on
// every step; in a long single-turn run that is the largest repeated block
// after tool output. Where the text is not covered by a signature it is cut
// to a marker once it is older than the masked tool results. Signatures and
// the parts that carry them stay, so a provider that needs the opaque state
// (Gemini function-call signatures, Kimi's reasoning_content) still gets it.
// Anthropic thinking is signed over its text and is never touched, also
// when it arrives through OpenRouter, Vercel or Antigravity.
//
// Older screenshots. Of the captures still sent as images only the newest is
// usually looked at closely. Those inside the settled (already masked)
// region go as a 768 px copy, which costs a fraction of the image tokens,
// and change only when that region grows.

const (
	// reasoningMaskMinBytes is the shortest reasoning text worth masking.
	reasoningMaskMinBytes = 400
	// reducedScreenshotSide bounds the longer side of a reduced capture.
	reducedScreenshotSide = 768
	reducedScreenshotJPEG = 70
	// reducedCacheEntries bounds the memo of reduced copies.
	reducedCacheEntries = 128
)

const reasoningPlaceholder = "[Earlier reasoning omitted to save context; its conclusions are in the messages and tool calls that follow.]"

// reasoningMaskFor returns the text old reasoning becomes for model, and
// whether its provider allows changing it at all.
func reasoningMaskFor(model Model) (string, bool) {
	if model.Model == nil {
		return "", false
	}
	id := strings.ToLower(model.Model.Model())
	if strings.Contains(id, "claude") || strings.HasPrefix(id, "anthropic/") {
		return "", false
	}
	switch model.Model.Provider() {
	case antigravity.Name:
		// Gemini ignores replayed thought text; the function-call signatures
		// are what it checks, and they ride on the calls. An empty text drops
		// the thought part, exactly as the Google provider always sends it.
		return "", true
	case openaicompat.Name, openrouter.Name, vercel.Name:
		// Kimi and others reject a tool-call message without
		// reasoning_content, so the field stays and only shrinks.
		return reasoningPlaceholder, true
	}
	return "", false
}

// maskStaleReasoning shortens reasoning in assistant messages older than
// the first tool result observation masking keeps whole. Aligning the two
// boundaries makes both reductions move the cached prefix in the same step.
func maskStaleReasoning(messages []fantasy.Message, keepRecent int, placeholder string) ([]fantasy.Message, int, int) {
	if keepRecent <= 0 {
		return messages, 0, 0
	}
	var resultMsgs []int
	for i, msg := range messages {
		if msg.Role != fantasy.MessageRoleTool {
			continue
		}
		for _, part := range msg.Content {
			if _, ok := toolResultPart(part); ok {
				resultMsgs = append(resultMsgs, i)
			}
		}
	}
	cut := batchBoundary(len(resultMsgs), keepRecent, keepRecent)
	if cut == 0 || cut >= len(resultMsgs) {
		return messages, 0, 0
	}
	// Mask up to and including the step whose result was the last masked.
	boundary := resultMsgs[cut-1] + 1
	out := messages
	cloned := false
	masked, saved := 0, 0
	for i := range boundary {
		if messages[i].Role != fantasy.MessageRoleAssistant {
			continue
		}
		var content []fantasy.MessagePart
		for j, part := range messages[i].Content {
			reasoning, ok := reasoningPart(part)
			if !ok || len(reasoning.Text) < reasoningMaskMinBytes || reasoning.Text == placeholder {
				continue
			}
			if !cloned {
				out = slices.Clone(messages)
				cloned = true
			}
			if content == nil {
				content = slices.Clone(messages[i].Content)
			}
			saved += len(reasoning.Text) - len(placeholder)
			reasoning.Text = placeholder
			content[j] = reasoning
			masked++
		}
		if content != nil {
			out[i].Content = content
		}
	}
	return out, masked, saved
}

func reasoningPart(part fantasy.MessagePart) (fantasy.ReasoningPart, bool) {
	switch p := part.(type) {
	case fantasy.ReasoningPart:
		return p, true
	case *fantasy.ReasoningPart:
		if p != nil {
			return *p, true
		}
	}
	return fantasy.ReasoningPart{}, false
}

// downscaleOlderScreenshots replaces the tool images inside the settled
// region (the first settled messages) with a reduced copy, except the newest
// image. Keying it to the masking boundary means a capture shrinks in the
// same step the masked prefix moves anyway; shrinking each capture when the
// next arrived broke the prompt cache once per screenshot, which on
// Anthropic re-writes the whole history. Small images are left alone.
func downscaleOlderScreenshots(messages []fantasy.Message, settled int) ([]fantasy.Message, int, int) {
	var refs []resultRef
	for i, msg := range messages {
		if msg.Role != fantasy.MessageRoleTool {
			continue
		}
		for j, part := range msg.Content {
			if result, ok := toolResultPart(part); ok {
				if _, isMedia := mediaOutput(result.Output); isMedia {
					refs = append(refs, resultRef{i, j})
				}
			}
		}
	}
	if len(refs) < 2 {
		return messages, 0, 0
	}
	out := messages
	cloned := map[int]bool{}
	reduced, saved := 0, 0
	for _, ref := range refs[:len(refs)-1] {
		if ref.msg >= settled {
			break
		}
		result, _ := toolResultPart(messages[ref.msg].Content[ref.part])
		media, _ := mediaOutput(result.Output)
		if !strings.HasPrefix(media.MediaType, "image/") {
			continue
		}
		small, ok := reducedScreenshot(media)
		if !ok {
			continue
		}
		if len(cloned) == 0 {
			out = slices.Clone(messages)
		}
		if !cloned[ref.msg] {
			out[ref.msg].Content = slices.Clone(out[ref.msg].Content)
			cloned[ref.msg] = true
		}
		saved += len(media.Data) - len(small.Data)
		result.Output = small
		out[ref.msg].Content[ref.part] = result
		reduced++
	}
	return out, reduced, saved
}

var reducedScreenshots = struct {
	sync.Mutex
	m map[[32]byte]reducedCopy
}{m: map[[32]byte]reducedCopy{}}

type reducedCopy struct {
	media fantasy.ToolResultOutputContentMedia
	ok    bool
}

// reducedScreenshot returns the reduced copy of media. The same input always
// yields the same bytes, so a request prefix stays identical between steps.
func reducedScreenshot(media fantasy.ToolResultOutputContentMedia) (fantasy.ToolResultOutputContentMedia, bool) {
	key := sha256.Sum256([]byte(media.MediaType + "\x00" + media.Text + "\x00" + media.Data))
	reducedScreenshots.Lock()
	memo, found := reducedScreenshots.m[key]
	reducedScreenshots.Unlock()
	if found {
		return memo.media, memo.ok
	}
	small, ok := reduceScreenshot(media)
	reducedScreenshots.Lock()
	if len(reducedScreenshots.m) >= reducedCacheEntries {
		clear(reducedScreenshots.m)
	}
	reducedScreenshots.m[key] = reducedCopy{media: small, ok: ok}
	reducedScreenshots.Unlock()
	return small, ok
}

func reduceScreenshot(media fantasy.ToolResultOutputContentMedia) (fantasy.ToolResultOutputContentMedia, bool) {
	raw, err := base64.StdEncoding.DecodeString(media.Data)
	if err != nil {
		return media, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || max(cfg.Width, cfg.Height) <= reducedScreenshotSide {
		return media, false
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return media, false
	}
	w, h := cfg.Width, cfg.Height
	if w >= h {
		w, h = reducedScreenshotSide, max(1, h*reducedScreenshotSide/w)
	} else {
		w, h = max(1, w*reducedScreenshotSide/h), reducedScreenshotSide
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// JPEG has no alpha; flatten transparent pixels onto white first.
	xdraw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, xdraw.Src)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	// Image tokens follow the dimensions, so the copy always helps; of JPEG
	// and PNG the smaller encoding is sent (flat UI captures favour PNG).
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: reducedScreenshotJPEG}); err != nil {
		return media, false
	}
	mediaType := "image/jpeg"
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, dst); err == nil && pngBuf.Len() < buf.Len() {
		buf, mediaType = pngBuf, "image/png"
	}
	encoded := base64.StdEncoding.EncodeToString(buf.Bytes())
	text := strings.TrimSpace(media.Text)
	if text != "" {
		text += "\n"
	}
	text += fmt.Sprintf("[Reduced %dx%d copy of this earlier %dx%d capture, sent to save context. Coordinates in it are not the page's: take a fresh screenshot before aiming input or reading small text.]", w, h, cfg.Width, cfg.Height)
	return fantasy.ToolResultOutputContentMedia{Data: encoded, MediaType: mediaType, Text: text}, true
}
