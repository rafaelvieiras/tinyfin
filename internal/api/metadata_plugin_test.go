package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestMetadataProviderSelection(t *testing.T) {
	p, closer := newMetadataProvider(Config{})
	if closer != nil {
		t.Fatal("Noop selection returned a closer")
	}
	if _, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"}); !errors.Is(err, metadata.ErrNotFound) {
		t.Fatalf("Noop lookup = %v, want ErrNotFound", err)
	}

	p, closer = newMetadataProvider(Config{TMDBAPIKey: "test-key"})
	if closer != nil {
		_ = closer.Close()
	}
	if _, ok := p.(*metadata.TMDBProvider); !ok {
		t.Fatalf("TMDBAPIKey provider = %T, want *metadata.TMDBProvider", p)
	}

	p, closer = newMetadataProvider(Config{
		MetadataPluginPath:   filepath.Join(t.TempDir(), "missing-plugin"),
		MetadataPluginConfig: `{"api_key":"x"}`,
	})
	if closer != nil {
		t.Fatal("failed plugin selection returned a closer")
	}
	_, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "plugin_unavailable" {
		t.Fatalf("broken plugin lookup = %v (%+v), want plugin_unavailable", err, pe)
	}
}

func buildTMDBPlugin(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../cmd/tinyfin-plugin-tmdb")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "tinyfin-plugin-tmdb")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building plugin: %v\n%s", err, out)
	}
	return bin
}

func TestMetadataProviderUsesTMDBPlugin(t *testing.T) {
	bin := buildTMDBPlugin(t)

	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix"}]}`))
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix","overview":"A hacker learns the truth.",
			"release_date":"1999-03-31","genres":[{"name":"Action"}]}`))
	})
	fakeTMDB := httptest.NewServer(mux)
	defer fakeTMDB.Close()

	cfg := fmt.Sprintf(`{"api_key":"test-key","base_url":%q}`, fakeTMDB.URL)
	p, closer := newMetadataProvider(Config{
		MetadataPluginPath:   bin,
		MetadataPluginConfig: cfg,
	})
	if closer == nil {
		t.Fatal("plugin selection returned no closer")
	}
	defer closer.Close()

	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "The Matrix" || res.ExternalIDs["Tmdb"] != "603" {
		t.Fatalf("result = %+v", res)
	}
}

func TestMetadataProviderManagerRestart(t *testing.T) {
	bin := buildTMDBPlugin(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix"}]}`))
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix"}`))
	})
	fake := httptest.NewServer(mux)
	defer fake.Close()

	mgr := newMetadataProviderManager(Config{
		MetadataPluginPath:   bin,
		MetadataPluginConfig: fmt.Sprintf(`{"api_key":"manager-secret","base_url":%q}`, fake.URL),
	})
	defer mgr.Close()
	q := metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix", Year: 1999}
	if res, err := mgr.Lookup(context.Background(), q); err != nil || res.Title != "The Matrix" {
		t.Fatalf("initial lookup = %+v, %v", res, err)
	}
	st := mgr.Status()
	if !st.Running || st.Info.Name != "tmdb" || st.Restarts != 0 {
		t.Fatalf("initial status = %+v", st)
	}
	if err := mgr.Restart(context.Background()); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	st = mgr.Status()
	if !st.Running || st.Restarts != 1 || st.LastError != "" {
		t.Fatalf("status after restart = %+v", st)
	}
	if res, err := mgr.Lookup(context.Background(), q); err != nil || res.Title != "The Matrix" {
		t.Fatalf("lookup after restart = %+v, %v", res, err)
	}
}

func TestMetadataProviderManagerFailedRestart(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-plugin")
	mgr := newMetadataProviderManager(Config{
		MetadataPluginPath:   missing,
		MetadataPluginConfig: `{"api_key":"secret-key"}`,
	})
	defer mgr.Close()
	st := mgr.Status()
	if st.Running || st.LastError == "" {
		t.Fatalf("failed status = %+v", st)
	}
	err := mgr.Restart(context.Background())
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("failed Restart = %v", err)
	}
	st = mgr.Status()
	if st.Running || st.LastError == "" || st.Restarts != 0 {
		t.Fatalf("status after failed restart = %+v", st)
	}
}

func TestPluginRegistryModes(t *testing.T) {
	newStore := func(t *testing.T) *sqlite.Store {
		t.Helper()
		dir := t.TempDir()
		st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
		if err != nil {
			t.Fatalf("sqlite.New: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	one := func(t *testing.T, reg *pluginregistry.Registry) pluginregistry.Snapshot {
		t.Helper()
		list := reg.List()
		var tmdb *pluginregistry.Snapshot
		var chapter *pluginregistry.Snapshot
		for i := range list {
			switch list[i].ID {
			case "tmdb":
				tmdb = &list[i]
			case "chapter-segments":
				chapter = &list[i]
			}
		}
		if tmdb == nil || tmdb.Kind != "metadata" {
			t.Fatalf("registry list = %+v", list)
		}
		if chapter == nil || chapter.Kind != "mediasegment" || chapter.DisplayName != "Chapter Segments Provider" ||
			chapter.Status.State != "ready" || chapter.Status.Mode != "in-process" || chapter.Status.Source != "built-in" ||
			!chapter.Configurable || chapter.Restartable || chapter.Toggleable {
			t.Fatalf("chapter segments snapshot = %+v (list %+v)", chapter, list)
		}
		return *tmdb
	}

	t.Run("disabled", func(t *testing.T) {
		reg := pluginregistry.New()
		startTestServer(t, newStore(t), Config{Plugins: reg, DataDir: t.TempDir()})
		snap := one(t, reg)
		if snap.DisplayName != "TMDB" || snap.Status.Mode != "disabled" || snap.Status.Source != "built-in" || snap.Status.State != "disabled" || snap.Restartable {
			t.Fatalf("disabled snapshot = %+v", snap)
		}
		if snap.Status.LastError != "" {
			t.Fatalf("disabled LastError = %q", snap.Status.LastError)
		}
	})
	t.Run("in-process", func(t *testing.T) {
		reg := pluginregistry.New()
		startTestServer(t, newStore(t), Config{Plugins: reg, TMDBAPIKey: "inline-secret", DataDir: t.TempDir()})
		snap := one(t, reg)
		if snap.Status.Mode != "in-process" || snap.Status.Source != "built-in" || snap.Status.State != "ready" || snap.Restartable {
			t.Fatalf("in-process snapshot = %+v", snap)
		}
		if strings.Contains(fmt.Sprintf("%+v", snap), "inline-secret") {
			t.Fatalf("snapshot leaked the API key: %+v", snap)
		}
	})
	t.Run("failed subprocess", func(t *testing.T) {
		reg := pluginregistry.New()
		missing := filepath.Join(t.TempDir(), "missing-plugin")
		startTestServer(t, newStore(t), Config{
			Plugins: reg, MetadataPluginPath: missing, MetadataPluginConfig: `{"api_key":"plugin-secret"}`, DataDir: t.TempDir(),
		})
		snap := one(t, reg)
		if snap.Status.Mode != "subprocess" || snap.Status.Source != "configured" || snap.Status.State != "failed" || !snap.Restartable {
			t.Fatalf("failed snapshot = %+v", snap)
		}
		if snap.Status.Executable != missing || snap.Status.LastError == "" {
			t.Fatalf("failed snapshot details = %+v", snap)
		}
		if strings.Contains(fmt.Sprintf("%+v", snap), "plugin-secret") {
			t.Fatalf("snapshot leaked the plugin config: %+v", snap)
		}
	})
	t.Run("bundled subprocess", func(t *testing.T) {
		bin := buildTMDBPlugin(t)
		reg := pluginregistry.New()
		srv := startTestServer(t, newStore(t), Config{
			Plugins: reg, MetadataPluginPath: bin, MetadataPluginArgs: []string{"plugin", "tmdb"},
			MetadataPluginBundled: true, MetadataPluginConfig: `{"api_key":"bundled-secret"}`, DataDir: t.TempDir(),
		})
		snap := one(t, reg)
		if snap.Status.Mode != "subprocess" || snap.Status.Source != "bundled" || snap.Status.State != "ready" ||
			!snap.Restartable || snap.Status.Executable != bin {
			t.Fatalf("bundled snapshot = %+v", snap)
		}
		if strings.Contains(fmt.Sprintf("%+v", snap), "bundled-secret") {
			t.Fatalf("snapshot leaked the plugin config: %+v", snap)
		}
		restarted, err := reg.Restart(context.Background(), "tmdb")
		if err != nil || restarted.Status.State != "ready" || restarted.Status.Restarts != 1 {
			t.Fatalf("Restart = %+v, %v", restarted, err)
		}
		srv.Shutdown()
	})
	t.Run("running subprocess and restart", func(t *testing.T) {
		bin := buildTMDBPlugin(t)
		reg := pluginregistry.New()
		srv := startTestServer(t, newStore(t), Config{
			Plugins: reg, MetadataPluginPath: bin, MetadataPluginConfig: `{"api_key":"plugin-secret"}`, DataDir: t.TempDir(),
		})
		snap := one(t, reg)
		if snap.Status.Mode != "subprocess" || snap.Status.State != "ready" || !snap.Restartable || snap.Status.Version != "1" || snap.Status.Protocol != 1 {
			t.Fatalf("running snapshot = %+v", snap)
		}
		restarted, err := reg.Restart(context.Background(), "tmdb")
		if err != nil || restarted.Status.State != "ready" || restarted.Status.Restarts != 1 {
			t.Fatalf("Restart = %+v, %v", restarted, err)
		}
		srv.Shutdown()
	})
}
