package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TestSingleReadPublishesDateLastMediaAdded: a route that is not a listing
// publishes DateLastMediaAdded whether the caller names it in Fields or not,
// while a listing of the same item needs Fields (items.get.R11,
// items.latest.R6). Measured on the reference: a Series reports the newest
// episode's date, every other folder the zero time, and a Movie, an Episode or
// a named item nothing at all.
func TestSingleReadPublishesDateLastMediaAdded(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "gina", "ginapass")
	token := loginToken(t, ts.URL, user.Name, "ginapass")
	get := authedClient(t, ts.URL, token)

	now := time.Now().UTC().Truncate(time.Second)
	showsLib := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID := upsertSeries(t, st, showsLib, "Dated Show", now.Add(-72*time.Hour))
	seasonID := upsertSeason(t, st, showsLib, seriesID, "Season 1", 1, now.Add(-72*time.Hour))
	upsertEpisode(t, st, showsLib, seriesID, seasonID, "D1", 1, now.Add(-20*time.Hour))
	newest := now.Add(-3 * time.Hour)
	episodeID := upsertEpisode(t, st, showsLib, seriesID, seasonID, "D2", 2, newest)

	moviesLib := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	movieID := upsertMovie(t, st, moviesLib, "Plain Movie", now.Add(-time.Hour))
	folder := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeFolder, LibraryID: moviesLib, Name: "Plain Folder",
		Path: "/media/movies/Plain Folder", DateCreated: now.Add(-8 * time.Hour),
	})
	boxSet := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeBoxSet, LibraryID: moviesLib, Name: "Plain BoxSet",
		DateCreated: now.Add(-9 * time.Hour),
	})

	single := func(path string) baseItemDto {
		t.Helper()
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
	wantZero := func(what string, got *wireTime) {
		t.Helper()
		if got == nil {
			t.Fatalf("%s: DateLastMediaAdded missing, want the zero time", what)
		}
		if !got.Time.IsZero() {
			t.Fatalf("%s: DateLastMediaAdded = %v, want the zero time", what, got.Time)
		}
	}
	wantAbsent := func(what string, got *wireTime) {
		t.Helper()
		if got != nil {
			t.Fatalf("%s: DateLastMediaAdded = %v, want the member absent", what, got.Time)
		}
	}

	// A series carries the newest episode's date, on both spellings of the
	// read, and Fields does not gate it there.
	for _, path := range []string{
		"/Items/" + string(seriesID),
		"/Items/" + string(seriesID) + "?Fields=Overview",
		"/Users/" + string(user.ID) + "/Items/" + string(seriesID),
	} {
		dto := single(path)
		if dto.DateLastMediaAdded == nil {
			t.Fatalf("%s: DateLastMediaAdded missing from a Series read", path)
		}
		if !dto.DateLastMediaAdded.Time.Equal(newest) {
			t.Fatalf("%s: DateLastMediaAdded = %v, want the newest episode's %v", path, dto.DateLastMediaAdded.Time, newest)
		}
	}

	// The same series in a listing still needs Fields (items.latest.R6), so the
	// two routes disagree on purpose.
	listed := itemByID(t, get, "/Items?parentId="+string(showsLib)+"&recursive=true&includeItemTypes=Series", string(seriesID))
	wantAbsent("a listing without Fields", listed.DateLastMediaAdded)

	// Every other folder reports the zero time.
	wantZero("a Season read", single("/Items/"+string(seasonID)).DateLastMediaAdded)
	wantZero("a plain Folder read", single("/Items/"+string(folder.ID)).DateLastMediaAdded)
	wantZero("a BoxSet read", single("/Items/"+string(boxSet.ID)).DateLastMediaAdded)
	wantZero("a library root read", single("/Items/"+string(moviesLib)).DateLastMediaAdded)
	wantZero("the user's root folder", single("/Items/Root").DateLastMediaAdded)
	wantZero("the all-zero item id", single("/Items/"+zeroGUID).DateLastMediaAdded)
	wantZero("the playlists folder", single("/Items/"+playlistsFolderItemID).DateLastMediaAdded)
	wantZero("the plain folder view", single("/Items/"+foldersViewID).DateLastMediaAdded)

	// Nothing playable and nothing named carries it.
	wantAbsent("an Episode read", single("/Items/"+string(episodeID)).DateLastMediaAdded)
	wantAbsent("a Movie read", single("/Items/"+string(movieID)).DateLastMediaAdded)

	// The user's views are not a listing either: the reference reports the
	// zero time on each of them without Fields (measured).
	resp := get(http.MethodGet, "/Users/"+string(user.ID)+"/Views")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /Users/%s/Views status = %d, want 200", user.ID, resp.StatusCode)
	}
	var views baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&views); err != nil {
		t.Fatalf("decoding the views: %v", err)
	}
	if len(views.Items) == 0 {
		t.Fatal("the views route answered no view to assert on")
	}
	for _, v := range views.Items {
		wantZero("the view "+v.Name, v.DateLastMediaAdded)
	}
}
