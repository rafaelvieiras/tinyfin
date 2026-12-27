package transcode

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// defaultHWEncoding is the server's default encoding configuration as the
// transcoder receives it (admin.config.R2/R16): hardware decoding off, the
// default codec list and every decoding switch at its reference default.
func defaultHWEncoding() EncodingSettings {
	return EncodingSettings{
		HardwareAccelerationType:           "none",
		HardwareDecodingCodecs:             []string{"h264", "vc1"},
		EnableDecodingColorDepth10Hevc:     true,
		EnableDecodingColorDepth10Vp9:      true,
		EnableDecodingColorDepth10HevcRext: false,
		EnableDecodingColorDepth12HevcRext: false,
		EnableEnhancedNvdecDecoder:         true,
		PreferSystemNativeHwDecoder:        true,
		VaapiDevice:                        "/dev/dri/renderD128",
		QsvDevice:                          "",
	}
}

// hwRequest builds a re-encoding Request for sourceCodec at the given profile
// and bit depth, with the hardware decoding settings under test.
func hwRequest(enc EncodingSettings, sourceCodec, profile string, depth int) Request {
	return Request{
		InputPath:           "/media/movie.mkv",
		VideoCodec:          "h264",
		AudioCodec:          "copy",
		Container:           "ts",
		VideoSourceCodec:    sourceCodec,
		VideoSourceProfile:  profile,
		VideoSourceBitDepth: depth,
		Encoding:            enc,
	}
}

// inputArgs returns the part of the ffmpeg command line before the primary
// -i input: every hardware decoding flag is an input option.
func inputArgs(t *testing.T, args []string) []string {
	t.Helper()
	for i, a := range args {
		if a == "-i" {
			return args[:i]
		}
	}
	t.Fatalf("no -i in args: %#v", args)
	return nil
}

func hasHardwareDecode(args []string) bool {
	in := inputArgsForTest(args)
	for i := 0; i < len(in); i++ {
		switch in[i] {
		case "-hwaccel", "-vaapi_device", "-init_hw_device", "-qsv_device":
			return true
		case "-c:v":
			// an input-side -c:v selects a hardware decoder (cuvid, qsv,
			// v4l2m2m); output-side -c:v is after -i
			if i+1 < len(in) {
				name := in[i+1]
				for _, suffix := range []string{"_cuvid", "_qsv", "_v4l2m2m", "_amf", "_rkmpp", "_videotoolbox"} {
					if strings.HasSuffix(name, suffix) {
						return true
					}
				}
			}
		}
	}
	return false
}

func inputArgsForTest(args []string) []string {
	for i, a := range args {
		if a == "-i" {
			return args[:i]
		}
	}
	return args
}

func TestHardwareDecodeArgsForEveryType(t *testing.T) {
	vaapiDev := "/dev/dri/renderD128"
	qsvDev := "/dev/dri/renderD129"
	cases := []struct {
		name string
		typ  string
		enc  func(EncodingSettings) EncodingSettings
		want []string
	}{
		{
			name: "none writes no hardware flag",
			typ:  "none",
			want: []string{},
		},
		{
			name: "vaapi selects the configured device and hwaccel",
			typ:  "vaapi",
			enc: func(e EncodingSettings) EncodingSettings {
				e.VaapiDevice = vaapiDev
				return e
			},
			want: []string{"-vaapi_device", vaapiDev, "-hwaccel", "vaapi", "-noautorotate"},
		},
		{
			name: "qsv prefers the OS native VA-API decoder",
			typ:  "qsv",
			enc: func(e EncodingSettings) EncodingSettings {
				e.QsvDevice = qsvDev
				e.PreferSystemNativeHwDecoder = true
				return e
			},
			want: []string{
				"-init_hw_device", "vaapi=va:" + qsvDev + ",driver=iHD",
				"-init_hw_device", "qsv=qs@va",
				"-filter_hw_device", "qs",
				"-hwaccel", "vaapi",
				"-noautorotate",
			},
		},
		{
			name: "qsv uses the qsv decoder and its default device when unset",
			typ:  "qsv",
			enc: func(e EncodingSettings) EncodingSettings {
				e.QsvDevice = ""
				e.PreferSystemNativeHwDecoder = false
				return e
			},
			want: []string{
				"-init_hw_device", "vaapi=va:,vendor_id=0x8086,driver=iHD",
				"-init_hw_device", "qsv=qs@va",
				"-filter_hw_device", "qs",
				"-hwaccel", "qsv",
				"-noautorotate",
				"-c:v", "h264_qsv",
			},
		},
		{
			name: "nvenc uses enhanced NVDEC by default",
			typ:  "nvenc",
			enc: func(e EncodingSettings) EncodingSettings {
				e.EnableEnhancedNvdecDecoder = true
				return e
			},
			want: []string{
				"-init_hw_device", "cuda=cu:0",
				"-filter_hw_device", "cu",
				"-hwaccel", "cuda",
				"-noautorotate",
				"-hwaccel_flags", "+unsafe_output",
				"-threads", "1",
			},
		},
		{
			name: "nvenc uses the cuvid decoder when enhanced NVDEC is off",
			typ:  "nvenc",
			enc: func(e EncodingSettings) EncodingSettings {
				e.EnableEnhancedNvdecDecoder = false
				return e
			},
			want: []string{
				"-init_hw_device", "cuda=cu:0",
				"-filter_hw_device", "cu",
				"-hwaccel", "cuda",
				"-noautorotate",
				"-c:v", "h264_cuvid",
			},
		},
		{
			name: "amf selects the amf hwaccel",
			typ:  "amf",
			want: []string{"-hwaccel", "amf", "-noautorotate"},
		},
		{
			name: "rkmpp selects the rkmpp hwaccel",
			typ:  "rkmpp",
			want: []string{"-hwaccel", "rkmpp", "-noautorotate"},
		},
		{
			name: "videotoolbox selects the videotoolbox hwaccel",
			typ:  "videotoolbox",
			want: []string{"-hwaccel", "videotoolbox", "-noautorotate"},
		},
		{
			name: "v4l2m2m selects the h264 v4l2m2m decoder",
			typ:  "v4l2m2m",
			want: []string{"-c:v", "h264_v4l2m2m", "-noautorotate"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc := defaultHWEncoding()
			enc.HardwareAccelerationType = tc.typ
			if tc.enc != nil {
				enc = tc.enc(enc)
			}
			got := inputArgs(t, buildArgs(hwRequest(enc, "h264", "High", 8)))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("input args for %s:\n got: %#v\nwant: %#v", tc.typ, got, tc.want)
			}
		})
	}
}

func TestHardwareDecodeNoneWritesExactlyTheExistingArgs(t *testing.T) {
	base := Request{
		InputPath:    "/media/movie.mkv",
		VideoCodec:   "h264",
		AudioCodec:   "aac",
		Container:    "ts",
		AudioBitrate: 128_000,
	}
	withNone := base
	withNone.Encoding = defaultHWEncoding()
	withNone.Encoding.HardwareAccelerationType = "none"
	withNone.VideoSourceCodec = "h264"

	if got, want := buildArgs(withNone), buildArgs(base); !reflect.DeepEqual(got, want) {
		t.Fatalf("none changed the command line:\n got: %#v\nwant: %#v", got, want)
	}
	if hasHardwareDecode(buildArgs(withNone)) {
		t.Fatalf("none wrote a hardware decoding flag: %#v", buildArgs(withNone))
	}
}

func TestHardwareDecodeSelectorMatrix(t *testing.T) {
	type pair struct{ codec, typ string }
	supported := map[pair]bool{
		{"h264", "amf"}: true, {"h264", "nvenc"}: true, {"h264", "qsv"}: true,
		{"h264", "vaapi"}: true, {"h264", "rkmpp"}: true, {"h264", "videotoolbox"}: true,
		{"h264", "v4l2m2m"}: true,
		{"hevc", "amf"}:     true, {"hevc", "nvenc"}: true, {"hevc", "qsv"}: true,
		{"hevc", "vaapi"}: true, {"hevc", "rkmpp"}: true, {"hevc", "videotoolbox"}: true,
		{"mpeg2video", "amf"}: true, {"mpeg2video", "nvenc"}: true, {"mpeg2video", "qsv"}: true,
		{"mpeg2video", "vaapi"}: true, {"mpeg2video", "rkmpp"}: true,
		{"mpeg4", "nvenc"}: true, {"mpeg4", "rkmpp"}: true,
		{"vc1", "amf"}: true, {"vc1", "nvenc"}: true, {"vc1", "qsv"}: true, {"vc1", "vaapi"}: true,
		{"vp8", "nvenc"}: true, {"vp8", "qsv"}: true, {"vp8", "vaapi"}: true,
		{"vp8", "rkmpp"}: true, {"vp8", "videotoolbox"}: true,
		{"vp9", "amf"}: true, {"vp9", "nvenc"}: true, {"vp9", "qsv"}: true, {"vp9", "vaapi"}: true,
		{"vp9", "rkmpp"}: true, {"vp9", "videotoolbox"}: true,
		{"av1", "amf"}: true, {"av1", "nvenc"}: true, {"av1", "qsv"}: true, {"av1", "vaapi"}: true,
		{"av1", "rkmpp"}: true, {"av1", "videotoolbox"}: true,
	}
	codecs := []string{"h264", "hevc", "mpeg2video", "mpeg4", "vc1", "vp8", "vp9", "av1"}
	types := []string{"amf", "nvenc", "qsv", "vaapi", "rkmpp", "videotoolbox", "v4l2m2m"}
	for _, typ := range types {
		for _, codec := range codecs {
			enc := defaultHWEncoding()
			enc.HardwareAccelerationType = typ
			enc.HardwareDecodingCodecs = codecs
			// 8-bit main profile so only the codec/accelerator matrix decides
			profile := "Main"
			if codec == "hevc" {
				profile = "Main"
			}
			got := hasHardwareDecode(buildArgs(hwRequest(enc, codec, profile, 8)))
			want := supported[pair{codec, typ}]
			if got != want {
				t.Errorf("%s/%s hardware decode = %v, want %v", typ, codec, got, want)
			}
		}
	}
}

func TestHardwareDecodeCodecsListAndSourceGate(t *testing.T) {
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "vaapi"
	enc.HardwareDecodingCodecs = []string{"vc1"} // h264 not listed
	if hasHardwareDecode(buildArgs(hwRequest(enc, "h264", "High", 8))) {
		t.Fatal("h264 decoded in hardware although it is not in HardwareDecodingCodecs")
	}
	enc.HardwareDecodingCodecs = []string{" H264 "}
	if !hasHardwareDecode(buildArgs(hwRequest(enc, "h264", "High", 8))) {
		t.Fatal("HardwareDecodingCodecs match should ignore case and surrounding space")
	}
	// An unknown source codec stays in software.
	enc.HardwareDecodingCodecs = []string{"h264"}
	if hasHardwareDecode(buildArgs(hwRequest(enc, "", "", 0))) {
		t.Fatal("unknown source codec selected hardware decoding")
	}
	// A nil list means the shipped default ["h264","vc1"], not "no codecs".
	enc.HardwareDecodingCodecs = nil
	if !hasHardwareDecode(buildArgs(hwRequest(enc, "h264", "High", 8))) {
		t.Fatal("nil HardwareDecodingCodecs should use the default h264/vc1 list")
	}
	if hasHardwareDecode(buildArgs(hwRequest(enc, "hevc", "Main", 8))) {
		t.Fatal("hevc is not in the default HardwareDecodingCodecs list")
	}
	// Copying the picture does not decode it: no input decoder flag.
	req := hwRequest(enc, "h264", "High", 8)
	req.VideoCodec = "copy"
	if hasHardwareDecode(buildArgs(req)) {
		t.Fatal("a copied picture selected an input decoder")
	}
}

func TestHardwareDecode10BitGates(t *testing.T) {
	// 10-bit HEVC is limited to amf, nvenc, qsv, vaapi, rkmpp and gated by
	// EnableDecodingColorDepth10Hevc; 10-bit VP9 by
	// EnableDecodingColorDepth10Vp9. videotoolbox has no 10-bit path.
	cases := []struct {
		name    string
		typ     string
		codec   string
		profile string
		depth   int
		setGate func(*EncodingSettings)
		want    bool
	}{
		{"hevc10 vaapi default enabled", "vaapi", "hevc", "Main 10", 10, nil, true},
		{"hevc10 vaapi gate off", "vaapi", "hevc", "Main 10", 10, func(e *EncodingSettings) { e.EnableDecodingColorDepth10Hevc = false }, false},
		{"hevc10 videotoolbox unsupported", "videotoolbox", "hevc", "Main 10", 10, nil, false},
		{"hevc10 amf supported", "amf", "hevc", "Main 10", 10, nil, true},
		{"hevc10 rkmpp supported", "rkmpp", "hevc", "Main 10", 10, nil, true},
		{"vp9_10 vaapi default enabled", "vaapi", "vp9", "Profile 2", 10, nil, true},
		{"vp9_10 vaapi gate off", "vaapi", "vp9", "Profile 2", 10, func(e *EncodingSettings) { e.EnableDecodingColorDepth10Vp9 = false }, false},
		{"vp9_10 videotoolbox unsupported", "videotoolbox", "vp9", "Profile 2", 10, nil, false},
		{"hevc8 unaffected by 10-bit gate", "vaapi", "hevc", "Main", 8, func(e *EncodingSettings) { e.EnableDecodingColorDepth10Hevc = false }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc := defaultHWEncoding()
			enc.HardwareAccelerationType = tc.typ
			enc.HardwareDecodingCodecs = []string{"hevc", "vp9"}
			if tc.setGate != nil {
				tc.setGate(&enc)
			}
			got := hasHardwareDecode(buildArgs(hwRequest(enc, tc.codec, tc.profile, tc.depth)))
			if got != tc.want {
				t.Fatalf("%s: hardware decode = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestHardwareDecodeRextGates(t *testing.T) {
	rext := []struct {
		typ   string
		depth int
		g10   bool
		g12   bool
		want  bool
	}{
		{"vaapi", 10, false, true, false},
		{"vaapi", 10, true, false, true},
		{"qsv", 10, true, false, true},
		{"nvenc", 10, true, false, true},
		{"vaapi", 8, true, false, true},
		{"vaapi", 8, false, true, false},
		{"vaapi", 12, false, true, true},
		{"vaapi", 12, true, false, false},
		{"qsv", 12, false, true, true},
		{"nvenc", 12, false, true, true},
		{"amf", 10, true, true, false},
		{"videotoolbox", 10, true, true, false},
		{"rkmpp", 10, true, true, false},
		{"v4l2m2m", 10, true, true, false},
	}
	for _, tc := range rext {
		enc := defaultHWEncoding()
		enc.HardwareAccelerationType = tc.typ
		enc.HardwareDecodingCodecs = []string{"hevc"}
		enc.EnableDecodingColorDepth10Hevc = true
		enc.EnableDecodingColorDepth10HevcRext = tc.g10
		enc.EnableDecodingColorDepth12HevcRext = tc.g12
		got := hasHardwareDecode(buildArgs(hwRequest(enc, "hevc", "Rext", tc.depth)))
		if got != tc.want {
			t.Errorf("%s rext depth=%d g10=%v g12=%v: hardware=%v want %v", tc.typ, tc.depth, tc.g10, tc.g12, got, tc.want)
		}
	}
	// Rext is recognised whatever the profile's letter case.
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "vaapi"
	enc.HardwareDecodingCodecs = []string{"hevc"}
	enc.EnableDecodingColorDepth10HevcRext = true
	if !hasHardwareDecode(buildArgs(hwRequest(enc, "hevc", "rext", 10))) {
		t.Error("rext profile in lower case was not recognised")
	}
}

func TestHardwareDecodeHevc10ProfileWithoutBitDepth(t *testing.T) {
	// A Main 10 profile is 10-bit even when the stream metadata omitted the
	// sample depth; the gate still applies.
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "vaapi"
	enc.HardwareDecodingCodecs = []string{"hevc"}
	enc.EnableDecodingColorDepth10Hevc = false
	if hasHardwareDecode(buildArgs(hwRequest(enc, "hevc", "Main 10", 0))) {
		t.Fatal("Main 10 profile bypassed the 10-bit gate when BitDepth was unknown")
	}
}

// --- manager fallback tests -------------------------------------------------

// writeHWFFmpeg writes a POSIX shell script that answers the capability
// probes (-hwaccels/-decoders/-encoders) with the given lists and, for a real
// transcode invocation, records its arguments in argsLog, touches the last
// argument (the playlist path buildArgs ends with) and exits.
func writeHWFFmpeg(t *testing.T, dir, hwaccels, decoders, argsLog string) string {
	t.Helper()
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found on $PATH")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir fake ffmpeg dir: %v", err)
	}
	path := filepath.Join(dir, "ffmpeg-hw.sh")
	hwFile := filepath.Join(dir, "hwaccels.txt")
	decFile := filepath.Join(dir, "decoders.txt")
	if err := os.WriteFile(hwFile, []byte(hwaccels), 0o644); err != nil {
		t.Fatalf("write hwaccels: %v", err)
	}
	if err := os.WriteFile(decFile, []byte(decoders), 0o644); err != nil {
		t.Fatalf("write decoders: %v", err)
	}
	script := "#!" + shPath + "\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-hwaccels\" ]; then cat " + shellQuote(hwFile) + "; exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-decoders\" ]; then cat " + shellQuote(decFile) + "; exit 0; fi\n" +
		"if [ \"$1\" = \"-hide_banner\" ] && [ \"$2\" = \"-encoders\" ]; then exit 0; fi\n" +
		"{ printf 'ARGS\\n'; for a in \"$@\"; do printf '%s\\n' \"$a\"; done; printf 'END\\n'; } >> " + shellQuote(argsLog) + "\n" +
		"last=\"\"; for a in \"$@\"; do last=\"$a\"; done\n" +
		"touch \"$last\" 2>/dev/null || true\n" +
		"sleep 0.3\n" +
		"exit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg script: %v", err)
	}
	return path
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func readLoggedArgs(t *testing.T, path string) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
			if len(lines) >= 3 && lines[0] == "ARGS" {
				end := len(lines)
				for i := 1; i < len(lines); i++ {
					if lines[i] == "END" {
						end = i
						break
					}
				}
				if end > 1 {
					return lines[1:end]
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake ffmpeg was not invoked with args (log %s): %v", path, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func captureLog(t *testing.T) *strings.Builder {
	t.Helper()
	var buf strings.Builder
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

func TestManagerHardwareDecodeFallsBackToSoftwareWhenDeviceIsMissing(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	ffmpeg := writeHWFFmpeg(t, dir,
		"Hardware acceleration methods:\nvaapi\n",
		" V..... h264                 H.264 / AVC\n V..... hevc                 HEVC\n",
		argsLog)
	missing := filepath.Join(dir, "no-such-render-node")
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "vaapi"
	enc.HardwareDecodingCodecs = []string{"h264"}
	enc.VaapiDevice = missing
	req := Request{
		InputPath:           "/dev/null",
		VideoCodec:          "h264",
		AudioCodec:          "copy",
		Container:           "ts",
		VideoSourceCodec:    "h264",
		VideoSourceBitrate:  1_000_000,
		VideoSourceBitDepth: 8,
		Encoding:            enc,
	}

	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	if _, err := m.Start(context.Background(), "hw-missing-dev", req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hw-missing-dev")

	got := readLoggedArgs(t, argsLog)
	wantReq := req
	wantReq.Encoding.HardwareAccelerationType = "none"
	if want := buildArgs(wantReq); !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback command line differs from software:\n got: %#v\nwant: %#v", got, want)
	}
	logged := buf.String()
	if strings.Count(logged, "falling back to software") != 1 {
		t.Fatalf("fallback should be logged once per job, got %d in:\n%s", strings.Count(logged, "falling back to software"), logged)
	}
	if !strings.Contains(logged, missing) {
		t.Fatalf("fallback log does not name the missing device %q:\n%s", missing, logged)
	}
}

func TestManagerHardwareDecodeUsesHardwareWhenDeviceAndDecoderExist(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	ffmpeg := writeHWFFmpeg(t, dir,
		"Hardware acceleration methods:\nvaapi\n",
		" V..... h264                 H.264 / AVC\n",
		argsLog)
	dev := filepath.Join(dir, "renderD128")
	if err := os.WriteFile(dev, nil, 0o600); err != nil {
		t.Fatalf("write fake device: %v", err)
	}
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "vaapi"
	enc.HardwareDecodingCodecs = []string{"h264"}
	enc.VaapiDevice = dev
	req := Request{
		InputPath:        "/dev/null",
		VideoCodec:       "h264",
		AudioCodec:       "copy",
		Container:        "ts",
		VideoSourceCodec: "h264",
		Encoding:         enc,
	}

	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	if _, err := m.Start(context.Background(), "hw-available", req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hw-available")

	got := readLoggedArgs(t, argsLog)
	if !reflect.DeepEqual(inputArgs(t, got), []string{"-vaapi_device", dev, "-hwaccel", "vaapi", "-noautorotate"}) {
		t.Fatalf("hardware args not used: %#v", got)
	}
	if strings.Contains(buf.String(), "falling back") {
		t.Fatalf("unexpected fallback log:\n%s", buf.String())
	}
}

func TestManagerHardwareDecodeFallsBackWhenDecoderIsMissing(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	ffmpeg := writeHWFFmpeg(t, dir,
		"Hardware acceleration methods:\ncuda\n",
		" V..... h264                 H.264 / AVC\n",
		argsLog)
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "nvenc"
	enc.HardwareDecodingCodecs = []string{"h264"}
	enc.EnableEnhancedNvdecDecoder = false // asks for h264_cuvid, which is missing
	req := Request{
		InputPath:        "/dev/null",
		VideoCodec:       "h264",
		AudioCodec:       "copy",
		Container:        "ts",
		VideoSourceCodec: "h264",
		Encoding:         enc,
	}

	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	if _, err := m.Start(context.Background(), "hw-missing-dec", req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hw-missing-dec")

	got := readLoggedArgs(t, argsLog)
	wantReq := req
	wantReq.Encoding.HardwareAccelerationType = "none"
	if want := buildArgs(wantReq); !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback command line differs from software:\n got: %#v\nwant: %#v", got, want)
	}
	if !strings.Contains(buf.String(), "h264_cuvid") {
		t.Fatalf("fallback log does not name the missing decoder:\n%s", buf.String())
	}
}

func TestManagerHardwareDecodeFallsBackWhenHwaccelIsMissing(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	ffmpeg := writeHWFFmpeg(t, dir,
		"Hardware acceleration methods:\n",
		" V..... h264                 H.264 / AVC\n",
		argsLog)
	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = "videotoolbox"
	enc.HardwareDecodingCodecs = []string{"h264"}
	req := Request{
		InputPath:        "/dev/null",
		VideoCodec:       "h264",
		AudioCodec:       "copy",
		Container:        "ts",
		VideoSourceCodec: "h264",
		Encoding:         enc,
	}

	buf := captureLog(t)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	if _, err := m.Start(context.Background(), "hw-missing-accel", req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("hw-missing-accel")

	got := readLoggedArgs(t, argsLog)
	if hasHardwareDecode(got) {
		t.Fatalf("missing hwaccel still wrote hardware flags: %#v", got)
	}
	if !strings.Contains(buf.String(), "videotoolbox") {
		t.Fatalf("fallback log does not name the accelerator:\n%s", buf.String())
	}
}
