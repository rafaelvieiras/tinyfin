package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func writeArtifacts(res *Results, outPath, summaryPath string) error {
	if outPath != "" {
		if dir := filepath.Dir(outPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			return err
		}
	}
	if summaryPath != "" {
		if dir := filepath.Dir(summaryPath); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := os.WriteFile(summaryPath, []byte(renderMarkdown(res)), 0o644); err != nil {
			return err
		}
	}
	return nil
}

type metricAccessor struct {
	name string
	get  func(Metrics) (float64, bool)
}

func ptrMetric(f func(Metrics) *float64) func(Metrics) (float64, bool) {
	return func(m Metrics) (float64, bool) {
		v := f(m)
		if v == nil {
			return 0, false
		}
		return *v, true
	}
}

func positiveMetric(v float64) (float64, bool) {
	if v <= 0 {
		return 0, false
	}
	return v, true
}

func comparableMetrics() []metricAccessor {
	return []metricAccessor{
		{"timeToFirstPlaylistMs", ptrMetric(func(m Metrics) *float64 { return m.TimeToFirstPlaylistMs })},
		{"timeToFirstSegmentMs", ptrMetric(func(m Metrics) *float64 { return m.TimeToFirstSegmentMs })},
		{"timeToFirstByteMs", ptrMetric(func(m Metrics) *float64 { return m.TimeToFirstByteMs })},
		{"steadyStateSegmentMs", ptrMetric(func(m Metrics) *float64 { return m.SteadyStateSegmentMs })},
		{"segmentP95Ms", func(m Metrics) (float64, bool) {
			if m.SegmentLatencyMs == nil {
				return 0, false
			}
			return m.SegmentLatencyMs.P95Ms, true
		}},
		{"totalWallMs", func(m Metrics) (float64, bool) {
			if m.TotalWallMs <= 0 {
				return 0, false
			}
			return m.TotalWallMs, true
		}},
		{"apiCpuMs", func(m Metrics) (float64, bool) { return positiveMetric(m.APICpuMs) }},
		{"workerCpuMs", func(m Metrics) (float64, bool) { return positiveMetric(m.WorkerCpuMs) }},
		{"ffmpegCpuMs", func(m Metrics) (float64, bool) { return positiveMetric(m.FFmpegCpuMs) }},
		{"apiPeakRssBytes", func(m Metrics) (float64, bool) { return positiveMetric(float64(m.APIPeakRssBytes)) }},
		{"workerPeakRssBytes", func(m Metrics) (float64, bool) { return positiveMetric(float64(m.WorkerPeakRssBytes)) }},
		{"ffmpegPeakRssBytes", func(m Metrics) (float64, bool) { return positiveMetric(float64(m.FFmpegPeakRssBytes)) }},
		{"cleanupTimeMs", ptrMetric(func(m Metrics) *float64 { return m.CleanupTimeMs })},
	}
}

// compareResults compares per-scenario performance metrics against a baseline
// document. Only passed scenarios present in both documents are compared, and
// only growth above thresholdPercent is reported.
func compareResults(current, baseline *Results, thresholdPercent float64) *BaselineReport {
	report := &BaselineReport{
		ThresholdPercent: thresholdPercent,
		Regressions:      []BaselineRegression{},
	}
	baseByName := make(map[string]ScenarioResult, len(baseline.Scenarios))
	for _, s := range baseline.Scenarios {
		baseByName[s.Name] = s
	}
	accessors := comparableMetrics()
	skippedSeen := map[string]bool{}
	for _, cur := range current.Scenarios {
		base, ok := baseByName[cur.Name]
		if !ok {
			report.MissingScenarios = append(report.MissingScenarios, cur.Name)
			continue
		}
		if cur.Status == "skipped" || base.Status == "skipped" {
			if !skippedSeen[cur.Name] {
				skippedSeen[cur.Name] = true
				report.SkippedScenarios = append(report.SkippedScenarios, cur.Name)
			}
			continue
		}
		if cur.Status != "passed" || base.Status != "passed" {
			continue
		}
		for _, acc := range accessors {
			bv, bok := acc.get(base.Metrics)
			cv, cok := acc.get(cur.Metrics)
			if !bok || !cok || bv <= 0 {
				continue
			}
			report.ComparedMetrics++
			delta := (cv - bv) / bv * 100
			if delta > thresholdPercent {
				report.Regressions = append(report.Regressions, BaselineRegression{
					Scenario:         cur.Name,
					Metric:           acc.name,
					Baseline:         bv,
					Current:          cv,
					DeltaPercent:     delta,
					ThresholdPercent: thresholdPercent,
				})
			}
		}
	}
	sort.Strings(report.MissingScenarios)
	sort.Strings(report.SkippedScenarios)
	return report
}

func fmtMetricPtr(v *float64, decimals int) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.*f", decimals, *v)
}

func fmtBytes(v int64) string {
	return fmt.Sprintf("%d", v)
}

func fmtMiB(v uint64) string {
	if v == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f", float64(v)/(1024*1024))
}

func renderMarkdown(res *Results) string {
	var b strings.Builder
	status := res.Status
	if status == "" {
		status = "unknown"
	}
	fmt.Fprintf(&b, "# Tinyfin benchmark results\n\n")
	fmt.Fprintf(&b, "- Tool: `%s` (schema %d)\n", res.Tool, res.SchemaVersion)
	fmt.Fprintf(&b, "- Status: **%s**\n", status)
	fmt.Fprintf(&b, "- Generated: %s\n", res.GeneratedAt)
	env := res.Environment
	fmt.Fprintf(&b, "- Tinyfin commit/version: `%s` / `%s` (server wire version `%s`)\n", env.Commit, env.Version, env.ServerVersion)
	fmt.Fprintf(&b, "- Go: `%s`\n", env.GoVersion)
	fmt.Fprintf(&b, "- ffmpeg: %s\n", env.FFmpegVersion)
	fmt.Fprintf(&b, "- ffprobe: %s\n", env.FFprobeVersion)
	osLine := env.OS
	if env.OSRelease != "" {
		osLine = env.OSRelease + " (" + env.OS + ")"
	}
	fmt.Fprintf(&b, "- OS/kernel/arch: %s, %s, %s\n", osLine, env.Kernel, env.Arch)
	fmt.Fprintf(&b, "- CPU: %s x%d\n", env.CPUModel, env.CPUCount)
	fmt.Fprintf(&b, "- RAM: %.2f GiB\n", float64(env.RAMBytes)/(1024*1024*1024))
	gpu := "none detected"
	if env.GPU.Present && len(env.GPU.Vendors) > 0 {
		gpu = strings.Join(env.GPU.Vendors, ", ")
	}
	fmt.Fprintf(&b, "- GPU: %s\n", gpu)
	fmt.Fprintf(&b, "- Disk class: %s\n", env.DiskClass)
	fmt.Fprintf(&b, "- Fixture duration: %.1fs (long %.1fs), segment length: %ds, max segments: %d\n",
		res.Config.FixtureDurationSeconds, res.Config.LongFixtureDurationSeconds,
		res.Config.SegmentLengthSeconds, res.Config.MaxSegments)
	fmt.Fprintf(&b, "- Scenarios: %s\n", strings.Join(res.Config.Scenarios, ", "))
	fmt.Fprintf(&b, "\n## Results\n\n")
	fmt.Fprintf(&b, "| Scenario | Status | First playlist ms | First segment ms | Steady segment ms | Total wall ms | API CPU ms | Worker CPU ms | ffmpeg CPU ms | API RSS MiB | Worker RSS MiB | ffmpeg RSS MiB | Bytes | Requests | 503 | Cleanup ms | Leftover dirs/processes |\n")
	fmt.Fprintf(&b, "|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, s := range res.Scenarios {
		m := s.Metrics
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %.1f | %.1f | %.1f | %.1f | %s | %s | %s | %s | %d | %d | %s | %d/%d |\n",
			s.Name, s.Status,
			fmtMetricPtr(m.TimeToFirstPlaylistMs, 1),
			fmtMetricPtr(m.TimeToFirstSegmentMs, 1),
			fmtMetricPtr(m.SteadyStateSegmentMs, 1),
			m.TotalWallMs,
			m.APICpuMs, m.WorkerCpuMs, m.FFmpegCpuMs,
			fmtMiB(m.APIPeakRssBytes), fmtMiB(m.WorkerPeakRssBytes), fmtMiB(m.FFmpegPeakRssBytes),
			fmtBytes(m.BytesTransferred), m.RequestsTotal, m.Status503Count,
			fmtMetricPtr(m.CleanupTimeMs, 1),
			m.LeftoverWorkDirs, m.LeftoverProcesses,
		)
	}

	if len(res.InvariantFailures) > 0 {
		fmt.Fprintf(&b, "\n## Invariant failures\n\n")
		for _, f := range res.InvariantFailures {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	} else {
		fmt.Fprintf(&b, "\nAll scenario invariants passed.\n")
	}

	var notes []string
	for _, s := range res.Scenarios {
		if s.SkipReason != "" {
			notes = append(notes, fmt.Sprintf("- %s skipped: %s", s.Name, s.SkipReason))
		}
		if s.Error != "" {
			notes = append(notes, fmt.Sprintf("- %s error: %s", s.Name, s.Error))
		}
	}
	if len(notes) > 0 {
		fmt.Fprintf(&b, "\n## Scenario notes\n\n")
		for _, n := range notes {
			fmt.Fprintf(&b, "%s\n", n)
		}
	}

	if res.Baseline != nil {
		fmt.Fprint(&b, "\n## Baseline comparison\n\n")
		fmt.Fprintf(&b, "Threshold: %.1f%%; metrics compared: %d\n", res.Baseline.ThresholdPercent, res.Baseline.ComparedMetrics)
		if len(res.Baseline.Regressions) > 0 {
			fmt.Fprint(&b, "\n| Scenario | Metric | Baseline | Current | Delta % |\n|---|---|---:|---:|---:|\n")
			for _, r := range res.Baseline.Regressions {
				fmt.Fprintf(&b, "| %s | %s | %.2f | %.2f | +%.1f%% |\n", r.Scenario, r.Metric, r.Baseline, r.Current, r.DeltaPercent)
			}
		} else {
			fmt.Fprint(&b, "\nNo metric grew more than the threshold.\n")
		}
		if len(res.Baseline.MissingScenarios) > 0 {
			fmt.Fprintf(&b, "\nScenarios absent from baseline: %s\n", strings.Join(res.Baseline.MissingScenarios, ", "))
		}
		if len(res.Baseline.SkippedScenarios) > 0 {
			fmt.Fprintf(&b, "\nSkipped comparisons: %s\n", strings.Join(res.Baseline.SkippedScenarios, ", "))
		}
	}
	return b.String()
}
