package agent

import (
	"strings"
	"unicode/utf8"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-ansi"
)

const (
	// maxTitleSourceBytes bounds how much of a prompt the title model reads.
	maxTitleSourceBytes = 4000
	// maxTitleRunes bounds a saved session title.
	maxTitleRunes = 100
	// resultSchemaInstructionPrefix starts the instruction a result schema
	// appends to a sub-agent's prompt.
	resultSchemaInstructionPrefix = "\n\nYour final reply must be only a JSON value"
)

// titleSource is the part of a prompt a session title is generated from. A
// swarm worker's prompt carries the shared swarm context before its own
// brief, and a structured run ends with the result-schema instruction; the
// title model would otherwise name the session after the shared task or
// answer the schema instead of writing a title.
func titleSource(prompt string) string {
	source := workerBrief(prompt)
	if before, _, ok := strings.Cut(source, swarmBriefClose); ok && source != prompt {
		source = before
	}
	if before, _, ok := strings.Cut(source, resultSchemaInstructionPrefix); ok {
		source = before
	}
	source = strings.TrimSpace(source)
	if len(source) > maxTitleSourceBytes {
		cut := maxTitleSourceBytes
		for cut > 0 && !utf8.RuneStart(source[cut]) {
			cut--
		}
		source = source[:cut]
	}
	return source
}

// usableTitle reports whether a generated title can be saved: not empty and
// not a JSON value, which a model emits when it answers the prompt instead
// of naming it.
func usableTitle(title string) bool {
	title = strings.TrimSpace(title)
	if title == "" {
		return false
	}
	switch title[0] {
	case '{', '[':
		return false
	}
	return true
}

// clampTitle shortens a title to maxTitleRunes.
func clampTitle(title string) string {
	if utf8.RuneCountInString(title) <= maxTitleRunes {
		return title
	}
	return ansi.Truncate(title, maxTitleRunes, "…")
}
