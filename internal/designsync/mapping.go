package designsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

// LinkOptions configures linking a design file to web source files.
type LinkOptions struct {
	DesignFile string   `json:"design_file"`
	PageID     string   `json:"page_id,omitempty"`
	Files      []string `json:"files"`
	AppURL     string   `json:"app_url,omitempty"`
}

// Engine coordinates design <-> code sync and pixel contract verification for
// one project root.
type Engine struct {
	Root     string
	Store    *design.Store
	Capturer PageCapturer
	Now      func() time.Time
}

// NewEngine creates a sync engine for the project at root.
func NewEngine(root string) *Engine {
	return &Engine{
		Root:  root,
		Store: design.NewStore(root),
		Now:   time.Now,
	}
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// ManifestPath returns the on-disk path of the link manifest for designFile.
func (e *Engine) ManifestPath(designFile string) (string, error) {
	if !design.ValidName(designFile) {
		return "", fmt.Errorf("invalid design file name %q", designFile)
	}
	return filepath.Join(e.Root, filepath.FromSlash(SyncDir), designFile+".json"), nil
}

// LoadManifest reads the persisted link manifest for designFile.
func (e *Engine) LoadManifest(designFile string) (*LinkManifest, error) {
	path, err := e.ManifestPath(designFile)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotLinked
	}
	if err != nil {
		return nil, err
	}
	var m LinkManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("corrupt sync manifest %s: %w", path, err)
	}
	if m.BaseHashes == nil {
		m.BaseHashes = map[string]string{}
	}
	return &m, nil
}

// SaveManifest writes m atomically to .atlas/design/sync/<design>.json.
func (e *Engine) SaveManifest(m *LinkManifest) error {
	path, err := e.ManifestPath(m.DesignFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Link discovers element-to-node mappings between a design document and the
// specified source files, validates framework support, and persists the manifest.
func (e *Engine) Link(opts LinkOptions) (*SyncResult, error) {
	if !design.ValidName(opts.DesignFile) {
		return nil, fmt.Errorf("invalid design file name %q", opts.DesignFile)
	}
	if len(opts.Files) == 0 {
		return nil, errors.New("at least one source file is required to link")
	}
	doc, rev, err := e.Store.Load(opts.DesignFile)
	if err != nil {
		return nil, fmt.Errorf("load design %q: %w", opts.DesignFile, err)
	}
	page, err := selectPage(doc, opts.PageID)
	if err != nil {
		return nil, err
	}

	var (
		markupFiles []string
		styleFiles  []string
		unsupported []UnsupportedFile
		framework   Framework
	)
	seen := map[string]bool{}
	for _, f := range opts.Files {
		abs, rel, err := ResolveInsideRoot(e.Root, f)
		if err != nil {
			return nil, err
		}
		if seen[rel] {
			continue
		}
		seen[rel] = true
		if _, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("source file %q: %w", rel, err)
		}
		fw, unsup := DetectFramework(rel)
		if unsup != nil {
			unsupported = append(unsupported, *unsup)
			continue
		}
		if IsStyleFile(rel) {
			styleFiles = append(styleFiles, rel)
			continue
		}
		if framework == "" {
			framework = fw
		} else if framework != fw {
			unsupported = append(unsupported, UnsupportedFile{
				Path:   rel,
				Ext:    strings.ToLower(filepath.Ext(rel)),
				Reason: fmt.Sprintf("cannot mix %s and %s markup files in one link", framework, fw),
			})
			continue
		}
		markupFiles = append(markupFiles, rel)
	}

	if len(unsupported) > 0 {
		return &SyncResult{
			Action:           "link",
			DesignFile:       opts.DesignFile,
			PageID:           page.ID,
			UnsupportedFiles: unsupported,
		}, fmt.Errorf("%w: %s", ErrUnsupportedFramework, unsupported[0].Reason)
	}
	if len(markupFiles) == 0 {
		return nil, errors.New("at least one HTML, JSX, or TSX markup file is required")
	}

	sort.Strings(markupFiles)
	sort.Strings(styleFiles)

	// Parse all markup and CSS files and compute base hashes.
	baseHashes := map[string]string{}
	type parsedMarkup struct {
		rel  string
		els  []MarkupElement
		data []byte
	}
	type parsedStyle struct {
		rel    string
		blocks []CSSRuleBlock
		data   []byte
	}
	var markups []parsedMarkup
	for _, rel := range markupFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		baseHashes[rel] = HashBytes(data)
		markups = append(markups, parsedMarkup{rel: rel, els: ParseMarkup(string(data), framework), data: data})
	}
	var styles []parsedStyle
	for _, rel := range styleFiles {
		abs := filepath.Join(e.Root, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			return nil, err
		}
		baseHashes[rel] = HashBytes(data)
		styles = append(styles, parsedStyle{rel: rel, blocks: ParseCSS(string(data)), data: data})
	}

	// Walk design page nodes and resolve mappings.
	var entries []NodeMapping
	var walk func(n *design.Node)
	walk = func(n *design.Node) {
		if n == nil {
			return
		}
		expectedCls := NodeClassName(n)
		var matchedEl *MarkupElement
		var matchedFile string
		for mi := range markups {
			for ei := range markups[mi].els {
				el := &markups[mi].els[ei]
				if el.AtlasID == n.ID {
					matchedEl = el
					matchedFile = markups[mi].rel
					break
				}
			}
			if matchedEl != nil {
				break
			}
		}
		// Fallback: match by generated className or -<nodeID> suffix.
		if matchedEl == nil {
			suffix := "-" + classAttrClean.ReplaceAllString(n.ID, "")
			for mi := range markups {
				for ei := range markups[mi].els {
					el := &markups[mi].els[ei]
					for _, tok := range strings.Fields(el.ClassName) {
						if tok == expectedCls || (len(suffix) > 1 && strings.HasSuffix(tok, suffix)) {
							matchedEl = el
							matchedFile = markups[mi].rel
							break
						}
					}
					if matchedEl != nil {
						break
					}
				}
				if matchedEl != nil {
					break
				}
			}
		}

		if matchedEl != nil {
			var candidates []string
			candidates = append(candidates, fmt.Sprintf(`[data-atlas-id="%s"]`, n.ID))
			candidates = append(candidates, fmt.Sprintf(`[data-atlas-id='%s']`, n.ID))
			primaryClass := ""
			for _, tok := range strings.Fields(matchedEl.ClassName) {
				if primaryClass == "" {
					primaryClass = tok
				}
				candidates = append(candidates, "."+tok)
			}
			if expectedCls != "" {
				candidates = append(candidates, "."+expectedCls)
			}

			var styleFile, selector string
			var styleLine int
			for si := range styles {
				if rule := FindCSSRule(styles[si].blocks, candidates...); rule != nil {
					styleFile = styles[si].rel
					// Pick the exact matching selector from the rule.
					for _, cand := range candidates {
						for _, s := range rule.Selectors {
							if s == cand {
								selector = s
								break
							}
						}
						if selector != "" {
							break
						}
					}
					if selector == "" {
						selector = rule.Selector
					}
					styleLine = rule.Line
					break
				}
			}

			entries = append(entries, NodeMapping{
				NodeID:      n.ID,
				NodeName:    n.Name,
				NodeType:    string(n.Type),
				MarkupFile:  matchedFile,
				StyleFile:   styleFile,
				Selector:    selector,
				ClassName:   primaryClass,
				AttributeID: matchedEl.AtlasID,
				MarkupLine:  matchedEl.Line,
				StyleLine:   styleLine,
			})
		}

		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, root := range page.Children {
		walk(root)
	}

	var nextRev int64 = 1
	if existing, err := e.LoadManifest(opts.DesignFile); err == nil {
		nextRev = existing.SyncRevision + 1
	}

	manifest := &LinkManifest{
		Version:      ManifestVersion,
		DesignFile:   opts.DesignFile,
		PageID:       page.ID,
		Framework:    framework,
		MarkupFiles:  markupFiles,
		StyleFiles:   styleFiles,
		AppURL:       strings.TrimSpace(opts.AppURL),
		Entries:      entries,
		BaseHashes:   baseHashes,
		DesignRev:    rev,
		SyncRevision: nextRev,
		LastOrigin:   OriginLink,
		UpdatedAt:    e.now().Unix(),
	}
	if err := e.SaveManifest(manifest); err != nil {
		return nil, err
	}
	NotifyLinked(e.Root, opts.DesignFile)

	return &SyncResult{
		Action:       "link",
		DesignFile:   opts.DesignFile,
		PageID:       page.ID,
		Framework:    framework,
		SyncRevision: manifest.SyncRevision,
		Origin:       OriginLink,
		MappedNodes:  len(entries),
	}, nil
}

// Unlink removes the link manifest for designFile and stops any active watcher.
func (e *Engine) Unlink(designFile string) error {
	path, err := e.ManifestPath(designFile)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			NotifyUnlinked(e.Root, designFile)
			return ErrNotLinked
		}
		return err
	}
	NotifyUnlinked(e.Root, designFile)
	return nil
}

func selectPage(doc *design.Doc, pageID string) (*design.Page, error) {
	if doc == nil || len(doc.Pages) == 0 {
		return nil, errors.New("design document has no pages")
	}
	if pageID == "" {
		return doc.Pages[0], nil
	}
	for _, p := range doc.Pages {
		if p.ID == pageID {
			return p, nil
		}
	}
	return nil, fmt.Errorf("page %q not found in design document", pageID)
}
