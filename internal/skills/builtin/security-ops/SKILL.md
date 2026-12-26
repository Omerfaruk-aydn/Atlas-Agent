---
name: security-ops
description: "Run scope-gated, evidence-backed security testing and bug bounty work with Atlas native security tools (security_scope, security_run, security_results, security_reference, security_playbook): program scopes, adaptive playbooks, web/templates/crawl/ports/browser/script adapters, MITM traffic, validation, triage, retests and submission reports."
---

# Security operations and bug bounty workflow

Use this skill for authorized dynamic security testing, reconnaissance,
vulnerability validation, triage and bug bounty submissions. Every surface
(CLI, web UI, agent tools, MCP server) uses the same `.atlas/security/` state.
An AI agent is expected to drive the whole loop: authorize scope, run
adapters, operate a headless browser, write workspace scripts, validate
findings, triage them and produce a submission-ready report.

## Guardrails

1. Only test systems the user owns or has explicit written authorization to
   test. If the target or authorization is unclear, stop and ask.
2. Scope is an allow-list plus exclusions (`.atlas/security/scope.json`).
   Configure it with `security_scope` or `atlas security scope`; record the
   authorization in `note`. Exclusions override wildcards, so out-of-scope
   assets stay off-limits. Scope changes need user permission.
3. Active requests require `allow_active` on the scope and `active: true` on
   the run. Start with program/recon, keep rate limits conservative and
   respect the program's rules. Never widen scope on your own.
4. Custom `headers`/`cookies` apply only to `web`, `templates`, `crawl` and
   `browser`, and are stored as `[redacted]`. Plans never persist credentials.
   The recording proxy records redacted headers/bodies only.
5. Adapter and script findings start **unconfirmed**. Confirm only with
   independent evidence: `security_run` action `validate` (replay/request/OOB),
   a reviewed browser script result, or source analysis. Retest fixes with
   action `retest`; never claim more than the evidence shows.

## Bug bounty loop

1. **Program setup**: `security_scope` actions:
   - `program_show`, `program_set` (name, platform, handle, url, policy,
     notes, rate_limit);
   - `program_add` (`program.asset` / `program.assets` with target, type
     web|api|mobile|source|network|cloud|other, note);
   - `program_exclude`/`program_unexclude` (out-of-scope assets);
   - `program_import` (JSON/YAML document or plain lines `target[,type[,note]]`
     with `!target` = out of scope) and `program_sync` to copy in-scope assets
     to scope targets and out-of-scope assets to scope exclusions.
   `security_scope` `exclude_add`/`exclude_remove` edits exclusions directly.
2. **Reference and source review**: `security_reference` (search/list/read)
   gives original checks, validation steps and harmless detection probes for
   50 topics. Read relevant source code when the target's code is available.
3. **Discovery**: run the narrowest useful adapter or a plan preset (`web`,
   `recon`, `network`, `content`, `full`) with `security_run`:
   - `web`: HTTP/TLS baseline (headers, cookies, CORS, redirects, certificate).
   - `templates`: native Nuclei-style YAML checks; 20 built-ins plus workspace
     templates under `.atlas/security/templates/`. Supports GET/HEAD/OPTIONS/
     POST/PUT/PATCH/DELETE, bodies (POST/PUT/PATCH/DELETE), `raw` HTTP
     requests, multi-step `extractors` (`regex`, `kval`, `json`) feeding
     `{{name}}` into later requests, `cookie-reuse`, `payloads` + `attack`
     (`batteringram`, `pitchfork`, `clusterbomb`), `vars`, matchers
     (`status`, `word`, `regex`, `size`, `dsl`, `oob`), variables
     `{{BaseURL}}`, `{{RootURL}}`, `{{Hostname}}`, `{{Host}}`, `{{Port}}`,
     `{{Scheme}}`, `{{CallbackURL}}`, `{{CallbackHost}}`, `{{randstr}}`,
     `{{timestamp}}`, and `headless` blocks (`navigate`, `wait`, `script`)
     that match the rendered DOM plus script output.
   - `crawl`: same-origin link/script/form discovery (depth 2, max 40 pages).
   - `ports`: bounded TCP connect scan (default top 31 or `ports` expression).
   - `dns`: addresses, mail, name servers, TXT, SPF/DMARC.
   - `browser`: headless Chrome/Edge/Chromium through the scope-enforcing
     recording proxy. Renders JS apps, records XHR/fetch/form traffic as
     evidence, reports forms/endpoints/console errors/cookie flags, saves a
     screenshot artifact and evaluates `browser_script` in the page (use an
     expression or async IIFE; `file:<script name>` for a workspace script).
     `wait_ms` sets settle delay. Supports authenticated `headers`/`cookies`.
   - `script`: runs a workspace script from `.atlas/security/scripts`
     (`.py`, `.js`, `.mjs`, `.cjs`, `.ps1`, `.sh`; `script` + `script_args`).
     Scripts receive `ATLAS_TARGET`, `ATLAS_CALLBACK_URL`,
     `ATLAS_CALLBACK_HOST`, `ATLAS_PROXY_URL`, `ATLAS_PROXY_CA` and standard
     proxy/CA env vars; HTTP libraries route through the scope-checked proxy.
     Print JSON `{findings,evidence}` or NDJSON objects with `type`
     `finding`/`evidence`/`note`. Traffic, OOB callbacks and stdout become
     evidence; findings start unconfirmed.
   - external adapters when installed: `nuclei`, `nmap`, `ffuf`, `gobuster`,
     `httpx`, `katana`, `whatweb`, `nikto`, passive `subfinder`.
   For authenticated testing, get a session first (browser login flow or
   user-provided token/cookie) and pass `headers`/`cookies` to web, templates,
   crawl or browser. Use `security_scope` action `script_save` to create
   scripts when shell access is not convenient.
4. **MITM traffic**: `atlas security proxy` runs the same recording proxy as a
   local HTTP/HTTPS intercepting proxy (CA at `.atlas/security/ca/atlas-ca.crt`,
   scope-checked on every request/CONNECT, redacted headers/bodies) and saves
   `.atlas/security/traffic/<id>.json`. Inspect with `security_results` action
   `traffic` (`traffic_id`) or `atlas security traffic`.
5. **Validation** (`security_run` action `validate`, needs `finding_id` or
   `finding_key` from `security_results` `findings`):
   - `kind: auto`: replays the matched location and evaluates native template
     matchers when available.
   - `kind: request`: explicit method/url/headers/cookies/body with
     `expect_status`, `body_contains`, `body_not_contains`, `regex`.
   - `kind: oob`: expands `{{CallbackURL}}`/`{{CallbackHost}}` and confirms
     when a callback arrives (`wait_ms`).
   Confirmed/refuted verdicts update the finding and triage record and attach
   hashed validation evidence. Inconclusive is not confirmation.
6. **Triage** (`security_run` action `triage`): status `unconfirmed`,
   `confirmed`, `rejected`, `duplicate`, `fixed`; severity override; CVSS 3.1
   base vector (`cvss`, score and rating derived); `cwe`; `impact`, `steps`,
   `poc`, `notes`, `duplicate_of`. The web UI exposes the same editor.
7. **Retest** (`security_run` action `retest` or `atlas security retest`):
   re-runs the baseline run's adapter/options, compares findings by stable key;
   confirmed findings that disappeared become `fixed`, fixed ones that
   reappear reopen. Header/cookie overrides can supply fresh credentials.
8. **Report**: `security_results` action `report` with format `md`, `json`,
   `sarif`, `html`, `bounty` (Markdown) or `bounty-html`; `bounty` emits a
   submission-ready document with program header, severity/CVSS/CWE, impact,
   steps, PoC, validation history and hashed evidence, omitting rejected,
   duplicate and fixed findings. Use `assets` and `coverage` to plan next
   steps and `diff` to review changes between runs.

9. **Adaptive playbooks** (`security_playbook`): pick what to test with
   `action: select` (`target`, `asset_type`, `phase`, `tags`, `limit`). UCB1
   ranks built-in topic playbooks and workspace custom playbooks from recorded
   outcomes: untried playbooks are explored first, proven ones stay selected
   and repeatedly failing ones fade. Each selection returns checks, validation
   steps, probes and suggested adapters. After applying one, record the result
   with `action: feedback` (`id`, `result`: `confirmed`, `no_finding`,
   `refuted`, `false_positive`) or set `playbook` on `security_run` triage so
   confirming/rejecting the finding records the outcome once automatically.
   `action: evolve` suggests `refine` work for underperforming playbooks and
   `create` playbooks for confirmed CWE classes no playbook covers; store an
   improved playbook with `action: save` (`pb-...` id, `based_on`, `rationale`,
   `checks`, `validation`, optional `probes`). Built-in ids are reserved;
   saving an existing custom id increments its version. Playbooks are
   guidance, never proof: only evidence-backed validation confirms a finding.

10. **Engagement plan (OPPLAN) and chains**: `security_opplan` shows or
    refreshes phase-ordered objectives (recon → mapping → testing →
    validation → reporting), RoE status/warnings, progress and next actions.
    Objectives linked to playbooks complete when a matching outcome is
    recorded; validation completes when all observations are triaged; mark
    the manual report objective done with the report reference (`action:
    update`). `security_results` action `chains` derives confirmed
    asset → finding → weakness → impact chains, correlations and blast
    radius; action `auditlog` shows the redacted action log. Authorization
    metadata (`authorized_by`, `expires_at`) makes an expired scope refuse
    every request; the workspace kill switch (`.atlas/security/KILL`,
    `ATLAS_SECURITY_KILL_SWITCH`, CLI `atlas security kill-switch on|off`)
    blocks runs, validations and proxied requests immediately.

Notifications (`security_scope` `notify_*`, `oob_show`/`oob_set`) fire on run
and plan completion/failure/partial/cancel; URLs and secrets stay masked.

## Agent tools

- `security_scope`: scope (add/remove/set/clear/exclude_add/exclude_remove),
  program (`program_show/set/add/remove/exclude/unexclude/import/sync`),
  scripts (`scripts`, `script_save`, `script_remove`), notifications and OOB.
  Mutations ask the user.
- `security_run`: `run` (adapter or preset), `validate`, `retest`, `triage`.
  Validates scope/options/tool availability before the permission prompt.
- `security_results`: read-only `list`, `findings` (keys + triage overlay),
  `diff`, `report`, `assets`, `coverage`, `templates`, `plans`, `plan`,
  `notifications`, `triage`, `program`, `traffic`, `scripts`.
- `security_reference`: search/list/read the 50-topic reference with probes.
- `security_playbook`: `list`, `show`, `select`, `feedback`, `save`, `evolve`,
  `generate`, `candidates`, `promote`, `reject`, `rollback` for adaptive
  security playbooks backed by `.atlas/security/playbooks/`. Generated
  candidates pass deterministic evaluation (schema, safety lint, novelty,
  suggestion alignment) before promotion; versions are archived for
  rollback. Mutating actions ask the user.
- `security_opplan`: `show`, `refresh`, `build`, `update` for the engagement
  plan (`.atlas/security/opplan.json`); build/update ask the user.

## Operator CLI reference

- `atlas security program show|set|add|remove|exclude|unexclude|import|sync`
- `atlas security scope --add ... --allow-active --note "..."` (profile sync with `atlas security program sync`)
- `atlas security run web|templates|crawl|ports|dns|browser|script <target> --active [--header ...] [--cookie ...]`
- `atlas security run browser <url> --active --browser-script "document.title" --wait-ms 2000 --cookie "session=..."`
- `atlas security script set probe.js --file probe.js` / `script list` / `script show` / `script remove`
- `atlas security run script <target> --active --script probe.js --script-arg arg1`
- `atlas security run templates <target> --active --template ./my.yaml --var token=...`
- `atlas security proxy --listen 127.0.0.1:8080 --duration 10m` / `atlas security traffic list|show|remove`
- `atlas security validate <key> [--kind auto|request|oob] [--url ... --contains ... --regex ... --expect-status 200 --oob --wait-ms 1500]`
- `atlas security triage list|show <key>|set <key> [--status ... --cvss ... --impact ... --steps ... --poc ... --notes ...]`
- `atlas security retest [run-id] [--header ... --cookie ...]`
- `atlas security report [run-id] --format bounty|bounty-html|pdf|html|md|json|sarif --output out`
- `atlas security batch <preset> <target> --active` / `atlas security plan ...`
- `atlas security notify add|list|test|enable|disable|remove` / `atlas security oob set|show`
- `atlas security mcp --root <workspace>` (MCP tool `security_bounty` covers program/scripts/triage/validate/retest/traffic)
- `atlas security kb search ssrf` / `kb show xss`
- `atlas security playbook list|show <id>|select [--target ... --asset-type ... --phase ... --tag ...]|feedback <id> --result ...|evolve|save <file.json>|candidates|promote <id>|reject <id>|rollback <id> --version N|benchmark`
- `atlas security opplan show|build [--goal ...]|update <objective-id> --status ... --evidence ...` / `atlas security chains`
- `atlas security audit-log [--limit N]` / `atlas security kill-switch on|off|status`

The `security-audit` skill remains the deep defensive source audit with proof
tests; use `security-ops` for dynamic testing, validation and bug bounty
workflow.
