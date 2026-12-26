package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/api"
	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginhost"
	"github.com/rafaelvieiras/tinyfin/internal/plugin/bundled"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestMain(m *testing.M) {
	if handled, err := runBundledPlugin(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintf(os.Stderr, "tinyfin: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestRunBundledPluginDispatch(t *testing.T) {
	if handled, err := runBundledPlugin([]string{"-data", "x.db"}); handled || err != nil {
		t.Fatalf("server flags handled=%v err=%v, want not handled", handled, err)
	}
	if handled, err := runBundledPlugin([]string{"plugin"}); !handled || err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("plugin without name: handled=%v err=%v", handled, err)
	}
	if handled, err := runBundledPlugin([]string{"plugin", "nope"}); !handled || err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("plugin unknown: handled=%v err=%v", handled, err)
	}
}

func TestResolveMetadataPluginSelection(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	keyConfig := `{"api_key":"test-key"}`

	path, args, cfg, isBundled := resolveMetadataPlugin("", "")
	if path != exe || !reflect.DeepEqual(args, bundled.Command(bundled.TMDB)) || cfg != "" || !isBundled {
		t.Fatalf("disabled flag = path %q args %v cfg %q bundled %v", path, args, cfg, isBundled)
	}

	path, args, cfg, isBundled = resolveMetadataPlugin("/opt/external-plugin", "test-key")
	if path != "/opt/external-plugin" || args != nil || cfg != keyConfig || isBundled {
		t.Fatalf("external = path %q args %v cfg %q bundled %v", path, args, cfg, isBundled)
	}

	path, args, cfg, isBundled = resolveMetadataPlugin("", "test-key")
	if path != exe || !reflect.DeepEqual(args, bundled.Command(bundled.TMDB)) || cfg != keyConfig || !isBundled {
		t.Fatalf("bundled = path %q args %v cfg %q bundled %v", path, args, cfg, isBundled)
	}

	path, args, cfg, isBundled = resolveMetadataPlugin("/opt/external-plugin", "")
	if path != "/opt/external-plugin" || args != nil || cfg != "" || isBundled {
		t.Fatalf("external without key = path %q args %v cfg %q bundled %v", path, args, cfg, isBundled)
	}
}

func fakeTMDB(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix"}]}`))
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix","overview":"A hacker learns the truth.",
			"release_date":"1999-03-31","genres":[{"name":"Action"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestBundledPluginSelfExecLookupAndRestart(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fake := fakeTMDB(t)
	cfg := fmt.Sprintf(`{"api_key":"test-key","base_url":%q}`, fake.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, err := pluginhost.Open(ctx, pluginhost.Options{
		Path:   exe,
		Args:   bundled.Command(bundled.TMDB),
		Config: json.RawMessage(cfg),
	})
	if err != nil {
		t.Fatalf("Open bundled plugin: %v", err)
	}
	defer p.Close()

	res, err := p.Lookup(ctx, metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "The Matrix" || res.ExternalIDs["Tmdb"] != "603" {
		t.Fatalf("result = %+v", res)
	}
	if st := p.Status(); !st.Running || st.Info.Name != "tmdb" || st.Info.Version == "" {
		t.Fatalf("status = %+v", st)
	}
	if err := p.Restart(ctx); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if st := p.Status(); !st.Running || st.Restarts != 1 {
		t.Fatalf("status after restart = %+v", st)
	}
}

func TestBundledPluginRegistryEntry(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fake := fakeTMDB(t)
	cfg := fmt.Sprintf(`{"api_key":"bundled-secret","base_url":%q}`, fake.URL)
	dir := t.TempDir()
	store, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	reg := pluginregistry.New()
	application := buildApp(store, api.Config{
		ServerName:            "Bundled",
		DataDir:               dir,
		Plugins:               reg,
		MetadataPluginPath:    exe,
		MetadataPluginArgs:    bundled.Command(bundled.TMDB),
		MetadataPluginBundled: true,
		MetadataPluginConfig:  cfg,
	}, "", true)
	t.Cleanup(application.api.Shutdown)

	list := reg.List()
	var tmdb *pluginregistry.Snapshot
	for i := range list {
		if list[i].ID == "tmdb" {
			tmdb = &list[i]
		}
	}
	if tmdb == nil {
		t.Fatalf("registry = %+v", list)
	}
	snap := *tmdb
	if snap.Status.Mode != "subprocess" || snap.Status.Source != "bundled" ||
		snap.Status.State != "ready" || !snap.Restartable || snap.Status.Executable != exe {
		t.Fatalf("bundled snapshot = %+v", snap)
	}
	if strings.Contains(fmt.Sprintf("%+v", snap), "bundled-secret") {
		t.Fatalf("snapshot leaked config: %+v", snap)
	}
	restarted, err := reg.Restart(context.Background(), "tmdb")
	if err != nil || restarted.Status.State != "ready" || restarted.Status.Restarts != 1 {
		t.Fatalf("Restart = %+v, %v", restarted, err)
	}
}
