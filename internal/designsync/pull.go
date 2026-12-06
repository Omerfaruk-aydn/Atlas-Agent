package designsync

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

// PullOptions configures pulling source code changes back into the design doc.
type PullOptions struct {
	DesignFile string `json:"design_file"`
}

// PullCode re-parses linked HTML/JSX/TSX and CSS files and reflects changed
// properties back into the design document without losing unmapped nodes.
func (e *Engine) PullCode(opts PullOptions) (*SyncResult, error) {
	manifest, err := e.LoadManifest(opts.DesignFile)
	if err != nil {
		return nil, err
	}
	doc, rev, err := e.Store.Load(opts.DesignFile)
	if err != nil {
		return nil, fmt.Errorf("load design %q: %w", opts.DesignFile, err)
	}
	page, err := selectPage(doc, manifest.PageID)
	if err != nil {
		return nil, err
	}

	// Parse all linked markup and style files and capture current hashes.
	markupByFile := map[string][]MarkupElement{}
	newHashes := map[string]string{}
	for _, rel := range manifest.MarkupFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		newHashes[rel] = HashBytes(raw)
		markupByFile[rel] = ParseMarkup(string(raw), manifest.Framework)
	}
	styleByFile := map[string][]CSSRuleBlock{}
	for _, rel := range manifest.StyleFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		newHashes[rel] = HashBytes(raw)
		styleByFile[rel] = ParseCSS(string(raw))
	}

	nodes := indexPageNodes(page)
	updatedSet := map[string]bool{}

	for _, entry := range manifest.Entries {
		node := nodes[entry.NodeID]
		if node == nil {
			continue
		}
		// Pull text from markup element.
		if node.Type == design.TypeText && entry.MarkupFile != "" {
			if el := findMappedElement(markupByFile[entry.MarkupFile], entry); el != nil {
				if !el.SelfClosing && !el.HasChildTags && el.CloseStart >= el.OpenEnd {
					if node.TextValue() != el.Text {
						txt := el.Text
						node.Text = &txt
						updatedSet[node.ID] = true
					}
				}
			}
		}
		// Pull styles from CSS rule.
		if entry.StyleFile != "" && entry.Selector != "" {
			if rule := FindCSSRule(styleByFile[entry.StyleFile], entry.Selector); rule != nil {
				if applyCSSPropsToNode(node, rule.RuleProps()) {
					updatedSet[node.ID] = true
				}
			}
		}
	}

	res := &SyncResult{
		Action:       "pull_code",
		DesignFile:   opts.DesignFile,
		PageID:       manifest.PageID,
		Framework:    manifest.Framework,
		SyncRevision: manifest.SyncRevision,
		Origin:       OriginCode,
		MappedNodes:  len(manifest.Entries),
	}

	// Update base hashes even if no semantic design property changed, as long
	// as files changed formatting-only, so subsequent pushes don't false-conflict.
	hashesChanged := false
	for k, v := range newHashes {
		if manifest.BaseHashes[k] != v {
			hashesChanged = true
			manifest.BaseHashes[k] = v
		}
	}

	if len(updatedSet) == 0 {
		res.NoOp = true
		if hashesChanged {
			manifest.SyncRevision++
			manifest.LastOrigin = OriginCode
			manifest.UpdatedAt = e.now().Unix()
			if err := e.SaveManifest(manifest); err != nil {
				return nil, err
			}
			res.SyncRevision = manifest.SyncRevision
		}
		return res, nil
	}

	newRev, err := e.Store.Save(opts.DesignFile, doc, rev, false)
	if err != nil {
		return nil, fmt.Errorf("save design %q: %w", opts.DesignFile, err)
	}

	updated := make([]string, 0, len(updatedSet))
	for id := range updatedSet {
		updated = append(updated, id)
	}
	sort.Strings(updated)
	res.UpdatedNodes = updated

	manifest.DesignRev = newRev
	manifest.SyncRevision++
	manifest.LastOrigin = OriginCode
	manifest.UpdatedAt = e.now().Unix()
	if err := e.SaveManifest(manifest); err != nil {
		return nil, err
	}
	res.SyncRevision = manifest.SyncRevision
	return res, nil
}

func findMappedElement(els []MarkupElement, entry NodeMapping) *MarkupElement {
	for i := range els {
		if entry.AttributeID != "" && els[i].AtlasID == entry.AttributeID {
			return &els[i]
		}
		if els[i].AtlasID == entry.NodeID {
			return &els[i]
		}
	}
	if entry.ClassName != "" {
		for i := range els {
			for _, tok := range strings.Fields(els[i].ClassName) {
				if tok == entry.ClassName {
					return &els[i]
				}
			}
		}
	}
	return nil
}

func applyCSSPropsToNode(n *design.Node, props map[string]string) bool {
	changed := false

	if v, ok := props["width"]; ok {
		if pxVal, ok := parsePx(v); ok && !approxEqual(n.Width, pxVal) {
			n.Width = pxVal
			changed = true
		}
	}
	if v, ok := props["height"]; ok {
		if pxVal, ok := parsePx(v); ok && !approxEqual(n.Height, pxVal) {
			n.Height = pxVal
			changed = true
		}
	}
	if v, ok := props["opacity"]; ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 && f <= 1 {
			if n.Opacity == nil || !approxEqual(*n.Opacity, f) {
				op := f
				n.Opacity = &op
				changed = true
			}
		}
	}
	if v, ok := props["border-radius"]; ok {
		if r, ok := parseRadius(v); ok {
			if n.Radius == nil || n.Radius.Each != r.Each || n.Radius.Corners != r.Corners {
				n.Radius = r
				changed = true
			}
		}
	}

	// Colors.
	if n.Type == design.TypeText {
		if v, ok := props["color"]; ok {
			if hex, ok := parseHexColor(v); ok {
				if setNodeSolidFill(n, hex) {
					changed = true
				}
			}
		}
	} else if n.Type != design.TypeImage {
		rawBg := props["background"]
		if rawBg == "" {
			rawBg = props["background-color"]
		}
		if rawBg != "" {
			if hex, ok := parseHexColor(rawBg); ok {
				if setNodeSolidFill(n, hex) {
					changed = true
				}
			}
		}
	}

	// Typography.
	if n.Type == design.TypeText {
		if v, ok := props["font-family"]; ok {
			fam := parsePrimaryFontFamily(v)
			if fam != "" {
				if n.Font == nil {
					n.Font = &design.Font{Family: fam, Size: 16, Weight: 400}
					changed = true
				} else if n.Font.Family != fam {
					n.Font.Family = fam
					changed = true
				}
			}
		}
		if v, ok := props["font-size"]; ok {
			if sz, ok := parsePx(v); ok && sz > 0 {
				if n.Font == nil {
					n.Font = &design.Font{Family: "Inter", Size: sz, Weight: 400}
					changed = true
				} else if !approxEqual(n.Font.Size, sz) {
					n.Font.Size = sz
					changed = true
				}
			}
		}
		if v, ok := props["font-weight"]; ok {
			if w, ok := parseFontWeight(v); ok {
				if n.Font == nil {
					n.Font = &design.Font{Family: "Inter", Size: 16, Weight: w}
					changed = true
				} else if n.Font.Weight != w {
					n.Font.Weight = w
					changed = true
				}
			}
		}
		if v, ok := props["font-style"]; ok {
			style := ""
			if strings.EqualFold(strings.TrimSpace(v), "italic") {
				style = "italic"
			}
			if n.Font != nil && n.Font.Style != style {
				n.Font.Style = style
				changed = true
			}
		}
		if v, ok := props["line-height"]; ok {
			if lh, ok := parsePx(v); ok && lh > 0 {
				if n.LineHeight == nil || !approxEqual(*n.LineHeight, lh) {
					n.LineHeight = &lh
					changed = true
				}
			}
		}
		if v, ok := props["letter-spacing"]; ok {
			if ls, ok := parsePx(v); ok {
				if n.LetterSpacing == nil || !approxEqual(*n.LetterSpacing, ls) {
					n.LetterSpacing = &ls
					changed = true
				}
			}
		}
		if v, ok := props["text-align"]; ok {
			al := strings.ToLower(strings.TrimSpace(v))
			if (al == "left" || al == "center" || al == "right") && n.Align != al {
				n.Align = al
				changed = true
			}
		}
	}

	// Layout properties.
	if n.Layout != nil || strings.EqualFold(strings.TrimSpace(props["display"]), "flex") {
		ensureLayout := func() *design.Layout {
			if n.Layout == nil {
				n.Layout = &design.Layout{Dir: "row", Main: "start", Cross: "stretch"}
			}
			return n.Layout
		}
		if v, ok := props["flex-direction"]; ok {
			dir := strings.ToLower(strings.TrimSpace(v))
			if dir == "row" || dir == "column" {
				l := ensureLayout()
				if l.Dir != dir {
					l.Dir = dir
					changed = true
				}
			}
		}
		if v, ok := props["gap"]; ok {
			if g, ok := parsePx(v); ok && g >= 0 {
				l := ensureLayout()
				if !approxEqual(l.Gap, g) {
					l.Gap = g
					changed = true
				}
			}
		}
		if v, ok := props["padding"]; ok {
			if pad, ok := parsePad(v); ok {
				l := ensureLayout()
				if l.Pad != pad {
					l.Pad = pad
					changed = true
				}
			}
		}
		if v, ok := props["justify-content"]; ok {
			if main := map[string]string{"flex-start": "start", "start": "start", "center": "center", "flex-end": "end", "end": "end", "space-between": "between"}[strings.ToLower(strings.TrimSpace(v))]; main != "" {
				l := ensureLayout()
				if l.Main != main {
					l.Main = main
					changed = true
				}
			}
		}
		if v, ok := props["align-items"]; ok {
			if cross := map[string]string{"flex-start": "start", "start": "start", "center": "center", "flex-end": "end", "end": "end", "stretch": "stretch"}[strings.ToLower(strings.TrimSpace(v))]; cross != "" {
				l := ensureLayout()
				if l.Cross != cross {
					l.Cross = cross
					changed = true
				}
			}
		}
	}

	return changed
}

func setNodeSolidFill(n *design.Node, hex string) bool {
	for i := len(n.Fills) - 1; i >= 0; i-- {
		if n.Fills[i].Type == "solid" && (n.Fills[i].Visible == nil || *n.Fills[i].Visible) {
			if strings.EqualFold(n.Fills[i].Color, hex) {
				return false
			}
			n.Fills[i].Color = hex
			return true
		}
	}
	n.Fills = append(n.Fills, design.Paint{Type: "solid", Color: hex})
	return true
}

func parsePx(v string) (float64, bool) {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "0" {
		return 0, true
	}
	if !strings.HasSuffix(v, "px") {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "px"), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func parsePad(v string) (design.Pad, bool) {
	fields := strings.Fields(v)
	vals := make([]float64, 0, len(fields))
	for _, f := range fields {
		pxVal, ok := parsePx(f)
		if !ok {
			return design.Pad{}, false
		}
		vals = append(vals, pxVal)
	}
	switch len(vals) {
	case 1:
		return design.Pad{vals[0], vals[0], vals[0], vals[0]}, true
	case 2:
		return design.Pad{vals[0], vals[1], vals[0], vals[1]}, true
	case 4:
		return design.Pad{vals[0], vals[1], vals[2], vals[3]}, true
	default:
		return design.Pad{}, false
	}
}

func parseRadius(v string) (*design.Radius, bool) {
	fields := strings.Fields(v)
	vals := make([]float64, 0, len(fields))
	for _, f := range fields {
		pxVal, ok := parsePx(f)
		if !ok {
			return nil, false
		}
		vals = append(vals, pxVal)
	}
	switch len(vals) {
	case 1:
		return &design.Radius{Corners: [4]float64{vals[0], vals[0], vals[0], vals[0]}}, true
	case 4:
		return &design.Radius{Corners: [4]float64{vals[0], vals[1], vals[2], vals[3]}, Each: true}, true
	default:
		return nil, false
	}
}

func parseHexColor(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "#") {
		if len(v) == 4 {
			v = fmt.Sprintf("#%c%c%c%c%c%c", v[1], v[1], v[2], v[2], v[3], v[3])
		}
		if design.IsColor(v) {
			return strings.ToUpper(v), true
		}
		return "", false
	}
	lower := strings.ToLower(v)
	if strings.HasPrefix(lower, "rgb(") || strings.HasPrefix(lower, "rgba(") {
		open := strings.IndexByte(lower, '(')
		closeIdx := strings.LastIndexByte(lower, ')')
		if open < 0 || closeIdx <= open {
			return "", false
		}
		parts := strings.Split(lower[open+1:closeIdx], ",")
		if len(parts) < 3 {
			return "", false
		}
		r, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		g, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		b, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err1 != nil || err2 != nil || err3 != nil {
			return "", false
		}
		if len(parts) == 4 {
			a, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64)
			if err == nil && a < 1 {
				return fmt.Sprintf("#%02X%02X%02X%02X", clampByte(r), clampByte(g), clampByte(b), clampByte(int(math.Round(a*255)))), true
			}
		}
		return fmt.Sprintf("#%02X%02X%02X", clampByte(r), clampByte(g), clampByte(b)), true
	}
	return "", false
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func parsePrimaryFontFamily(v string) string {
	first, _, _ := strings.Cut(v, ",")
	first = strings.TrimSpace(first)
	first = strings.Trim(first, `"'`)
	return strings.TrimSpace(first)
}

func parseFontWeight(v string) (int, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "normal":
		return 400, true
	case "bold":
		return 700, true
	}
	w, err := strconv.Atoi(v)
	if err != nil || w < 100 || w > 900 {
		return 0, false
	}
	return w, true
}

func approxEqual(a, b float64) bool {
	return math.Abs(a-b) < 0.01
}
