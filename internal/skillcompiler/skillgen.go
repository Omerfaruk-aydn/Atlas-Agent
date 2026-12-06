package skillcompiler

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
)

// SkillNameForWorkflow converts a workflow ID into a valid Agent Skills name
// matching ^[a-z0-9]+(-[a-z0-9]+)*$.
func SkillNameForWorkflow(workflowID string) string {
	s := strings.ToLower(strings.TrimSpace(workflowID))
	s = strings.ReplaceAll(s, "_", "-")
	s = reNonIdent.ReplaceAllString(s, "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if len(s) > skills.MaxNameLength {
		s = strings.TrimRight(s[:skills.MaxNameLength], "-")
	}
	if s == "" {
		return "compiled-workflow"
	}
	return s
}

// GenerateSkill renders and saves a discoverable SKILL.md under skillsDir
// using internal/skills authoring so the agent can discover and invoke the
// compiled workflow by name with parameters.
func GenerateSkill(skillsDir string, wf CompiledWorkflow) (string, error) {
	skillName := SkillNameForWorkflow(wf.ID)
	desc := strings.TrimSpace(wf.Description)
	if desc == "" {
		desc = fmt.Sprintf("Replay compiled %s workflow %s deterministically with zero LLM tokens.", wf.Source, wf.ID)
	}
	if len(desc) > skills.MaxDescriptionLength {
		desc = desc[:skills.MaxDescriptionLength]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", wf.Name)
	fmt.Fprintf(&b, "%s\n\n", desc)

	b.WriteString("## How to run\n\n")
	b.WriteString("Invoke the `skill_recorder` tool with `action: \"replay\"` to run this workflow deterministically without spending LLM tokens:\n\n")
	b.WriteString("```json\n{\n")
	fmt.Fprintf(&b, "  \"action\": \"replay\",\n  \"workflow_id\": %q", wf.ID)
	if len(wf.Parameters) > 0 {
		b.WriteString(",\n  \"params\": {\n")
		for i, p := range wf.Parameters {
			comma := ","
			if i == len(wf.Parameters)-1 {
				comma = ""
			}
			sample := "\"<value>\""
			if len(p.Default) > 0 {
				sample = string(p.Default)
			}
			fmt.Fprintf(&b, "    %q: %s%s\n", p.Name, sample, comma)
		}
		b.WriteString("  }\n")
	} else {
		b.WriteString("\n")
	}
	b.WriteString("}\n```\n\n")

	if len(wf.Parameters) > 0 {
		b.WriteString("## Parameters\n\n")
		for _, p := range wf.Parameters {
			req := "optional"
			if p.Required {
				req = "required"
			}
			line := fmt.Sprintf("- `%s` (`%s`, %s)", p.Name, p.Type, req)
			if len(p.Default) > 0 {
				line += fmt.Sprintf(" — default: `%s`", string(p.Default))
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}

	if len(wf.VaultRefs) > 0 {
		b.WriteString("## Vault credentials\n\n")
		b.WriteString("Secrets are never stored in this skill or its workflow JSON. Ensure these Atlas vault references exist before replay:\n\n")
		for _, vr := range wf.VaultRefs {
			fmt.Fprintf(&b, "- `%s` (credential ID: `%s`, field: %s)\n", vr.Reference, vr.CredentialID, vr.FieldHint)
		}
		b.WriteString("\n")
	}

	b.WriteString("## Compiled steps\n\n")
	for i, st := range wf.Steps {
		fmt.Fprintf(&b, "%d. **%s** (`%s`): %s\n", i+1, st.ID, st.Action, st.Intent)
	}

	b.WriteString("\n## Self-healing drift recovery\n\n")
	b.WriteString("If a selector or assertion fails due to UI drift, `skill_recorder` automatically hands only the failed step to the repair agent with the recorded intent, screenshot, and DOM excerpt, then bumps the workflow version and persists the diff so subsequent runs are deterministic again.\n")

	skill := &skills.Skill{
		Name:          skillName,
		Description:   desc,
		UserInvocable: true,
		Metadata: map[string]string{
			"compiled_workflow_id": wf.ID,
			"workflow_version":     strconv.Itoa(wf.Version),
			"source_kind":          string(wf.Source),
			"zero_llm_replay":      "true",
		},
		Instructions: b.String(),
	}

	return skills.Save(skillsDir, skill)
}
