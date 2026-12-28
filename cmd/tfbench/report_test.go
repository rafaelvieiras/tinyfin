package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactor(t *testing.T) {
	r := &redactor{}
	r.addSecret("supersecrettoken")
	r.addPath("/tmp/tfbench-12345")
	got := r.clean(`GET http://127.0.0.1:9999/videos/x/main.m3u8?ApiKey=supersecrettoken failed at /tmp/tfbench-12345/api`)
	for _, leak := range []string{"supersecrettoken", "127.0.0.1", "/tmp/tfbench-12345"} {
		if strings.Contains(got, leak) {
			t.Errorf("cleaned string still contains %q: %s", leak, got)
		}
	}
	for _, want := range []string{"<tmp>", "<url>"} {
		if !strings.Contains(got, want) {
			t.Errorf("cleaned string missing %q: %s", want, got)
		}
	}
	if got := r.clean("token=supersecrettoken"); !strings.Contains(got, "<redacted>") || strings.Contains(got, "supersecrettoken") {
		t.Errorf("secret clean = %q", got)
	}
}

func TestCompareResultsThresholds(t *testing.T) {
	ptr := func(v float64) *float64 { return &v }
	base := &Results{
		SchemaVersion: 1,
		Scenarios: []ScenarioResult{
			{Name: "a", Status: "passed", Metrics: Metrics{TimeToFirstSegmentMs: ptr(100), APICpuMs: 50, TotalWallMs: 200}},
			{Name: "b", Status: "passed", Metrics: Metrics{TimeToFirstSegmentMs: ptr(100)}},
			{Name: "skipped", Status: "skipped"},
		},
	}
	cur := &Results{
		SchemaVersion: 1,
		Scenarios: []ScenarioResult{
			// +25% on first segment (regression), exactly +20% on wall (not > threshold).
			{Name: "a", Status: "passed", Metrics: Metrics{TimeToFirstSegmentMs: ptr(125), APICpuMs: 40, TotalWallMs: 240}},
			// skipped comparison
			{Name: "skipped", Status: "skipped"},
			// absent from baseline
			{Name: "new", Status: "passed", Metrics: Metrics{TotalWallMs: 10}},
		},
	}
	report := compareResults(cur, base, 20)
	if len(report.Regressions) != 1 {
		t.Fatalf("regressions = %+v", report.Regressions)
	}
	reg := report.Regressions[0]
	if reg.Scenario != "a" || reg.Metric != "timeToFirstSegmentMs" || reg.DeltaPercent != 25 {
		t.Errorf("regression = %+v", reg)
	}
	if len(report.MissingScenarios) != 1 || report.MissingScenarios[0] != "new" {
		t.Errorf("missing = %v", report.MissingScenarios)
	}
	if len(report.SkippedScenarios) != 1 || report.SkippedScenarios[0] != "skipped" {
		t.Errorf("skipped = %v", report.SkippedScenarios)
	}
	if report.ComparedMetrics < 2 {
		t.Errorf("compared metrics = %d", report.ComparedMetrics)
	}
	// Threshold 30 should no longer flag +25%.
	if r2 := compareResults(cur, base, 30); len(r2.Regressions) != 0 {
		t.Errorf("threshold 30 regressions = %+v", r2.Regressions)
	}
}

func TestRenderMarkdownAndArtifacts(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "results.json")
	mdPath := filepath.Join(dir, "summary.md")
	ptr := func(v float64) *float64 { return &v }
	res := &Results{
		SchemaVersion: schemaVersion,
		Tool:          "tfbench",
		GeneratedAt:   "2026-01-01T00:00:00Z",
		Status:        "passed",
		Config: RunConfig{
			Scenarios:              []string{"direct-play"},
			FixtureDurationSeconds: 8,
			SegmentLengthSeconds:   2,
			MaxSegments:            4,
		},
		Environment: Environment{
			Commit: "deadbeef", Version: "v0.0.0", ServerVersion: "12.2.0",
			GoVersion: "go1.x", FFmpegVersion: "ffmpeg synthetic", OS: "linux",
			Kernel: "synthetic", Arch: "amd64", CPUModel: "Synthetic CPU", CPUCount: 4,
			RAMBytes: 1 << 30, GPU: GPUInfo{Vendors: []string{}}, DiskClass: "ssd",
		},
		Scenarios: []ScenarioResult{{
			Name:   "direct-play",
			Status: "passed",
			Metrics: Metrics{
				TimeToFirstByteMs: ptr(2), TotalWallMs: 3, APIPeakRssBytes: 1 << 20,
				BytesTransferred: 100, RequestsTotal: 2, CleanupTimeMs: ptr(1),
			},
			Invariants: []Invariant{{Name: "full-file-served", Passed: true}},
		}},
		Baseline: &BaselineReport{
			ThresholdPercent: 20,
			ComparedMetrics:  2,
			Regressions: []BaselineRegression{{
				Scenario: "direct-play", Metric: "totalWallMs", Baseline: 1, Current: 3, DeltaPercent: 200, ThresholdPercent: 20,
			}},
		},
	}
	if err := writeArtifacts(res, outPath, mdPath); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Results
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if decoded.SchemaVersion != schemaVersion || decoded.Scenarios[0].Name != "direct-play" {
		t.Errorf("decoded = %+v", decoded)
	}
	md, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(md)
	for _, want := range []string{"# Tinyfin benchmark results", "direct-play", "All scenario invariants passed.", "Baseline comparison", "totalWallMs"} {
		if !strings.Contains(text, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
	if strings.Contains(text, dir) || strings.Contains(text, "http://") {
		t.Errorf("markdown leaked private data: %s", text)
	}
}

func TestRenderMarkdownFailures(t *testing.T) {
	res := &Results{
		SchemaVersion: schemaVersion,
		Tool:          "tfbench",
		Status:        "failed",
		Environment:   Environment{GPU: GPUInfo{Vendors: []string{}}},
		Scenarios: []ScenarioResult{{
			Name: "x", Status: "failed", Error: "boom",
			Invariants: []Invariant{{Name: "i", Passed: false, Detail: "bad"}},
		}},
		InvariantFailures: []string{"x: i (bad)"},
	}
	md := renderMarkdown(res)
	for _, want := range []string{"Status: **failed**", "Invariant failures", "x: i (bad)", "x error: boom"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
}
