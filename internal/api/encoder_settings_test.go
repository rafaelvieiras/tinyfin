package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// encoderSettings is what the transcoder is given: the encoding section of the
// server configuration, reduced to the members that decide the ffmpeg command
// line (issue #75, admin.config.R16).
func TestEncoderSettingsFromTheStoredSection(t *testing.T) {
	st, err := sqlite.New(t.TempDir() + "/tinyfin.db")
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})
	ctx := context.Background()

	// a section nobody saved: the reference's defaults
	got := srv.encoderSettings(ctx)
	if got.H264Crf != 23 || got.H265Crf != 28 || got.Preset != "auto" {
		t.Errorf("default quality/preset = %d/%d/%q, want 23/28/auto", got.H264Crf, got.H265Crf, got.Preset)
	}
	if got.MaxMuxingQueueSize != 2048 {
		t.Errorf("default muxing queue = %d, want 2048", got.MaxMuxingQueueSize)
	}
	// -1 is the page's "auto": the transcoder takes it as ffmpeg's own-
	// decision, which is no flag at all
	if got.Threads != 0 {
		t.Errorf("default threads = %d, want 0 (no -threads)", got.Threads)
	}
	if got.DownMixBoost == nil || *got.DownMixBoost != 2 || got.DownMixAlgorithm != "None" {
		t.Errorf("default down-mix = %v/%q, want 2/None", got.DownMixBoost, got.DownMixAlgorithm)
	}
	if got.DeinterlaceMethod != "yadif" || got.DeinterlaceDoubleRate {
		t.Errorf("default deinterlace = %q/%v, want yadif/false", got.DeinterlaceMethod, got.DeinterlaceDoubleRate)
	}

	// a saved section moves every one of them
	body, err := json.Marshal(map[string]any{
		"EncodingThreadCount": 4, "H264Crf": 18, "H265Crf": 20, "EncoderPreset": "medium",
		"MaxMuxingQueueSize": 512, "EnableAudioVbr": true,
		"DownMixAudioBoost": 1.5, "DownMixStereoAlgorithm": "Dave750",
		"DeinterlaceMethod": "bwdif", "DeinterlaceDoubleRate": true,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := st.SetSetting(ctx, settingEncodingConfig, string(body)); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	got = srv.encoderSettings(ctx)
	if got.Threads != 4 || got.H264Crf != 18 || got.H265Crf != 20 || got.Preset != "medium" {
		t.Errorf("saved threads/crf/preset = %d/%d/%d/%q", got.Threads, got.H264Crf, got.H265Crf, got.Preset)
	}
	if got.MaxMuxingQueueSize != 512 || !got.AudioVBR {
		t.Errorf("saved queue/vbr = %d/%v", got.MaxMuxingQueueSize, got.AudioVBR)
	}
	if got.DownMixBoost == nil || *got.DownMixBoost != 1.5 || got.DownMixAlgorithm != "Dave750" {
		t.Errorf("saved down-mix = %v/%q", got.DownMixBoost, got.DownMixAlgorithm)
	}
	if got.DeinterlaceMethod != "bwdif" || !got.DeinterlaceDoubleRate {
		t.Errorf("saved deinterlace = %q/%v", got.DeinterlaceMethod, got.DeinterlaceDoubleRate)
	}
}

// throttleSettings is what decides whether an HLS job is throttled (issue
// #78): the two members, read the way the encoder settings are.
func TestThrottleSettingsFromTheStoredSection(t *testing.T) {
	st, err := sqlite.New(t.TempDir() + "/tinyfin.db")
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})
	ctx := context.Background()

	// a section nobody saved: the reference's defaults, throttling off
	if enabled, delay := srv.throttleSettings(ctx); enabled || delay != 180 {
		t.Fatalf("defaults = %v/%d, want false/180", enabled, delay)
	}
	body, err := json.Marshal(map[string]any{"EnableThrottling": true, "ThrottleDelaySeconds": 61})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := st.SetSetting(ctx, settingEncodingConfig, string(body)); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if enabled, delay := srv.throttleSettings(ctx); !enabled || delay != 61 {
		t.Fatalf("saved = %v/%d, want true/61", enabled, delay)
	}
}

func TestSubtitleExtractionTimeoutFromTheStoredSection(t *testing.T) {
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})
	ctx := context.Background()
	if got := srv.subtitleExtractionTimeout(ctx); got != 30*time.Minute {
		t.Fatalf("default = %v, want 30m", got)
	}
	for _, tc := range []struct {
		stored int
		want   time.Duration
	}{{5, 5 * time.Minute}, {0, 30 * time.Minute}, {-1, 30 * time.Minute}, {90, 90 * time.Minute}} {
		cfg := defaultEncodingConfiguration()
		cfg.SubtitleExtractionTimeoutMinutes = tc.stored
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if err := st.SetSetting(ctx, settingEncodingConfig, string(raw)); err != nil {
			t.Fatalf("store: %v", err)
		}
		if got := srv.subtitleExtractionTimeout(ctx); got != tc.want {
			t.Fatalf("stored %d = %v, want %v", tc.stored, got, tc.want)
		}
	}
}
