package agent

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/prompt"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// withModeSkills keeps startup, model switches and turns on one skill recipe.
func (c *coordinator) withModeSkills(ctx context.Context) context.Context {
	if mode, ok := c.sessionModeFromContext(ctx); ok {
		return prompt.WithRoleSkills(ctx, mode.PreferredSkills)
	}
	return ctx
}

// discoverModes returns the cached subagent/mode catalog for the current
// SubagentsPaths, refreshing from disk when the cache is empty or the
// configured paths changed.
func (c *coordinator) discoverModes() []*subagents.Subagent {
	var paths []string
	if c.cfg != nil {
		if cfg := c.cfg.Config(); cfg != nil && cfg.Options != nil {
			paths = cfg.Options.SubagentsPaths
		}
	}
	key := strings.Join(paths, "\x00")

	c.modesMu.RLock()
	if c.modesCache != nil && c.modesCacheKey == key {
		cached := c.modesCache
		c.modesMu.RUnlock()
		return cached
	}
	c.modesMu.RUnlock()

	discovered := subagents.Discover(paths)

	c.modesMu.Lock()
	c.modesCache = discovered
	c.modesCacheKey = key
	c.modesMu.Unlock()
	return discovered
}

// invalidateModesCache drops the cached mode catalog so newly authored or
// modified modes appear on the next discovery and automatic selection pass.
func (c *coordinator) invalidateModesCache() {
	c.modesMu.Lock()
	c.modesCache = nil
	c.modesCacheKey = ""
	c.modesMu.Unlock()
}

// ensureModeRouter lazily initializes the per-session auto mode router so
// coordinators constructed directly in unit tests also work.
func (c *coordinator) ensureModeRouter() *autoModeRouter {
	c.modesMu.Lock()
	defer c.modesMu.Unlock()
	if c.modeRouter == nil {
		c.modeRouter = newAutoModeRouter()
	}
	return c.modeRouter
}

// selectSessionMode picks or retains the active mode for sessionID based on
// promptText when Options.SessionMode is empty or "auto". Explicit configured
// modes are returned unchanged.
func (c *coordinator) selectSessionMode(sessionID, promptText string) (string, bool) {
	if c.cfg == nil {
		return "", false
	}
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil {
		return "", false
	}
	if !subagents.IsAutoSessionMode(cfg.Options.SessionMode) {
		if mode, ok := c.sessionModeFor(sessionID); ok {
			return mode.Name, false
		}
		return "", false
	}

	var available []string
	if coder, ok := cfg.Agents[config.AgentCoder]; ok {
		available = coder.AllowedTools
	}
	modeName, changed, reason, score := c.ensureModeRouter().Select(sessionID, promptText, c.discoverModes(), available)
	if changed {
		slog.Debug("Auto mode selected", "session_id", sessionID, "mode", modeName, "changed", changed, "score", score, "reason", reason)
		slog.Info("Auto mode selected", "session_id", sessionID, "mode", modeName, "changed", changed, "score", score, "reason", reason)
		// Tell the person the session itself changed specialty, the same
		// way a mid-turn mode_switch does, so an automatic shift (e.g.
		// frontend -> security) is visible in the chat instead of silent.
		if modeName != "" && c.notify != nil {
			c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
				SessionID: sessionID,
				Type:      notify.TypeCapabilityNotice,
				Message:   fmt.Sprintf("Switched to mode %q (automatic routing: %s)", modeName, reason),
			})
		}
	} else {
		slog.Debug("Auto mode kept", "session_id", sessionID, "mode", modeName, "changed", changed, "score", score, "reason", reason)
	}
	return modeName, changed
}

// ActiveMode returns the currently active mode name for sessionID (or the most
// recent session when sessionID is empty). Returns "" when running the ordinary
// coder prompt.
func (c *coordinator) ActiveMode(sessionID string) string {
	if mode, ok := c.sessionModeFor(sessionID); ok {
		return mode.Name
	}
	return ""
}

// A session mode puts the main session itself into a specialty instead of
// delegating to one: the mode's instructions are folded into the coder
// agent's own system prompt, and when a model role shares the mode's name
// the session switches to that model too. The catalog is the same one the
// agent tool delegates to (see internal/subagents' built-in modes plus
// anything the user has authored), so a mode behaves identically whether
// it is handed work or worn.

// sessionMode returns the active mode for the default/most-recent session.
func (c *coordinator) sessionMode() (*subagents.Subagent, bool) {
	return c.sessionModeFor("")
}

// sessionModeFromContext resolves the active mode for the session carried by
// ctx, falling back to the default/most-recent session when ctx carries none.
func (c *coordinator) sessionModeFromContext(ctx context.Context) (*subagents.Subagent, bool) {
	return c.sessionModeFor(modeSessionIDFromContext(ctx))
}

// sessionModeFor returns the mode active for sessionID. When
// Options.SessionMode is explicitly set (neither empty nor "auto"), that mode
// always wins. Otherwise, the per-session auto-selected or agent-switched mode
// is returned, or false when running the ordinary coder prompt.
func (c *coordinator) sessionModeFor(sessionID string) (*subagents.Subagent, bool) {
	if c.cfg == nil {
		return nil, false
	}
	cfg := c.cfg.Config()
	if cfg == nil || cfg.Options == nil {
		return nil, false
	}
	configured := strings.TrimSpace(cfg.Options.SessionMode)
	if !subagents.IsAutoSessionMode(configured) {
		mode, ok := subagents.Find(c.discoverModes(), configured)
		if !ok {
			slog.Warn("Configured session mode does not match any known mode; running the ordinary coder prompt", "mode", configured)
			return nil, false
		}
		return mode, true
	}

	c.modesMu.RLock()
	router := c.modeRouter
	c.modesMu.RUnlock()
	if router == nil {
		return nil, false
	}
	activeName := strings.TrimSpace(router.Active(sessionID))
	if activeName == "" {
		return nil, false
	}
	mode, ok := subagents.Find(c.discoverModes(), activeName)
	if !ok {
		return nil, false
	}
	return mode, true
}

// modeUsesTeamBoard reports whether the active session mode coordinates
// through the team board, which turns the team tools on without the
// tools.teams switch.
func (c *coordinator) modeUsesTeamBoard() bool {
	mode, ok := c.sessionMode()
	return ok && slices.Contains(mode.Tools, tools.TeamSendToolName)
}

// orchestrating reports whether the session wears the orchestrator mode.
func (c *coordinator) orchestrating() bool {
	mode, ok := c.sessionMode()
	return ok && strings.EqualFold(mode.Name, subagents.OrchestratorMode)
}

// formatSessionModeEnvelope formats mode into the standard <mode> block used
// by both withSessionMode and mid-turn mode overlays.
func formatSessionModeEnvelope(mode *subagents.Subagent) string {
	if mode == nil || strings.TrimSpace(mode.Instructions) == "" {
		return ""
	}
	return "\n\n<mode name=\"" + mode.Name + "\">\n" + mode.Instructions + "\n</mode>" + mode.RolePrompt()
}

// withSessionMode appends the active mode's instructions to a freshly
// built system prompt, in the same envelope buildSubagentSessionAgent
// uses for a delegated subagent, so the model sees one consistent shape
// either way. Returns systemPrompt unchanged when no mode is active.
func (c *coordinator) withSessionMode(systemPrompt string) string {
	return c.withSessionModeFor(context.Background(), systemPrompt)
}

// withSessionModeFor appends the active mode for ctx's session to systemPrompt.
func (c *coordinator) withSessionModeFor(ctx context.Context, systemPrompt string) string {
	mode, ok := c.sessionModeFromContext(ctx)
	if !ok {
		return systemPrompt
	}
	envelope := formatSessionModeEnvelope(mode)
	if envelope == "" {
		return systemPrompt
	}
	return systemPrompt + envelope
}

// modeOverlayFor returns a dynamic-context <mode> block when the agent
// switched modes mid-turn via mode_switch, so subsequent steps of the same
// turn wear the new mode without waiting for the next user turn.
func (c *coordinator) modeOverlayFor(sessionID string) string {
	c.modesMu.RLock()
	router := c.modeRouter
	c.modesMu.RUnlock()
	if router == nil {
		return ""
	}
	name := router.OverlayMode(sessionID)
	if name == "" {
		return ""
	}
	mode, ok := subagents.Find(c.discoverModes(), name)
	if !ok {
		return ""
	}
	return formatSessionModeEnvelope(mode)
}

// modeRevisionFor returns the per-session mode revision counter, advancing
// only when the session's active mode actually changes via Select, Use, or
// Clear.
func (c *coordinator) modeRevisionFor(sessionID string) uint64 {
	c.modesMu.RLock()
	router := c.modeRouter
	c.modesMu.RUnlock()
	if router == nil {
		return 0
	}
	return router.Revision(sessionID)
}

// modeEnvelopeFor returns the formatted <mode> envelope for sessionID's
// currently active mode, or "" when running the ordinary coder prompt.
func (c *coordinator) modeEnvelopeFor(sessionID string) string {
	mode, ok := c.sessionModeFor(sessionID)
	if !ok {
		return ""
	}
	return formatSessionModeEnvelope(mode)
}

// refreshSessionModeTools rebuilds and installs the active session agent's
// tool list so a mid-turn mode_switch (use, clear, or create) takes effect on
// the very next step of the same turn.
func (c *coordinator) refreshSessionModeTools(ctx context.Context, sessionID string) {
	if c.currentAgent == nil || c.cfg == nil {
		return
	}
	cfg := c.cfg.Config()
	if cfg == nil {
		return
	}
	agentCfg, ok := cfg.Agents[config.AgentCoder]
	if !ok {
		return
	}
	modeCtx := withModeSessionID(ctx, sessionID)
	built, err := c.buildTools(modeCtx, agentCfg, false)
	if err != nil {
		slog.Warn("Failed to refresh tools after session mode change", "session_id", sessionID, "error", err)
		return
	}
	c.currentAgent.SetTools(built)
}

// sessionModeModel resolves the model an active session mode should run
// on: the model role sharing its name, exactly as a named subagent
// resolves its own "model" field. Returns false when no mode is active,
// when no role of that name is configured -- a mode with no model
// assigned still contributes its prompt, just on the session's own model
// -- or when a legacy role fails to build, which is logged. Measured roles and
// roles opting into inheritance reject invalid explicit assignments.
func (c *coordinator) sessionModeModel(ctx context.Context) (Model, bool, error) {
	if c.cfg.Overrides().PreserveSelectedModel {
		return Model{}, false, nil
	}
	mode, ok := c.sessionModeFromContext(ctx)
	if !ok {
		return Model{}, false, nil
	}
	role := mode.Name
	if mode.Model != "" {
		role = mode.Model
	}
	roleCfg, ok := c.cfg.Config().ResolveRole(role)
	measured, enabled, err := c.cfg.ResolveMeasuredRole(role)
	if err != nil {
		return Model{}, false, err
	}
	if enabled {
		roleCfg, ok = measured, true
	}
	if !ok {
		return Model{}, false, nil
	}
	// A role model that exists but cannot actually serve (plan
	// exhausted, billing gone, no credential) must never hijack the
	// turn: fall back to the session's own selected model so the
	// conversation continues on the model the user is talking to. A
	// role naming a nonexistent provider/model keeps the hard error
	// downstream (broken explicit assignment, not an exhausted plan).
	if !c.cfg.Config().RoleModelUsable(roleCfg) && c.cfg.Config().ModelExists(roleCfg.Provider, roleCfg.Model) {
		slog.Warn("Session mode's model role is unavailable; staying on the session's own model",
			"mode", mode.Name, "provider", roleCfg.Provider, "model", roleCfg.Model)
		return Model{}, false, nil
	}
	model, err := c.resolveModel(ctx, roleCfg, false)
	if err != nil {
		if enabled || mode.InheritModel {
			return Model{}, false, err
		}
		slog.Warn("Session mode's model role failed to build; staying on the session's own model",
			"mode", mode.Name, "provider", roleCfg.Provider, "model", roleCfg.Model, "error", err)
		return Model{}, false, nil
	}
	return model, true, nil
}
