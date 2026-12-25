#!/usr/bin/env bash
# Seeds a fresh, throwaway sqlite database with the synthetic e2e fixtures
# (cmd/e2eseed) and starts a real tinyfin server. The TMDB plugin is embedded
# in the server executable (docs/20-bundled-plugins.md), so no separate
# plugin build or path is needed. Run from the repo root (Playwright's
# webServer config sets cwd accordingly) so testdata/e2e/'s relative paths,
# as stored by e2eseed, resolve.
set -euo pipefail
TMP="$(mktemp -d)"
DB="$TMP/e2e.db"
go run ./cmd/e2eseed -db "$DB"
exec go run ./cmd/tinyfin -data "$DB" -addr :8096 \
	-tmdb-api-key e2e-test-key
