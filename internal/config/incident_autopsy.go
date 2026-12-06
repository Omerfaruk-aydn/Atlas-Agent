package config

import "time"

const (
	// DefaultIncidentAutopsyMaxReproAttempts is the default maximum number of
	// reproduction attempts before an autopsy stops trying to reproduce.
	DefaultIncidentAutopsyMaxReproAttempts = 3
	// MaxIncidentAutopsyReproAttempts caps reproduction attempts so an autopsy
	// cannot loop indefinitely.
	MaxIncidentAutopsyReproAttempts = 10
	// DefaultIncidentAutopsyHypothesisWorkers is the default number of
	// read-only hypothesis workers launched in the root-cause swarm.
	DefaultIncidentAutopsyHypothesisWorkers = 3
	// MaxIncidentAutopsyHypothesisWorkers caps parallel hypothesis workers.
	MaxIncidentAutopsyHypothesisWorkers = 6
	// DefaultIncidentAutopsyCommandTimeoutSeconds is the per-command timeout
	// inside the isolated rehearsal copy.
	DefaultIncidentAutopsyCommandTimeoutSeconds = 300
)

// IncidentAutopsyOptions configures the incident_autopsy workflow.
// Every field is optional; the zero value uses safe built-in defaults.
type IncidentAutopsyOptions struct {
	// MaxReproAttempts caps how many reproduction iterations run inside the
	// rehearsal copy before giving up. Zero defaults to 3 (max 10).
	MaxReproAttempts int `json:"max_repro_attempts,omitempty" jsonschema:"description=Maximum reproduction attempts inside the rehearsal copy (default 3, max 10).,example=3"`
	// HypothesisWorkers sets how many read-only hypothesis workers the
	// root-cause swarm spawns. Zero defaults to 3 (range 1-6).
	HypothesisWorkers int `json:"hypothesis_workers,omitempty" jsonschema:"description=Number of read-only hypothesis workers in the root-cause swarm (default 3, range 1-6).,example=3"`
	// CommandTimeoutSeconds caps each reproduction or verification command in
	// seconds. Zero defaults to 300.
	CommandTimeoutSeconds int `json:"command_timeout_seconds,omitempty" jsonschema:"description=Timeout in seconds for each rehearsal reproduction or verification command (default 300).,example=300"`
	// StoreLessonsToErrMemory controls whether verified root causes and fixes
	// are persisted to .atlas/errors.json. Defaults to true when nil.
	StoreLessonsToErrMemory *bool `json:"store_lessons_to_errmemory,omitempty" jsonschema:"description=Persist verified incident fixes to .atlas/errors.json (default true).,example=true"`
	// DefaultTestCommands lists fallback existing-test commands evaluated by
	// the autopsy completion gate when the caller does not supply checks.
	DefaultTestCommands []string `json:"default_test_commands,omitempty" jsonschema:"description=Fallback test commands checked by the autopsy completion gate when none are provided."`
}

// EffectiveMaxReproAttempts returns a bounded reproduction attempt limit.
func (o IncidentAutopsyOptions) EffectiveMaxReproAttempts() int {
	if o.MaxReproAttempts <= 0 {
		return DefaultIncidentAutopsyMaxReproAttempts
	}
	if o.MaxReproAttempts > MaxIncidentAutopsyReproAttempts {
		return MaxIncidentAutopsyReproAttempts
	}
	return o.MaxReproAttempts
}

// EffectiveHypothesisWorkers returns a bounded hypothesis worker count.
func (o IncidentAutopsyOptions) EffectiveHypothesisWorkers() int {
	if o.HypothesisWorkers <= 0 {
		return DefaultIncidentAutopsyHypothesisWorkers
	}
	if o.HypothesisWorkers > MaxIncidentAutopsyHypothesisWorkers {
		return MaxIncidentAutopsyHypothesisWorkers
	}
	return o.HypothesisWorkers
}

// EffectiveCommandTimeout returns the per-command timeout duration.
func (o IncidentAutopsyOptions) EffectiveCommandTimeout() time.Duration {
	sec := o.CommandTimeoutSeconds
	if sec <= 0 {
		sec = DefaultIncidentAutopsyCommandTimeoutSeconds
	}
	return time.Duration(sec) * time.Second
}

// EffectiveStoreLessons reports whether verified lessons should be saved to
// errmemory.
func (o IncidentAutopsyOptions) EffectiveStoreLessons() bool {
	if o.StoreLessonsToErrMemory == nil {
		return true
	}
	return *o.StoreLessonsToErrMemory
}
