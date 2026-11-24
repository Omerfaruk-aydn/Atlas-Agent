package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoginPrintsTheAccountRiskWarning(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printAccountRiskWarning(&out)
	require.Contains(t, out.String(), "ACCOUNT WARNING")
	require.Contains(t, out.String(), "close the account")
}
