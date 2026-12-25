package pluginmanager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/plugin"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestMain(m *testing.M) {
	if os.Getenv("TINYFIN_PLUGINMANAGER_HELPER") == "1" {
		err := plugin.Serve(context.Background(), plugin.ServeConfig{
			Name:    "test-plugin",
			Version: "1.2.3",
			Handler: plugin.HandlerFunc(func(_ context.Context, method string, params json.RawMessage) (any, error) {
				if method != "lookup" {
					return nil, &plugin.Error{Code: plugin.CodeMethodNotFound, Message: "method not found"}
				}
				var q metadata.Query
				if err := json.Unmarshal(params, &q); err != nil {
					return nil, err
				}
				return metadata.Result{Title: "From test plugin: " + q.Title}, nil
			}),
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helperScript(t *testing.T) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quoted := strings.ReplaceAll(exe, "'", `'\''`)
	return []byte("#!/bin/sh\nTINYFIN_PLUGINMANAGER_HELPER=1 exec '" + quoted + "'\n")
}

func checksumOf(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func newTestManager(t *testing.T) (*Manager, *sqlite.Store, *pluginregistry.Registry, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	reg := pluginregistry.New()
	mgr := New(Config{Store: st, Registry: reg, DataDir: dir})
	t.Cleanup(func() {
		_ = mgr.Close()
		_ = st.Close()
	})
	return mgr, st, reg, dir
}

func TestRepositoriesValidationAndCatalog(t *testing.T) {
	mgr, _, _, _ := newTestManager(t)
	ctx := context.Background()

	if _, err := mgr.SaveRepositories(ctx, []Repository{{Name: "bad", URL: "ftp://x"}}); err == nil {
		t.Fatal("ftp repository accepted")
	} else {
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != "items[0].url" {
			t.Fatalf("bad url error = %v", err)
		}
	}
	if _, err := mgr.SaveRepositories(ctx, []Repository{{Name: "a", URL: "https://x.invalid/m.json"}, {Name: "b", URL: "https://x.invalid/m.json"}}); err == nil {
		t.Fatal("duplicate repository URL accepted")
	}

	script := helperScript(t)
	sum := checksumOf(script)
	var manifest string
	var serverURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = io.WriteString(w, manifest)
		case "/plugin-linux":
			_, _ = w.Write(script)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	serverURL = srv.URL
	manifest = fmt.Sprintf(`{
		"name": "Test repo",
		"packages": [{
			"guid": "test-plugin",
			"name": "Test plugin",
			"owner": "Test owner",
			"description": "A test metadata plugin.",
			"category": "MoviesAndShows",
			"versions": [
				{"version": "1.2.3", "changelog": "First.", "timestamp": "2026-12-25T00:00:00Z",
				 "sourceUrl": "%s/plugin-linux", "checksum": "%s"},
				{"version": "1.0.0", "sourceUrl": "%s/plugin-linux", "checksum": "%s"}
			]
		}, {
			"guid": "bad source",
			"name": "Bad",
			"versions": [{"version": "1.0.0", "sourceUrl": "ftp://x", "checksum": "%s"}]
		}]
	}`, serverURL, sum, serverURL, sum, sum)

	repos := []Repository{
		{Name: "Test repo", URL: serverURL + "/manifest.json"},
		{Name: "Broken repo", URL: serverURL + "/missing.json"},
	}
	saved, err := mgr.SaveRepositories(ctx, repos)
	if err != nil || len(saved) != 2 {
		t.Fatalf("SaveRepositories = %+v, %v", saved, err)
	}
	got, err := mgr.ListRepositories(ctx)
	if err != nil || len(got) != 2 || got[0].Name != "Test repo" {
		t.Fatalf("ListRepositories = %+v, %v", got, err)
	}

	catalog, err := mgr.Catalog(ctx)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(catalog.Errors) != 2 {
		t.Fatalf("catalog errors = %+v", catalog.Errors)
	}
	if len(catalog.Items) != 1 || catalog.Items[0].ID != "test-plugin" ||
		catalog.Items[0].Developer != "Test owner" || catalog.Items[0].Category != "MoviesAndShows" ||
		len(catalog.Items[0].Versions) != 2 || catalog.Items[0].Installed {
		t.Fatalf("catalog = %+v", catalog)
	}
}

func TestInstallRestartEnableDisableUninstall(t *testing.T) {
	mgr, st, reg, dir := newTestManager(t)
	ctx := context.Background()
	script := helperScript(t)
	sum := checksumOf(script)
	var manifest string
	var serverURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = io.WriteString(w, manifest)
		case "/plugin-linux":
			_, _ = w.Write(script)
		case "/bad-checksum":
			_, _ = w.Write([]byte("not the plugin"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	serverURL = srv.URL
	manifest = fmt.Sprintf(`{"name":"Repo","packages":[{"guid":"test-plugin","name":"Test plugin","owner":"Dev",
		"description":"desc","category":"Music","versions":[
			{"version":"1.2.3","changelog":"log","sourceUrl":"%s/plugin-linux","checksum":"%s"},
			{"version":"9.9.9","sourceUrl":"%s/bad-checksum","checksum":"%s"}
		]}]}`, serverURL, sum, serverURL, checksumOf([]byte("different")))
	if _, err := mgr.SaveRepositories(ctx, []Repository{{Name: "Repo", URL: serverURL + "/manifest.json"}}); err != nil {
		t.Fatal(err)
	}

	installed, err := mgr.Install(ctx, "test-plugin", "1.2.3", "")
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if installed.ID != "test-plugin" || installed.Version != "1.2.3" || installed.Repository != "Repo" ||
		installed.ExecutablePath != filepath.Join(dir, "plugins", "test-plugin", "1.2.3", "plugin-linux") {
		t.Fatalf("installed = %+v", installed)
	}
	info, err := os.Stat(installed.ExecutablePath)
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed executable stat = %v, err=%v", info, err)
	}
	snap, ok := reg.Get("test-plugin")
	if !ok || snap.Status.State != "ready" || snap.Status.Mode != "subprocess" ||
		snap.Status.Source != "installed" || snap.Developer != "Dev" || snap.Category != "Music" ||
		snap.Repository != "Repo" || !snap.Toggleable || !snap.CanUninstall || !snap.Restartable ||
		snap.Status.Version != "1.2.3" || snap.Status.Executable != installed.ExecutablePath {
		t.Fatalf("registry snapshot = %+v ok=%v", snap, ok)
	}
	providers := mgr.ActiveMetadataProviders()
	if len(providers) != 1 {
		t.Fatalf("active providers = %d", len(providers))
	}
	res, err := providers[0].Lookup(ctx, metadata.Query{Title: "Matrix"})
	if err != nil || res.Title != "From test plugin: Matrix" {
		t.Fatalf("lookup = %+v, %v", res, err)
	}

	// Restart increments the counter and keeps the provider live.
	restarted, err := reg.Restart(ctx, "test-plugin")
	if err != nil || restarted.Status.State != "ready" || restarted.Status.Restarts != 1 {
		t.Fatalf("restart = %+v, %v", restarted, err)
	}

	// Disable closes the process and removes the provider; enable brings it back.
	disabled, err := reg.SetEnabled(ctx, "test-plugin", false)
	if err != nil || disabled.Status.State != "disabled" || len(mgr.ActiveMetadataProviders()) != 0 {
		t.Fatalf("disable = %+v, %v providers=%d", disabled, err, len(mgr.ActiveMetadataProviders()))
	}
	row, ok, err := st.GetInstalledPlugin(ctx, "test-plugin")
	if err != nil || !ok || row.Enabled {
		t.Fatalf("disabled row = %+v ok=%v err=%v", row, ok, err)
	}
	enabled, err := reg.SetEnabled(ctx, "test-plugin", true)
	if err != nil || enabled.Status.State != "ready" || len(mgr.ActiveMetadataProviders()) != 1 {
		t.Fatalf("enable = %+v, %v providers=%d", enabled, err, len(mgr.ActiveMetadataProviders()))
	}

	// Reload persisted state through a second manager on the same database.
	_ = mgr.Close()
	reg2 := pluginregistry.New()
	mgr2 := New(Config{Store: st, Registry: reg2, DataDir: dir})
	t.Cleanup(func() { _ = mgr2.Close() })
	if err := mgr2.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	snap, ok = reg2.Get("test-plugin")
	if !ok || snap.Status.State != "ready" {
		t.Fatalf("reloaded snapshot = %+v ok=%v", snap, ok)
	}

	// Checksum mismatch leaves the existing installation untouched.
	if _, err := mgr2.Install(ctx, "test-plugin", "9.9.9", ""); !errors.Is(err, ErrChecksum) {
		t.Fatalf("bad checksum err = %v, want ErrChecksum", err)
	}
	still, ok, _ := st.GetInstalledPlugin(ctx, "test-plugin")
	if !ok || still.Version != "1.2.3" || still.ExecutablePath != installed.ExecutablePath {
		t.Fatalf("after failed install = %+v", still)
	}

	// Uninstall removes row, entry and directory.
	if err := mgr2.Uninstall(ctx, "test-plugin"); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if _, ok := reg2.Get("test-plugin"); ok {
		t.Fatal("registry entry survived uninstall")
	}
	if _, ok, _ := st.GetInstalledPlugin(ctx, "test-plugin"); ok {
		t.Fatal("installed row survived uninstall")
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "test-plugin")); !os.IsNotExist(err) {
		t.Fatalf("plugin dir after uninstall: %v", err)
	}
}

func TestUploadValidationAndConfigListeners(t *testing.T) {
	mgr, _, reg, dir := newTestManager(t)
	ctx := context.Background()
	script := helperScript(t)

	if _, err := mgr.Upload(ctx, UploadMetadata{ID: "upload", Name: "x", Version: "1.0.0"}, bytes.NewReader(script)); err == nil {
		t.Fatal("reserved upload id accepted")
	}
	if _, err := mgr.Upload(ctx, UploadMetadata{ID: "ext", Name: "", Version: "1.0.0"}, bytes.NewReader(script)); err == nil {
		t.Fatal("empty name accepted")
	}
	uploaded, err := mgr.Upload(ctx, UploadMetadata{
		ID: "ext", Name: "Extended", Version: "1.2.3", Developer: "Dev", Description: "desc",
		Category: "Unknown Cat", Changelog: "first", Filename: "../evil/plugin.sh",
	}, bytes.NewReader(script))
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if uploaded.Repository != "Uploaded" || uploaded.Category != "Other" ||
		filepath.Base(uploaded.ExecutablePath) != "plugin.sh" ||
		!strings.HasPrefix(uploaded.ExecutablePath, filepath.Join(dir, "plugins", "ext", "1.2.3")+string(os.PathSeparator)) {
		t.Fatalf("uploaded = %+v", uploaded)
	}
	if snap, ok := reg.Get("ext"); !ok || snap.Status.State != "ready" || snap.Changelog != "first" || !snap.CanUninstall {
		t.Fatalf("uploaded snapshot = %+v ok=%v", snap, ok)
	}

	// Config mutation persists and notifies listeners for the plugin id.
	var calls atomic.Int32
	mgr.AddConfigListener("ext", func(context.Context) { calls.Add(1) })
	if err := mgr.SavePluginConfig(ctx, "ext", json.RawMessage(`{"api_key":"secret"}`)); err != nil {
		t.Fatalf("SavePluginConfig: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("listener calls = %d", calls.Load())
	}
	raw, ok, err := mgr.PluginConfig(ctx, "ext")
	if err != nil || !ok || !strings.Contains(string(raw), "secret") {
		t.Fatalf("PluginConfig = %s, %v, %v", raw, ok, err)
	}
	if err := mgr.DeletePluginConfig(ctx, "ext"); err != nil {
		t.Fatalf("DeletePluginConfig: %v", err)
	}
	if _, ok, _ := mgr.PluginConfig(ctx, "ext"); ok {
		t.Fatal("config survived delete")
	}
	if calls.Load() != 2 {
		t.Fatalf("listener calls after delete = %d", calls.Load())
	}

	// Bundled entries cannot be installed, toggled or uninstalled.
	reg.Register(pluginregistry.Entry{ID: "tmdb", CanUninstall: false, Status: func() pluginregistry.Status {
		return pluginregistry.Status{State: "ready"}
	}})
	if _, err := mgr.Install(ctx, "tmdb", "1.0.0", ""); !errors.Is(err, ErrBundled) {
		t.Fatalf("Install bundled err = %v", err)
	}
	if err := mgr.Uninstall(ctx, "tmdb"); !errors.Is(err, ErrBundled) {
		t.Fatalf("Uninstall bundled err = %v", err)
	}
	if _, err := reg.SetEnabled(ctx, "tmdb", false); !errors.Is(err, pluginregistry.ErrNotToggleable) {
		t.Fatalf("SetEnabled bundled err = %v", err)
	}
}

func TestEffectiveTMDBConfigPrecedence(t *testing.T) {
	mgr, _, _, _ := newTestManager(t)
	ctx := context.Background()
	fallback := `{"api_key":"env-key","base_url":"https://fallback.invalid"}`
	raw, ok := mgr.EffectiveTMDBConfig(ctx, fallback)
	if !ok || !strings.Contains(string(raw), "env-key") {
		t.Fatalf("fallback config = %s ok=%v", raw, ok)
	}
	state, err := mgr.ConfigState(ctx, "env-key", fallback)
	if err != nil || !state.Configured || state.Source != "environment" || state.BaseURL != "https://fallback.invalid" || state.APIKeySet != true {
		t.Fatalf("env state = %+v, %v", state, err)
	}
	if err := mgr.SavePluginConfig(ctx, "tmdb", json.RawMessage(`{"api_key":"db-key","base_url":"https://db.invalid"}`)); err != nil {
		t.Fatal(err)
	}
	raw, ok = mgr.EffectiveTMDBConfig(ctx, fallback)
	trimmed := strings.TrimSpace(string(raw))
	if !ok || !strings.Contains(trimmed, "db-key") || strings.Contains(trimmed, "env-key") {
		t.Fatalf("stored config = %s ok=%v", raw, ok)
	}
	state, err = mgr.ConfigState(ctx, "env-key", fallback)
	if err != nil || !state.Configured || state.Source != "database" || state.BaseURL != "https://db.invalid" || state.UpdatedAt == nil {
		t.Fatalf("db state = %+v, %v", state, err)
	}
	if err := mgr.DeletePluginConfig(ctx, "tmdb"); err != nil {
		t.Fatal(err)
	}
	raw, ok = mgr.EffectiveTMDBConfig(ctx, fallback)
	if !ok || !strings.Contains(string(raw), "env-key") {
		t.Fatalf("fallback after delete = %s ok=%v", raw, ok)
	}
}

func TestActiveMetadataProviderEntriesExposeNamesAndOrder(t *testing.T) {
	mgr, _, reg, _ := newTestManager(t)
	ctx := context.Background()
	script := helperScript(t)
	file := bytes.NewReader(script)

	if _, err := mgr.Upload(ctx, UploadMetadata{ID: "zeta-ext", Name: "Zeta Provider", Version: "1", Filename: "zeta"}, file); err != nil {
		t.Fatalf("upload zeta: %v", err)
	}
	if _, err := mgr.Upload(ctx, UploadMetadata{ID: "alpha-ext", Name: "Alpha Provider", Version: "1", Filename: "alpha"}, bytes.NewReader(script)); err != nil {
		t.Fatalf("upload alpha: %v", err)
	}

	entries := mgr.ActiveMetadataProviderEntries()
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want 2", entries)
	}
	if entries[0].ID != "alpha-ext" || entries[0].Name != "Alpha Provider" || entries[0].Provider == nil {
		t.Fatalf("entries[0] = %+v", entries[0])
	}
	if entries[1].ID != "zeta-ext" || entries[1].Name != "Zeta Provider" || entries[1].Provider == nil {
		t.Fatalf("entries[1] = %+v", entries[1])
	}

	if _, err := reg.SetEnabled(ctx, "alpha-ext", false); err != nil {
		t.Fatalf("disable alpha: %v", err)
	}
	entries = mgr.ActiveMetadataProviderEntries()
	if len(entries) != 1 || entries[0].ID != "zeta-ext" {
		t.Fatalf("entries after disable = %+v, want only zeta-ext", entries)
	}

	if err := mgr.Uninstall(ctx, "zeta-ext"); err != nil {
		t.Fatalf("uninstall zeta: %v", err)
	}
	if entries = mgr.ActiveMetadataProviderEntries(); len(entries) != 0 {
		t.Fatalf("entries after uninstall = %+v, want empty", entries)
	}
}
