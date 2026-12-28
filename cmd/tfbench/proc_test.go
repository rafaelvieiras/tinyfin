package main

import (
	"os"
	"testing"
)

func TestParseProcStat(t *testing.T) {
	// Realistic layout: pid (comm) state ppid ... utime stime ... starttime vsize rss
	line := "4321 (ffmpeg worker) S 100 4321 4321 0 -1 4194304 1000 0 0 0 15 25 0 0 20 0 1 0 12345 1000000 500 18446744073709551615"
	ps, err := parseProcStat([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	if ps.PID != 4321 || ps.Comm != "ffmpeg worker" || ps.PPID != 100 || ps.State != 'S' {
		t.Fatalf("parsed = %+v", ps)
	}
	if ps.UTicks != 15 || ps.STicks != 25 {
		t.Errorf("cpu ticks = %d/%d, want 15/25", ps.UTicks, ps.STicks)
	}
	if ps.StartTicks != 12345 {
		t.Errorf("start = %d, want 12345", ps.StartTicks)
	}
	if ps.RSSPages != 500 {
		t.Errorf("rss = %d, want 500", ps.RSSPages)
	}
	if _, err := parseProcStat([]byte("bad line")); err == nil {
		t.Error("malformed stat should fail")
	}
}

func TestDescendantPIDs(t *testing.T) {
	procs := map[int]procStat{
		1:  {PID: 1, PPID: 0, Comm: "init"},
		10: {PID: 10, PPID: 1, Comm: "tinyfin"},
		11: {PID: 11, PPID: 10, Comm: "ffmpeg"},
		12: {PID: 12, PPID: 11, Comm: "child"},
		20: {PID: 20, PPID: 1, Comm: "worker"},
		21: {PID: 21, PPID: 20, Comm: "ffmpeg"},
		30: {PID: 30, PPID: 1, Comm: "unrelated"},
	}
	got := descendantPIDs(procs, []int{10})
	if !got[11] || !got[12] || got[10] || got[21] || got[30] || len(got) != 2 {
		t.Errorf("descendants of 10 = %v", got)
	}
	all := descendantPIDs(procs, []int{10, 20})
	if !all[11] || !all[12] || !all[21] || len(all) != 3 {
		t.Errorf("descendants of roots = %v", all)
	}
}

func TestIsFFmpegCommAndTicks(t *testing.T) {
	if !isFFmpegComm("ffmpeg") || !isFFmpegComm("/tmp/ffmpeg") || isFFmpegComm("ffprobe") || isFFmpegComm("tinyfin") {
		t.Error("isFFmpegComm classification wrong")
	}
	if got := ticksToMs(100); got != 1000 {
		t.Errorf("ticksToMs(100) = %v, want 1000", got)
	}
}

func TestProcMonitorSelf(t *testing.T) {
	m := startProcMonitor(os.Getpid(), 0)
	pm := m.Stop()
	if !pm.Available {
		t.Skip("process metrics unavailable on this platform")
	}
	if pm.APIPeakRssBytes == 0 {
		t.Error("self peak RSS was not sampled")
	}
	if m.SurvivingFFmpeg() != 0 {
		t.Error("unexpected surviving ffmpeg")
	}
	if n := countFFmpegDescendants([]int{os.Getpid()}); n != 0 {
		t.Errorf("self has %d ffmpeg descendants", n)
	}
}
