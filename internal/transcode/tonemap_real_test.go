package transcode

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// toneMapFFmpeg returns an ffmpeg with libx264, libx265 and the tonemapx
// filter for the real tone-mapping integration tests, or skips.
func toneMapFFmpeg(t *testing.T) string {
	t.Helper()
	var cands []string
	for _, n := range []string{"jellyfin-ffmpeg", "ffmpeg"} {
		if p, err := exec.LookPath(n); err == nil {
			cands = append(cands, p)
		}
	}
	cands = append(cands, "/usr/lib/jellyfin-ffmpeg/ffmpeg", "/usr/bin/ffmpeg")
	for _, p := range cands {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		filters, _ := exec.Command(p, "-hide_banner", "-filters").Output()
		enc, _ := exec.Command(p, "-hide_banner", "-encoders").Output()
		if strings.Contains(string(filters), " tonemapx ") &&
			strings.Contains(string(enc), "libx264") && strings.Contains(string(enc), "libx265") {
			return p
		}
	}
	t.Skip("no ffmpeg with libx264, libx265 and tonemapx")
	return ""
}

func writeHDRGraySource(t *testing.T, ffmpeg string) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "hdr-gray.mkv")
	cmd := exec.Command(ffmpeg,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "color=c=gray:size=160x120:rate=25:duration=1",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-pix_fmt", "yuv420p10le",
		"-c:v", "libx265", "-preset", "ultrafast",
		"-x265-params", "log-level=error:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:master-display=G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,1):max-cll=1000,400",
		"-color_primaries", "bt2020", "-color_trc", "smpte2084", "-colorspace", "bt2020nc",
		"-c:a", "aac", "-b:a", "64k", "-shortest", src,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot synthesize HDR source with this ffmpeg (%v): %s", err, out)
	}
	return src
}

func meanFrameRGB(t *testing.T, ffmpeg, input string) (float64, float64, float64) {
	t.Helper()
	out, err := exec.Command(ffmpeg, "-v", "error", "-i", input, "-frames:v", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil || len(out) < 3 || len(out)%3 != 0 {
		t.Fatalf("decode sample frame %s: %v (%d bytes)", input, err, len(out))
	}
	var sums [3]float64
	n := len(out) / 3
	for i := 0; i < len(out); i += 3 {
		sums[0] += float64(out[i])
		sums[1] += float64(out[i+1])
		sums[2] += float64(out[i+2])
	}
	return sums[0] / float64(n), sums[1] / float64(n), sums[2] / float64(n)
}

func runToneMapJob(t *testing.T, ffmpeg, src string, toneMap bool) string {
	t.Helper()
	req := toneMapBaseRequest()
	req.InputPath = src
	req.VideoSourceCodec = "hevc"
	req.VideoSourceProfile = "Main 10"
	req.VideoSourceBitDepth = 10
	req.VideoSourceFrameRate = 25
	req.SourceWidth, req.SourceHeight = 160, 120
	req.Encoding.HardwareAccelerationType = "none"
	req.Encoding.EnableHardwareEncoding = false
	req.Encoding.EnableTonemapping = toneMap
	req.Encoding.TonemappingAlgorithm = "bt2390"
	req.Encoding.TonemappingPeak = 100

	m := New(Config{FFmpegPath: ffmpeg, WorkDir: t.TempDir(), IdleKillAfter: -1})
	job, err := m.Start(context.Background(), "tone-map-real", req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { m.Stop("tone-map-real") })
	deadline := time.Now().Add(45 * time.Second)
	for !job.Done() {
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish\n%s", readJobLog(job))
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := job.Err(); err != nil {
		t.Fatalf("job failed: %v\n%s", err, readJobLog(job))
	}
	segs, _ := filepath.Glob(filepath.Join(job.Dir(), "seg_*.ts"))
	if len(segs) == 0 {
		t.Fatalf("no segments written\n%s", readJobLog(job))
	}
	return segs[0]
}

// TestSoftwareToneMapping_RealFFmpeg proves the software chain on a CPU-only
// host: a neutral HDR10 PQ source is tone mapped to an SDR picture whose
// sampled luma matches the expected SDR value, while the same source without
// tone mapping produces a measurably different sample.
func TestSoftwareToneMapping_RealFFmpeg(t *testing.T) {
	ffmpeg := toneMapFFmpeg(t)
	src := writeHDRGraySource(t, ffmpeg)
	toneMapped := runToneMapJob(t, ffmpeg, src, true)
	untoneMapped := runToneMapJob(t, ffmpeg, src, false)

	tr, tg, tb := meanFrameRGB(t, ffmpeg, toneMapped)
	ur, ug, ub := meanFrameRGB(t, ffmpeg, untoneMapped)
	// A PQ-encoded neutral gray (code value 0.5) tone maps to roughly 173/255
	// with the bt2390 algorithm at peak 100. Tolerance covers encoder noise.
	for name, v := range map[string]float64{"R": tr, "G": tg, "B": tb} {
		if v < 150 || v > 195 {
			t.Fatalf("tone-mapped %s mean = %.1f, want a valid SDR neutral near 173 (frame sample comparison)", name, v)
		}
	}
	toneMean := (tr + tg + tb) / 3
	untoneMean := (ur + ug + ub) / 3
	if math.Abs(toneMean-untoneMean) < 5 {
		t.Fatalf("tone-mapped sample %.1f is not meaningfully different from untone-mapped %.1f", toneMean, untoneMean)
	}
	if tr-tb > 12 || tb-tr > 12 || tg-tb > 12 || tb-tg > 12 {
		t.Fatalf("tone-mapped neutral gray is not neutral: %.1f/%.1f/%.1f", tr, tg, tb)
	}
}
