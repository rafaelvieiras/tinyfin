package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TestRefreshItemReprobesMediaFile covers the reference behavior verified
// against a running server: the per-item metadata refresh re-probes the
// local media file, so chapters and streams changed on disk (a replaced
// episode, edited MKV chapters) replace the stored values of an item that
// was already cataloged.
func TestRefreshItemReprobesMediaFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "Shows")
	writeFile(t, filepath.Join(root, "Example Show (2001)", "Season 01", "Example Show - S01E01 - Chapter Story.mkv"), "old media bytes")

	state := filepath.Join(dir, "chapters.json")
	if err := os.WriteFile(state, []byte(`[{"start_time":"0.000000","tags":{"title":"Old Intro"}}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(dir, "calls")
	script := filepath.Join(dir, "ffprobe")
	body := "#!/bin/sh\n" +
		"for a; do f=$a; done\n" +
		"echo x >> " + counter + "\n" +
		"printf '{\"streams\":[{\"codec_type\":\"video\",\"codec_name\":\"h264\",\"width\":640,\"height\":360}],\"format\":{\"duration\":\"12.5\"},\"chapters\":'\n" +
		"cat " + state + "\n" +
		"printf '}\\n'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	st := newTestStore(t)
	s := New(st, nil, Config{FFprobePath: script})
	lib := storage.Library{ID: "lib-tv", Name: "Shows", CollectionType: storage.CollectionTypeTVShows, Paths: []string{root}}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatalf("ScanLibrary: %v", err)
	}
	page, err := st.QueryItems(ctx, storage.ItemFilter{LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeEpisode}, Limit: 5})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("episodes = %+v, %v", page.Items, err)
	}
	ep := page.Items[0]
	if len(ep.Chapters) != 1 || ep.Chapters[0].Name != "Old Intro" {
		t.Fatalf("initial chapters = %+v, want Old Intro", ep.Chapters)
	}

	// Replace the file and its chapter list on disk, then refresh the item.
	writeFile(t, ep.Path, "new media bytes with a different size")
	if err := os.WriteFile(state, []byte(`[{"start_time":"0.000000","tags":{"title":"Opening Two"}},{"start_time":"10.000000","tags":{"title":"Credits Two"}}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	before := probeCalls(t, counter)
	if err := s.RefreshItem(ctx, ep.ID, false); err != nil {
		t.Fatalf("RefreshItem: %v", err)
	}
	after, err := st.GetItem(ctx, ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Chapters) != 2 || after.Chapters[0].Name != "Opening Two" || after.Chapters[1].Name != "Credits Two" {
		t.Fatalf("chapters after RefreshItem = %+v, want the file's new chapters", after.Chapters)
	}
	if after.Chapters[1].StartTicks != 100_000_000 {
		t.Errorf("second chapter StartTicks = %d, want 100000000", after.Chapters[1].StartTicks)
	}
	if got := probeCalls(t, counter); got != before+1 {
		t.Fatalf("ffprobe calls during RefreshItem = %d, want 1", got-before)
	}

	// The refresh records the fresh probe alongside the item, so the next
	// incremental scan trusts the new signature instead of probing again.
	before = probeCalls(t, counter)
	stats, err := s.ScanLibrary(ctx, lib)
	if err != nil {
		t.Fatalf("ScanLibrary after refresh: %v", err)
	}
	if stats.ItemsSkipped != 1 || probeCalls(t, counter) != before {
		t.Fatalf("scan after refresh re-probed unchanged file: stats=%+v calls=%d/%d", stats, probeCalls(t, counter), before)
	}

	// An explicit item refresh re-probes even when the file's own (size,
	// mtime) signature is unchanged: chapter metadata edited in place must
	// not stay at the stored value.
	if err := os.WriteFile(state, []byte(`[{"start_time":"0.000000","tags":{"title":"Edited In Place"}}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	before = probeCalls(t, counter)
	if err := s.RefreshItem(ctx, ep.ID, false); err != nil {
		t.Fatalf("second RefreshItem: %v", err)
	}
	after, _ = st.GetItem(ctx, ep.ID)
	if len(after.Chapters) != 1 || after.Chapters[0].Name != "Edited In Place" {
		t.Fatalf("chapters after second RefreshItem = %+v, want Edited In Place", after.Chapters)
	}
	if probeCalls(t, counter) != before+1 {
		t.Fatalf("second RefreshItem reused the scan signature instead of probing fresh")
	}
}

func TestRefreshItemProbeFailureKeepsStoredMediaInfo(t *testing.T) {
	root := t.TempDir()
	video := filepath.Join(root, "Movies", "Example (2001)", "movie.mkv")
	writeFile(t, video, "old bytes")
	ctx := context.Background()
	st := newTestStore(t)
	s := New(st, nil, Config{})
	lib := storage.Library{ID: "lib-movies", Name: "Movies", CollectionType: storage.CollectionTypeMovies, Paths: []string{root}}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	page, _ := st.QueryItems(ctx, storage.ItemFilter{LibraryID: &lib.ID, ItemTypes: []storage.ItemType{storage.ItemTypeMovie}, Limit: 5})
	item := page.Items[0]
	item.Chapters = []storage.ChapterRef{{StartTicks: 0, Name: "Keep Me"}}
	if err := st.UpsertItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	// Missing file: the refresh is not allowed to wipe already stored data.
	if err := os.Remove(item.Path); err != nil {
		t.Fatal(err)
	}
	if err := s.RefreshItem(ctx, item.ID, false); err != nil {
		t.Fatalf("RefreshItem: %v", err)
	}
	after, _ := st.GetItem(ctx, item.ID)
	if len(after.Chapters) != 1 || after.Chapters[0].Name != "Keep Me" {
		t.Fatalf("chapters after refresh with missing file = %+v, want stored chapter kept", after.Chapters)
	}
	if strings.TrimSpace(after.Name) == "" {
		t.Fatal("refresh lost the item name")
	}
}
