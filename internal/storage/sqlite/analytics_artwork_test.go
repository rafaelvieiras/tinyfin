package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// seedAnalyticsArtwork builds a small catalog covering own Primary images,
// an empty stored tag, missing images and the two inherited-image paths
// (Episode -> Series, Audio -> MusicAlbum parent) plus a non-album parent
// that must not be used.
func seedAnalyticsArtwork(t *testing.T) *Store {
	t.Helper()
	st := openTestStore(t)
	ctx := context.Background()
	movies := storage.Library{ID: "lib-art-movies", Name: "Art Movies", CollectionType: storage.CollectionTypeMovies}
	tv := storage.Library{ID: "lib-art-tv", Name: "Art TV", CollectionType: storage.CollectionTypeTVShows}
	music := storage.Library{ID: "lib-art-music", Name: "Art Music", CollectionType: storage.CollectionTypeMusic}
	for _, lib := range []storage.Library{movies, tv, music} {
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	ptrID := func(v storage.ItemID) *storage.ItemID { return &v }
	ptrFloat := func(v float64) *float64 { return &v }
	ptrTicks := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	items := []storage.Item{
		{ID: "art-movie-own", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Own Art Movie",
			Size: 1000, CommunityRating: ptrFloat(8.5), RunTimeTicks: ptrTicks(7200), Path: "/media/secret/own.mkv"},
		{ID: "art-movie-empty", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Empty Tag Movie",
			Size: 900, CommunityRating: ptrFloat(7.0), RunTimeTicks: ptrTicks(3600), Path: "/media/secret/empty.mkv"},
		{ID: "art-movie-none", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "No Art Movie",
			Size: 800, CommunityRating: ptrFloat(6.0), RunTimeTicks: ptrTicks(1800), Path: "/media/secret/none.mkv"},
		{ID: "art-series-own", Type: storage.ItemTypeSeries, LibraryID: tv.ID, Name: "Own Art Series",
			Path: "/media/secret/series"},
		{ID: "art-series-none", Type: storage.ItemTypeSeries, LibraryID: tv.ID, Name: "No Art Series",
			Path: "/media/secret/series-none"},
		{ID: "art-ep-inherit", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "Inherited Episode",
			SeriesID: ptrID("art-series-own"), Size: 500, Path: "/media/secret/ep-inherit.mkv"},
		{ID: "art-ep-own", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "Own Art Episode",
			SeriesID: ptrID("art-series-own"), Size: 400, Path: "/media/secret/ep-own.mkv"},
		{ID: "art-ep-none", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "No Art Episode",
			SeriesID: ptrID("art-series-none"), Size: 300, Path: "/media/secret/ep-none.mkv"},
		{ID: "art-album-own", Type: storage.ItemTypeMusicAlbum, LibraryID: music.ID, Name: "Own Art Album"},
		{ID: "art-artist-own", Type: storage.ItemTypeMusicArtist, LibraryID: music.ID, Name: "Own Art Artist"},
		{ID: "art-audio-inherit", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Inherited Song",
			ParentID: ptrID("art-album-own"), Album: "Own Art Album", AlbumArtist: "Artist One",
			Size: 200, RunTimeTicks: ptrTicks(180), Path: "/media/secret/song-inherit.flac"},
		{ID: "art-audio-own", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Own Art Song",
			ParentID: ptrID("art-album-own"), Album: "Own Art Album", AlbumArtist: "Artist One",
			Size: 150, RunTimeTicks: ptrTicks(120), Path: "/media/secret/song-own.mp3"},
		{ID: "art-audio-none", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "No Art Song",
			Size: 100, RunTimeTicks: ptrTicks(60), Path: "/media/secret/song-none.mp3"},
		{ID: "art-audio-nonalbum", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Artist Parent Song",
			ParentID: ptrID("art-artist-own"), Album: "Wrong Album", Size: 50, RunTimeTicks: ptrTicks(30),
			Path: "/media/secret/song-nonalbum.mp3"},
	}
	for _, item := range items {
		if err := st.UpsertItem(ctx, item); err != nil {
			t.Fatalf("UpsertItem %s: %v", item.ID, err)
		}
	}
	refs := []storage.ImageRef{
		{ItemID: "art-movie-own", Kind: storage.ImageKind("Primary"), Index: 1, Path: "/secret/ignored.jpg", Tag: "ignored-tag"},
		{ItemID: "art-movie-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/own.jpg", Tag: "movie-tag"},
		{ItemID: "art-movie-empty", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/empty.jpg", Tag: ""},
		{ItemID: "art-series-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/series.jpg", Tag: "series-tag"},
		{ItemID: "art-ep-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/ep.jpg", Tag: "ep-own"},
		{ItemID: "art-album-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/album.jpg", Tag: "album-tag"},
		{ItemID: "art-artist-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/artist.jpg", Tag: "artist-tag"},
		{ItemID: "art-audio-own", Kind: storage.ImageKind("Primary"), Index: 0, Path: "/secret/audio.jpg", Tag: "audio-own"},
	}
	for _, ref := range refs {
		if err := st.UpsertImageRef(ctx, ref); err != nil {
			t.Fatalf("UpsertImageRef %s: %v", ref.ItemID, err)
		}
	}
	lastPlayed := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := st.SetPlaystate(ctx, "u1", "art-audio-inherit", storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &lastPlayed}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}
	start := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for i, record := range []storage.PlaybackHistoryRecord{
		{PlaySessionID: "art-ps-episode", ItemID: "art-ep-inherit", StartedAt: start, LastActivityAt: start},
		{PlaySessionID: "art-ps-audio", ItemID: "art-audio-inherit", StartedAt: start.Add(time.Minute), LastActivityAt: start.Add(time.Minute)},
		{PlaySessionID: "art-ps-movie", ItemID: "art-movie-empty", StartedAt: start.Add(2 * time.Minute), LastActivityAt: start.Add(2 * time.Minute)},
		{PlaySessionID: "art-ps-missing", ItemID: "art-missing-item", StartedAt: start.Add(3 * time.Minute), LastActivityAt: start.Add(3 * time.Minute)},
	} {
		if err := st.UpsertPlaybackHistory(ctx, record); err != nil {
			t.Fatalf("UpsertPlaybackHistory %d: %v", i, err)
		}
	}
	return st
}

func TestAnalyticsImageResolutionAcrossCatalogQueries(t *testing.T) {
	st := seedAnalyticsArtwork(t)
	ctx := context.Background()

	// Stale media covers every leaf type, including own, empty-tag, inherited
	// and no-image rows.
	stale, err := st.AnalyticsStale(ctx, storage.AnalyticsStaleFilter{
		Before: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), Limit: 50,
	})
	if err != nil {
		t.Fatalf("AnalyticsStale: %v", err)
	}
	byID := map[storage.ItemID]storage.AnalyticsStaleItem{}
	for _, item := range stale.Items {
		byID[item.ID] = item
	}
	wantTags := map[storage.ItemID]struct {
		tag   string
		owner storage.ItemID
	}{
		"art-movie-own":      {"movie-tag", ""},
		"art-movie-empty":    {"1", ""},
		"art-movie-none":     {"", ""},
		"art-ep-inherit":     {"series-tag", "art-series-own"},
		"art-ep-own":         {"ep-own", ""},
		"art-ep-none":        {"", ""},
		"art-audio-inherit":  {"album-tag", "art-album-own"},
		"art-audio-own":      {"audio-own", ""},
		"art-audio-none":     {"", ""},
		"art-audio-nonalbum": {"", ""},
	}
	for id, want := range wantTags {
		got, ok := byID[id]
		if !ok {
			t.Errorf("stale missing item %s", id)
			continue
		}
		if got.PrimaryImageTag != want.tag || got.ImageItemID != want.owner {
			t.Errorf("stale %s image = (%q, %q), want (%q, %q)", id, got.PrimaryImageTag, got.ImageItemID, want.tag, want.owner)
		}
	}

	extremes, err := st.AnalyticsExtremes(ctx, storage.AnalyticsItemFilter{})
	if err != nil {
		t.Fatalf("AnalyticsExtremes: %v", err)
	}
	if extremes.Largest == nil || extremes.Largest.ID != "art-movie-own" ||
		extremes.Largest.PrimaryImageTag != "movie-tag" || extremes.Largest.ImageItemID != "" {
		t.Fatalf("largest extreme = %+v", extremes.Largest)
	}
	if extremes.Smallest == nil || extremes.Smallest.ID != "art-audio-nonalbum" ||
		extremes.Smallest.PrimaryImageTag != "" || extremes.Smallest.ImageItemID != "" {
		t.Fatalf("smallest extreme = %+v", extremes.Smallest)
	}

	movies, err := st.AnalyticsMovieBlocks(ctx, nil, 10)
	if err != nil {
		t.Fatalf("AnalyticsMovieBlocks: %v", err)
	}
	movieWant := map[storage.ItemID]string{"art-movie-own": "movie-tag", "art-movie-empty": "1", "art-movie-none": ""}
	for _, block := range movies.Items {
		if block.PrimaryImageTag != movieWant[block.ID] || block.ImageItemID != "" {
			t.Errorf("movie block %s image = (%q, %q)", block.ID, block.PrimaryImageTag, block.ImageItemID)
		}
	}

	seriesBlocks, err := st.AnalyticsSeriesBlocks(ctx, nil, 10)
	if err != nil {
		t.Fatalf("AnalyticsSeriesBlocks: %v", err)
	}
	seriesWant := map[storage.ItemID]string{"art-series-own": "series-tag", "art-series-none": ""}
	for _, block := range seriesBlocks.Items {
		if block.PrimaryImageTag != seriesWant[block.ID] || block.ImageItemID != "" {
			t.Errorf("series block %s image = (%q, %q)", block.ID, block.PrimaryImageTag, block.ImageItemID)
		}
	}

	ratings, err := st.AnalyticsRatingScatter(ctx, nil, 10)
	if err != nil {
		t.Fatalf("AnalyticsRatingScatter: %v", err)
	}
	ratingWant := map[storage.ItemID]string{"art-movie-own": "movie-tag", "art-movie-empty": "1", "art-movie-none": ""}
	for _, point := range ratings.Items {
		if point.PrimaryImageTag != ratingWant[point.ID] || point.ImageItemID != "" {
			t.Errorf("rating point %s image = (%q, %q)", point.ID, point.PrimaryImageTag, point.ImageItemID)
		}
	}
}

func TestAnalyticsAudioItemsFieldsOrderingAndFilter(t *testing.T) {
	st := seedAnalyticsArtwork(t)
	ctx := context.Background()
	musicLib := storage.LibraryID("lib-art-music")
	moviesLib := storage.LibraryID("lib-art-movies")

	items, err := st.AnalyticsAudioItems(ctx, &musicLib, 10)
	if err != nil {
		t.Fatalf("AnalyticsAudioItems: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("music audio items = %d, want 4: %+v", len(items), items)
	}
	wantOrder := []storage.ItemID{"art-audio-inherit", "art-audio-own", "art-audio-none", "art-audio-nonalbum"}
	for i, want := range wantOrder {
		if items[i].ID != want {
			t.Fatalf("audio item %d = %s, want %s", i, items[i].ID, want)
		}
	}
	inherit := items[0]
	if inherit.Name != "Inherited Song" || inherit.Album != "Own Art Album" || inherit.AlbumArtist != "Artist One" ||
		inherit.SizeBytes != 200 || inherit.RuntimeTicks != 180*10_000_000 || !inherit.Watched ||
		inherit.PrimaryImageTag != "album-tag" || inherit.ImageItemID != "art-album-own" {
		t.Fatalf("inherited audio item = %+v", inherit)
	}
	own := items[1]
	if own.Watched || own.PrimaryImageTag != "audio-own" || own.ImageItemID != "" {
		t.Fatalf("own-image audio item = %+v", own)
	}
	if items[2].PrimaryImageTag != "" || items[2].ImageItemID != "" || items[2].Watched {
		t.Fatalf("no-art audio item = %+v", items[2])
	}
	if items[3].PrimaryImageTag != "" || items[3].ImageItemID != "" {
		t.Fatalf("non-album parent audio item = %+v", items[3])
	}

	limited, err := st.AnalyticsAudioItems(ctx, &musicLib, 2)
	if err != nil || len(limited) != 2 || limited[0].ID != "art-audio-inherit" || limited[1].ID != "art-audio-own" {
		t.Fatalf("limited audio items = %+v err=%v", limited, err)
	}
	filtered, err := st.AnalyticsAudioItems(ctx, &moviesLib, 10)
	if err != nil || filtered == nil || len(filtered) != 0 {
		t.Fatalf("filtered audio items = %#v err=%v", filtered, err)
	}
	if _, err := st.AnalyticsAudioItems(ctx, &musicLib, 0); err == nil {
		t.Fatal("AnalyticsAudioItems accepted limit 0")
	}
}

func TestPlaybackHistoryResolvesPrimaryImageFields(t *testing.T) {
	st := seedAnalyticsArtwork(t)
	ctx := context.Background()
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	page, err := st.PlaybackHistoryPage(ctx, storage.PlaybackHistoryFilter{
		From: start, To: start.Add(24 * time.Hour), Limit: 10,
	})
	if err != nil {
		t.Fatalf("PlaybackHistoryPage: %v", err)
	}
	if len(page.Items) != 4 {
		t.Fatalf("history rows = %d, want 4", len(page.Items))
	}
	bySession := map[string]storage.PlaybackHistoryRecord{}
	for _, row := range page.Items {
		bySession[row.PlaySessionID] = row
	}
	want := map[string]struct {
		tag   string
		owner storage.ItemID
	}{
		"art-ps-episode": {"series-tag", "art-series-own"},
		"art-ps-audio":   {"album-tag", "art-album-own"},
		"art-ps-movie":   {"1", ""},
		"art-ps-missing": {"", ""},
	}
	for session, expected := range want {
		row, ok := bySession[session]
		if !ok {
			t.Errorf("history missing session %s", session)
			continue
		}
		if row.PrimaryImageTag != expected.tag || row.ImageItemID != expected.owner {
			t.Errorf("history %s image = (%q, %q), want (%q, %q)", session, row.PrimaryImageTag, row.ImageItemID, expected.tag, expected.owner)
		}
	}
}
