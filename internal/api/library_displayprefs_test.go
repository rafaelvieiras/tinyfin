package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// This file covers items.views.R9: every entry of both view routes carries
// DisplayPreferencesId without being asked for it through Fields, keyed on
// the entry's own identifier when the entry is a library root and on the
// entry's kind when it is one of the view entries this server synthesizes.

// TestUserViewsPublishDisplayPreferencesId is items.views.R9. A client that
// resolves a library click from this listing dereferences the member without
// a null check, so an entry without it is not a cosmetic gap.
func TestUserViewsPublishDisplayPreferencesId(t *testing.T) {
	ts, st := newTestServer(t)
	ctx := context.Background()

	var films, series storage.Library
	for i, spec := range []struct {
		name           string
		collectionType storage.CollectionType
	}{
		{"Filmes", storage.CollectionTypeMovies},
		{"Series", storage.CollectionTypeTVShows},
	} {
		lib := storage.Library{
			ID:             storage.LibraryID(fmt.Sprintf("%032x", i+1)),
			Name:           spec.name,
			CollectionType: spec.collectionType,
			Paths:          []string{t.TempDir()},
		}
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary(%q): %v", spec.name, err)
		}
		if spec.name == "Filmes" {
			films = lib
		} else {
			series = lib
		}
	}
	admin := createTestAdminUser(t, st, "root", "rootpass")
	token := loginToken(t, ts.URL, "root", "rootpass")

	// Turning the plain folder view on puts a second synthesized entry
	// (besides the playlists one) among the libraries.
	if err := st.SetSetting(ctx, settingServerConfiguration, `{"EnableFolderView": true}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}

	// A narrow Fields list, or none at all, must not change the answer.
	queries := []string{"", "?Fields=Name", "?Fields=Name&includeHidden=false"}
	for _, route := range []string{
		"/UserViews",
		"/Users/" + string(admin.ID) + "/Views",
	} {
		for _, query := range queries {
			path := route + query
			var page baseItemDtoQueryResult
			if status := getJSON(t, ts.URL, token, path, &page); status != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", path, status)
			}
			// The two libraries, plus the plain folder view; the playlists
			// view joins the list only once a playlist exists, and this
			// server has none.
			if len(page.Items) != 3 {
				t.Fatalf("GET %s answered %d entries, want 3 (Filmes, Folders, Series)", path, len(page.Items))
			}

			seen := make(map[string]string, len(page.Items))
			for _, entry := range page.Items {
				if entry.DisplayPreferencesID == "" {
					t.Errorf("GET %s: entry %q (%s) carries no DisplayPreferencesId", path, entry.Name, entry.Type)
					continue
				}
				if !hex32RE.MatchString(entry.DisplayPreferencesID) {
					t.Errorf("GET %s: entry %q DisplayPreferencesId = %q, want 32 lower-case hex digits and no dashes",
						path, entry.Name, entry.DisplayPreferencesID)
				}
				// The two synthesized views share one bucket; a library owns its own.
				if entry.Type == string(storage.ItemTypeCollectionFolder) {
					if entry.DisplayPreferencesID != entry.ID {
						t.Errorf("GET %s: library %q DisplayPreferencesId = %q, want its own id %q",
							path, entry.Name, entry.DisplayPreferencesID, entry.ID)
					}
				} else if entry.DisplayPreferencesID == entry.ID {
					t.Errorf("GET %s: synthesized view %q keys its bucket on its own id, want its kind's bucket",
						path, entry.Name)
				}
				seen[entry.Name] = entry.DisplayPreferencesID
			}

			if seen["Filmes"] != "" && seen["Filmes"] == seen["Series"] {
				t.Errorf("GET %s: both libraries share the DisplayPreferencesId %q, want one bucket per library",
					path, seen["Filmes"])
			}
			if seen[string(films.Name)] != string(films.ID) || seen[string(series.Name)] != string(series.ID) {
				t.Errorf("GET %s: library buckets = %q/%q, want %q/%q",
					path, seen[films.Name], seen[series.Name], films.ID, series.ID)
			}
			if seen["Folders"] == "" {
				t.Errorf("GET %s: the synthesized folder view carries no DisplayPreferencesId", path)
			}
		}
	}
}
