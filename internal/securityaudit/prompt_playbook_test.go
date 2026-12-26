package securityaudit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAuditPromptIncludesBoundedPlaybookGuidance(t *testing.T) {
	t.Parallel()
	model := ThreatModel{Languages: map[string]int{"go": 1}, Files: 1}
	candidates := []Finding{{File: "a.go", Line: 1, Title: "lead", CWE: "CWE-89"}}

	plain := AuditPrompt(model, candidates, "manifest.json")
	require.NotContains(t, plain, "Selected review playbooks")

	hints := []string{strings.Repeat("check sql injection ", 200)}
	for i := 0; i < maxPromptPlaybooks+4; i++ {
		hints = append(hints, "pb-extra-"+strings.Repeat("x", 50))
	}
	prompt := AuditPrompt(model, candidates, "manifest.json", hints...)
	require.Contains(t, prompt, "Selected review playbooks")
	require.Contains(t, prompt, "guidance, not evidence")
	section := prompt[strings.Index(prompt, "Selected review playbooks"):]
	require.LessOrEqual(t, len(section), maxPromptPlaybookBytes+400, "playbook hints are bounded")
	require.LessOrEqual(t, strings.Count(section, "\n- "), maxPromptPlaybooks)
}
