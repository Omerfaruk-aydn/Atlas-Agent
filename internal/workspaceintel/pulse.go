// Package workspaceintel collects bounded, live signals from the workspace:
// Git branch/dirty paths, active LSP errors/warnings, recently read session
// files, and cross-file reverse dependents from the engineering project map.
package workspaceintel

import (
	"cmp"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-powernap/pkg/lsp/protocol"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
)

const (
	defaultGitTimeout = 1500 * time.Millisecond
	maxPulsePaths     = 12
	maxPulseDiags     = 10
	maxDiagMessageLen = 140
)

// GitPulse holds a bounded snapshot of git branch and working tree state.
type GitPulse struct {
	Branch     string   `json:"branch,omitempty"`
	Upstream   string   `json:"upstream,omitempty"`
	Ahead      int      `json:"ahead,omitempty"`
	Behind     int      `json:"behind,omitempty"`
	Staged     []string `json:"staged,omitempty"`
	Modified   []string `json:"modified,omitempty"`
	Untracked  []string `json:"untracked,omitempty"`
	Conflicted []string `json:"conflicted,omitempty"`
	TotalDirty int      `json:"total_dirty,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// DirtyPaths returns sorted, deduplicated slash-normalized paths touched in
// the working tree.
func (g *GitPulse) DirtyPaths() []string {
	if g == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, group := range [][]string{g.Conflicted, g.Staged, g.Modified, g.Untracked} {
		for _, p := range group {
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// DiagnosticItem is a single bounded error or warning from an active LSP.
type DiagnosticItem struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

// DiagnosticsPulse summarizes currently cached LSP errors and warnings.
type DiagnosticsPulse struct {
	ErrorCount   int              `json:"error_count,omitempty"`
	WarningCount int              `json:"warning_count,omitempty"`
	Items        []DiagnosticItem `json:"items,omitempty"`
	Truncated    bool             `json:"truncated,omitempty"`
}

// Pulse combines live workspace telemetry into one bounded snapshot.
type Pulse struct {
	CapturedAt    int64             `json:"captured_at"`
	Git           *GitPulse         `json:"git,omitempty"`
	Diagnostics   *DiagnosticsPulse `json:"diagnostics,omitempty"`
	RecentFiles   []string          `json:"recent_files,omitempty"`
	ImpactedFiles []string          `json:"impacted_files,omitempty"`
	Truncated     bool              `json:"truncated,omitempty"`
}

// Signals exposes fast path membership sets for task context ranking.
type Signals struct {
	Dirty      map[string]bool
	Diagnostic map[string]bool
	Recent     map[string]bool
	Impacted   map[string]bool
}

// Options configures a non-blocking Pulse collection pass.
type Options struct {
	Root        string
	SessionID   string
	LSP         *lsp.Manager
	FileTracker filetracker.Service
	ProjectMap  *engineering.ProjectMap
	GitTimeout  time.Duration
}

// IsEmpty reports whether the pulse carries any meaningful workspace state.
func (p Pulse) IsEmpty() bool {
	return p.Git == nil && p.Diagnostics == nil && len(p.RecentFiles) == 0 && len(p.ImpactedFiles) == 0
}

// Signals builds O(1) lookup sets from the collected pulse paths.
func (p Pulse) Signals() Signals {
	s := Signals{
		Dirty:      map[string]bool{},
		Diagnostic: map[string]bool{},
		Recent:     map[string]bool{},
		Impacted:   map[string]bool{},
	}
	if p.Git != nil {
		for _, path := range p.Git.DirtyPaths() {
			s.Dirty[path] = true
		}
	}
	if p.Diagnostics != nil {
		for _, item := range p.Diagnostics.Items {
			if item.Path != "" {
				s.Diagnostic[item.Path] = true
			}
		}
	}
	for _, path := range p.RecentFiles {
		s.Recent[path] = true
	}
	for _, path := range p.ImpactedFiles {
		s.Impacted[path] = true
	}
	return s
}

// PopulateImpacted updates ImpactedFiles from m using dirty git paths without
// re-running git status or re-scanning the filesystem.
func (p *Pulse) PopulateImpacted(m engineering.ProjectMap, limit int) {
	if p == nil || p.Git == nil {
		return
	}
	dirty := p.Git.DirtyPaths()
	if len(dirty) == 0 {
		return
	}
	if limit <= 0 {
		limit = maxPulsePaths
	}
	p.ImpactedFiles = m.ReverseDependents(dirty, limit)
}

// Bounded trims lower-priority slices until the marshaled JSON fits maxBytes.
func (p Pulse) Bounded(maxBytes int) Pulse {
	if maxBytes <= 0 {
		return p
	}
	fits := func() bool {
		data, err := json.Marshal(p)
		return err == nil && len(data) <= maxBytes
	}
	if fits() {
		return p
	}
	for !fits() && len(p.RecentFiles) > 0 {
		p.RecentFiles = p.RecentFiles[:len(p.RecentFiles)-1]
		p.Truncated = true
	}
	for !fits() && len(p.ImpactedFiles) > 0 {
		p.ImpactedFiles = p.ImpactedFiles[:len(p.ImpactedFiles)-1]
		p.Truncated = true
	}
	for !fits() && p.Diagnostics != nil && len(p.Diagnostics.Items) > 0 {
		p.Diagnostics.Items = p.Diagnostics.Items[:len(p.Diagnostics.Items)-1]
		p.Diagnostics.Truncated = true
		p.Truncated = true
	}
	if p.Git != nil {
		for !fits() && (len(p.Git.Untracked) > 0 || len(p.Git.Modified) > 0 || len(p.Git.Staged) > 0 || len(p.Git.Conflicted) > 0) {
			switch {
			case len(p.Git.Untracked) > 0:
				p.Git.Untracked = p.Git.Untracked[:len(p.Git.Untracked)-1]
			case len(p.Git.Modified) > 0:
				p.Git.Modified = p.Git.Modified[:len(p.Git.Modified)-1]
			case len(p.Git.Staged) > 0:
				p.Git.Staged = p.Git.Staged[:len(p.Git.Staged)-1]
			default:
				p.Git.Conflicted = p.Git.Conflicted[:len(p.Git.Conflicted)-1]
			}
			p.Git.Truncated = true
			p.Truncated = true
		}
	}
	return p
}

// Collect gathers live Git, LSP diagnostic, session file-read, and reverse
// dependent signals without blocking on LSP startup or failing on non-git dirs.
func Collect(ctx context.Context, opts Options) Pulse {
	pulse := Pulse{CapturedAt: time.Now().UnixMilli()}
	if opts.Root == "" {
		return pulse
	}
	timeout := cmp.Or(opts.GitTimeout, defaultGitTimeout)
	pulse.Git = collectGit(ctx, opts.Root, timeout)
	pulse.Diagnostics = collectDiagnostics(opts.Root, opts.LSP)
	pulse.RecentFiles = collectRecentFiles(ctx, opts.Root, opts.SessionID, opts.FileTracker)
	if opts.ProjectMap != nil {
		pulse.PopulateImpacted(*opts.ProjectMap, maxPulsePaths)
	}
	return pulse
}

func collectGit(ctx context.Context, root string, timeout time.Duration) *GitPulse {
	gitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "-C", root, "status", "--porcelain=v1", "-z", "--branch")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseGitStatusPorcelainZ(out)
}

func parseGitStatusPorcelainZ(raw []byte) *GitPulse {
	if len(raw) == 0 {
		return nil
	}
	gp := &GitPulse{}
	parts := strings.Split(string(raw), "\x00")
	seenDirty := map[string]bool{}
	appendCapped := func(dst *[]string, p string) {
		if len(*dst) < maxPulsePaths {
			*dst = append(*dst, p)
			return
		}
		gp.Truncated = true
	}

	for i := 0; i < len(parts); i++ {
		rec := parts[i]
		if rec == "" {
			continue
		}
		if strings.HasPrefix(rec, "## ") {
			parseBranchHeader(rec[3:], gp)
			continue
		}
		if len(rec) < 4 {
			continue
		}
		x, y := rec[0], rec[1]
		pathPart := filepath.ToSlash(rec[3:])
		// Porcelain -z writes "XY newpath\0oldpath" for renames and copies.
		if (x == 'R' || x == 'C') && i+1 < len(parts) {
			i++
		}
		if pathPart != "" && !seenDirty[pathPart] {
			seenDirty[pathPart] = true
			gp.TotalDirty++
		}
		switch {
		case isConflictStatus(x, y):
			appendCapped(&gp.Conflicted, pathPart)
		case x == '?' && y == '?':
			appendCapped(&gp.Untracked, pathPart)
		default:
			if x != ' ' && x != '?' {
				appendCapped(&gp.Staged, pathPart)
			}
			if y != ' ' && y != '?' {
				appendCapped(&gp.Modified, pathPart)
			}
		}
	}
	return gp
}

func isConflictStatus(x, y byte) bool {
	return x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D')
}

func parseBranchHeader(header string, gp *GitPulse) {
	header = strings.TrimSpace(header)
	if strings.HasPrefix(header, "No commits yet on ") {
		gp.Branch = strings.TrimSpace(strings.TrimPrefix(header, "No commits yet on "))
		return
	}
	if strings.HasPrefix(header, "HEAD (no branch)") || strings.HasPrefix(header, "HEAD (detached") {
		gp.Branch = "HEAD"
		return
	}
	mainPart := header
	if bracket := strings.LastIndexByte(header, '['); bracket >= 0 && strings.HasSuffix(header, "]") {
		mainPart = strings.TrimSpace(header[:bracket])
		meta := header[bracket+1 : len(header)-1]
		for tok := range strings.SplitSeq(meta, ",") {
			tok = strings.TrimSpace(tok)
			if v, ok := strings.CutPrefix(tok, "ahead "); ok {
				gp.Ahead, _ = strconv.Atoi(strings.TrimSpace(v))
			} else if v, ok := strings.CutPrefix(tok, "behind "); ok {
				gp.Behind, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
	}
	if left, right, ok := strings.Cut(mainPart, "..."); ok {
		gp.Branch = strings.TrimSpace(left)
		gp.Upstream = strings.TrimSpace(right)
		return
	}
	gp.Branch = mainPart
}

func collectDiagnostics(root string, manager *lsp.Manager) *DiagnosticsPulse {
	if manager == nil {
		return nil
	}
	dp := &DiagnosticsPulse{}
	var all []DiagnosticItem
	for lspName, client := range manager.Clients().Seq2() {
		for uri, diags := range client.GetDiagnostics() {
			fullPath, err := uri.Path()
			if err != nil {
				continue
			}
			rel, ok := relToRoot(root, fullPath)
			if !ok {
				continue
			}
			for _, d := range diags {
				var sev string
				switch d.Severity {
				case protocol.SeverityError:
					dp.ErrorCount++
					sev = "error"
				case protocol.SeverityWarning:
					dp.WarningCount++
					sev = "warning"
				default:
					continue
				}
				src := cmp.Or(d.Source, lspName)
				all = append(all, DiagnosticItem{
					Path:     rel,
					Line:     int(d.Range.Start.Line) + 1,
					Severity: sev,
					Source:   src,
					Message:  truncateRunes(strings.TrimSpace(d.Message), maxDiagMessageLen),
				})
			}
		}
	}
	if dp.ErrorCount == 0 && dp.WarningCount == 0 {
		return nil
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Severity != all[j].Severity {
			return all[i].Severity == "error"
		}
		if all[i].Path != all[j].Path {
			return all[i].Path < all[j].Path
		}
		if all[i].Line != all[j].Line {
			return all[i].Line < all[j].Line
		}
		return all[i].Message < all[j].Message
	})
	if len(all) > maxPulseDiags {
		all = all[:maxPulseDiags]
		dp.Truncated = true
	}
	dp.Items = all
	return dp
}

func collectRecentFiles(ctx context.Context, root, sessionID string, tracker filetracker.Service) []string {
	if tracker == nil || sessionID == "" {
		return nil
	}
	paths, err := tracker.ListReadFiles(ctx, sessionID)
	if err != nil || len(paths) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	// Walk newest-last list backwards so most recently read files are kept first.
	for i := len(paths) - 1; i >= 0; i-- {
		rel, ok := relToRoot(root, paths[i])
		if !ok || seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, rel)
		if len(out) >= maxPulsePaths {
			break
		}
	}
	slices.Reverse(out)
	return out
}

func relToRoot(root, candidate string) (string, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	absCandidate, err := filepath.Abs(candidate)
	if err != nil {
		return "", false
	}
	if runtime.GOOS == "windows" {
		// Normalize drive letter case so filepath.Rel works across d:\ and D:\.
		if len(absRoot) >= 2 && absRoot[1] == ':' && len(absCandidate) >= 2 && absCandidate[1] == ':' &&
			strings.EqualFold(absRoot[:2], absCandidate[:2]) {
			absCandidate = absRoot[:2] + absCandidate[2:]
		}
	}
	rel, err := filepath.Rel(absRoot, absCandidate)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "…"
}
