package tools

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/engineering"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/filetracker"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/lsp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/workspaceintel"
)

const WorkspacePulseToolName = "workspace_pulse"

//go:embed workspace_pulse.md
var workspacePulseDescription string

// WorkspacePulseParams controls an on-demand live workspace telemetry snapshot.
type WorkspacePulseParams struct {
	RefreshMap bool `json:"refresh_map,omitempty" description:"Incrementally refresh the cached project map before resolving reverse dependents of dirty files."`
}

// NewWorkspacePulseTool returns a read-only tool exposing live Git status,
// cached LSP diagnostics, recently read files, and impacted reverse dependents.
func NewWorkspacePulseTool(root string, store *engineering.Store, lspManager *lsp.Manager, tracker filetracker.Service) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		WorkspacePulseToolName,
		workspacePulseDescription,
		func(ctx context.Context, params WorkspacePulseParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			var pmPtr *engineering.ProjectMap
			if store != nil && root != "" {
				var (
					pm  engineering.ProjectMap
					err error
				)
				if params.RefreshMap {
					pm, err = store.RefreshProject(ctx, root)
				} else {
					pm, err = store.Project(ctx, root)
					if err != nil {
						pm, err = store.RefreshProject(ctx, root)
					}
				}
				if err == nil {
					pmPtr = &pm
				}
			}
			pulse := workspaceintel.Collect(ctx, workspaceintel.Options{
				Root:        root,
				SessionID:   GetSessionFromContext(ctx),
				LSP:         lspManager,
				FileTracker: tracker,
				ProjectMap:  pmPtr,
			}).Bounded(8192)
			data, err := json.Marshal(pulse)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(string(data)), nil
		},
	)
}
