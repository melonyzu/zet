# Tasks and execution

A task describes one source and prompt. A run is one attempt by a
configured CLI profile. A test is another run, linked to a completed
agent attempt. All three source types (Git, folder, blank) use the same
queue. No Git commands are required for folder or blank execution.

## Submit work

Configure profiles in the controller's local JSON file before launching
the server (see [CLI profiles](agents.md)). Authenticate using the
[session API](backend-foundation.md). Every mutation requires an exact
configured Origin and the session's X-CSRF-Token header.

POST /api/v1/tasks

```json
{
  "source_id": "<source UUID>",
  "title": "Fix session expiry",
  "prompt": "Fix session expiry and add regression tests.",
  "branch": "main",
  "base_commit": "<full Git object ID>",
  "profile_ids": ["codex-work", "claude-work"]
}
```

For Git, supply a branch; omit base_commit to select the current managed
branch tip. Zet resolves and protects the commit before queuing any
agents. For folder and blank sources, omit both Git fields. Folder
imports are snapshots, not live mounts of the original folder.

Choose one to eight unique configured agent profiles. If any profile
uses trusted local execution, explicitly supply `"confirm_local": true`.
Local mode must also be enabled in the configuration. The browser
cannot set executable names, arguments, images, mounts or credentials.

The response is HTTP 201 with data containing `task` and `runs`. A
run may already be starting by the time the response arrives. A
successful submission is not an assertion that its agent succeeded.

## Endpoints

| Method | Path | Result |
| --- | --- | --- |
| GET | /api/v1/tasks?limit=50&offset=0 | Task summaries, newest first |
| GET | /api/v1/tasks/:id | Task including prompt, and all agent/test attempts |
| GET | /api/v1/runs/:id | Run status, timestamps, exit code, workspace ID, last event sequence |
| POST | /api/v1/runs/:id/cancel | Idempotent cancellation; no request body needed |
| POST | /api/v1/runs/:id/tests | Queue a test on a stopped agent result |
| GET | /api/v1/runs/:id/events?after=0&limit=100 | Replay events and cursor |
| GET (upgrade) | /api/v1/runs/:id/stream?after=0 | WebSocket replay and live events |

Use the run's workspace_id with the [workspace endpoints](workspaces.md)
for files, changes and diffs. While its reservation is active, inspection
and deletion return 409. An empty workspace ID means preparation has
not yet completed. A cleaned workspace is not available for review.

The task detail groups attempts for comparison. A successful process
exit is not a quality judgment, nor proof that its tree can be imported
as a Git candidate. There is no automatic merge or write-back. See
[review and approval](results.md) to freeze and approve a result.

## State transitions

| State | Meaning | Next states |
| --- | --- | --- |
| queued | Durable intent; not claimed | starting, cancelled |
| starting | Independent workspace being prepared | running, cancelling, failed, interrupted |
| running | Execution phase | cancelling, succeeded, failed, interrupted |
| cancelling | Cancellation has been committed | cancelled, interrupted |
| cancelled | Cancellation accepted and stop confirmed | terminal |
| succeeded | Actual exit 0, confirmed stop, durable result state | terminal |
| failed | Nonzero exit, timeout, profile change or execution failure | terminal |
| interrupted | Server shutdown/restart or unconfirmed stop | terminal |

A run is never automatically replayed. Cancelling a queued run does
not create a workspace. An accepted cancellation wins over a racing
process exit once the stop is confirmed. The nullable exit_code field
is only set when a process reports a code. The reason field stores
categories rather than provider output. An unconfirmed stop is always
interrupted, with stopped=false.

The active scheduler uses a fixed global worker pool (default 2, range
1–16). Tests share its slots. In the current release the pool is FIFO
by persisted queue order, not per-provider or fair-share scheduling.
Each run stores safe profile metadata and a digest of its submitted
configuration; a queued attempt fails with profile_changed if the
profile or daemon setting was modified on restart. Secret values are
resolved on execution rather than stored with the attempt.

## Tests

A test profile is a custom fixed-argument CLI with test_only=true and
prompt_mode=stdin. No model, provider credential mapping, host home
or Docker bridge network is allowed. For example a pinned Docker image
with Go installed can use an executable of `go`, args of
`["test","./..."]`, network none and test_only true. Dependencies must
already be available in the image or copied tree for offline tests.
The trusted local mode is not network-isolated.

POST /api/v1/runs/:id/tests

```json
{"profile_id":"go-tests"}
```

The parent must be a terminal, stopped agent run with an existing
workspace. Add confirm_local=true for a local test profile. The test
gets its own independent copy of the frozen result if present, otherwise
the candidate's current tree, with Git metadata excluded; test changes cannot change the parent through
the mounted tree. The run records its own output and exit status.
A failed agent may be tested to inspect a partial result. If the
candidate has been cleaned, no test can be started against it. A local
operator with filesystem access can change a stopped tree; freeze the
result first to make subsequent tests use captured bytes.

## Events and reconnect

The replay endpoint returns data with items, next_after and a run
snapshot. Sequence numbers start at 1 per run. Each state transition
and bounded stdout/stderr chunk is committed before it is returned by
an HTTP or WebSocket reader. The snapshot may precede concurrent events;
the cursor always represents the last event actually returned.

For a browser WebSocket, use the same origin (ws on loopback HTTP,
wss for HTTPS), with the authenticated session cookie. Send the first
message within five seconds:

```json
{"csrf_token":"<session token>"}
```

The server sends a run snapshot, then ordered events, and a final
snapshot before normal closure after a terminal run's last event.

```json
{"type":"event","event":{"run_id":"<UUID>","seq":5,"kind":"log","stream":"stdout","text":"Running tests\n","at":"2026-12-23T00:00:00Z"}}
```

State events use kind=state, status, and optional reason text. Run
messages use type=run and a run object. A terminal *initial* snapshot
does not mean replay is complete: consume events through its last_seq.
Reconnect with after set to the last processed sequence. An invalid
cursor is rejected (400). Use the REST replay endpoint if streaming is
unavailable. The stream is read-only, authenticates before publishing,
revalidates sessions at least every five seconds under normal flow,
has bounded writes and pings idle connections. Slow clients reconnect
rather than blocking execution. No tokens go in the URL.

## Recovery

The workspace reservation is written durably outside its mounted
tree before a run can start. On shutdown the worker cancels its
process, flushes output, releases the reservation after a confirmed
stop, and records an interrupted state. Queued work remains queued.
After an unexpected restart, any starting, running or cancelling
run is reconciled before the queue resumes. A reservation-free attempt
can be marked interrupted (or cancelled if cancellation was accepted).
For a Docker reservation, Zet tries to find and remove the uniquely
labelled and named container on the same configured daemon. An absent
container is not sufficient proof if creation might still be pending.
Local process identities are not reused or guessed after a crash.

Unconfirmed interruptions retain their reservations and pause new
claims globally. The readiness response includes scheduler_blocked.
After stopping Zet, the local operator must independently verify that
the specific container/process and descendants are gone, then run:

```sh
./bin/zet recover-run --config zet.json --run RUN_UUID --confirm-stopped
```

Restart Zet to resume queued work. The command records the explicit
verification; it does not kill a process or inspect the host on your
behalf. Never confirm while an attempt may still have access to its
tree. Diagnostic run-once reservations are separate and not part of
this job reconciliation.

## Limits

- 128 tasks, 256 retained attempts, 64 queued/active attempts, and
  eight variants per task. These are initial admission limits; there
  is no automatic history deletion. Workspace cleanup does not erase
  task or event history. Retention management is not yet implemented.
- 16 KiB prompt, 100-byte title, 128 KiB task request body.
- 16 MiB log text and 8,192 log chunks per attempt, plus state and
  truncation events; 16 KiB maximum event text. Logs are redacted before
  persistence but may still contain sensitive repository content.
- 16 simultaneous WebSocket subscribers. REST event pages have at
  most 100 events; tasks pages have at most 100 records.
- Workspace preparation times out after 90 seconds, including
  gate contention. Execution timeout and resource controls come
  from the configured profile. Existing workspace count/size limits
  are also applied. There is no total hard disk quota.
- SQLite and the filesystem do not share a transaction; a crash or
  failed submission can retain orphan directories or Git pins. An
  unconfirmed execution is never made available for review by
  automatically deleting its reservation.

References: [SQLite transaction semantics](https://www.sqlite.org/lang_transaction.html),
[coder/websocket v1.8.17](https://github.com/coder/websocket/releases/tag/v1.8.17),
and [Docker container listing and label filters](https://docs.docker.com/reference/cli/docker/container/ls/).
