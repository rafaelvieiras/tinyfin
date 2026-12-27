package api

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// The HLS route hands the transcode worker the source's colour tags and the
// decision layer's target range so an HDR source re-encoded for an SDR target
// can be tone mapped (issue #85).
func TestHLSRequestCarriesToneMapInputs(t *testing.T) {
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})

	item := storage.Item{
		ID:        storage.ItemID("hdr-item"),
		Name:      "HDR",
		Type:      storage.ItemTypeMovie,
		Container: "mp4",
		Path:      "/media/hdr.mp4",
		MediaStreams: []storage.MediaStreamRef{
			{Index: 0, Type: storage.StreamTypeVideo, Codec: "hevc", IsDefault: true, ColorTransfer: "smpte2084", ColorPrimaries: "bt2020", ColorSpace: "bt2020nc"},
			{Index: 1, Type: storage.StreamTypeAudio, Codec: "aac", IsDefault: true},
		},
	}
	r := httptest.NewRequest("GET", "/videos/hdr-item/master.m3u8?MediaSourceId=hdr-item&VideoCodec=h264&AudioCodec=aac", nil)
	h := srv.resolveHLS(r, item)
	if h.decision.VideoRange != "SDR" {
		t.Fatalf("decision VideoRange = %q, want SDR for a transcode", h.decision.VideoRange)
	}
	if !h.req.VideoSourceHDR || !h.req.VideoTargetSDR {
		t.Fatalf("tone-map flags = sourceHDR:%v targetSDR:%v, want true/true", h.req.VideoSourceHDR, h.req.VideoTargetSDR)
	}
	if h.req.VideoSourceColorTransfer != "smpte2084" || h.req.VideoSourceColorPrimaries != "bt2020" || h.req.VideoSourceColorSpace != "bt2020nc" {
		t.Fatalf("source colours = %q/%q/%q", h.req.VideoSourceColorPrimaries, h.req.VideoSourceColorTransfer, h.req.VideoSourceColorSpace)
	}

	// A copied picture keeps its source range, so no tone mapping is asked
	// of the transcode worker.
	r = httptest.NewRequest("GET", "/videos/hdr-item/master.m3u8?MediaSourceId=hdr-item&VideoCodec=copy&AudioCodec=copy", nil)
	h = srv.resolveHLS(r, item)
	if h.decision.VideoRange != "HDR" || h.req.VideoTargetSDR {
		t.Fatalf("copied HDR picture = range %q targetSDR %v, want HDR/false", h.decision.VideoRange, h.req.VideoTargetSDR)
	}
}
