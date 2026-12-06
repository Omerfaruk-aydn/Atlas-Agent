package agent

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agentstate"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// Swarm spend cap (Options.Swarm.BudgetUSD / BudgetTokens).
//
// Spend is measured from the usage of every model call, recorded as it
// happens by recordSessionUsage and added to the calling session and each of
// its ancestors. Session rows cannot be summed instead: a finished child's
// cost is already rolled into its parent's Cost, and PromptTokens /
// CompletionTokens hold only the latest request's size, reset on compaction.

const (
	// swarmBudgetStateNamespace is the agentstate namespace storing what each
	// swarm has spent, so a budget survives process restarts.
	swarmBudgetStateNamespace = "swarm_budget"

	// swarmBudgetWarningRatio marks the share of a cap at which the
	// coordinator is warned to wrap up.
	swarmBudgetWarningRatio = 0.80

	// swarmBudgetPersistEvery bounds how often a swarm's spend is written to
	// the state store while it keeps changing.
	swarmBudgetPersistEvery = 5 * time.Second
)

// swarmSpend is a cost and token amount.
type swarmSpend struct {
	cost   float64
	tokens int64
}

func (s swarmSpend) add(o swarmSpend) swarmSpend {
	return swarmSpend{cost: s.cost + o.cost, tokens: s.tokens + o.tokens}
}

func (s swarmSpend) sub(o swarmSpend) swarmSpend {
	return swarmSpend{cost: max(0, s.cost-o.cost), tokens: max(0, s.tokens-o.tokens)}
}

// usageTokens is the token count one model call adds to a budget: input
// (including cache writes) and output. Cache reads are left out: they are
// billed at a fraction of the input price and would otherwise dominate the
// count of every long conversation.
func usageTokens(usage fantasy.Usage) int64 {
	return max(0, usage.InputTokens) + max(0, usage.OutputTokens) + max(0, usage.CacheCreationTokens)
}

// usageLedger accumulates, per session, the usage of that session and all of
// its descendants since the process started.
type usageLedger struct {
	mu     sync.Mutex
	parent map[string]string
	tree   map[string]swarmSpend
}

func newUsageLedger() *usageLedger {
	return &usageLedger{parent: map[string]string{}, tree: map[string]swarmSpend{}}
}

// sharedUsageLedger is the process-wide ledger every session agent records
// into; session ids are unique, so one ledger serves every workspace.
var sharedUsageLedger = newUsageLedger()

// recordSessionUsage adds one model call's usage to sessionID and every
// ancestor. A child always calls a model only after its parent did (the
// parent's model call is what started it), so the parent chain is known by
// the time a descendant records usage.
func recordSessionUsage(sessionID, parentID string, usage fantasy.Usage, cost float64) {
	sharedUsageLedger.record(sessionID, parentID, swarmSpend{cost: max(0, cost), tokens: usageTokens(usage)})
}

func (l *usageLedger) record(sessionID, parentID string, spend swarmSpend) {
	if sessionID == "" || (spend.cost <= 0 && spend.tokens <= 0) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if parentID != "" && parentID != sessionID {
		l.parent[sessionID] = parentID
	}
	seen := map[string]bool{}
	for id := sessionID; id != "" && !seen[id]; id = l.parent[id] {
		seen[id] = true
		l.tree[id] = l.tree[id].add(spend)
	}
}

// total is sessionID's own usage plus its descendants', since process start.
func (l *usageLedger) total(sessionID string) swarmSpend {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.tree[sessionID]
}

// swarmBudgetRecord is the persisted spend of one swarm.
type swarmBudgetRecord struct {
	Cost      float64 `json:"cost"`
	Tokens    int64   `json:"tokens"`
	StartedAt int64   `json:"started_at"`
	UpdatedAt int64   `json:"updated_at"`
}

// swarmBudgetKey scopes in-memory budget state to a coordinator and session.
type swarmBudgetKey struct {
	coord     *coordinator
	sessionID string
}

// swarmBudgetState is one swarm's live accounting: spent = carried +
// (ledger total now - ledgerBase). carried holds spend restored from a
// previous process.
type swarmBudgetState struct {
	ledgerBase swarmSpend
	carried    swarmSpend
	startedAt  int64
	saved      swarmSpend
	savedAt    time.Time
}

type swarmBudgetTracker struct {
	mu     sync.Mutex
	states map[swarmBudgetKey]*swarmBudgetState
}

var sharedSwarmBudgets = &swarmBudgetTracker{states: map[swarmBudgetKey]*swarmBudgetState{}}

// startSwarmBudget starts counting a new swarm's spend from zero.
func (c *coordinator) startSwarmBudget(ctx context.Context, sessionID string) {
	if c == nil || sessionID == "" {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	state := &swarmBudgetState{
		ledgerBase: sharedUsageLedger.total(sessionID),
		startedAt:  c.swarmStartedAt(sessionID),
		savedAt:    time.Now(),
	}
	sharedSwarmBudgets.mu.Lock()
	sharedSwarmBudgets.states[swarmBudgetKey{c, sessionID}] = state
	sharedSwarmBudgets.mu.Unlock()
	c.persistSwarmBudget(ctx, sessionID, swarmSpend{}, state.startedAt)
}

// swarmStartedAt is the active swarm's start time in Unix seconds, or 0.
func (c *coordinator) swarmStartedAt(sessionID string) int64 {
	if run, ok := c.swarmRunFor(sessionID); ok {
		if _, startedAt, _ := run.snapshot(); !startedAt.IsZero() {
			return startedAt.Unix()
		}
	}
	return 0
}

// swarmBudgetState returns the live accounting for sessionID's swarm,
// restoring what an earlier process recorded for the same swarm.
func (c *coordinator) swarmBudgetState(ctx context.Context, sessionID string) *swarmBudgetState {
	key := swarmBudgetKey{c, sessionID}
	sharedSwarmBudgets.mu.Lock()
	state, ok := sharedSwarmBudgets.states[key]
	sharedSwarmBudgets.mu.Unlock()
	if ok {
		return state
	}

	state = &swarmBudgetState{
		ledgerBase: sharedUsageLedger.total(sessionID),
		startedAt:  c.swarmStartedAt(sessionID),
		savedAt:    time.Now(),
	}
	if store := c.stateStore(); store != nil {
		var saved swarmBudgetRecord
		rev, err := store.Get(ctx, swarmBudgetStateNamespace, sessionID, &saved)
		switch {
		case err != nil:
			slog.Warn("Failed to restore swarm budget", "session_id", sessionID, "error", err)
		case rev > 0 && (state.startedAt == 0 || saved.StartedAt == state.startedAt):
			// Only the same swarm's spend carries over; a record left by an
			// earlier swarm on this session starts the count again.
			state.carried = swarmSpend{cost: max(0, saved.Cost), tokens: max(0, saved.Tokens)}
			state.saved = state.carried
		}
	}

	sharedSwarmBudgets.mu.Lock()
	defer sharedSwarmBudgets.mu.Unlock()
	if existing, ok := sharedSwarmBudgets.states[key]; ok {
		return existing
	}
	sharedSwarmBudgets.states[key] = state
	return state
}

// swarmSpent returns what sessionID's swarm has spent so far, persisting it
// when it changed and the last write is old enough.
func (c *coordinator) swarmSpent(ctx context.Context, sessionID string) swarmSpend {
	state := c.swarmBudgetState(ctx, sessionID)
	now := time.Now()

	sharedSwarmBudgets.mu.Lock()
	spent := state.carried.add(sharedUsageLedger.total(sessionID).sub(state.ledgerBase))
	persist := spent != state.saved && now.Sub(state.savedAt) >= swarmBudgetPersistEvery
	if persist {
		state.saved, state.savedAt = spent, now
	}
	startedAt := state.startedAt
	sharedSwarmBudgets.mu.Unlock()

	if persist {
		c.persistSwarmBudget(ctx, sessionID, spent, startedAt)
	}
	return spent
}

func (c *coordinator) persistSwarmBudget(ctx context.Context, sessionID string, spent swarmSpend, startedAt int64) {
	store := c.stateStore()
	if store == nil {
		return
	}
	if err := agentstate.Update[swarmBudgetRecord](ctx, store, swarmBudgetStateNamespace, sessionID, func(rec *swarmBudgetRecord) error {
		*rec = swarmBudgetRecord{
			Cost:      spent.cost,
			Tokens:    spent.tokens,
			StartedAt: startedAt,
			UpdatedAt: time.Now().UTC().Unix(),
		}
		return nil
	}); err != nil {
		slog.Warn("Failed to persist swarm budget", "session_id", sessionID, "error", err)
	}
}

// swarmBudgetRefusal returns why no new worker may start, or "".
func (c *coordinator) swarmBudgetRefusal(ctx context.Context, sessionID string) string {
	status := c.swarmBudgetStatus(ctx, sessionID)
	if status == nil || !status.Exhausted {
		return ""
	}
	return fmt.Sprintf(
		"Swarm budget exhausted (%s). No new workers may start. Collect any running workers, verify what already exists, and report clearly what is done and what is left undone.",
		formatSwarmBudgetUsage(status, false),
	)
}

// swarmBudgetBlock is the coordinator's per-step budget line, or "".
func (c *coordinator) swarmBudgetBlock(ctx context.Context, sessionID string) string {
	status := c.swarmBudgetStatus(ctx, sessionID)
	if status == nil {
		return ""
	}
	line := fmt.Sprintf("Budget: %s.", formatSwarmBudgetUsage(status, true))
	if status.Exhausted {
		return line + " Budget exhausted: no new workers can start; collect running workers, verify what exists, and finish with what is done."
	}
	if status.Warning {
		return line + " Budget warning: wrap up, start no optional workers, prefer cheap verification, and finish with what is done."
	}
	return line
}

// swarmBudgetStatus reports spend for the swarm status, or nil when no cap
// is configured.
func (c *coordinator) swarmBudgetStatus(ctx context.Context, sessionID string) *proto.SwarmBudget {
	if c == nil || sessionID == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	opts := c.swarmOptions()
	limitUSD := max(0.0, opts.BudgetUSD)
	limitTokens := max(int64(0), opts.BudgetTokens)
	if limitUSD <= 0 && limitTokens <= 0 {
		return nil
	}
	spent := c.swarmSpent(ctx, sessionID)
	return budgetStatus(spent, limitUSD, limitTokens)
}

// budgetStatus compares spend with the caps; a zero cap is not checked.
func budgetStatus(spent swarmSpend, limitUSD float64, limitTokens int64) *proto.SwarmBudget {
	status := &proto.SwarmBudget{
		SpentUSD:    spent.cost,
		LimitUSD:    limitUSD,
		Tokens:      spent.tokens,
		LimitTokens: limitTokens,
	}
	if limitUSD > 0 {
		status.Exhausted = status.Exhausted || spent.cost >= limitUSD
		status.Warning = status.Warning || spent.cost/limitUSD >= swarmBudgetWarningRatio
	}
	if limitTokens > 0 {
		status.Exhausted = status.Exhausted || spent.tokens >= limitTokens
		status.Warning = status.Warning || float64(spent.tokens)/float64(limitTokens) >= swarmBudgetWarningRatio
	}
	return status
}

func formatSwarmBudgetUsage(status *proto.SwarmBudget, withPercent bool) string {
	var parts []string
	if status.LimitUSD > 0 {
		part := fmt.Sprintf("$%.2f of $%.2f", status.SpentUSD, status.LimitUSD)
		if withPercent {
			part += fmt.Sprintf(" (%d%%)", budgetPercent(status.SpentUSD, status.LimitUSD))
		}
		parts = append(parts, part)
	}
	if status.LimitTokens > 0 {
		part := fmt.Sprintf("%s of %s tokens", formatTokenCount(status.Tokens), formatTokenCount(status.LimitTokens))
		if withPercent {
			part += fmt.Sprintf(" (%d%%)", budgetPercent(float64(status.Tokens), float64(status.LimitTokens)))
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func budgetPercent(spent, limit float64) int {
	if limit <= 0 || spent <= 0 {
		return 0
	}
	return int(math.Round((spent / limit) * 100))
}

func formatTokenCount(n int64) string {
	n = max(0, n)
	trim := func(v float64) string {
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
	}
	switch {
	case n >= 1_000_000:
		return trim(float64(n)/1_000_000) + "M"
	case n >= 1_000:
		return trim(float64(n)/1_000) + "k"
	default:
		return fmt.Sprintf("%d", n)
	}
}
