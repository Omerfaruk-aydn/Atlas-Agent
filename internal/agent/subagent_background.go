package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/teams"
	"github.com/google/uuid"
)

// AgentResultToolName reads or stops a sub-agent started in the background.
const AgentResultToolName = "agent_result"

const (
	// maxBackgroundRuns bounds the background sub-agents one session has
	// running at once, so a model cannot fan out without limit.
	maxBackgroundRuns = 8
	// backgroundKeep is how long a finished run stays readable.
	backgroundKeep = time.Hour
	// defaultResultWait and maxResultWait bound a waiting agent_result call.
	defaultResultWait = 30
	maxResultWait     = 600
	// maxRunLabel bounds the label a listing shows for one run.
	maxRunLabel = 80
)

// backgroundRun is one sub-agent running apart from the turn that started it.
type backgroundRun struct {
	id        string
	seq       uint64
	sessionID string
	label     string
	started   time.Time
	finished  time.Time
	cancel    context.CancelFunc
	done      chan struct{}
	response  fantasy.ToolResponse
	err       error
	// read is set once the answer has been handed to the session, so
	// waiting for "any" run never returns the same answer twice and the
	// completion gate knows which answers are still unread.
	read         bool
	cancelled    bool
	cancelReason string
	// kind is "author" or "verifier" for swarm workers, "" otherwise.
	kind string
	// lastProgress is when the run last showed progress (streamed output,
	// started or finished a tool call, finished a step), in Unix
	// nanoseconds. It is atomic because streaming updates it often.
	lastProgress atomic.Int64
	// activeTools counts the tool calls the run is executing right now. A
	// long build or test inside one tool call is not a stall.
	activeTools atomic.Int32
}

// progressAt is when the run last showed progress, or the zero time.
func (r *backgroundRun) progressAt() time.Time {
	n := r.lastProgress.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// markProgress records progress at t.
func (r *backgroundRun) markProgress(t time.Time) {
	r.lastProgress.Store(t.UnixNano())
}

// verifierVerdict reads the verdict of a verifier's structured answer, or
// "" when the answer is not the verifier JSON.
func verifierVerdict(content string) string {
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, "{") {
		return ""
	}
	var reply struct {
		Verdict string `json:"verdict"`
	}
	if err := json.Unmarshal([]byte(content), &reply); err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(reply.Verdict))
}

// verifierPassed reports whether a finished verifier worker passed: its run
// succeeded and, when it returned a structured verdict, the verdict is pass.
func verifierPassed(w proto.SwarmWorker) bool {
	return w.State == "done" && (w.Verdict == "" || w.Verdict == "pass")
}

// backgroundRunKey carries a background run in its context, so the sub-agent
// it runs can report progress with touchBackgroundRun.
type backgroundRunKey struct{}

// backgroundRunFrom returns the background run ctx belongs to, or nil.
func backgroundRunFrom(ctx context.Context) *backgroundRun {
	if ctx == nil {
		return nil
	}
	run, _ := ctx.Value(backgroundRunKey{}).(*backgroundRun)
	return run
}

// touchBackgroundRun records progress for the background run ctx belongs to.
// It is a no-op outside a background run.
func touchBackgroundRun(ctx context.Context) {
	if run := backgroundRunFrom(ctx); run != nil {
		run.markProgress(time.Now())
	}
}

// backgroundToolStarted records that the run ctx belongs to started a tool
// call.
func backgroundToolStarted(ctx context.Context) {
	if run := backgroundRunFrom(ctx); run != nil {
		run.activeTools.Add(1)
		run.markProgress(time.Now())
	}
}

// backgroundStepFinished records that the run ctx belongs to finished a model
// step; every tool call of the step has returned by then.
func backgroundStepFinished(ctx context.Context) {
	if run := backgroundRunFrom(ctx); run != nil {
		run.activeTools.Store(0)
		run.markProgress(time.Now())
	}
}

// backgroundToolFinished records that the run ctx belongs to finished a tool
// call.
func backgroundToolFinished(ctx context.Context) {
	if run := backgroundRunFrom(ctx); run != nil {
		if run.activeTools.Add(-1) < 0 {
			run.activeTools.Store(0)
		}
		run.markProgress(time.Now())
	}
}

// setKind tags run id as a swarm "author" or "verifier".
func (b *backgroundRuns) setKind(id, kind string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if run, ok := b.runs[id]; ok {
		run.kind = kind
	}
}

// backgroundRuns holds the sub-agents started in the background, by id. A run
// is only visible to the session that started it.
type backgroundRuns struct {
	mu   sync.Mutex
	runs map[string]*backgroundRun
	now  func() time.Time
	// changed is closed and replaced whenever a run finishes, waking every
	// caller parked on "the next run to finish".
	changed chan struct{}
	// collected counts, per session, the answers handed over so far. The
	// completion gate compares it between rounds to tell progress from a
	// model that keeps trying to stop.
	collected map[string]int
	// seq numbers runs in start order, a tie-break for equal timestamps.
	seq uint64
}

// sharedBackgroundRuns is the registry every agent tool of this process uses,
// so agent_result finds a run however many times the tools were rebuilt.
var sharedBackgroundRuns = newBackgroundRuns()

func newBackgroundRuns() *backgroundRuns {
	return &backgroundRuns{runs: map[string]*backgroundRun{}, now: time.Now, changed: make(chan struct{}), collected: map[string]int{}}
}

// start runs work apart from ctx's cancellation (the turn may end while the
// sub-agent keeps going) and returns the id to read it by. Values on ctx, such
// as the session, are kept.
func (b *backgroundRuns) start(ctx context.Context, sessionID string, work func(context.Context) (fantasy.ToolResponse, error)) (string, error) {
	return b.startNamed(ctx, sessionID, "", work)
}

// startNamed is start with a short label (the agent and its task) that
// listings show next to the id.
func (b *backgroundRuns) startNamed(ctx context.Context, sessionID, label string, work func(context.Context) (fantasy.ToolResponse, error)) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	running := 0
	for id, run := range b.runs {
		select {
		case <-run.done:
			if b.now().Sub(run.finished) > backgroundKeep {
				delete(b.runs, id)
			}
		default:
			if run.sessionID == sessionID {
				running++
			}
		}
	}
	if running >= maxBackgroundRuns {
		return "", fmt.Errorf("%d sub-agents are already running in the background for this session; read or stop one with %s first", running, AgentResultToolName)
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	b.seq++
	run := &backgroundRun{id: "agent-" + uuid.NewString()[:8], seq: b.seq, sessionID: sessionID, label: shortLabel(label), started: b.now(), cancel: cancel, done: make(chan struct{})}
	run.markProgress(run.started)
	runCtx = context.WithValue(runCtx, backgroundRunKey{}, run)
	b.runs[run.id] = run
	go func() {
		defer func() {
			b.mu.Lock()
			run.finished = b.now()
			close(run.done)
			close(b.changed)
			b.changed = make(chan struct{})
			b.mu.Unlock()
		}()
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				run.err = fmt.Errorf("sub-agent panicked: %v", r)
			}
		}()
		run.response, run.err = work(runCtx)
	}()
	return run.id, nil
}

func shortLabel(label string) string {
	label = strings.Join(strings.Fields(label), " ")
	if r := []rune(label); len(r) > maxRunLabel {
		label = string(r[:maxRunLabel-1]) + "…"
	}
	return label
}

func (b *backgroundRuns) get(id, sessionID string) (*backgroundRun, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	run, ok := b.runs[id]
	if !ok || run.sessionID != sessionID {
		return nil, false
	}
	return run, true
}

func finished(run *backgroundRun) bool {
	select {
	case <-run.done:
		return true
	default:
		return false
	}
}

// sessionRuns returns a session's runs, oldest first.
func (b *backgroundRuns) sessionRuns(sessionID string) []*backgroundRun {
	var out []*backgroundRun
	for _, run := range b.runs {
		if run.sessionID == sessionID {
			out = append(out, run)
		}
	}
	slices.SortFunc(out, func(x, y *backgroundRun) int {
		if c := x.started.Compare(y.started); c != 0 {
			return c
		}
		return strings.Compare(x.id, y.id)
	})
	return out
}

// markRead records that a finished run's answer was handed over.
func (b *backgroundRuns) markRead(run *backgroundRun) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !run.read {
		run.read = true
		b.collected[run.sessionID]++
	}
}

// next returns the oldest finished run of the session whose answer has not
// been read, the channel that is closed when another run finishes, and how
// many runs are still going.
func (b *backgroundRuns) next(sessionID string) (*backgroundRun, <-chan struct{}, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	running := 0
	var ready *backgroundRun
	for _, run := range b.sessionRuns(sessionID) {
		switch {
		case !finished(run):
			running++
		case !run.read && ready == nil:
			ready = run
		}
	}
	return ready, b.changed, running
}

// workerState is what the completion gate needs to know about a session's
// background runs.
type workerState struct {
	Running   []string
	Unread    []string
	Collected int
}

func (b *backgroundRuns) pending(sessionID string) workerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := workerState{Collected: b.collected[sessionID]}
	for _, run := range b.sessionRuns(sessionID) {
		switch {
		case !finished(run):
			state.Running = append(state.Running, runTitle(run))
		case !run.read:
			state.Unread = append(state.Unread, runTitle(run))
		}
	}
	return state
}

// cancelSession cancels every still-running background sub-agent of sessionID.
func (b *backgroundRuns) cancelSession(sessionID string) {
	b.mu.Lock()
	var toCancel []*backgroundRun
	for _, run := range b.sessionRuns(sessionID) {
		if !finished(run) {
			run.cancelled = true
			toCancel = append(toCancel, run)
		}
	}
	b.mu.Unlock()
	for _, run := range toCancel {
		run.cancel()
	}
}

// cancelOne cancels a single still-running background sub-agent of sessionID
// and records reason so agent_result surfaces it to the lead.
func (b *backgroundRuns) cancelOne(sessionID, id, reason string) error {
	b.mu.Lock()
	run, ok := b.runs[id]
	if !ok || run.sessionID != sessionID {
		b.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrSwarmWorkerNotFound, id)
	}
	if finished(run) {
		b.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrSwarmWorkerFinished, id)
	}
	run.cancelled = true
	if reason != "" {
		run.cancelReason = reason
	}
	cancel := run.cancel
	b.mu.Unlock()
	cancel()
	return nil
}

// workers returns every background run of sessionID, oldest first, in the wire
// shape used by SwarmStatus.
func (b *backgroundRuns) workers(sessionID string) []proto.SwarmWorker {
	b.mu.Lock()
	defer b.mu.Unlock()
	runs := b.sessionRuns(sessionID)
	out := make([]proto.SwarmWorker, 0, len(runs))
	for _, run := range runs {
		state := "done"
		switch {
		case !finished(run):
			state = "running"
		case run.cancelled || errors.Is(run.err, context.Canceled):
			state = "cancelled"
		case run.err != nil || run.response.IsError:
			state = "failed"
		}
		worker := proto.SwarmWorker{
			ID:        run.id,
			Label:     run.label,
			State:     state,
			StartedAt: run.started.UTC().Format(time.RFC3339),
			Kind:      run.kind,
		}
		if finished(run) && !run.finished.IsZero() {
			worker.FinishedAt = run.finished.UTC().Format(time.RFC3339)
		}
		if last := run.progressAt(); !last.IsZero() {
			worker.LastProgress = last.UTC().Format(time.RFC3339)
		}
		if state == "done" {
			switch run.kind {
			case "verifier":
				worker.Verdict = verifierVerdict(run.response.Content)
			case swarmWorkerKindRed:
				worker.Verdict = redTeamVerdict(run.response.Content)
			}
		}
		out = append(out, worker)
	}
	return out
}

func (b *backgroundRuns) markCancelled(run *backgroundRun) {
	b.mu.Lock()
	defer b.mu.Unlock()
	run.cancelled = true
}

func runTitle(run *backgroundRun) string {
	if run.label == "" {
		return run.id
	}
	return run.id + " (" + run.label + ")"
}

// listing describes every run of a session, one line each.
func (b *backgroundRuns) listing(sessionID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	runs := b.sessionRuns(sessionID)
	if len(runs) == 0 {
		return "No background sub-agents in this session."
	}
	var sb strings.Builder
	running, unread := 0, 0
	for _, run := range runs {
		var state string
		switch {
		case !finished(run):
			running++
			state = "running for " + b.now().Sub(run.started).Round(time.Second).String()
		case run.err != nil || run.response.IsError:
			state = "failed"
		default:
			state = "finished"
		}
		if finished(run) {
			if run.read {
				state += ", answer read"
			} else {
				unread++
				state += ", answer not read yet"
			}
		}
		fmt.Fprintf(&sb, "- %s: %s\n", runTitle(run), state)
	}
	fmt.Fprintf(&sb, "%d running, %d finished and unread. Call %s with wait=true and no id to collect the next answer.", running, unread, AgentResultToolName)
	return sb.String()
}

// answer returns a finished run's result and marks it read.
func (b *backgroundRuns) answer(run *backgroundRun, withID bool) fantasy.ToolResponse {
	b.markRead(run)
	prefix := ""
	if withID {
		prefix = runTitle(run) + " finished.\n\n"
	}
	if run.cancelled && run.cancelReason != "" {
		return fantasy.NewTextErrorResponse(prefix + "cancelled: " + run.cancelReason)
	}
	if run.err != nil {
		return fantasy.NewTextErrorResponse(prefix + run.err.Error())
	}
	if !withID {
		return run.response
	}
	resp := run.response
	resp.Content = prefix + resp.Content
	return resp
}

// AgentResultParams is the input of agent_result.
type AgentResultParams struct {
	ID          string `json:"id,omitempty" description:"The id returned when the sub-agent was started with run_in_background. Leave it empty to list every background sub-agent of this session, or, with wait=true, to wait for whichever finishes next."`
	Wait        bool   `json:"wait,omitempty" description:"Block until it finishes or wait_timeout elapses. Without an id, block until the next unread sub-agent finishes. Leave false to just check."`
	WaitTimeout int    `json:"wait_timeout,omitempty" description:"Seconds to wait when wait is true (default 30, max 600). The sub-agent keeps running if it elapses."`
	Cancel      bool   `json:"cancel,omitempty" description:"Stop the sub-agent instead of reading it. Needs an id."`
}

const agentResultDescription = "Read the answer of a sub-agent started with agent's run_in_background, wait for the next one, or stop one.\n\n" +
	"With an id and without wait it returns at once: the answer if the sub-agent has finished, otherwise how long it has been running. " +
	"With wait it blocks until it finishes or wait_timeout (seconds, default 30, max 600) passes; the sub-agent keeps running after a timeout, so you can read it again. " +
	"Without an id it lists every background sub-agent of this session and its state; with wait=true it parks until whichever one finishes next and returns that answer, so a coordinator can collect several workers one call at a time in the order they finish. " +
	"cancel stops the sub-agent named by id. Only the session that started a sub-agent can read it."

// boardMail is the part of the team board agent_result watches while it
// waits, so a coordinator parked on its workers still hears a worker's
// question addressed to it.
type boardMail interface {
	TeamFor(sessionID string) string
	Head(teamID string) int
	AddressedSince(sessionID string, since int) ([]teams.Message, <-chan struct{})
}

// mailWatch is one wait's view of the board: messages addressed to the
// waiting session after the board head when the wait began.
type mailWatch struct {
	mail      boardMail
	sessionID string
	since     int
}

// newMailWatch starts watching sessionID's board mail, or returns nil when
// the session has no board.
func newMailWatch(mailFor func(sessionID string) boardMail, sessionID string) *mailWatch {
	if mailFor == nil || sessionID == "" {
		return nil
	}
	mail := mailFor(sessionID)
	if mail == nil {
		return nil
	}
	return &mailWatch{mail: mail, sessionID: sessionID, since: mail.Head(mail.TeamFor(sessionID))}
}

// check returns the mail that arrived since the wait began, and a channel
// closed on the next board post. A nil watch never has mail.
func (w *mailWatch) check() ([]teams.Message, <-chan struct{}) {
	if w == nil {
		return nil, nil
	}
	return w.mail.AddressedSince(w.sessionID, w.since)
}

// boardMailResponse hands the waiting coordinator the board messages
// addressed to it, with the workers' state.
func boardMailResponse(msgs []teams.Message, listing string) fantasy.ToolResponse {
	var sb strings.Builder
	sb.WriteString("A board message for you arrived while you waited (workers keep running):\n")
	for _, msg := range msgs {
		fmt.Fprintf(&sb, "#%d %s: %s\n", msg.Seq, msg.Name, strings.Join(strings.Fields(msg.Text), " "))
	}
	sb.WriteString("Answer it with team_send @name if it needs you, then call agent_result again.\n\n")
	sb.WriteString(listing)
	return fantasy.NewTextResponse(sb.String())
}

// newAgentResultTool builds agent_result. mailFor, when not nil, returns the
// team board of a session whose waits should also end on board mail.
func newAgentResultTool(runs *backgroundRuns, mailFor ...func(sessionID string) boardMail) fantasy.AgentTool {
	var mailOf func(sessionID string) boardMail
	if len(mailFor) > 0 {
		mailOf = mailFor[0]
	}
	return fantasy.NewAgentTool(
		AgentResultToolName,
		agentResultDescription,
		func(ctx context.Context, p AgentResultParams, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
			sessionID := tools.GetSessionFromContext(ctx)
			wait := p.WaitTimeout
			if wait <= 0 {
				wait = defaultResultWait
			}
			wait = min(wait, maxResultWait)
			if p.ID == "" {
				if p.Cancel {
					return fantasy.NewTextErrorResponse("id is required to stop a sub-agent"), nil
				}
				if !p.Wait {
					return fantasy.NewTextResponse(runs.listing(sessionID)), nil
				}
				return waitForNext(ctx, runs, sessionID, time.Duration(wait)*time.Second, newMailWatch(mailOf, sessionID))
			}
			run, ok := runs.get(p.ID, sessionID)
			if !ok {
				return fantasy.NewTextErrorResponse("no background sub-agent " + p.ID + " in this session"), nil
			}
			if p.Cancel {
				runs.markCancelled(run)
				run.cancel()
				select {
				case <-run.done:
				case <-time.After(10 * time.Second):
				case <-ctx.Done():
					return fantasy.ToolResponse{}, ctx.Err()
				}
				runs.markRead(run)
				return fantasy.NewTextResponse("Stopped " + p.ID + "."), nil
			}
			if p.Wait {
				timer := time.NewTimer(time.Duration(wait) * time.Second)
				defer timer.Stop()
				watch := newMailWatch(mailOf, sessionID)
			waitRun:
				for {
					msgs, bell := watch.check()
					if len(msgs) > 0 && !finished(run) {
						return boardMailResponse(msgs, runs.listing(sessionID)), nil
					}
					select {
					case <-run.done:
						break waitRun
					case <-bell:
					case <-timer.C:
						break waitRun
					case <-ctx.Done():
						return fantasy.ToolResponse{}, ctx.Err()
					}
				}
			}
			if finished(run) {
				return runs.answer(run, false), nil
			}
			return fantasy.NewTextResponse(fmt.Sprintf("%s is still running (%s so far).", p.ID, runs.now().Sub(run.started).Round(time.Second))), nil
		},
	)
}

// waitForNext parks until one of the session's background runs has an
// unread answer and returns it, prefixed with which run it was. With a mail
// watch it also returns early when a board message addressed to the session
// arrives, so a worker's question is not left waiting on its own workers.
func waitForNext(ctx context.Context, runs *backgroundRuns, sessionID string, wait time.Duration, watch *mailWatch) (fantasy.ToolResponse, error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		ready, changed, running := runs.next(sessionID)
		if ready != nil {
			return runs.answer(ready, true), nil
		}
		if running == 0 {
			return fantasy.NewTextResponse("No background sub-agent is running or waiting to be read."), nil
		}
		msgs, bell := watch.check()
		if len(msgs) > 0 {
			return boardMailResponse(msgs, runs.listing(sessionID)), nil
		}
		select {
		case <-changed:
		case <-bell:
		case <-timer.C:
			return fantasy.NewTextResponse(fmt.Sprintf("No sub-agent finished within %s; %d still running. Call again to keep waiting.\n\n%s", wait, running, runs.listing(sessionID))), nil
		case <-ctx.Done():
			return fantasy.ToolResponse{}, ctx.Err()
		}
	}
}
