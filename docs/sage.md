# Sage

Sage is Atlas's deep-expertise thinking layer. It is off by default. When it
is on, every turn:

1. **Selects expert personas automatically** from the request text, file hints
   and the parent session's active set. Several personas can be active at
   once (for example _design + frontend + security_ for an auth-gated settings
   screen).
2. **Injects the personas' playbooks and a reasoning protocol** into the
   request: frame the real problem, gather ground truth, weigh alternatives,
   attack the solution, verify with evidence, and close with a decision record.
3. **Applies quality gates**: each persona lists the proof required before work
   counts as done (tests, visual checks, threat model, query plans, ...).
4. **Raises reasoning effort** to the model's highest supported level where the
   provider exposes reasoning levels or a thinking toggle.
5. **Propagates to delegated work**: sub-agents and swarm workers inherit the
   session's Sage personas and protocol.

## Turning it on

- **Terminal UI**: `/sage on`, `/sage off`, `/sage status`, `/sage list`,
  `/sage pin design,security`, `/sage reset`. Also in the command palette
  (`Ctrl+P` → Sage) and the status bar shows a `Sage` badge while it is on.
- **Desktop app and web UI**: Settings → Sage. Toggle the mode, tune evidence
  gates / decision record / reasoning boost, pin or disable personas, and create
  or edit custom personas.
- **Agent**: the `sage_control` tool lets the agent turn Sage on for the current
  session when work is genuinely hard (without changing the saved default), pin
  a missed domain, or turn it off.

## Personas

Built-in personas ship with binary playbooks:

| Name | Expertise |
|---|---|
| `design` | Award-winning product designer (UI/UX, visual systems, motion, accessibility) |
| `frontend` | Principal frontend engineer |
| `backend` | Principal backend and distributed systems engineer |
| `database` | Database architect and performance engineer |
| `security` | Offensive-minded security engineer |
| `devops` | Platform and reliability engineer |
| `data-ml` | Senior data and ML engineer |
| `mobile` | Principal mobile engineer |
| `product` | Product strategist and UX writer |
| `qa` | Test architect and adversarial QA engineer |
| `architecture` | Principal software architect |
| `general` | General principal software engineer (fallback) |

### Custom personas

Personas are Markdown files with YAML frontmatter:

- Project scope: `.atlas/sage/<name>.md`
- User scope: `~/.config/atlas/sage/<name>.md`

A project persona shadows a user persona, and either shadows a built-in of the
same name. The settings pages can create and edit them directly.

```markdown
---
name: accessibility
title: Accessibility specialist
summary: Audits WCAG compliance and assistive technology behavior.
triggers: [accessibility, wcag, aria, erişilebilirlik]
globs: ["*.tsx", "**/a11y/**"]
evidence:
  - Keyboard and screen reader checks recorded
---

Think like an accessibility auditor...

## How you work

Check focus order, names, contrast and assistive-technology behavior.
```

## Configuration (`atlas.json`)

```json
{
  "sage": {
    "enabled": false,
    "evidence_gates": true,
    "decision_record": true,
    "reasoning_boost": true,
    "disabled_personas": ["mobile"],
    "pinned_personas": ["security"]
  }
}
```

`evidence_gates`, `decision_record` and `reasoning_boost` default to on when
Sage is enabled. Leave them unset for the defaults or set them to `false` to
turn them off.
