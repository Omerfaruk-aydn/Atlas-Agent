package tools

import (
	"context"
	_ "embed"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/annotate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

// ScreenAnnotateToolName is the built-in tool that draws the guide overlay.
const ScreenAnnotateToolName = "screen_annotate"

//go:embed screen_annotate.md
var screenAnnotateDescription string

// ScreenAnnotateParams is the input for screen_annotate. Coordinates are
// virtual-screen physical pixels, matching computer-use screenshots.
type ScreenAnnotateParams struct {
	Action      string                `json:"action" enum:"show,hide,state" description:"show draws annotations and replaces the current overlay (an empty annotations list hides it); hide removes the overlay; state reports whether it is visible."`
	Annotations []annotate.Annotation `json:"annotations,omitempty" description:"Shapes and labels to draw for action show. Maximum 32; each replaces the previous overlay."`
	AutoHideMS  int                   `json:"auto_hide_ms,omitempty" description:"For show: hide automatically after this many milliseconds, 1-600000. Omit or 0 to keep the overlay until hidden or replaced."`
}

// ScreenAnnotator is the overlay backend used by the tool. The shared
// platform service implements it; tests may inject a fake.
type ScreenAnnotator interface {
	Show(annotate.Request) (annotate.State, error)
	Hide() error
	State() annotate.State
}

type screenAnnotateTool struct {
	permissions permission.Service
	annotator   ScreenAnnotator
}

// NewScreenAnnotateTool builds the screen annotation tool. A nil annotator
// selects the process-wide overlay service, opened on first use.
func NewScreenAnnotateTool(permissions permission.Service, annotator ScreenAnnotator) fantasy.AgentTool {
	t := &screenAnnotateTool{permissions: permissions, annotator: annotator}
	return fantasy.NewAgentTool(ScreenAnnotateToolName, screenAnnotateDescription, func(ctx context.Context, _ ScreenAnnotateParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		var p ScreenAnnotateParams
		if err := strictDecode(call.Input, &p, `{"action":"show","annotations":[{"type":"arrow","x":100,"y":100,"end_x":300,"end_y":200}]}`); err != nil {
			return deviceErrorResponse(err), nil
		}
		resp, err := t.run(ctx, p, call)
		if err != nil {
			return deviceErrorResponse(err), nil
		}
		return resp, nil
	})
}

func (t *screenAnnotateTool) service() (ScreenAnnotator, error) {
	if t.annotator != nil {
		return t.annotator, nil
	}
	return annotate.Shared()
}

func (t *screenAnnotateTool) run(ctx context.Context, p ScreenAnnotateParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	action := strings.ToLower(strings.TrimSpace(p.Action))
	switch action {
	case "state":
		if t.annotator == nil {
			if _, err := annotate.Shared(); err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("overlay unavailable: %w", err)
			}
		}
		svc, err := t.service()
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		return deviceResponse(map[string]any{"ok": true, "state": svc.State()}), nil
	case "hide":
		svc, err := t.service()
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if err := svc.Hide(); err != nil {
			return fantasy.ToolResponse{}, fmt.Errorf("hide overlay: %w", err)
		}
		return deviceResponse(map[string]any{"ok": true, "state": svc.State()}), nil
	case "show":
		normalized, err := annotate.Normalize(annotate.Request{Annotations: p.Annotations, AutoHideMS: p.AutoHideMS})
		if err != nil {
			return fantasy.ToolResponse{}, deviceErr("invalid_request", "", err.Error(), "Fix the annotation fields using the tool schema, then call again.")
		}
		if len(normalized.Annotations) == 0 {
			svc, err := t.service()
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if err := svc.Hide(); err != nil {
				return fantasy.ToolResponse{}, fmt.Errorf("hide overlay: %w", err)
			}
			return deviceResponse(map[string]any{"ok": true, "state": svc.State()}), nil
		}
		if t.permissions != nil {
			ok, err := t.permissions.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        "",
				ToolCallID:  call.ID,
				ToolName:    ScreenAnnotateToolName,
				Action:      "show",
				Description: fmt.Sprintf("Show %d guide annotation(s) on the screen overlay", len(normalized.Annotations)),
				Params:      normalized,
			})
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if !ok {
				return NewPermissionDeniedResponse(t.permissions, call.ID), nil
			}
		}
		svc, err := t.service()
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		state, err := svc.Show(normalized)
		if err != nil {
			return fantasy.ToolResponse{}, fmt.Errorf("draw overlay: %w", err)
		}
		note := "Overlay is click-through, stays above other windows without taking focus, and is hidden by auto_hide_ms when set."
		return deviceResponse(map[string]any{"ok": true, "state": state, "note": note}), nil
	default:
		return fantasy.ToolResponse{}, deviceErr("invalid_action", "action", fmt.Sprintf("unknown action %q; use show, hide or state", p.Action), `{"action":"state"}`)
	}
}
