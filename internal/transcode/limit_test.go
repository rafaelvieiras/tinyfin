package transcode

import (
	"context"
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
