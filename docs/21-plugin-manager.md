# 21 - Plugin manager, TMDB configuration and parity page

[`docs/19-plugins-registry.md`](19-plugins-registry.md) defined the registry and status page.
[`docs/20-bundled-plugins.md`](20-bundled-plugins.md) embedded the supported TMDB plugin.
This document adds the full plugin manager parity with the reference dashboard: repositories,
catalog, install, upload, uninstall, enable/disable, revision history, TMDB configuration and
the compact list/detail UI. Decision **D21** in [`00-decision-log.md`](00-decision-log.md)
records the choices.

Tinyfin plugins remain Go subprocesses speaking the JSON-RPC protocol from [`18`](18-metadata-plugins.md).
The reference's `.NET` plugin packages cannot run here; the catalog and repository format below is
Tinyfin's own executable package format. The compatibility `GET /Plugins`, `/Packages` and
`/Repositories` answers stay unchanged (`admin.plugins.R1`); the manager is a native `/v1` and
dashboard surface.

Bundled in-process plugins register in the same registry beside installed subprocess plugins: the
TMDB metadata provider (`id: tmdb`, `kind: metadata`) and the clean-room **Chapter Segments
Provider** (`id: chapter-segments`, `kind: mediasegment`, configurable). See [`22`](22-media-segments.md)
for the segment provider's storage, extraction task, library-options integration and regex
configuration; this document's repository/catalog/upload manager only handles executable metadata
plugins.

## Model and storage

The manager lives in `internal/pluginmanager`. It depends on `internal/storage`,
`internal/pluginregistry`, `internal/plugin` and `internal/metadata/pluginhost` only; it never
imports `internal/api` or `internal/native`.

Migration `0074_plugins.sql` adds `installed_plugins`:

| Column | Meaning |
|---|---|
| `id` | Installed plugin id (primary key; same id cannot be installed beside a bundled plugin) |
| `name`, `version`, `developer`, `description`, `category`, `image_url` | Package metadata shown in the dashboard |
| `repository`, `repository_url` | Repository name and URL, or `Uploaded` with an empty URL |
| `changelog` | Changelog of the installed version |
| `executable_path`, `checksum` | Absolute executable path under `<data-dir>/plugins/<id>/<version>/` and `sha256:<hex>` |
| `enabled` | Administrator toggle (external installed plugins only) |
| `installed_at`, `updated_at` | Timestamps |

`storage.InstalledPlugin` and `PluginStore` expose list/get/upsert/delete. Repositories and
plugin configuration use existing `server_settings` keys:

- `plugin_repositories`: JSON array of `{"name":"...","url":"..."}`.
- `plugin_config:<id>`: raw JSON passed to that plugin's `initialize`.
- `plugin_config_updated:<id>`: RFC 3339 timestamp of the last stored config write.

Secrets in `plugin_config:<id>` never appear in registry snapshots, API responses, logs or
command arguments.

## Native routes

All plugin routes require an administrator credential (`system:read` for reads,
`system:write` for mutations). Existing routes from `docs/19` keep their semantics; the table is
the complete plugin surface.

| Method | Path | Scope | Purpose |
|---|---|---|---|
| `GET` | `/v1/plugins` | `system:read` | List registered entries (bundled + installed) |
| `GET` | `/v1/plugins/{id}` | `system:read` | One entry with descriptor and live status |
| `PATCH` | `/v1/plugins/{id}` | `system:write` | `{"enabled":true|false}` on a toggleable entry |
| `DELETE` | `/v1/plugins/{id}` | `system:write` | Uninstall an external plugin |
| `POST` | `/v1/plugins/{id}/restart` | `system:write` | Restart an enabled subprocess |
| `GET` | `/v1/plugins/{id}/config` | `system:read` | Non-secret configuration state (`tmdb`, `chapter-segments`) |
| `PUT` | `/v1/plugins/{id}/config` | `system:write` | Save configuration (`tmdb` write-only key/base URL; `chapter-segments` regex fields) |
| `DELETE` | `/v1/plugins/{id}/config` | `system:write` | Remove stored configuration (TMDB falls back to flags/env; chapter segments to defaults) |
| `GET` | `/v1/plugins/repositories` | `system:read` | List configured repositories |
| `PUT` | `/v1/plugins/repositories` | `system:write` | Replace the repository list |
| `GET` | `/v1/plugins/catalog` | `system:read` | Fetch package catalogs from repositories |
| `POST` | `/v1/plugins/packages/{id}/install` | `system:write` | Download, verify and install a catalog version |
| `POST` | `/v1/plugins/upload` | `system:write` | Upload an executable plugin with metadata (multipart) |

Static plugin routes (`repositories`, `catalog`, `upload`, `packages`) win over `{id}`; those
names are reserved and rejected as plugin ids. Unknown ids are `404 not_found`; a non-toggleable
or bundled entry is `409 conflict` for `PATCH`/`DELETE`; a failed install/upload/restart is a
problem with its underlying message; validation failures are `422 validation` with `errors[]`.

Plugin DTO fields: `id`, `kind`, `name`, `display_name`, `description`, `developer`, `category`,
`repository`, `mode`, `source`, `status`, `enabled`, `executable`, `version`, `protocol`,
`restartable`, `toggleable`, `can_uninstall`, `configurable`, `restarts`, `started_at`,
`last_error`, `installed_at`, `image_url`, `changelog`. `kind` is `metadata` for TMDB/installed
metadata plugins and `mediasegment` for the bundled chapter provider. Sources are `bundled`, `configured`,
`built-in` and `installed`. Status retains the closed `ready`/`failed`/`disabled` API values; the
page maps them to the reference labels Active/Malfunctioned/Disabled (and NotSupported when the
failure is a protocol mismatch).

Installed plugins register in the shared registry with descriptor fields `developer`,
`category`, `repository`, `image_url` and `can_uninstall=true`, and a toggle callback. An
enabled installed metadata plugin contributes to the scanner provider list (installed enabled
providers in id order, then the bundled/in-process TMDB provider). Disabling closes its
subprocess and removes it from that list; enabling or restarting opens a fresh process with its
stored config. Uninstall stops the process, removes the registry entry, row and
`<data-dir>/plugins/<id>` directory.

## Repository and catalog format

A repository URL returns a UTF-8 JSON manifest:

```json
{
  "name": "Example repository",
  "packages": [
    {
      "guid": "example-metadata",
      "name": "Example metadata",
      "owner": "Example",
      "description": "One sentence.",
      "category": "MoviesAndShows",
      "imageUrl": "",
      "versions": [
        {
          "version": "1.0.0",
          "changelog": "First release.",
          "timestamp": "2026-12-25T00:00:00Z",
          "targetAbi": "tinyfin-protocol-1",
          "sourceUrl": "https://example.invalid/example-metadata-linux-amd64",
          "checksum": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        }
      ]
    }
  ]
}
```

`guid` is the plugin id; `owner` is displayed as Developer; categories use the reference names
(`Administration`, `General`, `Anime`, `Books`, `LiveTV`, `MoviesAndShows`, `Music`, `Subtitles`,
`Other`). `GET /v1/plugins/catalog` fetches every configured repository with a bounded timeout
and size, merges packages (first repository wins on duplicate id), adds `repository`,
`repository_url`, `installed` and `installed_version`, and returns
`{"items":[...],"errors":[{"repository":"...","url":"...","message":"..."}]}`. Repository errors
do not fail the whole response. Repositories are fetched on demand; there is no persistent
catalog cache.

Install downloads `sourceUrl` over http/https with a 256 MiB cap, verifies the SHA-256 checksum
(`sha256:` prefix or 64 hex digits), writes a temporary file beside the target and renames it
with mode 0755. The executable lands at `<data-dir>/plugins/<id>/<version>/<safe filename>`. An
existing installed version is stopped before the new row and process replace it; a failed
download or checksum leaves the old installation in place. Installing an id owned by a bundled
plugin is `409 conflict`.

Upload accepts `multipart/form-data`: `file` (required), `id`, `name`, `version` (required),
`developer`, `description`, `category`, `changelog`, `image_url` (optional). The server computes
the checksum and applies the same storage and runtime path as install, with repository
`Uploaded`. Uploaded files obey the same 256 MiB cap.

## TMDB configuration

`plugin_config:tmdb` stores `{"api_key":"...","base_url":"..."}`. Precedence: stored database
configuration overrides `-tmdb-api-key`/`TINYFIN_TMDB_API_KEY`; an explicit `-metadata-plugin`
still chooses the executable, now configured with the effective key. `GET` returns
`{"plugin_id":"tmdb","configured":true,"api_key_set":true,"source":"database|environment|none","base_url":"...","updated_at":"..."}`
and never the key. `PUT` accepts `{"api_key":"...","base_url":"..."}`; a non-empty `api_key`
replaces the stored key, an empty/omitted key preserves an existing stored key and is `422` when
none exists; `base_url` must be empty or an http/https URL. `DELETE` removes the stored config so
the flags/env fallback applies. Every successful mutation reloads the TMDB provider through the
API manager; if the new configuration fails to start, the plugin reports `failed` and remains
restartable.

The page's TMDB settings dialog is the configuration surface; there is no separate
configuration page. The compatibility `/Plugins` endpoints stay empty.

## Chapter Segments Provider configuration

The bundled `chapter-segments` entry uses the same configurable-plugin route pair with a
different schema: `GET` returns `plugin_id`, `configured`, the five effective expressions
(`intro`, `commercial`, `preview`, `recap`, `outro`) and optional `updated_at`; `PUT` accepts any
subset of those five string fields (or `null`/empty to clear a pattern) and rejects invalid Go
regular expressions with `422 validation` naming the field; `DELETE` removes the stored object
and restores the shipped defaults. Captured expressions live in `plugin_config:chapter-segments`;
the screenshot-visible dialog on the Plugins page edits all five fields and offers **Restore
defaults** when a stored configuration exists. Details of matching, extraction and endpoint
consumption are in [`22`](22-media-segments.md).

## Library setup integration

Installed metadata plugins are also metadata providers in the Add/Edit Library dialog
(`GET /Libraries/AvailableOptions`) and in the scan-time provider choice:

- `pluginmanager.Manager.ActiveMetadataProviderEntries` exposes each enabled installed plugin's
  id, manifest name (falling back to the id) and live provider handle in id order. A failed but
  enabled plugin stays listed so its failure stays visible; disabling or uninstalling removes it.
- `metadataProviderManager.NamedProviders` composes those entries before the bundled/in-process
  TMDB provider, reporting TMDB as `TheMovieDb` (the reference server's provider name). The TMDB
  entry remains available while disabled for lack of a key.
- `GET /Libraries/AvailableOptions` fills `MetadataFetchers` and `ImageFetchers` for Movie, Series,
  Season and Episode from that catalog. jellyfin-web renders the same checkbox lists and priority
  buttons as the reference, and saves the result in `LibraryOptions.TypeOptions`
  (`MetadataFetchers`, `MetadataFetcherOrder`, `ImageFetchers`, `ImageFetcherOrder`).
- Library scans, rescans and `POST /Items/{itemId}/Refresh` read the owning library's saved
  `TypeOptions` through `internal/api/library_provider.go`. Absent lists default to all providers;
  explicit empty lists disable metadata or image enrichment for that kind; saved orders set
  priority. Metadata fields and image kinds fill from providers in order; a value already supplied
  by a higher-priority provider is kept, `metadata.ErrNotFound` falls through and other provider
  errors surface as scan warnings.
- The plugin manager's provider catalog is dynamic per request: install, enable, disable,
  uninstall and restart are reflected without restarting the server. See `docs/08` for the
  scan-side behavior.

## Dashboard page

`tinyfin-plugins` keeps its fragment and module routes and the **Tinyfin -> Advanced -> Plugins**
entry. The page now follows the reference dashboard's information architecture:

- Header: **Plugins** title, short description, **Manage repositories**, **Upload plugin** and
  secondary **Refresh** actions.
- Search by name, status chips **All / Available / Installed**, and category chips using the
  reference categories; filtered empty state with **View all plugins**.
- Responsive card grid (compact cards, image or category-colored fallback icon, title, version
  and status text), sorted by display name. Cards open the plugin detail view.
- Detail view: Back action, large image/fallback, name, description, action column and details
  table (Status, Version, Developer, Repository — `Bundled`/repository/Uploaded), revision
  history accordions from the catalog (installed version marked Installed, other versions with
  Install), and a technical section with mode, source, executable, protocol, restarts, started
  at, last error and installed timestamp.
- Actions: **Settings** for `configurable` entries, **Enable plugin** switch for `toggleable`
  entries, **Restart plugin** with confirmation, **Install** for catalog versions with trust
  confirmation, **Uninstall** for uninstallable entries with confirmation.
- Dialogs: repositories (list/add/remove/save), upload (multipart form), TMDB settings
  (write-only key + base_url + remove stored key), install confirm, uninstall confirm and restart
  confirm. All use native `<dialog>`, keyboard focus and touch targets at least 40 px (44 px on
  mobile); one column below 700 px and no horizontal overflow at 1440/1024/390 px.
- States: spinner/skeleton loading, one error alert (no duplicated error card), contextual empty
  states, disabled guidance, failed error with fallback when `last_error` is empty.
- Text uses a small translation helper that consults the jellyfin-web `globalize` if exposed and
  otherwise a built-in English/pt-BR dictionary selected by `document.documentElement.lang`,
  with English fallback. Error details from the server stay verbatim.

The page remains plain DOM (`tinyfin-plugins.js`) with no dependency on MUI or jellyfin-web
files. `shell.js` keeps both drawer links and marks the active page.

## Boundaries and tests

`internal/pluginregistry` stays storage-free; `internal/pluginmanager` owns persistence,
catalog/HTTP, files and installed subprocesses; `internal/api` owns the TMDB provider and
registers the config listener; `internal/native` serves routes and UI. Neither `internal/api` nor
`internal/native` imports the other.

Tests cover:

- migration and sqlite installed-plugin CRUD;
- registry descriptor/enable/uninstall behavior;
- pluginmanager: repository validation/CRUD, manifest parsing, catalog merge/errors, download
  checksum and traversal rejection, install/replace/uninstall/upload, enable/disable, config
  storage, runtime status/restart with a real subprocess fixture, metadata provider order and
  named provider entries;
- API: stored TMDB config precedence, provider reload, config validation, secret non-disclosure,
  installed provider composition, dynamic AvailableOptions provider list, library TypeOptions
  selection/order/merge and server scan wiring;
- native: every route, scope denial/usage, validation, conflict/not-found, upload multipart,
  config write-only and chapter-segment regex validation/clear, site/reserved ids, existing page routes;
- cmd/tinyfin: wired manager and built-in TMDB config; e2e Playwright: search/filter, card/detail,
  settings save/clear, restart, enable/disable, uninstall, repositories, upload/catalog install,
  failed/disabled/empty/error states and mobile overflow.

## Deliberate scope limits

The plugin manager manages Tinyfin-native executable subprocess plugins only. It does not install
Jellyfin `.NET` packages and does not expose the compatibility `/Plugins`, `/Packages` or
`/Repositories` routes. Server-side plugin upload is administrator-only and relies on the same
administrator trust boundary as the reference plugin manager; repositories should be treated as
code sources. Multiple metadata plugins compose by trying enabled installed plugins before the
bundled/in-process TMDB provider; a provider error is still returned rather than silently
treated as a miss (`docs/18`).
