package modelrouter

import (
	"strings"
)

// PhaseSignal is the deterministic evidence used to infer the current phase.
type PhaseSignal struct {
	// Prompt is the user's request for the turn.
	Prompt string
	// Steps are the completed steps of the turn, oldest first.
	Steps []Step
}

var (
	phaseImplementationTools = map[string]bool{
		"edit": true, "write": true, "multiedit": true, "replace_symbol": true,
		"rename_symbol": true, "apply_patch": true, "create_file": true,
		"delete_file": true, "notebook_edit": true, "undo_feature": true,
	}
	phaseVerificationTools = map[string]bool{
		"bash": true, "job_output": true, "verify": true, "test_run": true,
		"lint_run": true, "mutation_run": true, "api_probe": true,
	}
	phasePlanningTools = map[string]bool{
		"plan": true, "spec": true, "todos": true, "enter_plan_mode": true,
		"exit_plan_mode": true, "workflow": true,
	}
	phaseReviewTools = map[string]bool{
		"review": true, "code_review": true, "submit_review": true,
	}
	phaseExplorationTools = map[string]bool{
		"view": true, "grep": true, "glob": true, "ls": true, "read": true,
		"code_query": true, "project_map": true, "code_map": true,
		"lsp_diagnostics": true, "lsp_references": true, "lsp_definition": true,
		"lsp_symbols": true, "semantic_code_search": true, "doc_index": true,
		"fetch": true, "web_fetch": true, "web_search": true, "agentic_fetch": true,
		"tool_search": true, "git_diff": true, "git_status": true, "git_log": true,
		"import_graph": true, "project_model": true, "sourcegraph": true,
	}
)

// ClassifyPhase infers the current work phase from the latest completed tool
// calls, falling back to the prompt wording on the first step of a turn.
func ClassifyPhase(sig PhaseSignal) Phase {
	if n := len(sig.Steps); n > 0 {
		calls := sig.Steps[n-1].Calls
		if len(calls) > 0 {
			hasImpl, hasVerify, hasReview, hasPlan, hasExplore := false, false, false, false, false
			for _, call := range calls {
				name := strings.ToLower(strings.TrimSpace(call.Name))
				switch {
				case phaseImplementationTools[name]:
					hasImpl = true
				case phaseVerificationTools[name]:
					hasVerify = true
				case phaseReviewTools[name]:
					hasReview = true
				case phasePlanningTools[name]:
					hasPlan = true
				case phaseExplorationTools[name]:
					hasExplore = true
				}
			}
			switch {
			case hasImpl:
				return PhaseImplementation
			case hasVerify:
				return PhaseVerification
			case hasReview:
				return PhaseReview
			case hasPlan:
				return PhasePlanning
			case hasExplore:
				return PhaseExploration
			}
		}
	}
	return classifyPhasePrompt(sig.Prompt)
}

var (
	phaseReviewWords  = wordRe(`review\pL*|audit\pL*|critique\pL*|inspect the (changes|diff)|incele\pL*|denet\pL*|ele[Ys]tir\pL*`)
	phasePlanWords    = wordRe(`plan\pL*|architect\pL*|design\pL*|outline|break ?down|proposal|tasar[i]m\pL*|mimari\pL*|planla\pL*|taslak`)
	phaseVerifyWords  = wordRe(`tests?|verify|validate|check|lint|build|compile|typecheck|test\pL*|do[Ys]rula\pL*|kontrol|derle|s[i]na`)
	phaseImplWords    = wordRe(`implement\pL*|fix\pL*|refactor\pL*|change\pL*|update\pL*|edit\pL*|add\pL*|remove\pL*|create\pL*|write\pL*|uygula\pL*|d[Ou]zelt\pL*|ekle\pL*|kald[i]r\pL*|de[g]i[Ys]tir\pL*|olu[Ys]tur\pL*`)
	phaseExploreWords = wordRe(`explore\pL*|investigat\pL*|find\pL*|search\pL*|where|explain|show|list|read\pL*|ara[Ys]t[i]r\pL*|bul\pL*|ke[Ys]fet\pL*|g[o]ster\pL*|a[c][i]kla\pL*|oku\pL*`)
)

func classifyPhasePrompt(prompt string) Phase {
	p := strings.TrimSpace(prompt)
	if p == "" {
		return PhasePlanning
	}
	switch {
	case phaseReviewWords.MatchString(p):
		return PhaseReview
	case phasePlanWords.MatchString(p):
		return PhasePlanning
	case phaseVerifyWords.MatchString(p):
		return PhaseVerification
	case phaseImplWords.MatchString(p):
		return PhaseImplementation
	case phaseExploreWords.MatchString(p):
		return PhaseExploration
	default:
		return PhasePlanning
	}
}

// HasFailureSignal reports whether the latest step carried a failed tool
// call or failing test/build output, which makes a phase switch urgent.
func HasFailureSignal(sig PhaseSignal) bool {
	if len(sig.Steps) == 0 {
		return false
	}
	last := sig.Steps[len(sig.Steps)-1]
	for _, call := range last.Calls {
		if call.Failed || failureOutput.MatchString(call.Output) {
			return true
		}
	}
	return false
}
