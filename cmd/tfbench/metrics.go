package main

import (
	"math"
	"sort"
	"time"
)

// schemaVersion is the version of the JSON results document. Bump it when a
// field is removed or changes meaning; additive fields keep the version.
const schemaVersion = 1

// LatencySummary is the distribution of a set of millisecond durations.
type LatencySummary struct {
	Count    int     `json:"count"`
	MinMs    float64 `json:"minMs"`
	MeanMs   float64 `json:"meanMs"`
	MedianMs float64 `json:"medianMs"`
	P95Ms    float64 `json:"p95Ms"`
	MaxMs    float64 `json:"maxMs"`
}

// Metrics holds the per-scenario measurements. Pointer fields are absent when
// the scenario has no such phase (for example timeToFirstPlaylistMs for a
// direct-play scenario, or cleanupTimeMs when nothing had to be stopped).
type Metrics struct {
	TimeToFirstPlaylistMs *float64        `json:"timeToFirstPlaylistMs,omitempty"`
	TimeToFirstSegmentMs  *float64        `json:"timeToFirstSegmentMs,omitempty"`
	TimeToFirstByteMs     *float64        `json:"timeToFirstByteMs,omitempty"`
	SegmentLatencyMs      *LatencySummary `json:"segmentLatencyMs,omitempty"`
	SteadyStateSegmentMs  *float64        `json:"steadyStateSegmentMs,omitempty"`
	TotalWallMs           float64         `json:"totalWallMs"`

	APICpuMs            float64 `json:"apiCpuMs"`
	WorkerCpuMs         float64 `json:"workerCpuMs"`
	FFmpegCpuMs         float64 `json:"ffmpegCpuMs"`
	APIPeakRssBytes     uint64  `json:"apiPeakRssBytes"`
	WorkerPeakRssBytes  uint64  `json:"workerPeakRssBytes"`
	FFmpegPeakRssBytes  uint64  `json:"ffmpegPeakRssBytes"`
	MaxConcurrentFFmpeg int     `json:"maxConcurrentFFmpeg"`

	BytesTransferred int64   `json:"bytesTransferred"`
	RequestsTotal    int     `json:"requestsTotal"`
	Admissions       int     `json:"admissions"`
	QueuedRequests   int     `json:"queuedRequests"`
	QueueWaitMs      float64 `json:"queueWaitMs"`
	Status503Count   int     `json:"status503Count"`

	CleanupTimeMs     *float64 `json:"cleanupTimeMs,omitempty"`
	LeftoverProcesses int      `json:"leftoverProcesses"`
	LeftoverWorkDirs  int      `json:"leftoverWorkDirs"`
	ProcessMetrics    bool     `json:"processMetricsAvailable"`
}

// RequestRecord is one measured HTTP request. It carries only a synthetic
// label, request kind, status, timing and byte count -- never a URL, query
// string, header, token or media path.
type RequestRecord struct {
	Label      string  `json:"label,omitempty"`
	Kind       string  `json:"kind"`
	Status     int     `json:"status"`
	DurationMs float64 `json:"durationMs"`
	Bytes      int64   `json:"bytes"`
	Error      string  `json:"error,omitempty"`
}

// Invariant is one scenario assertion (leftover work, expected mode, quota
// behavior, cleanup speed, ...).
type Invariant struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// ScenarioResult is the outcome of one benchmark scenario.
type ScenarioResult struct {
	Name       string          `json:"name"`
	Status     string          `json:"status"` // passed, failed, skipped
	SkipReason string          `json:"skipReason,omitempty"`
	Error      string          `json:"error,omitempty"`
	Metrics    Metrics         `json:"metrics"`
	Requests   []RequestRecord `json:"requests,omitempty"`
	Invariants []Invariant     `json:"invariants,omitempty"`
}

// RunConfig records the non-sensitive configuration that shaped a run. It
// deliberately carries no binary, fixture or output filesystem paths.
type RunConfig struct {
	Scenarios                  []string `json:"scenarios"`
	FixtureDurationSeconds     float64  `json:"fixtureDurationSeconds"`
	LongFixtureDurationSeconds float64  `json:"longFixtureDurationSeconds"`
	SegmentLengthSeconds       int      `json:"segmentLengthSeconds"`
	MaxSegments                int      `json:"maxSegments"`
	Check                      bool     `json:"check"`
	ThresholdPercent           float64  `json:"thresholdPercent"`
	CleanupTimeoutMs           float64  `json:"cleanupTimeoutMs"`
	RequestTimeoutMs           float64  `json:"requestTimeoutMs"`
}

// GPUInfo is the generic graphics-capability fingerprint. It records vendor
// classes and presence only, never a device serial or host detail.
type GPUInfo struct {
	Present bool     `json:"present"`
	Vendors []string `json:"vendors"`
}

// Environment is the run fingerprint. Every field is a version, count,
// generic model or generic class; no hostname, IP address, username or path
// is recorded.
type Environment struct {
	Commit         string  `json:"commit"`
	Version        string  `json:"version"`
	ServerVersion  string  `json:"serverVersion"`
	GoVersion      string  `json:"goVersion"`
	FFmpegVersion  string  `json:"ffmpegVersion"`
	FFprobeVersion string  `json:"ffprobeVersion"`
	OS             string  `json:"os"`
	OSRelease      string  `json:"osRelease"`
	Kernel         string  `json:"kernel"`
	Arch           string  `json:"arch"`
	CPUModel       string  `json:"cpuModel"`
	CPUCount       int     `json:"cpuCount"`
	RAMBytes       uint64  `json:"ramBytes"`
	GPU            GPUInfo `json:"gpu"`
	DiskClass      string  `json:"diskClass"`
}

// BaselineRegression is one metric that grew past the configured threshold
// against the baseline document.
type BaselineRegression struct {
	Scenario         string  `json:"scenario"`
	Metric           string  `json:"metric"`
	Baseline         float64 `json:"baseline"`
	Current          float64 `json:"current"`
	DeltaPercent     float64 `json:"deltaPercent"`
	ThresholdPercent float64 `json:"thresholdPercent"`
}

// BaselineReport summarizes the optional comparison with a baseline JSON.
type BaselineReport struct {
	ThresholdPercent float64              `json:"thresholdPercent"`
	ComparedMetrics  int                  `json:"comparedMetrics"`
	Regressions      []BaselineRegression `json:"regressions"`
	MissingScenarios []string             `json:"missingScenarios,omitempty"`
	SkippedScenarios []string             `json:"skippedScenarios,omitempty"`
}

// Results is the machine-readable output document.
type Results struct {
	SchemaVersion     int              `json:"schemaVersion"`
	Tool              string           `json:"tool"`
	GeneratedAt       string           `json:"generatedAt"`
	Status            string           `json:"status"` // passed, failed
	Config            RunConfig        `json:"config"`
	Environment       Environment      `json:"environment"`
	Scenarios         []ScenarioResult `json:"scenarios"`
	InvariantFailures []string         `json:"invariantFailures,omitempty"`
	Baseline          *BaselineReport  `json:"baseline,omitempty"`
}

// summarizeDurations builds a LatencySummary from real durations.
func summarizeDurations(ds []time.Duration) *LatencySummary {
	if len(ds) == 0 {
		return nil
	}
	vals := make([]float64, len(ds))
	var sum float64
	for i, d := range ds {
		vals[i] = float64(d) / float64(time.Millisecond)
		sum += vals[i]
	}
	sort.Float64s(vals)
	return &LatencySummary{
		Count:    len(vals),
		MinMs:    vals[0],
		MeanMs:   sum / float64(len(vals)),
		MedianMs: medianSorted(vals),
		P95Ms:    percentileNearestRank(vals, 95),
		MaxMs:    vals[len(vals)-1],
	}
}

// medianDuration returns the standard median (average of the two middle
// values for an even count). An empty input returns false.
func medianDuration(ds []time.Duration) (float64, bool) {
	if len(ds) == 0 {
		return 0, false
	}
	vals := make([]float64, len(ds))
	for i, d := range ds {
		vals[i] = float64(d) / float64(time.Millisecond)
	}
	sort.Float64s(vals)
	return medianSorted(vals), true
}

func medianSorted(sorted []float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

// percentileNearestRank returns the nearest-rank percentile of sorted values.
func percentileNearestRank(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[len(sorted)-1]
	}
	rank := int(math.Ceil(p / 100 * float64(len(sorted))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

func msFloat(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

func msPtr(d time.Duration) *float64 {
	v := msFloat(d)
	return &v
}

func floatPtr(v float64) *float64 { return &v }
