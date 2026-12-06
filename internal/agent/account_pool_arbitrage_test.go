package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/arbitrage"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

type fixedRanker struct{ order []string }

func (r fixedRanker) RankAccounts(_, _, _ string, _ []string, _ time.Time) []string {
	return r.order
}

type recordingObserver struct {
	got []arbitrage.RequestObservation
}

func (o *recordingObserver) Observe(obs arbitrage.RequestObservation) { o.got = append(o.got, obs) }

func TestAccountPoolFollowsTheArbitrageRanking(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a"}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, credentials.NewAccounts(), a, b)
	pool.deps.ranker = fixedRanker{order: []string{"b", "a"}}

	resp, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "b", responseText(t, resp), "the ranker puts account b first")
}

func TestAccountPoolIgnoresAnInconsistentRanking(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a"}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, credentials.NewAccounts(), a, b)
	pool.deps.ranker = fixedRanker{order: []string{"b", "b"}}

	resp, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Equal(t, "a", responseText(t, resp), "a ranking that repeats a slot is ignored")
}

func TestAccountPoolReportsRequestsToTheArbitrageObserver(t *testing.T) {
	t.Parallel()
	a := &poolFake{name: "a", errs: []error{quotaErr()}}
	b := &poolFake{name: "b"}
	pool := newTestPool(t, credentials.NewAccounts(), a, b)
	obs := &recordingObserver{}
	pool.deps.observer = obs

	_, err := pool.Generate(t.Context(), fantasy.Call{})
	require.NoError(t, err)
	require.Len(t, obs.got, 2)
	require.False(t, obs.got[0].Succeeded)
	require.Equal(t, "a", obs.got[0].Key.Account)
	require.True(t, obs.got[1].Succeeded)
	require.Equal(t, "b", obs.got[1].Key.Account)
}
