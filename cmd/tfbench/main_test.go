package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseFlagsAndScenarioSelection(t *testing.T) {
	cfg, list, err := parseFlags([]string{
		"-scenarios", "direct-play,remux",
		"-ffmpeg", "custom-ffmpeg",
		"-ffprobe", "custom-ffprobe",
		"-threshold", "12.5",
		"-check",
		"-baseline", "base.json",
		"-max-segments", "2",
		"-fixture-duration", "4s",
		"-long-fixture-duration", "30s",
	})
	if err != nil {
		t.Fatal(err)
	}
	if list {
		t.Error("-list parsed true")
	}
	if cfg.ffmpeg != "custom-ffmpeg" || cfg.ffprobe != "custom-ffprobe" || cfg.threshold != 12.5 || !cfg.check || cfg.baselinePath != "base.json" || cfg.maxSegments != 2 || cfg.fixtureDuration != 4*time.Second || cfg.longFixtureDuration != 30*time.Second {
		t.Fatalf("cfg = %+v", cfg)
	}
	defs := scenarioRegistryFor(cfg)
	names, ordered, err := resolveScenarioSelection(cfg.scenarioArg, defs)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "direct-play" || names[1] != "remux" || len(ordered) != 2 {
		t.Fatalf("selection = %v / %d", names, len(ordered))
	}

	_, all, err := resolveScenarioSelection("all", defs)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 12 {
		t.Errorf("all scenarios = %d, want 12", len(all))
	}
	wantNames := []string{
		"direct-play", "remux", "direct-stream-audio", "transcode-h264", "transcode-hevc", "audio-transcode",
		"scheduler-fairness", "scheduler-quota", "scheduler-timeout-503", "zapping-12", "stop-cleanup", "remote-worker",
	}
	for _, n := range wantNames {
		found := false
		for _, d := range all {
			if d.Name == n {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("registry missing scenario %q", n)
		}
	}
	if _, _, err := resolveScenarioSelection("nope", defs); err == nil {
		t.Error("unknown scenario should error")
	}
}

func TestUsageMentionsScenariosAndFlags(t *testing.T) {
	// Capture flag usage output through a custom writer is not exposed by
	// parseFlags; call the registry list function and verify descriptions.
	var b strings.Builder
	for _, d := range scenarioRegistryFor(config{segmentLength: 2}) {
		if d.Name == "" || d.Description == "" || d.Run == nil {
			t.Errorf("incomplete scenario def: %+v", d)
		}
		b.WriteString(d.Name + " ")
	}
	if !strings.Contains(b.String(), "stop-cleanup") || !strings.Contains(b.String(), "remote-worker") {
		t.Errorf("registry names = %s", b.String())
	}
}
