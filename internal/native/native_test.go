package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

type fakePolicy struct {
	mu        sync.Mutex
	grantable map[storage.UserID][]string
}

func (p *fakePolicy) GrantableScopes(_ context.Context, id storage.UserID) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if list, ok := p.grantable[id]; ok {
		return append([]string{}, list...), nil
	}
	return []string{}, nil
}

func (p *fakePolicy) set(id storage.UserID, list []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grantable == nil {
		p.grantable = map[storage.UserID][]string{}
	}
	p.grantable[id] = list
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type nativeTestEnv struct {
	t       *testing.T
	st      *sqlite.Store
	srv     *Server
	ts      *httptest.Server
	clock   *testClock
	policy  *fakePolicy
	plugins *pluginregistry.Registry
	manager *pluginmanager.Manager
	dataDir string
	admin   storage.User
	user    storage.User
	adminT  string
	userT   string
	rec     *telemetry.Recorder
	// transcodeFn answers /v1/transcode/* in tests; nil serves an empty snapshot.
	transcodeFn func() transcode.SchedulerSnapshot
	// bandwidthFn answers /v1/analytics/bandwidth and devices live telemetry;
	// nil serves the documented empty snapshot.
	bandwidthFn func() bandwidth.Snapshot
}

func newNativeEnv(t *testing.T) *nativeTestEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "native.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	policy := &fakePolicy{grantable: map[storage.UserID][]string{}}
	clock := &testClock{t: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}

	adminID, err := st.CreateUser(context.Background(), storage.User{Name: "admin", IsAdministrator: true})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	userID, err := st.CreateUser(context.Background(), storage.User{Name: "user"})
	if err != nil {
		t.Fatalf("CreateUser user: %v", err)
	}
	admin, _ := st.GetUser(context.Background(), adminID)
	user, _ := st.GetUser(context.Background(), userID)
	policy.set(adminID, scopes.All())
	policy.set(userID, []string{scopes.CatalogRead, scopes.PlaybackRead, scopes.StateWrite,
		scopes.SessionsRead, scopes.KeysRead, scopes.KeysWrite})

	adminTok, err := st.IssueSessionToken(context.Background(), adminID, "dev-admin", "test", "")
	if err != nil {
		t.Fatalf("IssueSessionToken admin: %v", err)
	}
	userTok, err := st.IssueSessionToken(context.Background(), userID, "dev-user", "test", "")
	if err != nil {
		t.Fatalf("IssueSessionToken user: %v", err)
	}
	plugins := pluginregistry.New()
	pm := pluginmanager.New(pluginmanager.Config{Store: st, Registry: plugins, DataDir: dir})
	if err := pm.Load(context.Background()); err != nil {
		t.Fatalf("pluginmanager.Load: %v", err)
	}
	rec := telemetry.NewRecorder(64)
	env := &nativeTestEnv{t: t, st: st, clock: clock, policy: policy, plugins: plugins, manager: pm, dataDir: dir,
		admin: admin, user: user, adminT: adminTok.Token, userT: userTok.Token, rec: rec}
	srv := New(Config{
		Store: st, Policy: policy, Plugins: plugins, PluginsManager: pm, Now: clock.now,
		Telemetry: rec,
		TranscodeSnapshots: func() transcode.SchedulerSnapshot {
			if env.transcodeFn != nil {
				return env.transcodeFn()
			}
			return transcode.SchedulerSnapshot{GeneratedAt: clock.now().UTC()}
		},
		BandwidthSnapshot: func() bandwidth.Snapshot {
			if env.bandwidthFn != nil {
				return env.bandwidthFn()
			}
			return bandwidth.EmptySnapshot(clock.now().UTC())
		},
	})
	env.srv = srv
	ts := httptest.NewServer(srv.Handler())
	env.ts = ts
	t.Cleanup(func() {
		srv.FlushUsage(context.Background())
		ts.Close()
		_ = pm.Close()
	})
	return env
}

func sessionHeader(token string) string {
	return `MediaBrowser Client="Test", Device="Test", DeviceId="d", Version="1", Token="` + token + `"`
}

func (e *nativeTestEnv) do(method, path, authHeader string, body any) (int, http.Header, []byte) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			rdr = strings.NewReader(v)
		default:
			b, err := json.Marshal(body)
			if err != nil {
				e.t.Fatalf("marshal: %v", err)
			}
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
	req.Header.Set("User-Agent", "native-test/1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (e *nativeTestEnv) bearer(token string) string { return "Bearer " + token }

func (e *nativeTestEnv) createKey(authHeader, name string, scopesList []string, expires string) (keyDTO, string, int, []byte) {
	e.t.Helper()
	body := map[string]any{"name": name, "scopes": scopesList}
	if expires != "" {
		body["expires_at"] = expires
	}
	status, _, raw := e.do(http.MethodPost, "/v1/keys", authHeader, body)
	var dto keyDTO
	_ = json.Unmarshal(raw, &dto)
	return dto, dto.Token, status, raw
}

func decodeProblem(t *testing.T, raw []byte) problem {
	t.Helper()
	var p problem
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decoding problem %q: %v", string(raw), err)
	}
	return p
}

func TestNativeAuthRefusals(t *testing.T) {
	e := newNativeEnv(t)
	legacy, err := e.st.CreateAPIKey(context.Background(), "old")
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	cases := []struct {
		name   string
		header string
		path   string
		want   string
	}{
		{"no credential", "", "/v1/meta", CodeAuthenticationRequired},
		{"bearer user token", e.bearer(e.adminT), "/v1/meta", CodeCredentialNotAccepted},
		{"legacy key via MediaBrowser", sessionHeader(legacy.Token), "/v1/meta", CodeLegacyKeyNotAccepted},
		{"unknown session", sessionHeader("does-not-exist"), "/v1/meta", CodeAuthenticationRequired},
		{"unknown native key", e.bearer("tfk_unknown"), "/v1/meta", CodeAuthenticationRequired},
		{"native key as MediaBrowser token", sessionHeader("tfk_unknown"), "/v1/meta", CodeCredentialNotAccepted},
	}
	for _, tc := range cases {
		status, _, raw := e.do(http.MethodGet, tc.path, tc.header, nil)
		if status != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401 (%s)", tc.name, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != tc.want {
			t.Errorf("%s: code = %q, want %q", tc.name, p.Code, tc.want)
		}
		if tc.want == CodeLegacyKeyNotAccepted && !strings.Contains(p.Detail, "POST /v1/keys") {
			t.Errorf("%s: detail %q does not name POST /v1/keys", tc.name, p.Detail)
		}
	}

	// Refused channels: query ApiKey and legacy headers.
	for _, path := range []string{"/v1/meta?ApiKey=" + legacy.Token, "/v1/meta?api_key=" + legacy.Token} {
		status, _, raw := e.do(http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeCredentialNotAccepted {
			t.Errorf("%s: %d %s", path, status, raw)
		}
	}
	for _, h := range []string{"X-Emby-Token", "X-MediaBrowser-Token", "X-Emby-Authorization"} {
		req, _ := http.NewRequest(http.MethodGet, e.ts.URL+"/v1/meta", nil)
		req.Header.Set(h, legacy.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", h, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeCredentialNotAccepted {
			t.Errorf("%s: %d %s", h, resp.StatusCode, raw)
		}
	}

	// Expired, revoked and disabled-owner key.
	key, secret, status, raw := e.createKey(sessionHeader(e.adminT), "short", []string{scopes.CatalogRead}, e.clock.now().Add(time.Hour).Format(time.RFC3339))
	if status != http.StatusCreated {
		t.Fatalf("create short: %d %s", status, raw)
	}
	e.clock.advance(2 * time.Hour)
	_, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil)
	if got := decodeProblem(t, raw); got.Code != CodeKeyExpired {
		t.Errorf("expired key code = %q, want %q", got.Code, CodeKeyExpired)
	}
	// Bump the clock far enough that the admin key is expired; create a new
	// long key for the remaining checks.
	e.clock.advance(400 * 24 * time.Hour)
	long, longSecret, status, raw := e.createKey(sessionHeader(e.adminT), "long", []string{scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create long: %d %s", status, raw)
	}
	st, hdr, raw := e.do(http.MethodDelete, "/v1/keys/"+long.ID, sessionHeader(e.adminT), nil)
	requireNoContent(t, st, hdr, raw)
	_, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(longSecret), nil)
	if got := decodeProblem(t, raw); got.Code != CodeKeyRevoked {
		t.Errorf("revoked key code = %q, want %q", got.Code, CodeKeyRevoked)
	}
	_ = key

	// Disabled owner.
	disabled, disabledSecret, status, raw := e.createKey(sessionHeader(e.userT), "disabled-owner", []string{scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create disabled-owner: %d %s", status, raw)
	}
	u, _ := e.st.GetUser(context.Background(), e.user.ID)
	u.IsDisabled = true
	if err := e.st.UpdateUser(context.Background(), u); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	_, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(disabledSecret), nil)
	if got := decodeProblem(t, raw); got.Code != CodeOwnerDisabled {
		t.Errorf("disabled owner code = %q, want %q", got.Code, CodeOwnerDisabled)
	}
	_ = disabled
}

func requireNoContent(t *testing.T, status int, hdr http.Header, raw []byte) {
	t.Helper()
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want 204 (%s)", status, raw)
	}
}

func TestNativeMetaMeAndKeyLifecycle(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)

	status, _, raw := e.do(http.MethodGet, "/v1/meta", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("meta: %d %s", status, raw)
	}
	var meta struct {
		APIVersion string         `json:"api_version"`
		Scopes     []scopes.Scope `json:"scopes"`
		Grantable  []string       `json:"grantable"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("decode meta: %v", err)
	}
	if meta.APIVersion != "v1" || len(meta.Scopes) != 12 || len(meta.Grantable) != 12 {
		t.Fatalf("meta = %+v", meta)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/me", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("me: %d %s", status, raw)
	}
	var me map[string]any
	_ = json.Unmarshal(raw, &me)
	if me["credential"] != "user" || me["owner"].(map[string]any)["id"] != string(e.admin.ID) || me["expires_at"] != nil {
		t.Fatalf("me = %v", me)
	}

	// Validation cases.
	badCases := []struct {
		name string
		body string
		code int
	}{
		{"malformed", `{"name":`, http.StatusBadRequest},
		{"missing name", `{"scopes":["catalog:read"]}`, http.StatusUnprocessableEntity},
		{"unknown scope", `{"name":"x","scopes":["nope:nope"]}`, http.StatusUnprocessableEntity},
		{"empty scopes", `{"name":"x","scopes":[]}`, http.StatusUnprocessableEntity},
		{"past expiry", `{"name":"x","scopes":["catalog:read"],"expires_at":"2020-01-01T00:00:00Z"}`, http.StatusUnprocessableEntity},
		{"too long expiry", fmt.Sprintf(`{"name":"x","scopes":["catalog:read"],"expires_at":%q}`, e.clock.now().Add(400*24*time.Hour).Format(time.RFC3339)), http.StatusUnprocessableEntity},
	}
	for _, tc := range badCases {
		status, _, raw := e.do(http.MethodPost, "/v1/keys", adminSess, tc.body)
		if status != tc.code {
			t.Errorf("%s: status = %d, want %d (%s)", tc.name, status, tc.code, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation {
			t.Errorf("%s: code = %q, want validation", tc.name, p.Code)
		}
	}

	// Create key.
	key, secret, status, raw := e.createKey(adminSess, "arr-stack", []string{scopes.StateWrite, scopes.CatalogRead, scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, raw)
	}
	if !strings.HasPrefix(secret, "tfk_") || len(secret) != 47 {
		t.Fatalf("secret = %q", secret)
	}
	if key.Token != secret || key.TokenPrefix != secret[:12] || key.Status != "active" ||
		len(key.Scopes) != 2 || key.Scopes[0] != scopes.CatalogRead || key.Scopes[1] != scopes.StateWrite {
		t.Fatalf("created key = %+v", key)
	}
	if !key.ExpiresAt.Equal(e.clock.now().Add(90 * 24 * time.Hour)) {
		t.Fatalf("default expiry = %v", key.ExpiresAt)
	}

	// Duplicate active name is 409.
	_, _, status, raw = e.createKey(adminSess, "arr-stack", []string{scopes.CatalogRead}, "")
	if status != http.StatusConflict || decodeProblem(t, raw).Code != CodeConflict {
		t.Fatalf("duplicate name: %d %s", status, raw)
	}

	// List never returns the secret.
	status, _, raw = e.do(http.MethodGet, "/v1/keys", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("list: %d %s", status, raw)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("list leaked the secret: %s", raw)
	}
	var list struct {
		Items      []keyDTO `json:"items"`
		NextCursor *string  `json:"next_cursor"`
	}
	_ = json.Unmarshal(raw, &list)
	if len(list.Items) != 1 || list.Items[0].Token != "" || list.Items[0].ID != key.ID || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys/"+key.ID, adminSess, nil)
	if status != http.StatusOK || strings.Contains(string(raw), secret) {
		t.Fatalf("get key: %d %s", status, raw)
	}
	status, _, _ = e.do(http.MethodGet, "/v1/keys/k_missing", adminSess, nil)
	if status != http.StatusNotFound {
		t.Fatalf("missing key status = %d", status)
	}

	// The new key works on /v1/me but lacks keys:read for the key routes.
	status, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil)
	if status != http.StatusOK {
		t.Fatalf("me with key: %d %s", status, raw)
	}
	var keyMe struct {
		Credential string   `json:"credential"`
		Scopes     []string `json:"scopes"`
		ExpiresAt  *string  `json:"expires_at"`
		KeyID      string   `json:"key_id"`
	}
	_ = json.Unmarshal(raw, &keyMe)
	if keyMe.Credential != "key" || keyMe.KeyID != key.ID || len(keyMe.Scopes) != 2 || keyMe.ExpiresAt == nil {
		t.Fatalf("key me = %+v", keyMe)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys", e.bearer(secret), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("key without keys:read: %d %s", status, raw)
	}

	// A management key (keys:read/write) drives the remaining lifecycle.
	mgr, mgrSecret, status, raw := e.createKey(adminSess, "manager", []string{scopes.KeysRead, scopes.KeysWrite}, "")
	if status != http.StatusCreated {
		t.Fatalf("create manager: %d %s", status, raw)
	}
	// PATCH narrow scopes and rename.
	newExpiry := e.clock.now().Add(10 * 24 * time.Hour).Format(time.RFC3339)
	status, _, raw = e.do(http.MethodPatch, "/v1/keys/"+key.ID, e.bearer(mgrSecret),
		map[string]any{"name": "renamed", "scopes": []string{scopes.CatalogRead}, "expires_at": newExpiry})
	if status != http.StatusOK {
		t.Fatalf("patch: %d %s", status, raw)
	}
	var patched keyDTO
	_ = json.Unmarshal(raw, &patched)
	if patched.Name != "renamed" || len(patched.Scopes) != 1 || patched.Scopes[0] != scopes.CatalogRead || patched.Token != "" {
		t.Fatalf("patched = %+v", patched)
	}
	// Widening and extending refused.
	status, _, raw = e.do(http.MethodPatch, "/v1/keys/"+key.ID, e.bearer(mgrSecret), map[string]any{"scopes": []string{scopes.StateWrite}})
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("patch widening: %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPatch, "/v1/keys/"+key.ID, e.bearer(mgrSecret), map[string]any{"expires_at": e.clock.now().Add(20 * 24 * time.Hour).Format(time.RFC3339)})
	if status != http.StatusUnprocessableEntity || decodeProblem(t, raw).Code != CodeValidation {
		t.Fatalf("patch extending expiry: %d %s", status, raw)
	}
	// Duplicate name conflict.
	status, _, raw = e.do(http.MethodPatch, "/v1/keys/"+key.ID, e.bearer(mgrSecret), map[string]any{"name": "manager"})
	if status != http.StatusConflict || decodeProblem(t, raw).Code != CodeConflict {
		t.Fatalf("patch duplicate name: %d %s", status, raw)
	}

	// Rotate: old secret dead immediately, new works.
	status, _, raw = e.do(http.MethodPost, "/v1/keys/"+key.ID+"/rotate", e.bearer(mgrSecret), nil)
	if status != http.StatusOK {
		t.Fatalf("rotate: %d %s", status, raw)
	}
	var rotated keyDTO
	_ = json.Unmarshal(raw, &rotated)
	if rotated.Token == "" || rotated.Token == secret || rotated.TokenPrefix != rotated.Token[:12] {
		t.Fatalf("rotated = %+v", rotated)
	}
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil); status != http.StatusUnauthorized {
		t.Fatalf("old secret after rotate status = %d", status)
	}
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(rotated.Token), nil); status != http.StatusOK {
		t.Fatalf("new secret after rotate status = %d", status)
	}

	// Revoke: 204, idempotent, key kept, 401 after.
	status, _, raw = e.do(http.MethodDelete, "/v1/keys/"+key.ID, e.bearer(mgrSecret), nil)
	if status != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", status, raw)
	}
	status, _, _ = e.do(http.MethodDelete, "/v1/keys/"+key.ID, e.bearer(mgrSecret), nil)
	if status != http.StatusNoContent {
		t.Fatalf("second revoke status = %d", status)
	}
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(rotated.Token), nil); status != http.StatusUnauthorized {
		t.Fatalf("revoked key status = %d", status)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys/"+key.ID, e.bearer(mgrSecret), nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"status":"revoked"`) {
		t.Fatalf("get revoked: %d %s", status, raw)
	}
	// Revoked key cannot be patched or rotated.
	status, _, _ = e.do(http.MethodPatch, "/v1/keys/"+key.ID, e.bearer(mgrSecret), map[string]any{"name": "x"})
	if status != http.StatusConflict {
		t.Fatalf("patch revoked status = %d", status)
	}
	status, _, _ = e.do(http.MethodPost, "/v1/keys/"+key.ID+"/rotate", e.bearer(mgrSecret), nil)
	if status != http.StatusConflict {
		t.Fatalf("rotate revoked status = %d", status)
	}

	// Pagination: create two more and page with limit=1.
	for _, n := range []string{"page-a", "page-b"} {
		if _, _, st, raw := e.createKey(adminSess, n, []string{scopes.CatalogRead}, ""); st != http.StatusCreated {
			t.Fatalf("create %s: %d %s", n, st, raw)
		}
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys?limit=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("list limit=1: %d %s", status, raw)
	}
	_ = json.Unmarshal(raw, &list)
	if len(list.Items) != 1 || list.NextCursor == nil {
		t.Fatalf("first page = %+v", list)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys?limit=1&cursor="+*list.NextCursor, adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("second page: %d %s", status, raw)
	}
	var list2 struct {
		Items []keyDTO `json:"items"`
	}
	_ = json.Unmarshal(raw, &list2)
	if len(list2.Items) != 1 || list2.Items[0].ID == list.Items[0].ID {
		t.Fatalf("second page = %+v", list2)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys?limit=0", adminSess, nil)
	if status != http.StatusUnprocessableEntity || decodeProblem(t, raw).Code != CodeValidation {
		t.Fatalf("bad limit: %d %s", status, raw)
	}

	// Wrong method / unknown path are problems.
	status, hdr, raw := e.do(http.MethodPut, "/v1/meta", adminSess, nil)
	if status != http.StatusMethodNotAllowed || decodeProblem(t, raw).Code != CodeMethodNotAllowed || hdr.Get("Allow") != "" && !strings.Contains(hdr.Get("Allow"), "GET") {
		t.Fatalf("wrong method: %d %s allow=%q", status, raw, hdr.Get("Allow"))
	}
	status, _, raw = e.do(http.MethodGet, "/v1/nope", adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("unknown path: %d %s", status, raw)
	}
	_ = mgr
}

func TestNativeInheritanceLiveAndVisibility(t *testing.T) {
	e := newNativeEnv(t)
	userSess := sessionHeader(e.userT)
	adminSess := sessionHeader(e.adminT)

	// Non-admin cannot grant an admin-only scope.
	status, _, raw := e.do(http.MethodPost, "/v1/keys", userSess, map[string]any{
		"name": "too-wide", "scopes": []string{scopes.UsersRead},
	})
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("non-admin grant users:read: %d %s", status, raw)
	}

	parent, parentSecret, status, raw := e.createKey(userSess, "parent", []string{scopes.CatalogRead, scopes.StateWrite, scopes.KeysRead, scopes.KeysWrite}, "")
	if status != http.StatusCreated {
		t.Fatalf("create parent: %d %s", status, raw)
	}
	child, childSecret, status, raw := e.createKey(e.bearer(parentSecret), "child", []string{scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create child: %d %s", status, raw)
	}
	if child.ParentID == nil || *child.ParentID != parent.ID {
		t.Fatalf("child parent = %v, want %s", child.ParentID, parent.ID)
	}
	// Child cannot exceed parent or outlive parent.
	status, _, raw = e.do(http.MethodPost, "/v1/keys", e.bearer(parentSecret), map[string]any{
		"name": "wide-child", "scopes": []string{scopes.PlaybackRead},
	})
	if status != http.StatusForbidden {
		t.Fatalf("child wider than parent: %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPost, "/v1/keys", e.bearer(parentSecret), map[string]any{
		"name": "long-child", "scopes": []string{scopes.CatalogRead},
		"expires_at": e.clock.now().Add(120 * 24 * time.Hour).Format(time.RFC3339),
	})
	if status != http.StatusUnprocessableEntity || decodeProblem(t, raw).Code != CodeValidation {
		t.Fatalf("child outliving parent: %d %s", status, raw)
	}

	// Child sees its parent's effective scopes; narrowing the owner's
	// grantable set removes state:write from the parent live.
	status, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(parentSecret), nil)
	if status != http.StatusOK || !strings.Contains(string(raw), scopes.StateWrite) {
		t.Fatalf("parent me before demotion: %d %s", status, raw)
	}
	e.policy.set(e.user.ID, []string{scopes.CatalogRead, scopes.PlaybackRead, scopes.SessionsRead, scopes.KeysRead, scopes.KeysWrite})
	status, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(parentSecret), nil)
	if status != http.StatusOK || strings.Contains(string(raw), scopes.StateWrite) {
		t.Fatalf("parent me after demotion: %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPost, "/v1/keys", e.bearer(parentSecret), map[string]any{
		"name": "state-child", "scopes": []string{scopes.StateWrite},
	})
	if status != http.StatusForbidden {
		t.Fatalf("child using demoted scope: %d %s", status, raw)
	}
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(childSecret), nil); status != http.StatusOK {
		t.Fatalf("child after owner demotion status = %d", status)
	}

	// Revoking the parent kills the child (401 key_revoked).
	st, hdr, raw := e.do(http.MethodDelete, "/v1/keys/"+parent.ID, userSess, nil)
	requireNoContent(t, st, hdr, raw)
	status, _, raw = e.do(http.MethodGet, "/v1/me", e.bearer(childSecret), nil)
	if status != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeKeyRevoked {
		t.Fatalf("child after parent revoke: %d %s", status, raw)
	}

	// Admin sees every key; a non-admin cannot read another owner's key.
	other, _, st, raw := e.createKey(adminSess, "admin-key", []string{scopes.CatalogRead}, "")
	if st != http.StatusCreated {
		t.Fatalf("create admin key: %d %s", st, raw)
	}
	status, _, _ = e.do(http.MethodGet, "/v1/keys/"+other.ID, userSess, nil)
	if status != http.StatusNotFound {
		t.Fatalf("non-admin viewing admin key status = %d", status)
	}
	status, _, _ = e.do(http.MethodGet, "/v1/keys/"+other.ID, adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("admin viewing admin key status = %d", status)
	}
	// A non-admin key with keys:read lists only its own keys.
	reader, readerSecret, st, raw := e.createKey(userSess, "reader", []string{scopes.KeysRead}, "")
	if st != http.StatusCreated {
		t.Fatalf("create reader: %d %s", st, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys?limit=100", e.bearer(readerSecret), nil)
	if status != http.StatusOK {
		t.Fatalf("reader list: %d %s", status, raw)
	}
	var listed struct {
		Items []keyDTO `json:"items"`
	}
	_ = json.Unmarshal(raw, &listed)
	for _, it := range listed.Items {
		if it.Owner != string(e.user.ID) {
			t.Fatalf("non-admin list leaked another owner's key: %+v", it)
		}
	}
	_ = reader

	// A key with keys:write can create keys but not read them if it lacks
	// keys:read.
	writer, writerSecret, st, raw := e.createKey(userSess, "writer", []string{scopes.KeysWrite, scopes.CatalogRead}, "")
	if st != http.StatusCreated {
		t.Fatalf("create writer: %d %s", st, raw)
	}
	status, _, raw = e.do(http.MethodPost, "/v1/keys", e.bearer(writerSecret), map[string]any{
		"name": "grandchild", "scopes": []string{scopes.CatalogRead},
	})
	if status != http.StatusCreated {
		t.Fatalf("writer create: %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys", e.bearer(writerSecret), nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("writer list: %d %s", status, raw)
	}
	_ = writer
}

func TestNativeUsageTrailAndThrottle(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	key, secret, status, raw := e.createKey(adminSess, "tracked", []string{scopes.CatalogRead, scopes.KeysRead, scopes.KeysWrite}, "")
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, raw)
	}

	// First use writes the counter; uses within the throttle window do not.
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil); status != http.StatusOK {
		t.Fatalf("use 1 status = %d", status)
	}
	stored, _ := e.st.GetNativeKey(context.Background(), storage.NativeKeyID(key.ID))
	if stored.UseCount != 1 {
		t.Fatalf("use_count after first use = %d, want 1", stored.UseCount)
	}
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil); status != http.StatusOK {
		t.Fatalf("use 2 status = %d", status)
	}
	stored, _ = e.st.GetNativeKey(context.Background(), storage.NativeKeyID(key.ID))
	if stored.UseCount != 1 {
		t.Fatalf("use_count inside throttle window = %d, want 1", stored.UseCount)
	}
	// A mutation by the key records a usage row (not only counters).
	if status, _, raw := e.do(http.MethodPost, "/v1/keys", e.bearer(secret), map[string]any{
		"name": "from-key", "scopes": []string{scopes.CatalogRead},
	}); status != http.StatusCreated {
		t.Fatalf("create via key: %d %s", status, raw)
	}
	// A denied read is recorded with its reason.
	status, _, _ = e.do(http.MethodGet, "/v1/keys/nope", e.bearer(secret), nil)
	if status != http.StatusNotFound {
		t.Fatalf("get missing key with key status = %d", status)
	}
	// Advance past the throttle window: the next use flushes the coalesced
	// counters.
	e.clock.advance(61 * time.Second)
	if status, _, _ := e.do(http.MethodGet, "/v1/me", e.bearer(secret), nil); status != http.StatusOK {
		t.Fatalf("use 3 status = %d", status)
	}
	stored, _ = e.st.GetNativeKey(context.Background(), storage.NativeKeyID(key.ID))
	if stored.UseCount != 5 {
		t.Fatalf("use_count after window = %d, want 5", stored.UseCount)
	}

	// Usage endpoint shows counters and the most recent mutation rows.
	status, _, raw = e.do(http.MethodGet, "/v1/keys/"+key.ID+"/usage", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("usage: %d %s", status, raw)
	}
	var usage struct {
		KeyID    string `json:"key_id"`
		UseCount int64  `json:"use_count"`
		Entries  []struct {
			Method string `json:"method"`
			Path   string `json:"path"`
			Status int    `json:"status"`
			Reason string `json:"reason"`
		} `json:"entries"`
	}
	_ = json.Unmarshal(raw, &usage)
	if usage.KeyID != key.ID || usage.UseCount != 5 {
		t.Fatalf("usage counters = %+v", usage)
	}
	if len(usage.Entries) != 1 || usage.Entries[0].Method != "POST" || usage.Entries[0].Path != "/v1/keys" || usage.Entries[0].Status != 201 {
		t.Fatalf("usage entries = %+v (plain reads and 404s without a scope denial must not record)", usage.Entries)
	}

	// A scope denial is recorded with its reason.
	limited, limitedSecret, status, raw := e.createKey(adminSess, "limited", []string{scopes.KeysRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create limited: %d %s", status, raw)
	}
	status, _, _ = e.do(http.MethodPost, "/v1/keys", e.bearer(limitedSecret), map[string]any{
		"name": "x", "scopes": []string{scopes.CatalogRead},
	})
	if status != http.StatusForbidden {
		t.Fatalf("limited create status = %d", status)
	}
	srv, _ := e.st.QueryNativeKeyUsage(context.Background(), storage.NativeKeyID(limited.ID), 10)
	if len(srv) != 1 || srv[0].Status != 403 || srv[0].Reason != "missing_scope:"+scopes.KeysWrite {
		t.Fatalf("denial rows = %+v", srv)
	}

	// FlushUsage writes pending counters.
	e.srv.FlushUsage(context.Background())
	before, _ := e.st.GetNativeKey(context.Background(), storage.NativeKeyID(limited.ID))
	if before.UseCount == 0 {
		t.Fatalf("limited key use_count = 0 after flush")
	}
}

var _ = errors.Is
