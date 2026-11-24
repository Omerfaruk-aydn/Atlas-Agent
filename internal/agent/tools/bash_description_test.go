package tools

import (
	"strings"
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/stretchr/testify/require"
)

// The description is plain text the model copies commands from, so shell
// syntax must reach it unescaped; and it is sent with every step, so it is
// kept small.
func TestBashDescriptionIsPlainTextAndSmall(t *testing.T) {
	t.Parallel()
	d := bashDescription(&config.Attribution{TrailerStyle: "co-authored-by", GeneratedWith: true}, "model", CommandPolicy{}, BashLimits{})
	require.Contains(t, d, `git commit -m "$(cat <<'EOF'`)
	require.Contains(t, d, `gh pr create --title "title" --body "$(cat <<'EOF'`)
	require.NotContains(t, d, "&lt;")
	require.NotContains(t, d, "&#39;")
	require.Contains(t, d, "Commit message here.\n\n💘 Generated with ATLAS-AGENT\n\nCo-Authored-By: ATLAS-AGENT <noreply@atlas-agent.local>\nEOF")
	require.Less(t, len(d), 5200)

	plain := bashDescription(&config.Attribution{}, "model", CommandPolicy{}, BashLimits{})
	require.Contains(t, plain, "Commit message here.\nEOF")
	require.False(t, strings.Contains(plain, "Generated with"))
}
