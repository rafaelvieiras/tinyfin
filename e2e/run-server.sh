#!/usr/bin/env bash
# Seeds a fresh, throwaway sqlite database with the synthetic e2e fixtures
# (cmd/e2eseed), builds the bundled TMDB plugin and starts a real tinyfin
# server against it. Run from the repo root (Playwright's webServer config
# sets cwd accordingly) so testdata/e2e/'s relative paths, as stored by
# e2eseed, resolve.
set -euo pipefail
TMP="$(mktemp -d)"
DB="$TMP/e2e.db"
PLUGIN="$TMP/tinyfin-plugin-tmdb"
go run ./cmd/e2eseed -db "$DB"
go build -o "$PLUGIN" ./cmd/tinyfin-plugin-tmdb
exec go run ./cmd/tinyfin -data "$DB" -addr :8096 \
	-metadata-plugin "$PLUGIN" -tmdb-api-key e2e-test-key
