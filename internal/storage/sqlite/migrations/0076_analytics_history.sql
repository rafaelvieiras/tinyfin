-- Bounded persistent analytics history (docs/24, D28, DIV-66).
--
-- Three short-retention tables hold identifiers and counters only: no media
-- paths, URLs, credentials, tokens, request bodies or remote IPs. Display
-- names are resolved from the current catalog/account rows on read. History
-- rows deliberately carry no foreign keys so a deleted item, user or library
-- does not erase what happened in its retention window.

CREATE TABLE playback_history (
    play_session_id  TEXT PRIMARY KEY,
    device_id        TEXT NOT NULL DEFAULT '',
    user_id          TEXT NOT NULL DEFAULT '',
    item_id          TEXT NOT NULL DEFAULT '',
    play_method      TEXT NOT NULL DEFAULT '',
    position_ticks   INTEGER NOT NULL DEFAULT 0,
    runtime_ticks    INTEGER NOT NULL DEFAULT 0,
    started_at       TIMESTAMP NOT NULL,
    last_activity_at TIMESTAMP NOT NULL,
    ended_at         TIMESTAMP,
    completed        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_playback_history_started ON playback_history(started_at);
CREATE INDEX idx_playback_history_item_started ON playback_history(item_id, started_at);
CREATE INDEX idx_playback_history_user_started ON playback_history(user_id, started_at);
CREATE INDEX idx_playback_history_device_started ON playback_history(device_id, started_at);

CREATE TABLE transcode_history (
    job_key           TEXT PRIMARY KEY,
    owner             TEXT NOT NULL DEFAULT '',
    device_id         TEXT NOT NULL DEFAULT '',
    item_id           TEXT NOT NULL DEFAULT '',
    worker_id         TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL,
    cost_cpu          INTEGER NOT NULL DEFAULT 0,
    cost_gpu          INTEGER NOT NULL DEFAULT 0,
    video_codec       TEXT NOT NULL DEFAULT '',
    audio_codec       TEXT NOT NULL DEFAULT '',
    transcode_reasons TEXT NOT NULL DEFAULT '[]',
    reason            TEXT NOT NULL DEFAULT '',
    wait_ms           INTEGER NOT NULL DEFAULT 0,
    run_ms            INTEGER NOT NULL DEFAULT 0,
    enqueued_at       TIMESTAMP NOT NULL,
    started_at        TIMESTAMP,
    finished_at       TIMESTAMP
);
CREATE INDEX idx_transcode_history_enqueued ON transcode_history(enqueued_at);
CREATE INDEX idx_transcode_history_owner_enqueued ON transcode_history(owner, enqueued_at);
CREATE INDEX idx_transcode_history_item_enqueued ON transcode_history(item_id, enqueued_at);
CREATE INDEX idx_transcode_history_state_enqueued ON transcode_history(state, enqueued_at);
CREATE INDEX idx_transcode_history_worker ON transcode_history(worker_id);

CREATE TABLE library_snapshot_daily (
    snapshot_date TEXT NOT NULL,
    library_id    TEXT NOT NULL,
    items         INTEGER NOT NULL DEFAULT 0,
    total_bytes   INTEGER NOT NULL DEFAULT 0,
    watched_items INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (snapshot_date, library_id)
);
CREATE INDEX idx_library_snapshot_daily_library ON library_snapshot_daily(library_id, snapshot_date);
