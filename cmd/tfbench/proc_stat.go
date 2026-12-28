package main

import (
	"fmt"
	"strconv"
	"strings"
)

// procStat is the subset of a Linux /proc/<pid>/stat line the benchmark
// monitor needs. The parser is platform-independent so it is unit-testable
// without /proc.
type procStat struct {
	PID        int
	PPID       int
	Comm       string
	State      byte
	UTicks     uint64
	STicks     uint64
	RSSPages   int64
	StartTicks uint64
}

// parseProcStat parses one /proc/<pid>/stat line. The comm field is enclosed
// in parentheses and may itself contain spaces or parentheses, so the parser
// splits on the last ')' rather than a fixed number of fields.
func parseProcStat(data []byte) (procStat, error) {
	var out procStat
	line := strings.TrimSpace(string(data))
	open := strings.IndexByte(line, '(')
	closeIdx := strings.LastIndexByte(line, ')')
	if open <= 0 || closeIdx <= open || closeIdx+2 >= len(line) {
		return out, fmt.Errorf("proc stat: malformed line")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line[:open]))
	if err != nil {
		return out, fmt.Errorf("proc stat: pid: %w", err)
	}
	out.PID = pid
	out.Comm = line[open+1 : closeIdx]
	rest := strings.Fields(line[closeIdx+1:])
	// rest[0] is field 3 (state); indices below are zero-based in rest, so
	// field N is rest[N-3].
	if len(rest) < 22 {
		return out, fmt.Errorf("proc stat: only %d fields after comm", len(rest))
	}
	if len(rest[0]) == 0 {
		return out, fmt.Errorf("proc stat: empty state")
	}
	out.State = rest[0][0]
	ppid, err := strconv.Atoi(rest[1])
	if err != nil {
		return out, fmt.Errorf("proc stat: ppid: %w", err)
	}
	out.PPID = ppid
	utime, err := strconv.ParseUint(rest[11], 10, 64)
	if err != nil {
		return out, fmt.Errorf("proc stat: utime: %w", err)
	}
	stime, err := strconv.ParseUint(rest[12], 10, 64)
	if err != nil {
		return out, fmt.Errorf("proc stat: stime: %w", err)
	}
	out.UTicks, out.STicks = utime, stime
	start, err := strconv.ParseUint(rest[19], 10, 64)
	if err != nil {
		return out, fmt.Errorf("proc stat: starttime: %w", err)
	}
	out.StartTicks = start
	rss, err := strconv.ParseInt(rest[21], 10, 64)
	if err != nil {
		return out, fmt.Errorf("proc stat: rss: %w", err)
	}
	out.RSSPages = rss
	return out, nil
}

// isFFmpegComm reports whether a process comm identifies an ffmpeg child.
// Linux comm is truncated to 15 bytes, so matching the substring is enough
// for both "ffmpeg" and longer wrapper names; ffprobe does not match.
func isFFmpegComm(comm string) bool {
	return strings.Contains(strings.ToLower(comm), "ffmpeg")
}

// descendantPIDs returns all descendants of roots (excluding the roots
// themselves) according to the PPID relation in procs. A synthetic process
// tree makes this helper testable without touching /proc.
func descendantPIDs(procs map[int]procStat, roots []int) map[int]bool {
	children := make(map[int][]int, len(procs))
	for pid, ps := range procs {
		children[ps.PPID] = append(children[ps.PPID], pid)
	}
	out := make(map[int]bool)
	var walk func(int)
	walk = func(pid int) {
		for _, ch := range children[pid] {
			if ch == pid || out[ch] {
				continue
			}
			out[ch] = true
			walk(ch)
		}
	}
	for _, r := range roots {
		if r > 0 {
			walk(r)
		}
	}
	return out
}

// procKey identifies a process instance across PID reuse.
type procKey struct {
	PID        int
	StartTicks uint64
}

func keyForProc(ps procStat) procKey {
	return procKey{PID: ps.PID, StartTicks: ps.StartTicks}
}

// procMetrics is the monitor's raw result before it is merged into Metrics.
type procMetrics struct {
	Available           bool
	APICpuMs            float64
	WorkerCpuMs         float64
	FFmpegCpuMs         float64
	APIPeakRssBytes     uint64
	WorkerPeakRssBytes  uint64
	FFmpegPeakRssBytes  uint64
	MaxConcurrentFFmpeg int
	SeenAPIFfmpeg       bool
	SeenWorkerFfmpeg    bool
}

// linuxClockTicks is USER_HZ, the unit /proc/<pid>/stat utime/stime are in.
// It is 100 on every mainstream Linux ABI; using the constant avoids a cgo or
// external binary dependency for a monitoring-only metric.
const linuxClockTicks = 100.0

func ticksToMs(ticks uint64) float64 {
	return float64(ticks) * 1000.0 / linuxClockTicks
}
