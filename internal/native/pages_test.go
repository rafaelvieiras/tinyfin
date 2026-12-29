package native

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func decodePages(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var pages []map[string]any
	if err := json.Unmarshal([]byte(raw), &pages); err != nil {
		t.Fatalf("pages not JSON: %v (%s)", err, raw)
	}
	return pages
}

func TestConfigurationPagesAndPageContent(t *testing.T) {
	for _, tc := range []struct {
		uiEnabled       bool
		wantEnable      bool
		wantDrawerCount int
	}{
		{true, false, 0},
		{false, true, 5},
	} {
		s := New(Config{UIEnabled: tc.uiEnabled})
		all := string(s.ConfigurationPagesJSON(false))
		for _, needle := range []string{
			`"Name":"tinyfin-keys"`, `"DisplayName":"Tinyfin"`,
			`"Name":"tinyfin-plugins"`, `"DisplayName":"Tinyfin plugins"`,
			`"Name":"tinyfin-analytics"`, `"DisplayName":"Tinyfin analytics"`,
			`"Name":"tinyfin-transcoding"`, `"DisplayName":"Tinyfin transcoding"`,
			`"Name":"tinyfin-performance"`, `"DisplayName":"Tinyfin performance"`,
		} {
			if !strings.Contains(all, needle) {
				t.Errorf("ui=%v pages missing %s: %s", tc.uiEnabled, needle, all)
			}
		}
		wantFlag := `"EnableInMainMenu":false`
		if tc.wantEnable {
			wantFlag = `"EnableInMainMenu":true`
		}
		if strings.Count(all, wantFlag) != 5 {
			t.Errorf("ui=%v pages missing five %s flags: %s", tc.uiEnabled, wantFlag, all)
		}
		if pages := decodePages(t, all); len(pages) != 5 {
			t.Errorf("ui=%v unfiltered page count = %d, want 5: %s", tc.uiEnabled, len(pages), all)
		}
		filtered := string(s.ConfigurationPagesJSON(true))
		pages := decodePages(t, filtered)
		if len(pages) != tc.wantDrawerCount {
			t.Errorf("ui=%v filtered pages = %s", tc.uiEnabled, filtered)
		}
	}

	s := New(Config{UIEnabled: true})
	for _, tc := range []struct {
		name, fragmentNeedle, moduleNeedle string
	}{
		{"tinyfin-keys", `data-controller="__plugin/tinyfin-keys.js"`, "export default function TinyfinKeysPage"},
		{"tinyfin-plugins", `data-controller="__plugin/tinyfin-plugins.js"`, "export default function TinyfinPluginsPage"},
		{"tinyfin-analytics", `data-controller="__plugin/tinyfin-analytics.js"`, "export default function TinyfinAnalyticsPage"},
		{"tinyfin-transcoding", `data-controller="__plugin/tinyfin-transcoding.js"`, "export default function TinyfinTranscodingPage"},
		{"tinyfin-performance", `data-controller="__plugin/tinyfin-performance.js"`, "export default function TinyfinPerformancePage"},
	} {
		frag, ct, ok := s.ConfigurationPage(tc.name)
		if !ok || !strings.Contains(ct, "text/html") || !strings.Contains(string(frag), tc.fragmentNeedle) ||
			!strings.Contains(string(frag), `class="page"`) {
			t.Fatalf("%s fragment = %q %q %v", tc.name, frag, ct, ok)
		}
		mod, ct, ok := s.ConfigurationPage(tc.name + ".js")
		if !ok || !strings.Contains(ct, "javascript") || !strings.Contains(string(mod), tc.moduleNeedle) {
			t.Fatalf("%s module = %q %v", tc.name, ct, ok)
		}
	}
	if _, _, ok := s.ConfigurationPage("other"); ok {
		t.Fatal("unknown page name resolved")
	}

	// UI handler: assets under both prefixes, shell gated by UIEnabled.
	for _, prefix := range []string{"/tinyfin/", "/web/tinyfin/"} {
		for _, asset := range []struct{ name, needle string }{
			{"tinyfin-keys.js", "export default function TinyfinKeysPage"},
			{"tinyfin-plugins.js", "export default function TinyfinPluginsPage"},
			{"tinyfin-analytics.js", "export default function TinyfinAnalyticsPage"},
			{"tinyfin-transcoding.js", "export default function TinyfinTranscodingPage"},
			{"tinyfin-performance.js", "export default function TinyfinPerformancePage"},
		} {
			req := httptest.NewRequest(http.MethodGet, prefix+asset.name, nil)
			rec := httptest.NewRecorder()
			s.UIHandler().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), asset.needle) {
				t.Errorf("%s%s = %d", prefix, asset.name, rec.Code)
			}
		}
		req := httptest.NewRequest(http.MethodGet, prefix+"shell.js", nil)
		rec := httptest.NewRecorder()
		s.UIHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Tinyfin") ||
			!strings.Contains(rec.Body.String(), "tinyfin-plugins") || !strings.Contains(rec.Body.String(), "Plugins") ||
			!strings.Contains(rec.Body.String(), "tinyfin-analytics") || !strings.Contains(rec.Body.String(), "Analytics") ||
			!strings.Contains(rec.Body.String(), "tinyfin-transcoding") || !strings.Contains(rec.Body.String(), "Transcoding") || !strings.Contains(rec.Body.String(), "Overview") ||
			!strings.Contains(rec.Body.String(), "tinyfin-performance") || !strings.Contains(rec.Body.String(), "Performance") {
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
