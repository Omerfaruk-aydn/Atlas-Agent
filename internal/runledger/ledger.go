// Package runledger stores the durable step ledger of an agent run: one
// hash-chained JSONL file per session under <data>/harness/ledger. Every turn
// records its prompt, each model step (model, effort, phase, usage, cost,
// duration, finish reason and tool calls/results) and the final completion
// verdict with the requirement traceability rows. Unlike the lightweight
// trace, the ledger is complete enough to replay a turn, verify its integrity
// and resolve the message a run step forked from.
package runledger

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/vault"
)

const (
	// Dir is the ledger directory under the data directory.
	Dir = "harness/ledger"
	// Version is the event schema version.
	Version = 1
	// maxFileBytes rotates one session's ledger; one previous generation is
	// kept and the hash chain continues across the rotation.
	maxFileBytes = 8 << 20
	// maxPromptBytes bounds the redacted prompt kept for replay.
	maxPromptBytes = 4096
	// maxOutputBytes bounds one redacted tool result kept for replay.
	maxOutputBytes = 2048
	// maxInputBytes bounds one redacted tool call argument kept for replay.
	maxInputBytes = 2048
	genesisPrev   = "genesis"
)

// Event kinds.
const (
	KindTurnStart = "turn_start"
	KindStep      = "step"
	KindVerdict   = "verdict"
	KindTurnEnd   = "turn_end"
)

// ToolCall is one tool call and its observed result in a step.
type ToolCall struct {
	CallID     string `json:"call_id,omitempty"`
	Name       string `json:"name"`
	Input      string `json:"input,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
	StopTurn   bool   `json:"stop_turn,omitempty"`
	Output     string `json:"output,omitempty"`
	OutputHash string `json:"output_hash,omitempty"`
}

// RequirementRow is one requirement traceability row bound to a verdict.
type RequirementRow struct {
	SpecID        string   `json:"spec_id,omitempty"`
	RequirementID string   `json:"requirement_id"`
	Status        string   `json:"status,omitempty"`
	Verdict       string   `json:"verdict,omitempty"`
	Items         []string `json:"items,omitempty"`
	Evidence      []string `json:"evidence,omitempty"`
	Tests         []string `json:"tests,omitempty"`
	FilesChanged  []string `json:"files_changed,omitempty"`
	Gaps          []string `json:"gaps,omitempty"`
}

// Event is one durable ledger record. Fields that do not apply to a kind are
// omitted. Seq and Hash make the file a verifiable hash chain; Prev points at
// the previous record's Hash.
type Event struct {
	Version int    `json:"version"`
	Seq     int    `json:"seq"`
	Prev    string `json:"prev"`
	Hash    string `json:"hash"`
	Time    int64  `json:"t"`
	Session string `json:"session"`
	Turn    int    `json:"turn"`
	TraceID string `json:"trace_id,omitempty"`
	Kind    string `json:"kind"`

	// Turn and verdict fields.
	Prompt     string            `json:"prompt,omitempty"`
	PromptHash string            `json:"prompt_hash,omitempty"`
	Outcome    string            `json:"outcome,omitempty"`
	Reason     string            `json:"reason,omitempty"`
	Verdict    string            `json:"verdict,omitempty"`
	Review     string            `json:"review,omitempty"`
	Reasons    []string          `json:"reasons,omitempty"`
	Rows       []RequirementRow  `json:"requirements,omitempty"`
	Stages     map[string]string `json:"stages,omitempty"`

	// Step fields.
	Step             int        `json:"step,omitempty"`
	MessageID        string     `json:"message_id,omitempty"`
	Provider         string     `json:"provider,omitempty"`
	Model            string     `json:"model,omitempty"`
	Effort           string     `json:"effort,omitempty"`
	Phase            string     `json:"phase,omitempty"`
	ContextTokens    int64      `json:"context_tokens,omitempty"`
	InputTokens      int64      `json:"input_tokens,omitempty"`
	OutputTokens     int64      `json:"output_tokens,omitempty"`
	CacheReadTokens  int64      `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int64      `json:"cache_write_tokens,omitempty"`
	CostUSD          float64    `json:"cost_usd,omitempty"`
	DurationMS       int64      `json:"duration_ms,omitempty"`
	FinishReason     string     `json:"finish_reason,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
}

// hashEvent computes the chain hash of an event with its Hash cleared.
func hashEvent(ev Event) string {
	ev.Hash = ""
	data, _ := json.Marshal(ev)
	sum := sha256.Sum256(append([]byte(ev.Prev+"\n"), data...))
	return hex.EncodeToString(sum[:])
}

// Verify checks the hash chain and internal links of a loaded event slice.
// The first retained event may point at a rotated-out predecessor.
func Verify(events []Event) error {
	for i := range events {
		ev := events[i]
		if ev.Version != Version {
			return fmt.Errorf("ledger event %d has unsupported version %d", ev.Seq, ev.Version)
		}
		if ev.Hash == "" || ev.Hash != hashEvent(ev) {
			return fmt.Errorf("ledger event seq %d (turn %d) has an invalid hash", ev.Seq, ev.Turn)
		}
		if i > 0 {
			prev := events[i-1]
			if ev.Prev != prev.Hash {
				return fmt.Errorf("ledger chain breaks between seq %d and %d", prev.Seq, ev.Seq)
			}
			if ev.Seq != prev.Seq+1 {
				return fmt.Errorf("ledger sequence jumps from %d to %d", prev.Seq, ev.Seq)
			}
		}
	}
	return nil
}

func ledgerPath(root, session string) string {
	sum := sha256.Sum256([]byte(session))
	return filepath.Join(root, filepath.FromSlash(Dir), hex.EncodeToString(sum[:])+".jsonl")
}

// Striped locks serialize appends per session file without a global registry.
var fileLocks [256]sync.Mutex

func lockFor(path string) *sync.Mutex {
	sum := sha256.Sum256([]byte(path))
	return &fileLocks[sum[0]]
}

// chainState is the live tail of one session's ledger file. It is shared by
// every Turn handle for the file and read-modify-written under the striped
// file lock, so concurrent turns keep the hash chain and sequence intact.
type chainState struct {
	loaded   bool
	seq      int
	hash     string
	nextTurn int
}

var chainStates sync.Map // ledger path -> *chainState

func stateFor(path string) *chainState {
	if value, ok := chainStates.Load(path); ok {
		return value.(*chainState)
	}
	state := &chainState{hash: genesisPrev, nextTurn: 1}
	if value, loaded := chainStates.LoadOrStore(path, state); loaded {
		return value.(*chainState)
	}
	return state
}

// Turn is the append handle for one turn of a session. It records through
// the file's shared chain state and is safe for concurrent use. A nil Turn
// records nothing.
type Turn struct {
	root, session, traceID string
	turn                   int
	path                   string
}

// Begin opens the ledger append handle for sessionID's turn. A zero turn
// reserves the next turn number after the turns already recorded. Recording
// is best effort at call sites: a storage failure is logged once and never
// fails the turn.
func Begin(root, session string, turn int, traceID string) *Turn {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(session) == "" {
		return nil
	}
	path := ledgerPath(root, session)
	lock := lockFor(path)
	lock.Lock()
	defer lock.Unlock()
	state := stateFor(path)
	if !state.loaded {
		events, err := loadLocked(root, session)
		if err != nil {
			// A damaged tail must not stop recording: continue from the last
			// decodable hash without guessing the missing turn numbers.
			seq, hash, _ := tailLocked(path)
			state.seq, state.hash = seq, hash
			state.nextTurn = 1
		} else {
			for _, ev := range events {
				if ev.Turn >= state.nextTurn {
					state.nextTurn = ev.Turn + 1
				}
				if ev.Seq > state.seq {
					state.seq = ev.Seq
				}
				state.hash = ev.Hash
			}
			if state.hash == "" {
				state.hash = genesisPrev
			}
		}
		state.loaded = true
	}
	if turn <= 0 {
		turn = state.nextTurn
	}
	if turn >= state.nextTurn {
		state.nextTurn = turn + 1
	}
	return &Turn{root: root, session: session, turn: turn, traceID: traceID, path: path}
}

// TurnNumber returns the turn this handle writes.
func (t *Turn) TurnNumber() int {
	if t == nil {
		return 0
	}
	return t.turn
}

// tailLocked reads the last event of a ledger file (or its previous
// generation) to continue the hash chain after process restarts.
func tailLocked(path string) (int, string, error) {
	for _, name := range []string{path, path + ".1"} {
		info, err := os.Stat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, "", err
		}
		if info.Size() == 0 {
			continue
		}
		// The tail is bounded by a single event line; read the file and
		// keep the last decodable line.
		data, err := os.ReadFile(name)
		if err != nil {
			return 0, "", err
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			var ev Event
			if json.Unmarshal([]byte(lines[i]), &ev) == nil && ev.Hash != "" {
				return ev.Seq, ev.Hash, nil
			}
		}
	}
	return 0, genesisPrev, nil
}

// Record appends one event. Seq, Time, Session, Turn, TraceID, Prev and Hash
// are assigned by the ledger; string fields are redacted and clipped so the
// file never stores an unredacted secret or an unbounded payload.
func (t *Turn) Record(ev Event) {
	if t == nil {
		return
	}
	lock := lockFor(t.path)
	lock.Lock()
	defer lock.Unlock()
	state := stateFor(t.path)
	if !state.loaded {
		if events, err := loadLocked(t.root, t.session); err == nil {
			for _, item := range events {
				if item.Turn >= state.nextTurn {
					state.nextTurn = item.Turn + 1
				}
				if item.Seq > state.seq {
					state.seq = item.Seq
				}
				state.hash = item.Hash
			}
		}
		if state.hash == "" {
			state.hash = genesisPrev
		}
		state.loaded = true
	}

	ev.Version = Version
	ev.Time = time.Now().UnixMilli()
	ev.Session = t.session
	ev.Turn = t.turn
	if t.traceID != "" {
		ev.TraceID = t.traceID
	}
	ev.Seq = state.seq + 1
	if ev.Prev == "" {
		ev.Prev = state.hash
		if ev.Prev == "" {
			ev.Prev = genesisPrev
		}
	}
	redactEvent(&ev, t.session)
	if ev.Prompt != "" && ev.PromptHash == "" {
		sum := sha256.Sum256([]byte(ev.Prompt))
		ev.PromptHash = hex.EncodeToString(sum[:])
	}
	ev.Hash = hashEvent(ev)
	line, err := json.Marshal(ev)
	if err == nil {
		err = appendLedger(t.path, line)
	}
	if err != nil {
		slog.Warn("Failed to append run ledger; turn continues", "session_id", t.session, "turn", t.turn, "error", err)
		return
	}
	state.seq = ev.Seq
	state.hash = ev.Hash
}

func appendLedger(path string, line []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil && info.Size() >= maxFileBytes {
		if err := os.Remove(path + ".1"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(line, '\n'))
	return errors.Join(writeErr, file.Close())
}

func redactEvent(ev *Event, session string) {
	redact := func(s string, limit int) string {
		s = vault.Redact(session, s)
		if len(s) > limit {
			s = strings.ToValidUTF8(s[:limit], "")
		}
		return s
	}
	ev.Prompt = redact(ev.Prompt, maxPromptBytes)
	ev.Outcome = redact(ev.Outcome, 256)
	ev.Reason = redact(ev.Reason, 512)
	ev.Verdict = redact(ev.Verdict, 64)
	ev.Review = redact(ev.Review, 64)
	ev.Provider = redact(ev.Provider, 128)
	ev.Model = redact(ev.Model, 256)
	ev.Effort = redact(ev.Effort, 64)
	ev.Phase = redact(ev.Phase, 64)
	ev.FinishReason = redact(ev.FinishReason, 64)
	ev.MessageID = redact(ev.MessageID, 128)
	for i := range ev.Reasons {
		ev.Reasons[i] = redact(ev.Reasons[i], 2048)
	}
	for i := range ev.ToolCalls {
		call := &ev.ToolCalls[i]
		call.CallID = redact(call.CallID, 128)
		call.Name = redact(call.Name, 128)
		call.Input = redact(call.Input, maxInputBytes)
		if call.Output != "" {
			sum := sha256.Sum256([]byte(call.Output))
			call.OutputHash = hex.EncodeToString(sum[:])
			call.Output = redact(call.Output, maxOutputBytes)
		}
	}
	for i := range ev.Rows {
		row := &ev.Rows[i]
		row.SpecID = redact(row.SpecID, 128)
		row.RequirementID = redact(row.RequirementID, 128)
		row.Status = redact(row.Status, 64)
		row.Verdict = redact(row.Verdict, 64)
		for j := range row.Evidence {
			row.Evidence[j] = redact(row.Evidence[j], 512)
		}
		for j := range row.Tests {
			row.Tests[j] = redact(row.Tests[j], 512)
		}
		for j := range row.Gaps {
			row.Gaps[j] = redact(row.Gaps[j], 1024)
		}
	}
}

// Load reads the 1-based turn's events, oldest first. A zero turn reads
// every retained turn. Missing files yield an empty slice.
func Load(root, session string, turn int) ([]Event, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(session) == "" {
		return nil, fmt.Errorf("ledger needs a data directory and a session")
	}
	if turn < 0 {
		return nil, fmt.Errorf("turn must be non-negative")
	}
	path := ledgerPath(root, session)
	lock := lockFor(path)
	lock.Lock()
	defer lock.Unlock()
	return loadLocked(root, session)
}

func loadLocked(root, session string) ([]Event, error) {
	path := ledgerPath(root, session)
	var events []Event
	for _, name := range []string{path + ".1", path} {
		file, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			var ev Event
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				_ = file.Close()
				return nil, fmt.Errorf("invalid ledger record: %w", err)
			}
			events = append(events, ev)
		}
		err = errors.Join(scanner.Err(), file.Close())
		if err != nil {
			return nil, err
		}
	}
	return events, nil
}

// LoadTurn returns only the events of one 1-based turn.
func LoadTurn(root, session string, turn int) ([]Event, error) {
	events, err := Load(root, session, turn)
	if err != nil {
		return nil, err
	}
	if turn == 0 {
		return events, nil
	}
	out := make([]Event, 0, len(events))
	for _, ev := range events {
		if ev.Turn == turn {
			out = append(out, ev)
		}
	}
	return out, nil
}

// Turns lists the distinct recorded turn numbers, ascending.
func Turns(events []Event) []int {
	seen := map[int]bool{}
	var turns []int
	for _, ev := range events {
		if !seen[ev.Turn] {
			seen[ev.Turn] = true
			turns = append(turns, ev.Turn)
		}
	}
	for i := 1; i < len(turns); i++ {
		for j := i; j > 0 && turns[j] < turns[j-1]; j-- {
			turns[j], turns[j-1] = turns[j-1], turns[j]
		}
	}
	return turns
}

// ResolveStepMessage finds the assistant message ID recorded for a 1-based
// step (or the last recorded step when step is zero) of one turn.
func ResolveStepMessage(events []Event, turn, step int) (string, int, error) {
	if turn <= 0 {
		return "", 0, fmt.Errorf("turn must be positive")
	}
	found := ""
	foundStep := 0
	for _, ev := range events {
		if ev.Turn != turn || ev.Kind != KindStep || ev.MessageID == "" {
			continue
		}
		if step > 0 && ev.Step == step {
			return ev.MessageID, ev.Step, nil
		}
		if step <= 0 && ev.Step >= foundStep {
			found, foundStep = ev.MessageID, ev.Step
		}
	}
	if step > 0 {
		return "", 0, fmt.Errorf("turn %d has no ledger step %d", turn, step)
	}
	if found == "" {
		return "", 0, fmt.Errorf("turn %d has no recorded step message", turn)
	}
	return found, foundStep, nil
}

// ReadAll is a small helper for tools that stream all events.
func ReadAll(root, session string) ([]Event, error) { return Load(root, session, 0) }
