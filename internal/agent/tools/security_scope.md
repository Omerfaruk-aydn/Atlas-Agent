Show or update the workspace's authorized security-testing boundary
(`.atlas/security/scope.json`). Scope actions: `show` (default), `add`,
`remove`, `set`, `clear`, `exclude_add`, `exclude_remove`. Targets may be
hosts, domains, wildcards (`*.example.com`), IPs, CIDRs or URLs; a plain
domain covers its subdomains, `:port` restricts matching. Exclusions
(`excludes`, or `targets` with exclude_* actions) override inclusions, so a
bug bounty program's out-of-scope assets stay off-limits even when a
wildcard covers them. `allow_active: true` separately authorizes active
requests. Mutation actions need permission. Only configure targets you own or
may test in writing, and record the authorization in `note`.

Bug bounty program workflow (no separate tool):
- `program_show` shows the engagement profile (`.atlas/security/program.json`)
  and whether the workspace scope is in sync with it.
- `program_set` updates `program.name`, `platform`, `handle`, `url`, `policy`,
  `notes`, `rate_limit`; set `program.sync: true` to also apply the scope.
- `program_add` adds in-scope assets via `program.asset` or `program.assets`
  (`target`, `type`: web|api|mobile|source|network|cloud|other, `note`) or
  plain `targets` (web).
- `program_remove` removes `targets`; `program_exclude` adds out-of-scope
  targets (`targets` or `program.out_of_scope`); `program_unexclude` removes
  them.
- `program_import` parses `program.import_content` or a workspace-relative
  `program.import_file`: JSON/YAML (`in_scope`, `out_of_scope`, `targets`,
  metadata) or plain lines `target[,type[,note]]` with `!target` for
  out-of-scope. `program.sync: true` applies it to the scope.
- `program_sync` copies in-scope assets to `targets` and out-of-scope assets
  to `exclude` while keeping `allow_active`, timeout and note.

Workspace scripts for the native `script` adapter live in
`.atlas/security/scripts/` (`.py`, `.js`, `.mjs`, `.cjs`, `.ps1`, `.sh`;
max 128 KiB, max 100 files):
- `scripts` lists scripts; `script_save` writes `script.name` +
  `script.content`; `script_remove` deletes `script.name`. Mutations need
  permission. Run a script with `security_run` adapter `script`, `script:
  <name>`, optional `script_args`.

Outbound integrations and OOB callbacks:
- `notifications`: list targets (webhook URLs and secrets are masked) and OOB
  settings.
- `notify_add`: add/replace a target via `notification` (`id`, `kind`:
  webhook|slack|discord, `url`, optional `events`, `min_severity`, `secret`,
  `note`, `disabled`).
- `notify_remove`, `notify_enable`, `notify_disable`, `notify_test` with
  `notification.id`.
- `oob_show`; `oob_set` with `oob` (`listen`, `public_base`, `wait_ms`) for
  the callback listener used by native templates, scripts and validation.
Notification URLs and signing secrets are stored only in
`.atlas/security/integrations.json` and always masked in tool output.
