package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// itemCollections asks for the collections an id belongs to and returns their
// names with the envelope's own total.
func itemCollections(t *testing.T, get func(string, string) *http.Response, path string) ([]string, int, int) {
	t.Helper()
	resp := get(http.MethodGet, path)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, resp.StatusCode
	}
	var body struct {
		Items            []struct{ Name string }
		TotalRecordCount int
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	names := make([]string, 0, len(body.Items))
	for _, it := range body.Items {
		names = append(names, it.Name)
	}
	return names, body.TotalRecordCount, resp.StatusCode
}

// TestItemCollectionsOfANamedItemIsEmpty covers collections.item.R7. A credit is
// not an item row, so it belongs to no collection; the reference finds the
// credit's own item and answers an empty result, while answering 404 here made
// the cast page's collections request fail and left the page half-rendered.
func TestItemCollectionsOfANamedItemIsEmpty(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "quim", "quimpass")
	token := loginToken(t, ts.URL, user.Name, "quimpass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Shot", SortName: "shot",
		Path: "/media/movies/Shot/Shot.mkv",
		People: []storage.Person{
			{Name: "Ann Actor", Role: "Lead", Type: "Actor"},
		},
	})

	names, total, status := itemCollections(t, get, "/Items/"+personID("Ann Actor")+"/Collections")
	if status != http.StatusOK {
		t.Fatalf("a credit: status = %d, want 200 with an empty result", status)
	}
	if len(names) != 0 || total != 0 {
		t.Errorf("a credit: collections = %v (total %d), want none", names, total)
	}

	// An id that names nothing stays a 404, so "empty" never hides a typo.
	if _, _, status := itemCollections(t, get, "/Items/0000000000000000000000000000000b/Collections"); status != http.StatusNotFound {
		t.Errorf("an unknown id: status = %d, want 404", status)
	}
}

// TestItemCollectionsListsTheHoldingCollections is the other half: a member of
// two collections answers both, ordered by sort name, and the envelope carries
// how many there are.
func TestItemCollectionsListsTheHoldingCollections(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "rita", "ritapass")
	token := loginToken(t, ts.URL, user.Name, "ritapass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	movie := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Shot", SortName: "shot",
		Path: "/media/movies/Shot/Shot.mkv",
	})
	boxes := createTestLibrary(t, st, "Collections", storage.CollectionTypeBoxSets)
	for _, name := range []string{"Zeta Box", "Alpha Box"} {
		box := createTestItem(t, st, storage.Item{
			Type: storage.ItemTypeBoxSet, LibraryID: boxes, Name: name, SortName: name,
		})
		if err := st.UpsertRelation(t.Context(), storage.ItemRelation{
			ParentID: box.ID, ChildID: movie.ID, Kind: storage.RelationCollection,
		}); err != nil {
			t.Fatalf("UpsertRelation: %v", err)
		}
	}

	names, total, status := itemCollections(t, get, "/Items/"+string(movie.ID)+"/Collections")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	if total != 2 {
		t.Errorf("TotalRecordCount = %d, want 2", total)
	}
	if len(names) != 2 || names[0] != "Alpha Box" || names[1] != "Zeta Box" {
		t.Errorf("collections = %v, want both boxes in sort-name order", names)
	}
}
