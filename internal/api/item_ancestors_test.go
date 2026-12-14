package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// getAncestors asks for an item's breadcrumb chain and returns the names, from
// the immediate parent outward.
func getAncestors(t *testing.T, get func(string, string) *http.Response, path string) ([]string, int) {
	t.Helper()
	resp := get(http.MethodGet, path)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode
	}
	var chain []struct{ Name string }
	if err := json.NewDecoder(resp.Body).Decode(&chain); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	names := make([]string, 0, len(chain))
	for _, c := range chain {
		names = append(names, c.Name)
	}
	return names, resp.StatusCode
}

// TestItemAncestorsOfANamedItemIsEmpty covers items.ancestors.R2. A credit is
// not an item row and has no parent — the reference's own Person item declares
// that it has no ancestors — so the breadcrumb of a cast page is an empty
// array. Answering 404 instead made the client render the page while its
// breadcrumb request failed, which is what a cast page looked like broken.
func TestItemAncestorsOfANamedItemIsEmpty(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "otto", "ottopass")
	token := loginToken(t, ts.URL, user.Name, "ottopass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Shot", SortName: "shot",
		Path: "/media/movies/Shot/Shot.mkv", Genres: []string{"Drama"},
		People: []storage.Person{
			{Name: "Ann Actor", Role: "Lead", Type: "Actor"},
		},
	})

	cases := []struct{ what, path string }{
		{"a credit", "/Items/" + personID("Ann Actor") + "/Ancestors"},
		{"a genre", "/Items/" + genreID("Drama") + "/Ancestors"},
	}
	for _, c := range cases {
		names, status := getAncestors(t, get, c.path)
		if status != http.StatusOK {
			t.Errorf("%s: status = %d, want 200 with an empty array", c.what, status)
			continue
		}
		if len(names) != 0 {
			t.Errorf("%s: ancestors = %v, want none", c.what, names)
		}
	}

	// An id that names nothing is still a 404, so "empty" never hides a typo.
	if _, status := getAncestors(t, get, "/Items/0000000000000000000000000000000a/Ancestors"); status != http.StatusNotFound {
		t.Errorf("an unknown id: status = %d, want 404", status)
	}
}

// TestItemAncestorsWalkToTheLibrary is the chain the breadcrumb draws for a
// real item: the immediate parent first, then each parent above it, then the
// library root — the top of the tree this server exposes.
func TestItemAncestorsWalkToTheLibrary(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "pia", "piapass")
	token := loginToken(t, ts.URL, user.Name, "piapass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	series := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeSeries, LibraryID: libID, Name: "The Show", SortName: "the show",
		Path: "/media/shows/The Show",
	})
	season := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, Name: "Season 1", SortName: "0001",
		Path: "/media/shows/The Show/Season 1", ParentID: &series.ID, IndexNumber: intPtr(1),
	})
	episode := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeEpisode, LibraryID: libID, Name: "Pilot", SortName: "0001 - 0001 - Pilot",
		Path: "/media/shows/The Show/Season 1/Pilot.mkv", ParentID: &season.ID,
	})

	names, status := getAncestors(t, get, "/Items/"+string(episode.ID)+"/Ancestors")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	want := []string{"Season 1", "The Show", "Shows"}
	if len(names) != len(want) {
		t.Fatalf("ancestors = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("ancestors = %v, want %v", names, want)
		}
	}

	// A library root is the top of the chain: nothing above it is exposed.
	if names, status := getAncestors(t, get, "/Items/"+string(libID)+"/Ancestors"); status != http.StatusOK || len(names) != 0 {
		t.Errorf("library root: status = %d, ancestors = %v, want 200 with none", status, names)
	}
}
