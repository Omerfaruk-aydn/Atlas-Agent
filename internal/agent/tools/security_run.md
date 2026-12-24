Execute security work against an in-scope target, or validate/retest/triage
an existing finding. Everything is scope-gated: the target must be in the
workspace scope, `allow_active` must be enabled, active adapters require
`active: true`, and mutations/requests need permission. Secrets are redacted
and evidence is hashed under `.atlas/security/`.

## Actions
- `run` (default): run one adapter or a plan `preset` against `target`.
- `validate`: send a controlled, scope-gated proof request for a finding
  (`run_id` or latest + `finding_id` or `finding_key`) via
  `validation.kind`: `auto` (replays the matched location and evaluates
  native template matchers when available), `request` (explicit method, url,
  headers, cookies, body with `expect_status`, `body_contains`,
  `body_not_contains`, `regex`) or `oob` (expands `{{CallbackURL}}` /
  `{{CallbackHost}}` and confirms when a callback arrives within `wait_ms`).
  A confirmed/refuted verdict updates the finding status and triage record;
  inconclusive records the response without claiming proof.
- `retest`: re-run a previous run's adapter and options (`run_id`, optional
  header/cookie overrides) and compare findings by stable key. Confirmed
  findings that disappeared become `fixed`; fixed findings that reappear are
  reopened.
- `triage`: update a finding's triage (`run_id`/`finding_id`/`finding_key` +
  `triage`: `status` unconfirmed|confirmed|rejected|duplicate|fixed,
  `severity`, `cvss` CVSS 3.1 vector (score/severity derived), `cwe`,
  `impact`, `steps`, `notes`, `poc`, `duplicate_of`).

## Adapters
Built-in (no external binary): `web` (HTTP/TLS baseline: headers, cookies,
CORS, redirects, certificate), `templates` (native Nuclei-style YAML checks;
20 built-ins plus workspace templates in `.atlas/security/templates/`),
`crawl` (bounded same-origin crawl), `ports` (bounded TCP connect scan),
`dns` (records, SPF/DMARC), `browser` (headless Chrome/Edge/Chromium through a
scope-enforcing recording proxy: renders JS apps, records XHR/fetch/form
traffic, forms, links, scripts, console errors, cookies, screenshot artifact;
set `browser_script` to evaluate JavaScript — use `file:<script name>` for a
workspace script — and `wait_ms` for settle time) and `script` (runs a
workspace script from `.atlas/security/scripts` with `script` + optional
`script_args`; Python/Node/PowerShell/Bash).
External: `nuclei`, `nmap`, `ffuf`/`gobuster` (wordlist), `httpx`, `katana`,
`subfinder`, `whatweb`, `nikto`.
Authenticated checks: `headers`/`cookies` apply to `web`, `templates`,
`crawl` and `browser`; stored records redact credentials.
Plans: presets `web`, `recon`, `network`, `content`, `full`; missing external
binaries are skipped unless `strict: true`; completed steps persist on resume.

## Native templates
YAML `http`/`requests` support methods `GET`, `HEAD`, `OPTIONS`, `POST`,
`PUT`, `PATCH`, `DELETE` (`body` on POST/PUT/PATCH/DELETE, max 16 KiB),
`headers`, `redirects`, `cookie-reuse`, and `raw` multi-line HTTP requests.
Matchers: `status`, `word`, `regex`, `size`, `dsl`, `oob` (callback only for
that template's random token), `part` body/header/all/response, `condition`,
`negative`, `case-insensitive`, `matchers-condition`, `stop-at-first-match`.
Extractors (`regex`, `kval`, `json`) store named values into `{{name}}` for
later requests. `payloads` + `attack` (`batteringram`, `pitchfork`,
`clusterbomb`) iterate values; `vars` supplies extra `{{name}}` values.
Variables: `{{BaseURL}}`, `{{RootURL}}`, `{{Hostname}}`, `{{Host}}`,
`{{Port}}`, `{{Scheme}}`, `{{CallbackURL}}`, `{{CallbackHost}}`,
`{{randstr}}`, `{{timestamp}}`. `headless` blocks run bounded browser steps
(`navigate`, `wait`, `script`) and match the rendered DOM plus script output.
Limits: 16 request entries, 64 probes per entry, 64 requests per template,
200 per run.

## Scripts
Scripts receive `ATLAS_TARGET`, `ATLAS_CALLBACK_URL`, `ATLAS_CALLBACK_HOST`,
`ATLAS_PROXY_URL` (scope-enforcing recording proxy, also exported as
`HTTP_PROXY`/`HTTPS_PROXY`), `ATLAS_PROXY_CA`/`ATLAS_CA_BUNDLE` and standard CA
bundle variables so HTTP libraries trust interception. Print JSON
`{"findings":[{title,severity,category,template,matched_at,description,
remediation,cwe,cve,references,tags,evidence_ids}],"evidence":[{id,kind,
summary,excerpt}]}` or newline-delimited objects with `type` `finding`,
`evidence` or `note`. Findings are always stored unconfirmed; traffic and
OOB callbacks are attached as evidence automatically.
