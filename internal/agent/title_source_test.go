package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestTitleSourceUsesTheWorkerBriefOnly(t *testing.T) {
	t.Parallel()
	schema := &resultSchema{raw: `{"type":"object"}`}
	prompt := swarmContextOpenTag + "\nSwarm task: build the whole thing\n</swarm_context>" +
		swarmBriefOpen + "Verify the integrated tree." + swarmBriefClose +
		"\n\n<task_context>files</task_context>" + schema.instruction()
	require.Equal(t, "Verify the integrated tree.", titleSource(prompt))
}

func TestTitleSourceDropsTheResultSchemaInstruction(t *testing.T) {
	t.Parallel()
	schema := &resultSchema{raw: `{"type":"object"}`}
	require.Equal(t, "Summarize the repo.", titleSource("Summarize the repo."+schema.instruction()))
	require.Equal(t, "Plain prompt", titleSource("  Plain prompt  "))
}

func TestTitleSourceBoundsLongPromptsOnRuneBoundaries(t *testing.T) {
	t.Parallel()
	source := titleSource(strings.Repeat("ğ", maxTitleSourceBytes))
	require.LessOrEqual(t, len(source), maxTitleSourceBytes)
	require.True(t, utf8.ValidString(source))
}

func TestUsableTitleRejectsJSONAndEmpty(t *testing.T) {
	t.Parallel()
	require.True(t, usableTitle("Verify inventory package"))
	require.False(t, usableTitle(""))
	require.False(t, usableTitle("   "))
	require.False(t, usableTitle(`{"verdict":"blocked"}`))
	require.False(t, usableTitle(` [1, 2]`))
}

func TestClampTitle(t *testing.T) {
	t.Parallel()
	require.Equal(t, "short", clampTitle("short"))
	clamped := clampTitle(strings.Repeat("a", maxTitleRunes+20))
	require.LessOrEqual(t, utf8.RuneCountInString(clamped), maxTitleRunes)
	require.True(t, strings.HasSuffix(clamped, "…"))
}
