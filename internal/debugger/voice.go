package debugger

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Brief is a plain-language snapshot of an investigation's live state, the
// raw material for a short spoken answer.
type Brief struct {
	// Active is false when the session has no live investigation.
	Active bool
	// Busy is true when the debugger is executing a command and cannot be
	// queried without waiting.
	Busy bool
	// Text is a few plain sentences without markup.
	Text string
}

var identifierRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*`)

var nilishRe = regexp.MustCompile(`(?i)^(?:[\w.*\[\]]+ )?(?:nil|null|none|undefined|<nil>)$|^(?:0x0|""|''|\[\]|\{\}|map\[\])$`)

// questionStopwords are words that look like identifiers but are never
// variable names worth evaluating.
var questionStopwords = map[string]bool{
	"why": true, "is": true, "the": true, "this": true, "that": true, "what": true, "where": true, "how": true, "does": true,
	"did": true, "are": true, "was": true, "here": true, "there": true, "and": true, "for": true, "not": true, "now": true,
	"value": true, "variable": true, "stack": true, "stopped": true, "nil": true, "null": true, "none": true, "empty": true,
	"can": true, "you": true, "tell": true, "me": true, "show": true, "about": true, "with": true, "have": true, "has": true,
	"function": true, "line": true, "wrong": true, "happening": true, "going": true, "on": true, "in": true, "at": true, "of": true,
	"a": true, "an": true, "it": true, "so": true, "set": true, "equal": true, "get": true, "got": true, "come": true, "from": true,
	"who": true, "called": true, "caller": true, "callers": true, "hypothesis": true, "hypotheses": true, "status": true,
	"locals": true, "variables": true, "check": true, "look": true, "do": true, "to": true, "be": true, "or": true, "if": true,
}

// Answer produces a short, factual answer to a spoken question about the
// live debug session, using only state the debugger can see: where the
// program is stopped, the values of variables the question mentions, the
// callers, nil-valued locals and the status of the hypotheses. It never
// resumes the program. The answer is plain sentences; the caller shapes it
// for speech.
func (r *Runner) Answer(ctx context.Context, question string) Brief {
	if !r.mu.TryLock() {
		return Brief{Active: true, Busy: true, Text: "The debugger is busy running the program right now. Ask again once it stops."}
	}
	defer r.mu.Unlock()
	if r.inv == nil || !r.inv.Active() || r.sess == nil {
		return Brief{}
	}

	var parts []string
	switch r.state {
	case StateExited:
		parts = append(parts, exitSentence(r.inv))
		parts = append(parts, hypothesisSentence(r.inv))
		return Brief{Active: true, Text: strings.Join(nonEmpty(parts), " ")}
	case StateRunning:
		parts = append(parts, "The program is running and has not stopped at a probe yet.")
		parts = append(parts, probeSentence(r.inv))
		parts = append(parts, hypothesisSentence(r.inv))
		return Brief{Active: true, Text: strings.Join(nonEmpty(parts), " ")}
	}

	// Stopped: answer from live state, with a bounded time budget so a
	// voice turn never stalls on a wedged adapter.
	qctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	q := strings.ToLower(question)

	stop := r.last
	if stop != nil {
		parts = append(parts, locationSentence(stop))
	}
	frames, ids, focus := r.stackFocus(qctx, 0, 8)
	if focus < 0 {
		focus = 0
	}
	frameID := 0
	if focus < len(ids) {
		frameID = ids[focus]
	}
	locals := r.captureLocals(qctx, frameID)
	if len(locals) > 0 {
		r.locals = locals
	}

	asked := 0
	localNames := make(map[string]bool, len(locals))
	for _, v := range locals {
		localNames[v.Name] = true
	}
	for _, ident := range mentionedIdentifiers(question, localNames) {
		if asked >= 3 {
			break
		}
		rec := r.evalOne(qctx, ident, frameID)
		parts = append(parts, expressionSentence(rec))
		asked++
	}

	wantsStack := containsAny(q, "stack", "caller", "called", "came from", "who")
	if wantsStack && len(frames) > focus+1 {
		names := make([]string, 0, 4)
		for _, f := range frames[focus+1 : min(len(frames), focus+5)] {
			names = append(names, f.Name)
		}
		parts = append(parts, "It was called from "+strings.Join(names, ", then ")+".")
	}

	if asked == 0 || containsAny(q, "nil", "null", "none", "empty", "wrong", "going on", "happening") {
		if s := nilLocalsSentence(locals); s != "" {
			parts = append(parts, s)
		}
	}
	if asked == 0 && containsAny(q, "variable", "local", "value", "state") {
		if s := localsSentence(locals); s != "" {
			parts = append(parts, s)
		}
	}
	if containsAny(q, "hypothes", "theory", "suspect", "verdict", "status", "progress") || asked == 0 {
		parts = append(parts, hypothesisSentence(r.inv))
	}
	return Brief{Active: true, Text: strings.Join(nonEmpty(parts), " ")}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// mentionedIdentifiers pulls candidate variable names out of a question, in
// order. A word counts when it names a local variable, or when it looks
// like code (dotted, snake_case or camelCase) rather than plain English.
func mentionedIdentifiers(question string, locals map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range identifierRe.FindAllString(question, -1) {
		if seen[m] || (questionStopwords[strings.ToLower(m)] && !locals[m]) {
			continue
		}
		if !locals[m] && !looksLikeCode(m) {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

func looksLikeCode(w string) bool {
	if strings.ContainsAny(w, "._") {
		return true
	}
	for i, r := range w {
		if i > 0 && r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func locationSentence(stop *StoppedInfo) string {
	if stop.File == "" {
		return fmt.Sprintf("The program is stopped (%s).", stop.Reason)
	}
	s := fmt.Sprintf("The program is stopped at line %d of %s", stop.Line, filepath.Base(stop.File))
	if stop.FuncName != "" {
		s += " in " + stop.FuncName
	}
	return s + fmt.Sprintf(", because of a %s.", strings.ReplaceAll(stop.Reason, "_", " "))
}

func expressionSentence(rec ExprRecord) string {
	if rec.Error != "" {
		return fmt.Sprintf("I could not evaluate %s here: %s.", rec.Expression, strings.TrimRight(oneLine(rec.Error), "."))
	}
	val := oneLine(rec.Value)
	if nilishRe.MatchString(val) {
		s := fmt.Sprintf("%s is %s", rec.Expression, spokenNil(val))
		if rec.Type != "" {
			s += ", of type " + rec.Type
		}
		return s + "."
	}
	s := fmt.Sprintf("%s is %s", rec.Expression, truncate(val, 120))
	if rec.Type != "" {
		s += ", of type " + rec.Type
	}
	s += "."
	if len(rec.Children) > 0 {
		var kids []string
		for _, c := range rec.Children[:min(len(rec.Children), 4)] {
			kids = append(kids, fmt.Sprintf("%s is %s", c.Name, truncate(oneLine(c.Value), 40)))
		}
		s += " Its fields: " + strings.Join(kids, "; ") + "."
	}
	return s
}

func spokenNil(v string) string {
	switch strings.ToLower(v) {
	case `""`, `''`:
		return "an empty string"
	case "[]", "{}", "map[]":
		return "empty"
	}
	return v
}

func nilLocalsSentence(locals []VarRecord) string {
	var names []string
	for _, v := range locals {
		if nilishRe.MatchString(strings.TrimSpace(v.Value)) {
			names = append(names, v.Name)
		}
	}
	sort.Strings(names)
	switch {
	case len(names) == 0:
		return ""
	case len(names) > 6:
		names = append(names[:6], "and others")
	}
	return "Variables that are nil or empty here: " + strings.Join(names, ", ") + "."
}

func localsSentence(locals []VarRecord) string {
	if len(locals) == 0 {
		return "There are no local variables in this frame."
	}
	var items []string
	for _, v := range locals[:min(len(locals), 6)] {
		items = append(items, fmt.Sprintf("%s is %s", v.Name, truncate(oneLine(v.Value), 30)))
	}
	return "Locals: " + strings.Join(items, "; ") + "."
}

func hypothesisSentence(inv *Investigation) string {
	if len(inv.Hypotheses) == 0 {
		return ""
	}
	counts := map[HypothesisStatus]int{}
	for _, h := range inv.Hypotheses {
		counts[h.Status]++
	}
	var bits []string
	for _, st := range []HypothesisStatus{HypothesisConfirmed, HypothesisRefuted, HypothesisInconclusive, HypothesisOpen} {
		if counts[st] > 0 {
			bits = append(bits, fmt.Sprintf("%d %s", counts[st], st))
		}
	}
	return fmt.Sprintf("Of %d hypotheses, %s.", len(inv.Hypotheses), strings.Join(bits, ", "))
}

func probeSentence(inv *Investigation) string {
	active := inv.ActiveProbes()
	if len(active) == 0 {
		return "No probes are placed."
	}
	return fmt.Sprintf("%d probes are waiting to be hit.", len(active))
}

func exitSentence(inv *Investigation) string {
	if inv.ExitCode != nil {
		return fmt.Sprintf("The program has exited with code %d.", *inv.ExitCode)
	}
	return "The debug session has ended."
}
