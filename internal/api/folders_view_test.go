package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// This file covers items.views.R8: the plain folder view the reference adds
// to both view routes once the administrator switches EnableFolderView on
// ("Display a folder view to show plain media folders"), and what its
// listing answers.

// getJSON reads one route with the token and decodes the body into v.
func getJSON(t *testing.T, base, token, path string, v any) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if v != nil {
		if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
	}
	return resp.StatusCode
}

// TestFoldersViewIsListedOnlyWhenTheSettingIsOn is items.views.R8: with the
// setting off nothing changes; with it on a Folders view joins both view
// routes, and it lists the libraries the caller may read plus the playlists
// folder whether or not there is a playlist to open.
func TestFoldersViewIsListedOnlyWhenTheSettingIsOn(t *testing.T) {
	ts, st := newTestServer(t)
	ctx := context.Background()
	for i, name := range []string{"Filmes", "Series"} {
		lib := storage.Library{
			ID:             storage.LibraryID(fmt.Sprintf("%032x", i+1)),
			Name:           name,
			CollectionType: storage.CollectionTypeMovies,
			Paths:          []string{t.TempDir()},
		}
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary(%q): %v", name, err)
		}
	}
	admin := createTestAdminUser(t, st, "root", "rootpass")
	token := loginToken(t, ts.URL, "root", "rootpass")

	// A fresh install: the libraries, and no folder view.
	names, status := libraryNames(t, ts.URL, token, "/UserViews")
	if status != http.StatusOK || fmt.Sprint(names) != "[Filmes Series]" {
		t.Fatalf("views with the setting off = %v (%d), want [Filmes Series]", names, status)
	}

	// The dashboard's "Display a folder view" is turned on.
	if err := st.SetSetting(ctx, settingServerConfiguration, `{"EnableFolderView": true}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}

	// Both view routes list it, in name order among the libraries.
	for _, route := range []string{"/UserViews", "/Users/" + string(admin.ID) + "/Views"} {
		names, status = libraryNames(t, ts.URL, token, route)
		if status != http.StatusOK || fmt.Sprint(names) != "[Filmes Folders Series]" {
			t.Fatalf("%s with the setting on = %v (%d), want [Filmes Folders Series]", route, names, status)
		}
	}

	// The view itself answers the reference's shape.
	var view baseItemDto
	if status := getJSON(t, ts.URL, token, "/Items/"+foldersViewID, &view); status != http.StatusOK {
		t.Fatalf("GET /Items/{folders view} status = %d, want 200", status)
	}
	if view.Name != "Folders" || view.CollectionType != "folders" || view.Type != string(storage.ItemTypeUserView) || !view.IsFolder || view.ParentID != "" {
		t.Fatalf("folders view = %+v, want a parentless folder named Folders of collection type folders", view)
	}

	// Its listing answers the library roots and the playlists folder, and
	// Recursive changes nothing: the view is a container of the roots, not
	// a walk of the catalog.
	for _, recursive := range []string{"false", "true"} {
		var page baseItemDtoQueryResult
		path := "/Items?ParentId=" + foldersViewID + "&Recursive=" + recursive + "&Limit=50"
		if status := getJSON(t, ts.URL, token, path, &page); status != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, status)
		}
		got := make([]string, 0, len(page.Items))
		for _, it := range page.Items {
			got = append(got, it.Name+"="+it.Type)
		}
		want := "[Filmes=CollectionFolder Series=CollectionFolder Playlists=ManualPlaylistsFolder]"
		if fmt.Sprint(got) != want {
			t.Fatalf("children of the folders view (Recursive=%s) = %v, want %s", recursive, got, want)
		}
	}
}

// TestFoldersViewHonoursTheLibraryPolicy is items.views.R8: the view lists
// only the libraries the caller may read, the same restriction the libraries
// themselves answer with.
func TestFoldersViewHonoursTheLibraryPolicy(t *testing.T) {
	ts, st := newTestServer(t)
	ctx := context.Background()
	var films storage.Library
	for i, name := range []string{"Filmes", "Series"} {
		lib := storage.Library{
			ID:             storage.LibraryID(fmt.Sprintf("%032x", i+1)),
			Name:           name,
			CollectionType: storage.CollectionTypeMovies,
			Paths:          []string{t.TempDir()},
		}
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary(%q): %v", name, err)
		}
		if name == "Filmes" {
			films = lib
		}
	}
	createTestAdminUser(t, st, "root", "rootpass")
	restricted := createTestUser(t, st, "restricted", "restrictedpass")
	policy, err := json.Marshal(map[string]any{"EnableAllFolders": false, "EnabledFolders": []string{string(films.ID)}})
	if err != nil {
		t.Fatalf("marshal policy: %v", err)
	}
	restricted.Policy = string(policy)
	if err := st.UpdateUser(ctx, restricted); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if err := st.SetSetting(ctx, settingServerConfiguration, `{"EnableFolderView": true}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	token := loginToken(t, ts.URL, "restricted", "restrictedpass")

	var page baseItemDtoQueryResult
	if status := getJSON(t, ts.URL, token, "/Items?ParentId="+foldersViewID+"&Recursive=false&Limit=50", &page); status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	got := make([]string, 0, len(page.Items))
	for _, it := range page.Items {
		got = append(got, it.Name)
	}
	if fmt.Sprint(got) != "[Filmes Playlists]" {
		t.Fatalf("children for a restricted user = %v, want [Filmes Playlists]", got)
	}
}
