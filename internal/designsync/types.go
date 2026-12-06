// Package designsync implements two-way synchronization between Atlas Design
// Studio documents (internal/design) and live web application source code
// (HTML/CSS and React JSX/TSX), together with a Chromium-backed Pixel Contract
// Guard that detects visual drift beyond a perceptual tolerance.
package designsync

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SyncDir is where link manifests live under a project root.
const SyncDir = ".atlas/design/sync"

// ContractsDir is where approved pixel contracts and check artifacts live.
const ContractsDir = ".atlas/design/contracts"

// ManifestVersion is the schema version for persisted link manifests.
const ManifestVersion = 1

// Framework identifies a supported web source framework for two-way sync.
type Framework string

const (
	// FrameworkHTML represents plain HTML (.html, .htm) paired with CSS (.css).
	FrameworkHTML Framework = "html"
	// FrameworkReact represents React JSX/TSX (.jsx, .tsx) paired with CSS (.css).
	FrameworkReact Framework = "react"
)

// SyncOrigin records which side initiated a sync write so watchers do not echo.
type SyncOrigin string

const (
	OriginLink   SyncOrigin = "link"
	OriginCanvas SyncOrigin = "canvas"
	OriginCode   SyncOrigin = "code"
)

// ErrUnsupportedFramework is returned when a file uses an unsupported extension
// or framework. Unsupported files are reported explicitly and never modified.
var ErrUnsupportedFramework = errors.New("unsupported framework or file type")

// ErrNotLinked is returned when sync is attempted for a design without a link.
var ErrNotLinked = errors.New("design file is not linked to source code")

// ErrConflict is returned when uncommitted user edits conflict with a push.
var ErrConflict = errors.New("uncommitted source edits conflict with canvas changes")

// UnsupportedFile explains why a file cannot be synced.
type UnsupportedFile struct {
	Path   string `json:"path"`
	Ext    string `json:"ext"`
	Reason string `json:"reason"`
}

// NodeMapping links one design.Node ID to its markup element and style rule.
type NodeMapping struct {
	NodeID      string `json:"node_id"`
	NodeName    string `json:"node_name"`
	NodeType    string `json:"node_type"`
	MarkupFile  string `json:"markup_file"`
	StyleFile   string `json:"style_file,omitempty"`
	Selector    string `json:"selector,omitempty"`
	ClassName   string `json:"class_name,omitempty"`
	AttributeID string `json:"attribute_id,omitempty"`
	MarkupLine  int    `json:"markup_line,omitempty"`
	StyleLine   int    `json:"style_line,omitempty"`
}

// LinkManifest persists the mapping between a design file/page and source files.
type LinkManifest struct {
	Version      int               `json:"version"`
	DesignFile   string            `json:"design_file"`
	PageID       string            `json:"page_id"`
	Framework    Framework         `json:"framework"`
	MarkupFiles  []string          `json:"markup_files"`
	StyleFiles   []string          `json:"style_files,omitempty"`
	AppURL       string            `json:"app_url,omitempty"`
	Entries      []NodeMapping     `json:"entries"`
	BaseHashes   map[string]string `json:"base_hashes"`
	DesignRev    string            `json:"design_rev"`
	SyncRevision int64             `json:"sync_revision"`
	LastOrigin   SyncOrigin        `json:"last_origin"`
	UpdatedAt    int64             `json:"updated_at"`
}

// Conflict describes a detected conflict between canvas edits and uncommitted
// user edits in source code.
type Conflict struct {
	File        string `json:"file"`
	NodeID      string `json:"node_id,omitempty"`
	Property    string `json:"property,omitempty"`
	CanvasValue string `json:"canvas_value,omitempty"`
	CodeValue   string `json:"code_value,omitempty"`
	Message     string `json:"message"`
}

// FilePatch summarizes the minimal edits applied to one source file.
type FilePatch struct {
	File         string   `json:"file"`
	Edits        int      `json:"edits"`
	ChangedProps []string `json:"changed_props,omitempty"`
	UnifiedDiff  string   `json:"unified_diff,omitempty"`
}

// SyncResult reports the outcome of a link, push_canvas, or pull_code action.
type SyncResult struct {
	Action           string            `json:"action"`
	DesignFile       string            `json:"design_file"`
	PageID           string            `json:"page_id,omitempty"`
	Framework        Framework         `json:"framework,omitempty"`
	SyncRevision     int64             `json:"sync_revision"`
	Origin           SyncOrigin        `json:"origin,omitempty"`
	MappedNodes      int               `json:"mapped_nodes"`
	UpdatedNodes     []string          `json:"updated_nodes,omitempty"`
	Patches          []FilePatch       `json:"patches,omitempty"`
	Conflicts        []Conflict        `json:"conflicts,omitempty"`
	UnsupportedFiles []UnsupportedFile `json:"unsupported_files,omitempty"`
	NoOp             bool              `json:"no_op,omitempty"`
}

// Viewport defines a named capture size for the Pixel Contract Guard.
type Viewport struct {
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// DefaultViewports returns the standard desktop and mobile contract viewports.
func DefaultViewports() []Viewport {
	return []Viewport{
		{Name: "desktop", Width: 1440, Height: 900},
		{Name: "mobile", Width: 390, Height: 844},
	}
}

// DiffTolerance configures perceptual diff pass/fail thresholds.
type DiffTolerance struct {
	// MaxDiffPercent is the maximum percentage of non-AA differing pixels (0..100).
	MaxDiffPercent float64 `json:"max_diff_percent"`
	// MaxRegionDiffPercent is the maximum percentage of differing pixels in any
	// single grid region (0..100). Zero disables per-region override.
	MaxRegionDiffPercent float64 `json:"max_region_diff_percent,omitempty"`
	// PixelDeltaE is the CIEDE2000 threshold below which two pixels are
	// perceptually indistinguishable (default 2.5).
	PixelDeltaE float64 `json:"pixel_delta_e"`
	// IgnoreAntiAliasing skips single-pixel high-contrast edge blends.
	IgnoreAntiAliasing bool `json:"ignore_anti_aliasing"`
	// RegionGrid splits the viewport into RegionGrid x RegionGrid regions.
	RegionGrid int `json:"region_grid"`
}

// DefaultTolerance returns sensible perceptual diff defaults.
func DefaultTolerance() DiffTolerance {
	return DiffTolerance{
		MaxDiffPercent:       0.5,
		MaxRegionDiffPercent: 2.0,
		PixelDeltaE:          2.5,
		IgnoreAntiAliasing:   true,
		RegionGrid:           4,
	}
}

// Normalize fills zero-value fields with defaults.
func (t DiffTolerance) Normalize() DiffTolerance {
	def := DefaultTolerance()
	if t.MaxDiffPercent <= 0 {
		t.MaxDiffPercent = def.MaxDiffPercent
	}
	if t.PixelDeltaE <= 0 {
		t.PixelDeltaE = def.PixelDeltaE
	}
	if t.RegionGrid <= 0 {
		t.RegionGrid = def.RegionGrid
	}
	return t
}

// DiffRegion reports perceptual diff metrics for one rectangular region.
type DiffRegion struct {
	Name        string  `json:"name"`
	X           int     `json:"x"`
	Y           int     `json:"y"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	DiffPixels  int     `json:"diff_pixels"`
	TotalPixels int     `json:"total_pixels"`
	DiffPercent float64 `json:"diff_percent"`
	MaxDeltaE   float64 `json:"max_delta_e"`
	Passed      bool    `json:"passed"`
}

// DiffResult holds the full output of comparing two images.
type DiffResult struct {
	Passed          bool         `json:"passed"`
	Width           int          `json:"width"`
	Height          int          `json:"height"`
	TotalPixels     int          `json:"total_pixels"`
	DiffPixels      int          `json:"diff_pixels"`
	AAPixelsIgnored int          `json:"aa_pixels_ignored"`
	DiffPercent     float64      `json:"diff_percent"`
	MaxDeltaE       float64      `json:"max_delta_e"`
	MeanDeltaE      float64      `json:"mean_delta_e"`
	Regions         []DiffRegion `json:"regions"`
	DiffPNG         []byte       `json:"-"`
}

// Contract stores an approved visual baseline for one page and viewport.
type Contract struct {
	Version        int           `json:"version"`
	DesignFile     string        `json:"design_file"`
	PageID         string        `json:"page_id"`
	Viewport       Viewport      `json:"viewport"`
	Tolerance      DiffTolerance `json:"tolerance"`
	DesignRev      string        `json:"design_rev"`
	PageHash       string        `json:"page_hash"`
	AppURL         string        `json:"app_url,omitempty"`
	BaselinePath   string        `json:"baseline_path"`
	BaselineSHA256 string        `json:"baseline_sha256"`
	ApprovedAt     int64         `json:"approved_at"`
}

// ViewportCheckResult is the contract check outcome for one viewport.
type ViewportCheckResult struct {
	Viewport        Viewport     `json:"viewport"`
	Passed          bool         `json:"passed"`
	DiffPercent     float64      `json:"diff_percent"`
	DiffPixels      int          `json:"diff_pixels"`
	TotalPixels     int          `json:"total_pixels"`
	AAPixelsIgnored int          `json:"aa_pixels_ignored"`
	MaxDeltaE       float64      `json:"max_delta_e"`
	BaselinePath    string       `json:"baseline_path,omitempty"`
	ActualPath      string       `json:"actual_path,omitempty"`
	DiffImagePath   string       `json:"diff_image_path,omitempty"`
	Regions         []DiffRegion `json:"regions,omitempty"`
	Error           string       `json:"error,omitempty"`
}

// ContractCheckReport is the evaluator-friendly JSON result of check_contract.
type ContractCheckReport struct {
	Passed     bool                  `json:"passed"`
	DesignFile string                `json:"design_file"`
	PageID     string                `json:"page_id"`
	AppURL     string                `json:"app_url"`
	CheckedAt  int64                 `json:"checked_at"`
	Tolerance  DiffTolerance         `json:"tolerance"`
	Summary    string                `json:"summary"`
	Viewports  []ViewportCheckResult `json:"viewports"`
}

// StatusReport summarizes sync state and contract health for a design file.
type StatusReport struct {
	Linked        bool                 `json:"linked"`
	DesignFile    string               `json:"design_file"`
	Manifest      *LinkManifest        `json:"manifest,omitempty"`
	State         string               `json:"state"` // "unlinked", "synced", "canvas_ahead", "code_ahead", "conflict"
	Conflicts     []Conflict           `json:"conflicts,omitempty"`
	Contracts     []Contract           `json:"contracts,omitempty"`
	LastCheck     *ContractCheckReport `json:"last_check,omitempty"`
	WatcherActive bool                 `json:"watcher_active"`
}

// DetectFramework classifies a source file path into a supported Framework or
// returns an UnsupportedFile error description. CSS files return "" with nil
// error because CSS is valid alongside either HTML or React.
func DetectFramework(path string) (Framework, *UnsupportedFile) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".html", ".htm":
		return FrameworkHTML, nil
	case ".jsx", ".tsx":
		return FrameworkReact, nil
	case ".css":
		return "", nil
	default:
		reason := fmt.Sprintf("extension %q is not supported; supported frameworks are plain HTML/CSS (.html, .htm, .css) and React JSX/TSX (.jsx, .tsx, .css)", ext)
		if ext == "" {
			reason = "file has no extension; supported frameworks are plain HTML/CSS (.html, .htm, .css) and React JSX/TSX (.jsx, .tsx, .css)"
		}
		return "", &UnsupportedFile{Path: filepath.ToSlash(path), Ext: ext, Reason: reason}
	}
}

// IsStyleFile reports whether path is a supported CSS stylesheet.
func IsStyleFile(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".css")
}

// IsMarkupFile reports whether path is a supported HTML, JSX, or TSX file.
func IsMarkupFile(path string) bool {
	fw, unsup := DetectFramework(path)
	return unsup == nil && fw != ""
}

// HashBytes returns the lowercase hex SHA-256 digest of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashFile returns the SHA-256 hex digest of a file on disk.
func HashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return HashBytes(data), nil
}

// ResolveInsideRoot resolves rel against root and rejects paths outside root.
func ResolveInsideRoot(root, rel string) (string, string, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(rel) == "" {
		return "", "", errors.New("root and path are required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	target := rel
	if !filepath.IsAbs(target) {
		target = filepath.Join(absRoot, filepath.FromSlash(target))
	}
	target = filepath.Clean(target)
	relOut, err := filepath.Rel(absRoot, target)
	if err != nil || relOut == "." || relOut == ".." || strings.HasPrefix(relOut, ".."+string(filepath.Separator)) || filepath.IsAbs(relOut) {
		return "", "", fmt.Errorf("path %q escapes project root", rel)
	}
	return target, filepath.ToSlash(relOut), nil
}
