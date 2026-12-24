package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// withNativeScope is the single authorization hook for native credentials
// (docs/17-native-api.md). A request holding a Jellyfin credential passes
// untouched. A native key is checked against the compatibility route's scope
// rule: no rule, a denied route, or a missing scope answers the compatibility
// surface's empty-body 403 and records the denial in the key's usage trail.
// Non-GET requests made with a native key also record a usage row with their
// final status.
func (s *Server) withNativeScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ac, ok := AuthFromContext(r.Context())
		if !ok || ac == nil || !ac.Authenticated || !ac.IsNativeKey {
			next.ServeHTTP(w, r)
			return
		}
		path := normalizePathCase(r.URL.Path)
		rule, found := requiredNativeScope(r.Method, path)
		if !authorize(ac, rule, found) {
			reason := "route_denied"
			if !found {
				reason = "no_scope_rule"
			} else if !rule.Deny && rule.Scope != "" {
				reason = "missing_scope:" + rule.Scope
			}
			if b := s.nativeBridge(); b != nil {
				b.RecordNativeUsage(r.Context(), ac.NativeKeyID, r.Method, r.URL.Path, http.StatusForbidden, reason,
					remoteEndPoint(r), r.UserAgent())
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !isMutationMethod(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if b := s.nativeBridge(); b != nil {
			b.RecordNativeUsage(r.Context(), ac.NativeKeyID, r.Method, r.URL.Path, rec.status, "",
				remoteEndPoint(r), r.UserAgent())
		}
	})
}

func isMutationMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// GrantableScopes implements the native PolicySource interface
// (docs/17-native-api.md). The user-policy JSON schema lives in this package;
// internal/native asks for the answer through a consumer-side interface.
func (s *Server) GrantableScopes(ctx context.Context, userID storage.UserID) ([]string, error) {
	u, err := s.store.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.IsDisabled {
		return []string{}, nil
	}
	return grantableScopesForUser(u), nil
}

// grantableScopesForUser maps a user account and its policy onto the scope
// catalogue. Administrators can grant everything; everyone else gets the base
// scopes plus catalog:write when one of its three policy flags is set, and
// sessions:control when remote control is allowed.
func grantableScopesForUser(u storage.User) []string {
	if u.IsAdministrator {
		return scopes.All()
	}
	p := storedUserPolicy(u)
	out := []string{
		scopes.CatalogRead, scopes.PlaybackRead, scopes.StateWrite,
		scopes.SessionsRead, scopes.KeysRead, scopes.KeysWrite,
	}
	if p.EnableContentDeletion || p.EnableCollectionManagement || p.EnableSubtitleManagement {
		out = append(out, scopes.CatalogWrite)
	}
	if p.EnableRemoteControlOfOtherUsers {
		out = append(out, scopes.SessionsControl)
	}
	return scopes.Normalize(out)
}

// handleConfigurationPage is GET /web/ConfigurationPage?name= — the route
// the dashboard calls for a plugin configuration page's HTML fragment and,
// because the client resolves "__plugin/<name>.js" through the same route,
// for that page's ES module. The native bridge owns the content
// (docs/17-native-api.md); a missing name is 400, an unknown name is 404.
func (s *Server) handleConfigurationPage(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if strings.TrimSpace(name) == "" {
		writeValidationProblem(w, "name", "The name query parameter is required.")
		return
	}
	b := s.nativeBridge()
	if b == nil {
		http.NotFound(w, r)
		return
	}
	body, contentType, ok := b.ConfigurationPage(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
