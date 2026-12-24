# Durable run ledger, replay and fork

The run ledger (`internal/runledger`) keeps a complete, hash-chained record of
each turn under `<data>/harness/ledger/<sha256(session)>.jsonl` (0600). It is
written best-effort: a storage failure logs one warning and never fails a
turn.

## Records

Every event has `version`, `seq`, `prev`, `hash`, timestamp, session, turn,
trace ID and kind. `hash = sha256(prev + "\n" + json(event with hash cleared))`
so tampering or reordering is detected by `runledger.Verify`.

- `turn_start` — redacted prompt excerpt (4 KiB), prompt SHA-256 hash.
- `step` — 1-based step number, assistant message ID, provider/model/effort,
  inferred phase, context tokens, input/output/cache-read/cache-write tokens,
  cost in USD, duration, finish reason, and tool calls with redacted inputs,
  redacted outputs (2 KiB), output SHA-256 hash, failure/stop flags.
- `verdict` — aggregate completion verdict, review status, reasons, requirement
  traceability rows (spec ID, requirement ID, status, verdict, items, evidence,
  tests, changed files, gaps) and the pipeline stage outcomes map.
- `turn_end` — outcome (`finished`, `error`, `canceled`), reason, duration.

All string payloads pass through `vault.Redact` and length bounds before they
are hashed and stored. Rotated generations (`*.jsonl.1`) keep the hash chain
continuous across rotation and process restarts; the shared per-file chain
state serializes concurrent turns so `seq` and `prev` stay valid.

## Replay

`atlas session ledger <id>` verifies the chain and prints a readable replay:
prompt per turn, each step's model/effort/phase/tokens/cost/duration/finish,
tool calls with status and excerpt, the completion verdict with per-
requirement rows, and the turn outcome. Use `--turn N` for one turn and
`--json` for the structured `ReplayView`. Secrets are never stored
unredacted, so replay shows redacted excerpts and hashes.

## Fork from the ledger

`atlas session branch <id> --turn N [--step S] [--restore-files]` resolves the
assistant message recorded for that ledger step (or the last step of the turn
when `--step` is omitted) and delegates to the existing `rewind.Brancher`,
which copies messages up to that point into a new session without modifying
the source. `--at` (timeline step or message ID) remains supported; `--at`
and `--turn` are mutually exclusive, and `--step` requires `--turn`.

## Implementation map

- `internal/runledger/ledger.go` — event schema, hash chain, writer, loader,
  redaction, rotation, `ResolveStepMessage`.
- `internal/runledger/replay.go` — `BuildReplay`, `FormatReplay`.
- `internal/agent/trace.go` — `beginTurnTrace`, `recordStep`,
  `recordLedgerVerdict`, `finishTurnTrace`.
- `internal/agent/agent.go` — prompt/step recording in `Run`.
- `internal/agent/completion_decision.go` — verdict recording.
- `internal/cmd/session_ledger.go`, `internal/cmd/session_branch.go` — CLI.
