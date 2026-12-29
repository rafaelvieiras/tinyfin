# 23 — Transcode scheduler and workers

This document is the functional spec and decision record (**D24**) for moving
transcode execution out of the API request path without giving up the
single-binary default. It replaces the process-wide job cap of `DIV-62` with a
scheduler that admits jobs against worker capacity and per-user fairness. The
capacity model is deliberately a small seam so weighted cost accounting
(Phase 4 follow-up) changes `EstimateCost` and worker capacity, not the
protocol or the API handlers.

## Roles

- **API/metadata role** owns playback decisions, HLS routes, session and
  accounting state, and the **scheduler**. It never runs an HLS transcode in a
  split deployment.
- **Transcode worker role** owns a `jellyfin-ffmpeg` subprocess and its job
  output directory for each leased job. Workers are deliberately stateless
  across jobs: a job's directory and process belong to one worker, and a
  restarted client starts a new job when its old worker is gone.
- **Embedded local worker**: when `-transcode-workers` is empty, the API
  process registers one in-process worker over the same interface. This keeps
  the default single-binary deployment unchanged and needs no network or secret.
- **Remote worker**: `tinyfin -transcode-worker` serves the internal worker
  protocol over HTTP. Multiple workers can be configured with a
  comma-separated `-transcode-workers` list (`TINYFIN_TRANSCODE_WORKERS`).
  The deployment shares the media tree with the API; the worker's output
  directory stays local to the worker, and the API proxies playlist/segment
  bytes from it. If none of the configured URLs answer at startup, the API
  logs a warning and falls back to the embedded local worker so the server
  still serves media.

## Capacity model (prepared for weighted cost)

Each worker advertises a capacity and each job has a cost:

```text
Capacity{CPU, GPU}   worker total budget
Cost{CPU, GPU}       estimated cost of one job
```

The cost estimator charges `CPU=1` for every job and `GPU=1` when the request
selects a hardware encoder or decoder through its `Encoding` settings
(`hardwareEncodeSelection` or `hardwareDecodeSelection`); software, copied
video, audio-only and copy jobs cost `CPU=1, GPU=0`. The GPU charge is decided
at admission from the configured path, before the per-job host check can fall
back to software, so a hardware-capable request cannot bypass the GPU budget;
`CPU=1` remains charged so a software fallback stays accounted for. A worker's
default CPU capacity is its available CPU count (`runtime.NumCPU()`),
configurable with `-transcode-capacity-cpu`/`TINYFIN_TRANSCODE_CAPACITY_CPU`;
GPU capacity is configured separately
(`-transcode-capacity-gpu`/`TINYFIN_TRANSCODE_CAPACITY_GPU`, default `0`). A
positive GPU capacity is the number of hardware-path jobs the pool admits at
once; a negative capacity means unlimited (tests and explicit operators only).
When every worker advertises GPU capacity `0` (the default), GPU accounting is
off and hardware-capable jobs keep the legacy `CPU=1, GPU=0` admission, so
enabling hardware acceleration without configuring a GPU budget does not reject
every transcode; set a non-zero GPU capacity to enforce the GPU limit. Capacity
is per worker, never a global number of jobs: adding a worker adds its capacity
to the pool. The values are computed once when the process starts (the local
worker reads `runtime.NumCPU()` and the configured GPU units); they are not
recomputed dynamically against the encoding settings, GPU devices or other host
processes.

A job is admitted only when a worker has free capacity for its `Cost`:

- Capacity is reserved atomically before the worker starts the job.
- When `ffmpeg` exits, its compute capacity is released immediately even though
  its output directory remains available for the idle window.
- If the worker failed to start the job, the reservation is released and the
  request fails cleanly.
- The seam for weighted accounting is `transcode.EstimateCost(Request) Cost`
  plus worker capacities; later estimates can charge more CPU units, more GPU
  units or resolution/codec-weighted costs for software 4K/HDR without changing
  the scheduler API.

## Fair admission and quotas

- `-transcode-max-per-user` (`TINYFIN_TRANSCODE_MAX_PER_USER`, default `3`,
  negative disables the quota) bounds the number of **running** jobs an owner
  may hold in the pool. Finished files still being served do not consume the
  quota.
- The wait queue is fair across owners: dispatcher order is round-robin over
  owners with queued jobs, FIFO within one owner. One user with many open
  tabs or rapid channel changes cannot consume every free slot ahead of other
  users.
- A request that cannot be admitted waits up to `-transcode-queue-timeout`
  (`TINYFIN_TRANSCODE_QUEUE_TIMEOUT`, default `15s`). The handler uses the
  HTTP request context while waiting; a client that disconnects leaves the
  queue. Timeout or a full/unavailable worker returns a busy error that the
  HLS handler maps to `503 Service Unavailable`, never by stopping another
  user's active stream.
- There is no active-stream eviction. Abandoned jobs are cleaned up by the
  normal idle watchdog (`playback.encodings.R3`: 60 s without requests,
  measured on the reference) and by `Stopped`/`DELETE`/`ActiveEncodings`
  stop paths. The scheduler also drops a job's bookkeeping when the idle
  window closes so remote workers cannot leak map entries.

## Job replacement and routing

The job key remains the deterministic `item + device + session + stream
parameters` key (`playback.hls`). Starting the same key replaces the old job
and frees its reservation before admitting the new one (seek, track switch,
reconnect). The scheduler keeps the key -> worker/job mapping so every later
playlist and segment request for that key is routed to the owning worker.
If a remote worker is unreachable or its job disappears, the mapping is
dropped and the next request starts a new job at that segment position.

## Worker HTTP protocol (internal, versioned)

The worker listener is not part of the Jellyfin-compatible surface and is not
mounted on the API listener. The worker role refuses to start without a
non-empty `-transcode-secret` (`TINYFIN_TRANSCODE_SECRET`), and the API requires
the same secret when `-transcode-workers` is set; the API sends it as
`Authorization: Bearer <secret>`. Compare secrets in constant time and never
log them. Routes (all under `/internal/transcode/v1`):

| Method and path | Purpose |
|---|---|
| `GET /capacity` | Advertised `{id, capacity:{cpu,gpu}}`; the API queries it when creating a remote worker. |
| `POST /jobs/{key}` | Start (or replace) the job from a JSON `transcode.Request`; returns `201` or an error JSON. |
| `POST /jobs/{key}/touch` | Refresh the idle timer for the job. |
| `POST /jobs/{key}/watch` | Body `{clientTicks}`; update the throttler's client position. |
| `GET /jobs/{key}/status?ext=ts` | `{sessionId, done, error, written}` for the requested extension. |
| `GET /jobs/{key}/playlist` | `main.m3u8` bytes once present, `404` before that. |
| `HEAD|GET /jobs/{key}/files/{name}` | Existence check or file bytes; `Range` and `HEAD` are forwarded for media segments. |
| `DELETE /jobs/{key}` | Stop the process and remove its directory; `204` even if absent. |

The API proxies `Range`/`If-Range`/content headers and streams bodies, so media
bytes do not have to live on a shared output filesystem. The shared requirement
remains the media input tree (`docs/03`). Worker startup sweeps its own output
directory and shutdown stops all leased jobs.

## Configuration

| Flag | Env | Default | Meaning |
|---|---|---|---|
| `-transcode-workers` | `TINYFIN_TRANSCODE_WORKERS` | empty | Comma-separated worker base URLs. Empty registers the embedded local worker. |
| `-transcode-secret` | `TINYFIN_TRANSCODE_SECRET` | empty | Shared bearer secret for remote workers; required when workers are configured remotely. Never printed. |
| `-transcode-capacity-cpu` | `TINYFIN_TRANSCODE_CAPACITY_CPU` | `0` (auto `NumCPU`) | CPU units of the embedded local worker or of a `-transcode-worker` process; remote workers advertise their own value (`<0` unlimited). |
| `-transcode-capacity-gpu` | `TINYFIN_TRANSCODE_CAPACITY_GPU` | `0` | GPU units of the embedded local worker or worker process (`<0` unlimited). `0` on every worker disables GPU cost accounting; a positive value caps concurrent hardware-path jobs (e.g. `10` on a shared Quadro P2000). |
| `-transcode-max-per-user` | `TINYFIN_TRANSCODE_MAX_PER_USER` | `3` | Running jobs per owner (`<0` unlimited). |
| `-transcode-queue-timeout` | `TINYFIN_TRANSCODE_QUEUE_TIMEOUT` | `15s` | Maximum admission wait before `503`. |
| `-transcode-worker` | `TINYFIN_TRANSCODE_WORKER` | false | Run the worker HTTP role instead of the API role. |
| `-transcode-worker-addr` | `TINYFIN_TRANSCODE_WORKER_ADDR` | `127.0.0.1:8097` | Worker listener address. |
| `-transcode-worker-id` | `TINYFIN_TRANSCODE_WORKER_ID` | `worker` | Reported worker identifier. |

## History seam

The scheduler keeps no database dependency. It exposes a narrow lifecycle callback
(`SchedulerConfig.OnHistory` and `AddOnHistory(func(HistoryEvent))`) that receives a
`HistoryEvent` for each state transition — queued, started, finished, failed, stopped or
rejected — with the job key, owner/device/item/worker ids, CPU/GPU cost, target codecs,
transcode reasons, wait/run milliseconds and enqueued/started/finished timestamps. Callbacks
run outside the scheduler locks with a copied reason slice so a slow or failing consumer never
blocks admission or violates lock ordering; nil is a no-op. The API layer wires the callback to
`storage.AnalyticsHistoryStore.UpsertTranscodeHistory` (one row per job key, latest state),
logs storage errors without failing the job, and records cleanup stops of already-finished jobs
without overwriting their terminal state. Details and retention are in
[`24-telemetry-analytics.md`](24-telemetry-analytics.md) (Phase 1, **D28**, **DIV-66**).

## Known gaps in this slice

- Progressive direct stream/audio requests (`StreamAudio`/`StreamVideo`) and
  key-frame probing still use an in-process `transcode.Manager`; they are not
  routed through the worker protocol yet. HLS and audio HLS jobs are.
- Worker discovery is a static configured list. Registration/heartbeat in a
  shared session store is the next scale-mode step; protocol routes are
  versioned so that can be added without changing the job data plane.
- There is no automatic worker health eviction or cross-worker failover yet: a
  dead worker's running jobs fail and release their reservation, but the worker
  stays in the configured list until the API restarts. If no configured remote
  worker is reachable at API startup the server logs a warning and uses the
  embedded local worker.
- The reference has no scheduler, worker role, quota or admission queue. This
  is recorded in [`docs/13-divergences.md`](13-divergences.md)
  (`DIV-62`/`DIV-63`); all Jellyfin wire responses stay unchanged.
