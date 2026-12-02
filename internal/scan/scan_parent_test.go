package scan

import (
	"context"
	"path/filepath"
	"sort"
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
	_, _, st := scanAll(t, root, storage.CollectionTypeTVShows)
	row := rootRowID("lib-1", root)
	// The series carries the name of the root, and so does the row of the root
	// itself, so the rows are read by type and name: the helper that keys items
	// by their file name would keep only one of the two.
	items := scanAllRows(t, st)
	series, ok := items["Series|"+filepath.Base(root)]
	if !ok {
		t.Fatalf("the library root is not cataloged as a series")
	}
	_ = ok
	if series.Name != filepath.Base(root) {
		t.Errorf("series name = %q, want %q", series.Name, filepath.Base(root))
	}
	if series.ParentID == nil || *series.ParentID != row {
		t.Errorf("series: parent = %v, want the library root row", series.ParentID)
	}
	for folder, name := range map[string]string{"Season 01": "Season 1", "Season 02": "Season 2"} {
		season, ok := items["Season|"+name]
		if !ok {
			t.Errorf("season folder %q: not cataloged as %q", folder, name)
			continue
		}
		if season.ParentID == nil || *season.ParentID != series.ID {
			t.Errorf("season %q: parent = %v, want the series", name, season.ParentID)
		}
	}
	season1, ok := items["Season|Season 1"]
	if !ok {
		t.Fatalf("season 1: not cataloged")
	}
	one, ok := items["Episode|S01E01 - One"]
	if !ok {
		t.Fatalf("episode: not cataloged, got %v", scanRowKeys(items))
	}
	if one.ParentID == nil || *one.ParentID != season1.ID {
		t.Errorf("episode: parent = %v, want the season", one.ParentID)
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

// scanAllRows reads every row of the library the helper scanned, keyed by
// "Type|Name": the series of a library whose path is the series directory has
// the same name as the row of that directory, and a map keyed by file name
// keeps only one of the two.
func scanAllRows(t *testing.T, st storage.Store) map[string]storage.Item {
	t.Helper()
	libID := storage.LibraryID("lib-1")
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{LibraryID: &libID, Limit: 1000})
	if err != nil {
		t.Fatalf("QueryItems: %v", err)
	}
	out := map[string]storage.Item{}
	for _, it := range page.Items {
		out[string(it.Type)+"|"+it.Name] = it
	}
	return out
}

// scanRowKeys lists the keys scanAllRows returns, for a failure message.
func scanRowKeys(items map[string]storage.Item) []string {
	out := make([]string, 0, len(items))
	for k := range items {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// A root whose folders are spelled "Series 1", "Series 2" is not a series
// directory: the reference reads those as series names, not as seasons.
func TestScanSeriesDoesNotTakeARootOfSeriesNumberedFoldersAsASeries(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"Series 01/S01E01 - One.mp4", "Series 02/S02E01 - Two.mp4"} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, _, _ := scanAll(t, root, storage.CollectionTypeTVShows)
	for _, it := range items {
		if it.Type != storage.ItemTypeSeries {
			continue
		}
		if it.Path != filepath.Join(root, "Series 01") && it.Path != filepath.Join(root, "Series 02") {
			t.Errorf("series %q came from %q, want one per folder of the root", it.Name, it.Path)
		}
	}
	if _, ok := items["Series 01"]; !ok {
		t.Errorf("the folder Series 01 is not cataloged as a series")
	}
	if _, ok := items["Series 02"]; !ok {
		t.Errorf("the folder Series 02 is not cataloged as a series")
	}
}
