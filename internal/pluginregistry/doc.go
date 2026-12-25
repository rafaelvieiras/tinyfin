// Package pluginregistry is Tinyfin's process-local registry of plugin
// slots and their live status (docs/19-plugins-registry.md, decision D19).
// It stores entry descriptors with status and restart callbacks, so the
// native /v1 surface and the plugins page reflect the provider that is
// actually running without importing internal/api or internal/native.
package pluginregistry
