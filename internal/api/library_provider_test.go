package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

type fakeNamedProvider struct {
	name     string
	result   metadata.Result
	err      error
	calls    *int
	lastKind metadata.Kind
}

func (f *fakeNamedProvider) Lookup(_ context.Context, q metadata.Query) (metadata.Result, error) {
	if f.calls != nil {
		(*f.calls)++
	}
	f.lastKind = q.Kind
	if f.err != nil {
		return metadata.Result{}, f.err
	}
	return f.result, nil
}

type fakeProviderSource struct {
	providers []namedMetadataProvider
}

func (f *fakeProviderSource) NamedProviders() []namedMetadataProvider {
	return f.providers
}

func TestLibraryMetadataProviderDefaultsToAllProvidersAndFillsMissingFields(t *testing.T) {
	callsA, callsB := 0, 0
	src := &fakeProviderSource{providers: []namedMetadataProvider{
		{Name: "First", Provider: &fakeNamedProvider{
			calls: &callsA,
			result: metadata.Result{
				Title:         "First title",
				OriginalTitle: "",
				ExternalIDs:   map[string]string{"Tmdb": "1"},
				Images: []metadata.Image{
					{Kind: "Primary", URL: "https://first/primary.jpg"},
				},
			},
		}},
		{Name: "Second", Provider: &fakeNamedProvider{
			calls: &callsB,
			result: metadata.Result{
				Title:       "Second title",
				Overview:    "Second overview",
				ExternalIDs: map[string]string{"Tmdb": "2", "Imdb": "tt2"},
				Images: []metadata.Image{
					{Kind: "Primary", URL: "https://second/primary.jpg"},
					{Kind: "Logo", URL: "https://second/logo.png"},
				},
			},
		}},
	}}
	p := newLibraryMetadataProvider(src, nil)
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "First title" || res.Overview != "Second overview" {
		t.Fatalf("merged result = %+v", res)
	}
	if res.ExternalIDs["Tmdb"] != "1" || res.ExternalIDs["Imdb"] != "tt2" {
		t.Fatalf("ExternalIDs = %+v", res.ExternalIDs)
	}
	if len(res.Images) != 2 || res.Images[0].URL != "https://first/primary.jpg" || res.Images[1].Kind != "Logo" {
		t.Fatalf("Images = %+v", res.Images)
	}
	if callsA != 1 || callsB != 1 {
		t.Fatalf("provider calls = %d,%d, want 1,1", callsA, callsB)
	}
}

func TestLibraryMetadataProviderHonorsTypeOptionsOrderSelectionAndImageSplit(t *testing.T) {
	callsA, callsB := 0, 0
	src := &fakeProviderSource{providers: []namedMetadataProvider{
		{Name: "First", Provider: &fakeNamedProvider{
			calls: &callsA,
			result: metadata.Result{
				Title:  "First title",
				Images: []metadata.Image{{Kind: "Primary", URL: "https://first/primary.jpg"}},
			},
		}},
		{Name: "Second", Provider: &fakeNamedProvider{
			calls: &callsB,
			result: metadata.Result{
				Title:  "Second title",
				Images: []metadata.Image{{Kind: "Primary", URL: "https://second/primary.jpg"}},
			},
		}},
	}}

	raw := []byte(`{
		"TypeOptions": [{
			"Type": "Movie",
			"MetadataFetchers": ["First", "Second"],
			"MetadataFetcherOrder": ["Second", "First"],
			"ImageFetchers": ["Second"],
			"ImageFetcherOrder": ["First", "Second"]
		}]
	}`)
	p := newLibraryMetadataProvider(src, raw)
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	if err != nil {
		t.Fatalf("Lookup movie: %v", err)
	}
	if res.Title != "Second title" {
		t.Fatalf("Title = %q, want Second title (saved order)", res.Title)
	}
	if len(res.Images) != 1 || res.Images[0].URL != "https://second/primary.jpg" {
		t.Fatalf("Images = %+v, want second provider's primary", res.Images)
	}

	// A kind with no TypeOptions entry keeps the default provider list.
	res, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindSeries, Title: "y"})
	if err != nil || res.Title != "First title" {
		t.Fatalf("Lookup series default = %+v, %v", res, err)
	}

	// Metadata disabled (explicit empty list) and images from only First.
	raw = []byte(`{"TypeOptions":[{"Type":"Movie","MetadataFetchers":[],"ImageFetchers":["First"]}]}`)
	p = newLibraryMetadataProvider(src, raw)
	res, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	if err != nil {
		t.Fatalf("Lookup image-only: %v", err)
	}
	if res.Title != "" || len(res.Images) != 1 || res.Images[0].URL != "https://first/primary.jpg" {
		t.Fatalf("image-only result = %+v", res)
	}

	// Explicit empty metadata and image lists disable enrichment for that kind.
	raw = []byte(`{"TypeOptions":[{"Type":"Movie","MetadataFetchers":[],"ImageFetchers":[]}]}`)
	p = newLibraryMetadataProvider(src, raw)
	if _, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"}); !errors.Is(err, metadata.ErrNotFound) {
		t.Fatalf("disabled lookup err = %v, want ErrNotFound", err)
	}
}

func TestLibraryMetadataProviderSkipsNotFoundAndPropagatesErrors(t *testing.T) {
	src := &fakeProviderSource{providers: []namedMetadataProvider{
		{Name: "Miss", Provider: &fakeNamedProvider{err: metadata.ErrNotFound}},
		{Name: "Hit", Provider: &fakeNamedProvider{result: metadata.Result{Title: "Hit"}}},
	}}
	p := newLibraryMetadataProvider(src, nil)
	res, err := p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindEpisode, Title: "x"})
	if err != nil || res.Title != "Hit" {
		t.Fatalf("Lookup with miss = %+v, %v", res, err)
	}

	perr := &metadata.ProviderError{Code: "rate_limited", Message: "slow down"}
	src.providers = []namedMetadataProvider{
		{Name: "Broken", Provider: &fakeNamedProvider{err: perr}},
		{Name: "Hit", Provider: &fakeNamedProvider{result: metadata.Result{Title: "Hit"}}},
	}
	_, err = p.Lookup(context.Background(), metadata.Query{Kind: metadata.KindMovie, Title: "x"})
	if !errors.As(err, &perr) {
		t.Fatalf("Lookup error = %v, want ProviderError", err)
	}
}

type countingAPIProvider struct {
	mu    sync.Mutex
	calls int
}

func (p *countingAPIProvider) Lookup(_ context.Context, q metadata.Query) (metadata.Result, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	return metadata.Result{Title: "From library provider", Overview: "Filled by selected provider"}, nil
}

func TestServerScanHonorsLibraryProviderOptions(t *testing.T) {
	_, st := newTestServer(t)
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})
	provider := &countingAPIProvider{}
	srv.providerManager.mu.Lock()
	srv.providerManager.provider = provider
	srv.providerManager.mu.Unlock()

	root := t.TempDir()
	movieDir := filepath.Join(root, "The Matrix (1999)")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "movie.mkv"), []byte("dummy"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib := storage.Library{
		ID: "lib-provider-options", Name: "Movies", CollectionType: storage.CollectionTypeMovies,
		Paths: []string{root}, LibraryOptions: []byte(`{"TypeOptions":[{"Type":"Movie","MetadataFetchers":[],"ImageFetchers":[],"MetadataFetcherOrder":["TheMovieDb"],"ImageFetcherOrder":["TheMovieDb"]}]}`),
	}
	if err := st.UpsertLibrary(context.Background(), lib); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.scanner.ScanLibrary(context.Background(), lib); err != nil {
		t.Fatal(err)
	}
	if provider.calls != 0 {
		t.Fatalf("provider called %d times with fetchers disabled, want 0", provider.calls)
	}
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{
		LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeMovie}, Limit: 10,
	})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("QueryItems = %+v, %v", page, err)
	}
	if page.Items[0].Overview != "" {
		t.Fatalf("Overview = %q with fetchers disabled, want empty", page.Items[0].Overview)
	}

	lib.LibraryOptions = []byte(`{"TypeOptions":[{"Type":"Movie","MetadataFetchers":["TheMovieDb"],"ImageFetchers":["TheMovieDb"]}]}`)
	if err := st.UpsertLibrary(context.Background(), lib); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.scanner.ScanLibrary(context.Background(), lib); err != nil {
		t.Fatal(err)
	}
	if provider.calls != 1 {
		t.Fatalf("provider called %d times with fetcher enabled, want 1", provider.calls)
	}
	page, err = st.QueryItems(context.Background(), storage.ItemFilter{
		LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeMovie}, Limit: 10,
	})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("QueryItems after enable = %+v, %v", page, err)
	}
	if page.Items[0].Name != "From library provider" || page.Items[0].Overview != "Filled by selected provider" {
		t.Fatalf("item after enable = %+v", page.Items[0])
	}
}
