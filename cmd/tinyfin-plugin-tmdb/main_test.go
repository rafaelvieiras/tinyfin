package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/metadata/pluginhost"
)

func TestTMDBPluginEndToEnd(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tinyfin-plugin-tmdb")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building plugin: %v\n%s", err, out)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("api_key"); got != "test-key" {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("query") == "Missing" {
			_, _ = w.Write([]byte(`{"results":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"id":603,"title":"The Matrix"}]}`))
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":603,"title":"The Matrix","original_title":"The Matrix",
			"overview":"A hacker learns the truth.","release_date":"1999-03-31","vote_average":8.2,
			"poster_path":"/poster.jpg","genres":[{"name":"Action"}],
			"credits":{"cast":[{"id":6384,"name":"Keanu Reeves","character":"Neo","order":0}]}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	cfg, _ := json.Marshal(map[string]string{"api_key": "test-key", "base_url": srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p, err := pluginhost.Open(ctx, pluginhost.Options{
		Path:   bin,
		Config: cfg,
	})
	if err != nil {
		t.Fatalf("Open plugin: %v", err)
	}
	defer p.Close()

	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "The Matrix", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "The Matrix" || res.ExternalIDs["Tmdb"] != "603" || len(res.Genres) != 1 || len(res.People) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if _, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "Missing"}); !errors.Is(err, metadata.ErrNotFound) {
		t.Fatalf("missing lookup err = %v, want ErrNotFound", err)
	}

	// A missing api_key must fail initialization with the plugin_initialize
	// code and a readable message.
	badCfg := json.RawMessage(`{"base_url":"` + fmt.Sprint(srv.URL) + `"}`)
	_, err = pluginhost.Open(ctx, pluginhost.Options{Path: bin, Config: badCfg})
	var pe *metadata.ProviderError
	if !errors.As(err, &pe) || pe.Code != "plugin_initialize" {
		t.Fatalf("missing-key Open = %v (%+v), want plugin_initialize", err, pe)
	}
}
