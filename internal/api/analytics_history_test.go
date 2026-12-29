package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func TestPlaybackHistoryRecordingAndTelemetry(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "playback.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rec := telemetry.NewRecorder(64)
	srv := startTestServer(t, st, Config{ServerName: "PlaybackHistoryTest", Telemetry: rec})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	alice := createTestUser(t, st, "alice", "alicepass")
	aliceTok := loginToken(t, ts.URL, "alice", "alicepass")
	libID := createTestLibrary(t, st, "History Movies", storage.CollectionTypeMovies)
	runtime := int64(60_000_000)
	if err := st.UpsertItem(ctx, storage.Item{Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Hist Movie",
		Path: "/media/secret/history.mkv", RunTimeTicks: &runtime}); err != nil {
		t.Fatal(err)
	}
	movie := mustFindItemByName(t, st, libID, "Hist Movie")

	report := func(kind, body string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/Sessions/Playing"+kind, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", `MediaBrowser Client="TestClient", Device="TestDevice", DeviceId="dev-history", Version="1", Token="`+aliceTok+`"`)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	bodyStart := `{"ItemId":"` + string(movie) + `","PlaySessionId":"ps-api-1","PlayMethod":"DirectPlay","PositionTicks":0}`
	if code := report("", bodyStart); code != http.StatusNoContent {
		t.Fatalf("start report = %d", code)
	}
	mid := `{"ItemId":"` + string(movie) + `","PlaySessionId":"ps-api-1","PositionTicks":10000000}`
	if code := report("/Progress", mid); code != http.StatusNoContent {
		t.Fatalf("progress report = %d", code)
	}
	stop := `{"ItemId":"` + string(movie) + `","PlaySessionId":"ps-api-1"}`
	if code := report("/Stopped", stop); code != http.StatusNoContent {
		t.Fatalf("stop report = %d", code)
	}
	row, err := st.GetPlaybackHistory(ctx, "ps-api-1")
	if err != nil {
		t.Fatalf("GetPlaybackHistory: %v", err)
	}
	if row.UserID != alice.ID || row.ItemID != movie || row.PlayMethod != "DirectPlay" ||
		!row.Completed || row.EndedAt == nil || row.RuntimeTicks != runtime {
		t.Fatalf("playback history = %+v", row)
	}
	if row.DeviceID != "dev-history" {
		t.Fatalf("device id = %q", row.DeviceID)
	}
	// The existing playstate semantics are unchanged: stop without a position
	// marks the movie played and bumps the play count.
	state, err := st.GetPlaystate(ctx, alice.ID, movie)
	if err != nil {
		t.Fatalf("GetPlaystate: %v", err)
	}
	if !state.Played || state.PlayCount != 2 {
		t.Fatalf("playstate after reports = %+v", state)
	}

	events := rec.Snapshot()
	if events.EventCounts[string(telemetry.EventPlaybackSessionStarted)] != 1 ||
		events.EventCounts[string(telemetry.EventPlaybackSessionStopped)] != 1 {
		t.Fatalf("playback event counts = %+v", events.EventCounts)
	}
	var started, stopped telemetry.Event
	for _, ev := range events.Events {
		switch ev.Name {
		case telemetry.EventPlaybackSessionStarted:
			started = ev
		case telemetry.EventPlaybackSessionStopped:
			stopped = ev
		}
	}
	if started.Owner != string(alice.ID) || started.ItemID != string(movie) || started.Result != "DirectPlay" || started.DeviceID != "dev-history" {
		t.Fatalf("started event = %+v", started)
	}
	if stopped.Owner != string(alice.ID) || stopped.ItemID != string(movie) || stopped.Result != "completed" {
		t.Fatalf("stopped event = %+v", stopped)
	}

	// A failed stop is recorded as incomplete, not completed.
	failedStart := `{"ItemId":"` + string(movie) + `","PlaySessionId":"ps-api-2"}`
	if code := report("", failedStart); code != http.StatusNoContent {
		t.Fatalf("failed-session start = %d", code)
	}
	failedStop := `{"ItemId":"` + string(movie) + `","PlaySessionId":"ps-api-2","Failed":true}`
	if code := report("/Stopped", failedStop); code != http.StatusNoContent {
		t.Fatalf("failed-session stop = %d", code)
	}
	failedRow, err := st.GetPlaybackHistory(ctx, "ps-api-2")
	if err != nil {
		t.Fatalf("GetPlaybackHistory failed session: %v", err)
	}
	if failedRow.Completed || failedRow.EndedAt == nil {
		t.Fatalf("failed stop history = %+v", failedRow)
	}
}

func TestAnalyticsHistoryStartupSnapshotTranscodeHookAndPrune(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	lib := storage.Library{ID: "lib-hist", Name: "History Library", CollectionType: storage.CollectionTypeMovies}
	if err := st.UpsertLibrary(ctx, lib); err != nil {
		t.Fatal(err)
	}
	rt := int64(1000)
	if err := st.UpsertItem(ctx, storage.Item{ID: "item-hist", Type: storage.ItemTypeMovie, LibraryID: lib.ID, Name: "History Movie", Size: 1234, RunTimeTicks: &rt, Path: "/media/secret/path.mkv"}); err != nil {
		t.Fatal(err)
	}
	srv := startTestServer(t, st, Config{ServerName: "HistoryTest"})

	now := time.Now().UTC()
	date := now.Format(analyticsHistoryDateLayout)
	rows, err := st.AnalyticsLibrarySnapshots(ctx, date, date)
	if err != nil {
		t.Fatalf("AnalyticsLibrarySnapshots: %v", err)
	}
	if len(rows) != 1 || rows[0].LibraryID != lib.ID || rows[0].Name != "History Library" ||
		rows[0].Items != 1 || rows[0].TotalBytes != 1234 {
		t.Fatalf("startup snapshot = %+v", rows)
	}

	// The narrow scheduler seam persists one row per job across its lifecycle.
	nowHook := now
	for _, ev := range []transcode.HistoryEvent{
		{Key: "hist-job", Owner: "owner-1", DeviceID: "dev-1", ItemID: "item-hist", State: "queued",
			Cost: transcode.Cost{CPU: 1, GPU: 1}, VideoCodec: "h264", AudioCodec: "aac",
			TranscodeReasons: []string{"AudioCodecNotSupported"}, EnqueuedAt: nowHook},
		{Key: "hist-job", Owner: "owner-1", DeviceID: "dev-1", ItemID: "item-hist", WorkerID: "local", State: "started",
			Cost: transcode.Cost{CPU: 1, GPU: 1}, VideoCodec: "h264", AudioCodec: "aac",
			TranscodeReasons: []string{"AudioCodecNotSupported"}, EnqueuedAt: nowHook, StartedAt: nowHook.Add(time.Second), WaitMS: 1000},
		{Key: "hist-job", Owner: "owner-1", DeviceID: "dev-1", ItemID: "item-hist", WorkerID: "local", State: "finished",
			Cost: transcode.Cost{CPU: 1, GPU: 1}, VideoCodec: "h264", AudioCodec: "aac",
			TranscodeReasons: []string{"AudioCodecNotSupported"}, EnqueuedAt: nowHook, StartedAt: nowHook.Add(time.Second),
			FinishedAt: nowHook.Add(3 * time.Second), WaitMS: 1000, RunMS: 2000},
	} {
		if err := recordTranscodeHistory(ctx, st, ev); err != nil {
			t.Fatalf("recordTranscodeHistory: %v", err)
		}
	}
	page, err := st.TranscodeHistoryPage(ctx, storage.TranscodeHistoryFilter{Limit: 10})
	if err != nil || page.Total != 1 || page.Items[0].State != "finished" || page.Items[0].RunMS != 2000 {
		t.Fatalf("transcode history after lifecycle = %+v err=%v", page, err)
	}

	// Old rows beyond the fixed retention windows are pruned while recent rows stay.
	old := now.Add(-200 * 24 * time.Hour)
	oldSnapshot := now.Add(-400 * 24 * time.Hour)
	if err := st.UpsertPlaybackHistory(ctx, storage.PlaybackHistoryRecord{
		PlaySessionID: "old-ps", UserID: "u", ItemID: "item-hist", StartedAt: old, LastActivityAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPlaybackHistory(ctx, storage.PlaybackHistoryRecord{
		PlaySessionID: "recent-ps", UserID: "u", ItemID: "item-hist", StartedAt: now, LastActivityAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTranscodeHistory(ctx, storage.TranscodeHistoryRecord{
		JobKey: "old-job", State: "finished", EnqueuedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
		SnapshotDate: oldSnapshot.Format(analyticsHistoryDateLayout), LibraryID: lib.ID,
	}); err != nil {
		t.Fatal(err)
	}
	deleted, err := srv.pruneAnalyticsHistory(ctx, now)
	if err != nil {
		t.Fatalf("pruneAnalyticsHistory: %v", err)
	}
	if deleted != 3 {
		t.Fatalf("pruned = %d, want 3", deleted)
	}
	if _, err := st.GetPlaybackHistory(ctx, "old-ps"); err == nil {
		t.Fatal("old playback row survived prune")
	}
	if _, err := st.GetPlaybackHistory(ctx, "recent-ps"); err != nil {
		t.Fatalf("recent playback row pruned: %v", err)
	}
	if _, err := st.GetTranscodeHistory(ctx, "old-job"); err == nil {
		t.Fatal("old transcode row survived prune")
	}
	if _, err := st.GetTranscodeHistory(ctx, "hist-job"); err != nil {
		t.Fatalf("recent transcode row pruned: %v", err)
	}
	snapEvents := srv.telemetry.Snapshot().EventCounts
	if snapEvents[string(telemetry.EventAnalyticsSnapshotRecorded)] < 1 ||
		snapEvents[string(telemetry.EventAnalyticsHistoryPruned)] < 1 {
		t.Fatalf("analytics background event counts = %+v", snapEvents)
	}
}

func TestAnalyticsSnapshotProfilesWrittenFromCatalog(t *testing.T) {
	ctx := context.Background()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "profiles.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	movies := storage.Library{ID: "lib-profile-movies", Name: "Profile Movies", CollectionType: storage.CollectionTypeMovies}
	music := storage.Library{ID: "lib-profile-music", Name: "Profile Music", CollectionType: storage.CollectionTypeMusic}
	for _, lib := range []storage.Library{movies, music} {
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatal(err)
		}
	}
	fullHD, fullHDH := 1920, 1080
	hd, hdH := 1280, 720
	for _, item := range []storage.Item{
		{ID: "profile-movie-1", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Profile Movie One", Size: 2000,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "h264", Width: &fullHD, Height: &fullHDH}}},
		{ID: "profile-movie-2", Type: storage.ItemTypeMovie, LibraryID: movies.ID, Name: "Profile Movie Two", Size: 1000,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeVideo, Codec: "hevc", Width: &hd, Height: &hdH}}},
		{ID: "profile-song", Type: storage.ItemTypeAudio, LibraryID: music.ID, Name: "Profile Song", Size: 100,
			MediaStreams: []storage.MediaStreamRef{{Type: storage.StreamTypeAudio, Codec: "flac"}}},
	} {
		if err := st.UpsertItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	_ = startTestServer(t, st, Config{ServerName: "SnapshotProfilesTest"})
	date := time.Now().UTC().Format(analyticsHistoryDateLayout)
	rows, err := st.AnalyticsLibrarySnapshots(ctx, date, date)
	if err != nil {
		t.Fatalf("AnalyticsLibrarySnapshots: %v", err)
	}
	byLibrary := map[storage.LibraryID]storage.LibrarySnapshotDaily{}
	for _, row := range rows {
		byLibrary[row.LibraryID] = row
	}
	movieRow, ok := byLibrary[movies.ID]
	if !ok {
		t.Fatalf("movie snapshot row missing: %+v", rows)
	}
	if movieRow.Items != 2 || movieRow.TotalBytes != 3000 ||
		movieRow.ResolutionProfile["1920x1080"] != 1 || movieRow.ResolutionProfile["1280x720"] != 1 ||
		movieRow.VideoCodecProfile["h264"] != 1 || movieRow.VideoCodecProfile["hevc"] != 1 {
		t.Fatalf("movie snapshot profile = %+v", movieRow)
	}
	musicRow, ok := byLibrary[music.ID]
	if !ok {
		t.Fatalf("music snapshot row missing: %+v", rows)
	}
	if musicRow.ResolutionProfile == nil || len(musicRow.ResolutionProfile) != 0 ||
		musicRow.VideoCodecProfile == nil || len(musicRow.VideoCodecProfile) != 0 {
		t.Fatalf("audio-only library should record an explicit empty profile: %+v", musicRow)
	}
}
