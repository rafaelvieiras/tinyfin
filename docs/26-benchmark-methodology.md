# 26 - Benchmark methodology

`cmd/tfbench` is the repeatable benchmark harness for Tinyfin. It runs the real
`tinyfin` binary against generated synthetic media, drives real authentication,
PlaybackInfo, direct-play byte streams and HLS requests, and records timing,
throughput, process resource and scheduler behavior. This document fixes what
the harness measures, how scenarios and fixtures are built, how results are
compared with a baseline, and what the harness deliberately does not claim.

The harness is Go, uses the repository's own packages for storage seeding and
password hashing (its existing bcrypt dependency, as `cmd/e2eseed` does) and the
standard library for everything else, and adds no dependency to the project. It is not a CI correctness gate: `go test ./...`
covers its parsers, seeding, metrics and environment recording plus a
skip-gated smoke test, while formal benchmark runs happen on a controlled host.

## Goals

- Compare Tinyfin revisions on the same workload without depending on a
  developer's media library, drive layout or personal configuration.
- Exercise the production playback paths (`docs/07`): Direct Play, Remux,
  Direct Stream, HLS transcode, audio transcode and the transcode scheduler /
  worker protocol (`docs/23`).
- Make resource cost visible per role: API process, optional remote worker
  process and child `ffmpeg` processes, with CPU time, peak RSS and leftover
  state.
- Produce machine-readable JSON for baselines and a human-readable Markdown
  summary, and fail loudly on behavioral invariants (leftover work directories
  or processes, quota violations, unexpected `503`, slow stop cleanup).
- Never put credentials, tokens, hostnames, IP addresses, personal paths or
  real media titles into committed files or the JSON/Markdown artifacts.

## Commands

Run from the repository root. Output files are written to the paths given by
`-out` and `-summary`; keep generated results outside the commit (or remove
them) because they contain measured host numbers.

```sh
# List the available scenarios and their one-line meaning
go run ./cmd/tfbench -list

# Check dependencies and see the concise flag help
go run ./cmd/tfbench -help

# Full matrix, writing JSON and Markdown artifacts
go run ./cmd/tfbench \
  -ffmpeg ffmpeg -ffprobe ffprobe \
  -out <results.json> -summary <summary.md>

# A single scenario or a subset
go run ./cmd/tfbench -scenarios direct-play,remux,transcode-h264,stop-cleanup \
  -out <subset.json> -summary <subset.md>

# Compare a new run against a saved baseline (report only, exit 0)
go run ./cmd/tfbench -scenarios all -baseline <baseline.json> \
  -threshold 20 -out <current.json> -summary <current.md>

# Same comparison, failing (exit 1) when any compared metric grows more than 20%
go run ./cmd/tfbench -scenarios all -baseline <baseline.json> \
  -threshold 20 -check -out <current.json> -summary <current.md>

# Use an already built binary instead of building ./cmd/tinyfin into a temp dir
go run ./cmd/tfbench -tinyfin-bin <path-to-tinyfin> -scenarios direct-play
```

Useful flags:

| Flag | Default | Meaning |
|---|---|---|
| `-scenarios` | `all` | Comma-separated scenario names, or `all`. |
| `-list` | false | Print scenario names and descriptions, then exit. |
| `-ffmpeg`, `-ffprobe` | `ffmpeg`, `ffprobe` | Tool paths, resolved on `$PATH` when bare names. |
| `-tinyfin-bin` | build | Existing `tinyfin` binary; otherwise `./cmd/tinyfin` is built into the temp run directory. |
| `-fixture-duration` | `8s` | Duration of normal synthetic fixtures. |
| `-long-fixture-duration` | `60s` | Duration of the long scheduler/zapping fixture. |
| `-segment-length` | `2` | HLS segment length in seconds requested from the profile. |
| `-max-segments` | `4` | Maximum media segments fetched per generic HLS playback scenario (`0` = all). |
| `-out` | `tfbench-results.json` | JSON result path (empty skips writing it). |
| `-summary` | `tfbench-summary.md` | Markdown summary path (empty skips writing it). |
| `-baseline` | empty | Prior JSON result document to compare against. |
| `-threshold` | `20` | Regression threshold in percent for `-baseline`. |
| `-check` | false | Exit nonzero on a regression past `-threshold`; requires `-baseline`. |
| `-cleanup-timeout` | `5s` | Maximum allowed stop/cleanup wait for processes and work dirs. |
| `-request-timeout` | `60s` | Timeout for one benchmark HTTP request. |
| `-keep-temp` | false | Keep the temporary fixture/database directory for inspection; never use this with artifacts that will be published, because server logs under it contain temporary playback URLs with ephemeral tokens. |

Process and temporary directory cleanup is deferred for normal exit and for
interrupt signals. Each scenario starts its own API process on a free loopback
port with a fresh seeded database, its own temp data directory, discovery
disabled (`-discovery-addr=`), Quick Connect disabled (`-no-quickconnect`), no
web root and no metadata provider. The remote-worker scenario additionally
starts a `tinyfin -transcode-worker` process.

## Scenarios

All scenarios use the same fixed synthetic users (`tfbench-a`, `tfbench-b`), a
fresh SQLite database seeded through `internal/storage/sqlite`, and the
profiles described below. Device profiles are submitted inline as a real client
does. Where a scenario opens playback it uses the URL PlaybackInfo returns
(including its query token, held in memory only).

| Scenario | Fixture / profile | What it measures |
|---|---|---|
| `direct-play` | MP4 H.264/AAC; profile direct-plays MP4/H.264/AAC | `POST PlaybackInfo` direct-play offer, then `/Videos/{id}/stream?static=true` full file. Time to first byte, bytes, API CPU/RSS; asserts no ffmpeg starts and the full file is served. |
| `remux` | MKV H.264/AAC; profile direct-plays MP4/H.264/AAC | PlaybackInfo offers HLS, master/media playlist and 4 segments. Asserts ffmpeg copied both streams (`-c:v copy -c:a copy`). |
| `direct-stream-audio` | MP4 H.264/AC-3; same profile | Video copied, AC-3 audio encoded to AAC; asserts `-c:v copy` with an audio encoder. |
| `transcode-h264` | MP4 HEVC/AAC; profile accepts H.264/AAC HLS | H.264/AAC HLS transcode from HEVC; asserts `-c:v libx264`. |
| `transcode-hevc` | MP4 H.264/AAC; profile accepts HEVC/AAC HLS | HEVC/AAC HLS transcode; asserts `-c:v libx265`. Skipped when the ffmpeg build lacks `libx265`. |
| `audio-transcode` | FLAC sine track; profile direct-plays MP3 only and offers AAC HLS for Audio | PlaybackInfo audio HLS URL, master/media playlist and audio segments. Asserts `-vn` and an AAC audio encoder. |
| `scheduler-fairness` | Long HEVC/AAC MP4; API capacity CPU 1, no per-user quota, 15 s queue timeout | User A starts one job; A queues two more while B queues one. Measured admission response order must be `a2,b1,a3` (round-robin across owners, FIFO per owner), no 503, at most one concurrent ffmpeg job. |
| `scheduler-quota` | Long fixture; capacity CPU 4, per-user quota 1, 300 ms queue timeout | A's first job and B's first job are admitted. A's second job must return `503` despite free capacity because the quota is per user. Stopping A's first job releases the quota and A's next request succeeds. Expected 503 count is 1. |
| `scheduler-timeout-503` | Long fixture; capacity CPU 1, quota disabled, 300 ms queue timeout | A's job is admitted; B's request waits out the queue timeout and returns `503`; A's next segment still succeeds, proving no active-stream eviction. Expected 503 count is 1. |
| `zapping-12` | Long fixture with two AAC tracks; capacity CPU 1, no quota, 5 s queue timeout | 12 rapid track switches on one play session alternating `AudioStreamIndex=1/2`. The server replaces the same session's job instead of stacking encoders; all 12 switches return 200, no 503, peak ffmpeg concurrency stays bounded, and cleanup leaves nothing behind. |
| `stop-cleanup` | Long fixture; capacity CPU 1 | Starts a transcode, confirms ffmpeg is running, sends `DELETE /Videos/ActiveEncodings` for the play session, and measures time until the ffmpeg process and job work directory are gone. Asserts HTTP 204, cleanup within `-cleanup-timeout`, and no leftovers. |
| `remote-worker` | Long fixture; worker process with temp secret and CPU capacity 1; API pointed at worker | Same H.264 transcode but through the remote worker HTTP protocol. Asserts ffmpeg was observed under the worker process and not under the API process, and that worker CPU/RSS were collected. Secret is passed through the environment and never logged or written to artifacts. |

The scenario definitions are the source of truth for exact profiles and
arguments (`cmd/tfbench/scenarios.go`). Every scenario also checks the generic
invariants below.

## Fixture generation

Fixtures are generated on every run with ffmpeg's `lavfi` synthetic inputs
(`testsrc2` video and `sine` audio); no media file is committed and no real
library is read. The generated files are:

| Fixture | Content | Purpose |
|---|---|---|
| `direct.mp4` | H.264 video + AAC mono, short duration | Direct Play, and source for HEVC-target transcode |
| `remux.mkv` | H.264 + AAC in Matroska | Remux (copy both streams) |
| `directstream.mp4` | H.264 + AC-3 | Direct Stream audio |
| `transcode.mp4` | HEVC video + AAC | H.264 transcode source |
| `audio.flac` | FLAC sine track | Audio HLS transcode |
| `long.mp4` | 1280x720 HEVC + two AAC tracks, long duration | Scheduler, zapping, stop-cleanup, remote worker |

Video uses `libx264` (`ultrafast`, fixed GOP aligned to the segment length) or
`libx265` (`ultrafast`, `log-level=error`, `hvc1` tag). Audio is `aac` (96 kb/s),
`ac3` (192 kb/s) or `flac`. The normal fixture duration defaults to 8 s and the
long fixture to 60 s; both are configurable. The long duration is deliberately
large enough that a queued request's 300 ms queue timeout expires while the
active ffmpeg job is still encoding, independent of ordinary CPU speed
variation.

Each fixture is probed with ffprobe after generation and `storage.Item` rows
are written directly with the repository storage package, following
`cmd/e2eseed`: two fixed synthetic administrator users, a Movies library and a
Music library, and seven fixed synthetic items (Direct Play, Remux, Direct
Stream Audio, Transcode H.264, Transcode HEVC, Audio Transcode and the Long
scheduler sample). Item IDs are deterministic derived GUIDs; library paths are
temporary fixture directories. Because Matroska may omit per-stream bit rates,
the harness supplies conservative estimated per-stream rates when ffprobe has
none, so audio copy decisions exercise the same path a scanned real catalog
does.

The fixture set is generated once per run and reused across scenarios; each
scenario gets a freshly seeded database and data directory.

## Metrics definitions

All timings are milliseconds as JSON numbers. Metrics that do not apply to a
scenario are omitted rather than reported as zero.

| Metric | Definition |
|---|---|
| `timeToFirstPlaylistMs` | From the start of the scenario's measured phase to the first media playlist (`main.m3u8`) response completing. Includes PlaybackInfo and master playlist requests. Absent for direct-play; scheduler scenarios report the first job's playlist. |
| `timeToFirstSegmentMs` | From the start of the measured phase to the first successful segment response completing. Absent for direct-play. |
| `timeToFirstByteMs` | Direct-play only: from the measured phase start to the first byte of the stream response. |
| `segmentLatencyMs` | Distribution (`count`, `minMs`, `meanMs`, `medianMs`, `p95Ms`, `maxMs`) of successful media segment request durations. For scheduler scenarios, segment requests that had to queue include the queue wait, which is the client-visible latency. |
| `steadyStateSegmentMs` | Median of successful segment durations after the first segment (absent when fewer than two segments were fetched). |
| `totalWallMs` | From the measured phase start to the last scenario request returning (including stop requests a scenario sends itself), excluding server startup, authentication, fixture generation and seeding. |
| `apiCpuMs`, `workerCpuMs` | CPU time consumed by the API and worker processes during the measured phase and cleanup, from Linux `/proc/<pid>/stat` `utime + stime`. |
| `ffmpegCpuMs` | Sum of per-child CPU time observed for child ffmpeg processes. |
| `apiPeakRssBytes`, `workerPeakRssBytes` | Peak resident set observed by sampling `/proc/<pid>/stat` RSS during the scenario. |
| `ffmpegPeakRssBytes` | Peak sum of concurrent child ffmpeg process RSS. |
| `maxConcurrentFFmpeg` | Maximum number of live child ffmpeg processes observed at one sample. |
| `bytesTransferred` | Sum of response body bytes for all measured requests. |
| `requestsTotal` | Number of measured HTTP requests. Authentication and readiness probes are excluded. |
| `admissions` | Number of requests known to have started/been admitted to a transcode job. |
| `queuedRequests`, `queueWaitMs` | In scheduler scenarios: number of requests that had to wait and the sum of their measured wait durations. |
| `status503Count` | Number of measured requests answered `503 Service Unavailable`. |
| `cleanupTimeMs` | From the stop/cleanup start (a scenario's own DELETE or the harness's cleanup stop) to no running ffmpeg child and no job work directory; for `audio-transcode`, which relies on server shutdown cleanup, this includes shutting the server down. |
| `leftoverProcesses`, `leftoverWorkDirs` | Remaining ffmpeg processes and remaining job directories under the API/worker `tinyfin-transcode` directory after cleanup and server shutdown. |
| `processMetricsAvailable` | Whether Linux `/proc` sampling was available. On other platforms process CPU/RSS are zero and process leftovers are not observable. |

Linux `/proc` is sampled every 10 ms for the duration of the scenario. A very
short child process can exit between samples, so an instantaneous copy job may
report zero ffmpeg CPU/RSS while still being verified from its command line;
process counts and latency are still real. Elsewhere the harness degrades
gracefully and reports `processMetricsAvailable: false`.

Each scenario result also keeps a bounded `requests` array with synthetic
request labels, kind, HTTP status, duration and bytes (plus a sanitized error
on transport failure). It contains no URLs, query strings, tokens, headers or
media paths.

### Environment fingerprint

The top-level `environment` object records only generic platform facts:

- repository commit and `git describe` version, plus the server's wire version
  read from `/System/Info/Public`;
- Go runtime version;
- first line of `ffmpeg -version` and `ffprobe -version`;
- OS name/release, kernel release and architecture;
- CPU model string from `/proc/cpuinfo` and logical CPU count;
- total RAM from `/proc/meminfo`;
- GPU presence and vendor classes from `/sys/class/drm` vendor IDs and
  `/dev/nvidia*` (no serials or host details);
- disk class of the temporary data path (`nvme`, `ssd`, `hdd`, `mmc`, `memory`
  or `unknown`) from `/proc/self/mountinfo` and block-device sysfs.

No hostname, IP address, username, absolute personal path, home directory,
token or benchmark URL is written to the result document.

### Secrets and credentials

The harness seeds throwaway fixed synthetic credentials into a brand-new
temporary database on every run (`cmd/tfbench/seed.go`). They are test fixture
values, not a secret and are never reused outside the run. Authentication
returns a fresh token per user; the token is held only in process memory and
registered with the output redactor, so transport errors and server startup
text cannot leak it into results. Playback/HLS URLs returned by PlaybackInfo
carry the token as a query parameter, exactly like a real browser client; the
harness requests them but never logs or serializes them.

The remote-worker scenario generates a random ephemeral secret per run and
passes it to both processes only through `TINYFIN_TRANSCODE_SECRET` in the
child environment, never on the command line. It is registered with the
redactor and omitted from JSON, Markdown and progress output.

## Invariants and exit codes

Behavioral invariants are evaluated after every scenario and cause a failed
scenario and nonzero exit even without `-check`:

- expected mode: the observed ffmpeg command line matches the scenario's mode
  (copy flags, `libx264`, `libx265`, audio encoder/`-vn`);
- expected status or precise `503` count (for example exactly one expected
  `503` in quota/timeout scenarios, zero unexpected `503` elsewhere);
- no leftover work directories and, on Linux, no leftover ffmpeg processes;
- cleanup within `-cleanup-timeout`;
- scheduler fairness order, per-user quota rejection/release, active-stream
  survival after a rejected queue waiter, no encoder stacking during zapping;
- remote worker ran ffmpeg and the API process did not.

Exit codes:

- `0`: all selected scenarios passed (and, with `-check`, no baseline
  regression past the threshold). Skipped capability-gated scenarios do not
  fail a run.
- `1`: at least one scenario failed, an invariant failed, or `-check` found a
  baseline regression.
- `2`: usage, configuration, dependency, build or fixture-generation error.

A baseline comparison is otherwise report-only: without `-check`, regressions
are listed in JSON/Markdown and the exit code stays `0` if scenarios passed.

## Baseline and regression policy

1. **First baseline: record, do not guess.** Run the full matrix on a
   controlled host with fixed CPU frequency/power policy, no competing load,
   and a pinned Go and jellyfin-ffmpeg build. Save that JSON as the reference
   baseline (kept as a release/benchmark artifact or outside the repository,
   not necessarily committed).
2. **Set thresholds after the first baseline.** The default `-threshold 20` is
   a provisional relative cap for metric growth. After the first controlled
   baseline run, set per-metric or per-scenario thresholds from observed
   run-to-run variance rather than keeping an arbitrary number.
3. **Compare only like with like.** Comparison uses matching scenario names
   and metric names from passed scenarios. Compared metrics are the timing
   fields (`timeToFirstPlaylistMs`, `timeToFirstSegmentMs`,
   `timeToFirstByteMs`, `steadyStateSegmentMs`, `segmentP95Ms`, `totalWallMs`,
   `cleanupTimeMs`) and resource fields (`apiCpuMs`, `workerCpuMs`,
   `ffmpegCpuMs`, `apiPeakRssBytes`, `workerPeakRssBytes`,
   `ffmpegPeakRssBytes`). Counts/bytes are recorded for trend inspection but
   not treated as regressions. A metric present in the baseline but absent in
   the new run is not compared; a new scenario absent from the baseline is
   listed under `baseline.missingScenarios`.
4. **`-check` is the gate.** Without `-check` a baseline comparison is
   informational. With `-check` and `-baseline`, any compared metric whose
   current value exceeds `baseline * (1 + threshold/100)` is recorded under
   `baseline.regressions` and exits nonzero. Environment differences
   (ffmpeg, CPU model, machine class, missing GPU) invalidate a comparison:
   compare only results from the same environment fingerprint.
5. **CI scope.** Pull-request CI runs formatting, vet, tests and the functional
   suites; it does not run the formal benchmark or enforce performance
   thresholds. Formal benchmarks run on a controlled host and are reviewed
   against the baseline. The benchmark harness's unit tests and skip-gated
   smoke test remain in `go test ./...`.

## Artifact schema

The JSON document is versioned by `schemaVersion` (currently `1`). Additive
fields do not bump it; removing or changing a field's meaning does.

```json
{
  "schemaVersion": 1,
  "tool": "tfbench",
  "generatedAt": "<rfc3339 utc>",
  "status": "passed|failed",
  "config": {
    "scenarios": ["direct-play"],
    "fixtureDurationSeconds": 8,
    "longFixtureDurationSeconds": 60,
    "segmentLengthSeconds": 2,
    "maxSegments": 4,
    "check": false,
    "thresholdPercent": 20,
    "cleanupTimeoutMs": 5000,
    "requestTimeoutMs": 60000
  },
  "environment": { "commit": "...", "version": "...", "goVersion": "...",
                   "ffmpegVersion": "...", "os": "...", "kernel": "...",
                   "cpuModel": "...", "cpuCount": 0, "ramBytes": 0,
                   "gpu": {"present": false, "vendors": []},
                   "diskClass": "..." },
  "scenarios": [
    {
      "name": "direct-play",
      "status": "passed|failed|skipped",
      "skipReason": "...",
      "error": "...",
      "metrics": { "timeToFirstByteMs": 0, "totalWallMs": 0, "apiCpuMs": 0 },
      "requests": [
        {"label": "stream", "kind": "stream", "status": 200, "durationMs": 0, "bytes": 0}
      ],
      "invariants": [
        {"name": "full-file-served", "passed": true, "detail": "..."}
      ]
    }
  ],
  "invariantFailures": ["<scenario>: <invariant> (<detail>)"],
  "baseline": {
    "thresholdPercent": 20,
    "comparedMetrics": 0,
    "regressions": [
      {"scenario": "...", "metric": "...", "baseline": 0, "current": 0, "deltaPercent": 0, "thresholdPercent": 20}
    ],
    "missingScenarios": [],
    "skippedScenarios": []
  }
}
```

The Markdown summary renders the environment, a per-scenario results table, all
invariant failures, scenario skip/error notes and the baseline comparison
table. It contains the same non-sensitive data as the JSON.

## Limitations and non-goals

- **The scheduler 12-zap formal baseline is not yet recorded.** The
  `zapping-12` scenario is implemented and runs, but the committed methodology
  does not carry a controlled-host result or regression threshold for it yet;
  the first formal run establishes that baseline.
- **Thresholds are provisional until the first baseline.** The default 20%
  regression cap and the 5 s cleanup invariant are policy placeholders. Real
  thresholds belong to a controlled-host baseline, never to an ad hoc run.
- **Hardware acceleration is capability-gated, not assumed.** All transcode
  scenarios request the default software encoders (`libx264`/`libx265`).
  `transcode-hevc` skips when the ffmpeg build lacks `libx265`. There is no
  NVENC/VAAPI/QSV/AMF benchmark path in the harness yet; a hardware run must be
  added as its own capability-gated scenario on a host where the device exists.
  Tone-mapped HDR transcode is not part of the current scenarios.
- **Linux `/proc` sampling is best-effort.** Non-Linux platforms report
  `processMetricsAvailable: false`, zero CPU/RSS and cannot observe ffmpeg
  process leftovers; disk and GPU detection also degrade to `unknown`/empty.
  On Linux, a child that exits between 10 ms samples may be missed for CPU/RSS
  while its command line and request results are still checked.
- **One host, loopback, local fixtures.** The benchmark measures loopback HTTP
  and local disk/tmpfs behavior with small synthetic files. It does not model
  real media bitrates, network clients, NAS/remote storage, multi-host workers,
  simultaneous browser load or page-cache flushing (direct-play reads may hit
  page cache).
- **`audio-transcode` cleanup boundary.** The current server does not register
  audio HLS jobs in the active-encodings stop map, so `DELETE
  /Videos/ActiveEncodings` returns 204 without stopping an audio job. That
  scenario measures cleanup via the server shutdown path and reports it
  explicitly; `stop-cleanup` covers DELETE cleanup for video HLS. If audio HLS
  is wired into the stop map later, the `audio-transcode` scenario can measure
  per-session stop cleanup like video scenarios.
- **No reference-server comparison.** The harness benchmarks Tinyfin only.
  Reference-server parity is the conformance suite's job (`docs/04`,
  `docs/contract/`).
- **Fixed scenario set.** Absolute CPU/RSS targets are intentionally not
  hard-coded before a controlled-host baseline exists; until then read
  `docs/09-memory-and-performance-goals.md` for the design rules and use the
  recorded numbers as trends, not universal hardware guarantees.
