// Package bundled contains the plugins compiled into the Tinyfin server
// executable (docs/20-bundled-plugins.md). A plugin runs as a subprocess
// through the stdio JSON-RPC protocol in internal/plugin; the server invokes
// itself with the command returned by Command.
package bundled
