package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func insightsTestStore(t *testing.T) *Store {
	t.Helper()
	st := openTestStore(t)
	ctx := context.Background()
	movies := storage.Library{ID: "lib-movies", Name: "Movies", CollectionType: storage.CollectionTypeMovies}
	tv := storage.Library{ID: "lib-tv", Name: "TV", CollectionType: storage.CollectionTypeTVShows}
	music := storage.Library{ID: "lib-music", Name: "Music", CollectionType: storage.CollectionTypeMusic}
	for _, lib := range []storage.Library{movies, tv, music} {
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	ptrInt := func(v int) *int { return &v }
	ptrFloat := func(v float64) *float64 { return &v }
	ptrTicks := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	ptrID := func(v storage.ItemID) *storage.ItemID { return &v }
	fullHD, fullHDH := 1920, 1080
	hd, hdH := 1280, 720
	items := []storage.Item{
		{ID: "movie-big", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Big Movie",
			Size: 3000, Container: "mkv", ProductionYear: ptrInt(2020), CommunityRating: ptrFloat(8.5),
			RunTimeTicks: ptrTicks(7200),
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
				{Type: storage.StreamTypeAudio, Codec: "aac"},
			}},
		{ID: "movie-small", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Small Movie",
			Size: 1000, Container: "mp4", ProductionYear: ptrInt(1999), CommunityRating: ptrFloat(6.0),
			RunTimeTicks: ptrTicks(3600),
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &hd, Height: &hdH},
				{Type: storage.StreamTypeAudio, Codec: "ac3"},
			}},
		{ID: "movie-unrated", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Unrated Movie",
			Size: 500, Container: "avi", ProductionYear: ptrInt(1985),
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
			}},
		{ID: "series-a", Type: storage.ItemTypeSeries, LibraryID: tv.ID, Name: "Show A",
			CommunityRating: ptrFloat(8.0)},
		{ID: "series-b", Type: storage.ItemTypeSeries, LibraryID: tv.ID, Name: "Show B",
			CommunityRating: ptrFloat(7.0)},
		{ID: "ep-a1", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "A1",
			SeriesID: ptrID("series-a"), SeasonID: ptrID("season-a1"), Size: 1000,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH}}},
		{ID: "ep-a2", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "A2",
			SeriesID: ptrID("series-a"), SeasonID: ptrID("season-a1"), Size: 500,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH}}},
		{ID: "ep-a3", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "A3",
			SeriesID: ptrID("series-a"), SeasonID: ptrID("season-a2"), Size: 200,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &hd, Height: &hdH}}},
		{ID: "ep-b1", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "B1",
			SeriesID: ptrID("series-b"), SeasonID: ptrID("season-b1"), Size: 2000,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "h264", Width: &hd, Height: &hdH}}},
		{ID: "song-1", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Song One",
			Size: 50, Container: "FLAC", ProductionYear: ptrInt(2010), Genres: []string{"Rock"},
			RunTimeTicks: ptrTicks(180)},
		{ID: "song-2", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Song Two",
			Size: 30, Container: "mp3", ProductionYear: ptrInt(1999), Genres: []string{"Jazz"},
			RunTimeTicks: ptrTicks(120)},
		{ID: "trailer", Type: storage.ItemTypeTrailer, LibraryID: movies.ID, Name: "Trailer",
			ExtraType: storage.ExtraTypeTrailer, Size: 9999},
	}
	for i := range items {
		if err := st.UpsertItem(ctx, items[i]); err != nil {
			t.Fatalf("UpsertItem %s: %v", items[i].ID, err)
		}
	}
	if err := st.SetPlaystate(ctx, "u1", "movie-big", storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate movie: %v", err)
	}
	if err := st.SetPlaystate(ctx, "u1", "ep-a1", storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate episode: %v", err)
	}
	if err := st.SetPlaystate(ctx, "u1", "song-1", storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate song: %v", err)
	}
	return st
}

func TestAnalyticsMovieSeriesAndRatingInsightsQueries(t *testing.T) {
	st := insightsTestStore(t)
	ctx := context.Background()
	moviesLib := storage.LibraryID("lib-movies")
	tvLib := storage.LibraryID("lib-tv")

	blocks, err := st.AnalyticsMovieBlocks(ctx, nil, 2)
	if err != nil {
		t.Fatalf("AnalyticsMovieBlocks: %v", err)
	}
	if blocks.Total != 3 || blocks.TotalBytes != 4500 || len(blocks.Items) != 2 {
		t.Fatalf("movie blocks = %+v", blocks)
	}
	first, second := blocks.Items[0], blocks.Items[1]
	if first.ID != "movie-big" || first.Name != "Big Movie" || first.SizeBytes != 3000 ||
		first.Resolution != "1920x1080" || first.VideoCodec != "h264" || !first.Watched ||
		first.LibraryName != "Movies" {
		t.Fatalf("first movie block = %+v", first)
	}
	if second.ID != "movie-small" || second.SizeBytes != 1000 || second.Resolution != "1280x720" ||
		second.VideoCodec != "hevc" || second.Watched {
		t.Fatalf("second movie block = %+v", second)
	}
	// Library filter leaves one movie and the extra_type trailer stays out.
	filtered, err := st.AnalyticsMovieBlocks(ctx, &tvLib, 10)
	if err != nil {
		t.Fatalf("filtered AnalyticsMovieBlocks: %v", err)
	}
	if filtered.Total != 0 || len(filtered.Items) != 0 || filtered.TotalBytes != 0 {
		t.Fatalf("tv movie blocks = %+v", filtered)
	}
	filtered, err = st.AnalyticsMovieBlocks(ctx, &moviesLib, 10)
	if err != nil || filtered.Total != 3 || len(filtered.Items) != 3 {
		t.Fatalf("movies library blocks = %+v err=%v", filtered, err)
	}
	if filtered.Items[2].Resolution != "1920x1080" || filtered.Items[2].VideoCodec != "h264" {
		t.Fatalf("unrated movie fallback streams = %+v", filtered.Items[2])
	}

	series, err := st.AnalyticsSeriesBlocks(ctx, nil, 1)
	if err != nil {
		t.Fatalf("AnalyticsSeriesBlocks: %v", err)
	}
	if series.Total != 2 || series.TotalBytes != 3700 || len(series.Items) != 1 {
		t.Fatalf("series blocks = %+v", series)
	}
	if series.Items[0].ID != "series-b" || series.Items[0].SizeBytes != 2000 ||
		series.Items[0].EpisodeCount != 1 || series.Items[0].SeasonCount != 1 ||
		series.Items[0].Watched || series.Items[0].CommunityRating == nil || *series.Items[0].CommunityRating != 7.0 {
		t.Fatalf("top series block = %+v", series.Items[0])
	}
	series, err = st.AnalyticsSeriesBlocks(ctx, nil, 10)
	if err != nil || len(series.Items) != 2 {
		t.Fatalf("all series blocks = %+v err=%v", series, err)
	}
	showA := series.Items[1]
	if showA.ID != "series-a" || showA.SizeBytes != 1700 || showA.EpisodeCount != 3 || showA.SeasonCount != 2 ||
		!showA.Watched || showA.CommunityRating == nil || *showA.CommunityRating != 8.0 || showA.LibraryName != "TV" {
		t.Fatalf("show A block = %+v", showA)
	}
	seriesFiltered, err := st.AnalyticsSeriesBlocks(ctx, &moviesLib, 10)
	if err != nil || seriesFiltered.Total != 0 || len(seriesFiltered.Items) != 0 || seriesFiltered.TotalBytes != 0 {
		t.Fatalf("movie library series = %+v err=%v", seriesFiltered, err)
	}

	ratings, err := st.AnalyticsRatingScatter(ctx, nil, 1)
	if err != nil {
		t.Fatalf("AnalyticsRatingScatter: %v", err)
	}
	if ratings.Total != 2 || ratings.Unrated != 1 || len(ratings.Items) != 1 {
		t.Fatalf("rating scatter = %+v", ratings)
	}
	top := ratings.Items[0]
	if top.ID != "movie-big" || top.CommunityRating != 8.5 || top.ProductionYear == nil || *top.ProductionYear != 2020 ||
		top.RuntimeTicks != 7200*10_000_000 || top.SizeBytes != 3000 {
		t.Fatalf("top rating point = %+v", top)
	}
	ratings, err = st.AnalyticsRatingScatter(ctx, nil, 10)
	if err != nil || len(ratings.Items) != 2 || ratings.Items[1].ID != "movie-small" || ratings.Items[1].CommunityRating != 6.0 {
		t.Fatalf("all rating points = %+v err=%v", ratings, err)
	}
	emptyRatings, err := st.AnalyticsRatingScatter(ctx, &tvLib, 10)
	if err != nil || emptyRatings.Total != 0 || emptyRatings.Unrated != 0 || len(emptyRatings.Items) != 0 {
		t.Fatalf("empty rating scatter = %+v err=%v", emptyRatings, err)
	}
	if _, err := st.AnalyticsMovieBlocks(ctx, nil, 0); err == nil {
		t.Fatal("AnalyticsMovieBlocks accepted limit 0")
	}
	if _, err := st.AnalyticsSeriesBlocks(ctx, nil, 0); err == nil {
		t.Fatal("AnalyticsSeriesBlocks accepted limit 0")
	}
	if _, err := st.AnalyticsRatingScatter(ctx, nil, 0); err == nil {
		t.Fatal("AnalyticsRatingScatter accepted limit 0")
	}
}

func TestAnalyticsLibraryProfilesBoundedPerLibrary(t *testing.T) {
	st := insightsTestStore(t)
	ctx := context.Background()
	profiles, err := st.AnalyticsLibraryProfiles(ctx, 1)
	if err != nil {
		t.Fatalf("AnalyticsLibraryProfiles: %v", err)
	}
	movies := profiles["lib-movies"]
	if len(movies.Resolution) != 1 || len(movies.VideoCodec) != 1 {
		t.Fatalf("movies profile not bounded to top 1: %+v", movies)
	}
	if movies.Resolution["1920x1080"] != 2 || movies.VideoCodec["h264"] != 2 {
		t.Fatalf("movies profile counts = %+v", movies)
	}
	tv := profiles["lib-tv"]
	if len(tv.Resolution) != 1 || len(tv.VideoCodec) != 1 {
		t.Fatalf("tv profile not bounded to top 1: %+v", tv)
	}
	if tv.VideoCodec["h264"] != 3 || tv.Resolution["1280x720"] != 2 {
		t.Fatalf("tv profile counts = %+v", tv)
	}
	// Audio-only libraries have no video-bearing items, so they carry no
	// profile entry; the writer records an explicit empty profile for them.
	if _, ok := profiles["lib-music"]; ok {
		t.Fatalf("audio library unexpectedly has a video profile: %+v", profiles["lib-music"])
	}
	all, err := st.AnalyticsLibraryProfiles(ctx, 8)
	if err != nil {
		t.Fatalf("AnalyticsLibraryProfiles full: %v", err)
	}
	if len(all["lib-movies"].Resolution) != 2 || len(all["lib-movies"].VideoCodec) != 2 {
		t.Fatalf("movies full profile = %+v", all["lib-movies"])
	}
	if all["lib-movies"].Resolution["1280x720"] != 1 || all["lib-movies"].VideoCodec["hevc"] != 1 {
		t.Fatalf("movies full profile counts = %+v", all["lib-movies"])
	}
	if _, err := st.AnalyticsLibraryProfiles(ctx, 0); err == nil {
		t.Fatal("AnalyticsLibraryProfiles accepted limit 0")
	}
}

// TestMigration0077LibrarySnapshotProfilesUpgrade builds a database at
// migration 0076, inserts a snapshot row without profile columns, upgrades
// through 0077 and checks the row survives with no profile data while new
// rows record profiles. Mirrors native_keys_test.go's fresh/upgrade pattern.
func TestMigration0077LibrarySnapshotProfilesUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	migs, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migs {
		if m.version >= 77 {
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			t.Fatalf("apply %s: %v", m.name, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO libraries (id, name, collection_type) VALUES ('lib-old', 'Old Library', 'movies')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO library_snapshot_daily (snapshot_date, library_id, items, total_bytes, watched_items) VALUES ('2026-12-20', 'lib-old', 4, 2048, 2)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := New(path)
	if err != nil {
		t.Fatalf("New after 0076 schema: %v", err)
	}
	defer st.Close()
	rows, err := st.AnalyticsLibrarySnapshots(ctx, "2026-12-20", "2026-12-20")
	if err != nil {
		t.Fatalf("AnalyticsLibrarySnapshots: %v", err)
	}
	if len(rows) != 1 || rows[0].SnapshotDate != "2026-12-20" || rows[0].LibraryID != "lib-old" ||
		rows[0].Name != "Old Library" || rows[0].Items != 4 || rows[0].TotalBytes != 2048 || rows[0].WatchedItems != 2 {
		t.Fatalf("old snapshot row after upgrade = %+v", rows)
	}
	if rows[0].ResolutionProfile != nil || rows[0].VideoCodecProfile != nil {
		t.Fatalf("old snapshot row should have no profile data: %+v", rows[0])
	}

	// New rows record bounded profiles, and an upsert replaces them.
	if err := st.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
		SnapshotDate: "2026-12-21", LibraryID: "lib-old", Items: 5, TotalBytes: 4096, WatchedItems: 3,
		ResolutionProfile: map[string]int{"1920x1080": 4, "1280x720": 1},
		VideoCodecProfile: map[string]int{"h264": 5},
	}); err != nil {
		t.Fatalf("UpsertLibrarySnapshot profiles: %v", err)
	}
	if err := st.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
		SnapshotDate: "2026-12-21", LibraryID: "lib-old", Items: 5, TotalBytes: 4096, WatchedItems: 3,
		ResolutionProfile: map[string]int{"1920x1080": 5},
		VideoCodecProfile: map[string]int{"hevc": 5},
	}); err != nil {
		t.Fatalf("UpsertLibrarySnapshot profile replace: %v", err)
	}
	// An explicit empty profile map is stored as "{}" (a recorded empty
	// profile), while a nil map stays indistinguishable from an old row.
	if err := st.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
		SnapshotDate: "2026-12-22", LibraryID: "lib-old", Items: 1, TotalBytes: 10,
		ResolutionProfile: map[string]int{}, VideoCodecProfile: map[string]int{},
	}); err != nil {
		t.Fatalf("UpsertLibrarySnapshot empty profile: %v", err)
	}
	if err := st.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
		SnapshotDate: "2026-12-23", LibraryID: "lib-old", Items: 1, TotalBytes: 10,
	}); err != nil {
		t.Fatalf("UpsertLibrarySnapshot nil profile: %v", err)
	}
	rows, err = st.AnalyticsLibrarySnapshots(ctx, "2026-12-20", "2026-12-23")
	if err != nil {
		t.Fatalf("AnalyticsLibrarySnapshots after writes: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("snapshot rows = %+v", rows)
	}
	if rows[1].ResolutionProfile["1920x1080"] != 5 || rows[1].VideoCodecProfile["hevc"] != 5 || len(rows[1].ResolutionProfile) != 1 {
		t.Fatalf("replaced profile = %+v", rows[1])
	}
	if rows[2].ResolutionProfile == nil || len(rows[2].ResolutionProfile) != 0 ||
		rows[2].VideoCodecProfile == nil || len(rows[2].VideoCodecProfile) != 0 {
		t.Fatalf("explicit empty profile = %+v", rows[2])
	}
	if rows[3].ResolutionProfile != nil || rows[3].VideoCodecProfile != nil {
		t.Fatalf("nil profile should stay absent = %+v", rows[3])
	}
}
