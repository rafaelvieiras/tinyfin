package native

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

func TestAnalyticsRoutesAuthScopesAndValidation(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	userSess := sessionHeader(e.userT)
	routes := []string{
		"/v1/analytics/summary",
		"/v1/analytics/overview",
		"/v1/analytics/content",
		"/v1/analytics/storage",
		"/v1/analytics/stale",
		"/v1/analytics/events",
		"/v1/analytics/history",
		"/v1/analytics/histograms/transcode.job.wait_ms",
		"/v1/transcode/workers",
		"/v1/transcode/jobs",
	}
	for _, path := range routes {
		status, _, raw := e.do(http.MethodGet, path, "", nil)
		if status != http.StatusUnauthorized || decodeProblem(t, raw).Code != CodeAuthenticationRequired {
			t.Errorf("unauthenticated %s = %d %s", path, status, raw)
		}
		status, _, raw = e.do(http.MethodGet, path, userSess, nil)
		if status != http.StatusForbidden || decodeProblem(t, raw).Code != CodeScopeNotGrantable {
			t.Errorf("non-admin %s = %d %s", path, status, raw)
		}
	}

	// A native key holding only system:read can read all five routes.
	_, secret, status, raw := e.createKey(adminSess, "analytics-reader", []string{scopes.SystemRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create reader key: %d %s", status, raw)
	}
	for _, path := range routes {
		status, _, raw := e.do(http.MethodGet, path, e.bearer(secret), nil)
		if status != http.StatusOK {
			t.Errorf("system:read key %s = %d %s", path, status, raw)
			continue
		}
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "tfk_") ||
			strings.Contains(string(raw), e.adminT) {
			t.Errorf("%s leaked a credential: %s", path, raw)
		}
	}
	status, _, raw = e.do(http.MethodGet, "/v1/keys", e.bearer(secret), nil)
	if status != http.StatusForbidden {
		t.Fatalf("system:read key on /v1/keys = %d %s", status, raw)
	}

	// Exact, read-only, case-sensitive routes.
	for _, path := range routes {
		status, hdr, raw := e.do(http.MethodPost, path, adminSess, nil)
		if status != http.StatusMethodNotAllowed || decodeProblem(t, raw).Code != CodeMethodNotAllowed || hdr.Get("Allow") != "GET" {
			t.Errorf("POST %s = %d %s allow=%q", path, status, raw, hdr.Get("Allow"))
		}
	}
	for _, path := range []string{
		"/v1/Analytics/summary", "/v1/analytics/summary/", "/v1/analytics/histograms",
		"/v1/analytics/histograms/", "/v1/analytics/unknown", "/v1/transcode/workers/",
		"/v1/Transcode/jobs", "/v1/Analytics/overview", "/v1/analytics/content/",
		"/v1/analytics/storage/", "/v1/analytics/stale/",
	} {
		status, _, raw := e.do(http.MethodGet, path, adminSess, nil)
		if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
			t.Errorf("unknown/case-variant %s = %d %s", path, status, raw)
		}
	}
}

func TestAnalyticsRoutesNilWiringSafeAndEmptyShapes(t *testing.T) {
	e := newNativeEnv(t)
	// A native server with neither a recorder nor a transcode snapshot source
	// still answers the documented empty shapes.
	srv := New(Config{Store: e.st, Policy: e.policy, Now: e.clock.now})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		srv.FlushUsage(context.Background())
		ts.Close()
	})
	do := func(path string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", sessionHeader(e.adminT))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	status, raw := do("/v1/analytics/summary")
	if status != http.StatusOK {
		t.Fatalf("summary = %d %s", status, raw)
	}
	var summary analyticsSummaryDTO
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("decode summary: %v %s", err, raw)
	}
	if summary.Ring.Retained != 0 || summary.RecentEvents == nil || summary.Counters == nil ||
		summary.Gauges == nil || summary.Histograms == nil || summary.EventCounts == nil {
		t.Fatalf("empty summary = %+v raw=%s", summary, raw)
	}
	if !strings.Contains(string(raw), `"recent_events":[]`) || strings.Contains(string(raw), `"recent_events":null`) {
		t.Fatalf("empty summary arrays = %s", raw)
	}

	status, raw = do("/v1/transcode/workers")
	if status != http.StatusOK || !strings.Contains(string(raw), `"workers":[]`) || strings.Contains(string(raw), `"workers":null`) {
		t.Fatalf("empty workers = %d %s", status, raw)
	}
	status, raw = do("/v1/transcode/jobs")
	if status != http.StatusOK || !strings.Contains(string(raw), `"jobs":[]`) ||
		strings.Contains(string(raw), `"jobs":null`) || strings.Contains(string(raw), `"owners":null`) ||
		!strings.Contains(string(raw), `"max_per_user":null`) {
		t.Fatalf("empty jobs = %d %s", status, raw)
	}
	status, raw = do("/v1/analytics/events")
	if status != http.StatusOK || !strings.Contains(string(raw), `"events":[]`) || !strings.Contains(string(raw), `"next_cursor":null`) {
		t.Fatalf("empty events = %d %s", status, raw)
	}
	status, raw = do("/v1/analytics/histograms/transcode.job.wait_ms")
	if status != http.StatusOK {
		t.Fatalf("empty histogram = %d %s", status, raw)
	}
	var hist analyticsHistogramDTO
	_ = json.Unmarshal(raw, &hist)
	if hist.Count != 0 || hist.Sum != 0 || len(hist.Buckets) == 0 || len(hist.Counts) != len(hist.Buckets)+1 {
		t.Fatalf("empty histogram = %+v", hist)
	}
}

func TestAnalyticsSummaryAndHistogram(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	base := e.clock.now().UTC()
	for i := 0; i < 25; i++ {
		ev := telemetry.Event{
			Name: telemetry.EventTranscodeQueued, JobKey: fmt.Sprintf("job-%02d", i),
			Owner: "alice", At: base.Add(time.Duration(i) * time.Second),
		}
		if i%2 == 1 {
			ev.Name = telemetry.EventTranscodeStarted
			ev.Worker = "local"
		}
		e.rec.Emit(ev)
	}
	e.rec.Emit(telemetry.Event{Name: "not.registered", JobKey: "x"})
	e.rec.Inc(telemetry.MetricTranscodeWorkerError)
	e.rec.Inc(telemetry.MetricTranscodeWorkerError)
	e.rec.Gauge(telemetry.MetricTranscodeRunning, 2)
	e.rec.Observe(telemetry.MetricTranscodeWaitMS, 12)
	e.rec.Observe(telemetry.MetricTranscodeWaitMS, 400)

	status, _, raw := e.do(http.MethodGet, "/v1/analytics/summary", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("summary: %d %s", status, raw)
	}
	for _, key := range []string{`"generated_at"`, `"event_counts"`, `"recent_events"`, `"oldest_event_at"`, `"newest_event_at"`, `"invalid"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("summary JSON missing %s: %s", key, raw)
		}
	}
	var summary analyticsSummaryDTO
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.Invalid != 1 || summary.Ring.Capacity != 64 || summary.Ring.Retained != 25 ||
		summary.Ring.OldestEventAt == nil || summary.Ring.NewestEventAt == nil ||
		!summary.Ring.OldestEventAt.Equal(base) || !summary.Ring.NewestEventAt.Equal(base.Add(24*time.Second)) {
		t.Fatalf("summary ring = %+v invalid=%d", summary.Ring, summary.Invalid)
	}
	if summary.Counters[string(telemetry.MetricTranscodeWorkerError)] != 2 ||
		summary.Counters[string(telemetry.MetricAnalyticsAPIRequests)] != 1 ||
		summary.Gauges[string(telemetry.MetricTranscodeRunning)] != 2 {
		t.Fatalf("summary metrics counters=%v gauges=%v", summary.Counters, summary.Gauges)
	}
	h := summary.Histograms[string(telemetry.MetricTranscodeWaitMS)]
	if h.Count != 2 || h.Sum != 412 || len(h.Buckets) == 0 || len(h.Counts) != len(h.Buckets)+1 {
		t.Fatalf("summary histogram = %+v", h)
	}
	if summary.EventCounts[string(telemetry.EventTranscodeQueued)] != 13 ||
		summary.EventCounts[string(telemetry.EventTranscodeStarted)] != 12 {
		t.Fatalf("event counts = %+v", summary.EventCounts)
	}
	if len(summary.RecentEvents) != 20 || summary.RecentEvents[0].Seq != 6 || summary.RecentEvents[19].Seq != 25 {
		t.Fatalf("recent events = %+v", summary.RecentEvents)
	}
	if summary.RecentEvents[0].Name != string(telemetry.EventTranscodeStarted) ||
		summary.RecentEvents[0].JobKey != "job-05" || summary.RecentEvents[0].At.IsZero() {
		t.Fatalf("recent event fields = %+v", summary.RecentEvents[0])
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/histograms/transcode.job.wait_ms", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("histogram: %d %s", status, raw)
	}
	var hist analyticsHistogramDTO
	if err := json.Unmarshal(raw, &hist); err != nil {
		t.Fatalf("decode histogram: %v", err)
	}
	if hist.Metric != string(telemetry.MetricTranscodeWaitMS) || hist.Unit != "ms" || hist.Count != 2 ||
		hist.Sum != 412 || len(hist.Buckets) == 0 || len(hist.Counts) != len(hist.Buckets)+1 {
		t.Fatalf("histogram = %+v", hist)
	}
	if got := e.rec.Snapshot().Counters[string(telemetry.MetricAnalyticsAPIRequests)]; got != 2 {
		t.Fatalf("analytics.api.requests = %d, want 2", got)
	}

	for _, metric := range []string{"not.a.metric", "transcode.jobs.running", "analytics.api.requests"} {
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/histograms/"+metric, adminSess, nil)
		if status != http.StatusNotFound || decodeProblem(t, raw).Code != CodeNotFound {
			t.Errorf("histogram %s = %d %s", metric, status, raw)
		}
	}
	status, hdr, raw := e.do(http.MethodPost, "/v1/analytics/histograms/transcode.job.wait_ms", adminSess, nil)
	if status != http.StatusMethodNotAllowed || hdr.Get("Allow") != "GET" || decodeProblem(t, raw).Code != CodeMethodNotAllowed {
		t.Fatalf("POST histogram = %d %s", status, raw)
	}
}

func TestAnalyticsEventsFilterAndPagination(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	base := e.clock.now().UTC()
	for i := 0; i < 60; i++ {
		ev := telemetry.Event{
			Name: telemetry.EventTranscodeQueued, JobKey: fmt.Sprintf("q-%02d", i),
			Owner: "alice", At: base.Add(time.Duration(i) * time.Second),
		}
		if i%3 == 0 {
			ev.Name = telemetry.EventTranscodeFailed
			ev.Reason = "worker failed"
		}
		e.rec.Emit(ev)
	}

	// Default limit is 50 and returns a cursor; /history is the browser-facing
	// alias (ad-block lists match /analytics/events) and returns the same page.
	status, _, raw := e.do(http.MethodGet, "/v1/analytics/events", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("events: %d %s", status, raw)
	}
	status, _, historyRaw := e.do(http.MethodGet, "/v1/analytics/history", adminSess, nil)
	if status != http.StatusOK || string(historyRaw) != string(raw) {
		t.Fatalf("history alias: %d %s (want same body as events %s)", status, historyRaw, raw)
	}
	var first analyticsEventsDTO
	if err := json.Unmarshal(raw, &first); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if len(first.Events) != 50 || first.NextCursor == nil || first.Events[0].Seq != 1 || first.Events[49].Seq != 50 {
		t.Fatalf("first page = %+v", first)
	}
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/events?cursor="+*first.NextCursor, adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("second page: %d %s", status, raw)
	}
	var second analyticsEventsDTO
	_ = json.Unmarshal(raw, &second)
	if len(second.Events) != 10 || second.NextCursor != nil || second.Events[0].Seq != 51 || second.Events[9].Seq != 60 {
		t.Fatalf("second page = %+v", second)
	}

	// Explicit limit pagination covers every event once in sequence order.
	seen := map[uint64]bool{}
	cursor := ""
	for page := 0; page < 20; page++ {
		path := "/v1/analytics/events?limit=5"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		status, _, raw := e.do(http.MethodGet, path, adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("page %s: %d %s", path, status, raw)
		}
		var p analyticsEventsDTO
		_ = json.Unmarshal(raw, &p)
		for _, ev := range p.Events {
			if seen[ev.Seq] {
				t.Fatalf("duplicate seq %d across pages", ev.Seq)
			}
			seen[ev.Seq] = true
		}
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if len(seen) != 60 {
		t.Fatalf("pagination returned %d unique events, want 60", len(seen))
	}

	// Type filter: 20 failed events (i divisible by 3 from 0..57).
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/events?type=transcode.job.failed&limit=200", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("type filter: %d %s", status, raw)
	}
	var failed analyticsEventsDTO
	_ = json.Unmarshal(raw, &failed)
	if len(failed.Events) != 20 || failed.NextCursor != nil {
		t.Fatalf("failed filter = %d %+v", len(failed.Events), failed.NextCursor)
	}
	for _, ev := range failed.Events {
		if ev.Name != string(telemetry.EventTranscodeFailed) || ev.JobKey == "" {
			t.Fatalf("type filter leaked %+v", ev)
		}
	}

	// since is inclusive and before is exclusive.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/events?since="+base.Add(10*time.Second).Format(time.RFC3339)+"&before="+base.Add(15*time.Second).Format(time.RFC3339), adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("time window: %d %s", status, raw)
	}
	var window analyticsEventsDTO
	_ = json.Unmarshal(raw, &window)
	if len(window.Events) != 5 || window.Events[0].Seq != 11 || window.Events[4].Seq != 15 {
		t.Fatalf("window = %+v", window.Events)
	}

	// Validation errors are 400 with the native problem format.
	bad := []struct {
		query string
		field string
	}{
		{"limit=0", "limit"},
		{"limit=201", "limit"},
		{"limit=abc", "limit"},
		{"type=not.an.event", "type"},
		{"cursor=not-a-cursor", "cursor"},
		{"since=not-a-time", "since"},
		{"before=not-a-time", "before"},
		{"since=" + base.Add(5*time.Second).Format(time.RFC3339) + "&before=" + base.Add(4*time.Second).Format(time.RFC3339), "before"},
	}
	for _, tc := range bad {
		status, _, raw := e.do(http.MethodGet, "/v1/analytics/history?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (%s)", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s: problem = %+v", tc.query, p)
		}
	}

	// Empty result still sends [] and null cursor.
	status, _, raw = e.do(http.MethodGet, "/v1/analytics/events?since="+base.Add(24*time.Hour).Format(time.RFC3339), adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"events":[]`) || !strings.Contains(string(raw), `"next_cursor":null`) {
		t.Fatalf("empty page = %d %s", status, raw)
	}
}

func TestTranscodeReadRoutesAndBounds(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	t0 := e.clock.now().UTC()
	finished := t0.Add(5 * time.Second)
	snapshot := func() transcode.SchedulerSnapshot {
		return transcode.SchedulerSnapshot{
			GeneratedAt: t0,
			MaxPerUser:  2,
			Workers: []transcode.WorkerSnapshot{
				{ID: "local", Kind: "local", Capacity: transcode.Capacity{CPU: 4}, Used: transcode.Cost{CPU: 1}, Reserved: transcode.Cost{CPU: 2}, RunningJobs: 1, FinishedJobs: 1},
				{ID: "remote-1", Kind: "remote", Capacity: transcode.Capacity{CPU: 2, GPU: 1}, Used: transcode.Cost{CPU: 1, GPU: 1}, Reserved: transcode.Cost{CPU: 1, GPU: 1}, RunningJobs: 1},
			},
			Jobs: []transcode.JobSnapshot{
				{Key: "run-1", Owner: "alice", ItemID: "item-1", WorkerID: "local", State: "running", Cost: transcode.Cost{CPU: 1}, EnqueuedAt: t0, StartedAt: t0.Add(time.Second), WaitMS: 1000, RunMS: 4000,
					VideoCodec: "copy", AudioCodec: "aac", TranscodeReasons: []string{"AudioCodecNotSupported"}},
				{Key: "fin-1", Owner: "bob", ItemID: "item-2", WorkerID: "remote-1", State: "finished", Cost: transcode.Cost{CPU: 1, GPU: 1}, EnqueuedAt: t0, StartedAt: t0.Add(time.Second), FinishedAt: &finished, WaitMS: 1000, RunMS: 4000},
			},
			Queued: []transcode.QueuedJobSnapshot{
				{Key: "start-1", Owner: "alice", ItemID: "item-3", WorkerID: "local", State: "starting", Cost: transcode.Cost{CPU: 1}, EnqueuedAt: t0.Add(2 * time.Second), WaitMS: 500},
				{Key: "queue-1", Owner: "carol", ItemID: "item-4", State: "queued", Cost: transcode.Cost{CPU: 1}, EnqueuedAt: t0.Add(3 * time.Second), WaitMS: 250},
			},
			Owners: []transcode.OwnerSnapshot{
				{Owner: "alice", Active: 2, Queued: 0, Quota: 2},
				{Owner: "bob", Active: 0, Queued: 0, Quota: 2},
				{Owner: "carol", Active: 0, Queued: 1, Quota: 2},
			},
			Summary: transcode.SchedulerSummary{
				Workers: 2, Running: 1, Queued: 1, Starting: 1, FinishedHeld: 1,
				Tracked: 2, Owners: 3, MaxPerUser: 2,
			},
		}
	}
	e.transcodeFn = snapshot

	status, _, raw := e.do(http.MethodGet, "/v1/transcode/workers", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("workers: %d %s", status, raw)
	}
	var workers transcodeWorkerListDTO
	if err := json.Unmarshal(raw, &workers); err != nil {
		t.Fatalf("decode workers: %v", err)
	}
	if len(workers.Workers) != 2 || workers.Workers[0].ID != "local" || workers.Workers[0].Kind != "local" ||
		workers.Workers[0].Capacity.CPU != 4 || workers.Workers[0].Used.CPU != 1 ||
		workers.Workers[0].Reserved.CPU != 2 || workers.Workers[0].RunningJobs != 1 ||
		workers.Workers[0].FinishedJobs != 1 || workers.Workers[1].Kind != "remote" ||
		workers.Workers[1].Capacity.GPU != 1 {
		t.Fatalf("workers = %+v", workers.Workers)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/transcode/jobs", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("jobs: %d %s", status, raw)
	}
	for _, secret := range []string{"secret", "http://", "https://", "Bearer", "/media/", "m3u8", "playlist", "password"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("jobs response leaked %q: %s", secret, raw)
		}
	}
	var jobs transcodeJobsDTO
	if err := json.Unmarshal(raw, &jobs); err != nil {
		t.Fatalf("decode jobs: %v", err)
	}
	if len(jobs.Jobs) != 4 || len(jobs.Owners) != 3 || jobs.Truncated {
		t.Fatalf("jobs arrays = %d jobs, %d owners, truncated=%v", len(jobs.Jobs), len(jobs.Owners), jobs.Truncated)
	}
	wantOrder := []string{"run-1", "start-1", "queue-1", "fin-1"}
	for i, want := range wantOrder {
		if jobs.Jobs[i].Key != want {
			t.Fatalf("job order = %+v, want %v", jobs.Jobs, wantOrder)
		}
	}
	run := jobs.Jobs[0]
	if run.WorkerID == nil || *run.WorkerID != "local" || run.StartedAt == nil || run.FinishedAt != nil ||
		run.RunMS == nil || *run.RunMS != 4000 || run.WaitMS != 1000 || run.Owner != "alice" || run.ItemID != "item-1" ||
		run.VideoCodec != "copy" || run.AudioCodec != "aac" || len(run.TranscodeReasons) != 1 || run.TranscodeReasons[0] != "AudioCodecNotSupported" {
		t.Fatalf("running job = %+v", run)
	}
	starting := jobs.Jobs[1]
	if starting.WorkerID == nil || *starting.WorkerID != "local" || starting.StartedAt != nil || starting.RunMS != nil || starting.WaitMS != 500 {
		t.Fatalf("starting job = %+v", starting)
	}
	queued := jobs.Jobs[2]
	if queued.WorkerID != nil || queued.StartedAt != nil || queued.RunMS != nil || queued.WaitMS != 250 || queued.State != "queued" {
		t.Fatalf("queued job = %+v", queued)
	}
	fin := jobs.Jobs[3]
	if fin.State != "finished" || fin.FinishedAt == nil || fin.RunMS == nil || fin.Cost.GPU != 1 {
		t.Fatalf("finished job = %+v", fin)
	}
	if jobs.Summary.Workers != 2 || jobs.Summary.Running != 1 || jobs.Summary.Queued != 1 ||
		jobs.Summary.Starting != 1 || jobs.Summary.FinishedHeld != 1 || jobs.Summary.MaxPerUser == nil ||
		*jobs.Summary.MaxPerUser != 2 {
		t.Fatalf("summary = %+v", jobs.Summary)
	}
	if jobs.Owners[0].Owner != "alice" || jobs.Owners[0].Active != 2 || jobs.Owners[0].Quota == nil || *jobs.Owners[0].Quota != 2 ||
		jobs.Owners[2].Owner != "carol" || jobs.Owners[2].Queued != 1 {
		t.Fatalf("owners = %+v", jobs.Owners)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/transcode/jobs?limit=2", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("limit jobs: %d %s", status, raw)
	}
	var limited transcodeJobsDTO
	_ = json.Unmarshal(raw, &limited)
	if len(limited.Jobs) != 2 || len(limited.Owners) != 2 || !limited.Truncated {
		t.Fatalf("limited = %+v", limited)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"state=running", []string{"run-1"}},
		{"state=starting", []string{"start-1"}},
		{"state=queued", []string{"queue-1"}},
		{"state=finished", []string{"fin-1"}},
		{"owner=alice", []string{"run-1", "start-1"}},
	} {
		status, _, raw := e.do(http.MethodGet, "/v1/transcode/jobs?"+tc.query, adminSess, nil)
		if status != http.StatusOK {
			t.Fatalf("%s: %d %s", tc.query, status, raw)
		}
		var got transcodeJobsDTO
		_ = json.Unmarshal(raw, &got)
		if len(got.Jobs) != len(tc.want) {
			t.Fatalf("%s returned %d jobs: %+v", tc.query, len(got.Jobs), got.Jobs)
		}
		for i, key := range tc.want {
			if got.Jobs[i].Key != key {
				t.Fatalf("%s job %d = %q, want %q", tc.query, i, got.Jobs[i].Key, key)
			}
		}
	}
	for _, tc := range []struct {
		query string
		field string
	}{
		{"limit=0", "limit"},
		{"limit=501", "limit"},
		{"limit=x", "limit"},
		{"state=paused", "state"},
	} {
		status, _, raw := e.do(http.MethodGet, "/v1/transcode/jobs?"+tc.query, adminSess, nil)
		if status != http.StatusBadRequest {
			t.Errorf("%s status = %d (%s)", tc.query, status, raw)
			continue
		}
		p := decodeProblem(t, raw)
		if p.Code != CodeValidation || len(p.Errors) != 1 || p.Errors[0].Field != tc.field {
			t.Errorf("%s problem = %+v", tc.query, p)
		}
	}

	// Unlimited quota encodes null; empty snapshots encode empty arrays.
	e.transcodeFn = func() transcode.SchedulerSnapshot {
		return transcode.SchedulerSnapshot{
			GeneratedAt: t0, MaxPerUser: -1,
			Owners:  []transcode.OwnerSnapshot{{Owner: "zed", Active: 0, Queued: 0, Quota: -1}},
			Summary: transcode.SchedulerSummary{Owners: 1, MaxPerUser: -1},
		}
	}
	status, _, raw = e.do(http.MethodGet, "/v1/transcode/jobs", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"quota":null`) ||
		!strings.Contains(string(raw), `"max_per_user":null`) ||
		!strings.Contains(string(raw), `"jobs":[]`) {
		t.Fatalf("unlimited jobs = %d %s", status, raw)
	}
	e.transcodeFn = nil
	status, _, raw = e.do(http.MethodGet, "/v1/transcode/workers", adminSess, nil)
	if status != http.StatusOK || !strings.Contains(string(raw), `"workers":[]`) {
		t.Fatalf("empty workers = %d %s", status, raw)
	}
}

func TestAnalyticsRoutesEnrichDisplayNamesAndDescriptions(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	ctx := context.Background()
	libraryID := storage.LibraryID("lib-labels")
	if err := e.st.UpsertLibrary(ctx, storage.Library{ID: libraryID, Name: "TV", CollectionType: storage.CollectionTypeTVShows}); err != nil {
		t.Fatalf("seed library: %v", err)
	}
	seriesID := storage.ItemID("series-labels")
	episodeID := storage.ItemID("item-labels")
	season, episode := 1, 2
	if err := e.st.UpsertItem(ctx, storage.Item{ID: seriesID, LibraryID: libraryID, Type: storage.ItemTypeSeries, Name: "Heavy Gear"}); err != nil {
		t.Fatalf("seed series: %v", err)
	}
	if err := e.st.UpsertItem(ctx, storage.Item{
		ID: episodeID, LibraryID: libraryID, Type: storage.ItemTypeEpisode, Name: "Episódio 2",
		SeriesID: &seriesID, ParentIndexNumber: &season, IndexNumber: &episode,
	}); err != nil {
		t.Fatalf("seed episode: %v", err)
	}
	t0 := e.clock.now().UTC()
	ownerID := string(e.admin.ID)
	e.transcodeFn = func() transcode.SchedulerSnapshot {
		return transcode.SchedulerSnapshot{
			GeneratedAt: t0,
			Jobs: []transcode.JobSnapshot{{
				Key: "job-labels", Owner: ownerID, ItemID: string(episodeID), WorkerID: "local",
				State: "running", Cost: transcode.Cost{CPU: 1}, EnqueuedAt: t0, StartedAt: t0,
				WaitMS: 5, RunMS: 100, VideoCodec: "copy", AudioCodec: "aac",
				TranscodeReasons: []string{"AudioCodecNotSupported"},
			}},
			Owners:  []transcode.OwnerSnapshot{{Owner: ownerID, Active: 1, Quota: 3}},
			Summary: transcode.SchedulerSummary{Workers: 1, Running: 1, Tracked: 1, Owners: 1, MaxPerUser: 3},
		}
	}
	e.rec.Emit(telemetry.Event{
		Name: telemetry.EventTranscodeFinished, JobKey: "job-labels", Owner: ownerID,
		ItemID: string(episodeID), Worker: "local", At: t0,
	})

	status, _, raw := e.do(http.MethodGet, "/v1/transcode/jobs", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("jobs: %d %s", status, raw)
	}
	var jobs transcodeJobsDTO
	if err := json.Unmarshal(raw, &jobs); err != nil {
		t.Fatalf("decode jobs: %v %s", err, raw)
	}
	wantItem := "Heavy Gear S01E02 · Episódio 2"
	if len(jobs.Jobs) != 1 || jobs.Jobs[0].OwnerName != "admin" || jobs.Jobs[0].ItemName != wantItem ||
		jobs.Jobs[0].VideoCodec != "copy" || jobs.Jobs[0].AudioCodec != "aac" ||
		len(jobs.Jobs[0].TranscodeReasons) != 1 || jobs.Jobs[0].TranscodeReasons[0] != "AudioCodecNotSupported" {
		t.Fatalf("enriched job = %+v", jobs.Jobs)
	}
	if len(jobs.Owners) != 1 || jobs.Owners[0].OwnerName != "admin" {
		t.Fatalf("enriched owners = %+v", jobs.Owners)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/history", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("history: %d %s", status, raw)
	}
	var history analyticsEventsDTO
	if err := json.Unmarshal(raw, &history); err != nil {
		t.Fatalf("decode history: %v %s", err, raw)
	}
	if len(history.Events) != 1 {
		t.Fatalf("history events = %+v", history.Events)
	}
	ev := history.Events[0]
	if ev.OwnerName != "admin" || ev.ItemName != wantItem || ev.Description != "A transcode job's ffmpeg process exited cleanly." {
		t.Fatalf("enriched event = %+v", ev)
	}

	status, _, raw = e.do(http.MethodGet, "/v1/analytics/summary", adminSess, nil)
	if status != http.StatusOK {
		t.Fatalf("summary: %d %s", status, raw)
	}
	var summary analyticsSummaryDTO
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatalf("decode summary: %v %s", err, raw)
	}
	if len(summary.RecentEvents) != 1 || summary.RecentEvents[0].OwnerName != "admin" ||
		summary.RecentEvents[0].ItemName != wantItem || summary.RecentEvents[0].Description == "" {
		t.Fatalf("enriched recent events = %+v", summary.RecentEvents)
	}
}
