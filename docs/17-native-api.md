# 17 — Native API `/v1` and native admin surface

Tinyfin has two ingress surfaces. The Jellyfin-compatible surface (`docs/04`) is the product:
what unchanged clients speak. The native surface below is the first Tinyfin feature the
reference server has no equivalent for. It lives on its own prefix, in its own package, and never
changes a compatibility response.

Decision records: **D17**, **D26**, **D27**, **D28** and **D29** in [`00-decision-log.md`](00-decision-log.md).
Divergences (category C, no reference equivalent): **DIV-53** to **DIV-55**,
**DIV-65**, **DIV-66** and **DIV-67** in [`13-divergences.md`](13-divergences.md).

## Shape and boundaries

```
cmd/tinyfin
  ├─ /v1/*        → internal/native       own mux, middleware, errors, tests
  ├─ /tinyfin/*   → internal/native/ui    embedded assets (MIT, no dependency on WITH_WEB)
  └─ everything   → internal/api          Jellyfin-compatible surface, unchanged
```

- `internal/native` **never imports** `internal/api`; `internal/api` never imports it either.
  The wiring in `cmd/tinyfin` joins them through consumer-side interfaces declared with only
  primitive and `internal/storage` types:
  - `PolicySource` — `GrantableScopes(ctx, userID)` — implemented by `internal/api`, which owns
    the user-policy JSON schema.
  - `NativeBridge` — declared by `internal/api`, implemented by `internal/native`: token
    resolution for the compatibility surface, denial/usage recording, and the configuration
    pages the dashboard renders.
- `/v1` and `/tinyfin` are matched by prefix **before** both muxes, exact and case-sensitive.
  They do not pass through `normalizePathCase`, the trailing-slash rule, or `routePaths`. No
  `/v1` or `/tinyfin` path appears in `internal/api/routing.go`, `docs/contract/`, or the
  coverage registry.
- `internal/native` uses the storage interfaces for native keys (`NativeKeyStore`) and the
  existing user/token lookups; native tables are new migrations, the compatibility tables are
  untouched.
- Boundary tests fail the build when: `internal/native` imports `internal/api`; `/v1` appears
  in the compatibility route list or `docs/contract/`; a compatibility route has no scope rule;
  or a `/v1` route is absent from this document.

## Credentials on `/v1`

| Credential | Accepted | Why |
|---|---|---|
| `Authorization: Bearer tfk_...` | yes | the native key this surface exists for |
| `Authorization: MediaBrowser ..., Token=<user session token>` | yes | the bundled UI manages keys with the login it already has |
| Legacy Jellyfin API key (32 hex from `/Auth/Keys`), any channel | **no**, `401 legacy_key_not_accepted` | a key with no owner, scope or expiry must not enter the scoped surface |
| `Authorization: Bearer <user session token>` | no, `401 credential_not_accepted` | one credential channel per meaning |
| `?ApiKey=`, `X-Emby-Token`, `X-MediaBrowser-Token`, `X-Emby-Authorization`, `?api_key=` | no, `401 credential_not_accepted` | no credentials in URLs; access logs stay clean |
| No credential, unknown token | no, `401 authentication_required` | — |
| Expired key / revoked key / revoked or expired parent | no, `401 key_expired` / `key_revoked` | revocation and expiry stop the credential and every child immediately |
| Owner account disabled or removed | no, `401 owner_disabled` | disabling the owner disables every key it owns |

A refused legacy key names the alternative in its problem body (`POST /v1/keys`).

## Problem documents

Every `/v1` failure is RFC 9457 `application/problem+json` with `type`, `title`, `status`,
`detail` and a `code` from this closed set (a test fails on any code outside it):

| Code | Status | Meaning |
|---|---|---|
| `validation` | 400 / 422 | malformed body (400) or a field value refused (422); `errors[]` names the fields |
| `authentication_required` | 401 | no usable credential presented |
| `credential_not_accepted` | 401 | wrong channel or wrong bearer kind |
| `legacy_key_not_accepted` | 401 | a legacy `/Auth/Keys` key was presented |
| `key_expired` | 401 | the key or an ancestor expired |
| `key_revoked` | 401 | the key or an ancestor was revoked |
| `owner_disabled` | 401 | the owner account is disabled or gone |
| `scope_not_grantable` | 403 | the credential lacks a scope the request needs, or tried to grant/keep one it cannot |
| `not_found` | 404 | unknown key, or a key the caller may not see |
| `conflict` | 409 | duplicate active name within one owner, or a change refused by the key's state |
| `method_not_allowed` | 405 | known `/v1` path, wrong method |
| `internal_error` | 500 | the storage layer failed |

`errors[]` is present on `validation` and is a list of `{field, message}`. Other error bodies do
not add members.

## Scope catalogue

Twelve scopes, `resource:action`. `internal/scopes` is the single list both packages read.

| Scope | Covers | Grantable to a non-administrator owner |
|---|---|---|
| `catalog:read` | libraries, items, shows, seasons, episodes, artists, albums, genres, search, images, subtitles, media segments (read) | yes |
| `catalog:write` | scan/refresh, library administration, metadata and artwork edits, item deletion, subtitle management | only when `EnableContentDeletion`, `EnableCollectionManagement` or `EnableSubtitleManagement` is true |
| `playback:read` | `PlaybackInfo`, stream/HLS URLs, chapters, trickplay, lyrics, bitrate test | yes |
| `state:write` | played/favorite/rating, playlists, collections, owner display preferences, session capability/playback reporting, client logs | yes |
| `sessions:read` | sessions, devices, SyncPlay list, `/socket` | yes |
| `sessions:control` | session commands, remote control, device options, device deletion | only with `EnableRemoteControlOfOtherUsers` |
| `users:read` | user listing and detail | administrators only |
| `users:write` | create/modify/delete users, policy, password, user images | administrators only |
| `system:read` | server info (private), server configuration, scheduled tasks, logs, activity log, plugins/packages/repositories lists, plugin registry/repositories/catalog/settings, backups, environment browser, configuration pages, analytics overview/content/content-insights/storage/stale/activity/bandwidth/devices/alerts/summary/events/histograms, transcode workers/jobs/history/stats | administrators only |
| `system:write` | server configuration, task control, backup operations | administrators only |
| `keys:read` | list and inspect native keys, usage trail | yes |
| `keys:write` | create, rename, narrow, rotate, revoke native keys | yes |

An administrator owner can be granted every scope. A non-administrator owner gets the six
"yes" scopes, plus `catalog:write` when one of its three policy flags is set, plus
`sessions:control` when `EnableRemoteControlOfOtherUsers` is set. Per-operation policy checks in
the compatibility handlers still run on top of the scope.

## Keys

### Token format and storage

`tfk_` + 32 random bytes, base64url without padding: 47 characters. The stored value is the
SHA-256 hash (hex) plus `token_prefix`, the first 12 characters. A secret is returned once, on
creation or rotation, and never again; listings only show the prefix. Lookup is by the unique
hash index.

Tables (migration `0073_native_keys.sql`):

- `native_keys`: `id`, `owner_user_id`, `parent_key_id`, `name`, `scopes` (JSON array),
  `token_hash` (unique), `token_prefix`, `created_at`, `expires_at`, `last_used_at`, `last_ip`,
  `last_user_agent`, `use_count`, `revoked_at`, `created_by`. Active names are unique per
  owner (`WHERE revoked_at IS NULL`).
- `native_key_usage`: `key_id`, `at`, `method`, `path`, `status`, `ip`, `user_agent`, `reason`.

Key id: `k_` + 24 lowercase hex characters.

### Lifetime and inheritance

- A key stores the scopes **requested**. What it can actually do is recomputed on every request:
  `stored ∩ grantable(owner) ∩ stored(parent) ∩ grantable(owner of parent) ...` up to the root.
- A child is created with `parent_key_id` set to the native key that created it (empty when a
  user session created it). A child can never hold a scope its parent effectively lacks, and its
  expiry cannot pass its parent's. Widening a scope attempt is `403 scope_not_grantable` naming
  the scope in `detail`.
- The ceiling is live: demoting the owner, disabling the account, narrowing its policy, or
  revoking/expiring an ancestor changes every key's effective scopes and status on the next
  request. A disabled or removed owner answers `401 owner_disabled`; a revoked or expired
  ancestor answers `401 key_revoked` / `key_expired`.
- `expires_at` defaults to 90 days and can be at most 365 days after creation (or rotation's
  recreation of the same row is unchanged). A past `expires_at` is refused (`422 validation`).
- `PATCH` can only narrow: scopes must be a subset of the row's stored scopes, and an
  `expires_at` can only be earlier than or equal to the current one (wider or later is refused). Widening
  means creating a new key, so an escalation leaves its own row and trail.
- `POST /v1/keys/{id}/rotate` replaces hash and prefix in place; the old secret dies immediately.
  Settings and counters stay. A revoked key cannot be rotated (`409 conflict`).
- `DELETE /v1/keys/{id}` revokes (`204`), keeps the row with `revoked_at`; revoking an already
  revoked key is `204` too.

Visibility: an administrator sees and manages every key; any other caller sees only keys where
it is owner or creator (`404` otherwise). A key may manage its owner's keys only when the
credential holds `keys:write` (or `keys:read` for reads); `/v1/meta` and `/v1/me` need no scope.

### Endpoints

| Method | Path | Scope | Purpose |
|---|---|---|---|
| `GET` | `/v1/meta` | — | API version, scope catalogue, scopes the caller can grant |
| `GET` | `/v1/me` | — | credential kind, owner, effective scopes, expiry |
| `POST` | `/v1/keys` | `keys:write` | create; `201` with the secret shown once |
| `GET` | `/v1/keys` | `keys:read` | list (`limit`, opaque keyset `cursor`); never secrets |
| `GET` | `/v1/keys/{id}` | `keys:read` | one key, no secret |
| `PATCH` | `/v1/keys/{id}` | `keys:write` | rename, narrow scopes, shorten expiry |
| `POST` | `/v1/keys/{id}/rotate` | `keys:write` | replace the secret in place; new secret shown once |
| `DELETE` | `/v1/keys/{id}` | `keys:write` | revoke (`204`), row kept |
| `GET` | `/v1/keys/{id}/usage` | `keys:read` | counters and the most recent uses |
| `GET` | `/v1/plugins` | `system:read` | plugin registry ([`19`](19-plugins-registry.md), [`21`](21-plugin-manager.md)) |
| `GET` | `/v1/plugins/{id}` | `system:read` | one plugin entry |
| `PATCH` | `/v1/plugins/{id}` | `system:write` | enable/disable a toggleable plugin |
| `DELETE` | `/v1/plugins/{id}` | `system:write` | uninstall an external plugin |
| `POST` | `/v1/plugins/{id}/restart` | `system:write` | restart a plugin subprocess |
| `GET` | `/v1/plugins/{id}/config` | `system:read` | non-secret configuration state (`tmdb`) |
| `PUT` | `/v1/plugins/{id}/config` | `system:write` | save write-only configuration (`tmdb`) |
| `DELETE` | `/v1/plugins/{id}/config` | `system:write` | clear stored configuration |
| `GET` | `/v1/plugins/repositories` | `system:read` | list configured plugin repositories |
| `PUT` | `/v1/plugins/repositories` | `system:write` | replace plugin repositories |
| `GET` | `/v1/plugins/catalog` | `system:read` | fetch repository catalogs |
| `POST` | `/v1/plugins/packages/{id}/install` | `system:write` | install a catalog package |
| `POST` | `/v1/plugins/upload` | `system:write` | upload an executable plugin |
| `GET` | `/v1/analytics/overview` | `system:read` | sessions/streams, plays and active users, catalog/storage/stale totals, transcode summary, activity series and warnings |
| `GET` | `/v1/analytics/content` | `system:read` | content summary, extremes, monthly additions and top distributions per dimension |
| `GET` | `/v1/analytics/content-insights` | `system:read` | bounded movie/series treemaps, rating scatter, snapshot growth/quality trends, audio coverage/top items and additive artwork fields |
| `GET` | `/v1/analytics/storage` | `system:read` | storage totals, per-library summaries and largest/smallest items |
| `GET` | `/v1/analytics/stale` | `system:read` | paged stale media (never played or last played before `days`) |
| `GET` | `/v1/analytics/bandwidth` | `system:read` | live per-session bandwidth, combined current/peak bitrate and bitrate-band counts (in memory) |
| `GET` | `/v1/analytics/devices` | `system:read` | device roster/health, client platform counts, codec matrix and transcode hotspots |
| `GET` | `/v1/analytics/alerts` | `system:read` | threshold-only read-only alerts from telemetry and scheduler snapshots |
| `GET` | `/v1/analytics/activity` | `system:read` | playback-activity buckets and paged persisted playback history (`range`, `library`, `limit`, `offset`) |
| `GET` | `/v1/analytics/summary` | `system:read` | recorder snapshot: counters, gauges, histograms, event counts, ring window and bounded recent events |
| `GET` | `/v1/analytics/events` (alias `/v1/analytics/history`) | `system:read` | bounded, filterable, cursor-paginated recent events |
| `GET` | `/v1/analytics/histograms/{metric}` | `system:read` | one registered histogram metric |
| `GET` | `/v1/transcode/workers` | `system:read` | worker capacities, current usage and job counts |
| `GET` | `/v1/transcode/jobs` | `system:read` | queued/starting/running/finished-held jobs and per-owner quota summary |
| `GET` | `/v1/transcode/history` | `system:read` | paged persisted transcode lifecycle history (`state`, `owner`, `limit`, `offset`) |
| `GET` | `/v1/transcode/stats` | `system:read` | persisted transcode totals by state, wait/run percentiles, workers and top owners/items (`range`) |

Create body:
`{"name":"...","scopes":["catalog:read"],"expires_at":"2027-02-01T00:00:00Z"}` (`expires_at`
optional). Unknown scope names and out-of-range expiry are `422 validation`. Duplicate active
name for the same owner is `409 conflict`. The `201` body is the key object below plus `token`:

```json
{
  "id": "k_...", "name": "arr-stack", "owner": "<user id>", "parent_id": null,
  "scopes": ["catalog:read"], "token": "tfk_...", "token_prefix": "tfk_12345678",
  "created_at": "...", "expires_at": "...", "revoked_at": null, "status": "active",
  "last_used_at": null, "last_ip": "", "last_user_agent": "", "use_count": 0,
  "created_by": "<user id>"
}
```

`status` is computed: `revoked`, `expired` or `active`. `GET /v1/keys` answers
`{"items":[...],"next_cursor":"<opaque>"|null}`; `next_cursor` is an opaque keyset cursor
(time and id of the last item) returned when a full page was sent, and passed back as `cursor`. `GET /v1/keys/{id}/usage` answers:

```json
{
  "key_id": "k_...", "use_count": 3, "last_used_at": "...", "last_ip": "...",
  "last_user_agent": "...", "entries": [
    {"at":"...","method":"POST","path":"/v1/keys/...","status":403,"ip":"...","user_agent":"...","reason":"missing_scope:catalog:write"}
  ]
}
```

### Usage trail

- `last_used_at`, `use_count`, `last_ip`, `last_user_agent` update on every authenticated use
  of a key, throttled to at most one database write per key per minute, coalesced in a bounded
  in-memory map (fixed capacity; the oldest entry is evicted — its pending count is flushed only
  when its window has passed, otherwise dropped to keep the write bound) and flushed on shutdown.
  No unbounded map, no per-request write on the hot path.
- `native_key_usage` rows are written for `/v1` mutations (`POST`/`PATCH`/`DELETE`), for
  compatibility requests that change state (any non-GET/HEAD), and for every scope or route
  denial (any method). A plain read on either surface does not grow the table.
- Maintenance: a background prune runs at startup and once a day. It trims usage rows older
  than 30 days or beyond the newest 500 per key, whichever leaves the smaller set, and deletes
  keys revoked more than 90 days ago (cascading their usage). It is not listed in
  `GET /ScheduledTasks`, whose twenty-task list is part of the compatibility contract.

## Analytics and transcode read API

The read-only admin routes expose the in-process telemetry recorder, the
transcode scheduler snapshot, the bounded SQLite analytics history and the
live in-process bandwidth tracker ([`24`](24-telemetry-analytics.md), **D26**,
**D27**, **D28**, **D29**, **D30**, **DIV-65**, **DIV-66**, **DIV-67**,
**DIV-68**). They require
`system:read`, so an administrator session and a native key holding
`system:read` are allowed and a non-administrator session gets
`403 scope_not_grantable`. Every route in this section is `GET` only (any other
method is `405 method_not_allowed` with `Allow: GET`) and, like every `/v1`
path, exact and case-sensitive. Every authenticated request that reaches a handler
increments the registered `analytics.api.requests` counter.

Responses use stable snake_case keys, empty arrays are `[]` (never `null`) and
optional scalars are `null` when absent. Identifiers stay stable in the stored
records (owner/user id, device id, job key, worker id, item id, event name,
result/reason, duration); the read API resolves display labels at request time
into optional `owner_name` and `item_name` fields (episodes as
`Series SxxEyy · Episode`), and events include the catalog `description`.
Jobs also expose the non-sensitive stream shape (`video_codec`, `audio_codec`
and `transcode_reasons`). Unresolvable IDs omit the optional label fields.
Responses never include credentials, tokens, media paths, playlist contents,
request bodies, credential-bearing URLs or remote worker secrets/base URLs. These routes are
bounded in memory and payload size (the event ring is fixed; the list routes
clamp/cap their output and never return an unbounded history).

### `GET /v1/analytics/summary`

Returns the recorder snapshot plus the ring window:

```json
{
  "generated_at": "2026-12-22T12:00:00Z",
  "counters": {"analytics.api.requests": 3, "transcode.worker.errors": 0},
  "gauges": {"transcode.jobs.running": 1, "transcode.jobs.queued": 0},
  "histograms": {
    "transcode.job.wait_ms": {"count": 2, "sum": 412, "buckets": [1, 5, 10], "counts": [0, 0, 1, 1]}
  },
  "event_counts": {"transcode.job.queued": 4, "transcode.job.started": 2},
  "invalid": 0,
  "ring": {
    "capacity": 512, "retained": 7,
    "oldest_event_at": "2026-12-22T11:59:00Z", "newest_event_at": "2026-12-22T12:00:00Z"
  },
  "recent_events": [
    {
      "seq": 7, "name": "transcode.job.started",
      "description": "A transcode job was admitted to a worker and started.",
      "at": "2026-12-22T12:00:00Z",
      "owner": "user-id", "owner_name": "admin", "device_id": "device-id",
      "job_key": "job-key", "worker": "local", "item_id": "item-id",
      "item_name": "Heavy Gear S01E02 · Episódio 2",
      "result": "", "reason": "", "duration_ms": 120
    }
  ]
}
```

`recent_events` is at most the newest 20 retained events, oldest first. The
histogram objects in the map carry `count`, `sum`, `buckets` (upper bounds,
last `counts` slot is `+Inf`) and `counts`. With no recorder configured the
server still answers the same shape with empty maps and arrays, capacity/retained
zero and `null` oldest/newest timestamps.

### `GET /v1/analytics/events`

`GET /v1/analytics/history` is an alias with the same handler and response. The
dashboard page calls `/v1/analytics/history` because EasyPrivacy lists the
generic rule `/analytics/event`, which blocks `/v1/analytics/events` in browsers
with an ad blocker; `/v1/analytics/events` stays available for API clients.

Query parameters:

| Parameter | Default | Rules |
|---|---|---|
| `limit` | 50 | integer 1..200 |
| `cursor` | — | opaque cursor from a previous `next_cursor` (returns events with a later sequence) |
| `type` | all | one registered event name from the catalog in `docs/24` |
| `since` | — | RFC 3339 timestamp, inclusive |
| `before` | — | RFC 3339 timestamp, exclusive; may not be earlier than `since` |

Response:

```json
{
  "events": [
    {"seq": 12, "name": "transcode.job.queued",
     "description": "A transcode request entered the fair admission queue.",
     "at": "2026-12-22T12:00:00Z", "owner": "user-id", "owner_name": "admin",
     "device_id": "", "job_key": "job-key", "worker": "", "item_id": "item-id",
     "item_name": "Heavy Gear S01E02 · Episódio 2",
     "result": "", "reason": "", "duration_ms": 0}
  ],
  "next_cursor": "czoxMg"
}
```

Events are ordered oldest to newest. `next_cursor` is `null` on the last page
and otherwise passed back as `cursor`; it wraps the recorder's monotonic event
sequence so equal timestamps never duplicate or skip an event. A malformed
`limit`, unknown `type`, malformed `cursor`, malformed timestamp or
`before < since` is `400 validation` with the offending field in `errors[]`.

### `GET /v1/analytics/histograms/{metric}`

Returns one registered histogram metric (catalog names are public):

```json
{
  "metric": "transcode.job.wait_ms", "unit": "ms",
  "count": 2, "sum": 412, "buckets": [1, 5, 10], "counts": [0, 0, 1, 1]
}
```

An unknown metric or a registered non-histogram metric (counter/gauge) is
`404 not_found`.

### `GET /v1/transcode/workers`

```json
{
  "generated_at": "2026-12-22T12:00:00Z",
  "workers": [
    {
      "id": "local", "kind": "local",
      "capacity": {"cpu": 8, "gpu": 0},
      "used": {"cpu": 1, "gpu": 0},
      "reserved": {"cpu": 2, "gpu": 0},
      "running_jobs": 1, "finished_jobs": 0
    }
  ]
}
```

`kind` is `local`, `remote` or `unknown`. `cost` is the scheduler charge for
the job (`cpu: 1`, plus `gpu: 1` for a hardware-path job when GPU capacity
accounting is configured; `gpu: 0` otherwise). `used` is the cost of tracked jobs
currently holding capacity on that worker; `reserved` is the worker's full
current reservation (running jobs plus granted waiters still starting);
`running_jobs` and `finished_jobs` count tracked running and finished-held jobs.
The remote worker address and bearer secret are never part of the snapshot.
With no scheduler configured `workers` is `[]`.

### `GET /v1/transcode/jobs`

Query parameters: `limit` (default 100, integer 1..500), optional `state`
(`running`, `starting`, `queued` or `finished`) and optional `owner` (exact
owner id). A malformed value is `400 validation` naming the field.

```json
{
  "generated_at": "2026-12-22T12:00:00Z",
  "jobs": [
    {
      "key": "job-key", "owner": "user-id", "owner_name": "admin",
      "item_id": "item-id", "item_name": "Heavy Gear S01E02 · Episódio 2",
      "worker_id": "local", "state": "running",
      "cost": {"cpu": 1, "gpu": 1},
      "video_codec": "copy", "audio_codec": "aac",
      "transcode_reasons": ["AudioCodecNotSupported"],
      "enqueued_at": "2026-12-22T11:59:59Z",
      "started_at": "2026-12-22T12:00:00Z", "finished_at": null,
      "wait_ms": 1000, "run_ms": 4000
    }
  ],
  "owners": [{"owner": "user-id", "owner_name": "admin", "active": 1, "queued": 0, "quota": 3}],
  "summary": {
    "workers": 1, "running": 1, "starting": 0, "queued": 0,
    "finished_held": 0, "tracked": 1, "owners": 1, "max_per_user": 3
  },
  "truncated": false
}
```

`jobs` merges tracked (`running`/`finished`, where finished means ffmpeg exited
and the output is retained for the idle window) and waiting (`queued` or
granted-and-`starting`) entries, ordered running, starting, queued, finished,
then `enqueued_at` and `key`. `worker_id`, `started_at`, `finished_at` and
`run_ms` are `null` under the states that do not have them; `wait_ms` is the
admission wait (elapsed so far for queued/starting entries). `owners` reports
each owner's active reservation count (running plus starting), queued waiters
and quota; `quota` and `summary.max_per_user` are `null` when unlimited (or
unconfigured). `summary` counts the whole scheduler state, unaffected by the
query filters; `truncated` is true when either the filtered `jobs` list or the
`owners` list was cut to `limit`. `video_codec`, `audio_codec` and
`transcode_reasons` are omitted when empty; a copied stream reports `copy`
and an audio-only HLS job reports `video_codec: "none"`. No secrets, tokens,
media/playlist paths or request bodies are exposed.

### `GET /v1/analytics/overview`

Query parameters: `range` (`24h` default, `7d`, `30d`, `90d`), optional
`library` (GUID) and optional `stale_days` (default 30, 1..3650). Invalid
values are `400 validation`; a well-formed library that does not exist is
`404 not_found`.

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "range": {"key": "24h", "from": "2026-12-27T12:00:00Z", "to": "2026-12-28T12:00:00Z"},
  "sessions": 4, "active_streams": 2,
  "plays": 18, "active_users": 3,
  "libraries": 5, "items": 1632, "movies": 430, "series": 86, "episodes": 1116,
  "audio": 0, "total_bytes": 1234567890, "watched_items": 210, "stale_items": 890,
  "stale_days": 30,
  "transcode": {"workers": 1, "running": 1, "starting": 0, "queued": 0, "finished_held": 2, "failed": 0, "rejected": 0},
  "activity": [{"period": "2026-12-28T11:00Z", "plays": 2, "active_users": 1}],
  "warnings": [{"code": "transcode_queue_waiting", "severity": "info", "message": "1 transcode request(s) waiting in the admission queue."}]
}
```

`activity` has 24 UTC hourly buckets for `24h` and 7 or 30 UTC daily buckets
for `7d`/`30d`, including zero buckets. `plays` and `active_users` count
playback-start activity-log entries in the range (`VideoPlayback`,
`AudioPlayback`, `Playback`); `watched_items` comes from durable playstates.
`transcode` is the current scheduler snapshot plus the process-lifetime
`transcode.job.failed`/`rejected` event counts, and `warnings` is deterministic
and read-only (queued work, failures/rejections since start); telemetry still
resets on restart and none of the payload contains paths, tokens or secrets.

### `GET /v1/analytics/content`

Query parameters: `library` (GUID), `media_type` (`all` default, `movie`,
`episode`, `audio`, `video`, `musicvideo`) and `limit` (default 10, 1..50 —
the per-dimension top-N cap). Responses carry `generated_at`, the filter
`media_type`/`library`, `summary` (`items`, `movies`, `series`, `episodes`,
`audio`, `total_bytes`, `runtime_seconds`, `watched_items`, `watched_percent`),
`extremes` (`largest`, `smallest`, `longest`, `shortest`, `newest`, `oldest`;
each optional item reference is `{id, name, type, library_id, library_name,
size_bytes, runtime_seconds, production_year?, date_created?,
primary_image_tag?, primary_image_item_id?}`),
`distributions` keyed by `resolution`, `video_codec`, `audio_codec`,
`container`, `genre`, `decade`, `rating`, `studio`, `actor`, `director` and
`writer` (each an array of `{value, items, bytes}`, never `null`), and
`additions` with the 12 recent UTC months `{month, count}`. Multi-valued
dimensions count an item once per value; single-valued dimensions expose an
`unknown`/`Unrated` bucket where appropriate. No media paths are returned.

### `GET /v1/analytics/content-insights`

Bounded "deeper content" analytics for the Content and Storage & quality pages
(**D30**, **DIV-68**, **D31**, **DIV-69**). Query parameters: optional `library` (GUID),
`limit` (default 20, 1..100 — bounds each treemap, the rating scatter and the
audio top lists) and `days` (default 90, 1..365 — the inclusive UTC daily
snapshot window ending today). Malformed values are `400 validation` naming the
field; a well-formed unknown library is `404 not_found`. The response is:

```json
{
  "generated_at": "2026-12-22T12:00:00Z",
  "library": "lib-guid",
  "limit": 20,
  "snapshot_window": {"from": "2026-09-24", "to": "2026-12-22", "days": 90},
  "movies": {"total": 1438, "total_bytes": 123456, "returned": 20, "omitted": 1418, "truncated": true,
    "items": [{"id": "item-id", "name": "Big Movie", "library_id": "lib-guid", "library_name": "Movies",
      "size_bytes": 3145728, "resolution": "1920x1080", "video_codec": "h264", "watched": true,
      "primary_image_tag": "image-tag"}]},
  "series": {"total": 267, "total_bytes": 234567, "returned": 20, "omitted": 247, "truncated": true,
    "items": [{"id": "series-id", "name": "Long Show", "library_id": "lib-guid", "library_name": "TV",
      "size_bytes": 2097152, "episode_count": 12, "season_count": 2, "community_rating": 8.2, "watched": true}]},
  "rating_scatter": {"total": 900, "unrated": 538, "returned": 20, "omitted": 880, "truncated": true,
    "items": [{"id": "item-id", "name": "Big Movie", "community_rating": 8.5, "production_year": 2020, "runtime_seconds": 7200, "size_bytes": 3145728}]},
  "growth": {"status": "ok", "from": "2026-12-20", "to": "2026-12-22", "snapshot_days": 3,
    "days": [{"date": "2026-12-20", "items": 7, "total_bytes": 8200, "watched_items": 1, "libraries": 2}],
    "first": {"date": "2026-12-20", "items": 7, "total_bytes": 8200, "watched_items": 1, "libraries": 2},
    "last": {"date": "2026-12-22", "items": 3, "total_bytes": 9000, "watched_items": 2, "libraries": 1},
    "delta_bytes": 800, "delta_items": -4, "estimated_daily_bytes": 400},
  "quality": {"snapshot_days": 3, "days": [
    {"date": "2026-12-20", "resolutions": [{"value": "1920x1080", "items": 4}],
     "video_codecs": [{"value": "h264", "items": 5}], "profile_missing": false,
     "libraries_with_profile": 2, "libraries_without_profile": 0},
    {"date": "2026-12-22", "resolutions": [], "video_codecs": [], "profile_missing": true,
     "libraries_with_profile": 0, "libraries_without_profile": 1}]},
  "audio": {"items": 3701, "total_bytes": 12345, "runtime_seconds": 67890, "watched_items": 400, "watched_percent": 10.81,
    "distributions": {"audio_codec": [{"value": "flac", "items": 1, "bytes": 50}], "container": [], "genre": [], "decade": []},
    "top_items": [{"id": "song-id", "name": "Song", "album": "Album", "album_artist": "Artist",
      "size_bytes": 50, "runtime_seconds": 180, "watched": true,
      "primary_image_tag": "album-tag", "primary_image_item_id": "album-id"}]}
}
```

- `movies` lists the largest movies (`size_bytes DESC, id ASC`, `size > 0`)
  with the first valid video stream's `resolution` and `video_codec` (or
  `unknown`), `watched` when any user's playstate marks the movie played, and
  the library label. `total` counts every Movie row in scope and `total_bytes`
  sums their bytes; `omitted = total - returned`. Extra-type rows are excluded.
- `series` aggregates Episode rows by `series_id`: `size_bytes` is the sum of
  those episode rows' sizes (a Series row's own size is not counted separately),
  `episode_count` counts those rows, `season_count` counts distinct non-empty
  `season_id` values, `community_rating` is the Series row's rating (or `null`),
  and `watched` is true when the Series row or any of its episodes is marked
  played. `total` counts Series rows in scope, `total_bytes` sums episode bytes
  for series in scope, and blocks are ordered by episode bytes, episode count,
  name and id.
- `rating_scatter` lists rated movies (`community_rating > 0`) ordered by
  rating descending, size descending, then id, with runtime converted to
  seconds. Unrated movies (`null` or non-positive rating) are omitted from
  `items` and counted in `unrated`; `total` counts rated movies and `omitted =
  total - returned`. `production_year` is `null` when unknown.
- `growth` reads `library_snapshot_daily` for the requested UTC window and
  selected library scope. `days` sums each snapshot date across the libraries
  in scope (`items`, `total_bytes`, `watched_items`, `libraries`). `status` is
  `empty` (0 distinct snapshot days), `insufficient` (1 day) or `ok` (2+ days);
  `from`/`to` are the actual first and last snapshot dates (`null` when empty),
  `snapshot_days` is the distinct day count, and `first`/`last` repeat the first
  and last day objects. `delta_bytes`/`delta_items` are `last - first` (zero
  when fewer than two days). `estimated_daily_bytes` is the integer
  `delta_bytes / elapsed UTC days` between the first and last snapshot and is
  always `null` unless at least two distinct snapshot days exist; it is a
  descriptive estimate, not a forecast or ROI claim.
- `quality` returns one entry per snapshot day in the same scope. Each day sums
  the stored bounded resolution/video_codec profile counts across its library
  rows, ordered by item count then value and capped at 8 buckets. Migration
  `0077_library_snapshot_profiles.sql` adds nullable JSON profile columns to
  `library_snapshot_daily`: a `null` profile marks a row written before profile
  capture (or without data) and yields `profile_missing: true` when no library
  row for that day has a profile; newly written rows store an explicit JSON
  object (at least `{}`). `libraries_with_profile` and
  `libraries_without_profile` expose partial coverage for a day.
- `audio` is the bounded Audio/music coverage block: `items`, `total_bytes`,
  `runtime_seconds`, `watched_items` and `watched_percent` over Audio items in
  the selected library scope, plus top-N distributions (same `{value, items,
  bytes}` shape and `limit` cap) for `audio_codec`, `container`, `genre` and
  `decade`, and `top_items` (bounded by `limit`, largest Audio items by size with
  `id`, `name`, `album`, `album_artist`, `size_bytes`, `runtime_seconds`,
  `watched` and optional artwork fields). With no Audio items the counts are
  zero, `top_items` is `[]` and every distribution is `[]`, never fabricated data.
- **Additive artwork fields.** Movie/series/rating blocks, content/storage
  extremes, stale items and playback-history rows may carry
  `primary_image_tag` (`string`, omitted when no Primary image exists) and
  `primary_image_item_id` (`string`, omitted when the image belongs to the item
  itself; present for inherited Episode/Season → Series and Audio → MusicAlbum
  artwork). A stored empty tag is exposed as `"1"` like the compatibility DTO;
  an item with no Primary ref omits both fields. These are non-secret item
  identifiers/tags only — never image paths, file names, URLs or tokens — and
  the UI uses them with the existing unauthenticated item-image route
  (`/Items/{id}/Images/Primary`). No new route, migration, job, default or
  telemetry name is added by these fields.

All arrays are `[]` when empty, never `null`. Responses carry IDs, names,
counters, byte sizes, durations and catalog labels only — no media paths,
credentials, tokens, request bodies, URLs or remote IPs.

### `GET /v1/analytics/storage`

Optional `library` (GUID) filter. Answers `generated_at`, `total_bytes`,
`items`, `libraries` (each `{id, name, collection_type, items, movies, series,
episodes, audio, total_bytes, watched_items}`) and the largest/smallest media
items in scope (`{id, name, type, library_id, library_name, size_bytes,
runtime_seconds, production_year?, date_created?, primary_image_tag?,
primary_image_item_id?}`). Growth trends and
snapshot quality profiles are exposed by
[`GET /v1/analytics/content-insights`](#get-v1analyticscontent-insights) from
the `library_snapshot_daily` rows ([`24`](24-telemetry-analytics.md)).

### `GET /v1/analytics/stale`

Query parameters: `days` (default 30, 1..3650), `limit` (default 50, 1..200),
`offset` (0..1000000) and optional `library` (GUID). A media item is stale
when no user has marked it played or its latest played date is before
`now - days`. Answers `{generated_at, days, total, items}` where each item is
`{id, name, type, library_id, library_name, size_bytes, last_played_at,
never_played, primary_image_tag?, primary_image_item_id?}` (never-played
first, then oldest played, then largest; artwork fields follow the additive
rules above); an empty page has `items: []`.

### `GET /v1/analytics/activity`

Persisted playback history from the bounded `playback_history` table
([`24`](24-telemetry-analytics.md), **D28**, **DIV-66**): one row per play
session reported through `/Sessions/Playing` and `/Sessions/Playing/Stopped`
(progress updates the same row). Query parameters: `range` (`24h` default,
`7d`, `30d`, `90d`), optional `library` (GUID), `limit` (default 50, 1..200)
and `offset` (0..1000000). Malformed values are `400 validation` with the
offending field; a well-formed unknown library is `404 not_found`.

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "range": {"key": "24h", "from": "2026-12-27T12:00:00Z", "to": "2026-12-28T12:00:00Z"},
  "library": "lib-guid",
  "limit": 25, "offset": 0, "total": 2, "has_more": false,
  "buckets": [
    {"period": "2026-12-28T11:00Z", "plays": 2, "active_users": 1, "completed": 1}
  ],
  "history": [
    {
      "play_session_id": "play-session-id",
      "owner": "user-id", "owner_name": "admin",
      "device_id": "device-id", "device_name": "Living Room TV",
      "item_id": "item-id", "item_name": "Heavy Gear S01E02 · Episódio 2",
      "play_method": "DirectPlay",
      "position_ticks": 300000000, "position_seconds": 30,
      "runtime_ticks": 7200000000, "runtime_seconds": 720,
      "duration_seconds": 600,
      "started_at": "2026-12-28T11:45:00Z",
      "last_activity_at": "2026-12-28T11:55:00Z",
      "ended_at": null, "completed": true,
      "primary_image_tag": "series-tag", "primary_image_item_id": "series-id"
    }
  ]
}
```

`buckets` always has the 24 UTC hourly buckets for `24h` and the 7, 30 or 90
UTC daily buckets for `7d`/`30d`/`90d`, including zero buckets; `plays` counts
play sessions started in the bucket, `active_users` distinct non-empty owner
ids, and `completed` sessions whose stop report was not failed and reached the
end threshold. `history` is newest first (`started_at`, then
`play_session_id`) and carries identifiers only — owner, device and item
display names are resolved from the current rows at request time; a deleted
ID omits its optional name; episode and audio rows resolve inherited
artwork fields (`primary_image_tag`, `primary_image_item_id`, omitted when
absent) from the current Series/MusicAlbum rows. `ended_at` is `null` while a session has not
reported stop. `duration_seconds` is the elapsed session time (`ended_at`, or
`last_activity_at` while unfinished, minus `started_at`). `library` is omitted
when unfiltered. No media paths, URLs, tokens, request bodies or remote IPs
are stored or returned; `play_method` is the reported canonical value
(`DirectPlay`, `DirectStream` or `Transcode`, defaulting to `DirectPlay` on a
start report that omits it).

### `GET /v1/transcode/history`

Paged persisted transcode lifecycle history from `transcode_history`
([`24`](24-telemetry-analytics.md), **D28**, **DIV-66**): one row per job key
(queued, started, finished, failed, stopped or rejected), updated in place by
the scheduler's `HistoryEvent` seam. Query parameters: `limit` (default 50,
1..200), `offset` (0..1000000), optional `state` (`queued`, `started`,
`finished`, `failed`, `stopped` or `rejected`) and optional `owner` (exact
owner id, 1..200 characters of letters, digits or `-_.:@|+`). Invalid values
are `400 validation` naming the field.

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "total": 1, "limit": 50, "offset": 0, "has_more": false,
  "items": [
    {
      "job_key": "job-key",
      "owner": "user-id", "owner_name": "admin",
      "device_id": "device-id", "device_name": "Living Room TV",
      "item_id": "item-id", "item_name": "Heavy Gear S01E02 · Episódio 2",
      "worker_id": "local", "state": "finished",
      "cost": {"cpu": 1, "gpu": 1},
      "video_codec": "h264", "audio_codec": "aac",
      "transcode_reasons": ["AudioCodecNotSupported"],
      "reason": "",
      "wait_ms": 120, "run_ms": 4000,
      "enqueued_at": "2026-12-28T11:59:50Z",
      "started_at": "2026-12-28T11:59:50Z",
      "finished_at": "2026-12-28T11:59:54Z"
    }
  ]
}
```

`items` is newest first (`enqueued_at`, then `job_key`). `started_at` and
`finished_at` are `null` when the job never reached that lifecycle point;
`worker_id` is an empty string for jobs rejected before admission. `cost`
reports the scheduler charge (`cpu`, `gpu`). Names are resolved on read;
unresolvable IDs omit the optional labels. No secrets, credentials, media
paths, playlist contents, request bodies, encoder arguments or remote worker
URLs are stored or returned.

### `GET /v1/transcode/stats`

Aggregates persisted transcode history for jobs enqueued in the selected
range (**D28**, **DIV-66**). Query parameter: `range` (`24h` default, `7d`,
`30d`, `90d`); any other value is `400 validation`.

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "range": {"key": "24h", "from": "2026-12-27T12:00:00Z", "to": "2026-12-28T12:00:00Z"},
  "total": 4,
  "states": {"queued": 0, "started": 0, "finished": 1, "failed": 1, "stopped": 1, "rejected": 1},
  "finished": 1, "failed": 1, "stopped": 1, "rejected": 1,
  "workers": 2,
  "wait_ms": {"samples": 4, "p50_ms": 200, "p95_ms": 400},
  "run_ms": {"samples": 3, "p50_ms": 400, "p95_ms": 600},
  "top_owners": [{"owner": "user-id", "owner_name": "admin", "jobs": 2}],
  "top_items": [{"item_id": "item-id", "item_name": "Heavy Gear S01E02 · Episódio 2", "jobs": 3}]
}
```

`total` and `states` count every persisted job whose `enqueued_at` falls in
`[from, to)`, and the four convenience counters repeat the finished, failed,
stopped and rejected states. `workers` counts distinct non-empty worker ids
among those jobs. `wait_ms` samples jobs admitted or rejected after queuing
(`started`, `finished`, `failed`, `stopped`, `rejected`); `run_ms` samples
terminal jobs that had started (`finished`, `failed`, `stopped` with a start
time). Percentiles use the nearest-rank method and both `p50_ms`/`p95_ms` are
`null` when `samples` is zero (finite-sample guard); the sample counts are
always returned so a client can show why a percentile is absent. `top_owners`
and `top_items` are capped at 5 rows, ordered by job count then id, with
display names resolved on read. With no rows the response is all zeros, null
percentiles and empty arrays (`[]`, never `null`).

### `GET /v1/analytics/bandwidth`

Live per-session media bandwidth from the bounded in-process tracker
(`internal/bandwidth`, **D29**). The tracker resets on restart and keeps at
most 256 sessions, each with a ten-second sliding window of one-second buckets
and a 30-second idle TTL. Bytes counted are successful (`2xx`/`206`) media
response bodies only: HLS segments (local or proxied from a remote worker),
progressive video/audio transcodes, direct video/audio streams and proxied
remote streams. Error responses are never counted and the response bytes and
status are unmodified.

Query parameter: `limit` (default 100, integer 1..500) bounds the `sessions`
array; `active_sessions`, `combined_bitrate_bps` and `bitrate_bands` still
describe every active session. Invalid `limit` is `400 validation`.

```json
{
  "sampled_at": "2026-12-28T12:00:00Z",
  "window_seconds": 10, "idle_ttl_seconds": 30,
  "active_sessions": 2,
  "combined_bitrate_bps": 9500000,
  "peak_combined_bitrate_bps": 12000000,
  "bitrate_bands": [
    {"key": "under_2_mbps", "label": "Under 2 Mbps", "min_bps": 0, "max_bps": 2000000, "sessions": 0},
    {"key": "2_to_5_mbps", "label": "2-5 Mbps", "min_bps": 2000000, "max_bps": 5000000, "sessions": 1},
    {"key": "5_to_10_mbps", "label": "5-10 Mbps", "min_bps": 5000000, "max_bps": 10000000, "sessions": 1},
    {"key": "10_to_20_mbps", "label": "10-20 Mbps", "min_bps": 10000000, "max_bps": 20000000, "sessions": 0},
    {"key": "over_20_mbps", "label": "20 Mbps and above", "min_bps": 20000000, "max_bps": null, "sessions": 0}
  ],
  "sessions": [
    {
      "play_session_id": "ps-1", "device_id": "device-1", "device_name": "Living Room",
      "item_id": "item-id", "item_name": "Heavy Gear S01E02 · Episódio 2",
      "owner": "user-id", "owner_name": "admin", "kind": "hls",
      "bytes": 8125000, "bitrate_bps": 6500000, "peak_bitrate_bps": 6500000,
      "started_at": "2026-12-28T11:59:55Z", "last_activity": "2026-12-28T12:00:00Z"
    }
  ],
  "truncated": false
}
```

`sessions` is ordered by current bitrate descending, then cumulative bytes
descending, then play session/device/item id. Bitrate bands cover all active
sessions; a session with zero bytes in the trailing window is counted in
`under_2_mbps` until its idle TTL expires. The stream key prefers the
request's `PlaySessionId` (case-insensitive), then `DeviceId`, then one
bounded `unattributed` entry; ids are truncated to 128 characters. `kind` is
`hls`, `progressive`, `direct`, `remote` or `unknown`. `device_name`,
`item_name` and `owner_name` are resolved from the current session/device,
catalog and user records when possible and omitted when not. No credentials,
tokens, media/playlist paths, request bodies or IP addresses are exposed. An
empty tracker answers `active_sessions: 0`, zero bitrates, five zeroed bands
and `sessions: []`.

### `GET /v1/analytics/devices`

Device roster and deterministic health from existing `devices` (including the
per-device custom name), durable `sessions`, the bounded recent slice of
`activity_log`, the current in-process live bandwidth snapshot and the current
transcode scheduler snapshot. It never returns `RemoteEndPoint` IPs, tokens or
media paths.

Query parameters: `limit` (default 100, integer 1..500) bounds `devices`,
`platforms`, `codec_matrix` and `transcode_hotspots`; `activity_days` (default
7, integer 1..90) sets the activity-log lookback. Both are validated with
`400 validation`.

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "activity_days": 7, "activity_entries": 2,
  "total": 3, "truncated": false,
  "devices": [
    {
      "device_id": "dev-tv", "name": "Living Room TV",
      "app_name": "Jellyfin Web", "app_version": "10.10.0", "client": "Jellyfin Web",
      "platform": "Jellyfin Web",
      "last_user_id": "user-id", "last_user_name": "admin",
      "last_activity": "2026-12-28T11:50:00Z", "has_session": true,
      "active_streams": 1, "streaming_bytes": 5000000, "bitrate_bps": 4000000,
      "recent_activity_count": 2, "recent_activity_at": "2026-12-28T11:00:00Z",
      "health_score": 100,
      "health": {
        "score": 100,
        "components": [
          {"key": "recency", "label": "Activity recency", "score": 30, "max": 30, "detail": "..."},
          {"key": "session", "label": "Session", "score": 20, "max": 20, "detail": "..."},
          {"key": "stream", "label": "Live stream", "score": 20, "max": 20, "detail": "..."},
          {"key": "activity_log", "label": "Activity log", "score": 20, "max": 20, "detail": "..."},
          {"key": "metadata", "label": "Identity metadata", "score": 10, "max": 10, "detail": "..."}
        ]
      }
    }
  ],
  "platforms": [{"platform": "Jellyfin Web", "devices": 1, "sessions": 1, "active_streams": 1}],
  "codec_matrix": [{"video_codec": "h264", "audio_codec": "aac", "active_streams": 1, "devices": 1, "items": 1}],
  "transcode_hotspots": [{"reason": "AudioCodecNotSupported", "video_codec": "copy", "audio_codec": "aac", "jobs": 1}]
}
```

Health score is deterministic and sums five components to 0..100:

| Component | Max | Rule |
|---|---|---|
| `recency` | 30 | `last_activity` = latest of the device row's `DateLastActivity` and its session's `LastActivityDate`; ≤1 h = 30, ≤24 h = 22, ≤7 d = 14, ≤30 d = 7, otherwise 0. |
| `session` | 20 | 20 when a durable session record or active stream exists; 10 for a durable device record without a session; otherwise 0. |
| `stream` | 20 | 20 when an active tracked stream has a current bitrate > 0; 12 when an active stream has zero current bitrate; 8 when a session exists with no active stream; otherwise 0. |
| `activity_log` | 20 | 20 when the device's last user has ≥1 activity-log row in the lookback and the newest is within 24 h; 12 when there are rows only older than 24 h; otherwise 0. The activity log carries no `DeviceId`, so this signal is user-scoped and documented as such. |
| `metadata` | 10 | +3 non-empty name, +3 app/client name, +2 app version, +2 both last user id and name. |

`devices` is ordered by `health_score` descending, `last_activity`
descending, then `device_id` ascending. `name` prefers the custom device name,
then the session device name, then the durable device name; `app_name` and
`platform` prefer the session `Client`, then the device `AppName` (missing
platforms group as `unknown`). `total` is the roster size before `limit`;
`truncated` is true when any array was cut. `platforms` counts each roster
device by platform and orders by device count descending, then platform name.
`codec_matrix` derives source codecs from the catalog `MediaStreams` (first
video and first audio stream) of items referenced by live bandwidth sessions;
missing items/codecs report `unknown`, and rows are ordered by active streams
descending, then video/audio codec. `transcode_hotspots` aggregates the
scheduler snapshot's tracked and queued jobs by transcode reason and target
video/audio codec (each job counts once per distinct reason; a job with no
reason uses `unspecified`; rows order by job count descending, then reason,
video, audio). Because Phase 2 has no persisted transcode history, both lists
describe only currently tracked/live work and reset when the process restarts.
`activity_entries` is the total number of activity-log rows in the lookback
window; per-device `recent_activity_count` is computed from at most the newest
500 rows, and `activity_log` health uses the same bounded slice. An empty
database answers `total: 0` and empty arrays for `devices`, `platforms`,
`codec_matrix` and `transcode_hotspots`.

### `GET /v1/analytics/alerts`

Threshold-only read-only alerts from the telemetry snapshot and the scheduler
snapshot. It performs no mutation, notification or persistence; repeated
calls return the same alerts for the same state and only increment
`analytics.api.requests`. Optional query thresholds are validated (`400
validation` on malformed/out-of-range values) and echoed in `thresholds`:

| Parameter | Default | Range | Alert |
|---|---|---|---|
| `max_queue` | 5 | integer 0..10000 | `transcode_queue_depth` when scheduler `summary.queued > max_queue` |
| `failure_ratio` | 0.25 | number 0..1 | `transcode_failure_ratio` when `transcode.job.failed / (finished + failed) > failure_ratio` (0..1, rounded to 4 places) |
| `wait_p95_ms` | 5000 | integer 0..3600000 | `transcode_wait_p95` when the `transcode.job.wait_ms` histogram bucket p95 estimate exceeds the threshold (`ms`) |
| `capacity_pct` | 90 | number 0..100 | `transcode_capacity_utilization` when the larger of total reserved CPU% and GPU% across workers with positive capacity exceeds the threshold |
| `invalid_events` | 0 | integer 0..1000000 | `telemetry_invalid_events` when the recorder `invalid` count exceeds the threshold |

`transcode_no_workers` (severity `critical`, value = pending running +
starting + queued jobs, threshold 0, unit `jobs`) fires when the scheduler
reports zero workers while at least one job is pending. Alerts are ordered by
`code` ascending; each object carries `code`, `severity` (`warning` or
`critical`), `message`, `value`, `threshold`, `unit`. `transcode_wait_p95` is
an upper-bound bucket estimate from the fixed histogram buckets (overflow uses
the mean) and is omitted when no wait sample exists; failure ratio is omitted
when no finished/failed event exists; capacity is omitted when no worker
advertises a positive capacity. With no data the response is:

```json
{
  "generated_at": "2026-12-28T12:00:00Z",
  "thresholds": {"max_queue": 5, "failure_ratio": 0.25, "wait_p95_ms": 5000, "capacity_pct": 90, "invalid_events": 0},
  "alerts": []
}
```

## Native keys on the Jellyfin-compatible routes

A native key authenticates the compatibility routes as its owner, with its effective scopes
subtracting from what that owner could do. On that surface it arrives through the existing
Jellyfin credential channels a client already uses (`Authorization: MediaBrowser ..., Token="tfk_..."`
or `?ApiKey=tfk_...` for media URLs); `Authorization: Bearer` is the `/v1` channel only. No compatibility response changes for a Jellyfin
credential (which has no such credential kind).

- **Denial is `403` with the compatibility surface's existing empty-body 403** — the same shape
  a non-administrator gets from `requireAdmin`. No new status, member, or error format.
- **Fail-closed.** The route-to-scope table lives beside the compatibility route list in
  `internal/api`. `requiredScope(method, path)` resolves an explicit rule first, then a group
  default by first path segment; no rule means deny. A lint test parses every route registered
  in `internal/api` and fails when one has neither an explicit rule nor a group default. A
  synthetic unmapped path denies a native key.
- **One hook.** `withAuthContext` learns one additional token lookup: when the classic user-token
  and legacy-key lookups miss and the configured `NativeBridge` recognizes the token as a native
  key, the context records `NativeKeyID` and effective `NativeScopes`. A single authorization
  middleware then answers whether the credential may use the route's required scope; no handler
  learns about keys.
- **Denials are recorded** in the usage trail (path, status, reason).
- **Legacy key routes are closed to native keys.** `/Auth/Keys` and `/Auth/Keys/{key}` always
  answer `403` to a native key, whatever its scopes; `GET /Auth/Keys` returns every legacy
  secret in clear text.
- **Out of scope by deny:** `/LiveTv/*` and `/Channels` have no scope in v1 and deny native keys.

### Route-to-scope rules

Explicit rules and group defaults (first path segment + method) in `internal/api/native_scope.go`.
The full per-path table for every registered pattern is in the appendix at the end of this
document and is kept in step with the lint test.

| Group | `GET`/`HEAD` | `POST`/`PATCH` | `DELETE` |
|---|---|---|---|
| `/Items` (also `/Items/{id}/Images`, `/Videos`, `/Audio`, `/Shows`, `/Artists`, `/Albums`, `/Genres`, `/MusicGenres`, `/Persons`, `/Studios`, `/Years`, `/Search`, `/Movies`, `/Trailers`, `/Songs`, `/MediaSegments`, `/Providers`, `/Playlists` reads, `/Collections` reads) | `catalog:read` | `catalog:write` on `/Items/*` refresh, images, metadata, library administration, subtitle changes; `playback:read` on `PlaybackInfo`; `state:write` on playlists/collections/played/favorite/rating/display preferences/client log | `catalog:write` on items/images/subtitles; `state:write` on playlists/collections |
| `/Playback/*`, `/Audio/*/{file,universal,*.m3u8}`, `/Videos/*` (`GET` streams, HLS, trickplay, subtitles fetch), `/Items/{id}/PlaybackInfo` | `playback:read` | `playback:read` | `catalog:write` on `/Videos/{id}/Subtitles/{index}` |
| `/Library/*`, `/Libraries/AvailableOptions` | `catalog:read` | `catalog:write` on `/Library/*`; `catalog:read` on `/Libraries/AvailableOptions` | `catalog:write` |
| `/UserViews*`, `/Users/{id}/Views`, `/Users/{id}/Items*`, `/Users/{id}/GroupingOptions`, `/UserItems*` reads | `catalog:read` | `state:write` on user data/favorites/played/rating; `catalog:write` on `/UserItems/{id}/UserData`? (owner state: `state:write`) | `state:write` on favorite/played/rating |
| `/UserFavoriteItems*`, `/UserPlayedItems*`, `/UserItems/{id}/Rating` | — | `state:write` | `state:write` |
| `/DisplayPreferences/*` | `catalog:read` | `state:write` | — |
| `/Sessions`, `/Devices`, `/Devices/Info`, `/Devices/Options` (`GET`), `/SyncPlay/List`, `/socket` | `sessions:read` | `sessions:control` on session commands/remote control and `/Devices/Options`; `state:write` on own `/Sessions/Capabilities*`, `/Sessions/Playing*`, `/Sessions/Logout` | `sessions:control` on session user removal; `sessions:control` on `/Devices` |
| `/Users*`, `/UserImage` | `users:read` on authenticated user routes; anonymous picture routes need no scope | `users:write` on create/update/policy/password/images/configuration | `users:write` |
| `/System/*` except `GET /System/Info`, `GET /System/Endpoint`, `GET /System/Ping`, `POST /System/Ping`, `GET /System/Info/Public` | `system:read` | `system:write` | — |
| `/ScheduledTasks*`, `/Plugins`, `/Packages`, `/Repositories`, `/Backup*`, `/Environment/*`, `/web/ConfigurationPage(s)` | `system:read` | `system:write` on `/ScheduledTasks*` and `/Backup/*`; `system:read` on `/Environment/ValidatePath` | `system:write` on `/ScheduledTasks/*` |
| `/Auth/Keys`, `/Auth/Keys/{key}` | deny | deny | deny |
| `/LiveTv/*`, `/Channels` | deny | deny | deny |
| `/Startup/*`, `/QuickConnect/*`, `/Branding/*`, `/Localization/*`, `/FallbackFont/*`, `/GetUtcTime`, `/Users/Public`, `/Users/AuthenticateByName`, `/Users/AuthenticateWithQuickConnect`, `/Users/ForgotPassword*`, `/Auth/Providers`, `/Auth/PasswordResetProviders`, anonymous user/item images | no scope | no scope | no scope |

## Native admin surface

### Configuration pages (`GET /web/ConfigurationPages`, `GET /web/ConfigurationPage`)

These two reference routes move from catalog-only to served. `internal/api` answers them and
delegates the page content to the `NativeBridge`; no compatibility client sees anything else
change.

- `GET /web/ConfigurationPages` answers the reference's array shape with eight entries:
  `[{"Name":"tinyfin-keys","DisplayName":"Tinyfin","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-plugins","DisplayName":"Tinyfin plugins","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-analytics","DisplayName":"Tinyfin analytics","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-playback","DisplayName":"Tinyfin playback","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-content","DisplayName":"Tinyfin content","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-storage","DisplayName":"Tinyfin storage","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-transcoding","DisplayName":"Tinyfin transcoding","EnableInMainMenu":<bool>,"PluginId":"<guid>"},{"Name":"tinyfin-performance","DisplayName":"Tinyfin performance","EnableInMainMenu":<bool>,"PluginId":"<guid>"}]`.
  With the shell enabled (`-native-ui=true`, default) `EnableInMainMenu` is `false` on all
  eight entries so the stock "Plugins" drawer section does not gain duplicates; with
  `-native-ui=false` all eight are `true`, making the pages reachable under "Plugins" with no
  injection. A request with `enableInMainMenu=true` filters to entries with that flag set.
- `GET /web/ConfigurationPage?name=tinyfin-keys` is anonymous (the client imports the
  controller module as a plain browser module fetch, which carries no Authorization header)
  and answers the HTML fragment
  `<div data-role="page" class="page" id="tinyfinKeysPage" data-controller="__plugin/tinyfin-keys.js"></div>`;
  `?name=tinyfin-keys.js` answers the ES module. `name=tinyfin-plugins` and
  `name=tinyfin-plugins.js` do the same for the plugins page
  (`id="tinyfinPluginsPage"`, [`19`](19-plugins-registry.md)). `name=tinyfin-analytics` and
  `name=tinyfin-analytics.js` do the same for the condensed overview analytics page
  (`id="tinyfinAnalyticsPage"`, [`24`](24-telemetry-analytics.md)); `name=tinyfin-playback`,
  `name=tinyfin-content` and `name=tinyfin-storage` (and their `.js` controllers) serve the
  focused analytics pages (`id="tinyfinPlaybackPage"`, `id="tinyfinContentPage"`,
  `id="tinyfinStoragePage"`, **D31**, **DIV-69**); `name=tinyfin-transcoding` and
  `name=tinyfin-transcoding.js` serve the dedicated transcode page
  (`id="tinyfinTranscodingPage"`). An unknown `name` is `404`. `name` missing is `400`.
- The shared analytics helper module `tinyfin-analytics-common.js` is served by the native UI
  asset handler under `/web/tinyfin/` and `/tinyfin/` alongside `shell.js` and the page
  modules, with the same Origin-reflecting CORS header as the compatibility API so a web
  client hosted on another origin can import it. The native UI asset handler answers `OPTIONS`
  with `204` for module preflight.

### Shell (`/web/tinyfin/shell.js`)

When a web bundle is mounted and `-native-ui` is on, the served `index.html` gains one
`<script type="module" src="/web/tinyfin/shell.js"></script>` before `</head>` (or at the end
of the document if no head). With `-native-ui=false` the served client is byte-for-byte what it
is without this feature, and no shell asset route is advertised.

`shell.js` is our own MIT file, served from `/web/tinyfin/` (and mirrored under `/tinyfin/`),
never editing jellyfin-web's files. It is route-aware and re-applies on `hashchange` and a
`MutationObserver` because React removes injected nodes inside routed content on navigation:

1. inserts a **Tinyfin** group in the drawer below the server branding and before the
   stock navigation groups (`ul.MuiList-root` with its own heading, accent colour and
   inline icon) with three menu levels: **Tinyfin → Analytics → Overview / Playback /
   Content / Storage & quality / Transcoding / Performance**
   (`#/configurationpage?name=tinyfin-analytics`, `tinyfin-playback`, `tinyfin-content`,
   `tinyfin-storage`, `tinyfin-transcoding` and `tinyfin-performance`) and **Tinyfin →
   Advanced → API keys / Plugins** (`#/configurationpage?name=tinyfin-keys` and
   `#/configurationpage?name=tinyfin-plugins`). Both groups are expanded toggleable buttons
   with `aria-expanded`/`aria-controls`; the active link carries `aria-current="page"` and
   its group opens when the page is opened directly;
2. on `#/dashboard/keys`, inserts a warning callout above the stock keys table explaining
   that the keys there are full administrator credentials with no scope and no expiry,
   and pointing to Tinyfin → Advanced → API keys.

If the client markup differs, the shell does nothing; the page stays reachable by URL and, with
the flag off, under "Plugins".

### Keys page (`tinyfin-keys.js`)

Plain HTML/CSS/DOM inside the dashboard chrome (no MUI components available to a configuration
page), using the Jellyfin theme palette variables and not hardcoded colours. It reads the
current session token from the client's stored credentials
(`localStorage.jellyfin_credentials`) and calls `/v1` with the MediaBrowser header, so there is
no second login. It renders a header with the primary action, an empty/loading/error state,
and a themed card with a table (key + owner, scope chips, lifetime, usage, status, actions) that
collapses into labelled cards below 1100px. Dialogs are native `<dialog>` modals with focus
handling, labelled fields, scope checkboxes with descriptions, a show-once secret with copy
feedback, a revoke confirmation, and a usage summary plus recent-activity table backed by
`/v1/keys/{id}/usage`. All user-supplied values are written with `textContent`.

### Analytics pages (`tinyfin-analytics.js`, `tinyfin-playback.js`, `tinyfin-content.js`, `tinyfin-storage.js`)

Four read-only pages in the same dashboard chrome, reached from **Tinyfin → Analytics** under
the existing three-level menu (**D31**, **DIV-69**). `tinyfin-analytics` keeps its existing
page name/URL and is the condensed **Overview**; the other three are the focused Playback,
Content and Storage & quality pages. They share tokens, DOM helpers, format/CSV helpers,
chart renderers, base CSS and page chrome from `tinyfin-analytics-common.js`, which the page
controllers import dynamically from the same API origin as the controller module. Each page
reads the session token from `localStorage.jellyfin_credentials` and queries `/v1/...` with
the MediaBrowser Authorization header; there is no second login, no credential in a query
string and no mutation. Every value is written with `textContent`; pages never display tokens,
secrets or media paths.

- Shared chrome on every analytics page: title/subtitle/in-memory note, Refresh, an
  auto-refresh toggle with interval selection (default off, paused while hidden and stopped
  when the page is hidden or unmounted; re-shown cached pages refresh again), a last-updated
  timestamp, a 403 banner, per-section errors with Retry, missing-session sign-in state,
  loading/empty states, responsive tables collapsing to labelled cards below 1100px, no
  horizontal overflow at desktop or ~390 px mobile, semantic headings/tables/labels, visible
  focus, `prefers-reduced-motion-safe` CSS, no chart library and no `<dialog>`.
- **Overview (`tinyfin-analytics.js`, existing name/URL preserved)**: range (`24h`/`7d`/`30d`/
  `90d`) and library controls; reads `/v1/analytics/overview` plus `/v1/analytics/storage` for
  library selector options only. Shows the ten KPI cards (active streams, sessions, plays,
  active users, media items, total storage, watched items, stale items, transcode
  running/queued), deterministic warnings, the accessible SVG playback-activity chart and an
  **At a glance** grid of link cards to Playback, Content, Storage & quality, Transcoding and
  Performance with summary values from the overview payload. It no longer renders tables,
  treemaps, history lists, stale lists or snapshot charts.
- **Playback (`tinyfin-playback.js`)**: reads `/v1/analytics/activity`, `/v1/analytics/stale`
  and `/v1/analytics/storage` (options only). Range and library controls; KPI cards for
  sessions, completed sessions, completion percentage and range; persisted-session SVG chart;
  the paged playback-history table (started, owner/device/item names, method, position,
  duration, completed, 48×72 item thumb, Load more, CSV `tinyfin-playback-history.csv`); the
  paged stale-media section (30/90/180/365-day select, Type/Library/Size/Last played,
  thumbnails, Load more, CSV `tinyfin-stale.csv`).
- **Content (`tinyfin-content.js`)**: reads `/v1/analytics/content`,
  `/v1/analytics/content-insights?limit=20&days=1` and `/v1/analytics/storage` (options only).
  Library control; the content summary cards, extremes cards with 48×72 poster/48×48 audio
  artwork, monthly additions chart, media-type and eleven-dimension distribution selectors
  with CSV `tinyfin-content.csv`; the Content insights section with movie/series treemaps
  (labels, tooltips, accessible table fallbacks, row thumbnails), movie rating scatter
  (axes/tooltips/table fallback with thumbnails), audio coverage summary/distributions and a
  **top audio items** list with 48×48 album-art cover or placeholder, plus per-block CSV
  exports (`insights-movies`, `insights-series`, `insights-ratings`, `insights-audio`).
  Storage growth/quality live on Storage & quality.
- **Storage & quality (`tinyfin-storage.js`)**: reads `/v1/analytics/storage` (the initial
  unfiltered call supplies library options; a selected library refetches storage with
  `library=`) and `/v1/analytics/content-insights?limit=1&days=90` (only growth and quality
  are rendered). Library control; storage cards, largest/smallest item cards with artwork,
  per-library table and CSV `tinyfin-storage.csv`; storage growth trend chart with snapshot
  date coverage, "Need at least two daily snapshots to show a trend" for insufficient history,
  an explicit daily-rate estimate label and growth table with CSV `insights-growth`; quality
  evolution stacked resolution/video-codec charts, profile-missing days marked "Profile not
  recorded" and quality table with CSV `insights-quality`.
- **Artwork**: item rows/cards render `primary_image_tag`/`primary_image_item_id` when the
  payload carries them, requesting the existing unauthenticated
  `GET /Items/{id}/Images/Primary?tag=…&fillWidth=…&fillHeight=…&quality=85` route (two fixed
  sizes: 96×144 posters, 96×96 audio covers; `primary_image_item_id` selects an inherited
  Series/MusicAlbum owner). Images are `loading="lazy"`, `decoding="async"`,
  `alt=""`/decorative inside a fixed-size CSS box; an absent tag renders a neutral placeholder
  tile without any image request and an image error event swaps the image for that placeholder.
  No Authorization header or token query is added to image URLs, and payloads still carry no
  paths or secrets.

### Transcoding page (`tinyfin-transcoding.js`)

Dedicated read-only scheduler/telemetry panel reached from **Tinyfin → Analytics →
Transcoding**. It uses the same header/controls/state conventions and reads
`/v1/analytics/summary`, `/v1/transcode/workers`, `/v1/transcode/jobs`,
`/v1/transcode/history`, `/v1/transcode/stats`, `/v1/analytics/history` and both histogram
routes (`transcode.job.wait_ms` and `transcode.job.run_ms`). It shows KPI cards
(running/queued jobs, owners, workers, telemetry invalid, failed/rejected job event counts,
ring capacity/retained/freshness), a workers table (local/remote/unknown, CPU/GPU
capacity/used/reserved, running/finished), jobs summary and rows (owner/item names and IDs,
mode/codecs/reasons, worker, state, wait/run), owner quotas, a range-filtered persisted
transcode stats block (totals by state, wait/run p50/p95 with sample counts, top owners and
items), a filterable paged persisted transcode history table (state/owner filters, Load
more), a filterable paged events list and wait/run distribution bar charts, with explicit
loading, empty, error-with-Retry, sign-in and 403 states and mobile layout.

### Performance page (`tinyfin-performance.js`)

Read-only live performance panel reached from **Tinyfin → Analytics →
Performance**. It reuses the same header/controls/state conventions and reads
`/v1/analytics/bandwidth`, `/v1/analytics/devices` and `/v1/analytics/alerts`
with the stored session token and MediaBrowser header (no second login, no
token in a query string, no mutation). It shows bandwidth KPI cards (active
sessions, combined current bitrate, peak combined bitrate, window/idle
settings), a per-session bitrate chart and bitrate-band bar chart, active
session rows (owner, device, item, kind, bytes, current/peak bitrate), a
device health table with score and component breakdown, client platform
counts, the active-stream codec matrix, transcode hotspots and severity-coded
alerts with threshold/unit/value. It has initial loading, empty, per-section
error with Retry, explicit 403 and missing-session sign-in states, a manual
Refresh button, optional auto-refresh (default off, paused while hidden and
stopped on unmount), responsive desktop/mobile tables and `data-tfp-*` test
attributes, with no external dependency.

## Test map

- `internal/scopes` — scope algebra and the fixed catalogue.
- `internal/native` — token format/hash, throttled counters, problem code set, HTTP table for
  every route (401/403/404/409/422/201-once), live inheritance over time, rotation/revocation,
  usage trail, pruning, boundary lints, analytics/transcode read routes (scopes, bounds,
  pagination/filters, validation problems, empty shapes, no secrets).
- `internal/api` — scope mapping lint over every registered route, synthetic unmapped route
  denies, one allow/deny case per scope, compatibility `/Auth/Keys` refusal and denial row,
  route list unchanged.
- `internal/pluginregistry` — list/get/restart, ordering, live status, missing/non-restartable
  errors (`docs/19`).
- `cmd/tinyfin` — end-to-end integration test over the real wired handler: web index injection,
  configuration pages (keys, plugins and all six analytics pages), key creation through the session
  credential, key on compatibility routes (allow/deny), rotation/revocation, usage trail, the
  plugin registry and restart, the wired analytics/transcode read routes, and
  `-native-ui=false` byte-for-byte client output.
- `e2e/tests/native-keys.spec.ts` — Playwright against a real unmodified jellyfin-web build
  (drawer group, warning, page create/show-once/revoke, key over HTTP, revoke gives 401).
- `e2e/tests/native-plugins.spec.ts` — Playwright for the plugins page: drawer link, compact grid,
  search/filter, detail/settings/restart, upload/enable/disable/uninstall, repositories/catalog
  install/revisions, failed/disabled/empty/error states and mobile layout.
- `internal/native` — new Phase 0 analytics aggregates and validation: overview range/stale/library
  errors, content/storage/stale filters and pagination, no media paths; Phase 1 activity,
  transcode history and transcode stats routes (auth/scope, validation, unsafe input, empty and
  populated shapes, paging, naming, no secrets/media paths); Phase 3 `content-insights` route
  (auth/scope/method/404, bounds, library filter, treemap/scatter shapes, growth statuses and
  estimate, quality profile-missing days, audio coverage plus bounded `top_items`, empty
  states, no secrets/media paths, `analytics.api.requests` increment); additive artwork fields
  on content/storage extremes, stale items, playback history, movie/series/rating blocks and
  audio top items (own, normalized-empty `"1"`, Episode → Series and Audio → MusicAlbum
  inheritance, omitted when absent, empty JSON field omission, no path leaks); ConfigurationPages
  now 8 entries with the new fragments/controllers, shared asset served under both prefixes
  with CORS, and shell links for all six analytics pages.
- `internal/storage/sqlite` — analytics history schema upgrade (migration 0076 and 0077 profile
  columns), playback and transcode upsert/query/statistics, daily library snapshots with
  read-time names, bounded resolution/video_codec profiles and retention pruning; content
  insights movie/series/rating queries and bounded per-library profiles; artwork SQL resolution
  for movie/series/rating blocks, extremes, stale media, playback history and
  `AnalyticsAudioItems` (ordering, limit, library filter, MusicAlbum-only parent inheritance);
  no schema migration added by artwork.
- `internal/api` — playback report history hook and `playback.session.*` emission, scheduler
  history seam persistence, startup snapshot with bounded profiles and retention pruning, clean
  background shutdown.
- `e2e/tests/native-analytics.spec.ts` — Playwright for the three-level drawer
  (Tinyfin → Analytics → Overview/Playback/Content/Storage & quality/Transcoding/Performance and
  Tinyfin → Advanced → API keys/Plugins), the condensed Overview page against the real server,
  its KPI/warnings/activity/glance links, mocked overview metrics and filters, overview error
  with Retry, 403 forbidden, sign-in, empty state and mobile layout.
- `e2e/tests/native-playback.spec.ts` — Playwright for the Playback page: real-server empty
  states, mocked activity/stale rendering, filters and paging, artwork loaded/missing/error
  fallbacks (own poster and inherited album cover), CSV exports, partial error with Retry,
  403/sign-in states and mobile layout.
- `e2e/tests/native-content.spec.ts` — Playwright for the Content page: real-server seeded
  artwork and catalog data, mocked content/treemaps/scatter/audio top items with loaded,
  missing and broken artwork, filters, CSV exports, empty/partial-error/403 states and mobile
  layout.
- `e2e/tests/native-storage.spec.ts` — Playwright for the Storage & quality page: real-server
  storage row, insufficient snapshot note and quality day, mocked storage/growth/quality charts
  and tables, artwork loaded/missing, library refetch, CSV exports, empty/insufficient/profile-
  missing states, partial Retry, 403 and mobile layout.
- `e2e/tests/native-transcoding.spec.ts` — Playwright for the dedicated Transcoding page:
  drawer navigation, empty state, mocked workers/jobs/owners/events/wait+run histograms plus
  persisted transcode stats and history sections (filters, paging), failed/rejected cards,
  Wait/Run histogram rendering and mobile layout.

- `internal/bandwidth` — sliding-window bitrate, bitrate bands, combined peak, bounded
  session eviction, key fallback/truncation, idle cleanup, Forget and concurrent Add/Snapshot
  under `-race`.
- `internal/api` — media byte counting wrapper (success-only, status/bytes unchanged,
  ReadFrom/Flush delegation), media metadata fallback, direct audio instrumentation and
  bandwidth telemetry gauge/histogram emission.
- `internal/native` — `/v1/analytics/bandwidth`, `/devices` and `/alerts` auth/scope/method/
  validation tests, empty and populated shapes, no IP/path/secret leaks, health component
  breakdown, codec matrix/hotspots, and every alert threshold plus deterministic read-only
  ordering.
- `e2e/tests/native-performance.spec.ts` — Playwright for the Performance page: drawer
  navigation, mocked bandwidth/devices/alerts rendering, health/codec/hotspot/alerts
  sections, 403/sign-in/error states and mobile layout.

## Appendix — every compatibility route and its scope

This table is generated from the route registrations and the mapping table and checked by the
lint test.
| Method | Path | Scope |
|---|---|---|
| DELETE | `/Auth/Keys/{key}` | deny |
| DELETE | `/Collections/{collectionId}/Items` | `state:write` |
| DELETE | `/Devices` | `sessions:control` |
| DELETE | `/Items/{itemId}` | `catalog:write` |
| DELETE | `/Items/{itemId}/Images/{imageType}` | `catalog:write` |
| DELETE | `/Items/{itemId}/Images/{imageType}/{imageIndex}` | `catalog:write` |
| DELETE | `/Library/VirtualFolders` | `catalog:write` |
| DELETE | `/Playlists/{playlistId}/Items` | `state:write` |
| DELETE | `/Playlists/{playlistId}/Users/{userId}` | `state:write` |
| DELETE | `/ScheduledTasks/Running/{taskId}` | `system:write` |
| DELETE | `/Sessions/{sessionId}/User/{userId}` | `sessions:control` |
| DELETE | `/UserFavoriteItems/{itemId}` | `state:write` |
| DELETE | `/UserImage` | `users:write` |
| DELETE | `/UserItems/{itemId}/Rating` | `state:write` |
| DELETE | `/UserPlayedItems/{itemId}` | `state:write` |
| DELETE | `/Users/{userId}` | `users:write` |
| DELETE | `/Users/{userId}/FavoriteItems/{itemId}` | `state:write` |
| DELETE | `/Users/{userId}/Images/{imageType}` | `users:write` |
| DELETE | `/Users/{userId}/Images/{imageType}/{imageIndex}` | `users:write` |
| DELETE | `/Users/{userId}/Items/{itemId}/Rating` | `state:write` |
| DELETE | `/Users/{userId}/PlayedItems/{itemId}` | `state:write` |
| DELETE | `/Videos/ActiveEncodings` | `playback:read` |
| DELETE | `/Videos/{itemId}/Subtitles/{index}` | `catalog:write` |
| GET | `/Albums/{itemId}/InstantMix` | `catalog:read` |
| GET | `/Albums/{itemId}/Similar` | `catalog:read` |
| GET | `/Artists` | `catalog:read` |
| GET | `/Artists/AlbumArtists` | `catalog:read` |
| GET | `/Artists/InstantMix` | `catalog:read` |
| GET | `/Artists/{itemId}/InstantMix` | `catalog:read` |
| GET | `/Artists/{itemId}/Similar` | `catalog:read` |
| GET | `/Artists/{name}` | `catalog:read` |
| GET | `/Audio/{itemId}/Lyrics` | `catalog:read` |
| GET | `/Audio/{itemId}/main.m3u8` | `playback:read` |
| GET | `/Audio/{itemId}/master.m3u8` | `playback:read` |
| GET | `/Audio/{itemId}/universal` | `playback:read` |
| GET | `/Audio/{itemId}/{file}` | `playback:read` |
| GET | `/Auth/Keys` | deny |
| GET | `/Auth/PasswordResetProviders` | — |
| GET | `/Auth/Providers` | — |
| GET | `/Backup` | `system:read` |
| GET | `/Backup/Manifest` | `system:read` |
| GET | `/Branding/Configuration` | — |
| GET | `/Branding/Css` | — |
| GET | `/Branding/Css.css` | — |
| GET | `/Channels` | deny |
| GET | `/Devices` | `sessions:read` |
| GET | `/Devices/Info` | `sessions:read` |
| GET | `/Devices/Options` | `sessions:read` |
| GET | `/DisplayPreferences/{displayPreferencesId}` | `catalog:read` |
| GET | `/Environment/DefaultDirectoryBrowser` | `system:read` |
| GET | `/Environment/DirectoryContents` | `system:read` |
| GET | `/Environment/Drives` | `system:read` |
| GET | `/Environment/ParentPath` | `system:read` |
| GET | `/FallbackFont/Fonts` | — |
| GET | `/FallbackFont/Fonts/{name}` | — |
| GET | `/Genres` | `catalog:read` |
| GET | `/Genres/{genreName}` | `catalog:read` |
| GET | `/GetUtcTime` | — |
| GET | `/Items` | `catalog:read` |
| GET | `/Items/Counts` | `catalog:read` |
| GET | `/Items/Filters` | `catalog:read` |
| GET | `/Items/Filters2` | `catalog:read` |
| GET | `/Items/Latest` | `catalog:read` |
| GET | `/Items/Root` | `catalog:read` |
| GET | `/Items/Suggestions` | `catalog:read` |
| GET | `/Items/{itemId}` | `catalog:read` |
| GET | `/Items/{itemId}/Ancestors` | `catalog:read` |
| GET | `/Items/{itemId}/Collections` | `catalog:read` |
| GET | `/Items/{itemId}/Download` | `catalog:read` |
| GET | `/Items/{itemId}/Images` | `catalog:read` |
| GET | `/Items/{itemId}/Images/{imageType}` | `catalog:read` |
| GET | `/Items/{itemId}/Images/{imageType}/{imageIndex}` | `catalog:read` |
| GET | `/Items/{itemId}/Images/{imageType}/{imageIndex}/{tag}/{format}/{maxWidth}/{maxHeight}/{percentPlayed}/{unplayedCount}` | `catalog:read` |
| GET | `/Items/{itemId}/InstantMix` | `catalog:read` |
| GET | `/Items/{itemId}/Intros` | `catalog:read` |
| GET | `/Items/{itemId}/LocalTrailers` | `catalog:read` |
| GET | `/Items/{itemId}/PlaybackInfo` | `playback:read` |
| GET | `/Items/{itemId}/RemoteSearch/Subtitles/{language}` | `catalog:read` |
| GET | `/Items/{itemId}/Similar` | `catalog:read` |
| GET | `/Items/{itemId}/SpecialFeatures` | `catalog:read` |
| GET | `/Items/{itemId}/ThemeMedia` | `catalog:read` |
| GET | `/Items/{itemId}/ThemeSongs` | `catalog:read` |
| GET | `/Items/{itemId}/ThemeVideos` | `catalog:read` |
| GET | `/Libraries/AvailableOptions` | `catalog:read` |
| GET | `/Library/MediaFolders` | `catalog:read` |
| GET | `/Library/VirtualFolders` | `catalog:read` |
| GET | `/LiveTv/Info` | deny |
| GET | `/LiveTv/Programs` | deny |
| GET | `/LiveTv/Programs/Recommended` | deny |
| GET | `/Localization/Options` | — |
| GET | `/Localization/ParentalRatings` | — |
| GET | `/Localization/countries` | — |
| GET | `/Localization/cultures` | — |
| GET | `/MediaSegments/{itemId}` | `playback:read` |
| GET | `/Movies/Recommendations` | `catalog:read` |
| GET | `/Movies/{itemId}/Similar` | `catalog:read` |
| GET | `/MusicGenres` | `catalog:read` |
| GET | `/MusicGenres/InstantMix` | `catalog:read` |
| GET | `/MusicGenres/{genreName}` | `catalog:read` |
| GET | `/MusicGenres/{genreName}/InstantMix` | `catalog:read` |
| GET | `/Packages` | `system:read` |
| GET | `/Persons` | `catalog:read` |
| GET | `/Persons/{name}` | `catalog:read` |
| GET | `/Playback/BitrateTest` | `playback:read` |
| GET | `/Playlists/{itemId}/InstantMix` | `catalog:read` |
| GET | `/Playlists/{playlistId}` | `catalog:read` |
| GET | `/Playlists/{playlistId}/Items` | `catalog:read` |
| GET | `/Playlists/{playlistId}/Users` | `catalog:read` |
| GET | `/Playlists/{playlistId}/Users/{userId}` | `catalog:read` |
| GET | `/Plugins` | `system:read` |
| GET | `/Providers/Subtitles/Subtitles/{subtitleId}` | `catalog:read` |
| GET | `/QuickConnect/Connect` | — |
| GET | `/QuickConnect/Enabled` | — |
| GET | `/Repositories` | `system:read` |
| GET | `/ScheduledTasks` | `system:read` |
| GET | `/ScheduledTasks/{taskId}` | `system:read` |
| GET | `/Search/Hints` | `catalog:read` |
| GET | `/Sessions` | `sessions:read` |
| GET | `/Shows/NextUp` | `catalog:read` |
| GET | `/Shows/{itemId}/Similar` | `catalog:read` |
| GET | `/Shows/{seriesId}/Episodes` | `catalog:read` |
| GET | `/Shows/{seriesId}/Seasons` | `catalog:read` |
| GET | `/Songs/{itemId}/InstantMix` | `catalog:read` |
| GET | `/Startup/Configuration` | — |
| GET | `/Startup/FirstUser` | — |
| GET | `/Startup/User` | — |
| GET | `/Studios` | `catalog:read` |
| GET | `/Studios/{name}` | `catalog:read` |
| GET | `/SyncPlay/List` | `sessions:read` |
| GET | `/System/ActivityLog/Entries` | `system:read` |
| GET | `/System/Configuration` | `system:read` |
| GET | `/System/Configuration/branding` | `system:read` |
| GET | `/System/Configuration/encoding` | `system:read` |
| GET | `/System/Configuration/metadata` | `system:read` |
| GET | `/System/Configuration/network` | `system:read` |
| GET | `/System/Configuration/xbmcmetadata` | `system:read` |
| GET | `/System/Configuration/{key}` | `system:read` |
| GET | `/System/Endpoint` | — |
| GET | `/System/Info` | — |
| GET | `/System/Info/Public` | — |
| GET | `/System/Info/Storage` | `system:read` |
| GET | `/System/Logs` | `system:read` |
| GET | `/System/Logs/Log` | `system:read` |
| GET | `/System/Ping` | — |
| GET | `/Trailers/{itemId}/Similar` | `catalog:read` |
| GET | `/UserImage` | — |
| GET | `/UserItems/Resume` | `catalog:read` |
| GET | `/UserItems/{itemId}/UserData` | `catalog:read` |
| GET | `/UserViews` | `catalog:read` |
| GET | `/UserViews/GroupingOptions` | `catalog:read` |
| GET | `/Users` | `users:read` |
| GET | `/Users/Me` | `users:read` |
| GET | `/Users/Public` | — |
| GET | `/Users/{userId}` | `users:read` |
| GET | `/Users/{userId}/GroupingOptions` | `catalog:read` |
| GET | `/Users/{userId}/Images/{imageType}` | — |
| GET | `/Users/{userId}/Images/{imageType}/{imageIndex}` | — |
| GET | `/Users/{userId}/Items` | `catalog:read` |
| GET | `/Users/{userId}/Items/Latest` | `catalog:read` |
| GET | `/Users/{userId}/Items/{itemId}` | `catalog:read` |
| GET | `/Users/{userId}/Items/{itemId}/Intros` | `catalog:read` |
| GET | `/Users/{userId}/Items/{itemId}/LocalTrailers` | `catalog:read` |
| GET | `/Users/{userId}/Items/{itemId}/SpecialFeatures` | `catalog:read` |
| GET | `/Users/{userId}/Items/{itemId}/UserData` | `catalog:read` |
| GET | `/Users/{userId}/Views` | `catalog:read` |
| GET | `/Videos/{itemId}/AdditionalParts` | `playback:read` |
| GET | `/Videos/{itemId}/Trickplay/{width}/tiles.m3u8` | `playback:read` |
| GET | `/Videos/{itemId}/Trickplay/{width}/{file}` | `playback:read` |
| GET | `/Videos/{itemId}/hls1/{playlistId}/{segment}` | `playback:read` |
| GET | `/Videos/{itemId}/main.m3u8` | `playback:read` |
| GET | `/Videos/{itemId}/master.m3u8` | `playback:read` |
| GET | `/Videos/{itemId}/{file}` | `playback:read` |
| GET | `/Videos/{itemId}/{mediaSourceId}/Subtitles/{index}/{file}` | `playback:read` |
| GET | `/Videos/{itemId}/{mediaSourceId}/Subtitles/{index}/{startTicks}/{file}` | `playback:read` |
| GET | `/Years` | `catalog:read` |
| GET | `/Years/{year}` | `catalog:read` |
| GET | `/socket` | `sessions:read` |
| GET | `/web/ConfigurationPage` | `system:read` |
| GET | `/web/ConfigurationPages` | `system:read` |
| HEAD | `/UserImage` | — |
| HEAD | `/Users/{userId}/Images/{imageType}` | — |
| HEAD | `/Users/{userId}/Images/{imageType}/{imageIndex}` | — |
| POST | `/Auth/Keys` | deny |
| POST | `/Backup/Create` | `system:write` |
| POST | `/Backup/Restore` | `system:write` |
| POST | `/ClientLog/Document` | `state:write` |
| POST | `/Collections` | `state:write` |
| POST | `/Collections/{collectionId}/Items` | `state:write` |
| POST | `/Devices/Options` | `sessions:control` |
| POST | `/DisplayPreferences/{displayPreferencesId}` | `state:write` |
| POST | `/Environment/ValidatePath` | `system:read` |
| POST | `/Items/{itemId}/Images/{imageType}` | `catalog:write` |
| POST | `/Items/{itemId}/Images/{imageType}/{imageIndex}` | `catalog:write` |
| POST | `/Items/{itemId}/PlaybackInfo` | `playback:read` |
| POST | `/Items/{itemId}/Refresh` | `catalog:write` |
| POST | `/Items/{itemId}/RemoteSearch/Subtitles/{subtitleId}` | `catalog:write` |
| POST | `/Library/Refresh` | `catalog:write` |
| POST | `/Library/VirtualFolders` | `catalog:write` |
| POST | `/Library/VirtualFolders/LibraryOptions` | `catalog:write` |
| POST | `/Library/VirtualFolders/Name` | `catalog:write` |
| POST | `/Playlists` | `state:write` |
| POST | `/Playlists/{playlistId}` | `state:write` |
| POST | `/Playlists/{playlistId}/Items` | `state:write` |
| POST | `/Playlists/{playlistId}/Items/{itemId}/Move/{newIndex}` | `state:write` |
| POST | `/Playlists/{playlistId}/Users/{userId}` | `state:write` |
| POST | `/QuickConnect/Authorize` | — |
| POST | `/QuickConnect/Initiate` | — |
| POST | `/ScheduledTasks/{first}/{second}` | `system:write` |
| POST | `/Sessions/Capabilities` | `state:write` |
| POST | `/Sessions/Capabilities/Full` | `state:write` |
| POST | `/Sessions/Logout` | `state:write` |
| POST | `/Sessions/Playing` | `state:write` |
| POST | `/Sessions/Playing/Ping` | `state:write` |
| POST | `/Sessions/Playing/Progress` | `state:write` |
| POST | `/Sessions/Playing/Stopped` | `state:write` |
| POST | `/Sessions/{sessionId}/Command` | `sessions:control` |
| POST | `/Sessions/{sessionId}/Command/{command}` | `sessions:control` |
| POST | `/Sessions/{sessionId}/Message` | `sessions:control` |
| POST | `/Sessions/{sessionId}/Playing` | `sessions:control` |
| POST | `/Sessions/{sessionId}/Playing/{command}` | `sessions:control` |
| POST | `/Sessions/{sessionId}/System/{command}` | `sessions:control` |
| POST | `/Sessions/{sessionId}/User/{userId}` | `sessions:control` |
| POST | `/Sessions/{sessionId}/Viewing` | `sessions:control` |
| POST | `/Startup/Complete` | — |
| POST | `/Startup/Configuration` | — |
| POST | `/Startup/RemoteAccess` | — |
| POST | `/Startup/User` | — |
| POST | `/System/Configuration` | `system:write` |
| POST | `/System/Configuration/branding` | `system:write` |
| POST | `/System/Configuration/encoding` | `system:write` |
| POST | `/System/Configuration/metadata` | `system:write` |
| POST | `/System/Configuration/network` | `system:write` |
| POST | `/System/Configuration/xbmcmetadata` | `system:write` |
| POST | `/System/Configuration/{key}` | `system:write` |
| POST | `/System/Ping` | — |
| POST | `/UserFavoriteItems/{itemId}` | `state:write` |
| POST | `/UserImage` | `users:write` |
| POST | `/UserItems/{itemId}/Rating` | `state:write` |
| POST | `/UserItems/{itemId}/UserData` | `state:write` |
| POST | `/UserPlayedItems/{itemId}` | `state:write` |
| POST | `/Users` | `users:write` |
| POST | `/Users/AuthenticateByName` | — |
| POST | `/Users/AuthenticateWithQuickConnect` | — |
| POST | `/Users/Configuration` | `users:write` |
| POST | `/Users/ForgotPassword` | — |
| POST | `/Users/ForgotPassword/Pin` | — |
| POST | `/Users/New` | `users:write` |
| POST | `/Users/Password` | `users:write` |
| POST | `/Users/{userId}` | `users:write` |
| POST | `/Users/{userId}/Configuration` | `users:write` |
| POST | `/Users/{userId}/FavoriteItems/{itemId}` | `state:write` |
| POST | `/Users/{userId}/Images/{imageType}` | `users:write` |
| POST | `/Users/{userId}/Images/{imageType}/{imageIndex}` | `users:write` |
| POST | `/Users/{userId}/Items/{itemId}/Rating` | `state:write` |
| POST | `/Users/{userId}/Items/{itemId}/UserData` | `state:write` |
| POST | `/Users/{userId}/Password` | `users:write` |
| POST | `/Users/{userId}/PlayedItems/{itemId}` | `state:write` |
| POST | `/Users/{userId}/Policy` | `users:write` |
| POST | `/Videos/{itemId}/Subtitles` | `catalog:write` |
