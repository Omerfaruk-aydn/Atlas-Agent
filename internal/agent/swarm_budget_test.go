package agent

import (
	"testing"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/csync"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/session"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/stretchr/testify/require"
)

func newSwarmBudgetCoordinator(t *testing.T, sessions session.Service, opts config.SwarmOptions) *coordinator {
	t.Helper()
	t.Setenv("ATLAS_AGENT_GLOBAL_CONFIG", t.TempDir())
	t.Setenv("ATLAS_AGENT_GLOBAL_DATA", t.TempDir())

	cfg, err := config.Init(t.TempDir(), "", false)
	require.NoError(t, err)
	require.NotNil(t, cfg.Config().Options)
	cfg.Config().Options.Swarm = opts

	return &coordinator{
		cfg:      cfg,
		sessions: sessions,
		swarms:   csync.NewMap[string, *swarmRun](),
		teams:    teams.NewRegistry(),
	}
}

// startBudgetSwarm creates a session and starts a swarm on it, stopping the
// swarm when the test ends.
func startBudgetSwarm(t *testing.T, c *coordinator, sessions session.Service) string {
	t.Helper()
	root, err := sessions.Create(t.Context(), "lead")
	require.NoError(t, err)
	require.NoError(t, c.StartSwarm(t.Context(), root.ID, "budget swarm"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), root.ID) })
	return root.ID
}

func usageOf(input, output, cacheWrite, cacheRead int64) fantasy.Usage {
	return fantasy.Usage{InputTokens: input, OutputTokens: output, CacheCreationTokens: cacheWrite, CacheReadTokens: cacheRead}
}

func TestUsageLedgerAddsToEveryAncestor(t *testing.T) {
	t.Parallel()

	l := newUsageLedger()
	l.record("lead", "", swarmSpend{cost: 1, tokens: 100})
	l.record("worker", "lead", swarmSpend{cost: 0.5, tokens: 50})
	l.record("helper", "worker", swarmSpend{cost: 0.25, tokens: 25})
	l.record("other", "", swarmSpend{cost: 9, tokens: 900})

	require.Equal(t, swarmSpend{cost: 1.75, tokens: 175}, l.total("lead"))
	require.Equal(t, swarmSpend{cost: 0.75, tokens: 75}, l.total("worker"))
	require.Equal(t, swarmSpend{cost: 0.25, tokens: 25}, l.total("helper"))
	require.Equal(t, swarmSpend{cost: 9, tokens: 900}, l.total("other"))
	require.Equal(t, swarmSpend{}, l.total("unknown"))
}

func TestUsageLedgerIgnoresEmptyAndSurvivesCycles(t *testing.T) {
	t.Parallel()

	l := newUsageLedger()
	l.record("", "", swarmSpend{cost: 1, tokens: 1})
	l.record("a", "", swarmSpend{})
	require.Equal(t, swarmSpend{}, l.total("a"))

	// A corrupt parent loop must not hang or count a session twice.
	l.record("a", "b", swarmSpend{cost: 1, tokens: 10})
	l.record("b", "a", swarmSpend{cost: 1, tokens: 10})
	require.Equal(t, swarmSpend{cost: 2, tokens: 20}, l.total("a"))
	require.Equal(t, swarmSpend{cost: 2, tokens: 20}, l.total("b"))

	// A session naming itself as parent counts once.
	l.record("c", "c", swarmSpend{cost: 1, tokens: 1})
	require.Equal(t, swarmSpend{cost: 1, tokens: 1}, l.total("c"))
}

func TestUsageTokensSkipsCacheReads(t *testing.T) {
	t.Parallel()

	require.Equal(t, int64(1_350), usageTokens(usageOf(1_000, 200, 150, 50_000)))
	require.Equal(t, int64(0), usageTokens(usageOf(-5, 0, 0, 10)))
}

func TestSwarmBudgetNilSafety(t *testing.T) {
	t.Parallel()

	var nilCoord *coordinator
	nilCoord.startSwarmBudget(t.Context(), "s1")
	require.Nil(t, nilCoord.swarmBudgetStatus(t.Context(), "s1"))
	require.Empty(t, nilCoord.swarmBudgetRefusal(t.Context(), "s1"))
	require.Empty(t, nilCoord.swarmBudgetBlock(t.Context(), "s1"))

	emptyCoord := &coordinator{}
	emptyCoord.startSwarmBudget(t.Context(), "s1")
	require.Nil(t, emptyCoord.swarmBudgetStatus(t.Context(), "s1"))
	require.Empty(t, emptyCoord.swarmBudgetRefusal(t.Context(), "s1"))
	require.Empty(t, emptyCoord.swarmBudgetBlock(t.Context(), "s1"))
}

func TestSwarmBudgetNoCap(t *testing.T) {
	env := testEnv(t)
	c := newSwarmBudgetCoordinator(t, env.sessions, config.SwarmOptions{})
	id := startBudgetSwarm(t, c, env.sessions)

	recordSessionUsage(id, "", usageOf(500_000, 100_000, 0, 0), 10)
	require.Nil(t, c.swarmBudgetStatus(t.Context(), id))
	require.Empty(t, c.swarmBudgetRefusal(t.Context(), id))
	require.Empty(t, c.swarmBudgetBlock(t.Context(), id))
	require.Nil(t, c.SwarmStatus(id).Budget)
}

func TestSwarmBudgetCountsOnlySpendAfterStartAcrossWorkers(t *testing.T) {
	env := testEnv(t)
	c := newSwarmBudgetCoordinator(t, env.sessions, config.SwarmOptions{BudgetUSD: 5, BudgetTokens: 2_000_000})

	root, err := env.sessions.Create(t.Context(), "lead")
	require.NoError(t, err)
	// Spend before the swarm starts does not count.
	recordSessionUsage(root.ID, "", usageOf(400_000, 100_000, 0, 0), 3)
	require.NoError(t, c.StartSwarm(t.Context(), root.ID, "budget swarm"))
	t.Cleanup(func() { _ = c.StopSwarm(t.Context(), root.ID) })

	worker := root.ID + "-worker"
	helper := root.ID + "-helper"
	recordSessionUsage(root.ID, "", usageOf(50_000, 10_000, 0, 900_000), 0.25)
	recordSessionUsage(worker, root.ID, usageOf(80_000, 20_000, 0, 0), 0.5)
	recordSessionUsage(helper, worker, usageOf(30_000, 10_000, 0, 0), 0.25)

	st := c.swarmBudgetStatus(t.Context(), root.ID)
	require.NotNil(t, st)
	require.InDelta(t, 1.0, st.SpentUSD, 1e-9)
	require.Equal(t, int64(200_000), st.Tokens)
	require.Equal(t, 5.0, st.LimitUSD)
	require.Equal(t, int64(2_000_000), st.LimitTokens)
	require.False(t, st.Warning)
	require.False(t, st.Exhausted)
	require.Equal(t, "Budget: $1.00 of $5.00 (20%), 200k of 2M tokens (10%).", c.swarmBudgetBlock(t.Context(), root.ID))

	status := c.SwarmStatus(root.ID)
	require.NotNil(t, status.Budget)
	require.InDelta(t, 1.0, status.Budget.SpentUSD, 1e-9)
}

func TestSwarmBudgetFlatRatePlansCountTokens(t *testing.T) {
	env := testEnv(t)
	c := newSwarmBudgetCoordinator(t, env.sessions, config.SwarmOptions{BudgetTokens: 100_000})
	id := startBudgetSwarm(t, c, env.sessions)

	// Subscription plans bill nothing per call; the token cap still holds.
	recordSessionUsage(id+"-w", id, usageOf(70_000, 15_000, 0, 0), 0)
	st := c.swarmBudgetStatus(t.Context(), id)
	require.Zero(t, st.SpentUSD)
	require.Equal(t, int64(85_000), st.Tokens)
	require.True(t, st.Warning)
	require.False(t, st.Exhausted)
}

func TestSwarmBudgetWarningAndExhaustionUSD(t *testing.T) {
	env := testEnv(t)
	c := newSwarmBudgetCoordinator(t, env.sessions, config.SwarmOptions{BudgetUSD: 10})
	id := startBudgetSwarm(t, c, env.sessions)

	recordSessionUsage(id, "", usageOf(1, 1, 0, 0), 7.99)
	st := c.swarmBudgetStatus(t.Context(), id)
	require.False(t, st.Warning)
	require.Empty(t, c.swarmBudgetRefusal(t.Context(), id))

	recordSessionUsage(id, "", usageOf(1, 1, 0, 0), 0.01)
	st = c.swarmBudgetStatus(t.Context(), id)
	require.True(t, st.Warning)
	require.False(t, st.Exhausted)
	require.Contains(t, c.swarmBudgetBlock(t.Context(), id), "Budget warning")
	require.Empty(t, c.swarmBudgetRefusal(t.Context(), id))

	recordSessionUsage(id+"-w", id, usageOf(1, 1, 0, 0), 2)
	st = c.swarmBudgetStatus(t.Context(), id)
	require.True(t, st.Exhausted)
	require.Contains(t, c.swarmBudgetBlock(t.Context(), id), "Budget exhausted")
	refusal := c.swarmBudgetRefusal(t.Context(), id)
	require.Contains(t, refusal, "Swarm budget exhausted ($10.00 of $10.00)")
	require.Contains(t, refusal, "No new workers may start")
}

func TestSwarmBudgetWarningAndExhaustionTokens(t *testing.T) {
	env := testEnv(t)
	c := newSwarmBudgetCoordinator(t, env.sessions, config.SwarmOptions{BudgetTokens: 1_000})
	id := startBudgetSwarm(t, c, env.sessions)

	recordSessionUsage(id, "", usageOf(500, 299, 0, 0), 0)
	require.False(t, c.swarmBudgetStatus(t.Context(), id).Warning)
	recordSessionUsage(id, "", usageOf(1, 0, 0, 0), 0)
	require.True(t, c.swarmBudgetStatus(t.Context(), id).Warning)
	recordSessionUsage(id, "", usageOf(0, 0, 200, 0), 0)
	st := c.swarmBudgetStatus(t.Context(), id)
	require.True(t, st.Exhausted)
	require.Contains(t, c.swarmBudgetRefusal(t.Context(), id), "1k of 1k tokens")
}

func TestSwarmBudgetRestartCarriesTheSameSwarmsSpend(t *testing.T) {
	env := testEnv(t)
	opts := config.SwarmOptions{BudgetUSD: 4, BudgetTokens: 500_000}
	c1 := newSwarmBudgetCoordinator(t, env.sessions, opts)
	id := startBudgetSwarm(t, c1, env.sessions)

	recordSessionUsage(id+"-w", id, usageOf(80_000, 20_000, 0, 0), 1.5)
	// Force the throttled write.
	state := c1.swarmBudgetState(t.Context(), id)
	sharedSwarmBudgets.mu.Lock()
	state.savedAt = time.Now().Add(-time.Minute)
	sharedSwarmBudgets.mu.Unlock()
	require.InDelta(t, 1.5, c1.swarmBudgetStatus(t.Context(), id).SpentUSD, 1e-9)

	// A new process: fresh coordinator, the ledger keeps counting from here.
	c2 := newSwarmBudgetCoordinator(t, env.sessions, opts)
	require.True(t, c2.isSwarmSession(id))
	st := c2.swarmBudgetStatus(t.Context(), id)
	require.NotNil(t, st)
	require.InDelta(t, 1.5, st.SpentUSD, 1e-9)
	require.Equal(t, int64(100_000), st.Tokens)

	recordSessionUsage(id, "", usageOf(10_000, 0, 0, 0), 0.5)
	st = c2.swarmBudgetStatus(t.Context(), id)
	require.InDelta(t, 2.0, st.SpentUSD, 1e-9)
	require.Equal(t, int64(110_000), st.Tokens)
}

func TestSwarmBudgetNewSwarmStartsFromZero(t *testing.T) {
	env := testEnv(t)
	opts := config.SwarmOptions{BudgetUSD: 4}
	c := newSwarmBudgetCoordinator(t, env.sessions, opts)
	id := startBudgetSwarm(t, c, env.sessions)

	recordSessionUsage(id, "", usageOf(1, 1, 0, 0), 3)
	require.InDelta(t, 3.0, c.swarmBudgetStatus(t.Context(), id).SpentUSD, 1e-9)

	require.NoError(t, c.StopSwarm(t.Context(), id))
	require.NoError(t, c.StartSwarm(t.Context(), id, "second swarm"))
	require.Zero(t, c.swarmBudgetStatus(t.Context(), id).SpentUSD)
}

func TestFormatTokenCount(t *testing.T) {
	t.Parallel()

	require.Equal(t, "0", formatTokenCount(0))
	require.Equal(t, "0", formatTokenCount(-5))
	require.Equal(t, "950", formatTokenCount(950))
	require.Equal(t, "1k", formatTokenCount(1_000))
	require.Equal(t, "1.5k", formatTokenCount(1_500))
	require.Equal(t, "120k", formatTokenCount(120_000))
	require.Equal(t, "1M", formatTokenCount(1_000_000))
	require.Equal(t, "1.5M", formatTokenCount(1_500_000))
	require.Equal(t, "2M", formatTokenCount(2_000_000))
}
