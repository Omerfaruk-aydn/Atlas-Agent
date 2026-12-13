package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
)

const (
	errorEscalatorMaxSessions = 64
	errorEscalatorRepeatLimit = 2
)

var (
	reErrVolatileHex   = regexp.MustCompile(`0x[0-9a-fA-F]+`)
	reErrVolatileNums  = regexp.MustCompile(`\b\d+\b`)
	reErrSignalLine    = regexp.MustCompile(`(?i)(?:^|\b)(?:error:|fatal:|panic:|fail:|failed|syntaxerror|typeerror|referenceerror|undefined:|cannot\s+|could not|no such file)`)
	reErrFailureOutput = regexp.MustCompile(`(?i)(?:^|\n)(?:---\s*FAIL:|FAIL\t|exit status [1-9]|panic:|SyntaxError:|TypeError:|error:)`)
)

type sessionErrorState struct {
	lastStepSeen int
	lastSig      string
	excerpt      string
	repeatCount  int
	lastUsedSeq  uint64
}

// errorEscalator tracks repeated normalized error signatures within a session
// and emits a root-cause escalation prompt once the same failure repeats,
// preventing unproductive retry loops.
type errorEscalator struct {
	mu       sync.Mutex
	sessions map[string]*sessionErrorState
	seq      uint64
}

func newErrorEscalator() *errorEscalator {
	return &errorEscalator{
		sessions: make(map[string]*sessionErrorState),
	}
}

// observeSteps inspects any newly completed steps for sessionID and returns a
// <root_cause_escalation> block when the same normalized failure repeats.
func (e *errorEscalator) observeSteps(sessionID string, steps []fantasy.StepResult) string {
	if e == nil || sessionID == "" {
		return ""
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	st := e.stateForLocked(sessionID)
	start := st.lastStepSeen
	if len(steps) < start {
		// New turn with fresh step slice: keep lastSig/repeatCount across turns
		// within the same session, just reset step cursor.
		start = 0
	}
	for i := start; i < len(steps); i++ {
		for _, tr := range steps[i].Content.ToolResults() {
			_, failed := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentError](tr.Result)
			output := toolResultOutputString(tr.Result)
			e.observeResultLocked(st, tr.ToolName, output, failed)
		}
	}
	st.lastStepSeen = len(steps)

	if st.repeatCount < errorEscalatorRepeatLimit || st.lastSig == "" {
		return ""
	}
	return fmt.Sprintf(
		"\n\n<root_cause_escalation repeats=%d>\nThe same failure signature has repeated %d times (%s).\nStop retrying surface edits. Inspect the full definition, call sites (`impact_analysis` / `references`), or test expectations to form a different root-cause hypothesis before editing again.\n</root_cause_escalation>",
		st.repeatCount, st.repeatCount, st.excerpt,
	)
}

func (e *errorEscalator) observeToolResult(sessionID, toolName, output string, failed bool) {
	if e == nil || sessionID == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.stateForLocked(sessionID)
	e.observeResultLocked(st, toolName, output, failed)
}

func (e *errorEscalator) promptBlock(sessionID string) string {
	if e == nil || sessionID == "" {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.sessions[sessionID]
	if !ok || st.repeatCount < errorEscalatorRepeatLimit || st.lastSig == "" {
		return ""
	}
	return fmt.Sprintf(
		"\n\n<root_cause_escalation repeats=%d>\nThe same failure signature has repeated %d times (%s).\nStop retrying surface edits. Inspect the full definition, call sites (`impact_analysis` / `references`), or test expectations to form a different root-cause hypothesis before editing again.\n</root_cause_escalation>",
		st.repeatCount, st.repeatCount, st.excerpt,
	)
}

func (e *errorEscalator) observeResultLocked(st *sessionErrorState, toolName, output string, failed bool) {
	isErr := failed || reErrFailureOutput.MatchString(output)
	if !isErr {
		if toolName == "bash" || toolName == "verify" || toolName == "test_run" || toolName == "lint_run" {
			st.lastSig = ""
			st.excerpt = ""
			st.repeatCount = 0
		}
		return
	}

	sig, excerpt := normalizeErrorSignature(output)
	if sig == "" {
		return
	}
	if sig == st.lastSig {
		st.repeatCount++
	} else {
		st.lastSig = sig
		st.excerpt = excerpt
		st.repeatCount = 1
	}
}

func (e *errorEscalator) stateForLocked(sessionID string) *sessionErrorState {
	e.seq++
	if st, ok := e.sessions[sessionID]; ok {
		st.lastUsedSeq = e.seq
		return st
	}
	if len(e.sessions) >= errorEscalatorMaxSessions {
		var oldestKey string
		var oldestSeq uint64
		first := true
		for k, v := range e.sessions {
			if first || v.lastUsedSeq < oldestSeq {
				first = false
				oldestKey = k
				oldestSeq = v.lastUsedSeq
			}
		}
		if oldestKey != "" {
			delete(e.sessions, oldestKey)
		}
	}
	st := &sessionErrorState{lastUsedSeq: e.seq}
	e.sessions[sessionID] = st
	return st
}

// normalizeErrorSignature extracts the primary error line, strips volatile
// line numbers, hex addresses, and digits, and returns a short deterministic
// hash alongside a clipped human-readable excerpt.
func normalizeErrorSignature(output string) (sig, excerpt string) {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	chosen := ""
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if reErrSignalLine.MatchString(trimmed) {
			chosen = trimmed
			break
		}
		if chosen == "" {
			chosen = trimmed
		}
	}
	if chosen == "" {
		return "", ""
	}
	excerpt = chosen
	if len(excerpt) > 120 {
		excerpt = excerpt[:117] + "..."
	}

	norm := strings.ToLower(chosen)
	norm = reErrVolatileHex.ReplaceAllString(norm, "<hex>")
	norm = reErrVolatileNums.ReplaceAllString(norm, "<n>")
	norm = strings.Join(strings.Fields(norm), " ")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8]), excerpt
}
