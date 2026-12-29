package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

func TestMediaCountingWriterCountsOnlySuccessfulBytes(t *testing.T) {
	tr := bandwidth.NewTracker(bandwidth.Config{WindowSeconds: 1, MaxSessions: 4})
	meta := bandwidth.Meta{PlaySessionID: "ps-1", DeviceID: "dev-1", ItemID: "item-1", Kind: bandwidth.KindHLS}

	rec := httptest.NewRecorder()
	failed := &mediaCountingWriter{ResponseWriter: rec, tracker: tr, meta: meta}
	failed.WriteHeader(http.StatusInternalServerError)
	_, _ = failed.Write([]byte("error body"))
	if snap := tr.Snapshot(); snap.ActiveSessions != 0 {
		t.Fatalf("error response was counted: %+v", snap)
	}

	rec = httptest.NewRecorder()
	ok := &mediaCountingWriter{ResponseWriter: rec, tracker: tr, meta: meta}
	ok.WriteHeader(http.StatusPartialContent)
	_, _ = ok.Write([]byte("12345678"))
	n, err := ok.ReadFrom(bytes.NewReader(make([]byte, 100)))
	if err != nil || n != 100 {
		t.Fatalf("ReadFrom = %d, %v", n, err)
	}
	ok.Flush()
	if rec.Code != http.StatusPartialContent || rec.Body.Len() != 108 {
		t.Fatalf("client response altered: status=%d len=%d", rec.Code, rec.Body.Len())
	}
	snap := tr.Snapshot()
	if snap.ActiveSessions != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].Bytes != 108 || snap.Sessions[0].Kind != bandwidth.KindHLS {
		t.Fatalf("counted snapshot = %+v", snap)
	}
}

func TestMediaMetaPrefersQueryAndFallsBackToAuthDevice(t *testing.T) {
	s := &Server{}
	r := httptest.NewRequest(http.MethodGet, "/Audio/x/stream?PlaySessionId=PS-9&DeviceId=dev-query", nil)
	meta := s.mediaMeta(r, "item-9", bandwidth.KindProgressive)
	if meta.PlaySessionID != "PS-9" || meta.DeviceID != "dev-query" || meta.ItemID != "item-9" || meta.Kind != bandwidth.KindProgressive {
		t.Fatalf("media meta = %+v", meta)
	}
	ac := &AuthContext{DeviceID: "dev-auth", User: storage.User{ID: "user-1"}}
	r = httptest.NewRequest(http.MethodGet, "/Audio/x/stream", nil)
	r = r.WithContext(contextWithAuth(r.Context(), ac))
	meta = s.mediaMeta(r, "item-1", bandwidth.KindDirect)
	if meta.DeviceID != "dev-auth" || meta.Owner != "user-1" {
		t.Fatalf("auth fallback meta = %+v", meta)
	}
}

func TestServeAudioFileCountsBytesWithoutChangingResponse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "track.mp3")
	payload := bytes.Repeat([]byte{0x55}, 1024)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tr := bandwidth.NewTracker(bandwidth.Config{WindowSeconds: 1, MaxSessions: 4})
	s := &Server{bandwidth: tr}
	req := httptest.NewRequest(http.MethodGet, "/Audio/track-1/stream.mp3?PlaySessionId=ps-audio&DeviceId=dev-audio", nil)
	rec := httptest.NewRecorder()
	s.serveAudioFile(rec, req, storage.Item{ID: "track-1", Path: path, Container: "mp3"})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("served response changed: status=%d len=%d", rec.Code, rec.Body.Len())
	}
	snap := tr.Snapshot()
	if snap.ActiveSessions != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].Bytes != int64(len(payload)) ||
		snap.Sessions[0].PlaySessionID != "ps-audio" || snap.Sessions[0].DeviceID != "dev-audio" || snap.Sessions[0].Kind != bandwidth.KindDirect {
		t.Fatalf("tracked audio snapshot = %+v", snap)
	}
}

func TestBandwidthSamplerEmitsCatalogMetrics(t *testing.T) {
	rec := telemetry.NewRecorder(8)
	tr := bandwidth.NewTracker(bandwidth.Config{WindowSeconds: 1, MaxSessions: 4, Now: func() time.Time {
		return time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	}})
	s := &Server{telemetry: rec, bandwidth: tr}
	tr.Add(bandwidth.Meta{PlaySessionID: "ps-1", DeviceID: "dev-1", Kind: bandwidth.KindHLS}, 500_000)
	s.sampleBandwidth()
	snap := rec.Snapshot()
	if snap.Gauges[string(telemetry.MetricBandwidthActiveSessions)] != 1 {
		t.Fatalf("active sessions gauge = %v", snap.Gauges)
	}
	if snap.Gauges[string(telemetry.MetricBandwidthCombinedBPS)] != 4_000_000 {
		t.Fatalf("combined gauge = %v", snap.Gauges)
	}
	h, ok := snap.Histograms[string(telemetry.MetricBandwidthSessionBPS)]
	if !ok || h.Count != 1 || h.Sum != 4_000_000 || len(h.Buckets) != 7 || len(h.Counts) != 8 {
		t.Fatalf("session bitrate histogram = %+v ok=%v", h, ok)
	}
	if h.Counts[3] != 1 { // 4 Mbps lands in the <= 5 Mbps bucket
		t.Fatalf("histogram counts = %v", h.Counts)
	}
	// A server with no tracker still answers the documented empty shape.
	empty := (&Server{}).BandwidthSnapshot()
	if empty.ActiveSessions != 0 || len(empty.Sessions) != 0 || len(empty.Bands) != 5 {
		t.Fatalf("nil tracker snapshot = %+v", empty)
	}
}
