package main

import (
	"context"
	"log"
	"net/http"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/api"
	"github.com/rafaelvieiras/tinyfin/internal/native"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// app is the wired server process: the compatibility surface, the native /v1
// surface, the embedded native UI and the composite handler that routes the
// three prefixes above the web UI (docs/17-native-api.md).
type app struct {
	api     *api.Server
	native  *native.Server
	handler http.Handler
}

// buildApp constructs the three surfaces without starting a listener, so
// cmd/tinyfin's integration test drives the exact same wiring as main.
func buildApp(store storage.Store, cfg api.Config, webDir string, nativeUI bool) *app {
	plugins := pluginregistry.New()
	if cfg.Plugins == nil {
		cfg.Plugins = plugins
	} else {
		plugins = cfg.Plugins
	}
	pm := cfg.PluginManager
	if pm == nil {
		pm = pluginmanager.New(pluginmanager.Config{Store: store, Registry: plugins, DataDir: cfg.DataDir})
	}
	if err := pm.Load(context.Background()); err != nil {
		log.Printf("tinyfin: loading installed plugins: %v", err)
	}
	cfg.PluginManager = pm
	apiSrv := api.NewServer(store, cfg)
	nativeSrv := native.New(native.Config{
		Store:          store,
		Policy:         apiSrv,
		Plugins:        plugins,
		PluginsManager: pm,
		PluginFallbackConfig: func(string) (string, string) {
			return cfg.TMDBAPIKey, cfg.MetadataPluginConfig
		},
		Telemetry:          apiSrv.Telemetry(),
		TranscodeSnapshots: apiSrv.TranscodeSnapshot,
		PlaybackActivity:   apiSrv.PlaybackActivity,
		BandwidthSnapshot:  apiSrv.BandwidthSnapshot,
		UIEnabled:          nativeUI,
	})
	apiSrv.SetNative(nativeSrv)

	var handler http.Handler = apiSrv.Handler()
	if webDir != "" {
		handler = withWebUIAndNative(handler, webDir, nativeUI)
	}
	handler = withNativeSurfaces(handler, nativeSrv.Handler(), nativeSrv.UIHandler())
	return &app{api: apiSrv, native: nativeSrv, handler: handler}
}

// withNativeSurfaces mounts /v1 and the native UI assets by exact,
// case-sensitive prefix above the other surfaces. They never pass through
// the compatibility middleware, its route list or its path normalization.
func withNativeSurfaces(next, nativeAPI, nativeUI http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/v1" || strings.HasPrefix(path, "/v1/"):
			nativeAPI.ServeHTTP(w, r)
		case path == "/tinyfin" || strings.HasPrefix(path, "/tinyfin/"):
			nativeUI.ServeHTTP(w, r)
		case path == "/web/tinyfin" || strings.HasPrefix(path, "/web/tinyfin/"):
			nativeUI.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}
