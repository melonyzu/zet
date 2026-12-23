CREATE TABLE tasks (
    id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL REFERENCES sources(id),
    user_id TEXT NOT NULL REFERENCES users(id),
    title TEXT NOT NULL,
    prompt TEXT NOT NULL,
    branch TEXT NOT NULL DEFAULT '',
    base_commit TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE runs (
    id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    parent_run_id TEXT REFERENCES runs(id),
    kind TEXT NOT NULL CHECK (kind IN ('agent','test')),
    profile_id TEXT NOT NULL,
    profile_name TEXT NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    execution TEXT NOT NULL CHECK (execution IN ('docker','local')),
    profile_digest TEXT NOT NULL,
    docker_host TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('queued','starting','running','cancelling','cancelled','succeeded','failed','interrupted')),
    reason TEXT NOT NULL DEFAULT '',
    exit_code INTEGER,
    stopped INTEGER NOT NULL DEFAULT 1 CHECK (stopped IN (0,1)),
    logs_truncated INTEGER NOT NULL DEFAULT 0 CHECK (logs_truncated IN (0,1)),
    last_seq INTEGER NOT NULL DEFAULT 0,
    log_bytes INTEGER NOT NULL DEFAULT 0,
    log_events INTEGER NOT NULL DEFAULT 0,
    queued_at INTEGER NOT NULL,
    started_at INTEGER,
    finished_at INTEGER,
    cancellation_requested_at INTEGER,
    CHECK ((kind='agent' AND parent_run_id IS NULL) OR (kind='test' AND parent_run_id IS NOT NULL))
);

CREATE INDEX runs_queue_idx ON runs(status, queued_at);
CREATE INDEX runs_task_idx ON runs(task_id);
CREATE INDEX runs_parent_idx ON runs(parent_run_id);

CREATE TABLE run_events (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('state','log')),
    stream TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, seq)
) WITHOUT ROWID;
