package agent

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
)

const maxWorkingSetFiles = 12

// buildWorkingSetBlock returns a compact <working_set> block listing recently
// read/edited files so post-compaction turns keep file awareness without
// immediately re-reading unchanged files.
func buildWorkingSetBlock(ctx context.Context, tracker filetracker.Service, sessionID, workingDir string) string {
	if tracker == nil || sessionID == "" {
		return ""
	}
	files, err := tracker.ListReadFiles(ctx, sessionID)
	if err != nil || len(files) == 0 {
		return ""
	}
	return formatWorkingSetFiles(files, workingDir)
}

func formatWorkingSetFiles(files []string, workingDir string) string {
	if len(files) == 0 {
		return ""
	}
	start := 0
	if len(files) > maxWorkingSetFiles {
		start = len(files) - maxWorkingSetFiles
	}
	recent := files[start:]
	display := make([]string, 0, len(recent))
	for _, f := range recent {
		p := f
		if workingDir != "" {
			if rel, err := filepath.Rel(workingDir, f); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			}
		}
		display = append(display, filepath.ToSlash(p))
	}
	return "\n\n<working_set>\nRecently inspected/edited files in this session (avoid redundant full re-reads unless modified): " + strings.Join(display, ", ") + "\n</working_set>"
}
