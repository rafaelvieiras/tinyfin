# Tinyfin e2e suite

Playwright tests that drive a real, unmodified [jellyfin-web](https://github.com/jellyfin/jellyfin-web)
build against a real Tinyfin server — the same method AGENTS.md's
clean-room policy prescribes for wire-compatibility verification
("observed client behavior", not the reference *server*'s source).
jellyfin-web is a separate, GPL-licensed project; cloning and running it
is not a clean-room violation, only reading `jellyfin/jellyfin` (the C#
server) would be.

## Why this exists

Every test here started as a bug found by hand: connect a real browser to
a real jellyfin-web dev server pointed at a real Tinyfin server, click
through login -> library -> playback, and see what breaks. That caught
real wire-compatibility gaps no amount of reading the OpenAPI spec would
have (case-insensitive routing, a nil `Policy`/`Configuration` crashing
the client, `MediaType` gating whether a Play button even renders,
`<img>`/`<video>` tags needing token auth via a query param instead of a
header, ...). Doing that by hand again for every future change is slow
and burns a lot of manual back-and-forth; this suite encodes the same
flows so `npm test` catches a regression in seconds instead of a
multi-step manual session.

## Setup (once)

Requires Go, Node, and ffmpeg/ffprobe (already project prerequisites —
see the repo root).

```sh
cd e2e
./setup.sh   # clones jellyfin-web into .jellyfin-web, npm installs both, installs the Playwright browser
```

`JELLYFIN_WEB_DIR` overrides where jellyfin-web is expected if you keep
it checked out somewhere else.

## Running

```sh
cd e2e
npm test
```

Playwright's `webServer` config starts both processes for you and tears
them down after: a native Tinyfin server (`run-server.sh`, seeded fresh
each run by `cmd/e2eseed` — synthetic fixtures under `testdata/e2e/`, not
any real media file, so this is reproducible on any machine including
CI) on `:8096`, and jellyfin-web's own dev server on `:8080`. Not
Docker — the read-only-mount concern that motivated Docker for the
original manual verification pass doesn't apply to a repo-owned,
throwaway test database.

## Fixtures

`cmd/e2eseed` seeds one user (`e2e` / `E2eTest123!`), one library, and
one movie item pointing at `testdata/e2e/sample.mp4` — a synthetic,
~50 KB, 3-second h264/aac clip generated with ffmpeg specifically to
match `internal/deviceprofile`'s Jellyfin-Web baseline profile, so it's
actually Direct-Play-compatible with a real browser. Manually-tested real
movie files are typically HEVC/mkv, which no mainstream browser decodes
natively — they could never exercise the Direct Play path this suite
proves.

## Native API keys (`native-keys.spec.ts`)

`tests/native-keys.spec.ts` drives the native `/v1` dashboard surface
(`docs/17-native-api.md`) against the same real jellyfin-web build: the
injected Tinyfin drawer group (Advanced -> API keys), the warning above the
stock `#/dashboard/keys` table, creating a key on the `tinyfin-keys`
configuration page, the show-once secret dialog, using the key over HTTP on
the compatibility routes (200 read, 403 write), and revoking it (401 after).

## Transcoding page (`transcoding-ui.spec.ts`)

Drives `#/dashboard/playback/transcoding` against the same real jellyfin-web build: every
`HardwareAccelerationType` shows the codec checkboxes, depth gates and accelerator-specific
fields the server honours (docs/07, `playback.hls.R25`/`R26`/`R27`), a QSV configuration (including
`EnableHardwareEncoding`, the Intel low-power encoders, the device field, codec gates, the decoder
flavour and the `EnableTonemapping`/`EnableVppTonemapping` switches) saves through the page and reads
back from `GET /System/Configuration/encoding` after a reload, and the hardware controls stay inside
the viewport on a mobile viewport.

## Dashboard settings screens (`dashboard-settings.spec.ts`)

Drives the stock General, Branding, Libraries Display/Metadata/NFO, Networking,
Resume, Streaming, Trickplay and Logs pages through the real jellyfin-web forms:
each screen edits a field, saves, and reads the changed value back from the API
route it posts to (`docs/11`, `admin.config.R2`/`R3`/`R9`/`R10`/`R13`). This is
the regression guard for the field-type mismatches a rendered page alone does
not reveal, such as the encoding page's numeric inputs arriving as strings.

## Metadata plugins (`native-plugins.spec.ts`)

`run-server.sh` starts the server without `-metadata-plugin`, so
`tests/native-plugins.spec.ts` drives the bundled TMDB plugin launched by
self-execution (docs/20-bundled-plugins.md) against the same jellyfin-web
build (`docs/19-plugins-registry.md`, `docs/21-plugin-manager.md`): the
Tinyfin drawer group's Advanced -> Plugins link, compact grid/search/filter,
detail metadata table, write-only TMDB settings dialog, confirmed restart,
upload/toggle/uninstall, repositories and catalog install/revisions with a
local manifest server, and mocked failed/disabled/empty/error states with
desktop and mobile overflow checks.

## Analytics pages (`native-analytics.spec.ts`, `native-playback.spec.ts`, `native-content.spec.ts`, `native-storage.spec.ts`, `native-transcoding.spec.ts`, `native-performance.spec.ts`)

`tests/native-analytics.spec.ts` drives the condensed read-only Overview page
(`docs/24-telemetry-analytics.md`, `docs/17-native-api.md`) against the same
jellyfin-web build: the three-level Tinyfin → Analytics →
Overview/Playback/Content/Storage & quality/Transcoding/Performance and
Tinyfin → Advanced → API keys/Plugins drawer, Overview data and At-a-glance
links against the real server, mocked overview metrics/filters, overview error
with Retry, 403 forbidden, sign-in state, empty state and mobile overflow.

`tests/native-playback.spec.ts` drives the Playback page: real-server empty
states, mocked activity/stale rows with filters and Load more pagination,
loaded/missing/broken artwork (own poster and inherited album cover), CSV
exports, partial failure with Retry, 403, sign-in and mobile layout.

`tests/native-content.spec.ts` drives the Content page: real-server catalog
data and seeded poster artwork, mocked content/treemaps/rating scatter/audio
top items with loaded, missing and error-fallback artwork, filters, CSV
exports, empty/partial-error/403 states and mobile layout.

`tests/native-storage.spec.ts` drives the Storage & quality page: real-server
storage rows, insufficient-snapshot note and quality day, mocked
storage/growth/quality charts and tables, artwork loaded/missing, library
refetch, CSV exports, empty/insufficient/profile-missing states, partial Retry,
403 and mobile layout.

`tests/native-transcoding.spec.ts` drives the dedicated Transcoding page:
drawer navigation and `aria-current="page"`, the real-server empty scheduler
state, mocked workers/jobs/owner quotas/events with `next_cursor` Load more and
event-type filtering, both wait and run histogram charts, failed/rejected KPI
cards, truncation warning, Retry and 403 states, and mobile layout.

`tests/native-performance.spec.ts` drives the Performance page (live bandwidth,
device health, codec matrix/hotspots and read-only alerts): drawer navigation,
mocked bandwidth/devices/alerts rendering, health component breakdown, bitrate
chart and bands, alerts with thresholds, empty state, 403, missing-session
sign-in state and mobile overflow check.
