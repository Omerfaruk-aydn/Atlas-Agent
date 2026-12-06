package agent

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools/mcp"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/supplychain"
)

//go:embed templates/supply_chain_tool.md
var supplyChainToolDescription string

// SupplyChainToolName is the name of the supply-chain shield tool.
const SupplyChainToolName = "supply_chain"

// SupplyChainParams is the input schema of the supply_chain tool.
type SupplyChainParams struct {
	Action string `json:"action" description:"One of status, diff, scan, approve, revoke."`
	Kind   string `json:"kind,omitempty" description:"mcp (default), skill or mode. Used by diff, approve and revoke."`
	Server string `json:"server,omitempty" description:"MCP server name, for kind mcp."`
	Name   string `json:"name,omitempty" description:"MCP tool name (empty for the whole server), or the skill or mode name."`
	Scope  string `json:"scope,omitempty" description:"approve and revoke: project (default) or user. revoke also accepts all."`
	Path   string `json:"path,omitempty" description:"scan only: a skill directory, SKILL.md, mode file or other text file inside the project."`
	Text   string `json:"text,omitempty" description:"scan only: text to scan as a tool description."`
}

// SupplyChainDeps are the dependencies of the supply_chain tool.
type SupplyChainDeps struct {
	// Shield is the shield to inspect and change. A nil shield makes the
	// tool report that the shield is not running.
	Shield      *supplychain.Shield
	Permissions permission.Service
	WorkDir     string
	// ExtraRoots lists further directories scan may read, such as the
	// user's skills directories.
	ExtraRoots func() []string
	// RefreshTools rebuilds and installs the active turn's tool list after
	// an approval or revocation changes what tools are allowed.
	RefreshTools func(ctx context.Context, sessionID string)
}

// NewSupplyChainTools returns the supply_chain tool.
func NewSupplyChainTools(deps SupplyChainDeps) []fantasy.AgentTool {
	return []fantasy.AgentTool{fantasy.NewAgentTool(SupplyChainToolName, supplyChainToolDescription,
		func(ctx context.Context, p SupplyChainParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return runSupplyChain(ctx, deps, p, call)
		})}
}

// SupplyChainSettings converts the configuration to shield settings.
func SupplyChainSettings(cfg *config.SupplyChain) (supplychain.Settings, error) {
	if err := cfg.Validate(); err != nil {
		return supplychain.Settings{}, err
	}
	r := cfg.Resolved()
	block, err := supplychain.ParseSeverity(r.BlockSeverity)
	if err != nil {
		return supplychain.Settings{}, err
	}
	tag, err := supplychain.ParseSeverity(r.ResultTagSeverity)
	if err != nil {
		return supplychain.Settings{}, err
	}
	return supplychain.Settings{
		Enabled:           r.Enabled,
		Unpinned:          supplychain.UnpinnedPolicy(r.Unpinned),
		BlockSeverity:     block,
		ScanResults:       r.ScanResults,
		ResultTagSeverity: tag,
		TrustProjectAcks:  r.TrustProjectAcks,
	}, nil
}

// NewSupplyChainShield builds a shield with the project ledger of workDir
// and the user ledger under dataDir (either may be empty to skip it).
func NewSupplyChainShield(cfg *config.SupplyChain, workDir, dataDir string) (*supplychain.Shield, error) {
	settings, err := SupplyChainSettings(cfg)
	if err != nil {
		return nil, err
	}
	opts := supplychain.Options{Settings: settings}
	if workDir != "" {
		opts.Project = supplychain.ProjectStore(workDir)
	}
	if dataDir != "" {
		opts.User = supplychain.UserStore(dataDir)
	}
	return supplychain.NewShield(opts), nil
}

// InstallSupplyChain connects the shield to MCP tool loading and result
// handling, skill discovery and mode discovery. Call it once at start-up,
// before servers connect and skills are discovered. Passing nil removes the
// shield from all three.
func InstallSupplyChain(s *supplychain.Shield) {
	mcp.SetSupplyChain(s)
	if s == nil {
		skills.SetLoadGate(nil)
		subagents.SetLoadGate(nil)
		return
	}
	skills.SetLoadGate(s.SkillGate())
	subagents.SetLoadGate(s.ModeGate())
}

func (d SupplyChainDeps) approve(ctx context.Context, call fantasy.ToolCall, action, description string, params any, plan string) (bool, error) {
	if d.Permissions == nil {
		return false, errors.New("no permission service is available, so approvals are refused")
	}
	// Approvals must reach the user. Bypass skips every prompt, and the
	// auto-approve classifier is a model that untrusted text could sway.
	switch d.Permissions.Mode() {
	case permission.ModeBypass, permission.ModeAutoApprove:
		return false, fmt.Errorf("pin changes need an explicit confirmation from the user and are refused in %s permission mode; switch to manual mode or approve outside the agent", d.Permissions.Mode())
	}
	// The path is unique per plan so a remembered "allow for this
	// session" grant covers exactly this plan and never later ones.
	path := filepath.Join(d.WorkDir, ".atlas", "supply-chain", "approvals", plan)
	return d.Permissions.Request(ctx, permission.CreatePermissionRequest{
		SessionID:   tools.GetSessionFromContext(ctx),
		ToolCallID:  call.ID,
		ToolName:    SupplyChainToolName,
		Action:      action,
		Description: description,
		Params:      params,
		Path:        path,
	})
}

func supplyChainTarget(p SupplyChainParams) (supplychain.Target, error) {
	kind := strings.ToLower(strings.TrimSpace(p.Kind))
	name := strings.TrimSpace(p.Name)
	switch kind {
	case "", "mcp":
		server := strings.TrimSpace(p.Server)
		if server == "" {
			return supplychain.Target{}, errors.New("server is required for kind mcp")
		}
		return supplychain.Target{Kind: supplychain.ItemMCPTool, Server: server, Name: name}, nil
	case "skill":
		if name == "" {
			return supplychain.Target{}, errors.New("name is required for kind skill")
		}
		return supplychain.Target{Kind: supplychain.ItemSkill, Name: name}, nil
	case "mode":
		if name == "" {
			return supplychain.Target{}, errors.New("name is required for kind mode")
		}
		return supplychain.Target{Kind: supplychain.ItemMode, Name: name}, nil
	}
	return supplychain.Target{}, fmt.Errorf("kind must be mcp, skill or mode, not %q", p.Kind)
}

// maxApprovalDescription bounds the text shown in the confirmation.
const maxApprovalDescription = 6000

func runSupplyChain(ctx context.Context, d SupplyChainDeps, p SupplyChainParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if d.Shield == nil {
		return fantasy.NewTextErrorResponse("The supply-chain shield is not running in this session."), nil
	}
	action := strings.ToLower(strings.TrimSpace(p.Action))
	switch action {
	case "status":
		return fantasy.NewTextResponse(supplychain.FormatStatus(d.Shield.Items(), d.Shield.Settings())), nil

	case "diff":
		items := d.Shield.Items()
		if p.Server != "" || p.Name != "" || p.Kind != "" {
			t, err := supplyChainTarget(p)
			if err != nil {
				return fantasy.NewTextErrorResponse(err.Error()), nil
			}
			items = filterSupplyChainItems(items, t)
			if len(items) == 0 {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("Nothing is loaded for %s.", t)), nil
			}
		}
		return fantasy.NewTextResponse(supplychain.FormatDiff(items)), nil

	case "scan":
		return supplyChainScan(d, p)

	case "approve":
		t, err := supplyChainTarget(p)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		scope, err := supplychain.ParseScope(p.Scope)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		plan, err := d.Shield.Prepare(t, scope)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		desc := plan.Summary
		if len(desc) > maxApprovalDescription {
			desc = desc[:maxApprovalDescription] + "\n... (truncated; run the diff action for everything)"
		}
		ok, err := d.approve(ctx, call, "approve", desc, map[string]any{"target": t.String(), "scope": string(plan.Scope)}, supplychain.ShortToken(plan))
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if !ok {
			return fantasy.NewTextErrorResponse("The user declined. Nothing was pinned and the item stays blocked."), nil
		}
		if err := d.Shield.Commit(plan); err != nil {
			return fantasy.NewTextErrorResponse("Not pinned: " + err.Error()), nil
		}
		if d.RefreshTools != nil {
			d.RefreshTools(ctx, tools.GetSessionFromContext(ctx))
			return fantasy.NewTextResponse(fmt.Sprintf("Pinned %s in the %s ledger. The active tool list has been refreshed.", t, plan.Scope)), nil
		}
		return fantasy.NewTextResponse(fmt.Sprintf("Pinned %s in the %s ledger. It loads again when the tool list is refreshed.", t, plan.Scope)), nil

	case "revoke":
		t, err := supplyChainTarget(p)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		scopeLabel := strings.ToLower(strings.TrimSpace(p.Scope))
		if scopeLabel == "" {
			scopeLabel = "all"
		}
		desc := fmt.Sprintf("Revoke the pin of %s (%s ledger). It becomes unpinned and, depending on the unpinned policy, is held until approved again.", t, scopeLabel)
		ok, err := d.approve(ctx, call, "revoke", desc, map[string]any{"target": t.String(), "scope": scopeLabel}, supplychain.Digest([]byte(t.String() + "|" + scopeLabel))[len(supplychain.HashPrefix):][:16])
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		if !ok {
			return fantasy.NewTextErrorResponse("The user declined. The pin was not changed."), nil
		}
		done, err := d.Shield.Revoke(t, p.Scope)
		if err != nil {
			return fantasy.NewTextErrorResponse("Not revoked: " + err.Error()), nil
		}
		if d.RefreshTools != nil {
			d.RefreshTools(ctx, tools.GetSessionFromContext(ctx))
		}
		var names []string
		for _, s := range done {
			names = append(names, string(s))
		}
		return fantasy.NewTextResponse(fmt.Sprintf("Revoked the pin of %s from: %s.", t, strings.Join(names, ", "))), nil
	}
	return fantasy.NewTextErrorResponse("Action must be one of status, diff, scan, approve or revoke."), nil
}

func filterSupplyChainItems(items []supplychain.ItemState, t supplychain.Target) []supplychain.ItemState {
	var out []supplychain.ItemState
	for _, it := range items {
		switch {
		case it.Kind != t.Kind:
		case t.Kind == supplychain.ItemMCPTool:
			if it.Server == t.Server && (t.Name == "" || it.Name == t.Name) {
				out = append(out, it)
			}
		case it.Name == t.Name:
			out = append(out, it)
		}
	}
	return out
}

// maxScanFileBytes bounds the file the scan action reads.
const maxScanFileBytes = 2 << 20

func supplyChainScan(d SupplyChainDeps, p SupplyChainParams) (fantasy.ToolResponse, error) {
	switch {
	case p.Text != "":
		return fantasy.NewTextResponse(supplychain.FormatFindings(supplychain.ScanText(p.Text, supplychain.KindToolDescription, "text"))), nil
	case p.Path == "":
		return fantasy.NewTextErrorResponse("scan needs path or text."), nil
	}
	path, err := d.scanPath(p.Path)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	if info.IsDir() {
		tree, err := supplychain.ReadSkillTree(filepath.Base(path), path)
		if err != nil {
			return fantasy.NewTextErrorResponse(err.Error()), nil
		}
		return fantasy.NewTextResponse(fmt.Sprintf("Scanned %d file(s) in %s.\n%s", len(tree.Files), path, supplychain.FormatFindings(supplychain.ScanTree(tree)))), nil
	}
	if info.Size() > maxScanFileBytes {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("%s is larger than %d bytes.", path, maxScanFileBytes)), nil
	}
	tree, err := supplychain.ReadModeFile(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), path)
	if err != nil {
		return fantasy.NewTextErrorResponse(err.Error()), nil
	}
	// The rules depend on what the file is: a skill document, a mode
	// definition (any other Markdown file) or code.
	var kind supplychain.Kind
	switch ext := strings.ToLower(filepath.Ext(path)); {
	case strings.EqualFold(filepath.Base(path), skills.SkillFileName), ext == ".txt":
		kind = supplychain.KindSkillDoc
	case ext == subagents.FileExt:
		kind = supplychain.KindModeFile
	default:
		kind = supplychain.KindScript
	}
	var findings []supplychain.Finding
	for _, f := range tree.Files {
		if f.Binary {
			return fantasy.NewTextErrorResponse(path + " is a binary file."), nil
		}
		findings = append(findings, supplychain.ScanText(f.Text, kind, filepath.Base(path))...)
	}
	return fantasy.NewTextResponse(supplychain.FormatFindings(findings)), nil
}

// scanPath resolves p and requires it to be inside the project or an extra
// root, symlinks resolved.
func (d SupplyChainDeps) scanPath(p string) (string, error) {
	if !filepath.IsAbs(p) {
		p = filepath.Join(d.WorkDir, p)
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", fmt.Errorf("cannot read %s: %w", p, err)
	}
	roots := []string{d.WorkDir}
	if d.ExtraRoots != nil {
		roots = append(roots, d.ExtraRoots()...)
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if r, err := filepath.EvalSymlinks(root); err == nil {
			root = r
		}
		rel, err := filepath.Rel(root, resolved)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("%s is outside the project; scan only reads inside the project or the skills directories", p)
}

// InstallSupplyChainFromConfig builds the shield from the configuration and
// installs it. workDir holds the project ledger; the user ledger lives in
// the global Atlas data directory. Call it at start-up before skills are
// discovered and MCP servers connect. A configuration error is returned
// and leaves any installed shield unchanged.
func InstallSupplyChainFromConfig(cfg *config.SupplyChain, workDir string) error {
	shield, err := NewSupplyChainShield(cfg, workDir, filepath.Dir(config.GlobalConfigData()))
	if err != nil {
		return err
	}
	InstallSupplyChain(shield)
	return nil
}

// supplyChainTools registers supply_chain for the top-level agent when the
// agent allows it and it is not disabled. It uses the shield installed by
// InstallSupplyChain.
func (c *coordinator) supplyChainTools(isSubAgent bool, agent config.Agent) []fantasy.AgentTool {
	if isSubAgent || !slices.Contains(agent.AllowedTools, SupplyChainToolName) {
		return nil
	}
	shield := mcp.SupplyChain()
	if shield == nil {
		return nil
	}
	opts := c.cfg.Config().Options
	var extra []string
	if opts != nil {
		if slices.Contains(opts.DisabledTools, SupplyChainToolName) {
			return nil
		}
		for _, p := range append(slices.Clone(opts.SkillsPaths), opts.SubagentsPaths...) {
			if filepath.IsAbs(p) {
				extra = append(extra, p)
			}
		}
	}
	return NewSupplyChainTools(SupplyChainDeps{
		Shield:      shield,
		Permissions: c.permissions,
		WorkDir:     c.cfg.WorkingDir(),
		ExtraRoots:  func() []string { return extra },
		RefreshTools: func(ctx context.Context, sessionID string) {
			c.ensureModeRouter().bumpToolRevision(sessionID)
			c.refreshSessionModeTools(ctx, sessionID)
		},
	})
}

// bumpToolRevision advances the per-session revision counter without changing
// the active mode, forcing the active turn loop to rebuild its tool list and
// invalidate any cached stable tool list on the very next step.
func (r *autoModeRouter) bumpToolRevision(sessionID string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	st := r.ensureLocked(sessionID)
	if sessionID != "" {
		r.lastSession = sessionID
	}
	st.revision++
}
