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

// A tvshows library whose path is the series directory itself: the series row
// hangs off the row of that directory (its name is issue #105).
func TestScanSeriesParentsTheSeriesToTheLibraryRootRow(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"Season 01/S01E01 - One.mp4",
		"Season 01/S01E02 - Two.mp4",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(rel)), "x")
	}
	items, _, _ := scanAll(t, root, storage.CollectionTypeTVShows)
	row := rootRowID("lib-1", root)
	for _, it := range items {
		if it.Type != storage.ItemTypeSeries {
			continue
		}
		if it.ParentID == nil || *it.ParentID != row {
			t.Errorf("series %q: parent = %v, want the library root row", it.Name, it.ParentID)
		}
		return
	}
	t.Errorf("no series cataloged")
}
