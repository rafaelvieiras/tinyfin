package api

import (
	"context"
	"encoding/json"
	"net/http"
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
	if got.HardwareAccelerationType != "none" || len(got.HardwareDecodingCodecs) != 2 || got.HardwareDecodingCodecs[0] != "h264" || got.HardwareDecodingCodecs[1] != "vc1" {
		t.Errorf("default hardware decode = %q/%v, want none/[h264 vc1]", got.HardwareAccelerationType, got.HardwareDecodingCodecs)
	}
	if !got.EnableDecodingColorDepth10Hevc || !got.EnableDecodingColorDepth10Vp9 || got.EnableDecodingColorDepth10HevcRext || got.EnableDecodingColorDepth12HevcRext {
		t.Errorf("default depth gates = hevc:%v vp9:%v rext10:%v rext12:%v, want true/true/false/false",
			got.EnableDecodingColorDepth10Hevc, got.EnableDecodingColorDepth10Vp9, got.EnableDecodingColorDepth10HevcRext, got.EnableDecodingColorDepth12HevcRext)
	}
	if !got.EnableEnhancedNvdecDecoder || !got.PreferSystemNativeHwDecoder {
		t.Errorf("default decoder flavours = enhanced:%v native:%v, want true/true", got.EnableEnhancedNvdecDecoder, got.PreferSystemNativeHwDecoder)
	}
	if got.VaapiDevice != "/dev/dri/renderD128" || got.QsvDevice != "" {
		t.Errorf("default devices = vaapi:%q qsv:%q", got.VaapiDevice, got.QsvDevice)
	}
	if !got.EnableHardwareEncoding || got.EnableIntelLowPowerH264HwEncoder || got.EnableIntelLowPowerHevcHwEncoder {
		t.Errorf("default hardware encode = enabled:%v lowpower h264:%v hevc:%v, want true/false/false",
			got.EnableHardwareEncoding, got.EnableIntelLowPowerH264HwEncoder, got.EnableIntelLowPowerHevcHwEncoder)
	}
	if got.EnableTonemapping || got.EnableVppTonemapping || got.EnableVideoToolboxTonemapping ||
		got.TonemappingAlgorithm != "bt2390" || got.TonemappingMode != "auto" || got.TonemappingRange != "auto" ||
		got.TonemappingDesat != 0 || got.TonemappingPeak != 100 || got.TonemappingParam != 0 ||
		got.VppTonemappingBrightness != 16 || got.VppTonemappingContrast != 1 {
		t.Errorf("default tone mapping = %+v, want disabled with bt2390/auto/auto 0/100/0 16/1",
			[]any{got.EnableTonemapping, got.EnableVppTonemapping, got.EnableVideoToolboxTonemapping, got.TonemappingAlgorithm, got.TonemappingMode, got.TonemappingRange, got.TonemappingDesat, got.TonemappingPeak, got.TonemappingParam, got.VppTonemappingBrightness, got.VppTonemappingContrast})
	}

	// a saved section moves every one of them
	body, err := json.Marshal(map[string]any{
		"EncodingThreadCount": 4, "H264Crf": 18, "H265Crf": 20, "EncoderPreset": "medium",
		"MaxMuxingQueueSize": 512, "EnableAudioVbr": true,
		"DownMixAudioBoost": 1.5, "DownMixStereoAlgorithm": "Dave750",
		"DeinterlaceMethod": "bwdif", "DeinterlaceDoubleRate": true,
		"HardwareAccelerationType": "vaapi", "HardwareDecodingCodecs": []string{"h264", "hevc", "vp9"},
		"EnableDecodingColorDepth10Hevc": false, "EnableDecodingColorDepth10Vp9": true,
		"EnableDecodingColorDepth10HevcRext": true, "EnableDecodingColorDepth12HevcRext": true,
		"EnableEnhancedNvdecDecoder": false, "PreferSystemNativeHwDecoder": false,
		"VaapiDevice": "/dev/dri/renderD130", "QsvDevice": "/dev/dri/renderD131",
		"EnableHardwareEncoding": false, "EnableIntelLowPowerH264HwEncoder": true, "EnableIntelLowPowerHevcHwEncoder": true,
		"EnableTonemapping": true, "EnableVppTonemapping": true, "EnableVideoToolboxTonemapping": true,
		"TonemappingAlgorithm": "mobius", "TonemappingMode": "rgb", "TonemappingRange": "pc",
		"TonemappingDesat": 2, "TonemappingPeak": 90, "TonemappingParam": 0.5,
		"VppTonemappingBrightness": 20, "VppTonemappingContrast": 2,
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
	if got.HardwareAccelerationType != "vaapi" || len(got.HardwareDecodingCodecs) != 3 || got.HardwareDecodingCodecs[1] != "hevc" || got.HardwareDecodingCodecs[2] != "vp9" {
		t.Errorf("saved hardware decode = %q/%v", got.HardwareAccelerationType, got.HardwareDecodingCodecs)
	}
	if got.EnableDecodingColorDepth10Hevc || !got.EnableDecodingColorDepth10Vp9 || !got.EnableDecodingColorDepth10HevcRext || !got.EnableDecodingColorDepth12HevcRext {
		t.Errorf("saved depth gates = hevc:%v vp9:%v rext10:%v rext12:%v, want false/true/true/true",
			got.EnableDecodingColorDepth10Hevc, got.EnableDecodingColorDepth10Vp9, got.EnableDecodingColorDepth10HevcRext, got.EnableDecodingColorDepth12HevcRext)
	}
	if got.EnableEnhancedNvdecDecoder || got.PreferSystemNativeHwDecoder {
		t.Errorf("saved decoder flavours = enhanced:%v native:%v, want false/false", got.EnableEnhancedNvdecDecoder, got.PreferSystemNativeHwDecoder)
	}
	if got.VaapiDevice != "/dev/dri/renderD130" || got.QsvDevice != "/dev/dri/renderD131" {
		t.Errorf("saved devices = vaapi:%q qsv:%q", got.VaapiDevice, got.QsvDevice)
	}
	if got.EnableHardwareEncoding || !got.EnableIntelLowPowerH264HwEncoder || !got.EnableIntelLowPowerHevcHwEncoder {
		t.Errorf("saved hardware encode = enabled:%v lowpower h264:%v hevc:%v, want false/true/true",
			got.EnableHardwareEncoding, got.EnableIntelLowPowerH264HwEncoder, got.EnableIntelLowPowerHevcHwEncoder)
	}
	if !got.EnableTonemapping || !got.EnableVppTonemapping || !got.EnableVideoToolboxTonemapping ||
		got.TonemappingAlgorithm != "mobius" || got.TonemappingMode != "rgb" || got.TonemappingRange != "pc" ||
		got.TonemappingDesat != 2 || got.TonemappingPeak != 90 || got.TonemappingParam != 0.5 ||
		got.VppTonemappingBrightness != 20 || got.VppTonemappingContrast != 2 {
		t.Errorf("saved tone mapping did not round-trip: %+v", got)
	}
}

// The encoding section's HardwareAccelerationType is one of the eight names
// the reference accepts (admin.config.R7) and every other value is refused
// with a validation error without touching the stored section (R8). The
// reference answers 500 for the invalid cases; Tinyfin keeps its 400.
func TestEncodingConfigurationHardwareAccelerationValidation(t *testing.T) {
	ts, st := newTestServer(t)
	createTestAdminUser(t, st, "admin", "adminpass")
	admin := policyLogin(t, ts.URL, "admin", "adminpass")

	valid := []string{"none", "amf", "qsv", "nvenc", "vaapi", "rkmpp", "videotoolbox", "v4l2m2m"}
	for _, typ := range valid {
		body := `{"HardwareAccelerationType":"` + typ + `"}`
		if code := writeSection(t, ts.URL, admin, "encoding", body); code != http.StatusNoContent {
			t.Fatalf("POST %s: status %d, want 204", typ, code)
		}
		got := readSection(t, ts.URL, admin, "encoding")
		if v := string(got["HardwareAccelerationType"]); v != `"`+typ+`"` {
			t.Fatalf("stored HardwareAccelerationType for %s = %s", typ, v)
		}
	}
	// Case and surrounding whitespace canonicalize to the lower-case name.
	if code := writeSection(t, ts.URL, admin, "encoding", `{"HardwareAccelerationType":" VAAPI "}`); code != http.StatusNoContent {
		t.Fatalf("POST mixed-case vaapi: status %d, want 204", code)
	}
	if v := string(readSection(t, ts.URL, admin, "encoding")["HardwareAccelerationType"]); v != `"vaapi"` {
		t.Fatalf("mixed-case HardwareAccelerationType = %s, want \"vaapi\"", v)
	}

	for _, body := range []string{
		`{"HardwareAccelerationType":"bogus"}`,
		`{"HardwareAccelerationType":"cuda"}`,
		`{"HardwareAccelerationType":"drm"}`,
		`{"HardwareAccelerationType":""}`,
		`{"HardwareAccelerationType":null}`,
		`{"HardwareAccelerationType":1}`,
		`{"HardwareAccelerationType":"1"}`,
	} {
		if code := writeSection(t, ts.URL, admin, "encoding", body); code != http.StatusBadRequest {
			t.Fatalf("POST %s: status %d, want 400", body, code)
		}
		if v := string(readSection(t, ts.URL, admin, "encoding")["HardwareAccelerationType"]); v != `"vaapi"` {
			t.Fatalf("refused POST %s changed the section to %s", body, v)
		}
	}

	// The decoding switches and device paths round-trip through the section.
	body := `{"HardwareAccelerationType":"qsv","HardwareDecodingCodecs":["h264","hevc"],` +
		`"EnableDecodingColorDepth10Hevc":false,"EnableDecodingColorDepth10Vp9":true,` +
		`"EnableDecodingColorDepth10HevcRext":true,"EnableDecodingColorDepth12HevcRext":true,` +
		`"EnableEnhancedNvdecDecoder":false,"PreferSystemNativeHwDecoder":false,` +
		`"VaapiDevice":"/dev/dri/renderD130","QsvDevice":"/dev/dri/renderD131"}`
	if code := writeSection(t, ts.URL, admin, "encoding", body); code != http.StatusNoContent {
		t.Fatalf("POST hardware section: status %d, want 204", code)
	}
	got := readSection(t, ts.URL, admin, "encoding")
	if v := string(got["HardwareDecodingCodecs"]); v != `["h264","hevc"]` {
		t.Errorf("HardwareDecodingCodecs = %s", v)
	}
	if v := string(got["EnableDecodingColorDepth10Hevc"]); v != "false" {
		t.Errorf("EnableDecodingColorDepth10Hevc = %s, want false", v)
	}
	if v := string(got["EnableDecodingColorDepth10HevcRext"]); v != "true" {
		t.Errorf("EnableDecodingColorDepth10HevcRext = %s, want true", v)
	}
	if v := string(got["EnableEnhancedNvdecDecoder"]); v != "false" {
		t.Errorf("EnableEnhancedNvdecDecoder = %s, want false", v)
	}
	if v := string(got["VaapiDevice"]); v != `"/dev/dri/renderD130"` {
		t.Errorf("VaapiDevice = %s", v)
	}
	if v := string(got["QsvDevice"]); v != `"/dev/dri/renderD131"` {
		t.Errorf("QsvDevice = %s", v)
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

// The dashboard's numeric inputs build their change event from the DOM value,
// so a save after editing one sends that member as a JSON string
// ("EncodingThreadCount":"2"). The reference reads the numeric spelling and
// stores the number; anything else that is not a number is refused and leaves
// the stored section untouched.
func TestEncodingConfigurationAcceptsNumericStrings(t *testing.T) {
	ts, st := newTestServer(t)
	createTestAdminUser(t, st, "admin", "adminpass")
	admin := policyLogin(t, ts.URL, "admin", "adminpass")

	body := `{"EncodingThreadCount":"2","DownMixAudioBoost":"1.5","MaxMuxingQueueSize":"1024",` +
		`"ThrottleDelaySeconds":"60","SegmentKeepSeconds":"300","TonemappingDesat":"2.5",` +
		`"TonemappingPeak":"120.5","TonemappingParam":"0.25","VppTonemappingBrightness":"20",` +
		`"VppTonemappingContrast":"1.5","H264Crf":"20","H265Crf":"26",` +
		`"SubtitleExtractionTimeoutMinutes":"45","HardwareAccelerationType":"qsv","EnableTonemapping":true}`
	if code := writeSection(t, ts.URL, admin, "encoding", body); code != http.StatusNoContent {
		t.Fatalf("numeric strings: status %d, want 204", code)
	}
	got := readSection(t, ts.URL, admin, "encoding")
	want := map[string]string{
		"EncodingThreadCount":              "2",
		"DownMixAudioBoost":                "1.5",
		"MaxMuxingQueueSize":               "1024",
		"ThrottleDelaySeconds":             "60",
		"SegmentKeepSeconds":               "300",
		"TonemappingDesat":                 "2.5",
		"TonemappingPeak":                  "120.5",
		"TonemappingParam":                 "0.25",
		"VppTonemappingBrightness":         "20",
		"VppTonemappingContrast":           "1.5",
		"H264Crf":                          "20",
		"H265Crf":                          "26",
		"SubtitleExtractionTimeoutMinutes": "45",
	}
	for k, w := range want {
		if string(got[k]) != w {
			t.Errorf("stored %s = %s, want %s", k, got[k], w)
		}
	}
	if string(got["HardwareAccelerationType"]) != `"qsv"` || string(got["EnableTonemapping"]) != "true" {
		t.Errorf("stored hardware/tone switch = %s/%s", got["HardwareAccelerationType"], got["EnableTonemapping"])
	}

	// A string that is not a JSON number spelling, or a fractional value for an
	// integer member, is refused and leaves the section unchanged.
	for _, bad := range []string{
		`{"EncodingThreadCount":""}`,
		`{"EncodingThreadCount":" 3 "}`,
		`{"EncodingThreadCount":"abc"}`,
		`{"EncodingThreadCount":"2.5"}`,
		`{"TonemappingPeak":"abc"}`,
		`{"H264Crf":"20.0"}`,
	} {
		if code := writeSection(t, ts.URL, admin, "encoding", bad); code != http.StatusBadRequest {
			t.Fatalf("POST %s: status %d, want 400", bad, code)
		}
		after := readSection(t, ts.URL, admin, "encoding")
		if string(after["EncodingThreadCount"]) != "2" || string(after["TonemappingPeak"]) != "120.5" {
			t.Fatalf("refused POST %s changed the stored section: %s/%s", bad, after["EncodingThreadCount"], after["TonemappingPeak"])
		}
	}
}
