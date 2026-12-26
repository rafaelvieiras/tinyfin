package mediasegments

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestGeneratorExtractsReplacesAndClears(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	defer st.Close()

	lib := storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	disabledLib := storage.Library{
		ID: "lib-disabled", Name: "Disabled", CollectionType: storage.CollectionTypeMovies,
		LibraryOptions: []byte(`{"DisabledMediaSegmentProviders":["Chapter Segments Provider"]}`),
	}
	if err := st.UpsertLibrary(ctx, disabledLib); err != nil {
		t.Fatalf("UpsertLibrary disabled: %v", err)
	}
	media := filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(media, []byte("fake"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	runtime := int64(1000)
	item := storage.Item{
		ID: "movie1", Type: storage.ItemTypeMovie, LibraryID: lib.ID, Name: "Movie",
		Path: media, RunTimeTicks: &runtime,
		Chapters: []storage.ChapterRef{
			{StartTicks: 0, Name: "Opening"},
			{StartTicks: 100, Name: "Commentary"},
			{StartTicks: 200, Name: "Credits"},
		},
		DateCreated: time.Now().UTC(),
	}
	if err := st.UpsertItem(ctx, item); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}
	disabledItem := item
	disabledItem.ID = "movie2"
	disabledItem.LibraryID = disabledLib.ID
	if err := st.UpsertItem(ctx, disabledItem); err != nil {
		t.Fatalf("UpsertItem disabled: %v", err)
	}

	gen := New(st, nil)
	gen.RunTask([]storage.Library{lib, disabledLib})
	gen.Wait()
	if gen.TaskRunning() {
		t.Fatal("task still running after Wait")
	}
	if gen.TaskLast().Start.IsZero() || gen.TaskLast().Cancelled {
		t.Fatalf("TaskLast = %+v", gen.TaskLast())
	}
	segs, err := st.ListMediaSegments(ctx, item.ID)
	if err != nil {
		t.Fatalf("ListMediaSegments: %v", err)
	}
	if len(segs) != 2 {
		t.Fatalf("segments = %+v, want 2", segs)
	}
	if segs[0].Type != storage.SegmentTypeIntro || segs[0].StartTicks != 0 || segs[0].EndTicks != 100 ||
		segs[0].Provider != ProviderName || segs[0].ID == "" {
		t.Fatalf("first segment = %+v", segs[0])
	}
	if segs[1].Type != storage.SegmentTypeOutro || segs[1].StartTicks != 200 || segs[1].EndTicks != 1000 {
		t.Fatalf("second segment = %+v", segs[1])
	}
	if segs, _ := st.ListMediaSegments(ctx, disabledItem.ID); len(segs) != 0 {
		t.Fatalf("disabled library got segments: %+v", segs)
	}

	// Unchanged input preserves ids.
	ids := []string{segs[0].ID, segs[1].ID}
	gen.RunTask([]storage.Library{lib})
	gen.Wait()
	segs, _ = st.ListMediaSegments(ctx, item.ID)
	if len(segs) != 2 || segs[0].ID != ids[0] || segs[1].ID != ids[1] {
		t.Fatalf("ids changed after unchanged run: %+v", segs)
	}

	// Removed chapters replace the provider's rows with an empty set; a new
	// row id is minted when content changes.
	item.Chapters = nil
	if err := st.UpsertItem(ctx, item); err != nil {
		t.Fatalf("UpsertItem updated: %v", err)
	}
	gen.RunTask([]storage.Library{lib})
	gen.Wait()
	if segs, _ := st.ListMediaSegments(ctx, item.ID); len(segs) != 0 {
		t.Fatalf("segments after chapters removed = %+v", segs)
	}

	// A missing file is skipped and leaves existing rows alone.
	old := []storage.MediaSegment{{
		ID: "keep", ItemID: item.ID, Type: storage.SegmentTypeIntro, StartTicks: 0, EndTicks: 10, Provider: ProviderName,
	}}
	if err := st.ReplaceMediaSegments(ctx, item.ID, ProviderName, old); err != nil {
		t.Fatalf("ReplaceMediaSegments seed: %v", err)
	}
	if err := os.Remove(media); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	gen.RunTask([]storage.Library{lib})
	gen.Wait()
	if segs, _ := st.ListMediaSegments(ctx, item.ID); len(segs) != 1 || segs[0].ID != "keep" {
		t.Fatalf("missing file changed rows: %+v", segs)
	}
}
