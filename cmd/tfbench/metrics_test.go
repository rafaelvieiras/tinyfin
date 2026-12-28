package main

import (
	"math"
	"testing"
	"time"
)

func TestSummarizeDurations(t *testing.T) {
	ds := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 30 * time.Millisecond, 40 * time.Millisecond}
	sum := summarizeDurations(ds)
	if sum == nil {
		t.Fatal("nil summary")
	}
	if sum.Count != 4 || sum.MinMs != 10 || sum.MaxMs != 40 {
		t.Fatalf("summary = %+v", sum)
	}
	if math.Abs(sum.MeanMs-25) > 1e-9 {
		t.Errorf("mean = %v, want 25", sum.MeanMs)
	}
	if sum.MedianMs != 25 {
		t.Errorf("median = %v, want 25", sum.MedianMs)
	}
	if sum.P95Ms != 40 {
		t.Errorf("p95 = %v, want 40 (nearest rank)", sum.P95Ms)
	}
	if summarizeDurations(nil) != nil {
		t.Error("empty summary should be nil")
	}
}

func TestMedianDuration(t *testing.T) {
	v, ok := medianDuration([]time.Duration{30 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond})
	if !ok || v != 20 {
		t.Fatalf("median = %v, %v; want 20, true", v, ok)
	}
	if _, ok := medianDuration(nil); ok {
		t.Error("empty median should not report ok")
	}
}

func TestPercentileNearestRank(t *testing.T) {
	vals := []float64{1, 2, 3, 4, 5}
	for _, c := range []struct {
		p    float64
		want float64
	}{
		{0, 1},
		{50, 3},
		{95, 5},
		{100, 5},
	} {
		if got := percentileNearestRank(vals, c.p); got != c.want {
			t.Errorf("p%d = %v, want %v", int(c.p), got, c.want)
		}
	}
	if got := percentileNearestRank(nil, 95); got != 0 {
		t.Errorf("empty = %v, want 0", got)
	}
}

func TestCommandMatchesMode(t *testing.T) {
	remux := "command: /path/ffmpeg -i in.mkv -map 0:v:0 -map 0:1 -c:v copy -c:a copy -f hls out.m3u8"
	if !commandMatchesMode(remux, "remux") {
		t.Error("remux command did not match")
	}
	if commandMatchesMode(remux, "transcode-h264") {
		t.Error("remux command matched transcode-h264")
	}
	h264 := "command: /path/ffmpeg -i in.mp4 -c:v libx264 -preset veryfast -c:a aac out.m3u8"
	if !commandMatchesMode(h264, "transcode-h264") {
		t.Error("transcode-h264 command did not match")
	}
	hevc := "command: /path/ffmpeg -i in.mp4 -c:v libx265 -tag:v hvc1 -c:a copy out.m3u8"
	if !commandMatchesMode(hevc, "transcode-hevc") {
		t.Error("transcode-hevc command did not match")
	}
	dsa := "command: /path/ffmpeg -i in.mp4 -c:v copy -c:a aac out.m3u8"
	if !commandMatchesMode(dsa, "direct-stream-audio") {
		t.Error("direct-stream-audio command did not match")
	}
	audio := "command: /path/ffmpeg -i in.flac -vn -c:a aac out.m3u8"
	if !commandMatchesMode(audio, "audio-transcode") {
		t.Error("audio-transcode command did not match")
	}
	if ok, _ := checkModeCommands(nil, "remux"); ok {
		t.Error("no command should not match")
	}
	if ok, _ := checkModeCommands([]string{remux, h264}, "remux"); ok {
		t.Error("mixed commands should not all match remux")
	}
}
