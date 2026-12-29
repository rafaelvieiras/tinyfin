package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func analyticsTestStore(t *testing.T) (*Store, map[string]storage.Item, []storage.Library) {
	t.Helper()
	st := openTestStore(t)
	ctx := context.Background()
	movies := storage.Library{ID: "lib-movies", Name: "Movies", CollectionType: storage.CollectionTypeMovies}
	tv := storage.Library{ID: "lib-tv", Name: "TV", CollectionType: storage.CollectionTypeTVShows}
	for _, lib := range []storage.Library{movies, tv} {
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	year := func(v int) *int { return &v }
	runtime := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	width, height := 1920, 1080
	w2, h2 := 1280, 720
	bitrate := int64(5000)
	items := []storage.Item{
		{ID: "big-movie", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Big Movie",
			RunTimeTicks: runtime(7200), ProductionYear: year(1999), DateCreated: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
			Size: 1000, Container: "mkv", OfficialRating: "PG-13", Genres: []string{"Action", "Sci-Fi"},
			Studios: []string{"Studio A"}, MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &width, Height: &height, BitRate: &bitrate},
				{Type: storage.StreamTypeAudio, Codec: "aac"},
			}, People: []storage.Person{{Name: "Alice", Type: "Actor"}, {Name: "Bob", Type: "Director"}}},
		{ID: "small-movie", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Small Movie",
			RunTimeTicks: runtime(3600), ProductionYear: year(2005), DateCreated: time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC),
			Size: 100, Container: "mp4", OfficialRating: "", Genres: []string{"Action"},
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &w2, Height: &h2},
				{Type: storage.StreamTypeAudio, Codec: "ac3"},
			}},
		{ID: "show", Type: storage.ItemTypeSeries, LibraryID: tv.ID, Name: "Show",
			DateCreated: time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC), Genres: []string{"Drama"}},
		{ID: "pilot", Type: storage.ItemTypeEpisode, LibraryID: tv.ID, Name: "Pilot",
			RunTimeTicks: runtime(1800), ProductionYear: year(2020), DateCreated: time.Date(2026, 2, 20, 0, 0, 0, 0, time.UTC),
			Size: 500, Container: "mkv", OfficialRating: "PG", Genres: []string{"Drama"},
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &width, Height: &height},
				{Type: storage.StreamTypeAudio, Codec: "aac"},
			}, People: []storage.Person{{Name: "Carol", Type: "Writer"}}},
		{ID: "song", Type: storage.ItemTypeAudio, LibraryID: movies.ID, Name: "Song",
			RunTimeTicks: runtime(180), ProductionYear: year(2024), DateCreated: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			Size: 50, Container: "flac"},
		{ID: "trailer", Type: storage.ItemTypeTrailer, LibraryID: movies.ID, Name: "Trailer",
			Size: 9999, ExtraType: storage.ExtraTypeTrailer, DateCreated: time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)},
	}
	for i := range items {
		if err := st.UpsertItem(ctx, items[i]); err != nil {
			t.Fatalf("UpsertItem %s: %v", items[i].ID, err)
		}
	}
	user1, user2 := storage.UserID("u1"), storage.UserID("u2")
	lastBig := time.Date(2026, 1, 20, 0, 0, 0, 0, time.UTC)
	lastPilot := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, ps := range []struct {
		user storage.UserID
		item storage.ItemID
		last *time.Time
	}{
		{user1, "big-movie", &lastBig},
		{user2, "big-movie", &lastBig},
		{user1, "pilot", &lastPilot},
	} {
		if err := st.SetPlaystate(ctx, ps.user, ps.item, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: ps.last}); err != nil {
			t.Fatalf("SetPlaystate: %v", err)
		}
	}
	entries := []storage.ActivityEntry{
		{Name: "start", Type: storage.ActivityTypeVideoPlayback, Date: time.Date(2026, 3, 1, 10, 15, 0, 0, time.UTC), UserID: &user1, ItemID: ptrItem("big-movie")},
		{Name: "start", Type: storage.ActivityTypeVideoPlayback, Date: time.Date(2026, 3, 1, 10, 45, 0, 0, time.UTC), UserID: &user2, ItemID: ptrItem("big-movie")},
		{Name: "start", Type: storage.ActivityTypeAudioPlayback, Date: time.Date(2026, 3, 1, 11, 5, 0, 0, time.UTC), UserID: &user2, ItemID: ptrItem("song")},
		{Name: "login", Type: storage.ActivityTypeSessionStarted, Date: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), UserID: &user1},
	}
	for _, e := range entries {
		if _, err := st.AppendActivityEntry(ctx, e); err != nil {
			t.Fatalf("AppendActivityEntry: %v", err)
		}
	}
	return st, map[string]storage.Item{"big": items[0], "small": items[1], "show": items[2], "pilot": items[3], "song": items[4]}, []storage.Library{movies, tv}
}

func ptrItem(s storage.ItemID) *storage.ItemID {
	v := s
	return &v
}

func TestAnalyticsAggregates(t *testing.T) {
	st, _, _ := analyticsTestStore(t)
	ctx := context.Background()

	libs, err := st.AnalyticsLibraries(ctx)
	if err != nil {
		t.Fatalf("AnalyticsLibraries: %v", err)
	}
	if len(libs) != 2 || libs[0].Name != "Movies" || libs[1].Name != "TV" {
		t.Fatalf("libraries = %+v", libs)
	}
	if libs[0].Items != 3 || libs[0].Movies != 2 || libs[0].Audio != 1 || libs[0].TotalBytes != 1150 || libs[0].WatchedItems != 1 {
		t.Fatalf("movies summary = %+v", libs[0])
	}
	if libs[1].Items != 1 || libs[1].Series != 1 || libs[1].Episodes != 1 || libs[1].TotalBytes != 500 || libs[1].WatchedItems != 1 {
		t.Fatalf("tv summary = %+v", libs[1])
	}

	all, err := st.AnalyticsTotals(ctx, storage.AnalyticsItemFilter{})
	if err != nil {
		t.Fatalf("AnalyticsTotals: %v", err)
	}
	if all.Items != 4 || all.Movies != 2 || all.Series != 1 || all.Episodes != 1 || all.Audio != 1 ||
		all.TotalBytes != 1650 || all.WatchedItems != 2 || all.RuntimeTicks != (7200+3600+1800+180)*10_000_000 {
		t.Fatalf("totals = %+v", all)
	}
	libMovies := storage.LibraryID("lib-movies")
	moviesOnly, err := st.AnalyticsTotals(ctx, storage.AnalyticsItemFilter{LibraryID: &libMovies})
	if err != nil || moviesOnly.Items != 3 || moviesOnly.Series != 0 || moviesOnly.TotalBytes != 1150 || moviesOnly.WatchedItems != 1 {
		t.Fatalf("movies totals = %+v err=%v", moviesOnly, err)
	}
	movieType, err := st.AnalyticsTotals(ctx, storage.AnalyticsItemFilter{MediaTypes: []storage.ItemType{storage.ItemTypeMovie}})
	if err != nil || movieType.Items != 2 || movieType.Movies != 2 || movieType.Episodes != 0 || movieType.TotalBytes != 1100 {
		t.Fatalf("movie type totals = %+v err=%v", movieType, err)
	}

	ex, err := st.AnalyticsExtremes(ctx, storage.AnalyticsItemFilter{})
	if err != nil {
		t.Fatalf("AnalyticsExtremes: %v", err)
	}
	fmtExt := func(p *storage.AnalyticsExtremeItem) string {
		if p == nil {
			return "nil"
		}
		return string(p.ID) + ":" + p.Name + ":" + string(p.Type) + ":" + p.LibraryName
	}
	if ex.Largest == nil || ex.Largest.ID != "big-movie" || ex.Smallest == nil || ex.Smallest.ID != "song" ||
		ex.Longest == nil || ex.Longest.ID != "big-movie" || ex.Shortest == nil || ex.Shortest.ID != "song" ||
		ex.Newest == nil || ex.Newest.ID != "song" || ex.Oldest == nil || ex.Oldest.ID != "big-movie" {
		t.Fatalf("extremes = largest=%s smallest=%s longest=%s shortest=%s newest=%s oldest=%s",
			fmtExt(ex.Largest), fmtExt(ex.Smallest), fmtExt(ex.Longest), fmtExt(ex.Shortest), fmtExt(ex.Newest), fmtExt(ex.Oldest))
	}

	distCases := []struct {
		dim    string
		first  string
		items  int
		values map[string]int
	}{
		{"resolution", "1920x1080", 2, map[string]int{"1920x1080": 2, "1280x720": 1, "unknown": 1}},
		{"video_codec", "h264", 2, map[string]int{"h264": 2, "hevc": 1, "unknown": 1}},
		{"audio_codec", "aac", 2, map[string]int{"aac": 2, "ac3": 1, "unknown": 1}},
		{"container", "mkv", 2, map[string]int{"mkv": 2, "mp4": 1, "flac": 1}},
		{"genre", "action", 2, map[string]int{"action": 2, "drama": 1, "sci-fi": 1}},
		{"rating", "Unrated", 2, map[string]int{"PG-13": 1, "PG": 1, "Unrated": 2}},
		{"decade", "2020s", 2, map[string]int{"1990s": 1, "2000s": 1, "2020s": 2}},
		{"studio", "studio a", 1, map[string]int{"studio a": 1}},
		{"actor", "alice", 1, map[string]int{"alice": 1}},
		{"director", "bob", 1, map[string]int{"bob": 1}},
		{"writer", "carol", 1, map[string]int{"carol": 1}},
	}
	for _, tc := range distCases {
		got, err := st.AnalyticsDistribution(ctx, storage.AnalyticsItemFilter{}, tc.dim, 10)
		if err != nil {
			t.Fatalf("AnalyticsDistribution(%s): %v", tc.dim, err)
		}
		if len(got) == 0 || got[0].Value != tc.first || got[0].Items != tc.items {
			t.Fatalf("%s distribution = %+v, want first %s/%d", tc.dim, got, tc.first, tc.items)
		}
		byValue := map[string]int{}
		for _, d := range got {
			byValue[d.Value] = d.Items
		}
		for v, n := range tc.values {
			if byValue[v] != n {
				t.Errorf("%s[%q] = %d, want %d (all %+v)", tc.dim, v, byValue[v], n, got)
			}
		}
	}
	top1, err := st.AnalyticsDistribution(ctx, storage.AnalyticsItemFilter{}, "resolution", 1)
	if err != nil || len(top1) != 1 {
		t.Fatalf("limited distribution = %+v err=%v", top1, err)
	}
	if _, err := st.AnalyticsDistribution(ctx, storage.AnalyticsItemFilter{}, "bogus", 5); err == nil {
		t.Fatal("unknown dimension did not fail")
	}

	adds, err := st.AnalyticsAdditions(ctx, storage.AnalyticsItemFilter{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("AnalyticsAdditions: %v", err)
	}
	if len(adds) != 3 || adds[0].Period != "2026-01" || adds[0].Count != 1 || adds[1].Period != "2026-02" || adds[1].Count != 2 || adds[2].Period != "2026-03" || adds[2].Count != 1 {
		t.Fatalf("additions = %+v", adds)
	}

	cutoff := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	stale, err := st.AnalyticsStale(ctx, storage.AnalyticsStaleFilter{Before: cutoff, Limit: 10})
	if err != nil {
		t.Fatalf("AnalyticsStale: %v", err)
	}
	if stale.Total != 3 || len(stale.Items) != 3 {
		t.Fatalf("stale = %+v", stale)
	}
	if stale.Items[0].ID != "small-movie" || !stale.Items[0].NeverPlayed ||
		stale.Items[1].ID != "song" || !stale.Items[1].NeverPlayed ||
		stale.Items[2].ID != "pilot" || stale.Items[2].NeverPlayed || stale.Items[2].LastPlayed == nil || !stale.Items[2].LastPlayed.Equal(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("stale order/fields = %+v", stale.Items)
	}
	page, err := st.AnalyticsStale(ctx, storage.AnalyticsStaleFilter{Before: cutoff, Limit: 1, Offset: 1})
	if err != nil || page.Total != 3 || len(page.Items) != 1 || page.Items[0].ID != "song" {
		t.Fatalf("stale page = %+v err=%v", page, err)
	}

	act, err := st.AnalyticsActivity(ctx, time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), "hour", nil)
	if err != nil {
		t.Fatalf("AnalyticsActivity hour: %v", err)
	}
	if act.Plays != 3 || act.ActiveUsers != 2 || len(act.Buckets) != 2 ||
		act.Buckets[0].Period != "2026-03-01T10:00Z" || act.Buckets[0].Plays != 2 || act.Buckets[0].ActiveUsers != 2 ||
		act.Buckets[1].Period != "2026-03-01T11:00Z" || act.Buckets[1].Plays != 1 || act.Buckets[1].ActiveUsers != 1 {
		t.Fatalf("activity hour = %+v", act)
	}
	day, err := st.AnalyticsActivity(ctx, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), "day", &libMovies)
	if err != nil || day.Plays != 3 || day.ActiveUsers != 2 || len(day.Buckets) != 1 || day.Buckets[0].Period != "2026-03-01" {
		t.Fatalf("activity day = %+v err=%v", day, err)
	}
	if _, err := st.AnalyticsActivity(ctx, time.Now(), time.Now(), "week", nil); err == nil {
		t.Fatal("unknown activity bucket did not fail")
	}
}
