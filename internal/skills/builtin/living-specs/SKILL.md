---
name: living-specs
description: "Maintain durable living specifications with the spec tool (.atlas/specs): goal, testable requirements with acceptance and verification, linked paths, architecture decisions, independent review, digest-bound approval, evidence-gated verification and drift detection, plus plan seeding and traceability."
---

# Living specifications: durable intent

A plan is a per-task work order; a specification is the long-lived statement of
what a capability must do, why it was chosen and which files prove it. Use the
`spec` tool when the user describes a feature, capability or system that should
outlive the current task, when an approved specification already exists, or when
a plan must trace back to requirements.

Specifications live under `.atlas/specs/<id>/spec.json` with a rendered
`spec.md` view and archived `history/` versions. Reviews, approvals and
verification records bind to an exact definition digest. Marking progress does
not break approvals; changing the definition does.

## Workflow

1. **Draft** with `create`: title, one-sentence goal, non-goals, constraints,
   owners, requirements and decisions. Keep requirement IDs stable (R1, R2, ...).
2. **Lint** until zero errors. Every requirement needs observable acceptance
   criteria, at least one real verify command or inspect criterion, and
   project-relative linked paths where the code or tests live. At least one
   requirement is `must`. Decisions need title, choice and rationale.
3. **Review** with `review` (independent critic on the exact digest). Address
   findings with `update` while draft/in_review, then re-lint and re-review.
4. **Approve** with `approve`: requires a passing review of the same digest
   unless the policy mode is turbo. Auto mode only skips the prompt for small,
   low-risk specifications with command-only verification.
5. **Seed a plan** with `seed_plan` and pass the skeleton through the `plan`
   tool. It preserves requirement IDs and item mapping, so `trace` follows each
   requirement into completed items.
6. **Implement** with `implement`, then **verify** with passing evidence for
   every requirement verify/inspect check and contract verify command. Never
   invent evidence: record the exact command and result or what was inspected.
   Verification fingerprints linked files and binds each evidence entry to the
   requirement IDs it proves (optional `requirement_ids` are validated and
   omitted IDs are inferred from the requirement criteria).
7. **Drift**: after verification, any change, addition or removal under a
   linked path surfaces through `drift` and **automatically withholds
   completion**: implementing specs must be planned and verified, verified
   specs with drifted files block until re-verified, and approved specs whose
   linked paths changed this request block until implemented and verified (or
   revised). `trace` shows each requirement's plan items, evidence, test
   commands, changed files, verdict and gaps.
8. **Independent review**: when a spec or plan scopes a turn, the completion
   reviewer must answer a per-requirement checklist in its structured verdict
   (met/missing/partial); missing or partial requirements block completion.

## Changing an approved specification

Never silently widen an approved definition. Call `revise` with the complete
revised document and a reason. The previous version is archived, the next
version starts as draft, approvals and verifications reset, and review/approval
are required again. `supersede` links a replaced specification to its
replacement in both directions; `deprecate` closes one with a reason.

## Read-only discipline

`show`, `list`, `lint`, `trace`, `drift`, `history` and `seed_plan` are safe
read actions. Mutations go through permissions; `approve` asks the user unless
auto/turbo policy skips it. Sub-agents cannot modify project specifications;
they report findings and needed changes to the parent agent.
