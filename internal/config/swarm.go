package config

import "strings"

const (
	// DefaultSwarmRedTeamMaxRounds is the default number of red->blue fix
	// rounds when options.swarm.red_team.max_rounds is zero.
	DefaultSwarmRedTeamMaxRounds = 2
)

// SwarmRedTeamOptions configures adversarial red-team workers in /swarm.
// Every field is optional; the zero value keeps red-team rounds disabled.
type SwarmRedTeamOptions struct {
	// Enabled turns on red-team attack rounds between authors and verifiers.
	Enabled bool `json:"enabled,omitempty" jsonschema:"description=Enable adversarial red-team attack rounds between authors and verifiers in /swarm.,example=true"`
	// Model is the model role or reference ("small", "large", a role name)
	// that red-team workers run on. Empty falls back to verifier_model, then
	// the specialist's own model.
	Model string `json:"model,omitempty" jsonschema:"description=Model role or reference red-team workers run on (small, large or a role name). Empty falls back to verifier_model, then the specialist's own model.,example=large"`
	// MaxRounds is the maximum number of red->blue fix rounds before the
	// swarm may finish with open findings listed in [done]. Zero means 2.
	MaxRounds int `json:"max_rounds,omitempty" jsonschema:"description=Maximum red-to-blue fix rounds before proceeding with open findings. Zero means 2.,example=2"`
	// Techniques restricts which attack techniques red-team workers use.
	// Supported values: "mutation", "fuzz", "adversarial". Empty enables all.
	Techniques []string `json:"techniques,omitempty" jsonschema:"description=Attack techniques red-team workers use (mutation, fuzz, adversarial). Empty enables all.,example=mutation,example=fuzz,example=adversarial"`
}

// EffectiveMaxRounds returns MaxRounds, defaulting to 2 when zero or negative.
func (o SwarmRedTeamOptions) EffectiveMaxRounds() int {
	if o.MaxRounds <= 0 {
		return DefaultSwarmRedTeamMaxRounds
	}
	return o.MaxRounds
}

// EffectiveTechniques returns the normalized, deduplicated list of enabled
// red-team techniques. Empty or unrecognized entries fall back to all three.
func (o SwarmRedTeamOptions) EffectiveTechniques() []string {
	all := []string{"mutation", "fuzz", "adversarial"}
	if len(o.Techniques) == 0 {
		return all
	}
	allowed := map[string]bool{
		"mutation":    true,
		"fuzz":        true,
		"adversarial": true,
	}
	seen := make(map[string]bool, len(o.Techniques))
	out := make([]string, 0, len(o.Techniques))
	for _, raw := range o.Techniques {
		t := strings.ToLower(strings.TrimSpace(raw))
		if !allowed[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// SwarmOptions tunes /swarm. Every field is optional; the zero value keeps
// the built-in behavior.
type SwarmOptions struct {
	// WorkerModel is the model role or reference ("small", "large", a role
	// name) that author workers run on. Empty keeps each specialist's own
	// model, or the coordinator's model when the specialist has none.
	WorkerModel string `json:"worker_model,omitempty" jsonschema:"description=Model role or reference author workers run on (small, large or a role name). Empty keeps each specialist's own model.,example=small"`
	// VerifierModel is the model role or reference for quality_only
	// verifiers. Empty keeps the specialist's own model.
	VerifierModel string `json:"verifier_model,omitempty" jsonschema:"description=Model role or reference quality_only verifiers run on. Empty keeps the specialist's own model.,example=large"`
	// EscalateModel is the stronger model an assignment moves to after it
	// failed EscalateAfter times. Empty means "large".
	EscalateModel string `json:"escalate_model,omitempty" jsonschema:"description=Stronger model role an assignment moves to after repeated failures. Empty means large.,example=large"`
	// EscalateAfter is how many failures of one assignment move it to
	// EscalateModel. Zero means 2; a negative value turns escalation off.
	EscalateAfter int `json:"escalate_after,omitempty" jsonschema:"description=Failures of one assignment before it moves to the stronger model. Zero means 2; negative turns escalation off.,example=2"`
	// BudgetUSD caps what one swarm may spend, in US dollars, across the
	// coordinator and every worker. Zero means no cap.
	BudgetUSD float64 `json:"budget_usd,omitempty" jsonschema:"description=Spend cap in US dollars for one swarm, coordinator and workers together. Zero means no cap.,example=5"`
	// BudgetTokens caps the tokens one swarm may use across the coordinator
	// and every worker. Zero means no cap.
	BudgetTokens int64 `json:"budget_tokens,omitempty" jsonschema:"description=Token cap for one swarm, coordinator and workers together. Zero means no cap.,example=2000000"`
	// MaxWorkers caps how many swarm workers run at once. Zero adapts the
	// limit between 2 and 8 to rate limits and failures.
	MaxWorkers int `json:"max_workers,omitempty" jsonschema:"description=How many swarm workers may run at once. Zero adapts between 2 and 8 to rate limits and failures.,example=4"`
	// StallMinutes is how long a worker may go without progress before it
	// is cancelled and reported to the coordinator. Zero means 10; a
	// negative value turns the watchdog off.
	StallMinutes int `json:"stall_minutes,omitempty" jsonschema:"description=Minutes a worker may go without progress before it is cancelled and reported. Zero means 10; negative turns it off.,example=10"`
	// RedTeam configures adversarial red-team workers that attack authored
	// code before final verification.
	RedTeam SwarmRedTeamOptions `json:"red_team,omitempty" jsonschema:"description=Adversarial red-team settings for /swarm."`
}
