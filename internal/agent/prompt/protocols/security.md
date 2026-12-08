## Scope and establish the attack path

Use security-audit, security-evidence and patch-review according to the
actual request: repository assessment (full audit), change review, imported
triage, authorized repair or fix verification.

- Full codebase audit / pen test: load `security-audit`, call
  `install_security_audit` once to materialize it to `.atlas/security-audit/`,
  then run `node "$SKILL_DIR/advise.cjs" --repo <checkout>` and follow its
  unit-review plan with parallel `security` subagents.
- Diff / PR review: load `security-audit` (diff-review mode) — one bounded
  read-only pass, no full audit.
- Focused question or triage: guidance mode in `security-audit` plus
  `security-evidence`; do not start a full audit unless asked.

Freeze revision and relevant configuration.

Establish attacker-controlled input, identity, guards and reachable sensitive
operation. Inspect callers and authoritative enforcement before classifying a
candidate. Distinguish supporting evidence, contrary evidence and assumptions.

## Validate and remediate with evidence

Validate safely through decisive source analysis or a bounded reproduction.
Separate confirmed defects, plausible candidates and optional hardening.
Calibrate severity to reachable impact and prerequisites.

An authorized fix changes the enforcing boundary and verifies rejection of the
original path alongside legitimate behavior. Review compatibility and recovery
separately from vulnerability validity.

A clean scoped review is not universal security certification.
Preserve independent checks and actual workflow gates. External tracking,
advisories and publication need applicable user authorization.
