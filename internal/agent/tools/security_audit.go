package tools

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

//go:embed security_audit.md
var securityAuditDescription string

// SecurityAuditToolName is the security-audit skill materializer.
const SecurityAuditToolName = "install_security_audit"

// SecurityAuditToolsDir is where the skill's scripts are installed in a
// project, inside Atlas's own folder so they never count as the user's
// change.
const SecurityAuditToolsDir = ".atlas/security-audit"

const securityAuditSkill = "security-audit"

// SecurityAuditParams is the input of the materializer tool.
type SecurityAuditParams struct {
	Force bool `json:"force,omitempty" description:"Rewrite every file even when the on-disk copy already matches the embedded one."`
}

// NewSecurityAuditTool builds the materializer tool for the project at
// workingDir.
func NewSecurityAuditTool(perms permission.Service, workingDir string) fantasy.AgentTool {
	return fantasy.NewAgentTool(
		SecurityAuditToolName,
		securityAuditDescription,
		func(ctx context.Context, params SecurityAuditParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			root := workingDir
			ok, err := perms.Request(ctx, permission.CreatePermissionRequest{
				SessionID: GetSessionFromContext(ctx), Path: root, ToolCallID: call.ID, ToolName: SecurityAuditToolName,
				Action: "write", Description: "Materialize the embedded security-audit skill into " + SecurityAuditToolsDir, Params: params,
			})
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			if !ok {
				return NewPermissionDeniedResponse(perms), nil
			}
			dir, written, skipped, err := InstallSecurityAudit(root, params.Force)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			summary := map[string]any{
				"skill_dir": dir,
				"written":   written,
				"skipped":   skipped,
				"node":      "node \"$SKILL_DIR/advise.cjs\" --repo <checkout>",
			}
			out, err := json.MarshalIndent(summary, "", "  ")
			if err != nil {
				return fantasy.ToolResponse{}, err
			}
			return fantasy.NewTextResponse(string(out)), nil
		},
	)
}

// InstallSecurityAudit writes the embedded security-audit skill tree into
// root/.atlas/security-audit, skipping files that already match the
// embedded copy unless force is set. It returns the absolute skill
// directory and the counts of written and skipped files.
func InstallSecurityAudit(root string, force bool) (dir string, written, skipped int, err error) {
	src := "builtin/" + securityAuditSkill
	dir = filepath.Join(root, filepath.FromSlash(SecurityAuditToolsDir))
	walkErr := fs.WalkDir(skills.BuiltinFS(), src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := skills.BuiltinFS().ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, rel)
		if !force {
			if old, readErr := os.ReadFile(target); readErr == nil && bytes.Equal(old, data) {
				skipped++
				return nil
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		written++
		return nil
	})
	if walkErr != nil {
		return "", written, skipped, fmt.Errorf("install security-audit skill: %w", walkErr)
	}
	if written == 0 && skipped == 0 {
		return "", 0, 0, fmt.Errorf("no embedded security-audit files found")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", written, skipped, err
	}
	return filepath.ToSlash(abs), written, skipped, nil
}
