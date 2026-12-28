//go:build linux

package main

import (
	"os"
	"strconv"
	"sync"
	"time"
)

// procMonitor samples /proc while a scenario runs. Linux is the only
// platform where the harness collects process CPU/RSS; elsewhere the no-op
// implementation in proc_other.go keeps the same API and reports
// Available=false.
type procMonitor struct {
	apiPID    int
	workerPID int
	interval  time.Duration
	stopCh    chan struct{}
	doneCh    chan struct{}

	mu               sync.Mutex
	initialized      bool
	apiInitTicks     uint64
	workerInitTicks  uint64
	apiLastTicks     uint64
	workerLastTicks  uint64
	apiPeakRSS       uint64
	workerPeakRSS    uint64
	ffmpegPeakRSS    uint64
	maxFFmpeg        int
	ffmpegTicks      map[procKey]uint64
	seenAPIFfmpeg    bool
	seenWorkerFFmpeg bool
}

func startProcMonitor(apiPID, workerPID int) *procMonitor {
	m := &procMonitor{
		apiPID:      apiPID,
		workerPID:   workerPID,
		interval:    10 * time.Millisecond,
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
		ffmpegTicks: make(map[procKey]uint64),
	}
	m.sample()
	go func() {
		defer close(m.doneCh)
		ticker := time.NewTicker(m.interval)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.sample()
			}
		}
	}()
	return m
}

func scanProcs() map[int]procStat {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	out := make(map[int]procStat, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		ps, err := parseProcStat(data)
		if err != nil {
			continue
		}
		out[ps.PID] = ps
	}
	return out
}

func pageBytes() uint64 {
	ps := os.Getpagesize()
	if ps <= 0 {
		return 4096
	}
	return uint64(ps)
}

func rssBytes(ps procStat) uint64 {
	if ps.RSSPages <= 0 {
		return 0
	}
	return uint64(ps.RSSPages) * pageBytes()
}

func (m *procMonitor) sample() {
	procs := scanProcs()
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.initialized {
		if ps, ok := procs[m.apiPID]; ok {
			m.apiInitTicks = ps.UTicks + ps.STicks
			m.apiLastTicks = m.apiInitTicks
		}
		if ps, ok := procs[m.workerPID]; ok {
			m.workerInitTicks = ps.UTicks + ps.STicks
			m.workerLastTicks = m.workerInitTicks
		}
		m.initialized = true
	}

	if ps, ok := procs[m.apiPID]; ok {
		m.apiLastTicks = ps.UTicks + ps.STicks
		if r := rssBytes(ps); r > m.apiPeakRSS {
			m.apiPeakRSS = r
		}
	}
	if ps, ok := procs[m.workerPID]; ok {
		m.workerLastTicks = ps.UTicks + ps.STicks
		if r := rssBytes(ps); r > m.workerPeakRSS {
			m.workerPeakRSS = r
		}
	}

	var roots []int
	if m.apiPID > 0 {
		roots = append(roots, m.apiPID)
	}
	if m.workerPID > 0 {
		roots = append(roots, m.workerPID)
	}
	seen := make(map[procKey]bool)
	var count int
	var totalRSS uint64

	collect := func(root int, markAPI bool) {
		if root <= 0 {
			return
		}
		for pid := range descendantPIDs(procs, []int{root}) {
			ps, ok := procs[pid]
			if !ok || ps.State == 'Z' || !isFFmpegComm(ps.Comm) {
				continue
			}
			k := keyForProc(ps)
			if seen[k] {
				continue
			}
			seen[k] = true
			count++
			totalRSS += rssBytes(ps)
			ticks := ps.UTicks + ps.STicks
			if ticks > m.ffmpegTicks[k] {
				m.ffmpegTicks[k] = ticks
			}
			if markAPI {
				m.seenAPIFfmpeg = true
			} else {
				m.seenWorkerFFmpeg = true
			}
		}
	}
	collect(m.apiPID, true)
	collect(m.workerPID, false)

	if count > m.maxFFmpeg {
		m.maxFFmpeg = count
	}
	if totalRSS > m.ffmpegPeakRSS {
		m.ffmpegPeakRSS = totalRSS
	}
}

func (m *procMonitor) Stop() procMetrics {
	m.mu.Lock()
	select {
	case <-m.stopCh:
		// Already stopped.
	default:
		close(m.stopCh)
	}
	m.mu.Unlock()
	<-m.doneCh
	m.sample()

	m.mu.Lock()
	defer m.mu.Unlock()
	out := procMetrics{
		Available:           true,
		FFmpegCpuMs:         0,
		APIPeakRssBytes:     m.apiPeakRSS,
		WorkerPeakRssBytes:  m.workerPeakRSS,
		FFmpegPeakRssBytes:  m.ffmpegPeakRSS,
		MaxConcurrentFFmpeg: m.maxFFmpeg,
		SeenAPIFfmpeg:       m.seenAPIFfmpeg,
		SeenWorkerFfmpeg:    m.seenWorkerFFmpeg,
	}
	if m.apiLastTicks >= m.apiInitTicks {
		out.APICpuMs = ticksToMs(m.apiLastTicks - m.apiInitTicks)
	}
	if m.workerLastTicks >= m.workerInitTicks {
		out.WorkerCpuMs = ticksToMs(m.workerLastTicks - m.workerInitTicks)
	}
	var ffTicks uint64
	for _, t := range m.ffmpegTicks {
		ffTicks += t
	}
	out.FFmpegCpuMs = ticksToMs(ffTicks)
	return out
}

// SurvivingFFmpeg counts ffmpeg process instances this monitor saw that are
// still alive, matched by pid and start time so a reused pid is not counted.
// Call it after the server process has exited.
func (m *procMonitor) SurvivingFFmpeg() int {
	m.mu.Lock()
	keys := make([]procKey, 0, len(m.ffmpegTicks))
	for k := range m.ffmpegTicks {
		keys = append(keys, k)
	}
	m.mu.Unlock()
	if len(keys) == 0 {
		return 0
	}
	procs := scanProcs()
	alive := 0
	for _, k := range keys {
		ps, ok := procs[k.PID]
		if ok && ps.State != 'Z' && ps.StartTicks == k.StartTicks {
			alive++
		}
	}
	return alive
}

// countFFmpegDescendants counts live ffmpeg descendants of roots right now.
func countFFmpegDescendants(roots []int) int {
	procs := scanProcs()
	if len(procs) == 0 {
		return 0
	}
	desc := descendantPIDs(procs, roots)
	count := 0
	for pid := range desc {
		if ps, ok := procs[pid]; ok && ps.State != 'Z' && isFFmpegComm(ps.Comm) {
			count++
		}
	}
	return count
}
