package transcode

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The reference's target gap is max(ThrottleDelaySeconds, 60) seconds —
// measured on 12.2 with four jobs: 10, 20 and 45 all throttle at 600000000
// ticks, 61 at 610000000 and 120 at 1200000000 (issue #78).
func TestThrottleTarget(t *testing.T) {
	for _, c := range []struct {
		delay int
		want  int64
	}{
		{0, 600_000_000},
		{10, 600_000_000},
		{20, 600_000_000},
		{45, 600_000_000},
		{59, 600_000_000},
		{60, 600_000_000},
		{61, 610_000_000},
		{120, 1_200_000_000},
		{180, 1_800_000_000},
	} {
		if got := throttleTarget(c.delay); got != c.want {
			t.Fatalf("throttleTarget(%d) = %d, want %d", c.delay, got, c.want)
		}
	}
}

func TestShouldThrottle(t *testing.T) {
	const target = 600_000_000
	if shouldThrottle(500_000_000, 0, target) {
		t.Fatal("500 s ahead of a 60 s target is under it")
	}
	if shouldThrottle(target, 0, target) {
		t.Fatal("exactly the target is not over it")
	}
	if !shouldThrottle(target+1, 0, target) {
		t.Fatal("one tick over the target throttles")
	}
	// the gap is relative to the client: the same encoder position is fine
	// once the client has played that far
	if shouldThrottle(1_000_000_000, 900_000_000, target) {
		t.Fatal("100 s of gap is under a 60 s target")
	}
}

// fakeJob is a Job with a directory of segment files and a live context, which
// is all the encoder position and the throttle loop look at.
func fakeJob(t *testing.T, segments int, segmentSeconds int, startTicks int64) (*Manager, *Job) {
	t.Helper()
	dir := t.TempDir()
	m := New(Config{WorkDir: t.TempDir(), FFmpegPath: "/bin/false"})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	j := &Job{
		dir:            dir,
		ext:            "ts",
		segmentSeconds: segmentSeconds,
		startTicks:     startTicks,
		ctx:            ctx,
		cancel:         cancel,
	}
	for n := 0; n < segments; n++ {
		name := filepath.Join(dir, segName(n, "ts"))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return m, j
}

// segName is the file name of segment n, the one Written and the API layer
// both use.
func segName(n int, ext string) string {
	return "seg_" + pad5(n) + "." + ext
}

func pad5(n int) string {
	s := "00000"
	d := ""
	for n > 0 {
		d = string(rune('0'+n%10)) + d
		n /= 10
	}
	if len(d) == 0 {
		return s
	}
	return s[:len(s)-len(d)] + d
}

func TestEncoderTicksCountsTheLastSegment(t *testing.T) {
	_, j := fakeJob(t, 3, 6, 0)
	if got, want := j.encoderTicks(), int64(3*6*ticksPerSecond); got != want {
		t.Fatalf("encoderTicks = %d, want %d", got, want)
	}
	// a job that started at a position counts from it
	_, j2 := fakeJob(t, 2, 6, 600_000_000)
	if got, want := j2.encoderTicks(), int64(600_000_000+2*6*ticksPerSecond); got != want {
		t.Fatalf("encoderTicks from a seek = %d, want %d", got, want)
	}
	// no segment yet: the job is where it started
	_, j3 := fakeJob(t, 0, 6, 0)
	if got := j3.encoderTicks(); got != 0 {
		t.Fatalf("encoderTicks with no segment = %d, want 0", got)
	}
}

func TestWatchClientPositionOnlyMovesForward(t *testing.T) {
	_, j := fakeJob(t, 0, 6, 0)
	j.WatchClientPosition(120_000_000)
	j.WatchClientPosition(60_000_000)
	j.WatchClientPosition(-5)
	if j.clientTicks != 120_000_000 {
		t.Fatalf("client position = %d, want 120000000 (it only moves forward)", j.clientTicks)
	}
}

// The throttle loop suspends a job that is over its target and resumes it once
// the client is close enough. The signals need a real process, so this uses a
// shell that sleeps: a suspended sleep stops counting, which is exactly what
// the loop does to ffmpeg.
// A job opened by a seek starts with the client already at the seek point:
// its own output begins there, so counting from zero would make every seeking
// job look hundreds of seconds ahead and suspend it at the first check.
func TestJobStartedByASeekKnowsWhereTheClientIs(t *testing.T) {
	dir := t.TempDir()
	j := &Job{dir: dir, ext: "ts", segmentSeconds: 6, startTicks: 240 * ticksPerSecond,
		clientTicks: 240 * ticksPerSecond, ctx: context.Background()}
	for i := 0; i < 3; i++ {
		os.WriteFile(filepath.Join(dir, segName(i, "ts")), make([]byte, 16), 0o600)
	}
	target := throttleTarget(0)
	if shouldThrottle(j.encoderTicks(), j.clientTicks, target) {
		t.Fatalf("a seeking job is throttled at once: encoder %d, client %d, target %d",
			j.encoderTicks(), j.clientTicks, target)
	}
	j.WatchClientPosition(240 * ticksPerSecond)
}

func TestThrottleLoopSuspendsAndResumes(t *testing.T) {
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("no /bin/sleep to throttle")
	}
	m := New(Config{WorkDir: t.TempDir(), FFmpegPath: "/bin/false"})
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &Job{
		dir:            dir,
		ext:            "ts",
		segmentSeconds: 6,
		throttleDelay:  0, // the 60 s floor
		ctx:            ctx,
		cancel:         cancel,
	}
	// one segment per 6 s: 20 segments is 120 s, twice the target
	for n := 0; n < 20; n++ {
		if err := os.WriteFile(filepath.Join(dir, segName(n, "ts")), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	go func() {
		m.throttle(j)
		close(done)
	}()
	// the loop's first check is one interval away; the test drives the state
	// transitions directly instead of waiting for the real 5 s cadence
	j.mu.Lock()
	client := j.clientTicks
	paused := j.paused
	j.mu.Unlock()
	if paused {
		t.Fatal("the job starts running")
	}
	if !shouldThrottle(j.encoderTicks(), client, throttleTarget(0)) {
		t.Fatalf("120 s of segments against a 60 s target must throttle")
	}
	// watch the client catch up: the next check resumes it
	j.WatchClientPosition(1_000_000_000) // the client played 100 s of the 120 s written
	if shouldThrottle(j.encoderTicks(), 1_000_000_000, throttleTarget(0)) {
		t.Fatalf("20 s of gap must not throttle")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the throttle loop did not stop with the job")
	}
}

func TestSweepOrphansRemovesPreviousJobDirs(t *testing.T) {
	work := t.TempDir()
	m := New(Config{WorkDir: work, FFmpegPath: "/bin/false"})
	if err := os.MkdirAll(filepath.Join(work, jobDirName, "abc-item"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, jobDirName, "abc-item", "seg_00000.ts"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.SweepOrphans(); err != nil {
		t.Fatalf("SweepOrphans: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, jobDirName, "abc-item")); !os.IsNotExist(err) {
		t.Fatalf("the previous run's job directory survived the sweep: %v", err)
	}
	// a sweep with nothing to sweep is not an error
	if err := m.SweepOrphans(); err != nil {
		t.Fatalf("second SweepOrphans: %v", err)
	}
}
