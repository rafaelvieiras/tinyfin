package native

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
)

func TestNativePluginManagerRoutesAuthValidationAndState(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)

	// Repositories: read/write scopes and validation.
	status, _, raw := e.do(http.MethodGet, "/v1/plugins/repositories", userSess, nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("non-admin repositories = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/repositories", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("GET repositories = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/repositories", adminSess, map[string]any{
		"items": []map[string]any{{"name": "Bad", "url": "ftp://x"}},
	})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("PUT bad repository = %d %s", status, raw)
	}
	// Save a valid repository pointing at an unreachable local URL; catalog
	// reports the fetch failure per repository instead of failing the request.
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/repositories", adminSess, map[string]any{
		"items": []map[string]any{{"name": "Local", "url": "http://127.0.0.1:1/manifest.json"}},
	})
	if status != http.StatusOK || !strings.Contains(string(raw), `"name":"Local"`) {
		t.Fatalf("PUT repositories = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/catalog", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) || !strings.Contains(string(raw), `"errors":[`) {
		t.Fatalf("GET catalog = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/catalog", userSess, nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("non-admin catalog = %d %s", status, raw)
	}
	// Wrong methods are 405 with Allow.
	status, hdr, raw := e.do(http.MethodPost, "/v1/plugins/catalog", adminSess, nil)
	if status != http.StatusMethodNotAllowed || hdr.Get("Allow") != "GET" {
		t.Fatalf("POST catalog = %d %s allow=%q", status, raw, hdr.Get("Allow"))
	}

	// Toggleable entry: PATCH enable/disable, validation and scope.
	enabled := true
	e.plugins.Register(pluginregistry.Entry{
		ID: "toggle", Kind: "metadata", Name: "toggle", DisplayName: "Toggle",
		Developer: "Dev", Category: "General", Repository: "Uploaded", CanUninstall: true,
		Status: func() pluginregistry.Status {
			state := "ready"
			if !enabled {
				state = "disabled"
			}
			return pluginregistry.Status{Mode: "subprocess", Source: "installed", State: state}
		},
		SetEnabled: func(_ context.Context, v bool) error { enabled = v; return nil },
	})
	status, _, raw = e.do(http.MethodPatch, "/v1/plugins/toggle", adminSess, map[string]any{})
	if status != http.StatusUnprocessableEntity || decodeProblem(t, raw).Code != CodeValidation {
		t.Fatalf("PATCH missing enabled = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPatch, "/v1/plugins/toggle", adminSess, map[string]any{"enabled": false})
	if status != http.StatusOK || !strings.Contains(string(raw), `"status":"disabled"`) || !strings.Contains(string(raw), `"toggleable":true`) {
		t.Fatalf("PATCH disable = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPatch, "/v1/plugins/toggle", userSess, map[string]any{"enabled": true})
	if status != http.StatusForbidden {
		t.Fatalf("non-admin PATCH = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPatch, "/v1/plugins/toggle", adminSess, map[string]any{"enabled": true})
	if status != http.StatusOK || !strings.Contains(string(raw), `"status":"ready"`) {
		t.Fatalf("PATCH enable = %d %s", status, raw)
	}
	e.plugins.Register(pluginregistry.Entry{
		ID: "builtin", Kind: "metadata", Name: "builtin", Status: func() pluginregistry.Status {
			return pluginregistry.Status{Mode: "in-process", Source: "built-in", State: "ready"}
		},
	})
	status, _, raw = e.do(http.MethodPatch, "/v1/plugins/builtin", adminSess, map[string]any{"enabled": false})
	if status != http.StatusConflict || decodeProblem(t, raw).Code != CodeConflict {
		t.Fatalf("PATCH builtin = %d %s", status, raw)
	}

	// Upload and uninstall an external plugin.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("id", "ext")
	_ = mw.WriteField("name", "External")
	_ = mw.WriteField("version", "1.0.0")
	_ = mw.WriteField("developer", "Dev")
	_ = mw.WriteField("category", "MoviesAndShows")
	part, _ := mw.CreateFormFile("file", "external.sh")
	_, _ = part.Write([]byte("#!/bin/sh\nexit 1\n"))
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+"/v1/plugins/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", adminSess)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(raw), `"id":"ext"`) || !strings.Contains(string(raw), `"can_uninstall":true`) {
		t.Fatalf("upload = %d %s", resp.StatusCode, raw)
	}
	e.plugins.Register(pluginregistry.Entry{
		ID: "tmdb", Kind: "metadata", Name: "tmdb", DisplayName: "TMDB", CanUninstall: false,
		Status: func() pluginregistry.Status {
			return pluginregistry.Status{Mode: "disabled", Source: "built-in", State: "disabled"}
		},
	})
	status, _, raw = e.do(http.MethodDelete, "/v1/plugins/tmdb", adminSess, nil)
	if status != http.StatusConflict {
		t.Fatalf("DELETE bundled tmdb = %d %s", status, raw)
	}
	status, hdr, raw = e.do(http.MethodDelete, "/v1/plugins/ext", adminSess, nil)
	if status != http.StatusNoContent || len(raw) != 0 {
		t.Fatalf("DELETE ext = %d %s", status, raw)
	}
	_ = hdr
	status, _, raw = e.do(http.MethodDelete, "/v1/plugins/ext", adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("DELETE ext twice = %d %s", status, raw)
	}

	// Missing multipart field is a validation problem.
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/upload", adminSess, "not multipart")
	if status != http.StatusBadRequest {
		t.Fatalf("bad upload = %d %s", status, raw)
	}

	// Install route with no repositories answers 404 package not found.
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/packages/missing/install", adminSess, map[string]any{})
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("install missing = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPost, "/v1/plugins/packages/missing/install", userSess, map[string]any{})
	if status != http.StatusForbidden {
		t.Fatalf("non-admin install = %d %s", status, raw)
	}
}

func TestNativePluginConfigWriteOnlyRoutes(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	e.plugins.Register(pluginregistry.Entry{
		ID: "tmdb", Kind: "metadata", Name: "tmdb", DisplayName: "TMDB", Description: "d",
		Developer: "Tinyfin", Category: "MoviesAndShows", Repository: "Bundled", Configurable: true,
		Status: func() pluginregistry.Status {
			return pluginregistry.Status{Mode: "disabled", Source: "built-in", State: "disabled"}
		},
	})
	e.plugins.Register(pluginregistry.Entry{
		ID: "plain", Kind: "metadata", Name: "plain", DisplayName: "Plain",
		Status: func() pluginregistry.Status { return pluginregistry.Status{Mode: "in-process", State: "ready"} },
	})
	status, _, raw := e.do(http.MethodGet, "/v1/plugins/tmdb/config", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":false`) || !strings.Contains(string(raw), `"source":"none"`) {
		t.Fatalf("initial config state = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/tmdb/config", userSess, nil)
	if status != http.StatusForbidden {
		t.Fatalf("non-admin config get = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/tmdb/config", adminSess, map[string]any{"base_url": "https://tmdb.invalid"})
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(raw), `"field":"api_key"`) {
		t.Fatalf("config without key = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/tmdb/config", adminSess, map[string]any{"api_key": "db-secret", "base_url": "https://tmdb.invalid"})
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":true`) || !strings.Contains(string(raw), `"source":"database"`) ||
		strings.Contains(string(raw), "db-secret") {
		t.Fatalf("config save = %d %s", status, raw)
	}
	// Empty api_key preserves the stored key while updating base_url.
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/tmdb/config", adminSess, map[string]any{"base_url": "https://tmdb2.invalid"})
	if status != http.StatusOK || !strings.Contains(string(raw), `"base_url":"https://tmdb2.invalid"`) || strings.Contains(string(raw), "db-secret") {
		t.Fatalf("config preserve key = %d %s", status, raw)
	}
	stored, ok, err := e.manager.PluginConfig(context.Background(), "tmdb")
	if err != nil || !ok || !strings.Contains(string(stored), "db-secret") || !strings.Contains(string(stored), "tmdb2.invalid") {
		t.Fatalf("stored config = %s ok=%v err=%v", stored, ok, err)
	}
	status, _, raw = e.do(http.MethodDelete, "/v1/plugins/tmdb/config", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"configured":false`) {
		t.Fatalf("config delete = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/plain/config", adminSess, nil)
	if status != http.StatusNotFound {
		t.Fatalf("config on non-configurable = %d %s", status, raw)
	}
	// Unknown plugin is 404; malformed base URL is 422.
	status, _, raw = e.do(http.MethodGet, "/v1/plugins/missing/config", adminSess, nil)
	if status != http.StatusNotFound {
		t.Fatalf("config missing = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodPut, "/v1/plugins/tmdb/config", adminSess, map[string]any{"api_key": "x", "base_url": "ftp://bad"})
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("config bad base_url = %d %s", status, raw)
	}
}
