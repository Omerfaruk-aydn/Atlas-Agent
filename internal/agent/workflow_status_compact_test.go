package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCompactStatusKeepsSmallStateAndTrimsLargeHistory(t *testing.T) {
	t.Parallel()
	small := map[string]any{"checks": []any{"a", "b"}}
	out, err := compactStatus(small)
	require.NoError(t, err)
	require.Equal(t, small, out)

	var checks []any
	for i := range 400 {
		checks = append(checks, map[string]any{"name": fmt.Sprint("check-", i), "evidence": strings.Repeat("e", 500), "passed": true})
	}
	big := map[string]any{"checks": checks, "goal": "ship", "operations": []any{"op"}}
	out, err = compactStatus(big)
	require.NoError(t, err)
	data, err := json.Marshal(out)
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), statusBudget)
	m := out.(map[string]any)
	require.Equal(t, "ship", m["goal"])
	kept := m["checks"].([]any)
	require.Equal(t, len(checks)-len(kept), m["checks_omitted"])
	// The newest entries are the ones kept.
	require.Equal(t, "check-399", kept[len(kept)-1].(map[string]any)["name"])
	require.Contains(t, m["status_note"], "Compact view")
}
