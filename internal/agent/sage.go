package agent

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/notify"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/home"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/pubsub"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/sage"
)

// sageFileHint matches path-like tokens in a prompt (src/app.tsx, internal/x.go)
// so file globs can help persona detection without touching the filesystem.
var sageFileHint = regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_./\\-]*\.[A-Za-z0-9]{1,10}`)

// ensureSageRouter lazily initializes the per-session Sage router so
// coordinators constructed directly in tests work too.
func (c *coordinator) ensureSageRouter() *sage.Router {
	c.sageMu.Lock()
	defer c.sageMu.Unlock()
	if c.sageRouter == nil {
		c.sageRouter = sage.NewRouter()
	}
	return c.sageRouter
}

// Sage dirs, in discovery order: user scope first, project scope last, so a
// project persona shadows a user persona and either shadows a built-in.
func (c *coordinator) sageDirs() []string {
	var dirs []string
	if user := strings.TrimSpace(home.Config()); user != "" {
		dirs = append(dirs, filepath.Join(user, "atlas", "sage"))
	}
	if c.cfg != nil {
		if wd := strings.TrimSpace(c.cfg.WorkingDir()); wd != "" {
			dirs = append(dirs, filepath.Join(wd, ".atlas", "sage"))
		}
	}
	return dirs
}

// DiscoverSagePersonas returns the built-in and custom personas, cached until
// the directories change or a persona is saved or removed.
func (c *coordinator) discoverSagePersonas() []*sage.Persona {
	dirs := c.sageDirs()
	key := strings.Join(dirs, "\x00")
	c.sageMu.RLock()
	if c.sageCatalog != nil && c.sageCatalogKey == key {
		cached := c.sageCatalog
		c.sageMu.RUnlock()
		return cached
	}
	c.sageMu.RUnlock()

	list := sage.Discover(dirs)
	c.sageMu.Lock()
	c.sageCatalog = list
	c.sageCatalogKey = key
	c.sageMu.Unlock()
	return list
}

// InvalidateSage drops the persona catalog cache so authored or removed
// personas appear on the next turn.
func (c *coordinator) InvalidateSage() {
	c.sageMu.Lock()
	c.sageCatalog = nil
	c.sageCatalogKey = ""
	c.sageMu.Unlock()
}

// SagePersonas returns the current persona catalog.
func (c *coordinator) SagePersonas() []*sage.Persona {
	return c.discoverSagePersonas()
}

func (c *coordinator) sageSettings() sage.Settings {
	if c.cfg == nil {
		return sage.Settings{}
	}
	cfg := c.cfg.Config()
	if cfg == nil {
		return sage.Settings{}
	}
	return cfg.Sage.Normalized()
}

func (c *coordinator) sageInput(prompt string) sage.Input {
	hints := sageFileHint.FindAllString(prompt, 16)
	return sage.Input{Prompt: prompt, Files: hints}
}

// sageSelectTurn selects the personas for a main-session turn and records
// them as the session's active set.
func (c *coordinator) sageSelectTurn(sessionID, prompt string) sage.Result {
	return c.ensureSageRouter().Select(sessionID, c.discoverSagePersonas(), c.sageInput(prompt), c.sageSettings())
}

// sagePrepareTurn is the session-agent hook called once per turn before the
// first model step. A visible notice tells the user which personas the turn
// will think with whenever the set changes.
func (c *coordinator) sagePrepareTurn(sessionID, prompt string) {
	result := c.sageSelectTurn(sessionID, prompt)
	if !result.Enabled || !result.Changed || len(result.Personas) == 0 || c.notify == nil {
		return
	}
	names := make([]string, 0, len(result.Personas))
	for _, persona := range result.Personas {
		names = append(names, persona.Name)
	}
	c.notify.Publish(pubsub.CreatedEvent, notify.Notification{
		SessionID: sessionID,
		Type:      notify.TypeCapabilityNotice,
		Message:   "Sage personas: " + strings.Join(names, ", "),
	})
}

// sageOverlayFor returns the rendered <sage> envelope for the session's
// current active personas; it is refreshed on every model step so an in-turn
// sage_control call changes the persona set immediately.
func (c *coordinator) sageOverlayFor(sessionID string) string {
	settings := c.sageSettings()
	state := c.ensureSageRouter().State(sessionID, settings)
	if !state.Enabled || len(state.Active) == 0 {
		return ""
	}
	list := c.discoverSagePersonas()
	personas := make([]*sage.Persona, 0, len(state.Active))
	for _, name := range state.Active {
		if p, ok := sage.Find(list, name); ok {
			personas = append(personas, p)
		}
	}
	if len(personas) == 0 {
		return ""
	}
	return sage.RenderEnvelope(sage.Result{Enabled: true, Personas: personas}, settings)
}

// sageEnvelopeForWork renders the Sage envelope for delegated work (sub-agents
// and swarm workers). The parent session's active personas are inherited and
// the task text may add more.
func (c *coordinator) sageEnvelopeForWork(parentSessionID, text string) string {
	settings := c.sageSettings()
	router := c.ensureSageRouter()
	state := router.State(parentSessionID, settings)
	if !state.Enabled {
		return ""
	}
	effective := settings
	effective.PinnedPersonas = append([]string{}, state.Pinned...)
	for _, name := range state.Active {
		if !containsFold(effective.PinnedPersonas, name) {
			effective.PinnedPersonas = append(effective.PinnedPersonas, name)
		}
	}
	list := c.discoverSagePersonas()
	matches := sage.Detect(list, c.sageInput(text), effective)
	if len(matches) == 0 {
		return ""
	}
	personas := make([]*sage.Persona, 0, len(matches))
	for _, m := range matches {
		personas = append(personas, m.Persona)
	}
	return sage.RenderEnvelope(sage.Result{Enabled: true, Personas: personas}, settings)
}

// sageReasoningActive reports whether Sage is on for sessionID and the
// reasoning boost is enabled.
func (c *coordinator) sageReasoningActive(sessionID string) bool {
	settings := c.sageSettings()
	if !settings.ReasoningBoostEnabled() {
		return false
	}
	return c.ensureSageRouter().State(sessionID, settings).Enabled
}

// SageStatus reports Sage mode's effective state for sessionID.
func (c *coordinator) SageStatus(sessionID string) proto.SageStatus {
	settings := c.sageSettings()
	state := c.ensureSageRouter().State(sessionID, settings)
	return proto.SageStatus{
		Enabled:        state.Enabled,
		Active:         state.Active,
		Pinned:         state.Pinned,
		Override:       state.Override,
		Revision:       state.Revision,
		Reason:         state.Reason,
		ConfigEnabled:  settings.Enabled,
		EvidenceGates:  settings.EvidenceGatesEnabled(),
		DecisionRecord: settings.DecisionRecordEnabled(),
		ReasoningBoost: settings.ReasoningBoostEnabled(),
	}
}

// SetSageOverride pins Sage on/off for one session (used by the tool and the
// session API). Nil removes the override.
func (c *coordinator) SetSageOverride(sessionID string, enabled *bool) bool {
	return c.ensureSageRouter().SetOverride(sessionID, enabled)
}

// SetSagePinned replaces the session-only persona pins.
func (c *coordinator) SetSagePinned(sessionID string, names []string) {
	c.ensureSageRouter().SetPinned(sessionID, names)
}

// sessionIDFromContext resolves the calling session from tool context,
// falling back to an empty string (most recent session).
func sessionIDFromContext(ctx context.Context) string {
	if id := strings.TrimSpace(tools.GetSessionFromContext(ctx)); id != "" {
		return id
	}
	return strings.TrimSpace(modeSessionIDFromContext(ctx))
}

func containsFold(list []string, name string) bool {
	for _, item := range list {
		if strings.EqualFold(item, name) {
			return true
		}
	}
	return false
}

// sageEffortRank orders the reasoning levels providers commonly expose.
var sageEffortRank = map[string]int{
	"none": 0, "minimal": 1, "low": 2, "medium": 3, "high": 4, "xhigh": 5, "max": 6,
}

// highestSageEffort returns the strongest recognized reasoning level, or ""
// when none of the levels is recognized.
func highestSageEffort(levels []string) string {
	best, bestRank := "", -1
	for _, level := range levels {
		rank, ok := sageEffortRank[strings.ToLower(strings.TrimSpace(level))]
		if !ok {
			continue
		}
		if rank > bestRank {
			best, bestRank = level, rank
		}
	}
	return best
}

// elevateReasoning raises the request's reasoning configuration to the
// model's highest level while Sage is active. It leaves the session's
// configured model untouched; only this request's provider options change.
func (a *sessionAgent) elevateReasoning(call fantasy.Call, model Model) fantasy.Call {
	if a.taskContextConfig == nil || !model.CatwalkCfg.CanReason {
		return call
	}
	boosted := model
	changed := false
	if top := highestSageEffort(model.CatwalkCfg.ReasoningLevels); top != "" {
		if top != effectiveReasoningEffort(model) {
			boosted.ModelCfg.ReasoningEffort = top
			changed = true
		}
	} else if !model.ModelCfg.Think {
		// Models with a plain thinking toggle rather than named levels.
		boosted.ModelCfg.Think = true
		changed = true
	}
	if !changed {
		return call
	}
	provider, ok := a.taskContextConfig.Config().Providers.Get(model.ModelCfg.Provider)
	if !ok {
		return call
	}
	opts, _ := resolveProviderOptions(boosted, provider)
	if len(opts) == 0 {
		return call
	}
	call.ProviderOptions = opts
	return call
}
