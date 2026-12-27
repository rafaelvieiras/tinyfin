package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// TestHLSRequestCarriesTheSourcePictureAndHardwareSettings covers the wiring
// between the catalog's media stream and the transcoder: the hardware decode
// gates (issue #83) need the source codec, profile and bit depth, and the
// encoder settings need every decoding switch of the Transcoding page.
func TestHLSRequestCarriesTheSourcePictureAndHardwareSettings(t *testing.T) {
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})

	depth := 10
	width, height := 3840, 2160
	videoBitrate := int64(40_000_000)
	bitDepthStream := storage.MediaStreamRef{
		Index: 0, Type: storage.StreamTypeVideo, Codec: "hevc", Profile: "Rext",
		Width: &width, Height: &height, BitRate: &videoBitrate, BitDepth: &depth,
	}
	audioStream := storage.MediaStreamRef{Index: 1, Type: storage.StreamTypeAudio, Codec: "aac", IsDefault: true}
	libID := createTestLibrary(t, st, "HardwareLib", storage.CollectionTypeMovies)
	item := createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Rext Movie",
		Container: "mkv", Path: "/media/rext.mkv",
		MediaStreams: []storage.MediaStreamRef{bitDepthStream, audioStream},
	})

	cfg := defaultEncodingConfiguration()
	cfg.HardwareAccelerationType = "vaapi"
	cfg.HardwareDecodingCodecs = []string{"hevc"}
	cfg.EnableDecodingColorDepth10Hevc = true
	cfg.EnableDecodingColorDepth10Vp9 = true
	cfg.EnableDecodingColorDepth10HevcRext = true
	cfg.EnableDecodingColorDepth12HevcRext = false
	cfg.EnableEnhancedNvdecDecoder = false
	cfg.PreferSystemNativeHwDecoder = false
	cfg.VaapiDevice = "/dev/dri/renderD128"
	cfg.QsvDevice = "/dev/dri/renderD129"
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal encoding config: %v", err)
	}
	if err := st.SetSetting(context.Background(), settingEncodingConfig, string(raw)); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}

	req := httptest.NewRequest("GET", "/Videos/"+string(item.ID)+"/main.m3u8?VideoCodec=h264&AudioCodec=aac", nil)
	h := srv.resolveHLS(req, item)
	if h.req.VideoSourceCodec != "hevc" || h.req.VideoSourceProfile != "Rext" || h.req.VideoSourceBitDepth != 10 {
		t.Fatalf("source picture = %q/%q/%d, want hevc/Rext/10", h.req.VideoSourceCodec, h.req.VideoSourceProfile, h.req.VideoSourceBitDepth)
	}
	enc := h.req.Encoding
	if enc.HardwareAccelerationType != "vaapi" || len(enc.HardwareDecodingCodecs) != 1 || enc.HardwareDecodingCodecs[0] != "hevc" {
		t.Fatalf("hardware settings = %q/%v", enc.HardwareAccelerationType, enc.HardwareDecodingCodecs)
	}
	if !enc.EnableDecodingColorDepth10HevcRext || enc.EnableDecodingColorDepth12HevcRext {
		t.Fatalf("Rext gates = 10:%v 12:%v, want true/false", enc.EnableDecodingColorDepth10HevcRext, enc.EnableDecodingColorDepth12HevcRext)
	}
	if enc.EnableEnhancedNvdecDecoder || enc.PreferSystemNativeHwDecoder {
		t.Fatalf("decoder flavours = enhanced:%v native:%v, want false/false", enc.EnableEnhancedNvdecDecoder, enc.PreferSystemNativeHwDecoder)
	}
	if enc.VaapiDevice != "/dev/dri/renderD128" || enc.QsvDevice != "/dev/dri/renderD129" {
		t.Fatalf("devices = vaapi:%q qsv:%q", enc.VaapiDevice, enc.QsvDevice)
	}
}
