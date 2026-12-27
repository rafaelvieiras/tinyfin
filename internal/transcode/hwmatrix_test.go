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

// The hardware path matrix is the device-gated proof for hardware decoding,
// hardware encoding and tone mapping (issues #83-#86).  It never runs by
// accident on a CPU-only host: every hardware case is behind
// TINYFIN_HWACCEL_TEST, which names the accelerator(s) the host has.  CI
// leaves it unset, so only the pure argument tests and the software smoke
// test run there.
const hwMatrixEnv = "TINYFIN_HWACCEL_TEST"

var hwMatrixAccelerators = []string{
	"amf", "qsv", "nvenc", "vaapi", "rkmpp", "videotoolbox", "v4l2m2m",
}

type hwMatrixPath string

const (
	hwMatrixDecode  hwMatrixPath = "decode-only"
	hwMatrixEncode  hwMatrixPath = "encode-only"
	hwMatrixBoth    hwMatrixPath = "both"
	hwMatrixToneMap hwMatrixPath = "tone-mapping"
)

// hwMatrixCodecs are the source pictures the matrix exercises.  Each entry
// names the ffmpeg encoder the test uses to synthesize its input, so a build
// without an encoder skips the row instead of failing.
type hwMatrixCodec struct {
	codec       string
	profile     string
	depth       int
	encoder     string
	encoderArgs []string
}

var hwMatrixCodecs = []hwMatrixCodec{
	{"h264", "High", 8, "libx264", []string{"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p"}},
	{"hevc", "Main", 8, "libx265", []string{"-c:v", "libx265", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-x265-params", "log-level=error"}},
	{"mpeg1video", "Main", 8, "mpeg1video", []string{"-c:v", "mpeg1video", "-pix_fmt", "yuv420p"}},
	{"mpeg2video", "Main", 8, "mpeg2video", []string{"-c:v", "mpeg2video", "-pix_fmt", "yuv420p"}},
	{"mpeg4", "Simple Profile", 8, "mpeg4", []string{"-c:v", "mpeg4", "-pix_fmt", "yuv420p"}},
	// ffmpeg has no VC-1 encoder; the row exists so the matrix documents the
	// unsupported test source and skips with a clear reason.
	{"vc1", "Advanced", 8, "", nil},
	{"vp8", "", 8, "libvpx", []string{"-c:v", "libvpx", "-deadline", "realtime", "-cpu-used", "8", "-pix_fmt", "yuv420p"}},
	{"vp9", "Profile 0", 8, "libvpx-vp9", []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8", "-pix_fmt", "yuv420p"}},
	{"av1", "Main", 8, "libsvtav1", []string{"-c:v", "libsvtav1", "-preset", "10", "-pix_fmt", "yuv420p"}},
}

func hwMatrixSelection(t *testing.T) map[string]bool {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(hwMatrixEnv))
	if raw == "" {
		t.Skipf("hardware path matrix skipped: set %s to one of %s (or all) on a host with the accelerator", hwMatrixEnv, strings.Join(hwMatrixAccelerators, ", "))
	}
	known := make(map[string]bool, len(hwMatrixAccelerators))
	for _, typ := range hwMatrixAccelerators {
		known[typ] = true
	}
	selected := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if name == "all" {
			for _, typ := range hwMatrixAccelerators {
				selected[typ] = true
			}
			return selected
		}
		if !known[name] {
			t.Fatalf("%s names unknown accelerator %q (valid: %s or all)", hwMatrixEnv, part, strings.Join(hwMatrixAccelerators, ", "))
		}
		selected[name] = true
	}
	if len(selected) == 0 {
		t.Skipf("hardware path matrix skipped: %s has no accelerator name", hwMatrixEnv)
	}
	return selected
}

func hwMatrixFFmpeg(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"jellyfin-ffmpeg", "ffmpeg"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	t.Skip("hardware path matrix skipped: no jellyfin-ffmpeg or ffmpeg on PATH")
	return ""
}

func hwMatrixEncoders(t *testing.T, ffmpeg string) map[string]bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders").CombinedOutput()
	if err != nil {
		t.Skipf("hardware path matrix skipped: cannot list %s encoders: %v", ffmpeg, err)
	}
	encoders := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && strings.HasPrefix(fields[0], "V") {
			encoders[fields[1]] = true
		}
	}
	return encoders
}

// TestHardwarePathNoneGoldenArguments is the first-class software case: the
// default `none` accelerator must write exactly the command line this server
// wrote before hardware settings existed, whatever the other hardware fields
// say.
func TestHardwarePathNoneGoldenArguments(t *testing.T) {
	req := Request{
		InputPath:      "/media/movie.mkv",
		VideoCodec:     "h264",
		AudioCodec:     "aac",
		Container:      "ts",
		VideoBitrate:   4_000_000,
		AudioBitrate:   128_000,
		MaxHeight:      720,
		StartTimeTicks: 12_345_0000,
		SegmentSeconds: 4,
		Encoding: EncodingSettings{
			HardwareAccelerationType:           "none",
			HardwareDecodingCodecs:             []string{"hevc"},
			EnableDecodingColorDepth10Hevc:     true,
			EnableDecodingColorDepth10Vp9:      true,
			EnableDecodingColorDepth10HevcRext: true,
			EnableDecodingColorDepth12HevcRext: true,
			EnableEnhancedNvdecDecoder:         false,
			PreferSystemNativeHwDecoder:        false,
			VaapiDevice:                        "/dev/dri/renderD999",
			QsvDevice:                          "/dev/dri/renderD998",
			EnableHardwareEncoding:             true,
			EnableIntelLowPowerH264HwEncoder:   true,
			EnableIntelLowPowerHevcHwEncoder:   true,
		},
	}
	want := []string{
		"-ss", "12.345",
		"-i", "/media/movie.mkv",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-map", "0:v:0", "-map", "0:a:0",
		"-c:v", "libx264",
		"-preset", "veryfast", "-crf", "23",
		"-maxrate", "4000000",
		"-bufsize", "8000000",
		"-x264opts", "subme=0:me_range=16:rc_lookahead=10:me=hex:open_gop=0",
		"-vf", "setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709,scale=trunc(oh*a/2)*2:min(max(iw/a\\,ih)\\,720),format=yuv420p",
		"-c:a", "aac",
		"-ac", "2",
		"-ab", "128000",
		"-force_key_frames", "expr:gte(t,n_forced*4)", "-sc_threshold", "0",
		"-muxdelay", "5", "-muxpreload", "0", "-output_ts_offset", "12.345",
		"-f", "hls",
		"-hls_time", "4",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "mpegts",
		"-hls_flags", "independent_segments",
		"-start_number", "0",
		"-hls_segment_filename", "seg_%05d.ts",
		"main.m3u8",
	}
	got := buildArgs(req)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("none command line changed:\n got: %#v\nwant: %#v", got, want)
	}
	if hasHardwareDecode(got) {
		t.Fatalf("none wrote a hardware flag: %#v", got)
	}
}

// TestHardwarePathMatrix runs the device-gated matrix over accelerator x
// source codec x path.  Set TINYFIN_HWACCEL_TEST=nvenc (or vaapi,qsv,all) on
// a host that has the accelerator.  Every case asserts that the job starts,
// writes segments and that its ffmpeg.log names the expected hardware
// component; a silent fallback to software therefore fails the test.
func TestHardwarePathMatrix(t *testing.T) {
	selected := hwMatrixSelection(t)
	ffmpeg := hwMatrixFFmpeg(t)
	encoders := hwMatrixEncoders(t, ffmpeg)

	for _, typ := range hwMatrixAccelerators {
		if !selected[typ] {
			continue
		}
		for _, codec := range hwMatrixCodecs {
			for _, path := range []hwMatrixPath{hwMatrixDecode, hwMatrixEncode, hwMatrixBoth, hwMatrixToneMap} {
				typ, codec, path := typ, codec, path
				t.Run(typ+"/"+codec.codec+"/"+string(path), func(t *testing.T) {
					runHardwarePathCase(t, ffmpeg, encoders, typ, codec, path)
				})
			}
		}
	}
}

func runHardwarePathCase(t *testing.T, ffmpeg string, encoders map[string]bool, typ string, codec hwMatrixCodec, path hwMatrixPath) {
	wantDecode := path == hwMatrixDecode || path == hwMatrixBoth
	wantEncode := path == hwMatrixEncode || path == hwMatrixBoth
	if path == hwMatrixToneMap {
		t.Skip("hardware tone mapping path is issue #85; this row is filled in with that change")
	}
	if wantDecode && !hardwareAcceleratorSupportsCodec(typ, codec.codec) {
		t.Skipf("%s does not decode %s in the accelerator codec matrix", typ, codec.codec)
	}
	if codec.encoder == "" {
		t.Skipf("no %s test source encoder is available", codec.codec)
	}
	if !encoders[codec.encoder] {
		t.Skipf("ffmpeg has no %s encoder to generate the %s test source", codec.encoder, codec.codec)
	}

	enc := defaultHWEncoding()
	enc.HardwareAccelerationType = typ
	enc.HardwareDecodingCodecs = []string{codec.codec}
	if wantEncode && !wantDecode {
		enc.HardwareDecodingCodecs = []string{}
	}
	enc.EnableHardwareEncoding = wantEncode

	// Encode rows target the source codec when it is one of the codecs a
	// hardware encoder can produce, so HEVC and AV1 exercise hevc_* and
	// av1_* respectively; the remaining sources prove that a hardware
	// encoder takes over an ordinary H.264 transcode.
	targetCodec := "h264"
	if wantEncode && (codec.codec == "h264" || codec.codec == "hevc" || codec.codec == "av1") {
		targetCodec = codec.codec
	}

	work := t.TempDir()
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: work, IdleKillAfter: -1})
	req := Request{
		VideoCodec:           targetCodec,
		AudioCodec:           "copy",
		Container:            "ts",
		SegmentSeconds:       1,
		VideoSourceCodec:     codec.codec,
		VideoSourceProfile:   codec.profile,
		VideoSourceBitDepth:  codec.depth,
		VideoSourceFrameRate: 25,
		Encoding:             enc,
	}
	encodePlan, hasEncode := hardwareEncodeSelection(req)
	if wantEncode {
		if !hasEncode {
			t.Skipf("%s has no hardware encoder for %s", typ, targetCodec)
		}
		if !encoders[encodePlan.encoder] {
			t.Skipf("ffmpeg has no %s encoder on this host", encodePlan.encoder)
		}
		if reason, selected := m.hardwareEncoderUnavailable(req); selected && reason != "" {
			t.Skipf("%s hardware encoding unavailable on this host: %s", typ, reason)
		}
	}
	if wantDecode {
		if reason, selected := m.hardwareUnavailable(req); selected && reason != "" {
			t.Skipf("%s hardware decoding unavailable on this host: %s", typ, reason)
		}
	}

	input := filepath.Join(t.TempDir(), "source.mkv")
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=duration=1.2:size=128x96:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1.2",
	}
	args = append(args, codec.encoderArgs...)
	args = append(args, "-c:a", "aac", "-b:a", "64k", "-shortest", "-f", "matroska", input)
	if out, err := exec.Command(ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("generate %s test source: %v\n%s", codec.codec, err, out)
	}
	req.InputPath = input

	session := "hwmatrix-" + string(path) + "-" + typ + "-" + codec.codec
	job, err := m.Start(context.Background(), session, req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { m.Stop(session) })

	deadline := time.Now().Add(60 * time.Second)
	for {
		if job.Done() {
			if err := job.Err(); err != nil {
				if reason := hwMatrixUnsupportedGPU(readJobLog(job)); reason != "" {
					t.Skipf("%s on this GPU: %s\n%s", typ, reason, readJobLog(job))
				}
				t.Fatalf("ffmpeg job failed: %v\n%s", err, readJobLog(job))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ffmpeg job did not finish within 60s\n%s", readJobLog(job))
		}
		time.Sleep(50 * time.Millisecond)
	}

	playlist, err := os.ReadFile(job.PlaylistPath())
	if err != nil || len(playlist) == 0 {
		t.Fatalf("no playlist produced: %v\n%s", err, readJobLog(job))
	}
	segments, err := filepath.Glob(filepath.Join(job.Dir(), "seg_*.ts"))
	if err != nil || len(segments) == 0 {
		t.Fatalf("no segments produced: %v\n%s", err, readJobLog(job))
	}
	for _, seg := range segments {
		if info, err := os.Stat(seg); err != nil || info.Size() == 0 {
			t.Fatalf("segment %s is empty: %v\n%s", seg, err, readJobLog(job))
		}
	}

	logText := strings.ToLower(readJobLog(job))
	// The manager falls back to software when the selected hardware encoder
	// cannot open on this GPU (for example AV1 on a Pascal card).  A fallback
	// caused by a GPU capability is a skipped row, not a passing hardware
	// proof; any other fallback is a real failure.
	if strings.Contains(logText, "fallback command:") {
		if reason := hwMatrixUnsupportedGPU(readJobLog(job)); reason != "" {
			t.Skipf("%s on this GPU fell back to software: %s\n%s", typ, reason, readJobLog(job))
		}
		t.Fatalf("hardware encoding fell back to software on this host\n%s", readJobLog(job))
	}
	if wantDecode {
		want := strings.ToLower(hwMatrixDecodeToken(typ, codec.codec, enc))
		if !strings.Contains(logText, want) {
			t.Fatalf("ffmpeg.log does not name expected hardware decoder component %q (silent software fallback?)\n%s", want, readJobLog(job))
		}
		if strings.Contains(logText, "auto hwaccel disabled") {
			t.Fatalf("ffmpeg disabled the selected hwaccel instead of decoding in hardware\n%s", readJobLog(job))
		}
	}
	if wantEncode {
		want := strings.ToLower(encodePlan.encoder)
		if !strings.Contains(logText, want) {
			t.Fatalf("ffmpeg.log does not name expected hardware encoder %q (silent software fallback?)\n%s", want, readJobLog(job))
		}
	}
}

// hwMatrixUnsupportedGPU recognizes ffmpeg's messages for a hardware block
// this GPU/driver does not implement (for example AV1 NVDEC/NVENC on Pascal).
// Other failures must fail the matrix instead of being skipped.
func hwMatrixUnsupportedGPU(logText string) string {
	lower := strings.ToLower(logText)
	for _, signature := range []string{
		"provided device doesn't support required nvenc features",
		"hardware is lacking required capabilities",
		"platform doesn't support hardware accelerated",
		"codec av1_cuvid is not supported",
	} {
		if strings.Contains(lower, signature) {
			return signature
		}
	}
	return ""
}

func TestJobLogStartsWithCommandLine(t *testing.T) {
	dir := t.TempDir()
	argsLog := filepath.Join(dir, "args.log")
	ffmpeg := writeHWFFmpeg(t, dir,
		"Hardware acceleration methods:\n",
		" V..... h264                 H.264 / AVC\n",
		argsLog)
	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir()})
	job, err := m.Start(context.Background(), "command-line-log", Request{
		InputPath:  "/dev/null",
		VideoCodec: "copy",
		AudioCodec: "copy",
		Container:  "ts",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop("command-line-log")

	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(job.Dir(), "ffmpeg.log"))
		if err == nil && strings.Contains(string(data), "command: ") {
			if !strings.Contains(string(data), "-f hls") || !strings.Contains(string(data), "main.m3u8") {
				t.Fatalf("job log command line is incomplete:\n%s", data)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job log did not record the command line: %v\n%s", err, data)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// hwMatrixDecodeToken is the hardware component the ffmpeg command line and
// log must name for the decoder selected by the production plan.
func hwMatrixDecodeToken(typ, codec string, enc EncodingSettings) string {
	switch typ {
	case "nvenc":
		if enc.EnableEnhancedNvdecDecoder {
			return "cuda"
		}
		return codec + "_cuvid"
	case "qsv":
		if enc.PreferSystemNativeHwDecoder {
			return "qsv"
		}
		return codec + "_qsv"
	case "v4l2m2m":
		return codec + "_v4l2m2m"
	}
	return typ
}

func readJobLog(job *Job) string {
	data, err := os.ReadFile(filepath.Join(job.Dir(), "ffmpeg.log"))
	if err != nil {
		return "(no ffmpeg.log: " + err.Error() + ")"
	}
	return string(data)
}
