package scan

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TestScanMusicArtistFoldersAreDetectedByContent covers music.scan.R8: a
// folder inside a music library is an artist folder when it holds albums, not
// when it sits at a fixed depth. The reference decides by content — a folder
// whose subfolders are albums is an artist, and a folder of artists is a plain
// folder — so a library laid out as Artist/<album> and one laid out as
// Artists/<artist>/<album> both produce the same artist items, each carrying
// the artwork of its own folder.
func TestScanMusicArtistFoldersAreDetectedByContent(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"Artists/folder.jpg",
		"Artists/A Artist/folder.jpg",
		"Artists/A Artist/logo.png",
		"Artists/A Artist/Album One (2020)/01 - Track.mp3",
		"Artists/B Artist/Album Two/01 - Track.mp3",
		"Compilations/Mixed Hits/01 - Song.mp3",
		"Loose Album/01 - Song.mp3",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, _, st := scanAll(t, root, storage.CollectionTypeMusic)

	type want struct {
		typ     storage.ItemType
		parent  string
		hasPath bool
	}
	cases := map[string]want{
		"Artists":          {storage.ItemTypeFolder, "", true},
		"A Artist":         {storage.ItemTypeMusicArtist, "Artists", true},
		"B Artist":         {storage.ItemTypeMusicArtist, "Artists", true},
		"Compilations":     {storage.ItemTypeMusicArtist, "", true},
		"Album One (2020)": {storage.ItemTypeMusicAlbum, "A Artist", true},
		"Album Two":        {storage.ItemTypeMusicAlbum, "B Artist", true},
		"Mixed Hits":       {storage.ItemTypeMusicAlbum, "Compilations", true},
		"Loose Album":      {storage.ItemTypeMusicAlbum, "", true},
	}
	for key, w := range cases {
		it, ok := items[key]
		if !ok {
			t.Errorf("%s: not cataloged", key)
			continue
		}
		if it.Type != w.typ {
			t.Errorf("%s: type = %s, want %s", key, it.Type, w.typ)
		}
		if w.parent != "" {
			p, ok := items[w.parent]
			if !ok {
				t.Errorf("%s: parent %q not cataloged", key, w.parent)
				continue
			}
			if it.ParentID == nil || *it.ParentID != p.ID {
				t.Errorf("%s: parent = %v, want %s", key, it.ParentID, w.parent)
			}
		}
	}

	// The artwork of an artist folder is the artist's artwork: folder.jpg is
	// its picture and logo.png its logo, the same slots a plain folder gets.
	artist := items["A Artist"]
	primary, err := st.GetImageRefs(context.Background(), artist.ID, "Primary")
	if err != nil {
		t.Fatalf("GetImageRefs(Primary): %v", err)
	}
	if len(primary) != 1 || filepath.Base(primary[0].Path) != "folder.jpg" {
		t.Errorf("Primary refs = %v, want the artist's folder.jpg", primary)
	}
	logo, err := st.GetImageRefs(context.Background(), artist.ID, "Logo")
	if err != nil {
		t.Fatalf("GetImageRefs(Logo): %v", err)
	}
	if len(logo) != 1 || filepath.Base(logo[0].Path) != "logo.png" {
		t.Errorf("Logo refs = %v, want the artist's logo.png", logo)
	}

	// A folder artist takes the place of the artist a track tag would create,
	// so the library holds one item per name and no empty duplicate.
	libID := storage.LibraryID("lib-1")
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{
		LibraryID: &libID, IncludeExtras: true, Limit: 1000,
	})
	if err != nil {
		t.Fatalf("QueryItems: %v", err)
	}
	named := 0
	for _, it := range page.Items {
		if it.Name == "A Artist" {
			named++
		}
	}
	if named != 1 {
		t.Errorf("items named %q = %d, want 1", "A Artist", named)
	}
}

// TestScanMusicDropsTheVirtualArtistAFolderNowBacks covers the migration case:
// a library whose artists were synthesized from track tags (no folder of their
// own) gains artist folders, so the empty stand-ins have to go — one artist per
// name, the folder one, with its artwork.
func TestScanMusicDropsTheVirtualArtistAFolderNowBacks(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"Artists/Moby/folder.jpg",
		"Artists/Moby/Play (1999)/01 - Honey.mp3",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, s, st := scanAll(t, root, storage.CollectionTypeMusic)
	artist, ok := items["Moby"]
	if !ok {
		t.Fatal("Moby: not cataloged")
	}
	if artist.Type != storage.ItemTypeMusicArtist {
		t.Fatalf("Moby: type = %s, want MusicArtist", artist.Type)
	}

	// The stand-in a previous scan left for the same name: no folder, so the
	// folder artist is the only real one.
	libID := storage.LibraryID("lib-1")
	stale := storage.Item{
		ID: VirtualArtistID(libID, "Moby"), Type: storage.ItemTypeMusicArtist, LibraryID: libID,
		Name: "Moby", SortName: "Moby", ExtraType: storage.ExtraTypeVirtualArtist,
	}
	if err := st.UpsertItem(context.Background(), stale); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}

	lib := storage.Library{ID: libID, Name: "Lib", CollectionType: storage.CollectionTypeMusic, Paths: []string{root}}
	if _, err := s.ScanLibrary(context.Background(), lib); err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{LibraryID: &libID, IncludeExtras: true, Limit: 100})
	if err != nil {
		t.Fatalf("QueryItems: %v", err)
	}
	names := 0
	for _, it := range page.Items {
		if it.Name == "Moby" {
			names++
			if it.ExtraType == storage.ExtraTypeVirtualArtist {
				t.Errorf("the empty stand-in for %q outlived the folder artist", "Moby")
			}
		}
	}
	if names != 1 {
		t.Errorf("items named %q = %d, want 1", "Moby", names)
	}

	// The drop does not wait for a whole-library pass: a stand-in that comes
	// back (an interrupted pass, a resume) is removed by the sync alone.
	if err := st.UpsertItem(context.Background(), stale); err != nil {
		t.Fatalf("UpsertItem (again): %v", err)
	}
	s.syncVirtualArtists(context.Background(), lib)
	if _, err := st.GetItem(context.Background(), stale.ID); err == nil {
		t.Errorf("syncVirtualArtists kept the stand-in for %q", "Moby")
	}
}
