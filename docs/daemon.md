# Atlas Daemon and background jobs

The daemon turns Atlas from an interactive session into a delegated background
worker. It is a persistent local supervisor that runs headless `atlas run`
jobs for many projects, with priorities, per-workspace single-writer leases,
timeouts, token/cost budgets, automatic retries, crash recovery and a loopback
control plane that the desktop app, CLI and future Mission Control UI use.

## Running

Start the daemon in the foreground (use your OS service manager or a terminal
multiplexer if you want it always on):

```
atlas daemon run [--addr 127.0.0.1:0] [--concurrency 2] [--lease 60s] [--poll 200ms]
atlas daemon status [--json]
atlas daemon stop
```

State lives in the per-user daemon directory (`ATLAS_AGENT_DAEMON_DIR`, or
`<data-dir>/../daemon` by default):

- `daemon.json` — loopback address, random bearer token, PID, start time (mode
  0600, written atomically, removed on stop).
- `daemon.lock` — exclusive advisory lock; a second daemon for the same state
  directory is refused.
- `jobs.db` — SQLite job ledger and event log (WAL, foreign keys, single writer
  connection).
- `logs/<job-id>.jsonl` — captured `stream-json` output for each job.

The control API binds loopback only (`127.0.0.1`, `localhost` or `::1`); any
other host is refused. Every endpoint except `/v1/health` requires
`Authorization: Bearer <token>` with constant-time comparison. `/v1/stop` asks
the daemon to shut down gracefully.

## Submitting jobs

```
atlas job submit [--cwd DIR] [--permissions readonly|configured|edits|auto]
    [--agent NAME] [--model MODEL] [--priority N] [--max-attempts N]
    [--timeout SECONDS] [--token-budget N] [--cost-budget USD]
    [--idempotency-key KEY] [--wait] [PROMPT...]
atlas job list [--status STATUS] [--workspace DIR] [--limit N]
atlas job show <id>
atlas job logs <id> [--tail BYTES]
atlas job wait <id> [--timeout 30m]
atlas job cancel <id> [--reason TEXT]
atlas job pause <id> | resume <id> | retry <id> | delete <id>
atlas job stats
```

All commands accept `--json` and `--daemon-dir`.

Job defaults are conservative: permission policy `configured` (fail closed:
only tools the project configuration allows), one attempt, no timeout and no
budget. Set `--permissions auto` or `edits` only for workspaces where unattended
mutation is intended. `--idempotency-key` makes submission safe to retry: a
second submit with the same key returns the existing job and `created: false`.

## Execution contract

A job runs the current Atlas executable as an owned process tree:

```
atlas-agent run --cwd <workspace> --output-format stream-json --permissions <policy> --quiet \
  [--model <model>] [--agent <agent>] -- <prompt>
```

- Process containment uses `internal/procown`: Unix process groups and Windows
  Job Objects, so cancellation stops the whole tree, not just the parent.
- The stream-json output is mirrored to `logs/<id>.jsonl` and parsed live. The
  final result object supplies the response, session ID, token usage, cost and
  failure detail; deltas are kept as a fallback when the final object is
  missing. Usage and session ID are recorded even when the process exits
  non-zero.
- Exit codes follow `internal/runoutput`: 0 success, 1 failure, 2 unverified,
  3 blocked. Any non-zero exit is a failed attempt with the stderr/finish detail
  recorded in `error`.

## Scheduling

- **Priority**: higher `priority` runs first; ties break by queue time, then
  creation time, then ID.
- **Concurrency**: global `--concurrency` caps simultaneous jobs (default 2).
- **Single writer per workspace**: a workspace with a running job is never
  claimed for another job, enforced atomically in the SQLite claim query. Two
  projects run in parallel; two jobs on the same project never collide.
- **Leases and heartbeats**: claiming sets `lease_until`; the worker extends it
  every lease/3. A job whose daemon died is recovered on the next start.
- **Pause/resume**: only queued jobs can be paused and resumed; running jobs are
  stopped with `cancel` (the scheduler waits for the worker to wind down and
  records the cancellation).
- **Timeout**: `timeout_seconds` cancels the job context; the process tree is
  stopped and the job fails with a timeout message.
- **Budgets**: `token_budget` and `cost_budget_usd` are enforced from executor
  progress reports and the final result. A job that exceeds either budget fails
  with a clear "token budget exceeded" / "cost budget exceeded" message even if
  the run exited 0. (Stream-json reports usage at the end of a run; timeouts
  bound wall-clock time while it runs.)
- **Automatic retries**: failed or interrupted attempts with remaining
  `max_attempts` are requeued with exponential backoff (5s, 10s, 20s, ... capped
  at 5 minutes, overridable in embedded use). Cancellations are never retried.
- **Manual retry**: `job retry` resets a failed, cancelled or interrupted job
  (attempts and usage restart at zero).
- **Crash recovery**: on start, running jobs left by a previous daemon are
  requeued when attempts remain, otherwise marked `interrupted`. Graceful stop
  interrupts running jobs and lets the same rule apply.

## State model

Job statuses: `queued`, `running`, `paused`, `succeeded`, `failed`,
`cancelled`, `interrupted` (terminal except the first three). Each state change
appends an event (`submitted`, `started`, `retrying`, `paused`, `resumed`,
`cancelled`, `recovered`, `succeeded`, `failed`, ...). Jobs record exit code
(null for cancelled/interrupted), error, result (trimmed to 16 KiB), usage,
attempt counters, timestamps in Unix milliseconds, lease/worker identity and
optional metadata.

## Storage and safety

- SQLite runs in WAL mode with `synchronous=NORMAL`, foreign keys, a 30s busy
  timeout, `BEGIN IMMEDIATE` transactions and a single pooled connection,
  serialized by a store mutex. Claim, finish, recover and transitions are
  transactional.
- `jobs.db`, logs and `daemon.json` live under the per-user daemon directory;
  state files are created 0600.
- Inputs are validated: workspace must be an existing directory, prompt bounded
  to 1 MiB, permissions in `{configured, readonly, edits, auto}`, priority
  -100..100, attempts 1..10, timeout up to 24h, budgets non-negative, metadata
  bounded. API bodies are capped at 2 MiB and strictly decoded (unknown fields
  rejected).
- Logs are tailed with a bound (default 64 KiB, max 4 MiB); jobs store only a
  trimmed result. Prompt text is not echoed in list responses.
- The daemon never accepts remote connections and never hands its token to
  workspace processes; the token is passed only to clients reading the 0600
  state file or environment override.

## HTTP control plane

```
GET    /v1/health
GET    /v1/stats
GET    /v1/jobs?status=&workspace=&limit=&offset=
POST   /v1/jobs                       SubmitRequest -> {"job", "created"}
GET    /v1/jobs/{id}                  {"job"}
GET    /v1/jobs/{id}/events?limit=N   {"events"}
GET    /v1/jobs/{id}/logs?tail=N      text/plain JSONL tail
POST   /v1/jobs/{id}/cancel           {"reason"}
POST   /v1/jobs/{id}/pause|resume|retry {"job"}
DELETE /v1/jobs/{id}                  terminal jobs only
POST   /v1/stop
```

Error mapping: unknown job -> 404, validation -> 400, invalid transition ->
409. The gateway exposes the same operations to the desktop/web client under
`/api/daemon/...` behind its own session and CSRF protection, so no browser
ever needs the daemon token:

```
GET  /api/daemon/status
GET  /api/daemon/jobs?status=&workspace=&limit=&offset=
POST /api/daemon/jobs
GET  /api/daemon/jobs/{jid}
GET  /api/daemon/jobs/{jid}/events
GET  /api/daemon/jobs/{jid}/logs
POST /api/daemon/jobs/{jid}/cancel|pause|resume|retry
DELETE /api/daemon/jobs/{jid}
```

## Embedding

```go
store, _ := daemon.Open(dir)
sched, _ := daemon.NewScheduler(daemon.SchedulerOptions{
    Store: store, Executor: exec, MaxConcurrent: 4,
    LeaseDuration: 60 * time.Second, PollInterval: 200 * time.Millisecond,
})
_ = sched.Start(ctx)
job, created, _ := sched.Submit(daemon.SubmitRequest{Workspace: root, Prompt: "..."})
...
_ = sched.Stop(ctx)
```

`daemon.New(daemon.Config{...})` composes store, scheduler, API server, lock
and state file. `Executor` is an interface, so embedders and tests can replace
the subprocess runner with an in-process executor while keeping scheduling,
leases, budgets, retries and persistence unchanged.
