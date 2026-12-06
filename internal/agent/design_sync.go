package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/designsync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
)

// DesignSyncToolName is the name of the two-way design <-> code sync and Pixel
// Contract Guard tool.
const DesignSyncToolName = "design_sync"

//go:embed templates/design_sync_tool.md
var designSyncDescription string

// DesignSyncParams are the input arguments for design_sync.
type DesignSyncParams struct {
	Action               string                `json:"action" enum:"link,unlink,status,push_canvas,pull_code,approve_contract,check_contract" description:"Action to perform: link, unlink, status, push_canvas, pull_code, approve_contract, or check_contract."`
	DesignFile           string                `json:"design_file" description:"Design file name (without .json) under .atlas/design/files."`
	PageID               string                `json:"page_id,omitempty" description:"Optional page ID inside the design document (defaults to the first page)."`
	Files                []string              `json:"files,omitempty" description:"For link: project-relative paths to HTML/JSX/TSX and CSS source files."`
	AppURL               string                `json:"app_url,omitempty" description:"Running web app URL (for example http://127.0.0.1:5173) used for link, approve_contract (when from_app=true), and check_contract."`
	Force                bool                  `json:"force,omitempty" description:"For push_canvas: overwrite uncommitted source edits on conflict."`
	DryRun               bool                  `json:"dry_run,omitempty" description:"For push_canvas: compute patches and detect conflicts without writing files."`
	FromApp              bool                  `json:"from_app,omitempty" description:"For approve_contract: capture app_url as the approved baseline instead of rendering the design document."`
	Viewports            []designsync.Viewport `json:"viewports,omitempty" description:"For approve_contract / check_contract: viewports to capture (defaults to desktop 1440x900 and mobile 390x844)."`
	MaxDiffPercent       float64               `json:"max_diff_percent,omitempty" description:"Optional perceptual diff pass threshold in percent (default 0.5)."`
	MaxRegionDiffPercent float64               `json:"max_region_diff_percent,omitempty" description:"Optional per-region diff pass threshold in percent (default 2.0)."`
	PixelDeltaE          float64               `json:"pixel_delta_e,omitempty" description:"Optional CIEDE2000 pixel threshold (default 2.5)."`
}

// newDesignSyncTools returns the design_sync tool slice for registration in the
// coordinator.
func newDesignSyncTools(workingDir string, permissions permission.Service) []fantasy.AgentTool {
	return []fantasy.AgentTool{NewDesignSyncTool(workingDir, permissions)}
}

// NewDesignSyncTool builds the design_sync agent tool for workingDir.
func NewDesignSyncTool(workingDir string, permissions permission.Service) fantasy.AgentTool {
	return NewDesignSyncToolWithEngine(designsync.NewEngine(workingDir), permissions)
}

// NewDesignSyncToolWithEngine builds design_sync with an injected Engine for
// deterministic testing.
func NewDesignSyncToolWithEngine(engine *designsync.Engine, _ permission.Service) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		DesignSyncToolName,
		designSyncDescription,
		func(ctx context.Context, p DesignSyncParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			action := strings.ToLower(strings.TrimSpace(p.Action))
			designFile := strings.TrimSpace(p.DesignFile)
			if designFile == "" {
				return fantasy.NewTextErrorResponse("design_file is required."), nil
			}

			switch action {
			case "link":
				res, err := engine.Link(designsync.LinkOptions{
					DesignFile: designFile,
					PageID:     p.PageID,
					Files:      p.Files,
					AppURL:     p.AppURL,
				})
				if err != nil {
					if res != nil {
						return marshalToolResponse(res, true), nil
					}
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(res, false), nil

			case "unlink":
				if err := engine.Unlink(designFile); err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(map[string]any{
					"action":      "unlink",
					"design_file": designFile,
					"linked":      false,
				}, false), nil

			case "status":
				rep, err := engine.Status(designFile)
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(rep, false), nil

			case "push_canvas":
				res, err := engine.PushCanvas(designsync.PushOptions{
					DesignFile: designFile,
					Force:      p.Force,
					DryRun:     p.DryRun,
				})
				if err != nil {
					if errors.Is(err, designsync.ErrConflict) && res != nil {
						return marshalToolResponse(res, true), nil
					}
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(res, false), nil

			case "pull_code":
				res, err := engine.PullCode(designsync.PullOptions{
					DesignFile: designFile,
				})
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(res, false), nil

			case "approve_contract":
				tol := designsync.DefaultTolerance()
				if p.MaxDiffPercent > 0 {
					tol.MaxDiffPercent = p.MaxDiffPercent
				}
				if p.MaxRegionDiffPercent > 0 {
					tol.MaxRegionDiffPercent = p.MaxRegionDiffPercent
				}
				if p.PixelDeltaE > 0 {
					tol.PixelDeltaE = p.PixelDeltaE
				}
				contracts, err := engine.ApproveContract(ctx, designsync.ApproveContractOptions{
					DesignFile: designFile,
					PageID:     p.PageID,
					Viewports:  p.Viewports,
					Tolerance:  tol,
					AppURL:     p.AppURL,
					FromApp:    p.FromApp,
				})
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(map[string]any{
					"action":      "approve_contract",
					"design_file": designFile,
					"contracts":   contracts,
				}, false), nil

			case "check_contract":
				var tolPtr *designsync.DiffTolerance
				if p.MaxDiffPercent > 0 || p.MaxRegionDiffPercent > 0 || p.PixelDeltaE > 0 {
					tol := designsync.DefaultTolerance()
					if p.MaxDiffPercent > 0 {
						tol.MaxDiffPercent = p.MaxDiffPercent
					}
					if p.MaxRegionDiffPercent > 0 {
						tol.MaxRegionDiffPercent = p.MaxRegionDiffPercent
					}
					if p.PixelDeltaE > 0 {
						tol.PixelDeltaE = p.PixelDeltaE
					}
					tolPtr = &tol
				}
				report, err := engine.CheckContract(ctx, designsync.CheckContractOptions{
					DesignFile: designFile,
					PageID:     p.PageID,
					AppURL:     p.AppURL,
					Viewports:  p.Viewports,
					Tolerance:  tolPtr,
				})
				if err != nil {
					return fantasy.NewTextErrorResponse(err.Error()), nil
				}
				return marshalToolResponse(report, !report.Passed), nil

			default:
				return fantasy.NewTextErrorResponse("Action must be one of link, unlink, status, push_canvas, pull_code, approve_contract, or check_contract."), nil
			}
		},
	)
}

func marshalToolResponse(v any, isErr bool) fantasy.ToolResponse {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fantasy.NewTextErrorResponse("Failed to encode design_sync result: " + err.Error())
	}
	if isErr {
		return fantasy.NewTextErrorResponse(string(raw))
	}
	return fantasy.NewTextResponse(string(raw))
}
