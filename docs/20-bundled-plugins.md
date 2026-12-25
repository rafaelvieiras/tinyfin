# 20 - Bundled plugins

[`docs/18-metadata-plugins.md`](18-metadata-plugins.md) defines the subprocess protocol and
[`docs/19-plugins-registry.md`](19-plugins-registry.md) defines the registry and dashboard page.
This document defines how Tinyfin's main supported plugins are shipped inside every installation
instead of as separate files. Decision **D20** in `docs/00-decision-log.md` records the choices.

## Shipping model

A Tinyfin installation is the server executable (`cmd/tinyfin`, copied as `/tinyfin` in the
container image). That executable is multi-call:

```
tinyfin [server flags]          normal server
tinyfin plugin tmdb             bundled TMDB metadata plugin over stdio
```

The bundled command is dispatched before flag parsing, logging setup, storage opening or any
server listener. It writes only the JSON-RPC protocol to standard output; diagnostics go to
standard error. The host still starts a child process directly (no shell, no argument
interpolation), with stdin/stdout carrying the protocol from `docs/18` and configuration supplied
once in the `initialize` request. The child is the same executable re-entered in plugin mode; no
file is extracted to disk, no temporary directory is needed, and cross-compilation keeps working
without a second build artifact.

`internal/plugin/bundled` holds the bundled plugin set and the TMDB implementation shared with
the standalone `cmd/tinyfin-plugin-tmdb` command. It exposes the plugin names, the command
arguments for a plugin, and `Serve(ctx, name) error`. Adding a supported plugin means adding its
implementation and name to that package; `cmd/tinyfin` already carries the dispatcher.

The standalone `cmd/tinyfin-plugin-tmdb` still builds the same plugin as a separate executable so
an operator can run it beside another host process or test the protocol without Tinyfin. The
Docker image no longer copies a separate plugin file; the server executable contains the bundled
set.

## Provider selection

The server selects the metadata provider in this order:

1. `-metadata-plugin` (env `TINYFIN_METADATA_PLUGIN`) names an external executable and a non-empty
   `-tmdb-api-key` / `TINYFIN_TMDB_API_KEY` is present: start that executable as a subprocess
   plugin. The registry reports `source: "configured"`.
2. No `-metadata-plugin` and a non-empty TMDB key: start the bundled TMDB plugin from the server
   executable with arguments `plugin tmdb`. The registry reports `source: "bundled"`.
3. The server executable path cannot be resolved while a TMDB key is set: log the problem and use
   the in-process `metadata.TMDBProvider` fallback (`source: "built-in"`).
4. No TMDB key: metadata enrichment is disabled (`mode: "disabled"`, `source: "built-in"`).
5. Any configured or bundled plugin that fails to start or initialize becomes a
   `plugin_unavailable` provider (`status: "failed"`) and stays restartable.

Plugin configuration (`{"api_key":"..."}`, optional `base_url` in tests) stays in
`MetadataPluginConfig`; it never appears in process arguments, command lines, registry responses
or logs. The old fixed `/usr/lib/tinyfin/plugins/tinyfin-plugin-tmdb` default path is removed.
An operator who wants an external plugin sets `-metadata-plugin` explicitly.

## Registry and dashboard

The registry fields from `docs/19` keep their meanings with one extended source value:

| Field | Bundled plugin value |
|---|---|
| `mode` | `subprocess` (still a separate process) |
| `source` | `bundled` |
| `status` | `ready`, `failed` or `disabled` |
| `executable` | absolute path of the server executable re-entered as the plugin |

Restart works through the same provider manager and restart action as an external plugin:
`POST /v1/plugins/tmdb/restart` starts a fresh child from the same executable and arguments with
the same configuration. The plugins page renders `subprocess`, `bundled` and the executable path
without special casing; no UI layout change is required.

## Boundaries

`internal/plugin/bundled` imports `internal/plugin`, `internal/metadata` and
`internal/metadata/pluginwire` only. It never imports storage, API, native or registry packages.
`internal/plugin` remains the generic host/protocol package. `internal/api` receives only
configuration fields (`MetadataPluginPath`, `MetadataPluginArgs`, `MetadataPluginBundled`,
`MetadataPluginConfig`) and passes the path/arguments to `pluginhost`. No bundled plugin opens a
storage or API dependency.

## Tests

- `internal/plugin/bundled`: plugin names and command arguments, unknown-name error, and the
  shared TMDB configuration validation.
- `cmd/tinyfin`: `TestRunBundledPlugin` covers the `plugin` command dispatch and errors;
  `TestBundledPluginSelfExec` launches the test executable in plugin mode through the real host,
  performs a TMDB lookup against a local fake, checks registry `source: "bundled"` and restarts
  the child; provider selection covers explicit, bundled and disabled choices.
- `internal/api`: a bundled registry entry reports `mode: "subprocess"`, `source: "bundled"` and
  remains restartable without leaking configuration.
- `cmd/tinyfin-plugin-tmdb`: the standalone command still serves the same plugin implementation.
- `e2e/tests/native-plugins.spec.ts`: the e2e server starts without `-metadata-plugin`; the page
  shows the bundled TMDB entry ready and restarts it.

## Deliberate scope limits

This ships the supported plugins at build time. Runtime installation, upload, repositories and
configuration editing are supplied separately by **D21 / `docs/21-plugin-manager.md`** for external
Tinyfin subprocess plugins; bundled plugins remain compiled in and non-uninstallable. External
subprocess plugins remain available through an explicit `-metadata-plugin` path. Adding a bundled
plugin requires a Tinyfin build change, not an operator file.
