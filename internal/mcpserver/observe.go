package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MaxScreenshotMaxWidth caps the screenshot max_width argument so a typo
// cannot force an enormous PNG through the protocol.
const MaxScreenshotMaxWidth = 16384

type emptyInput struct{}

// ScreenshotInput selects the screenshot output width. The capture is only
// downscaled when wider than MaxWidth.
type ScreenshotInput struct {
	MaxWidth int `json:"max_width,omitempty" jsonschema:"Maximum width of the returned PNG in pixels, 1-16384. Default 1600; widths at or above the screen width return native resolution."`
}

type cursorResult struct {
	X               int    `json:"x"`
	Y               int    `json:"y"`
	CoordinateSpace string `json:"coordinate_space"`
}

type sizeResult struct {
	Width           int    `json:"width"`
	Height          int    `json:"height"`
	CoordinateSpace string `json:"coordinate_space"`
}

type inspectInput struct {
	WindowID    string `json:"window_id" jsonschema:"Numeric window_id from the windows tool. Window titles and application names are rejected."`
	ElementID   string `json:"element_id,omitempty" jsonschema:"Optional runtime element_id from a previous inspect; limits the returned subtree to that element."`
	MaxElements int    `json:"max_elements,omitempty" jsonschema:"Maximum accessibility elements to scan, 0-500. Default 150."`
}

func (s *Server) registerObserveTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "screenshot",
		Description: "Capture the virtual screen and return it as a PNG image plus JSON metadata. " +
			"Coordinates in the metadata and in all other desktop tools are virtual-screen physical pixels; " +
			"when scale_factor is greater than 1 the image was downscaled, so multiply image pixel coordinates by scale_factor before using them with annotate or input tools. " +
			"Set max_width to the screen width to request native resolution. The click-through guide overlay is excluded from captures.",
		Annotations: readOnlyAnnotations("Capture desktop screenshot"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ScreenshotInput) (*mcp.CallToolResult, any, error) {
		maxWidth := in.MaxWidth
		if maxWidth == 0 {
			maxWidth = computer.MaxScreenshotWidth
		}
		if maxWidth < 1 || maxWidth > MaxScreenshotMaxWidth {
			return failure(inputErrorf("max_width must be between 1 and %d", MaxScreenshotMaxWidth))
		}
		var data []byte
		err := s.onDesktop(ctx, func(context.Context) error {
			var err error
			data, err = s.backend.Screenshot()
			return err
		})
		if err != nil {
			return failure(err)
		}
		scaled, err := computer.DownscaleScreenshot(data, maxWidth)
		if err != nil {
			return failure(err)
		}
		meta := map[string]any{
			"screen_size":      scaled.ScreenSize,
			"image_size":       scaled.ImageSize,
			"scale_factor":     scaled.Scale,
			"downscaled":       scaled.Scale > 1,
			"coordinate_space": computer.CoordinateSpacePhysical,
			"note":             "Screen coordinates = image pixel coordinates * scale_factor. annotate, move, click, drag and other desktop tools all use screen coordinates (0,0 at the top-left of the full virtual screen capture).",
		}
		encoded, err := json.Marshal(meta)
		if err != nil {
			return failure(err)
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: scaled.PNG},
				&mcp.TextContent{Text: string(encoded)},
			},
			StructuredContent: meta,
		}, nil, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "screen_size",
		Description: "Report the virtual screen size in physical pixels. This is the coordinate space used by screenshots, pointer input and annotations: " +
			"x ranges from 0 to width-1 and y from 0 to height-1.",
		Annotations: readOnlyAnnotations("Read screen size"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		var size computer.Size
		err := s.onDesktop(ctx, func(context.Context) error {
			var err error
			size, err = s.backend.ScreenSize()
			return err
		})
		if err != nil {
			return failure(err)
		}
		return success(sizeResult{Width: size.Width, Height: size.Height, CoordinateSpace: computer.CoordinateSpacePhysical})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "cursor_position",
		Description: "Report the current mouse pointer position in virtual-screen physical pixels, matching screenshot and tool coordinates.",
		Annotations: readOnlyAnnotations("Read cursor position"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		var point computer.Point
		err := s.onDesktop(ctx, func(context.Context) error {
			var err error
			point, err = s.backend.CursorPosition()
			return err
		})
		if err != nil {
			return failure(err)
		}
		return success(cursorResult{X: point.X, Y: point.Y, CoordinateSpace: computer.CoordinateSpacePhysical})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "monitors",
		Description: "List physical displays with their native desktop bounds, work area, DPI and scale factor. " +
			"Monitor x and y use native desktop coordinates; subtract screen_origin from every monitor coordinate to convert to screenshot/input coordinates (0,0 at the top-left of the full virtual-screen capture).",
		Annotations: readOnlyAnnotations("List monitors"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		if s.automation == nil {
			return failure(errNoAutomation)
		}
		var raw json.RawMessage
		err := s.onDesktop(ctx, func(ctx context.Context) error {
			var err error
			raw, err = s.automation.Automation(ctx, computer.AutomationRequest{Action: "monitors"})
			return err
		})
		if err != nil {
			return failure(err)
		}
		var monitors []computer.MonitorObservation
		if err := json.Unmarshal(raw, &monitors); err != nil {
			return failure(fmt.Errorf("decode monitors: %w", err))
		}
		minX, minY, width, height := computer.VirtualBounds(monitors)
		if monitors == nil {
			monitors = []computer.MonitorObservation{}
		}
		return success(map[string]any{
			"monitors":         monitors,
			"screen_origin":    computer.Point{X: minX, Y: minY},
			"virtual_bounds":   computer.Size{Width: width, Height: height},
			"coordinate_space": computer.CoordinateSpacePhysical,
			"note":             "Monitor x/y are native desktop coordinates. Subtract screen_origin.x/y to get screenshot/input coordinates; window observations use the same native desktop coordinates.",
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "windows",
		Description: "List visible top-level desktop windows with their window_id (use it with inspect), name (window title), class_name, process_name, bounds and foreground/minimized state. " +
			"Window bounds use native desktop coordinates; subtract screen_origin from monitors to convert to screenshot/input coordinates. " +
			"Pass a returned numeric window_id to inspect to read its accessibility elements.",
		Annotations: readOnlyAnnotations("List desktop windows"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ emptyInput) (*mcp.CallToolResult, any, error) {
		if s.automation == nil {
			return failure(errNoAutomation)
		}
		var raw json.RawMessage
		err := s.onDesktop(ctx, func(ctx context.Context) error {
			var err error
			raw, err = s.automation.Automation(ctx, computer.AutomationRequest{Action: "windows"})
			return err
		})
		if err != nil {
			return failure(err)
		}
		if !json.Valid(raw) {
			return failure(fmt.Errorf("windows observation returned invalid JSON"))
		}
		var parsed any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return failure(fmt.Errorf("decode windows: %w", err))
		}
		return success(map[string]any{
			"windows": parsed,
			"note":    "Window bounds use native desktop coordinates; subtract screen_origin from monitors for screenshot/input coordinates.",
		})
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name: "inspect",
		Description: "Read the accessibility tree of one window identified by its numeric window_id from the windows tool. " +
			"Returns read-only element names, roles, bounds, focus and value state. Password fields are never returned. " +
			"Bounds use native desktop coordinates; subtract screen_origin from monitors for screenshot/input coordinates.",
		Annotations: readOnlyAnnotations("Inspect window accessibility"),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in inspectInput) (*mcp.CallToolResult, any, error) {
		if s.automation == nil {
			return failure(errNoAutomation)
		}
		in.WindowID = strings.TrimSpace(in.WindowID)
		if in.WindowID == "" {
			return failure(inputErrorf("window_id is required: use the numeric window_id from the windows tool"))
		}
		if err := computer.ValidateWindowID(in.WindowID); err != nil {
			return failure(err)
		}
		if in.MaxElements < 0 || in.MaxElements > 500 {
			return failure(inputErrorf("max_elements must be between 0 and 500"))
		}
		req := computer.AutomationRequest{
			Action:      "inspect",
			WindowID:    in.WindowID,
			ElementID:   strings.TrimSpace(in.ElementID),
			MaxElements: in.MaxElements,
		}
		if err := computer.ValidateAutomationRequest(req); err != nil {
			return failure(err)
		}
		var raw json.RawMessage
		err := s.onDesktop(ctx, func(ctx context.Context) error {
			var err error
			raw, err = s.automation.Automation(ctx, req)
			return err
		})
		if err != nil {
			return failure(err)
		}
		var result any
		if err := json.Unmarshal(raw, &result); err != nil {
			return failure(fmt.Errorf("decode inspect result: %w", err))
		}
		return success(map[string]any{
			"window_id": in.WindowID,
			"result":    result,
		})
	})
}
