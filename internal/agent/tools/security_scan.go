package tools

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/codeintel"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

const SecurityScanToolName = "security_scan"

//go:embed security_scan.md
var securityScanDescription string

// maxSecurityFindingsShown bounds the printed list the same way
// anti_pattern_scan bounds its own: the breakdown by kind is the useful
// summary, and a wall of hundreds of lines buries it.
const maxSecurityFindingsShown = 80

type SecurityScanParams struct {
	Path         string   `json:"path,omitempty" description:"Directory or single file to scan. Defaults to the working directory."`
	IncludeTests *bool    `json:"include_tests,omitempty" description:"Also scan test files. Off by default."`
	MinSeverity  string   `json:"min_severity,omitempty" description:"Minimum severity to report: low, medium, high, or critical."`
	Languages    []string `json:"languages,omitempty" description:"Optional language filter (go, typescript, javascript, python, rust, dockerfile, github-actions)."`
	Format       string   `json:"format,omitempty" description:"Output format: 'text' (default) or 'sarif' (SARIF 2.1.0 JSON)."`
	SarifOutput  string   `json:"sarif_output,omitempty" description:"Optional path to write a SARIF 2.1.0 JSON report file."`
}

type SecurityScanResponseMetadata struct {
	Total        int            `json:"total"`
	ByKind       map[string]int `json:"by_kind"`
	BySeverity   map[string]int `json:"by_severity,omitempty"`
	ByLanguage   map[string]int `json:"by_language,omitempty"`
	FilesScanned int            `json:"files_scanned"`
	SarifPath    string         `json:"sarif_path,omitempty"`
}

func NewSecurityScanTool(workingDir string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		SecurityScanToolName,
		securityScanDescription,
		func(ctx context.Context, params SecurityScanParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			root := cmp.Or(params.Path, workingDir)
			if !filepath.IsAbs(root) {
				root = filepath.Join(workingDir, root)
			}

			result, err := codeintel.SecurityScan(root, codeintel.SecurityScanOptions{
				IncludeTests: params.IncludeTests != nil && *params.IncludeTests,
				MinSeverity:  params.MinSeverity,
				Languages:    params.Languages,
			})
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}

			sarifOutPath := ""
			var sarifBytes []byte
			wantsSarif := strings.EqualFold(strings.TrimSpace(params.Format), "sarif") || strings.TrimSpace(params.SarifOutput) != ""
			if wantsSarif {
				sarifBytes, err = codeintel.FormatSARIF(result, workingDir)
				if err != nil {
					return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to encode SARIF: %v", err)), nil
				}
				if out := strings.TrimSpace(params.SarifOutput); out != "" {
					if !filepath.IsAbs(out) {
						out = filepath.Join(workingDir, out)
					}
					if mkErr := os.MkdirAll(filepath.Dir(out), 0o755); mkErr != nil {
						return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to create SARIF directory: %v", mkErr)), nil
					}
					if wrErr := os.WriteFile(out, sarifBytes, 0o644); wrErr != nil {
						return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to write SARIF report: %v", wrErr)), nil
					}
					sarifOutPath = out
				}
			}

			outputText := ""
			if strings.EqualFold(strings.TrimSpace(params.Format), "sarif") {
				outputText = string(sarifBytes)
			} else {
				outputText = formatSecurityFindings(result, workingDir, sarifOutPath)
			}

			return fantasy.WithResponseMetadata(
				fantasy.NewTextResponse(outputText),
				SecurityScanResponseMetadata{
					Total:        len(result.Findings),
					ByKind:       result.ByKind,
					BySeverity:   result.BySeverity,
					ByLanguage:   result.ByLanguage,
					FilesScanned: result.FilesScanned,
					SarifPath:    sarifOutPath,
				},
			), nil
		},
	)
}

func formatSecurityFindings(r codeintel.SecurityScanResult, workingDir, sarifPath string) string {
	if r.FilesScanned == 0 {
		return "No scannable source files found. Check the path."
	}
	if len(r.Findings) == 0 {
		msg := fmt.Sprintf("No security smells found across %d file(s).", r.FilesScanned)
		if sarifPath != "" {
			msg += fmt.Sprintf("\nSARIF 2.1.0 report written to: %s", relOrAbs(sarifPath, workingDir))
		}
		return msg
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%d finding(s) across %d file(s).\n", len(r.Findings), r.FilesScanned)

	if len(r.BySeverity) > 0 {
		sevOrder := []string{"critical", "high", "medium", "low"}
		var parts []string
		for _, s := range sevOrder {
			if n := r.BySeverity[s]; n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", s, n))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "by severity: %s\n", strings.Join(parts, ", "))
		}
	}

	if len(r.ByKind) > 0 {
		type entry struct {
			kind string
			n    int
		}
		entries := make([]entry, 0, len(r.ByKind))
		for kind, n := range r.ByKind {
			entries = append(entries, entry{kind, n})
		}
		sort.Slice(entries, func(i, j int) bool {
			if entries[i].n != entries[j].n {
				return entries[i].n > entries[j].n
			}
			return entries[i].kind < entries[j].kind
		})
		parts := make([]string, 0, len(entries))
		for _, e := range entries {
			parts = append(parts, fmt.Sprintf("%s %d", e.kind, e.n))
		}
		fmt.Fprintf(&b, "by kind: %s\n", strings.Join(parts, ", "))
	}

	shown := r.Findings
	if len(shown) > maxSecurityFindingsShown {
		shown = shown[:maxSecurityFindingsShown]
	}

	currentFile := ""
	for _, f := range shown {
		rel := relOrAbs(f.File, workingDir)
		if rel != currentFile {
			currentFile = rel
			fmt.Fprintf(&b, "\n%s\n", rel)
		}
		meta := f.Kind
		if f.Severity != "" && f.CWE != "" {
			meta = fmt.Sprintf("%s | %s | %s", strings.ToUpper(f.Severity), f.CWE, f.Kind)
		} else if f.Severity != "" {
			meta = fmt.Sprintf("%s | %s", strings.ToUpper(f.Severity), f.Kind)
		}
		fmt.Fprintf(&b, "  %d  [%s] %s\n", f.Line, meta, f.Message)
		if f.TaintFlow != "" {
			fmt.Fprintf(&b, "      taint: %s\n", f.TaintFlow)
		}
		if f.Remediation != "" {
			fmt.Fprintf(&b, "      fix: %s\n", f.Remediation)
		}
	}

	if len(shown) < len(r.Findings) {
		fmt.Fprintf(&b, "\n... and %d more. Narrow with `path` or `min_severity`.\n", len(r.Findings)-len(shown))
	}
	if sarifPath != "" {
		fmt.Fprintf(&b, "\nSARIF 2.1.0 report written to: %s\n", relOrAbs(sarifPath, workingDir))
	}

	b.WriteString("\nThis is name-, shape-, and intra-function taint-based, not type-checked across packages: confirm exploitability before treating a finding as a real vulnerability.\n")
	return b.String()
}
