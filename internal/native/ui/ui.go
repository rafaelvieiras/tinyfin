// Package ui holds Tinyfin's own embedded admin assets (MIT): the
// tinyfin-keys, tinyfin-plugins, tinyfin-analytics, tinyfin-playback,
// tinyfin-content, tinyfin-storage, tinyfin-transcoding and
// tinyfin-performance page modules, the shared tinyfin-analytics-common
// helpers, and the dashboard shell that adds the Tinyfin drawer group and the
// warning on the stock keys page (docs/17-native-api.md,
// docs/19-plugins-registry.md, docs/24-telemetry-analytics.md). They never
// depend on WITH_WEB or on jellyfin-web's files.
package ui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

//go:embed assets/shell.js assets/tinyfin-keys.js assets/tinyfin-plugins.js assets/tinyfin-analytics.js assets/tinyfin-playback.js assets/tinyfin-content.js assets/tinyfin-storage.js assets/tinyfin-analytics-common.js assets/tinyfin-transcoding.js assets/tinyfin-performance.js
var assets embed.FS

// ShellJS is the dashboard shell script injected into the served index.html.
var ShellJS = mustRead("assets/shell.js")

// KeysModule is the ES module of the tinyfin-keys configuration page.
var KeysModule = mustRead("assets/tinyfin-keys.js")

// PluginsModule is the ES module of the tinyfin-plugins configuration page.
var PluginsModule = mustRead("assets/tinyfin-plugins.js")

// AnalyticsModule is the ES module of the tinyfin-analytics configuration page.
var AnalyticsModule = mustRead("assets/tinyfin-analytics.js")

// PlaybackModule is the ES module of the tinyfin-playback configuration page.
var PlaybackModule = mustRead("assets/tinyfin-playback.js")

// ContentModule is the ES module of the tinyfin-content configuration page.
var ContentModule = mustRead("assets/tinyfin-content.js")

// StorageModule is the ES module of the tinyfin-storage configuration page.
var StorageModule = mustRead("assets/tinyfin-storage.js")

// AnalyticsCommonModule is the shared helpers/styles module dynamically
// imported by the four Analytics page controllers.
var AnalyticsCommonModule = mustRead("assets/tinyfin-analytics-common.js")

// TranscodingModule is the ES module of the tinyfin-transcoding configuration page.
var TranscodingModule = mustRead("assets/tinyfin-transcoding.js")

// PerformanceModule is the ES module of the tinyfin-performance configuration page.
var PerformanceModule = mustRead("assets/tinyfin-performance.js")

// KeysFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-keys page. The client resolves __plugin/<name>.js through
// the same route.
const KeysFragment = `<div data-role="page" class="page" id="tinyfinKeysPage" data-controller="__plugin/tinyfin-keys.js"></div>`

// PluginsFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-plugins page.
const PluginsFragment = `<div data-role="page" class="page" id="tinyfinPluginsPage" data-controller="__plugin/tinyfin-plugins.js"></div>`

// AnalyticsFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-analytics page.
const AnalyticsFragment = `<div data-role="page" class="page" id="tinyfinAnalyticsPage" data-controller="__plugin/tinyfin-analytics.js"></div>`

// PlaybackFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-playback page.
const PlaybackFragment = `<div data-role="page" class="page" id="tinyfinPlaybackPage" data-controller="__plugin/tinyfin-playback.js"></div>`

// ContentFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-content page.
const ContentFragment = `<div data-role="page" class="page" id="tinyfinContentPage" data-controller="__plugin/tinyfin-content.js"></div>`

// StorageFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-storage page.
const StorageFragment = `<div data-role="page" class="page" id="tinyfinStoragePage" data-controller="__plugin/tinyfin-storage.js"></div>`

// TranscodingFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-transcoding page.
const TranscodingFragment = `<div data-role="page" class="page" id="tinyfinTranscodingPage" data-controller="__plugin/tinyfin-transcoding.js"></div>`

// PerformanceFragment is the HTML fragment returned by GET /web/ConfigurationPage
// for the tinyfin-performance page.
const PerformanceFragment = `<div data-role="page" class="page" id="tinyfinPerformancePage" data-controller="__plugin/tinyfin-performance.js"></div>`

func mustRead(name string) []byte {
	b, err := assets.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}

// Handler serves the embedded assets under both /tinyfin/ and /web/tinyfin/.
// The shell route answers 404 when shellEnabled is false: with -native-ui=false
// the served web client stays byte-for-byte as it is without this feature.
func Handler(shellEnabled bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reflect the request Origin like the compatibility API's CORS layer:
		// a web client hosted on another origin (for example jellyfin-web's
		// dev server) imports the shared analytics module as a browser module
		// fetch, which needs this header to load from the API origin.
		if origin := r.Header.Get("Origin"); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		path := r.URL.Path
		for _, prefix := range []string{"/tinyfin/", "/web/tinyfin/"} {
			if strings.HasPrefix(path, prefix) {
				path = "/" + strings.TrimPrefix(path, prefix)
				break
			}
		}
		serve := func(body []byte, contentType string) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
		}
		switch path {
		case "/shell.js":
			if !shellEnabled {
				http.NotFound(w, r)
				return
			}
			serve(ShellJS, "text/javascript; charset=utf-8")
		case "/tinyfin-keys.js":
			serve(KeysModule, "text/javascript; charset=utf-8")
		case "/tinyfin-plugins.js":
			serve(PluginsModule, "text/javascript; charset=utf-8")
		case "/tinyfin-analytics.js":
			serve(AnalyticsModule, "text/javascript; charset=utf-8")
		case "/tinyfin-playback.js":
			serve(PlaybackModule, "text/javascript; charset=utf-8")
		case "/tinyfin-content.js":
			serve(ContentModule, "text/javascript; charset=utf-8")
		case "/tinyfin-storage.js":
			serve(StorageModule, "text/javascript; charset=utf-8")
		case "/tinyfin-analytics-common.js":
			serve(AnalyticsCommonModule, "text/javascript; charset=utf-8")
		case "/tinyfin-transcoding.js":
			serve(TranscodingModule, "text/javascript; charset=utf-8")
		case "/tinyfin-performance.js":
			serve(PerformanceModule, "text/javascript; charset=utf-8")
		default:
			http.NotFound(w, r)
		}
	})
}

// FS exposes the embedded assets for tests.
func FS() fs.FS { return assets }
