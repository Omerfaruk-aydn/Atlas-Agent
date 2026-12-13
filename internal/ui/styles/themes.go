package styles

import (
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-charmtone"
)

// ThemeKeyForProvider returns a stable identifier for the theme
// associated with the given provider ID. Providers that share a theme
// yield the same key, so callers can cheaply detect when switching
// providers would not actually change the active theme and skip the
// expensive style rebuild. This is the single source of truth for the
// provider-to-theme mapping; [ThemeForProvider] builds on it.
func ThemeKeyForProvider(providerID string) string {
	switch providerID {
	case "hyper":
		return "hyper"
	default:
		return "default"
	}
}

// ThemeForProvider returns the Styles associated with the given provider
// ID. Unknown or empty provider IDs yield the default Atlas Pantera
// theme.
func ThemeForProvider(providerID string) Styles {
	switch ThemeKeyForProvider(providerID) {
	case "hyper":
		return HyperAtlasAgentObsidiana()
	default:
		return AtlasPantera()
	}
}

// ThemeOption is one selectable interface theme. Name is the stable
// identifier used by /theme and persisted state; Label is what the UI shows.
type ThemeOption struct {
	Name  string
	Label string
	Build func() Styles
}

// Themes returns the built-in themes in cycle order. The first is the
// default.
func Themes() []ThemeOption {
	return []ThemeOption{
		{Name: "atlas", Label: "Atlas", Build: AtlasPantera},
		{Name: "ember", Label: "Ember", Build: AtlasEmber},
		{Name: "ocean", Label: "Ocean", Build: AtlasOcean},
		{Name: "mono", Label: "Mono", Build: AtlasMono},
	}
}

// ThemeNames returns the theme identifiers in cycle order.
func ThemeNames() []string {
	themes := Themes()
	names := make([]string, len(themes))
	for i, t := range themes {
		names[i] = t.Name
	}
	return names
}

// ThemeByName builds the theme with the given name (case-insensitive) or
// label. Unknown names return false.
func ThemeByName(name string) (Styles, bool) {
	for _, t := range Themes() {
		if strings.EqualFold(t.Name, name) || strings.EqualFold(t.Label, name) {
			return t.Build(), true
		}
	}
	return Styles{}, false
}

// AtlasPantera returns the Atlas dark theme. It's the default style
// for the UI.
func AtlasPantera() Styles {
	return applyAtlasOverrides(quickStyle(baseDarkPalette()))
}

// baseDarkPalette is the shared dark neutral palette. Accent variants
// override a few fields before calling quickStyle.
func baseDarkPalette() quickStyleOpts {
	return quickStyleOpts{
		primary:   charmtone.Charple,
		secondary: charmtone.Dolly,
		accent:    charmtone.Bok,
		keyword:   charmtone.Blush,

		fgBase:       charmtone.Sash,
		fgMoreSubtle: charmtone.Steam,
		fgSubtle:     charmtone.Smoke,
		fgMostSubtle: charmtone.Squid,

		onPrimary: charmtone.Butter,

		bgBase:         charmtone.Pepper,
		bgLeastVisible: charmtone.BBQ,
		bgLessVisible:  charmtone.Char,
		bgMostVisible:  charmtone.Iron,

		separator: charmtone.Iron,

		destructive:       charmtone.Coral,
		error:             charmtone.Sriracha,
		warningSubtle:     charmtone.Zest,
		warning:           charmtone.Mustard,
		attention:         charmtone.Tang,
		busy:              charmtone.Citron,
		info:              charmtone.Malibu,
		infoMoreSubtle:    charmtone.Sardine,
		infoMostSubtle:    charmtone.Damson,
		success:           charmtone.Julep,
		successMoreSubtle: charmtone.Bok,
		successMostSubtle: charmtone.Guac,

		ansiBlack:   charmtone.BBQ,
		ansiRed:     charmtone.Coral,
		ansiGreen:   charmtone.Guac,
		ansiYellow:  charmtone.Mustard,
		ansiBlue:    charmtone.Charple,
		ansiMagenta: charmtone.Dolly,
		ansiCyan:    charmtone.Malibu,
		ansiWhite:   charmtone.Smoke,

		ansiBrightBlack:   charmtone.Iron,
		ansiBrightRed:     charmtone.Tuna,
		ansiBrightGreen:   charmtone.Julep,
		ansiBrightYellow:  charmtone.Zest,
		ansiBrightBlue:    charmtone.Guppy,
		ansiBrightMagenta: charmtone.Blush,
		ansiBrightCyan:    charmtone.Sardine,
		ansiBrightWhite:   charmtone.Salt,
	}
}

// applyAtlasOverrides applies the prompt and shell overrides shared by every
// Atlas variant, so an accent change never leaves those chrome elements on
// a stale color.
func applyAtlasOverrides(s Styles) Styles {
	// Bang ! prompt overrides - use Salt/Hazy/Larple colors.
	s.Editor.PromptBangIconFocused = s.Editor.PromptBangIconFocused.
		Foreground(charmtone.Salt).
		Background(charmtone.Hazy)
	s.Editor.PromptBangDotsFocused = s.Editor.PromptBangDotsFocused.
		Foreground(charmtone.Hazy)
	s.Editor.PromptBangDotsBlurred = s.Editor.PromptBangDotsBlurred.
		Foreground(charmtone.Larple)

	// Shell bar/prompt overrides - use Charple/Iron/Hazy colors.
	s.Messages.ShellBarFocused = s.Messages.ShellBarFocused.
		BorderForeground(charmtone.Charple)
	s.Messages.ShellBarBlurred = s.Messages.ShellBarBlurred.
		BorderForeground(charmtone.Iron)
	s.Messages.ShellPrompt = s.Messages.ShellPrompt.
		Foreground(charmtone.Hazy)
	s.Messages.ShellPromptBlurred = s.Messages.ShellPromptBlurred.
		Foreground(charmtone.Hazy)

	return s
}

// AtlasEmber is a warm accent variant of the dark theme.
func AtlasEmber() Styles {
	o := baseDarkPalette()
	o.primary = charmtone.Coral
	o.secondary = charmtone.Mustard
	o.accent = charmtone.Zest
	o.keyword = charmtone.Tuna
	return applyAtlasOverrides(quickStyle(o))
}

// AtlasOcean is a cool accent variant of the dark theme.
func AtlasOcean() Styles {
	o := baseDarkPalette()
	o.primary = charmtone.Malibu
	o.secondary = charmtone.Sardine
	o.accent = charmtone.Guppy
	o.keyword = charmtone.Damson
	return applyAtlasOverrides(quickStyle(o))
}

// AtlasMono is a low-chroma variant of the dark theme.
func AtlasMono() Styles {
	o := baseDarkPalette()
	o.primary = charmtone.Salt
	o.secondary = charmtone.Steam
	o.accent = charmtone.Squid
	o.keyword = charmtone.Smoke
	return applyAtlasOverrides(quickStyle(o))
}

// HyperAtlasAgentObsidiana returns the Hyper ATLAS-AGENT dark theme.
func HyperAtlasAgentObsidiana() Styles {
	return AtlasPantera()
}
