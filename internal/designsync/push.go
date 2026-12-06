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
	"github.com/aymanbagabas/go-udiff"
)

// PushOptions configures applying canvas changes to linked source files.
type PushOptions struct {
	DesignFile string `json:"design_file"`
	Force      bool   `json:"force,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
}

// PushCanvas applies design node property edits to linked HTML/JSX/TSX and CSS
// files using minimal, formatted byte-span patches. If uncommitted user edits
// modified a target file since the last sync and Force is false, PushCanvas
// refuses to overwrite and returns ErrConflict along with detailed Conflicts.
func (e *Engine) PushCanvas(opts PushOptions) (*SyncResult, error) {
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

	nodes := indexPageNodes(page)
	textUpdatesByFile := map[string]map[string]string{}
	classByFile := map[string]map[string]string{}
	cssUpdatesByFile := map[string]map[string]map[string]string{}

	for _, entry := range manifest.Entries {
		node := nodes[entry.NodeID]
		if node == nil {
			continue
		}
		if entry.MarkupFile != "" && node.Type == design.TypeText && node.Text != nil {
			if textUpdatesByFile[entry.MarkupFile] == nil {
				textUpdatesByFile[entry.MarkupFile] = map[string]string{}
				classByFile[entry.MarkupFile] = map[string]string{}
			}
			textUpdatesByFile[entry.MarkupFile][entry.NodeID] = *node.Text
			classByFile[entry.MarkupFile][entry.NodeID] = entry.ClassName
		}
		if entry.StyleFile != "" && entry.Selector != "" {
			props := nodeToCSSProps(node)
			if len(props) > 0 {
				if cssUpdatesByFile[entry.StyleFile] == nil {
					cssUpdatesByFile[entry.StyleFile] = map[string]map[string]string{}
				}
				cssUpdatesByFile[entry.StyleFile][entry.Selector] = props
			}
		}
	}

	type pendingWrite struct {
		rel      string
		abs      string
		original string
		patched  string
		changed  []string
		edits    int
	}
	var writes []pendingWrite
	var conflicts []Conflict
	updatedNodeSet := map[string]bool{}

	// Plan markup patches and detect conflicts.
	for _, rel := range manifest.MarkupFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		src := string(raw)
		patched, changed, edits := PatchMarkupText(src, manifest.Framework, textUpdatesByFile[rel], classByFile[rel])
		if edits == 0 {
			continue
		}
		curHash := HashBytes(raw)
		if base := manifest.BaseHashes[rel]; base != "" && curHash != base {
			conflicts = append(conflicts, Conflict{
				File:    rel,
				Message: fmt.Sprintf("%s has uncommitted edits since last sync (run pull_code first or pass force=true)", rel),
			})
		}
		for _, ch := range changed {
			if id, _, ok := strings.Cut(ch, ":"); ok {
				updatedNodeSet[id] = true
			}
		}
		writes = append(writes, pendingWrite{
			rel: rel, abs: abs, original: src, patched: patched, changed: changed, edits: edits,
		})
	}

	// Plan CSS patches and detect conflicts.
	selectorToNode := map[string]string{}
	for _, entry := range manifest.Entries {
		if entry.Selector != "" {
			selectorToNode[entry.Selector] = entry.NodeID
		}
	}
	for _, rel := range manifest.StyleFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		raw, err := os.ReadFile(abs)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", rel, err)
		}
		src := string(raw)
		patched, changed, edits := PatchCSS(src, cssUpdatesByFile[rel])
		if edits == 0 {
			continue
		}
		curHash := HashBytes(raw)
		if base := manifest.BaseHashes[rel]; base != "" && curHash != base {
			// Report per-property conflicts where code differs from canvas.
			blocks := ParseCSS(src)
			for _, ch := range changed {
				sel, prop, _ := strings.Cut(ch, ":")
				codeVal := ""
				if rule := FindCSSRule(blocks, sel); rule != nil {
					codeVal = rule.RuleProps()[prop]
				}
				canvasVal := cssUpdatesByFile[rel][sel][prop]
				conflicts = append(conflicts, Conflict{
					File:        rel,
					NodeID:      selectorToNode[sel],
					Property:    prop,
					CanvasValue: canvasVal,
					CodeValue:   codeVal,
					Message:     fmt.Sprintf("uncommitted edit in %s for %s (%s: code=%q vs canvas=%q)", rel, sel, prop, codeVal, canvasVal),
				})
			}
		}
		for _, ch := range changed {
			if sel, _, ok := strings.Cut(ch, ":"); ok {
				if id := selectorToNode[sel]; id != "" {
					updatedNodeSet[id] = true
				}
			}
		}
		writes = append(writes, pendingWrite{
			rel: rel, abs: abs, original: src, patched: patched, changed: changed, edits: edits,
		})
	}

	res := &SyncResult{
		Action:       "push_canvas",
		DesignFile:   opts.DesignFile,
		PageID:       manifest.PageID,
		Framework:    manifest.Framework,
		SyncRevision: manifest.SyncRevision,
		Origin:       OriginCanvas,
		MappedNodes:  len(manifest.Entries),
		Conflicts:    conflicts,
	}

	if len(conflicts) > 0 && !opts.Force {
		return res, ErrConflict
	}

	if len(writes) == 0 {
		res.NoOp = true
		return res, nil
	}

	for _, w := range writes {
		diff := udiff.Unified("a/"+w.rel, "b/"+w.rel, w.original, w.patched)
		res.Patches = append(res.Patches, FilePatch{
			File:         w.rel,
			Edits:        w.edits,
			ChangedProps: w.changed,
			UnifiedDiff:  diff,
		})
		if !opts.DryRun {
			if err := os.WriteFile(w.abs, []byte(w.patched), 0o644); err != nil {
				return nil, fmt.Errorf("write %s: %w", w.rel, err)
			}
			manifest.BaseHashes[w.rel] = HashBytes([]byte(w.patched))
		}
	}

	updatedNodes := make([]string, 0, len(updatedNodeSet))
	for id := range updatedNodeSet {
		updatedNodes = append(updatedNodes, id)
	}
	sort.Strings(updatedNodes)
	res.UpdatedNodes = updatedNodes

	if !opts.DryRun {
		manifest.DesignRev = rev
		manifest.SyncRevision++
		manifest.LastOrigin = OriginCanvas
		manifest.UpdatedAt = e.now().Unix()
		if err := e.SaveManifest(manifest); err != nil {
			return nil, err
		}
		res.SyncRevision = manifest.SyncRevision
	}

	return res, nil
}

// Status inspects the current sync state, drift, conflicts, and latest pixel
// contract check for designFile.
func (e *Engine) Status(designFile string) (*StatusReport, error) {
	manifest, err := e.LoadManifest(designFile)
	if err != nil {
		if err == ErrNotLinked {
			return &StatusReport{
				Linked:     false,
				DesignFile: designFile,
				State:      "unlinked",
			}, nil
		}
		return nil, err
	}

	contracts, _ := e.ListContracts(designFile, manifest.PageID)
	lastCheck, _ := e.LoadLastCheck(designFile, manifest.PageID)

	curRev, revErr := e.Store.Stat(designFile)
	canvasChanged := revErr == nil && curRev != manifest.DesignRev

	var codeChangedFiles []string
	allFiles := append(append([]string{}, manifest.MarkupFiles...), manifest.StyleFiles...)
	for _, rel := range allFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		h, hErr := HashFile(abs)
		if hErr == nil && manifest.BaseHashes[rel] != "" && h != manifest.BaseHashes[rel] {
			codeChangedFiles = append(codeChangedFiles, rel)
		}
	}

	state := "synced"
	var conflicts []Conflict
	switch {
	case canvasChanged && len(codeChangedFiles) > 0:
		state = "conflict"
		for _, f := range codeChangedFiles {
			conflicts = append(conflicts, Conflict{
				File:    f,
				Message: fmt.Sprintf("both design %q and source file %s changed since sync rev %d", designFile, f, manifest.SyncRevision),
			})
		}
	case canvasChanged:
		state = "canvas_ahead"
	case len(codeChangedFiles) > 0:
		state = "code_ahead"
	}

	return &StatusReport{
		Linked:        true,
		DesignFile:    designFile,
		Manifest:      manifest,
		State:         state,
		Conflicts:     conflicts,
		Contracts:     contracts,
		LastCheck:     lastCheck,
		WatcherActive: ActiveWatcher(e.Root, designFile),
	}, nil
}

func indexPageNodes(page *design.Page) map[string]*design.Node {
	out := map[string]*design.Node{}
	var walk func(n *design.Node)
	walk = func(n *design.Node) {
		if n == nil {
			return
		}
		out[n.ID] = n
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, c := range page.Children {
		walk(c)
	}
	return out
}

func formatNum(v float64) string {
	r := math.Round(v*100) / 100
	if r == math.Trunc(r) {
		return strconv.FormatInt(int64(r), 10)
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

func formatPx(v float64) string { return formatNum(v) + "px" }

// nodeToCSSProps converts a design.Node's editable visual & layout properties
// into canonical CSS declarations for minimal patching.
func nodeToCSSProps(n *design.Node) map[string]string {
	props := map[string]string{}
	if n.Width > 0 && n.SizingX != "hug" && n.SizingX != "fill" {
		props["width"] = formatPx(n.Width)
	}
	if n.Height > 0 && n.SizingY != "hug" && n.SizingY != "fill" && (n.Type != design.TypeText || n.AutoResize == "none") {
		props["height"] = formatPx(n.Height)
	}
	if n.Opacity != nil && *n.Opacity < 1 {
		props["opacity"] = formatNum(*n.Opacity)
	}
	if n.Radius != nil {
		c := n.Radius.Corners
		if n.Radius.Each {
			props["border-radius"] = fmt.Sprintf("%s %s %s %s", formatPx(c[0]), formatPx(c[1]), formatPx(c[2]), formatPx(c[3]))
		} else if c[0] > 0 {
			props["border-radius"] = formatPx(c[0])
		}
	}

	// Solid fill color.
	for i := len(n.Fills) - 1; i >= 0; i-- {
		f := n.Fills[i]
		if f.Visible != nil && !*f.Visible {
			continue
		}
		if f.Type == "solid" && f.Color != "" {
			if n.Type == design.TypeText {
				props["color"] = strings.ToLower(f.Color)
			} else if n.Type != design.TypeImage {
				props["background"] = strings.ToLower(f.Color)
			}
			break
		}
	}

	if n.Type == design.TypeText {
		if n.Font != nil {
			if n.Font.Family != "" {
				props["font-family"] = fmt.Sprintf("'%s', sans-serif", n.Font.Family)
			}
			if n.Font.Size > 0 {
				props["font-size"] = formatPx(n.Font.Size)
			}
			if n.Font.Weight > 0 {
				props["font-weight"] = strconv.Itoa(n.Font.Weight)
			}
			if n.Font.Style == "italic" {
				props["font-style"] = "italic"
			}
		}
		if n.LineHeight != nil && *n.LineHeight > 0 {
			props["line-height"] = formatPx(*n.LineHeight)
		}
		if n.LetterSpacing != nil && *n.LetterSpacing != 0 {
			props["letter-spacing"] = formatPx(*n.LetterSpacing)
		}
		if n.Align == "left" || n.Align == "center" || n.Align == "right" {
			props["text-align"] = n.Align
		}
	}

	if l := n.Layout; l != nil {
		props["display"] = "flex"
		if l.Dir != "" {
			props["flex-direction"] = l.Dir
		}
		if l.Gap >= 0 {
			props["gap"] = formatPx(l.Gap)
		}
		if l.Pad != (design.Pad{}) {
			props["padding"] = fmt.Sprintf("%s %s %s %s", formatPx(l.Pad[0]), formatPx(l.Pad[1]), formatPx(l.Pad[2]), formatPx(l.Pad[3]))
		}
		if jc := map[string]string{"start": "flex-start", "center": "center", "end": "flex-end", "between": "space-between"}[l.Main]; jc != "" {
			props["justify-content"] = jc
		}
		if ai := map[string]string{"start": "flex-start", "center": "center", "end": "flex-end", "stretch": "stretch"}[l.Cross]; ai != "" {
			props["align-items"] = ai
		}
	}
	return props
}
