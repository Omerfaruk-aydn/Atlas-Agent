package webui

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestModelViewAlwaysSendsCosts guards the "Free" badge: a zero price must
// reach the browser as 0, not be dropped by omitempty, so a free model can be
// told apart from one whose price is simply missing.
func TestModelViewAlwaysSendsCosts(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(modelView{ID: "m", CostPer1MIn: 0, CostPer1MOut: 0})
	require.NoError(t, err)
	s := string(b)
	require.Contains(t, s, `"cost_per_1m_in":0`)
	require.Contains(t, s, `"cost_per_1m_out":0`)
}
