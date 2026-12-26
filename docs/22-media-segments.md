# 22 - Media segments and the bundled Chapter Segments Provider

Tinyfin exposes Jellyfin's media-segment model: stored markers (`Intro`, `Outro`, `Recap`,
`Preview`, `Commercial`, `Unknown`) that clients read through `GET /MediaSegments/{itemId}` and
use to offer skip actions during playback. The bundled **Chapter Segments Provider** plugin
creates those markers from the chapter titles already stored on an item; it never probes media
itself and never changes chapter metadata.

Decision **D23** in [`00-decision-log.md`](00-decision-log.md) records the choices below and
**DIV-58** in [`13-divergences.md`](13-divergences.md) records the native bundle/configuration
surface. The behavior follows the official Jellyfin Chapter Segments Provider plugin (v5) as
observed from its published source; the Go implementation is written from this spec, not from
that source.

## Plugin surface and configuration

The provider is bundled with the server as the built-in plugin `chapter-segments`:

- Registry entry: display name `Chapter Segments Provider`, developer `Tinyfin`, category
  `General`, repository `Bundled`, source `built-in`, mode `in-process`, status `ready`,
  configurable, not toggleable and not uninstallable. It is registered in the shared plugin
  registry alongside `tmdb`; its state carries no configuration values.
- Configuration lives in SQLite under `plugin_config:chapter-segments` and is managed through the
  native plugin API:
  - `GET /v1/plugins/chapter-segments/config` returns
    `{"plugin_id":"chapter-segments","configured":<bool>,"intro":"…","commercial":"…","preview":"…","recap":"…","outro":"…","updated_at":"<RFC3339 or omitted>"}`.
    Absent stored configuration returns the shipped defaults and `configured:false`.
  - `PUT /v1/plugins/chapter-segments/config` accepts any subset of those five string fields;
    `null` or an empty string clears a pattern (it then matches nothing), an omitted field keeps
    its current value (or the default when no stored configuration exists). Every pattern is a
    regular expression compiled with case-insensitive, dot-matching-newline semantics. An invalid
    expression is `422 validation` naming the field and changes nothing.
  - `DELETE /v1/plugins/chapter-segments/config` removes the stored object; the next read returns
    the shipped defaults and `configured:false`. Removing an absent configuration succeeds.
  - Configuration is server-wide, not per library. Changing it does not rewrite segments already
    stored; the next `Media Segment Scan` run computes them with the new patterns.
- Default patterns, in matching order:

| Field | Segment type | Default expression |
|---|---|---|
| `intro` | `Intro` | `intro\|opening\|^OP$` |
| `commercial` | `Commercial` | `break\|ad\|advertisement\|intermission\|advert\|commercial` |
| `preview` | `Preview` | `preview\|next time on\|next on\|sneak peek` |
| `recap` | `Recap` | `recap\|last time on\|last on\|previously on` |
| `outro` | `Outro` | `outro\|closing\|credits\|ending\|^ED$` |

The dashboard's plugin detail for `chapter-segments` offers **Settings**, a dialog editing those
five expressions with the same save/restore-defaults actions as the TMDB settings dialog.
Settings remain functional at desktop and mobile widths with labelled inputs, focus handling and
inline validation errors.

## Library selection

`LibraryOptions` carries `DisabledMediaSegmentProviders` (string array, default empty) and
`MediaSegmentProviderOrder` (string array, default empty), matched against provider names
case-insensitively:

- `GET /Libraries/AvailableOptions` reports
  `MediaSegmentProviders: [{"Name":"Chapter Segments Provider","DefaultEnabled":true}]`.
- A library disables the provider when its saved `DisabledMediaSegmentProviders` contains that
  name; absent or malformed options leave it enabled. The provider name is the value the stock
  jellyfin-web library editor displays and saves.
- `MediaSegmentProviderOrder` controls extraction order when more than one provider exists;
  names not listed follow in catalog order. Disabled providers are never run.
- Disabling the provider for a library keeps already stored rows, matching the reference; the
  read route simply filters providers disabled for the item's library.

## Segment extraction

The algorithm is a pure function of an item's stored chapters and runtime:

1. Iterate chapters in start order. A chapter with an empty title is skipped.
2. Match the title against the configured patterns in fixed order `Intro`, `Commercial`,
   `Preview`, `Recap`, `Outro`; empty patterns are skipped. The first pattern that matches wins.
   A title matching none is skipped. `Unknown` is never emitted.
3. `StartTicks` is the chapter's start position. `EndTicks` is the start of the immediately
   following chapter in the list (whether that chapter matches or not); for the final chapter it
   is the item's `RunTimeTicks`, or the chapter's own start when runtime is absent. A generated
   segment whose end would precede its start is skipped.
4. Existing segments are never an input to generation. No media probing, chapter synthesis or
   chapter-title rewriting happens here; an item with no stored chapters produces none.

`TaskExtractMediaSegments` (`Media Segment Scan`) runs this extraction over the catalog:

- The existing scheduled task entry (`Id f861734dd71b37f9482b52a820e39013`, category `Library`,
  default interval 12 hours) now performs work instead of completing as a no-op. It can be
  started through `POST /ScheduledTasks/Running/{id}` and stopped through
  `DELETE /ScheduledTasks/Running/{id}`, reporting `Running`/`Idle`, progress percentage and the
  last run through `GET /ScheduledTasks`.
- Eligible items are `Movie`, `Episode` and `Audio` items with a local existing file; items with
  a remote URL or containing directory are skipped. Libraries where the provider is disabled are
  skipped. Work is paged in bounded batches (500 items), never loading the whole catalog.
- For each eligible item the provider's generated set is compared with rows already stored for
  that provider and item by count and `(StartTicks, EndTicks, Type)`. An equal set is left alone,
  preserving row ids. A different set replaces the provider's rows for the item in one
  transaction, generating new GUID ids for the new rows; an empty generated set removes the old
  rows (for example after the file's chapters disappeared).
- Extraction never runs during a library scan or item refresh. The task is the only writer.
- Cancellation and server shutdown stop the in-flight batch; the last run reports `Cancelled`.

## Storage

Migration `0075_media_segments.sql` adds `media_segments`:

| Column | Meaning |
|---|---|
| `id` | Segment GUID (primary key) |
| `item_id` | Owning item id, foreign key to `items(id)` with `ON DELETE CASCADE` |
| `type` | Integer type value matching the wire enum (`Unknown` 0, `Commercial` 1, `Preview` 2, `Recap` 3, `Outro` 4, `Intro` 5) |
| `start_ticks` / `end_ticks` | Bounds in 100 ns ticks, `end_ticks >= start_ticks` |
| `provider` | Provider name that produced the row (`Chapter Segments Provider`) |

Indexes cover `(item_id, type)` and `(item_id, start_ticks)`. `SegmentStore` exposes per-item
listing, per-provider listing, atomic provider replacement and an existence check used by
`HasSegments`.

## Read route and client fields

- **`GET /MediaSegments/{itemId}`** keeps the existing validation order: malformed id or invalid
  `includeSegmentTypes` is `400` before any lookup; an unknown well-formed id is `404`; an
  anonymous caller is `401`. `includeSegmentTypes` is repeatable and accepts comma-separated
  names in any case (`Unknown`, `Commercial`, `Preview`, `Recap`, `Outro`, `Intro`) or numbers
  0–5; it only filters. The response is
  `{"Items":[{"Id","ItemId","Type","StartTicks","EndTicks"}],"TotalRecordCount":N,"StartIndex":0}`.
  `Type` is the enum name string. Items are ordered by `StartTicks` (then id), a missing list is
  `[]` not `null`, and rows whose provider is disabled for the item's library are omitted. A
  well-formed id that is a library rather than an item returns an empty list as before.
- **`HasSegments`** on every `MediaSourceInfo` is true when the store has any row for the item
  and the item is a segment-capable video/audio type with a local file source (not a remote
  `.strm`). It is exposed on `PlaybackInfo` responses, item `MediaSources`, version sources,
  audio playback info and transcode offers. The flag looks at stored rows regardless of whether
  the row's provider is currently disabled, matching the reference; it is the gate jellyfin-web
  checks before fetching segments.
- The compatibility `/Plugins`, `/Packages` and `/Repositories` answers stay empty; media
  segments are supplied by the bundled native plugin and do not change that plugin surface.

## Tests and contract

- `internal/mediasegments`: default and custom pattern matching, first-match order, empty
  patterns, empty titles, unmatched titles, end rule (next chapter, runtime, own start),
  invalid/empty configuration, and `EndTicks < StartTicks` handling.
- `internal/storage/sqlite`: migration/table CRUD, ordering, atomic replacement, cascade delete.
- `internal/api`: task extraction end-to-end, unchanged-set id stability, empty set clears rows,
  library disabled/order options, progress/cancel, `GET /MediaSegments` filter/order/provider
  filtering/empty list, `HasSegments` across media source paths, `AvailableOptions`.
- `internal/native`: config GET/PUT/DELETE validation/state and registry parity modes.
- Contract `chapters.segments.R1`–`R4` remain unchanged: a normal library scan still stores no
  segments, so the reference-derived empty/error expectations hold without a task run. The
  extraction behavior that depends on the official plugin is covered by the Go tests above
  (inline `[untestable: …]` note in [`contract/specs/chapters.md`](contract/specs/chapters.md)).
