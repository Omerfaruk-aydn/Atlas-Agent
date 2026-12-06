package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SkillCompilerOptions configures the Watch-Me-Once skill recorder, compiler,
// deterministic replayer, and self-healing drift repair behavior.
type SkillCompilerOptions struct {
	Enabled             *bool  `json:"enabled,omitempty" jsonschema:"description=Enable the skill_recorder tool for recording and compiling user flows into deterministic workflows,default=true"`
	StorageDir          string `json:"storage_dir,omitempty" jsonschema:"description=Project-relative directory for recordings and compiled workflows,default=.atlas/skill-compiler"`
	WorkflowsDir        string `json:"workflows_dir,omitempty" jsonschema:"description=Project-relative directory for shareable workflows.Recipe JSON files,default=.atlas/workflows"`
	SkillsDir           string `json:"skills_dir,omitempty" jsonschema:"description=Project-relative directory for generated SKILL.md files,default=.atlas/skills"`
	AllowTerminalReplay bool   `json:"allow_terminal_replay,omitempty" jsonschema:"description=Allow deterministic replay of recorded terminal commands,default=false"`
	AutoRepairOnDrift   *bool  `json:"auto_repair_on_drift,omitempty" jsonschema:"description=Hand failed steps to the repair agent on UI drift and save a versioned diff,default=true"`
	MaxStepsPerWorkflow int    `json:"max_steps_per_workflow,omitempty" jsonschema:"description=Maximum number of compiled steps per workflow,default=64"`
	StepTimeoutMS       int    `json:"step_timeout_ms,omitempty" jsonschema:"description=Default per-step timeout in milliseconds during deterministic replay,default=10000"`
}

// DefaultSkillCompilerOptions returns safe defaults for the skill compiler.
func DefaultSkillCompilerOptions() SkillCompilerOptions {
	enabled := true
	autoRepair := true
	return SkillCompilerOptions{
		Enabled:             &enabled,
		StorageDir:          ".atlas/skill-compiler",
		WorkflowsDir:        ".atlas/workflows",
		SkillsDir:           ".atlas/skills",
		AllowTerminalReplay: false,
		AutoRepairOnDrift:   &autoRepair,
		MaxStepsPerWorkflow: 64,
		StepTimeoutMS:       10000,
	}
}

// IsEnabled reports whether the skill compiler feature is enabled.
func (o SkillCompilerOptions) IsEnabled() bool {
	if o.Enabled == nil {
		return true
	}
	return *o.Enabled
}

// ShouldAutoRepair reports whether UI drift should trigger agent repair.
func (o SkillCompilerOptions) ShouldAutoRepair() bool {
	if o.AutoRepairOnDrift == nil {
		return true
	}
	return *o.AutoRepairOnDrift
}

// WithDefaults fills unset fields with DefaultSkillCompilerOptions values.
func (o SkillCompilerOptions) WithDefaults() SkillCompilerOptions {
	def := DefaultSkillCompilerOptions()
	if o.Enabled == nil {
		o.Enabled = def.Enabled
	}
	if strings.TrimSpace(o.StorageDir) == "" {
		o.StorageDir = def.StorageDir
	}
	if strings.TrimSpace(o.WorkflowsDir) == "" {
		o.WorkflowsDir = def.WorkflowsDir
	}
	if strings.TrimSpace(o.SkillsDir) == "" {
		o.SkillsDir = def.SkillsDir
	}
	if o.AutoRepairOnDrift == nil {
		o.AutoRepairOnDrift = def.AutoRepairOnDrift
	}
	if o.MaxStepsPerWorkflow <= 0 {
		o.MaxStepsPerWorkflow = def.MaxStepsPerWorkflow
	}
	if o.StepTimeoutMS <= 0 {
		o.StepTimeoutMS = def.StepTimeoutMS
	}
	return o
}

// Validate ensures all configured directories are project-relative and numeric
// bounds are within safe limits.
func (o SkillCompilerOptions) Validate() error {
	o = o.WithDefaults()
	for name, dir := range map[string]string{
		"storage_dir":   o.StorageDir,
		"workflows_dir": o.WorkflowsDir,
		"skills_dir":    o.SkillsDir,
	} {
		clean := filepath.Clean(dir)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("skill_compiler.%s must be a relative path inside the project: %q", name, dir)
		}
	}
	if o.MaxStepsPerWorkflow < 1 || o.MaxStepsPerWorkflow > 256 {
		return fmt.Errorf("skill_compiler.max_steps_per_workflow %d out of range (1-256)", o.MaxStepsPerWorkflow)
	}
	if o.StepTimeoutMS < 500 || o.StepTimeoutMS > 120000 {
		return fmt.Errorf("skill_compiler.step_timeout_ms %d out of range (500-120000)", o.StepTimeoutMS)
	}
	return nil
}
