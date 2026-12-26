package agent

import "github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"

// auditMode returns the configured completion audit mode. An agent without a
// config (tests and manually wired workers) behaves like the default normal
// mode.
func (a *sessionAgent) auditMode() string {
	if a.taskContextConfig == nil {
		return config.AuditModeNormal
	}
	cfg := a.taskContextConfig.Config()
	if cfg == nil || cfg.Options == nil {
		return config.AuditModeNormal
	}
	return cfg.Options.AuditModeValue()
}

// auditEnabled reports whether completion audits, automatic and on demand,
// are available. Off disables both.
func (a *sessionAgent) auditEnabled() bool {
	return a.auditMode() != config.AuditModeOff
}

// evaluatorAutoEnabled reports whether the independent reviewer runs by itself
// at the end of a turn. Explicit test wiring without a config keeps the old
// automatic behavior; a real config turns the automatic review on only in
// strict audit mode. In normal mode the model decides through the audit tool.
func (a *sessionAgent) evaluatorAutoEnabled() bool {
	if a.taskContextConfig == nil {
		return true
	}
	cfg := a.taskContextConfig.Config()
	if cfg == nil || cfg.Options == nil {
		return false
	}
	return cfg.Options.EvaluatorAutoEnabled()
}
