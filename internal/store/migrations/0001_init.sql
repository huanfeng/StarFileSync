CREATE TABLE endpoints (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL,
    path       TEXT NOT NULL,
    params     TEXT NOT NULL DEFAULT '{}',
    secrets    TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE repos (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    endpoint_id TEXT NOT NULL REFERENCES endpoints(id),
    sub_path    TEXT NOT NULL DEFAULT '',
    password    TEXT NOT NULL DEFAULT '',
    maintainer  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

CREATE TABLE tasks (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    source_path     TEXT NOT NULL,
    target_repo_ids TEXT NOT NULL DEFAULT '[]',
    schedule        TEXT NOT NULL DEFAULT '{}',
    excludes        TEXT NOT NULL DEFAULT '[]',
    retention       TEXT NOT NULL DEFAULT 'null',
    enabled         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE runs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id      TEXT NOT NULL,
    repo_id      TEXT NOT NULL,
    status       TEXT NOT NULL,
    started_at   INTEGER NOT NULL,
    finished_at  INTEGER,
    files        INTEGER NOT NULL DEFAULT 0,
    bytes        INTEGER NOT NULL DEFAULT 0,
    error_count  INTEGER NOT NULL DEFAULT 0,
    message      TEXT NOT NULL DEFAULT '',
    failed_paths TEXT NOT NULL DEFAULT '[]',
    snapshot_id  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_runs_task_started ON runs(task_id, started_at DESC);
CREATE INDEX idx_runs_started ON runs(started_at DESC);

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
