package native

import (
	"encoding/json"
	"net/http"

	"github.com/rafaelvieiras/tinyfin/internal/native/ui"
)

// nativeKeysPageName is the configuration page advertised through
// GET /web/ConfigurationPages and served by GET /web/ConfigurationPage.
const nativeKeysPageName = "tinyfin-keys"

// nativeKeysPluginID is the stable opaque id the client keys the drawer item
// on (docs/14 measured that any guid works; this one is ours).
const nativeKeysPluginID = "7f6d2c9a4b8e4f1a9c3d5e7f9a1b2c3d"

type configurationPageInfo struct {
	Name             string `json:"Name"`
	DisplayName      string `json:"DisplayName"`
	EnableInMainMenu bool   `json:"EnableInMainMenu"`
	PluginId         string `json:"PluginId"`
}

// ConfigurationPagesJSON answers GET /web/ConfigurationPages for the
// compatibility layer (api.NativeBridge). With the shell enabled the entry is
// kept out of the stock "Plugins" drawer section (EnableInMainMenu false);
// with -native-ui=false it is listed there as the reachable fallback.
func (s *Server) ConfigurationPagesJSON(enableInMainMenu bool) []byte {
	pages := []configurationPageInfo{}
	entry := configurationPageInfo{
		Name:             nativeKeysPageName,
		DisplayName:      "Tinyfin",
		EnableInMainMenu: !s.uiEnabled,
		PluginId:         nativeKeysPluginID,
	}
	if !enableInMainMenu || entry.EnableInMainMenu {
		pages = append(pages, entry)
	}
	body, err := json.Marshal(pages)
	if err != nil {
		return []byte("[]")
	}
	return body
}

// ConfigurationPage answers GET /web/ConfigurationPage?name= for the
// compatibility layer: the HTML fragment for tinyfin-keys, and the ES module
// when the client asks for tinyfin-keys.js (it resolves __plugin/<name>.js
// through this same route).
func (s *Server) ConfigurationPage(name string) ([]byte, string, bool) {
	switch name {
	case nativeKeysPageName:
		return []byte(ui.KeysFragment), "text/html; charset=utf-8", true
	case nativeKeysPageName + ".js":
		return ui.KeysModule, "text/javascript; charset=utf-8", true
	default:
		return nil, "", false
	}
}

// UIHandler serves the embedded native UI assets under /tinyfin/ and
// /web/tinyfin/. The shell route is only served while -native-ui is on.
func (s *Server) UIHandler() http.Handler {
	return ui.Handler(s.uiEnabled)
}
