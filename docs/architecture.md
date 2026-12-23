# Architecture

Zet is a single Go controller with a same-origin compiled
React frontend. It does not implement an LLM agent itself.

This is the first-release target for a personal computer. The authenticated server and
source/workspace operations and CLI runner are implemented;
the persistent scheduler and embedded frontend are implemented. See [workspace management](workspaces.md).

    browser
        | loopback HTTP / WS
    zet controller
        |-- auth / HTTP API / event stream
        |-- SQLite + scheduler
        |-- managed source snapshots + optional Git refs
        |-- Docker runner (local daemon)
                |-- isolated workspace + CLI A
                |-- isolated workspace + CLI B
                |-- separate test / finalization containers

## Modules

- cmd/zet: startup, account management, health, shutdown
- internal/config: typed configuration and validation
- internal/auth: password hashing, sessions, CSRF, rate limits
- internal/api: HTTP JSON and WebSocket handlers, authorization
- internal/store: database/sql, migrations, queue transactions
- internal/git: controlled Git commands, refs, review, merge
- internal/workspace: per-run directory copies and artifacts
- internal/agent: provider-specific argv and event decoding
- internal/runner: Docker lifecycle, streams, resource policy
- internal/jobs: orchestration, state transitions, reconciliation
- web/src: typed API client, workspace, review and settings UI

Avoid introducing an event broker, separate RPC services or
an ORM unless a demonstrated requirement justifies one.
Provider adapters return a validated run specification, not
a process or arbitrary shell command. The optional trusted-local
runner starts approved executables in a private copy, but is
not a sandbox. No automatic Docker-to-host fallback. The runner owns lifecycle.
The scheduler coordinates both and writes durable state.

## Source and result flow

Blank and approved local-folder sources do not require Git.
Each run receives an independent directory based on the stored
source snapshot. Keep a controller-owned baseline separate from
the writable run directory. Review file changes against that
baseline. Explicit capture validates and freezes a result
snapshot; subsequent tests run on copies of that snapshot and export is
an explicit action, never an automatic overwrite.

Git sources additionally support branch/commit selection,
captured commit history and the following integration flow.

1. Import into a managed bare repository using a configured
   HTTPS source or approved read-only local source. Clone only
   committed content; no recursive submodule checkout.
2. Resolve the selected branch and commit server-side. Verify
   the selected commit exists and is reachable from that branch.
   Store the full object ID and protect it with a task ref.
3. Each run gets a private clone using normal Git transport
   (for example clone --no-local from a managed local source).
   No shared object hardlinks, alternates, or linked worktree.
   Check out a generated branch at the pinned commit. Remove the
   source remote and any credentials before handing the copy over.
4. Agent receives only its own run directory. Capture logs and
   process status. The original repository, bare mirror and
   other runs are not mounted.
5. After the agent stops, explicit capture copies validated files into
   a protected tree. Never run Git using agent-controlled metadata.
6. Build unfiltered blobs and a temporary index in the managed repo.
   Create a controller commit with the pinned base as parent, protecting
   its ref. Intermediate agent commits are not imported.
7. Serve bounded file previews and diffs from the protected tree.
   Render content as text, never as agent HTML.
8. Subsequent tests start from independent copies of the capture,
   using an approved fixed argv and no provider credential mappings.
   Results remain distinct from agent completion.
9. A merge preview resolves a specific managed target and
   candidate, computes conflict status, and records both SHAs.
   Approval repeats the check against the expected target. A
   conflict or stale target is reported without updating it.
   Publish only an explicitly approved result into a
   controller-managed integration branch using an atomic
   compare-and-swap ref update. No automatic push or checkout
   mutation. Preview output remains untrusted content.

Suitable controller-only worktrees can be used for administration
or inspection; neither agent nor test containers may mount them.
Retain Git candidates and capped logs for review. Explicit cleanup
removes execution directories without deleting reviewed refs
or original repos; deletion of retained artifacts is a separate
affirmative operation.

## Scheduling and execution

The runner has a bounded process semaphore and a reservation
marker per workspace. The scheduler records durable intent, run IDs
and events; diagnostic run-once remains available separately.
See [CLI profiles](agents.md) for the current execution behavior.

The runs table is the source of truth. Each execution attempt
has an immutable ID and profile digest. Claim a queued
run and set starting inside a short immediate transaction, while
enforcing a global worker limit. FIFO among eligible runs, default 2
concurrent jobs; test attempts share the same resource budget.
One controller process holds an exclusive deployment lock.
No multi-node scheduling in v0.1.

Generate the Docker name and label from the run ID
before creation. Record intent first. Use separate create,
start, wait/inspect and stop/remove phases, not an untracked
fire-and-forget shell. Do not auto-remove before the controller
has obtained exit status and stopped access to the workspace.

Drain stdout and stderr concurrently. Redaction happens before
persistence or publication. Store bounded log chunks with
monotonic sequence numbers and timestamps in SQLite; combine
small chunks in short transactions. The browser receives
durable sequence numbers; on reconnect it resumes after its last
cursor. WebSockets do not start or mutate jobs. A polling/replay
fallback can use the same cursor.

Cancellation records intent, transitions to cancelling, and
force-removes the container or terminates the trusted local process group. A timeout is failed with reason timeout, unless user
cancellation was already accepted. A cancelled queued run
never starts. Do not claim successful cancellation until the
container is confirmed stopped. Unknown status remains visible
and requires reconciliation.

On startup, queued rows remain eligible. Reconcile the reserved
attempts recorded in SQLite using their exact names and labels on
the original configured daemon. Mark stale active records interrupted
(or cancelled after confirmed cancellation). Keep logs and workspace
records; do not replay possibly billed requests. An uncertain stop
pauses new claims. A missing daemon for a fresh attempt is a reported
execution failure. See [job recovery](jobs.md#recovery).

## Workspace interface

- Desktop: persistent narrow source/task rail, task and
  runs list, main run detail with tabs for output, files,
  commits, tests and diff.
- Mobile: drawer or stacked navigation; run selector remains
  easy to reach; separate output/diff panels scroll within
  their boundaries. No mandatory horizontal page scrolling.
- Dense typography, neutral light/dark tokens, monochrome mark,
  status color only where meaningful, monospace log/diff text.
- Task comparison uses exit status, elapsed wall-clock time,
  changed files, line counts and actual test results. No
  invented efficiency scores, percentages or usage/costs.
- Initial routes show source/setup empty states, not a
  marketing page. Accessible labels, focus states, explicit
  destructive confirmations and clear reconnect/error states.
