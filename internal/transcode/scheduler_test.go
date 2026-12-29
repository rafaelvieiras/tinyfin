package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

func schedulerScript(t *testing.T, body string) string {
	t.Helper()
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-ffmpeg.sh")
	script := "#!" + sh + "\nlast=\"${!#}\"\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTestScheduler(t *testing.T, script string, cpu int, maxPerUser int, queueTimeout time.Duration) (*Scheduler, *telemetry.Recorder) {
	t.Helper()
	m := New(Config{FFmpegPath: script, WorkDir: t.TempDir(), IdleKillAfter: -1})
	w := NewLocalWorker("local", m, Capacity{CPU: cpu})
	rec := telemetry.NewRecorder(64)
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{w},
		MaxPerUser:   maxPerUser,
		QueueTimeout: queueTimeout,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		Telemetry:    rec,
		LocalManager: m,
	})
	t.Cleanup(s.Close)
	return s, rec
}

func waitSnapshot(t *testing.T, rec *telemetry.Recorder, cond func(telemetry.Snapshot) bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if cond(rec.Snapshot()) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; snapshot=%+v", what, rec.Snapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSchedulerFairQueueAndCapacity(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	s, rec := newTestScheduler(t, script, 1, -1, 2*time.Second)

	if _, err := s.StartFor(context.Background(), JobSpec{Key: "a", Owner: "alice", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 3)
	queue := func(key, owner string) {
		go func() {
			if _, err := s.StartFor(context.Background(), JobSpec{Key: key, Owner: owner, Request: testRequest()}); err == nil {
				started <- key
			}
		}()
	}
	queue("b", "alice")
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 1
	}, "b queued")
	queue("c", "alice")
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 2
	}, "c queued")
	queue("d", "bob")
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 3
	}, "three queued jobs")

	s.Stop("a")
	if key := waitStarted(t, started); key != "b" {
		t.Fatalf("first started = %q, want b", key)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 2 &&
			sn.Gauges[string(telemetry.MetricTranscodeRunning)] == 1
	}, "b running and two queued")
	s.Stop("b")
	if key := waitStarted(t, started); key != "d" {
		t.Fatalf("second started = %q, want d (round-robin fairness)", key)
	}
	select {
	case key := <-started:
		t.Fatalf("job %q started before d was stopped; alice must not starve bob", key)
	case <-time.After(80 * time.Millisecond):
	}
	s.Stop("d")
	if key := waitStarted(t, started); key != "c" {
		t.Fatalf("third started = %q, want c", key)
	}
	s.Stop("c")
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeRunning)] == 0 &&
			sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 0
	}, "queues drained")
	snap := rec.Snapshot()
	if snap.EventCounts[string(telemetry.EventTranscodeQueued)] < 4 ||
		snap.EventCounts[string(telemetry.EventTranscodeStarted)] < 3 ||
		snap.EventCounts[string(telemetry.EventTranscodeStopped)] < 3 {
		t.Fatalf("event counts = %+v", snap.EventCounts)
	}
	if snap.Histograms[string(telemetry.MetricTranscodeWaitMS)].Count < 3 {
		t.Fatalf("wait histogram = %+v", snap.Histograms[string(telemetry.MetricTranscodeWaitMS)])
	}
	if snap.Gauges[string(telemetry.MetricTranscodeRunning)] != 0 ||
		snap.Gauges[string(telemetry.MetricTranscodeQueued)] != 0 {
		t.Fatalf("gauges = %+v", snap.Gauges)
	}
}

func waitStarted(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case key := <-ch:
		return key
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a queued job to start")
		return ""
	}
}

func TestSchedulerPerUserQuota(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	s, _ := newTestScheduler(t, script, 2, 1, 2*time.Second)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "alice-1", Owner: "alice", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "bob-1", Owner: "bob", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 1)
	go func() {
		if _, err := s.StartFor(context.Background(), JobSpec{Key: "alice-2", Owner: "alice", Request: testRequest()}); err == nil {
			started <- "alice-2"
		}
	}()
	select {
	case key := <-started:
		t.Fatalf("%q started while alice was at the per-user quota", key)
	case <-time.After(120 * time.Millisecond):
	}
	s.Stop("alice-1")
	if key := waitStarted(t, started); key != "alice-2" {
		t.Fatalf("started = %q, want alice-2", key)
	}
	s.Stop("alice-2")
	s.Stop("bob-1")
}

func TestSchedulerQueueTimeoutIsBusy(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	s, rec := newTestScheduler(t, script, 1, -1, 60*time.Millisecond)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "occupant", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	_, err := s.StartFor(context.Background(), JobSpec{Key: "waiting", Owner: "v", Request: testRequest()})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("StartFor error = %v, want ErrBusy", err)
	}
	snap := rec.Snapshot()
	if snap.EventCounts[string(telemetry.EventTranscodeRejected)] != 1 {
		t.Fatalf("rejected events = %+v", snap.EventCounts)
	}
	s.Stop("occupant")
}

func TestSchedulerCanceledWaiterLeavesQueue(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	s, rec := newTestScheduler(t, script, 1, -1, 5*time.Second)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "occupant", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := s.StartFor(ctx, JobSpec{Key: "cancel-me", Owner: "v", Request: testRequest()})
		errc <- err
	}()
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 1
	}, "queued job")
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Gauges[string(telemetry.MetricTranscodeQueued)] == 0
	}, "queue empty")
	s.Stop("occupant")
}

func TestSchedulerFinishedAndFailedEventsReleaseCapacity(t *testing.T) {
	okScript := schedulerScript(t, `touch "$last"; exit 0`)
	s, rec := newTestScheduler(t, okScript, 1, -1, time.Second)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "ok", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.EventCounts[string(telemetry.EventTranscodeFinished)] == 1 &&
			sn.Gauges[string(telemetry.MetricTranscodeRunning)] == 0
	}, "finished event and freed capacity")
	if _, ok := s.Get("ok"); !ok {
		t.Fatal("finished job disappeared before its idle window")
	}
	s.Stop("ok")

	failScript := schedulerScript(t, "exit 3")
	s2, rec2 := newTestScheduler(t, failScript, 1, -1, time.Second)
	if _, err := s2.StartFor(context.Background(), JobSpec{Key: "bad", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, rec2, func(sn telemetry.Snapshot) bool {
		return sn.EventCounts[string(telemetry.EventTranscodeFailed)] == 1 &&
			sn.Gauges[string(telemetry.MetricTranscodeRunning)] == 0
	}, "failed event and freed capacity")
}

type failingWorker struct {
	mu      sync.Mutex
	started int
}

func (w *failingWorker) ID() string         { return "broken" }
func (w *failingWorker) Capacity() Capacity { return Capacity{CPU: 4} }
func (w *failingWorker) Start(context.Context, string, Request) (*Job, error) {
	w.mu.Lock()
	w.started++
	w.mu.Unlock()
	return nil, fmt.Errorf("boom")
}
func (w *failingWorker) Stop(string)                   {}
func (w *failingWorker) Healthy(context.Context) error { return nil }

func TestSchedulerStartFailureCountsWorkerError(t *testing.T) {
	rec := telemetry.NewRecorder(16)
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{&failingWorker{}},
		MaxPerUser:   -1,
		QueueTimeout: time.Second,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		Telemetry:    rec,
	})
	t.Cleanup(s.Close)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "fail", Owner: "u", Request: testRequest()}); err == nil {
		t.Fatal("StartFor succeeded on a failing worker")
	}
	snap := rec.Snapshot()
	if snap.Counters[string(telemetry.MetricTranscodeWorkerError)] != 1 {
		t.Fatalf("worker error counter = %+v", snap.Counters)
	}
	if snap.EventCounts[string(telemetry.EventTranscodeFailed)] != 1 {
		t.Fatalf("failed events = %+v", snap.EventCounts)
	}
}

func TestSchedulerIdleReaperStopsAndReports(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	m := New(Config{FFmpegPath: script, WorkDir: t.TempDir(), IdleKillAfter: -1})
	rec := telemetry.NewRecorder(32)
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{NewLocalWorker("local", m, Capacity{CPU: 1})},
		MaxPerUser:   -1,
		QueueTimeout: time.Second,
		IdleAfter:    120 * time.Millisecond,
		PollInterval: 10 * time.Millisecond,
		Telemetry:    rec,
	})
	t.Cleanup(s.Close)
	var mu sync.Mutex
	var stopped []string
	s.AddOnStopped(func(k string) { mu.Lock(); stopped = append(stopped, k); mu.Unlock() })
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "idle", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.EventCounts[string(telemetry.EventTranscodeStopped)] == 1
	}, "idle stop event")
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		n := len(stopped)
		mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("idle stop callback did not fire")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := s.Get("idle"); ok {
		t.Fatal("idle job still tracked")
	}
}

func TestSchedulerRemoteWorkerProtocolAndFiles(t *testing.T) {
	script := schedulerScript(t, `printf 'playlist' > "$last"; printf 'segment-data' > seg_00000.ts; sleep 30`)
	mgr := New(Config{FFmpegPath: script, WorkDir: t.TempDir(), IdleKillAfter: -1})
	mgr.SetOnStopped(nil)
	handler := NewWorkerHandler(WorkerConfig{
		ID:       "w-test",
		Capacity: Capacity{CPU: 2, GPU: 1},
		Secret:   "test-secret",
		Manager:  mgr,
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	// Wrong secret is refused at the protocol edge.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/internal/transcode/v1/capacity", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong-secret capacity status = %d, want 401", resp.StatusCode)
	}

	remote, err := NewRemoteWorker(ts.URL, "test-secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	if remote.ID() != "w-test" || remote.Capacity().CPU != 2 || remote.Capacity().GPU != 1 {
		t.Fatalf("remote worker = %s %+v", remote.ID(), remote.Capacity())
	}
	rec := telemetry.NewRecorder(32)
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{remote},
		MaxPerUser:   -1,
		QueueTimeout: time.Second,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		Telemetry:    rec,
	})
	t.Cleanup(s.Close)

	job, err := s.StartFor(context.Background(), JobSpec{Key: "remote-job", Owner: "u", Request: testRequest()})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Get("remote-job"); !ok || got != job {
		t.Fatal("scheduler Get did not return the remote job")
	}
	// Wait for the worker to write the playlist and segment.
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := job.ReadPlaylist()
		if err == nil {
			if string(data) != "playlist" {
				t.Fatalf("remote playlist = %q, want playlist", data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote playlist never appeared: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !job.FileExists("seg_00000.ts") {
		t.Fatal("remote worker segment not visible through FileExists")
	}
	if size, ok := job.FileSize("seg_00000.ts"); !ok || size != int64(len("segment-data")) {
		t.Fatalf("remote segment FileSize = %d, %v; want %d, true", size, ok, len("segment-data"))
	}
	rw := httptest.NewRecorder()
	rr := httptest.NewRequest(http.MethodGet, "/seg", nil)
	if err := job.ServeFile(rw, rr, "seg_00000.ts"); err != nil {
		t.Fatal(err)
	}
	if rw.Code != http.StatusOK || rw.Body.String() != "segment-data" {
		t.Fatalf("served remote segment = %d %q", rw.Code, rw.Body.String())
	}
	if job.Written("ts") < 0 {
		t.Fatalf("Written = %d, want >= 0", job.Written("ts"))
	}
	job.Touch()
	job.WatchClientPosition(100)
	if job.Done() {
		t.Fatal("remote job unexpectedly done")
	}
	s.Stop("remote-job")
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.EventCounts[string(telemetry.EventTranscodeStopped)] == 1
	}, "remote stop event")
	if _, ok := s.Get("remote-job"); ok {
		t.Fatal("stopped remote job still tracked")
	}
	if _, ok := mgr.Get("remote-job"); ok {
		t.Fatal("stopped remote job still exists on worker")
	}
}

func TestWorkerProtocolRejectsInvalidInputs(t *testing.T) {
	mgr := New(Config{FFmpegPath: "/nonexistent", WorkDir: t.TempDir(), IdleKillAfter: -1})
	h := NewWorkerHandler(WorkerConfig{ID: "w", Capacity: Capacity{CPU: 1}, Secret: "s", Manager: mgr})
	srv := httptest.NewServer(h)
	defer srv.Close()
	for _, tc := range []struct {
		name, method, path, body, secret string
		want                             int
	}{
		{"no auth", http.MethodGet, "/internal/transcode/v1/capacity", "", "", http.StatusUnauthorized},
		{"auth", http.MethodGet, "/internal/transcode/v1/capacity", "", "s", http.StatusOK},
		{"empty start body", http.MethodPost, "/internal/transcode/v1/jobs/k", "   ", "s", http.StatusBadRequest},
		{"unknown job status", http.MethodGet, "/internal/transcode/v1/jobs/nope/status", "", "s", http.StatusNotFound},
		{"unknown job delete", http.MethodDelete, "/internal/transcode/v1/jobs/nope", "", "s", http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, srv.URL+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.secret != "" {
				req.Header.Set("Authorization", "Bearer "+tc.secret)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}

func waitSchedulerSnapshot(t *testing.T, s *Scheduler, cond func(SchedulerSnapshot) bool, what string) SchedulerSnapshot {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		snap := s.Snapshot()
		if cond(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; snapshot=%+v", what, snap)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSchedulerSnapshotIdleAndRunningQueued(t *testing.T) {
	script := schedulerScript(t, "sleep 30")
	s, _ := newTestScheduler(t, script, 1, -1, 2*time.Second)

	idle := s.Snapshot()
	if idle.GeneratedAt.IsZero() || idle.MaxPerUser != -1 {
		t.Fatalf("idle snapshot header = %+v", idle)
	}
	if idle.Workers == nil || idle.Jobs == nil || idle.Queued == nil || idle.Owners == nil {
		t.Fatalf("idle arrays must be non-nil: %+v", idle)
	}
	if len(idle.Workers) != 1 || idle.Workers[0].ID != "local" || idle.Workers[0].Kind != "local" ||
		idle.Workers[0].Capacity.CPU != 1 || idle.Workers[0].Used.CPU != 0 || idle.Workers[0].Reserved.CPU != 0 ||
		idle.Workers[0].RunningJobs != 0 || idle.Workers[0].FinishedJobs != 0 {
		t.Fatalf("idle workers = %+v", idle.Workers)
	}
	if len(idle.Jobs) != 0 || len(idle.Queued) != 0 || len(idle.Owners) != 0 {
		t.Fatalf("idle jobs/queued/owners = %+v %+v %+v", idle.Jobs, idle.Queued, idle.Owners)
	}
	if idle.Summary.Running != 0 || idle.Summary.Queued != 0 || idle.Summary.Tracked != 0 ||
		idle.Summary.Workers != 1 || idle.Summary.MaxPerUser != -1 {
		t.Fatalf("idle summary = %+v", idle.Summary)
	}

	runReq := testRequest()
	runReq.AudioCodec = "aac"
	if _, err := s.StartFor(context.Background(), JobSpec{
		Key: "run-1", Owner: "alice", ItemID: "item-1", Request: runReq,
		TranscodeReasons: []string{"AudioCodecNotSupported"},
	}); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	go func() {
		if _, err := s.StartFor(context.Background(), JobSpec{Key: "queued-1", Owner: "bob", ItemID: "item-2", Request: testRequest()}); err == nil {
			close(started)
		}
	}()
	snap := waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool {
		return sn.Summary.Running == 1 && sn.Summary.Queued == 1
	}, "running and queued")
	if snap.Workers[0].Used.CPU != 1 || snap.Workers[0].Reserved.CPU != 1 || snap.Workers[0].RunningJobs != 1 {
		t.Fatalf("busy worker = %+v", snap.Workers[0])
	}
	if len(snap.Jobs) != 1 || snap.Jobs[0].Key != "run-1" || snap.Jobs[0].Owner != "alice" ||
		snap.Jobs[0].ItemID != "item-1" || snap.Jobs[0].WorkerID != "local" || snap.Jobs[0].State != "running" ||
		snap.Jobs[0].Cost.CPU != 1 || snap.Jobs[0].FinishedAt != nil || snap.Jobs[0].WaitMS < 0 || snap.Jobs[0].RunMS < 0 ||
		snap.Jobs[0].VideoCodec != "copy" || snap.Jobs[0].AudioCodec != "aac" ||
		len(snap.Jobs[0].TranscodeReasons) != 1 || snap.Jobs[0].TranscodeReasons[0] != "AudioCodecNotSupported" {
		t.Fatalf("running job = %+v", snap.Jobs)
	}
	if len(snap.Queued) != 1 || snap.Queued[0].Key != "queued-1" || snap.Queued[0].Owner != "bob" ||
		snap.Queued[0].State != "queued" || snap.Queued[0].WorkerID != "" || snap.Queued[0].WaitMS < 0 {
		t.Fatalf("queued job = %+v", snap.Queued)
	}
	if len(snap.Owners) != 2 {
		t.Fatalf("owners = %+v", snap.Owners)
	}
	byOwner := map[string]OwnerSnapshot{}
	for _, o := range snap.Owners {
		byOwner[o.Owner] = o
	}
	if byOwner["alice"].Active != 1 || byOwner["alice"].Queued != 0 ||
		byOwner["bob"].Active != 0 || byOwner["bob"].Queued != 1 ||
		byOwner["alice"].Quota != -1 {
		t.Fatalf("owner accounting = %+v", byOwner)
	}
	if snap.Summary.Tracked != 1 || snap.Summary.Owners != 2 || snap.Summary.Starting != 0 || snap.Summary.FinishedHeld != 0 {
		t.Fatalf("summary = %+v", snap.Summary)
	}

	s.Stop("run-1")
	if snap := waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool {
		return sn.Summary.Running == 1 && sn.Summary.Queued == 0 && len(sn.Jobs) == 1 && sn.Jobs[0].Key == "queued-1"
	}, "queued job admitted after stop"); snap.Jobs[0].Owner != "bob" {
		t.Fatalf("admitted job = %+v", snap.Jobs)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("queued StartFor did not return")
	}
	s.Stop("queued-1")
	waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool {
		return sn.Summary.Tracked == 0 && sn.Summary.Running == 0 && len(sn.Owners) == 0
	}, "idle after stops")
}

func TestSchedulerSnapshotFinishedHeldAndReleadsCapacity(t *testing.T) {
	script := schedulerScript(t, `touch "$last"; exit 0`)
	s, _ := newTestScheduler(t, script, 1, -1, time.Second)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "done-1", Owner: "u", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	snap := waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool {
		return sn.Summary.FinishedHeld == 1
	}, "finished-held job")
	if snap.Workers[0].Used.CPU != 0 || snap.Workers[0].Reserved.CPU != 0 ||
		snap.Workers[0].RunningJobs != 0 || snap.Workers[0].FinishedJobs != 1 {
		t.Fatalf("worker after finish = %+v", snap.Workers[0])
	}
	if len(snap.Jobs) != 1 || snap.Jobs[0].State != "finished" || snap.Jobs[0].FinishedAt == nil ||
		snap.Jobs[0].RunMS < 0 || snap.Jobs[0].WaitMS < 0 {
		t.Fatalf("finished job = %+v", snap.Jobs)
	}
	if snap.Summary.Running != 0 || snap.Summary.Tracked != 1 || len(snap.Owners) != 0 {
		t.Fatalf("finished summary = %+v owners=%+v", snap.Summary, snap.Owners)
	}
	s.Stop("done-1")
	waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool { return sn.Summary.Tracked == 0 }, "finished job stopped")
}

func TestSchedulerSnapshotConsistentUnderLoad(t *testing.T) {
	script := schedulerScript(t, "sleep 0.02")
	m := New(Config{FFmpegPath: script, WorkDir: t.TempDir(), IdleKillAfter: -1})
	rec := telemetry.NewRecorder(64)
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{NewLocalWorker("local", m, Capacity{CPU: 2, GPU: 1})},
		MaxPerUser:   2,
		QueueTimeout: 2 * time.Second,
		IdleAfter:    -1,
		PollInterval: 5 * time.Millisecond,
		Telemetry:    rec,
		LocalManager: m,
	})
	t.Cleanup(s.Close)

	const workers = 6
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			key := fmt.Sprintf("load-%d", i)
			owner := "alice"
			if i%2 == 1 {
				owner = "bob"
			}
			if _, err := s.StartFor(context.Background(), JobSpec{Key: key, Owner: owner, Request: testRequest()}); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
			s.Stop(key)
		}(i)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	for {
		select {
		case <-done:
			goto verifyIdle
		default:
		}
		snap := s.Snapshot()
		if snap.Summary.Tracked != len(snap.Jobs) || snap.Summary.Owners != len(snap.Owners) || snap.Summary.Workers != len(snap.Workers) {
			t.Fatalf("summary disagrees with arrays: %+v", snap)
		}
		running, finished, queued, starting := 0, 0, 0, 0
		runningByWorker := map[string]int{}
		runningByOwner := map[string]int{}
		for _, j := range snap.Jobs {
			switch j.State {
			case "running":
				running++
				runningByWorker[j.WorkerID]++
				runningByOwner[j.Owner]++
			case "finished":
				finished++
			}
		}
		for _, q := range snap.Queued {
			switch q.State {
			case "queued":
				queued++
			case "starting":
				starting++
				if q.WorkerID == "" {
					t.Fatalf("starting waiter without worker: %+v", q)
				}
				runningByOwner[q.Owner]++
			}
		}
		if snap.Summary.Running != running || snap.Summary.FinishedHeld != finished ||
			snap.Summary.Queued != queued || snap.Summary.Starting != starting {
			t.Fatalf("summary counters disagree with rows: %+v running=%d finished=%d queued=%d starting=%d", snap, running, finished, queued, starting)
		}
		for _, o := range snap.Owners {
			if o.Active != runningByOwner[o.Owner] {
				t.Fatalf("owner active disagrees with jobs: %+v runningByOwner=%v", o, runningByOwner)
			}
			if o.Active < 0 || o.Queued < 0 {
				t.Fatalf("negative owner counts: %+v", o)
			}
		}
		for _, w := range snap.Workers {
			if w.Used.CPU < 0 || w.Used.GPU < 0 || w.Reserved.CPU < 0 || w.Reserved.GPU < 0 {
				t.Fatalf("negative worker usage: %+v", w)
			}
			if w.Used.CPU > w.Reserved.CPU || w.Used.GPU > w.Reserved.GPU {
				t.Fatalf("worker used exceeds reserved: %+v", w)
			}
			if w.Capacity.CPU >= 0 && w.Reserved.CPU > w.Capacity.CPU {
				t.Fatalf("worker reserved exceeds capacity: %+v", w)
			}
			if w.RunningJobs != runningByWorker[w.ID] {
				t.Fatalf("worker running jobs %d disagrees with rows %d: %+v", w.RunningJobs, runningByWorker[w.ID], w)
			}
		}
		time.Sleep(time.Millisecond)
	}

verifyIdle:
	waitSchedulerSnapshot(t, s, func(sn SchedulerSnapshot) bool {
		return sn.Summary.Tracked == 0 && sn.Summary.Running == 0 && sn.Workers[0].Used.CPU == 0 && sn.Workers[0].Reserved.CPU == 0
	}, "idle snapshot after load")
}

// holdingWorker keeps admitted jobs in the running state without spawning a
// subprocess, so GPU-capacity tests can assert admission and reservations
// directly.
type holdingWorker struct {
	cap    Capacity
	mu     sync.Mutex
	starts int
}

func (w *holdingWorker) ID() string         { return "holding" }
func (w *holdingWorker) Capacity() Capacity { return w.cap }
func (w *holdingWorker) Start(context.Context, string, Request) (*Job, error) {
	w.mu.Lock()
	w.starts++
	w.mu.Unlock()
	return &Job{}, nil
}
func (w *holdingWorker) Stop(string)                   {}
func (w *holdingWorker) Healthy(context.Context) error { return nil }

func TestSchedulerChargesGPUForHardwareJobs(t *testing.T) {
	worker := &holdingWorker{cap: Capacity{CPU: 4, GPU: 1}}
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{worker},
		MaxPerUser:   -1,
		QueueTimeout: 80 * time.Millisecond,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
	})
	t.Cleanup(s.Close)
	hw := hardwareEncodeRequest("nvenc", "h264")
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "hw1", Owner: "u1", Request: hw}); err != nil {
		t.Fatalf("first hardware job: %v", err)
	}
	snap := s.Snapshot()
	if len(snap.Jobs) != 1 || snap.Jobs[0].Cost != (Cost{CPU: 1, GPU: 1}) {
		t.Fatalf("job cost = %+v, want CPU 1 GPU 1", snap.Jobs)
	}
	if len(snap.Workers) != 1 || snap.Workers[0].Used.GPU != 1 {
		t.Fatalf("worker used GPU = %+v, want 1", snap.Workers)
	}
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "hw2", Owner: "u2", Request: hw}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second hardware job error = %v, want ErrBusy", err)
	}
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "sw", Owner: "u3", Request: testRequest()}); err != nil {
		t.Fatalf("software job should not need the GPU slot: %v", err)
	}
	s.Stop("hw1")
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "hw2", Owner: "u2", Request: hw}); err != nil {
		t.Fatalf("hardware job after GPU release: %v", err)
	}
}

func TestSchedulerZeroGPUCapacityKeepsLegacyAdmission(t *testing.T) {
	worker := &holdingWorker{cap: Capacity{CPU: 4, GPU: 0}}
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{worker},
		MaxPerUser:   -1,
		QueueTimeout: 80 * time.Millisecond,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
	})
	t.Cleanup(s.Close)
	hw := hardwareEncodeRequest("nvenc", "h264")
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "hw1", Owner: "u1", Request: hw}); err != nil {
		t.Fatalf("first hardware job with no GPU budget: %v", err)
	}
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "hw2", Owner: "u2", Request: hw}); err != nil {
		t.Fatalf("second hardware job with no GPU budget: %v", err)
	}
	for _, job := range s.Snapshot().Jobs {
		if job.Cost != (Cost{CPU: 1, GPU: 0}) {
			t.Fatalf("job cost = %+v, want CPU 1 GPU 0 when GPU accounting is off", job.Cost)
		}
	}
}

func TestSchedulerObservesRunHistogram(t *testing.T) {
	script := schedulerScript(t, "exit 0")
	s, rec := newTestScheduler(t, script, 1, -1, time.Second)
	if _, err := s.StartFor(context.Background(), JobSpec{Key: "run-hist", Owner: "alice", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.Histograms[string(telemetry.MetricTranscodeRunMS)].Count >= 1
	}, "run histogram observed")
	h := rec.Snapshot().Histograms[string(telemetry.MetricTranscodeRunMS)]
	if h.Count < 1 || len(h.Buckets) == 0 || len(h.Counts) != len(h.Buckets)+1 {
		t.Fatalf("run histogram = %+v", h)
	}
}
