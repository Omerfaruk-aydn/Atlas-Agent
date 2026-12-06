# Proof-Carrying PR (`.atlas-proof.json`)

Every change Atlas finishes — or every pull request you open — can carry a
signed, machine-verifiable evidence certificate (`.atlas-proof.json`) bound to
the exact git working tree. Reviewers and CI can independently re-check the
certificate in seconds without contacting any external service.

## What a Certificate Proves

A certificate binds a set of evidence-backed claims to one exact repository
state:

- **Subject (git tree binding):**
  - `tree`: exact git tree SHA of the working tree (tracked and untracked
    files, excluding `.atlas` and the certificate file itself), computed using
    a temporary copy of the git index without touching your index or files.
  - `base`: base commit SHA (default `HEAD`, or `merge-base(base, HEAD)` when
    `--base` is given).
  - `files`: every changed path between `base` and `tree`, with `status`,
    `blob`, `base_blob`, and `mode`.
- **Claims:**
  - `test`: reproducible shell commands with exit code, duration, SHA-256
    output digest, and redacted output tail (credentials scrubbed).
  - `requirement`: requirement-to-file/test trace (merged from `.atlas` work
    plan features, explicit `trace` entries, and session red-to-green records).
  - `acceptance`: work plan contract checks and session outcome report.
  - `api_diff`: exported Go API surface diff (`go-api-surface/1`), recomputed
    directly from git objects during verification.
  - `secret_scan`: credential scan of changed blobs (`secret-scan/1`),
    recomputed directly from git objects during verification.
  - `security_audit`: digest-bound summary of `.atlas/security/report.json`
    when present.
  - `invariants`: digest-bound summary of the newest matching
    `.atlas/invariants/<id>/report.json` from Invariant Forge (read-only).
  - `mutation`: opt-in changed-line mutation test results
    (`changed-line-mutation/1`), reproducible with `--rerun`.

## Certificate Schema (v1)

```json
{
  "schema": "atlas-proof",
  "version": 1,
  "created_at": "2026-06-01T10:30:00Z",
  "generator": { "name": "atlas-agent", "version": "1.x" },
  "subject": {
    "tree": "<git-tree-sha>",
    "base": "<base-commit-sha>",
    "base_ref": "main",
    "object_format": "sha1",
    "exclude": [".atlas", ".atlas-proof.json"],
    "files": [
      { "path": "calc.go", "status": "modified", "blob": "...", "base_blob": "...", "mode": "100644" }
    ]
  },
  "claims": [ ... ],
  "summary": { "claims": 4, "pass": 4, "warn": 0, "fail": 0 },
  "signature": {
    "algorithm": "ed25519",
    "digest": "sha256:<canonical-json-sha256>",
    "public_key": "<base64-ed25519-pub>",
    "key_fingerprint": "sha256:<pub-sha256>",
    "value": "<base64-ed25519-sig>"
  }
}
```

## Signing and Keys

- Certificates are canonicalized using RFC 8785 (UTF-16 key order, minimal
  escaping, integers only) and hashed with SHA-256 after removing the
  top-level `signature` member.
- Signatures use `ed25519` over `"atlas-proof-v1\x00" + digest`.
- Keys are stored in `<atlas-global-config-dir>/proof/`:
  - `signing_ed25519.pem` (created on first use with mode `0600` in a `0700`
    directory).
  - `signing_ed25519.pub.pem` (mode `0644`).
- Run `atlas-agent proof key --init` to generate a key and print its
  fingerprint for CI pinning (`--trust`).
- Unsigned mode (`--unsigned`) sets `signature.algorithm: "none"` and still
  records the canonical SHA-256 `digest` to catch accidental edits, while
  clearly marking the certificate as unsigned.

## CLI Usage

```bash
# Build a signed certificate against main, recording test commands
atlas-agent proof build --base main --cmd "go test -p 1 -count=1 ./..."

# Show a human-readable summary or a PR markdown card
atlas-agent proof show
atlas-agent proof show --markdown

# Verify offline (checks signature, git tree binding, blobs, derived claims, artifacts)
atlas-agent proof verify

# Verify in CI with a pinned signing key fingerprint
atlas-agent proof verify --trust sha256:<fingerprint>

# Re-run recorded test and mutation commands on the bound tree
atlas-agent proof verify --trust sha256:<fingerprint> --rerun

# Inspect or initialize your local signing key
atlas-agent proof key --init --pem
```

### CI Exit Codes (`atlas-agent proof verify`)

| Exit code | Meaning |
| --- | --- |
| `0` | `PASS`: valid signature, tree bound, all claims pass. |
| `1` | `FAIL`: one or more claims failed (or a non-signature integrity problem). |
| `2` | `STALE`: files or referenced artifacts changed after certifying. |
| `3` | `INVALID SIGNATURE`: tampered certificate, invalid signature, unsigned certificate without `--allow-unsigned`, or untrusted key when `--trust` is set. |
| `4` | `USAGE / ERROR`: missing or unreadable certificate, invalid flags, not a git repository, or missing base commit. |

## GitHub Actions Example

```yaml
name: Verify Proof Certificate

on:
  pull_request:

jobs:
  proof-verify:
    runs-on: ubuntu-latest
    steps:
      - name: Checkout full history
        uses: actions/checkout@v4
        with:
          fetch-depth: 0

      - name: Verify .atlas-proof.json
        env:
          ATLAS_PROOF_TRUSTED_KEY: ${{ vars.ATLAS_PROOF_TRUSTED_KEY }}
        run: |
          atlas-agent proof verify .atlas-proof.json \
            --trust "$ATLAS_PROOF_TRUSTED_KEY" \
            --strict
```

> **Note:** `fetch-depth: 0` is required so the base commit recorded in
> `subject.base` is present in the checkout. Add `--rerun` if you want CI to
> also re-execute the recorded test commands.

## Agent Tool (`proof`)

The coder agent exposes a `proof` tool with three actions:

- `action: "build"` — collects evidence, signs, and writes `.atlas-proof.json`.
- `action: "show"` — renders the certificate as `text`, `markdown` (PR summary
  card), or `json`.
- `action: "verify"` — runs offline verification (or `rerun: true` with
  permission).

## Configuration

Optional `proof` configuration (see `internal/config/proof.go`):

- `auto_build_on_complete` (default `false`): opt-in automatic certificate
  build when a coding task completes.
- `auto_commit` (default `false`): `.atlas-proof.json` is **not**
  auto-committed by default; commit it explicitly if your workflow checks it
  into PR branches, or attach it as a build artifact.
- `sign` (default `true`): sign with the local ed25519 key.
- `key_dir`: override the signing key directory.
- `output` (default `.atlas-proof.json`): certificate path.
- `trusted_keys`: list of `sha256:<hex>` fingerprints trusted during verify.
- `mutation` (default `false`): opt-in changed-line mutation testing.
- `command_timeout_seconds` (default `600`): per-command timeout.

## Safety and Limits

- **Offline:** neither `build` nor `verify` contacts any network service.
- **No silent auto-commit:** `.atlas-proof.json` is written to disk and
  excluded from the certified tree, never auto-committed by default.
- **Safe re-run:** `--rerun` refuses to execute commands from an untrusted or
  unsigned certificate unless the key is pinned with `--trust` or the caller
  explicitly passes `--rerun-untrusted`.
- **Credential redaction:** command `output_tail` strips any line flagged by
  the credential scanner before writing the certificate.
- **Working-tree drift guard:** `build` refuses to certify if files change
  while evidence is being collected.
