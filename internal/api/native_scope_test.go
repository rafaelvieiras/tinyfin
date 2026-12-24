package api

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// registeredCompatRoutes parses every non-test Go file in this package for
// s.mux.HandleFunc("METHOD /path", ...) registrations.
func registeredCompatRoutes(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	out := map[string]bool{}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", e.Name()), nil, 0)
		if err != nil {
			t.Fatalf("ParseFile %s: %v", e.Name(), err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "HandleFunc" || len(call.Args) == 0 {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || !strings.Contains(s, " /") {
				return true
			}
			out[s] = true
			return true
		})
	}
	return out
}

// TestEveryCompatRouteHasANativeScopeRule enforces the fail-closed lint from
// docs/17-native-api.md: every registered compatibility route must have an
// explicit rule or a group default.
func TestEveryCompatRouteHasANativeScopeRule(t *testing.T) {
	routes := registeredCompatRoutes(t)
	if len(routes) < 200 {
		t.Fatalf("found only %d registered routes; the source scan is broken", len(routes))
	}
	for route := range routes {
		method, pattern, _ := strings.Cut(route, " ")
		if _, ok := scopeRuleForRoute(method, pattern); !ok {
			t.Errorf("compatibility route %q has no native scope rule (explicit or group default)", route)
		}
	}
	// No stale explicit rule may outlive its route.
	for key := range nativeScopeRules {
		if !routes[key] {
			t.Errorf("explicit native scope rule %q names no registered route", key)
		}
	}
}

func TestRequiredNativeScopeAndAuthorize(t *testing.T) {
	cases := []struct {
		method, path string
		wantScope    string
		wantDeny     bool
		wantOK       bool
	}{
		{"GET", "/UserViews", scopes.CatalogRead, false, true},
		{"GET", "/Items/Latest", scopes.CatalogRead, false, true},
		{"GET", "/Items/abc/PlaybackInfo", scopes.PlaybackRead, false, true},
		{"POST", "/Items/abc/PlaybackInfo", scopes.PlaybackRead, false, true},
		{"POST", "/Items/abc/Refresh", scopes.CatalogWrite, false, true},
		{"DELETE", "/Items/abc", scopes.CatalogWrite, false, true},
		{"POST", "/Library/Refresh", scopes.CatalogWrite, false, true},
		{"GET", "/Library/MediaFolders", scopes.CatalogRead, false, true},
		{"DELETE", "/Videos/ActiveEncodings", scopes.PlaybackRead, false, true},
		{"GET", "/Audio/abc/universal", scopes.PlaybackRead, false, true},
		{"GET", "/Audio/abc/Lyrics", scopes.CatalogRead, false, true},
		{"POST", "/UserPlayedItems/abc", scopes.StateWrite, false, true},
		{"DELETE", "/UserFavoriteItems/abc", scopes.StateWrite, false, true},
		{"POST", "/Users/abc/PlayedItems/item", scopes.StateWrite, false, true},
		{"GET", "/Sessions", scopes.SessionsRead, false, true},
		{"POST", "/Sessions/Capabilities/Full", scopes.StateWrite, false, true},
		{"POST", "/Sessions/s/Command/Pause", scopes.SessionsControl, false, true},
		{"DELETE", "/Devices", scopes.SessionsControl, false, true},
		{"GET", "/Users", scopes.UsersRead, false, true},
		{"POST", "/Users/New", scopes.UsersWrite, false, true},
		{"GET", "/System/Configuration", scopes.SystemRead, false, true},
		{"GET", "/System/Info", "", false, true},
		{"GET", "/System/Info/Public", "", false, true},
		{"GET", "/System/Endpoint", "", false, true},
		{"GET", "/ScheduledTasks", scopes.SystemRead, false, true},
		{"POST", "/Backup/Create", scopes.SystemWrite, false, true},
		{"GET", "/web/ConfigurationPages", scopes.SystemRead, false, true},
		{"GET", "/web/ConfigurationPage", scopes.SystemRead, false, true},
		{"GET", "/Auth/Keys", "", true, true},
		{"POST", "/Auth/Keys", "", true, true},
		{"DELETE", "/Auth/Keys/abc", "", true, true},
		{"GET", "/LiveTv/Info", "", true, true},
		{"GET", "/Channels", "", true, true},
		{"GET", "/Items/abc/Images/Primary", scopes.CatalogRead, false, true},
		{"GET", "/Users/u/Images/Primary", "", false, true},
		{"GET", "/socket", scopes.SessionsRead, false, true},
	}
	for _, tc := range cases {
		rule, ok := requiredNativeScope(tc.method, tc.path)
		if ok != tc.wantOK || rule.Deny != tc.wantDeny || rule.Scope != tc.wantScope {
			t.Errorf("%s %s = %+v ok=%v, want scope=%q deny=%v ok=%v", tc.method, tc.path, rule, ok, tc.wantScope, tc.wantDeny, tc.wantOK)
		}
	}
	// Fail-closed: an unmapped path has no rule and denies a native key.
	if _, ok := requiredNativeScope("GET", "/not/a/registered/route"); ok {
		t.Fatal("unmapped path acquired a scope rule")
	}
	native := &AuthContext{Authenticated: true, IsNativeKey: true, NativeScopes: []string{scopes.CatalogRead}}
	rule, ok := requiredNativeScope("GET", "/UserViews")
	if !authorize(native, rule, ok) {
		t.Fatal("native key with catalog:read denied GET /UserViews")
	}
	rule, ok = requiredNativeScope("POST", "/Library/Refresh")
	if authorize(native, rule, ok) {
		t.Fatal("native key without catalog:write allowed POST /Library/Refresh")
	}
	rule, ok = requiredNativeScope("GET", "/Auth/Keys")
	if authorize(native, rule, ok) {
		t.Fatal("native key allowed /Auth/Keys")
	}
	if authorize(native, nativeScopeRule{}, false) {
		t.Fatal("fail-closed unmapped rule allowed a native key")
	}
	user := &AuthContext{Authenticated: true, User: storage.User{}}
	if !authorize(user, rule, false) {
		t.Fatal("non-native credential was gated by the native scope hook")
	}
}

func TestGrantableScopes(t *testing.T) {
	admin := storage.User{IsAdministrator: true}
	if got := grantableScopesForUser(admin); len(got) != len(scopes.All()) {
		t.Fatalf("admin grantable = %v", got)
	}
	plain := storage.User{}
	got := grantableScopesForUser(plain)
	if len(got) != 6 || scopes.Contains(got, scopes.CatalogWrite) || scopes.Contains(got, scopes.SessionsControl) {
		t.Fatalf("plain grantable = %v", got)
	}
	writer := storage.User{Policy: `{"EnableContentDeletion":true}`}
	got = grantableScopesForUser(writer)
	if !scopes.Contains(got, scopes.CatalogWrite) || scopes.Contains(got, scopes.SessionsControl) {
		t.Fatalf("writer grantable = %v", got)
	}
	controller := storage.User{Policy: `{"EnableRemoteControlOfOtherUsers":true,"EnableSubtitleManagement":true}`}
	got = grantableScopesForUser(controller)
	if !scopes.Contains(got, scopes.CatalogWrite) || !scopes.Contains(got, scopes.SessionsControl) {
		t.Fatalf("controller grantable = %v", got)
	}
}

type fakeNativeBridge struct {
	mu        sync.Mutex
	token     string
	owner     storage.UserID
	scopeList []string
	denials   []string
	pageCalls []string
	pagesJSON []byte
	pageBody  []byte
	pageCT    string
	pageOK    bool
}

func (b *fakeNativeBridge) ResolveNativeToken(_ context.Context, token, _, _ string) (string, storage.UserID, []string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if token != b.token {
		return "", "", nil, false
	}
	return "k_test", b.owner, append([]string{}, b.scopeList...), true
}

func (b *fakeNativeBridge) RecordNativeUsage(_ context.Context, keyID, method, path string, status int, reason, _, _ string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.denials = append(b.denials, keyID+" "+method+" "+path+" "+strconv.Itoa(status)+" "+reason)
}

func (b *fakeNativeBridge) ConfigurationPagesJSON(enableInMainMenu bool) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pageCalls = append(b.pageCalls, "pages:"+strconv.FormatBool(enableInMainMenu))
	if b.pagesJSON != nil {
		return b.pagesJSON
	}
	return []byte("[]")
}

func (b *fakeNativeBridge) ConfigurationPage(name string) ([]byte, string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pageCalls = append(b.pageCalls, "page:"+name)
	return b.pageBody, b.pageCT, b.pageOK
}

func TestCompatBridgeScopeEnforcementAndConfigPages(t *testing.T) {
	ts, st := newTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "pw")
	_ = admin
	owner := createTestAdminUser(t, st, "owner", "pw")
	token := uniqueToken(t, st, owner)
	_ = token
	bridge := &fakeNativeBridge{token: "tfk_testkey", owner: owner.ID, scopeList: []string{scopes.CatalogRead}}
	// newTestServer's server is behind ts; rebuilding with the bridge needs
	// the same store. Start a fresh handler over the same store.
	srv := startTestServer(t, st, Config{ServerName: "TestServer", Native: bridge})
	ts2 := httptest.NewServer(srv.Handler())
	t.Cleanup(ts2.Close)
	_ = ts

	get := func(method, path string, hdr string) (int, string) {
		req, _ := http.NewRequest(method, ts2.URL+path, nil)
		if hdr != "" {
			req.Header.Set("Authorization", `MediaBrowser Client="T", Device="D", DeviceId="d1", Version="1", Token="`+hdr+`"`)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 512)
		n, _ := resp.Body.Read(buf)
		return resp.StatusCode, string(buf[:n])
	}

	// A native key with catalog:read reaches a readable compatibility route
	// as its owner.
	if status, _ := get(http.MethodGet, "/UserViews", "tfk_testkey"); status != http.StatusOK {
		// A user with no library still gets 200 from /UserViews.
		t.Fatalf("GET /UserViews with native key = %d", status)
	}
	// A write route without the scope is the compatibility 403 (empty body)
	// and records the denial.
	status, body := get(http.MethodPost, "/Library/Refresh", "tfk_testkey")
	if status != http.StatusForbidden || body != "" {
		t.Fatalf("POST /Library/Refresh with read-only key = %d %q", status, body)
	}
	bridge.mu.Lock()
	denials := append([]string{}, bridge.denials...)
	bridge.mu.Unlock()
	if len(denials) == 0 || !strings.Contains(denials[len(denials)-1], "no_scope_rule") &&
		!strings.Contains(denials[len(denials)-1], "missing_scope:"+scopes.CatalogWrite) {
		t.Fatalf("denial trail = %v", denials)
	}
	// /Auth/Keys is always denied to a native key, even with every scope.
	bridge.mu.Lock()
	bridge.scopeList = scopes.All()
	bridge.mu.Unlock()
	status, body = get(http.MethodGet, "/Auth/Keys", "tfk_testkey")
	if status != http.StatusForbidden || body != "" {
		t.Fatalf("GET /Auth/Keys with native key = %d %q", status, body)
	}

	// A Jellyfin session credential is untouched by the native hook.
	sessTok := uniqueToken(t, st, owner)
	status, _ = get(http.MethodGet, "/Auth/Keys", sessTok)
	if status != http.StatusOK {
		t.Fatalf("GET /Auth/Keys with session = %d", status)
	}

	// Configuration page routes use the bridge.
	status, body = get(http.MethodGet, "/web/ConfigurationPages?enableInMainMenu=true", sessTok)
	if status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("GET /web/ConfigurationPages = %d %q", status, body)
	}
	status, _ = get(http.MethodGet, "/web/ConfigurationPage", sessTok)
	if status != http.StatusBadRequest {
		t.Fatalf("GET /web/ConfigurationPage without name = %d", status)
	}
	status, _ = get(http.MethodGet, "/web/ConfigurationPage?name=unknown", sessTok)
	if status != http.StatusNotFound {
		t.Fatalf("GET /web/ConfigurationPage unknown = %d", status)
	}
	bridge.mu.Lock()
	bridge.pageOK = true
	bridge.pageBody = []byte("<div data-controller=\"__plugin/tinyfin-keys.js\"></div>")
	bridge.pageCT = "text/html; charset=utf-8"
	bridge.pagesJSON = []byte(`[{"Name":"tinyfin-keys"}]`)
	bridge.mu.Unlock()
	status, body = get(http.MethodGet, "/web/ConfigurationPage?name=tinyfin-keys", sessTok)
	if status != http.StatusOK || !strings.Contains(body, "tinyfin-keys") {
		t.Fatalf("GET /web/ConfigurationPage tinyfin-keys = %d %q", status, body)
	}
	status, _ = get(http.MethodGet, "/web/ConfigurationPages?enableInMainMenu=true", sessTok)
	if status != http.StatusOK {
		t.Fatalf("GET /web/ConfigurationPages with bridge = %d", status)
	}
}

func uniqueToken(t *testing.T, st storage.Store, u storage.User) string {
	t.Helper()
	tok, err := st.IssueSessionToken(context.Background(), u.ID, storage.DeviceID("d-"+string(u.ID)), "test", "")
	if err != nil {
		t.Fatalf("IssueSessionToken: %v", err)
	}
	return tok.Token
}

// TestNativeScopeHTTPAllowDenyPerScope walks the compatibility scopes that
// map to routes: with a key holding exactly one scope, a route in that scope
// is reached (not 401/403) and a route in another scope is the
// compatibility surface's empty-body 403. keys:read and keys:write live only
// on /v1 and are covered by internal/native's HTTP tests.
func TestNativeScopeHTTPAllowDenyPerScope(t *testing.T) {
	_, st := newTestServer(t)
	owner := createTestAdminUser(t, st, "scope-owner", "pw")
	bridge := &fakeNativeBridge{token: "tfk_scope", owner: owner.ID}
	srv := startTestServer(t, st, Config{ServerName: "TestServer", Native: bridge})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	do := func(method, path string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		req.Header.Set("Authorization", `MediaBrowser Client="T", Device="D", DeviceId="d-scope", Version="1", Token="tfk_scope"`)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	cases := []struct {
		scope       string
		allowMethod string
		allowPath   string
		denyMethod  string
		denyPath    string
	}{
		{scopes.CatalogRead, http.MethodGet, "/UserViews", http.MethodPost, "/Library/Refresh"},
		{scopes.CatalogWrite, http.MethodDelete, "/Items/00000000000000000000000000000000", http.MethodGet, "/System/Configuration"},
		{scopes.PlaybackRead, http.MethodGet, "/Items/00000000000000000000000000000000/PlaybackInfo", http.MethodDelete, "/Items/00000000000000000000000000000000"},
		{scopes.StateWrite, http.MethodPost, "/UserPlayedItems/00000000000000000000000000000000", http.MethodGet, "/System/Configuration"},
		{scopes.SessionsRead, http.MethodGet, "/Sessions", http.MethodPost, "/Sessions/nope/Message"},
		{scopes.SessionsControl, http.MethodPost, "/Sessions/nope/Command/Pause", http.MethodGet, "/Sessions"},
		{scopes.UsersRead, http.MethodGet, "/Users", http.MethodPost, "/Users/New"},
		{scopes.UsersWrite, http.MethodDelete, "/Users/00000000000000000000000000000000", http.MethodGet, "/Users"},
		{scopes.SystemRead, http.MethodGet, "/System/Configuration", http.MethodPost, "/System/Configuration"},
		{scopes.SystemWrite, http.MethodPost, "/ScheduledTasks/Running/nope", http.MethodGet, "/System/Configuration"},
	}
	for _, tc := range cases {
		bridge.mu.Lock()
		bridge.scopeList = []string{tc.scope}
		bridge.mu.Unlock()
		status, body := do(tc.allowMethod, tc.allowPath)
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			t.Errorf("scope %s: allowed %s %s answered %d (%s)", tc.scope, tc.allowMethod, tc.allowPath, status, body)
		}
		status, body = do(tc.denyMethod, tc.denyPath)
		if status != http.StatusForbidden || body != "" {
			t.Errorf("scope %s: denied %s %s answered %d %q, want 403 empty", tc.scope, tc.denyMethod, tc.denyPath, status, body)
		}
	}
}
