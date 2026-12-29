package scan

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// fixedMovieProvider returns a fixed metadata.Result regardless of the query.
type fixedMovieProvider struct {
	res metadata.Result
}

func (f fixedMovieProvider) Lookup(context.Context, metadata.Query) (metadata.Result, error) {
	return f.res, nil
}

func scanSingleMovie(t *testing.T, provider metadata.Provider, root string) storage.Item {
	t.Helper()
	st := newTestStore(t)
	s := New(st, provider, Config{})
	lib := storage.Library{
		ID: "lib-movie-rating", Name: "Movies", CollectionType: storage.CollectionTypeMovies, Paths: []string{root},
	}
	if err := st.UpsertLibrary(context.Background(), lib); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	if _, err := s.ScanLibrary(context.Background(), lib); err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{
		LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeMovie}, Limit: 10,
	})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("QueryItems: err=%v len=%d, want 1", err, len(page.Items))
	}
	return page.Items[0]
}

func TestMovieRatingPrefersTMDbFromFileNFOOverLegacyMovieNFO(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "The Lord of the Rings (2003)")
	writeFile(t, filepath.Join(dir, "The Lord of the Rings.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Legacy Movie NFO</title>
  <year>2003</year>
  <rating>8.9</rating>
</movie>`)
	writeFile(t, filepath.Join(dir, "The Lord of the Rings.nfo"), `<movie>
  <ratings>
    <rating name="tmdb" max="10" default="true"><value>8.508</value></rating>
  </ratings>
</movie>`)

	item := scanSingleMovie(t, &fakeProvider{}, root)
	if item.CommunityRating == nil || *item.CommunityRating != 8.508 {
		t.Fatalf("CommunityRating = %v, want 8.508 (TMDb rating from the per-file NFO)", item.CommunityRating)
	}
	if item.Name != "Legacy Movie NFO" {
		t.Fatalf("Name = %q, want Legacy Movie NFO (other fields still come from movie.nfo)", item.Name)
	}
}

func TestMovieRatingIgnoresLegacyFlatRatingAndKeepsProviderTMDb(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Jumper (2008)")
	writeFile(t, filepath.Join(dir, "Jumper.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Jumper</title>
  <year>2008</year>
  <rating>35</rating>
</movie>`)

	item := scanSingleMovie(t, fixedMovieProvider{res: metadata.Result{CommunityRating: 6.5}}, root)
	if item.CommunityRating == nil || *item.CommunityRating != 6.5 {
		t.Fatalf("CommunityRating = %v, want 6.5 (provider TMDb rating, not legacy 35)", item.CommunityRating)
	}
}

func TestMovieRatingLeavesUnratedWhenOnlyLegacyFlatRatingExists(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Jerry Maguire (1996)")
	writeFile(t, filepath.Join(dir, "Jerry Maguire.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Jerry Maguire</title>
  <year>1996</year>
  <rating>77</rating>
</movie>`)

	item := scanSingleMovie(t, &fakeProvider{}, root)
	if item.CommunityRating != nil {
		t.Fatalf("CommunityRating = %v, want nil when no TMDb rating exists", *item.CommunityRating)
	}
}

func TestMovieRatingPicksTMDbEntryFromMultiSourceRatingsBlock(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Sister Act 2 (1993)")
	writeFile(t, filepath.Join(dir, "Sister Act 2.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Sister Act 2</title>
  <year>1993</year>
  <ratings>
    <rating max="100" name="metacritic"><value>38.0</value></rating>
    <rating max="10" name="themoviedb"><value>6.4</value></rating>
    <rating max="10" name="imdb"><value>5.7</value></rating>
  </ratings>
</movie>`)

	item := scanSingleMovie(t, fixedMovieProvider{res: metadata.Result{CommunityRating: 9.9}}, root)
	if item.CommunityRating == nil || *item.CommunityRating != 6.4 {
		t.Fatalf("CommunityRating = %v, want 6.4 (themoviedb entry, not metacritic/imdb/provider)", item.CommunityRating)
	}
}

func TestRefreshItemMovieClearsOutOfRangeLegacyRating(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Jumper (2008)")
	writeFile(t, filepath.Join(dir, "Jumper.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie><title>Jumper</title><year>2008</year><rating>35</rating></movie>`)

	ctx := context.Background()
	st := newTestStore(t)
	lib := storage.Library{
		ID: "lib-movie-rating", Name: "Movies", CollectionType: storage.CollectionTypeMovies, Paths: []string{root},
	}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	s := New(st, &fakeProvider{}, Config{})
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	page, err := st.QueryItems(ctx, storage.ItemFilter{
		LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeMovie}, Limit: 1,
	})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("QueryItems: err=%v len=%d, want 1", err, len(page.Items))
	}
	item := page.Items[0]
	bad := 35.0
	item.CommunityRating = &bad
	if err := st.UpsertItem(ctx, item); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}
	if err := s.RefreshItem(ctx, item.ID, false); err != nil {
		t.Fatalf("RefreshItem: %v", err)
	}
	got, err := st.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if got.CommunityRating != nil {
		t.Fatalf("CommunityRating = %v, want nil after refresh drops out-of-range legacy rating", *got.CommunityRating)
	}
}

func TestMovieNFOReadsLegacyTMDBIDIntoProviderIDs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Anônimo (2021)")
	writeFile(t, filepath.Join(dir, "Nobody.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Anônimo</title>
  <year>2021</year>
  <tmdbid>615457</tmdbid>
</movie>`)

	item := scanSingleMovie(t, &fakeProvider{}, root)
	if got := item.ProviderIDs["Tmdb"]; got != "615457" {
		t.Fatalf("ProviderIDs[Tmdb] = %q, want 615457 from legacy <tmdbid>", got)
	}
}

func TestMovieNFOUniqueIDTMDBWinsOverLegacyTMDBID(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Anônimo (2021)")
	writeFile(t, filepath.Join(dir, "Nobody.mkv"), "content")
	writeFile(t, filepath.Join(dir, "movie.nfo"), `<movie>
  <title>Anônimo</title>
  <tmdbid>111</tmdbid>
  <uniqueid type="tmdb">615457</uniqueid>
</movie>`)

	item := scanSingleMovie(t, &fakeProvider{}, root)
	if got := item.ProviderIDs["Tmdb"]; got != "615457" {
		t.Fatalf("ProviderIDs[Tmdb] = %q, want 615457 from <uniqueid>", got)
	}
}
