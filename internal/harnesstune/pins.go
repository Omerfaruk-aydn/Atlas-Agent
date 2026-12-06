package harnesstune

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// PinnedByProject returns the knobs the project's own JSON configuration sets
// explicitly. The tuner never overrides a setting a person chose: such knobs
// are left out of the search. Only atlas.json, .atlas.json and
// .atlas/atlas.json can be inspected; settings made in an atlasrc script are
// not visible here and must be listed in harness_autotune.pinned.
func PinnedByProject(workDir string) []string {
	var pinned []string
	for _, name := range []string{"atlas.json", ".atlas.json", filepath.Join(".atlas", "atlas.json")} {
		data, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil {
			continue
		}
		var doc struct {
			Options map[string]json.RawMessage `json:"options"`
		}
		if json.Unmarshal(data, &doc) != nil || doc.Options == nil {
			continue
		}
		for _, k := range Catalog() {
			if k.Gate != "" {
				// Any explicit list of disabled gates pins every gate.
				if harness := object(doc.Options["harness"]); harness != nil && harness["disabled_gates"] != nil {
					pinned = append(pinned, k.ID)
				}
				continue
			}
			node := doc.Options
			found := true
			for i, seg := range k.Path {
				raw, ok := node[seg]
				if !ok {
					found = false
					break
				}
				if i < len(k.Path)-1 {
					if node = object(raw); node == nil {
						found = false
						break
					}
				}
			}
			if found {
				pinned = append(pinned, k.ID)
			}
		}
	}
	slices.Sort(pinned)
	return slices.Compact(pinned)
}

func object(raw json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}
