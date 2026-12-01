package transcode

import (
	"strings"
	"testing"
)

// The encoding settings of the Transcoding page (issue #75) and the flags each
// one writes. Every expectation below is measured on the reference server
// (jellyfin/jellyfin 12.2): the flag, its position and its value come from the
// command line it logs for the same settings.

// argPair is args joined for substring assertions: ffmpeg flags are written as
// "-flag value", so a joined line is what reads naturally in a test failure.
func argPair(t *testing.T, args []string) string {
	t.Helper()
	return strings.Join(args, " ")
}

func float64p(v float64) *float64 { return &v }

func TestEncodingSettingsDefaultsAreTheCommandLineOfBefore(t *testing.T) {
	// A deployment that never opened the page: the settings the transcoder
	// takes are the zero value and the request carries no plan of its own, so
	// the command line must be the one this server wrote before the settings
	// were honoured at all.
	req := Request{
		InputPath:    "/media/movie.mkv",
		VideoCodec:   "h264",
		AudioCodec:   "aac",
		Container:    "ts",
		AudioBoost:   true,
		AudioBitrate: 192_000,
	}
	got := argPair(t, buildArgs(req))

	for _, want := range []string{
		"-c:v libx264",
		"-preset veryfast",
		"-crf 23",
		"-c:a aac",
		"-ac 2",
		"-ab 192000",
		"-af volume=2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("default command line misses %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"-threads", "-max_muxing_queue_size", "-vbr:a", "pan=", "yadif", "bwdif"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("default command line should carry no %q:\n%s", unwanted, got)
		}
	}
}

func TestEncodingSettingsVideo(t *testing.T) {
	req := Request{
		InputPath:    "/media/movie.mkv",
		VideoCodec:   "h264",
		AudioCodec:   "aac",
		Container:    "ts",
		VideoBitrate: 4_000_000,
		Encoding: EncodingSettings{
			H264Crf:            18,
			Preset:             "medium",
			Threads:            4,
			MaxMuxingQueueSize: 512,
		},
	}
	got := argPair(t, buildArgs(req))

	for _, want := range []string{
		"-preset medium",
		"-crf 18",
		// the reference writes -threads right after the metadata and chapter
		// maps and before the stream maps
		"-map_chapters -1 -threads 4 -map 0:v:0",
		// and the queue size after the codecs, before the muxer
		"-max_muxing_queue_size 512 -f hls",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("command line misses %q:\n%s", want, got)
		}
	}
}

func TestEncodingSettingsHevcCrfAndPreset(t *testing.T) {
	req := Request{
		InputPath:  "/media/movie.mkv",
		VideoCodec: "hevc",
		AudioCodec: "copy",
		Container:  "ts",
		Encoding:   EncodingSettings{H265Crf: 20, Preset: "veryslow"},
	}
	got := argPair(t, buildArgs(req))

	for _, want := range []string{"-c:v libx265", "-tag:v hvc1", "-preset veryslow", "-crf 20"} {
		if !strings.Contains(got, want) {
			t.Errorf("HEVC command line misses %q:\n%s", want, got)
		}
	}
}

func TestEncodingSettingsDeinterlace(t *testing.T) {
	base := Request{
		InputPath:  "/media/interlaced.mkv",
		VideoCodec: "h264",
		AudioCodec: "copy",
		Container:  "ts",
		MaxHeight:  720,
	}
	tests := []struct {
		name string
		req  Request
		want string
	}{
		{
			name: "a progressive source is not filtered",
			req:  base,
			want: "bt709,scale=",
		},
		{
			name: "yadif at the source frame rate by default",
			req:  withInterlaced(base, EncodingSettings{}),
			want: "bt709,yadif=0:-1:0,scale=",
		},
		{
			name: "the doubled rate is the filter's first argument",
			req:  withInterlaced(base, EncodingSettings{DeinterlaceMethod: "yadif", DeinterlaceDoubleRate: true}),
			want: "bt709,yadif=1:-1:0,scale=",
		},
		{
			name: "the method comes from the configuration",
			req:  withInterlaced(base, EncodingSettings{DeinterlaceMethod: "bwdif"}),
			want: "bt709,bwdif=0:-1:0,scale=",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := argPair(t, buildArgs(tc.req))
			if !strings.Contains(got, tc.want) {
				t.Fatalf("filter chain misses %q:\n%s", tc.want, got)
			}
		})
	}
}

func withInterlaced(req Request, enc EncodingSettings) Request {
	req.Interlaced = true
	req.Encoding = enc
	return req
}

func TestEncodingSettingsDeinterlacleBeforeABurnIn(t *testing.T) {
	// A burn-in goes through its own chain (the renderer lays the text out on
	// the picture the viewer gets), so the deinterlacing has to be in it too.
	req := Request{
		InputPath:  "/media/interlaced.mkv",
		VideoCodec: "h264",
		AudioCodec: "copy",
		Container:  "ts",
		Interlaced: true,
		Subtitle:   &Subtitle{Path: "/media/interlaced.srt"},
	}
	got := argPair(t, buildArgs(req))
	if !strings.Contains(got, "yadif=0:-1:0") {
		t.Fatalf("burn-in filter chain misses the deinterlacer:\n%s", got)
	}
}

func TestEncodingSettingsAudio(t *testing.T) {
	base := Request{
		InputPath:     "/media/surround.mkv",
		VideoCodec:    "h264",
		AudioCodec:    "aac",
		Container:     "ts",
		AudioChannels: 2,
		AudioBitrate:  256_000,
		AudioBoost:    true,
	}
	tests := []struct {
		name     string
		req      Request
		want     []string
		unwanted []string
	}{
		{
			name:     "a plain stereo downmix is -ac with the configured gain",
			req:      withEncoding(base, EncodingSettings{DownMixBoost: float64p(1.5), DownMixAlgorithm: "None"}),
			want:     []string{"-ac 2", "-ab 256000", "-af volume=1.5"},
			unwanted: []string{"pan=", "-vbr:a"},
		},
		{
			name: "a named matrix replaces -ac",
			req:  withEncoding(base, EncodingSettings{DownMixBoost: float64p(2), DownMixAlgorithm: "Dave750"}),
			want: []string{
				"-af pan=stereo|c0=0.5*c2+0.707*c0+0.707*c4+0.5*c3|c1=0.5*c2+0.707*c1+0.707*c5+0.5*c3,volume=2",
			},
			unwanted: []string{"-ac 2"},
		},
		{
			name: "dark dialogue gets its own matrix",
			req:  withEncoding(base, EncodingSettings{DownMixAlgorithm: "NightmodeDialogue"}),
			want: []string{"-af pan=stereo|c0=c2+0.30*c0+0.30*c4|c1=c2+0.30*c1+0.30*c5,volume=2"},
		},
		{
			name: "the RFC 7845 matrix",
			req:  withEncoding(base, EncodingSettings{DownMixAlgorithm: "Rfc7845"}),
			want: []string{"c0=0.374107*c2+0.529067*c0+0.458186*c4+0.264534*c5+0.374107*c3"},
		},
		{
			name: "a quality mode replaces the bit rate, for the encoder that has one",
			req: func() Request {
				r := withEncoding(base, EncodingSettings{AudioVBR: true})
				r.AudioEncoder = "libfdk_aac"
				return r
			}(),
			want: []string{"-c:a libfdk_aac", "-vbr:a 5"},
			// the reference asks for the quality instead of the rate
			unwanted: []string{"-b:a 256000"},
		},
		{
			name: "an mp3 target keeps its rate and asks for the average one",
			req: func() Request {
				r := withEncoding(base, EncodingSettings{AudioVBR: true})
				r.AudioCodec, r.AudioEncoder = "mp3", "libmp3lame"
				return r
			}(),
			want:     []string{"-c:a libmp3lame", "-abr:a 1", "-b:a 256000"},
			unwanted: []string{"-vbr:a"},
		},
		{
			name:     "an encoder without a quality mode stays on the bit rate",
			req:      withEncoding(base, EncodingSettings{AudioVBR: true}),
			want:     []string{"-c:a aac", "-ab 256000"},
			unwanted: []string{"-vbr:a", "-abr:a"},
		},
		{
			name: "a multichannel stream that is not folded down keeps its channels",
			req: func() Request {
				r := withEncoding(base, EncodingSettings{})
				r.AudioChannels = 6
				r.AudioBoost = false
				r.AudioBitrate = 640_000
				return r
			}(),
			want:     []string{"-ac 6", "-ab 640000"},
			unwanted: []string{"-af", "volume="},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := argPair(t, buildArgs(tc.req))
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("command line misses %q:\n%s", want, got)
				}
			}
			for _, unwanted := range tc.unwanted {
				if strings.Contains(got, unwanted) {
					t.Errorf("command line should carry no %q:\n%s", unwanted, got)
				}
			}
		})
	}
}

func withEncoding(req Request, enc EncodingSettings) Request {
	req.Encoding = enc
	return req
}

func TestEncodingSettingsMuxingQueueInTheProgressiveOutput(t *testing.T) {
	req := Request{
		InputPath:  "/media/movie.mkv",
		VideoCodec: "h264",
		AudioCodec: "aac",
		Container:  "ts",
		Encoding:   EncodingSettings{MaxMuxingQueueSize: 1024},
	}
	got := argPair(t, ProgressiveArgs(req, "mpegts"))
	if !strings.Contains(got, "-max_muxing_queue_size 1024 -f mpegts pipe:1") {
		t.Fatalf("progressive output misses the queue size or its position:\n%s", got)
	}
}

// TestAudioVBRLevel is the table measured on the reference: the level follows
// the bit rate asked for, per channel (192000 for six channels is 2, 288000 is
// 3, 384000 is 4, 576000 is 5; 32000 for two channels is 2, 96000 is 5), and a
// request with no bit rate takes the top level.
func TestAudioVBRLevel(t *testing.T) {
	tests := []struct {
		bitrate, channels, want int
	}{
		{64000, 6, 1}, {96000, 6, 1}, {128000, 6, 1}, {160000, 6, 1}, {188000, 6, 1},
		{192000, 6, 2}, {256000, 6, 2}, {284000, 6, 2}, {288000, 6, 3}, {320000, 6, 3},
		{384000, 6, 4}, {512000, 6, 4}, {572000, 6, 4}, {576000, 6, 5}, {768000, 6, 5},
		{32000, 2, 1}, {48000, 2, 1}, {64000, 2, 2}, {96000, 2, 3}, {128000, 2, 4}, {192000, 2, 5},
		{0, 6, 5}, {0, 2, 5}, {128000, 0, 5},
	}
	for _, tc := range tests {
		if got := aacVBRLevel(tc.bitrate, tc.channels); got != tc.want {
			t.Errorf("aacVBRLevel(%d, %d) = %d, want %d", tc.bitrate, tc.channels, got, tc.want)
		}
	}
}

// TestEncodingSettingsAudioVBRClientRefusal: the quality mode needs both the
// server's EnableAudioVbr and the client's EnableAudioVbrEncoding (which the
// request turns into NoAudioVBR when it says false). Refused, the sound goes
// back to its bit rate, with the flag the reference writes there (-ab).
func TestEncodingSettingsAudioVBRClientRefusal(t *testing.T) {
	base := Request{
		InputPath: "/media/surround.mkv", VideoCodec: "h264", AudioCodec: "aac", Container: "ts",
		AudioChannels: 2, AudioBitrate: 256_000, AudioBoost: true, AudioEncoder: "libfdk_aac",
		Encoding: EncodingSettings{AudioVBR: true},
	}
	on := argPair(t, buildArgs(base))
	if !strings.Contains(on, "-vbr:a 5") || strings.Contains(on, "-ab 256000") {
		t.Fatalf("server VBR on, client silent should ask libfdk_aac for the quality:\n%s", on)
	}
	base.NoAudioVBR = true
	off := argPair(t, buildArgs(base))
	if strings.Contains(off, "-vbr:a") || !strings.Contains(off, "-ab 256000") {
		t.Fatalf("client refusal should fall back to the bit rate:\n%s", off)
	}
	// and the same refusal leaves a server that asks for no quality mode alone
	base.Encoding.AudioVBR = false
	both := argPair(t, buildArgs(base))
	if strings.Contains(both, "-vbr:a") || !strings.Contains(both, "-ab 256000") {
		t.Fatalf("no quality mode from either side should be the bit rate:\n%s", both)
	}
}
