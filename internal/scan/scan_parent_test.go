package scan

import (
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// A movies library holding a course: a directory per module with lessons
// inside. Every row the scan creates points at the row of the directory it was
// found in, like the reference: the directory the library names has no parent
// (the reference parents it to the directory above the library, which this
// server does not catalog), and everything below walks up to it
// (items.names.R13).
func TestScanMoviesParentsTheTreeToTheLibraryRootRow(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"Curso/Module 001/1 - Aula.mp4",
		"Curso/Module 001/2 - Aula.mp4",
		"Curso/Module 002/3 - Aula.mp4",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, _, _ := scanAll(t, root, storage.CollectionTypeMovies)
	row := rootRowID("lib-1", root)
	if own, ok := items[filepath.Base(root)]; !ok {
		t.Errorf("the library's own directory is not cataloged")
	} else if own.ParentID != nil {
		t.Errorf("the library's own directory has a parent %q, want none", *own.ParentID)
	}
	curso := items["Curso"]
	if curso.ParentID == nil || *curso.ParentID != row {
		t.Errorf("the top-level folder is not under the library root row: %v", curso.ParentID)
	}
	module := items["Module 001"]
	if module.ParentID == nil || *module.ParentID != curso.ID {
		t.Errorf("the module folder is not under the course folder: %v", module.ParentID)
	}
	// A directory of one lesson is that lesson, and it hangs off the
	// directory holding it, exactly like a lesson inside a directory of
	// several.
	for key, want := range map[string]storage.ItemID{
		"1 - Aula.mp4": module.ID,
		"2 - Aula.mp4": module.ID,
		"3 - Aula.mp4": curso.ID,
	} {
		it, ok := items[key]
		if !ok {
			t.Errorf("%s: not cataloged", key)
			continue
		}
		if it.ParentID == nil || *it.ParentID != want {
			t.Errorf("%s: parent = %v, want %q", key, it.ParentID, want)
		}
	}
}

// A tvshows library whose path is the series directory itself: the series is
// named after that directory, not after the season folder inside it, and the
// series row hangs off the row of the directory (items.names.R14).
func TestScanSeriesNamesTheSeriesAfterALibraryRootThatIsTheSeries(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"Season 01/S01E01 - One.mp4",
		"Season 01/S01E02 - Two.mp4",
		"Season 02/S02E01 - Three.mp4",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, _, _ := scanAll(t, root, storage.CollectionTypeTVShows)
	row := rootRowID("lib-1", root)
	// The series carries the name of the root, and so does the row of the root
	// itself, so it is found by type.
	var series storage.Item
	found := false
	for _, it := range items {
		if it.Type == storage.ItemTypeSeries {
			series, found = it, true
		}
	}
	if !found {
		t.Fatalf("the library root is not cataloged as a series")
	}
	if series.Name != filepath.Base(root) {
		t.Errorf("series name = %q, want %q", series.Name, filepath.Base(root))
	}
	if series.ParentID == nil || *series.ParentID != row {
		t.Errorf("series: parent = %v, want the library root row", series.ParentID)
	}
	for folder, name := range map[string]string{"Season 01": "Season 1", "Season 02": "Season 2"} {
		season, ok := items[folder]
		if !ok {
			t.Errorf("season folder %q: not cataloged", folder)
			continue
		}
		if season.Type != storage.ItemTypeSeason || season.Name != name {
			t.Errorf("%q: cataloged as %v %q, want a season named %q", folder, season.Type, season.Name, name)
		}
		if season.ParentID == nil || *season.ParentID != series.ID {
			t.Errorf("season %q: parent = %v, want the series", name, season.ParentID)
		}
	}
	if one, ok := items["S01E01 - One.mp4"]; !ok {
		t.Errorf("episode: not cataloged")
	} else if season1, ok := items["Season 01"]; ok {
		if one.Type != storage.ItemTypeEpisode {
			t.Errorf("episode: cataloged as %v", one.Type)
		}
		if one.ParentID == nil || *one.ParentID != season1.ID {
			t.Errorf("episode: parent = %v, want the season", one.ParentID)
		}
	}
}

// The ordinary layout still works: the root holds series directories, each with
// its seasons, and nothing at the root looks like a season.
func TestScanSeriesWalksSubfoldersWhenTheRootHoldsNoSeason(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Course Show", "Season 01", "S01E01 - One.mp4"), "x")
	items, _, _ := scanAll(t, root, storage.CollectionTypeTVShows)
	if _, ok := items["Course Show"]; !ok {
		t.Errorf("the series folder is not cataloged as a series")
	}
	if it, ok := items[filepath.Base(root)]; ok && it.Type == storage.ItemTypeSeries {
		t.Errorf("the root was cataloged as a series")
	}
}

// A root that only holds episode files is not a series directory: the reference
// catalogs it as a plain folder and leaves the episodes without a parent.
func TestScanSeriesDoesNotTakeARootOfLooseEpisodesAsASeries(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "S01E01 - Loose.mp4"), "x")
	items, _, _ := scanAll(t, root, storage.CollectionTypeTVShows)
	for _, it := range items {
		if it.Type == storage.ItemTypeSeries {
			t.Errorf("a root of loose episodes was cataloged as series %q", it.Name)
		}
	}
}

