package transcode

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

type historyCapture struct {
	mu     sync.Mutex
	events []HistoryEvent
}

func (c *historyCapture) add(ev HistoryEvent) {
	c.mu.Lock()
	c.events = append(c.events, ev)
	c.mu.Unlock()
}

func (c *historyCapture) snapshot() []HistoryEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]HistoryEvent(nil), c.events...)
}

func TestSchedulerHistoryLifecycleEvents(t *testing.T) {
	capture := &historyCapture{}
	worker := &holdingWorker{cap: Capacity{CPU: 2}}
	s := NewScheduler(SchedulerConfig{
		Workers:      []Worker{worker},
		MaxPerUser:   -1,
		QueueTimeout: 80 * time.Millisecond,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		OnHistory:    []func(HistoryEvent){capture.add},
	})
	t.Cleanup(s.Close)

	spec := JobSpec{Key: "hist-1", Owner: "alice", DeviceID: "dev-1", ItemID: "item-1",
		TranscodeReasons: []string{"AudioCodecNotSupported"}, Request: testRequest()}
	if _, err := s.StartFor(context.Background(), spec); err != nil {
		t.Fatalf("StartFor: %v", err)
	}
	s.Stop("hist-1")

	events := capture.snapshot()
	states := make([]string, 0, len(events))
	for _, ev := range events {
		states = append(states, ev.State)
	}
	want := []string{"queued", "started", "stopped"}
	if len(states) != len(want) {
		t.Fatalf("history states = %v, want %v", states, want)
	}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("history states = %v, want %v", states, want)
		}
	}
	started := events[1]
	if started.WorkerID != "holding" || started.Owner != "alice" || started.ItemID != "item-1" ||
		started.DeviceID != "dev-1" || started.Cost.CPU != 1 || started.StartedAt.IsZero() ||
		len(started.TranscodeReasons) != 1 || started.TranscodeReasons[0] != "AudioCodecNotSupported" {
		t.Fatalf("started history event = %+v", started)
	}
	stopped := events[2]
	if stopped.FinishedAt.IsZero() || stopped.RunMS < 0 || stopped.WaitMS < 0 {
		t.Fatalf("stopped history event = %+v", stopped)
	}

	// A queued request that times out is recorded as rejected.
	worker2 := &holdingWorker{cap: Capacity{CPU: 1}}
	capture2 := &historyCapture{}
	s2 := NewScheduler(SchedulerConfig{
		Workers:      []Worker{worker2},
		MaxPerUser:   -1,
		QueueTimeout: 30 * time.Millisecond,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		OnHistory:    []func(HistoryEvent){capture2.add},
	})
	t.Cleanup(s2.Close)
	if _, err := s2.StartFor(context.Background(), JobSpec{Key: "occupy", Owner: "u1", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.StartFor(context.Background(), JobSpec{Key: "reject", Owner: "u2", Request: testRequest()}); err == nil {
		t.Fatal("queued request unexpectedly admitted")
	}
	gotRejected := false
	for _, ev := range capture2.snapshot() {
		if ev.Key == "reject" && ev.State == "rejected" && ev.Reason == "timeout" {
			gotRejected = true
		}
	}
	if !gotRejected {
		t.Fatalf("history events = %+v, want rejected timeout for reject", capture2.snapshot())
	}

	// A worker start failure is recorded as failed.
	capture3 := &historyCapture{}
	s3 := NewScheduler(SchedulerConfig{
		Workers:      []Worker{&failingWorker{}},
		MaxPerUser:   -1,
		QueueTimeout: time.Second,
		IdleAfter:    -1,
		PollInterval: 10 * time.Millisecond,
		OnHistory:    []func(HistoryEvent){capture3.add},
	})
	t.Cleanup(s3.Close)
	if _, err := s3.StartFor(context.Background(), JobSpec{Key: "failhist", Owner: "u3", Request: testRequest()}); err == nil {
		t.Fatal("StartFor succeeded on failing worker")
	}
	foundFailed := false
	for _, ev := range capture3.snapshot() {
		if ev.Key == "failhist" && ev.State == "failed" && ev.WorkerID == "broken" && ev.Reason != "" {
			foundFailed = true
		}
	}
	if !foundFailed {
		t.Fatalf("history events = %+v, want failed for failhist", capture3.snapshot())
	}

	// A finished job's cleanup stop does not overwrite its terminal history.
	script := schedulerScript(t, "exit 0")
	s4, rec := newTestScheduler(t, script, 1, -1, time.Second)
	capture4 := &historyCapture{}
	s4.AddOnHistory(capture4.add)
	if _, err := s4.StartFor(context.Background(), JobSpec{Key: "done-hist", Owner: "u4", Request: testRequest()}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, rec, func(sn telemetry.Snapshot) bool {
		return sn.EventCounts[string(telemetry.EventTranscodeFinished)] == 1
	}, "finished event")
	s4.Stop("done-hist")
	last := HistoryEvent{}
	for _, ev := range capture4.snapshot() {
		if ev.Key == "done-hist" {
			last = ev
		}
	}
	if last.State != "finished" {
		t.Fatalf("terminal history state = %q, want finished (events %+v)", last.State, capture4.snapshot())
	}
}
