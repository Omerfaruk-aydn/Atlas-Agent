package backend

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/home"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
)

// SagePersonaDirs returns the user-scope and project-scope persona dirs in
// discovery order (user first, project last so project overrides user).
func SagePersonaDirs(workspacePath string) (userDir, projectDir string) {
	if cfgDir := strings.TrimSpace(home.Config()); cfgDir != "" {
		userDir = filepath.Join(cfgDir, "atlas", "sage")
	}
	if wd := strings.TrimSpace(workspacePath); wd != "" {
		projectDir = filepath.Join(wd, ".atlas", "sage")
	}
	return userDir, projectDir
}

func sagePersonaView(p *sage.Persona) proto.SagePersonaView {
	return proto.SagePersonaView{
		Name:     p.Name,
		Title:    p.Title,
		Summary:  p.Summary,
		Triggers: p.Triggers,
		Globs:    p.Globs,
		Evidence: p.Evidence,
		Order:    p.Order,
		Priority: p.Priority,
		Builtin:  p.Builtin,
		Path:     p.Path,
		Playbook: p.Playbook,
	}
}

func sagePersonaViews(list []*sage.Persona) []proto.SagePersonaView {
	out := make([]proto.SagePersonaView, 0, len(list))
	for _, p := range list {
		out = append(out, sagePersonaView(p))
	}
	return out
}

// GetSageOverview reports Sage settings, the effective status for sessionID
// and the persona catalog for the workspace.
func (b *Backend) GetSageOverview(workspaceID, sessionID string) (proto.SageOverview, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.SageOverview{}, err
	}
	settings := sage.Settings{}
	if ws.Cfg != nil && ws.Cfg.Config() != nil {
		settings = ws.Cfg.Config().Sage.Normalized()
	}
	var personas []*sage.Persona
	if ws.AgentCoordinator != nil {
		personas = ws.AgentCoordinator.SagePersonas()
	} else {
		userDir, projectDir := SagePersonaDirs(ws.Path)
		personas = sage.Discover([]string{userDir, projectDir})
	}
	status := proto.SageStatus{
		Enabled:        settings.Enabled,
		Pinned:         settings.PinnedPersonas,
		ConfigEnabled:  settings.Enabled,
		EvidenceGates:  settings.EvidenceGatesEnabled(),
		DecisionRecord: settings.DecisionRecordEnabled(),
		ReasoningBoost: settings.ReasoningBoostEnabled(),
		Reason:         "ready",
	}
	if !settings.Enabled {
		status.Reason = "off"
	}
	if ws.AgentCoordinator != nil {
		status = ws.AgentCoordinator.SageStatus(sessionID)
	}
	return proto.SageOverview{
		SessionID: sessionID,
		Settings:  settings,
		Status:    status,
		Personas:  sagePersonaViews(personas),
	}, nil
}

// SaveSagePersona creates or updates a custom persona in the requested scope
// (project by default, or user) and invalidates the coordinator's catalog.
func (b *Backend) SaveSagePersona(workspaceID string, in proto.SagePersonaInput) (proto.SagePersonaView, error) {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return proto.SagePersonaView{}, err
	}
	p := &sage.Persona{
		Name:     strings.ToLower(strings.TrimSpace(in.Name)),
		Title:    strings.TrimSpace(in.Title),
		Summary:  strings.TrimSpace(in.Summary),
		Triggers: trimList(in.Triggers),
		Globs:    trimList(in.Globs),
		Evidence: trimList(in.Evidence),
		Order:    in.Order,
		Priority: in.Priority,
		Playbook: strings.TrimSpace(in.Playbook),
	}
	if err := p.Validate(); err != nil {
		return proto.SagePersonaView{}, err
	}
	userDir, projectDir := SagePersonaDirs(ws.Path)
	dir := projectDir
	switch strings.ToLower(strings.TrimSpace(in.Scope)) {
	case "", "project":
		dir = projectDir
	case "user":
		dir = userDir
	default:
		return proto.SagePersonaView{}, fmt.Errorf("scope must be project or user")
	}
	path, err := sage.Save(dir, p)
	if err != nil {
		return proto.SagePersonaView{}, err
	}
	p.Path = path
	if ws.AgentCoordinator != nil {
		ws.AgentCoordinator.InvalidateSage()
	}
	return sagePersonaView(p), nil
}

// DeleteSagePersona removes a custom persona file. scope selects project or
// user; empty tries project first, then user.
func (b *Backend) DeleteSagePersona(workspaceID, name, scope string) error {
	ws, err := b.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	name = strings.ToLower(strings.TrimSpace(name))
	userDir, projectDir := SagePersonaDirs(ws.Path)
	var dirs []string
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "", "project":
		dirs = []string{projectDir}
		if strings.TrimSpace(scope) == "" {
			dirs = append(dirs, userDir)
		}
	case "user":
		dirs = []string{userDir}
	default:
		return fmt.Errorf("scope must be project or user")
	}
	var lastErr error
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if err := sage.Delete(dir, name); err == nil {
			if ws.AgentCoordinator != nil {
				ws.AgentCoordinator.InvalidateSage()
			}
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no custom persona named %q", name)
	}
	return fmt.Errorf("delete Sage persona %q: %w", name, lastErr)
}

func trimList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}
