package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestMetadataProviderStoredConfigOverridesFlagAndReloads(t *testing.T) {
	bin := buildTMDBPlugin(t)
	mux := http.NewServeMux()
	var seenKeys []string
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("api_key")
		seenKeys = append(seenKeys, key)
		if key != "db-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix"}]}`))
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix"}`))
	})
	fake := httptest.NewServer(mux)
	defer fake.Close()

	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := pluginregistry.New()
	pm := pluginmanager.New(pluginmanager.Config{Store: st, Registry: reg, DataDir: dir})
	if err := pm.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv := startTestServer(t, st, Config{
		Plugins: reg, PluginManager: pm, DataDir: dir,
		MetadataPluginPath: bin, MetadataPluginArgs: []string{"plugin", "tmdb"}, MetadataPluginBundled: true,
		MetadataPluginConfig: fmt.Sprintf(`{"api_key":"flag-key","base_url":%q}`, fake.URL),
	})
	snap, ok := reg.Get("tmdb")
	if !ok || snap.Status.State != "ready" || snap.Status.Source != "bundled" || !snap.Configurable ||
		snap.Repository != "Bundled" || snap.Developer != "Tinyfin" || snap.Category != "MoviesAndShows" {
		t.Fatalf("initial tmdb snapshot = %+v ok=%v", snap, ok)
	}
	if len(seenKeys) != 0 {
		t.Fatalf("lookup before provider use = %v", seenKeys)
	}

	// Stored config overrides the flag key and reloads the running provider.
	if err := pm.SavePluginConfig(context.Background(), "tmdb", json.RawMessage(fmt.Sprintf(`{"api_key":"db-key","base_url":%q}`, fake.URL))); err != nil {
		t.Fatalf("SavePluginConfig: %v", err)
	}
	state, err := pm.ConfigState(context.Background(), "flag-key", "")
	if err != nil || state.Source != "database" || !state.Configured || !state.APIKeySet || state.BaseURL != fake.URL {
		t.Fatalf("config state = %+v, %v", state, err)
	}
	rawState, _ := json.Marshal(state)
	if strings.Contains(string(rawState), "db-key") {
		t.Fatalf("config state leaked the key: %s", rawState)
	}
	// Lookup goes through the metadataProviderManager the scanner holds.
	p := srv.lookupProviderForTest()
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix"})
	if err != nil || res.Title != "The Matrix" {
		t.Fatalf("lookup with stored config = %+v, %v", res, err)
	}
	if len(seenKeys) == 0 || seenKeys[len(seenKeys)-1] != "db-key" {
		t.Fatalf("TMDB did not use stored key: %v", seenKeys)
	}

	// Clearing stored config falls back to the flag key, which fails the fake's check.
	if err := pm.DeletePluginConfig(context.Background(), "tmdb"); err != nil {
		t.Fatalf("DeletePluginConfig: %v", err)
	}
	_, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix"})
	if err == nil {
		t.Fatal("lookup after clearing stored config succeeded with bad flag key")
	}
}

func TestMetadataProviderPrefersInstalledPlugin(t *testing.T) {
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

	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := pluginregistry.New()
	pm := pluginmanager.New(pluginmanager.Config{Store: st, Registry: reg, DataDir: dir})
	if err := pm.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv := startTestServer(t, st, Config{Plugins: reg, PluginManager: pm, DataDir: dir})
	file, err := os.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := pm.Upload(context.Background(), pluginmanager.UploadMetadata{
		ID: "ext", Name: "External", Version: "1", Filename: "ext",
	}, file); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if err := pm.SavePluginConfig(context.Background(), "ext", json.RawMessage(fmt.Sprintf(`{"api_key":"ext-key","base_url":%q}`, fake.URL))); err != nil {
		t.Fatalf("SavePluginConfig ext: %v", err)
	}
	if snap, ok := reg.Get("ext"); !ok || snap.Status.State != "ready" {
		t.Fatalf("ext snapshot = %+v ok=%v", snap, ok)
	}
	res, err := srv.lookupProviderForTest().Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix"})
	if err != nil || res.Title != "The Matrix" {
		t.Fatalf("installed provider lookup = %+v, %v", res, err)
	}
}

// lookupProviderForTest exposes the provider chain the scanner uses.
func (s *Server) lookupProviderForTest() metadata.Provider {
	if s.providerManager != nil {
		return s.providerManager
	}
	return metadata.NoopProvider{}
}
