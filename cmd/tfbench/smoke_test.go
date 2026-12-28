package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestSmokeRealFFmpeg is the skip-gated end-to-end smoke test. It runs only
// when ffmpeg/ffprobe with libx264 and libx265 are available on PATH (as they
// are in CI); on a machine without ffmpeg it skips, so go test ./... still
// succeeds there.
func TestSmokeRealFFmpeg(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-ffmpeg smoke test in -short mode")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found on PATH, skipping smoke test")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found on PATH, skipping smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if !ffmpegHasEncoder(ctx, ffmpeg, "libx264") || !ffmpegHasEncoder(ctx, ffmpeg, "libx265") {
		t.Skip("ffmpeg build lacks libx264/libx265, skipping smoke test")
	}

	repoRoot := findRepoRootForTest(t)
	fixturesDir := filepath.Join(t.TempDir(), "fixtures")
	specs := defaultFixtureSpecs(2*time.Second, 2*time.Second, 2)
	set, err := generateFixtures(ctx, ffmpeg, ffprobe, fixturesDir, specs)
	if err != nil {
		t.Fatalf("generateFixtures: %v", err)
	}
	for _, spec := range specs {
		f, ok := set[spec.Key]
		if !ok {
			t.Fatalf("fixture %q missing", spec.Key)
		}
		if f.Size <= 0 || len(f.Streams) == 0 || f.RunTimeTicks <= 0 {
			t.Errorf("fixture %q incomplete: %+v", spec.Key, f)
		}
	}

	binPath := filepath.Join(t.TempDir(), "tinyfin-smoke")
	if err := buildTinyfin(ctx, repoRoot, binPath); err != nil {
		t.Fatalf("buildTinyfin: %v", err)
	}
	outDir := t.TempDir()
	outPath := filepath.Join(outDir, "results.json")
	summaryPath := filepath.Join(outDir, "summary.md")
	cfg := config{
		scenarioArg:         "direct-play",
		ffmpeg:              ffmpeg,
		ffprobe:             ffprobe,
		tinyfinBin:          binPath,
		fixtureDuration:     2 * time.Second,
		longFixtureDuration: 2 * time.Second,
		segmentLength:       2,
		maxSegments:         1,
		outPath:             outPath,
		summaryPath:         summaryPath,
		threshold:           20,
		cleanupTimeout:      5 * time.Second,
		requestTimeout:      30 * time.Second,
	}
	if code := runBenchmark(ctx, cfg); code != 0 {
		data, _ := os.ReadFile(outPath)
		t.Fatalf("runBenchmark exit = %d; results: %s", code, data)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var res Results
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("results JSON: %v", err)
	}
	if res.Status != "passed" || len(res.Scenarios) != 1 || res.Scenarios[0].Name != "direct-play" || res.Scenarios[0].Status != "passed" {
		t.Fatalf("unexpected results: %+v", res)
	}
	if res.Scenarios[0].Metrics.BytesTransferred <= 0 || res.Scenarios[0].Metrics.TimeToFirstByteMs == nil {
		t.Errorf("missing direct-play metrics: %+v", res.Scenarios[0].Metrics)
	}
	if res.Environment.OS == "" || res.Environment.GoVersion == "" || res.Environment.CPUCount == 0 {
		t.Errorf("incomplete environment: %+v", res.Environment)
	}
}
