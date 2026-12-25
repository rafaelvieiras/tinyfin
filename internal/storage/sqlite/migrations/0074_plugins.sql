CREATE TABLE installed_plugins (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL,
    version         TEXT NOT NULL,
    developer       TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT '',
    image_url       TEXT NOT NULL DEFAULT '',
    repository      TEXT NOT NULL DEFAULT '',
    repository_url  TEXT NOT NULL DEFAULT '',
    changelog       TEXT NOT NULL DEFAULT '',
    executable_path TEXT NOT NULL,
    checksum        TEXT NOT NULL,
    enabled         INTEGER NOT NULL DEFAULT 1,
    installed_at    TIMESTAMP NOT NULL,
    updated_at      TIMESTAMP NOT NULL
);
CREATE INDEX idx_installed_plugins_updated ON installed_plugins(updated_at);
