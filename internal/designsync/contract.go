package designsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/design"
)

// ErrNoContracts is returned when check_contract runs with no approved baseline.
var ErrNoContracts = errors.New("no approved pixel contracts found for this design page")

// ApproveContractOptions configures saving an approved pixel contract.
type ApproveContractOptions struct {
	DesignFile string        `json:"design_file"`
	PageID     string        `json:"page_id,omitempty"`
	Viewports  []Viewport    `json:"viewports,omitempty"`
	Tolerance  DiffTolerance `json:"tolerance,omitempty"`
	AppURL     string        `json:"app_url,omitempty"`
	// FromApp captures the live AppURL as the approved baseline instead of
	// rendering the design document's SVG/HTML.
	FromApp bool `json:"from_app,omitempty"`
}

// CheckContractOptions configures comparing a running app against approved
// pixel contracts.
type CheckContractOptions struct {
	DesignFile string         `json:"design_file"`
	PageID     string         `json:"page_id,omitempty"`
	AppURL     string         `json:"app_url,omitempty"`
	Viewports  []Viewport     `json:"viewports,omitempty"`
	Tolerance  *DiffTolerance `json:"tolerance,omitempty"`
}

var safeSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func sanitizeSegment(s, fallback string) string {
	s = strings.TrimSpace(s)
	if safeSegment.MatchString(s) && !strings.Contains(s, "..") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-.")
	if out == "" {
		return fallback
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func (e *Engine) capturer() PageCapturer {
	if e.Capturer != nil {
		return e.Capturer
	}
	return NewBrowserCapturer()
}

func (e *Engine) pageContractsDir(designFile, pageID string) (string, error) {
	if !design.ValidName(designFile) {
		return "", fmt.Errorf("invalid design file name %q", designFile)
	}
	return filepath.Join(e.Root, filepath.FromSlash(ContractsDir), designFile, sanitizeSegment(pageID, "page")), nil
}

// ApproveContract renders the design state (or live app when FromApp is true)
// at each requested viewport and stores the PNG baseline and contract metadata.
func (e *Engine) ApproveContract(ctx context.Context, opts ApproveContractOptions) ([]Contract, error) {
	if !design.ValidName(opts.DesignFile) {
		return nil, fmt.Errorf("invalid design file name %q", opts.DesignFile)
	}
	doc, rev, err := e.Store.Load(opts.DesignFile)
	if err != nil {
		return nil, fmt.Errorf("load design %q: %w", opts.DesignFile, err)
	}
	page, err := selectPage(doc, opts.PageID)
	if err != nil {
		return nil, err
	}
	viewports := opts.Viewports
	if len(viewports) == 0 {
		viewports = DefaultViewports()
	}
	tol := opts.Tolerance.Normalize()

	appURL := strings.TrimSpace(opts.AppURL)
	if appURL == "" {
		if m, mErr := e.LoadManifest(opts.DesignFile); mErr == nil {
			appURL = m.AppURL
		}
	}

	var designHTML string
	if !opts.FromApp {
		designHTML, err = RenderDesignHTML(doc, page.ID)
		if err != nil {
			return nil, err
		}
	} else if appURL == "" {
		return nil, errors.New("app_url is required when approving a contract from the running app")
	}

	pageDir, err := e.pageContractsDir(opts.DesignFile, page.ID)
	if err != nil {
		return nil, err
	}
	cap := e.capturer()
	pageHash := design.PageHash(page)
	approvedAt := e.now().Unix()

	var saved []Contract
	for _, vp := range viewports {
		if vp.Width <= 0 || vp.Height <= 0 {
			return nil, fmt.Errorf("invalid viewport %q (%dx%d)", vp.Name, vp.Width, vp.Height)
		}
		vpName := sanitizeSegment(vp.Name, fmt.Sprintf("%dx%d", vp.Width, vp.Height))
		vp.Name = vpName

		var pngBytes []byte
		if opts.FromApp {
			pngBytes, err = cap.CaptureURL(ctx, appURL, vp)
		} else {
			pngBytes, err = CaptureHTML(ctx, cap, designHTML, vp)
		}
		if err != nil {
			return nil, fmt.Errorf("capture baseline for viewport %s: %w", vp.Name, err)
		}

		vpDir := filepath.Join(pageDir, vpName)
		if err := os.MkdirAll(vpDir, 0o755); err != nil {
			return nil, err
		}
		baselineAbs := filepath.Join(vpDir, "baseline.png")
		if err := os.WriteFile(baselineAbs, pngBytes, 0o644); err != nil {
			return nil, err
		}
		baselineRel, _ := filepath.Rel(e.Root, baselineAbs)
		baselineRel = filepath.ToSlash(baselineRel)

		contract := Contract{
			Version:        ManifestVersion,
			DesignFile:     opts.DesignFile,
			PageID:         page.ID,
			Viewport:       vp,
			Tolerance:      tol,
			DesignRev:      rev,
			PageHash:       pageHash,
			AppURL:         appURL,
			BaselinePath:   baselineRel,
			BaselineSHA256: HashBytes(pngBytes),
			ApprovedAt:     approvedAt,
		}
		metaBytes, err := json.MarshalIndent(contract, "", "  ")
		if err != nil {
			return nil, err
		}
		metaBytes = append(metaBytes, '\n')
		if err := os.WriteFile(filepath.Join(vpDir, "contract.json"), metaBytes, 0o644); err != nil {
			return nil, err
		}
		saved = append(saved, contract)
	}
	return saved, nil
}

// ListContracts returns all stored pixel contracts for a design file and page.
func (e *Engine) ListContracts(designFile, pageID string) ([]Contract, error) {
	if pageID == "" {
		if doc, _, err := e.Store.Load(designFile); err == nil && len(doc.Pages) > 0 {
			pageID = doc.Pages[0].ID
		}
	}
	pageDir, err := e.pageContractsDir(designFile, pageID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(pageDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Contract
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(pageDir, entry.Name(), "contract.json"))
		if err != nil {
			continue
		}
		var c Contract
		if err := json.Unmarshal(raw, &c); err == nil {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Viewport.Name < out[j].Viewport.Name })
	return out, nil
}

// LoadLastCheck returns the most recent persisted ContractCheckReport for a page.
func (e *Engine) LoadLastCheck(designFile, pageID string) (*ContractCheckReport, error) {
	pageDir, err := e.pageContractsDir(designFile, pageID)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(pageDir, "last_check.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var report ContractCheckReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, err
	}
	return &report, nil
}

// CheckContract renders the running web app at every approved contract's
// viewport, runs perceptual diff with anti-aliasing tolerance, saves diff
// artifacts, and returns an evaluator-friendly ContractCheckReport.
func (e *Engine) CheckContract(ctx context.Context, opts CheckContractOptions) (*ContractCheckReport, error) {
	if !design.ValidName(opts.DesignFile) {
		return nil, fmt.Errorf("invalid design file name %q", opts.DesignFile)
	}
	pageID := opts.PageID
	if pageID == "" {
		if m, err := e.LoadManifest(opts.DesignFile); err == nil && m.PageID != "" {
			pageID = m.PageID
		} else if doc, _, err := e.Store.Load(opts.DesignFile); err == nil && len(doc.Pages) > 0 {
			pageID = doc.Pages[0].ID
		}
	}
	contracts, err := e.ListContracts(opts.DesignFile, pageID)
	if err != nil {
		return nil, err
	}
	if len(contracts) == 0 {
		return nil, ErrNoContracts
	}

	// Filter to requested viewports if specified.
	if len(opts.Viewports) > 0 {
		want := map[string]bool{}
		for _, vp := range opts.Viewports {
			want[sanitizeSegment(vp.Name, fmt.Sprintf("%dx%d", vp.Width, vp.Height))] = true
		}
		var filtered []Contract
		for _, c := range contracts {
			if want[c.Viewport.Name] {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) == 0 {
			return nil, fmt.Errorf("none of the requested viewports have an approved contract")
		}
		contracts = filtered
	}

	appURL := strings.TrimSpace(opts.AppURL)
	if appURL == "" {
		if m, err := e.LoadManifest(opts.DesignFile); err == nil && m.AppURL != "" {
			appURL = m.AppURL
		}
	}
	if appURL == "" {
		appURL = contracts[0].AppURL
	}
	if appURL == "" {
		return nil, errors.New("app_url is required to check a pixel contract")
	}

	pageDir, err := e.pageContractsDir(opts.DesignFile, pageID)
	if err != nil {
		return nil, err
	}
	cap := e.capturer()
	allPassed := true
	passedCount := 0
	effectiveTol := contracts[0].Tolerance.Normalize()
	if opts.Tolerance != nil {
		effectiveTol = opts.Tolerance.Normalize()
	}

	results := make([]ViewportCheckResult, 0, len(contracts))
	for _, contract := range contracts {
		tol := contract.Tolerance.Normalize()
		if opts.Tolerance != nil {
			tol = opts.Tolerance.Normalize()
		}
		vpDir := filepath.Join(pageDir, contract.Viewport.Name)
		baselineBytes, err := os.ReadFile(filepath.Join(vpDir, "baseline.png"))
		if err != nil {
			allPassed = false
			results = append(results, ViewportCheckResult{
				Viewport:     contract.Viewport,
				Passed:       false,
				BaselinePath: contract.BaselinePath,
				Error:        fmt.Sprintf("read baseline: %v", err),
			})
			continue
		}

		actualBytes, err := cap.CaptureURL(ctx, appURL, contract.Viewport)
		if err != nil {
			allPassed = false
			results = append(results, ViewportCheckResult{
				Viewport:     contract.Viewport,
				Passed:       false,
				BaselinePath: contract.BaselinePath,
				Error:        fmt.Sprintf("capture live app: %v", err),
			})
			continue
		}

		diff, err := CompareImages(baselineBytes, actualBytes, tol)
		if err != nil {
			allPassed = false
			results = append(results, ViewportCheckResult{
				Viewport:     contract.Viewport,
				Passed:       false,
				BaselinePath: contract.BaselinePath,
				Error:        fmt.Sprintf("compare images: %v", err),
			})
			continue
		}

		actualAbs := filepath.Join(vpDir, "last_actual.png")
		diffAbs := filepath.Join(vpDir, "last_diff.png")
		_ = os.WriteFile(actualAbs, actualBytes, 0o644)
		_ = os.WriteFile(diffAbs, diff.DiffPNG, 0o644)

		actualRel, _ := filepath.Rel(e.Root, actualAbs)
		diffRel, _ := filepath.Rel(e.Root, diffAbs)

		if diff.Passed {
			passedCount++
		} else {
			allPassed = false
		}

		results = append(results, ViewportCheckResult{
			Viewport:        contract.Viewport,
			Passed:          diff.Passed,
			DiffPercent:     diff.DiffPercent,
			DiffPixels:      diff.DiffPixels,
			TotalPixels:     diff.TotalPixels,
			AAPixelsIgnored: diff.AAPixelsIgnored,
			MaxDeltaE:       diff.MaxDeltaE,
			BaselinePath:    contract.BaselinePath,
			ActualPath:      filepath.ToSlash(actualRel),
			DiffImagePath:   filepath.ToSlash(diffRel),
			Regions:         diff.Regions,
		})
	}

	summary := fmt.Sprintf("PASS: %d/%d viewports within %.2f%% perceptual tolerance", passedCount, len(results), effectiveTol.MaxDiffPercent)
	if !allPassed {
		summary = fmt.Sprintf("FAIL: %d/%d viewports passed (tolerance %.2f%%)", passedCount, len(results), effectiveTol.MaxDiffPercent)
	}

	report := &ContractCheckReport{
		Passed:     allPassed,
		DesignFile: opts.DesignFile,
		PageID:     pageID,
		AppURL:     appURL,
		CheckedAt:  e.now().Unix(),
		Tolerance:  effectiveTol,
		Summary:    summary,
		Viewports:  results,
	}

	if raw, err := json.MarshalIndent(report, "", "  "); err == nil {
		raw = append(raw, '\n')
		_ = os.WriteFile(filepath.Join(pageDir, "last_check.json"), raw, 0o644)
	}

	return report, nil
}
