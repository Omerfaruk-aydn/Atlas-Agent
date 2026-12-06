package harnesstune

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// Phase names how a variant was generated.
type Phase string

// The phases of the bounded search.
const (
	PhaseSingle Phase = "single"
	PhasePair   Phase = "pair"
)

// Variant is one candidate: the baseline overrides plus a small set of
// changes. Changes maps a knob ID to its new value; a nil value removes the
// override so the default applies again.
type Variant struct {
	ID      string         `json:"id"`
	Phase   Phase          `json:"phase"`
	Changes map[string]any `json:"changes"`
}

// Apply returns the baseline with the variant's changes applied.
func (v Variant) Apply(base Overrides) Overrides {
	out := base.Clone()
	if out == nil {
		out = Overrides{}
	}
	for id, value := range v.Changes {
		k, ok := KnobByID(id)
		if !ok {
			continue
		}
		if value == nil || reflect.DeepEqual(normalize(value), k.Default) {
			delete(out, id)
			continue
		}
		out[id] = normalize(value)
	}
	return out
}

// Label renders the variant for reports, for example "harness.red_green=true".
func (v Variant) Label() string {
	ids := make([]string, 0, len(v.Changes))
	for id := range v.Changes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		value := v.Changes[id]
		if value == nil {
			value = "default"
		}
		parts = append(parts, fmt.Sprintf("%s=%v", id, value))
	}
	return strings.Join(parts, " + ")
}

// SearchSpace constrains which knobs a search may touch.
type SearchSpace struct {
	// Allowed restricts the catalog to these knob IDs; empty means all.
	Allowed []string
	// Pinned knobs are never changed.
	Pinned []string
	// Capabilities filters out knobs that cannot matter here.
	Capabilities Capabilities
	// Tested counts earlier evaluations per knob ID. Less-tested knobs go
	// first, so successive scheduled runs cover the whole catalog instead of
	// repeating the same few experiments.
	Tested map[string]int
}

// Knobs returns the catalog knobs the space permits, in search order: the
// least-tested first, ties in catalog order.
func (s SearchSpace) Knobs() []Knob {
	var out []Knob
	for _, k := range Catalog() {
		switch {
		case len(s.Allowed) > 0 && !slices.Contains(s.Allowed, k.ID):
		case slices.Contains(s.Pinned, k.ID):
		case k.Requires != "" && !s.Capabilities[k.Requires]:
		default:
			out = append(out, k)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return s.Tested[out[i].ID] < s.Tested[out[j].ID] })
	return out
}

// UnknownKnobs returns the IDs in ids that are not in the catalog.
func UnknownKnobs(ids []string) []string {
	var bad []string
	for _, id := range ids {
		if _, ok := KnobByID(id); !ok {
			bad = append(bad, id)
		}
	}
	return bad
}

// SingleFactor generates one-factor-at-a-time variants: for every permitted
// knob, each allowed value that differs from the one currently in effect.
// At most limit variants are returned; a non-positive limit returns none.
func SingleFactor(base Overrides, space SearchSpace, limit int) []Variant {
	var out []Variant
	if limit <= 0 {
		return out
	}
	for _, k := range space.Knobs() {
		current := base.Value(k)
		for _, value := range k.Values {
			if reflect.DeepEqual(normalize(value), current) {
				continue
			}
			if len(out) >= limit {
				return out
			}
			out = append(out, Variant{
				ID:      fmt.Sprintf("%s=%v", k.ID, value),
				Phase:   PhaseSingle,
				Changes: map[string]any{k.ID: value},
			})
		}
	}
	return out
}

// Pairwise combines promising single-factor variants into pairs of changes
// on two different knobs. promising must be ordered best first; pairs are
// generated in that order, so the strongest combinations are tried before
// the budget runs out. At most limit pairs are returned.
func Pairwise(promising []Variant, limit int) []Variant {
	var out []Variant
	for i := 0; i < len(promising) && len(out) < limit; i++ {
		for j := i + 1; j < len(promising) && len(out) < limit; j++ {
			a, b := promising[i], promising[j]
			if a.Phase != PhaseSingle || b.Phase != PhaseSingle || sharesKnob(a, b) {
				continue
			}
			changes := map[string]any{}
			for id, v := range a.Changes {
				changes[id] = v
			}
			for id, v := range b.Changes {
				changes[id] = v
			}
			pair := Variant{Phase: PhasePair, Changes: changes}
			pair.ID = pair.Label()
			out = append(out, pair)
		}
	}
	return out
}

func sharesKnob(a, b Variant) bool {
	for id := range a.Changes {
		if _, ok := b.Changes[id]; ok {
			return true
		}
	}
	return false
}
