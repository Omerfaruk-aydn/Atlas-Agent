// Package harnesstune is the repository-specific harness auto-tuner. It mines
// one repository's own failure corpus into replayable tasks, A/B tests a
// bounded set of real configuration variants on them in disposable copies
// with the existing evaluation engine, and writes a variant to the project's
// tuned profile only when it wins significantly without lowering the success
// rate. Every adoption is logged and reversible.
//
// The package owns no statistics and no bench engine: pass rates, the paired
// sign test and the bootstrap interval come from internal/evaluation, and
// tasks come from the failure corpus of internal/harnessmetrics.
package harnesstune

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// Knob is one tunable setting of the harness. Every knob maps to a field
// that exists in internal/config; TestCatalogPathsExist keeps that true.
type Knob struct {
	// ID is the stable name used in overrides, history and configuration:
	// the dotted path under "options" for a setting, or "gate.<name>" for a
	// gate that may be disabled.
	ID string
	// Path is the JSON path under "options". It is empty for gate knobs.
	Path []string
	// Gate is the gate name for a gate knob; a true override disables it.
	Gate string
	// Default is the value in effect while no override exists.
	Default any
	// Values are the alternatives the search may try, always including the
	// default so a tuned value can be reset.
	Values []any
	// Requires names a capability the repository's configuration must have
	// (see Capabilities) for the knob to make a measurable difference.
	Requires string
	// Note says in one line what the knob trades.
	Note string
}

// Capabilities says which optional parts of the configuration exist, so the
// search does not spend tokens on knobs that cannot change anything.
type Capabilities map[string]bool

// Capability names used by Knob.Requires.
const (
	CapRouter    = "router"
	CapAdvisor   = "advisor"
	CapEscalator = "escalator"
)

// GateNames are the gates the tuner may disable; a subset of what
// config.Harness.ValidateAblation accepts, limited to gates whose removal is
// a plain cost and latency trade rather than a lost safety boundary.
var GateNames = []string{"evaluator", "contract", "advisor", "goal_judge", "escalator", "victory_audit", "open_issues"}

func boolValues() []any { return []any{false, true} }

// Catalog returns the knobs of the search space in a fixed order.
func Catalog() []Knob {
	b := func(id, note string, def bool) Knob {
		return Knob{ID: "harness." + id, Path: []string{"harness", id}, Default: def, Values: boolValues(), Note: note}
	}
	n := func(path []string, def any, values []any, requires, note string) Knob {
		return Knob{ID: strings.Join(path, "."), Path: path, Default: def, Values: values, Requires: requires, Note: note}
	}
	knobs := []Knob{
		b("red_green", "require a failing check before the fix and the same check passing after", false),
		b("victory_audit", "re-run verification commands the agent claims passed", false),
		b("evaluator_repair", "one extra evaluator call to repair invalid JSON", false),
		b("adaptive_reasoning", "lower reasoning effort during read-only runs", true),
		b("observation_masking", "mask stale tool output in requests", true),
		b("context_epochs", "condense old steps in planned batches", true),
		b("polish_limit", "stop counting polish edits as progress", true),
		b("check_guard", "send work back when it weakens its own checks", true),
		b("request_checklist", "split multi-part requests into a checklist", true),
		b("strategy_hints", "suggest checks that verified similar projects", true),
		b("batching_hint", "remind the model to batch independent calls", true),
		b("diff_hygiene", "flag debug leftovers and secrets before finishing", true),
		b("rewrite_guard", "refuse whole-file rewrites that mostly keep the file", true),
		b("stable_tool_array", "keep the tool list stable for prompt caching", true),
		n([]string{"harness", "no_progress_steps"}, 8, []any{4, 8, 16}, "", "steps without evidence before a strategy review"),
		n([]string{"harness", "observation_keep_recent"}, 10, []any{5, 10, 20}, "", "recent tool results kept unmasked"),
		n([]string{"defer_tool_schemas"}, true, boolValues(), "", "send only core tool schemas first"),
		n([]string{"evaluator", "max_rounds"}, 2, []any{1, 2, 3}, "", "send-backs allowed from the completion gate"),
		n([]string{"router", "enabled"}, true, boolValues(), CapRouter, "route read-only steps to the fast model"),
		n([]string{"router", "min_dwell_steps"}, 3, []any{2, 3, 6}, CapRouter, "fewest steps between model switches"),
		n([]string{"router", "downshift_streak"}, 2, []any{1, 2, 4}, CapRouter, "read-only steps before moving to the fast model"),
		n([]string{"router", "error_streak"}, 2, []any{1, 2, 3}, CapRouter, "failing steps before escalating to the strong model"),
	}
	for _, g := range GateNames {
		requires := ""
		switch g {
		case "advisor":
			requires = CapAdvisor
		case "escalator":
			requires = CapEscalator
		}
		knobs = append(knobs, Knob{ID: "gate." + g, Gate: g, Default: false, Values: boolValues(), Requires: requires, Note: "disable the " + g + " gate"})
	}
	return knobs
}

// KnobByID looks a knob up in the catalog.
func KnobByID(id string) (Knob, bool) {
	for _, k := range Catalog() {
		if k.ID == id {
			return k, true
		}
	}
	return Knob{}, false
}

// KnobIDs lists every catalog knob ID, sorted.
func KnobIDs() []string {
	ids := make([]string, 0, 32)
	for _, k := range Catalog() {
		ids = append(ids, k.ID)
	}
	sort.Strings(ids)
	return ids
}

// Overrides maps a knob ID to the tuned value. An absent key means the
// default applies.
type Overrides map[string]any

// Clone returns an independent copy.
func (o Overrides) Clone() Overrides { return maps.Clone(o) }

// normalize makes JSON-decoded numbers comparable with catalog values.
func normalize(v any) any {
	switch n := v.(type) {
	case float64:
		if n == float64(int64(n)) {
			return int(n)
		}
	case int64:
		return int(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	}
	return v
}

// Normalize converts decoded numbers to ints where they are integral.
func (o Overrides) Normalize() Overrides {
	out := make(Overrides, len(o))
	for k, v := range o {
		out[k] = normalize(v)
	}
	return out
}

// Value returns the value in effect for a knob.
func (o Overrides) Value(k Knob) any {
	if v, ok := o[k.ID]; ok {
		return normalize(v)
	}
	return k.Default
}

// Validate checks that every override names a catalog knob and carries one of
// its allowed values.
func (o Overrides) Validate() error {
	for id, v := range o {
		k, ok := KnobByID(id)
		if !ok {
			return fmt.Errorf("unknown tuning knob %q", id)
		}
		if !slices.ContainsFunc(k.Values, func(a any) bool { return reflect.DeepEqual(normalize(a), normalize(v)) }) {
			return fmt.Errorf("value %v is not allowed for knob %s (allowed: %v)", v, id, k.Values)
		}
	}
	return nil
}

// Fragment renders the overrides as an Atlas config fragment: a JSON object
// with an "options" key, the shape the bench writes to .atlas.json and the
// shape of the tuned profile's derived configuration. Overrides equal to the
// default are still written, so a tuned value never depends on a default that
// might change later.
func (o Overrides) Fragment() (json.RawMessage, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	if len(o) == 0 {
		return json.RawMessage(`{}`), nil
	}
	options := map[string]any{}
	var disabled []string
	for id, v := range o {
		k, _ := KnobByID(id)
		if k.Gate != "" {
			if disable, _ := normalize(v).(bool); disable {
				disabled = append(disabled, k.Gate)
			}
			continue
		}
		node := options
		for _, seg := range k.Path[:len(k.Path)-1] {
			child, ok := node[seg].(map[string]any)
			if !ok {
				child = map[string]any{}
				node[seg] = child
			}
			node = child
		}
		node[k.Path[len(k.Path)-1]] = normalize(v)
	}
	if len(disabled) > 0 {
		sort.Strings(disabled)
		harness, _ := options["harness"].(map[string]any)
		if harness == nil {
			harness = map[string]any{}
			options["harness"] = harness
		}
		harness["disabled_gates"] = disabled
	}
	// A gate knob explicitly set to false still has to appear as "enabled";
	// that is the absence of the gate in disabled_gates, so only an empty
	// options object can remain.
	if len(options) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(map[string]any{"options": options})
}

// ValidateFragment strictly decodes a config fragment into the real config
// types and applies their own validation, so a variant that Atlas would
// refuse or silently ignore never reaches an evaluation or the profile.
func ValidateFragment(raw json.RawMessage) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var frag struct {
		Options *config.Options `json:"options"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&frag); err != nil {
		return fmt.Errorf("config fragment is not valid Atlas configuration: %w", err)
	}
	if frag.Options != nil {
		if err := frag.Options.Harness.ValidateAblation(); err != nil {
			return err
		}
		if r := frag.Options.Router; r != nil && (r.MinDwellSteps < 0 || r.DownshiftStreak < 0 || r.ErrorStreak < 0) {
			return fmt.Errorf("router thresholds must not be negative")
		}
		if e := frag.Options.Evaluator; e != nil && (e.MaxRounds < 0 || e.MaxRounds > 10) {
			return fmt.Errorf("evaluator.max_rounds %d out of range", e.MaxRounds)
		}
	}
	return nil
}

// Change is one knob moving from one value to another.
type Change struct {
	Knob string `json:"knob"`
	From any    `json:"from"`
	To   any    `json:"to"`
}

// Diff lists the knobs whose effective value differs between two override
// sets, sorted by knob ID.
func Diff(from, to Overrides) []Change {
	ids := map[string]bool{}
	for id := range from {
		ids[id] = true
	}
	for id := range to {
		ids[id] = true
	}
	var out []Change
	for id := range ids {
		k, ok := KnobByID(id)
		if !ok {
			continue
		}
		a, b := from.Value(k), to.Value(k)
		if !reflect.DeepEqual(a, b) {
			out = append(out, Change{Knob: id, From: a, To: b})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Knob < out[j].Knob })
	return out
}

func sortStrings(s []string) { sort.Strings(s) }
