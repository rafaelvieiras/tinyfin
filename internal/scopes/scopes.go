// Package scopes is the single catalogue of native API scopes
// (docs/17-native-api.md). Both internal/native (which grants and checks
// them) and internal/api (which maps its compatibility routes onto them and
// computes what a user can grant) read this list, so the names cannot drift.
package scopes

import "strings"

const (
	CatalogRead     = "catalog:read"
	CatalogWrite    = "catalog:write"
	PlaybackRead    = "playback:read"
	StateWrite      = "state:write"
	SessionsRead    = "sessions:read"
	SessionsControl = "sessions:control"
	UsersRead       = "users:read"
	UsersWrite      = "users:write"
	SystemRead      = "system:read"
	SystemWrite     = "system:write"
	KeysRead        = "keys:read"
	KeysWrite       = "keys:write"
)

// Scope describes one scope in the catalogue (GET /v1/meta).
type Scope struct {
	Name        string `json:"name"`
	Group       string `json:"group"`
	Action      string `json:"action"`
	Description string `json:"description"`
	AdminOnly   bool   `json:"admin_only"`
}

// catalogue is the fixed list, in display order.
var catalogue = []Scope{
	{CatalogRead, "catalog", "read", "Read libraries, items, search, images and subtitles.", false},
	{CatalogWrite, "catalog", "write", "Scan or refresh libraries and edit metadata, artwork, subtitles or items.", false},
	{PlaybackRead, "playback", "read", "Negotiate playback, stream media, chapters, trickplay and lyrics.", false},
	{StateWrite, "state", "write", "Change the owner's played, favorite and rating state, playlists, collections and preferences.", false},
	{SessionsRead, "sessions", "read", "List sessions, devices and SyncPlay groups; open the realtime socket.", false},
	{SessionsControl, "sessions", "control", "Send session commands and control other sessions and devices.", false},
	{UsersRead, "users", "read", "List and read user accounts.", true},
	{UsersWrite, "users", "write", "Create, modify or delete user accounts, policies and passwords.", true},
	{SystemRead, "system", "read", "Read server configuration, tasks, logs, activity, plugins list and backups.", true},
	{SystemWrite, "system", "write", "Change server configuration, task control and backup operations.", true},
	{KeysRead, "keys", "read", "List and inspect native API keys and their usage trail.", false},
	{KeysWrite, "keys", "write", "Create, rename, narrow, rotate and revoke native API keys.", false},
}

// Catalogue returns a copy of the fixed scope list.
func Catalogue() []Scope {
	out := make([]Scope, len(catalogue))
	copy(out, catalogue)
	return out
}

// All returns every scope name in catalogue order.
func All() []string {
	out := make([]string, len(catalogue))
	for i, s := range catalogue {
		out[i] = s.Name
	}
	return out
}

// Valid reports whether name is a known scope.
func Valid(name string) bool {
	for _, s := range catalogue {
		if s.Name == name {
			return true
		}
	}
	return false
}

// Contains reports whether list holds name.
func Contains(list []string, name string) bool {
	for _, s := range list {
		if s == name {
			return true
		}
	}
	return false
}

// Normalize removes duplicates and orders the list by the catalogue, keeping
// unknown names out (callers validate unknown names before calling).
func Normalize(list []string) []string {
	seen := map[string]bool{}
	for _, s := range list {
		seen[s] = true
	}
	out := make([]string, 0, len(seen))
	for _, s := range catalogue {
		if seen[s.Name] {
			out = append(out, s.Name)
		}
	}
	return out
}

// Intersect returns the scopes present in every list given, in catalogue
// order. No lists means the empty set (used for dead/unknown principals);
// use FromAll for the unrestricted ceiling.
func Intersect(lists ...[]string) []string {
	if len(lists) == 0 {
		return []string{}
	}
	base := map[string]bool{}
	for _, s := range lists[0] {
		base[s] = true
	}
	for _, list := range lists[1:] {
		next := map[string]bool{}
		for _, s := range list {
			if base[s] {
				next[s] = true
			}
		}
		base = next
	}
	flat := make([]string, 0, len(base))
	for s := range base {
		flat = append(flat, s)
	}
	return Normalize(flat)
}

// Subset reports whether every member of child is in parent.
func Subset(child, parent []string) bool {
	for _, s := range child {
		if !Contains(parent, s) {
			return false
		}
	}
	return true
}

// FirstMissing returns the first member of child not in parent, or "" when
// child is a subset. Catalogue order makes the answer deterministic for an
// error message.
func FirstMissing(child, parent []string) string {
	for _, s := range Normalize(child) {
		if !Contains(parent, s) {
			return s
		}
	}
	for _, s := range child {
		if !Contains(parent, s) {
			return s
		}
	}
	return ""
}

// EqualFoldName is a small helper for case-insensitive comparisons of scope
// names where a client may send "CATALOG:READ" (unknown names are refused,
// so this only exists for tests and docs checks).
func EqualFoldName(a, b string) bool { return strings.EqualFold(a, b) }
