package chat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/message"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

// ImageGenerateToolMessageItem is an image_generate call.
type ImageGenerateToolMessageItem struct {
	*baseToolMessageItem
}

var _ ToolMessageItem = (*ImageGenerateToolMessageItem)(nil)

// NewImageGenerateToolMessageItem creates a new [ImageGenerateToolMessageItem].
func NewImageGenerateToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) ToolMessageItem {
	return newBaseToolMessageItem(sty, toolCall, result, &ImageGenerateToolRenderContext{}, canceled)
}

// ImageGenerateToolRenderContext renders image_generate calls: the prompt,
// then each saved picture with its size and the account that made it.
type ImageGenerateToolRenderContext struct{}

// RenderTool implements the [ToolRenderer] interface.
func (r *ImageGenerateToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	name := sty.Text("Generate Image")
	if opts.IsPending() {
		return pendingTool(sty, name, opts.Anim, opts.Compact)
	}

	var params tools.ImageGenerateParams
	_ = json.Unmarshal([]byte(opts.ToolCall.Input), &params)
	var toolParams []string
	if params.Prompt != "" {
		toolParams = append(toolParams, params.Prompt)
	}
	header := toolHeader(sty, opts.Status, name, cappedWidth, opts, toolParams...)
	if opts.Compact {
		return header
	}
	if earlyState, ok := toolEarlyStateContent(sty, opts, cappedWidth); ok {
		return joinToolParts(header, earlyState)
	}
	if opts.HasEmptyResult() {
		return header
	}

	var meta tools.ImageGenerateMetadata
	if json.Unmarshal([]byte(opts.Result.Metadata), &meta) != nil || len(meta.Images) == 0 {
		bodyWidth := cappedWidth - toolBodyLeftPaddingTotal
		return joinToolParts(header, sty.Tool.Body.Render(toolOutputPlainContent(sty, opts.Result.Content, bodyWidth, opts.ExpandedContent)))
	}
	var lines []string
	for _, img := range meta.Images {
		lines = append(lines, fmt.Sprintf("%s %s %s %s",
			sty.Tool.ResourceLoadedIndicator.Render(styles.ArrowRightIcon),
			sty.Tool.ResourceName.Render(img.Path),
			sty.Tool.ResourceSize.Render(fmt.Sprintf("%d×%d", img.Width, img.Height)),
			sty.Tool.MediaType.Render(fmt.Sprintf(sty.Text("via %s"), strings.TrimSpace(img.Provider+" "+img.Account))),
		))
	}
	for _, f := range meta.Failed {
		lines = append(lines, sty.Tool.ResourceSize.Render(fmt.Sprintf(sty.Text("Not made: %s"), f)))
	}
	return joinToolParts(header, sty.Tool.Body.Render(strings.Join(lines, "\n")))
}
