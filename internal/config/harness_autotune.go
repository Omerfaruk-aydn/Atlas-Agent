package config

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// HarnessAutotune configures the repository-specific harness auto-tuner
// (internal/harnesstune). The tuner mines the repository's own failure
// corpus into replayable tasks, A/B tests bounded harness variants on them
// in disposable copies, and writes a variant to the project tuned profile
// only when it wins significantly without lowering the success rate. It is
// off unless Enabled is set.
type HarnessAutotune struct {
	Enabled *bool `json:"enabled,omitempty" jsonschema:"description=Let Atlas tune its own harness for this repository on a schedule. Spends model tokens in disposable copies of the repository; never touches the working tree.,default=false"`
	// AutoAdopt lets a scheduled run write a confirmed winner to the tuned
	// profile. Without it the winner is only stored as a pending proposal
	// that harness_tune adopt applies.
	AutoAdopt *bool `json:"auto_adopt,omitempty" jsonschema:"description=Write a confirmed winning variant to .atlas/tuned.json without asking. When false the winner is kept as a pending proposal for the harness_tune adopt action.,default=true"`
	// AllowTools lets the model run tools without prompts inside the
	// disposable bench copies. Tasks cannot be solved without it, so a tuner
	// that may not use tools can only report that the corpus is unsolvable.
	AllowTools bool `json:"allow_tools,omitempty" jsonschema:"description=Allow the model to run tools without prompts inside the disposable evaluation copies. Required for the tuner to produce meaningful results; commands still run on this machine.,default=false"`
	// Model is the explicit model ID both variants run with.
	Model string `json:"model,omitempty" jsonschema:"description=Explicit model ID used for every evaluation run (provider/model). Required to run.,example=anthropic/claude-sonnet-4"`
	// IntervalDays is the schedule period.
	IntervalDays int `json:"interval_days,omitempty" jsonschema:"description=Days between scheduled tuning runs; zero selects 7.,default=7,minimum=0,maximum=365"`
	// Repeats is how many times each task runs per variant.
	Repeats int `json:"repeats,omitempty" jsonschema:"description=Attempts per task and variant; fewer than 3 hides run-to-run variance. Zero selects 3.,default=3,minimum=0,maximum=10"`
	// MinTasks is the fewest corpus tasks a run needs.
	MinTasks int `json:"min_tasks,omitempty" jsonschema:"description=Fewest valid corpus tasks required before any model is run; zero selects 6.,default=6,minimum=0,maximum=64"`
	// MaxTasks caps the corpus size used per run.
	MaxTasks int `json:"max_tasks,omitempty" jsonschema:"description=Most corpus tasks used per run; zero selects 12.,default=12,minimum=0,maximum=64"`
	// MaxVariants caps the variants evaluated in one run, single-factor and
	// pairwise together.
	MaxVariants int `json:"max_variants,omitempty" jsonschema:"description=Most variants evaluated per run (single-knob and pairwise together); zero selects 8.,default=8,minimum=0,maximum=40"`
	// MaxPairs caps how many of those are pairwise combinations.
	MaxPairs int `json:"max_pairs,omitempty" jsonschema:"description=Most pairwise combinations of promising single-knob variants per run; zero selects 2.,default=2,minimum=0,maximum=10"`
	// MaxTokens, MaxCostUSD and MaxMinutes are the hard budget of a run.
	MaxTokens   int64   `json:"max_tokens,omitempty" jsonschema:"description=Token budget of one run across all evaluation attempts; zero selects 2000000.,default=2000000,minimum=0"`
	MaxCostUSD  float64 `json:"max_cost_usd,omitempty" jsonschema:"description=Money budget of one run in USD; zero selects 5.,default=5,minimum=0"`
	MaxMinutes  int     `json:"max_minutes,omitempty" jsonschema:"description=Wall-clock budget of one run in minutes; zero selects 120.,default=120,minimum=0,maximum=1440"`
	MinSavingsP float64 `json:"min_savings_percent,omitempty" jsonschema:"description=A tie in success is adopted only when it is at least this many percent cheaper per run; zero selects 10.,default=10,minimum=0,maximum=100"`
	// Knobs restricts tuning to these knob IDs; empty means every knob of
	// the catalog that applies.
	Knobs []string `json:"knobs,omitempty" jsonschema:"description=Restrict tuning to these knob IDs (for example harness.red_green or gate.evaluator). Empty tunes every applicable knob."`
	// Pinned lists knob IDs the tuner must never change.
	Pinned []string `json:"pinned,omitempty" jsonschema:"description=Knob IDs the tuner must never change. Knobs set explicitly in atlas.json or .atlas.json are pinned automatically."`
}

// Defaults of the auto-tuner.
const (
	DefaultAutotuneIntervalDays = 7
	DefaultAutotuneRepeats      = 3
	DefaultAutotuneMinTasks     = 6
	DefaultAutotuneMaxTasks     = 12
	DefaultAutotuneMaxVariants  = 8
	DefaultAutotuneMaxPairs     = 2
	DefaultAutotuneMaxTokens    = int64(2_000_000)
	DefaultAutotuneMaxCostUSD   = 5.0
	DefaultAutotuneMaxMinutes   = 120
	DefaultAutotuneSavingsP     = 10.0
)

// IsEnabled reports whether the tuner is switched on; nil is off.
func (a *HarnessAutotune) IsEnabled() bool { return a != nil && a.Enabled != nil && *a.Enabled }

// AutoAdoptEnabled reports whether a scheduled run may adopt a winner.
func (a *HarnessAutotune) AutoAdoptEnabled() bool {
	return a == nil || a.AutoAdopt == nil || *a.AutoAdopt
}

// Interval returns the schedule period.
func (a *HarnessAutotune) Interval() time.Duration {
	days := DefaultAutotuneIntervalDays
	if a != nil && a.IntervalDays > 0 {
		days = a.IntervalDays
	}
	return time.Duration(days) * 24 * time.Hour
}

// Resolved returns a copy with every zero value replaced by its default.
// The receiver may be nil.
func (a *HarnessAutotune) Resolved() HarnessAutotune {
	var r HarnessAutotune
	if a != nil {
		r = *a
	}
	r.Model = strings.TrimSpace(r.Model)
	r.IntervalDays = max(r.IntervalDays, 0)
	if r.IntervalDays == 0 {
		r.IntervalDays = DefaultAutotuneIntervalDays
	}
	if r.Repeats == 0 {
		r.Repeats = DefaultAutotuneRepeats
	}
	if r.MinTasks == 0 {
		r.MinTasks = DefaultAutotuneMinTasks
	}
	if r.MaxTasks == 0 {
		r.MaxTasks = DefaultAutotuneMaxTasks
	}
	if r.MaxVariants == 0 {
		r.MaxVariants = DefaultAutotuneMaxVariants
	}
	if r.MaxPairs == 0 {
		r.MaxPairs = DefaultAutotuneMaxPairs
	}
	if r.MaxTokens == 0 {
		r.MaxTokens = DefaultAutotuneMaxTokens
	}
	if r.MaxCostUSD == 0 {
		r.MaxCostUSD = DefaultAutotuneMaxCostUSD
	}
	if r.MaxMinutes == 0 {
		r.MaxMinutes = DefaultAutotuneMaxMinutes
	}
	if r.MinSavingsP == 0 {
		r.MinSavingsP = DefaultAutotuneSavingsP
	}
	r.Knobs = slices.Clone(r.Knobs)
	r.Pinned = slices.Clone(r.Pinned)
	return r
}

// Validate checks the ranges. Knob IDs are checked by the tuner, which owns
// the catalog.
func (a *HarnessAutotune) Validate() error {
	if a == nil {
		return nil
	}
	switch {
	case a.IntervalDays < 0 || a.IntervalDays > 365:
		return fmt.Errorf("harness_autotune.interval_days %d out of range 0-365", a.IntervalDays)
	case a.Repeats < 0 || a.Repeats > 10:
		return fmt.Errorf("harness_autotune.repeats %d out of range 0-10", a.Repeats)
	case a.MinTasks < 0 || a.MinTasks > 64 || a.MaxTasks < 0 || a.MaxTasks > 64:
		return fmt.Errorf("harness_autotune task counts out of range 0-64")
	case a.MinTasks > 0 && a.MaxTasks > 0 && a.MinTasks > a.MaxTasks:
		return fmt.Errorf("harness_autotune.min_tasks %d exceeds max_tasks %d", a.MinTasks, a.MaxTasks)
	case a.MaxVariants < 0 || a.MaxVariants > 40:
		return fmt.Errorf("harness_autotune.max_variants %d out of range 0-40", a.MaxVariants)
	case a.MaxPairs < 0 || a.MaxPairs > 10:
		return fmt.Errorf("harness_autotune.max_pairs %d out of range 0-10", a.MaxPairs)
	case a.MaxTokens < 0 || a.MaxCostUSD < 0 || a.MaxMinutes < 0 || a.MaxMinutes > 1440:
		return fmt.Errorf("harness_autotune budget out of range")
	case a.MinSavingsP < 0 || a.MinSavingsP > 100:
		return fmt.Errorf("harness_autotune.min_savings_percent %.1f out of range 0-100", a.MinSavingsP)
	}
	return nil
}
