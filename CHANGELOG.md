# Changelog

All notable changes to this project are documented in this file. Every deliberate difference from the reference
server an entry introduces is listed, with the reason, in [`docs/13-divergences.md`](docs/13-divergences.md) and marked
`[intentional deviation]` here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Admin Analytics page split and content artwork (`D31`, `DIV-69`): `tinyfin-analytics` keeps its name/URL as a condensed Overview (KPI cards, warnings, playback-activity chart and an At-a-glance link grid), and three focused pages join the existing three-level menu **Tinyfin → Analytics → Overview / Playback / Content / Storage & quality / Transcoding / Performance**: `tinyfin-playback` (activity buckets/KPIs, paged playback history, stale media), `tinyfin-content` (content summary/extremes/distributions, movie/series treemaps, rating scatter, audio coverage with top audio items) and `tinyfin-storage` (storage cards/extremes/table, snapshot growth trend and quality evolution); Transcoding and Performance are unchanged. Existing analytics responses gain additive `primary_image_tag`/`primary_image_item_id` fields on content/storage extremes, movie/series/rating blocks, stale items and playback-history rows, plus `audio.top_items`; artwork resolution mirrors the compatibility DTO without importing `internal/api` (own Primary ref first, Episode/Season → Series and Audio → MusicAlbum inherited, empty stored tag exposed as `"1"`, missing image omitted, no paths) and uses bounded SQL rather than N+1 queries. The pages render fixed poster and audio-cover artwork through the existing unauthenticated `/Items/{id}/Images/Primary` route with lazy/async loading, fixed CSS boxes, initial-letter placeholders and `onerror` fallback, never with a token or credential in the URL; a shared `tinyfin-analytics-common.js` module is served under `/tinyfin/` and `/web/tinyfin/` with the API's Origin-reflecting CORS header. No new `/v1` route, migration, background job, default, telemetry catalog name or dependency is added. [intentional deviation]
- Admin Analytics Phase 3 deeper content analytics (`D30`, `DIV-68`): read-only `system:read` route `GET /v1/analytics/content-insights` (`library`, `limit` 1..100 default 20, snapshot `days` 1..365 default 90) returns bounded movie and series treemap blocks with totals/omitted counts (series aggregated from episode bytes/counts), a deterministically ordered movie rating scatter that omits and counts unrated titles, growth from `library_snapshot_daily` (explicit `empty`/`insufficient`/`ok` status, per-day totals, first/last delta and `estimated_daily_bytes` only with at least two distinct snapshot days), per-day resolution/video-codec quality evolution marking days without profile data, and a bounded Audio/music coverage block (items/bytes/runtime/watched plus top audio codec/container/genre/decade). Migration `0077_library_snapshot_profiles.sql` adds nullable `resolution_profile`/`video_codec_profile` JSON columns to `library_snapshot_daily` so old 0076 rows survive as profile-missing; the startup/daily snapshot writer records bounded top-8 per-library profiles from two bounded aggregate SQL queries (`AnalyticsLibraryProfiles`, resolution and video_codec). The Content insights data (initially placed in the Overview page; the D31/DIV-69 split distributes it across Content and Storage & quality) renders with plain SVG movie/series treemaps, rating scatter, growth and stacked quality charts, tooltips and accessible table fallbacks, explicit snapshot coverage/insufficient-history/profile-missing states, an audio coverage panel labeled as limited, stable `data-tfa-*` hooks and client-side CSV exports for each new block. No new telemetry names, migration-dependent history fabrication, ROI claims or external dependencies; reference comparison was not measured (`DIV-68`).
- Admin Analytics Phase 2 (`D29`, `DIV-67`): live in-memory bandwidth tracking and read-only `system:read` routes `GET /v1/analytics/bandwidth` (per-session bytes/current+peak bitrate, combined current/peak bitrate and five bitrate bands), `GET /v1/analytics/devices` (device roster/health score with deterministic component breakdown, platform counts, active-stream codec matrix and scheduler transcode hotspots) and `GET /v1/analytics/alerts` (threshold-only read-only alerts with validated query thresholds and deterministic ordering). Media serving is instrumented on successful HLS segment paths (local/remote-worker proxies), progressive video/audio transcodes and direct/remote streams via a byte-counting `http.ResponseWriter` that does not alter bytes or status, skipping error responses; the bounded tracker resets on restart and emits new `bandwidth.session_bitrate_bps`, `bandwidth.combined_bitrate_bps` and `bandwidth.active_sessions` telemetry. The dashboard shell gains **Tinyfin → Analytics → Performance** and the new `tinyfin-performance` page renders bandwidth cards/charts, active sessions, device health, platform counts, codec matrix/hotspots and alerts with loading/empty/error/403/sign-in states and manual/auto refresh. No new migration, history table or Phase 1 dependency. [intentional deviation]
- Admin Analytics Phase 1 persisted history (`D28`, `DIV-66`): migration `0076_analytics_history.sql` adds bounded `playback_history` (90-day retention), `transcode_history` (90-day retention) and `library_snapshot_daily` (365-day retention) tables storing IDs and counters only, with names resolved on read. Playback reports (`/Sessions/Playing`, `/Progress`, `/Stopped`) upsert one row per play session and emit `playback.session.started`/`playback.session.stopped`; a narrow scheduler `HistoryEvent` callback seam persists transcode lifecycle states (queued/started/finished/failed/stopped/rejected) without coupling `internal/transcode` to storage; startup and a daily bounded background job write UTC-day library snapshots from `AnalyticsLibraries` and prune expired rows (emitting `analytics.snapshot.recorded`/`analytics.history.pruned`), with clean shutdown. New read-only `system:read` routes: `GET /v1/analytics/activity` (range buckets + paged playback history), `GET /v1/transcode/history` (filterable paged lifecycle history) and `GET /v1/transcode/stats` (state totals, workers, finite-sample p50/p95 wait/run, top owners/items). The Overview page adds a playback-history section with Load more and CSV export; the Transcoding page adds persisted stats and history sections with range/state/owner filters and paging. Reference comparison was not measured (`DIV-66`).
- Admin Analytics Phase 0 (`D27`, `DIV-65`): four read-only `system:read` `/v1` routes backed by bounded SQLite aggregates — `GET /v1/analytics/overview` (range-based plays/active users and hourly/daily activity buckets, sessions/active streams, catalog/storage/stale totals, transcode summary, deterministic warnings), `GET /v1/analytics/content` (summary, extremes, 12-month additions and top-N distributions for resolution, codecs, container, genre, decade, rating, studio and people), `GET /v1/analytics/storage` (per-library storage and extremes) and `GET /v1/analytics/stale` (paged stale media, never-played first). New `internal/storage.AnalyticsStore` (`AnalyticsLibraries`, `AnalyticsTotals`, `AnalyticsExtremes`, `AnalyticsDistribution`, `AnalyticsAdditions`, `AnalyticsStale`, `AnalyticsActivity`) reads the catalog/playstate/activity log without exposing media paths.
- The dashboard shell now renders three menu levels **Tinyfin → Analytics → Overview / Transcoding** and **Tinyfin → Advanced → API keys / Plugins**. `tinyfin-analytics` is the Overview page (KPI cards, warnings, SVG playback-activity and additions charts, content extremes/distributions, storage table, stale table, filters and client-side CSV exports); the new `tinyfin-transcoding` page owns workers, jobs, owner quotas, filterable events and both wait/run histograms.
- New `transcode.job.run_ms` histogram observed by the scheduler when a job finishes or fails, shown on the Transcoding page alongside the admission-wait histogram.

### Fixed
- Movie community ratings are TMDb-only and always on the 0-10 scale (`D32`, `DIV-70`). Legacy `movie.nfo` flat `<rating>` values are ignored for movies (they mixed IMDb scores and 0-100 Metacritic scores such as 77 and 75, which distorted the Content insights rating scatter); a modern `<ratings>` block's `tmdb`/`themoviedb` entry is used, falling back to the per-file `.nfo` and then the configured TMDb provider. Stored out-of-range movie ratings are cleared on refresh. [intentional deviation]
- Movie enrichment resolves a stored TMDb provider ID directly instead of searching by localized title. Legacy NFO `<tmdbid>` tags now populate `ProviderIDs["Tmdb"]` (a modern `<uniqueid type="tmdb">` wins), and `TMDBProvider.lookupMovie` fetches `/movie/{id}` when that ID exists, so a localized title such as "Anônimo" cannot match a different TMDb record with a wrong rating.
- NFO `<ratings>` blocks now resolve to their **last** positive entry for every item kind, matching the reference server (verified against 12.2: a tinyMediaManager block ordered metacritic, themoviedb, ..., imdb yields the final imdb value, while the previous first-entry parser stored 0-100 Metacritic values such as 38 and 68). The movie TMDb rule above remains the documented exception.
- The Storage & quality page's quality-evolution table keeps long resolution and video-codec profile lists inside the mobile viewport. Its cells now use the full `Resolution profile` and `Video codec profile` labels, so the compact-table `Resolution` nowrap rule for single-resolution rows no longer applies and the profile values wrap under their labels instead of overflowing over them.
- Content insights audio distribution bars keep long composite genre names on one line with an ellipsis and keep the full value in the tooltip/title, so production genre strings no longer stretch the Genres card across many wrapped lines on desktop or mobile.
- The Performance page device roster keeps its columns readable when production has many long device identifiers: the table uses fixed column widths, long identifiers are shortened with an ellipsis while the full value stays in the title attribute, and each row no longer wraps its health breakdown into a narrow column. The server responses and device identity are unchanged.
- Chapter and item image routes honor `imageIndex` from the query when the URL has no path index, the form the Jellyfin Android TV client sends (`/Items/{id}/Images/Chapter?imageIndex=N`). Previously every chapter card requested index 0 and showed the same thumbnail. A path index still wins over the query, an unreadable query index returns `400` naming `imageIndex`, and an out-of-range one returns `404`.
- Fragmented MP4 HLS playback no longer receives a zero-byte initialization segment. `ffmpeg` creates `seg_init.mp4` empty and fills it a moment later; the init and playlist endpoints now wait for a non-empty file (`Job.FileSize`, local and remote worker) instead of serving the empty file as soon as it exists. Chromium's HLS player reported `fragParsingError` because of this race.
- The analytics dashboard now resolves display labels instead of showing only IDs. The read API adds `owner_name` and `item_name` (resolved from the current account and catalog item, with episode titles formatted as `Series SxxEyy · Episode`), `description` from the telemetry event catalog on every event, and `video_codec`, `audio_codec` and `transcode_reasons` on jobs. The jobs table shows the owner and media names with their IDs as secondary text, a mode column (`Audio transcode`, `Video + audio transcode`, `Audio only`, `Remux (copy)`) with codecs and reasons, and the events table labels each event with a readable title, catalog description, owner and item; the event filter options keep the registered type names. Telemetry storage itself still keeps only stable IDs and timings, so names are resolved on read and the ring stays compact.
- The analytics dashboard event list works with ad blockers. EasyPrivacy rule `/analytics/event` blocks `GET /v1/analytics/events` in browsers with uBlock/Brave filters, which surfaced as `Network error` for the events panel. The dashboard now calls `GET /v1/analytics/history`, an alias handled by the same route; `/v1/analytics/events` remains accepted for API clients.
- The analytics page sanitizes the dashboard session token before building the `Authorization` header and logs the underlying fetch error to the browser console, so an invalid token character no longer appears only as a generic network error.
- A `POST /Sessions/Playing/Stopped` report now ends the HLS transcodes of its `PlaySessionId` immediately instead of looking a job up by the bare item id (the job key includes the device, session and stream parameters), and the active-encoding and per-session maps drop a job's entry when it stops or expires through the idle watchdog. Stopping a session no longer leaves its encoder running until the 60-second idle timer, and abandoned sessions no longer accumulate bookkeeping entries for the life of the process.
- Audio HLS jobs now stop with their play session. `POST /Sessions/Playing/Stopped` and `DELETE /Videos/ActiveEncodings` cancel audio HLS transcode jobs like video HLS jobs; previously audio HLS jobs were not recorded in the active-encoding bookkeeping, so the stop routes answered 204 while the encoder kept running until the 60-second idle timer.
- Saving the Transcoding page after editing a numeric field works. The dashboard sends an edited numeric input as a JSON string (`"2"`, `"120.5"`); the encoding section now reads that number spelling as the number the reference stores, while a value that is not a number is still refused with `400` and leaves the section unchanged. The Transcoding page end-to-end test edits thread count, CRF, muxing queue and the tone-mapping numeric fields, saves through the page and asserts the API and reload return the stored numbers.

### Changed
- Hardware-path transcode jobs now charge one GPU unit in the scheduler: `EstimateCost` returns `CPU=1, GPU=1` when the request selects a hardware encoder or decoder and `CPU=1, GPU=0` for software, copied-video or audio-only jobs. A positive `-transcode-capacity-gpu`/`TINYFIN_TRANSCODE_CAPACITY_GPU` caps concurrent hardware-path jobs per pool (negative remains unlimited, `0` keeps legacy CPU-only admission when no worker advertises GPU capacity), so a shared GPU is protected instead of accepting an unbounded number of hardware jobs. The analytics worker/job snapshot now reports the GPU reservation (`used.gpu`, job `cost.gpu`), and the deployment template sets the capacity explicitly.
### Added
- Transcode scheduler, worker pool and fair admission (`D24`, [`docs/23`](docs/23-transcode-scheduler.md)): per-worker `{CPU,GPU}` capacity, fair round-robin per-owner queue, per-user running quota (default 3, `-transcode-max-per-user`), queue timeout (15 s, `503`), and no active-stream eviction (`DIV-62`). The default binary still runs an embedded local worker; `-transcode-workers`/`-transcode-secret` add remote workers over the internal versioned HTTP protocol, and `-transcode-worker` runs the worker role. Capacity edges are prepared for weighted job cost (`EstimateCost`). `DELETE /Videos/ActiveEncodings` and stopped reports still end a session's jobs immediately.
- In-process telemetry recorder and analytics validation gate (`D25`, [`docs/24`](docs/24-telemetry-analytics.md)): bounded memory ring, registered event/metric catalog, scheduler/worker lifecycle events and metrics, and a Go test gate that rejects undeclared, unemitted or untested analytics names.
- Admin analytics read API and dashboard panel (`D26`, `DIV-65`, [`docs/24`](docs/24-telemetry-analytics.md)): five read-only `system:read` `/v1` routes (`/v1/analytics/summary`, `/v1/analytics/events`, `/v1/analytics/histograms/{metric}`, `/v1/transcode/workers`, `/v1/transcode/jobs`) expose the bounded telemetry recorder and scheduler/queue snapshot with cursor pagination, validation bounds, no secrets or media paths, and the `analytics.api.requests` counter. The new `tinyfin-analytics` page lives inside the jellyfin-web dashboard chrome under **Tinyfin -> Advanced -> Analytics** (beside API keys and Plugins), showing overview metrics, workers, jobs and owner quotas, filterable events and the wait-time histogram with loading/empty/error/403 states, manual refresh and optional auto-refresh.
- Formal benchmark harness (`cmd/tfbench`, [`docs/26`](docs/26-benchmark-methodology.md)): repeatable Go benchmark runs against the real binary with deterministic synthetic ffmpeg fixtures, 12 playback/transcode/scheduler/worker scenarios, JSON and Markdown results, environment fingerprint and optional baseline regression checks; the methodology document fixes metrics, invariants, baseline policy and limitations.
- Advisory `vxlint` CI pilot pinned to `vxc` v0.6.1 ([`docs/25`](docs/25-vxlint-pilot.md)): reports new findings on pull requests and pushes to `main` without blocking merges while the tool matures.
- Tone mapping of HDR sources for SDR clients (issue #85,
  [`docs/07`](docs/07-transcoding-pipeline.md)): the Transcoding page's `EnableTonemapping`,
  algorithm/mode/range/desaturation/peak/param and QSV VPP brightness/contrast settings now drive the
  filter chain when the decision layer re-encodes an HDR source for an SDR target. The software path
  uses the reference 12.2 `tonemapx` parameters; NVENC uses `tonemap_cuda` after a CUDA upload, VAAPI
  and QSV use `tonemap_opencl`, QSV VPP uses `procamp_vaapi`/`tonemap_vaapi`, and VideoToolbox is
  selected on macOS; `EnableTonemapping=false`, an SDR source or copied video keeps the previous
  command line (`DIV-61`). The device-gated matrix's tone-mapping rows are active and compare a
  decoded SDR frame sample; real-ffmpeg CPU and NVENC runs validate the output.
- Hardware encoding from the Transcoding page (issue #84,
  [`docs/07`](docs/07-transcoding-pipeline.md)): when `EnableHardwareEncoding` is true and
  `HardwareAccelerationType` names an accelerator, re-encoded pictures select `h264`/`hevc`/`av1`
  hardware encoders per accelerator (with the QSV low-power switches, per-encoder preset and
  rate-control flags, GOP/filter handling, and software AV1 `libsvtav1`), and `none` or
  `EnableHardwareEncoding=false` keep the exact previous command line. A missing encoder/device or a
  hardware failure after start falls back to software once per job, restarting at the last segment
  written so a client never sees a dead playlist (`DIV-60`). Hardware encoders keep the measured
  bit-rate mode (no `-crf`/`-cq`/`-global_quality`/`-qp`). The device-gated matrix now runs the
  encode and decode+encode rows, targets HEVC/AV1 encoders as well as H.264, and skips GPU features
  the card does not implement (AV1 on Pascal) after proving the software retry works; the Transcoding
  page end-to-end test saves the hardware-encoding and low-power controls.
- Device-gated hardware test matrix (issue #86,
  [`docs/07`](docs/07-transcoding-pipeline.md)): `TestHardwarePathMatrix` covers
  `HardwareAccelerationType` x codec x decode/encode/both/tone-mapping rows behind
  `TINYFIN_HWACCEL_TEST`, skips missing devices/encoders with a clear reason, and asserts that each
  active job starts, produces segments and names the expected hardware component in its `ffmpeg.log`
  (silent software fallback fails). `TestHardwarePathNoneGoldenArguments` keeps the `none` command
  line pinned by a golden argument test. Each job log now starts with the exact command line the
  server ran. Tone-mapping rows are active with issue #85 and compare a decoded SDR frame sample;
  CI leaves the env var unset and runs only the software cases.
- Hardware decoding selection from the Transcoding page (issue #83,
  [`docs/07`](docs/07-transcoding-pipeline.md)): `HardwareAccelerationType` + `HardwareDecodingCodecs`
  choose the input decoder of a re-encoded picture through the web client's codec matrix, with
  VAAPI/QSV/NVENC device flags, explicit cuvid/qsv/v4l2m2m decoders and the enhanced-NVDEC and
  prefer-native switches. 10-bit HEVC/VP9 and HEVC RExt are gated by the decoding-depth switches.
  `none` writes no new flag; a missing decoder, hwaccel or device falls back to software with one
  log line per job (`DIV-59`); saving keeps accepting the eight reference names and refusing any
  other value. Hardware encoding is issue #84 and tone mapping issue #85.
- Bundled Chapter Segments Provider plugin (decision D23): creates `Intro`, `Commercial`,
  `Preview`, `Recap` and `Outro` media segments from stored chapter titles using server-wide
  configurable regular expressions (defaults match the official Jellyfin plugin, empty clears a
  pattern, invalid expressions are rejected), stored in migration `0075_media_segments.sql` and
  managed through `GET/PUT/DELETE /v1/plugins/chapter-segments/config` and the Plugins page settings
  dialog. `GET /Libraries/AvailableOptions` lists the provider in `MediaSegmentProviders`;
  `LibraryOptions.DisabledMediaSegmentProviders` and `MediaSegmentProviderOrder` control it;
  `TaskExtractMediaSegments` (Media Segment Scan) extracts and atomically replaces rows with
  stable ids while unchanged, reports progress and can be cancelled; `GET /MediaSegments/{itemId}`
  returns persisted rows with `includeSegmentTypes` filtering, and every media-source response
  reports `HasSegments` when rows exist.
- Library setup lists the live metadata provider catalog (decision D22): `GET /Libraries/AvailableOptions`
  now fills `MetadataFetchers`/`ImageFetchers` for Movie/Series/Season/Episode from enabled installed
  metadata plugins (manifest name, id order) followed by the bundled/in-process TMDB provider as
  `TheMovieDb`; disabling/uninstalling a plugin removes it, and the stock jellyfin-web dialog renders
  the provider checkboxes and priority buttons. `LibraryOptions.TypeOptions` selection and order
  (`MetadataFetchers`, `MetadataFetcherOrder`, `ImageFetchers`, `ImageFetcherOrder`) are round-tripped
  by library creation/update and applied by library scans, folder rescans and item refresh through
  `scan.Config.ProviderFor`: absent lists default to all providers, explicit empty lists disable a
  pipeline, saved priority orders lookup and field/image-kind merging.
- TMDB artwork for movies, series, seasons and episodes: the provider folds TMDB's images
  resource into detail requests (`append_to_response=images`, `include_image_language=pt,en,null`),
  skips SVG files, picks the highest-voted usable image and returns `Primary` poster, `Backdrop` and
  `Logo` (`w500`) for movies/series, the highest-voted season poster, and the highest-voted episode
  still; a missing images list falls back to the detail's poster/backdrop/still path. Downloaded
  provider images keep the extension matching their body (PNG stays `.png`, WebP stays `.webp`), so
  the image route serves the right `Content-Type`, and record a cache tag, dimensions and BlurHash.
  The plugin protocol carries the same `Images` across the bundled/standalone TMDB plugin boundary.
- Full native plugin manager and reference-parity plugins page (decision D21,
  [`docs/21-plugin-manager.md`](docs/21-plugin-manager.md)): `internal/pluginmanager` and migration
  `0074_plugins.sql` add repositories, catalog manifests, checksum-verified download/install,
  multipart upload, uninstall, enable/disable, revision metadata and write-only TMDB configuration
  stored in SQLite (overriding flag/env fallback and reloading the provider). New `/v1/plugins`
  routes (admin `system:read`/`system:write`) cover repositories, catalog, install, upload, toggle,
  uninstall and config GET/PUT/DELETE without exposing secrets. The plugins page is rewritten as a
  compact responsive grid with search/status/category filters and a detail view (status/version/
  developer/repository table, revision history, settings, enable switch, restart, install,
  uninstall), plus repository/upload/TMDB settings dialogs, globalize-compatible translation
  fallback, single error alert and disabled/failed/empty states. Compatibility `/Plugins`,
  `/Packages` and `/Repositories` stay empty; Jellyfin `.NET` packages are not installed.
- Bundled metadata plugins in every install (decision D20, [`docs/20-bundled-plugins.md`](docs/20-bundled-plugins.md)):
  the `tinyfin` executable is multi-call and serves the embedded TMDB plugin as `tinyfin plugin tmdb`
  over the existing stdio JSON-RPC protocol, without an extracted file or a second build artifact. With a
  TMDB key and no explicit `-metadata-plugin`, the server starts the bundled plugin from its own
  executable, reports `mode: "subprocess"`, `source: "bundled"` and that executable path in the plugin
  registry, and restarts it with the same arguments and configuration. An explicit `-metadata-plugin`
  still selects an external executable (`source: "configured"`), and the standalone
  `cmd/tinyfin-plugin-tmdb` remains. The Docker image stops copying a separate plugin file and uses the
  embedded plugin; the plugins page disabled guidance now names only the TMDB API key. The fixed
  `/usr/lib/tinyfin/plugins/tinyfin-plugin-tmdb` default path is removed.
- A native metadata plugin registry and dashboard page (decision D19, [`docs/19-plugins-registry.md`](docs/19-plugins-registry.md)):
  `GET /v1/plugins` and `GET /v1/plugins/{id}` require the admin-only `system:read` scope and report the
  TMDB plugin entry (mode, source, status, executable, handshake version/protocol, restart count, start time,
  last error; no configuration or secrets). `POST /v1/plugins/{id}/restart` requires `system:write` and
  restarts the subprocess with its existing configuration through a provider manager, so the scanner uses
  the new process; a failed startup can be retried, in-process/disabled entries answer `409 conflict`, and
  route scopes now apply to session credentials as well as native keys. The dashboard gains a second
  server-supplied configuration page `tinyfin-plugins` and the injected shell adds **Tinyfin -> Advanced ->
  Plugins** beside API keys. The page shows per-plugin cards with status badges, a details grid, disabled/
  failed guidance, a Refresh action and a confirmed Restart dialog, with loading, empty and error states and
  a responsive layout. The compatibility `/Plugins`, `/Packages` and `/Repositories` answers stay empty.
- A subprocess metadata-plugin host and the first plugin (decision D18, [`docs/18-metadata-plugins.md`](docs/18-metadata-plugins.md)):
  newline-delimited JSON-RPC 2.0 over stdin/stdout (protocol version 1), implemented on the standard library instead of
  a gRPC/`go-plugin` dependency. The host starts the executable directly, sends config once (`initialize`), multiplexes
  concurrent `lookup` calls, cancels in-flight calls on context end, drains stderr into the log, restarts a crashed
  plugin on a bounded backoff, and shuts it down on server Close. `ErrNotFound` and `*ProviderError` cross the wire as
  typed error codes; transport/protocol faults and context deadlines map to stable `ProviderError` codes. The first
  plugin is `tinyfin-plugin-tmdb`, wrapping the existing TMDB provider; `-metadata-plugin` selects an external
  executable when a TMDB key is configured, while an empty path keeps the in-process fallback and a broken plugin
  reports `plugin_unavailable` instead of silently missing. D20 below embeds the plugin in the server executable.
- A native Tinyfin API under `/v1` (decision D17, [`docs/17-native-api.md`](docs/17-native-api.md)): API keys that belong
  to a user, carry a granular scope list, expire, hash their secret (shown once on creation and rotation) and keep a
  throttled usage trail of mutations and denials. `/v1` accepts only native keys (`Authorization: Bearer tfk_...`) and
  web-client session tokens (`Authorization: MediaBrowser ... Token=...`); a legacy `/Auth/Keys` key is refused with
  `401 legacy_key_not_accepted` naming `POST /v1/keys`, and query/header credential channels are refused. Endpoints:
  `GET /v1/meta`, `GET /v1/me`, `GET`/`POST /v1/keys`, `GET`/`PATCH`/`DELETE /v1/keys/{id}`,
  `POST /v1/keys/{id}/rotate`, `GET /v1/keys/{id}/usage`; failures are RFC 9457 problem documents with a closed `code`
  set. A child key is always a subset of the key that created it, ceilings are recomputed live from the owner's policy
  and the parent chain, `PATCH` only narrows and shortens, revocation keeps the row. The compatibility `/Auth/Keys`
  routes are byte-for-byte unchanged.
- Native keys authenticate the Jellyfin-compatible routes as their owner, with scopes subtracting: the route-to-scope
  table lives beside the compatibility route list in `internal/api`, a lint requires a rule or group default for every
  registered route, an unmapped route denies (fail-closed), denials use the compatibility surface's empty-body `403`
  and are recorded in the usage trail, and `/Auth/Keys`, `/LiveTv/*` and `/Channels` always deny native keys.
- A native dashboard surface: `GET /web/ConfigurationPages` now lists the `tinyfin-keys` configuration page and
  `GET /web/ConfigurationPage` serves its fragment and ES module (the two routes move from catalog-only to served).
  The served `index.html` gains one MIT script (`/web/tinyfin/shell.js`) that adds a **Tinyfin → Advanced → API keys**
  drawer group and a warning above the stock `#/dashboard/keys` table; the page creates/rotates/revokes keys, limits
  the create dialog to the caller's grantable scopes, shows the secret once with a copy button, and shows the usage
  trail. `-native-ui=false` (or `TINYFIN_NATIVE_UI=false`) leaves the served web client byte-for-byte as before and
  lists the page under "Plugins" instead (`docs/13` C, DIV-53 to DIV-55).
- Native usage maintenance runs inside the server at startup and once a day (30-day / 500-row usage trim, revoked
  keys purged after 90 days); it is not listed in `GET /ScheduledTasks`, whose twenty-task list is part of the
  compatibility contract.

### Changed
- The native API keys page and dashboard shell now use a structured, theme-aware and accessible
  layout (`docs/17`): the drawer group sits below the server branding with an accessible
  collapsible entry and active state, the warning is a proper callout above the stock keys
  table, and the keys page uses Jellyfin palette tokens, labelled columns, scope chips, status
  badges, a responsive card layout below 1100 px, native `<dialog>` modals with focus handling
  and labelled fields, a revoke confirmation, and a usage summary/table.
- `GET /Search/Hints` walks the rank classes in order instead of ordering every match, so the cost of a page stops
  following what the term matches (issue #121): on a copy of the production catalog (22 662 items, 62 123 names) a
  page of ten hints for `o` went from 82 ms to 7 ms, for `e` from 86 ms to 22 ms, for `s` from 78 ms to 14 ms and for
  `the` from 59 ms to 5 ms. The rank already classes a row (exact, prefix, word-end, season/episode, everything else)
  and the first two are not substrings: exact is an equality on the folded key and prefix is a range over it, so those
  arrive from two new indexes (`items.name_key`, `named_items.search_key`, migration 0071) and the substring classes
  run only when the range did not fill the page — a term the range cannot fill costs what it cost. The walk is a
  constant number of statements, never a function of the page, and the answer is unchanged: compared with the single
  statement over the same catalog across thirteen terms, four limits, two kind sets, a scope and the count-only form,
  the hits, their order and the totals are identical.
- `GET /Search/Hints` ranks each side of its answer apart and cuts it to the page before merging them, so the cost of
  a page stops following the size of the catalog (issue #116): twenty hints for a one-letter term on a production
  catalog went from 939 ms to 107 ms, a hundred hints from 932 ms to 115 ms, and the names-only form from 845 ms to
  39 ms. The answer is unchanged — same rows, same order. The names side cannot be cut before its visibility join,
  because a name no visible item carries is not a hit, so its candidate names are walked in rank order a window at a
  time and the window grows only when the page is not yet decided.
### Fixed
- Per-item refresh (`POST /Items/{itemId}/Refresh`) now re-probes the item's local media file
  before metadata enrichment, matching the reference server: chapters, streams, runtime, format
  and size changed on disk (a replaced episode, edited MKV chapters) replace the stored values
  of an item that was already cataloged, and the fresh probe updates its incremental scan
  signature. Missing files, `.strm` items, disc folders and probe failures keep the stored media
  info. Covered by `TestRefreshItemReprobesMediaFile` and
  `TestRefreshItemProbeFailureKeepsStoredMediaInfo` (`internal/scan/refresh_probe_test.go`).
- `GET /Libraries/AvailableOptions` matched `LibraryContentType` case-sensitively while jellyfin-web
  sends `libraryContentType` lowercase (the reference binder is case-insensitive), so the library
  dialog fell back to the mixed four-kind provider list after choosing Movies or TV Shows. The
  parameter is matched regardless of case now, and the dialog lists only the chosen kind's providers.
- TMDB series lookups used `Query.SeriesTitle` only, but the scanner supplies a series name in
  `Query.Title`; a real scan therefore asked `/search/tv?query=` with an empty query and never
  enriched a series. The provider now accepts `SeriesTitle` or `Title` for the series name, so
  series metadata, cast photos and artwork apply end to end; seasons and episodes keep resolving
  their parent series by `SeriesTitle` and by an already-known `Tmdb` ID.
- Provider images were always written as `.jpg` even when the downloaded body was PNG or WebP,
  making the image route answer the wrong `Content-Type` and leaving the provider's image refs with
  no cache tag or BlurHash. Provider images now use the sniffed extension and record tag, dimensions
  and BlurHash; `Logo` artwork from TMDB can therefore be served and resized as a real PNG.
- `GET /Shows/NextUp` ("A seguir" on the Android TV home) takes the last episode the user **played** as its starting
  point instead of the last one with a play count, and drops a series for `EnableResumable=false` only when the candidate
  itself has a playback position above zero (`items.nextup.R1`–`R4`, read from the reference source at 12.2). A series
  whose newest playstate was an episode at position zero with a play count of one — opened and stopped at 0, or a played
  mark undone — used to be treated as "the resumable episode" and left out of the home row entirely; on 21/dez/2026 that
  hid `Black Kamen Rider` while `O Batman` showed. A series with no played episode now starts at its first episode, and
  `EnableResumable=false` keeps every candidate at position zero. Season 0 specials and episodes with no season number
  are left out of the plain order, as the reference does; a special whose episode `.nfo` gives an `airsbefore_season`
  or `airsafter_season` position (three new columns, migration 0072) joins the series order around the regular episodes.
  `EnableRewatching=true` now adds the first already-played episode after the most recently played one by date, next to
  the normal entry, instead of restarting at episode 1; `nextUpDateCutoff` is applied to the all-series list only;
  `UserId` is resolved like every other item route (administrator for another user); `ParentId` scopes the all-series
  list to one library view (anything else leaves no series, malformed 400, a resolving `SeriesId` wins); and the
  specials pass follows the stored `DisplaySpecialsWithinSeasons` configuration member (off, specials take no part).
- A music library laid out as `Artists/<artist>/<album>` no longer shows one empty artist per track tag: an artist
  folder is recognised by what it holds — albums, a release grouping such as `Singles`/`Live`, or an `artist.nfo` — instead
  of by sitting at a fixed depth (`music.scan.R8`). Those artists now carry their folder's artwork (`folder.jpg`,
  `logo.png`, `banner.jpg`, `backdrop.jpg`) and hold their albums, and the folder of artists above them is a plain folder.
  The empty stand-in a previous scan created for the same name is dropped, so a name has one artist item, not two — the
  drop happens in the artist sync itself, so a partial or interrupted rescan cannot leave both.
- A cast page (a credit such as an actor) now carries the credit's own portrait: the person's read publishes
  `ImageTags.Primary` from the stored photo, the same tag its cast entry already carried (`browse.persons.R6`). Without it
  every portrait was blank — the client never asks for an image that is not tagged, even while the route served it.
- `GET /Items/{itemId}/Ancestors` answers an empty array for an identifier that names a credit, genre, studio, year or
  library root instead of 404 (`items.ancestors.R2`, `items.ancestors.R3`), and `GET /Items/{itemId}/Collections` answers
  an empty result for the same identifiers (`collections.item.R7`). Both are what a cast page asks for on open: the two
  404s left its breadcrumb empty and its collections section half-rendered.
- A sort order list is measured against the requested sort keys instead of the ones this server indexes, so a client that
  pairs a reference key with an order (`sortBy=DatePlayed&sortBy=SortName&sortOrder=Descending&sortOrder=Ascending`, what
  the Jellyfin Android TV client sends for its Favorites row) gets its listing instead of a 400 that left the row empty.
- `SortBy=DatePlayed` orders by the context user's own last-played date (`items.sort.R15`); an item never played counts as
  the zero time, so it lists first ascending and last descending.
- `DisplayPreferencesId` is published on a folder-shaped item wherever a client reads one, so the Jellyfin Android TV
  client opens a movies or tvshows library instead of terminating, and keeps opening it on the second and later clicks.
  That client reaches the member twice: it resolves a library click from the views listing, and before opening a card it
  re-reads the item from `GET /Items/{id}` and replaces its own copy with the answer. Both answers were missing the
  member, the second one because a library root went through the DTO builder without it, so the fix is at the source —
  a library root now carries the member from the DTO that builds it, and an item proper keys its bucket on its own
  identifier when it is the plain folder and on its kind otherwise (`items.get.R12`, `items.views.R9`). `GET /UserViews`
  publishes the same value on every entry it lists. That client resolves the destination of a library click from this listing
  and dereferences the member without a null check when the entry's collection type is `movies` or `tvshows`; it was
  absent, so the client process ended before it asked for anything, which is why the failure left no trace on the
  server. Both view routes now publish it whether or not `Fields` names it (the reference adds it to the field set of
  that route on its own), keyed on the entry's own identifier for a library root — one bucket per library, so a client
  can remember grid size and order per library — and on the entry's kind for the two view entries this server
  synthesizes (`items.views.R9`).
- `GET /Shows/{seriesId}/Episodes` honours `StartItemId` and `AdjacentTo`, so the Jellyfin Android TV client plays the
  episode the viewer picked. That client plays an episode by asking for this route with `startItemId={episodeId}` and
  starting the player at the first item it gets back; the parameter was ignored, so the list always began with the
  first episode of the series and every tap played episode 1. The route now begins at the named episode
  (`startItemId`) or centres on it (`adjacentTo`, at most three items) in its own season-then-episode order, narrows
  by `seasonId` first, empties the result when the anchor is not one of the series' episodes, and reports in
  `TotalRecordCount` what the anchor left rather than what the page kept.
- A playlist answers `DateLastMediaAdded` (issue #125): the instant entries were last added to it, kept at full wire
  precision, moving when an entry is added (creating with entries, `POST /Playlists/{id}/Items`, or an update whose
  `Ids` leaves entries behind) and staying put when one is removed, when the entries are reordered, when the list is
  replaced by an empty one and when the playlist is renamed. A playlist nothing was ever added to publishes no member
  at all instead of the zero time, which is what the reference does. The instant has its own row
  (`playlist_last_added`, migration 0070) because the item row is rewritten by every metadata refresh, and a row's
  absence is exactly the "nothing was ever added" answer.
- `DateLastMediaAdded` is published on every route that is not a listing (issue #124). The member was missing from every route that is not a
  listing — the read, its per-user alias, `GET /Items/Root`, the all-zero item id and `GET /Users/{userId}/Views` —
  while the reference answers it there without being asked and lets `Fields` gate it only in a listing. A `Series`
  reports its newest episode's `DateCreated`, every other folder the zero time, and a `Movie`, an `Episode` or a named
  item no member; a library root read through the route and each view of a user carry the zero time as well. A
  `Playlist` answers the instant of its last addition (`playlists.item.R5`).
- `GET /Items/Latest` no longer cards a folder that holds no media (issue #122). The scan keeps the `Series` and
  `Season` rows of a folder whose files are gone — the reference does the same, and lists them in `/Items` and in
  `/Shows/{id}/Seasons` — but the row that dates a card by the newest *episode* answers none for them, so a leftover
  series folder no longer shows a season with no picture and `ChildCount` 0 in "recently added". The ranking reads
  episodes only, and a season holding none is never the representative. In a listing, `DateLastMediaAdded` for
  a series with no episode is the zero time, like the reference, instead of an omitted member.
- `GET /Search/Hints` answers a request with no `Limit` with its first hundred hints, like the reference, instead of
  every match (issue #116): a one-letter term on a production catalog returned 51 908 hints — 11.9 MB of JSON and
  13.4 s of CPU per request, from a query any client can repeat. An explicit `Limit` above 100 is still honored;
  the default is not a ceiling. Ranking also reads the stored folded name (`items.name_key`) instead of folding it
  per row with a Go call.
- The one-time fill of the stored search keys is recorded (`store_state`, migration 0069) instead of being
  inferred from empty keys. A name made only of punctuation — a music album called `<|°_°|>`, an episode called
  `/` — folds to an empty key, so "no row is missing its key" would never be true and every start would walk the
  catalog again. Found on the production catalog, which has exactly those two rows.
- `GET /Search/Hints` got much cheaper to ask (issues #18, #113). The ranked union is executed once instead of a
  `COUNT(*)` over it followed by the page, with a `Limit` the count is what the limit kept (`search.hints.R9`) so
  nothing beyond the page is computed, and the media rows of a page are loaded in one statement instead of one
  `GetItem` per hit — a page of ten hints went from 12 statements to 3. The folded search keys are stored
  columns (`items.name_key`, `items.original_title_key`, `named_items.search_key`) instead of a Go call per row
  per column, and the names half reads `item_names` — one row per name an item carries — so a search visits the
  carriers of the names it matched instead of grouping every name in the catalog: on a copy of the production
  catalog (22 545 items, 62 123 names) the local desktop went from 1 401 ms to 83 ms for a names-only search,
  from 1 589 ms to 162 ms for an unscoped one, and from 131 ms to 61 ms for the request the client makes. A
  database that predates these columns and this table is filled once at startup, in one transaction, which adds
  a few seconds to the first start after the upgrade.
- A transcode job whose client went away ends by itself: the job counts every playlist, initialization-segment
  and segment request, and 60 seconds after the last one — the reference's window, measured — it resumes a
  throttled encoder, kills it and removes its directory, so a closed tab no longer leaves an encoder running
  to the end of a film or a suspended encode filling a directory forever (issue #99,
  `playback.encodings.R3`). A paused client is treated like a gone one, as the reference does: the next
  request starts a new job at that position. The reference re-arms the same timer while its throttler holds
  the encoder, so a suspended abandoned job dies there about eight and a half minutes after the last request
  and here at 60 seconds.
### Added
- A plain folder view, for clients whose library page is a flat grid of media items: with the dashboard's
  "Display a folder view to show plain media folders" on (`EnableFolderView`), both view routes list a `Folders`
  view whose listing answers the libraries the caller may read plus the playlists folder, and `Recursive`
  changes nothing there because the view is a container of the media roots, not a walk of the catalog. The
  identifier survives the setting being switched off and on and the server restarting, as the reference's does
  (issue #107, `items.views.R8`). Measured on the reference: hiding a library through `MyMediaExcludes` takes it
  out of the views list and leaves it inside the folder view.
### Changed
- A `tvshows` library that points at the series directory itself — the layout of a library holding a single
  course — names the `Series` after that directory instead of after the season folder inside it, and the seasons
  and their episodes sit under it as they do anywhere else (issue #105, `items.names.R14`). A root is that series only when every folder inside it is a season folder spelled `Season <n>`, `S<n>` or `Specials`; folders named `Series <n>`, and folders holding their own seasons, stay series of their own, as the reference has it. The `Path` reported
  for that series is the series directory, not the season directory the reference reports there (`DIV-52`).
- Every scanned item points at the row of the directory it was found in: `Folder` items, the movie a one-movie
  folder collapses into, and `Series` rows now carry the `ParentId` the reference gives them, so a client can walk up
  from any item to the library without reading a path (issue #104, `items.names.R13`). The row of the library's own
  directory is the parent of everything at the top level and has none itself — the reference parents that row to the
  directory above the library, which this server does not catalog (`DIV-51`).
- Embedded subtitle conversion honours `SubtitleExtractionTimeoutMinutes` from the Transcoding page (30 minutes
  as shipped, the shipped value again when the stored one is zero or less) instead of a fixed two minutes
  (issue #82). `EnableSubtitleExtraction` and `EnableFallbackFont` are measured and documented as changing
  nothing here: the first gates only the reference's scan-time extraction, which this server does not do — its
  on-demand route answers whether the member is on or off, exactly as the reference's does — and the second was
  measured to change nothing about the conversion at all. See `DIV-50` and
  [spec rule](docs/contract/specs/subtitles.md#delivery).
- Throttling follows the Transcoding page (issue #78). With `EnableThrottling` on, a job's encoder is
  suspended while it is more than `max(ThrottleDelaySeconds, 60)` seconds ahead of the position the client
  has asked for, and resumed when the client catches up — checked every 5 seconds, the cadence measured on
  the reference, which throttles on the same gap (10, 20 and 45 all give 60 seconds there, 61 gives 61, 120
  gives 120). Off, the default, nothing is throttled and the encoder runs to the end, as before. This server
  suspends the subprocess (`SIGSTOP`) where the reference stops reading its output; the client sees the same
  thing either way. `EnableSegmentDeletion` and `SegmentKeepSeconds` are measured and documented as doing
  nothing on the reference for these playlists, so they do nothing here either. The transcode directory is
  swept at startup, which is the reference's `Clean Transcode Directory` task on the same files.
  [Spec and rules](docs/contract/specs/playback.md#hls).
- Fragmented MP4 HLS segments follow the request (issue #77). `SegmentContainer` is the segment file
  extension taken as sent, and the value `mp4` in any letter case is fragmented MP4: the media playlist is
  version 7, names its initialization segment as entry `-1` of the same scheme (`#EXT-X-MAP`, with
  `runtimeTicks=0&actualSegmentLengthTicks=0`), and its segments are `video/mp4` with `styp` boxes where the
  TS ones are `video/mp2t`. The job is the TS one plus `-hls_segment_type fmp4`,
  `-hls_fmp4_init_filename` and `-hls_segment_options movflags=+frag_discont+skip_sidx` — the reference's own
  flags — and a copied picture goes through the HLS muxer instead of the segment muxer, which writes no
  initialization segment. Every other value stays a plain extension (the reference writes MPEG-TS bytes
  under `.webm` and the like); a request that names no container is served what the offer decided, `ts`.
  The segment container is now part of the transcode's identity and the request's value wins over the
  profile's, as it does on the reference, which reads it off the query. Nothing of the TS path changed.
  [Spec and rules](docs/contract/specs/playback.md#hls).
- The quality mode of a re-encoded sound is now the client's to refuse (issue #76). It needs the server's
  `EnableAudioVbr` **and** the request's `EnableAudioVbrEncoding`, which the client profile reaches the HLS
  request as; a request that says `false` is encoded to its bit rate instead (`-ab`, the flag the reference
  writes for every encoder without a quality mode, where this server wrote `-b:a` — the same output under
  another spelling). The quality level follows the rate asked for, per channel (`-vbr:a` 1 below 32 kb/s a
  channel, 2 below 48, 3 below 64, 4 below 96, else 5, and 5 for a request with no rate), where this server
  always asked libfdk_aac for 5. Measured on the reference for both halves, and `EnableAudioVbrEncoding` is a
  validated boolean of the HLS routes (`true`/`false` in any letter case; `0`, `1` or a word is a `400` naming
  it). The members of a transcoding profile that this server does not act on are now measured and written
  down rather than assumed: `MinSegments` does not gate the media playlist (the reference answers the whole
  plan at once with it at 1, 5 or 10), `BreakOnNonKeyFrames` is not even written into the `TranscodingUrl` and
  cuts a copied picture the same way on or off, and `TranscodeSeekInfo`, `CopyTimestamps`,
  `EstimateContentLength` and the two `allow...StreamCopy` flags change nothing in what is served either.
  [Spec and rules](docs/contract/specs/playback.md#hls).
- Chapter stills follow the server's own options (issue #81) instead of compile-time constants.
  `ChapterImageResolution` picks the size — `MatchSource` (the default) keeps the video's size with
  non-square pixels squared, and the enumerated names are the fixed 16:9 sizes the reference writes, from
  `P144`'s 256x144 to `P1080`'s 1920x1080, whatever the source's aspect or size — `DummyChapterDuration`
  gives a file with no chapters a synthetic list (one chapter every that many seconds, `max(1, runtime /
  duration)` of them, named `Chapter N`, stored like real chapters and given stills, kept as they are for a
  file that carries its own), and `ImageExtractionTimeoutMs` bounds each picture's extraction. Every mapping
  was measured on the reference's own stills, its `Chapters` lists and its extraction command line; a member
  the document never named keeps the shipped value, so an untouched deployment writes what it always wrote.
  Two deliberate differences are recorded as `DIV-47` (`ParallelImageEncodingLimit` does not gate chapter
  stills in either server — measured — so this one keeps extracting serially) and `DIV-48` (a changed
  resolution rewrites the stills on the next pass here, where the reference keeps them until the media
  changes).
  [Spec and rules](docs/contract/specs/chapters.md#options).
- Trickplay extraction follows the server's `TrickplayOptions` document (issue #80) instead of a
  compile-time constant: one sprite set per width of `WidthResolutions` (ascending, never upscaled, so a
  narrow source collapses to its own width), `Interval` as the spacing of the thumbnails, `TileWidth`/
  `TileHeight` as the grid, `Qscale` as the quality of the extracted thumbnails and `JpegQuality` as the
  quality of the composed sheet, `ProcessThreads` as each step's thread count, `ProcessPriority` as the
  extraction process's priority, `EnableKeyFrameOnlyExtraction` to sample only key frames, and
  `ScanBehavior` `Blocking` to keep a library scan open until the sheets of the items it scanned are
  written. Every mapping was measured against the reference's own extraction command line and its served
  sheets; a member the document never named keeps the shipped value, so a deployment that never opens
  the Trickplay page extracts exactly what it did before. `EnableHwAcceleration` and
  `EnableHwEncoding` are stored and read, and software extraction stays the default: on a host with a
  working GPU the reference's own trickplay command line carried no hardware flag either.
  [Spec and rules](docs/contract/specs/trickplay.md#options)
- The transcoder reads the encoding settings the Transcoding page exposes (issue #75): `H264Crf` and
  `H265Crf` choose the constant quality (`-crf`), `EncoderPreset` the preset (`auto` keeping the cheap
  `veryfast` this server always wrote), `EncodingThreadCount` the thread count, `MaxMuxingQueueSize`
  the muxer's packet queue, `EnableAudioVbr` a quality mode instead of a bit rate, `DownMixAudioBoost`
  and `DownMixStereoAlgorithm` the gain and the matrix of a surround-to-stereo fold-down, and
  `DeinterlaceMethod`/`DeinterlaceDoubleRate` deinterlace a re-encoded interlaced source before the
  scale. Every flag was measured on the reference's own command line, the defaults reproduce the line
  this server wrote before (except `-max_muxing_queue_size`, now always written: ffmpeg's own default
  of 128 packets is the cause of the "too many packets buffered" failures the reference avoids with
  2048), and a deployment that never opens the page keeps behaving as it did. The hardware members,
  the tone-mapping ones and the throttling ones stay inert until their own issues.
  [Spec and rules](docs/contract/specs/admin.md#config).
- `GET /System/Configuration` answers the reference's whole server configuration document — all 53
  members with its defaults, from `ActivityLogRetentionDays` and `CacheSize` to `TrickplayOptions`
  (interval, tile size, widths, scan behaviour) and `ChapterImageResolution` — where it used to carry
  the five members this server acted on. A `POST` replaces the document, so a member left out falls
  back to its default and an unknown one is ignored, and the enumerated members
  (`ChapterImageResolution`, `ImageSavingConvention`, `TrickplayOptions.ScanBehavior` and
  `ProcessPriority`) are matched ignoring case and refused with `400` when the name does not exist. The
  dashboard's Playback pages read members of this document and now load and save against this server.
  [Spec and rules](docs/contract/specs/admin.md#config).
- An account carries a profile picture: `GET`/`HEAD /UserImage` serves it (anonymously, since a client
  draws it from an `<img src>`, with the `?tag=` cache rules — `public` alone, or
  `public, max-age=31536000, immutable` plus an `ETag` and `304` when the request names the tag),
  `POST`/`DELETE /UserImage` set and clear it (base64 body, its own `Content-Type`), and the legacy
  `/Users/{userId}/Images/{imageType}` family the web client's own profile page still calls does the
  same thing with the image type ignored. The user object advertises it as `PrimaryImageTag`, a value
  that changes on every upload so a re-uploaded picture is never served from a client's cache. An
  administrator may write any account's picture; a user only their own, and only with
  `EnableUserPreferenceAccess`. [Spec and rules](docs/contract/specs/user-image.md).
- The dashboard can drive another session: `POST /Sessions/{sessionId}/Message`, `/Viewing`,
  `/Playing`, `/Playing/{command}`, `/Command`, `/Command/{command}`, `/System/{command}`, and
  `POST`/`DELETE /Sessions/{sessionId}/User/{userId}` each answer `204` and push the command over the
  target session's `/socket` connection (`GeneralCommand`, `Play` and `Playstate` frames, asserted
  against the reference byte for byte). Permission is `EnableRemoteControlOfOtherUsers` plus being in
  the target session — never the administrator flag alone — and attaching a second account to a
  session is an administrator's act, because that session's playback is written into every attached
  account. [Spec and rules](docs/contract/specs/session-control.md).
- A Jellyfin client finds this server on the local network instead of asking for its address: the server
  answers the client discovery broadcast on UDP port 7359 (`who is JellyfinServer?`) with its address, id and
  name, the way a client expects. The reply names an address on the asking client's own subnet, honors the
  network section's `EnableIPv4`/`EnableIPv6`/`IgnoreVirtualInterfaces`, and is gated by `AutoDiscovery`, which
  is read per datagram. [The Networking page is mapped member by member in `docs/16`](docs/16-networking-page.md),
  including the settings that are still stored without effect.
- `[intentional deviation]` The discovery reply announces the port this process serves on, taken from
  `-discovery-addr`'s sibling `-addr`, where the reference announces its `InternalHttpPort` setting — the same
  value there, because there the setting moves the listener. `DIV-38` in
  [`docs/13-divergences.md`](docs/13-divergences.md).
- `[intentional deviation]` The web client's icon-only pictures — the favicon, the apple-touch and web-app
  icons, the splash mark, the drawer and server-button marks, and a notification's icon — are answered with the
  project's mascot instead of the Jellyfin one. The pictures that carry the wordmark (the login page's banner and
  the drawer's) keep the bytes the bundle ships, because a mascot stands for the mark, not for the name.
  `DIV-39` in [`docs/13-divergences.md`](docs/13-divergences.md), and
  [`docs/14`](docs/14-client-branding-and-admin-pages.md) §2.1 explains why the `CustomCss` route that needs no
  server work does not reach the favicon, the manifest icons or a notification.
- A client that crashes can send its own log: `POST /ClientLog/Document` stores the document verbatim beside the
  server's logs (the name carries the client and version, `GET /System/Logs` lists it) and
  `POST /Sessions/Capabilities` — the short form of the capability report, with the state in the query — answers
  `204` instead of `404`. Both were found in one measured session: the Android TV client posted the short form
  right after sign-in and the log document minutes later, and got `404` for both, so its crash left no trace
  anywhere. Uploads are capped at 1,000,000 bytes, the reference's own measured boundary, and pruned to the
  newest 32 ([`DIV-41`](docs/13-divergences.md)).

### Changed
- The access log names the client that made each request: one line now carries
  `client="…" version="…" device="…"` beside the method, path, status and duration, taken from the
  `MediaBrowser` header every official client already sends, quoted and length-bounded. A request with
  no such header logs exactly as before. Added after a production triage where a repeated ~130 MB
  library sweep could not be traced to any of the four clients on the network
  ([`docs/03`](docs/03-architecture.md#the-access-log)).

### Fixed
- **Search now looks at an item's original title.** `GET /Search/Hints` and `GET /Items?SearchTerm=` matched the name
  only, so a movie whose `.nfo` carries `<originaltitle>Ultimate Factories</originaltitle>` answered nothing for
  `Ultimate Factories` — which is how a series named by its localised title becomes unfindable. The reference searches
  the original title too (measured on 10.11.11); the term is folded on both sides here, so an accented original title is
  also findable by its accented text (`DIV-42`, `search.hints.R3`, `items.search.R1`, scenario
  `search.items.original-title`).
- **Direct play from the official Android TV client.** `GET /Videos/{itemId}/stream` and
  `GET /Audio/{itemId}/stream` (with or without a container suffix) now answer without a credential, as the
  reference does — the client's player sends none at all, so every direct-play attempt got `401` and playback
  stopped within a second while transcode playback kept working. A credential that resolves to nothing is
  served just the same, and every neighbouring route (`master.m3u8`, `hls1/…` segments, trickplay,
  `AdditionalParts`, `/Items/{id}/Download`, `/Audio/{id}/universal`) still refuses an anonymous caller with
  `401` (`playback.stream.auth.R1`, scenario `playback.stream.anonymous`).
- The discovery reply no longer glues a `BaseUrl` that is not a path onto the address: an install whose
  network section held its public URL answered `http://<host>:8096/https://<its own host>`, which no client
  can use. A value that does not start with `/` is dropped and the plain address is announced.
- A copied picture's playlist no longer waits for a scan of every packet of the file. The key frames are
  read from the container's own index (Matroska `Cues`) and kept in the catalog, so a 3.3 GB film answers
  its first media playlist in 112 ms instead of 8.5 s (28 s cold from the array), with the same times to
  the millisecond, and the answer survives a container recreate — the cache that used to hold it lived in
  `/tmp` inside the container, which is why a deploy was followed by a 30 s wait to start a film.
- A credit's photo whose stored source is a path this server cannot read is no longer advertised, so a details
  page stops requesting pictures that can only answer `404`: on a library migrated from a Jellyfin install 14,078 of
  its 20,657 credits carried such a path, and one details page asked for nine pictures and got nine `404`s. That page
  now publishes three tags, one per credit whose photo is really reachable, and all three answer `200`.
- A card picture asked for at a size is answered at that size. A `fillWidth`/`fillHeight` box now makes the
  server produce the picture again instead of serving the stored file: on production every card on the home
  screen was arriving as the original poster — one home view pulled 13.6 MB of pictures where the reference
  server answers ~2 MB for the same screen.
- Pictures are answered as WebP when the client says it takes one (`Accept: image/webp`), which the web client
  always does, and in the source's own format otherwise. The answer names `Accept` in `Vary`.
- Answers are compressed: JSON and text go out gzipped when the client accepts it (one movie library's
  "recently added" answer is 246 KB of JSON, 47 KB gzipped), as do the bundled web client's files (3.8 MB of
  JavaScript, ~1.1 MB gzipped).
- The bundled web client's files carry `Cache-Control`: a versioned bundle is `immutable` for a year, the
  entry point and the root files are always revalidated, so a new build is still picked up.
- A listing page asked the store one question per card — the item's picture refs, its playstate, a folder's
  leaf counts, two counts and one lookup per ancestor — and an episode card asked for its ancestors' pictures
  once per inherited field, 49 lookups for one card. A 100-episode page made 5,901 statements and took 265 ms;
  it now makes 4 and takes 42 ms. A 600-episode page went from 1,444 ms to 164 ms and a 300-season page from
  813 ms to 101 ms. The answers are unchanged: six routes, including `GET /Items/Latest` unscoped and
  `GET /UserViews`, were compared field by field against the previous build and are identical. Two tests pin
  the property: a page's statement count does not grow with the page, and with the batching disabled they
  report 5,600 picture lookups for 100 cards.
- A grouped "recently added" row for a TV library took 640 ms for 16 cards on a 6,187-item library; it now
  takes 140 ms. The row asked four store reads per card (that card's 24-hour window plus three counts: the
  season's episode total, the series' season total, and the season's children); those are now five batched
  reads for the whole row, whatever the pool holds, and one fetch for the picked items. A test pins the
  property: the same request over a pool of 12 series and over a pool of 60 costs the same number of reads.
- `GET /Items/Latest` with a parent TV library took 8.3 to 9.3 seconds on a large library and could leave the
  home screen waiting; it now answers in 0.56 to 0.63 seconds. The "is this series fully watched" check is one
  grouped query instead of one per episode, and the 24-hour window is applied by the database instead of being
  read and filtered in memory.
- `GET /Shows/NextUp` took 4.4 seconds to answer an empty list, because it walked every series in the catalog
  and read every episode of each; it now starts from the series that have play activity and answers in
  milliseconds.
- A credit's photo whose `<thumb>` names a path this server cannot read (a Jellyfin install writes its own
  config path there) is no longer stored, and the local `.actors` folder beside the media is used instead, so
  cast cards stop answering `404`: on a migrated library 20,657 credits carried such a path and one had a
  readable photo. A photo replaced on disk is noticed by its modification time, and a source that failed once
  is not advertised again until the retry window passes.

- `GET /Items/Latest` without a parent library — the "recently added" row the home screen draws — now comes back
  with one card per series instead of the flat list of episodes, seasons and series rows it used to answer, ordered
  by each series' newest addition. `groupItems=false` no longer lists `Season` or `Series` rows either. The row also
  publishes `DateLastMediaAdded` when `Fields` asks for it, and a file whose modification time sits in the future is
  dated by the scan instead of by that future time.
- Saving the home-screen order works. `POST /Users/{userId}/Configuration` stored `OrderedViews` and then nothing
  read it, so the libraries kept their default order after the page said "Settings saved". `GET /UserViews` and
  `GET /Users/{userId}/Views` now order the views by it — the views it names first, in its order, the rest behind
  them in the default order — and the same applies to the libraries the page unchecked from "My Media"
  (`MyMediaExcludes`), which are hidden unless the request asks with `includeHidden=true`.
- The "recently added" row follows the account's preferences: `HidePlayedInLatest` drops what the user already
  watched (an explicit `isPlayed` still wins, as on the reference) and `LatestItemsExcludes` takes a library out.
  `GET /Users/{userId}/Items/Latest`, the per-user spelling the home screen also calls, is served with the same
  authorization as the views route.
- The preferences page renders again. `GET /UserViews/GroupingOptions` (and the legacy
  `GET /Users/{userId}/GroupingOptions`) answer the library folders a user may group into one view, which the
  client loads beside the user's views and hides its loading indicator for only once that request succeeds: a
  404 left the page blank with a spinner that never stopped. The response is the groupable collection types only
  (`movies`, `tvshows`, and libraries with no collection type — not `music`, `musicvideos`, `homevideos` or
  `books`), ordered by name rather than by sort name, which is why `10 Coisas` comes before `9 Vidas` there.
- Release notes render again. `conventional-changelog-conventionalcommits@10` ships its own
  `@conventional-changelog/template`, which needs `conventional-changelog-writer@9` or newer, while
  `@semantic-release/release-notes-generator@14` depends on writer 8: every step of the release succeeds until
  `generateNotes` renders the template, so the release pipeline broke and only a push to `main` could show it.
  The preset is back on `9.3.1`, the last major that this notes generator can render, and
  `scripts/release-notes-check.mjs` does that one render offline — it fails today with preset 10 and passes with 9 —
  so the next bump of either package is answered on the pull request.

### Added
- Cast and crew photos. `BaseItemPerson.PrimaryImageTag` is published for a credit that has a photo, which is the
  field jellyfin-web builds the avatar URL from — without it the client draws an empty circle and never asks for
  anything. The photo's source is kept at scan time (a Kodi-style NFO credit's `<thumb>`, or the provider credit's
  profile URL) and the picture itself is downloaded on the first `GET /Items/{personId}/Images/Primary`, then served
  from disk through the existing item image route, size parameters included. Concurrent requests for one person
  cause one download, a URL that does not answer is one attempt followed by a day of quiet (`failed_at` in the new
  `person_images` table), and changing the URL in the library retries at once. `[intentional deviation]` — the
  reference downloads during the scan instead (`DIV-33`).
- `internal/imagefetch`, the one guarded path both of the server's own image downloads go through: `http`/`https`
  only, no non-public address unless the operator allowlists the host (`TINYFIN_IMAGE_HOSTS` / `-image-hosts`), an
  8 MiB body ceiling (the scanner's provider download previously read the whole body with no bound), and a body that
  must sniff as an image. An NFO `<thumb>` is untrusted input from inside the library, and the reference fetches it
  unguarded. `[intentional deviation]` — `DIV-34`.
- A check that every scenario in `docs/contract/scenarios` has an entry in `docs/contract/baseline.json`, run by
  `go test ./internal/conformance` and by `conformance lint` (so the 24-second contract job reports it). A scenario the
  baseline does not know is compared as `NEW`, never as a regression, so it could fail on every run and gate nothing;
  six scenarios were in that state, `images.api.size` among them, whose rules were counted as unverified (10/11)
  although it passed. The check also reports an entry that names no scenario (renamed or deleted, counts stayed high)
  and exempts the `fresh-server` scenarios, which no baselined run selects.
- `GET /Users/{userId}/Views`, the legacy form of `GET /UserViews` that older clients and the published SDK still
  call: the same items in the same order for the user in the path, `403` for another user's views and `404` for an
  identifier that names nobody. `GET /UserViews` now honors its `userId` parameter the same way, except that an
  unknown identifier is `403` there and not `404`.
- Container images published on every release, for `linux/amd64` and `linux/arm64`:
  `ghcr.io/rafaelvieiras/tinyfin` (API only, MIT only) and `ghcr.io/rafaelvieiras/tinyfin-web` (bundles the
  GPL-2.0 `jellyfin-web` build). Every push to `main` also publishes `edge` and `sha-<commit>`.
- `compose.yaml` and `.env.example`, so a first run needs no build step.
- `semantic-release` cuts the tag and writes the GitHub Release notes from the Conventional Commits. It does not
  touch this file: the entries below are written by hand, with the `[intentional deviation]` markers the project uses.

### Fixed
- Library lists are ordered by the library's sort name, the way item titles are: case and accents folded, numbers
  compared as numbers. `GET /UserViews`, `GET /Library/MediaFolders` and the root form of `GET /Items` were ordered
  by the bytes of the name, so `10 Coisas` came before `2 Coisas`, every capital before every small letter and every
  accented name after `z`, which is not the order the reference server gives. The views list also stopped switching
  comparators when the user could read a playlist. `GET /Library/VirtualFolders` lists the libraries newest first,
  like the reference, instead of sorting them.

### Changed
- The runner can re-run a failed scenario once (`-retry-failed`), which CI does per shard: a few scenarios read
  state the server builds in the background — a box set still being assembled, a frame still being extracted — and
  with the suite split across runners the timing that hid that is gone. The retry is printed as `RETRY <id>`, with
  the first attempt's failure, and the result carries the attempt count, so a flake is visible instead of silent.
- CI ran the conformance suite in one job, one server and one serial loop, so 33 minutes of every pull request
  were spent there: 30 m 01 s of 921 scenarios, 2 m 01 s of media tree, 35 s of apt, and nothing else worth naming.
  The suite is dealt to six shards on six runners, each against its own throwaway server, weighted by the minutes
  each scenario file measured (`docs/contract/shards.json`, 4.9 minutes per shard instead of the 2.3 to 11.8 a deal
  by scenario count gives, because a file's cost is not its length), the risky scenarios run as a seventh job of the
  same shape, and every job restores the media tree and the tool packages from the branch's cache instead of waiting
  for a job that produced them, so all seven start together; the suite also names its ten slowest scenarios now, so a shorter
  run has something to aim at. The job that answers in seconds (format, vet, contract lint, coverage) no longer
  waits behind the one that compiles, the ffmpeg tarball and the tool packages are cached, and the action pins move
  to `setup-go` v7.1.0, `cache` v6.1.0, `upload-artifact` v7.0.2 and `download-artifact` v8.0.2.

### Fixed
- The conformance runner never answered a socket the server asked to keep alive, so an open socket was dropped after
  the server's 60 s lost timeout — a connection that said nothing is a connection that is gone. A scenario that waits a
  minute for one `LibraryChanged` and then a minute for the next crossed that limit, and the push it was waiting for
  was flushed with no connection to go to. Sockets now send `KeepAlive` every 20 s, like a real client.
- A socket wait that times out now says what the socket did receive, and the runner can trace every step with its
  start time (`-trace`): a message that arrived with the wrong content used to look exactly like one that never came.
- The conformance runner can look at everything a socket received (`lookback`) instead of only what arrives after
  the step starts, which is what an assertion of the form "this change was pushed" needs: the push may land while
  the previous step is still running, and a wait only looked forward from the message it matched last.
- A change the realtime monitor picked up was never pushed. Its rescan walked the library and cataloged the new
  files, but outside the tracking that turns a walk into a `LibraryChanged`, so a client that never asked for a
  refresh went on showing the old list — and the scan a client runs afterwards found nothing new to report, which
  lost the change for good. The rescan is tracked like any other scan now.
- A login now registers the session, as the reference does: `GET /Sessions` lists the device straight away with empty
  capabilities, before the client reports anything, and `POST /Sessions/Logout` removes it. Tinyfin used to list a
  session only after `POST /Sessions/Capabilities/Full`, so a client that logged in and never reported capabilities was
  invisible to the admin dashboard, and a logged-out device stayed listed.
- Chapter pictures and trickplay sheets pinned ffmpeg's decoder to a single thread. Measured on a 1080p source,
  one picture took 256 ms that way against 145 ms with ffmpeg's own thread count (1.8x slower), and the decode of a
  whole video, which is what one trickplay sheet costs, took 3.1 s against 0.8 s (3.9x slower). Neither step pins the
  thread count any more; the reference does not pin it either, and `-trickplay-concurrency` remains the knob that
  bounds how much CPU a batch takes.
- A chapter's picture was the single frame at the chapter mark, so a chapter that opens on a black frame or a fade
  got a black or a blurry picture. It is now chosen out of the 24 frames that follow the mark, as the reference does
  (measured on a chapter opening in a black segment: a 672-byte black still before, a 10 KB picture after). Chapters
  near the end of a file behave as before: with no frame left to read, no picture is written and the item stops there.
- The server's background loops (socket watchdog, library monitor, task scheduler) ran on a context nothing could
  cancel, so `SIGTERM` stopped the http server and left them writing under the data directory until the process
  died. `Server.Shutdown` now ends them, stops a chapter or trickplay batch the way the stop button does, and waits
  for all of it; the binary calls it on `SIGINT`/`SIGTERM`. The tests call it too, which closes the race that made
  `TestSystemInfoStorage_WebFolderPresentWhenSet` fail on CI with `t.TempDir` reporting "directory not empty".
- `MaxRuntimeTicks` was decoration: a trigger's runtime limit was accepted, stored and echoed back, and never
  looked at, so a batch that outlived it ran to the end. Measured on a small library, extracting chapter pictures
  costs about 4.6 s per picture (258 pictures, 19 min 44 s for 18 films), which puts a full pass over the series
  libraries around 17 hours — four times the four hour limit the reference's default trigger carries. A run fired by
  a trigger now stops when it passes that trigger's limit and reports `Cancelled`, the same end a manual stop gives
  it; a run a client starts itself carries no limit (`admin.tasks.R13`).
- `CurrentProgressPercentage` was `0` for the whole of a chapter or trickplay batch, so the dashboard showed a
  determinate bar frozen at zero for the twenty minutes the measured batch took. Both generators now report the
  share of the items their batch has examined, and the server pushes a `ScheduledTasksInfo` update per whole
  percentage point, the way the library scan already did (`admin.tasks.R1`).
- The scheduled-task rows in `docs/11` and the coverage overlay described a server that no longer exists: they
  said `GET /ScheduledTasks` reports one task, that `Triggers` is always empty, that no scheduling engine exists
  and that the per-task routes are catalog-only. The server has reported the reference's twenty tasks, persisted
  and honored triggers through a 30 s scheduler, cancelled running batches and served those routes. `docs/COVERAGE.md`
  also listed `POST /ScheduledTasks/Running/{taskId}` and `POST /ScheduledTasks/{taskId}/Triggers` as planned,
  because they share one route pattern and the registry matches routes by literal path; the overlay now names that
  pattern with `via`. Totals move to 205 registered and 173 verified.
- `scan.push.add-and-remove` asserted `scan.push.R3` (two additions a few seconds apart share one `LibraryChanged`)
  without establishing the rule's precondition, the quiet period the batch timer starts from: a batch an earlier
  scenario had armed could collect the first movie and flush before the second was copied, splitting the message
  and failing the scenario. It waits 31 s first now. Seen once on CI, in a run where the scenario followed others
  that scan within the same window.

## [0.1.0] - 2026-11-10

First release. Everything below landed before it: the project was developed in the open from the start and
the entries are kept as they were written, one per change. The scope is a Jellyfin 12 compatible server for
one household's libraries, not a drop-in replacement for the reference (see `docs/13-divergences.md`).

### Known issues

- A copied HLS job that starts in the middle of a file does not carry the seek in its segment timestamps on a current
  ffmpeg (`playback.md` R9). The shift is the segment muxer's `-output_ts_offset`, an option that muxer honors up to
  ffmpeg 4 and drops from 7 on. Measured on one file, for a job that starts at 7.023 s: ffmpeg 4.4.2 writes
  17.023/23.023/31.023 s, jellyfin-ffmpeg 7.1.4 (the build the image bundles) writes 10.023/23.023/31.023 s, and
  jellyfin-ffmpeg 8.1.3 (the reference's) writes 17/31 s — the shift arrives, the 13 s cut is skipped. The HLS muxer
  honors the option on both builds, but it cuts by its own grid and, on a seek that lands exactly on a key frame,
  writes the file from the start on 7.1.4; the two muxers are not interchangeable without design work against the
  reference. `TestKeyFramesAndSeekedCopy` reports the measurement and skips where the build differs.

### Added
- `GET /Items/{itemId}/Images/{imageType}` answers at the size the request asks for (`images.api.R4`): `width`/`height`,
  `maxWidth`/`maxHeight` (capped in that order), `fillWidth`/`fillHeight` and `quality`, all measured against the reference
  one member at a time. A stored picture is never enlarged, and a request that asks for nothing — or for more than the file
  already is — is still answered with the file's own bytes. The answer keeps the stored format (a PNG library card is still
  a PNG at 300x169), a JPEG made again without a quality gets the reference's default of 100, and a member that is not an
  integer is a 400. `format` and `Accept: image/webp` are not implemented on item pictures — `DIV-29` in
  `docs/13-divergences.md`. The size arithmetic lives in `internal/picture`, shared with chapter pictures, and the resized
  bytes are cached beside the originals so a library screen does not re-encode the same poster on every scroll.

- A media library has a picture of its own (`admin.md` `admin.libraries`, `GET /Library/VirtualFolders`,
  `internal/libraryart`): the folder reports `PrimaryImageItemId` whenever it has one, and
  `/Items/{libraryItemId}/Images/Primary` serves it — the same routes, list/upload/delete included, an item's artwork
  already uses. jellyfin-web only draws a library card image when that field is present, so a library without one showed
  the collection-type icon. The library item itself carries `ImageTags.Primary` (and `ImageBlurHashes`,
  `PrimaryImageAspectRatio`) the way the reference's `CollectionFolder` does: serving the bytes is not enough, since the
  client builds the image URL only from an item whose tag is set. The server composes one when a library has none: a 16:9 PNG of up to four of the library's
  own pictures as slanted bands with the library name in white, written once after the scan that cataloged those posters,
  so it stays stable across later scans. A band takes the item's backdrop when it has one and its poster otherwise, so a
  band shows a whole frame instead of a crop. The name sits under a uniform dark overlay over the whole card (38% of the brightness
  taken away): four unrelated pictures are busier than the reference's single still, and the bright patch that hurts the
  white text can land anywhere on the card, not just behind it. The name is set in DejaVu Sans Bold (embedded, Bitstream Vera license beside
  it) at the size and position the reference's own images measure — 391x87 ink centred at y=260 of 540 — instead of the
  Go font, which came out a fifth narrower. A library with no artwork gets none. **[intentional deviation]** the reference
  server generates a single-still image of the same size; the mosaic is this project's look, the contract around it is
  the reference's. Keys are `(library_id, kind)` in their own table, because a library is not a catalog item here.


- A `DeviceId` that carries the caller's own account id is the same device without it (`devices.md` R11-R12,
  `devices.json`, 1 scenario): clients that append the account id to their device id after a sign-in (the Android app
  sends both spellings) no longer land in the store twice, and the next login collapses the entries, tokens and
  sessions a previous sign-in left under the suffixed id. **[intentional deviation]** the reference keeps the two
  spellings as two devices.
- A device is a per-device-and-user record (`devices.md` R1-R10, `devices.json`, 5 scenarios): `GET /Devices` has one
  entry per `DeviceId` and account (`admin.devices.R1`-`R3`), a login revokes only that account's earlier token on the
  device, and `userId` is validated but does not narrow the list. `GET`/`POST /Devices/Options` keep one custom name per
  `DeviceId` that shows on every user's entry and outlives `DELETE /Devices`; an authenticated request carrying `Device`
  and/or `Version` refreshes the name and version of its owner's entry; `DELETE /Devices?id=` removes every entry of
  the device and revokes every token issued to it (an unknown id is a `400`, a missing one a `204` no-op); deleting an
  account removes its entries and leaves other accounts' entries on the same device.
- The administration pages report what the reference reports (`admin.md` R5, `config.R6`-`R8`, `admin5.json`, 4
  scenarios): every entry of `GET /Library/MediaFolders` carries `Path` and `Etag`, `GET /System/Configuration` is
  readable by any signed-in user like the network section, and `HardwareAccelerationType` accepts the reference's names
  ignoring case and surrounding whitespace and reports the lower-case one. **[intentional deviation]** any other
  `HardwareAccelerationType` is a `400` that leaves the section unchanged, where the reference answers `500`.
- Library changes reach the open sockets (`scan.md#realtime-push` R1-R8, `scan_push.json`, `playstate.push.R5`-`R6`,
  `playstate_push.json`, 5 scenarios): a scan or refresh that catalogs, updates or forgets items, a library add or
  remove and an item refresh push a batched `LibraryChanged` (the first change starts a 30 s timer, later changes join
  the same message) carrying `ItemsAdded`, `ItemsRemoved`, `ItemsUpdated`, `FoldersAddedTo`, `FoldersRemovedFrom` and
  `CollectionFolders`; each user is told only what their libraries let them see, `ItemsRemoved` aside. The rating
  routes (`POST`/`DELETE /UserItems/{itemId}/Rating` and their legacy form) push a `UserDataChanged` with `Rating` and
  `Likes` like any other user-data write, and an item that sits directly in a library folder now lists that library
  folder as its parent entry, with the `UnplayedItemCount` and `PlayedPercentage` of the leaves it holds.
- Sessions survive a restart (`playstate.md#session` R20): the registry behind `GET /Sessions` writes each session
  through to the store on every update (a capability report, a playback report, a socket connection) and reloads it at
  startup, so a restart no longer empties the dashboard and a client keeps its session id. Live playback state and
  `TranscodingInfo` stay in memory — a restored session reports no now-playing item — and `DELETE /Devices` and account
  deletion remove the stored session with the entry. The reference keeps sessions in memory only.
- A transcode description follows the segment request that started the job (`playstate.md#session` R17-R19,
  `playstate3.json`, 2 scenarios): `TranscodingInfo.Container` is the extension of the requested segment file, spelled
  as it was asked for (`0.ts` gives `ts`, `0.TS` gives `TS`), whatever `SegmentContainer` says; a segment the running or
  finished job already produced, or the one it is writing, is served without restarting the job; and a segment served
  that way describes the stream again when the device has no description on record (which a stopped report leaves it
  without), while a description that is merely hidden stays hidden.
- A video extra gets a `Primary` picture taken from its video, like the item it hangs off (`images.md#frames` R3, 3
  scenarios): local trailers, special features of every kind (featurettes, behind the scenes, deleted scenes,
  interviews, scenes, shorts, samples, clips, unnamed extras), theme videos and the additional parts of a stacked
  movie, whether they hang off a movie, a series or a season; theme songs (audio) get none.
- The `charenc` of a text burn-in comes from an exact implementation of the reference's statistical charset detector
  (`bitmap.md#charset-detection` R1-R20: byte-order marks, coding state machines, CJK distribution and hiragana
  analysis, single-byte language models, Hebrew and Latin-1 probers, escape sequences, single-precision confidences)
  replacing the older heuristic; all 84 recorded reference answers are reproduced, short and ambiguous samples
  included (`TestDetectCharsetCorpus`).
- The media sources on an item (`GET /Items`, `/Items/{id}`, `/Users/{userId}/Items/{id}`) report `SupportsDirectStream`
  and `SupportsTranscoding` from the caller's playback flags like the reference (`playback.md#item-sources` R1,
  scenario `playback.item.stream-flags`): a track is always streamable and transcodable with
  `EnableAudioPlaybackTranscoding`, any other file streamable with `EnablePlaybackRemuxing` and transcodable with
  `EnableVideoPlaybackTranscoding`, whatever its container or path kind.
- `DELETE /Videos/ActiveEncodings` stops the encodes of a play session (`playback.md#encodings` R1-R2, scenarios
  `playback.encodings.delete`/`restart`): both `DeviceId` and `PlaySessionId` are required (`400` problem
  otherwise), the session is matched by `PlaySessionId` alone without regard to case, any signed-in user may call it,
  HLS jobs and progressive streams end and the next segment request starts a new encode. A transcode job is now
  named after the device, the play session and the parameters that change the output (another session never
  reuses a job).
- 10-bit pictures are held to a higher rate like the reference (`playback.md#hls` R17, scenario
  `playback.hls.rate-ten-bit`, fixtures from `scripts/conformance-rate10.sh`): the figure after the 2.5 / 2 step is
  multiplied by 1.5 up to a 4 Mb/s source, 1.2 up to 8, 1.1 up to 12 and 1.05 above, for the master `BANDWIDTH` and the
  encoder `-maxrate` alike (118 measured files, no exception). A target more efficient than the source (H.264 to HEVC)
  no longer lowers the figure.
- `scripts/conformance-media.sh` also builds a dual-layer Dolby Vision stream (base layer plus interleaved
  enhancement layer NAL units, record patched to profile 7 with the layer present) for the Matrix2 library.
- Chapter picture overlays and WebP follow the reference (`chapters.md#images` R15-R16, scenarios
  `chapters.images.count-digits`, `blur-box`, `blur-edges`, `crop-whitespace`, `webp-lossy`): the unplayed count
  uses the reference's measured digit bitmaps (24 px for one or two digits, 18 px from three) and circle mask;
  `blur` is Skia's box-filter blur on an opaque picture surrounded by nothing (edges lose alpha: dark in a JPEG,
  transparent in a PNG/lossless WebP; sigma capped at 532, two boxes of 1.5x window from window 256); WebP below
  quality 100 is a lossy VP8 key frame from a new pure-Go encoder, and a WebP quality outside 0-100 is an empty
  `200` body. `cropWhitespace` is proven a no-op for chapter pictures. The conformance runner gains
  `expect.image` (size and pixel asserts) and `hexprefix`/`hexcontains`/`bytes_lte`/`bytes_gte` text ops.
- Burn-in fallback fonts and plain-text `.mks`, wave 29 (`bitmap.md` R8, `subtitles.md` R13, `playback.md` R17,
  scenarios `subtitles4.*`, fixtures from `scripts/conformance-subs4.sh`): the Docker image ships DejaVu Sans and
  WenQuanYi Zen Hei with a `fonts.conf` (`deploy/fonts.conf`), the same fallback faces as the reference image
  (libass drew no text at all in the distroless image: no fontconfig configuration); a host without any gets a
  generated minimal configuration for the ffmpeg process and the first system font directory as `fontsdir`;
  decoded frames of a burned-in missing font with Latin, CJK, Cyrillic and Greek text are identical to the
  reference's. A file named `.mks` with plain-text content is served as the format it holds at every position
  (it answered `404` before; the reference never does). A copied sound is cut at the position asked for also when
  the picture is clamped to the start of a short file. The conformance runner gains the text assertions
  `minlen`/`maxlen` and the capability `ffmpeg:noise-bsf` (`-ffmpeg`, default `$TINYFIN_FFMPEG_PATH`; always
  there for `-reference`).
- HLS copy decisions and announced rates follow the reference (`playback.md#hls` R15-R16, scenario
  `playback.hls.copy-limits`): a picture is copied only when its profile, level, reference frames, bit depth
  and sample aspect also fit `h264-profile`/`hevc-profile`/`Profile`, `h264-level`/`hevc-level`/`Level`,
  `MaxRefFrames`, `MaxVideoBitDepth` and `RequireNonAnamorphic`, and `AllowVideoStreamCopy` is not false; a copied
  High 10 picture is written as constrained baseline, a copied 8-bit HEVC one as profile 1; the rate cap and
  the variant bandwidth use the reference's source-rate ladder instead of a flat ten times (a file without sound
  adds no sound bandwidth).
- A re-encoded HLS sound follows the reference (`playback.md#hls` R14, scenario `playback.hls.encoded-audio`):
  the channel count is the source's (five-or-more-channel sources are no longer folded to stereo by default),
  capped by `AudioChannels`/`MaxAudioChannels`/`TranscodingMaxAudioChannels`, three or four channels become
  two, MP3 stays stereo; rate 128 kb/s a channel (256 kb/s for three or four, 640 kb/s for six) lowered to
  `AudioBitrate`; a six-channel source folded to two gets `volume=2`; `libfdk_aac`, `libmp3lame`, `libopus`
  are used when the ffmpeg has them.
- Encoded HLS segments match the reference (`playback.md#hls` R10-R13, `playback10.json`, 5 new scenarios,
  fixtures from `scripts/conformance-hls3.sh`): an H.264 picture is encoded with the reference's own encoder
  settings (`veryfast` at `crf` 23 under a rate cap held to ten times the source's picture rate, light motion
  search, closed GOPs, BT.709 tags, High profile with B-frames unless the request pins a profile and level),
  so the first picture of a segment has the reference's two-frame decode lead and a segment is byte-identical
  to the reference's on the same encoder build; HEVC targets use `libx265` with the reference's settings. The
  scale is written with the reference's display-size expressions (width, height, both, or the source's size
  under a bit rate), `MaxHeight`/`Height` now limit the picture, and the 416 default width drops the height
  limit. `Profile`/`Level` are read besides `h264-profile`/`h264-level`, `hevc-profile` pins HEVC Main. A
  segment that opens less than 5 s before the end starts its picture 5 s before it (the copied sound is cut at
  the position asked for when ffmpeg can). Output carries no metadata or chapters (no language descriptor in
  the transport stream), and a transcode job is keyed by the size, bit rate and profile parameters too.

- Chapter pictures against the reference, round two (`chapters.md#images` R6, R15, R16, `chapters4.json`, 6 new
  scenarios): the size rules follow the reference to the pixel (width and height, then `maxHeight` and `maxWidth` in
  sequence, ties to the even number with the ratio worked out first, fill by a divisor rounded up, a negative fill
  cancels it, a side that rounds to nothing serves the stored still); `blur`, `percentPlayed`, `unplayedCount`,
  `foregroundLayer` and `backgroundColor` make the picture again and are drawn like the reference (the unplayed
  digits use a built-in font); `format=Webp` and an `Accept: image/webp` caller get a lossless WebP (`Vary: Accept`
  on every picture answer). `ImagePath` stays hidden on purpose.
- Probe and container parity, fifth pass (`playback.md#offer` R19-R24, `playback9.json`, 5 new scenarios, `Probe3` library from
  `scripts/conformance-probe3.sh`): the `Container` of a video item and of its listed sources is named after the probed format
  (Matroska told from WebM by its streams, `ts`, `asf`, `mpeg`, `ogg`, the MP4 family under one name; the listed source keeps the
  extension when it is one of the names), whatever the extension; MPEG-TS sources carry `Timestamp` (`None`, `Zero`, `Valid` from
  the 192-byte M2TS header); files are probed as deeply as the reference does (`-analyzeduration 200M -probesize 1G -threads 0`),
  which fixes the stream bit rates of transport streams; the bit depth follows the pixel format (9 to 16 bits, none for `gbrp`);
  `mlp` tracks are estimated like `truehd`; a transcode names `VideoCodecNotSupported` / `AudioCodecNotSupported` when no
  streaming transcoding profile produces the source codec (the open "reason lists with conditions" difference); `.3g2 .amv .asf
  .dvr-ms .f4v .m2t .m2v .mk3d .mpe .mts .mxf .nsv .ogm .qt .rm .rmvb .tp .wtv .xvid` files are scanned. `probeVersion` is 4, and
  the items table gains `format` and `ts_timestamp` (migration 40).
- Subtitle burn-in, third pass (`bitmap.md#burnin` R5-R7, `subtitles3.json`, scenarios from `scripts/conformance-subs3.sh`):
  the `charenc` of a burned-in external text file is detected for many more encodings (UTF-32 byte order marks, EUC-JP,
  EUC-KR, Big5, GB18030 told from Korean, the Cyrillic, Greek, Hebrew, Arabic and Thai code pages and the Latin ones, a
  short UTF-8 sample as the reference reads it), checked against a corpus of 84 samples the reference was observed to
  answer for; the attachments (fonts) of the input file become libass' fonts directory like the reference; an external
  picture sidecar (`.sup`, `.idx`/`.sub`, `.mks`) selected for burn-in is marked a picture track by the route, so its canvas
  is probed and it is read from the seek position too.

- Subtitle sidecars by content and the rest of the subtitle matrix (`subtitles.md#sidecar`, `subtitles2.json`,
  10 new scenarios, fixtures from `scripts/conformance-subs2.sh`): subtitle files are probed, not trusted by
  extension (a SubRip `.vtt` is `subrip`, an empty or unreadable file is no stream), VobSub `.idx`/`.sub` pairs
  are `DVDSUB` streams per index track, Matroska `.mks` files list their tracks, and a sidecar keeps its own
  language tag (`und` too). The subtitle routes serve sidecars by the reference's rules (`idx`, `sub`, `mks`,
  `sup`, `smi`, mismatched content, 400 for the formats that are not served). `SubtitleProfiles` take any
  format name for a text track, a bad `Method` is a 400, and the delivery follows the transcode/direct-play
  situation. Burn-in passes `-canvas_size`, scales picture subtitles to the output picture, reads sidecar
  pictures as a second input, orders the text chain as the reference (colour tags, scale, pixel format, then
  `subtitles`), extracts embedded text first and passes `charenc` for external files with a language.

- HLS seek and segment plan (`docs/contract/specs/playback.md#hls`, `playback5.json`, 3 new scenarios): a
  segment request starts the transcode at its own `runtimeTicks` (ffmpeg `-ss`, segments numbered from the
  requested one) instead of waiting for one that runs from the start of the file; a request further on or
  earlier restarts it, one past the end of the file is the last seconds of it (200, was 404). Segment
  timestamps are the source's plus 10 s like the reference. A copied picture in a Matroska/WebM file gets
  the reference's key frame plan in its media playlist (key frames read with ffprobe, cached in memory and
  on disk) and is cut there with the segment muxer; the playlists no longer start a transcode. A repeated
  query name reads as its first value on the HLS routes; the master `BANDWIDTH` counts the audio of three
  to five channels, an mp3 first choice and flac like the reference.
- Offer and stream parity, third pass (`playback.md#offer` R9-R12, `playback6.json`, 5 new scenarios): a stream bit rate the
  container does not state comes from the Matroska statistics tags (`BPS`, `NUMBER_OF_BYTES` over `DURATION`) or, for audio, the
  reference's per-codec estimate (AAC 192000/320000, lossless 480000 per channel, ...); media streams carry `BitDepth`,
  `VideoRange`/`VideoRangeType` (SDR, HDR10, HLG), `IsAnamorphic`, `AverageFrameRate`/`RealFrameRate`/`ReferenceFrameRate`,
  `ColorPrimaries`/`ColorSpace`/`ColorTransfer`, `IsAVC`/`NalLengthSize`, `CodecTag`, `AudioSpatialFormat` and the `Localized*`
  labels of audio; MP4-family sources carry the probe's format name (or the one the profile lists) and a Matroska `.strm` is
  always `mkv`; a `.strm` that cannot be probed is transcoded for a user with `ForceRemoteSourceTranscoding`. `probeVersion` is
  2, so the next incremental scan probes files again. The conformance media has a `Matrix` library (Matroska, HDR, 10-bit,
  anamorphic, a served Matroska `.strm`).
- Probe and offer parity, fourth pass (`playback.md#offer` R13-R18, `playback7.json`, 5 new scenarios): media streams carry
  Dolby Vision (`DvVersionMajor`/`DvVersionMinor`/`DvProfile`/`DvLevel`/`RpuPresentFlag`/`ElPresentFlag`/`BlPresentFlag`/
  `DvBlSignalCompatibilityId`, `VideoDoViTitle`), `Hdr10PlusPresentFlag` (read from the first frame) and the full
  `VideoRangeType` set (`DOVI*`, `HDR10Plus`); the derived video bit rate, the channel layout label, `Level`, `CodecTag`
  and `opus`/`vorbis` estimates above 2 channels follow the reference. The offer evaluates `Video` `CodecProfile` conditions
  (`VideoRangeType`, `Width`, `VideoBitDepth`, ...) with their transcode reasons, ignores the audio codec when no audio track is
  default, and names the source container after the probed format (`mkv,webm`, `ts`, `asf`, `mpeg`, `ogg`, 3gp in the MP4
  family). `probeVersion` is 3. `scripts/conformance-media.sh` builds a `Matrix2` library (about 100 items; needs docker, the
  jellyfin-ffmpeg image, `mkvmerge`, and downloads `dovi_tool` and `hdr10plus_tool`).
- Picture subtitles (`docs/contract/specs/bitmap.md`, `bitmap.json`, 11 new scenarios, real PGS/DVD/DVB fixtures
  from `scripts/conformance-media.sh` and `scripts/conformance-pgs.py`): picture tracks carry the subtitle
  canvas `Width`/`Height`, `SupportsExternalStream` is false for DVB and `Score` follows the reference (none for an
  embedded track that is neither default nor forced; one hundred lower without external support); an `External` profile
  entry naming the track's codec (`pgssub`, `dvdsub`, `dvbsub`) delivers it as a file and `Stream.{format}` serves a PGS
  track as a `.sup` stream and a DVD track as a Matroska file (DVB: `404`; text formats: `400`). The overlay burn-in is
  now verified with real tracks (`TestBitmapBurnIn_RealFFmpeg`) and against the reference's transcode.
- Chapter pictures (`chapters.md#images`, `chapters2.json`, 4 new scenarios): with
  `EnableChapterImageExtraction` on a library a still is taken at each chapter (15 s for a chapter that starts at 0)
  during the scan (`ExtractChapterImagesDuringLibraryScan`) or by the new `Extract Chapter Images` task, set as `ImageTag`
  on `Chapters` and served at `/Items/{id}/Images/Chapter/{index}`.
- HLS parity (`docs/contract/specs/playback.md#hls`, `playback3.json`, 5 new scenarios): the master
  playlist has the reference's variant line (`BANDWIDTH`, `CODECS`, `RESOLUTION`, `FRAME-RATE`) and, for
  `SubtitleMethod=Hls`, the `#EXT-X-MEDIA:TYPE=SUBTITLES` group pointing at `Subtitles/{n}/subtitles.m3u8`;
  the media playlist is a VOD list of `hls1/main/<n>.ts` segments with `runtimeTicks` and
  `actualSegmentLengthTicks`, laid out before the encode starts (key frames forced on the segment grid);
  `StartTimeTicks` is carried in the links and refused on segments; the failure codes of the three routes
  match; a direct-playable source is remuxed instead of `404`. The encoder follows the announced
  `h264-profile`/`h264-level`, `MaxWidth`, `VideoBitrate` and `AudioBitrate`.
- Offer parity, second pass (`playback.md#offer`, `policy.md`, `playback4.json`, 3 new scenarios): a `.strm` whose address is
  reachable goes through the profile (`Bitrate` is the probed rate of the address, `Container` the probe's format name);
  `TranscodingUrl` writes `EstimateContentLength`, `TranscodeSeekInfo=Bytes`, the entry's `EnableAudioVbrEncoding` (default
  true) and ends with `allowVideoStreamCopy=false` / `allowAudioStreamCopy=false` when the request forbids copying (also for
  `ForceRemoteSourceTranscoding`, whose progressive offer now has the reference's members and order); the progressive offer
  of a user limited to audio transcoding has the reference's members and order too; a transcoded source keeps its container;
  media sources always carry `MediaAttachments`, `Formats`, `RequiredHttpHeaders` and `UseMostCompatibleTranscodingProfile`.
  `BreakOnNonKeyFrames` is no longer written (the reference never writes it). The conformance media has a served `.strm`
  (`scripts/conformance-strm-serve.sh`).
- Scan probe version (`probeVersion`, migration `0039`): scan signatures record the probe revision that wrote
  them, so the incremental scan probes items scanned by an older revision again (stream bit rate and frame
  rate on items scanned before they were kept) without `-scan-force-probe`.
- PlaybackInfo offer parity (`docs/contract/specs/playback.md#offer`, `playback2.json`, 4 new scenarios): a
  transcoded source is never a direct stream (also for a container-only mismatch); a request without a
  `DeviceProfile` direct plays any container; `.strm` addresses go through the profile; an `http`
  transcoding entry gives a progressive `/videos/{id}/stream.<container>` that is served by a transcode;
  `TranscodingUrl` carries the reference's members in its order (lower case dashed path, `DeviceId`, bit
  rates, `Tag`, per-codec source limits, ...); video sources carry `Bitrate`. The scanner now records the
  stream bit rate and frame rate.
- Policy, second pass (`docs/contract/specs/policy.md`, `policy2.json`, 7 new scenarios): with only audio
  transcoding allowed a video gets a progressive `/Videos/{id}/stream` offer instead of HLS; a video the
  profile plays is also `SupportsDirectStream`, and without a profile `SupportsDirectStream` follows
  remuxing and `SupportsTranscoding` video transcoding; `RemoteClientBitrateLimit` caps remote callers
  and a profile/request `MaxStreamingBitrate` now ends direct play of a video (`ContainerBitrateExceedsLimit`);
  `ForceRemoteSourceTranscoding` for remote `.strm` sources. The stream and HLS routes no longer apply
  folder, tag or rating rules (as the reference), and `BlockedMediaFolders` has no effect. New `Tagged` fixture library.
- Playback flags of `UserPolicy` (`docs/contract/specs/policy.md`, `policy2.json`): PlaybackInfo offers no
  transcode (`SupportsTranscoding` false, no `TranscodingUrl`) to a user with video transcoding, audio
  transcoding and remuxing all off, and a track is offered as it is when `EnableAudioPlaybackTranscoding`
  is off; `EnableMediaPlayback` and the stream routes are not gated, as on the reference. 4 new scenarios.
- Music, fifth slice (`docs/contract/specs/music.md`, `music5.json`): a track's and an album's
  `People` (composer, album artist, artists; `Role` always sent), the credits as `/Persons`
  entries, `Person`/`PersonTypes`/`PersonIds` filters on them (an item id stands for the person
  of its name; `/Persons` ignores `IncludeItemTypes`); `GET /Items/Latest` lists tracks that sit
  in no album as themselves under an artist folder or when libraries of other kinds are around,
  and an album folder as the album; the by-ids Instant Mix routes require `id` (`400`).
- Music videos library (`musicvideos`, `docs/contract/specs/musicvideos.md`, `musicvideos.json`):
  every video file is a `MusicVideo` named after its file (year from a trailing `(YYYY)`), a
  folder with a single clip is that clip, `-partN` files stack into one clip (`PartCount`), other
  folders are `Folder` items; `<musicvideo>` `.nfo` files give title, artists, album, year,
  genres and plot; `<name>-thumb.jpg` is the Thumb, `<name>.jpg`/`-poster.jpg` and `folder.jpg`
  the Primary. The clips' artists are `MusicArtist` items (`/Artists`, `ArtistIds`, `Artists`,
  genre-filtered, with `MusicVideoCount`), their genres are music genres, `/Items/Counts` has
  `MusicVideoCount`, and the clips list, search, play, stream, transcode and carry play state
  like any video. 17 new scenarios (`musicvideos.*`) pass on the reference and on Tinyfin.
- Music, fourth slice (WebUI comparison, `docs/contract/specs/music.md`, `music4.json`):
  `GET /Items/Latest` groups tracks as albums (music library scope ignores the types, artists only
  when asked for, `GroupItems=false` lists tracks) and honors `ParentId` in any letter case; the
  `ContributingArtistIds` filter; `GET /Artists/{id}/Similar`, `/Albums/{id}/Similar` and
  similar tracks/albums/artists by shared genre; a track's `SortName` keeps the
  `disc - track - title` form.
- Music, third slice (`docs/contract/specs/music.md`): audio transcoding and Instant Mix.
  `GET /Audio/{id}/stream` without `static=true` encodes (AAC by default; MP3, AAC, M4A, Opus,
  FLAC, WAV by `Container`/`AudioCodec`/extension) and streams the result; `GET
  /Audio/{id}/universal` serves the file when its container is accepted and fits
  `MaxStreamingBitrate`, else an http encode or an HLS master/media playlist (`/Audio/{id}/
  master.m3u8`, `main.m3u8`); PlaybackInfo of a track decides direct play or an audio
  `TranscodingUrl` (reasons, `AudioBitrate`, `MaxStreamingBitrate`) from the device profile.
  `InstantMix` for items, songs, albums, artists, playlists and music genres (a random order of
  the tracks sharing a genre with the seed). 7 new scenarios (`music.mix.*`, `music.transcode.*`).
- Music, second slice (`docs/contract/specs/music.md`): `GET /MusicGenres`, `/MusicGenres/{name}`
  (with `ItemCounts`) and `Genres`/`GenreIds` filters for tracks, albums and artists; `GET
  /Artists/{name}`; artist pictures (`folder.jpg`/`poster.jpg` Primary, `backdrop.jpg`/`fanart.jpg`
  Backdrop, parent backdrop on tracks and albums); `artist.nfo` and `album.nfo` (overview, genres,
  year, MusicBrainz ids and their `ExternalUrls`); disc folders (`CD1`, `Disc 2`) as part of the
  album, albums directly under the library root, loose files at the root and in artist folders;
  lyrics (`.lrc`/`.txt` beside the track, `HasLyrics`, `Lyric` media stream, `GET
  /Audio/{id}/Lyrics`). Tag values are no longer split on `;`, as on the reference. `/Genres`
  leaves music items out. 11 new scenarios (`music2.*`).
- Content policy: `GET /Items/{itemId}/Download` serves the original file as an attachment
  (ranges, `Content-Disposition`) and enforces `EnableContentDownloading` (403, 400 for an
  administrator without it, 401 for an API key). `DELETE /Items/{itemId}` now follows
  `EnableContentDeletion` / `EnableContentDeletionFromFolders` with no administrator bypass (401
  without permission; a permitted caller is still refused with 403, files are never deleted) and
  `CanDelete`/`CanDownload` on items reflect the policy. The first-run and seeded administrators
  get `EnableContentDeletion`. Contract: `specs/policy.md`, 8 scenarios.
- Administration (`docs/contract/specs/admin.md`): `GET /ScheduledTasks/{taskId}`,
  `DELETE /ScheduledTasks/Running/{taskId}` and `POST /ScheduledTasks/{taskId}/Triggers`; the task list now
  has the reference's Ids and three real tasks (library scan, trickplay generation, activity-log
  cleanup) with progress, last result, persisted triggers and a scheduler that fires them. Logs
  (`GET /System/Logs`, `/System/Logs/Log`, daily files under `<data dir>/log`), snapshot backups
  (`GET /Backup`, `POST /Backup/Create`, `GET /Backup/Manifest`; restore validates and answers 501)
  and empty `/Plugins`, `/Packages`, `/Repositories` lists (no plugin system, by design).
- Music libraries (`CollectionType` `music`, first slice): a folder that holds audio files is a
  `MusicAlbum`, a root folder an artist (`MusicArtist`), each audio file an `Audio` item with its
  ID3/Vorbis tags (title, artist, album, album artist, track, disc, year, genre; the file and
  folder names when untagged), duration and stream info. The album picture is a `cover`/`folder`/
  `poster` file or a picture embedded in a track (extracted with ffmpeg). Artists the tags name
  without a folder are artists too. New: `GET /Artists`, `GET /Artists/AlbumArtists`,
  `ArtistIds`/`AlbumArtistIds`/`AlbumIds` filters on `/Items`, `GET /Audio/{id}/stream` (the file
  as it is, with ranges) and direct play decisions for tracks. `MediaType` of albums and artists is
  now `Unknown`. Contract: `specs/music.md`, 14 scenarios. Left out: Instant Mix, lyrics,
  MusicGenres, music videos, audio transcoding.
- Chapters: the scan reads the chapter marks of a file (`ffprobe -show_chapters`, stored per item,
  migration 0026 re-probes existing items once) and `Chapters` is returned on a single read and
  with `Fields=Chapters` (title, or `Chapter N` when the file gives none). No chapter pictures.
  `GET /MediaSegments/{itemId}` now validates the id (400/404) and `includeSegmentTypes` like the
  reference; the list is still always empty.
- Trickplay: libraries with `EnableTrickplayImageExtraction` get seek-thumbnail sprite sheets
  (320 px or the video's width, 10 s interval, 10x10 JPEG grids) made by ffmpeg in a background
  job after each scan (`ExtractTrickplayImagesDuringLibraryScan`), incremental and bounded
  (`-trickplay-concurrency` / `TINYFIN_TRICKPLAY_CONCURRENCY`, default 1), stored under the data
  directory or beside the media (`SaveTrickplayWithMedia`). Served by
  `GET /Videos/{itemId}/Trickplay/{width}/tiles.m3u8` and `/{index}.jpg` and listed in the
  `Trickplay` member of the item; `RegenerateTrickplay=true` on a refresh regenerates. Contract:
  `specs/trickplay.md`, 10 scenarios.
- HLS honors the chosen audio track (`AudioStreamIndex`) and burns the selected subtitle in
  (`SubtitleMethod=Encode`): text tracks, embedded or sidecar, through libass, bitmap tracks through
  `overlay`. PlaybackInfo accepts `AudioStreamIndex`/`SubtitleStreamIndex` with a `MediaSourceId`
  (query or body), no longer direct plays a source whose selected subtitle needs `Encode`/`Hls`,
  and writes the tracks, `SubtitleMethod` and `TranscodeReasons` into the `TranscodingUrl`. A new
  track in a play session starts a new transcode job. Fonts: system fontconfig, or
  `-fonts-dir`/`TINYFIN_FONTS_DIR`.
- A scan forgets items whose file or folder is gone (children, extras, collection
  and playlist membership with them); users' play state is kept for when the
  file returns. An inaccessible or empty library folder forgets nothing.
  Refreshing a series, season or folder item re-walks it.
- `.ignore` files (empty: whole folder; otherwise gitignore-like name patterns,
  nearest file wins), hidden folders and the fixed exclusion names in every
  library type; extras-named folders directly under a movie library root are
  ordinary folders.
- DVD and Blu-ray folders and `.iso`/`.img` images as movies (`VideoType`,
  `IsoType`, DVD media info from the main title set, `Data` streams).
- `.strm` files (address or path): item, media source, on-demand probe and
  proxied stream.
- Real-time library monitor (Linux, inotify) for libraries whose options carry
  `EnableRealtimeMonitor`.
- Library options applied by a scan: `EnablePhotos`, `SeasonZeroDisplayName`,
  `EnableEmbeddedTitles`.
- Contract: `specs/scan.md`, 23 scenarios; the runner can change the media tree
  (`fs` steps, `-media-local-root`) and wait for a background change (`retryMs`).

### Fixed
- A library scan reports its own progress, and a single-library scan no longer sits at `0%` from start to finish:
  `CurrentProgressPercentage` was "libraries finished in this run", so `POST /Items/{libraryItemId}/Refresh` — the
  dashboard's "Scan library" — reported nothing at all until it was over. The pass now reports the share of the work it
  has queued that it has finished (monotonic, capped at `99` while running), the task list publishes the mean across
  in-flight scans, `GET /Library/VirtualFolders` reports `RefreshStatus`/`RefreshProgress` for the library being scanned
  (a field pair it did not model), and `ScheduledTasksInfo` follows with one push per whole percentage point crossed.
  A batch of libraries reports the mean of its scans with a finished one counting as `100`, so the percentage only rises.
  **[intentional deviation]** the reference server leaves the `RefreshLibrary` task `Idle` for a single-library refresh and
  reports only the library; here both are reported, so a dashboard watching only the task list still sees the scan.

- Device routes match their query parameter names without regard to case, as every other route does (`devices.md` R13):
  `DELETE /Devices?Id=…`, the spelling a case-insensitive binding accepts, answered `204` here and deleted nothing
  because the handler read `id` only, so an admin tool silently failed to remove a device.

### Changed

- `docs/11-jellyfin-web-route-coverage.md` no longer calls implemented routes missing: the branding CSS
  (`GET /Branding/Css`), the server configuration and its `network`/`encoding`/`branding` sections, devices, device
  options and API keys are all served today and were measured on a live deployment. The reference's own OpenAPI
  document, read in the same pass, names `/web/ConfigurationPage` and the three splashscreen routes, which this
  server does not answer yet. New `docs/14-client-branding-and-admin-pages.md` records where a compatible server can
  and cannot change what an official client shows (logo, login backdrop, a dashboard page of our own, hiding a
  dashboard entry) — each answer measured, with the cost and the risk of building it. The same pass pinned why
  `#/dashboard/libraries/display` and `#/dashboard/libraries/nfo` show a load error: the named configuration sections
  `GET /System/Configuration/metadata` and `.../xbmcmetadata` answer 404.

- A picture served once is answered from a copy kept beside the database instead of being read off the media path
  again (`images.md#cache` R1, untestable as a scenario): a client that scrolls a library asks for dozens of pictures
  per screen and asks again on every scroll back, so on a remote library — an rclone, WebDAV or NFS mount — the same
  kilobytes crossed the mount over and over. The copy is keyed by what identifies the picture (item, kind, index, tag)
  and by the source's size and modification time, so a replaced picture is never served stale, and the response keeps
  the file's own `ETag` and `Last-Modified`. Copies are capped at 2 GiB (`-image-cache-size`, `0` disables) with the
  least recently used dropped past it; a `404` still means the library has no such picture.
- `GET /Items?SearchTerm` matches without regard to accents and punctuation,
  ranks (starts with, ends a word, seasons and episodes, rest) and, with no
  type list, also finds genre, studio and person names; an episode is no
  longer found by the name of its series.
- The `Genres` and `Studios` filters of `GET /Items` take `|`-separated values,
  match any of them and ignore case; `Person` takes `PersonTypes`;
  `GenreIds`, `StudioIds` and `PersonIds` are honored.
- `GET /Items/{itemId}/Similar`, `/Items/Filters` and `/Items/Filters2` are
  real (they used to answer empty), `GET /Studios` lists the studios.
- `.nfo` files: `<studio>`, `<actor>`, `<director>`, `<credits>` and `<writer>`
  are read; repeated genres and studios in another case collapse to one.
- A media source is named after its file, like the reference.
- `ImageTags`, `BackdropImageTags` and `ImageBlurHashes` are always present on an
  item (empty when it has no picture).
- Library scans are much faster on slow filesystems: files whose size and
  mtime are unchanged since their last successful probe reuse the stored media
  info instead of running `ffprobe`; scan workers default to 8, `ffprobe`
  processes are bounded globally, up to 3 libraries scan in parallel, and
  sidecar images are found with one directory listing per folder. New options
  `-scan-concurrency`, `-scan-probe-concurrency`, `-scan-library-parallelism`,
  `-scan-force-probe` (env `TINYFIN_SCAN_*`). Each scan logs probed/skipped
  counts and duration. New migration `0018_scan_signatures`.

### Added

- `GET`/`POST /System/Configuration/metadata` and `/System/Configuration/xbmcmetadata`: the two named
  configuration sections the dashboard's library settings pages load (`admin.config.R9`, `R10`, `R11`).
  Both answered `404`, so `#/dashboard/libraries/display` (the "Exibir" tab) and
  `#/dashboard/libraries/nfo` stopped at their load-error alert instead of their form; neither page
  needed a client change, only these two routes. Every member is stored and served back with the
  reference's defaults and none is honored — this server writes no `.nfo` sidecar, so `UserId`,
  `ReleaseDateFormat`, `SaveImagePathsInNfo`, `EnablePathSubstitution` and
  `EnableExtraThumbsDuplication` describe nothing it does; `metadata`'s
  `UseFileCreationTimeForDateAdded` reports `true` (the file's own timestamp, which is the only source
  of `DateAdded` here) so the scan-time option is stored without being honored (`DIV-30`,
  `DIV-31`). A member of the
  wrong type is `400` and leaves the section unchanged, where the reference answers `500`
  (`admin.config.section-invalid`, divergent). Validated against a reference server first: both
  shared scenarios pass there unchanged.

- Subtitles. External subtitle files beside a video (`.srt .ass .ssa .vtt .smi
  .sami .sup`, named `<video>.<lang>[.forced][.default][.sdh].<ext>` or with a
  free title, any case) are listed as `MediaStreams` ahead of the video's own
  streams, in the reference's file-name order, with `Language`, `Title`,
  `IsForced`/`IsDefault`/`IsHearingImpaired`, `IsExternal`, `Path`, `Score`
  and the `DisplayTitle` the reference builds (language names come from the
  culture list, now `internal/culture`). The folder listing is read once per
  directory by the scan, so adding, removing or renaming a file is seen on
  the next scan without re-probing the video. `HasSubtitles` covers them.
  `GET /Videos/{id}/{mediaSourceId}/Subtitles/{index}/Stream.{format}` (and
  `.../{startPositionTicks}/Stream.{format}`) serves them, and embedded text
  tracks (extracted with ffmpeg), as `srt`, `vtt`, `ass`, `ssa`, `json` and
  `ttml` with `startPositionTicks`, `endPositionTicks`, `copyTimestamps` and
  `addVttTimeMap`; `.../subtitles.m3u8` lists the WebVTT windows.
  PlaybackInfo sets `DefaultSubtitleStreamIndex`/`DefaultAudioStreamIndex`
  (from `SubtitleMode`, `SubtitleLanguagePreference`) and, when the request
  carries a device profile, `DeliveryMethod`/`DeliveryUrl` per subtitle
  stream. `POST /Videos/{id}/Subtitles` and `DELETE
  /Videos/{id}/Subtitles/{index}` manage external files; the provider search
  routes answer like a server with no subtitle provider, and
  `/FallbackFont/Fonts` lists nothing. The stream routes require a token
  (the reference serves them anonymously). New contract area `subtitles`
  (`docs/contract/specs/subtitles.md`, 23 scenarios), a text-body assertion
  (`expect.text`) in the conformance runner, and a lazy `SubFiles` fixture
  library. Not done: burning a subtitle into the transcoded video and
  subtitle groups in HLS manifests.
- `GET /Search/Hints`: ranked hints over media items and over genre, studio and
  person names, with the include flags, media types, parent and paging of the
  reference (spec `docs/contract/specs/search.md`).
- Browse by name: `GET /Genres`, `/Studios`, `/Persons`, `/Years` and their
  single forms, openable by id through `/Items/{id}`; `GET /Movies/Recommendations`,
  `/Items/Suggestions`, `/Items/{id}/Collections`, `/Items/{id}/Intros`,
  `/Movies|Shows|Trailers/{id}/Similar`, `GET /Items/Root`
  (spec `docs/contract/specs/browse.md`).
- Playlists: `POST /Playlists`, read and update, entries (add, remove, move,
  list), owners, open access and shares, the Playlists view, deletion by the
  owner (spec `docs/contract/specs/playlists.md`). New migrations
  `0022_playlists` and `0023_named_items`.
- `GET`/`POST /System/Ping`, `GET /GetUtcTime`, `GET /Localization/Options`,
  `GET /Localization/ParentalRatings` (spec `docs/contract/specs/misc.md`).
- Contract fixtures: lazy libraries `Search`, `SearchShows` and `Punct`.
- Coverage tracker: `docs/COVERAGE.md` (overview, per controller and per
  subsystem) and `docs/coverage/` (every operation of the Jellyfin 12.2
  OpenAPI document with a status computed from the registered routes and the
  passing contract scenarios, plus hand-written subsystem features), generated
  by `go run ./cmd/conformance coverage` and validated in CI with `-check`.
  The README carries a generated summary and badges.
- Local artwork follows the reference: `png`, `jpg`, `jpeg`, `webp`, `tbn` and
  `gif` pictures in any case; `<video>`/`<video>-poster`/`poster`/`folder`/
  `cover`/`default`/`movie` for `Primary`; `Logo`, `Banner`, `Art`, `Thumb` and
  `Disc` names; every `fanart`/`background`/`art`/`backdrop<N>`/`extrafanart/`
  match as an indexed `Backdrop`; season pictures from the series folder
  (`seasonNN-poster`, `season-specials-poster`) and the season folder; episode
  `<episode>-thumb`/`<episode>` pictures; folder items and the library root's
  own pictures; `ImageBlurHashes`, tags that change with the file, `Art` in
  `ImageTags`, `Backdrop/{index}` answering 404/400 like the reference and
  immutable caching for tagged requests.
- Trailers, special features, theme songs and theme videos are cataloged as
  items owned by their movie, series or season and served by
  `/Items/{id}/LocalTrailers`, `/SpecialFeatures`, `/ThemeSongs`,
  `/ThemeVideos`, `/ThemeMedia` and the user-scoped legacy forms; items carry
  `ExtraType`, `LocalTrailerCount`, `SpecialFeatureCount` and (stacked movies)
  `PartCount`; `/Videos/{id}/AdditionalParts` lists the other files of a
  stacked movie. Extras never show up in listings, counts or searches. New
  migration `0020_extras`.
- Other versions of a movie and files of one episode with the same numbering
  and name are media sources of one item (selectable by `MediaSourceId`).
- Season folders that share a number are counted in the series' `ChildCount`;
  a folder named like an episode (`S26E01`) is a plain folder; `E5E6`,
  `E05E06E07` and `Show Title3` numbering; a movie folder that also holds a
  sub folder is a `Folder` item; a folder of a series with no video in it is a
  plain `Folder` (not a season); `ico`, `wbmp` and camera raw pictures are
  photos.
- Conformance: specs `images.md` and `extras.md`, 35 new scenarios, lazy
  fixture libraries `Art`, `ArtShows`, `Extras`, `ExtraShows`, `Resid` and
  `PhotoTypes`, and `{{library.<key>.id}}` templates.
- Collections (`BoxSet`): `POST /Collections` (name, ids), `POST` and
  `DELETE /Collections/{id}/Items`, and `DELETE /Items/{id}` for collections,
  gated on the `EnableCollectionManagement` policy (administrators always). A
  collection links its members without moving them, lists them in
  premiere-date order, derives its year, genres and lowest rating from them,
  reports played state derived from the leaves below (and writes a played mark
  to them), and is found by `IncludeItemTypes=BoxSet` under the collections
  library or a content library, in `CollapseBoxSetItems` and in
  `/Items/Counts`. The `Collections` library is created with the first
  collection and shown as a view only while a collection is visible.
- Library scans build collections from movie `<set>` names when the library
  option `AutomaticallyAddToCollection` is on and at least two movies share a
  name: new members join existing collections, nothing is removed, a refresh of
  one library leaves collections alone. `POST /Library/VirtualFolders` keeps
  the `LibraryOptions` it is sent. New migration `0020_collections`
  (`items.set_name`, unique collection links); contract: `specs/collections.md`.
- Library scans follow the reference's naming without metadata: a movie folder
  keeps its text as the name (`Foo (2015)`) and the year is read from it; loose
  movie files, folders of several movies, stacked parts and versions are
  cataloged, nested folders become `Folder` items; episode numbering covers
  `Show - 05`, bare and four digit numbers, `Season 2 Episode 13`, `[S02E15]`,
  dates, `S01E02E03` and `1x05-06` (with `IndexNumberEnd`), and episode names
  are cut at the year and release tokens.
- Folders of a series that are not `Season N` become seasons named after them,
  extras folders are skipped, folders inside a season are `Folder` items, an
  episode naming a season without a folder gets an empty season, and a season
  lists the episodes that carry its number.
- Home-videos libraries catalog pictures as `Photo` items and folders holding
  pictures as `PhotoAlbum`.
- An `.nfo` with several `<episodedetails>` is one multi-episode item (titles
  joined with ` / `).
- `RecursiveItemCount` on folders, seasons and series; `MediaType` is `Unknown`
  for everything that is not playable; listings carry `ChildCount` and
  `RecursiveItemCount` only when asked for in `Fields`.
- Network `EnableRemoteAccess=false` answers `503` to requests from outside the
  local network.
- Sort names drop the articles `the`, `a` and `an` anywhere as whole words.

- Home-videos libraries are scanned: nested folders become `Folder` items and
  video files `Video` items named after the file, with probed media, an
  optional `<name>.nfo` and the same playback path as movies; hidden entries,
  sidecar folders and trailer or sample files are left out.
- Episodes without a `SxxExx` pattern (specials, loose files in season folders
  and files directly in a series folder) are cataloged: named by the `.nfo`
  title or the file name, numbered only by what the name or the `.nfo` says,
  under their season folder or a season created for them (`Season N`,
  `Season Unknown`); season 0 is named `Specials`.
- A series takes `RunTimeTicks` from its `tvshow.nfo` `<runtime>` (a `0` is
  returned as `0`).
- User configuration validation per the users contract: `null` for a boolean,
  `SubtitleMode` or a list member and non-GUID list entries answer `400`,
  `SubtitleMode` is a lenient enumeration (numbers, any letter case, comma
  combinations), numbers and booleans are accepted for string members, and a
  `null` or non-object body answers `400`; also applied to the `Configuration`
  of `POST /Users`.
- `GET|POST /Auth/Keys` and `DELETE /Auth/Keys/{key}` specified and matched:
  listing members (`Id` `0`, `IsActive` `false`, no `DateRevoked`), verbatim
  application names and exact, case-sensitive token revocation.
- `GET /Items` query semantics per the items contract: library-views form, scope
  and parent rules, library access restriction (also for `Ids`), filters, search
  ranking, multi-key sorting, paging and `Fields` shaping; `GET /Items/{id}`
  returns a problem document for unknown or hidden items.
- Playstate area per the playstate contract: mark played/unplayed
  (`datePlayed`, play count and position rules, acting-user rules, folder marks
  that never write to the leaves), `POST|DELETE /UserFavoriteItems/{id}`,
  playback start/progress/stopped reporting with resume thresholds, live session
  state (`NowPlayingItem`, `PlayState`, queue) readable through
  `GET /Sessions?deviceId=`, `ExcludeActiveSessions` on `/UserItems/Resume`, and
  the `POST|DELETE /Users/{userId}/PlayedItems/{itemId}` aliases the official
  web client still calls.
- `GET|POST /System/Configuration/network` (administrator) with
  `LocalNetworkSubnets`: when set, only those subnets and loopback count as the
  local network for the remote-access login rule, the password-reset PIN file
  and `IsInNetwork`; unset keeps the private and link-local ranges.
- Conformance runner: server-file steps (`-server-data-dir`, `-read-file-cmd`),
  named configuration sections, the `origin:non-loopback` capability, risky
  scenarios ordered last behind a sole-administrator guard, and `-strict`.
- Executable behavior contract for Jellyfin 12+ wire compatibility under
  `docs/contract/` (users, items, playstate) with a conformance runner
  (`cmd/conformance`) that runs the same scenarios against a reference server
  and against Tinyfin.

### Changed

- Titles, sort titles, original titles and plots from `.nfo` files are stored
  without surrounding white space, and sort keys ignore it.
- Episodes are named after their file (without the extension) when no `.nfo`
  title exists, and an episode `.nfo` `<season>`/`<episode>` replaces the
  numbers of the file name.
- The `IsFolder` query parameter of `GET /Items` is ignored, as on the
  reference; `Filters=IsFolder` is unchanged.
- Playback info and stream requests for an item with no media file (a series,
  season or folder) answer `400`.
- Identifiers are written as 32 lowercase hex digits without dashes in every
  response (`wire.id.R1`); ids in dashed or upper-case form are still accepted
  in paths, query parameters and bodies (`wire.id.R2`). Existing databases are
  migrated in place (migration 0013) and a persisted dashed server id is
  folded on startup, so clients see a one-time `ServerId` spelling change.
- Item sort names follow the reference: a leading article is dropped, accents
  fold to ASCII, digit runs are zero-padded and episodes order by season and
  episode (`items.sort.R8`, `R9`); `SortName` is returned in listings only when
  requested through `Fields`. Existing items pick the new key up on their next
  library scan.
- `IsHd` and `Is4K` select resolution buckets and combine as a union
  (`items.filter.R17`).
- A progress or stopped report below the minimum resume position no longer
  sets `LastPlayedDate`; a negative progress position is stored as given.
- QuickConnect: authorizing an already authorized code answers 500 and
  authorizing moves `DateAdded` one minute forward, as on the reference.
- Compatibility scope is Jellyfin 12+ only: pre-12 legacy routes and legacy
  authentication channels are not part of the contract (decision D14).
