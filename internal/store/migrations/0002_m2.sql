ALTER TABLE tasks ADD COLUMN mode TEXT NOT NULL DEFAULT 'backup';
ALTER TABLE tasks ADD COLUMN source_endpoint_id TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN mirror_targets TEXT NOT NULL DEFAULT '[]';
ALTER TABLE tasks ADD COLUMN mirror_options TEXT NOT NULL DEFAULT '{}';
ALTER TABLE tasks ADD COLUMN watch INTEGER NOT NULL DEFAULT 0;

ALTER TABLE runs ADD COLUMN target_kind TEXT NOT NULL DEFAULT 'repo';

CREATE TABLE notify_channels (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    kind             TEXT NOT NULL,
    url              TEXT NOT NULL DEFAULT '',
    secret           TEXT NOT NULL DEFAULT '',
    mode             TEXT NOT NULL DEFAULT 'throttle',
    throttle_minutes INTEGER NOT NULL DEFAULT 60,
    digest_at        TEXT NOT NULL DEFAULT '',
    notify_recovery  INTEGER NOT NULL DEFAULT 0,
    enabled          INTEGER NOT NULL DEFAULT 1
);
