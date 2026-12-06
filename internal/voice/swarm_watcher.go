package voice

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// SwarmWorkerInfo is the subset of worker state needed for proactive swarm
// event detection.
type SwarmWorkerInfo struct {
	ID      string
	Label   string
	State   string
	Kind    string
	Verdict string
}

// SwarmBudgetInfo is the subset of budget state needed for proactive swarm
// event detection.
type SwarmBudgetInfo struct {
	SpentUSD    float64
	LimitUSD    float64
	Tokens      int64
	LimitTokens int64
	Warning     bool
	Exhausted   bool
}

// SwarmSnapshot describes one workspace/session swarm as seen by a poll.
type SwarmSnapshot struct {
	WorkspaceID    string
	WorkspaceName  string
	SessionID      string
	Active         bool
	Task           string
	StartedAt      string
	Workers        []SwarmWorkerInfo
	Alerts         []string
	Budget         *SwarmBudgetInfo
	HasDoneMessage bool
}

// Key returns the stable store key for this swarm session.
func (s SwarmSnapshot) Key() string {
	return s.WorkspaceID + ":" + s.SessionID
}

// SwarmEvent is a notification-worthy transition on a watched swarm.
type SwarmEvent struct {
	Kind        string
	EventID     string
	WorkspaceID string
	Workspace   string
	SessionID   string
	Task        string
	Detail      string
}

// SwarmLister discovers active swarms from the running Atlas server.
type SwarmLister interface {
	ListActiveSwarms(ctx context.Context) ([]SwarmSnapshot, error)
}

// SwarmStatusFetcher is optionally implemented by a SwarmLister so the
// watcher can read the final status of a swarm that just became inactive.
type SwarmStatusFetcher interface {
	GetSwarm(ctx context.Context, workspaceID, sessionID string) (SwarmSnapshot, error)
}

// AdvanceSwarm applies a new poll snapshot cur (or nil if the swarm is no
// longer listed as active) to prev and returns the updated state and any
// deduplicated events that should be delivered.
func AdvanceSwarm(prev SwarmWatchState, cur *SwarmSnapshot, now time.Time) (SwarmWatchState, []SwarmEvent) {
	st := prev
	st.Notified = slices.Clone(prev.Notified)

	if cur != nil && cur.Active {
		st.Key = cur.Key()
		st.WorkspaceID = cur.WorkspaceID
		st.Workspace = cur.WorkspaceName
		if st.Workspace == "" {
			st.Workspace = cur.WorkspaceID
		}
		st.SessionID = cur.SessionID
		st.Task = cur.Task
		st.StartedAt = cur.StartedAt
		st.Active = true
		st.LastSeen = now
	} else {
		st.Active = false
	}

	runToken := st.StartedAt
	if runToken == "" {
		runToken = "run"
	}
	var events []SwarmEvent
	emit := func(kind, detail string) {
		evID := fmt.Sprintf("swarm:%s:%s:%s", st.Key, runToken, kind)
		if slices.Contains(st.Notified, evID) {
			return
		}
		st.Notified = append(st.Notified, evID)
		if len(st.Notified) > maxSiteChecks {
			st.Notified = st.Notified[len(st.Notified)-maxSiteChecks:]
		}
		events = append(events, SwarmEvent{
			Kind:        kind,
			EventID:     evID,
			WorkspaceID: st.WorkspaceID,
			Workspace:   st.Workspace,
			SessionID:   st.SessionID,
			Task:        st.Task,
			Detail:      detail,
		})
	}

	if cur != nil && cur.Active {
		if cur.Budget != nil {
			if cur.Budget.Exhausted {
				emit(SwarmEventBudgetExhausted, formatBudgetDetail(*cur.Budget))
			} else if cur.Budget.Warning {
				emit(SwarmEventBudgetWarning, formatBudgetDetail(*cur.Budget))
			}
		}
		if len(cur.Alerts) > 0 {
			emit(SwarmEventStalled, strings.TrimSpace(cur.Alerts[0]))
		}
		if reason := activeSwarmFailure(cur.Workers); reason != "" {
			emit(SwarmEventFailed, reason)
		} else if swarmCompleted(cur) {
			emit(SwarmEventDone, st.Task)
		}
		return st, events
	}

	// Transition from active -> inactive. Emit "done" only if the lead posted
	// "[done]" on the team board or the completion gate passed; emit "failed"
	// if workers failed or verifier blocked; otherwise emit "stopped".
	if prev.Active {
		if cur != nil {
			if reason := inactiveSwarmFailure(cur.Workers); reason != "" {
				emit(SwarmEventFailed, reason)
				return st, events
			}
			if swarmCompleted(cur) {
				emit(SwarmEventDone, st.Task)
				return st, events
			}
		}
		emit(SwarmEventStopped, st.Task)
	}
	return st, events
}

// swarmCompleted reports whether cur shows clean completion: either the lead
// announced "[done]" on the team board, or the completion gate passed (no
// running/failed/cancelled workers, at least one author done, and a verifier
// passed).
func swarmCompleted(cur *SwarmSnapshot) bool {
	if cur == nil {
		return false
	}
	if cur.HasDoneMessage {
		return true
	}
	return activeSwarmDone(cur.Workers)
}

func formatBudgetDetail(b SwarmBudgetInfo) string {
	if b.LimitUSD > 0 {
		return fmt.Sprintf("$%.2f / $%.2f", b.SpentUSD, b.LimitUSD)
	}
	if b.LimitTokens > 0 {
		return fmt.Sprintf("%d / %d tokens", b.Tokens, b.LimitTokens)
	}
	return "budget limit reached"
}

func activeSwarmFailure(workers []SwarmWorkerInfo) string {
	running := 0
	var failed []string
	for _, w := range workers {
		if w.State == "running" {
			running++
		}
		if w.Kind == "verifier" && w.State == "done" && w.Verdict == "blocked" {
			return "verifier reported blocked"
		}
		if w.State == "failed" {
			name := w.Label
			if name == "" {
				name = w.ID
			}
			failed = append(failed, name)
		}
	}
	if running == 0 && len(failed) > 0 {
		return "worker failed: " + strings.Join(failed, ", ")
	}
	return ""
}

func inactiveSwarmFailure(workers []SwarmWorkerInfo) string {
	lastVerifier := ""
	var failed []string
	for _, w := range workers {
		if w.Kind == "verifier" && w.Verdict != "" {
			lastVerifier = w.Verdict
		}
		if w.State == "failed" {
			name := w.Label
			if name == "" {
				name = w.ID
			}
			failed = append(failed, name)
		}
	}
	if lastVerifier == "blocked" {
		return "verifier reported blocked"
	}
	if lastVerifier == "pass" {
		return ""
	}
	if len(failed) > 0 {
		return "worker failed: " + strings.Join(failed, ", ")
	}
	return ""
}

func activeSwarmDone(workers []SwarmWorkerInfo) bool {
	if len(workers) == 0 {
		return false
	}
	hasDoneAuthor := false
	verifierPassed := false
	for _, w := range workers {
		if w.State == "running" || w.State == "failed" || w.State == "cancelled" {
			return false
		}
		if w.Kind == "author" && w.State == "done" {
			hasDoneAuthor = true
		}
		if w.Kind == "verifier" && w.State == "done" {
			verifierPassed = w.Verdict == "" || w.Verdict == "pass"
		}
	}
	return hasDoneAuthor && verifierPassed
}

// FormatSwarmEventMessage renders ev into a concise spoken/written sentence
// in the configured language.
func FormatSwarmEventMessage(ev SwarmEvent, p Phrases) string {
	ws := ev.Workspace
	if ws == "" {
		ws = ev.WorkspaceID
	}
	detail := strings.TrimSpace(ev.Detail)
	if detail == "" {
		detail = strings.TrimSpace(ev.Task)
	}
	switch ev.Kind {
	case SwarmEventDone:
		return fmt.Sprintf(p.SwarmDone, ws, detail)
	case SwarmEventStopped:
		return fmt.Sprintf(p.SwarmStopped, ws, detail)
	case SwarmEventFailed:
		return fmt.Sprintf(p.SwarmFailed, ws, detail)
	case SwarmEventBudgetWarning:
		return fmt.Sprintf(p.SwarmBudgetWarning, ws, detail)
	case SwarmEventBudgetExhausted:
		return fmt.Sprintf(p.SwarmBudgetExhausted, ws, detail)
	case SwarmEventStalled:
		return fmt.Sprintf(p.SwarmStalled, ws, detail)
	default:
		return fmt.Sprintf("%s: %s", ws, detail)
	}
}

// SwarmWatcher polls active swarms and emits deduplicated transition events.
type SwarmWatcher struct {
	cfg    SwarmNotifyConfig
	store  *Store
	lister SwarmLister
	notify func(context.Context, SwarmEvent)
	now    func() time.Time
	sleep  func(context.Context, time.Duration) bool
}

// NewSwarmWatcher builds a watcher. notify is called for each configured
// event; it should be idempotent on ev.EventID.
func NewSwarmWatcher(cfg SwarmNotifyConfig, store *Store, lister SwarmLister, notify func(context.Context, SwarmEvent), now func() time.Time) *SwarmWatcher {
	if now == nil {
		now = time.Now
	}
	if cfg.PollSeconds <= 0 {
		cfg.PollSeconds = 15
	}
	if cfg.MaxBackoffSeconds < cfg.PollSeconds {
		cfg.MaxBackoffSeconds = max(cfg.PollSeconds*4, 120)
	}
	return &SwarmWatcher{
		cfg:    cfg,
		store:  store,
		lister: lister,
		notify: notify,
		now:    now,
		sleep:  sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// PollOnce queries active swarms once, updates persisted watch state, and
// invokes notify for each newly detected configured event.
func (w *SwarmWatcher) PollOnce(ctx context.Context) error {
	if w == nil || w.lister == nil || w.store == nil {
		return nil
	}
	active, err := w.lister.ListActiveSwarms(ctx)
	if err != nil {
		return err
	}
	now := w.now()
	seen := make(map[string]bool, len(active))
	for i := range active {
		snap := active[i]
		key := snap.Key()
		seen[key] = true
		prev := w.store.Swarm(key)
		next, events := AdvanceSwarm(prev, &snap, now)
		if err := w.store.PutSwarm(next); err != nil {
			slog.Warn("Failed to persist swarm watch state", "swarm", key, "error", err)
			continue
		}
		w.dispatch(ctx, events)
	}

	// Check previously active swarms that are no longer listed.
	fetcher, _ := w.lister.(SwarmStatusFetcher)
	for _, prev := range w.store.Swarms() {
		if !prev.Active || seen[prev.Key] {
			continue
		}
		var finalSnap *SwarmSnapshot
		if fetcher != nil {
			if st, err := fetcher.GetSwarm(ctx, prev.WorkspaceID, prev.SessionID); err == nil {
				finalSnap = &st
			}
		}
		next, events := AdvanceSwarm(prev, finalSnap, now)
		if err := w.store.PutSwarm(next); err != nil {
			slog.Warn("Failed to persist inactive swarm watch state", "swarm", prev.Key, "error", err)
			continue
		}
		w.dispatch(ctx, events)
	}
	return nil
}

func (w *SwarmWatcher) dispatch(ctx context.Context, events []SwarmEvent) {
	if w.notify == nil {
		return
	}
	for _, ev := range events {
		if !w.cfg.WantsEvent(ev.Kind) {
			continue
		}
		slog.Info("Swarm notification event detected", "swarm", ev.Workspace, "session_id", ev.SessionID, "event", ev.Kind)
		w.notify(ctx, ev)
	}
}

// Run polls active swarms until ctx ends, backing off exponentially on poll
// errors up to MaxBackoffSeconds and resetting on success.
func (w *SwarmWatcher) Run(ctx context.Context) {
	if w == nil || !w.cfg.Enabled || w.lister == nil {
		return
	}
	baseInterval := time.Duration(w.cfg.PollSeconds) * time.Second
	maxBackoff := time.Duration(w.cfg.MaxBackoffSeconds) * time.Second
	delay := baseInterval

	for {
		if ctx.Err() != nil {
			return
		}
		if err := w.PollOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Debug("Swarm watcher poll failed", "error", err, "retry_in", delay)
			if !w.sleep(ctx, delay) {
				return
			}
			delay = min(delay*2, maxBackoff)
			continue
		}
		delay = baseInterval
		if !w.sleep(ctx, delay) {
			return
		}
	}
}
