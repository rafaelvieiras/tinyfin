package native

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

type artworkFixture struct {
	env                   *nativeTestEnv
	movies, tv, music     storage.LibraryID
	seriesID, albumID     storage.ItemID
	itemPaths, imagePaths []string
}

func seedArtworkRoutes(t *testing.T, e *nativeTestEnv) artworkFixture {
	t.Helper()
	ctx := context.Background()
	movies, tv, music := storage.LibraryID(guid.New()), storage.LibraryID(guid.New()), storage.LibraryID(guid.New())
	for _, lib := range []storage.Library{
		{ID: movies, Name: "Artwork Movies", CollectionType: storage.CollectionTypeMovies},
		{ID: tv, Name: "Artwork TV", CollectionType: storage.CollectionTypeTVShows},
		{ID: music, Name: "Artwork Music", CollectionType: storage.CollectionTypeMusic},
	} {
		if err := e.st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	ptrID := func(v storage.ItemID) *storage.ItemID { return &v }
	ptrFloat := func(v float64) *float64 { return &v }
	ptrTicks := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	const seriesID storage.ItemID = "art-series"
	const albumID storage.ItemID = "art-album"
	items := []storage.Item{
		{ID: "art-movie-own", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Own Poster Movie",
			Size: 3000, CommunityRating: ptrFloat(8.5), RunTimeTicks: ptrTicks(7200), Path: "/media/secret/movie-own.mkv"},
		{ID: "art-movie-empty", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Empty Tag Movie",
			Size: 2000, CommunityRating: ptrFloat(7.0), RunTimeTicks: ptrTicks(3600), Path: "/media/secret/movie-empty.mkv"},
		{ID: "art-movie-none", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "No Poster Movie",
			Size: 1000, CommunityRating: ptrFloat(6.0), RunTimeTicks: ptrTicks(1800), Path: "/media/secret/movie-none.mkv"},
		{ID: seriesID, Type: storage.ItemTypeSeries, LibraryID: tv, Name: "Artwork Series", Path: "/media/secret/series"},
		{ID: "art-ep-inherit", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "Inherited Episode",
			SeriesID: ptrID(seriesID), Size: 500, RunTimeTicks: ptrTicks(1800), Path: "/media/secret/ep-inherit.mkv"},
		{ID: "art-ep-own", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "Own Episode",
			SeriesID: ptrID(seriesID), Size: 400, RunTimeTicks: ptrTicks(1700), Path: "/media/secret/ep-own.mkv"},
		{ID: albumID, Type: storage.ItemTypeMusicAlbum, LibraryID: music, Name: "Artwork Album"},
		{ID: "art-audio-inherit", Type: storage.ItemTypeAudio, LibraryID: music, Name: "Inherited Song",
			ParentID: ptrID(albumID), Album: "Artwork Album", AlbumArtist: "Artwork Artist",
			Size: 300, RunTimeTicks: ptrTicks(180), Path: "/media/secret/song.flac"},
		{ID: "art-audio-none", Type: storage.ItemTypeAudio, LibraryID: music, Name: "No Cover Song",
			Size: 100, RunTimeTicks: ptrTicks(60), Path: "/media/secret/song-none.mp3"},
	}
	for _, item := range items {
		if err := e.st.UpsertItem(ctx, item); err != nil {
			t.Fatalf("UpsertItem %s: %v", item.ID, err)
		}
	}
	refs := []storage.ImageRef{
		{ItemID: "art-movie-own", Kind: storage.ImageKind("Primary"), Path: "/media/secret/poster-movie.jpg", Tag: "movie-tag"},
		{ItemID: "art-movie-empty", Kind: storage.ImageKind("Primary"), Path: "/media/secret/poster-empty.jpg", Tag: ""},
		{ItemID: seriesID, Kind: storage.ImageKind("Primary"), Path: "/media/secret/poster-series.jpg", Tag: "series-tag"},
		{ItemID: "art-ep-own", Kind: storage.ImageKind("Primary"), Path: "/media/secret/poster-ep.jpg", Tag: "ep-own"},
		{ItemID: albumID, Kind: storage.ImageKind("Primary"), Path: "/media/secret/cover-album.jpg", Tag: "album-tag"},
	}
	for _, ref := range refs {
		if err := e.st.UpsertImageRef(ctx, ref); err != nil {
			t.Fatalf("UpsertImageRef %s: %v", ref.ItemID, err)
		}
	}
	now := e.clock.now().UTC()
	oldPlayed := now.Add(-100 * 24 * time.Hour)
	if err := e.st.SetPlaystate(ctx, e.admin.ID, "art-audio-inherit", storage.Playstate{
		Played: true, PlayCount: 1, LastPlayedDate: &oldPlayed,
	}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}
	for i, record := range []storage.PlaybackHistoryRecord{
		{PlaySessionID: "art-ps-episode", ItemID: "art-ep-inherit", StartedAt: now.Add(-1 * time.Hour), LastActivityAt: now.Add(-50 * time.Minute)},
		{PlaySessionID: "art-ps-audio", ItemID: "art-audio-inherit", StartedAt: now.Add(-2 * time.Hour), LastActivityAt: now.Add(-110 * time.Minute)},
		{PlaySessionID: "art-ps-movie", ItemID: "art-movie-empty", StartedAt: now.Add(-3 * time.Hour), LastActivityAt: now.Add(-170 * time.Minute)},
		{PlaySessionID: "art-ps-missing", ItemID: "art-missing-item", StartedAt: now.Add(-4 * time.Hour), LastActivityAt: now.Add(-230 * time.Minute)},
	} {
		if err := e.st.UpsertPlaybackHistory(ctx, record); err != nil {
			t.Fatalf("UpsertPlaybackHistory %d: %v", i, err)
		}
	}
	return artworkFixture{
		env: e, movies: movies, tv: tv, music: music, seriesID: seriesID, albumID: albumID,
		itemPaths: []string{"/media/secret/"}, imagePaths: []string{"/media/secret/poster", "/media/secret/cover"},
	}
}

func TestAnalyticsRoutesCarryAdditiveArtworkFields(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	fx := seedArtworkRoutes(t, e)
	request := func(path string) []byte {
		t.Helper()
		status, _, raw := e.do(http.MethodGet, path, adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("%s = %d %s", path, status, raw)
		}
		body := string(raw)
		for _, leak := range append(append([]string{}, fx.itemPaths...), fx.imagePaths...) {
			if strings.Contains(body, leak) || strings.Contains(body, "/media/") {
				t.Errorf("%s leaked path %q: %s", path, leak, raw)
			}
		}
		for _, forbidden := range []string{`"primary_image_tag":""`, `"primary_image_item_id":""`} {
			if strings.Contains(body, forbidden) {
				t.Errorf("%s contains empty artwork field %s: %s", path, forbidden, raw)
			}
		}
		return raw
	}

	// Content extremes: own artwork carries only the tag; the smallest item
	// without artwork omits both fields; audio scope inherits the album cover.
	var content analyticsContentDTO
	if err := json.Unmarshal(request("/v1/analytics/content?limit=10"), &content); err != nil {
		t.Fatalf("decode content: %v", err)
	}
	if content.Extremes.Largest == nil || content.Extremes.Largest.ID != "art-movie-own" ||
		content.Extremes.Largest.PrimaryImageTag != "movie-tag" || content.Extremes.Largest.PrimaryImageItemID != "" {
		t.Fatalf("content largest extreme = %+v", content.Extremes.Largest)
	}
	if content.Extremes.Smallest == nil || content.Extremes.Smallest.ID != "art-audio-none" ||
		content.Extremes.Smallest.PrimaryImageTag != "" || content.Extremes.Smallest.PrimaryImageItemID != "" {
		t.Fatalf("content smallest extreme = %+v", content.Extremes.Smallest)
	}
	var audioContent analyticsContentDTO
	if err := json.Unmarshal(request("/v1/analytics/content?media_type=audio"), &audioContent); err != nil {
		t.Fatalf("decode audio content: %v", err)
	}
	if audioContent.Extremes.Largest == nil || audioContent.Extremes.Largest.ID != "art-audio-inherit" ||
		audioContent.Extremes.Largest.PrimaryImageTag != "album-tag" ||
		audioContent.Extremes.Largest.PrimaryImageItemID != string(fx.albumID) {
		t.Fatalf("audio content largest = %+v", audioContent.Extremes.Largest)
	}
	if audioContent.Extremes.Smallest == nil || audioContent.Extremes.Smallest.ID != "art-audio-none" ||
		audioContent.Extremes.Smallest.PrimaryImageTag != "" {
		t.Fatalf("audio content smallest = %+v", audioContent.Extremes.Smallest)
	}

	// Storage extremes follow the same fields, filtered and unfiltered.
	var storageAll analyticsStorageDTO
	if err := json.Unmarshal(request("/v1/analytics/storage"), &storageAll); err != nil {
		t.Fatalf("decode storage: %v", err)
	}
	if storageAll.Largest == nil || storageAll.Largest.PrimaryImageTag != "movie-tag" || storageAll.Largest.PrimaryImageItemID != "" ||
		storageAll.Smallest == nil || storageAll.Smallest.PrimaryImageTag != "" {
		t.Fatalf("storage artwork = largest %+v smallest %+v", storageAll.Largest, storageAll.Smallest)
	}
	var storageMusic analyticsStorageDTO
	if err := json.Unmarshal(request("/v1/analytics/storage?library="+string(fx.music)), &storageMusic); err != nil {
		t.Fatalf("decode music storage: %v", err)
	}
	if storageMusic.Largest == nil || storageMusic.Largest.ID != "art-audio-inherit" ||
		storageMusic.Largest.PrimaryImageTag != "album-tag" ||
		storageMusic.Largest.PrimaryImageItemID != string(fx.albumID) {
		t.Fatalf("music storage largest = %+v", storageMusic.Largest)
	}

	// Stale media carries own, normalized-empty, inherited and omitted fields.
	var stale analyticsStaleDTO
	if err := json.Unmarshal(request("/v1/analytics/stale?days=30&limit=50"), &stale); err != nil {
		t.Fatalf("decode stale: %v", err)
	}
	staleByID := map[string]analyticsStaleItemDTO{}
	for _, item := range stale.Items {
		staleByID[item.ID] = item
	}
	wantStale := map[string]struct{ tag, owner string }{
		"art-movie-own":     {"movie-tag", ""},
		"art-movie-empty":   {"1", ""},
		"art-movie-none":    {"", ""},
		"art-ep-inherit":    {"series-tag", string(fx.seriesID)},
		"art-ep-own":        {"ep-own", ""},
		"art-audio-inherit": {"album-tag", string(fx.albumID)},
		"art-audio-none":    {"", ""},
	}
	for id, want := range wantStale {
		got, ok := staleByID[id]
		if !ok {
			t.Errorf("stale missing %s", id)
			continue
		}
		if got.PrimaryImageTag != want.tag || got.PrimaryImageItemID != want.owner {
			t.Errorf("stale %s image = (%q, %q), want (%q, %q)", id, got.PrimaryImageTag, got.PrimaryImageItemID, want.tag, want.owner)
		}
	}

	// Playback history rows resolve own/normalized/inherited/missing artwork.
	var activity analyticsActivityHistoryDTO
	if err := json.Unmarshal(request("/v1/analytics/activity?range=24h&limit=50"), &activity); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	historyBySession := map[string]analyticsPlaybackHistoryItemDTO{}
	for _, row := range activity.History {
		historyBySession[row.PlaySessionID] = row
	}
	wantHistory := map[string]struct{ tag, owner string }{
		"art-ps-episode": {"series-tag", string(fx.seriesID)},
		"art-ps-audio":   {"album-tag", string(fx.albumID)},
		"art-ps-movie":   {"1", ""},
		"art-ps-missing": {"", ""},
	}
	for session, want := range wantHistory {
		got, ok := historyBySession[session]
		if !ok {
			t.Errorf("activity missing %s", session)
			continue
		}
		if got.PrimaryImageTag != want.tag || got.PrimaryImageItemID != want.owner {
			t.Errorf("activity %s image = (%q, %q), want (%q, %q)", session, got.PrimaryImageTag, got.PrimaryImageItemID, want.tag, want.owner)
		}
	}
}
