package agent

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/localserver"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/permission"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/voice"
)

// SwarmControlToolName is the name of the voice-friendly swarm control tool.
const SwarmControlToolName = "swarm_control"

const swarmControlDescription = "Inspect and control running Atlas swarms from a voice call or text turn. " +
	"Use action=list to discover active swarms across running workspaces, action=status for a short spoken summary, " +
	"action=stop_worker to cancel one worker by id, ordinal (for example 'second' or 'ikinci işçi'), or label, " +
	"action=stop_swarm to stop the whole swarm, and action=message to send an owner instruction to the swarm lead. " +
	"State-changing actions require caller confirmation during voice calls."

// SwarmControlParams are the input arguments for swarm_control.
type SwarmControlParams struct {
	Action    string `json:"action" enum:"status,list,stop_worker,stop_swarm,message" description:"Action to perform: status, list, stop_worker, stop_swarm, or message."`
	Workspace string `json:"workspace,omitempty" description:"Optional workspace id or folder name when multiple workspaces have active swarms."`
	SessionID string `json:"session_id,omitempty" description:"Optional session id or title fragment when multiple sessions have active swarms."`
	Worker    string `json:"worker,omitempty" description:"For stop_worker: worker id, ordinal (such as '2', 'second', or 'ikinci işçi'), or label fragment (such as 'the tests worker')."`
	Message   string `json:"message,omitempty" description:"For message: instruction to post to the swarm board for the lead."`
}

// SwarmRemote talks to a running Atlas server to discover and control active
// swarms across workspaces. *localserver.SwarmClient implements it.
type SwarmRemote interface {
	ListWorkspaces(ctx context.Context) ([]proto.Workspace, error)
	ListActiveSwarms(ctx context.Context, workspaceID string) ([]proto.ActiveSwarm, error)
	StopSwarm(ctx context.Context, workspaceID, sessionID string) error
	StopSwarmWorker(ctx context.Context, workspaceID, sessionID, workerID string) error
	SendSwarmMessage(ctx context.Context, workspaceID, sessionID, text string) error
}

// ActiveSwarmTarget identifies one active swarm discovered on a workspace.
type ActiveSwarmTarget struct {
	WorkspaceID   string
	WorkspacePath string
	SessionID     string
	SessionTitle  string
	Status        proto.SwarmStatus
}

// WorkspaceName returns a short human-readable label for the workspace.
func (t ActiveSwarmTarget) WorkspaceName() string {
	if p := strings.TrimSpace(t.WorkspacePath); p != "" {
		base := filepath.Base(p)
		if base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
		return p
	}
	return t.WorkspaceID
}

// ErrAmbiguousWorker indicates that a spoken worker reference matched more
// than one worker and needs clarification from the caller.
var ErrAmbiguousWorker = errors.New("ambiguous swarm worker reference")

// NewSwarmControlTool builds the swarm_control tool using automatic local
// Atlas server discovery.
func NewSwarmControlTool(permissions permission.Service) fantasy.AgentTool {
	return NewSwarmControlToolWithRemote(nil, permissions, nil)
}

// NewSwarmControlToolWithRemote builds swarm_control with an injectable
// SwarmRemote and clock for deterministic testing.
func NewSwarmControlToolWithRemote(remote SwarmRemote, permissions permission.Service, now func() time.Time) fantasy.AgentTool {
	if now == nil {
		now = time.Now
	}
	return fantasy.NewAgentTool(
		SwarmControlToolName,
		swarmControlDescription,
		func(ctx context.Context, p SwarmControlParams, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			action := strings.ToLower(strings.TrimSpace(p.Action))
			switch action {
			case "status", "list", "stop_worker", "stop_swarm", "message":
			default:
				return fantasy.NewTextErrorResponse("Action must be one of status, list, stop_worker, stop_swarm, or message."), nil
			}

			r := remote
			if r == nil {
				var err error
				r, err = localserver.DefaultSwarmClient()
				if err != nil {
					return fantasy.NewTextErrorResponse("Could not connect to the running Atlas server: " + err.Error()), nil
				}
			}

			targets, err := DiscoverActiveSwarms(ctx, r)
			if err != nil {
				return fantasy.NewTextErrorResponse("Could not reach the running Atlas server to check swarms."), nil
			}

			if action == "list" {
				return fantasy.NewTextResponse(FormatActiveSwarmsListSpoken(targets, now())), nil
			}

			target, clarification := resolveSwarmTarget(targets, p.Workspace, p.SessionID)
			if clarification != "" {
				return fantasy.NewTextResponse(clarification), nil
			}

			switch action {
			case "status":
				return fantasy.NewTextResponse(FormatSwarmStatusSpoken(target, now())), nil

			case "stop_worker":
				if strings.TrimSpace(p.Worker) == "" {
					return fantasy.NewTextResponse(formatWorkerPickPrompt(target.Status.Workers, "Which worker would you like to stop?")), nil
				}
				worker, candidates, err := ResolveSwarmWorker(target.Status.Workers, p.Worker)
				if err != nil {
					if errors.Is(err, ErrAmbiguousWorker) {
						return fantasy.NewTextResponse(formatWorkerPickPrompt(candidates, "Multiple workers match that description. Which one should I stop?")), nil
					}
					return fantasy.NewTextResponse(formatWorkerPickPrompt(target.Status.Workers, fmt.Sprintf("I could not match %q to a worker.", p.Worker))), nil
				}
				if worker.State != "running" {
					return fantasy.NewTextResponse(fmt.Sprintf("Worker %s is already %s.", spokenWorkerName(worker), worker.State)), nil
				}
				if permissions != nil {
					ok, perr := permissions.Request(ctx, permission.CreatePermissionRequest{
						SessionID:   tools.GetSessionFromContext(ctx),
						ToolCallID:  call.ID,
						ToolName:    SwarmControlToolName,
						Action:      "stop_worker",
						Description: fmt.Sprintf("Stop swarm worker %s in %s", spokenWorkerName(worker), target.WorkspaceName()),
						Params:      p,
					})
					if perr != nil {
						return fantasy.NewTextErrorResponse("Stopping a swarm worker requires permission: " + perr.Error()), nil
					}
					if !ok {
						return fantasy.NewTextErrorResponse("The user denied stopping the swarm worker."), nil
					}
				}
				if err := r.StopSwarmWorker(ctx, target.WorkspaceID, target.SessionID, worker.ID); err != nil {
					return fantasy.NewTextErrorResponse("Failed to stop worker: " + err.Error()), nil
				}
				return fantasy.NewTextResponse(fmt.Sprintf("Stopped worker %s in %s. The lead will be notified so it can reassign.", spokenWorkerName(worker), target.WorkspaceName())), nil

			case "stop_swarm":
				if permissions != nil {
					ok, perr := permissions.Request(ctx, permission.CreatePermissionRequest{
						SessionID:   tools.GetSessionFromContext(ctx),
						ToolCallID:  call.ID,
						ToolName:    SwarmControlToolName,
						Action:      "stop_swarm",
						Description: fmt.Sprintf("Stop active swarm in %s", target.WorkspaceName()),
						Params:      p,
					})
					if perr != nil {
						return fantasy.NewTextErrorResponse("Stopping the swarm requires permission: " + perr.Error()), nil
					}
					if !ok {
						return fantasy.NewTextErrorResponse("The user denied stopping the swarm."), nil
					}
				}
				if err := r.StopSwarm(ctx, target.WorkspaceID, target.SessionID); err != nil {
					return fantasy.NewTextErrorResponse("Failed to stop swarm: " + err.Error()), nil
				}
				return fantasy.NewTextResponse(fmt.Sprintf("Stopped the swarm in %s.", target.WorkspaceName())), nil

			case "message":
				msg := strings.TrimSpace(p.Message)
				if msg == "" {
					return fantasy.NewTextErrorResponse("A message is required to instruct the swarm lead."), nil
				}
				if permissions != nil {
					ok, perr := permissions.Request(ctx, permission.CreatePermissionRequest{
						SessionID:   tools.GetSessionFromContext(ctx),
						ToolCallID:  call.ID,
						ToolName:    SwarmControlToolName,
						Action:      "message",
						Description: fmt.Sprintf("Send instruction to swarm lead in %s: %s", target.WorkspaceName(), msg),
						Params:      p,
					})
					if perr != nil {
						return fantasy.NewTextErrorResponse("Messaging the swarm lead requires permission: " + perr.Error()), nil
					}
					if !ok {
						return fantasy.NewTextErrorResponse("The user denied messaging the swarm lead."), nil
					}
				}
				if err := r.SendSwarmMessage(ctx, target.WorkspaceID, target.SessionID, msg); err != nil {
					return fantasy.NewTextErrorResponse("Failed to send message to swarm lead: " + err.Error()), nil
				}
				return fantasy.NewTextResponse(fmt.Sprintf("Sent your instruction to the swarm lead in %s.", target.WorkspaceName())), nil
			}
			return fantasy.NewTextErrorResponse("Unsupported swarm_control action."), nil
		},
	)
}

// DiscoverActiveSwarms queries every workspace on remote via the lightweight
// active-swarms endpoint and returns all sessions with an active swarm.
func DiscoverActiveSwarms(ctx context.Context, remote SwarmRemote) ([]ActiveSwarmTarget, error) {
	workspaces, err := remote.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	var out []ActiveSwarmTarget
	for _, ws := range workspaces {
		swarms, err := remote.ListActiveSwarms(ctx, ws.ID)
		if err != nil {
			continue
		}
		for _, sw := range swarms {
			if !sw.Status.Active {
				continue
			}
			out = append(out, ActiveSwarmTarget{
				WorkspaceID:   ws.ID,
				WorkspacePath: ws.Path,
				SessionID:     sw.SessionID,
				Status:        sw.Status,
			})
		}
	}
	slices.SortFunc(out, func(a, b ActiveSwarmTarget) int {
		if c := strings.Compare(a.WorkspaceName(), b.WorkspaceName()); c != 0 {
			return c
		}
		return strings.Compare(a.SessionID, b.SessionID)
	})
	return out, nil
}

func resolveSwarmTarget(targets []ActiveSwarmTarget, workspaceHint, sessionHint string) (ActiveSwarmTarget, string) {
	if len(targets) == 0 {
		return ActiveSwarmTarget{}, "There are no active swarms right now."
	}
	filtered := targets
	wsHint := normalizeSpeech(workspaceHint)
	if wsHint != "" {
		var matched []ActiveSwarmTarget
		for _, t := range filtered {
			if strings.EqualFold(t.WorkspaceID, strings.TrimSpace(workspaceHint)) ||
				strings.Contains(normalizeSpeech(t.WorkspaceName()), wsHint) ||
				strings.Contains(normalizeSpeech(t.WorkspacePath), wsHint) {
				matched = append(matched, t)
			}
		}
		filtered = matched
	}
	sessHint := normalizeSpeech(sessionHint)
	if sessHint != "" {
		var matched []ActiveSwarmTarget
		for _, t := range filtered {
			if strings.EqualFold(t.SessionID, strings.TrimSpace(sessionHint)) ||
				strings.HasPrefix(strings.ToLower(t.SessionID), strings.ToLower(strings.TrimSpace(sessionHint))) ||
				strings.Contains(normalizeSpeech(t.SessionTitle), sessHint) {
				matched = append(matched, t)
			}
		}
		filtered = matched
	}
	if len(filtered) == 1 {
		return filtered[0], ""
	}
	if len(filtered) == 0 {
		return ActiveSwarmTarget{}, "No active swarm matched that workspace or session. " + FormatActiveSwarmsListSpoken(targets, time.Now())
	}
	var choices []string
	for i, t := range filtered {
		choices = append(choices, fmt.Sprintf("%d: %s working on %s", i+1, t.WorkspaceName(), cleanSpokenClause(t.Status.Task, 60)))
	}
	return ActiveSwarmTarget{}, fmt.Sprintf("There are %d active swarms: %s. Which workspace do you mean?", len(filtered), strings.Join(choices, "; "))
}

// FormatActiveSwarmsListSpoken renders discovered active swarms as short,
// speakable plain text without Markdown.
func FormatActiveSwarmsListSpoken(targets []ActiveSwarmTarget, now time.Time) string {
	if len(targets) == 0 {
		return "There are no active swarms right now."
	}
	var parts []string
	for i, t := range targets {
		running := 0
		for _, w := range t.Status.Workers {
			if w.State == "running" {
				running++
			}
		}
		elapsed := formatElapsedSpoken(t.Status.StartedAt, now)
		item := fmt.Sprintf("%d, %s: %s, %d running workers", i+1, t.WorkspaceName(), cleanSpokenClause(t.Status.Task, 70), running)
		if elapsed != "" {
			item += ", elapsed " + elapsed
		}
		parts = append(parts, item)
	}
	return fmt.Sprintf("Active swarms (%d): %s.", len(targets), strings.Join(parts, "; "))
}

// FormatSwarmStatusSpoken renders a concise, speakable summary of an active
// swarm without Markdown, code, or lists.
func FormatSwarmStatusSpoken(target ActiveSwarmTarget, now time.Time) string {
	st := target.Status
	var sentences []string

	head := fmt.Sprintf("Swarm in %s", target.WorkspaceName())
	if task := cleanSpokenClause(st.Task, 120); task != "" {
		head += " on " + task
	}
	if elapsed := formatElapsedSpoken(st.StartedAt, now); elapsed != "" {
		head += ", running for " + elapsed
	}
	sentences = append(sentences, head+".")

	sentences = append(sentences, formatWorkersSummarySpoken(st.Workers))

	if verdict := latestVerifierVerdict(st.Workers); verdict != "" {
		sentences = append(sentences, fmt.Sprintf("Verifier verdict: %s.", strings.ReplaceAll(verdict, "_", " ")))
	}

	if st.Budget != nil {
		if b := formatBudgetSpoken(*st.Budget); b != "" {
			sentences = append(sentences, b)
		}
	}

	if len(st.Messages) > 0 {
		recent := st.Messages
		if len(recent) > 2 {
			recent = recent[len(recent)-2:]
		}
		var msgs []string
		for _, m := range recent {
			text := cleanSpokenClause(m.Text, 80)
			if text == "" {
				continue
			}
			msgs = append(msgs, fmt.Sprintf("%s said %s", m.Name, text))
		}
		if len(msgs) > 0 {
			sentences = append(sentences, "Recent board messages: "+strings.Join(msgs, "; ")+".")
		}
	}

	if len(st.Alerts) > 0 {
		var alerts []string
		for _, a := range st.Alerts {
			if c := cleanSpokenClause(a, 100); c != "" {
				alerts = append(alerts, c)
			}
		}
		if len(alerts) > 0 {
			sentences = append(sentences, "Alerts: "+strings.Join(alerts, "; ")+".")
		}
	}

	return voice.ToSpoken(strings.Join(sentences, " "), voice.PhrasesFor("en"), 0)
}

func formatWorkersSummarySpoken(workers []proto.SwarmWorker) string {
	if len(workers) == 0 {
		return "No workers started yet."
	}
	type bucket struct {
		state string
		kind  string
	}
	counts := map[bucket]int{}
	order := []bucket{}
	for _, w := range workers {
		kind := strings.TrimSpace(w.Kind)
		if kind == "" {
			kind = "worker"
		}
		b := bucket{state: w.State, kind: kind}
		if counts[b] == 0 {
			order = append(order, b)
		}
		counts[b]++
	}
	stateRank := map[string]int{"running": 0, "done": 1, "failed": 2, "cancelled": 3}
	slices.SortFunc(order, func(a, b bucket) int {
		if ra, rb := stateRank[a.state], stateRank[b.state]; ra != rb {
			return ra - rb
		}
		return strings.Compare(a.kind, b.kind)
	})
	var parts []string
	for _, b := range order {
		n := counts[b]
		noun := b.kind
		if n != 1 {
			noun += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s %s", n, b.state, noun))
	}
	return "Workers: " + strings.Join(parts, ", ") + "."
}

func latestVerifierVerdict(workers []proto.SwarmWorker) string {
	verdict := ""
	for _, w := range workers {
		if w.Kind == "verifier" && w.Verdict != "" {
			verdict = w.Verdict
		}
	}
	return verdict
}

func formatBudgetSpoken(b proto.SwarmBudget) string {
	var parts []string
	if b.LimitUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f of $%.2f spent", b.SpentUSD, b.LimitUSD))
	} else if b.SpentUSD > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f spent", b.SpentUSD))
	}
	if b.LimitTokens > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d tokens used", b.Tokens, b.LimitTokens))
	}
	if len(parts) == 0 {
		return ""
	}
	out := "Budget: " + strings.Join(parts, ", ") + "."
	switch {
	case b.Exhausted:
		out += " Budget exhausted."
	case b.Warning:
		out += " Budget warning."
	}
	return out
}

func formatElapsedSpoken(startedAt string, now time.Time) string {
	if strings.TrimSpace(startedAt) == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		sec := int(d.Round(time.Second) / time.Second)
		if sec == 1 {
			return "1 second"
		}
		return fmt.Sprintf("%d seconds", sec)
	}
	mins := int(d / time.Minute)
	if mins < 60 {
		if mins == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", mins)
	}
	hours := mins / 60
	rem := mins % 60
	if rem == 0 {
		if hours == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", hours)
	}
	return fmt.Sprintf("%d hours %d minutes", hours, rem)
}

func cleanSpokenClause(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	s = strings.TrimRight(s, ".;:")
	if maxRunes > 0 {
		runes := []rune(s)
		if len(runes) > maxRunes {
			s = strings.TrimSpace(string(runes[:maxRunes])) + "…"
		}
	}
	return s
}

func spokenWorkerName(w proto.SwarmWorker) string {
	if strings.TrimSpace(w.Label) != "" {
		return w.Label
	}
	return w.ID
}

func formatWorkerPickPrompt(workers []proto.SwarmWorker, prefix string) string {
	if len(workers) == 0 {
		return prefix + " There are no workers in this swarm."
	}
	var items []string
	for i, w := range workers {
		items = append(items, fmt.Sprintf("%d: %s (%s)", i+1, spokenWorkerName(w), w.State))
	}
	return prefix + " Current workers: " + strings.Join(items, "; ") + "."
}

var workerOrdinals = map[string]int{
	// English ordinals and cardinals.
	"first": 1, "1st": 1, "one": 1,
	"second": 2, "2nd": 2, "two": 2,
	"third": 3, "3rd": 3, "three": 3,
	"fourth": 4, "4th": 4, "four": 4,
	"fifth": 5, "5th": 5, "five": 5,
	"sixth": 6, "6th": 6, "six": 6,
	"seventh": 7, "7th": 7, "seven": 7,
	"eighth": 8, "8th": 8, "eight": 8,
	// Turkish ordinals and cardinals (diacritics folded).
	"birinci": 1, "ilk": 1, "bir": 1,
	"ikinci": 2, "iki": 2,
	"ucuncu": 3, "uc": 3,
	"dorduncu": 4, "dort": 4,
	"besinci": 5, "bes": 5,
	"altinci": 6, "alti": 6,
	"yedinci": 7, "yedi": 7,
	"sekizinci": 8, "sekiz": 8,
}

var workerLastWords = map[string]bool{
	"last": true, "son": true, "sonuncu": true,
}

var workerStopWords = map[string]bool{
	"the": true, "a": true, "an": true, "worker": true, "workers": true,
	"agent": true, "subagent": true, "sub": true, "isci": true, "iscisi": true,
	"isciyi": true, "ajan": true, "ajani": true, "stop": true, "cancel": true,
	"kill": true, "durdur": true, "iptal": true, "et": true, "olan": true,
	"numarali": true, "nolu": true, "no": true, "numara": true,
}

// ResolveSwarmWorker resolves a caller's spoken worker reference against
// workers. It supports exact worker IDs, Turkish and English ordinals
// (optionally scoped by kind such as "second author" or "ilk doğrulayıcı"),
// and fuzzy label matching. When several workers tie, it returns
// ErrAmbiguousWorker along with the matching candidates.
func ResolveSwarmWorker(workers []proto.SwarmWorker, query string) (proto.SwarmWorker, []proto.SwarmWorker, error) {
	raw := strings.TrimSpace(query)
	if raw == "" || len(workers) == 0 {
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}

	// 1. Exact ID match (case-insensitive) or unique ID prefix/suffix.
	lowerRaw := strings.ToLower(raw)
	for _, w := range workers {
		if strings.ToLower(w.ID) == lowerRaw {
			return w, nil, nil
		}
	}
	if strings.HasPrefix(lowerRaw, "agent-") {
		var idMatches []proto.SwarmWorker
		for _, w := range workers {
			if strings.HasPrefix(strings.ToLower(w.ID), lowerRaw) {
				idMatches = append(idMatches, w)
			}
		}
		if len(idMatches) == 1 {
			return idMatches[0], nil, nil
		}
		if len(idMatches) > 1 {
			return proto.SwarmWorker{}, idMatches, ErrAmbiguousWorker
		}
	}

	tokens := tokenizeSpeech(raw)
	if len(tokens) == 0 {
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}

	// Extract optional kind filter ("author"/"yazar" or "verifier"/"dogrulayici").
	kindFilter := ""
	var rest []string
	for _, tok := range tokens {
		switch tok {
		case "author", "authors", "yazar", "yazarlar":
			kindFilter = "author"
		case "verifier", "verifiers", "dogrulayici", "dogrulayicilar", "kontrolcu":
			kindFilter = "verifier"
		default:
			rest = append(rest, tok)
		}
	}

	pool := workers
	if kindFilter != "" {
		var byKind []proto.SwarmWorker
		for _, w := range workers {
			if strings.EqualFold(w.Kind, kindFilter) {
				byKind = append(byKind, w)
			}
		}
		if len(byKind) > 0 {
			pool = byKind
		}
	}

	// 2. Ordinal match when the remaining non-stop tokens name an ordinal.
	ordinal, isLast, otherTokens := extractOrdinal(rest)
	if (ordinal > 0 || isLast) && len(otherTokens) == 0 {
		if isLast {
			return pool[len(pool)-1], nil, nil
		}
		if ordinal >= 1 && ordinal <= len(pool) {
			return pool[ordinal-1], nil, nil
		}
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}

	// If only a kind filter was spoken (e.g. "the verifier"), resolve against pool.
	if kindFilter != "" && len(otherTokens) == 0 && ordinal == 0 && !isLast {
		return pickOrAmbiguous(pool)
	}

	// 3. Fuzzy label/kind/ID token match.
	searchTokens := otherTokens
	if len(searchTokens) == 0 {
		searchTokens = filterStopWords(tokens)
	}
	if len(searchTokens) == 0 {
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}
	phrase := strings.Join(searchTokens, " ")

	type scored struct {
		w     proto.SwarmWorker
		score int
	}
	var matches []scored
	bestScore := 0
	for _, w := range pool {
		labelNorm := normalizeSpeech(w.Label)
		haystack := labelNorm + " " + normalizeSpeech(w.Kind) + " " + strings.ToLower(w.ID)
		score := 0
		if phrase != "" && labelNorm == phrase {
			score = 200 + len(searchTokens)*10
		} else if phrase != "" && strings.Contains(labelNorm, phrase) {
			score = 100 + len(searchTokens)*10
		} else {
			matched := 0
			for _, tok := range searchTokens {
				if strings.Contains(haystack, tok) {
					matched++
				}
			}
			if matched == len(searchTokens) {
				score = 50 + matched*10
			} else if matched > 0 {
				score = matched * 10
			}
		}
		if score > 0 {
			matches = append(matches, scored{w: w, score: score})
			if score > bestScore {
				bestScore = score
			}
		}
	}
	if len(matches) == 0 {
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}

	var top []proto.SwarmWorker
	for _, m := range matches {
		if m.score == bestScore {
			top = append(top, m.w)
		}
	}
	return pickOrAmbiguous(top)
}

func pickOrAmbiguous(candidates []proto.SwarmWorker) (proto.SwarmWorker, []proto.SwarmWorker, error) {
	if len(candidates) == 0 {
		return proto.SwarmWorker{}, nil, ErrSwarmWorkerNotFound
	}
	if len(candidates) == 1 {
		return candidates[0], nil, nil
	}
	// Prefer a unique running worker when finished workers share the same label.
	var running []proto.SwarmWorker
	for _, w := range candidates {
		if w.State == "running" {
			running = append(running, w)
		}
	}
	if len(running) == 1 {
		return running[0], nil, nil
	}
	if len(running) > 1 {
		return proto.SwarmWorker{}, running, ErrAmbiguousWorker
	}
	return proto.SwarmWorker{}, candidates, ErrAmbiguousWorker
}

func extractOrdinal(tokens []string) (ordinal int, isLast bool, remaining []string) {
	for _, tok := range tokens {
		if workerStopWords[tok] {
			continue
		}
		if workerLastWords[tok] {
			isLast = true
			continue
		}
		if n, ok := workerOrdinals[tok]; ok {
			ordinal = n
			continue
		}
		trimmed := strings.TrimRight(tok, ".")
		if n, err := strconv.Atoi(trimmed); err == nil && n > 0 {
			ordinal = n
			continue
		}
		remaining = append(remaining, tok)
	}
	return ordinal, isLast, remaining
}

func filterStopWords(tokens []string) []string {
	var out []string
	for _, tok := range tokens {
		if !workerStopWords[tok] {
			out = append(out, tok)
		}
	}
	return out
}

func normalizeSpeech(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(strings.ReplaceAll(s, "İ", "i")) {
		switch r {
		case 'ı':
			r = 'i'
		case 'ö':
			r = 'o'
		case 'ü':
			r = 'u'
		case 'ş':
			r = 's'
		case 'ç':
			r = 'c'
		case 'ğ':
			r = 'g'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func tokenizeSpeech(s string) []string {
	norm := normalizeSpeech(s)
	if norm == "" {
		return nil
	}
	return strings.Fields(norm)
}
