package native

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// principal is the authenticated caller of a /v1 request.
type principal struct {
	Kind   string // "user" or "key"
	User   storage.User
	Key    *storage.NativeKey
	Scopes []string
}

// authenticate resolves the request credential per docs/17-native-api.md.
// Only two channels are accepted: Authorization: Bearer tfk_... and
// Authorization: MediaBrowser ... Token=<session token>. Everything else is
// refused, including a legacy /Auth/Keys key and every query/header
// credential channel.
func (s *Server) authenticate(r *http.Request) (*principal, *problem) {
	if r.URL.Query().Has("ApiKey") || r.URL.Query().Has("api_key") {
		return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
			"credentials are not accepted in the URL; use Authorization")
	}
	for _, h := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "X-Emby-Authorization"} {
		if r.Header.Get(h) != "" {
			return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
				"the "+h+" header is not accepted on /v1")
		}
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if authz == "" {
		return nil, newProblem(http.StatusUnauthorized, CodeAuthenticationRequired, "authentication is required")
	}
	ip, ua := RemoteIP(r), r.UserAgent()
	if scheme, rest, ok := splitScheme(authz); ok {
		switch strings.ToLower(scheme) {
		case "bearer":
			token := strings.TrimSpace(rest)
			if !isNativeToken(token) {
				return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
					"Bearer credentials on /v1 must be native keys (tfk_...)")
			}
			return s.authenticateNativeKey(r.Context(), token, ip, ua)
		case "mediabrowser":
			token := parseMediaBrowserToken(rest)
			if token == "" {
				return nil, newProblem(http.StatusUnauthorized, CodeAuthenticationRequired, "no token in the Authorization header")
			}
			return s.authenticateSession(r.Context(), token)
		default:
			return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
				"only Bearer native keys and MediaBrowser session tokens are accepted on /v1")
		}
	}
	return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
		"the Authorization header is not a recognized credential")
}

// splitScheme splits "Scheme rest" case-insensitively.
func splitScheme(header string) (scheme, rest string, ok bool) {
	i := strings.IndexAny(header, " \t")
	if i < 0 {
		return "", "", false
	}
	return header[:i], strings.TrimSpace(header[i+1:]), true
}

// parseMediaBrowserToken extracts Token="..." from a MediaBrowser
// Authorization header, decoding percent-escapes like the compatibility
// layer does.
func parseMediaBrowserToken(fields string) string {
	var token string
	for _, part := range splitAuthPairs(fields) {
		key, val, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), `"`)
		if decoded, err := url.QueryUnescape(val); err == nil {
			val = decoded
		}
		if strings.TrimSpace(key) == "Token" {
			token = val
		}
	}
	return token
}

// splitAuthPairs splits a MediaBrowser header on commas outside quotes.
func splitAuthPairs(s string) []string {
	var parts []string
	start := 0
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case ',':
			if !inQuotes {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	return append(parts, s[start:])
}

// authenticateSession accepts a web-client session token (auth_tokens). A
// legacy /Auth/Keys key is refused with legacy_key_not_accepted.
func (s *Server) authenticateSession(ctx context.Context, token string) (*principal, *problem) {
	if at, err := s.store.LookupToken(ctx, token); err == nil {
		u, uerr := s.store.GetUser(ctx, at.UserID)
		if uerr != nil || u.IsDisabled {
			return nil, newProblem(http.StatusUnauthorized, CodeOwnerDisabled, "the account is disabled")
		}
		grantable, gerr := s.grantable(ctx, u.ID)
		if gerr != nil {
			return nil, newProblem(http.StatusInternalServerError, CodeInternalError, "reading the account's scopes failed")
		}
		return &principal{Kind: "user", User: u, Scopes: grantable}, nil
	}
	if _, kerr := s.store.LookupAPIKey(ctx, token); kerr == nil {
		return nil, newProblem(http.StatusUnauthorized, CodeLegacyKeyNotAccepted,
			"legacy Jellyfin API keys are not accepted on /v1; create a scoped key with POST /v1/keys")
	}
	if isNativeToken(token) {
		return nil, newProblem(http.StatusUnauthorized, CodeCredentialNotAccepted,
			"native keys use Authorization: Bearer, not a MediaBrowser Token")
	}
	return nil, newProblem(http.StatusUnauthorized, CodeAuthenticationRequired, "unknown session token")
}

func (s *Server) grantable(ctx context.Context, userID storage.UserID) ([]string, error) {
	if s.policy == nil {
		return []string{}, nil
	}
	list, err := s.policy.GrantableScopes(ctx, userID)
	if err != nil {
		return nil, err
	}
	return scopes.Normalize(list), nil
}

// resolveNativeKey validates a native key token and computes its live
// effective scopes: stored scopes intersected with every ancestor's stored
// scopes and the owner's current grantable set. Revocation/expiry of the
// key or any ancestor and a disabled owner kill it.
func (s *Server) resolveNativeKey(ctx context.Context, token string) (storage.NativeKey, storage.User, []string, *problem) {
	now := s.now()
	key, err := s.store.LookupNativeKeyByHash(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.NativeKey{}, storage.User{}, nil,
				newProblem(http.StatusUnauthorized, CodeAuthenticationRequired, "unknown native key")
		}
		return storage.NativeKey{}, storage.User{}, nil,
			newProblem(http.StatusInternalServerError, CodeInternalError, "looking up the key failed")
	}

	chain := []storage.NativeKey{key}
	seen := map[storage.NativeKeyID]bool{key.ID: true}
	cur := key
	for cur.ParentKeyID != "" {
		if seen[cur.ParentKeyID] {
			return storage.NativeKey{}, storage.User{}, nil,
				newProblem(http.StatusUnauthorized, CodeKeyRevoked, "the key's parent chain is invalid")
		}
		parent, perr := s.store.GetNativeKey(ctx, cur.ParentKeyID)
		if perr != nil {
			if errors.Is(perr, storage.ErrNotFound) {
				return storage.NativeKey{}, storage.User{}, nil,
					newProblem(http.StatusUnauthorized, CodeKeyRevoked, "an ancestor key is gone")
			}
			return storage.NativeKey{}, storage.User{}, nil,
				newProblem(http.StatusInternalServerError, CodeInternalError, "reading the key's parent failed")
		}
		seen[parent.ID] = true
		chain = append(chain, parent)
		cur = parent
	}

	for _, k := range chain {
		if k.RevokedAt != nil {
			return storage.NativeKey{}, storage.User{}, nil,
				newProblem(http.StatusUnauthorized, CodeKeyRevoked, "the key was revoked")
		}
	}
	for _, k := range chain {
		if !k.ExpiresAt.After(now) {
			return storage.NativeKey{}, storage.User{}, nil,
				newProblem(http.StatusUnauthorized, CodeKeyExpired, "the key expired")
		}
	}

	u, uerr := s.store.GetUser(ctx, key.OwnerUserID)
	if uerr != nil || u.IsDisabled {
		return storage.NativeKey{}, storage.User{}, nil,
			newProblem(http.StatusUnauthorized, CodeOwnerDisabled, "the key owner is disabled")
	}
	grantable, gerr := s.grantable(ctx, u.ID)
	if gerr != nil {
		return storage.NativeKey{}, storage.User{}, nil,
			newProblem(http.StatusInternalServerError, CodeInternalError, "reading the owner's scopes failed")
	}
	eff := scopes.Normalize(key.Scopes)
	for _, k := range chain {
		eff = scopes.Intersect(eff, scopes.Normalize(k.Scopes))
	}
	eff = scopes.Intersect(eff, grantable)
	return key, u, eff, nil
}

func (s *Server) authenticateNativeKey(ctx context.Context, token, ip, ua string) (*principal, *problem) {
	key, u, eff, perr := s.resolveNativeKey(ctx, token)
	if perr != nil {
		return nil, perr
	}
	s.usage.touch(ctx, key.ID, ip, ua)
	return &principal{Kind: "key", User: u, Key: &key, Scopes: eff}, nil
}

// ResolveNativeToken is the compatibility-surface resolver (api.NativeBridge).
// It returns ok=false for any token that is not a live native key; the
// compatibility layer then keeps its existing 401 behavior. A legacy
// /Auth/Keys token is never recognized here.
func (s *Server) ResolveNativeToken(ctx context.Context, token, ip, userAgent string) (string, storage.UserID, []string, bool) {
	if !isNativeToken(token) {
		return "", "", nil, false
	}
	key, u, eff, perr := s.resolveNativeKey(ctx, token)
	if perr != nil {
		return "", "", nil, false
	}
	s.usage.touch(ctx, key.ID, ip, userAgent)
	return string(key.ID), u.ID, eff, true
}

// nowUTC exists so tests and callers agree on UTC timestamps.
func (s *Server) nowUTC() time.Time { return s.now().UTC() }
