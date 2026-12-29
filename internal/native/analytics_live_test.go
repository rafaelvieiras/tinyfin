package native

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func TestAnalyticsLiveRoutesAuthScopesAndValidation(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	routes := []string{"/v1/analytics/bandwidth", "/v1/analytics/devices", "/v1/analytics/alerts"}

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
		if status != http.StatusMethodNotAllowed || hdr.Get("Allow") != "GET" || decodeProblem(t, raw).Code != CodeMethodNotAllowed {
			t.Errorf("POST %s = %d %s allow=%q", path, status, raw, hdr.Get("Allow"))
		}
	}
	for _, path := range []string{
		"/v1/Analytics/bandwidth", "/v1/analytics/bandwidth/", "/v1/analytics/devices/",
		"/v1/analytics/alerts/", "/v1/analytics/unknown", "/v1/Analytics/devices", "/v1/analytics/Alerts",
	} {
		status, _, raw := e.do(http.MethodGet, path, adminSess, nil)
		if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
			t.Errorf("unknown/case-variant %s = %d %s", path, status, raw)
		}
	}

	_, secret, status, raw := e.createKey(adminSess, "live-reader", []string{scopes.SystemRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create reader key: %d %s", status, raw)
	}
	before := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)]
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
	if got := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)] - before; got != 3 {
		t.Fatalf("analytics.api.requests delta = %d, want 3", got)
	}

	validation := []struct {
		path  string
		field string
	}{
		{"/v1/analytics/bandwidth?limit=0", "limit"},
		{"/v1/analytics/bandwidth?limit=501", "limit"},
		{"/v1/analytics/bandwidth?limit=x", "limit"},
		{"/v1/analytics/devices?limit=0", "limit"},
		{"/v1/analytics/devices?limit=501", "limit"},
		{"/v1/analytics/devices?limit=x", "limit"},
		{"/v1/analytics/devices?activity_days=0", "activity_days"},
		{"/v1/analytics/devices?activity_days=91", "activity_days"},
		{"/v1/analytics/devices?activity_days=x", "activity_days"},
		{"/v1/analytics/alerts?max_queue=-1", "max_queue"},
		{"/v1/analytics/alerts?max_queue=10001", "max_queue"},
		{"/v1/analytics/alerts?max_queue=x", "max_queue"},
		{"/v1/analytics/alerts?failure_ratio=-0.1", "failure_ratio"},
		{"/v1/analytics/alerts?failure_ratio=1.1", "failure_ratio"},
		{"/v1/analytics/alerts?failure_ratio=x", "failure_ratio"},
		{"/v1/analytics/alerts?failure_ratio=NaN", "failure_ratio"},
		{"/v1/analytics/alerts?wait_p95_ms=-1", "wait_p95_ms"},
		{"/v1/analytics/alerts?wait_p95_ms=3600001", "wait_p95_ms"},
		{"/v1/analytics/alerts?wait_p95_ms=x", "wait_p95_ms"},
		{"/v1/analytics/alerts?capacity_pct=-1", "capacity_pct"},
		{"/v1/analytics/alerts?capacity_pct=101", "capacity_pct"},
		{"/v1/analytics/alerts?capacity_pct=x", "capacity_pct"},
		{"/v1/analytics/alerts?invalid_events=-1", "invalid_events"},
		{"/v1/analytics/alerts?invalid_events=1000001", "invalid_events"},
		{"/v1/analytics/alerts?invalid_events=x", "invalid_events"},
	}
	for _, tc := range validation {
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

func TestAnalyticsBandwidthRouteEmptyAndPopulated(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	ctx := context.Background()
	now := e.clock.now().UTC()
	if err := e.st.UpsertLibrary(ctx, storage.Library{ID: "lib-bw", Name: "BW", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	if err := e.st.UpsertItem(ctx, storage.Item{ID: "bw-movie", Type: storage.ItemTypeMovie, LibraryID: "lib-bw", Name: "Bandwidth Movie"}); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}
	if err := e.st.SaveSession(ctx, storage.Session{
		DeviceID: "dev-1", UserID: e.admin.ID, SessionID: "s-bw", UserName: "admin", Client: "Jellyfin Web",
		DeviceName: "Living Room", AppVersion: "10.10.0", RemoteEndPoint: "203.0.113.7", LastActivityDate: now,
	}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	tr := bandwidth.NewTracker(bandwidth.Config{WindowSeconds: 10, MaxSessions: 8, IdleTTL: 30 * time.Second, Now: e.clock.now})
	tr.Add(bandwidth.Meta{PlaySessionID: "ps-1", DeviceID: "dev-1", ItemID: "bw-movie", Owner: string(e.admin.ID), Kind: bandwidth.KindHLS}, 8_125_000)
	tr.Add(bandwidth.Meta{PlaySessionID: "ps-2", DeviceID: "dev-unknown", ItemID: "missing-item", Owner: "ghost", Kind: bandwidth.KindDirect}, 3_750_000)
	e.bandwidthFn = func() bandwidth.Snapshot { return tr.Snapshot() }

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/bandwidth", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("bandwidth = %d %s", status, raw)
	}
	for _, leaked := range []string{"203.0.113.7", "/media/", "Bearer", "tfk_", "m3u8"} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("bandwidth response leaked %q: %s", leaked, raw)
		}
	}
	var dto analyticsBandwidthDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode bandwidth: %v %s", err, raw)
	}
	if !dto.SampledAt.Equal(now) || dto.WindowSeconds != 10 || dto.IdleTTLSeconds != 30 ||
		dto.ActiveSessions != 2 || dto.CombinedBitrateBPS != 9_500_000 || dto.PeakCombinedBitrateBPS != 9_500_000 ||
		dto.Truncated || len(dto.Sessions) != 2 || len(dto.BitrateBands) != 5 {
		t.Fatalf("bandwidth dto = %+v", dto)
	}
	if dto.BitrateBands[2].Key != "5_to_10_mbps" || dto.BitrateBands[2].Sessions != 1 ||
		dto.BitrateBands[1].Key != "2_to_5_mbps" || dto.BitrateBands[1].Sessions != 1 {
		t.Fatalf("bands = %+v", dto.BitrateBands)
	}
	first, second := dto.Sessions[0], dto.Sessions[1]
	if first.PlaySessionID != "ps-1" || first.DeviceID != "dev-1" || first.DeviceName != "Living Room" ||
		first.ItemID != "bw-movie" || first.ItemName != "Bandwidth Movie" || first.Owner != string(e.admin.ID) ||
		first.OwnerName != "admin" || first.Kind != "hls" || first.Bytes != 8_125_000 ||
		first.BitrateBPS != 6_500_000 || first.PeakBitrateBPS != 6_500_000 {
		t.Fatalf("first session = %+v", first)
	}
	if second.PlaySessionID != "ps-2" || second.DeviceID != "dev-unknown" || second.DeviceName != "" ||
		second.ItemName != "" || second.OwnerName != "" || second.BitrateBPS != 3_000_000 || second.PeakBitrateBPS != 3_000_000 {
		t.Fatalf("second session = %+v", second)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/bandwidth?limit=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("limited bandwidth = %d %s", status, raw)
	}
	var limited analyticsBandwidthDTO
	if err := json.Unmarshal(raw, &limited); err != nil {
		t.Fatalf("decode limited: %v", err)
	}
	if len(limited.Sessions) != 1 || limited.Sessions[0].PlaySessionID != "ps-1" || !limited.Truncated ||
		limited.ActiveSessions != 2 || limited.CombinedBitrateBPS != 9_500_000 {
		t.Fatalf("limited bandwidth = %+v", limited)
	}

	// Empty shape without a tracker callback.
	e2 := newNativeEnv(t)
	status, _, raw = e2.do(http.MethodGet, "/v1/analytics/bandwidth", sessionHeader(e2.adminT), nil)
	if status != http.StatusOK {
		t.Fatalf("empty bandwidth = %d %s", status, raw)
	}
	if !strings.Contains(string(raw), `"sessions":[]`) || !strings.Contains(string(raw), `"bitrate_bands":[`) ||
		strings.Contains(string(raw), `"sessions":null`) {
		t.Fatalf("empty bandwidth shape = %s", raw)
	}
	var empty analyticsBandwidthDTO
	if err := json.Unmarshal(raw, &empty); err != nil {
		t.Fatalf("decode empty bandwidth: %v", err)
	}
	if empty.ActiveSessions != 0 || empty.CombinedBitrateBPS != 0 || empty.PeakCombinedBitrateBPS != 0 ||
		len(empty.Sessions) != 0 || len(empty.BitrateBands) != 5 || empty.WindowSeconds != bandwidth.DefaultWindowSeconds {
		t.Fatalf("empty bandwidth dto = %+v", empty)
	}
	for _, band := range empty.BitrateBands {
		if band.Sessions != 0 {
			t.Fatalf("empty band = %+v", band)
		}
	}
}

func TestAnalyticsDevicesRouteEmptyAndPopulated(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	ctx := context.Background()
	now := e.clock.now().UTC()
	if err := e.st.UpsertLibrary(ctx, storage.Library{ID: "lib-devices", Name: "Devices", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	items := []storage.Item{
		{ID: "dev-item-1", Type: storage.ItemTypeMovie, LibraryID: "lib-devices", Name: "Device Movie", MediaStreams: []storage.MediaStreamRef{
			{Type: storage.StreamTypeVideo, Codec: "h264"}, {Type: storage.StreamTypeAudio, Codec: "aac"},
		}},
		{ID: "dev-item-2", Type: storage.ItemTypeMovie, LibraryID: "lib-devices", Name: "Second Movie", MediaStreams: []storage.MediaStreamRef{
			{Type: storage.StreamTypeVideo, Codec: "hevc"}, {Type: storage.StreamTypeAudio, Codec: "ac3"},
		}},
	}
	for _, item := range items {
		if err := e.st.UpsertItem(ctx, item); err != nil {
			t.Fatalf("UpsertItem: %v", err)
		}
	}
	for _, device := range []storage.Device{
		{ID: "dev-tv", Name: "TV", AppName: "Jellyfin Web", AppVersion: "10.10.0", LastUserID: e.admin.ID, LastUserName: "admin", DateLastActivity: now.Add(-30 * time.Minute)},
		{ID: "dev-old", Name: "Old Box", AppName: "Android", LastUserID: e.user.ID, LastUserName: "user", DateLastActivity: now.Add(-60 * 24 * time.Hour)},
	} {
		if err := e.st.UpsertDevice(ctx, device); err != nil {
			t.Fatalf("UpsertDevice: %v", err)
		}
	}
	custom := "Living Room TV"
	if err := e.st.SetDeviceOptions(ctx, "dev-tv", &custom); err != nil {
		t.Fatalf("SetDeviceOptions: %v", err)
	}
	if err := e.st.SaveSession(ctx, storage.Session{
		DeviceID: "dev-tv", UserID: e.admin.ID, SessionID: "s-tv", UserName: "admin", Client: "Jellyfin Web",
		DeviceName: "Living Room", AppVersion: "10.10.0", RemoteEndPoint: "203.0.113.7", LastActivityDate: now.Add(-10 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveSession tv: %v", err)
	}
	if err := e.st.SaveSession(ctx, storage.Session{
		DeviceID: "dev-phone", UserID: e.admin.ID, SessionID: "s-phone", UserName: "admin", Client: "Jellyfin Android",
		DeviceName: "Phone", AppVersion: "2.5.0", RemoteEndPoint: "198.51.100.9", LastActivityDate: now.Add(-2 * time.Hour),
	}); err != nil {
		t.Fatalf("SaveSession phone: %v", err)
	}
	adminID := e.admin.ID
	for _, entry := range []storage.ActivityEntry{
		{Name: "login", Type: storage.ActivityTypeSessionStarted, Date: now.Add(-1 * time.Hour), UserID: &adminID},
		{Name: "play", Type: storage.ActivityTypeVideoPlayback, Date: now.Add(-48 * time.Hour), UserID: &adminID},
		{Name: "old", Type: storage.ActivityTypeSessionStarted, Date: now.Add(-10 * 24 * time.Hour), UserID: &adminID},
	} {
		if _, err := e.st.AppendActivityEntry(ctx, entry); err != nil {
			t.Fatalf("AppendActivityEntry: %v", err)
		}
	}
	tr := bandwidth.NewTracker(bandwidth.Config{WindowSeconds: 10, MaxSessions: 8, IdleTTL: 30 * time.Second, Now: e.clock.now})
	tr.Add(bandwidth.Meta{PlaySessionID: "ps-tv", DeviceID: "dev-tv", ItemID: "dev-item-1", Owner: string(e.admin.ID), Kind: bandwidth.KindHLS}, 5_000_000)
	tr.Add(bandwidth.Meta{PlaySessionID: "ps-phone", DeviceID: "dev-phone", ItemID: "dev-item-2", Owner: string(e.admin.ID), Kind: bandwidth.KindProgressive}, 2_500_000)
	e.bandwidthFn = func() bandwidth.Snapshot { return tr.Snapshot() }
	e.transcodeFn = func() transcode.SchedulerSnapshot {
		return transcode.SchedulerSnapshot{
			GeneratedAt: now,
			Jobs: []transcode.JobSnapshot{
				{Key: "j1", Owner: string(e.admin.ID), ItemID: "dev-item-1", State: "running", VideoCodec: "copy", AudioCodec: "aac", TranscodeReasons: []string{"AudioCodecNotSupported"}},
				{Key: "j2", Owner: string(e.admin.ID), ItemID: "dev-item-2", State: "running", VideoCodec: "h264", AudioCodec: "aac", TranscodeReasons: []string{"VideoCodecNotSupported", "AudioCodecNotSupported"}},
			},
			Queued: []transcode.QueuedJobSnapshot{
				{Key: "j3", Owner: string(e.admin.ID), ItemID: "dev-item-2", State: "queued", VideoCodec: "hevc", AudioCodec: "ac3", TranscodeReasons: []string{"VideoCodecNotSupported"}},
				{Key: "j4", Owner: string(e.admin.ID), ItemID: "dev-item-1", State: "queued", VideoCodec: "h264", AudioCodec: "aac"},
			},
			Summary: transcode.SchedulerSummary{Workers: 1, Running: 2, Queued: 2, Tracked: 4, Owners: 1},
		}
	}

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/devices", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("devices = %d %s", status, raw)
	}
	for _, leaked := range []string{"203.0.113.7", "198.51.100.9", "RemoteEndPoint", "/media/", "Bearer", "tfk_"} {
		if strings.Contains(string(raw), leaked) {
			t.Errorf("devices response leaked %q: %s", leaked, raw)
		}
	}
	var dto analyticsDevicesDTO
	if err := json.Unmarshal(raw, &dto); err != nil {
		t.Fatalf("decode devices: %v %s", err, raw)
	}
	if !dto.GeneratedAt.Equal(now) || dto.ActivityDays != 7 || dto.Total != 3 || dto.Truncated ||
		len(dto.Devices) != 3 || len(dto.Platforms) != 3 || len(dto.CodecMatrix) != 2 || len(dto.TranscodeHotspots) != 5 {
		t.Fatalf("devices dto = %+v", dto)
	}
	if dto.ActivityEntries != 2 {
		t.Fatalf("activity entries in 7 days = %d, want 2", dto.ActivityEntries)
	}
	tv, phone, old := dto.Devices[0], dto.Devices[1], dto.Devices[2]
	if tv.DeviceID != "dev-tv" || tv.Name != "Living Room TV" || tv.AppName != "Jellyfin Web" || tv.AppVersion != "10.10.0" ||
		tv.Platform != "Jellyfin Web" || tv.LastUserID != string(e.admin.ID) || tv.LastUserName != "admin" ||
		!tv.HasSession || tv.ActiveStreams != 1 || tv.StreamingBytes != 5_000_000 || tv.BitrateBPS != 4_000_000 ||
		tv.RecentActivityCount != 2 || tv.HealthScore != 100 || tv.LastActivity == nil || !tv.LastActivity.Equal(now.Add(-10*time.Minute)) {
		t.Fatalf("tv device = %+v", tv)
	}
	if phone.DeviceID != "dev-phone" || phone.Name != "Phone" || phone.Platform != "Jellyfin Android" ||
		!phone.HasSession || phone.ActiveStreams != 1 || phone.HealthScore != 92 || phone.LastActivity == nil ||
		!phone.LastActivity.Equal(now.Add(-2*time.Hour)) {
		t.Fatalf("phone device = %+v", phone)
	}
	if old.DeviceID != "dev-old" || old.Platform != "Android" || old.HasSession || old.ActiveStreams != 0 ||
		old.RecentActivityCount != 0 || old.HealthScore != 18 || old.LastActivity == nil ||
		!old.LastActivity.Equal(now.Add(-60*24*time.Hour)) {
		t.Fatalf("old device = %+v", old)
	}
	for _, dev := range dto.Devices {
		sum, keys := 0, map[string]bool{}
		for _, comp := range dev.Health.Components {
			sum += comp.Score
			keys[comp.Key] = true
			if comp.Score < 0 || comp.Score > comp.Max {
				t.Errorf("component out of range: %+v", comp)
			}
		}
		if sum != dev.Health.Score || sum != dev.HealthScore || dev.HealthScore < 0 || dev.HealthScore > 100 {
			t.Errorf("health breakdown mismatch: %+v score=%d", dev.Health, dev.HealthScore)
		}
		for _, key := range []string{"recency", "session", "stream", "activity_log", "metadata"} {
			if !keys[key] {
				t.Errorf("device %s missing health component %s: %+v", dev.DeviceID, key, dev.Health.Components)
			}
		}
	}
	if dto.Platforms[0].Platform != "Android" || dto.Platforms[1].Platform != "Jellyfin Android" || dto.Platforms[2].Platform != "Jellyfin Web" {
		t.Fatalf("platform order = %+v", dto.Platforms)
	}
	if dto.Platforms[1].Devices != 1 || dto.Platforms[1].Sessions != 1 || dto.Platforms[1].ActiveStreams != 1 ||
		dto.Platforms[2].Devices != 1 || dto.Platforms[2].Sessions != 1 || dto.Platforms[2].ActiveStreams != 1 ||
		dto.Platforms[0].Devices != 1 || dto.Platforms[0].Sessions != 0 {
		t.Fatalf("platform counts = %+v", dto.Platforms)
	}
	if dto.CodecMatrix[0].VideoCodec != "h264" || dto.CodecMatrix[0].AudioCodec != "aac" || dto.CodecMatrix[0].ActiveStreams != 1 ||
		dto.CodecMatrix[0].Devices != 1 || dto.CodecMatrix[0].Items != 1 || dto.CodecMatrix[1].VideoCodec != "hevc" {
		t.Fatalf("codec matrix = %+v", dto.CodecMatrix)
	}
	wantHotspots := []analyticsTranscodeHotspotDTO{
		{Reason: "AudioCodecNotSupported", VideoCodec: "copy", AudioCodec: "aac", Jobs: 1},
		{Reason: "AudioCodecNotSupported", VideoCodec: "h264", AudioCodec: "aac", Jobs: 1},
		{Reason: "VideoCodecNotSupported", VideoCodec: "h264", AudioCodec: "aac", Jobs: 1},
		{Reason: "VideoCodecNotSupported", VideoCodec: "hevc", AudioCodec: "ac3", Jobs: 1},
		{Reason: "unspecified", VideoCodec: "h264", AudioCodec: "aac", Jobs: 1},
	}
	for i, want := range wantHotspots {
		if dto.TranscodeHotspots[i] != want {
			t.Fatalf("hotspot %d = %+v, want %+v", i, dto.TranscodeHotspots[i], want)
		}
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/devices?limit=2&activity_days=1", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("filtered devices = %d %s", status, raw)
	}
	var filtered analyticsDevicesDTO
	if err := json.Unmarshal(raw, &filtered); err != nil {
		t.Fatalf("decode filtered devices: %v", err)
	}
	if filtered.ActivityDays != 1 || filtered.Total != 3 || !filtered.Truncated || len(filtered.Devices) != 2 ||
		filtered.ActivityEntries != 1 || filtered.Devices[0].RecentActivityCount != 1 {
		t.Fatalf("filtered devices = %+v", filtered)
	}

	// Empty database answers empty arrays rather than null.
	e2 := newNativeEnv(t)
	status, _, raw = e2.do(http.MethodGet, "/v1/analytics/devices", sessionHeader(e2.adminT), nil)
	if status != http.StatusOK {
		t.Fatalf("empty devices = %d %s", status, raw)
	}
	for _, needle := range []string{`"devices":[]`, `"platforms":[]`, `"codec_matrix":[]`, `"transcode_hotspots":[]`} {
		if !strings.Contains(string(raw), needle) {
			t.Fatalf("empty devices missing %s: %s", needle, raw)
		}
	}
	var empty analyticsDevicesDTO
	if err := json.Unmarshal(raw, &empty); err != nil {
		t.Fatalf("decode empty devices: %v", err)
	}
	if empty.Total != 0 || len(empty.Devices) != 0 || len(empty.Platforms) != 0 ||
		len(empty.CodecMatrix) != 0 || len(empty.TranscodeHotspots) != 0 || empty.ActivityEntries != 0 {
		t.Fatalf("empty devices dto = %+v", empty)
	}
}

func TestAnalyticsAlertsRouteThresholdsAndEmptyState(t *testing.T) {
	// Empty state: no events, no samples, no jobs/capacity/invalid telemetry.
	t.Run("empty", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		before := e.rec.Snapshot()
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		if !strings.Contains(string(raw), `"alerts":[]`) || strings.Contains(string(raw), `"alerts":null`) {
			t.Fatalf("empty alerts shape = %s", raw)
		}
		var dto analyticsAlertsDTO
		if err := json.Unmarshal(raw, &dto); err != nil {
			t.Fatalf("decode alerts: %v", err)
		}
		if len(dto.Alerts) != 0 || dto.Thresholds.MaxQueue != 5 || dto.Thresholds.FailureRatio != 0.25 ||
			dto.Thresholds.WaitP95MS != 5000 || dto.Thresholds.CapacityPct != 90 || dto.Thresholds.InvalidEvents != 0 {
			t.Fatalf("empty alerts dto = %+v", dto)
		}
		after := e.rec.Snapshot()
		if len(after.Events) != len(before.Events) || after.Invalid != before.Invalid ||
			after.Counters[string(telemetry.MetricAnalyticsAPIRequests)] != before.Counters[string(telemetry.MetricAnalyticsAPIRequests)]+1 {
			t.Fatalf("alerts mutated telemetry: before=%+v after=%+v", before, after)
		}
	})

	t.Run("telemetry_invalid_events", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		e.rec.Emit(telemetry.Event{Name: "not.registered"})
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "telemetry_invalid_events" || dto.Alerts[0].Value != 1 ||
			dto.Alerts[0].Threshold != 0 || dto.Alerts[0].Unit != "events" || dto.Alerts[0].Severity != "warning" ||
			dto.Alerts[0].Message == "" {
			t.Fatalf("invalid alert = %+v", dto.Alerts)
		}
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts?invalid_events=1", adminSess, nil)
		if status != http.StatusOK || strings.Contains(string(raw), `"code":"telemetry_invalid_events"`) {
			t.Fatalf("raised threshold still alerted: %d %s", status, raw)
		}
	})

	t.Run("transcode_queue_depth", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		queued := 3
		e.transcodeFn = func() transcode.SchedulerSnapshot {
			return transcode.SchedulerSnapshot{GeneratedAt: e.clock.now().UTC(), Workers: []transcode.WorkerSnapshot{{ID: "local", Capacity: transcode.Capacity{CPU: 4}}}, Summary: transcode.SchedulerSummary{Workers: 1, Queued: queued}}
		}
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK || strings.Contains(string(raw), `"code":"transcode_queue_depth"`) {
			t.Fatalf("default max_queue should not alert: %d %s", status, raw)
		}
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts?max_queue=2", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "transcode_queue_depth" || dto.Alerts[0].Value != 3 ||
			dto.Alerts[0].Threshold != 2 || dto.Alerts[0].Unit != "jobs" || dto.Thresholds.MaxQueue != 2 {
			t.Fatalf("queue alert = %+v thresholds=%+v", dto.Alerts, dto.Thresholds)
		}
		queued = 6
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		_ = json.Unmarshal(raw, &dto)
		if status != http.StatusOK || len(dto.Alerts) != 1 || dto.Alerts[0].Value != 6 || dto.Alerts[0].Threshold != 5 {
			t.Fatalf("default queue alert = %d %+v", status, dto.Alerts)
		}
	})

	t.Run("transcode_failure_ratio", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		for i := 0; i < 4; i++ {
			e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeFinished, JobKey: "ok", Worker: "local"})
		}
		for i := 0; i < 2; i++ {
			e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeFailed, JobKey: "bad", Reason: "exit"})
		}
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "transcode_failure_ratio" || dto.Alerts[0].Value != 0.3333 ||
			dto.Alerts[0].Threshold != 0.25 || dto.Alerts[0].Unit != "ratio" {
			t.Fatalf("failure ratio alert = %+v", dto.Alerts)
		}
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts?failure_ratio=0.5", adminSess, nil)
		if status != http.StatusOK || strings.Contains(string(raw), `"code":"transcode_failure_ratio"`) {
			t.Fatalf("raised failure_ratio still alerted: %d %s", status, raw)
		}
		if dto.Thresholds.FailureRatio != 0.25 {
			t.Fatalf("default failure ratio threshold = %v", dto.Thresholds.FailureRatio)
		}
	})

	t.Run("transcode_wait_p95", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		for i := 0; i < 19; i++ {
			e.rec.Observe(telemetry.MetricTranscodeWaitMS, 100)
		}
		e.rec.Observe(telemetry.MetricTranscodeWaitMS, 4000)
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK || strings.Contains(string(raw), `"code":"transcode_wait_p95"`) {
			t.Fatalf("default wait threshold should not alert: %d %s", status, raw)
		}
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts?wait_p95_ms=50", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "transcode_wait_p95" || dto.Alerts[0].Value != 100 ||
			dto.Alerts[0].Threshold != 50 || dto.Alerts[0].Unit != "ms" {
			t.Fatalf("wait p95 alert = %+v", dto.Alerts)
		}
	})

	t.Run("transcode_capacity_utilization", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		reservedCPU, reservedGPU := 1, 1
		e.transcodeFn = func() transcode.SchedulerSnapshot {
			return transcode.SchedulerSnapshot{
				GeneratedAt: e.clock.now().UTC(),
				Workers: []transcode.WorkerSnapshot{{
					ID: "local", Kind: "local", Capacity: transcode.Capacity{CPU: 4, GPU: 2},
					Reserved: transcode.Cost{CPU: reservedCPU, GPU: reservedGPU}, RunningJobs: 1,
				}},
				Summary: transcode.SchedulerSummary{Workers: 1, Running: 1},
			}
		}
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK || strings.Contains(string(raw), `"code":"transcode_capacity_utilization"`) {
			t.Fatalf("50%% capacity should not alert by default: %d %s", status, raw)
		}
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts?capacity_pct=40", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "transcode_capacity_utilization" || dto.Alerts[0].Value != 50 ||
			dto.Alerts[0].Threshold != 40 || dto.Alerts[0].Unit != "percent" {
			t.Fatalf("capacity alert = %+v", dto.Alerts)
		}
		reservedCPU, reservedGPU = 4, 2
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		_ = json.Unmarshal(raw, &dto)
		if status != http.StatusOK || len(dto.Alerts) != 1 || dto.Alerts[0].Value != 100 || dto.Alerts[0].Threshold != 90 {
			t.Fatalf("default capacity alert = %d %+v", status, dto.Alerts)
		}
	})

	t.Run("transcode_no_workers", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		queued := 2
		e.transcodeFn = func() transcode.SchedulerSnapshot {
			return transcode.SchedulerSnapshot{GeneratedAt: e.clock.now().UTC(), Summary: transcode.SchedulerSummary{Queued: queued}}
		}
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		var dto analyticsAlertsDTO
		_ = json.Unmarshal(raw, &dto)
		if len(dto.Alerts) != 1 || dto.Alerts[0].Code != "transcode_no_workers" || dto.Alerts[0].Value != 2 ||
			dto.Alerts[0].Threshold != 0 || dto.Alerts[0].Unit != "jobs" || dto.Alerts[0].Severity != "critical" {
			t.Fatalf("no-workers alert = %+v", dto.Alerts)
		}
		queued = 0
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		_ = json.Unmarshal(raw, &dto)
		if status != http.StatusOK || len(dto.Alerts) != 0 {
			t.Fatalf("idle no-workers should not alert: %d %+v", status, dto.Alerts)
		}
	})

	t.Run("deterministic_order_and_read_only", func(t *testing.T) {
		e := newNativeEnv(t)
		adminSess := sessionHeader(e.adminT)
		e.rec.Emit(telemetry.Event{Name: "not.registered"})
		for i := 0; i < 2; i++ {
			e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeFinished, JobKey: "ok", Worker: "local"})
			e.rec.Emit(telemetry.Event{Name: telemetry.EventTranscodeFailed, JobKey: "bad", Reason: "exit"})
		}
		e.rec.Observe(telemetry.MetricTranscodeWaitMS, 40000)
		e.transcodeFn = func() transcode.SchedulerSnapshot {
			return transcode.SchedulerSnapshot{
				GeneratedAt: e.clock.now().UTC(),
				Workers: []transcode.WorkerSnapshot{{
					ID: "local", Kind: "local", Capacity: transcode.Capacity{CPU: 4}, Reserved: transcode.Cost{CPU: 4}, RunningJobs: 1,
				}},
				Summary: transcode.SchedulerSummary{Workers: 1, Queued: 6, Running: 1},
			}
		}
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("alerts = %d %s", status, raw)
		}
		wantCodes := []string{
			"telemetry_invalid_events", "transcode_capacity_utilization", "transcode_failure_ratio",
			"transcode_queue_depth", "transcode_wait_p95",
		}
		var first analyticsAlertsDTO
		if err := json.Unmarshal(raw, &first); err != nil {
			t.Fatalf("decode alerts: %v", err)
		}
		if len(first.Alerts) != len(wantCodes) {
			t.Fatalf("alerts = %+v, want %v", first.Alerts, wantCodes)
		}
		for i, code := range wantCodes {
			if first.Alerts[i].Code != code {
				t.Fatalf("alert %d = %q, want %q (%+v)", i, first.Alerts[i].Code, code, first.Alerts)
			}
			if first.Alerts[i].Message == "" || first.Alerts[i].Severity == "" || first.Alerts[i].Unit == "" {
				t.Fatalf("incomplete alert: %+v", first.Alerts[i])
			}
		}
		if first.Alerts[1].Value != 100 || first.Alerts[2].Value != 0.5 || first.Alerts[3].Value != 6 || first.Alerts[4].Value != 40000 {
			t.Fatalf("alert values = %+v", first.Alerts)
		}
		before := e.rec.Snapshot()
		status, _, raw = e.do(http.MethodGet, "/v1/analytics/alerts", adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("second alerts = %d %s", status, raw)
		}
		var second analyticsAlertsDTO
		_ = json.Unmarshal(raw, &second)
		if len(second.Alerts) != len(first.Alerts) {
			t.Fatalf("non-deterministic alerts: %+v vs %+v", first.Alerts, second.Alerts)
		}
		for i := range first.Alerts {
			if first.Alerts[i].Code != second.Alerts[i].Code || first.Alerts[i].Value != second.Alerts[i].Value {
				t.Fatalf("non-deterministic alert %d: %+v vs %+v", i, first.Alerts[i], second.Alerts[i])
			}
		}
		after := e.rec.Snapshot()
		if len(after.Events) != len(before.Events) || after.Invalid != before.Invalid ||
			math.Abs(after.Gauges[string(telemetry.MetricTranscodeQueued)]-before.Gauges[string(telemetry.MetricTranscodeQueued)]) > 1e-9 {
			t.Fatalf("alerts route had side effects: before=%+v after=%+v", before, after)
		}
	})
}
