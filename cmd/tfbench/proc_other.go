//go:build !linux

package main

// procMonitor is a no-op on platforms without Linux /proc. The benchmark still
// runs; process CPU/RSS fields stay zero and processMetricsAvailable is false.
type procMonitor struct{}

func startProcMonitor(apiPID, workerPID int) *procMonitor { return &procMonitor{} }

func (m *procMonitor) Stop() procMetrics { return procMetrics{Available: false} }

func (m *procMonitor) SurvivingFFmpeg() int { return 0 }

func countFFmpegDescendants(roots []int) int { return 0 }
