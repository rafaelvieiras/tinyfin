// Package pluginmanager owns Tinyfin's external plugin packages: persistent
// installed-plugin rows, configured repositories, catalog fetching,
// checksum-verified install/upload, enable/disable, uninstall, configuration
// and the live subprocesses registered in the shared plugin registry
// (docs/21-plugin-manager.md). It never imports internal/api or
// internal/native.
package pluginmanager
