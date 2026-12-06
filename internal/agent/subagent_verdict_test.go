package agent

import (
	"testing"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/stretchr/testify/require"
)

func TestVerifierVerdict(t *testing.T) {
	t.Parallel()

	require.Equal(t, "pass", verifierVerdict(`{"verdict":"pass","checks_run":[],"findings":[],"summary":"ok"}`))
	require.Equal(t, "changes_required", verifierVerdict(` {"verdict":" Changes_Required "} `))
	require.Empty(t, verifierVerdict("All checks passed."))
	require.Empty(t, verifierVerdict(`{"verdict":`))
	require.Empty(t, verifierVerdict(`{"summary":"no verdict"}`))
}

func TestVerifierPassed(t *testing.T) {
	t.Parallel()

	require.True(t, verifierPassed(proto.SwarmWorker{State: "done"}))
	require.True(t, verifierPassed(proto.SwarmWorker{State: "done", Verdict: "pass"}))
	require.False(t, verifierPassed(proto.SwarmWorker{State: "done", Verdict: "changes_required"}))
	require.False(t, verifierPassed(proto.SwarmWorker{State: "failed"}))
	require.False(t, verifierPassed(proto.SwarmWorker{State: "cancelled", Verdict: "pass"}))
}
