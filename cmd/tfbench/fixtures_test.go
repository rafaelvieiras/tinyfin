package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseProbeJSONAndStreams(t *testing.T) {
	sample := `{
      "streams": [
        {"index": 0, "codec_name": "h264", "codec_type": "video", "width": 320, "height": 240, "bit_rate": "1000000", "disposition": {"default": 1}},
        {"index": 1, "codec_name": "aac", "codec_type": "audio", "channels": 2, "bit_rate": "96000", "disposition": {"default": 1}},
        {"index": 2, "codec_name": "ac3", "codec_type": "audio", "channels": 6, "disposition": {"default": 0}}
      ],
      "format": {"duration": "8.500000"}
    }`
	info, err := parseProbeJSON([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if d := probeDuration(info, 4*time.Second); d != 8500*time.Millisecond {
		t.Errorf("duration = %v, want 8.5s", d)
	}
	streams := streamsFromProbe(info)
	if len(streams) != 3 {
		t.Fatalf("streams = %d, want 3", len(streams))
	}
	if streams[0].Type != "Video" || streams[0].Codec != "h264" || !streams[0].IsDefault || streams[0].BitRate == nil || *streams[0].BitRate != 1000000 {
		t.Errorf("video stream = %+v", streams[0])
	}
	if streams[0].Width == nil || *streams[0].Width != 320 || streams[0].Height == nil || *streams[0].Height != 240 {
		t.Errorf("video dimensions = %+v", streams[0])
	}
	if streams[1].Type != "Audio" || !streams[1].IsDefault || streams[1].Channels == nil || *streams[1].Channels != 2 {
		t.Errorf("audio 1 = %+v", streams[1])
	}
	if streams[2].Type != "Audio" || streams[2].IsDefault || streams[2].Channels == nil || *streams[2].Channels != 6 {
		t.Errorf("audio 2 = %+v", streams[2])
	}
	if _, err := parseProbeJSON([]byte(`{"streams":[]}`)); err == nil {
		t.Error("empty streams should error")
	}
	if d := probeDuration(ffprobeResult{}, 3*time.Second); d != 3*time.Second {
		t.Errorf("fallback duration = %v, want 3s", d)
	}
}

func TestFillEstimatedBitRates(t *testing.T) {
	refs := streamsFromProbe(ffprobeResult{Streams: []ffprobeStream{
		{Index: 0, CodecName: "hevc", CodecType: "video"},
		{Index: 1, CodecName: "aac", CodecType: "audio", Channels: 2},
	}})
	fillEstimatedBitRates(refs, 8*time.Second, 800000)
	if refs[1].BitRate == nil || *refs[1].BitRate != 128000 {
		t.Errorf("audio bitrate = %v, want 128000", refs[1].BitRate)
	}
	if refs[0].BitRate == nil || *refs[0].BitRate <= 0 {
		t.Errorf("video bitrate = %v, want positive", refs[0].BitRate)
	}
	// Existing rates are kept.
	fixed := int64(555000)
	refs2 := streamsFromProbe(ffprobeResult{Streams: []ffprobeStream{
		{Index: 0, CodecName: "h264", CodecType: "video", BitRate: "555000", Width: 320, Height: 240},
	}})
	refs2[0].BitRate = &fixed
	fillEstimatedBitRates(refs2, 8*time.Second, 800000)
	if *refs2[0].BitRate != 555000 {
		t.Errorf("existing bitrate overwritten: %d", *refs2[0].BitRate)
	}
}

func TestBuildFixtureArgs(t *testing.T) {
	specs := defaultFixtureSpecs(8*time.Second, 60*time.Second, 2)
	byKey := map[string]fixtureSpec{}
	for _, s := range specs {
		byKey[s.Key] = s
	}
	direct := strings.Join(buildFixtureArgs(byKey["direct"], "/out/direct.mp4"), " ")
	for _, want := range []string{"testsrc2=duration=8.000:size=320x240:rate=24", "sine=frequency=440:sample_rate=48000:duration=8.000", "-c:v libx264", "-g 48", "-c:a aac", "-shortest", "/out/direct.mp4"} {
		if !strings.Contains(direct, want) {
			t.Errorf("direct args missing %q: %s", want, direct)
		}
	}
	remux := strings.Join(buildFixtureArgs(byKey["remux"], "/out/remux.mkv"), " ")
	if !strings.Contains(remux, "-c:v libx264") || strings.Contains(remux, "-c:v libx265") {
		t.Errorf("remux args = %s", remux)
	}
	transcode := strings.Join(buildFixtureArgs(byKey["transcode-source"], "/out/transcode.mp4"), " ")
	for _, want := range []string{"-c:v libx265", "-x265-params log-level=error", "-tag:v hvc1"} {
		if !strings.Contains(transcode, want) {
			t.Errorf("transcode-source args missing %q: %s", want, transcode)
		}
	}
	dsa := strings.Join(buildFixtureArgs(byKey["direct-stream-audio"], "/out/dsa.mp4"), " ")
	if !strings.Contains(dsa, "-c:a ac3") {
		t.Errorf("direct-stream-audio args = %s", dsa)
	}
	audio := strings.Join(buildFixtureArgs(byKey["audio"], "/out/audio.flac"), " ")
	if !strings.Contains(audio, "sine=frequency=440") || strings.Contains(audio, "testsrc2") || !strings.Contains(audio, "-c:a flac") {
		t.Errorf("audio args = %s", audio)
	}
	long := strings.Join(buildFixtureArgs(byKey["long"], "/out/long.mp4"), " ")
	for _, want := range []string{"size=1280x720", "-map 0:v:0", "-map 1:a:0", "-map 2:a:0", "-t 60.000"} {
		if !strings.Contains(long, want) {
			t.Errorf("long args missing %q: %s", want, long)
		}
	}
}

func TestParsePlaylistURIsAndResolveURL(t *testing.T) {
	body := "#EXTM3U\r\n#EXT-X-VERSION:3\r\n\r\nseg_00000.ts?a=1&b=2\r\n  seg_00001.ts  \r\n#EXT-X-ENDLIST\r\n"
	uris := parsePlaylistURIs([]byte(body))
	if len(uris) != 2 || uris[0] != "seg_00000.ts?a=1&b=2" || uris[1] != "seg_00001.ts" {
		t.Fatalf("uris = %#v", uris)
	}
	base := "http://127.0.0.1:1/videos/id/main.m3u8?x=1"
	got, err := resolveURL(base, "hls1/main/0.ts?y=2")
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://127.0.0.1:1/videos/id/hls1/main/0.ts?y=2" {
		t.Errorf("resolved = %q", got)
	}
	if got, _ := resolveURL(base, "/absolute/path?q=1"); got != "http://127.0.0.1:1/absolute/path?q=1" {
		t.Errorf("root-relative = %q", got)
	}
}

func TestReplaceQueryParam(t *testing.T) {
	raw := "/videos/id/master.m3u8?PlaySessionId=old&ApiKey=secret&SegmentContainer=ts"
	got := replaceQueryParam(raw, "PlaySessionId", "fixed")
	if !strings.Contains(got, "PlaySessionId=fixed") || strings.Contains(got, "PlaySessionId=old") {
		t.Fatalf("replaced = %s", got)
	}
	if !strings.Contains(got, "ApiKey=secret") {
		t.Errorf("other parameter lost: %s", got)
	}
}
