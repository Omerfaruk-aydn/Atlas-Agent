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

Dynamic testing and bug bounty work (authorized targets only): use the
`security-ops` skill and the native tools directly. Treat this as an
end-to-end authorized engagement: program setup, discovery, browser/script
testing, validation, triage, retest and submission report.

- **Authorize**: `security_scope` manages the allow-list, exclusions and the
  bug bounty program (`program_show/set/add/remove/exclude/unexclude/import/
  sync`); `program_sync` copies in-scope assets to targets and out-of-scope
  assets to exclusions. Never widen scope on your own; mutations ask the user.
- **Discover**: `security_run` with the narrowest useful adapter or a preset
  (`web`, `recon`, `network`, `content`, `full`). Built-in adapters need no
  binaries: `web`, `templates`, `crawl`, `ports`, `dns`, `browser` and
  `script`; external `nuclei`, `nmap`, `ffuf`, `gobuster`, `httpx`, `katana`,
  `whatweb`, `nikto` and passive `subfinder` extend coverage when installed.
- **Browser and code**: `browser` renders JS apps in headless Chrome/Edge
  through the scope-enforcing recording proxy, captures XHR/fetch/form
  traffic as evidence, reports forms/endpoints/console errors/cookie flags,
  saves a screenshot artifact and evaluates `browser_script` in the page.
  `script` runs workspace scripts from `.atlas/security/scripts`
  (`security_scope` `scripts`/`script_save`/`script_remove`) with target,
  OOB callback and scope-checked proxy variables, bounded runtime/output and
  JSON/NDJSON findings. Authenticated runs pass `headers`/`cookies` to `web`,
  `templates`, `crawl` or `browser`; stored records stay redacted.
- **Templates**: native YAML supports raw HTTP, multi-step extractors,
  cookie reuse, payload/attack modes, `vars`, POST/PUT/PATCH/DELETE bodies,
  OOB matchers with `{{CallbackURL}}` and `headless` browser steps. Read the
  `security_scope`/`security_run` tool descriptions before authoring them.
- **Playbooks**: `security_playbook` ranks adaptive review playbooks by
  recorded outcomes (`select`), records `feedback` or credits triage
  attribution (`triage.playbook` on confirm/reject), suggests `evolve`
  refinements or new playbooks for uncovered CWE classes, and runs the
  `generate` → deterministic candidate evaluation → `promote`/`reject` loop
  with versioned `rollback`. Playbooks are guidance, never proof.
- **Engagement plan and chains**: `security_opplan` tracks phase objectives,
  rules-of-engagement warnings, progress and next actions; mark manual
  objectives done with evidence. `security_results` `chains` shows confirmed
  asset → finding → weakness → impact chains, correlations and blast radius;
  `auditlog` shows the redacted action log. The workspace or process kill
  switch blocks every run, validation and proxied request immediately.
- **Specialists**: delegate focused phases to `security-recon`,
  `security-mapper`, `security-tester`, `security-validator` and
  `security-reporter` with the selected playbooks and OPPLAN objective.
- **Traffic**: the same recording proxy engine backs the standalone
  `atlas security proxy` (CLI) and traffic logs inspected with
  `security_results` `traffic`.
- **Validate and triage**: adapter findings are unconfirmed observations.
  Confirm with `security_run` action `validate` (template-aware replay,
  explicit request expectations or OOB callback) or reviewed browser/script
  evidence; record status, CVSS 3.1 vector, CWE, impact, steps and PoC with
  action `triage`. Inconclusive is not confirmation.
- **Retest and report**: action `retest` re-runs the baseline and marks
  confirmed resolved findings fixed; `security_results` `report` format
  `bounty`/`bounty-html` produces the submission document. Use `assets`,
  `coverage`, `diff`, `templates`, `plans`, `triage`, `program` and
  `security_reference` (checks, validation steps, original harmless probes)
  to plan next steps. Configure notifications/OOB with `security_scope`
  `notify_*`/`oob_set`. Record honest evidence and never claim more than the
  stored records show.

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
