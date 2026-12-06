package config

import "fmt"

// validateFeatureOptions checks the option blocks of the optional features
// (harness auto-tuner, arbitrage, skill compiler, design sync and the live
// debugger) once all config sources are merged.
func (c *Config) validateFeatureOptions() error {
	if c.Options != nil {
		if err := c.Options.HarnessAutotune.Validate(); err != nil {
			return fmt.Errorf("invalid harness_autotune configuration: %w", err)
		}
		if err := c.Options.Arbitrage.Validate(); err != nil {
			return fmt.Errorf("invalid arbitrage configuration: %w", err)
		}
		if err := c.Options.SupplyChain.Validate(); err != nil {
			return fmt.Errorf("invalid supply_chain configuration: %w", err)
		}
		if err := c.Options.Proof.Validate(); err != nil {
			return fmt.Errorf("invalid proof configuration: %w", err)
		}
		if err := c.Options.SkillCompiler.Validate(); err != nil {
			return fmt.Errorf("invalid skill_compiler configuration: %w", err)
		}
		if err := c.Options.DesignSync.Validate(); err != nil {
			return fmt.Errorf("invalid design_sync configuration: %w", err)
		}
	}
	if err := c.Tools.LiveDebugger.Validate(); err != nil {
		return fmt.Errorf("invalid live_debugger configuration: %w", err)
	}
	return nil
}
