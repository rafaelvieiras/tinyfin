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
			"credits":{"cast":[{"id":6384,"name":"Keanu Reeves","character":"Neo","order":0}]},
			"images":{"posters":[{"file_path":"/best-poster.jpg","vote_average":8.0}],
			"backdrops":[{"file_path":"/best-backdrop.jpg","vote_average":7.0}],
			"logos":[{"file_path":"/best-logo.png","vote_average":6.0}]}}`))
	})
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("query"); got != "Breaking Bad" {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"id":1396,"name":"Breaking Bad"}]}`))
	})
	mux.HandleFunc("/tv/1396", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":1396,"name":"Breaking Bad","overview":"Chemistry teacher.",
			"first_air_date":"2008-01-20","status":"Ended",
			"images":{"posters":[{"file_path":"/series-poster.jpg","vote_average":7.0}],
			"backdrops":[{"file_path":"/series-backdrop.jpg","vote_average":6.4}],
			"logos":[{"file_path":"/series-logo.png","vote_average":6.3}]}}`))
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
	wantImages := []metadata.Image{
		{Kind: "Primary", URL: "https://image.tmdb.org/t/p/original/best-poster.jpg"},
		{Kind: "Backdrop", URL: "https://image.tmdb.org/t/p/original/best-backdrop.jpg"},
		{Kind: "Logo", URL: "https://image.tmdb.org/t/p/w500/best-logo.png"},
	}
	if len(res.Images) != len(wantImages) {
		t.Fatalf("movie Images = %+v, want %+v", res.Images, wantImages)
	}
	for i := range wantImages {
		if res.Images[i] != wantImages[i] {
			t.Errorf("movie Images[%d] = %+v, want %+v", i, res.Images[i], wantImages[i])
		}
	}

	series, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindSeries, Title: "Breaking Bad", Year: 2008})
	if err != nil {
		t.Fatalf("series Lookup: %v", err)
	}
	if series.Title != "Breaking Bad" || len(series.Images) != 3 || series.Images[2].Kind != "Logo" {
		t.Fatalf("series result = %+v, want title and poster/backdrop/logo images", series)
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
