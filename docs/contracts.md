# Data and HTTP contracts

The current API uses authenticated same-origin JSON under /api/v1,
with a success envelope containing data or an error envelope with
code and message. IDs are generated opaque UUIDs. The current
contracts are in [account setup](backend-foundation.md),
[workspace management](workspaces.md), [CLI profiles](agents.md),
and [tasks and execution](jobs.md). Dates are UTC RFC 3339 in HTTP
responses; Git object IDs are full hashes resolved by Git.

## SQLite

Migrations are embedded; a schema journal tracks applied versions.
All tables use parameterized SQL. SQLite uses WAL, foreign keys,
a busy timeout, immediate write transactions and one connection.
Workers and stream readers do not hold transactions for the duration
of execution or subscriptions.

| Table | Data |
| --- | --- |
| users | Local account and password hash |
| sessions | Token digest, CSRF token, account and expiry |
| sources | Authorized source type, alias/URL, timestamps |
| workspaces | Source, optional branch/base, creation and cleanup |
| tasks | Source, account, title, prompt, pinned branch/base, creation |
| runs | Task, optional parent, kind, profile metadata/digest, execution/daemon reference, status, reason, stop confirmation, exit code, timestamps, log counters |
| run_events | Per-run sequence, timestamp, kind, stream, text, optional state |
| schema_migrations | Migration version and application time |

Profiles remain in operator configuration, not editable database
objects. Credentials and host paths are excluded from profile API
responses. Test attempts share the runs and run_events tables.
State updates and event insertion happen atomically. The workspace
ID is the run ID for scheduled attempts; the database joins the
workspace record as soon as preparation succeeds. Standalone
workspace preparations and diagnostic CLI runs do not have a task.

Current review reads a stopped working tree against a protected
baseline. Do not treat agent-controlled metadata as trusted.
Tests use disposable copies. Task summaries do not turn individual
mixed run outcomes into an aggregate success; clients inspect each
run.

## Result capture and approval

Capture metadata lives next to the frozen tree in controller-owned
workspace storage, not in the writable agent tree. Git result commits
and approval records are durable refs in the managed repository.
Approval recomputes the merge and updates the managed integration ref
and the per-run approval ref using a Git ref transaction. The original
checkout and remote remain unchanged. See [result contracts](results.md).
