// Package plugin implements Tinyfin's subprocess plugin transport: newline-
// delimited JSON-RPC 2.0 over a child process's stdin/stdout. It is a small
// standard-library host (Client) and plugin SDK (Serve); it knows nothing
// about metadata or any other Tinyfin subsystem.
//
// Stdout is reserved for protocol messages. A plugin writes logs to stderr,
// which the host drains continuously and forwards to its log sink. The first
// request is always initialize (protocol version + config); lookups are
// multiplexed by numeric id; cancel is a notification; shutdown ends the
// process. A plugin crash fails only the in-flight calls and is retried on a
// later call with a bounded restart delay. docs/18-metadata-plugins.md
// documents the wire contract and the metadata mapping built on top of it.
package plugin
