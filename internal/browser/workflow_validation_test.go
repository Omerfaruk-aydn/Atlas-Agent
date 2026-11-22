package browser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnsupportedConditionNamesTheValidOnes(t *testing.T) {
	t.Parallel()
	for _, condition := range []string{"", "window.game.orbs === 10"} {
		err := ValidateWorkflowRequest(Request{Action: "assert", Condition: condition, Selector: "#win"})
		require.ErrorContains(t, err, "unsupported condition")
		require.ErrorContains(t, err, "visible, hidden, text")
		require.ErrorContains(t, err, "eval")
	}
	err := ValidateWorkflowRequest(Request{Action: "wait_for", Selector: "body"})
	require.ErrorContains(t, err, "network_idle", "wait_for also lists its own conditions")
}
