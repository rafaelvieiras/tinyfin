package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// This file covers items.get.R12: a single read answers in full (items.get.R9),
// so DisplayPreferencesId is published without being asked for through Fields,
// and it follows the reference's own keying rule — a folder-shaped item keys
// its bucket on its own identifier, every other item type shares one bucket
// with its kind.

// TestSingleItemReadPublishesDisplayPreferencesID is items.get.R12. A client
// that refreshes a card before opening it replaces its copy of the item with
// the answer of this route, then dereferences DisplayPreferencesId without a
// null check when the copy is a folder, so a folder-shaped item without the
// member is not a cosmetic gap: the click ends the client process.
func TestSingleItemReadPublishesDisplayPreferencesID(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "hugo", "hugopass")
	token := loginToken(t, ts.URL, user.Name, "hugopass")
	get := authedClient(t, ts.URL, token)

	moviesLib := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	now := time.Now().UTC().Truncate(time.Second)
	firstMovieID := upsertMovie(t, st, moviesLib, "First Movie", now.Add(-2*time.Hour))
	secondMovieID := upsertMovie(t, st, moviesLib, "Second Movie", now.Add(-time.Hour))
	folder := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeFolder, LibraryID: moviesLib, Name: "Plain Folder",
		Path: "/media/movies/Plain Folder",
	})

	single := func(id string) baseItemDto {
		t.Helper()
		path := "/Items/" + id
		resp := get(http.MethodGet, path)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, resp.StatusCode)
		}
		var dto baseItemDto
		if err := json.NewDecoder(resp.Body).Decode(&dto); err != nil {
			t.Fatalf("decoding %s: %v", path, err)
		}
		return dto
	}
	wantOwnID := func(what string, dto baseItemDto) {
		t.Helper()
		if dto.DisplayPreferencesID == "" {
			t.Fatalf("%s carries no DisplayPreferencesId; a client that dereferences it without a null check dies here", what)
		}
		if !hex32RE.MatchString(dto.DisplayPreferencesID) {
			t.Fatalf("%s DisplayPreferencesId = %q, want 32 lower-case hex digits and no dashes", what, dto.DisplayPreferencesID)
		}
		if dto.DisplayPreferencesID != dto.ID {
			t.Errorf("%s DisplayPreferencesId = %q, want its own id %q", what, dto.DisplayPreferencesID, dto.ID)
		}
	}

	// A library root (the CollectionFolder the view listings publish) and a
	// plain folder inside it are the two folder-shaped cases.
	libraryDTO := single(string(moviesLib))
	if libraryDTO.Type != string(storage.ItemTypeCollectionFolder) {
		t.Fatalf("GET /Items/%s Type = %q, want the library root to answer as a CollectionFolder",
			moviesLib, libraryDTO.Type)
	}
	wantOwnID("the library root", libraryDTO)
	wantOwnID("the plain folder", single(string(folder.ID)))

	// Everything else shares one bucket with its kind instead.
	first := single(string(firstMovieID))
	second := single(string(secondMovieID))
	if first.DisplayPreferencesID == "" || second.DisplayPreferencesID == "" {
		t.Fatalf("a Movie carries no DisplayPreferencesId (%q/%q)", first.DisplayPreferencesID, second.DisplayPreferencesID)
	}
	if !hex32RE.MatchString(first.DisplayPreferencesID) {
		t.Errorf("Movie DisplayPreferencesId = %q, want 32 lower-case hex digits and no dashes", first.DisplayPreferencesID)
	}
	if first.DisplayPreferencesID != second.DisplayPreferencesID {
		t.Errorf("two Movies key their buckets differently (%q/%q), want one bucket per kind",
			first.DisplayPreferencesID, second.DisplayPreferencesID)
	}
	if first.DisplayPreferencesID == first.ID {
		t.Errorf("Movie DisplayPreferencesId = its own id, want its kind's bucket")
	}
}
