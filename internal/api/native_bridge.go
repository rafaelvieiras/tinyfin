package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// NativeBridge is what the compatibility surface needs from the native /v1
// package (docs/17-native-api.md). Every signature uses only primitives and
// internal/storage types, so internal/native implements it without importing
// internal/api, and internal/api never imports internal/native.
type NativeBridge interface {
	// ResolveNativeToken resolves a native key token to its key id, owner and
	// live effective scopes. ok is false for anything that is not a live
	// native key; the compatibility layer then keeps its 401 behavior. It
	// also counts the use in the throttled counter map.
	ResolveNativeToken(ctx context.Context, token, ip, userAgent string) (keyID string, owner storage.UserID, scopes []string, ok bool)
	// RecordNativeUsage appends one usage-trail row for a native key: a
	// compatibility mutation (non-GET) or a denial (any method).
	RecordNativeUsage(ctx context.Context, keyID, method, path string, status int, reason, ip, userAgent string)
	// ConfigurationPagesJSON answers GET /web/ConfigurationPages as the JSON
	// array the client expects.
	ConfigurationPagesJSON(enableInMainMenu bool) []byte
	// ConfigurationPage answers GET /web/ConfigurationPage?name=: the HTML
	// fragment for a page name, or the ES module when name names the .js
	// controller. ok false is a 404.
	ConfigurationPage(name string) (body []byte, contentType string, ok bool)
}

// SetNative installs the bridge after construction, so cmd/tinyfin can build
// the two servers that depend on each other (the native side needs the
// policy source implemented by *Server).
func (s *Server) SetNative(b NativeBridge) {
	s.nativeMu.Lock()
	s.native = b
	s.nativeMu.Unlock()
}

func (s *Server) nativeBridge() NativeBridge {
	s.nativeMu.RLock()
	defer s.nativeMu.RUnlock()
	return s.native
}
