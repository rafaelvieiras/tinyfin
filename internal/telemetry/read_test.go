package telemetry

import (
	"testing"
	"time"
)

func TestEventsPageFiltersAndPaginatesBySequence(t *testing.T) {
	r := NewRecorder(16)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := 0; i < 4; i++ {
		r.Emit(Event{Name: EventTranscodeQueued, JobKey: "q", At: base.Add(time.Duration(i) * time.Second)})
	}
	for i := 0; i < 3; i++ {
		r.Emit(Event{Name: EventTranscodeStarted, JobKey: "s", Worker: "local", At: base.Add(time.Duration(10+i) * time.Second)})
	}

	page := r.EventsPage(EventQuery{Limit: 2})
	if len(page.Events) != 2 || !page.HasMore {
		t.Fatalf("first page = %+v", page)
	}
	if page.Events[0].Seq != 1 || page.Events[1].Seq != 2 {
		t.Fatalf("sequence numbers = %d, %d", page.Events[0].Seq, page.Events[1].Seq)
	}
	next := r.EventsPage(EventQuery{Limit: 10, AfterSeq: page.NextSeq})
	if len(next.Events) != 5 || next.HasMore {
		t.Fatalf("second page = %+v", next)
	}
	if next.Events[0].Seq != 3 {
		t.Fatalf("second page starts at seq %d, want 3", next.Events[0].Seq)
	}

	started := r.EventsPage(EventQuery{Type: EventTranscodeStarted})
	if len(started.Events) != 3 {
		t.Fatalf("type filter returned %d events, want 3", len(started.Events))
	}
	for _, ev := range started.Events {
		if ev.Name != EventTranscodeStarted {
			t.Fatalf("type filter leaked %q", ev.Name)
		}
	}

	window := r.EventsPage(EventQuery{Since: base.Add(2 * time.Second), Before: base.Add(11 * time.Second)})
	if len(window.Events) != 3 { // queued at 2s and 3s, started at 10s
		t.Fatalf("time window returned %d events: %+v", len(window.Events), window.Events)
	}
	if got := r.EventsPage(EventQuery{Type: "not.registered"}); len(got.Events) != 0 || got.Events == nil {
		t.Fatalf("unknown filter = %+v", got)
	}
	// Page limit is clamped and clamped lists stay bounded.
	if got := r.EventsPage(EventQuery{Limit: 1000}); len(got.Events) != 7 {
		t.Fatalf("clamped limit returned %d events, want 7", len(got.Events))
	}
}

func TestHistogramLookupAndSnapshotRingSize(t *testing.T) {
	r := NewRecorder(4)
	r.Observe(MetricTranscodeWaitMS, 20)
	h, ok := r.Histogram(string(MetricTranscodeWaitMS))
	if !ok || h.Count != 1 || h.Sum != 20 || len(h.Buckets) != len(histogramBounds) || len(h.Counts) != len(histogramBounds)+1 {
		t.Fatalf("histogram = %+v ok=%v", h, ok)
	}
	if _, ok := r.Histogram("not.registered"); ok {
		t.Fatal("unknown metric reported as histogram")
	}
	if _, ok := r.Histogram(string(MetricTranscodeRunning)); ok {
		t.Fatal("gauge reported as histogram")
	}
	if snap := r.Snapshot(); snap.RingSize != 4 {
		t.Fatalf("ring size = %d, want 4", snap.RingSize)
	}
	var nilRec *Recorder
	if zero, ok := nilRec.Histogram(string(MetricTranscodeWaitMS)); !ok || zero.Count != 0 || len(zero.Counts) != len(histogramBounds)+1 {
		t.Fatalf("nil recorder histogram = %+v ok=%v", zero, ok)
	}
	if page := nilRec.EventsPage(EventQuery{}); page.Events == nil || len(page.Events) != 0 {
		t.Fatalf("nil recorder page = %+v", page)
	}
}

func TestRecorderAssignsSequenceAndHonorsExplicitTime(t *testing.T) {
	r := NewRecorder(4)
	at := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	r.Emit(Event{Name: EventTranscodeQueued, JobKey: "j", At: at, Seq: 99})
	snap := r.Snapshot()
	if len(snap.Events) != 1 || snap.Events[0].Seq != 1 || !snap.Events[0].At.Equal(at) {
		t.Fatalf("snapshot events = %+v", snap.Events)
	}
}

func TestBandwidthMetricsHaveDedicatedHistogramBounds(t *testing.T) {
	defs := MetricDefs()
	for _, name := range []MetricName{MetricBandwidthSessionBPS, MetricBandwidthCombinedBPS, MetricBandwidthActiveSessions} {
		if _, ok := defs[name]; !ok {
			t.Fatalf("metric %q missing from catalog", name)
		}
	}
	if defs[MetricBandwidthSessionBPS].Kind != MetricHistogram {
		t.Fatalf("session bitrate kind = %q, want histogram", defs[MetricBandwidthSessionBPS].Kind)
	}
	if len(defs[MetricBandwidthSessionBPS].Bounds) == 0 {
		t.Fatal("session bitrate histogram has no dedicated bounds")
	}
	r := NewRecorder(4)
	r.Observe(MetricBandwidthSessionBPS, 750_000)
	r.Observe(MetricBandwidthSessionBPS, 12_000_000)
	h, ok := r.Histogram(string(MetricBandwidthSessionBPS))
	if !ok || h.Count != 2 || len(h.Buckets) != len(defs[MetricBandwidthSessionBPS].Bounds) || len(h.Counts) != len(h.Buckets)+1 {
		t.Fatalf("bandwidth histogram = %+v ok=%v bounds=%v", h, ok, defs[MetricBandwidthSessionBPS].Bounds)
	}
	r.Gauge(MetricBandwidthCombinedBPS, 5_000_000)
	r.Gauge(MetricBandwidthActiveSessions, 2)
	snap := r.Snapshot()
	if snap.Gauges[string(MetricBandwidthCombinedBPS)] != 5_000_000 || snap.Gauges[string(MetricBandwidthActiveSessions)] != 2 {
		t.Fatalf("bandwidth gauges = %+v", snap.Gauges)
	}
}
