package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// fixtureSpec describes one synthetic media file generated with lavfi. No
// fixture is checked into the repository and no real media is read.
type fixtureSpec struct {
	Key         string
	FileName    string
	Container   string
	Duration    time.Duration
	Width       int
	Height      int
	FrameRate   int
	VideoCodec  string // empty for audio-only fixtures
	AudioCodecs []string
	AudioOnly   bool
	GOP         int
}

// generatedFixture is a generated file plus the metadata seeded for it.
type generatedFixture struct {
	Spec         fixtureSpec
	Path         string
	Size         int64
	RunTimeTicks int64
	Streams      []storage.MediaStreamRef
}

type fixtureSet map[string]generatedFixture

func defaultFixtureSpecs(fixtureDuration, longDuration time.Duration, segmentLength int) []fixtureSpec {
	gop := 24 * segmentLength
	if gop <= 0 {
		gop = 48
	}
	return []fixtureSpec{
		{
			Key: "direct", FileName: "direct.mp4", Container: "mp4", Duration: fixtureDuration,
			Width: 320, Height: 240, FrameRate: 24, VideoCodec: "h264",
			AudioCodecs: []string{"aac"}, GOP: gop,
		},
		{
			Key: "remux", FileName: "remux.mkv", Container: "mkv", Duration: fixtureDuration,
			Width: 320, Height: 240, FrameRate: 24, VideoCodec: "h264",
			AudioCodecs: []string{"aac"}, GOP: gop,
		},
		{
			Key: "direct-stream-audio", FileName: "directstream.mp4", Container: "mp4", Duration: fixtureDuration,
			Width: 320, Height: 240, FrameRate: 24, VideoCodec: "h264",
			AudioCodecs: []string{"ac3"}, GOP: gop,
		},
		{
			Key: "transcode-source", FileName: "transcode.mp4", Container: "mp4", Duration: fixtureDuration,
			Width: 320, Height: 240, FrameRate: 24, VideoCodec: "hevc",
			AudioCodecs: []string{"aac"}, GOP: gop,
		},
		{
			Key: "audio", FileName: "audio.flac", Container: "flac", Duration: fixtureDuration,
			AudioCodecs: []string{"flac"}, AudioOnly: true,
		},
		{
			Key: "long", FileName: "long.mp4", Container: "mp4", Duration: longDuration,
			Width: 1280, Height: 720, FrameRate: 24, VideoCodec: "hevc",
			AudioCodecs: []string{"aac", "aac"}, GOP: gop,
		},
	}
}

// buildFixtureArgs returns the ffmpeg arguments that generate spec's file at
// outPath. Kept separate from running ffmpeg so the argument builder is
// testable without an ffmpeg binary.
func buildFixtureArgs(spec fixtureSpec, outPath string) []string {
	secs := strconv.FormatFloat(spec.Duration.Seconds(), 'f', 3, 64)
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	if spec.AudioOnly {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration="+secs)
	} else {
		args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%s:size=%dx%d:rate=%d",
			secs, spec.Width, spec.Height, spec.FrameRate))
		for i := range spec.AudioCodecs {
			freq := 440 + i*440
			args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:sample_rate=48000:duration=%s", freq, secs))
		}
		if len(spec.AudioCodecs) > 1 {
			args = append(args, "-map", "0:v:0")
			for i := range spec.AudioCodecs {
				args = append(args, "-map", fmt.Sprintf("%d:a:0", i+1))
			}
		}
		args = append(args, "-pix_fmt", "yuv420p")
		switch spec.VideoCodec {
		case "h264":
			gop := spec.GOP
			if gop <= 0 {
				gop = 48
			}
			args = append(args,
				"-c:v", "libx264", "-preset", "ultrafast",
				"-g", strconv.Itoa(gop), "-keyint_min", strconv.Itoa(gop), "-sc_threshold", "0",
			)
		case "hevc":
			args = append(args,
				"-c:v", "libx265", "-preset", "ultrafast",
				"-x265-params", "log-level=error", "-tag:v", "hvc1",
			)
		}
	}
	if len(spec.AudioCodecs) > 0 {
		switch spec.AudioCodecs[0] {
		case "aac":
			args = append(args, "-c:a", "aac", "-b:a", "96k")
		case "ac3":
			args = append(args, "-c:a", "ac3", "-b:a", "192k")
		case "flac":
			args = append(args, "-c:a", "flac")
		}
	}
	if spec.AudioOnly {
		// one input, no video stream to shorten against
	} else if len(spec.AudioCodecs) > 1 {
		args = append(args, "-t", secs)
	} else {
		args = append(args, "-shortest")
	}
	args = append(args, outPath)
	return args
}

type ffprobeStream struct {
	Index       int            `json:"index"`
	CodecName   string         `json:"codec_name"`
	CodecType   string         `json:"codec_type"`
	Width       int            `json:"width"`
	Height      int            `json:"height"`
	Channels    int            `json:"channels"`
	BitRate     string         `json:"bit_rate"`
	Disposition map[string]int `json:"disposition"`
}

type ffprobeResult struct {
	Streams []ffprobeStream `json:"streams"`
	Format  struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

func parseProbeJSON(data []byte) (ffprobeResult, error) {
	var out ffprobeResult
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("parse ffprobe output: %w", err)
	}
	if len(out.Streams) == 0 {
		return out, fmt.Errorf("ffprobe reported no streams")
	}
	return out, nil
}

func probeMedia(ctx context.Context, ffprobe, path string) (ffprobeResult, error) {
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	data, err := cmd.Output()
	if err != nil {
		return ffprobeResult{}, fmt.Errorf("ffprobe failed: %w", err)
	}
	return parseProbeJSON(data)
}

func probeDuration(info ffprobeResult, fallback time.Duration) time.Duration {
	if d, err := strconv.ParseFloat(strings.TrimSpace(info.Format.Duration), 64); err == nil && d > 0 {
		return time.Duration(d * float64(time.Second))
	}
	return fallback
}

func streamsFromProbe(info ffprobeResult) []storage.MediaStreamRef {
	var out []storage.MediaStreamRef
	haveVideo, haveAudio := false, false
	for _, s := range info.Streams {
		ref := storage.MediaStreamRef{
			Index: s.Index,
			Codec: strings.ToLower(strings.TrimSpace(s.CodecName)),
		}
		if br, err := strconv.ParseInt(strings.TrimSpace(s.BitRate), 10, 64); err == nil && br > 0 {
			ref.BitRate = &br
		}
		switch s.CodecType {
		case "video":
			ref.Type = storage.StreamTypeVideo
			if s.Width > 0 && s.Height > 0 {
				w, h := s.Width, s.Height
				ref.Width, ref.Height = &w, &h
			}
			ref.IsDefault = s.Disposition["default"] != 0 || !haveVideo
			haveVideo = true
		case "audio":
			ref.Type = storage.StreamTypeAudio
			if s.Channels > 0 {
				ch := s.Channels
				ref.Channels = &ch
			}
			ref.IsDefault = s.Disposition["default"] != 0 || !haveAudio
			haveAudio = true
		default:
			continue
		}
		out = append(out, ref)
	}
	return out
}

// generateFixtures creates every fixture in dir with ffmpeg and probes it with
// ffprobe so the seeded metadata matches the generated files.
func generateFixtures(ctx context.Context, ffmpeg, ffprobe, dir string, specs []fixtureSpec) (fixtureSet, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	out := make(fixtureSet, len(specs))
	for _, spec := range specs {
		path := filepath.Join(dir, spec.FileName)
		args := buildFixtureArgs(spec, path)
		cmd := exec.CommandContext(ctx, ffmpeg, args...)
		if output, err := cmd.CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(output))
			if len(msg) > 400 {
				msg = msg[len(msg)-400:]
			}
			return nil, fmt.Errorf("generating fixture %s: %w: %s", spec.Key, err, msg)
		}
		info, err := probeMedia(ctx, ffprobe, path)
		if err != nil {
			return nil, fmt.Errorf("probing fixture %s: %w", spec.Key, err)
		}
		st, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("stat fixture %s: %w", spec.Key, err)
		}
		dur := probeDuration(info, spec.Duration)
		streams := streamsFromProbe(info)
		fillEstimatedBitRates(streams, dur, st.Size())
		out[spec.Key] = generatedFixture{
			Spec:         spec,
			Path:         path,
			Size:         st.Size(),
			RunTimeTicks: int64(dur / (100 * time.Nanosecond)),
			Streams:      streams,
		}
	}
	return out, nil
}

// ffmpegVersionLine returns the first non-empty line of `<tool> -version`,
// trimmed to a bounded length. It never includes configuration lines (which
// can carry build machine paths).
func ffmpegVersionLine(ctx context.Context, binary string) string {
	cmd := exec.CommandContext(ctx, binary, "-version")
	out, err := cmd.Output()
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 200 {
				line = line[:200]
			}
			return line
		}
	}
	return "unknown"
}

// ffmpegHasEncoder reports whether the ffmpeg build lists encoder (for
// example "libx265") on its -encoders output.
func ffmpegHasEncoder(ctx context.Context, ffmpeg, encoder string) bool {
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-encoders")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == encoder {
			return true
		}
	}
	return false
}

// fillEstimatedBitRates gives every seeded stream a plausible bit rate when
// the container does not state one (Matroska audio commonly has none). The
// playback copy checks compare the request's bit-rate cap with the stream's
// bit rate, so a nil value would force the audio to be re-encoded even when
// the profile accepts its codec.
func fillEstimatedBitRates(streams []storage.MediaStreamRef, duration time.Duration, fileSize int64) {
	var audioSum int64
	for i := range streams {
		if streams[i].Type != storage.StreamTypeAudio {
			continue
		}
		if streams[i].BitRate == nil || *streams[i].BitRate <= 0 {
			ch := 2
			if streams[i].Channels != nil && *streams[i].Channels > 0 {
				ch = *streams[i].Channels
			}
			br := estimatedBitRate(streams[i].Codec, ch)
			streams[i].BitRate = &br
		}
		audioSum += *streams[i].BitRate
	}
	if duration <= 0 || fileSize <= 0 {
		return
	}
	total := int64(float64(fileSize) * 8 / duration.Seconds())
	if total <= audioSum {
		return
	}
	for i := range streams {
		if streams[i].Type == storage.StreamTypeVideo && (streams[i].BitRate == nil || *streams[i].BitRate <= 0) {
			br := total - audioSum
			streams[i].BitRate = &br
			break
		}
	}
}

func estimatedBitRate(codec string, channels int) int64 {
	if channels <= 0 {
		channels = 2
	}
	switch strings.ToLower(codec) {
	case "aac":
		if channels > 2 {
			return int64(64000 * channels)
		}
		return int64(64000 * channels)
	case "ac3", "eac3":
		return int64(96000 * channels)
	case "mp3":
		return int64(64000 * channels)
	case "flac", "alac":
		return int64(700000)
	default:
		return int64(96000 * channels)
	}
}
