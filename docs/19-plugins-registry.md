# 19 - Metadata plugin registry and plugins page

[`docs/18-metadata-plugins.md`](18-metadata-plugins.md) defines how one metadata provider runs as a
subprocess plugin. This document adds the registry that reports the configured metadata plugin,
the native `/v1` routes that expose it, and the dashboard page that shows it. Decision **D19** in
`docs/00-decision-log.md` records the choices.

## Registry model

Tinyfin has one metadata-provider slot and one bundled segment provider. At startup the server
registers the built-in **TMDB** entry (`id: "tmdb"`, `kind: "metadata"`) and the **Chapter Segments
Provider** entry (`id: "chapter-segments"`, `kind: "mediasegment"`, see [`22`](22-media-segments.md))
in a process-local registry shared by the API server and the native `/v1` server. The registry stores the entry's static descriptor and a live status
callback, so a later read reflects the provider that is actually in use without a restart. The
registry does not store plugin configuration or secrets; `MetadataPluginConfig` remains in the
server process and is never returned by any route or logged.

The registry entry reports:

| Field | Meaning |
|---|---|
| `id` | Stable plugin id (`tmdb`) |
| `kind` | Plugin slot (`metadata`) |
| `name` | Short name (`tmdb`) |
| `display_name` | Human label (`TMDB`) |
| `description` | One sentence about what the plugin provides |
| `mode` | `subprocess`, `in-process` or `disabled` |
| `source` | `configured` for an external subprocess executable, `bundled` for the embedded plugin launched from the server executable (`docs/20`), `built-in` for the in-process/disabled fallback |
| `status` | `ready`, `failed` or `disabled` |
| `executable` | Absolute path of the subprocess executable; for a bundled plugin, the server executable itself re-entered as `plugin <name>` (empty for in-process/disabled) |
| `version` | Version reported by the plugin handshake (empty when unavailable) |
| `protocol` | Protocol version reported by the handshake (0 when unavailable) |
| `restartable` | True when the entry owns a subprocess that can be restarted |
| `restarts` | Successful restarts since the process started |
| `started_at` | Time of the most recent successful start (`null` when unavailable) |
| `last_error` | Last startup/transport failure message (empty while healthy) |

Provider selection remains the one in `docs/18` and `docs/20`: an explicit plugin path and TMDB
key run the external subprocess plugin (`configured`); no plugin path and a TMDB key run the
bundled TMDB plugin from the server executable (`bundled`); an unresolvable executable path falls
back to the in-process provider; a plugin that fails to start becomes a `plugin_unavailable`
provider; no key leaves enrichment disabled.

A subprocess entry's status reads the live host client: `ready` while the child is alive, `failed`
with the last transport or startup error while it is dead or failed to initialize, and `restarts`
incremented on every successful re-start. In-process and disabled entries never expose the restart
action. A failed startup stays restartable: the server keeps the executable path and configuration
and re-opens the plugin on a restart request using the same configuration, replacing the
`plugin_unavailable` provider in the scanner when the new process initializes.

## Native routes

All three routes require an administrator credential. The scope check applies to session
credentials as well as native keys: the route scope is compared against the effective scopes the
caller holds, so a non-administrator session (whose grantable set excludes `system:read` and
`system:write`) receives the normal `403 scope_not_grantable` problem. Native keys are also
recorded in the usage trail for the mutation (`POST .../restart`); denials are recorded like every
other `/v1` denial.

| Method | Path | Scope | Purpose |
|---|---|---|---|
| `GET` | `/v1/plugins` | `system:read` | List registered plugin entries |
| `GET` | `/v1/plugins/{id}` | `system:read` | One registered entry (`404 not_found` otherwise) |
| `POST` | `/v1/plugins/{id}/restart` | `system:write` | Restart a restartable plugin subprocess; `200` with the updated entry |

`GET /v1/plugins` answers `{"items":[ ... ]}` with the fields above; the list is ordered by `id`.
`GET /v1/plugins/{id}` answers one entry with the same shape. Neither route ever includes
configuration values or credentials.

`POST /v1/plugins/{id}/restart` stops the current child (graceful `shutdown`, then EOF and
terminate if needed), starts and initializes it again with the same configuration, and returns
`200` with the updated entry. In-flight lookups fail with `plugin_transport` while the process is
replaced; subsequent scans and item refreshes use the new provider because the scanner holds the
provider manager, not a concrete provider. A restart of an in-process or disabled entry is
`409 conflict`. An unknown id is `404 not_found`. A failed restart records the failed provider and
`last_error` in the registry, and answers `500 internal_error` with the failure detail; the next
restart request may try again.

The compatibility `GET /Plugins`, `/Packages` and `/Repositories` routes stay unchanged (empty
lists, `admin.plugins.R1`); the plugin registry is a Tinyfin surface, not a reference plugin
installation API.

## Dashboard page

A second configuration page, `tinyfin-plugins`, is registered through the existing
`GET /web/ConfigurationPages` mechanism and served by `GET /web/ConfigurationPage` exactly like
`tinyfin-keys` (anonymous HTML fragment and ES module):

```
GET /web/ConfigurationPages -> [
  {"Name":"tinyfin-keys","DisplayName":"Tinyfin","EnableInMainMenu":false,"PluginId":"..."},
  {"Name":"tinyfin-plugins","DisplayName":"Tinyfin plugins","EnableInMainMenu":false,"PluginId":"..."}
]
GET /web/ConfigurationPage?name=tinyfin-plugins
  <div data-role="page" class="page" id="tinyfinPluginsPage" data-controller="__plugin/tinyfin-plugins.js"></div>
```

With `-native-ui=true` the injected shell lists both pages in its Tinyfin group: **Tinyfin ->
Advanced -> API keys** and **Tinyfin -> Advanced -> Plugins**. The active link carries
`aria-current="page"` based on the current `name` query. With `-native-ui=false` both entries use
`EnableInMainMenu: true` and the stock Plugins drawer lists them as the fallback; the shell still
does not inject.

The `tinyfin-plugins.js` page uses the same plain DOM, theme tokens and native `<dialog>` pattern
as `tinyfin-keys.js`:

- header with title, description and a **Refresh** button;
- loading, empty, error and per-plugin states;
- one card per plugin with name, id/kind chip, status badge (`ready`, `failed`, `disabled`),
  description, a labelled detail grid (mode, source, executable, version/protocol, restarts,
  started at, last error), and a **Restart** button only when `restartable` is true;
- a `<dialog>` confirmation before restart, because in-flight metadata lookups fail while the
  process is replaced; after success the card refreshes and shows a status message, after failure
  the problem detail is shown inline;
- for the disabled state, a callout explaining that metadata enrichment needs
  `TINYFIN_TMDB_API_KEY`/`-tmdb-api-key` (an external plugin path remains optional);
- keyboard focus visible, labels on every action, touch targets at least 38 px, one column below
  700 px, and no horizontal overflow at 1440, 1024 and 390 px.

The embedded assets are `/web/tinyfin/tinyfin-plugins.js` and mirrored under `/tinyfin/`; the
`shell.js` route stays gated by `-native-ui`.

## Boundaries

`internal/pluginregistry` is a small package with no API or storage imports: it holds descriptors,
live status callbacks and restart callbacks. `internal/api` populates the TMDB entry and owns the
provider manager; `internal/native` reads the registry through `native.Config.Plugins` and serves
the routes and page. `internal/api` still never imports `internal/native`, and `internal/native`
never imports `internal/api`; the boundary tests enforce both directions. `internal/plugin` stays
the generic stdio JSON-RPC host and gains only a `Status` accessor and `Restart` method.
`internal/metadata/pluginhost` remains the adapter; no plugin package imports storage or the API.

## Deliberate scope limits

This step started as a registry and a status page, not a package manager. **D21 / `docs/21-plugin-manager.md`
extends it** with repositories, catalog install, upload, uninstall, enable/disable, write-only TMDB
configuration and the compact list/detail dashboard page. **D22 / `docs/21-plugin-manager.md`** also
feeds enabled installed metadata plugins into `GET /Libraries/AvailableOptions` and into the
per-library `LibraryOptions.TypeOptions` provider selection/order applied by scans. The registry
still keeps only descriptors, live status callbacks and restart/toggle callbacks;
`internal/pluginmanager` owns persistence, HTTP, files and installed subprocesses. Secrets stay out
of registry snapshots and API responses.

## Test map

- `internal/plugin`: `Status` reports running, info, restarts, last error and started time;
  `Restart` replaces the child process and preserves the host after a crash.
- `internal/pluginregistry`: list/get/restart, ordering, missing/non-restartable errors, live
  status callback, empty registry.
- `internal/metadata/pluginhost`: provider status after startup failure, crash and restart;
  `Restart` of a helper subprocess starts a new pid and clears the failure.
- `internal/api`: provider manager replaces the provider on restart, failed startup can be
  restored, and the registry entry reflects subprocess/in-process/disabled modes; plugin
  configuration secrets never appear.
- `internal/native`: `/v1/plugins` list/get/restart for admin session and admin native key,
  non-admin session `403`, key without scope `403` plus usage row, `404`/`409`/`500` problems,
  configuration pages list both entries, fragments/modules resolve, shell asset tests.
- `cmd/tinyfin`: wired integration creates a session key, reads the plugin registry, restarts the
  real TMDB plugin subprocess, checks the page routes and `-native-ui=false` fallback, and
  exercises the bundled plugin via self-execution (registry `source: "bundled"`).
- `e2e/tests/native-plugins.spec.ts`: real jellyfin-web shell shows the Plugins link, the page
  renders the running bundled plugin, restart confirmation dialog works, and the
  disabled/error/empty states and responsive layout are checked with Playwright.
