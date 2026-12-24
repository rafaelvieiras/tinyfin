-- Native API keys (docs/17-native-api.md, decision D17).
--
-- These tables belong to the native /v1 surface, not to the Jellyfin-compatible
-- keys in api_keys. A native key carries an owner, requested scopes, an expiry
-- and a hashed secret; native_key_usage is the bounded trail of mutations and
-- denials.
CREATE TABLE native_keys (
    id             TEXT PRIMARY KEY,
    owner_user_id  TEXT NOT NULL,
    parent_key_id  TEXT,
    name           TEXT NOT NULL,
    scopes         TEXT NOT NULL,
    token_hash     TEXT NOT NULL UNIQUE,
    token_prefix   TEXT NOT NULL,
    created_at     TIMESTAMP NOT NULL,
    expires_at     TIMESTAMP NOT NULL,
    last_used_at   TIMESTAMP,
    last_ip        TEXT NOT NULL DEFAULT '',
    last_user_agent TEXT NOT NULL DEFAULT '',
    use_count      INTEGER NOT NULL DEFAULT 0,
    revoked_at     TIMESTAMP,
    created_by     TEXT NOT NULL
);

-- Two active keys of one owner cannot share a name; a revoked row keeps its
-- name out of the way so a replacement can reuse it.
CREATE UNIQUE INDEX idx_native_keys_owner_name
    ON native_keys(owner_user_id, name) WHERE revoked_at IS NULL;

CREATE INDEX idx_native_keys_owner_created
    ON native_keys(owner_user_id, created_at DESC, id DESC);

CREATE INDEX idx_native_keys_created
    ON native_keys(created_at DESC, id DESC);

CREATE TABLE native_key_usage (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    key_id      TEXT NOT NULL REFERENCES native_keys(id) ON DELETE CASCADE,
    at          TIMESTAMP NOT NULL,
    method      TEXT NOT NULL,
    path        TEXT NOT NULL,
    status      INTEGER NOT NULL,
    ip          TEXT NOT NULL DEFAULT '',
    user_agent  TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT ''
);

CREATE INDEX idx_native_key_usage_key_at
    ON native_key_usage(key_id, at DESC, id DESC);

CREATE INDEX idx_native_key_usage_at
    ON native_key_usage(at);
