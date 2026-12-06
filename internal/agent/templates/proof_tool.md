Build, inspect, and verify a signed, machine-verifiable proof certificate (`.atlas-proof.json`) bound to the exact git working tree.

## When to use

- After finishing a code change and running tests, to produce a signed evidence certificate linking requirements, tests, exported API diff, credential scan, security audit, invariant forge, and mutation results to the exact git tree SHA.
- Before opening or updating a pull request, to generate a markdown summary card (`action: "show"`, `format: "markdown"`) for the PR description.
- To independently verify an existing `.atlas-proof.json` against the current repository state (`action: "verify"`), optionally re-running recorded test commands.

## Actions

- `build`: Records the exact working tree SHA and changed-file blob SHAs against `base` (default `HEAD`), runs any requested or work-plan test commands, derives API diff and secret scan claims from git objects, attaches available security audit and invariant forge reports, signs the canonical JSON with the user's ed25519 key (generated on first use with mode `0600`), and writes `.atlas-proof.json`. The certificate file is never auto-committed.
- `show`: Loads an existing certificate and formats it as `text` (default), `markdown` (PR summary card), or `json`.
- `verify`: Offline verification of signature/digest, tree binding, changed-file blobs, derived claims, and artifact digests. With `rerun: true`, re-executes recorded commands on the bound tree (requires a trusted key via `trusted`, or `rerun_untrusted: true`).

## Parameters

- `action` (required): `"build"`, `"show"`, or `"verify"`.
- `path` (optional): Certificate path relative to repo root or absolute (default `.atlas-proof.json`).
- `base` (optional, `build`): Git revision to compare against (default `HEAD`).
- `no_merge_base` (optional, `build`): Compare against `base` directly instead of `merge-base(base, HEAD)`.
- `commands` (optional, `build`): Test commands to execute and record as reproducible command evidence.
- `trace` (optional, `build`): Requirement trace entries `{id, description, files, tests}`.
- `unsigned` (optional, `build`): Emit an unsigned certificate (`algorithm: "none"`) instead of signing.
- `mutation` (optional, `build`): Run changed-line mutation testing (opt-in).
- `mutation_command`, `mutation_max` (optional, `build`): Override mutation test command or mutant cap.
- `invariants`, `security_report` (optional, `build`): Explicit run ID / report path, or `"none"` to skip.
- `skip_api_diff`, `skip_secret_scan` (optional, `build`): Disable derived claims.
- `format` (optional, `show`): `"text"`, `"markdown"`, or `"json"`.
- `trusted` (optional, `verify`): Trusted ed25519 key fingerprints (`sha256:<hex>`).
- `allow_unsigned` (optional, `verify`): Accept unsigned certificates.
- `rerun`, `rerun_untrusted` (optional, `verify`): Re-execute recorded commands.
- `strict` (optional, `verify`): Treat recorded `warn` claims as failures.
- `timeout_seconds` (optional, `build`/`verify`): Per-command timeout in seconds (default 600).
