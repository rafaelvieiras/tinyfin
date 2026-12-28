# 24 — Telemetry and analytics

Tinyfin exposes an admin analytics surface: an administrator can read server
activity, transcode queue/workload and worker health through the admin-only
`/v1` read API below, and a read-only dashboard panel injected into the web
administration UI (`tinyfin-analytics`, see [`17-native-api.md`](17-native-api.md))
renders it. This document fixes the data contract, bounded-memory recorder, read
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
  `Gauge(MetricName, value, labels...)` and `Observe(MetricName, seconds, labels...)`;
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
| `transcode.jobs.running` / `queued` gauges | Current workload. |
| `transcode.worker.errors` counter | Worker start/status/proxy failures. |
| `analytics.api.requests` counter | Authenticated admin analytics/transcode read route requests served. |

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

The dashboard page (`tinyfin-analytics`, injected through the same native
ConfigurationPage/shell mechanism as the keys and plugins pages) is the UI
half of this same feature: a read-only monitoring panel reachable from
**Tinyfin → Advanced → Analytics** in the real jellyfin-web dashboard chrome.
It reads only these five routes with the stored web session token and the
MediaBrowser Authorization header (no second login, no token in a query
string), renders with the Jellyfin theme variables and never displays secrets,
tokens or media paths. All values are written with `textContent`.

The panel presents an overview (running/queued jobs, owners, worker count,
telemetry invalid count, event-ring capacity/retained/freshness), a workers
table (id, kind, CPU/GPU capacity, used, reserved, running/finished jobs), a jobs
section (summary counts, job rows with owner/item names and IDs, transcode
mode/codecs/reasons, worker/state/wait/run, owner quotas with `null` as
unlimited, truncated warning), a filterable event list with readable event
titles, raw names and catalog descriptions, owner/item names and IDs paged
through `next_cursor` with Load more, and a CSS bar chart for the
`transcode.job.wait_ms` histogram with bucket labels and counts plus sample and
total-wait figures. A Refresh button re-fetches all five routes in parallel, and
an explicit auto-refresh toggle with interval selection defaults to off and
stops timers while the page is hidden or unmounted. The header states that
telemetry is in memory and resets when the server restarts.

Loading, empty, error-with-Retry, missing-session sign-in and 403 forbidden
states are explicit; one endpoint failing shows an error in that section only
and leaves the other sections rendered. The layout is responsive (tables
collapse into labelled cards below 1100px, no horizontal overflow at desktop or
~390px mobile), uses semantic headings/tables/labels and
`prefers-reduced-motion`-safe CSS, and has no chart dependency and no mutations
(no confirmation dialogs).

Limitations of the current surface: the recorder and scheduler snapshot are
in-process only, so restarting the server clears counters, histograms and the
event ring; the overview's recent events are bounded by the ring (newest 20 in
the summary), the events list is paged from that ring and the jobs view is a
bounded snapshot rather than history; only the `transcode.job.wait_ms` histogram
is plotted; and the page is read-only, requiring `system:read` (administrator
access).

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
