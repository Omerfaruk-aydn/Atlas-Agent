package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestMentionsGit(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"commit the change", "değişiklikleri pushla", "open a PR", "PR aç",
		"create a pull request", "git status", "merge main", "yeni bir branch oluştur",
		"check the GitHub issue",
	} {
		require.True(t, MentionsGit(text), text)
	}
	for _, text := range []string{
		"build a 3D lighthouse scene", "fix the parser bug", "improve the project",
		"read the prompt", "add a price field",
	} {
		require.False(t, MentionsGit(text), text)
	}
}

// Without a git request bash is advertised without its commit and pull
// request procedure; the rule to commit only when asked stays.
func TestBashWithoutGitKeepsTheCommitRule(t *testing.T) {
	t.Parallel()
	full := bashDescription(&config.Attribution{TrailerStyle: "co-authored-by"}, "m", CommandPolicy{}, BashLimits{})
	require.Contains(t, full, "gh pr create")

	short := withoutGitSection(full)
	require.NotContains(t, short, "gh pr create")
	require.NotContains(t, short, "git commit -m")
	require.Contains(t, short, "only when the user asks")
	require.Contains(t, short, "<background_execution>", "the rest of the description is kept")
	require.Less(t, len(short), len(full)-1200)
	require.Equal(t, 1, strings.Count(short, "<git>"))
}

func TestScopeBashForGit(t *testing.T) {
	t.Parallel()
	bash := fantasy.NewAgentTool(BashToolName, "usage\n<git>\nlong procedure\n</git>\ntail", func(context.Context, struct{}, fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.ToolResponse{}, nil
	})
	palette := []fantasy.AgentTool{bash}

	require.Equal(t, palette, ScopeBashForGit(palette, true), "a git session keeps the full description")

	scoped := ScopeBashForGit(palette, false)
	desc := scoped[0].Info().Description
	require.NotContains(t, desc, "long procedure")
	require.True(t, strings.HasPrefix(desc, "usage\n<git>\n"))
	require.True(t, strings.HasSuffix(desc, "</git>\ntail"))
	require.Equal(t, desc, ScopeBashForGit(scoped, false)[0].Info().Description, "scoping twice changes nothing")
	require.Equal(t, bash.Info().Description, palette[0].Info().Description, "the palette itself is not changed")

	short := []fantasy.AgentTool{ShortSchemaTool(bash)}
	require.Equal(t, short, ScopeBashForGit(short, false), "a short bash has no section to cut")
}
