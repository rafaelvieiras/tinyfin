package native

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

func seedContentInsights(t *testing.T, e *nativeTestEnv) (movies, tv, music storage.LibraryID) {
	t.Helper()
	ctx := context.Background()
	movies, tv, music = storage.LibraryID(guid.New()), storage.LibraryID(guid.New()), storage.LibraryID(guid.New())
	for _, lib := range []storage.Library{
		{ID: movies, Name: "Insight Movies", CollectionType: storage.CollectionTypeMovies},
		{ID: tv, Name: "Insight TV", CollectionType: storage.CollectionTypeTVShows},
		{ID: music, Name: "Insight Music", CollectionType: storage.CollectionTypeMusic},
	} {
		if err := e.st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	year := func(v int) *int { return &v }
	rating := func(v float64) *float64 { return &v }
	ticks := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	id := func(v storage.ItemID) *storage.ItemID { return &v }
	fullHD, fullHDH := 1920, 1080
	hd, hdH := 1280, 720
	items := []storage.Item{
		{ID: "insight-movie-big", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Big Insight Movie",
			Size: 3000, Container: "mkv", ProductionYear: year(2020), CommunityRating: rating(8.5),
			RunTimeTicks: ticks(7200), Path: "/media/secret/big.mkv",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
				{Type: storage.StreamTypeAudio, Codec: "aac"},
			}},
		{ID: "insight-movie-small", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Small Insight Movie",
			Size: 1000, Container: "mp4", ProductionYear: year(1999), CommunityRating: rating(6.0),
			RunTimeTicks: ticks(3600), Path: "/media/secret/small.mp4",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &hd, Height: &hdH},
				{Type: storage.StreamTypeAudio, Codec: "ac3"},
			}},
		{ID: "insight-movie-unrated", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Unrated Insight Movie",
			Size: 500, Container: "avi", ProductionYear: year(1985), Path: "/media/secret/unrated.avi",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
			}},
		{ID: "insight-series-a", Type: storage.ItemTypeSeries, LibraryID: tv, Name: "Insight Show A",
			CommunityRating: rating(8.0), Path: "/media/secret/shows/a"},
		{ID: "insight-series-b", Type: storage.ItemTypeSeries, LibraryID: tv, Name: "Insight Show B",
			CommunityRating: rating(7.0), Path: "/media/secret/shows/b"},
		{ID: "insight-ep-a1", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "A1",
			SeriesID: id("insight-series-a"), SeasonID: id("insight-season-a1"), Size: 1000,
			Path: "/media/secret/shows/a/e1.mkv",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
			}},
		{ID: "insight-ep-a2", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "A2",
			SeriesID: id("insight-series-a"), SeasonID: id("insight-season-a1"), Size: 500,
			Path: "/media/secret/shows/a/e2.mkv",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH},
			}},
		{ID: "insight-ep-a3", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "A3",
			SeriesID: id("insight-series-a"), SeasonID: id("insight-season-a2"), Size: 200,
			Path: "/media/secret/shows/a/e3.mkv",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &hd, Height: &hdH},
			}},
		{ID: "insight-ep-b1", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "B1",
			SeriesID: id("insight-series-b"), SeasonID: id("insight-season-b1"), Size: 2000,
			Path: "/media/secret/shows/b/e1.mkv",
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &hd, Height: &hdH},
			}},
		{ID: "insight-album-1", Type: storage.ItemTypeMusicAlbum, LibraryID: music, Name: "Insight Album"},
		{ID: "insight-song-1", Type: storage.ItemTypeAudio, LibraryID: music, Name: "Insight Song One",
			ParentID: id("insight-album-1"), Album: "Insight Album", AlbumArtist: "Insight Artist",
			Size: 50, Container: "FLAC", ProductionYear: year(2010), Genres: []string{"Rock"},
			RunTimeTicks: ticks(180), Path: "/media/secret/music/one.flac",
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeAudio, Codec: "flac"}}},
		{ID: "insight-song-2", Type: storage.ItemTypeAudio, LibraryID: music, Name: "Insight Song Two",
			Size: 30, Container: "mp3", ProductionYear: year(1999), Genres: []string{"Jazz"},
			RunTimeTicks: ticks(120), Path: "/media/secret/music/two.mp3",
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeAudio, Codec: "mp3"}}},
	}
	for i := range items {
		if err := e.st.UpsertItem(ctx, items[i]); err != nil {
			t.Fatalf("UpsertItem %s: %v", items[i].ID, err)
		}
	}
	for _, ref := range []storage.ImageRef{
		{ItemID: "insight-movie-big", Kind: storage.ImageKind("Primary"), Path: "/media/secret/movie-big.jpg", Tag: "img-movie-big"},
		{ItemID: "insight-series-b", Kind: storage.ImageKind("Primary"), Path: "/media/secret/series-b.jpg", Tag: ""},
		{ItemID: "insight-album-1", Kind: storage.ImageKind("Primary"), Path: "/media/secret/album.jpg", Tag: "img-album-1"},
	} {
		if err := e.st.UpsertImageRef(ctx, ref); err != nil {
			t.Fatalf("UpsertImageRef %s: %v", ref.ItemID, err)
		}
	}
	for _, itemID := range []storage.ItemID{"insight-movie-big", "insight-ep-a1", "insight-song-1"} {
		if err := e.st.SetPlaystate(ctx, e.admin.ID, itemID, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
			t.Fatalf("SetPlaystate %s: %v", itemID, err)
		}
	}
	snapshots := []storage.LibrarySnapshotDaily{
		{SnapshotDate: "2026-12-20", LibraryID: movies, Items: 3, TotalBytes: 4500, WatchedItems: 1,
			ResolutionProfile: map[string]int{"1920x1080": 2, "1280x720": 1}, VideoCodecProfile: map[string]int{"h264": 2, "hevc": 1}},
		{SnapshotDate: "2026-12-20", LibraryID: tv, Items: 4, TotalBytes: 3700, WatchedItems: 1,
			ResolutionProfile: map[string]int{"1920x1080": 2, "1280x720": 2}, VideoCodecProfile: map[string]int{"h264": 3, "hevc": 1}},
		{SnapshotDate: "2026-12-21", LibraryID: movies, Items: 3, TotalBytes: 5000, WatchedItems: 2,
			ResolutionProfile: map[string]int{"1920x1080": 3}, VideoCodecProfile: map[string]int{"h264": 3}},
		{SnapshotDate: "2026-12-21", LibraryID: tv, Items: 4, TotalBytes: 4000, WatchedItems: 1,
			ResolutionProfile: map[string]int{"1920x1080": 2, "1280x720": 2}, VideoCodecProfile: map[string]int{"h264": 3, "hevc": 1}},
		{SnapshotDate: "2026-12-21", LibraryID: music, Items: 2, TotalBytes: 80, WatchedItems: 1},
		// 2026-12-22 is an old-style row with no profile data recorded.
		{SnapshotDate: "2026-12-22", LibraryID: movies, Items: 3, TotalBytes: 9000, WatchedItems: 2},
	}
	for _, snap := range snapshots {
		if err := e.st.UpsertLibrarySnapshot(ctx, snap); err != nil {
			t.Fatalf("UpsertLibrarySnapshot: %v", err)
		}
	}
	return movies, tv, music
}

func TestAnalyticsContentInsightsAuthScopesMethodsAndValidation(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	path := "/v1/analytics/content-insights"

	status, _, raw := e.do(http.MethodGet, path, "", nil)
	if status != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeAuthenticationRequired {
		t.Fatalf("unauthenticated = %d %s", status, raw)
	}
	status, _, raw = e.do(http.MethodGet, path, userSess, nil)
	if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
		t.Fatalf("non-admin = %d %s", status, raw)
	}
	status, hdr, raw := e.do(http.MethodPost, path, adminSess, nil)
	if status != http.StatusMethodNotAllowed || decodeProblem(t, raw).Code != CodeMethodNotAllowed || hdr.Get("Allow") != "GET" {
		t.Fatalf("POST = %d %s allow=%q", status, raw, hdr.Get("Allow"))
	}
	for _, bad := range []string{path + "/", "/v1/Analytics/content-insights", "/v1/analytics/Content-Insights"} {
		status, _, raw := e.do(http.MethodGet, bad, adminSess, nil)
		if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
			t.Errorf("case/trailing variant %s = %d %s", bad, status, raw)
		}
	}

	_, secret, keyStatus, keyRaw := e.createKey(adminSess, "insights-reader", []string{scopes.SystemRead}, "")
	if keyStatus != http.StatusCreated {
		t.Fatalf("create reader key: %d %s", keyStatus, keyRaw)
	}
	before := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)]
	status, _, raw = e.do(http.MethodGet, path, adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("admin content-insights = %d %s", status, raw)
	}
	for _, leak := range []string{"/media/", "secret", "password", "tfk_", "http://", "https://"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("content-insights leaked %q: %s", leak, raw)
		}
	}
	status, _, raw = e.do(http.MethodGet, path, e.bearer(secret), nil)
	if status != http.StatusOK {
		t.Fatalf("system:read key = %d %s", status, raw)
	}
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "tfk_") {
		t.Fatalf("content-insights response leaked key material: %s", raw)
	}

	for _, tc := range []struct {
		query string
		field string
	}{
		{"limit=0", "limit"},
		{"limit=101", "limit"},
		{"days=0", "days"},
		{"days=366", "days"},
		{"library=not-a-guid", "library"},
		{"library=" + "x%27%20OR%201%3D1--", "library"},
	} {
		status, _, raw := e.do(http.MethodGet, path+"?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.query, p)
		}
	}
	status, _, raw = e.do(http.MethodGet, path+"?library="+guid.New(), adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("unknown library = %d %s", status, raw)
	}
	after := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)]
	if delta := after - before; delta != 9 {
		t.Fatalf("analytics.api.requests delta = %d, want 9 (2 successful + 6 validation + 1 unknown library)", delta)
	}
}

func TestAnalyticsContentInsightsPopulatedShapes(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	moviesLib, tvLib, musicLib := seedContentInsights(t, e)

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/content-insights?limit=2&days=90", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("content-insights = %d %s", status, raw)
	}
	for _, leak := range []string{"/media/", "secret", "password", "tfk_", "http://", "https://"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("content-insights leaked %q: %s", leak, raw)
		}
	}
	var dto analyticsContentInsightsDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode content-insights: %v %s", err, raw)
	}
	if dto.Limit != 2 || dto.Library != "" || dto.SnapshotWindow.Days != 90 {
		t.Fatalf("top-level = %+v", dto)
	}
	if dto.Movies.Total != 3 || dto.Movies.TotalBytes != 4500 || dto.Movies.Returned != 2 || dto.Movies.Omitted != 1 || !dto.Movies.Truncated {
		t.Fatalf("movies treemap = %+v", dto.Movies)
	}
	if len(dto.Movies.Items) != 2 || dto.Movies.Items[0].ID != "insight-movie-big" || dto.Movies.Items[0].SizeBytes != 3000 ||
		dto.Movies.Items[0].Resolution != "1920x1080" || dto.Movies.Items[0].VideoCodec != "h264" ||
		!dto.Movies.Items[0].Watched || dto.Movies.Items[0].LibraryName != "Insight Movies" ||
		dto.Movies.Items[1].ID != "insight-movie-small" {
		t.Fatalf("movie blocks = %+v", dto.Movies.Items)
	}
	if dto.Movies.Items[0].PrimaryImageTag != "img-movie-big" || dto.Movies.Items[0].PrimaryImageItemID != "" ||
		dto.Movies.Items[1].PrimaryImageTag != "" || dto.Movies.Items[1].PrimaryImageItemID != "" {
		t.Fatalf("movie artwork = %+v", dto.Movies.Items)
	}
	if dto.Series.Total != 2 || dto.Series.TotalBytes != 3700 || dto.Series.Returned != 2 || dto.Series.Omitted != 0 || dto.Series.Truncated {
		t.Fatalf("series treemap = %+v", dto.Series)
	}
	if len(dto.Series.Items) != 2 || dto.Series.Items[0].ID != "insight-series-b" || dto.Series.Items[0].SizeBytes != 2000 ||
		dto.Series.Items[0].EpisodeCount != 1 || dto.Series.Items[0].SeasonCount != 1 || dto.Series.Items[0].Watched ||
		dto.Series.Items[0].CommunityRating == nil || *dto.Series.Items[0].CommunityRating != 7.0 {
		t.Fatalf("series blocks = %+v", dto.Series.Items)
	}
	if dto.Series.Items[0].PrimaryImageTag != "1" || dto.Series.Items[0].PrimaryImageItemID != "" ||
		dto.Series.Items[1].PrimaryImageTag != "" {
		t.Fatalf("series artwork = %+v", dto.Series.Items)
	}
	showA := dto.Series.Items[1]
	if showA.ID != "insight-series-a" || showA.SizeBytes != 1700 || showA.EpisodeCount != 3 || showA.SeasonCount != 2 || !showA.Watched {
		t.Fatalf("series A block = %+v", showA)
	}
	if dto.Ratings.Total != 2 || dto.Ratings.Unrated != 1 || dto.Ratings.Returned != 2 || dto.Ratings.Omitted != 0 || dto.Ratings.Truncated {
		t.Fatalf("ratings = %+v", dto.Ratings)
	}
	if len(dto.Ratings.Items) != 2 || dto.Ratings.Items[0].ID != "insight-movie-big" || dto.Ratings.Items[0].CommunityRating != 8.5 ||
		dto.Ratings.Items[0].ProductionYear == nil || *dto.Ratings.Items[0].ProductionYear != 2020 ||
		dto.Ratings.Items[0].RuntimeSeconds != 7200 || dto.Ratings.Items[0].SizeBytes != 3000 ||
		dto.Ratings.Items[1].ID != "insight-movie-small" {
		t.Fatalf("rating points = %+v", dto.Ratings.Items)
	}
	if dto.Ratings.Items[0].PrimaryImageTag != "img-movie-big" || dto.Ratings.Items[0].PrimaryImageItemID != "" ||
		dto.Ratings.Items[1].PrimaryImageTag != "" {
		t.Fatalf("rating artwork = %+v", dto.Ratings.Items)
	}

	if dto.Growth.Status != "ok" || dto.Growth.SnapshotDays != 3 || dto.Growth.From == nil || *dto.Growth.From != "2026-12-20" ||
		dto.Growth.To == nil || *dto.Growth.To != "2026-12-22" {
		t.Fatalf("growth coverage = %+v", dto.Growth)
	}
	if len(dto.Growth.Days) != 3 || dto.Growth.Days[0].TotalBytes != 8200 || dto.Growth.Days[0].Items != 7 ||
		dto.Growth.Days[1].TotalBytes != 9080 || dto.Growth.Days[1].Items != 9 || dto.Growth.Days[1].Libraries != 3 ||
		dto.Growth.Days[2].TotalBytes != 9000 || dto.Growth.Days[2].Items != 3 {
		t.Fatalf("growth days = %+v", dto.Growth.Days)
	}
	if dto.Growth.First == nil || dto.Growth.Last == nil || dto.Growth.DeltaBytes != 800 || dto.Growth.DeltaItems != -4 {
		t.Fatalf("growth delta = %+v", dto.Growth)
	}
	if dto.Growth.EstimatedDailyBytes == nil || *dto.Growth.EstimatedDailyBytes != 400 {
		t.Fatalf("growth estimate = %+v", dto.Growth)
	}

	if len(dto.Quality.Days) != 3 {
		t.Fatalf("quality days = %+v", dto.Quality.Days)
	}
	day1 := dto.Quality.Days[0]
	if day1.Date != "2026-12-20" || day1.ProfileMissing || day1.LibrariesWithProfile != 2 || day1.LibrariesWithoutProfile != 0 ||
		len(day1.Resolutions) != 2 || day1.Resolutions[0].Value != "1920x1080" || day1.Resolutions[0].Items != 4 ||
		day1.Resolutions[1].Value != "1280x720" || day1.Resolutions[1].Items != 3 ||
		len(day1.VideoCodecs) != 2 || day1.VideoCodecs[0].Value != "h264" || day1.VideoCodecs[0].Items != 5 {
		t.Fatalf("quality day1 = %+v", day1)
	}
	day2 := dto.Quality.Days[1]
	if day2.Date != "2026-12-21" || day2.ProfileMissing || day2.LibrariesWithProfile != 2 || day2.LibrariesWithoutProfile != 1 {
		t.Fatalf("quality day2 = %+v", day2)
	}
	day3 := dto.Quality.Days[2]
	if day3.Date != "2026-12-22" || !day3.ProfileMissing || day3.LibrariesWithProfile != 0 || day3.LibrariesWithoutProfile != 1 ||
		len(day3.Resolutions) != 0 || len(day3.VideoCodecs) != 0 {
		t.Fatalf("quality day3 (old row) = %+v", day3)
	}

	audio := dto.Audio
	if audio.Items != 2 || audio.TotalBytes != 80 || audio.RuntimeSeconds != 300 || audio.WatchedItems != 1 || audio.WatchedPercent != 50 {
		t.Fatalf("audio summary = %+v", audio)
	}
	if len(audio.Distributions["audio_codec"]) != 2 || audio.Distributions["audio_codec"][0].Value != "flac" ||
		audio.Distributions["audio_codec"][0].Items != 1 || audio.Distributions["audio_codec"][0].Bytes != 50 {
		t.Fatalf("audio codecs = %+v", audio.Distributions["audio_codec"])
	}
	for _, dim := range []string{"container", "genre", "decade"} {
		if len(audio.Distributions[dim]) != 2 {
			t.Errorf("audio %s = %+v", dim, audio.Distributions[dim])
		}
	}
	if len(audio.TopItems) != 2 || audio.TopItems[0].ID != "insight-song-1" ||
		audio.TopItems[0].Name != "Insight Song One" || audio.TopItems[0].Album != "Insight Album" ||
		audio.TopItems[0].AlbumArtist != "Insight Artist" || audio.TopItems[0].SizeBytes != 50 ||
		audio.TopItems[0].RuntimeSeconds != 180 || !audio.TopItems[0].Watched ||
		audio.TopItems[0].PrimaryImageTag != "img-album-1" || audio.TopItems[0].PrimaryImageItemID != "insight-album-1" {
		t.Fatalf("audio top items = %+v", audio.TopItems)
	}
	if audio.TopItems[1].ID != "insight-song-2" || audio.TopItems[1].Watched ||
		audio.TopItems[1].PrimaryImageTag != "" || audio.TopItems[1].PrimaryImageItemID != "" {
		t.Fatalf("second audio top item = %+v", audio.TopItems[1])
	}
	for _, want := range []string{
		`"primary_image_tag":"img-movie-big"`, `"primary_image_tag":"img-album-1"`,
		`"primary_image_item_id":"insight-album-1"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("content-insights artwork raw missing %s: %s", want, raw)
		}
	}
	for _, forbidden := range []string{`"primary_image_tag":""`, `"primary_image_item_id":""`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("content-insights artwork raw contains empty field %s: %s", forbidden, raw)
		}
	}

	// limit bounds the audio top items and every other block equally.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content-insights?limit=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("limit=1 content-insights = %d %s", status, raw)
	}
	var one analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &one)
	if len(one.Audio.TopItems) != 1 || one.Audio.TopItems[0].ID != "insight-song-1" ||
		len(one.Movies.Items) != 1 || len(one.Series.Items) != 1 || len(one.Ratings.Items) != 1 {
		t.Fatalf("limit=1 blocks = movies %d series %d ratings %d audio %+v", len(one.Movies.Items), len(one.Series.Items), len(one.Ratings.Items), one.Audio.TopItems)
	}

	// Library filter scopes every block consistently, and a one-snapshot
	// library reports insufficient history instead of a daily estimate.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content-insights?library="+string(moviesLib)+"&limit=2", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered movies content-insights = %d %s", status, raw)
	}
	var filtered analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &filtered)
	if filtered.Library != string(moviesLib) || filtered.Movies.Total != 3 || filtered.Series.Total != 0 ||
		len(filtered.Series.Items) != 0 || filtered.Audio.Items != 0 ||
		filtered.Growth.SnapshotDays != 3 || filtered.Growth.Status != "ok" ||
		filtered.Growth.EstimatedDailyBytes == nil || *filtered.Growth.EstimatedDailyBytes != 2250 {
		t.Fatalf("movies-filtered insights = %+v", filtered)
	}
	if len(filtered.Quality.Days) != 3 || filtered.Quality.Days[2].ProfileMissing != true {
		t.Fatalf("movies-filtered quality = %+v", filtered.Quality.Days)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content-insights?library="+string(tvLib), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered tv content-insights = %d %s", status, raw)
	}
	var tvFiltered analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &tvFiltered)
	if tvFiltered.Movies.Total != 0 || tvFiltered.Series.Total != 2 || tvFiltered.Series.Items[0].ID != "insight-series-b" ||
		tvFiltered.Growth.SnapshotDays != 2 || len(tvFiltered.Quality.Days) != 2 || tvFiltered.Quality.Days[0].ProfileMissing {
		t.Fatalf("tv-filtered insights = %+v", tvFiltered)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content-insights?library="+string(musicLib), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered music content-insights = %d %s", status, raw)
	}
	var musicFiltered analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &musicFiltered)
	if musicFiltered.Growth.Status != "insufficient" || musicFiltered.Growth.SnapshotDays != 1 ||
		musicFiltered.Growth.From == nil || *musicFiltered.Growth.From != "2026-12-21" ||
		musicFiltered.Growth.To == nil || *musicFiltered.Growth.To != "2026-12-21" ||
		musicFiltered.Growth.EstimatedDailyBytes != nil || musicFiltered.Growth.DeltaBytes != 0 || len(musicFiltered.Growth.Days) != 1 {
		t.Fatalf("music-filtered growth = %+v", musicFiltered.Growth)
	}
	if len(musicFiltered.Quality.Days) != 1 || !musicFiltered.Quality.Days[0].ProfileMissing || musicFiltered.Quality.Days[0].LibrariesWithoutProfile != 1 {
		t.Fatalf("music-filtered quality = %+v", musicFiltered.Quality.Days)
	}
	if musicFiltered.Audio.Items != 2 || musicFiltered.Audio.TotalBytes != 80 ||
		len(musicFiltered.Audio.TopItems) != 2 || musicFiltered.Audio.TopItems[0].PrimaryImageTag != "img-album-1" {
		t.Fatalf("music-filtered audio = %+v", musicFiltered.Audio)
	}
}

func TestAnalyticsContentInsightsEmptyState(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	status, _, raw := e.do(http.MethodGet, "/v1/analytics/content-insights", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("empty content-insights = %d %s", status, raw)
	}
	var dto analyticsContentInsightsDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode empty content-insights: %v %s", err, raw)
	}
	if dto.Movies.Total != 0 || len(dto.Movies.Items) != 0 || dto.Series.Total != 0 || len(dto.Series.Items) != 0 ||
		dto.Ratings.Total != 0 || len(dto.Ratings.Items) != 0 || dto.Audio.Items != 0 ||
		dto.Audio.TopItems == nil || len(dto.Audio.TopItems) != 0 {
		t.Fatalf("empty blocks = %+v", dto)
	}
	if dto.Growth.Status != "empty" || dto.Growth.SnapshotDays != 0 || dto.Growth.From != nil || dto.Growth.To != nil ||
		len(dto.Growth.Days) != 0 || dto.Growth.First != nil || dto.Growth.Last != nil ||
		dto.Growth.EstimatedDailyBytes != nil || len(dto.Quality.Days) != 0 {
		t.Fatalf("empty snapshot sections = %+v %+v", dto.Growth, dto.Quality)
	}
	for _, dim := range []string{"audio_codec", "container", "genre", "decade"} {
		if rows, ok := dto.Audio.Distributions[dim]; !ok || len(rows) != 0 {
			t.Errorf("empty audio %s = %+v ok=%v", dim, rows, ok)
		}
	}
	for _, want := range []string{
		`"items":[]`, `"days":[]`, `"from":null`, `"to":null`, `"estimated_daily_bytes":null`, `"top_items":[]`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("empty content-insights missing %s: %s", want, raw)
		}
	}
}

func TestAnalyticsContentInsightsSnapshotWindowBounds(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	moviesLib, _, _ := seedContentInsights(t, e)
	// days=1 covers today only (2026-12-22 in the test clock), where only the
	// old-profile Movies row exists.
	status, _, raw := e.do(http.MethodGet, "/v1/analytics/content-insights?days=1&library="+string(moviesLib), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("days=1 content-insights = %d %s", status, raw)
	}
	var dto analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &dto)
	if dto.SnapshotWindow.Days != 1 || dto.SnapshotWindow.From != "2026-12-22" || dto.SnapshotWindow.To != "2026-12-22" {
		t.Fatalf("snapshot window = %+v", dto.SnapshotWindow)
	}
	if dto.Growth.Status != "insufficient" || dto.Growth.SnapshotDays != 1 || dto.Growth.EstimatedDailyBytes != nil ||
		len(dto.Quality.Days) != 1 || !dto.Quality.Days[0].ProfileMissing {
		t.Fatalf("days=1 growth/quality = %+v %+v", dto.Growth, dto.Quality.Days)
	}
	// days=365 is accepted and covers the seeded snapshots.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content-insights?days=365", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("days=365 content-insights = %d %s", status, raw)
	}
	var full analyticsContentInsightsDTO
	_ = json.Unmarshal(raw, &full)
	if full.SnapshotWindow.Days != 365 || full.Growth.SnapshotDays != 3 {
		t.Fatalf("days=365 window/growth = %+v %+v", full.SnapshotWindow, full.Growth)
	}
}
