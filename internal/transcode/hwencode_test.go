package transcode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The hardware encoding settings of the Transcoding page (issue #84). Every
// expected flag and its order were measured on the reference server
// (jellyfin/jellyfin 12.2) by reading the command line it logs for the same
// settings; the tests below only use synthetic requests.

func hardwareEncodeRequest(typ, codec string) Request {
	return Request{
		InputPath:            "/media/movie.mkv",
		VideoCodec:           codec,
		AudioCodec:           "copy",
		Container:            "ts",
		SegmentSeconds:       3,
		VideoBitrate:         2_000_000,
		VideoSourceCodec:     "hevc",
		VideoSourceBitDepth:  8,
		VideoSourceFrameRate: 25,
		SourceWidth:          320,
		SourceHeight:         240,
		Encoding: EncodingSettings{
			HardwareAccelerationType:       typ,
			EnableHardwareEncoding:         true,
			Preset:                         "auto",
			H264Crf:                        18,
			H265Crf:                        20,
			HardwareDecodingCodecs:         []string{"vc1"},
			EnableDecodingColorDepth10Hevc: true,
			EnableDecodingColorDepth10Vp9:  true,
			EnableEnhancedNvdecDecoder:     true,
			PreferSystemNativeHwDecoder:    true,
			VaapiDevice:                    "/dev/dri/renderD128",
			QsvDevice:                      "/dev/dri/renderD129",
		},
	}
}

func TestHardwareEncodeSelectionNames(t *testing.T) {
	tests := []struct {
		typ, codec, want string
	}{
		{"nvenc", "h264", "h264_nvenc"},
		{"nvenc", "hevc", "hevc_nvenc"},
		{"nvenc", "av1", "av1_nvenc"},
		{"vaapi", "h264", "h264_vaapi"},
		{"vaapi", "hevc", "hevc_vaapi"},
		{"vaapi", "av1", "av1_vaapi"},
		{"qsv", "h264", "h264_qsv"},
		{"qsv", "hevc", "hevc_qsv"},
		{"qsv", "av1", "av1_qsv"},
		{"amf", "h264", "h264_amf"},
		{"amf", "hevc", "hevc_amf"},
		{"amf", "av1", "av1_amf"},
		{"rkmpp", "h264", "h264_rkmpp"},
		{"rkmpp", "hevc", "hevc_rkmpp"},
		{"videotoolbox", "h264", "h264_videotoolbox"},
		{"videotoolbox", "hevc", "hevc_videotoolbox"},
		{"v4l2m2m", "h264", "h264_v4l2m2m"},
	}
	for _, tc := range tests {
		t.Run(tc.typ+"/"+tc.codec, func(t *testing.T) {
			plan, ok := hardwareEncodeSelection(hardwareEncodeRequest(tc.typ, tc.codec))
			if !ok || plan.encoder != tc.want {
				t.Fatalf("selection for %s/%s = %q/%v, want %q/true", tc.typ, tc.codec, plan.encoder, ok, tc.want)
			}
		})
	}
}

func TestHardwareEncodeSelectionRefusals(t *testing.T) {
	cases := []struct {
		name string
		req  Request
	}{
		{"accelerator none", func() Request { r := hardwareEncodeRequest("none", "h264"); return r }()},
		{"empty accelerator", func() Request { r := hardwareEncodeRequest("", "h264"); return r }()},
		{"encoding disabled", func() Request {
			r := hardwareEncodeRequest("nvenc", "h264")
			r.Encoding.EnableHardwareEncoding = false
			return r
		}()},
		{"copied picture", func() Request { r := hardwareEncodeRequest("nvenc", "copy"); return r }()},
		{"audio only", func() Request { r := hardwareEncodeRequest("nvenc", "none"); return r }()},
		{"unknown target codec", func() Request { r := hardwareEncodeRequest("nvenc", "vp9"); return r }()},
		{"v4l2m2m has no HEVC encoder", func() Request { r := hardwareEncodeRequest("v4l2m2m", "hevc"); return r }()},
		{"rkmpp has no AV1 encoder", func() Request { r := hardwareEncodeRequest("rkmpp", "av1"); return r }()},
		{"videotoolbox has no AV1 encoder", func() Request { r := hardwareEncodeRequest("videotoolbox", "av1"); return r }()},
		{"unknown accelerator", func() Request { r := hardwareEncodeRequest("cuda", "h264"); return r }()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if plan, ok := hardwareEncodeSelection(tc.req); ok {
				t.Fatalf("unexpected selection: %#v", plan)
			}
		})
	}
}

func TestHardwareEncodeArgsForEveryTypeAndCodec(t *testing.T) {
	tests := []struct {
		typ, codec string
		want       []string
		unwanted   []string
	}{
		{
			typ: "nvenc", codec: "h264",
			want: []string{
				"-init_hw_device cuda=cu:0 -filter_hw_device cu",
				"-c:v h264_nvenc -preset p1",
				"-b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-g 75 -keyint_min 75",
				"format=yuv420p",
			},
			unwanted: []string{"-tag:v", "-spatial-aq", "-crf", "-cq", "-preset veryfast"},
		},
		{
			typ: "nvenc", codec: "hevc",
			want: []string{
				"-c:v hevc_nvenc -tag:v hvc1 -preset p1 -spatial-aq 1 -aq-strength 15",
				"-b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-g 75 -keyint_min 75",
				"format=yuv420p",
			},
			unwanted: []string{"-crf", "-cq"},
		},
		{
			typ: "nvenc", codec: "av1",
			want: []string{
				"-c:v av1_nvenc -preset p1 -spatial-aq 1 -aq-strength 15",
				"-b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-g 75 -keyint_min 75",
			},
			unwanted: []string{"-tag:v", "-crf", "-cq"},
		},
		{
			typ: "vaapi", codec: "h264",
			want: []string{
				"-vaapi_device /dev/dri/renderD128",
				"-c:v h264_vaapi -rc_mode VBR -b:v 2000000 -maxrate 2000000 -bufsize 4000000 -sei -a53_cc",
				"-force_key_frames expr:gte(t,n_forced*3)",
				"format=nv12,hwupload_vaapi",
			},
			unwanted: []string{"-preset", "-crf", "-cq", "-global_quality", "-qp"},
		},
		{
			typ: "vaapi", codec: "hevc",
			want: []string{
				"-c:v hevc_vaapi -tag:v hvc1 -rc_mode VBR -b:v 2000000 -maxrate 2000000 -bufsize 4000000 -sei -a53_cc",
				"format=nv12,hwupload_vaapi",
			},
			unwanted: []string{"-preset", "-crf"},
		},
		{
			typ: "vaapi", codec: "av1",
			want: []string{
				"-c:v av1_vaapi -rc_mode VBR -b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-force_key_frames expr:gte(t,n_forced*3)",
				"format=nv12,hwupload_vaapi",
			},
			unwanted: []string{"-tag:v", "-sei", "-preset"},
		},
		{
			typ: "qsv", codec: "h264",
			want: []string{
				"-init_hw_device vaapi=va:/dev/dri/renderD129,driver=iHD -init_hw_device qsv=qs@va -filter_hw_device qs",
				"-c:v h264_qsv -preset veryfast -mbbrc 1 -b:v 2000000 -maxrate 2000001 -rc_init_occupancy 4000000 -bufsize 8000000",
				"-g 75 -keyint_min 75",
				"format=nv12",
			},
			unwanted: []string{"-crf", "-global_quality", "hwupload_vaapi"},
		},
		{
			typ: "qsv", codec: "hevc",
			want: []string{
				"-c:v hevc_qsv -tag:v hvc1 -preset veryfast -mbbrc 1 -b:v 2000000 -maxrate 2000001 -rc_init_occupancy 4000000 -bufsize 8000000",
				"format=nv12",
			},
			unwanted: []string{"-crf", "-global_quality"},
		},
		{
			typ: "qsv", codec: "av1",
			want: []string{
				"-c:v av1_qsv -preset veryfast -b:v 2000000 -maxrate 2000001 -rc_init_occupancy 4000000 -bufsize 8000000",
				"-g 75 -keyint_min 75",
				"format=nv12",
			},
			unwanted: []string{"-mbbrc", "-tag:v", "-preset auto"},
		},
		{
			typ: "amf", codec: "h264",
			want: []string{
				"-c:v h264_amf -quality speed -vbaq 1 -rc cbr -qmin 0 -qmax 32 -b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-g 75 -keyint_min 75",
				"format=yuv420p",
			},
			unwanted: []string{"-crf", "-qp"},
		},
		{
			typ: "amf", codec: "hevc",
			want: []string{
				"-c:v hevc_amf -tag:v hvc1 -quality speed -vbaq 1 -header_insertion_mode gop -gops_per_idr 1 -rc cbr -qmin 0 -qmax 32",
				"-force_key_frames expr:gte(t,n_forced*3)",
				"-g 75 -keyint_min 75",
			},
			unwanted: []string{"-crf"},
		},
		{
			typ: "amf", codec: "av1",
			want: []string{
				"-c:v av1_amf -quality speed -aq_mode caq -header_insertion_mode gop -b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-g 75 -keyint_min 75",
			},
			unwanted: []string{"-vbaq", "-rc cbr", "-qmin", "-qmax", "-crf"},
		},
		{
			typ: "v4l2m2m", codec: "h264",
			want: []string{
				"-c:v h264_v4l2m2m -b:v 2000000 -maxrate 2000000 -bufsize 4000000",
				"-force_key_frames expr:gte(t,n_forced*3)",
				"-g 75 -keyint_min 75",
				"scale=trunc(min(max(iw\\,ih*a)\\,min(320\\,240*a))/64)*64:trunc(min(max(iw/a\\,ih)\\,min(320/a\\,240))/2)*2",
				"format=yuv420p",
			},
			unwanted: []string{"-preset", "-crf"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.typ+"/"+tc.codec, func(t *testing.T) {
			req := hardwareEncodeRequest(tc.typ, tc.codec)
			got := argPair(t, buildArgs(req))
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("command line misses %q:\n%s", w, got)
				}
			}
			for _, u := range tc.unwanted {
				if strings.Contains(got, u) {
					t.Errorf("command line should carry no %q:\n%s", u, got)
				}
			}
		})
	}
}

func TestHardwareEncodePresetMapping(t *testing.T) {
	presets := []string{"auto", "veryslow", "slower", "slow", "medium", "fast", "faster", "veryfast", "superfast", "ultrafast"}
	tests := []struct {
		typ  string
		want map[string]string
		flag string
	}{
		{
			typ: "nvenc", flag: "-preset", want: map[string]string{
				"auto": "p1", "veryslow": "p7", "slower": "p6", "slow": "p5", "medium": "p4",
				"fast": "p3", "faster": "p2", "veryfast": "p1", "superfast": "p1", "ultrafast": "p1",
			},
		},
		{
			typ: "qsv", flag: "-preset", want: map[string]string{
				"auto": "veryfast", "veryslow": "veryslow", "slower": "slower", "slow": "slow",
				"medium": "medium", "fast": "fast", "faster": "faster", "veryfast": "veryfast",
				"superfast": "veryfast", "ultrafast": "veryfast",
			},
		},
		{
			typ: "amf", flag: "-quality", want: map[string]string{
				"auto": "speed", "veryslow": "quality", "slower": "quality", "slow": "quality",
				"medium": "balanced", "fast": "speed", "faster": "speed", "veryfast": "speed",
				"superfast": "speed", "ultrafast": "speed",
			},
		},
	}
	for _, tc := range tests {
		for _, p := range presets {
			t.Run(tc.typ+"/"+p, func(t *testing.T) {
				req := hardwareEncodeRequest(tc.typ, "h264")
				req.Encoding.Preset = p
				got := argPair(t, buildArgs(req))
				if want := tc.flag + " " + tc.want[p]; !strings.Contains(got, want) {
					t.Fatalf("preset %q misses %q:\n%s", p, want, got)
				}
			})
		}
	}
	// VAAPI and V4L2 have no preset knob: the encoder line is the same for
	// every preset.
	for _, typ := range []string{"vaapi", "v4l2m2m"} {
		base := argPair(t, buildArgs(hardwareEncodeRequest(typ, "h264")))
		for _, p := range presets {
			req := hardwareEncodeRequest(typ, "h264")
			req.Encoding.Preset = p
			if got := argPair(t, buildArgs(req)); got != base {
				t.Errorf("%s preset %q changed the command line:\n%s\nvs\n%s", typ, p, got, base)
			}
		}
	}
}

func TestHardwareEncodeQSVPowerFlags(t *testing.T) {
	tests := []struct {
		name   string
		codec  string
		h264lp bool
		hevclp bool
		wantLP bool
	}{
		{"h264 low power on", "h264", true, false, true},
		{"h264 hevc switch only", "h264", false, true, false},
		{"hevc low power on", "hevc", false, true, true},
		{"hevc h264 switch only", "hevc", true, false, false},
		{"av1 has no low power switch", "av1", true, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := hardwareEncodeRequest("qsv", tc.codec)
			req.Encoding.EnableIntelLowPowerH264HwEncoder = tc.h264lp
			req.Encoding.EnableIntelLowPowerHevcHwEncoder = tc.hevclp
			got := argPair(t, buildArgs(req))
			if tc.wantLP && !strings.Contains(got, "-low_power 1") {
				t.Fatalf("QSV %s should carry -low_power 1:\n%s", tc.codec, got)
			}
			if !tc.wantLP && strings.Contains(got, "-low_power") {
				t.Fatalf("QSV %s should not carry -low_power:\n%s", tc.codec, got)
			}
		})
	}
	// VAAPI's low-power switches are UI-only in the reference and do not alter
	// the encoder command line.
	base := argPair(t, buildArgs(hardwareEncodeRequest("vaapi", "h264")))
	req := hardwareEncodeRequest("vaapi", "h264")
	req.Encoding.EnableIntelLowPowerH264HwEncoder = true
	req.Encoding.EnableIntelLowPowerHevcHwEncoder = true
	if got := argPair(t, buildArgs(req)); got != base {
		t.Fatalf("VAAPI low-power switch changed the command line:\n%s\nvs\n%s", got, base)
	}
}

func TestHardwareEncodeDisabledOrNoneWritesTheCommandLineOfBefore(t *testing.T) {
	base := Request{
		InputPath:      "/media/movie.mkv",
		VideoCodec:     "h264",
		AudioCodec:     "aac",
		Container:      "ts",
		VideoBitrate:   4_000_000,
		AudioBitrate:   128_000,
		SegmentSeconds: 4,
	}
	cases := []struct {
		name string
		enc  EncodingSettings
	}{
		{"accelerator none with hardware encoding on", EncodingSettings{HardwareAccelerationType: "none", EnableHardwareEncoding: true, Preset: "veryslow"}},
		{"accelerator set but hardware encoding off", EncodingSettings{HardwareAccelerationType: "nvenc", EnableHardwareEncoding: false, Preset: "veryslow", H264Crf: 18}},
		{"accelerator vaapi but hardware encoding off", EncodingSettings{HardwareAccelerationType: "vaapi", EnableHardwareEncoding: false, VaapiDevice: "/dev/dri/renderD130"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			req.Encoding = tc.enc
			wantReq := req
			wantReq.Encoding.HardwareAccelerationType = "none"
			wantReq.Encoding.EnableHardwareEncoding = false
			if got, want := buildArgs(req), buildArgs(wantReq); !reflect.DeepEqual(got, want) {
				t.Fatalf("command line changed:\n got: %#v\nwant: %#v", got, want)
			}
			for _, flag := range []string{"_nvenc", "_vaapi", "_qsv", "_amf", "hwupload", "-rc_mode"} {
				if got := argPair(t, buildArgs(req)); strings.Contains(got, flag) {
					t.Fatalf("software command line carries hardware flag %q: %s", flag, got)
				}
			}
		})
	}
}

func TestAV1SoftwareEncodeArgs(t *testing.T) {
	req := Request{
		InputPath:            "/media/movie.mkv",
		VideoCodec:           "av1",
		AudioCodec:           "copy",
		Container:            "ts",
		VideoBitrate:         2_000_000,
		SegmentSeconds:       3,
		VideoSourceCodec:     "h264",
		VideoSourceFrameRate: 25,
		Encoding:             EncodingSettings{Preset: "auto"},
	}
	got := argPair(t, buildArgs(req))
	for _, want := range []string{
		"-c:v libsvtav1 -preset 10 -b:v 2000000 -bufsize 4000000",
		"-svtav1-params rc=1:tune=0:film-grain=0:enable-overlays=1:enable-tf=0",
		"-g 75 -keyint_min 75",
		"format=yuv420p",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("AV1 software command line misses %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"-maxrate", "-crf"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("AV1 software command line should carry no %q:\n%s", unwanted, got)
		}
	}
}

func TestHardwareEncodeWithHardwareDecodeAvoidsDuplicateDeviceInit(t *testing.T) {
	for _, typ := range []string{"nvenc", "qsv", "vaapi"} {
		t.Run(typ, func(t *testing.T) {
			req := hardwareEncodeRequest(typ, "h264")
			req.VideoSourceCodec = "h264"
			req.Encoding.HardwareDecodingCodecs = []string{"h264"}
			got := buildArgs(req)
			// device initialisation flags appear once, before the input
			in := inputArgs(t, got)
			initCount := 0
			for _, a := range in {
				if a == "-init_hw_device" {
					initCount++
				}
			}
			switch typ {
			case "qsv":
				if initCount != 2 {
					t.Fatalf("qsv should have the two device init args once, got %d: %#v", initCount, in)
				}
			case "nvenc":
				if initCount != 1 {
					t.Fatalf("nvenc should have one device init arg once, got %d: %#v", initCount, in)
				}
			case "vaapi":
				count := 0
				for _, a := range in {
					if a == "-vaapi_device" {
						count++
					}
				}
				if count != 1 {
					t.Fatalf("vaapi should have one -vaapi_device, got %d: %#v", count, in)
				}
			}
			// The frames stay in system memory (divergence DIV-60): the
			// hardware decoder is not asked for hardware output frames.
			if strings.Contains(strings.Join(in, " "), "-hwaccel_output_format") {
				t.Fatalf("input asks for hardware output frames: %#v", in)
			}
			if !strings.Contains(argPair(t, got), "-c:v h264_"+typ) {
				t.Fatalf("encoder missing: %#v", got)
			}
		})
	}
}

// writeHWEncodeFFmpeg writes a fake ffmpeg that answers the capability probes
// with the given encoder names and, for a transcode invocation, appends its
// arguments to argsLog. failHardware makes an invocation naming the first
// encoder exit 1; failSoftware makes every other invocation exit 1.
func writeHWEncodeFFmpeg(t *testing.T, dir string, encoders []string, argsLog string, failHardware, failSoftware bool) string {
	t.Helper()
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found on $PATH")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir fake ffmpeg dir: %v", err)
	}
	encFile := filepath.Join(dir, "encoders.txt")
	var enc strings.Builder
	for _, e := range encoders {
		enc.WriteString(" V..... " + e + " encoder\n")
	}
	if err := os.WriteFile(encFile, []byte(enc.String()), 0o644); err != nil {
		t.Fatalf("write encoders: %v", err)
	}
	path := filepath.Join(dir, "ffmpeg-hwencode.sh")
	script := "#!" + shPath + "\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-encoders\" ]; then cat " + shellQuote(encFile) + "; exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-hwaccels\" ]; then exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-decoders\" ]; then exit 0; fi\n" +
		"{ printf 'ARGS\\n'; for a in \"$@\"; do printf '%s\\n' \"$a\"; done; printf 'END\\n'; } >> " + shellQuote(argsLog) + "\n"
	if failHardware && len(encoders) > 0 {
		script += "case \"$*\" in *" + encoders[0] + "*) exit 1;; esac\n"
	}
	if failSoftware {
		script += "exit 1\n"
	}
	script += "last=\"\"; for a in \"$@\"; do last=\"$a\"; done\n" +
		"touch \"$last\" 2>/dev/null || true\n" +
		"exit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg script: %v", err)
	}
	return path
}

func waitJobDone(t *testing.T, job *Job, timeout time.Duration) error {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if job.Done() {
			return job.Err()
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish within %s", timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestManagerHardwareEncodeFallsBackWhenEncoderMissingOrDeviceMissing(t *testing.T) {
	t.Run("encoder missing", func(t *testing.T) {
		dir := t.TempDir()
		argsLog := filepath.Join(dir, "args.log")
		ffmpeg := writeHWEncodeFFmpeg(t, dir, nil, argsLog, false, false)
		req := hardwareEncodeRequest("nvenc", "h264")
		req.InputPath = "/dev/null"
		req.Encoding.EnableHardwareEncoding = true
		buf := captureLog(t)
		m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
		job, err := m.Start(context.Background(), "hwenc-missing-encoder", req)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer m.Stop("hwenc-missing-encoder")
		if err := waitJobDone(t, job, 3*time.Second); err != nil {
			t.Fatalf("software fallback job failed: %v", err)
		}
		got := readLoggedArgs(t, argsLog)
		wantReq := req
		wantReq.Encoding.EnableHardwareEncoding = false
		if want := buildArgs(wantReq); !reflect.DeepEqual(got, want) {
			t.Fatalf("fallback command line differs from software:\n got: %#v\nwant: %#v", got, want)
		}
		logged := buf.String()
		if !strings.Contains(logged, "hardware encoding unavailable") || !strings.Contains(logged, "h264_nvenc") {
			t.Fatalf("fallback log does not name the missing encoder:\n%s", logged)
		}
	})

	t.Run("device missing", func(t *testing.T) {
		dir := t.TempDir()
		argsLog := filepath.Join(dir, "args.log")
		ffmpeg := writeHWEncodeFFmpeg(t, dir, []string{"h264_vaapi", "libx264"}, argsLog, false, false)
		req := hardwareEncodeRequest("vaapi", "h264")
		req.InputPath = "/dev/null"
		req.Encoding.VaapiDevice = filepath.Join(dir, "no-such-render-node")
		buf := captureLog(t)
		m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
		job, err := m.Start(context.Background(), "hwenc-missing-device", req)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer m.Stop("hwenc-missing-device")
		if err := waitJobDone(t, job, 3*time.Second); err != nil {
			t.Fatalf("software fallback job failed: %v", err)
		}
		got := readLoggedArgs(t, argsLog)
		wantReq := req
		wantReq.Encoding.EnableHardwareEncoding = false
		if want := buildArgs(wantReq); !reflect.DeepEqual(got, want) {
			t.Fatalf("fallback command line differs from software:\n got: %#v\nwant: %#v", got, want)
		}
		if !strings.Contains(buf.String(), "hardware encoding unavailable") {
			t.Fatalf("fallback log missing:\n%s", buf.String())
		}
	})

	t.Run("available encoder uses hardware", func(t *testing.T) {
		dir := t.TempDir()
		argsLog := filepath.Join(dir, "args.log")
		dev := filepath.Join(dir, "renderD128")
		if err := os.WriteFile(dev, nil, 0o600); err != nil {
			t.Fatalf("write device: %v", err)
		}
		ffmpeg := writeHWEncodeFFmpeg(t, dir, []string{"h264_vaapi", "libx264"}, argsLog, false, false)
		req := hardwareEncodeRequest("vaapi", "h264")
		req.InputPath = "/dev/null"
		req.Encoding.VaapiDevice = dev
		m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
		job, err := m.Start(context.Background(), "hwenc-available", req)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer m.Stop("hwenc-available")
		if err := waitJobDone(t, job, 3*time.Second); err != nil {
			t.Fatalf("hardware job failed: %v", err)
		}
		got := readLoggedArgs(t, argsLog)
		if !strings.Contains(argPair(t, got), "-c:v h264_vaapi") {
			t.Fatalf("hardware encoder not used: %#v", got)
		}
	})
}

func TestManagerHardwareEncodeFallsBackWhenEncoderFailsAtRuntime(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	dev := filepath.Join(dir, "renderD128")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatalf("write device: %v", err)
	}
	ffmpeg := writeHWEncodeFFmpeg(t, dir, []string{"h264_vaapi", "libx264"}, argsLog, true, false)
	req := hardwareEncodeRequest("vaapi", "h264")
	req.InputPath = "/dev/null"
	req.Encoding.VaapiDevice = dev
	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	job, err := m.Start(context.Background(), "hwenc-runtime-fallback", req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hwenc-runtime-fallback")
	if err := waitJobDone(t, job, 3*time.Second); err != nil {
		t.Fatalf("fallback job should end cleanly, got %v", err)
	}
	data, err := os.ReadFile(filepath.Join(job.Dir(), "ffmpeg.log"))
	if err != nil {
		t.Fatalf("read ffmpeg.log: %v", err)
	}
	logText := string(data)
	if !strings.Contains(logText, "h264_vaapi") || !strings.Contains(logText, "libx264") {
		t.Fatalf("ffmpeg.log should record the hardware command and its software fallback:\n%s", logText)
	}
	if !strings.Contains(buf.String(), "falling back to software encoding") {
		t.Fatalf("fallback was not logged:\n%s", buf.String())
	}
}

func TestManagerHardwareEncodeMidJobFailureRestartsAtLastSegment(t *testing.T) {
	dir := t.TempDir()
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found on $PATH")
	}
	dev := filepath.Join(dir, "renderD128")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatalf("write device: %v", err)
	}
	argsLog := filepath.Join(dir, "args.log")
	encFile := filepath.Join(dir, "encoders.txt")
	if err := os.WriteFile(encFile, []byte(" V..... h264_vaapi encoder\n V..... libx264 encoder\n"), 0o644); err != nil {
		t.Fatalf("write encoders: %v", err)
	}
	ffmpeg := filepath.Join(dir, "ffmpeg.sh")
	script := "#!" + shPath + "\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-encoders\" ]; then cat " + shellQuote(encFile) + "; exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-hwaccels\" ]; then exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-decoders\" ]; then exit 0; fi\n" +
		"{ printf 'ARGS\\n'; for a in \"$@\"; do printf '%s\\n' \"$a\"; done; printf 'END\\n'; } >> " + shellQuote(argsLog) + "\n" +
		"case \"$*\" in *h264_vaapi*)\n" +
		"  : > seg_00000.ts; : > seg_00001.ts; : > main.m3u8; exit 1;;\n" +
		"esac\n" +
		"exit 0\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	req := hardwareEncodeRequest("vaapi", "h264")
	req.InputPath = "/dev/null"
	req.Container = "ts"
	req.StartNumber = 0
	req.StartTimeTicks = 0
	req.SegmentSeconds = 1
	req.Encoding.VaapiDevice = dev
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	job, err := m.Start(context.Background(), "hwenc-midjob", req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hwenc-midjob")
	if err := waitJobDone(t, job, 3*time.Second); err != nil {
		t.Fatalf("fallback after mid-job failure should succeed: %v", err)
	}
	// The fallback restarted at the last segment the hardware run had
	// written (segment 1 at 1 s), not at the start of the file.
	data, err := os.ReadFile(filepath.Join(job.Dir(), "ffmpeg.log"))
	if err != nil {
		t.Fatalf("read ffmpeg.log: %v", err)
	}
	logText := string(data)
	if !strings.Contains(logText, "fallback command:") || !strings.Contains(logText, "libx264") {
		t.Fatalf("fallback command missing from log:\n%s", logText)
	}
	if !strings.Contains(logText, "-ss 1.000") || !strings.Contains(logText, "-start_number 1") {
		t.Fatalf("fallback did not restart at the last written segment:\n%s", logText)
	}
	// The completed segment before the restart point is kept; the playlist
	// and the segment that was being written are removed before the retry.
	if _, err := os.Stat(filepath.Join(job.Dir(), "seg_00000.ts")); err != nil {
		t.Fatalf("completed segment before the restart point was removed: %v", err)
	}
	for _, name := range []string{"seg_00001.ts", "main.m3u8"} {
		if _, err := os.Stat(filepath.Join(job.Dir(), name)); err == nil {
			t.Fatalf("partial output %s survived the fallback cleanup", name)
		}
	}
}

func TestManagerHardwareEncodeFallbackHappensOnce(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	dev := filepath.Join(dir, "renderD128")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatalf("write device: %v", err)
	}
	ffmpeg := writeHWEncodeFFmpeg(t, dir, []string{"h264_vaapi", "libx264"}, argsLog, true, true)
	req := hardwareEncodeRequest("vaapi", "h264")
	req.InputPath = "/dev/null"
	req.Encoding.VaapiDevice = dev
	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	job, err := m.Start(context.Background(), "hwenc-fallback-once", req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hwenc-fallback-once")
	if err := waitJobDone(t, job, 3*time.Second); err == nil {
		t.Fatal("job should fail when both hardware and software encoders fail")
	}
	if n := strings.Count(buf.String(), "falling back to software encoding"); n != 1 {
		t.Fatalf("fallback logged %d times, want once:\n%s", n, buf.String())
	}
}
