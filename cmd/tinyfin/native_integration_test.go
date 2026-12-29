package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/rafaelvieiras/tinyfin/internal/api"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

type integrationEnv struct {
	t            *testing.T
	store        *sqlite.Store
	ts           *httptest.Server
	webDir       string
	app          *app
	adminSession string
	plainSession string
}

func newIntegrationEnv(t *testing.T, nativeUI bool) *integrationEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	webDir := filepath.Join(dir, "web")
	if err := os.MkdirAll(webDir, 0o755); err != nil {
		t.Fatalf("MkdirAll web: %v", err)
	}
	indexHTML := "<!doctype html>\n<html><head><title>Jellyfin</title></head><body><div id=\"root\">client</div></body></html>\n"
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte(indexHTML), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "app.js"), []byte("console.log('app');\n"), 0o644); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	env := &integrationEnv{t: t, store: store, webDir: webDir}
	env.seedUser("admin", "adminpw", true, "")
	env.seedUser("plain", "plainpw", false, `{"IsHidden":false}`)

	application := buildApp(store, api.Config{
		ServerName: "Integration", DataDir: dir, WebDir: webDir,
	}, webDir, nativeUI)
	env.app = application
	env.ts = httptest.NewServer(application.handler)
	t.Cleanup(func() {
		application.native.FlushUsage(context.Background())
		env.ts.Close()
	})
	env.adminSession = env.login("admin", "adminpw", "dev-admin")
	env.plainSession = env.login("plain", "plainpw", "dev-plain")
	return env
}

func (e *integrationEnv) seedUser(name, password string, admin bool, policy string) {
	e.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		e.t.Fatalf("bcrypt: %v", err)
	}
	if _, err := e.store.CreateUser(context.Background(), storage.User{
		Name: name, PasswordHash: string(hash), IsAdministrator: admin, Policy: policy,
	}); err != nil {
		e.t.Fatalf("CreateUser %s: %v", name, err)
	}
}

func (e *integrationEnv) login(name, password, device string) string {
	e.t.Helper()
	body, _ := json.Marshal(map[string]string{"Username": name, "Pw": password})
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/Users/AuthenticateByName", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", `MediaBrowser Client="Integration", Device="Test", DeviceId="`+device+`", Version="1"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("login: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		e.t.Fatalf("login %s: %d %s", name, resp.StatusCode, raw)
	}
	var out struct{ AccessToken string }
	if err := json.Unmarshal(raw, &out); err != nil || out.AccessToken == "" {
		e.t.Fatalf("login decode: %v %s", err, raw)
	}
	return out.AccessToken
}

func (e *integrationEnv) request(method, path, authHeader string, body any) (int, http.Header, []byte) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			rdr = strings.NewReader(v)
		default:
			b, _ := json.Marshal(v)
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rdr)
	if err != nil {
		e.t.Fatalf("NewRequest: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func sessionAuth(token string) string {
	return `MediaBrowser Client="Test", Device="Test", DeviceId="d-int", Version="1", Token="` + token + `"`
}

// TestNativeSurfaceEndToEnd drives the real wired handler
// (cmd/tinyfin.buildApp): login, the served web client with the shell
// injection, the configuration page routes, a key's whole lifecycle over
// /v1, its use on the Jellyfin-compatible routes (allow and deny), the usage
// trail, and the -native-ui=false fallback.
func TestNativeSurfaceEndToEnd(t *testing.T) {
	e := newIntegrationEnv(t, true)
	adminAuth := sessionAuth(e.adminSession)

	// --- web client + native dashboard surface ---
	status, _, raw := e.request(http.MethodGet, "/web/", "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), shellScriptTag) {
		t.Fatalf("GET /web/ = %d, missing shell tag: %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/index.html", "", nil)
	if status != http.StatusOK || strings.Count(string(raw), shellScriptTag) != 1 {
		t.Fatalf("GET /web/index.html = %d, shell tag count wrong: %s", status, raw)
	}
	status, hdr, raw := e.request(http.MethodGet, "/web/tinyfin/shell.js", "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "Tinyfin") || !strings.HasPrefix(hdr.Get("Content-Type"), "text/javascript") {
		t.Fatalf("GET /web/tinyfin/shell.js = %d %q", status, hdr.Get("Content-Type"))
	}
	status, _, raw = e.request(http.MethodGet, "/web/app.js", "", nil)
	if status != http.StatusOK || string(raw) != "console.log('app');\n" {
		t.Fatalf("static app.js changed: %d %q", status, raw)
	}

	// Configuration pages: the stock drawer query returns nothing (no
	// duplicate under Plugins); the unfiltered list carries the page; the
	// page fragment and its controller module come from the same route.
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPages?enableInMainMenu=true", adminAuth, nil)
	if status != http.StatusOK || strings.TrimSpace(string(raw)) != "[]" {
		t.Fatalf("GET /web/ConfigurationPages?enableInMainMenu=true = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPages", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"Name":"tinyfin-keys"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-plugins"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-analytics"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-playback"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-content"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-storage"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-transcoding"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-performance"`) ||
		strings.Count(string(raw), `"EnableInMainMenu":false`) != 8 {
		t.Fatalf("GET /web/ConfigurationPages = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-keys", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-keys.js"`) {
		t.Fatalf("GET /web/ConfigurationPage fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-plugins", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-plugins.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage plugins fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-analytics", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-analytics.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage analytics fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-playback", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-playback.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage playback fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-content", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-content.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage content fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-storage", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-storage.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage storage fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-transcoding", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-transcoding.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage transcoding fragment = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-performance", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `data-controller="__plugin/tinyfin-performance.js"`) ||
		!strings.Contains(string(raw), `class="page"`) {
		t.Fatalf("GET /web/ConfigurationPage performance fragment = %d %s", status, raw)
	}
	// The controller module is fetched by the browser's plain module loader
	// (no Authorization header), so this route is anonymous like the reference.
	for _, tc := range []struct{ name, needle string }{
		{"tinyfin-keys.js", "export default function TinyfinKeysPage"},
		{"tinyfin-plugins.js", "export default function TinyfinPluginsPage"},
		{"tinyfin-analytics.js", "export default function TinyfinAnalyticsPage"},
		{"tinyfin-playback.js", "export default function TinyfinPlaybackPage"},
		{"tinyfin-content.js", "export default function TinyfinContentPage"},
		{"tinyfin-storage.js", "export default function TinyfinStoragePage"},
		{"tinyfin-transcoding.js", "export default function TinyfinTranscodingPage"},
		{"tinyfin-performance.js", "export default function TinyfinPerformancePage"},
	} {
		status, hdr, raw = e.request(http.MethodGet, "/web/ConfigurationPage?name="+tc.name, "", nil)
		if status != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/javascript") ||
			!strings.Contains(string(raw), tc.needle) {
			t.Fatalf("GET /web/ConfigurationPage %s = %d %q len=%d", tc.name, status, hdr.Get("Content-Type"), len(raw))
		}
	}
	status, _, _ = e.request(http.MethodGet, "/web/ConfigurationPage?name=nope", adminAuth, nil)
	if status != http.StatusNotFound {
		t.Fatalf("unknown configuration page status = %d", status)
	}

	// --- /v1 with the web session credential ---
	status, _, raw = e.request(http.MethodGet, "/v1/meta", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"api_version":"v1"`) {
		t.Fatalf("GET /v1/meta session = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/me", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"credential":"user"`) {
		t.Fatalf("GET /v1/me session = %d %s", status, raw)
	}

	// Plugin registry: the default test server has no metadata key, so the
	// built-in TMDB entry is listed as disabled; admin session sees it and a
	// non-admin session gets the scope denial.
	status, _, raw = e.request(http.MethodGet, "/v1/plugins", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"id":"tmdb"`) ||
		!strings.Contains(string(raw), `"mode":"disabled"`) || !strings.Contains(string(raw), `"status":"disabled"`) {
		t.Fatalf("GET /v1/plugins = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/plugins/tmdb", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"display_name":"TMDB"`) {
		t.Fatalf("GET /v1/plugins/tmdb = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodPost, "/v1/plugins/tmdb/restart", adminAuth, nil)
	if status != http.StatusConflict || !strings.Contains(string(raw), `"code":"conflict"`) {
		t.Fatalf("POST /v1/plugins/tmdb/restart disabled = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/plugins", sessionAuth(e.plainSession), nil)
	if status != http.StatusForbidden || !strings.Contains(string(raw), `"code":"scope_not_grantable"`) {
		t.Fatalf("GET /v1/plugins non-admin = %d %s", status, raw)
	}

	// Create a scoped key; the secret is returned once.
	status, _, raw = e.request(http.MethodPost, "/v1/keys", adminAuth, map[string]any{
		"name": "integration", "scopes": []string{scopes.CatalogRead},
	})
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/keys = %d %s", status, raw)
	}
	var created struct {
		ID          string   `json:"id"`
		Token       string   `json:"token"`
		TokenPrefix string   `json:"token_prefix"`
		Scopes      []string `json:"scopes"`
		Status      string   `json:"status"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if !strings.HasPrefix(created.Token, "tfk_") || created.TokenPrefix != created.Token[:12] || created.ID == "" {
		t.Fatalf("created = %+v", created)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/keys", adminAuth, nil)
	if status != http.StatusOK || strings.Contains(string(raw), created.Token) {
		t.Fatalf("GET /v1/keys leaked or failed: %d", status)
	}

	// The key works on /v1 and on the compatibility routes as its owner.
	keyAuth := "Bearer " + created.Token
	status, _, raw = e.request(http.MethodGet, "/v1/me", keyAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"credential":"key"`) || !strings.Contains(string(raw), scopes.CatalogRead) {
		t.Fatalf("GET /v1/me key = %d %s", status, raw)
	}
	status, _, _ = e.request(http.MethodGet, "/UserViews", sessionAuth(created.Token), nil)
	if status != http.StatusOK {
		t.Fatalf("GET /UserViews with native key = %d", status)
	}
	// Also accepted through the compatibility ?ApiKey= media channel.
	status, _, _ = e.request(http.MethodGet, "/UserViews?ApiKey="+created.Token, "", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /UserViews?ApiKey= native key = %d", status)
	}
	// A write route without catalog:write: compatibility empty-body 403.
	status, _, raw = e.request(http.MethodPost, "/Library/Refresh", sessionAuth(created.Token), nil)
	if status != http.StatusForbidden || len(raw) != 0 {
		t.Fatalf("POST /Library/Refresh with read-only key = %d %q", status, raw)
	}
	// /Auth/Keys is closed to native keys, empty-body 403.
	status, _, raw = e.request(http.MethodGet, "/Auth/Keys", sessionAuth(created.Token), nil)
	if status != http.StatusForbidden || len(raw) != 0 {
		t.Fatalf("GET /Auth/Keys with native key = %d %q", status, raw)
	}
	// The legacy /Auth/Keys surface is unchanged for a session credential.
	status, _, raw = e.request(http.MethodGet, "/Auth/Keys", adminAuth, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"Items"`) {
		t.Fatalf("GET /Auth/Keys with session = %d %s", status, raw)
	}

	// Usage trail: the two denials and the /v1 mutation are recorded.
	status, _, raw = e.request(http.MethodGet, "/v1/keys/"+created.ID+"/usage", adminAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("GET usage = %d %s", status, raw)
	}
	var usage struct {
		UseCount int64 `json:"use_count"`
		Entries  []struct {
			Method string `json:"method"`
			Path   string `json:"path"`
			Status int    `json:"status"`
			Reason string `json:"reason"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(raw, &usage)
	if usage.UseCount == 0 {
		t.Fatalf("usage counters not updated: %s", raw)
	}
	foundRefreshDeny, foundKeysDeny := false, false
	for _, entry := range usage.Entries {
		if entry.Path == "/Library/Refresh" && entry.Status == 403 && strings.Contains(entry.Reason, "missing_scope:") {
			foundRefreshDeny = true
		}
		if entry.Path == "/Auth/Keys" && entry.Status == 403 && entry.Reason == "route_denied" {
			foundKeysDeny = true
		}
	}
	if !foundRefreshDeny || !foundKeysDeny {
		t.Fatalf("usage trail missing denials: %s", raw)
	}

	// A legacy /Auth/Keys key is refused on /v1 with a body naming the
	// alternative; the same legacy key still works on the compatibility
	// surface.
	legacy, err := e.store.CreateAPIKey(context.Background(), "legacy")
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/meta", sessionAuth(legacy.Token), nil)
	if status != http.StatusUnauthorized || !strings.Contains(string(raw), `"code":"legacy_key_not_accepted"`) || !strings.Contains(string(raw), "POST /v1/keys") {
		t.Fatalf("legacy key on /v1 = %d %s", status, raw)
	}
	status, _, _ = e.request(http.MethodGet, "/UserViews", sessionAuth(legacy.Token), nil)
	if status != http.StatusOK {
		t.Fatalf("legacy key on compatibility route = %d", status)
	}

	// Escalation: a non-administrator cannot mint an admin-only scope; a key
	// cannot be widened by PATCH; a rotation kills the old secret; a revoke
	// kills the new one.
	plainAuth := sessionAuth(e.plainSession)
	status, _, raw = e.request(http.MethodPost, "/v1/keys", plainAuth, map[string]any{
		"name": "wide", "scopes": []string{scopes.UsersRead},
	})
	if status != http.StatusForbidden || !strings.Contains(string(raw), scopes.UsersRead) {
		t.Fatalf("non-admin admin-only scope = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/meta", plainAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("non-admin meta = %d %s", status, raw)
	}
	var plainMeta struct {
		Grantable []string `json:"grantable"`
	}
	if err := json.Unmarshal(raw, &plainMeta); err != nil {
		t.Fatalf("decode plain meta: %v", err)
	}
	for _, granted := range plainMeta.Grantable {
		if granted == scopes.UsersRead || granted == scopes.SystemRead {
			t.Fatalf("non-admin meta grantable includes %q: %v", granted, plainMeta.Grantable)
		}
	}
	status, _, raw = e.request(http.MethodPost, "/v1/keys", plainAuth, map[string]any{
		"name": "plain-key", "scopes": []string{scopes.CatalogRead, scopes.StateWrite},
	})
	if status != http.StatusCreated {
		t.Fatalf("plain create = %d %s", status, raw)
	}
	var plainKey struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &plainKey)
	status, _, raw = e.request(http.MethodPatch, "/v1/keys/"+plainKey.ID, plainAuth, map[string]any{
		"scopes": []string{scopes.CatalogRead},
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH narrow = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodPatch, "/v1/keys/"+plainKey.ID, plainAuth, map[string]any{
		"scopes": []string{scopes.StateWrite},
	})
	if status != http.StatusForbidden {
		t.Fatalf("PATCH widen = %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodPost, "/v1/keys/"+plainKey.ID+"/rotate", plainAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("rotate = %d %s", status, raw)
	}
	var rotated struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &rotated)
	if rotated.Token == "" || rotated.Token == plainKey.Token {
		t.Fatalf("rotated token = %q", rotated.Token)
	}
	if status, _, _ := e.request(http.MethodGet, "/v1/me", "Bearer "+plainKey.Token, nil); status != http.StatusUnauthorized {
		t.Fatalf("old secret after rotate = %d", status)
	}
	if status, _, _ := e.request(http.MethodGet, "/UserViews", sessionAuth(rotated.Token), nil); status != http.StatusOK {
		t.Fatalf("rotated key on compatibility route = %d", status)
	}
	status, _, _ = e.request(http.MethodDelete, "/v1/keys/"+plainKey.ID, plainAuth, nil)
	if status != http.StatusNoContent {
		t.Fatalf("revoke = %d", status)
	}
	if status, _, _ := e.request(http.MethodGet, "/UserViews", sessionAuth(rotated.Token), nil); status != http.StatusUnauthorized {
		t.Fatalf("revoked key on compatibility route = %d", status)
	}

	// Exact, case-sensitive native prefixes: an uppercase /V1 path falls to
	// the compatibility surface and is not the native API.
	status, _, raw = e.request(http.MethodGet, "/V1/meta", adminAuth, nil)
	if status == http.StatusOK && strings.Contains(string(raw), `"api_version"`) {
		t.Fatalf("uppercase /V1 reached the native API: %d %s", status, raw)
	}
}

// TestNativeSurfaceDisabledLeavesWebClientUnchanged covers -native-ui=false:
// the served index.html is byte-for-byte the file on disk, the shell route is
// 404 and the page is listed under Plugins (EnableInMainMenu true).
func TestNativeSurfaceDisabledLeavesWebClientUnchanged(t *testing.T) {
	e := newIntegrationEnv(t, false)
	adminAuth := sessionAuth(e.adminSession)
	want, err := os.ReadFile(filepath.Join(e.webDir, "index.html"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	status, _, raw := e.request(http.MethodGet, "/web/", "", nil)
	if status != http.StatusOK || !bytes.Equal(raw, want) {
		t.Fatalf("GET /web/ changed with -native-ui=false:\n got %q\nwant %q", raw, want)
	}
	status, _, raw = e.request(http.MethodGet, "/web/index.html", "", nil)
	if status != http.StatusOK || !bytes.Equal(raw, want) {
		t.Fatalf("GET /web/index.html changed with -native-ui=false")
	}
	status, _, _ = e.request(http.MethodGet, "/web/tinyfin/shell.js", "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("shell route with -native-ui=false = %d, want 404", status)
	}
	status, _, raw = e.request(http.MethodGet, "/web/ConfigurationPages?enableInMainMenu=true", adminAuth, nil)
	if status != http.StatusOK || strings.Count(string(raw), `"EnableInMainMenu":true`) != 8 ||
		!strings.Contains(string(raw), `"Name":"tinyfin-plugins"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-analytics"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-playback"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-content"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-storage"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-transcoding"`) ||
		!strings.Contains(string(raw), `"Name":"tinyfin-performance"`) {
		t.Fatalf("fallback ConfigurationPages = %d %s", status, raw)
	}
	for _, name := range []string{"tinyfin-keys.js", "tinyfin-plugins.js", "tinyfin-analytics.js", "tinyfin-playback.js", "tinyfin-content.js", "tinyfin-storage.js", "tinyfin-transcoding.js", "tinyfin-performance.js"} {
		status, _, _ = e.request(http.MethodGet, "/web/ConfigurationPage?name="+name, adminAuth, nil)
		if status != http.StatusOK {
			t.Fatalf("%s should stay reachable with -native-ui=false: %d", name, status)
		}
	}
}

// TestNativeAnalyticsAndTranscodeReadRoutesWired drives the read-only admin
// analytics/transcode routes over the real cmd/tinyfin wiring: the admin
// session sees the recorder and the actual scheduler snapshot, a non-admin
// session is refused, and a native key with only system:read can read them.
func TestNativeAnalyticsAndTranscodeReadRoutesWired(t *testing.T) {
	e := newIntegrationEnv(t, true)
	adminAuth := sessionAuth(e.adminSession)
	plainAuth := sessionAuth(e.plainSession)

	routes := []string{
		"/v1/analytics/summary", "/v1/analytics/overview", "/v1/analytics/content", "/v1/analytics/content-insights",
		"/v1/analytics/storage", "/v1/analytics/stale",
		"/v1/analytics/events", "/v1/analytics/history",
		"/v1/analytics/histograms/transcode.job.wait_ms",
		"/v1/analytics/histograms/transcode.job.run_ms",
		"/v1/transcode/workers", "/v1/transcode/jobs",
	}
	for _, path := range routes {
		if status, _, raw := e.request(http.MethodGet, path, "", nil); status != http.StatusUnauthorized {
			t.Errorf("anonymous %s = %d %s", path, status, raw)
		}
		if status, _, raw := e.request(http.MethodGet, path, plainAuth, nil); status != http.StatusForbidden {
			t.Errorf("non-admin %s = %d %s", path, status, raw)
		}
	}

	status, _, raw := e.request(http.MethodGet, "/v1/analytics/summary", adminAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("summary: %d %s", status, raw)
	}
	if !strings.Contains(string(raw), `"ring"`) || !strings.Contains(string(raw), `"recent_events"`) {
		t.Fatalf("summary missing ring/recent_events: %s", raw)
	}

	status, _, raw = e.request(http.MethodGet, "/v1/transcode/workers", adminAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("workers: %d %s", status, raw)
	}
	var workers struct {
		Workers []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Capacity struct {
				CPU int `json:"cpu"`
			} `json:"capacity"`
		} `json:"workers"`
	}
	if err := json.Unmarshal(raw, &workers); err != nil {
		t.Fatalf("decode workers: %v %s", err, raw)
	}
	if len(workers.Workers) == 0 || workers.Workers[0].ID != "local" || workers.Workers[0].Kind != "local" || workers.Workers[0].Capacity.CPU < 1 {
		t.Fatalf("wired workers = %+v", workers)
	}

	status, _, raw = e.request(http.MethodGet, "/v1/transcode/jobs", adminAuth, nil)
	if status != http.StatusOK {
		t.Fatalf("jobs: %d %s", status, raw)
	}
	if !strings.Contains(string(raw), `"jobs":[]`) || !strings.Contains(string(raw), `"summary"`) {
		t.Fatalf("jobs shape = %s", raw)
	}
	for _, check := range []struct{ path, needle string }{
		{"/v1/analytics/overview", `"activity":[{"period"`},
		{"/v1/analytics/content", `"distributions"`},
		{"/v1/analytics/content-insights", `"snapshot_window"`},
		{"/v1/analytics/storage", `"libraries":[]`},
		{"/v1/analytics/stale", `"items":[]`},
	} {
		status, _, raw = e.request(http.MethodGet, check.path, adminAuth, nil)
		if status != http.StatusOK || !strings.Contains(string(raw), check.needle) {
			t.Fatalf("%s = %d %s", check.path, status, raw)
		}
	}

	// A native key holding only system:read reads the analytics surface;
	// the recorder counter proves the read was served through the handler.
	status, _, raw = e.request(http.MethodPost, "/v1/keys", adminAuth, map[string]any{
		"name": "analytics", "scopes": []string{scopes.SystemRead},
	})
	if status != http.StatusCreated {
		t.Fatalf("create analytics key: %d %s", status, raw)
	}
	var created struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(raw, &created)
	if created.Token == "" {
		t.Fatalf("created key has no token: %s", raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/analytics/summary", "Bearer "+created.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("key summary: %d %s", status, raw)
	}
	var summary struct {
		Counters map[string]int64 `json:"counters"`
	}
	_ = json.Unmarshal(raw, &summary)
	if summary.Counters["analytics.api.requests"] < 1 {
		t.Fatalf("analytics.api.requests not recorded: %s", raw)
	}
	if strings.Contains(string(raw), created.Token) || strings.Contains(string(raw), "tfk_") {
		t.Fatalf("summary leaked the key secret: %s", raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/analytics/events?limit=5", "Bearer "+created.Token, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"events":[]`) {
		t.Fatalf("key events: %d %s", status, raw)
	}
	status, _, raw = e.request(http.MethodGet, "/v1/analytics/history?limit=5", "Bearer "+created.Token, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"events":[]`) {
		t.Fatalf("key history: %d %s", status, raw)
	}
	for _, path := range []string{"/v1/analytics/overview", "/v1/analytics/content", "/v1/analytics/content-insights", "/v1/analytics/storage", "/v1/analytics/stale"} {
		status, _, raw = e.request(http.MethodGet, path, "Bearer "+created.Token, nil)
		if status != http.StatusOK {
			t.Fatalf("key %s: %d %s", path, status, raw)
		}
	}
}
