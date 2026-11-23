package agent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// workflow status returns the whole engineering state, whose check, evidence
// and operation histories grow with every verification of a long session (a
// 35-minute visual build reached 225 KB). Only the recent end of a history
// decides the next step, so the reply keeps the newest entries of each list
// and says how many older ones were left out, within a fixed byte budget.
const (
	// statusBudget is the largest status reply sent to the model.
	statusBudget = 24 << 10
	// statusTextLimit bounds a single string field.
	statusTextLimit = 600
)

// compactStatus returns v as JSON-shaped data trimmed to statusBudget.
// Lists keep their newest entries (the end of the list) and gain a sibling
// "<name>_omitted" count; long strings are cut. Each pass halves the number
// of kept entries until the reply fits.
func compactStatus(v any) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(data) <= statusBudget {
		return v, nil
	}
	var tree any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, err
	}
	var out any
	for keep := 12; keep >= 1; keep /= 2 {
		out = trimStatus(tree, keep)
		if data, err := json.Marshal(out); err == nil && len(data) <= statusBudget {
			break
		}
	}
	if m, ok := out.(map[string]any); ok {
		m["status_note"] = fmt.Sprintf("Compact view: the full state was %d bytes. Lists show their newest entries; *_omitted counts the older ones, which stay recorded.", len(data))
	}
	return out, nil
}

func trimStatus(node any, keep int) any {
	switch n := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(n))
		for _, key := range slices.Sorted(maps.Keys(n)) {
			value := n[key]
			if list, ok := value.([]any); ok && len(list) > keep {
				out[key+"_omitted"] = len(list) - keep
				value = list[len(list)-keep:]
			}
			out[key] = trimStatus(value, keep)
		}
		return out
	case []any:
		out := make([]any, len(n))
		for i, item := range n {
			out[i] = trimStatus(item, keep)
		}
		return out
	case string:
		if len(n) > statusTextLimit {
			return validPrefix(n, statusTextLimit) + fmt.Sprintf("… [%d bytes]", len(n))
		}
		return n
	default:
		return n
	}
}
