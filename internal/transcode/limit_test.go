package transcode

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// stoppingJobs collects session IDs reported through SetOnStopped.
func stoppingJobs() (func(string), func() []string) {
	var mu sync.Mutex
	var ids []string
	return func(id string) {
			mu.Lock()
			ids = append(ids, id)
			mu.Unlock()
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			out := make([]string, len(ids))
			copy(out, ids)
			return out
		}
}

func waitStopped(t *testing.T, seen func() []string, want string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		for _, id := range seen() {
			if id == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %q was not reported stopped; got %v", want, seen())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStopReportsTheJobStopped(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	script := writeFakeFFmpegBash(t, t.TempDir(), sh, 0, 30*time.Second)
	m := New(Config{FFmpegPath: script, WorkDir: t.TempDir(), IdleKillAfter: -1})
	report, seen := stoppingJobs()
	m.SetOnStopped(report)
	if _, err := m.Start(context.Background(), "sess-stop", testRequest()); err != nil {
		t.Fatal(err)
	}
	m.Stop("sess-stop")
	waitStopped(t, seen, "sess-stop", time.Second)
	m.Stop("sess-stop")
	time.Sleep(50 * time.Millisecond)
	if got := seen(); len(got) != 1 || got[0] != "sess-stop" {
		t.Fatalf("stopped callbacks = %v, want one sess-stop", got)
	}
}

func TestIdleKillReportsTheJobStopped(t *testing.T) {
	m, _ := idleManager(t, 200*time.Millisecond)
	report, seen := stoppingJobs()
	m.SetOnStopped(report)
	if _, err := m.Start(context.Background(), "sess-idle-report", testRequest()); err != nil {
		t.Fatal(err)
	}
	waitGone(t, m, "sess-idle-report", 3*time.Second)
	waitStopped(t, seen, "sess-idle-report", time.Second)
}

func TestMaxConcurrentJobsEvictsTheOldestUntouched(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	script := writeFakeFFmpegBash(t, t.TempDir(), sh, 0, 30*time.Second)
	work := t.TempDir()
	m := New(Config{FFmpegPath: script, WorkDir: work, IdleKillAfter: -1, MaxConcurrentJobs: 2})
	report, seen := stoppingJobs()
	m.SetOnStopped(report)

	j1, err := m.Start(context.Background(), "s-one", testRequest())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	j2, err := m.Start(context.Background(), "s-two", testRequest())
	if err != nil {
		t.Fatal(err)
	}
	// The first client keeps asking: it is the most recently touched and must
	// survive; the second session's job is the oldest untouched one.
	j1.Touch()
	time.Sleep(30 * time.Millisecond)
	if _, err := m.Start(context.Background(), "s-three", testRequest()); err != nil {
		t.Fatal(err)
	}
	defer m.Stop("s-one")
	defer m.Stop("s-three")
	if _, ok := m.Get("s-one"); !ok {
		t.Fatal("the recently touched job was evicted")
	}
	if _, ok := m.Get("s-two"); ok {
		t.Fatal("the oldest untouched job survived over the cap")
	}
	if _, ok := m.Get("s-three"); !ok {
		t.Fatal("the new job was evicted")
	}
	if _, err := os.Stat(j2.Dir()); !os.IsNotExist(err) {
		t.Fatalf("evicted job dir %s still exists", j2.Dir())
	}
	deadline := time.Now().Add(2 * time.Second)
	for !j2.Done() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !j2.Done() {
		t.Fatal("evicted job's process is still running")
	}
	waitStopped(t, seen, "s-two", time.Second)
	if _, ok := m.Get("s-three"); !ok {
		t.Fatal("s-three missing")
	}
	if got := m.cfg.maxConcurrentJobs(); got != 2 {
		t.Fatalf("maxConcurrentJobs() = %d, want 2", got)
	}
}

func TestMaxConcurrentJobsDefaultsToEight(t *testing.T) {
	if got := (Config{}).maxConcurrentJobs(); got != 8 {
		t.Fatalf("default max concurrent jobs = %d, want 8", got)
	}
	if got := (Config{MaxConcurrentJobs: 3}).maxConcurrentJobs(); got != 3 {
		t.Fatalf("configured max concurrent jobs = %d, want 3", got)
	}
	if got := (Config{MaxConcurrentJobs: -1}).maxConcurrentJobs(); got != -1 {
		t.Fatalf("negative max concurrent jobs = %d, want -1 (unlimited)", got)
	}
}
