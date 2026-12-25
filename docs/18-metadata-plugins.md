# 18 — Metadata provider plugins

Tinyfin's metadata provider contract (`docs/08`, decision D3) is still one small interface:
`Lookup(ctx, Query) (Result, error)`. This document defines how a provider can run in a separate
process behind that same interface, and the first plugin that uses the mechanism. Decision D18 in
`docs/00-decision-log.md` records why the transport is a stdio JSON-RPC protocol instead of adding
a gRPC or `go-plugin` dependency.

## Process and transport

The host starts the plugin executable directly, with no shell and no argument interpolation:

```
tinyfin --metadata-plugin /path/to/tinyfin-plugin-tmdb
```

The server executable also carries the bundled TMDB plugin (`docs/20-bundled-plugins.md`); the
host starts it as `tinyfin plugin tmdb`, using the same protocol described below.

The plugin's stdin and stdout carry newline-delimited JSON-RPC 2.0 messages. Stdout is reserved for
protocol messages; logs go to stderr. There is no listening socket, no TCP port, no handshake
cookie and no shared address space. Pipes are private to the parent and child, so no local
credential or reachable endpoint is needed.

A plugin can be written in any language that can read and write UTF-8 JSON lines on standard
streams. Requests use numeric ids; the host only sends notifications for cancellation. The wire
schema is versioned by the `protocol` member of `initialize`; this document describes version `1`.

### `initialize` (request, exactly once, first)

The host sends this before any `lookup`. Configuration is supplied once, here, matching the
provider contract's "credentials at construction, never per request" rule.

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocol":1,"config":{"api_key":"..."}}}
```

Success:

```json
{"jsonrpc":"2.0","id":1,"result":{"name":"tmdb","version":"1","protocol":1}}
```

A plugin that does not support the requested protocol returns JSON-RPC error `-32010`. A
configuration error returns `-32011` with a human-readable message. Lookups before a successful
`initialize`, or a second `initialize`, are protocol errors.

### `lookup` (request)

Params are the `metadata.Query` fields; the result is the `metadata.Result` fields. Both are the
plain exported structs defined in `internal/metadata`, encoded with their JSON member names
(`kind`, `title`, `year`, `series_title`, `season_number`, `episode_number`, `external_ids`;
result fields `title`, `overview`, `genres`, `tags`, `studios`, `production_year`,
`premiere_date_unix`, `end_date`, `official_rating`, `community_rating`, `external_ids`,
`images`, `people`, and so on).

```json
{"jsonrpc":"2.0","id":2,"method":"lookup","params":{"kind":"Movie","title":"The Matrix","year":1999}}
```

Success:

```json
{"jsonrpc":"2.0","id":2,"result":{"title":"The Matrix","overview":"...","genres":["Action"]}}
```

Application errors use two fixed JSON-RPC error codes:

- `-32001`: no match. The host maps this to the existing `metadata.ErrNotFound` sentinel, so the
  scanner's normal miss path does not change.
- `-32002`: a provider failure. `data` carries `{"code":"rate_limited","message":"..."}`; the host
  reconstructs `*metadata.ProviderError` with the same `Code` and `Message`.

Any other JSON-RPC error (including `-32603` internal error) becomes a `ProviderError` with a
plugin-level code. Transport failures, process exits and protocol violations become
`ProviderError{Code: "plugin_transport"}` or `ProviderError{Code: "plugin_protocol"}`. A caller's
expired or canceled context becomes `ProviderError{Code: "deadline_exceeded"}` or `"canceled"`.

### `cancel` (notification)

When the caller's context ends while a lookup is in flight, the host removes its pending request
and sends:

```json
{"jsonrpc":"2.0","method":"cancel","params":{"id":2}}
```

The plugin cancels the context it gave the provider handler. The host does not wait for an answer
and ignores any late response for that id. A plugin that ignores cancellation still cannot block
the caller: the host returns the context error immediately.

### `shutdown` (request, last)

On server shutdown the host sends `shutdown` (empty params), waits up to two seconds for the reply
and child exit, then sends stdin EOF and terminates the child if it is still alive. The plugin
cancels all in-flight handlers, replies `{}` and exits zero. Stdin EOF without `shutdown` is also
a clean stop.

## Host behavior

- **Crash isolation.** A plugin panic, `SIGKILL` or protocol corruption is a process exit. Pending
  calls fail with `plugin_transport`; the server stays up. The next lookup attempts a restart
  after a bounded restart delay (default one second, doubling up to thirty seconds and reset on a
  successful start), so a repeatedly crashing plugin cannot fork-bomb the host.
- **Concurrency.** Requests are multiplexed by id. Multiple scans can have lookups in flight at
  once; a slow lookup does not serialize unrelated lookups. Responses may arrive in any order.
- **Timeout and cancellation.** `initialize` has a fifteen-second default budget; each `lookup`
  uses the caller's `context.Context`, including its deadline and cancellation.
- **Stderr and diagnostics.** Stderr is read continuously so a chatty plugin cannot block on a full
  pipe. Lines are forwarded to the server log with the plugin name; the last few kilobytes are
  kept to include in a transport error message.
- **Close.** `Close` sends `shutdown`, closes stdin, waits briefly, kills a surviving child, and
  reaps it. It is idempotent; calls after it return an error.

The packages keep the existing boundary: `internal/metadata` still imports neither storage nor the
API and knows nothing about processes. `internal/plugin` is a generic stdio JSON-RPC client and
server SDK. `internal/metadata/pluginhost` adapts it to `metadata.Provider`, and
`internal/metadata/pluginwire` holds the two metadata error codes. `internal/scan` still depends
only on the `metadata.Provider` interface.

## First plugin: TMDB

`cmd/tinyfin-plugin-tmdb` wraps the existing direct provider (`internal/metadata.TMDBProvider`)
behind the protocol without changing its lookup behavior or its tests. `Result.Images` crosses the
protocol as-is, so posters, backdrops, logos, season posters and episode stills follow the artwork
rules in [`docs/08`](08-library-scanning-and-metadata.md) whether the provider runs in-process or as
the bundled/standalone plugin. Its `initialize` config is:

```json
{"api_key":"...","base_url":"https://api.themoviedb.org/3"}
```

`api_key` is required. `base_url` is optional (empty means the public TMDB API); it exists for a
compatible proxy and for deterministic tests. The plugin reports `name: "tmdb"`, `version: "1"`.

The server selects the provider in this order (fully specified in `docs/20-bundled-plugins.md`):

1. `-metadata-plugin` (env `TINYFIN_METADATA_PLUGIN`) names an external executable **and** a
   non-empty `-tmdb-api-key` / `TINYFIN_TMDB_API_KEY`: start that subprocess plugin with
   `{"api_key": "..."}` (`source: "configured"`).
2. No explicit plugin path and a TMDB key: start the bundled TMDB plugin from the server
   executable as `tinyfin plugin tmdb` (`source: "bundled"`).
3. If the server executable path cannot be resolved while a key is set: fall back to the
   in-process `metadata.TMDBProvider` (`source: "built-in"`).
4. No key: `metadata.NoopProvider`.
5. A configured or bundled plugin that fails to start or initialize: use a provider that returns
   a `plugin_unavailable` `ProviderError` on every lookup and log the startup error. A
   misconfigured optional provider must not take the compatibility server down, and must not
   silently count as a successful miss.

The Docker image no longer copies a separate plugin file; the server executable carries the
bundled set (`docs/20-bundled-plugins.md`). `cmd/tinyfin-plugin-tmdb` still builds the standalone
plugin for external hosts and protocol tests.

## Tests

- `internal/plugin`: a test helper process exercises `initialize`, typed error codes, concurrent
  multiplexed calls, cancellation/deadline, crash and restart, stderr forwarding, protocol mismatch
  and shutdown/Close.
- `internal/metadata/pluginhost`: maps the wire NotFound and ProviderError codes to the
  `metadata` sentinels/types, and maps transport/context failures to stable `ProviderError` codes.
- `cmd/tinyfin-plugin-tmdb`: builds the real plugin binary, points `base_url` at an in-package
  `httptest` TMDB fake, and verifies a full movie lookup plus a not-found path through the
  subprocess.
- `internal/api`: `TestMetadataProviderSelection` asserts the Noop/in-process/broken-plugin
  choices and `TestMetadataProviderUsesTMDBPlugin` builds the real plugin, points it at a local
  TMDB fake and checks a lookup through `newMetadataProvider` (the server wiring).
- `cmd/tinyfin-plugin-tmdb`: the real plugin binary is also checked for artwork crossing the host
  boundary: a movie with poster/backdrop/logo and a series looked up by `Title` return the same
  images through `pluginhost.Provider.Lookup`.
- `internal/plugin/bundled` and `cmd/tinyfin`: bundled plugin names/command, dispatch and
  self-execution through `cmd/tinyfin`'s test binary, lookup against a local TMDB fake,
  registry `source: "bundled"` and restart (`docs/20`).

## Deliberate scope limits

This is not a general-purpose plugin loader (D8 remains in force). The metadata provider registry
and its dashboard page are specified in [`docs/19-plugins-registry.md`](19-plugins-registry.md)
(decision **D19**); bundled shipping is specified in
[`docs/20-bundled-plugins.md`](20-bundled-plugins.md) (decision **D20**). There is still no package
installation, repository or configuration editor. External plugins are selected by one flag;
bundled plugins are compiled into the server executable. A plugin is operator-supplied code
running with the server's OS permissions; Tinyfin does not sandbox it beyond process isolation.
