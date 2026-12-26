package tools

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/secops"
)

// SecurityOpplanToolName is the engagement plan tool.
const SecurityOpplanToolName = "security_opplan"

//go:embed security_opplan.md
var securityOpplanDescription string

// SecurityOpplanParams is the input of the engagement plan tool.
type SecurityOpplanParams struct {
	Action      string `json:"action,omitempty" description:"show (default), refresh, build or update."`
	Goal        string `json:"goal,omitempty" description:"Engagement goal for build; optional when the plan is first auto-built."`
	ObjectiveID string `json:"objective_id,omitempty" description:"Objective id for update (for example report or test-pb-xss)."`
	Status      string `json:"status,omitempty" description:"Objective status for update: pending, active, done, blocked or skipped."`
	Evidence    string `json:"evidence,omitempty" description:"Evidence or reference recorded on the objective (for example report path)."`
}

// NewSecurityOpplanTool builds the engagement plan tool for root.
func NewSecurityOpplanTool(perms permission.Service, root string) fantasy.AgentTool {
	return fantasy.NewAgentTool(SecurityOpplanToolName, securityOpplanDescription, func(ctx context.Context, p SecurityOpplanParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
		store := secops.NewStore(root)
		action := strings.ToLower(strings.TrimSpace(p.Action))
		if action == "" {
			action = "show"
		}
		switch action {
		case "show", "refresh":
		case "build", "update":
			ok, permErr := perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID:   GetSessionFromContext(ctx),
				Path:        root,
				ToolCallID:  call.ID,
				ToolName:    SecurityOpplanToolName,
				Action:      "write",
				Description: fmt.Sprintf("Update workspace engagement plan (%s)", action),
				Params:      p,
			})
			if permErr != nil {
				return fantasy.ToolResponse{}, permErr
			}
			if !ok {
				return NewPermissionDeniedResponse(perms), nil
			}
		default:
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown action %q (use show, refresh, build or update)", p.Action)), nil
		}
		switch action {
		case "show":
			if _, err := store.EnsureOpplan(strings.TrimSpace(p.Goal)); err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			plan, err := store.RefreshOpplan()
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderOpplanMarkdown(plan)), nil
		case "refresh":
			plan, err := store.RefreshOpplan()
			if err != nil {
				if errors.Is(err, secops.ErrOpplanMissing) {
					return fantasy.NewTextErrorResponse("no engagement plan exists yet; use action=show or action=build first"), nil
				}
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderOpplanMarkdown(plan)), nil
		case "build":
			plan, err := store.BuildOpplan(p.Goal)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderOpplanMarkdown(plan)), nil
		case "update":
			plan, err := store.UpdateOpplanObjective(p.ObjectiveID, p.Status, p.Evidence)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			return fantasy.NewTextResponse(secops.RenderOpplanMarkdown(plan)), nil
		}
		return fantasy.NewTextResponse(""), nil
	})
}
