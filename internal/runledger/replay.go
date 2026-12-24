package runledger

import (
	"fmt"
	"strings"
)

// StepView is one replayable model step.
type StepView struct {
	Step             int        `json:"step"`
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

// TurnView is one reconstructed turn.
type TurnView struct {
	Turn       int              `json:"turn"`
	TraceID    string           `json:"trace_id,omitempty"`
	Prompt     string           `json:"prompt,omitempty"`
	PromptHash string           `json:"prompt_hash,omitempty"`
	Steps      []StepView       `json:"steps"`
	Verdict    string           `json:"verdict,omitempty"`
	Review     string           `json:"review,omitempty"`
	Reasons    []string         `json:"reasons,omitempty"`
	Rows       []RequirementRow `json:"requirements,omitempty"`
	Outcome    string           `json:"outcome,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	DurationMS int64            `json:"duration_ms,omitempty"`
	CostUSD    float64          `json:"cost_usd,omitempty"`
}

// ReplayView is the reconstructed timeline of a session's retained turns.
type ReplayView struct {
	Session    string     `json:"session"`
	Turns      []TurnView `json:"turns"`
	TotalCost  float64    `json:"total_cost_usd"`
	Steps      int        `json:"steps"`
	ToolCalls  int        `json:"tool_calls"`
	ToolErrors int        `json:"tool_errors"`
}

// BuildReplay reconstructs turns from ledger events in order.
func BuildReplay(events []Event) ReplayView {
	view := ReplayView{}
	if len(events) == 0 {
		return view
	}
	view.Session = events[0].Session
	index := map[int]int{}
	for _, ev := range events {
		idx, ok := index[ev.Turn]
		if !ok {
			idx = len(view.Turns)
			index[ev.Turn] = idx
			view.Turns = append(view.Turns, TurnView{Turn: ev.Turn})
		}
		turn := &view.Turns[idx]
		switch ev.Kind {
		case KindTurnStart:
			if turn.TraceID == "" {
				turn.TraceID = ev.TraceID
			}
			turn.Prompt = ev.Prompt
			turn.PromptHash = ev.PromptHash
		case KindStep:
			step := StepView{
				Step: ev.Step, MessageID: ev.MessageID,
				Provider: ev.Provider, Model: ev.Model, Effort: ev.Effort, Phase: ev.Phase,
				ContextTokens: ev.ContextTokens, InputTokens: ev.InputTokens, OutputTokens: ev.OutputTokens,
				CacheReadTokens: ev.CacheReadTokens, CacheWriteTokens: ev.CacheWriteTokens,
				CostUSD: ev.CostUSD, DurationMS: ev.DurationMS, FinishReason: ev.FinishReason,
				ToolCalls: append([]ToolCall(nil), ev.ToolCalls...),
			}
			turn.Steps = append(turn.Steps, step)
			turn.CostUSD += ev.CostUSD
			view.Steps++
			view.ToolCalls += len(ev.ToolCalls)
			for _, call := range ev.ToolCalls {
				if call.Failed {
					view.ToolErrors++
				}
			}
		case KindVerdict:
			turn.Verdict = ev.Verdict
			turn.Review = ev.Review
			turn.Reasons = append([]string(nil), ev.Reasons...)
			turn.Rows = append([]RequirementRow(nil), ev.Rows...)
		case KindTurnEnd:
			turn.Outcome = ev.Outcome
			turn.Reason = ev.Reason
			turn.DurationMS = ev.DurationMS
		}
	}
	// Turns can arrive out of order only if a session's writes interleaved;
	// sort ascending for a stable replay.
	for i := 1; i < len(view.Turns); i++ {
		for j := i; j > 0 && view.Turns[j].Turn < view.Turns[j-1].Turn; j-- {
			view.Turns[j], view.Turns[j-1] = view.Turns[j-1], view.Turns[j]
		}
	}
	for i := range view.Turns {
		view.TotalCost += view.Turns[i].CostUSD
	}
	return view
}

// FormatReplay renders a compact, human-readable replay of a session ledger.
func FormatReplay(view ReplayView) string {
	if len(view.Turns) == 0 {
		return "No ledger events recorded for this session.\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Ledger replay of session %s: %d turn(s), %d step(s), %d tool call(s) (%d error(s)), cost=$%.4f\n",
		view.Session, len(view.Turns), view.Steps, view.ToolCalls, view.ToolErrors, view.TotalCost)
	for _, turn := range view.Turns {
		header := fmt.Sprintf("\nTURN %d", turn.Turn)
		if turn.Outcome != "" {
			header += " [" + turn.Outcome + "]"
		}
		if turn.DurationMS > 0 {
			header += fmt.Sprintf(" %dms", turn.DurationMS)
		}
		if turn.CostUSD > 0 {
			header += fmt.Sprintf(" $%.4f", turn.CostUSD)
		}
		b.WriteString(header + "\n")
		if prompt := oneLine(turn.Prompt, 140); prompt != "" {
			b.WriteString("  prompt: " + prompt + "\n")
		}
		for _, step := range turn.Steps {
			model := step.Provider + "/" + step.Model
			if step.Effort != "" {
				model += "#" + step.Effort
			}
			fmt.Fprintf(&b, "  step %d: model=%s phase=%s tokens(in=%d out=%d cache_read=%d cache_write=%d) cost=$%.5f duration=%dms finish=%s",
				step.Step, model, step.Phase, step.InputTokens, step.OutputTokens, step.CacheReadTokens, step.CacheWriteTokens,
				step.CostUSD, step.DurationMS, step.FinishReason)
			if step.MessageID != "" {
				fmt.Fprintf(&b, " message=%s", step.MessageID)
			}
			b.WriteString("\n")
			for _, call := range step.ToolCalls {
				status := "ok"
				if call.Failed {
					status = "error"
				}
				if call.StopTurn {
					status += ",stopped_turn"
				}
				fmt.Fprintf(&b, "    tool %s %s -> %s", call.Name, clipOneLine(call.Input, 100), status)
				if call.Output != "" {
					fmt.Fprintf(&b, ": %s", clipOneLine(call.Output, 120))
				}
				b.WriteString("\n")
			}
		}
		if turn.Verdict != "" {
			fmt.Fprintf(&b, "  verdict: %s", turn.Verdict)
			if turn.Review != "" {
				fmt.Fprintf(&b, " (review=%s)", turn.Review)
			}
			if len(turn.Reasons) > 0 {
				fmt.Fprintf(&b, " - %s", oneLine(strings.Join(turn.Reasons, "; "), 200))
			}
			b.WriteString("\n")
		}
		for _, row := range turn.Rows {
			fmt.Fprintf(&b, "    requirement %s: status=%s verdict=%s", row.RequirementID, row.Status, row.Verdict)
			if len(row.Items) > 0 {
				fmt.Fprintf(&b, " items=%s", strings.Join(row.Items, ","))
			}
			if len(row.Tests) > 0 {
				fmt.Fprintf(&b, " tests=%s", strings.Join(row.Tests, "; "))
			}
			if len(row.FilesChanged) > 0 {
				fmt.Fprintf(&b, " files=%s", strings.Join(row.FilesChanged, ","))
			}
			if len(row.Gaps) > 0 {
				fmt.Fprintf(&b, " gaps=%s", oneLine(strings.Join(row.Gaps, "; "), 120))
			}
			b.WriteString("\n")
		}
		if turn.Reason != "" {
			b.WriteString("  end: " + turn.Reason + "\n")
		}
	}
	return b.String()
}

func oneLine(s string, max int) string {
	return clipOneLine(strings.Join(strings.Fields(s), " "), max)
}

func clipOneLine(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := max - 1
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}
