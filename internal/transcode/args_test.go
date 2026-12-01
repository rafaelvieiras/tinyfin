package transcode

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildArgs_Remux(t *testing.T) {
	req := Request{
		InputPath:  "/media/movie.mkv",
		VideoCodec: "copy",
		AudioCodec: "copy",
		Container:  "ts",
	}
	got := buildArgs(req)

	want := []string{
		"-i", "/media/movie.mkv",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-map", "0:v:0", "-map", "0:a:0",
		"-c:v", "copy",
		"-c:a", "copy",
		"-muxdelay", "5", "-muxpreload", "0", "-output_ts_offset", "0.000",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "mpegts",
		"-hls_flags", "independent_segments",
		"-start_number", "0",
		"-hls_segment_filename", "seg_%05d.ts",
		"main.m3u8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Remux args mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildArgs_RemuxFMP4(t *testing.T) {
	// A request that names fMP4 (playback.hls.R22) keeps the HLS muxer, which
	// writes the initialization segment every fragmented MP4 player needs; the
	// reference's own flags: the segment's moov is a discontinuity fragment and
	// the sidx box is left out.
	req := Request{
		InputPath:  "/media/movie.mkv",
		VideoCodec: "copy",
		AudioCodec: "copy",
		Container:  "mp4",
	}
	got := buildArgs(req)

	want := []string{
		"-i", "/media/movie.mkv",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-map", "0:v:0", "-map", "0:a:0",
		"-c:v", "copy",
		"-c:a", "copy",
		"-muxdelay", "5", "-muxpreload", "0", "-output_ts_offset", "0.000",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", "seg_init.mp4",
		"-hls_flags", "independent_segments",
		"-start_number", "0",
		"-hls_segment_filename", "seg_%05d.mp4",
		"-hls_segment_options", "movflags=+frag_discont+skip_sidx",
		"main.m3u8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fMP4 Remux args mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildArgs_FMP4KeepsTheHLSMuxerForACopiedPicture(t *testing.T) {
	// The key frame plan of a copied Matroska picture is cut by the segment
	// muxer, which cannot write an initialization segment: in fMP4 the HLS
	// muxer cuts on its grid instead, so no -f segment appears.
	req := Request{
		InputPath:  "/media/show.mkv",
		VideoCodec: "copy",
		AudioCodec: "copy",
		Container:  "mp4",
		Cuts:       []int64{200_000_000, 400_000_000},
	}
	got := strings.Join(buildArgs(req), " ")
	if strings.Contains(got, "-f segment") || strings.Contains(got, "-segment_times") {
		t.Fatalf("fMP4 used the segment muxer: %s", got)
	}
	if !strings.Contains(got, "-hls_segment_type fmp4") {
		t.Fatalf("fMP4 lacks the muxer switch: %s", got)
	}
}

func TestIsFMP4(t *testing.T) {
	for _, c := range []string{"mp4", "MP4", "Mp4"} {
		if !IsFMP4(c) {
			t.Fatalf("%q is fragmented MP4", c)
		}
	}
	for _, c := range []string{"ts", "fmp4", "webm", "mp4,ts", ""} {
		if IsFMP4(c) {
			t.Fatalf("%q is not the fMP4 container name (it is a plain extension)", c)
		}
	}
}

func TestBuildArgs_DirectStream_AudioOnlyEncode(t *testing.T) {
	// Video copy (client can decode source video), audio re-encoded
	// because the client can't decode the source audio codec — docs/07's
	// definition of Direct Stream. Only audio encode flags should appear;
	// no -preset/-b:v/-vf (those are video-encode-only).
	req := Request{
		InputPath:    "/media/movie.mkv",
		VideoCodec:   "copy",
		AudioCodec:   "aac",
		AudioBitrate: 192_000,
		Container:    "ts",
	}
	got := buildArgs(req)

	want := []string{
		"-i", "/media/movie.mkv",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-map", "0:v:0", "-map", "0:a:0",
		"-c:v", "copy",
		"-c:a", "aac",
		"-ac", "2",
		"-ab", "192000",
		"-muxdelay", "5", "-muxpreload", "0", "-output_ts_offset", "0.000",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "mpegts",
		"-hls_flags", "independent_segments",
		"-start_number", "0",
		"-hls_segment_filename", "seg_%05d.ts",
		"main.m3u8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Direct Stream args mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildArgs_FullTranscode(t *testing.T) {
	req := Request{
		InputPath:      "/media/movie.mkv",
		VideoCodec:     "h264",
		AudioCodec:     "aac",
		Container:      "ts",
		VideoBitrate:   4_000_000,
		AudioBitrate:   128_000,
		MaxHeight:      720,
		StartTimeTicks: 12_345_0000, // 12.345s
		SegmentSeconds: 4,
	}
	got := buildArgs(req)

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
		"-vf", `setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709,scale=trunc(oh*a/2)*2:min(max(iw/a\,ih)\,720),format=yuv420p`,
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
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Transcode args mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildArgs_NoSeekWhenStartTimeTicksZero(t *testing.T) {
	req := Request{InputPath: "in.mp4", VideoCodec: "copy", AudioCodec: "copy", Container: "ts"}
	got := buildArgs(req)
	if len(got) == 0 || got[0] == "-ss" {
		t.Fatalf("expected no -ss flag when StartTimeTicks is 0, got args: %#v", got)
	}
}

func TestBuildArgs_ContainerFallback(t *testing.T) {
	// Container is documented as always set by the caller; this only
	// exercises the defensive fallback so a hand-built Request in a test
	// (or a future caller bug) doesn't produce an extension-less segment
	// filename.
	req := Request{InputPath: "in.mp4", VideoCodec: "copy", AudioCodec: "copy"}
	got := buildArgs(req)

	found := false
	for i, a := range got {
		if a == "-hls_segment_filename" && i+1 < len(got) {
			found = true
			want := "seg_%05d.ts"
			if got[i+1] != want {
				t.Fatalf("segment filename = %q, want %q", got[i+1], want)
			}
		}
	}
	if !found {
		t.Fatalf("no -hls_segment_filename flag found in args: %#v", got)
	}
}

func TestBuildArgs_MaxHeightIgnoredOnVideoCopy(t *testing.T) {
	// A stream copy can't be filtered — MaxHeight set alongside
	// VideoCodec=="copy" (shouldn't happen from a correct caller, but
	// buildArgs must not emit an invalid -vf on a copy stream regardless)
	// must not produce a -vf flag.
	req := Request{
		InputPath:  "in.mp4",
		VideoCodec: "copy",
		AudioCodec: "copy",
		Container:  "ts",
		MaxHeight:  480,
	}
	got := buildArgs(req)
	for _, a := range got {
		if a == "-vf" {
			t.Fatalf("did not expect -vf flag when VideoCodec is copy, got args: %#v", got)
		}
	}
}

func TestBuildArgs_NonH264TargetSkipsPresetFlags(t *testing.T) {
	req := Request{
		InputPath:  "in.mp4",
		VideoCodec: "hevc",
		AudioCodec: "copy",
		Container:  "ts",
	}
	got := buildArgs(req)
	for _, a := range got {
		if a == "-x264opts" || a == "-profile:v" || a == "-level" {
			t.Fatalf("did not expect H.264-specific flags for hevc target, got args: %#v", got)
		}
	}
}

func TestBuildArgs_EmptyVideoAudioCodecTreatedAsCopy(t *testing.T) {
	req := Request{InputPath: "in.mp4", Container: "ts"}
	got := buildArgs(req)
	want := []string{
		"-i", "in.mp4",
		"-map_metadata", "-1", "-map_chapters", "-1",
		"-map", "0:v:0", "-map", "0:a:0",
		"-c:v", "copy",
		"-c:a", "copy",
		"-muxdelay", "5", "-muxpreload", "0", "-output_ts_offset", "0.000",
		"-f", "hls",
		"-hls_time", "6",
		"-hls_playlist_type", "event",
		"-hls_segment_type", "mpegts",
		"-hls_flags", "independent_segments",
		"-start_number", "0",
		"-hls_segment_filename", "seg_%05d.ts",
		"main.m3u8",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty-codec args mismatch:\n got: %#v\nwant: %#v", got, want)
	}
}

func TestBuildArgs_AudioStreamAndBurn(t *testing.T) {
	two := 2
	got := strings.Join(buildArgs(Request{
		InputPath: "in.mkv", VideoCodec: "h264", AudioCodec: "aac", Container: "ts",
		AudioStreamIndex: &two, MaxHeight: 480,
		Subtitle: &Subtitle{Path: "/m/it's (1).mkv", Embedded: true, Index: 1},
	}), " ")
	for _, want := range []string{
		"-map 0:v:0", "-map 0:2",
		`-vf setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709,scale=-2:480,format=yuv420p,subtitles=f=/m/it\\\'s (1).mkv:si=1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("args lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "0:a:0") {
		t.Errorf("default audio mapped as well:\n%s", got)
	}

	// copied video cannot be filtered: the burn is dropped, not half applied
	got = strings.Join(buildArgs(Request{InputPath: "in.mkv", VideoCodec: "copy", Subtitle: &Subtitle{Path: "s.srt"}}), " ")
	if strings.Contains(got, "subtitles=") {
		t.Errorf("burn-in on a copied picture:\n%s", got)
	}

	got = strings.Join(buildArgs(Request{
		InputPath: "in.mkv", VideoCodec: "h264", MaxHeight: 360,
		Subtitle: &Subtitle{Path: "in.mkv", Bitmap: true, StreamIndex: 3},
	}), " ")
	for _, want := range []string{"-filter_complex [0:3]null[sub];[0:v:0]setparams=", "scale=-2:360,format=yuv420p[main];[main][sub]overlay=", "[v] -map [v]"} {
		if !strings.Contains(got, want) {
			t.Errorf("bitmap args lack %q:\n%s", want, got)
		}
	}
}

func TestBuildArgs_BitmapGraph(t *testing.T) {
	base := Request{
		InputPath: "in.mkv", VideoCodec: "h264", Container: "ts",
		SourceWidth: 640, SourceHeight: 360,
		Subtitle: &Subtitle{Path: "in.mkv", Bitmap: true, StreamIndex: 2, Width: 640, Height: 360},
	}
	got := strings.Join(buildArgs(base), " ")
	for _, want := range []string{
		"-canvas_size 640x360 -i in.mkv",
		"[0:2]scale,scale=640:360:fast_bilinear[sub];[0:v:0]setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709,format=yuv420p[main];[main][sub]overlay=eof_action=pass:repeatlast=0[v]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("same-canvas args lack %q:\n%s", want, got)
		}
	}

	// another canvas shape: fitted to the height, cropped or padded to the size
	base.Subtitle = &Subtitle{Path: "in.mkv", Bitmap: true, StreamIndex: 2, Width: 320, Height: 240}
	got = strings.Join(buildArgs(base), " ")
	if want := `[0:2]scale,scale=-1:360:fast_bilinear,crop,pad=max(640\,iw):max(360\,ih):(ow-iw)/2:(oh-ih)/2:black@0,crop=640:360[sub]`; !strings.Contains(got, want) {
		t.Errorf("fitted args lack %q:\n%s", want, got)
	}

	// no canvas known: no -canvas_size
	base.Subtitle = &Subtitle{Path: "in.mkv", Bitmap: true, StreamIndex: 2}
	if got = strings.Join(buildArgs(base), " "); strings.Contains(got, "canvas_size") {
		t.Errorf("canvas_size without a canvas:\n%s", got)
	}

	// scaled output: the pictures follow the scaled size
	base.MaxWidth = 320
	base.Subtitle = &Subtitle{Path: "in.mkv", Bitmap: true, StreamIndex: 2, Width: 640, Height: 360}
	got = strings.Join(buildArgs(base), " ")
	if want := "scale,scale=320:180:fast_bilinear[sub]"; !strings.Contains(got, want) {
		t.Errorf("scaled args lack %q:\n%s", want, got)
	}

	// a sidecar is a second input with the canvas of its own
	base.MaxWidth = 0
	base.Subtitle = &Subtitle{Path: "s.idx", Bitmap: true, External: true, StreamIndex: 0, Width: 640, Height: 360}
	got = strings.Join(buildArgs(base), " ")
	if want := "-canvas_size 640x360 -i in.mkv -canvas_size 640x360 -i s.idx"; !strings.Contains(got, want) {
		t.Errorf("sidecar args lack %q:\n%s", want, got)
	}
	if want := "[1:0]scale,scale=640:360"; !strings.Contains(got, want) {
		t.Errorf("sidecar args lack %q:\n%s", want, got)
	}
}

func TestProgressiveArgs(t *testing.T) {
	args := strings.Join(ProgressiveArgs(Request{InputPath: "/m/a.mkv", VideoCodec: "copy", AudioCodec: "aac"}, "mp4"), " ")
	for _, want := range []string{"-i /m/a.mkv", "-c:v copy", "-c:a aac", "-movflags frag_keyframe+empty_moov+default_base_moof", "-f mp4 pipe:1"} {
		if !strings.Contains(args, want) {
			t.Errorf("%q missing in %s", want, args)
		}
	}
	if strings.Contains(args, "hls") {
		t.Errorf("hls muxer in progressive args: %s", args)
	}
}

func TestBuildArgs_CopiedPictureIsCutAtTheKeyFramePlan(t *testing.T) {
	req := Request{
		InputPath: "in.mkv", VideoCodec: "copy", AudioCodec: "copy", Container: "ts",
		StartTimeTicks: 500_230_000, StartNumber: 6,
		Cuts: []int64{70230000, 520230000, 624400000, 1004400000},
	}
	got := strings.Join(buildArgs(req), " ")
	if !strings.Contains(got, "-f segment -segment_times ") || !strings.Contains(got, "-segment_start_number 6") {
		t.Fatalf("expected the segment muxer numbered from 6, got: %s", got)
	}
	if !strings.Contains(got, "-segment_times 52.018,62.435,100.435 ") {
		t.Fatalf("cuts at or before the start must be left out and the rest cut just before their own time, got: %s", got)
	}
	if !strings.Contains(got, "-ss 50.023 ") || !strings.Contains(got, "-output_ts_offset 50.023") {
		t.Fatalf("seek and timestamp offset expected, got: %s", got)
	}
	// an encoded picture is cut by the HLS muxer on its grid, numbered from the start number
	req.VideoCodec = "h264"
	got = strings.Join(buildArgs(req), " ")
	if strings.Contains(got, "-f segment") || !strings.Contains(got, "-f hls") || !strings.Contains(got, "-start_number 6") {
		t.Fatalf("an encoded picture uses the hls muxer, got: %s", got)
	}
}

func TestBuildArgs_SeekRoundsUpToTheMillisecond(t *testing.T) {
	got := strings.Join(buildArgs(Request{InputPath: "in.mkv", VideoCodec: "copy", AudioCodec: "copy", StartTimeTicks: 300_234_500}), " ")
	if !strings.HasPrefix(got, "-ss 30.024 ") {
		t.Fatalf("a seek must not land before the key frame, got: %s", got)
	}
}

func TestSegmentCuts(t *testing.T) {
	// key frames of a file whose picture was cut at 0, 7, 13, 23.4, 31, 41.4, 50, 52, 62.4: the i-th
	// segment closes at the first key frame at or after (i+1)*6 s that follows the last cut
	kf := []float64{0.023, 7.023, 13.023, 23.44, 31.023, 41.44, 50.023, 52.023, 62.44}
	want := []int64{70230000, 130230000, 234400000, 310230000, 414400000, 500230000, 520230000, 624400000}
	got := SegmentCuts(kf, 6)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cuts: got %v want %v", got, want)
	}
	// a burst of key frames after a long gap: those before the next grid line are skipped
	got = SegmentCuts([]float64{0, 10.44, 20.023, 21.023, 22.023, 23.023, 33.44}, 6)
	want = []int64{104400000, 200230000, 210230000, 334400000}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cuts: got %v want %v", got, want)
	}
}

func TestScaleFilterForms(t *testing.T) {
	for _, c := range []struct {
		name string
		req  Request
		want string
	}{
		{"width", Request{MaxWidth: 320}, `scale=trunc(min(max(iw\,ih*a)\,320)/2)*2:trunc(ow/a/2)*2`},
		{"height", Request{MaxHeight: 100}, `scale=trunc(oh*a/2)*2:min(max(iw/a\,ih)\,100)`},
		{"both", Request{MaxWidth: 300, MaxHeight: 150}, `scale=trunc(min(max(iw\,ih*a)\,min(300\,150*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(300/a\,150))/2)*2`},
		{"source", Request{SourceWidth: 640, SourceHeight: 360}, `scale=trunc(min(max(iw\,ih*a)\,min(640\,360*a))/2)*2:trunc(min(max(iw/a\,ih)\,min(640/a\,360))/2)*2`},
		{"unknown", Request{}, ``},
	} {
		if got := scaleFilter(c.req); got != c.want {
			t.Errorf("%s: scaleFilter = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestVideoEncodeArgsRateCapAndProfile(t *testing.T) {
	got := videoEncodeArgs(Request{VideoCodec: "h264", VideoBitrate: 4_000_000, VideoSourceBitrate: 56966, H264Profile: "main", H264Level: "41"})
	joined := strings.Join(got, " ")
	for _, w := range []string{"-c:v libx264", "-crf 23", "-maxrate 569660 -bufsize 1139320", "-profile:v main -level 41"} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing %q in %s", w, joined)
		}
	}
	none := strings.Join(videoEncodeArgs(Request{VideoCodec: "h264"}), " ")
	if !strings.Contains(none, "-maxrate 0 -bufsize 0") || strings.Contains(none, "-profile:v") || strings.Contains(none, "-level") {
		t.Errorf("unpinned encode = %s", none)
	}
}

func TestAudioDropWithCopiedSound(t *testing.T) {
	got := strings.Join(buildArgs(Request{InputPath: "in.mp4", VideoCodec: "h264", AudioCodec: "copy", Container: "ts", StartTimeTicks: 150_000_000, AudioDropTicks: 30_000_000}), " ")
	if !strings.Contains(got, `-bsf:a noise=drop='lt(pts*tb\,3.000)'`) || !strings.Contains(got, "-ss 15.000") {
		t.Errorf("args = %s", got)
	}
}

func TestCapVideoBitrateLadder(t *testing.T) {
	// source rate -> rate the reference holds an h264 picture to (measured)
	for _, c := range []struct {
		src       int
		codec     string
		requested int
		want      int
	}{
		{39732, "h264", 50000000, 397320},
		{81341, "h264", 50000000, 813408},
		{148676, "h264", 50000000, 1486760},
		{295432, "h264", 50000000, 2215740},
		{494932, "h264", 50000000, 3093325},
		{785910, "h264", 50000000, 4911938},
		{986696, "h264", 50000000, 4933480},
		{1491216, "h264", 50000000, 3728040},
		{2130706, "h264", 50000000, 4261412},
		{3045757, "h264", 50000000, 3045757},
		{298865, "hevc", 50000000, 2241486},
		{30962, "hevc", 500000, 309620},
		{122994, "h264", 500000, 500000},
		{122994, "h264", 0, 0},
		{0, "h264", 800000, 800000},
	} {
		if got := CapVideoBitrate(c.requested, c.src, c.codec, "h264", 8); got != c.want {
			t.Errorf("CapVideoBitrate(%d, %d, %s) = %d, want %d", c.requested, c.src, c.codec, got, c.want)
		}
	}
}

func TestCapVideoBitrateBitDepth(t *testing.T) {
	// 10-bit sources: source rate -> rate the reference holds an h264 picture
	// to (measured; the factor steps at 4, 8 and 12 Mb/s)
	for _, c := range []struct {
		src   int
		codec string
		want  int
	}{
		{43224, "h264", 648360},
		{155968, "h264", 1754640},
		{318824, "h264", 2988975},
		{804936, "h264", 3018510},
		{979306, "h264", 3672398},
		{1497324, "h264", 5614965},
		{2525014, "h264", 7575042},
		{3146858, "h264", 4720287},
		{3980845, "h264", 5971268},
		{4000309, "h264", 4800371},
		{4122108, "h264", 4946530},
		{6531732, "h264", 7838078},
		{7969504, "h264", 9563405},
		{8013330, "h264", 8814663},
		{8728598, "h264", 9601458},
		{11913616, "h264", 13104978},
		{12006024, "h264", 12606325},
		{13213392, "h264", 13874062},
		{805306, "hevc", 5033163},
		{4060376, "hevc", 8120752},
		{12406502, "hevc", 21711378},
	} {
		if got := CapVideoBitrate(50000000, c.src, c.codec, "h264", 10); got != c.want {
			t.Errorf("CapVideoBitrate(50M, %d, %s, 10 bits) = %d, want %d", c.src, c.codec, got, c.want)
		}
	}
	// a more efficient target does not lower the figure
	if got := CapVideoBitrate(50000000, 3048364, "h264", "hevc", 8); got != 3048364 {
		t.Errorf("h264 to hevc above the ladder = %d, want 3048364", got)
	}
	if got := CapVideoBitrate(50000000, 1530000, "h264", "hevc", 8); got != 3825000 {
		t.Errorf("h264 to hevc in the ladder = %d, want 3825000", got)
	}
	// 8 bits and an unknown depth keep the plain ladder
	if a, b := CapVideoBitrate(50000000, 804936, "h264", "h264", 8), CapVideoBitrate(50000000, 804936, "h264", "h264", 0); a != b || a != 4024680 {
		t.Errorf("plain ladder = %d / %d, want 4024680", a, b)
	}
}

func TestBufSizeStaysInInt32(t *testing.T) {
	if got := bufSize(2147419647); got != 2147483647 {
		t.Errorf("bufSize(2147419647) = %d", got)
	}
	if got := bufSize(500000); got != 1000000 {
		t.Errorf("bufSize(500000) = %d", got)
	}
}
