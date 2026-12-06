package supplychain

import (
	"fmt"
	"strings"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/skills"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/subagents"
)

// SkillGate returns a gate for skills.SetLoadGate. It reads the whole skill
// directory, compares it with the ledger and scans it, and holds the skill
// back if it changed since it was pinned, needs approval, or carries
// unacknowledged high-severity findings.
func (s *Shield) SkillGate() skills.LoadGate {
	return func(sk *skills.Skill) error {
		if sk.Builtin || sk.Path == "" {
			return nil
		}
		tree, err := ReadSkillTree(sk.Name, sk.Path)
		if err != nil {
			if !s.Settings().Enabled {
				return nil
			}
			return fmt.Errorf("supply-chain shield cannot read the skill: %w", err)
		}
		st := s.CheckSkill(tree, sk.Path)
		return gateError(st)
	}
}

// ModeGate returns a gate for subagents.SetLoadGate, with the same rules as
// SkillGate for a single mode file.
func (s *Shield) ModeGate() subagents.LoadGate {
	return func(sub *subagents.Subagent) error {
		if sub.Builtin || sub.Path == "" {
			return nil
		}
		tree, err := ReadModeFile(sub.Name, sub.Path)
		if err != nil {
			if !s.Settings().Enabled {
				return nil
			}
			return fmt.Errorf("supply-chain shield cannot read the mode file: %w", err)
		}
		st := s.CheckMode(tree, sub.Path)
		return gateError(st)
	}
}

func gateError(st ItemState) error {
	if !st.Blocked {
		return nil
	}
	return fmt.Errorf("blocked by the supply-chain shield (%s): %s. Review it with the supply_chain tool (diff, then approve)",
		st.Status, strings.Join(st.Reasons, "; "))
}
