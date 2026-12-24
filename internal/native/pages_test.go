package native

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigurationPagesAndPageContent(t *testing.T) {
	for _, tc := range []struct {
		uiEnabled        bool
		wantEnable       bool
		wantDrawerFilter bool
	}{
		{true, false, false},
		{false, true, true},
	} {
		s := New(Config{UIEnabled: tc.uiEnabled})
		all := string(s.ConfigurationPagesJSON(false))
		if !strings.Contains(all, `"Name":"tinyfin-keys"`) {
			t.Errorf("ui=%v all pages = %s", tc.uiEnabled, all)
		}
		wantFlag := `"EnableInMainMenu":false`
		if tc.wantEnable {
			wantFlag = `"EnableInMainMenu":true`
		}
		if !strings.Contains(all, wantFlag) {
			t.Errorf("ui=%v all pages missing %s: %s", tc.uiEnabled, wantFlag, all)
		}
		filtered := string(s.ConfigurationPagesJSON(true))
		var pages []map[string]any
		if err := json.Unmarshal([]byte(filtered), &pages); err != nil {
			t.Fatalf("filtered pages not JSON: %v (%s)", err, filtered)
		}
		if tc.wantDrawerFilter && len(pages) != 1 || !tc.wantDrawerFilter && len(pages) != 0 {
			t.Errorf("ui=%v filtered pages = %s", tc.uiEnabled, filtered)
		}
	}

	s := New(Config{UIEnabled: true})
	frag, ct, ok := s.ConfigurationPage("tinyfin-keys")
	if !ok || !strings.Contains(ct, "text/html") || !strings.Contains(string(frag), `data-controller="__plugin/tinyfin-keys.js"`) {
		t.Fatalf("fragment = %q %q %v", frag, ct, ok)
	}
	mod, ct, ok := s.ConfigurationPage("tinyfin-keys.js")
	if !ok || !strings.Contains(ct, "javascript") || !strings.Contains(string(mod), "export default function TinyfinKeysPage") {
		t.Fatalf("module = %q %v", ct, ok)
	}
	if _, _, ok := s.ConfigurationPage("other"); ok {
		t.Fatal("unknown page name resolved")
	}

	// UI handler: assets under both prefixes, shell gated by UIEnabled.
	for _, prefix := range []string{"/tinyfin/", "/web/tinyfin/"} {
		req := httptest.NewRequest(http.MethodGet, prefix+"tinyfin-keys.js", nil)
		rec := httptest.NewRecorder()
		s.UIHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "export default function") {
			t.Errorf("%s tinyfin-keys.js = %d", prefix, rec.Code)
		}
		req = httptest.NewRequest(http.MethodGet, prefix+"shell.js", nil)
		rec = httptest.NewRecorder()
		s.UIHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Tinyfin") {
			t.Errorf("%s shell.js = %d", prefix, rec.Code)
		}
	}
	disabled := New(Config{UIEnabled: false})
	req := httptest.NewRequest(http.MethodGet, "/web/tinyfin/shell.js", nil)
	rec := httptest.NewRecorder()
	disabled.UIHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("shell with UI disabled = %d, want 404", rec.Code)
	}
}
