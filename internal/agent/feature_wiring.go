package agent

import (
	"context"
	"errors"
	"slices"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/browser"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/computer"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/dots"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/harnesstune"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skillcompiler"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
)

// harnessTuneDeps builds the dependencies of the harness_tune tool and of
// the weekly scheduler from the live configuration.
func (c *coordinator) harnessTuneDeps() HarnessTuneDeps {
	return HarnessTuneDeps{
		WorkDir: c.cfg.WorkingDir(),
		DataDir: func() string {
			if o := c.cfg.Config().Options; o != nil {
				return o.DataDirectory
			}
			return ""
		},
		Autotune: func() *config.HarnessAutotune {
			if o := c.cfg.Config().Options; o != nil {
				return o.HarnessAutotune
			}
			return nil
		},
		Capabilities: func() harnesstune.Capabilities { return HarnessTuneCapabilities(c.cfg.Config()) },
		Permissions:  c.permissions,
	}
}

// harnessTuneTick starts the scheduled tuning run when it is due and the
// coordinator is idle. It is cheap and returns immediately; the run itself
// happens in its own goroutine and is bounded by the configured budget.
func (c *coordinator) harnessTuneTick(ctx context.Context) {
	c.harnessTuneOnce.Do(func() {
		c.harnessTuneSched = NewHarnessTuneScheduler(c.harnessTuneDeps(), c.IsBusy)
	})
	c.harnessTuneSched.Tick(ctx)
}

// arbitrageTools registers arbitrage_status for the top-level agent.
func (c *coordinator) arbitrageTools() []fantasy.AgentTool {
	var (
		dataDir string
		arbCfg  *config.Arbitrage
	)
	if opts := c.cfg.Config().Options; opts != nil {
		dataDir = opts.DataDirectory
		arbCfg = opts.Arbitrage
	}
	return newArbitrageTools(dataDir, arbCfg)
}

// skillRecorderTools registers skill_recorder for the top-level agent when
// the agent allows it and it is not disabled.
func (c *coordinator) skillRecorderTools(isSubAgent bool, agent config.Agent) []fantasy.AgentTool {
	if isSubAgent || !slices.Contains(agent.AllowedTools, SkillRecorderToolName) {
		return nil
	}
	cfg := c.cfg.Config()
	if cfg.Options != nil && slices.Contains(cfg.Options.DisabledTools, SkillRecorderToolName) {
		return nil
	}
	var vaultProvider skillcompiler.VaultProvider
	if c.stateStore() != nil {
		vaultProvider = skillcompiler.StoreVaultProvider{Store: &vault.Store{State: c.stateStore(), Namespace: c.platformScope() + "/vault"}}
	}
	workingDir := c.cfg.WorkingDir()
	deps := SkillRecorderDeps{
		WorkingDir:    workingDir,
		VaultProvider: vaultProvider,
		Messages:      c.messages,
		RepairAgent:   c.skillRepairAgent(),
	}
	if cfg.Options != nil {
		deps.Options = cfg.Options.SkillCompiler
	}
	if !dots.IsWorkspace(workingDir) {
		deps.BrowserSession = func(_ context.Context, sessionID string) (browser.Session, error) {
			return browser.GetManager(c.browserOptions()).Session(sessionID)
		}
	}
	if cfg.Tools.Computer.IsEnabled() {
		if automation, ok := computer.OpenOrNil().(computer.AutomationBackend); ok {
			deps.DesktopBackend = automation
		}
	}
	return newSkillRecorderTools(deps)
}

// skillRepairAgent builds a model-backed RepairAgent for self-healing drifted
// replay steps when auto_repair_on_drift is enabled.
func (c *coordinator) skillRepairAgent() skillcompiler.RepairAgent {
	return newSkillRepairAgent(func(ctx context.Context) (Model, error) {
		if c.currentAgent != nil {
			if m := c.currentAgent.Model(); m.Model != nil {
				return m, nil
			}
		}
		large, small, _, _, err := c.buildAgentModels(ctx, true)
		if err != nil {
			return Model{}, err
		}
		if large.Model != nil {
			return large, nil
		}
		if small.Model != nil {
			return small, nil
		}
		return Model{}, errors.New("no model configured for skill drift repair")
	})
}

// browserOptions mirrors the options the browser tool applies, so a session
// taken for recording shares the manager the browser tool drives.
func (c *coordinator) browserOptions() browser.Options {
	cfg := c.cfg.Config().Tools.Browser
	return browser.Options{
		IsolateProfiles:      true,
		OverlayDisabled:      cfg.Overlay != nil && !*cfg.Overlay,
		OverlayReducedMotion: cfg.OverlayReducedMotion,
		ExecutablePath:       cfg.ExecutablePath,
		Headless:             cfg.IsHeadless(),
		UserDataDir:          cfg.GetUserDataDir(),
		UseRealProfile:       cfg.UsesRealProfile(),
		RealProfilePin:       cfg.GetRealProfilePin(),
		RemoteURL:            cfg.GetRemoteURL(),
		ActionTimeout:        cfg.GetActionTimeout(),
		IdleTimeout:          cfg.GetIdleTimeout(),
	}
}
