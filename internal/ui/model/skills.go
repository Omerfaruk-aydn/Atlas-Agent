package model

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-style/v2"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/common"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/ui/styles"
)

type skillStatusItem struct {
	icon  string
	name  string
	title string
	// failed marks a skill that could not be loaded, so a group containing
	// it shows the error icon rather than a green dot.
	failed bool
	// description is reserved for future use (e.g. showing error details).
	description string
}

var builtinSkillsCache struct {
	once   sync.Once
	skills []*skills.Skill
}

func cachedBuiltinSkills() []*skills.Skill {
	builtinSkillsCache.once.Do(func() {
		builtinSkillsCache.skills = skills.DiscoverBuiltin()
	})
	return builtinSkillsCache.skills
}

// skillsInfo renders the skill discovery status section showing loaded and
// invalid skills.
func (m *UI) skillsInfo(width, maxItems int, isSection bool) string {
	t := m.com.Styles
	items := m.skillStatusItems()
	if len(items) == 0 {
		if isSection {
			return ""
		}
		title := t.Resource.Heading.Render(m.com.Text("Skills"))
		body := t.Resource.AdditionalText.Render(m.com.Text("None"))
		return lipgloss.NewStyle().Width(width).Render(fmt.Sprintf("%s\n\n%s", title, body))
	}

	title := t.Resource.Heading.Render(m.com.Text("Skills"))
	if isSection {
		title = common.SectionHeading(t, m.com.Text("Skills"), width, len(items))
	}
	return lipgloss.NewStyle().Width(width).
		Render(fmt.Sprintf("%s\n\n%s", title, skillsList(t, items, width, maxItems)))
}

// skillsListing renders the skills list on its own, without the section
// heading. See lspListing.
func (m *UI) skillsListing(width, maxItems int) string {
	t := m.com.Styles
	items := m.skillStatusItems()
	if len(items) == 0 {
		return t.Resource.AdditionalText.Render(m.com.Text("None"))
	}
	return skillsList(t, items, width, maxItems)
}

func (m *UI) skillStatusItems() []skillStatusItem {
	t := m.com.Styles
	var items []skillStatusItem
	stateNames := make(map[string]struct{}, len(m.skillStates))

	disabledSet := make(map[string]bool)
	if m.com != nil && m.com.Workspace != nil {
		if cfg := m.com.Config(); cfg != nil {
			for _, name := range cfg.Options.DisabledSkills {
				disabledSet[name] = true
			}
		}
	}

	states := slices.Clone(m.skillStates)
	slices.SortStableFunc(states, func(a, b *skills.SkillState) int {
		return strings.Compare(a.Path, b.Path)
	})
	for _, state := range states {
		name := state.Name
		if name == "" {
			name = filepath.Base(filepath.Dir(state.Path))
		}
		if disabledSet[name] {
			continue
		}
		if _, exists := stateNames[name]; exists {
			continue
		}
		stateNames[name] = struct{}{}
		failed := state.State == skills.StateError
		icon := t.Resource.OnlineIcon.String()
		if failed {
			icon = t.Resource.ErrorIcon.String()
		}
		items = append(items, skillStatusItem{
			icon:   icon,
			name:   name,
			title:  t.Resource.Name.Render(name),
			failed: failed,
		})
	}

	builtin := cachedBuiltinSkills()
	slices.SortStableFunc(builtin, func(a, b *skills.Skill) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, skill := range builtin {
		if _, ok := stateNames[skill.Name]; ok {
			continue
		}
		if disabledSet[skill.Name] {
			continue
		}
		items = append(items, skillStatusItem{
			icon:  t.Resource.OnlineIcon.String(),
			name:  skill.Name,
			title: t.Resource.Name.Render(skill.Name),
		})
	}

	slices.SortStableFunc(items, func(a, b skillStatusItem) int {
		return strings.Compare(a.name, b.name)
	})

	return items
}

type skillGroup struct {
	key   string
	items []skillStatusItem
}

// skillGroupPrefix is the category a hyphenated skill name belongs to. The
// built-in set uses "built-in-*", so its two-word prefix is kept whole
// instead of collapsing to "built".
func skillGroupPrefix(name string) string {
	parts := strings.SplitN(name, "-", 2)
	if len(parts) < 2 {
		return name
	}
	if parts[0] == "built" {
		return "built-in"
	}
	return parts[0]
}

// groupSkills folds runs of hyphenated siblings (blender-*, browser-*) into
// one row. A prefix that occurs once keeps the full name, so a normal skill
// is never shortened to a meaningless stem.
func groupSkills(items []skillStatusItem) []skillGroup {
	counts := make(map[string]int, len(items))
	for _, item := range items {
		counts[skillGroupPrefix(item.name)]++
	}

	groups := make([]skillGroup, 0, len(items))
	for _, item := range items {
		key := skillGroupPrefix(item.name)
		if counts[key] < 2 {
			key = item.name
		}
		if n := len(groups); n > 0 && groups[n-1].key == key {
			groups[n-1].items = append(groups[n-1].items, item)
			continue
		}
		groups = append(groups, skillGroup{key: key, items: []skillStatusItem{item}})
	}
	return groups
}

func skillsList(t *styles.Styles, items []skillStatusItem, width, maxItems int) string {
	if maxItems <= 0 {
		return ""
	}

	groups := groupSkills(items)
	remaining := 0
	if len(groups) > maxItems {
		for _, group := range groups[maxItems-1:] {
			remaining += len(group.items)
		}
		groups = groups[:maxItems-1]
	}

	renderedItems := make([]string, 0, len(groups)+1)
	for _, group := range groups {
		icon := group.items[0].icon
		for _, item := range group.items {
			if item.failed {
				icon = t.Resource.ErrorIcon.String()
				break
			}
		}
		extra := ""
		if len(group.items) > 1 {
			extra = t.Resource.CapabilityCount.Render(fmt.Sprintf("×%d", len(group.items)))
		}
		renderedItems = append(renderedItems, common.Status(t, common.StatusOpts{
			Icon:         icon,
			Title:        group.key,
			ExtraContent: extra,
		}, width))
	}
	if remaining > 0 {
		renderedItems = append(renderedItems,
			t.Resource.AdditionalText.Render(fmt.Sprintf(t.Text("… and %d more"), remaining)))
	}
	return lipgloss.JoinVertical(lipgloss.Left, renderedItems...)
}
