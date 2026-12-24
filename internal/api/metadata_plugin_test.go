package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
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

func TestMetadataProviderUsesTMDBPlugin(t *testing.T) {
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
