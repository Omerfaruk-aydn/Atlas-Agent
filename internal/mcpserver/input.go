package mcpserver

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// MaxTextRunes bounds one type call.
	MaxTextRunes = 10000
	// MaxScrollNotches bounds one scroll call on either axis.
	MaxScrollNotches = 100
)

type pointInput struct {
	X int `json:"x" jsonschema:"Horizontal coordinate in virtual-screen physical pixels (screenshot coordinates, 0 at the left edge)."`
	Y int `json:"y" jsonschema:"Vertical coordinate in virtual-screen physical pixels (screenshot coordinates, 0 at the top edge)."`
}

type clickInput struct {
	X      int    `json:"x" jsonschema:"Horizontal coordinate in virtual-screen physical pixels."`
	Y      int    `json:"y" jsonschema:"Vertical coordinate in virtual-screen physical pixels."`
	Button string `json:"button,omitempty" jsonschema:"Mouse button: left (default), right or middle."`
}

type dragInput struct {
	X    int `json:"x" jsonschema:"Start horizontal coordinate in virtual-screen physical pixels."`
	Y    int `json:"y" jsonschema:"Start vertical coordinate in virtual-screen physical pixels."`
	EndX int `json:"end_x" jsonschema:"Release horizontal coordinate in virtual-screen physical pixels."`
	EndY int `json:"end_y" jsonschema:"Release vertical coordinate in virtual-screen physical pixels."`
}

type scrollInput struct {
	DX int `json:"dx,omitempty" jsonschema:"Horizontal wheel notches, -100 to 100; positive scrolls right."`
	DY int `json:"dy,omitempty" jsonschema:"Vertical wheel notches, -100 to 100; positive scrolls up. Defaults to 3 when both dx and dy are zero."`
}

type typeInput struct {
	Text string `json:"text" jsonschema:"Literal text to type as keystrokes into the currently focused field. Up to 10000 characters; newlines press Enter."`
}

type keyInput struct {
	Key string `json:"key" jsonschema:"Named key (enter, tab, esc, backspace, delete, arrows, home, end, pageup, pagedown, f1-f12, etc.) or a single character."`
}

type hotkeyInput struct {
	Modifiers string `json:"modifiers" jsonschema:"Modifiers joined with +: any of ctrl, alt, shift, win. Example: ctrl+shift."`
	Key       string `json:"key" jsonschema:"Key pressed while the modifiers are held: a named key or a single character. Example: t."`
}

func (s *Server) registerInputTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "move",
		Description: "Move the mouse pointer to a virtual-screen physical pixel coordinate. The move is verified by the desktop backend; " +
			"an out-of-bounds coordinate is rejected before any input is sent. Use screenshot first to derive coordinates.",
		Annotations: inputAnnotations("Move pointer"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in pointInput) (*mcp.CallToolResult, any, error) {
		var pos computer.Point
		err := s.onDesktop(ctx, func(context.Context) error {
			if err := s.validatePoint(in.X, in.Y); err != nil {
				return err
			}
			if err := s.backend.MoveTo(in.X, in.Y); err != nil {
				return err
			}
			pos = computer.Point{X: in.X, Y: in.Y}
			return nil
		})
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{
			"ok":               true,
			"action":           "move",
			"x":                pos.X,
			"y":                pos.Y,
			"coordinate_space": computer.CoordinateSpacePhysical,
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "click",
		Description: "Click a mouse button at a virtual-screen physical pixel coordinate (left by default; button can be left, right or middle). " +
			"The pointer is moved there first and out-of-bounds coordinates are rejected before any input is sent. Use screenshot first.",
		Annotations: inputAnnotations("Click at coordinates"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in clickInput) (*mcp.CallToolResult, any, error) {
		return s.click(ctx, in.X, in.Y, in.Button, "click")
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "right_click",
		Description: "Right-click at a virtual-screen physical pixel coordinate. Same as click with button right. Use screenshot first to derive coordinates.",
		Annotations: inputAnnotations("Right-click at coordinates"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in pointInput) (*mcp.CallToolResult, any, error) {
		return s.click(ctx, in.X, in.Y, "right", "right_click")
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "double_click",
		Description: "Double-click the left mouse button at a virtual-screen physical pixel coordinate. Use screenshot first to derive coordinates.",
		Annotations: inputAnnotations("Double-click at coordinates"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in pointInput) (*mcp.CallToolResult, any, error) {
		err := s.onDesktop(ctx, func(context.Context) error {
			if err := s.validatePoint(in.X, in.Y); err != nil {
				return err
			}
			return s.backend.DoubleClick(in.X, in.Y)
		})
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{
			"ok":               true,
			"action":           "double_click",
			"x":                in.X,
			"y":                in.Y,
			"button":           "left",
			"coordinate_space": computer.CoordinateSpacePhysical,
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "drag",
		Description: "Press the left mouse button at (x, y), move to (end_x, end_y) and release. Both endpoints must be inside the virtual screen. " +
			"Use screenshot first to derive coordinates.",
		Annotations: inputAnnotations("Drag between coordinates"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in dragInput) (*mcp.CallToolResult, any, error) {
		err := s.onDesktop(ctx, func(context.Context) error {
			if err := s.validatePoint(in.X, in.Y); err != nil {
				return err
			}
			if err := s.validatePoint(in.EndX, in.EndY); err != nil {
				return err
			}
			return s.backend.Drag(in.X, in.Y, in.EndX, in.EndY)
		})
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{
			"ok":               true,
			"action":           "drag",
			"x":                in.X,
			"y":                in.Y,
			"end_x":            in.EndX,
			"end_y":            in.EndY,
			"button":           "left",
			"coordinate_space": computer.CoordinateSpacePhysical,
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "scroll",
		Description: "Scroll the mouse wheel at the current pointer position. Positive dy scrolls up and positive dx scrolls right. " +
			"Move or click first to target a pane. Each axis accepts -100 to 100 notches; defaults to dy=3 when both are zero.",
		Annotations: inputAnnotations("Scroll mouse wheel"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in scrollInput) (*mcp.CallToolResult, any, error) {
		dx, dy := in.DX, in.DY
		if dx == 0 && dy == 0 {
			dy = 3
		}
		if dx < -MaxScrollNotches || dx > MaxScrollNotches || dy < -MaxScrollNotches || dy > MaxScrollNotches {
			return failure(inputErrorf("dx and dy must each be between -%d and %d", MaxScrollNotches, MaxScrollNotches))
		}
		err := s.onDesktop(ctx, func(context.Context) error {
			return s.backend.Scroll(dx, dy)
		})
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{
			"ok":     true,
			"action": "scroll",
			"dx":     dx,
			"dy":     dy,
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "type",
		Description: "Type literal text as Unicode keystrokes into the currently focused field. Newlines press Enter. " +
			"The text is not a shell command; nothing is submitted unless the text includes a newline or you press a key afterwards.",
		Annotations: inputAnnotations("Type text"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in typeInput) (*mcp.CallToolResult, any, error) {
		if in.Text == "" {
			return failure(inputErrorf("text must not be empty"))
		}
		count := utf8.RuneCountInString(in.Text)
		if count > MaxTextRunes {
			return failure(inputErrorf("text is %d characters; maximum is %d", count, MaxTextRunes))
		}
		err := s.onDesktop(ctx, func(context.Context) error {
			return s.backend.TypeText(in.Text)
		})
		if err != nil {
			return failure(err)
		}
		return success(map[string]any{
			"ok":          true,
			"action":      "type",
			"typed_runes": count,
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "key",
		Description: "Press and release one key: a named key such as enter, tab, esc, backspace, delete, up, down, left, right, home, end, pageup, pagedown, f1-f12, " +
			"space, or a single character. Use hotkey for combinations with ctrl, alt, shift or win.",
		Annotations: inputAnnotations("Press a key"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in keyInput) (*mcp.CallToolResult, any, error) {
		key, err := normalizeKey(in.Key)
		if err != nil {
			return failure(err)
		}
		runErr := s.onDesktop(ctx, func(context.Context) error {
			return s.backend.KeyPress(key)
		})
		if runErr != nil {
			return failure(runErr)
		}
		return success(map[string]any{"ok": true, "action": "key", "key": key})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "hotkey",
		Description: "Press a key while holding modifiers (any of ctrl, alt, shift, win), then release in reverse order. " +
			"For example modifiers ctrl+shift and key t presses Ctrl+Shift+T. The key may be a named key or a single character.",
		Annotations: inputAnnotations("Press a key combination"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in hotkeyInput) (*mcp.CallToolResult, any, error) {
		modifiers, err := parseHotkeyModifiers(in.Modifiers)
		if err != nil {
			return failure(err)
		}
		key, err := normalizeKey(in.Key)
		if err != nil {
			return failure(err)
		}
		runErr := s.onDesktop(ctx, func(context.Context) error {
			return s.backend.Hotkey(modifiers, key)
		})
		if runErr != nil {
			return failure(runErr)
		}
		return success(map[string]any{
			"ok":        true,
			"action":    "hotkey",
			"modifiers": modifiers,
			"key":       key,
		})
	})
}

func (s *Server) click(ctx context.Context, x, y int, buttonLabel, action string) (*mcp.CallToolResult, any, error) {
	button, err := computer.ParseButton(strings.ToLower(strings.TrimSpace(buttonLabel)))
	if err != nil {
		return failure(inputErrorf("%v", err))
	}
	err = s.onDesktop(ctx, func(context.Context) error {
		if err := s.validatePoint(x, y); err != nil {
			return err
		}
		return s.backend.Click(x, y, button)
	})
	if err != nil {
		return failure(err)
	}
	return success(map[string]any{
		"ok":               true,
		"action":           action,
		"x":                x,
		"y":                y,
		"button":           string(button),
		"coordinate_space": computer.CoordinateSpacePhysical,
	})
}

// validatePoint checks x and y against a fresh ScreenSize. Callers hold the
// desktop lock so the screen size cannot change between validation and input.
func (s *Server) validatePoint(x, y int) error {
	size, err := s.backend.ScreenSize()
	if err != nil {
		return err
	}
	return computer.ValidatePointIn(size, x, y)
}

func normalizeKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if key == "" {
		return "", inputErrorf("key must not be empty")
	}
	if utf8.RuneCountInString(key) > 1 {
		key = strings.ToLower(key)
	}
	if _, ok := computer.ResolveKey(key); !ok {
		return "", inputErrorf("unknown key %q: use a named key (enter, tab, esc, f1, up, ...) or a single character", raw)
	}
	return key, nil
}

func parseHotkeyModifiers(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, inputErrorf("modifiers must name at least one of ctrl, alt, shift or win")
	}
	parts := strings.Split(raw, "+")
	modifiers := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part == "" {
			return nil, inputErrorf("invalid modifiers %q: empty component", raw)
		}
		modifiers = append(modifiers, part)
	}
	parsed, err := computer.ParseModifiers(modifiers)
	if err != nil {
		return nil, inputErrorf("%v", err)
	}
	if len(parsed) == 0 {
		return nil, inputErrorf("modifiers must name at least one of ctrl, alt, shift or win")
	}
	return parsed, nil
}
