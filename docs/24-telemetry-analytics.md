# 24 — Telemetry and analytics

Tinyfin exposes an admin analytics surface: an administrator can read server
activity, transcode queue/workload and worker health through the admin-only
`/v1` read API below, and read-only dashboard pages injected into the web
administration UI (`tinyfin-analytics`, `tinyfin-playback`, `tinyfin-content`,
`tinyfin-storage`, `tinyfin-transcoding` and `tinyfin-performance`, see
[`17-native-api.md`](17-native-api.md) and **D31**/**DIV-69**) render it. This document fixes the data contract, bounded-memory recorder, read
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
  (histogram metrics use the shared millisecond buckets by default; `MetricDef.Bounds`
  overrides them for another unit such as bitrate);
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
| `playback.session.started` | A client reported `/Sessions/Playing` for an item (`Owner`, `DeviceID`, `ItemID`; `result` carries the play method). |
| `playback.session.stopped` | A client reported `/Sessions/Playing/Stopped` for an item (`Owner`, `DeviceID`, `ItemID`; `result` is `completed`, `incomplete` or `failed`). |
| `analytics.snapshot.recorded` | The daily library snapshot pass recorded rows for the UTC day. |
| `analytics.history.pruned` | Expired playback, transcode and library-snapshot rows were deleted (`reason` carries the per-table deleted counts). |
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
| `GET /v1/analytics/overview` | Admin overview: range (`24h` default, `7d`, `30d`, `90d`), activity-log plays/active users and UTF-8 UTC buckets, sessions/active streams from the in-process registry, catalog/storage/stale totals from SQLite (`stale_days` default 30), scheduler/transcode summary (failed/rejected are process-lifetime event counts), and deterministic read-only `warnings`. Optional `library` GUID and `stale_days`. |
| `GET /v1/analytics/content` | Catalog content analytics from SQLite: summary (items, movies, series, episodes, audio, bytes, runtime, watched count/percent), extremes (largest/smallest file, longest/shortest runtime, newest/oldest addition), 12 monthly additions and top-N distributions (`limit` default 10, max 50) for resolution, video/audio codec, container, genre, decade, rating, studio, actor, director and writer. Optional `library` and `media_type`. |
| `GET /v1/analytics/content-insights` | Deeper content analytics (`limit` default 20 max 100, snapshot `days` default 90 max 365, optional `library`): bounded movie and series treemap blocks with totals/omitted counts (series aggregated from episodes), movie rating scatter omitting unrated titles, growth trend from `library_snapshot_daily` (`empty`/`insufficient`/`ok` status, per-day totals, first/last delta, `estimated_daily_bytes` only with at least two distinct snapshot days), per-day resolution/video_codec quality evolution with profile-missing days marked, and a bounded audio coverage block (Audio totals, top audio codec/container/genre/decade and `top_items` bounded by `limit`). Additive `primary_image_tag`/`primary_image_item_id` fields appear on movie/series/rating blocks and audio top items. No media paths or secrets. |
| `GET /v1/analytics/storage` | Storage totals and per-library summaries (`items`, movies/series/episodes/audio, bytes, watched) plus largest and smallest media items. Optional `library`. |
| `GET /v1/analytics/stale` | Paged stale media (never played by any user or last played before `now - days`): `days` default 30 (1..3650), `limit` default 50 (1..200), `offset` (0..1e6), optional `library`; returns `{generated_at, days, total, items}` ordered never-played first, then oldest played, then size. |
| `GET /v1/analytics/bandwidth` | Live in-memory per-session bytes/bitrate, combined current and since-start peak bitrate, five bitrate-band counts, active session count and `sampled_at`; `limit` default 100 (1..500) bounds `sessions`. Sessions reset on restart; no paths/IPs. |
| `GET /v1/analytics/devices` | Device roster combining `devices`, durable `sessions`, bounded recent `activity_log` and live bandwidth telemetry: device/name/app/version/user (never IP), last activity, active streams/bitrate, deterministic 0..100 health score with five components, client platform counts, active-stream codec matrix and scheduler-snapshot transcode hotspots; `limit` default 100 (1..500) and `activity_days` default 7 (1..90). |
| `GET /v1/analytics/alerts` | Threshold-only read-only alerts from recorder/scheduler snapshots: `max_queue` (default 5), `failure_ratio` (0.25), `wait_p95_ms` (5000), `capacity_pct` (90), `invalid_events` (0) emit ordered `{code,severity,message,value,threshold,unit}` objects for queue depth, failure ratio, wait p95 bucket estimate, worker capacity utilization, invalid telemetry and no-worker pending jobs; no mutation or notification. |
| `GET /v1/analytics/activity` | Persisted playback activity from `playback_history`: range buckets (`24h`/`7d`/`30d`/`90d`) and paged session history with resolved owner/device/item names, play method, position/runtime/duration seconds and completed flag; optional `library`, `limit` and `offset`. |
| `GET /v1/analytics/summary` | Recorder snapshot: `generated_at`, `counters`, `gauges`, `histograms`, `event_counts`, `invalid`, the bounded event ring window (`capacity`, `retained`, oldest/newest timestamp) and up to the newest 20 `recent_events` enriched with display names and catalog descriptions. |
| `GET /v1/analytics/events` (alias `GET /v1/analytics/history`) | Bounded chronological events (`limit` default 50, max 200; optional opaque `cursor`, `type`, inclusive `since`, exclusive `before`) as `{events, next_cursor}`. Cursors wrap the monotonic event sequence. Each event carries its catalog `description`, optional `owner_name`/`item_name` resolved from storage on read. The dashboard calls `/v1/analytics/history` because EasyPrivacy rule `/analytics/event` blocks `/events` in ad-blocked browsers; both paths share one handler and stay documented. |
| `GET /v1/analytics/histograms/{metric}` | One registered histogram (`metric`, `unit`, `count`, `sum`, `buckets`, `counts`); unknown or non-histogram metrics are `404`. |
| `GET /v1/transcode/workers` | Safe scheduler worker snapshot (`id`, `kind` local/remote/unknown, `capacity`, `used`, `reserved`, `running_jobs`, `finished_jobs`), never the remote worker URL or secret. |
| `GET /v1/transcode/jobs` | Bounded merged `jobs` (queued/starting/running/finished-held with owner + `owner_name`, item id + `item_name`, `video_codec`, `audio_codec`, `transcode_reasons`, worker id, state, cost, wait/start timestamps and durations), per-owner `owners` (`active`, `queued`, `quota` + `owner_name`) and queue `summary`; `limit` default 100, max 500, optional `state`/`owner` filters. |
| `GET /v1/transcode/history` | Paged persisted transcode lifecycle history from `transcode_history`: `limit` default 50 (1..200), `offset`, optional `state`/`owner` filters, resolved owner/device/item names, worker id, codecs/reasons, cost, wait/run milliseconds and timestamps. |
| `GET /v1/transcode/stats` | Persisted aggregates for jobs enqueued in `range` (`24h` default, `7d`, `30d`, `90d`): `total`, `states` plus finished/failed/stopped/rejected counters, distinct `workers`, nearest-rank `wait_ms`/`run_ms` p50/p95 with sample counts (null percentiles at zero samples), and bounded top owners/items with names resolved on read. |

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

## Phase 1 persistent history

Phase 1 adds three bounded SQLite tables (migration `0076_analytics_history.sql`,
**D28**, **DIV-66**) so playback activity, transcode outcomes and library growth survive a
restart without growing forever. The tables store identifiers and counters only — never media
paths, URLs, credentials, tokens, request bodies or remote IPs — and display names are resolved
from the current account/device/item/library rows when a read route answers.

| Table | One row per | Bounded fields | Fixed retention |
|---|---|---|---|
| `playback_history` | play session (`play_session_id` primary key) | device/user/item ids, play method, position/runtime ticks, started/last-activity/ended timestamps, completed flag | 90 days by `started_at` |
| `transcode_history` | job (`job_key` primary key) | owner/device/item/worker ids, latest state (`queued`, `started`, `finished`, `failed`, `stopped`, `rejected`), CPU/GPU cost, codecs, reasons, wait/run ms, enqueued/started/finished timestamps | 90 days by `enqueued_at` |
| `library_snapshot_daily` | `(UTC day, library)` primary key | item count, total bytes, watched item count, nullable bounded resolution/video_codec JSON profiles (migration 0077) | 365 days by `snapshot_date` |

- **Playback recording.** `POST /Sessions/Playing` inserts or updates the session row,
  `/Sessions/Playing/Progress` refreshes its position and last activity, and
  `/Sessions/Playing/Stopped` marks the end and completion without changing any existing
  playstate/activity-log semantics. A missing `PlaySessionId` falls back to a deterministic
  derived key, and overlong identifiers are deterministically hashed. Each start and stop emits
  `playback.session.started` / `playback.session.stopped` (real emission is asserted by Go
  tests). Storage failures are logged and never fail the client report.
- **Transcode recording.** `internal/transcode` stays independent of storage: the scheduler
  defines a narrow `HistoryEvent` callback (`SchedulerConfig.OnHistory` / `AddOnHistory`) and
  emits queued, started, finished, failed, stopped and rejected updates outside its locks with
  the job key, owner/device/item/worker ids, cost, codecs, reasons, wait/run timings and
  timestamps. The API layer's `OnHistory` callback maps each update onto
  `UpsertTranscodeHistory`; the primary key keeps one row per job across its lifecycle, and
  cleanup stops of an already-finished job do not overwrite its terminal state. Storage errors
  are logged and never affect scheduling.
- **Daily library snapshots.** At server construction (before requests are served) and once a
  day in the server's bounded background loop (cancelled and waited for on `Shutdown`), the API
  calls `AnalyticsLibraries` once and writes every library's row for the current UTC day
  (`YYYY-MM-DD`) with an upsert. The pass is a bounded aggregate, never a concurrent
  full-catalog scan, and emits `analytics.snapshot.recorded`. The same startup/daily pass
  applies the three retention windows and emits `analytics.history.pruned`. The job is not
  listed in `GET /ScheduledTasks` (the reference task list stays unchanged).
- **Snapshot quality profiles (Phase 3, migration `0077_library_snapshot_profiles.sql`).**
  Two nullable JSON columns, `resolution_profile` and `video_codec_profile`, extend
  `library_snapshot_daily` so rows written by migration 0076 survive unchanged. The snapshot
  writer calls `AnalyticsLibraryProfiles` once for all libraries (two bounded aggregate SQL
  queries using a per-library window function, top 8 values per dimension per library) and
  stores compact `{value: item_count}` objects; newly written rows always store an explicit
  object (at least `{}`), while `NULL` marks old/pre-profile rows. The content-insights route
  aggregates the stored counts per day and scope, marks days whose rows have no profile data
  as `profile_missing`, and reports `libraries_with_profile`/`libraries_without_profile` so
  partial coverage is visible. Profiles include only video-bearing media leaf types
  (Movie/Episode/Video/MusicVideo); audio-only libraries record an explicit empty profile.
- **Partial-history and growth semantics.** `GET /v1/analytics/content-insights` exposes
  the daily snapshots in a bounded window (`days`, default 90, max 365): `empty` when no
  snapshot day exists, `insufficient` when only one distinct snapshot day exists (with the
  UI stating "Need at least two daily snapshots to show a trend"), and `ok` when two or more
  days exist. `estimated_daily_bytes` is a descriptive integer rate
  `(last.total_bytes - first.total_bytes) / elapsed UTC days` and is `null` unless the scope
  has at least two distinct snapshot days; there are no forecasts, ROI claims or long-range
  projections. Days that predate profile capture (or have no stored profile) are marked
  distinctly rather than filled with fabricated values.
- **Read shapes and guards.** `GET /v1/analytics/activity` returns zero-filled range buckets and
  a newest-first paged history; `GET /v1/transcode/history` pages newest-first; and
  `GET /v1/transcode/stats` computes nearest-rank percentiles over explicit sample sets and
  returns `null` `p50_ms`/`p95_ms` with `samples: 0` when there is no data, with top lists
  capped at 5. `GET /v1/analytics/content-insights` bounds every block by `limit` (default 20,
  max 100) and snapshot `days` (default 90, max 365), caps quality buckets at 8 per dimension,
  and reports `[]`/zero/null shapes rather than fabricated data when a scope is empty. Every
  route validates range/enum/limit/offset/days filters and rejects unsafe owner or library
  input with `400 validation`; all increment `analytics.api.requests` and require
  `system:read`. Exact shapes are in [`17-native-api.md`](17-native-api.md#analytics-and-transcode-read-api).

The dashboard pages (`tinyfin-analytics`, `tinyfin-playback`,
`tinyfin-content`, `tinyfin-storage`, `tinyfin-transcoding` and
`tinyfin-performance`, injected through the same native ConfigurationPage/shell
mechanism as the keys and plugins pages) are the UI half of this surface. The
shell renders three menu levels: **Tinyfin → Analytics → Overview / Playback /
Content / Storage & quality / Transcoding / Performance** and **Tinyfin →
Advanced → API keys / Plugins**. The pages read with the stored web session
token and the MediaBrowser Authorization header (no second login, no token in a
query string), share helpers/styles from `tinyfin-analytics-common.js`, use the
Jellyfin theme variables, write all dynamic values with `textContent`, and
never display secrets, media paths or tokens. Cached page views refresh again
when re-shown.

**Overview (`tinyfin-analytics`)** is the condensed quick-read dashboard: shared
range/library/auto-refresh controls, `/v1/analytics/overview` plus
`/v1/analytics/storage` (library selector options only), KPI cards (active
streams, sessions, plays, active users, items, storage, watched/stale items,
transcode running/queued), warnings, an SVG playback-activity chart (24 hourly
or 7/30/90 daily buckets), and an **At a glance** link grid to Playback,
Content, Storage & quality, Transcoding and Performance using summary values
from the overview payload. It renders no tables, treemaps, history, stale lists
or snapshot charts.

**Playback (`tinyfin-playback`)** reads `/v1/analytics/activity`,
`/v1/analytics/stale` and `/v1/analytics/storage` (options only): activity KPI
cards (sessions, completed sessions, completion %, range), persisted-session
chart, paged playback-history table (resolved names, method, position,
duration, completed, item thumbnail, Load more, CSV) and paged stale-media
section (30/90/180/365-day select, thumbnails, Load more, CSV).

**Content (`tinyfin-content`)** reads `/v1/analytics/content`,
`/v1/analytics/content-insights?limit=20&days=1` and `/v1/analytics/storage`
(options only): catalog summary/extremes/additions, media-type and selectable
top-N distribution chart, movie/series treemaps with accessible table
fallbacks, movie rating scatter with table fallback, audio coverage with a
top-items list (album-art covers) and per-block CSV exports (`content`,
`insights-movies`, `insights-series`, `insights-ratings`, `insights-audio`).

**Storage & quality (`tinyfin-storage`)** reads `/v1/analytics/storage` (initial
unfiltered call supplies library options; a selected library refetches storage
with `library=`) and `/v1/analytics/content-insights?limit=1&days=90`: storage
cards/extremes/per-library table with CSV, snapshot growth chart with explicit
coverage and "Need at least two daily snapshots" for insufficient history plus
a daily-rate estimate label and table/CSV, and quality evolution stacked
charts marking profile-missing days plus table/CSV.

**Artwork across the focused pages** uses additive `primary_image_tag` and
`primary_image_item_id` payload fields on content/storage extremes, movie/
series/rating blocks, stale items, playback history and audio `top_items`
(own Primary image or Episode/Season → Series / Audio → MusicAlbum inheritance;
empty stored tag exposed as `"1"`; absent image omits both fields; no paths).
The UI loads the existing unauthenticated
`GET /Items/{id}/Images/Primary?tag=…&fillWidth=…&fillHeight=…&quality=85`
route in fixed 96×144 poster or 96×96 audio boxes with `loading="lazy"`,
`decoding="async"`, decorative `alt=""`, a neutral placeholder for missing
artwork and an `onerror` fallback; no token or Authorization header is added to
image URLs. Artwork support adds no `/v1` route, migration, background job,
default or telemetry catalog name; `analytics.api.requests` continues to count
only existing `/v1` reads, and image requests hit the existing compatibility
route.

**Transcoding (`tinyfin-transcoding`)** is the dedicated transcode area: it
reads `/v1/analytics/summary`, `/v1/transcode/workers`, `/v1/transcode/jobs`,
`/v1/transcode/stats`, `/v1/transcode/history`, `/v1/analytics/history` and
the `transcode.job.wait_ms` and `run_ms` histogram routes. It shows KPI cards
(running/queued, owners, workers, invalid telemetry, failed/rejected event
counts, ring capacity/retained/freshness), workers, jobs/owner quotas, a
range-filtered persisted stats block (state totals, wait/run p50/p95 with
sample counts, top owners/items), a filterable paged persisted history table
(state/owner filters, Load more), filterable paged events and both histogram
bar charts, with the same explicit states and responsive/mobile layout. A
Refresh button re-fetches all routes in parallel; auto-refresh defaults to off
and stops timers while the page is hidden or unmounted. The pages state
whether data is in memory (live telemetry resets on restart) or read from
SQLite (`playback_history`, `transcode_history`, `library_snapshot_daily`,
`activity_log`, `playstates`, catalog).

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
rows while per-session playback history lives in `playback_history` and is
exposed by `/v1/analytics/activity`; catalog distributions read JSON columns on
demand and are capped per dimension; stale/played counts aggregate across all
users; `date_created` is the item add date; library snapshots are stored per
UTC day with a 365-day window and read through
`/v1/analytics/content-insights` (growth requires at least two distinct
snapshot days for an estimate; one day is reported as insufficient rather than
trended; old 0076 rows and days without stored profiles are marked
profile-missing; snapshot profiles are bounded top-8 per library and quality
output tops at 8 buckets per day). Content insights treemaps, rating scatter
and audio top lists are bounded by `limit` and the per-library profiles cover
video-bearing media only, so audio coverage is explicitly limited to Audio
items in scope and is not a whole-catalog count; rating scatter omits unrated
movies and reports their count. Device activity-log counts are user-scoped
because activity-log rows carry no device id; codec matrix and transcode
hotspots describe only currently live streams and scheduler jobs, not history.
All six pages are read-only and require `system:read` (administrator access).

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
