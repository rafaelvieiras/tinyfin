# 24 — Telemetry and analytics

Tinyfin exposes an admin analytics surface: an administrator can read server
activity, transcode queue/workload and worker health through the admin-only
`/v1` read API below, and a read-only dashboard panel injected into the web
administration UI (`tinyfin-analytics`, `tinyfin-transcoding` and `tinyfin-performance`, see [`17-native-api.md`](17-native-api.md))
renders it (`tinyfin-performance` adds the live bandwidth, devices and alerts
surface). This document fixes the data contract, bounded-memory recorder, read
routes, dashboard panel and validation gate so every new implementation is born
with the data the panel needs.

## Principles

- **No external service or dependency is required.** The recorder is an
  in-process Go package with a fixed memory budget (default bounded event ring
  plus aggregated counters/gauges/histograms). Future export (JSONL, OTLP,
  Prometheus, etc.) is an optional `Sink`/adapter, never the default.
- **Detail without secrets.** Events may carry identifiers the admin already
  sees (user ID, device ID, job key, worker ID, item ID, operation, result,
  reason, duration) but never passwords, tokens, API keys, media file paths,
  playlist content, request bodies or query strings with credentials.
- **Bounded cardinality and memory.** The event ring has a fixed capacity;
  counters/gauges are limited to the registered metric catalog; histograms use
  fixed buckets. A long-lived process never grows its telemetry memory with
  traffic.
- **One event/metric catalog.** All names, required fields and descriptions
  live in `internal/telemetry/events.go`. Adding a name without its schema,
  without an emitter, or without a test is rejected by the analytics gate.
- **Every new feature ships with telemetry.** A new route, background job,
  scheduler decision, worker operation, storage maintenance or admin action
  must add its lifecycle events/metrics to the catalog, emit them, assert them
  in a test and document them here in the same commit. A feature that has no
  telemetry contract is incomplete, just like a new route with no contract
  scenario or a divergence with no `docs/13` entry.

## Package contract

`internal/telemetry` exports:

- typed `EventName` and `MetricName` constants, each registered in the catalog;
- `Recorder` with `Emit(Event)`, `Inc(MetricName, labels...)`,
  `Gauge(MetricName, value, labels...)` and `Observe(MetricName, value, labels...)`
  (a histogram metric uses the shared millisecond buckets by default; a
  `MetricDef.Bounds` slice overrides them for another unit such as bitrate);
- `Snapshot()` returning JSON-serializable aggregates plus the bounded recent
  events and the ring capacity (`ringSize`), safe to read while other
  goroutines emit; each retained event carries a monotonic `seq` assigned by
  the recorder;
- `EventsPage(EventQuery)` returning a bounded chronological page filtered by
  event name, `since` (inclusive), `before` (exclusive) and `afterSeq`
  (pagination cursor key), and `Histogram(name)` returning one registered
  histogram snapshot (ok=false for unknown or non-histogram metrics);
- an optional `Sink` hook for future persistence/export.

Initial scheduler/worker events live in `internal/transcode/scheduler.go` and
the worker HTTP handler. The initial catalog covers at least:

| Event / metric | Meaning |
|---|---|
| `transcode.job.queued` | Request entered the fair admission queue. |
| `transcode.job.started` | Worker reservation succeeded and ffmpeg was started. |
| `transcode.job.finished` | ffmpeg exited successfully. |
| `transcode.job.failed` | Worker start or ffmpeg failed. |
| `transcode.job.stopped` | Job stopped by client/session/idle cleanup. |
| `transcode.job.rejected` | Request could not be admitted (timeout/cancel/capacity). |
| `transcode.job.wait_ms` | Admission wait duration histogram. |
| `transcode.job.run_ms` | Job execution duration histogram (finished or failed). |
| `transcode.jobs.running` / `queued` gauges | Current workload. |
| `transcode.worker.errors` counter | Worker start/status/proxy failures. |
| `analytics.api.requests` counter | Authenticated admin analytics/transcode read route requests served. |
| `bandwidth.session_bitrate_bps` histogram | Per-active-session sampled live media bitrate in bits per second (dedicated buckets: 0.5, 1, 2, 5, 10, 20 and 50 Mbps upper bounds, plus +Inf). |
| `bandwidth.combined_bitrate_bps` gauge | Combined current bitrate across active media sessions in bits per second. |
| `bandwidth.active_sessions` gauge | Active media sessions tracked by the in-memory bandwidth tracker. |

Further slices add request, playback, scan, library, auth and plugin events
with the same process.

## Validation gate

`go test ./internal/telemetry` (also run by `go test ./...` and CI) is the
machine ratchet:

1. every declared event/metric has a catalog entry with a description and
   required/optional fields;
2. every catalog event/metric is referenced by at least one non-test emitter
   under `internal/` or `cmd/` (an orphan constant fails);
3. every catalog event/metric is referenced by at least one `_test.go` file
   (an untested contract fails);
4. an emit/observe call with an undeclared name is rejected at runtime and
   counted in `telemetry.invalid`, never panics.

`go run ./cmd/conformance lint` and the existing tests remain unchanged. The
gate is intentionally in the normal Go test path so a PR cannot merge a new
analytics name with missing tests.

## Admin read API and panel

The admin-only read API is implemented under `/v1` (**D26**, **DIV-65** in
[`13-divergences.md`](13-divergences.md)); the full schemas are in
[`17-native-api.md`](17-native-api.md#analytics-and-transcode-read-api).
Every route requires `system:read` (administrators only; a native key holding
only `system:read` is sufficient, a non-administrator session is `403`, no
credential is `401`), is `GET`-only and exact/case-sensitive, and increments
`analytics.api.requests` per authenticated request that reaches its handler:

| Route | Answers |
|---|---|
| `GET /v1/analytics/overview` | Admin overview: range (`24h` default, `7d`, `30d`), activity-log plays/active users and UTF-8 UTC buckets, sessions/active streams from the in-process registry, catalog/storage/stale totals from SQLite (`stale_days` default 30), scheduler/transcode summary (failed/rejected are process-lifetime event counts), and deterministic read-only `warnings`. Optional `library` GUID and `stale_days`. |
| `GET /v1/analytics/content` | Catalog content analytics from SQLite: summary (items, movies, series, episodes, audio, bytes, runtime, watched count/percent), extremes (largest/smallest file, longest/shortest runtime, newest/oldest addition), 12 monthly additions and top-N distributions (`limit` default 10, max 50) for resolution, video/audio codec, container, genre, decade, rating, studio, actor, director and writer. Optional `library` and `media_type`. |
| `GET /v1/analytics/storage` | Storage totals and per-library summaries (`items`, movies/series/episodes/audio, bytes, watched) plus largest and smallest media items. Optional `library`. |
| `GET /v1/analytics/stale` | Paged stale media (never played by any user or last played before `now - days`): `days` default 30 (1..3650), `limit` default 50 (1..200), `offset` (0..1e6), optional `library`; returns `{generated_at, days, total, items}` ordered never-played first, then oldest played, then size. |
| `GET /v1/analytics/bandwidth` | Live in-memory per-session bytes/bitrate, combined current and since-start peak bitrate, five bitrate-band counts, active session count and `sampled_at`; `limit` default 100 (1..500) bounds `sessions`. Sessions reset on restart; no paths/IPs. |
| `GET /v1/analytics/devices` | Device roster combining `devices`, durable `sessions`, bounded recent `activity_log` and live bandwidth telemetry: device/name/app/version/user (never IP), last activity, active streams/bitrate, deterministic 0..100 health score with five components, client platform counts, active-stream codec matrix and scheduler-snapshot transcode hotspots; `limit` default 100 (1..500) and `activity_days` default 7 (1..90). |
| `GET /v1/analytics/alerts` | Threshold-only read-only alerts from recorder/scheduler snapshots: `max_queue` (default 5), `failure_ratio` (0.25), `wait_p95_ms` (5000), `capacity_pct` (90), `invalid_events` (0) emit ordered `{code,severity,message,value,threshold,unit}` objects for queue depth, failure ratio, wait p95 bucket estimate, worker capacity utilization, invalid telemetry and no-worker pending jobs; no mutation or notification. |
| `GET /v1/analytics/summary` | Recorder snapshot: `generated_at`, `counters`, `gauges`, `histograms`, `event_counts`, `invalid`, the bounded event ring window (`capacity`, `retained`, oldest/newest timestamp) and up to the newest 20 `recent_events` enriched with display names and catalog descriptions. |
| `GET /v1/analytics/events` (alias `GET /v1/analytics/history`) | Bounded chronological events (`limit` default 50, max 200; optional opaque `cursor`, `type`, inclusive `since`, exclusive `before`) as `{events, next_cursor}`. Cursors wrap the monotonic event sequence. Each event carries its catalog `description`, optional `owner_name`/`item_name` resolved from storage on read. The dashboard calls `/v1/analytics/history` because EasyPrivacy rule `/analytics/event` blocks `/events` in ad-blocked browsers; both paths share one handler and stay documented. |
| `GET /v1/analytics/histograms/{metric}` | One registered histogram (`metric`, `unit`, `count`, `sum`, `buckets`, `counts`); unknown or non-histogram metrics are `404`. |
| `GET /v1/transcode/workers` | Safe scheduler worker snapshot (`id`, `kind` local/remote/unknown, `capacity`, `used`, `reserved`, `running_jobs`, `finished_jobs`), never the remote worker URL or secret. |
| `GET /v1/transcode/jobs` | Bounded merged `jobs` (queued/starting/running/finished-held with owner + `owner_name`, item id + `item_name`, `video_codec`, `audio_codec`, `transcode_reasons`, worker id, state, cost, wait/start timestamps and durations), per-owner `owners` (`active`, `queued`, `quota` + `owner_name`) and queue `summary`; `limit` default 100, max 500, optional `state`/`owner` filters. |

The scheduler exposes `Scheduler.Snapshot()` in `internal/transcode` for this
route: a lock-consistent copy of worker capacity/usage, queue and tracked jobs
with their timing and non-sensitive stream shape (target codecs and client
transcode reasons), and per-owner counts/quota, without calling any worker or
carrying media paths, encoder arguments or output directories. The telemetry
event ring keeps only stable IDs and timings; `owner_name` and `item_name` are
resolved by the native read API from the store when responding, and event
descriptions come from the telemetry catalog. Native routes are wired through
`api.Server.Telemetry()` and `api.Server.TranscodeSnapshot()`; a nil recorder
or snapshot source still answers empty zero shapes.

The dashboard pages (`tinyfin-analytics`, `tinyfin-transcoding` and
`tinyfin-performance`, injected through the same native ConfigurationPage/shell
mechanism as the keys and plugins pages) are the UI half of this surface. The
shell now renders three menu levels: **Tinyfin → Analytics → Overview /
Transcoding / Performance** and **Tinyfin → Advanced → API keys / Plugins**. Both pages read with the stored web session
token and the MediaBrowser Authorization header (no second login, no token in a
query string), use the Jellyfin theme variables, write all dynamic values with
`textContent`, and never display secrets, media paths or tokens.

**Overview (`tinyfin-analytics`)** reads `/v1/analytics/overview`, `/content`,
`/storage` and `/stale`: KPI cards (active streams, sessions, plays, active
users, items, storage, watched/stale items, transcode running/queued), warnings,
an SVG playback-activity chart (24 hourly or 7/30 daily buckets), catalog
summary/extremes/additions, a selectable top-N distribution chart, per-library
storage table, paged stale-media table, client-side CSV exports and the shared
range/library/auto-refresh controls and loading/empty/error/403/sign-in states.

**Transcoding (`tinyfin-transcoding`)** is the dedicated transcode area: it
reads `/v1/analytics/summary`, `/v1/transcode/workers`, `/v1/transcode/jobs`,
`/v1/analytics/history` and the `transcode.job.wait_ms` and `run_ms` histogram
routes. It shows KPI cards (running/queued, owners, workers, invalid telemetry,
failed/rejected event counts, ring capacity/retained/freshness), workers,
jobs/owner quotas, filterable paged events and both histogram bar charts, with
the same explicit states and responsive/mobile layout. A Refresh button
re-fetches all routes in parallel; auto-refresh defaults to off and stops timers
while the page is hidden or unmounted. The pages state whether data is in
memory (telemetry resets on restart) or read from SQLite (`activity_log`,
`playstates`, catalog).

Live bandwidth sampling (Phase 2) instruments media byte serving in the
compatibility API: HLS segments (local files and remote-worker proxies),
progressive video/audio transcodes and direct/audio/remote stream bodies are
counted through a byte-counting `http.ResponseWriter` wrapper that never
changes bytes or status and skips error responses. The in-process
`internal/bandwidth.Tracker` keeps at most 256 sessions keyed by
`PlaySessionId` (falling back to `DeviceId`, then one unattributed bucket),
ten one-second buckets per session for a sliding ten-second bitrate window,
and removes entries idle for 30 seconds; it resets on restart. The API
samples it once a second (`bandwidth.combined_bitrate_bps`,
`bandwidth.active_sessions`, `bandwidth.session_bitrate_bps`) and advances the
since-start combined peak without requiring a read.

**Performance (`tinyfin-performance`)** is the live performance page: it reads
`/v1/analytics/bandwidth`, `/v1/analytics/devices` and `/v1/analytics/alerts`
and shows bandwidth KPI cards (active sessions, combined/peak bitrate),
per-session bitrate chart and bitrate-band bars, active session rows, device
health table with component breakdown, platform counts, codec matrix,
transcode hotspots and severity-coded alerts, with loading/empty/error-with-
Retry/403/sign-in states, manual refresh and opt-in auto-refresh.

Alerts are threshold-only and read from what already exists: scheduler queue
depth, process-lifetime finished/failed event ratio, the wait-ms histogram p95
bucket estimate (overflow uses the mean), total worker capacity reservation
percentage across positive CPU/GPU capacities, invalid telemetry calls, and
pending jobs with zero workers. Defaults are `max_queue=5`,
`failure_ratio=0.25`, `wait_p95_ms=5000`, `capacity_pct=90`,
`invalid_events=0`; all are optional validated query parameters and echoed in
the response. There is no alert persistence, notification, acknowledgement or
history.

Limitations of the current surface: the recorder, scheduler snapshot and live
bandwidth tracker are in-process only, so restarting the server clears
counters, histograms, the event ring, per-session bytes/bitrates and the
since-start peak; overview plays/active-users use `activity_log` playback-start
rows (no per-session duration/bitrate history), catalog distributions read JSON
columns on demand and are capped per dimension, stale/played counts aggregate
across all users, `date_created` is the item add date, and there is no persisted
`playback_history`/`transcode_history`/daily snapshot yet (Phase 1/2). Device
activity-log counts are user-scoped because activity-log rows carry no device
id; codec matrix and transcode hotspots describe only currently live streams
and scheduler jobs, not history. All three pages are read-only and require
`system:read` (administrator access).

## Reference standards and optional external gates

The default gate is the in-process Go test above and the recorder has no
external service dependency. For naming and future OTLP export, the references
are [OpenTelemetry Semantic Conventions](https://github.com/open-telemetry/semantic-conventions)
and, if a schema registry/live-check gate is wanted later,
[OpenTelemetry Weaver](https://github.com/open-telemetry/weaver)
(`weaver registry check` / `live-check`). A JSON Schema/AJV or `buf lint` /
`buf breaking` gate is an option if events ever become a cross-project
contract. Those are not in the default build; adopting one requires its own
decision and divergence entry.
