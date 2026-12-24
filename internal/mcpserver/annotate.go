package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AnnotateInput is the guide overlay request.
type AnnotateInput struct {
	Action      string                `json:"action" jsonschema:"show draws or replaces the overlay (an empty annotations list hides it); hide removes the overlay; state reports whether it is visible."`
	Annotations []annotate.Annotation `json:"annotations,omitempty" jsonschema:"Shapes and labels to draw for action show; maximum 32. Coordinates are virtual-screen physical pixels matching screenshots. Empty hides the overlay."`
	AutoHideMS  int                   `json:"auto_hide_ms,omitempty" jsonschema:"For show: hide automatically after this many milliseconds, 1-600000. Omit or 0 to keep the overlay until hidden or replaced."`
}

func (s *Server) registerAnnotateTool() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "annotate",
		Description: "Draw or clear a click-through guide overlay on the virtual desktop: spotlight cutouts, numbered badges, arrows, lines, underlines, circles, rounded rectangles and glass text labels. " +
			"The overlay never takes focus, never intercepts clicks, is excluded from screen captures and is not a click target; use it to show or explain something to the user, not to perform an action. " +
			"Coordinates are virtual-screen physical pixels in screenshot coordinates (multiply downscaled screenshot coordinates by scale_factor); shapes must fit inside the virtual screen. " +
			"Up to 32 annotations per call; show replaces the whole overlay and an empty annotations list hides it. " +
			"Each annotation has type spotlight, badge, arrow, line, underline, circle, rect or text: spotlight uses top-left x, y, width, height and optional corner_radius (default 24) and fill as the dim color (default #00000080); " +
			"badge uses center x, y, short text and optional radius (default 18) and color; arrows/lines/underlines use x, y, end_x, end_y; circles use center x, y and radius; rects use top-left x, y, width, height and optional corner_radius; " +
			"text uses top-left x, y, text and optional font_size. Optional color/fill accept #RGB, #RRGGBB, #RRGGBBAA or named colors red, green, blue, yellow, orange, cyan, magenta, white, black. Optional stroke_width is 1-64. " +
			"For a polished guide, pick one accent color, use a single spotlight for the target, number steps with badges and keep labels short and clear of the target.",
		Annotations: guideAnnotations("Draw guide overlay"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in AnnotateInput) (*mcp.CallToolResult, any, error) {
		return s.annotate(ctx, in)
	})
}

func (s *Server) annotatorFor() (Annotator, error) {
	if s.annotator != nil {
		return s.annotator, nil
	}
	svc, err := annotate.Shared()
	if err != nil {
		return nil, err
	}
	return svc, nil
}

func (s *Server) annotate(ctx context.Context, in AnnotateInput) (*mcp.CallToolResult, any, error) {
	if err := ctx.Err(); err != nil {
		return failure(err)
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "show"
	}
	svc, err := s.annotatorFor()
	if err != nil {
		return failure(err)
	}
	switch action {
	case "state":
		return success(map[string]any{"ok": true, "action": "state", "state": svc.State()})
	case "hide":
		if err := svc.Hide(); err != nil {
			return failure(fmt.Errorf("hide overlay: %w", err))
		}
		return success(map[string]any{"ok": true, "action": "hide", "state": svc.State()})
	case "show":
		normalized, err := annotate.Normalize(annotate.Request{Annotations: in.Annotations, AutoHideMS: in.AutoHideMS})
		if err != nil {
			return failure(inputErrorf("%v", err))
		}
		state, err := svc.Show(normalized)
		if err != nil {
			return failure(err)
		}
		out := map[string]any{"ok": true, "action": "show", "state": state}
		if state.Visible {
			out["note"] = "Overlay is click-through, does not take focus, is excluded from captures, and is hidden automatically when auto_hide_ms is set."
		}
		return success(out)
	default:
		return failure(inputErrorf("unknown action %q; use show, hide or state", in.Action))
	}
}
