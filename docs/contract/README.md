# Behavior contract (Jellyfin 12+ wire behavior)

The contract is the executable definition of "wire compatible" for Tinyfin
(`docs/04`): for each in-scope route, what an observer sees for a given
request and server state. It is checked by `cmd/conformance`, which runs the
same scenarios against a reference server (to validate the scenarios) and
against Tinyfin (to measure conformance, and to drive TDD).

## Provenance and clean-room status

The behaviors recorded here were extracted from a read of the reference
server **on the maintainer's explicit request** (phase 1 of the two-phase process in
`AGENTS.md`, decision D12), cross-checked black-box against a running 12.2
reference server and the official `jellyfin-web` 12.2 client. Nothing carries
over the reference implementation's names, files, comments or structure. That
is enforced mechanically: `go run ./cmd/conformance lint` and
`go test ./internal/conformance` fail on class/file/namespace names, source
paths and line references anywhere under `docs/contract/`.

Implementation work from these specs follows the usual rule: never with the
reference source open in the same session.

## Scope rules (what is in the contract)

1. **12+ only.** Nothing that existed only before 12 is specified.
2. **Legacy with a modern replacement is out**, with one exception below.
   Only the replacement is specified. The excluded routes are listed in
   [`scope-excluded.md`](scope-excluded.md) with their replacement, so a
   regression test can assert they are *not* required.
3. **Exception: legacy routes the official web client still calls.**
   `jellyfin-web` 12.2 (via its embedded `jellyfin-apiclient`) still calls a
   handful of routes the reference marks as legacy. The product requirement is
   that the official client works unmodified (`AGENTS.md`, principle 4), so
   these are in scope with `scope: "legacy-web-required"`, specified as thin
   aliases of the modern behavior, and isolated so they can be dropped when
   the client stops using them. Evidence: `jellyfin-api-v12/web-client/` in
   the audit workspace (static call-site inventory + live traffic capture).
4. **Mixed routes** (current route, some legacy parameters/behaviors): only the
   current parameters and behaviors are specified.
5. **Security-driven divergence.** Where the reference behaves in a way that is
   a defect (anonymous restart, ignoring download permission, ...), the
   scenario asserts the *correct* behavior and carries a `divergence` record.
   Divergent scenarios are skipped when validating against the reference. Every
   such record is also listed in [`../13-divergences.md`](../13-divergences.md),
   the project's index of deliberate differences — `go run ./cmd/conformance
   lint` fails when one is missing from it.
6. **Legacy authentication is not specified.** Only `Authorization:
   MediaBrowser ...` and the `ApiKey` query parameter (WebSocket) are honored.
   `X-Emby-*` headers and `api_key` are covered by `scope-negative` scenarios
   that assert they are *not* honored (opt-in via `-scope scope-negative`).

## Layout

| Path | Content |
|---|---|
| `specs/<area>.md` | Behavior specs: rules with stable IDs (`users.auth.R3`), prose, scenario index. `specs/wire.md` holds the cross-cutting rules (id format, failure bodies) |
| `scenarios/<area>.json` | Executable scenarios (array per file) |
| `fixtures.json` | Declarative server state (users, libraries, items) applied via the public API |
| `baseline.json` | Committed per-scenario status of Tinyfin (the ratchet, see *Baseline and ratchet*); never edited by hand |
| `shards.json` | The deal of scenario files to CI shards, weighted by the minutes each file measured (see *Baseline and ratchet*); never edited by hand |
| `../coverage/`, `../COVERAGE.md` | Coverage tracker built on top of the contract (what is and is not supported, per route and per subsystem); see `../coverage/README.md` |
| `scope-excluded.md` | Legacy routes excluded from the contract, with their replacement |
| `../../internal/conformance` | Runner, assertions, fixtures, clean-room lint |
| `../../cmd/conformance` | CLI |
| `../../scripts/conformance-media.sh` | Generates the synthetic media tree |
| `specs/collections.md`, `scenarios/collections.json` | Collections (`BoxSet`): routes, listing, visibility and the automatic collections; lazy libraries `Sets`/`SetsOff` |
| `specs/subtitles.md`, `scenarios/subtitles.json` | Subtitles: external files, embedded tracks, conversion routes, delivery in PlaybackInfo, upload and delete; lazy library `SubFiles` (the scenarios tagged `media-write` have the server write beside the media, so its media mount must be writable) |
| `specs/policy.md`, `scenarios/policy.json` | Policy enforcement: `EnableContentDownloading` (download route), `EnableContentDeletion`/`EnableContentDeletionFromFolders` (delete route, `CanDelete`/`CanDownload`), and the playback flags (`scenarios/policy2.json`: the transcode offer of PlaybackInfo) |
| `specs/playback.md`, `scenarios/playback.json` | Track selection and burned-in subtitles: `AudioStreamIndex`/`SubtitleStreamIndex` in PlaybackInfo, the `TranscodingUrl` and its HLS master playlist; lazy library `AvTrack` |
| `specs/playback.md`, `scenarios/playback12.json` | The web client's request body (digit strings), secondary audio tracks, the transcoding entry choice, always-burn-in subtitles; lazy library `AvTrack` |
| `specs/playstate.md`, `scenarios/playstate2.json` | `TranscodingInfo` and `PlayState.PlayMethod` of a session while a transcode job runs (`playstate.session.R10`-`R16`); lazy libraries `AvTrack`, `Long` |
| `specs/chapters.md`, `scenarios/chapters.json` | Chapter marks (`Chapters` on the item, `Fields=Chapters`) and `GET /MediaSegments/{itemId}`; lazy library `Chapters` |
| `specs/bitmap.md`, `scenarios/bitmap.json` | Picture subtitles (PGS, DVD, DVB): stream members, delivery in PlaybackInfo, the track as a file, HLS and the burn-in; lazy library `Bitmap` |
| `specs/chapters.md`, `scenarios/chapters2.json` | Chapter pictures (`ImageTag`, `Images/Chapter/{index}`, the Extract Chapter Images task); lazy libraries `ChapterImg`, `ChapterImgTask`, `ChapterImgOff` |
| `specs/trickplay.md`, `scenarios/trickplay.json` | Seek-thumbnail sprite sheets: the `Trickplay` member, the tiles playlist and the JPEG sheets; lazy libraries `Trickplay` (generation on) and `TrickplayOff` |
| `specs/music.md`, `scenarios/music.json`, `scenarios/music2.json` | Music libraries: scan and model (`Audio`/`MusicAlbum`/`MusicArtist`), artist listings and lookup, genres, pictures, nfo, disc folders, lyrics, direct stream; lazy libraries `Music` and `Music2` (later slices: `Music4`, `Music5`, `scenarios/music3.json`..`music5.json`) |
| `specs/music.md`, `scenarios/music.json`, `scenarios/music2.json` | Music libraries: scan and model (`Audio`/`MusicAlbum`/`MusicArtist`), artist listings and lookup, genres, pictures, nfo, disc folders, lyrics, direct stream; lazy libraries `Music` and `Music2` |
| `specs/musicvideos.md`, `scenarios/musicvideos.json` | Music videos library: `MusicVideo` scan (single-clip folders, stacked parts), `<musicvideo>` nfo, local pictures, clip artists as `MusicArtist`, filters, latest, counts, playback; lazy library `MusicVideos` |
| `specs/user-image.md`, `scenarios/user-image.json` | An account's profile picture: the anonymous `GET`/`HEAD /UserImage` with its tag cache rules, the base64 upload and the delete, the legacy `/Users/{userId}/Images/{imageType}` family, and `PrimaryImageTag` on the user object |
| `specs/session-control.md`, `scenarios/session-control.json` | Remote control of another session: message, display, play, play state, general commands, adding and removing an attached account, and `POST /Sessions/Logout` — every frame asserted as the target socket receives it |
| `specs/admin.md`, `scenarios/admin.json` | Administration: scheduled tasks (list, get, triggers, run/stop), log files, snapshot backups, plugin catalog (empty by design) |
| `specs/startup.md`, `scenarios/startup.json` | First-run wizard (`/Startup/*`); the scenarios are `fresh-server` ones, see *Fresh-server scenarios* |
| `specs/platform.md` | Subsystems a client uses without HTTP: UDP client discovery on port 7359 (`platform.discovery.*`, untestable by the HTTP runner — covered by Go tests), and the known differences of the responder |

## Scenario format

```json
{
  "id": "users.auth-by-name.wrong-password",
  "endpoint": "POST /Users/AuthenticateByName",
  "spec": "users.md#authenticate-by-name",
  "scope": "modern",
  "tags": ["auth", "web-client"],
  "covers": ["users.auth.R3"],
  "requires": ["user:alice"],
  "steps": [
    {
      "name": "bad password",
      "as": "anonymous",
      "request": {
        "method": "POST",
        "path": "/Users/AuthenticateByName",
        "headers": {"Authorization": "MediaBrowser Client=\"t\", Device=\"t\", DeviceId=\"t1\", Version=\"1\""},
        "body": {"Username": "{{user.alice.name}}", "Pw": "wrong"}
      },
      "expect": {"status": 401}
    }
  ],
  "cleanup": []
}
```

* `as`: `anonymous` (default), `admin`, a fixture user key, `apikey` (a
  run-specific API key that belongs to no user; the scenario `requires`
  `identity:apikey`) or `token:{{capture.x}}` (a token captured earlier in the
  scenario). The runner adds the identity's `Authorization` header unless
  `request.noAuth` is true.
* Templates: `{{user.<key>.id|name|password}}`, `{{item.<key>.id|name}}`,
  `{{library.<key>.id|name}}`, `{{capture.<name>}}`, `{{server.mediaroot}}`.
* `{{x|dashed}}` renders a 32-hex id in its 8-4-4-4-12 form, `{{x|upper}}` in upper case (filters combine);
  `{{device.<identity>}}` is the DeviceId the runner uses for an identity and
  `{{run.suffix}}` the per-run DeviceId suffix (see *Running*).
* `expect.status` is a number or an array (any of); `expect.headers` values are
  `present`, `absent`, `/regex/` or a literal (case-insensitive); `expect.json`
  asserts on `$.path` with ops `eq ne exists absent type len gte lte contains
  notcontains matches allmatch sequence in hex32` (`hex32`: every value at the path is 32
  lowercase hex digits without dashes; an empty wildcard result fails;
  `allmatch`: every value at the path, one value or each element of a
  wildcard, is a string matching the regular expression; an empty wildcard
  result fails; `sequence`: the named values appear in this order among
  whatever else the list carries, and every named value is there — an order
  rule stays assertable on a server other scenarios have already used).
  `expect.problem: <status>` asserts an RFC 9110 problem document (`type`,
  `title`, `status` equal to the number). `expect.text` asserts on the raw body
  (subtitle documents, playlists): a list of `{"op", "value"}` with ops `eq`
  (the whole body), `prefix`, `contains`, `notcontains`, `matches` (an
  unanchored regular expression, `(?s)` lets `.` cross lines) and `lines` (the
  number of non-empty lines), `hexprefix` and `hexcontains` (the body starts with / contains the bytes of a hex string) and `bytes_lte` / `bytes_gte` (the body's length) and `minlen` / `maxlen` (bounds on the body's size in bytes, numbers); string values are template-expanded.
  `expect.image` decodes a PNG, JPEG or GIF body and asserts `width`, `height`
  and `pixels`: a list of `{"x", "y", "rgb", "a", "tol"}` (a negative `x`/`y`
  counts from the right/bottom edge; `rgb` is the colour not premultiplied, `a`
  the alpha, either may be left out; each channel within `tol`, default 0).
* Server-clock templates build time-of-day dependent state without depending
  on when the suite runs: `{{clock.hour}}` is the server's *local* time of day
  in fractional hours, `{{clock.hour+1}}` / `{{clock.hour-0.5}}` shift it
  (no wrap), `{{clock.day}}` / `{{clock.day+1}}` are the local weekday name
  (shifted, wrapping), `{{clock.daygroup}}` / `{{clock.otherdaygroup}}` are
  `Weekday`/`Weekend` for today and the other one. A body value that is exactly
  one template with the `|num` filter (`"{{clock.hour+1|num}}"`) is sent as a
  JSON number. The runner cannot read the server's time zone, so on first use
  it calibrates: it creates a throwaway account, bisects an access-schedule
  end hour with logins to learn the server's local time, derives the zone
  offset (to a quarter hour) and removes the account. Scenarios that use the
  templates carry the tag `server-clock` (they need the administrator to be
  able to create users and set policies).
* `capture` stores a value (`$.json.path` or `header:Name`) for later steps.
* JSON paths are `$.a.b`, `$.a[0]`, `$.a[*].b` (every element) and
  `$.a[?k=v].b`: the last element of the array whose member `k`, rendered as
  text, equals `v` (lists that append in creation order, so the newest match
  wins; not found when none matches). Templates are expanded in paths and in
  capture sources, so `$.Items[?AppName={{capture.n}}].AccessToken` works.
* Non-HTTP steps: `{"sleepMs": 1500}` pauses (time-based rules);
  `{"config": {"set": {"QuickConnectAvailable": false}}}` patches the
  server-wide configuration and the original is **always restored** when the
  scenario ends (also when it fails, and on Ctrl-C); a `ws` step drives a
  WebSocket client: `{"ws": {"open": "a", "as": "admin"}}` connects
  `/socket?ApiKey=<token>` (optionally `refuseStatus` to expect a refused
  handshake, `param` to send the token under another name),
  `{"ws": {"wait": "a", "type": "UserUpdated", "timeoutMs": 5000}}` blocks for
  a message of that type and applies the step's `expect.json`/`capture` to it
  (`absent: true` asserts that none arrives), `{"ws": {"close": "a"}}`
  disconnects (sockets also close when the scenario ends).
* `requires` lists fixture keys; a missing fixture makes the scenario
  **BLOCKED**, not failed (the server cannot even set the state up yet).
* `divergence.reason` marks an intentional difference from the reference; the scenario id must also be listed in
  [`../13-divergences.md`](../13-divergences.md) (`conformance lint` checks it).
* `pending` parks a scenario that is specified but not yet verified.
* Mutating scenarios must restore state in `cleanup` (it always runs).
* Scenarios tagged `risky` can leave the server unusable for the runner (they
  try to demote or delete the last administrator, or leave the runner's
  source address throttled). They are skipped unless the runner is given
  `-risky`, and when it is they always run **after** every other selected
  scenario, so nothing else can be affected. Run them against a dedicated
  throwaway server (`-tags risky -risky`), never mixed into the main run.
* The `last-admin` tag (on the two last-administrator scenarios) additionally
  makes the runner count the administrators first: unless the runner's admin
  is the only one the scenario is BLOCKED without sending anything, so it can
  never delete or demote the runner's admin on a server that has another one.
* Non-HTTP step `{"serverFile": {"read": "<name or absolute path>", "under":
  "passwordreset"}}` reads a file from the server's filesystem (the runner
  never writes there). Its `expect`/`capture` apply as if it were a response:
  `200` with the content (JSON-decoded when it parses) or `404` when the file
  does not exist. A bare name resolves to `<-server-data-dir>/<under>/<name>`,
  an absolute path is used as is (the reference answers with one). Without
  `-server-data-dir`/`-read-file-cmd` the step, and every scenario that
  `requires` `serverfile:read`, is BLOCKED.
* Non-HTTP step `{"fs": {...}}` changes the media tree under `-media-local-root`
  (the media root as the runner sees it; never defaulted): `write` (+`content`),
  `mkdir`, `remove`, `rename`/`to` (`ifExists`, `replace`: a cleanup step that is
  safe whatever happened) and `copy`/`to`. Paths are relative to the media root.
  Scenarios that use it `require` `fs:write` (BLOCKED without the flag) and put
  every file back in `cleanup`. A step's `retryMs` repeats its request every
  half second until its expectations hold, the way a scenario waits for a
  background refresh.
* `{"config": {"section": "network", "set": {...}}}` patches a named
  configuration section (`GET`/`POST /System/Configuration/<section>`); every
  section touched is restored when the scenario ends, like the main one.
* A scenario whose fixtures are shaped by the server's own settings puts that
  in a top-level `"setupConfig": {"set": {...}}` instead of a first step: it is
  saved **before** the lazy libraries are created, so the scan they trigger runs
  under it (the synthetic chapters a chapterless file gets from
  `DummyChapterDuration`, say, are written by the probe). It is restored with
  the scenario, exactly like a config step.
* `requires` also takes runner-detected capabilities: `ffmpeg:noise-bsf` (the server's ffmpeg has the `noise`
  bit stream filter with `drop`: asked of the ffmpeg given by `-ffmpeg` / `$TINYFIN_FFMPEG_PATH`, always there with
  `-reference`; without it the scenario is BLOCKED), `serverfile:read`
  (above) and `origin:non-loopback`. The runner decides the latter at setup
  from its own admin login: both servers write `IP address: <peer>` into the
  login's activity entries, so it knows the address the server sees it from. A
  scenario that needs a *remote* caller requires it, then makes that address
  remote by listing subnets that exclude it in the network section
  (`LocalNetworkSubnets`, restored afterwards). Loopback is always local on
  every server, so a run whose base URL is reached from `127.0.0.1` BLOCKS
  these scenarios instead of failing them.
* A fixture library marked `"lazy": true` (with items carrying
  `"library": "<key>"`, e.g. the 330 s `item:long` movie that exercises the
  resume-position save branch) is created, scanned and removed around each
  scenario that `requires` it, so its media never shows up in the listings
  other scenarios count.

## Running

```sh
scripts/conformance-media.sh /tmp/conf-media          # once
# reference server (12.2) with /tmp/conf-media mounted at /media, admin already created:
go run ./cmd/conformance run -base http://127.0.0.1:18096 -admin-user admin \
    -admin-pass '...' -media-root /media -reference
# tinyfin with the same files on its own filesystem path:
go run ./cmd/conformance run -base http://127.0.0.1:18098 -admin-user admin \
    -admin-pass '...' -media-root /tmp/conf-media
```

Exit status is non-zero when any scenario fails. `-json out.json` writes a
machine-readable report; `-scope`, `-tags`, `-skip-tags`, `-only` narrow the run.

Server-side capabilities (all optional; the scenarios that need them are
BLOCKED, not failed, without them):

```sh
# Tinyfin: the data dir is the directory of its database file. The runner must
# also reach it through a non-loopback address of the host (for users.auth.R21):
BIND=<host-address> scripts/conformance-tinyfin-up.sh 18098     # prints data-dir=...
go run ./cmd/conformance run -base http://<host-address>:18098 ... -server-data-dir <data-dir>
# reference in Docker: the PIN file lives inside the container, read it with a command
# (argv prefix, no shell; the path is appended). A published port already reaches
# the server from the container gateway, a non-loopback address.
go run ./cmd/conformance run -base http://127.0.0.1:18096 ... -reference \
    -read-file-cmd "docker exec tinyfin-conformance-ref cat"
# the risky scenarios, alone, against a dedicated throwaway server (fresh admin only):
go run ./cmd/conformance run ... -tags risky -risky -strict    # -strict: BLOCKED fails too
```

Two fixtures are served over HTTP by the runner rather than stored in the tree:
the `.strm` media (`scripts/conformance-strm-serve.sh <media-root> 18999`, from
`<media-root>/.strm-http/`) and the cast photo `browse.persons.image` downloads,
which lives in the same directory. A run without that listener sees the `.strm`
items as "strm" and no person picture. The photo's URL is a loopback address
when the tree is generated for a server on the host beside the runner (what CI
does) and the Docker bridge gateway otherwise, so a Tinyfin under test needs the
address it will actually fetch from in `TINYFIN_IMAGE_HOSTS` — the download guard
refuses every non-public address otherwise (docs/13's DIV-34).

`-device-suffix auto` appends a random suffix to every DeviceId the runner and
the scenarios use, so concurrent runs against one server do not revoke each
other's tokens (a login on a DeviceId revokes that device's previous token).
It is off by default because a few scenarios address a device by its literal
runner-generated id; those use `{{device.<identity>}}` instead.
`scripts/conformance-ref-up.sh` honors `REF_NAME` (parallel containers) and
`REF_DOCKER_ARGS="--dns 127.0.0.1"` (keeps the reference offline so online
metadata providers cannot rename the fixture titles).

## Fresh-server scenarios (the first-run wizard)

The wizard is reachable only before setup completes and each run consumes it,
so its scenarios cannot share the bootstrapped server the rest of the suite
needs (the runner logs in as an existing administrator). They are tagged
`fresh-server` and handled by a runner mode:

```sh
# reference: a fresh container, nothing configured (no scripts/conformance-ref-up.sh)
docker run -d --name ref-wiz --dns 127.0.0.1 -p 18380:8096 --tmpfs /config:uid=1000 --tmpfs /cache:uid=1000 jellyfin/jellyfin:12.2
go run ./cmd/conformance run -base http://127.0.0.1:18380 -fresh-server -reference
# tinyfin: an empty database, NOT seeded
tinyfin -data /path/to/empty/tinyfin.db -addr 127.0.0.1:18390 &
go run ./cmd/conformance run -base http://127.0.0.1:18390 -fresh-server
```

* `-fresh-server` runs **only** the `fresh-server` scenarios, in file order,
  without an administrator login, fixtures or an API key (`-admin-*`,
  `-media-root` are unused). Without the flag the runner never selects them,
  so the normal run, CI and the baseline are unchanged.
* The scenarios of one run are one story on one server: the first creates
  the state the next ones need, so the run is all-or-nothing. A second run
  needs a new empty server (a Tinyfin database that completed setup, or any
  seeded one, makes the first scenario fail).
* States that need a *different* fresh server (completing setup with no
  account, a database that already holds accounts) cannot share the run;
  those rules are tagged `[untestable]` in the spec and covered by Go tests in
  `internal/api/startup_test.go` and
  `internal/storage/sqlite/migration_0017_test.go`.
* `scripts/conformance-ref-up.sh` keeps driving the reference wizard by hand
  (Configuration, User, Complete) to bootstrap an administrator for the
  normal run; it is unchanged.
* Rules marked divergent in `specs/startup.md` (an account is not created
  on `GET /Startup/User`) are skipped with `-reference` like every other
  divergence.

## Baseline and ratchet

`baseline.json` records the per-scenario status (`pass`/`fail`/`blocked`/
`skipped`) of Tinyfin and, once, the counts of the manual reference-server run
the scenarios were validated against. It turns the suite into a ratchet:
scenarios may only move from not-passing to passing.

```sh
# compare (what CI runs): exit 1 when a scenario that passed in the baseline no longer passes
go run ./cmd/conformance run -base ... -admin-user admin -admin-pass '...' -media-root ... \
    -baseline docs/contract/baseline.json
# refresh after an intentional improvement (never edit baseline.json by hand)
go run ./cmd/conformance run -base ... -admin-user admin -admin-pass '...' -media-root ... \
    -write-baseline docs/contract/baseline.json [-ref-report ref.json]
# per-area progress table
go run ./cmd/conformance progress
```

* Regressions fail the run; `IMPROVED` and `NEW` scenarios are listed so the
  baseline can be refreshed in the same change that fixed (or added) them.
* Every scenario in `docs/contract/scenarios` **must** have an entry, because a
  scenario the baseline does not know is reported as `NEW` and never as a
  regression: it can fail on every run and gate nothing. `go test
  ./internal/conformance` and `conformance lint` fail, naming the scenarios and
  the reason, when one is missing. `images.api.size` is why this is worth
  enforcing: it was passing, but the coverage report reads the baseline, so the
  rules it covers stayed counted as unverified (10/11) until it had an entry.
  The same check reports an entry that names no scenario: a renamed or deleted
  scenario would otherwise keep the counts high. Scenarios tagged `fresh-server`
  are exempt, since no baselined run selects them (see *Fresh-server
  scenarios*), and the exemption is both ways: an entry for one is not stale.
* Refresh when a change flips scenarios to passing or adds scenarios; commit
  the new file with the change. A refresh that lowers a count needs a reason
  in the commit message.
* A refresh needs a run that covers the whole suite: `-shard`, `-only`,
  `-skip-tags` and `-reference` runs write a baseline of what they happened to
  select, which would drop every other entry.
* `-ref-report` takes the `-json` report of a `-reference` run to record its
  counts. The reference validation itself stays manual (it needs the 12.x
  image); a scenario must pass there before it enters the baseline as a goal.
* A run can be split across machines with `-shard i/N`. Files are the unit and
  never cut: a `capture` is only ever read by a later scenario of the same file,
  and a scenario may rely on state an earlier one of its file left behind. The
  shards of a run, together, are the run, which `go test ./internal/conformance`
  checks. A shard needs its own server, so nothing is shared but the media tree
  and the baseline.
* The deal is `docs/contract/shards.json`, weighted by the minutes each file
  measured, not by how many scenarios it holds: a file's cost is not its length
  (23 scan scenarios took 163 s, 156 item scenarios 181 s), and dealing by count
  left the shards at 2.3, 6.1, 9.1 and 11.8 minutes where the weighted deal
  gives 7.3 each at four shards, or 4.9 at six. Regenerate it when the suite or
  the shard count changes, from a run's report: `go run ./cmd/conformance
  shards -report run.json -n 6 -write docs/contract/shards.json`. The test above
  fails until you do, so a new scenario file cannot fall out of CI.
* CI (`.github/workflows/ci.yml`) runs the ratchet in six shards, each against
  its own throwaway server, with `-skip-tags time-dependent,expiry,risky` (no
  scenario carries `time-dependent` any more; the access-schedule scenarios
  build their windows from the server clock; the `expiry` ones sleep about ten
  minutes to observe a request lifetime and are run by hand). The server listens
  on the runner's own (non-loopback) address and the run passes
  `-server-data-dir`, so the remote-access and PIN scenarios run. A seventh job
  of the same shape runs only the `risky` scenarios with `-risky -strict`,
  because they may demote the last administrator or throttle the runner's
  address. Each shard runs with `-retry-failed 1`: a scenario that reads state
  the server builds in the background (an auto-built collection, a frame still
  being extracted) gets one more attempt after everything else ran, and the run
  prints `RETRY` with the first failure, so a flake stays visible instead of
  becoming a green run nobody looks at again. Nothing in that set waits for
  another job: the media tree and the
  tool packages come from the branch's cache, which every job restores, so all
  seven start at once and the wall time is the slowest job.

## Coverage accounting

Every spec rule has an ID; scenarios list the rules they exercise in
`covers`. A rule with no scenario is a hole in the contract, and a scenario
with no rule is unexplained. `go test ./internal/conformance` checks both
directions for the specs that exist.

## Progress

Per-area status of Tinyfin at the committed baseline (generated with
`go run ./cmd/conformance progress`; the reference server passes every
scenario that is not pending or divergent; `risky` ones run only with
`-risky`, see *Scenario format*):

| Area | Scenarios | Pass | Fail | Blocked | Skipped |
|---|---|---|---|---|---|
| browse | 15 | 15 | 0 | 0 | 0 |
| collections | 30 | 30 | 0 | 0 | 0 |
| extras | 15 | 15 | 0 | 0 | 0 |
| images | 13 | 13 | 0 | 0 | 0 |
| items | 156 | 156 | 0 | 0 | 0 |
| misc | 3 | 3 | 0 | 0 | 0 |
| playback | 7 | 7 | 0 | 0 | 0 |
| playlists | 23 | 23 | 0 | 0 | 0 |
| playstate | 107 | 107 | 0 | 0 | 0 |
| quickconnect | 16 | 16 | 0 | 0 | 0 |
| scan | 23 | 23 | 0 | 0 | 0 |
| search | 14 | 14 | 0 | 0 | 0 |
| subtitles | 23 | 23 | 0 | 0 | 0 |
| users | 202 | 202 | 0 | 0 | 0 |
| wire | 14 | 14 | 0 | 0 | 0 |
| **Total** | 661 | 661 | 0 | 0 | 0 |

Note on probes: the HDR10+ and Dolby Vision scenarios (`playback.offer.video-range`, `playback.offer.codec-conditions`, library `Matrix2`) need an ffprobe that supports `-only_first_vframe`, i.e. jellyfin-ffmpeg's. A stock ffprobe (Ubuntu, conda) runs without the first-frame data and reports HDR10 instead of HDR10+. Point `TINYFIN_FFPROBE_PATH` at the jellyfin-ffmpeg ffprobe (or a wrapper around the `jellyfin/jellyfin` image) when running them.

Note on subtitle burn-in and Probe3: `subtitles3.burn.*` need an ffmpeg with libass, and the `Probe3` fixtures need libopus/libvpx; the host ffmpeg may lack them. Use jellyfin-ffmpeg (or a docker wrapper that passes `-w "$PWD"` so relative HLS output paths resolve) via `TINYFIN_FFMPEG_PATH` and `TINYFIN_FFPROBE_PATH`; the stock ffprobe also reports `is_avc=false` with the larger probe limits.

Note on the media tree and ffmpeg: `scripts/conformance-media.sh` must be run with jellyfin-ffmpeg (the reference'"'"'s own build), and replaces any other `FFMPEG` by the one inside the `jellyfin/jellyfin` image (`JF_IMAGE`, default `jellyfin/jellyfin:12.2`; it aborts when docker is missing, unless `FFMPEG_ANY=1`). The fixture-dependent scenarios (`subtitles.stream.embedded`, `subtitles2.embedded.route`, `playback.hls.keyframe-plan`, `playback.offer.ts-bitrate`) are calibrated on that tree: a recent Matroska muxer writes the AAC CodecDelay element, which moves the cue times the reference extracts (1.000 s instead of 1.023 s) and the container duration it plans segments from, and the Probe3 bytes depend on the encoder build. The facts that differ between builds without that (a lone stream'"'"'s default disposition, the 0.023 s start offsets of the Bitmap, AvTrack, SubFiles and Subs3 files) are pinned with explicit flags in the script, so `ffprobe` reports the same values for either build.

Note: `playback.offer.ts-bitrate` compares against figures measured on one build of the Probe3 AAC fixture; the fixture is generated with jellyfin-ffmpeg (single-threaded, bit-exact), so it is the same on every machine. Another ffmpeg (`FFMPEG_ANY=1`) can fail it with another bit rate (112711 against 118807) without a server fault. `chapters.images.partial` needs the host ffmpeg: through the docker wrapper the extraction is too slow for its time limit.
