package browser

import "fmt"

// ValidateWorkflowRequest rejects invalid later steps before a workflow can
// dispatch its first mutation. Filesystem checks still run in the tool.
func ValidateWorkflowRequest(p Request) error {
	if p.TimeoutMS < 0 || p.TimeoutMS > 30000 {
		return fmt.Errorf("timeout_ms must be 0-30000")
	}
	if p.Match != "" && p.Match != "exact" && p.Match != "contains" && p.Match != "case_insensitive" {
		return fmt.Errorf("unsupported semantic match mode")
	}
	if len(p.Selector) > 4096 || len(p.Scope) > 4096 || len(p.Name) > 4096 || len(p.Label) > 4096 || len(p.Expected) > 16384 || len(p.Paths) > 32 || len(p.ExpectedOrigin) > 2048 || len(p.Text) > 1024*1024 {
		return fmt.Errorf("target parameters exceed limits")
	}
	if p.ExpectedOrigin != "" {
		if _, err := browserOrigin(p.ExpectedOrigin); err != nil {
			return err
		}
	}
	if IsInputAction(p.Action) {
		return ValidateInputRequest(p)
	}
	switch p.Action {
	case "assert", "wait_for":
		if !validCondition(p.Condition) && (p.Action != "wait_for" || (p.Condition != "ready" && p.Condition != "network_idle" && p.Condition != "stable")) {
			return unsupportedConditionError(p)
		}
		if p.Condition == "url" || p.Condition == "title" || p.Condition == "ready" || p.Condition == "network_idle" || p.Condition == "stable" {
			return nil
		}
		fallthrough
	case "find", "semantic_click", "semantic_type", "set_field", "read_field", "select_option", "submit":
		if p.Selector == "" && p.Name == "" && p.Label == "" && p.Role == "" {
			return fmt.Errorf("semantic target is required")
		}
		if p.Action == "select_option" && p.Value == "" && p.Text == "" {
			return fmt.Errorf("select_option requires value naming the option")
		}
	case "fill_form":
		if len(p.Fields) == 0 || len(p.Fields) > 40 {
			return fmt.Errorf("fill_form requires 1-40 fields")
		}
	case "collect":
		if p.RowSelector == "" {
			return fmt.Errorf("collect requires row_selector")
		}
	case "upload":
		if p.Selector == "" || len(p.Paths) == 0 {
			return fmt.Errorf("upload requires a selector and paths")
		}
	case "download_start":
		if len(p.Paths) != 1 {
			return fmt.Errorf("download_start requires one directory")
		}
	case "download_wait":
		if len(p.Paths) != 1 || p.NewerThan.IsZero() {
			return fmt.Errorf("download_wait requires one file and newer_than")
		}
	case "tab_select", "tab_close":
		if p.TabID == "" {
			return fmt.Errorf("tab_id is required")
		}
	}
	return nil
}

// unsupportedConditionError names the accepted conditions. Models often send
// an empty condition or a JavaScript expression here; the message sends them
// to the right field or to eval instead of leaving them to guess.
func unsupportedConditionError(p Request) error {
	got := p.Condition
	if got == "" {
		got = "(empty)"
	} else if len(got) > 60 {
		got = got[:60] + "..."
	}
	valid := "visible, hidden, text, value, enabled, url, title, checked, selected, count, text_contains, value_not, not_busy"
	if p.Action == "wait_for" {
		valid += ", ready, network_idle, stable"
	}
	return fmt.Errorf("unsupported condition %q; use one of: %s. To check a JavaScript value such as window.game.won, read it with the eval action", got, valid)
}
