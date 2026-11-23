package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"maps"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Every browser call is a full model step: the whole context is sent again
// to read one console log or take one screenshot. Verification loops are
// mostly fixed sequences (navigate, read the console, evaluate, capture), so
// the batch action runs several ordinary browser calls inside one tool call.
// Each step goes through the wrapped tool exactly as a separate call would,
// hooks, permissions, guards and the secret filter included; the batch only
// saves the model round trips between them.

const (
	// BrowserBatchAction is the browser action that runs several steps.
	BrowserBatchAction = "batch"
	// maxBrowserBatchSteps bounds one batch.
	maxBrowserBatchSteps = 10
	// maxBrowserBatchImages bounds how many captures one batch returns.
	maxBrowserBatchImages = 6
	// browserBatchStepBytes bounds the text kept from one step.
	browserBatchStepBytes = 12 * 1024
	// batchSheetCell is the widest a capture is drawn in a contact sheet.
	batchSheetCell = 800
	batchSheetPad  = 8
	batchLabelH    = 18
	batchSheetJPEG = 80
)

// browserBatchRefused are actions a batch never runs: they hand control to
// the user, handle secrets, or would nest batches.
var browserBatchRefused = map[string]string{
	BrowserBatchAction:   "batches do not nest",
	"handoff":            "a handoff waits for the user and must be its own call",
	"credential_request": "credential steps must be their own call",
	"vault_fill":         "credential steps must be their own call",
	"auth_code":          "credential steps must be their own call",
	"captcha_solve":      "CAPTCHA steps must be their own call",
	"captcha_fill":       "CAPTCHA steps must be their own call",
}

const browserBatchStepsDescription = "For the batch action: 2-10 browser calls run in order inside this one call, each an object with the same fields as a single call (for example [{\"action\":\"navigate\",\"url\":\"http://localhost:5173\"},{\"action\":\"console\"},{\"action\":\"eval\",\"script\":\"window.scene.ready\"},{\"action\":\"screenshot\",\"annotate\":false}]). The batch stops at the first failed step. Several screenshots come back as one labeled contact sheet."

// WithBrowserBatch adds the batch action to the browser tool. Wrap it
// outside the hook wrapper so every step is hooked like a separate call.
func WithBrowserBatch(tool fantasy.AgentTool) fantasy.AgentTool {
	if tool == nil || tool.Info().Name != BrowserToolName {
		return tool
	}
	return &browserBatchTool{AgentTool: tool}
}

type browserBatchTool struct {
	fantasy.AgentTool
}

// Info advertises the steps parameter next to the browser's own schema.
func (t *browserBatchTool) Info() fantasy.ToolInfo {
	info := t.AgentTool.Info()
	params := maps.Clone(info.Parameters)
	if params == nil {
		params = map[string]any{}
	}
	if action, ok := params["action"].(map[string]any); ok {
		action = maps.Clone(action)
		if desc, ok := action["description"].(string); ok && !strings.Contains(desc, "batch") {
			action["description"] = desc + " batch runs several of these in one call (see steps)."
		}
		params["action"] = action
	}
	params["steps"] = map[string]any{
		"type":        "array",
		"description": browserBatchStepsDescription,
		"items":       map[string]any{"type": "object"},
	}
	info.Parameters = params
	// The exact contract describes the unwrapped fields only; validation
	// falls back to the advertised parameters.
	info.Contract = nil
	return info
}

type browserBatchStepResult struct {
	Index    int             `json:"index"`
	Action   string          `json:"action"`
	IsError  bool            `json:"is_error"`
	Image    bool            `json:"image,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
}

type browserBatchMetadata struct {
	Action string                   `json:"action"`
	Ran    int                      `json:"ran"`
	Total  int                      `json:"total"`
	Steps  []browserBatchStepResult `json:"steps"`
}

type batchCapture struct {
	step int
	data []byte
}

func (t *browserBatchTool) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	var head struct {
		Action string            `json:"action"`
		Steps  []json.RawMessage `json:"steps"`
	}
	if err := json.Unmarshal([]byte(call.Input), &head); err != nil || !strings.EqualFold(strings.TrimSpace(head.Action), BrowserBatchAction) {
		return t.AgentTool.Run(ctx, call)
	}
	steps, err := browserBatchSteps(head.Steps)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}

	var text strings.Builder
	meta := browserBatchMetadata{Action: BrowserBatchAction, Total: len(steps)}
	var captures []batchCapture
	var last fantasy.ToolResponse
	failed, stopTurn := false, false
	for i, step := range steps {
		if ctx.Err() != nil {
			break
		}
		stepCall := call
		stepCall.ID = fmt.Sprintf("%s#%d", call.ID, i+1)
		stepCall.Input = string(step.input)
		resp, runErr := t.AgentTool.Run(ctx, stepCall)
		if runErr != nil {
			// A Go error ends the turn in the agent loop; report it as the
			// failed step instead so the earlier steps' output survives.
			resp = fantasy.NewTextErrorResponse(runErr.Error())
		}
		meta.Ran++
		result := browserBatchStepResult{Index: i + 1, Action: step.action, IsError: resp.IsError}
		if resp.Metadata != "" && json.Valid([]byte(resp.Metadata)) {
			result.Metadata = json.RawMessage(resp.Metadata)
		}
		if resp.Type == "image" && len(resp.Data) > 0 {
			result.Image = true
			captures = append(captures, batchCapture{step: i + 1, data: resp.Data})
		}
		meta.Steps = append(meta.Steps, result)
		writeBatchStep(&text, i+1, step.action, resp)
		last = resp
		if resp.IsError {
			failed = true
		}
		if resp.StopTurn {
			stopTurn = true
		}
		if failed || stopTurn {
			break
		}
	}
	if meta.Ran < len(steps) {
		fmt.Fprintf(&text, "\n\nNot run: steps %d-%d, because step %d %s. Fix that and send only the remaining steps.", meta.Ran+1, len(steps), meta.Ran, batchStopReason(ctx, failed, stopTurn))
	}

	header := fmt.Sprintf("Batch: %d of %d step(s) ran", meta.Ran, len(steps))
	if failed {
		header += fmt.Sprintf("; step %d failed", meta.Ran)
	}
	out := fantasy.NewTextResponse("")
	out.IsError, out.StopTurn = failed, stopTurn
	if data, err := json.Marshal(meta); err == nil {
		out.Metadata = string(data)
	}

	switch {
	case len(captures) == 1:
		out.Type, out.Data, out.MediaType = "image", captures[0].data, last.MediaType
		if last.Type != "image" {
			out.MediaType = sniffImageMimeType(captures[0].data, "")
		}
		header += fmt.Sprintf(". The image is the capture from step %d.", captures[0].step)
	case len(captures) > 1:
		sheet, shown, sheetErr := batchContactSheet(captures)
		if sheetErr != nil {
			// The sheet is a convenience; the last capture alone still
			// answers what the page looks like now.
			final := captures[len(captures)-1]
			out.Type, out.Data, out.MediaType = "image", final.data, sniffImageMimeType(final.data, "")
			header += fmt.Sprintf(". Only the capture from step %d is attached (the others could not be combined: %s).", final.step, sheetErr.Error())
			break
		}
		out.Type, out.Data, out.MediaType = "image", sheet, "image/jpeg"
		header += fmt.Sprintf(". The image is a contact sheet of the captures from steps %s, each labeled with its step number and scaled to fit; it is for looking, not for aiming. Take a single screenshot before pointer input.", joinSteps(shown))
	}
	out.Content = header + "\n\n" + strings.TrimSpace(text.String())
	if out.Type == "image" {
		out = EnforceImageDelivery(out)
	}
	return out, nil
}

// BrowserCallActions returns the actions one browser call runs: its own
// action, or each step's for a batch.
func BrowserCallActions(input string) []string {
	var call struct {
		Action string            `json:"action"`
		Steps  []json.RawMessage `json:"steps"`
	}
	if json.Unmarshal([]byte(input), &call) != nil {
		return nil
	}
	action := strings.ToLower(strings.TrimSpace(call.Action))
	if action != BrowserBatchAction {
		return []string{action}
	}
	var actions []string
	for _, raw := range call.Steps {
		var step struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(raw, &step) == nil {
			actions = append(actions, strings.ToLower(strings.TrimSpace(step.Action)))
		}
	}
	return actions
}

type browserBatchStep struct {
	action string
	input  []byte
}

// browserBatchSteps validates the steps before any of them runs, so a batch
// with a bad step changes nothing.
func browserBatchSteps(raw []json.RawMessage) ([]browserBatchStep, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf(`invalid_arguments: the batch action needs steps, a list of browser calls such as [{"action":"console"},{"action":"screenshot"}]`)
	}
	if len(raw) > maxBrowserBatchSteps {
		return nil, fmt.Errorf("invalid_arguments: a batch runs at most %d steps; it has %d. Split it", maxBrowserBatchSteps, len(raw))
	}
	steps := make([]browserBatchStep, 0, len(raw))
	for i, item := range raw {
		trimmed := bytes.TrimSpace(item)
		if len(trimmed) > 0 && trimmed[0] == '"' {
			// Some models send each step as a JSON string.
			var inner string
			if json.Unmarshal(trimmed, &inner) == nil {
				trimmed = bytes.TrimSpace([]byte(inner))
			}
		}
		var fields map[string]any
		if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
			return nil, fmt.Errorf("invalid_arguments: step %d must be a JSON object with an action, like a single browser call", i+1)
		}
		action, _ := fields["action"].(string)
		action = strings.ToLower(strings.TrimSpace(action))
		if action == "" {
			return nil, fmt.Errorf("invalid_arguments: step %d has no action", i+1)
		}
		if reason, refused := browserBatchRefused[action]; refused {
			return nil, fmt.Errorf("invalid_arguments: step %d (%s) cannot run inside a batch: %s", i+1, action, reason)
		}
		if _, nested := fields["steps"]; nested {
			return nil, fmt.Errorf("invalid_arguments: step %d has steps of its own; batches do not nest", i+1)
		}
		steps = append(steps, browserBatchStep{action: action, input: trimmed})
	}
	return steps, nil
}

func writeBatchStep(b *strings.Builder, index int, action string, resp fantasy.ToolResponse) {
	status := "ok"
	if resp.IsError {
		status = "failed"
	}
	content := strings.TrimSpace(resp.Content)
	if len(content) > browserBatchStepBytes {
		kept := validUTF8Prefix(content, browserBatchStepBytes)
		content = fmt.Sprintf("%s\n[... %d more bytes of this step's output left out; run the step on its own to read all of it]", kept, len(content)-len(kept))
	}
	if content == "" {
		content = "(no text output)"
	}
	fmt.Fprintf(b, "\n\n[%d] %s (%s)\n%s", index, action, status, content)
}

func batchStopReason(ctx context.Context, failed, stopTurn bool) string {
	switch {
	case ctx.Err() != nil:
		return "was interrupted"
	case stopTurn:
		return "ended the turn"
	case failed:
		return "failed"
	}
	return "stopped the batch"
}

func joinSteps(steps []int) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = fmt.Sprint(s)
	}
	return strings.Join(parts, ", ")
}

// batchContactSheet lays captures out two to a row, newest last, each under
// a label naming its step. Only the most recent maxBrowserBatchImages are
// kept; the steps shown are returned.
func batchContactSheet(captures []batchCapture) ([]byte, []int, error) {
	if len(captures) > maxBrowserBatchImages {
		captures = captures[len(captures)-maxBrowserBatchImages:]
	}
	type cell struct {
		step int
		img  image.Image
	}
	cells := make([]cell, 0, len(captures))
	for _, c := range captures {
		img, _, err := image.Decode(bytes.NewReader(c.data))
		if err != nil {
			return nil, nil, fmt.Errorf("step %d capture: %w", c.step, err)
		}
		b := img.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			return nil, nil, fmt.Errorf("step %d capture is empty", c.step)
		}
		if b.Dx() > batchSheetCell {
			h := max(1, b.Dy()*batchSheetCell/b.Dx())
			img = boxScale(img, batchSheetCell, h)
		}
		cells = append(cells, cell{step: c.step, img: img})
	}
	const cols = 2
	rows := (len(cells) + cols - 1) / cols
	colW := [cols]int{}
	rowH := make([]int, rows)
	for i, c := range cells {
		b := c.img.Bounds()
		colW[i%cols] = max(colW[i%cols], b.Dx())
		rowH[i/cols] = max(rowH[i/cols], b.Dy()+batchLabelH)
	}
	width := batchSheetPad
	for _, w := range colW {
		if w > 0 {
			width += w + batchSheetPad
		}
	}
	height := batchSheetPad
	for _, h := range rowH {
		height += h + batchSheetPad
	}
	if height > MaxImageDeliverySide || width > MaxImageDeliverySide {
		return nil, nil, fmt.Errorf("a %dx%d sheet is too large", width, height)
	}
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{0x2a, 0x2c, 0x34, 0xff}}, image.Point{}, draw.Src)
	shown := make([]int, 0, len(cells))
	y := batchSheetPad
	for r := range rows {
		x := batchSheetPad
		for c := range cols {
			i := r*cols + c
			if i >= len(cells) {
				break
			}
			cellImg := cells[i].img
			label := fmt.Sprintf("step %d", cells[i].step)
			d := &font.Drawer{Dst: sheet, Src: image.NewUniform(color.White), Face: basicfont.Face7x13, Dot: fixed.P(x+2, y+batchLabelH-5)}
			d.DrawString(label)
			b := cellImg.Bounds()
			// Flatten transparency onto white, as JPEG has no alpha.
			target := image.Rect(x, y+batchLabelH, x+b.Dx(), y+batchLabelH+b.Dy())
			draw.Draw(sheet, target, &image.Uniform{C: color.White}, image.Point{}, draw.Src)
			draw.Draw(sheet, target, cellImg, b.Min, draw.Over)
			shown = append(shown, cells[i].step)
			x += colW[c] + batchSheetPad
		}
		y += rowH[r] + batchSheetPad
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: batchSheetJPEG}); err != nil {
		return nil, nil, err
	}
	slices.Sort(shown)
	return buf.Bytes(), shown, nil
}
