package transcode

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// idleManager is a Manager whose jobs sleep in a fake ffmpeg until they are
// killed, with the idle window shrunk to what a test can wait for.
func idleManager(t *testing.T, idle time.Duration) (*Manager, string) {
	t.Helper()
	shPath, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found on $PATH, skipping fake-ffmpeg lifecycle test")
	}
	work := t.TempDir()
	script := writeFakeFFmpegBash(t, t.TempDir(), shPath, 0, time.Minute)
	return New(Config{FFmpegPath: script, WorkDir: work, IdleKillAfter: idle}), work
}

// waitGone waits for sessionID to leave the job map, which the idle watchdog
// does when the window passes.
func waitGone(t *testing.T, m *Manager, sessionID string, within time.Duration) *Job {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if _, ok := m.Get(sessionID); !ok {
			return nil
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %q still registered %s after Start, want it killed by the idle watchdog", sessionID, within)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// A job nobody asks anything from ends once the idle window passes, and its
// directory goes with it: this is what a client that closed the tab, lost the
// network or paused forever would otherwise leave behind (a suspended encoder,
// under the reference's throttling).
func TestIdleJobIsKilledAndItsDirectoryRemoved(t *testing.T) {
	m, _ := idleManager(t, 300*time.Millisecond)
	job, err := m.Start(context.Background(), "sess-idle", testRequest())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	dir := job.Dir()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("job dir %s missing right after Start: %v", dir, err)
	}
	waitGone(t, m, "sess-idle", 3*time.Second)
	// the watchdog leaves the job map before it removes the directory
	// (stopIfCurrent deletes the entry, then teardown removes the dir), so the
	// removal is polled for instead of assumed to have happened by now: a single
	// stat here made the test fail on a runner whose RemoveAll was still busy.
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job dir %s still exists 2s after the idle kill", dir)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// the subprocess is gone too, not left running with no reader
	if !job.Done() {
		deadline := time.Now().Add(2 * time.Second)
		for !job.Done() && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if !job.Done() {
			t.Fatalf("ffmpeg of the idle job is still running after the kill")
		}
	}
}

// A client that keeps asking keeps its job: every request restarts the window,
// so a window of 300 ms and touches every 100 ms never reach it.
func TestIdleJobSurvivesWhileTheClientAsks(t *testing.T) {
	m, _ := idleManager(t, 300*time.Millisecond)
	job, err := m.Start(context.Background(), "sess-live", testRequest())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	for ctx.Err() == nil {
		job.Touch()
		time.Sleep(100 * time.Millisecond)
	}
	if _, ok := m.Get("sess-live"); !ok {
		t.Fatalf("job was killed while the client was still asking for segments")
	}
	// once the client stops, the same window ends it
	waitGone(t, m, "sess-live", 3*time.Second)
}

// The window the server runs with is the reference's 60 seconds unless the
// caller says otherwise.
func TestIdleWindowDefaultsToSixtySeconds(t *testing.T) {
	if got := (Config{}).idleKillAfter(); got != 60*time.Second {
		t.Fatalf("idle window = %v, want 60s", got)
	}
	if got := (Config{IdleKillAfter: 5 * time.Second}).idleKillAfter(); got != 5*time.Second {
		t.Fatalf("idle window = %v, want the configured 5s", got)
	}
}

// A job replaced under the same session ID is not killed by the watchdog of the
// job it replaced: the map holds the new one, and only the current job is torn
// down.
func TestIdleWatchdogLeavesAReplacementJobAlone(t *testing.T) {
	m, _ := idleManager(t, 300*time.Millisecond)
	old, err := m.Start(context.Background(), "sess-replaced", testRequest())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	replacement, err := m.Start(context.Background(), "sess-replaced", testRequest())
	if err != nil {
		t.Fatalf("Start (replacement): %v", err)
	}
	// the replacement touches itself in, as the request that started it would
	replacement.Touch()
	time.Sleep(250 * time.Millisecond)
	if !old.Done() {
		t.Fatalf("the replaced job is still running, want Start to have stopped it")
	}
	cur, ok := m.Get("sess-replaced")
	if !ok || cur != replacement {
		t.Fatalf("Get returned %v, %v; want the replacement job", cur, ok)
	}
	replacement.Touch()
	time.Sleep(150 * time.Millisecond)
	if cur, ok := m.Get("sess-replaced"); !ok || cur != replacement {
		t.Fatalf("the idle watchdog killed the replacement job")
	}
	m.Stop("sess-replaced")
}
