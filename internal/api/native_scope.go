package api

import (
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
)

// nativeScopeRule is the scope a compatibility route requires of a native
// key. An empty Scope with Deny false means "no scope needed" (public routes
// and routes that only need a valid credential). Deny true means a native
// key is always refused there (/Auth/Keys, Live TV, channels).
type nativeScopeRule struct {
	Scope string
	Deny  bool
}

func ruleFor(scope string) nativeScopeRule { return nativeScopeRule{Scope: scope} }
func denyRule() nativeScopeRule            { return nativeScopeRule{Deny: true} }

var (
	ruleNone        = nativeScopeRule{}
	ruleCatalogRead = ruleFor(scopes.CatalogRead)
	ruleCatalogW    = ruleFor(scopes.CatalogWrite)
	rulePlayback    = ruleFor(scopes.PlaybackRead)
	ruleStateW      = ruleFor(scopes.StateWrite)
	ruleSessRead    = ruleFor(scopes.SessionsRead)
	ruleSessCtl     = ruleFor(scopes.SessionsControl)
	ruleUsersRead   = ruleFor(scopes.UsersRead)
	ruleUsersW      = ruleFor(scopes.UsersWrite)
	ruleSystemRead  = ruleFor(scopes.SystemRead)
	ruleSystemW     = ruleFor(scopes.SystemWrite)
	ruleDeny        = denyRule()
)

// nativeGroupDefaults maps "METHOD /FirstSegment" to the default scope for
// every registered route under that first segment. Explicit rules below
// override them. A route with neither is a lint failure and denies at
// runtime (fail-closed).
var nativeGroupDefaults = map[string]nativeScopeRule{
	"GET /Albums":               ruleCatalogRead,
	"GET /Artists":              ruleCatalogRead,
	"GET /Audio":                rulePlayback,
	"GET /Backup":               ruleSystemRead,
	"POST /Backup":              ruleSystemW,
	"GET /Branding":             ruleNone,
	"GET /Channels":             ruleDeny,
	"POST /ClientLog":           ruleStateW,
	"GET /Collections":          ruleCatalogRead,
	"POST /Collections":         ruleStateW,
	"DELETE /Collections":       ruleStateW,
	"GET /Devices":              ruleSessRead,
	"POST /Devices":             ruleSessCtl,
	"DELETE /Devices":           ruleSessCtl,
	"GET /DisplayPreferences":   ruleCatalogRead,
	"POST /DisplayPreferences":  ruleStateW,
	"GET /Environment":          ruleSystemRead,
	"POST /Environment":         ruleSystemRead,
	"GET /FallbackFont":         ruleNone,
	"GET /Genres":               ruleCatalogRead,
	"GET /GetUtcTime":           ruleNone,
	"GET /Items":                ruleCatalogRead,
	"POST /Items":               ruleCatalogW,
	"DELETE /Items":             ruleCatalogW,
	"PATCH /Items":              ruleCatalogW,
	"GET /Libraries":            ruleCatalogRead,
	"GET /Library":              ruleCatalogRead,
	"POST /Library":             ruleCatalogW,
	"DELETE /Library":           ruleCatalogW,
	"GET /LiveTv":               ruleDeny,
	"GET /Localization":         ruleNone,
	"GET /MediaSegments":        rulePlayback,
	"GET /Movies":               ruleCatalogRead,
	"GET /MusicGenres":          ruleCatalogRead,
	"GET /Packages":             ruleSystemRead,
	"GET /Persons":              ruleCatalogRead,
	"GET /Playback":             rulePlayback,
	"GET /Playlists":            ruleCatalogRead,
	"POST /Playlists":           ruleStateW,
	"DELETE /Playlists":         ruleStateW,
	"GET /Plugins":              ruleSystemRead,
	"POST /QuickConnect":        ruleNone,
	"GET /QuickConnect":         ruleNone,
	"GET /Providers":            ruleCatalogRead,
	"GET /Repositories":         ruleSystemRead,
	"GET /ScheduledTasks":       ruleSystemRead,
	"POST /ScheduledTasks":      ruleSystemW,
	"DELETE /ScheduledTasks":    ruleSystemW,
	"GET /Search":               ruleCatalogRead,
	"GET /Sessions":             ruleSessRead,
	"POST /Sessions":            ruleSessCtl,
	"DELETE /Sessions":          ruleSessCtl,
	"GET /Shows":                ruleCatalogRead,
	"GET /socket":               ruleSessRead,
	"GET /Songs":                ruleCatalogRead,
	"GET /Startup":              ruleNone,
	"POST /Startup":             ruleNone,
	"GET /Studios":              ruleCatalogRead,
	"GET /SyncPlay":             ruleSessRead,
	"GET /System":               ruleSystemRead,
	"POST /System":              ruleSystemW,
	"DELETE /System":            ruleSystemW,
	"GET /Trailers":             ruleCatalogRead,
	"GET /UserFavoriteItems":    ruleNone,
	"POST /UserFavoriteItems":   ruleStateW,
	"DELETE /UserFavoriteItems": ruleStateW,
	"GET /UserImage":            ruleNone,
	"HEAD /UserImage":           ruleNone,
	"POST /UserImage":           ruleUsersW,
	"DELETE /UserImage":         ruleUsersW,
	"GET /UserItems":            ruleCatalogRead,
	"POST /UserItems":           ruleStateW,
	"DELETE /UserItems":         ruleStateW,
	"GET /UserPlayedItems":      ruleNone,
	"POST /UserPlayedItems":     ruleStateW,
	"DELETE /UserPlayedItems":   ruleStateW,
	"GET /Users":                ruleUsersRead,
	"HEAD /Users":               ruleUsersRead,
	"POST /Users":               ruleUsersW,
	"DELETE /Users":             ruleUsersW,
	"GET /UserViews":            ruleCatalogRead,
	"GET /Videos":               rulePlayback,
	"POST /Videos":              ruleCatalogW,
	"DELETE /Videos":            ruleCatalogW,
	"GET /web":                  ruleSystemRead,
	"GET /Years":                ruleCatalogRead,
}

// nativeScopeRules holds the explicit per-route overrides, keyed by
// "METHOD /registered/pattern".
var nativeScopeRules = map[string]nativeScopeRule{
	// Anonymous and public routes: no scope needed.
	"GET /System/Info/Public":                  ruleNone,
	"GET /System/Info":                         ruleNone,
	"GET /System/Endpoint":                     ruleNone,
	"GET /System/Ping":                         ruleNone,
	"POST /System/Ping":                        ruleNone,
	"GET /Branding/Configuration":              ruleNone,
	"GET /Branding/Css":                        ruleNone,
	"GET /Branding/Css.css":                    ruleNone,
	"GET /Auth/Providers":                      ruleNone,
	"GET /Auth/PasswordResetProviders":         ruleNone,
	"GET /Startup/Configuration":               ruleNone,
	"POST /Startup/Configuration":              ruleNone,
	"GET /Startup/User":                        ruleNone,
	"GET /Startup/FirstUser":                   ruleNone,
	"POST /Startup/User":                       ruleNone,
	"POST /Startup/RemoteAccess":               ruleNone,
	"POST /Startup/Complete":                   ruleNone,
	"GET /QuickConnect/Enabled":                ruleNone,
	"POST /QuickConnect/Initiate":              ruleNone,
	"GET /QuickConnect/Connect":                ruleNone,
	"POST /QuickConnect/Authorize":             ruleNone,
	"POST /Users/AuthenticateByName":           ruleNone,
	"POST /Users/AuthenticateWithQuickConnect": ruleNone,
	"POST /Users/ForgotPassword":               ruleNone,
	"POST /Users/ForgotPassword/Pin":           ruleNone,
	"GET /Users/Public":                        ruleNone,
	"GET /Localization/Options":                ruleNone,
	"GET /Localization/ParentalRatings":        ruleNone,
	"GET /Localization/countries":              ruleNone,
	"GET /Localization/cultures":               ruleNone,

	// The legacy key routes print every secret in clear text: always denied
	// to a native key, whatever its scopes.
	"GET /Auth/Keys":          ruleDeny,
	"POST /Auth/Keys":         ruleDeny,
	"DELETE /Auth/Keys/{key}": ruleDeny,

	// Out of scope for v1: no scope, deny by default.
	"GET /LiveTv/Info":                 ruleDeny,
	"GET /LiveTv/Programs":             ruleDeny,
	"GET /LiveTv/Programs/Recommended": ruleDeny,
	"GET /Channels":                    ruleDeny,

	// Playback-negotiation and streaming routes.
	"GET /Items/{itemId}/PlaybackInfo":  rulePlayback,
	"POST /Items/{itemId}/PlaybackInfo": rulePlayback,
	"GET /Audio/{itemId}/Lyrics":        ruleCatalogRead,
	"DELETE /Videos/ActiveEncodings":    rulePlayback,

	// Playlists, collections and per-user state.
	"GET /Users/{userId}/Views":                              ruleCatalogRead,
	"GET /Users/{userId}/GroupingOptions":                    ruleCatalogRead,
	"GET /Users/{userId}/Items":                              ruleCatalogRead,
	"GET /Users/{userId}/Items/Latest":                       ruleCatalogRead,
	"GET /Users/{userId}/Items/{itemId}":                     ruleCatalogRead,
	"GET /Users/{userId}/Items/{itemId}/Intros":              ruleCatalogRead,
	"GET /Users/{userId}/Items/{itemId}/LocalTrailers":       ruleCatalogRead,
	"GET /Users/{userId}/Items/{itemId}/SpecialFeatures":     ruleCatalogRead,
	"GET /Users/{userId}/Items/{itemId}/UserData":            ruleCatalogRead,
	"POST /Users/{userId}/Items/{itemId}/UserData":           ruleStateW,
	"POST /Users/{userId}/Items/{itemId}/Rating":             ruleStateW,
	"DELETE /Users/{userId}/Items/{itemId}/Rating":           ruleStateW,
	"POST /Users/{userId}/FavoriteItems/{itemId}":            ruleStateW,
	"DELETE /Users/{userId}/FavoriteItems/{itemId}":          ruleStateW,
	"POST /Users/{userId}/PlayedItems/{itemId}":              ruleStateW,
	"DELETE /Users/{userId}/PlayedItems/{itemId}":            ruleStateW,
	"GET /Users/{userId}/Images/{imageType}":                 ruleNone,
	"HEAD /Users/{userId}/Images/{imageType}":                ruleNone,
	"GET /Users/{userId}/Images/{imageType}/{imageIndex}":    ruleNone,
	"HEAD /Users/{userId}/Images/{imageType}/{imageIndex}":   ruleNone,
	"POST /Users/{userId}/Images/{imageType}":                ruleUsersW,
	"POST /Users/{userId}/Images/{imageType}/{imageIndex}":   ruleUsersW,
	"DELETE /Users/{userId}/Images/{imageType}":              ruleUsersW,
	"DELETE /Users/{userId}/Images/{imageType}/{imageIndex}": ruleUsersW,

	// Own session reporting (state) versus controlling other sessions.
	"POST /Sessions/Capabilities":      ruleStateW,
	"POST /Sessions/Capabilities/Full": ruleStateW,
	"POST /Sessions/Logout":            ruleStateW,
	"POST /Sessions/Playing":           ruleStateW,
	"POST /Sessions/Playing/Ping":      ruleStateW,
	"POST /Sessions/Playing/Progress":  ruleStateW,
	"POST /Sessions/Playing/Stopped":   ruleStateW,

	// Wiring routes that serve the web dashboard.
	"GET /web/ConfigurationPages": ruleSystemRead,
	"GET /web/ConfigurationPage":  ruleSystemRead,
}

// firstSegment returns the route pattern's first path segment ("" when none).
func firstSegment(pattern string) string {
	p := strings.TrimPrefix(pattern, "/")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		p = p[:i]
	}
	return p
}

// scopeRuleForRoute returns the rule for a registered route pattern. It is
// used by the lint test; an explicit rule wins over a group default.
func scopeRuleForRoute(method, pattern string) (nativeScopeRule, bool) {
	if r, ok := nativeScopeRules[method+" "+pattern]; ok {
		return r, true
	}
	if r, ok := nativeGroupDefaults[method+" /"+firstSegment(pattern)]; ok {
		return r, true
	}
	return nativeScopeRule{}, false
}

// matchPattern reports whether path matches a registered pattern
// case-insensitively on literal segments.
func matchPattern(pattern, path string) (bool, int) {
	patSegs := strings.Split(pattern, "/")
	reqSegs := strings.Split(path, "/")
	if len(patSegs) != len(reqSegs) {
		return false, 0
	}
	wildcards := 0
	for i, p := range patSegs {
		if strings.HasPrefix(p, "{") {
			wildcards++
			if reqSegs[i] == "" {
				return false, 0
			}
			continue
		}
		if !strings.EqualFold(p, reqSegs[i]) {
			return false, 0
		}
	}
	return true, wildcards
}

// requiredNativeScope resolves the scope a request path needs. ok false
// means no rule matched and the caller must deny (fail-closed).
func requiredNativeScope(method, path string) (rule nativeScopeRule, ok bool) {
	// Match explicit rules with the most literal segments first (fewest
	// wildcards) so /Items/Latest wins over /Items/{itemId}.
	bestWildcards := -1
	var best nativeScopeRule
	for key, r := range nativeScopeRules {
		m, pattern, found := strings.Cut(key, " ")
		if !found || m != method {
			continue
		}
		if match, wild := matchPattern(pattern, path); match {
			if bestWildcards == -1 || wild < bestWildcards {
				bestWildcards = wild
				best = r
			}
		}
	}
	if bestWildcards >= 0 {
		return best, true
	}
	if p := strings.TrimPrefix(path, "/"); p != "" {
		first := p
		if i := strings.IndexByte(first, '/'); i >= 0 {
			first = first[:i]
		}
		// Group keys use the registered first segment's canonical casing;
		// find it case-insensitively (paths reaching this layer are
		// normalized, this keeps direct unit tests honest).
		for key, r := range nativeGroupDefaults {
			m, seg, found := strings.Cut(key, " /")
			if found && m == method && strings.EqualFold(seg, first) {
				return r, true
			}
		}
	}
	return nativeScopeRule{}, false
}

// authorize reports whether a credential may use a route with required
// scope rule. It is the single authorization hook for native credentials:
// non-native credentials always pass (their handlers enforce the
// compatibility rules), and a native key must hold the scope and not be on a
// denied route.
func authorize(ac *AuthContext, rule nativeScopeRule, ok bool) bool {
	if ac == nil || !ac.Authenticated || !ac.IsNativeKey {
		return true
	}
	if !ok || rule.Deny {
		return false
	}
	if rule.Scope == "" {
		return true
	}
	for _, s := range ac.NativeScopes {
		if s == rule.Scope {
			return true
		}
	}
	return false
}
