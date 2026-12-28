# 24 — Telemetry and analytics

Tinyfin reserves an admin analytics surface: an administrator will later see
server activity, transcode queue/workload, worker health, playback and request
behavior in one detailed view injected into the web administration UI. The UI
is **not implemented in this slice**. This document fixes the data contract,
bounded-memory recorder and validation gate so every new implementation is
born with the data the panel will need.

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
  events, safe to read while other goroutines emit;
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

## Future admin API and panel

The panel will read an admin-only `/v1` route set (proposed
`GET /v1/analytics/summary`, `/v1/analytics/events`, `/v1/analytics/histograms`)
requiring `system:read` and returning `Snapshot` views, with pagination and a
retention window. The route, scopes and dashboard page are explicitly deferred;
when added they must carry their own authentication tests and `docs/13`
section C entry.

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
