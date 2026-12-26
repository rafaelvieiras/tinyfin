package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func seedSegmentItem(t *testing.T, st *Store) storage.ItemID {
	t.Helper()
	ctx := context.Background()
	lib := storage.Library{ID: "lib-seg", Name: "Movies", CollectionType: storage.CollectionTypeMovies}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	id := storage.ItemID(newID())
	if err := st.UpsertItem(ctx, storage.Item{
		ID: id, Type: storage.ItemTypeMovie, LibraryID: lib.ID, Name: "Film",
		DateCreated: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}
	return id
}

func TestMediaSegmentStoreReplaceListAndCascade(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	itemID := seedSegmentItem(t, st)

	if ok, err := st.ItemHasMediaSegments(ctx, itemID); err != nil || ok {
		t.Fatalf("ItemHasMediaSegments empty = %v, %v", ok, err)
	}
	segs := []storage.MediaSegment{
		{ID: "b", ItemID: itemID, Type: storage.SegmentTypeIntro, StartTicks: 0, EndTicks: 100, Provider: "Chapter Segments Provider"},
		{ID: "a", ItemID: itemID, Type: storage.SegmentTypeOutro, StartTicks: 200, EndTicks: 300, Provider: "Chapter Segments Provider"},
		{ID: "c", ItemID: itemID, Type: storage.SegmentTypePreview, StartTicks: 50, EndTicks: 60, Provider: "Other Provider"},
	}
	if err := st.ReplaceMediaSegments(ctx, itemID, "Chapter Segments Provider", segs[:2]); err != nil {
		t.Fatalf("ReplaceMediaSegments: %v", err)
	}
	if err := st.ReplaceMediaSegments(ctx, itemID, "Other Provider", segs[2:]); err != nil {
		t.Fatalf("ReplaceMediaSegments other: %v", err)
	}
	all, err := st.ListMediaSegments(ctx, itemID)
	if err != nil {
		t.Fatalf("ListMediaSegments: %v", err)
	}
	if len(all) != 3 || all[0].ID != "b" || all[1].ID != "c" || all[2].ID != "a" {
		t.Fatalf("ordered segments = %+v", all)
	}
	provider, err := st.ListMediaSegmentsForProvider(ctx, itemID, "Chapter Segments Provider")
	if err != nil || len(provider) != 2 || provider[1].ID != "a" {
		t.Fatalf("provider segments = %+v, %v", provider, err)
	}
	if ok, err := st.ItemHasMediaSegments(ctx, itemID); err != nil || !ok {
		t.Fatalf("ItemHasMediaSegments = %v, %v", ok, err)
	}

	// Replacing with a shorter set removes the provider's old rows only.
	if err := st.ReplaceMediaSegments(ctx, itemID, "Chapter Segments Provider", []storage.MediaSegment{
		{ID: "d", Type: storage.SegmentTypeIntro, StartTicks: 0, EndTicks: 100, Provider: "Chapter Segments Provider"},
	}); err != nil {
		t.Fatalf("ReplaceMediaSegments second: %v", err)
	}
	all, _ = st.ListMediaSegments(ctx, itemID)
	if len(all) != 2 || all[0].ID != "d" || all[1].ID != "c" {
		t.Fatalf("after replace = %+v", all)
	}
	// Empty set removes the provider's remaining rows.
	if err := st.ReplaceMediaSegments(ctx, itemID, "Chapter Segments Provider", nil); err != nil {
		t.Fatalf("ReplaceMediaSegments empty: %v", err)
	}
	all, _ = st.ListMediaSegments(ctx, itemID)
	if len(all) != 1 || all[0].Provider != "Other Provider" {
		t.Fatalf("after empty replace = %+v", all)
	}
	// Deleting the item cascades to its segments.
	if err := st.DeleteItem(ctx, itemID); err != nil {
		t.Fatalf("DeleteItem: %v", err)
	}
	all, _ = st.ListMediaSegments(ctx, itemID)
	if len(all) != 0 {
		t.Fatalf("segments after delete = %+v", all)
	}
}

func TestSegmentTypeNames(t *testing.T) {
	for i, name := range []string{"Unknown", "Commercial", "Preview", "Recap", "Outro", "Intro"} {
		got := storage.SegmentType(i)
		if got.String() != name {
			t.Errorf("SegmentType(%d).String() = %q, want %q", i, got.String(), name)
		}
		parsed, ok := storage.ParseSegmentTypeName(name)
		if !ok || parsed != got {
			t.Errorf("ParseSegmentTypeName(%q) = %v, %v", name, parsed, ok)
		}
	}
	if _, ok := storage.ParseSegmentTypeName("Bogus"); ok {
		t.Fatal("ParseSegmentTypeName(Bogus) succeeded")
	}
	if storage.SegmentType(99).String() != "Unknown" {
		t.Fatal("out-of-range String() not Unknown")
	}
}
