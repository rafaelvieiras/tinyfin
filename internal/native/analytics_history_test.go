package native

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func seedAnalyticsHistory(t *testing.T, e *nativeTestEnv) (libraryID storage.LibraryID) {
	t.Helper()
	ctx := context.Background()
	libraryID = storage.LibraryID(guid.New())
	if err := e.st.UpsertLibrary(ctx, storage.Library{ID: libraryID, Name: "History Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	runtime := int64(60_000_000)
	for _, item := range []storage.Item{
		{ID: "hist-movie-1", Type: storage.ItemTypeMovie, LibraryID: libraryID, Name: "Movie One", RunTimeTicks: &runtime, Path: "/media/secret/one.mkv"},
		{ID: "hist-movie-2", Type: storage.ItemTypeMovie, LibraryID: libraryID, Name: "Movie Two", RunTimeTicks: &runtime, Path: "/media/secret/two.mkv"},
	} {
		if err := e.st.UpsertItem(ctx, item); err != nil {
			t.Fatalf("UpsertItem: %v", err)
		}
	}
	for _, device := range []storage.Device{
		{ID: "dev-history-1", Name: "Living Room TV", LastUserID: e.admin.ID, AppName: "Test", AppVersion: "1"},
		{ID: "dev-history-2", Name: "Phone", LastUserID: e.user.ID, AppName: "Test", AppVersion: "1"},
	} {
		if err := e.st.UpsertDevice(ctx, device); err != nil {
			t.Fatalf("UpsertDevice: %v", err)
		}
	}
	now := e.clock.now().UTC()
	for _, record := range []storage.PlaybackHistoryRecord{
		{PlaySessionID: "ps-history-1", DeviceID: "dev-history-1", UserID: e.admin.ID, ItemID: "hist-movie-1",
			PlayMethod: "DirectPlay", PositionTicks: 30_000_000, RuntimeTicks: 60_000_000,
			StartedAt: now.Add(-1 * time.Hour), LastActivityAt: now.Add(-50 * time.Minute), Completed: true},
		{PlaySessionID: "ps-history-2", DeviceID: "dev-history-2", UserID: e.user.ID, ItemID: "hist-movie-2",
			PlayMethod: "Transcode", PositionTicks: 10_000_000, RuntimeTicks: 60_000_000,
			StartedAt: now.Add(-2 * time.Hour), LastActivityAt: now.Add(-100 * time.Minute), Completed: false},
	} {
		if err := e.st.UpsertPlaybackHistory(ctx, record); err != nil {
			t.Fatalf("UpsertPlaybackHistory: %v", err)
		}
	}
	mkTranscode := func(key, owner, item, worker, state string, wait, run int64, started bool, reason string) storage.TranscodeHistoryRecord {
		rec := storage.TranscodeHistoryRecord{
			JobKey: key, Owner: owner, DeviceID: "dev-history-1", ItemID: storage.ItemID(item), WorkerID: worker,
			State: state, CostCPU: 1, CostGPU: 1, VideoCodec: "h264", AudioCodec: "aac",
			TranscodeReasons: []string{"AudioCodecNotSupported"}, Reason: reason, WaitMS: wait, RunMS: run,
			EnqueuedAt: now.Add(-time.Hour),
		}
		if started {
			s := now.Add(-50 * time.Minute)
			rec.StartedAt = &s
		}
		if state == storage.TranscodeHistoryFinished || state == storage.TranscodeHistoryFailed || state == storage.TranscodeHistoryStopped || state == storage.TranscodeHistoryRejected {
			f := now.Add(-40 * time.Minute)
			rec.FinishedAt = &f
		}
		return rec
	}
	for _, rec := range []storage.TranscodeHistoryRecord{
		mkTranscode("hist-job-1", string(e.admin.ID), "hist-movie-1", "local", storage.TranscodeHistoryFinished, 100, 200, true, ""),
		mkTranscode("hist-job-2", string(e.user.ID), "hist-movie-2", "remote-1", storage.TranscodeHistoryFailed, 200, 400, true, "ffmpeg exit"),
		mkTranscode("hist-job-3", string(e.admin.ID), "hist-movie-1", "local", storage.TranscodeHistoryStopped, 300, 600, true, "stopped"),
		mkTranscode("hist-job-4", string(e.user.ID), "hist-movie-2", "", storage.TranscodeHistoryRejected, 400, 0, false, "timeout"),
	} {
		if err := e.st.UpsertTranscodeHistory(ctx, rec); err != nil {
			t.Fatalf("UpsertTranscodeHistory: %v", err)
		}
	}
	return libraryID
}

func TestAnalyticsHistoryRoutesAuthScopesAndBounds(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	routes := []string{"/v1/analytics/activity", "/v1/transcode/history", "/v1/transcode/stats"}
	for _, path := range routes {
		status, _, raw := e.do(http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeAuthenticationRequired {
			t.Errorf("unauthenticated %s = %d %s", path, status, raw)
		}
		status, _, raw = e.do(http.MethodGet, path, userSess, nil)
		if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
			t.Errorf("non-admin %s = %d %s", path, status, raw)
		}
		status, hdr, raw := e.do(http.MethodPost, path, adminSess, nil)
		if status != http.StatusMethodNotAllowed || decodeProblem(t, raw).Code != CodeMethodNotAllowed || hdr.Get("Allow") != "GET" {
			t.Errorf("POST %s = %d %s allow=%q", path, status, raw, hdr.Get("Allow"))
		}
	}
	for _, path := range []string{"/v1/analytics/activity/", "/v1/Analytics/activity", "/v1/transcode/history/", "/v1/transcode/stats/", "/v1/Transcode/stats", "/v1/analytics/unknown-history"} {
		status, _, raw := e.do(http.MethodGet, path, adminSess, nil)
		if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
			t.Errorf("unknown/case-variant %s = %d %s", path, status, raw)
		}
	}
	_, secret, status, raw := e.createKey(adminSess, "history-reader", []string{scopes.SystemRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create reader key: %d %s", status, raw)
	}
	for _, path := range routes {
		status, _, raw := e.do(http.MethodGet, path, e.bearer(secret), nil)
		if status != http.StatusOK {
			t.Errorf("system:read key %s = %d %s", path, status, raw)
			continue
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "tfk_") || strings.Contains(string(raw), e.adminT) {
			t.Errorf("%s leaked a credential: %s", path, raw)
		}
	}
}

func TestAnalyticsActivityRoutePopulatedPagingAndValidation(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	libID := seedAnalyticsHistory(t, e)

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/activity?range=7d&limit=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("activity = %d %s", status, raw)
	}
	for _, leak := range []string{"/media/", "secret", "password", "tfk_", "http://", "https://"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("activity response leaked %q: %s", leak, raw)
		}
	}
	var dto analyticsActivityHistoryDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode activity: %v %s", err, raw)
	}
	if dto.Range.Key != "7d" || len(dto.Buckets) != 7 || dto.Total != 2 || len(dto.History) != 1 || !dto.HasMore || dto.Limit != 1 || dto.Offset != 0 {
		t.Fatalf("activity shape = %+v", dto)
	}
	var plays, users, completed int
	for _, b := range dto.Buckets {
		plays += b.Plays
		users += b.ActiveUsers
		completed += b.Completed
	}
	if plays != 2 || users != 2 || completed != 1 {
		t.Fatalf("activity buckets = %+v", dto.Buckets)
	}
	first := dto.History[0]
	if first.PlaySessionID != "ps-history-1" || first.Owner != string(e.admin.ID) || first.OwnerName != "admin" ||
		first.DeviceID != "dev-history-1" || first.DeviceName != "Living Room TV" ||
		first.ItemID != "hist-movie-1" || first.ItemName != "Movie One" ||
		first.PlayMethod != "DirectPlay" || !first.Completed || first.PositionTicks != 30_000_000 ||
		first.PositionSeconds != 3 || first.RuntimeSeconds != 6 || first.EndedAt != nil {
		t.Fatalf("first playback history = %+v", first)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/activity?range=7d&limit=1&offset=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("activity page 2 = %d %s", status, raw)
	}
	var second analyticsActivityHistoryDTO
	_ = json.Unmarshal(raw, &second)
	if len(second.History) != 1 || second.History[0].PlaySessionID != "ps-history-2" || second.History[0].Completed || second.HasMore {
		t.Fatalf("second page = %+v", second)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/activity?range=90d&library="+string(libID), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered activity = %d %s", status, raw)
	}
	var filtered analyticsActivityHistoryDTO
	_ = json.Unmarshal(raw, &filtered)
	if filtered.Library != string(libID) || len(filtered.Buckets) != 90 || filtered.Total != 2 {
		t.Fatalf("filtered activity = %+v", filtered)
	}
	otherLib := storage.LibraryID(guid.New())
	if err := e.st.UpsertLibrary(context.Background(), storage.Library{ID: otherLib, Name: "Empty"}); err != nil {
		t.Fatal(err)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/activity?library="+string(otherLib), adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"history":[]`) || !strings.Contains(string(raw), `"total":0`) {
		t.Fatalf("empty library activity = %d %s", status, raw)
	}

	for _, tc := range []struct {
		query string
		field string
	}{
		{"range=1y", "range"},
		{"limit=0", "limit"},
		{"limit=201", "limit"},
		{"offset=-1", "offset"},
		{"offset=1000001", "offset"},
		{"library=not-a-guid", "library"},
		{"library=" + "x%27%20OR%201%3D1--", "library"},
	} {
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/activity?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.query, p)
		}
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/activity?library="+guid.New(), adminSess, nil)
	if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
		t.Fatalf("unknown library activity = %d %s", status, raw)
	}
}

func TestTranscodeHistoryRouteFiltersPagingAndValidation(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	seedAnalyticsHistory(t, e)

	status, _, raw := e.do(http.MethodGet, "/v1/transcode/history?limit=2", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("transcode history = %d %s", status, raw)
	}
	for _, leak := range []string{"/media/", "secret", "password", "tfk_", "http://", "https://"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("transcode history leaked %q: %s", leak, raw)
		}
	}
	var dto transcodeHistoryDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode transcode history: %v %s", err, raw)
	}
	if dto.Total != 4 || len(dto.Items) != 2 || !dto.HasMore || dto.Limit != 2 {
		t.Fatalf("transcode history page = %+v", dto)
	}
	if dto.Items[0].OwnerName != "admin" && dto.Items[0].OwnerName != "user" {
		t.Fatalf("owner name not resolved: %+v", dto.Items[0])
	}
	if dto.Items[0].ItemName == "" || dto.Items[0].DeviceName == "" || dto.Items[0].Cost.CPU != 1 || dto.Items[0].Cost.GPU != 1 {
		t.Fatalf("transcode history item fields = %+v", dto.Items[0])
	}

	status, _, raw = e.do(http.MethodGet, "/v1/transcode/history?limit=2&offset=2", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("transcode history page 2 = %d %s", status, raw)
	}
	var page2 transcodeHistoryDTO
	_ = json.Unmarshal(raw, &page2)
	if len(page2.Items) != 2 || page2.HasMore || page2.Total != 4 {
		t.Fatalf("transcode history page 2 = %+v", page2)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/transcode/history?state=failed", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("failed history = %d %s", status, raw)
	}
	var failed transcodeHistoryDTO
	_ = json.Unmarshal(raw, &failed)
	if failed.Total != 1 || len(failed.Items) != 1 || failed.Items[0].JobKey != "hist-job-2" ||
		failed.Items[0].State != "failed" || failed.Items[0].Reason != "ffmpeg exit" ||
		failed.Items[0].OwnerName != "user" || failed.Items[0].ItemName != "Movie Two" {
		t.Fatalf("failed history = %+v", failed)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/transcode/history?owner="+string(e.admin.ID), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("owner history = %d %s", status, raw)
	}
	var owned transcodeHistoryDTO
	_ = json.Unmarshal(raw, &owned)
	if owned.Total != 2 || len(owned.Items) != 2 {
		t.Fatalf("owner history = %+v", owned)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/transcode/history?owner=nobody", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) || !strings.Contains(string(raw), `"total":0`) {
		t.Fatalf("empty transcode history = %d %s", status, raw)
	}

	for _, tc := range []struct {
		query string
		field string
	}{
		{"limit=0", "limit"},
		{"limit=201", "limit"},
		{"offset=-1", "offset"},
		{"state=unknown", "state"},
		{"owner=" + strings.Repeat("a", 201), "owner"},
		{"owner=alice%27%20OR%201%3D1--", "owner"},
		{"owner=bad%00name", "owner"},
	} {
		status, _, raw := e.do(http.MethodGet, "/v1/transcode/history?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.query, p)
		}
	}
}

func TestTranscodeStatsRouteAggregatesAndEmptyShape(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	seedAnalyticsHistory(t, e)

	status, _, raw := e.do(http.MethodGet, "/v1/transcode/stats?range=24h", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("stats = %d %s", status, raw)
	}
	for _, leak := range []string{"/media/", "secret", "password", "tfk_", "http://", "https://"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("stats leaked %q: %s", leak, raw)
		}
	}
	var stats transcodeStatsDTO
	if err := json.Unmarshal(raw, &stats); err != nil {
		t.Fatalf("decode stats: %v %s", err, raw)
	}
	if stats.Range.Key != "24h" || stats.Total != 4 || stats.States.Finished != 1 || stats.States.Failed != 1 ||
		stats.States.Stopped != 1 || stats.States.Rejected != 1 || stats.States.Queued != 0 || stats.States.Started != 0 ||
		stats.Finished != 1 || stats.Failed != 1 || stats.Stopped != 1 || stats.Rejected != 1 {
		t.Fatalf("stats states = %+v", stats)
	}
	if stats.Workers != 2 {
		t.Fatalf("stats workers = %d, want 2", stats.Workers)
	}
	if stats.WaitMS.Samples != 4 || stats.WaitMS.P50MS == nil || *stats.WaitMS.P50MS != 200 ||
		stats.WaitMS.P95MS == nil || *stats.WaitMS.P95MS != 400 {
		t.Fatalf("stats wait_ms = %+v", stats.WaitMS)
	}
	if stats.RunMS.Samples != 3 || stats.RunMS.P50MS == nil || *stats.RunMS.P50MS != 400 ||
		stats.RunMS.P95MS == nil || *stats.RunMS.P95MS != 600 {
		t.Fatalf("stats run_ms = %+v", stats.RunMS)
	}
	if len(stats.TopOwners) != 2 {
		t.Fatalf("stats top owners = %+v", stats.TopOwners)
	}
	ownersByName := map[string]int{}
	for _, row := range stats.TopOwners {
		ownersByName[row.OwnerName] = row.Jobs
	}
	if ownersByName["admin"] != 2 || ownersByName["user"] != 2 {
		t.Fatalf("stats top owners = %+v", stats.TopOwners)
	}
	if len(stats.TopItems) != 2 || stats.TopItems[0].ItemID != "hist-movie-1" || stats.TopItems[0].ItemName != "Movie One" ||
		stats.TopItems[0].Jobs != 2 || stats.TopItems[1].Jobs != 2 {
		t.Fatalf("stats top items = %+v", stats.TopItems)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/transcode/stats?range=1y", adminSess, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid range stats = %d %s", status, raw)
	}
	if p := decodeProblem(t, raw); p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != "range" {
		t.Fatalf("invalid range problem = %+v", p)
	}

	// Empty state: zero totals, null percentiles (finite-sample guard), empty arrays.
	empty := newNativeEnv(t)
	status, _, raw = empty.do(http.MethodGet, "/v1/transcode/stats?range=24h", sessionHeader(empty.adminT), nil)
	if status != http.StatusOK {
		t.Fatalf("empty stats = %d %s", status, raw)
	}
	for _, want := range []string{`"total":0`, `"workers":0`, `"p50_ms":null`, `"p95_ms":null`, `"top_owners":[]`, `"top_items":[]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("empty stats missing %s: %s", want, raw)
		}
	}
	var emptyStats transcodeStatsDTO
	if err := json.Unmarshal(raw, &emptyStats); err != nil {
		t.Fatalf("decode empty stats: %v", err)
	}
	if emptyStats.WaitMS.Samples != 0 || emptyStats.RunMS.Samples != 0 || emptyStats.WaitMS.P50MS != nil || emptyStats.WaitMS.P95MS != nil {
		t.Fatalf("empty stats = %+v", emptyStats)
	}

	// Empty activity shape.
	status, _, raw = empty.do(http.MethodGet, "/v1/analytics/activity", sessionHeader(empty.adminT), nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"history":[]`) || !strings.Contains(string(raw), `"total":0`) ||
		!strings.Contains(string(raw), `"has_more":false`) {
		t.Fatalf("empty activity = %d %s", status, raw)
	}
	// Empty transcode history shape.
	status, _, raw = empty.do(http.MethodGet, "/v1/transcode/history", sessionHeader(empty.adminT), nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) || !strings.Contains(string(raw), `"total":0`) {
		t.Fatalf("empty transcode history = %d %s", status, raw)
	}
}
