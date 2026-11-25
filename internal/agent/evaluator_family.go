package agent

import (
	"sort"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
)

// differentProviderRole picks deterministically among configured roles. An
// explicit evaluator role always wins; this helper only chooses the default.
func differentProviderRole(cfg *config.Config, authorProvider string, advisor *Model) (string, bool) {
	if cfg == nil || cfg.Options == nil {
		return "", false
	}
	if advisor != nil && advisor.ModelCfg.Provider != authorProvider {
		if _, ok := cfg.Options.ModelRoles["advisor"]; ok {
			return "advisor", true
		}
	}
	names := make([]string, 0, len(cfg.Options.ModelRoles))
	for name, selected := range cfg.Options.ModelRoles {
		if name != "evaluator" && selected.Provider != "" && selected.Provider != authorProvider {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return "", false
	}
	// A role meant for reviewing wins over one picked by name order, so
	// "review" is chosen before "backend".
	sort.Slice(names, func(i, j int) bool {
		ri, rj := reviewRoleRank(names[i]), reviewRoleRank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	return names[0], true
}

func reviewRoleRank(name string) int {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "review"):
		return 0
	case strings.Contains(lower, "critic"), strings.Contains(lower, "verif"), strings.Contains(lower, "test"):
		return 1
	}
	return 2
}
