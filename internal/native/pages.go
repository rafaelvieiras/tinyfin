package native

import (
	"encoding/json"
	"net/http"

	"github.com/rafaelvieiras/tinyfin/internal/native/ui"
)

// Configuration page names advertised through GET /web/ConfigurationPages
// and served by GET /web/ConfigurationPage.
const (
	nativeKeysPageName        = "tinyfin-keys"
	nativePluginsPageName     = "tinyfin-plugins"
	nativeAnalyticsPageName   = "tinyfin-analytics"
	nativeTranscodingPageName = "tinyfin-transcoding"
	nativePerformancePageName = "tinyfin-performance"
)

// Stable opaque ids the client keys drawer items on (docs/14 measured that
// any guid works; these three are ours).
const (
	nativeKeysPluginID        = "7f6d2c9a4b8e4f1a9c3d5e7f9a1b2c3d"
	nativePluginsPluginID     = "b3e7c1a92f4d4e6b8a0c2d4e6f8a1b3c"
	nativeAnalyticsPluginID   = "e5c8a1f37b2d4c9e8a6f0b1d3c5e7f9a"
	nativeTranscodingPluginID = "f2a9d4c68e1b4f7a9c3d5e7f1b2a4c6d"
	nativePerformancePluginID = "c4d8e2f6a1b3c5d7e9f0a2b4c6d8e1f3"
)

type configurationPageInfo struct {
	Name             string `json:"Name"`
	DisplayName      string `json:"DisplayName"`
	EnableInMainMenu bool   `json:"EnableInMainMenu"`
	PluginId         string `json:"PluginId"`
}

// ConfigurationPagesJSON answers GET /web/ConfigurationPages for the
// compatibility layer (api.NativeBridge). With the shell enabled the entries
// are kept out of the stock "Plugins" drawer section (EnableInMainMenu
// false); with -native-ui=false they are listed there as the reachable
// fallback.
func (s *Server) ConfigurationPagesJSON(enableInMainMenu bool) []byte {
	enable := !s.uiEnabled
	all := []configurationPageInfo{
		{
			Name:             nativeKeysPageName,
			DisplayName:      "Tinyfin",
			EnableInMainMenu: enable,
			PluginId:         nativeKeysPluginID,
		},
		{
			Name:             nativePluginsPageName,
			DisplayName:      "Tinyfin plugins",
			EnableInMainMenu: enable,
			PluginId:         nativePluginsPluginID,
		},
		{
			Name:             nativeAnalyticsPageName,
			DisplayName:      "Tinyfin analytics",
			EnableInMainMenu: enable,
			PluginId:         nativeAnalyticsPluginID,
		},
		{
			Name:             nativeTranscodingPageName,
			DisplayName:      "Tinyfin transcoding",
			EnableInMainMenu: enable,
			PluginId:         nativeTranscodingPluginID,
		},
		{
			Name:             nativePerformancePageName,
			DisplayName:      "Tinyfin performance",
			EnableInMainMenu: enable,
			PluginId:         nativePerformancePluginID,
		},
	}
	pages := []configurationPageInfo{}
	for _, entry := range all {
		if !enableInMainMenu || entry.EnableInMainMenu {
			pages = append(pages, entry)
		}
	}
	body, err := json.Marshal(pages)
	if err != nil {
		return []byte("[]")
	}
	return body
}

// ConfigurationPage answers GET /web/ConfigurationPage?name= for the
// compatibility layer: the HTML fragment for a page name, or the ES module
// when name names its .js controller (the client resolves __plugin/<name>.js
// through this same route).
func (s *Server) ConfigurationPage(name string) ([]byte, string, bool) {
	switch name {
	case nativeKeysPageName:
		return []byte(ui.KeysFragment), "text/html; charset=utf-8", true
	case nativeKeysPageName + ".js":
		return ui.KeysModule, "text/javascript; charset=utf-8", true
	case nativePluginsPageName:
		return []byte(ui.PluginsFragment), "text/html; charset=utf-8", true
	case nativePluginsPageName + ".js":
		return ui.PluginsModule, "text/javascript; charset=utf-8", true
	case nativeAnalyticsPageName:
		return []byte(ui.AnalyticsFragment), "text/html; charset=utf-8", true
	case nativeAnalyticsPageName + ".js":
		return ui.AnalyticsModule, "text/javascript; charset=utf-8", true
	case nativeTranscodingPageName:
		return []byte(ui.TranscodingFragment), "text/html; charset=utf-8", true
	case nativeTranscodingPageName + ".js":
		return ui.TranscodingModule, "text/javascript; charset=utf-8", true
	case nativePerformancePageName:
		return []byte(ui.PerformanceFragment), "text/html; charset=utf-8", true
	case nativePerformancePageName + ".js":
		return ui.PerformanceModule, "text/javascript; charset=utf-8", true
	default:
		return nil, "", false
	}
}

// UIHandler serves the embedded native UI assets under /tinyfin/ and
// /web/tinyfin/. The shell route is only served while -native-ui is on.
func (s *Server) UIHandler() http.Handler {
	return ui.Handler(s.uiEnabled)
}
