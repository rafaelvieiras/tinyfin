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
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func seedAnalyticsCatalog(t *testing.T, e *nativeTestEnv) (movies, tv storage.LibraryID) {
	t.Helper()
	ctx := context.Background()
	movies = storage.LibraryID(guid.New())
	tv = storage.LibraryID(guid.New())
	for _, lib := range []storage.Library{
		{ID: movies, Name: "Movies", CollectionType: storage.CollectionTypeMovies},
		{ID: tv, Name: "TV", CollectionType: storage.CollectionTypeTVShows},
	} {
		if err := e.st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatalf("UpsertLibrary: %v", err)
		}
	}
	now := e.clock.now().UTC()
	year1999, year2020 := 1999, 2020
	rt := func(seconds int64) *int64 { v := seconds * 10_000_000; return &v }
	w, h := 1920, 1080
	items := []storage.Item{
		{ID: "ov-movie", Type: storage.ItemTypeMovie, LibraryID: movies, Name: "Overview Movie",
			Size: 2000, Container: "mkv", RunTimeTicks: rt(7200), ProductionYear: &year1999,
			DateCreated: now.Add(-48 * time.Hour), OfficialRating: "PG-13",
			Genres: []string{"Action", "Sci-Fi"}, Studios: []string{"Studio A"},
			People: []storage.Person{{Name: "Alice", Type: "Actor"}, {Name: "Bob", Type: "Director"}},
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "h264", Width: &w, Height: &h},
				{Type: storage.StreamTypeAudio, Codec: "aac"},
			}},
		{ID: "ov-episode", Type: storage.ItemTypeEpisode, LibraryID: tv, Name: "Overview Episode",
			Size: 700, Container: "mp4", RunTimeTicks: rt(1800), ProductionYear: &year2020,
			DateCreated: now.Add(-24 * time.Hour), Genres: []string{"Drama"},
			MediaStreams: []storage.MediaStreamRef{
				{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &w, Height: &h},
				{Type: storage.StreamTypeAudio, Codec: "ac3"},
			}},
	}
	for _, item := range items {
		if err := e.st.UpsertItem(ctx, item); err != nil {
			t.Fatalf("UpsertItem: %v", err)
		}
	}
	last := now.Add(-2 * time.Hour)
	if err := e.st.SetPlaystate(ctx, e.admin.ID, "ov-movie", storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &last}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}
	uid := e.admin.ID
	for _, entry := range []storage.ActivityEntry{
		{Name: "start", Type: storage.ActivityTypeVideoPlayback, Date: now.Add(-90 * time.Minute), UserID: &uid, ItemID: ptrToID("ov-movie")},
		{Name: "start", Type: storage.ActivityTypeVideoPlayback, Date: now.Add(-30 * time.Minute), UserID: &uid, ItemID: ptrToID("ov-episode")},
		{Name: "login", Type: storage.ActivityTypeSessionStarted, Date: now.Add(-20 * time.Minute), UserID: &uid},
	} {
		if _, err := e.st.AppendActivityEntry(ctx, entry); err != nil {
			t.Fatalf("AppendActivityEntry: %v", err)
		}
	}
	return movies, tv
}

func ptrToID(id storage.ItemID) *storage.ItemID { v := id; return &v }

func TestAnalyticsOverviewRoute(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	movies, tv := seedAnalyticsCatalog(t, e)
	e.srv.playbackActivity = func() (int, int) { return 5, 2 }
	e.transcodeFn = func() transcode.SchedulerSnapshot {
		return transcode.SchedulerSnapshot{
			GeneratedAt: e.clock.now().UTC(), MaxPerUser: 3,
			Workers: []transcode.WorkerSnapshot{{ID: "local", Kind: "local", Capacity: transcode.Capacity{CPU: 4, GPU: 1}}},
			Summary: transcode.SchedulerSummary{Workers: 1, Running: 1, Queued: 1, FinishedHeld: 2, Tracked: 3, Owners: 1, MaxPerUser: 3},
		}
	}
	e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeFailed, JobKey: "j-fail", Reason: "ffmpeg exit", At: e.clock.now()})
	e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeRejected, JobKey: "j-rej", Reason: "timeout", At: e.clock.now()})

	before := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)]
	status, _, raw := e.do(http.MethodGet, "/v1/analytics/overview?range=24h", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("overview = %d %s", status, raw)
	}
	var ov analyticsOverviewDTO
	if err := json.Unmarshal(raw, &ov); err != nil {
		t.Fatalf("decode overview: %v %s", err, raw)
	}
	if ov.Libraries != 2 || ov.Items != 2 || ov.Movies != 1 || ov.Series != 0 || ov.Episodes != 1 || ov.TotalBytes != 2700 || ov.WatchedItems != 1 {
		t.Fatalf("overview totals = %+v", ov)
	}
	if ov.Plays != 2 || ov.ActiveUsers != 1 || ov.Sessions != 5 || ov.ActiveStreams != 2 || ov.StaleItems != 1 || ov.StaleDays != 30 {
		t.Fatalf("overview activity/kpi = %+v", ov)
	}
	if ov.Transcode.Workers != 1 || ov.Transcode.Running != 1 || ov.Transcode.Queued != 1 || ov.Transcode.Failed != 1 || ov.Transcode.Rejected != 1 {
		t.Fatalf("overview transcode = %+v", ov.Transcode)
	}
	if len(ov.Activity) != 24 || len(ov.Warnings) != 2 || ov.Warnings[0].Code != "transcode_queue_waiting" || ov.Warnings[1].Code != "transcode_failures" {
		t.Fatalf("overview activity/warnings = %+v %+v", ov.Activity, ov.Warnings)
	}
	var sum int
	for _, b := range ov.Activity {
		sum += b.Plays
	}
	if sum != 2 {
		t.Fatalf("activity series plays = %d, want 2", sum)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/overview?range=7d&library="+string(movies)+"&stale_days=7", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered overview = %d %s", status, raw)
	}
	var filtered analyticsOverviewDTO
	_ = json.Unmarshal(raw, &filtered)
	if filtered.Libraries != 1 || filtered.Items != 1 || filtered.TotalBytes != 2000 || filtered.StaleDays != 7 || len(filtered.Activity) != 7 || filtered.Plays != 1 {
		t.Fatalf("filtered overview = %+v", filtered)
	}
	if filtered.StaleItems != 0 {
		t.Fatalf("filtered stale items = %d", filtered.StaleItems)
	}

	for _, tc := range []struct {
		query string
		field string
	}{
		{"range=1y", "range"},
		{"stale_days=0", "stale_days"},
		{"stale_days=99999", "stale_days"},
		{"library=not-a-guid", "library"},
	} {
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/overview?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.query, p)
		}
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/overview?library="+guid.New(), adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("unknown library overview = %d %s", status, raw)
	}
	if got := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)] - before; got != 7 {
		t.Fatalf("analytics.api.requests delta = %d, want 7 (every authenticated request reaching the handler)", got)
	}
	_ = tv
}

func TestAnalyticsContentStorageAndStaleRoutes(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	movies, tv := seedAnalyticsCatalog(t, e)

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/content?media_type=movie&limit=2", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("content = %d %s", status, raw)
	}
	if strings.Contains(string(raw), "/media/") {
		t.Error("content response leaked a media path")
	}
	var content analyticsContentDTO
	if err := json.Unmarshal(raw, &content); err != nil {
		t.Fatalf("decode content: %v %s", err, raw)
	}
	if content.MediaType != "movie" || content.Summary.Items != 1 || content.Summary.Movies != 1 ||
		content.Summary.TotalBytes != 2000 || content.Summary.WatchedItems != 1 || content.Summary.WatchedPct != 100 {
		t.Fatalf("content summary = %+v", content.Summary)
	}
	if content.Extremes.Largest == nil || content.Extremes.Largest.ID != "ov-movie" || content.Extremes.Longest == nil || content.Extremes.Longest.RuntimeSeconds != 7200 {
		t.Fatalf("content extremes = %+v", content.Extremes)
	}
	if len(content.Additions) != 12 || len(content.Distributions) != len(analyticsDistributionDimensions) {
		t.Fatalf("content series/distributions = %d/%d", len(content.Additions), len(content.Distributions))
	}
	if len(content.Distributions["resolution"]) != 1 || content.Distributions["resolution"][0].Value != "1920x1080" ||
		content.Distributions["resolution"][0].Items != 1 || content.Distributions["genre"][0].Value != "action" {
		t.Fatalf("content distributions = %+v", content.Distributions)
	}
	if content.Library != "" {
		t.Fatalf("unfiltered library = %q", content.Library)
	}

	// Library and media-type filters both apply.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/content?library="+string(tv)+"&media_type=episode", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered content = %d %s", status, raw)
	}
	var filteredContent analyticsContentDTO
	_ = json.Unmarshal(raw, &filteredContent)
	if filteredContent.Library != string(tv) || filteredContent.Summary.Items != 1 || filteredContent.Summary.Episodes != 1 ||
		filteredContent.Summary.Movies != 0 || filteredContent.Summary.WatchedItems != 0 {
		t.Fatalf("filtered content summary = %+v library=%q", filteredContent.Summary, filteredContent.Library)
	}
	if len(filteredContent.Distributions["video_codec"]) != 1 || filteredContent.Distributions["video_codec"][0].Value != "hevc" {
		t.Fatalf("filtered codecs = %+v", filteredContent.Distributions["video_codec"])
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/storage", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("storage = %d %s", status, raw)
	}
	var storageDTO analyticsStorageDTO
	_ = json.Unmarshal(raw, &storageDTO)
	if storageDTO.TotalBytes != 2700 || storageDTO.Items != 2 || len(storageDTO.Libraries) != 2 ||
		storageDTO.Largest == nil || storageDTO.Largest.ID != "ov-movie" ||
		storageDTO.Smallest == nil || storageDTO.Smallest.ID != "ov-episode" {
		t.Fatalf("storage = %+v", storageDTO)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/storage?library="+string(tv), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered storage = %d %s", status, raw)
	}
	var filteredStorage analyticsStorageDTO
	_ = json.Unmarshal(raw, &filteredStorage)
	if filteredStorage.TotalBytes != 700 || filteredStorage.Items != 1 || len(filteredStorage.Libraries) != 1 ||
		filteredStorage.Libraries[0].ID != string(tv) || filteredStorage.Largest.ID != "ov-episode" {
		t.Fatalf("filtered storage = %+v", filteredStorage)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/stale?days=30&limit=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("stale = %d %s", status, raw)
	}
	var stale analyticsStaleDTO
	_ = json.Unmarshal(raw, &stale)
	if stale.Days != 30 || stale.Total != 1 || len(stale.Items) != 1 ||
		stale.Items[0].ID != "ov-episode" || !stale.Items[0].NeverPlayed || stale.Items[0].LastPlayed != nil {
		t.Fatalf("stale = %+v", stale)
	}
	// A 1-day cutoff leaves both items stale (episode never played, movie played 2h ago
	// but only if the cutoff moves past it: use a huge days window to surface the played one).
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/stale?days=1&library="+string(movies), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered stale = %d %s", status, raw)
	}
	var filteredStale analyticsStaleDTO
	_ = json.Unmarshal(raw, &filteredStale)
	if filteredStale.Total != 0 || len(filteredStale.Items) != 0 {
		t.Fatalf("filtered stale = %+v", filteredStale)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/stale?days=1&library="+string(movies)+"&offset=1", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("empty stale page = %d %s", status, raw)
	}

	for _, tc := range []struct {
		path  string
		field string
	}{
		{"/v1/analytics/content?limit=0", "limit"},
		{"/v1/analytics/content?limit=51", "limit"},
		{"/v1/analytics/content?media_type=book", "media_type"},
		{"/v1/analytics/content?library=bad", "library"},
		{"/v1/analytics/storage?library=bad", "library"},
		{"/v1/analytics/stale?days=0", "days"},
		{"/v1/analytics/stale?limit=201", "limit"},
		{"/v1/analytics/stale?offset=-1", "offset"},
	} {
		status, _, raw := e.do(http.MethodGet, tc.path, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", tc.path, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.path, p)
		}
	}
}
