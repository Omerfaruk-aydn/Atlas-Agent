package agent

import (
	"fmt"
	"slices"
	"strings"
)

const (
	ghostUsersMinViewportWidth  = 240
	ghostUsersMaxViewportWidth  = 3840
	ghostUsersMinViewportHeight = 240
	ghostUsersMaxViewportHeight = 2160
	ghostUsersMaxPersonas       = 8
)

// GhostViewport describes the browser viewport and device metrics a persona
// emulates during a ghost_users run.
type GhostViewport struct {
	Width             int     `json:"width" description:"Viewport width in CSS pixels (240-3840)."`
	Height            int     `json:"height" description:"Viewport height in CSS pixels (240-2160)."`
	Mobile            bool    `json:"mobile,omitempty" description:"Emulate a mobile device and touch screen."`
	DeviceScaleFactor float64 `json:"device_scale_factor,omitempty" description:"Device pixel ratio (default 1, or 3 for mobile)."`
}

// Validate checks that viewport dimensions are within safe bounds.
func (v GhostViewport) Validate() error {
	if v.Width < ghostUsersMinViewportWidth || v.Width > ghostUsersMaxViewportWidth {
		return fmt.Errorf("viewport width %d is out of range (%d-%d)", v.Width, ghostUsersMinViewportWidth, ghostUsersMaxViewportWidth)
	}
	if v.Height < ghostUsersMinViewportHeight || v.Height > ghostUsersMaxViewportHeight {
		return fmt.Errorf("viewport height %d is out of range (%d-%d)", v.Height, ghostUsersMinViewportHeight, ghostUsersMaxViewportHeight)
	}
	if v.DeviceScaleFactor < 0 || v.DeviceScaleFactor > 4 {
		return fmt.Errorf("viewport device_scale_factor %.2f is out of range (0-4)", v.DeviceScaleFactor)
	}
	return nil
}

// normalized returns a copy with a sensible default DeviceScaleFactor.
func (v GhostViewport) normalized() GhostViewport {
	if v.DeviceScaleFactor <= 0 {
		if v.Mobile {
			v.DeviceScaleFactor = 3
		} else {
			v.DeviceScaleFactor = 1
		}
	}
	return v
}

// GhostPersona defines one synthetic user profile that exercises the target
// application in a real browser.
type GhostPersona struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Summary      string        `json:"summary"`
	Viewport     GhostViewport `json:"viewport"`
	Instructions string        `json:"-"`
	Custom       bool          `json:"custom,omitempty"`
}

// defaultGhostPersonas is the balanced default set used when the caller
// omits the personas parameter.
var defaultGhostPersonas = []string{
	"novice",
	"impatient",
	"keyboard_only",
	"mobile",
}

// ghostPersonaCatalogOrder preserves a deterministic presentation order for
// error messages, tool docs, and listings.
var ghostPersonaCatalogOrder = []string{
	"novice",
	"impatient",
	"keyboard_only",
	"screen_reader",
	"mobile",
	"adversarial",
}

var ghostPersonaCatalog = map[string]GhostPersona{
	"novice": {
		ID:      "novice",
		Name:    "Novice User",
		Summary: "Reads every label literally, hesitates on ambiguous controls, and expects clear guidance.",
		Viewport: GhostViewport{
			Width:             1280,
			Height:            800,
			Mobile:            false,
			DeviceScaleFactor: 1,
		},
		Instructions: strings.TrimSpace(`
You are a first-time, non-technical user who has never seen this app before.
- Read headings, labels, helper text, and button copy literally.
- Hesitate whenever a label, icon-only button, or next step is ambiguous; test what happens if a novice clicks the most obvious-looking text or misreads an unclear affordance.
- Check onboarding, empty states, form field hints, confirmation feedback, and error messages: do they explain in plain language what happened and how to proceed?
- Flag jargon, unlabeled icons, misleading copy, dead ends, missing feedback after clicking, and broken primary flows.
`),
	},
	"impatient": {
		ID:      "impatient",
		Name:    "Impatient User",
		Summary: "Skims pages, double-clicks actions, hits Back mid-flow, and flags slow or unresponsive UI.",
		Viewport: GhostViewport{
			Width:             1440,
			Height:            900,
			Mobile:            false,
			DeviceScaleFactor: 1,
		},
		Instructions: strings.TrimSpace(`
You are an impatient user in a hurry who skims rather than reading instructions.
- Jump straight to primary CTAs and key flows without reading fine print.
- Double-click submit or action buttons rapidly to check for duplicate requests, broken state, or missing disabled/loading states.
- Use the browser Back and Forward buttons mid-flow and reload pages to see if state is lost, forms break, or unexpected errors appear.
- Measure page load and interaction latency using browser eval (e.g. performance.getEntriesByType('navigation') and performance.now() around clicks/navigations). Flag slow loads (>2000ms), sluggish interactions (>500ms without feedback), layout shifts, and missing progress indicators.
`),
	},
	"keyboard_only": {
		ID:      "keyboard_only",
		Name:    "Keyboard-Only User",
		Summary: "Navigates strictly with Tab, Shift+Tab, Enter, Space, arrows, and Escape with no mouse.",
		Viewport: GhostViewport{
			Width:             1280,
			Height:            800,
			Mobile:            false,
			DeviceScaleFactor: 1,
		},
		Instructions: strings.TrimSpace(`
You navigate strictly with a keyboard and NEVER use mouse clicks (do not use browser click, semantic_click, or pointer_click for navigation or activation).
- Use browser key actions ("tab", "enter", "escape", "arrowdown", "arrowup", "arrowleft", "arrowright") and key_combo ("Shift+Tab", "Space") to move through every interactive control.
- Verify there is a working skip-to-content link or clean top navigation order.
- After tabbing, inspect document.activeElement and its computed outline/box-shadow via browser eval to verify visible focus indicators on every focused element.
- Test modals, dropdowns, drawers, and menus for keyboard traps (unable to Tab out or close with Escape) and ensure focus moves logically and returns when a dialog closes.
- Flag unreachable controls, invisible focus rings, illogical tab order, keyboard traps, and non-interactive elements acting as buttons without Enter/Space support.
`),
	},
	"screen_reader": {
		ID:      "screen_reader",
		Name:    "Screen Reader User",
		Summary: "Navigates via the accessibility tree and audits labels, alt text, headings, landmarks, and live regions.",
		Viewport: GhostViewport{
			Width:             1280,
			Height:            800,
			Mobile:            false,
			DeviceScaleFactor: 1,
		},
		Instructions: strings.TrimSpace(`
You rely on a screen reader and navigate primarily through the accessibility tree (browser snapshot, observe, and find by ARIA role/name).
- Audit every interactive element (buttons, links, inputs, tabs, checkboxes, switches) for a meaningful accessible name and associated <label>, aria-label, or aria-labelledby.
- Check all images for appropriate alt text (decorative images should have empty alt="", informative images must describe content).
- Inspect heading hierarchy (h1 through h6) via browser eval: verify there is a clear h1 and no skipped heading levels.
- Verify ARIA landmarks (<main>, <nav>, <header>, <footer>, or equivalent roles) exist and are properly structured.
- Trigger form validation errors, toasts, and dynamic updates and check whether they use aria-live, role="alert", or role="status" so assistive tech announces them.
`),
	},
	"mobile": {
		ID:      "mobile",
		Name:    "Mobile Touch User",
		Summary: "Uses a 375x812 touch viewport and checks tap target size (<44px), overflow, and zoom.",
		Viewport: GhostViewport{
			Width:             375,
			Height:            812,
			Mobile:            true,
			DeviceScaleFactor: 3,
		},
		Instructions: strings.TrimSpace(`
You are using the app on a 375x812 mobile phone with touch input.
- Immediately apply the 375x812 mobile viewport emulation before inspecting layout.
- Check for horizontal overflow (document.documentElement.scrollWidth > window.innerWidth) on every screen you visit.
- Audit touch target sizes via browser eval: interactive buttons, links, and inputs smaller than 44x44 CSS pixels (or packed too tightly) are usability bugs.
- Inspect the viewport meta tag for zoom-blocking directives (user-scalable=no or maximum-scale=1).
- Check for overlapping text, clipped modals/drawers, sticky headers covering focused inputs, unreadable tiny fonts (<12px), and awkward mobile forms.
`),
	},
	"adversarial": {
		ID:      "adversarial",
		Name:    "Adversarial Tester",
		Summary: "Probes inputs with empty, huge, Unicode/RTL, emoji, script tags, negative numbers, and double submits.",
		Viewport: GhostViewport{
			Width:             1280,
			Height:            800,
			Mobile:            false,
			DeviceScaleFactor: 1,
		},
		Instructions: strings.TrimSpace(`
You are an adversarial QA tester probing edge-case inputs and state transitions (using safe, synthetic test payloads only).
- Test forms, search inputs, filters, and editable fields with:
  1. Empty and whitespace-only values ("   ").
  2. Very long strings (500+ characters without spaces).
  3. Unicode, diacritics, and RTL text ("مرحبا بالعالم", "שלום עולם", "Zürich naïve").
  4. Multi-codepoint emoji ("🚀👨‍👩‍👧‍👦🧪").
  5. HTML/script literal strings ("<script>alert(1)</script>", "\"><img src=x onerror=alert(1)>") to verify safe escaping (never expect or exploit real remote compromise; report any unescaped rendering or XSS).
  6. Numeric edge cases ("-1", "0", "999999999999", "NaN", "1e309").
  7. Rapid double-submission and stale-tab/back-button resubmission.
- Check browser console logs and network errors after edge inputs; flag unhandled exceptions, crashes, broken layouts, missing validation, or unescaped HTML injection.
`),
	},
}

// ValidGhostPersonaNames returns the ordered list of built-in persona names.
func ValidGhostPersonaNames() []string {
	return slices.Clone(ghostPersonaCatalogOrder)
}

// ResolveGhostPersonas validates and resolves requested persona names (or
// returns the default set when names is empty), applying an optional viewport
// override to every resolved persona.
func ResolveGhostPersonas(names []string, viewportOverride *GhostViewport) ([]GhostPersona, error) {
	if viewportOverride != nil {
		if err := viewportOverride.Validate(); err != nil {
			return nil, err
		}
	}

	rawNames := names
	if len(rawNames) == 0 {
		rawNames = defaultGhostPersonas
	}
	if len(rawNames) > ghostUsersMaxPersonas {
		return nil, fmt.Errorf("too many personas (%d); maximum is %d", len(rawNames), ghostUsersMaxPersonas)
	}

	seenBuiltIn := make(map[string]bool, len(rawNames))
	customCount := 0
	resolved := make([]GhostPersona, 0, len(rawNames))

	for _, raw := range rawNames {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("persona name cannot be empty; valid personas: %s, or \"custom: <description>\"", strings.Join(ghostPersonaCatalogOrder, ", "))
		}

		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "custom:") {
			desc := strings.TrimSpace(trimmed[len("custom:"):])
			if desc == "" {
				return nil, fmt.Errorf("custom persona requires a description after \"custom:\"")
			}
			customCount++
			id := "custom"
			if customCount > 1 {
				id = fmt.Sprintf("custom-%d", customCount)
			}
			p := GhostPersona{
				ID:      id,
				Name:    fmt.Sprintf("Custom Persona (%s)", id),
				Summary: desc,
				Viewport: GhostViewport{
					Width:             1280,
					Height:            800,
					Mobile:            false,
					DeviceScaleFactor: 1,
				},
				Instructions: fmt.Sprintf("You are acting as a custom user persona with the following profile and behavior:\n%s\n\nStay strictly in character, exercise the app's flows, capture screenshots of any UX, layout, copy, accessibility, performance, or functional issues you encounter, and report them clearly.", desc),
				Custom:       true,
			}
			if viewportOverride != nil {
				p.Viewport = viewportOverride.normalized()
			}
			resolved = append(resolved, p)
			continue
		}

		p, ok := ghostPersonaCatalog[lower]
		if !ok {
			return nil, fmt.Errorf("unknown persona %q; valid personas: %s, or \"custom: <description>\"", trimmed, strings.Join(ghostPersonaCatalogOrder, ", "))
		}
		if seenBuiltIn[p.ID] {
			continue
		}
		seenBuiltIn[p.ID] = true
		if viewportOverride != nil {
			p.Viewport = viewportOverride.normalized()
		} else {
			p.Viewport = p.Viewport.normalized()
		}
		resolved = append(resolved, p)
	}

	if len(resolved) == 0 {
		return nil, fmt.Errorf("at least one persona is required; valid personas: %s, or \"custom: <description>\"", strings.Join(ghostPersonaCatalogOrder, ", "))
	}
	return resolved, nil
}
