package transcode

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

// ErrBusy reports that no worker capacity could admit a job before the queue
// timeout. The API maps it to 503 instead of stopping another user's stream.
var ErrBusy = errors.New("transcode: busy")

// JobSpec is one scheduler admission request. Request is the transcode worker
// request; Owner groups quotas and fair queuing, and the remaining fields are
// telemetry identifiers (docs/23, docs/24).
type JobSpec struct {
	Key              string
	Owner            string
	DeviceID         string
	PlaySessionID    string
	ItemID           string
	TranscodeReasons []string
	Request          Request
}

// HistoryEvent is one transcode job lifecycle update for persistent history
// (docs/24, D28). The scheduler emits it outside its locks through the
// configured history callbacks; internal/transcode stays independent of
// internal/storage and the API layer persists the record.
type HistoryEvent struct {
	Key              string
	Owner            string
	DeviceID         string
	ItemID           string
	WorkerID         string
	State            string // queued, started, finished, failed, stopped or rejected
	Cost             Cost
	VideoCodec       string
	AudioCodec       string
	TranscodeReasons []string
	Reason           string
	WaitMS           int64
	RunMS            int64
	EnqueuedAt       time.Time
	StartedAt        time.Time
	FinishedAt       time.Time
}

// SchedulerConfig configures the API-side scheduler. Workers is required.
type SchedulerConfig struct {
	Workers      []Worker
	MaxPerUser   int           // 0 -> default 3; negative unlimited
	QueueTimeout time.Duration // 0 -> default 15s
	IdleAfter    time.Duration // 0 -> 60s; negative disables the scheduler reaper (worker watchdog still runs)
	PollInterval time.Duration // 0 -> 250ms
	Telemetry    *telemetry.Recorder
	// LocalManager is the in-process executor kept for key-frame probing and
	// progressive StreamAudio/StreamVideo until those routes move to workers
	// (docs/23 "Known gaps"). It is not a scheduler worker unless wrapped in
	// Workers by the caller.
	LocalManager *Manager
	// OnStopped is called when a tracked job stops or expires (bookkeeping
	// cleanup in the API layer).
	OnStopped []func(string)
	// OnHistory receives transcode lifecycle updates for persistent history
	// (docs/24, D28). Callbacks run outside scheduler locks and must be
	// quick and non-blocking; nil is safe.
	OnHistory []func(HistoryEvent)
}

type workerState struct {
	worker Worker
	cap    Capacity
	used   Cost
}

type waiterState int

const (
	waiterQueued waiterState = iota
	waiterGranted
	waiterStarted
	waiterCancelled
)

type waiter struct {
	spec       JobSpec
	cost       Cost
	enqueued   time.Time
	state      waiterState
	grant      *workerState
	ch         chan struct{}
	cancelled  chan struct{}
	cancelOnce sync.Once
}

func (w *waiter) cancelSignal() {
	w.cancelOnce.Do(func() { close(w.cancelled) })
}

type trackedJob struct {
	spec         JobSpec
	cost         Cost
	worker       *workerState
	handle       *Job
	state        string // "running" while capacity is held, "finished" after ffmpeg exits
	capacityHeld bool
	enqueuedAt   time.Time
	startedAt    time.Time
	finishedAt   time.Time
}

// Scheduler owns worker pools, fair admission, per-user quotas and job
// routing (docs/23-transcode-scheduler.md, D24). It is safe for concurrent
// use.
type Scheduler struct {
	cfg SchedulerConfig

	mu            sync.Mutex
	workers       []*workerState
	gpuBudgeted   bool // at least one worker advertises a non-zero GPU capacity
	nextWorker    int
	tracked       map[string]*trackedJob
	waiting       map[string]*waiter
	queues        map[string][]*waiter
	ownerOrder    []string
	nextOwner     int
	activeByOwner map[string]int
	running       int
	waitingCount  int
	callbacks     []func(string)
	history       []func(HistoryEvent)
	closed        bool
	closeOnce     sync.Once
	stopCh        chan struct{}
	wg            sync.WaitGroup
}

// NewScheduler builds a scheduler and starts its status/idle loop. Call Close
// on shutdown.
func NewScheduler(cfg SchedulerConfig) *Scheduler {
	if len(cfg.Workers) == 0 {
		panic("transcode: scheduler without workers")
	}
	if cfg.MaxPerUser == 0 {
		cfg.MaxPerUser = 3
	}
	if cfg.QueueTimeout == 0 {
		cfg.QueueTimeout = 15 * time.Second
	}
	if cfg.IdleAfter == 0 {
		cfg.IdleAfter = 60 * time.Second
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 250 * time.Millisecond
	}
	s := &Scheduler{
		cfg:           cfg,
		tracked:       make(map[string]*trackedJob),
		waiting:       make(map[string]*waiter),
		queues:        make(map[string][]*waiter),
		activeByOwner: make(map[string]int),
		callbacks:     append([]func(string){}, cfg.OnStopped...),
		history:       append([]func(HistoryEvent){}, cfg.OnHistory...),
		stopCh:        make(chan struct{}),
	}
	for _, w := range cfg.Workers {
		cap := w.Capacity()
		if cap.GPU != 0 {
			s.gpuBudgeted = true
		}
		s.workers = append(s.workers, &workerState{worker: w, cap: cap})
		if lw, ok := w.(interface{ AddOnStopped(func(string)) }); ok {
			lw.AddOnStopped(s.onWorkerStopped)
		}
	}
	s.wg.Add(1)
	go s.loop()
	return s
}

func (s *Scheduler) queueTimeout() time.Duration    { return s.cfg.QueueTimeout }
func (s *Scheduler) maxPerUser() int                { return s.cfg.MaxPerUser }
func (s *Scheduler) pollInterval() time.Duration    { return s.cfg.PollInterval }
func (s *Scheduler) telemetry() *telemetry.Recorder { return s.cfg.Telemetry }

// AddOnStopped registers a callback invoked when a job is stopped or expires.
func (s *Scheduler) AddOnStopped(fn func(string)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.callbacks = append(s.callbacks, fn)
	s.mu.Unlock()
}

// SetOnStopped replaces the stop callbacks (compatibility with the local
// Manager API used by older callers).
func (s *Scheduler) SetOnStopped(fn func(string)) {
	s.mu.Lock()
	if fn == nil {
		s.callbacks = nil
	} else {
		s.callbacks = []func(string){fn}
	}
	s.mu.Unlock()
}

// AddOnHistory registers a lifecycle history callback (docs/24, D28).
func (s *Scheduler) AddOnHistory(fn func(HistoryEvent)) {
	if fn == nil {
		return
	}
	s.mu.Lock()
	s.history = append(s.history, fn)
	s.mu.Unlock()
}

func (s *Scheduler) emitHistory(ev HistoryEvent) {
	ev.TranscodeReasons = append([]string(nil), ev.TranscodeReasons...)
	s.mu.Lock()
	cbs := append([]func(HistoryEvent){}, s.history...)
	s.mu.Unlock()
	for _, cb := range cbs {
		cb(ev)
	}
}

func historyEventFromSpec(spec JobSpec, cost Cost, state string, workerID string, enqueued, started, finished time.Time, waitMS, runMS int64, reason string) HistoryEvent {
	return HistoryEvent{
		Key: spec.Key, Owner: spec.Owner, DeviceID: spec.DeviceID, ItemID: spec.ItemID,
		WorkerID: workerID, State: state, Cost: cost,
		VideoCodec: spec.Request.VideoCodec, AudioCodec: spec.Request.AudioCodec,
		TranscodeReasons: append([]string(nil), spec.TranscodeReasons...),
		Reason:           reason, WaitMS: waitMS, RunMS: runMS,
		EnqueuedAt: enqueued, StartedAt: started, FinishedAt: finished,
	}
}

func historyEventFromTracked(t *trackedJob, state, workerID, reason string, finished time.Time) HistoryEvent {
	waitMS := int64(0)
	if !t.startedAt.IsZero() {
		waitMS = nonNegativeMS(t.startedAt.Sub(t.enqueuedAt))
	}
	runMS := int64(0)
	if !t.startedAt.IsZero() && !finished.IsZero() {
		runMS = nonNegativeMS(finished.Sub(t.startedAt))
	}
	return historyEventFromSpec(t.spec, t.cost, state, workerID, t.enqueuedAt, t.startedAt, finished, waitMS, runMS, reason)
}

func (s *Scheduler) emitStoppedCallbacks(keys ...string) {
	s.mu.Lock()
	cbs := append([]func(string){}, s.callbacks...)
	s.mu.Unlock()
	for _, key := range keys {
		for _, cb := range cbs {
			cb(key)
		}
	}
}

// Start is the older signature (no owner metadata). It exists so existing
// callers/tests compile and is equivalent to StartFor with an anonymous owner.
func (s *Scheduler) Start(ctx context.Context, key string, req Request) (*Job, error) {
	return s.StartFor(ctx, JobSpec{Key: key, Request: req})
}

// StartFor admits a job against worker capacity and fair per-owner queues. It
// blocks at most QueueTimeout (or until ctx is done) and returns ErrBusy on
// admission timeout. Active streams are never evicted to admit another job.
func (s *Scheduler) StartFor(ctx context.Context, spec JobSpec) (*Job, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validSessionID(spec.Key); err != nil {
		return nil, err
	}
	if spec.Owner == "" {
		spec.Owner = "anonymous"
	}

	// Replacing the same key frees its reservation before the new request
	// queues (seek, track switch, reconnect).
	s.Stop(spec.Key)

	cost := EstimateCost(spec.Request)
	// A pool with GPU capacity 0 on every worker has no GPU budget
	// configured; keep the pre-GPU-cost admission behaviour instead of
	// rejecting every hardware-capable job (docs/23). Any non-zero GPU
	// capacity, positive or negative unlimited, turns GPU accounting on.
	if cost.GPU > 0 && !s.gpuBudgeted {
		cost.GPU = 0
	}
	w := &waiter{
		spec:      spec,
		cost:      cost,
		enqueued:  time.Now(),
		state:     waiterQueued,
		ch:        make(chan struct{}, 1),
		cancelled: make(chan struct{}),
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fmt.Errorf("transcode: scheduler is closed")
	}
	if _, exists := s.waiting[spec.Key]; exists {
		s.mu.Unlock()
		return nil, fmt.Errorf("transcode: job %q is already queued", spec.Key)
	}
	s.waiting[spec.Key] = w
	s.enqueueLocked(w)
	s.updateGaugesLocked()
	s.mu.Unlock()

	s.mu.Lock()
	s.dispatchLocked()
	s.mu.Unlock()

	s.telemetry().Emit(telemetry.Event{
		Name: telemetry.EventTranscodeQueued, Owner: spec.Owner, DeviceID: spec.DeviceID,
		JobKey: spec.Key, ItemID: spec.ItemID,
	})
	s.emitHistory(historyEventFromSpec(spec, cost, "queued", "", w.enqueued, time.Time{}, time.Time{}, 0, 0, ""))

	timer := time.NewTimer(s.queueTimeout())
	defer timer.Stop()
	select {
	case <-w.ch:
		if ctx.Err() != nil {
			s.abortGrant(w, "canceled")
			return nil, ctx.Err()
		}
		return s.finishStart(w)
	case <-w.cancelled:
		return nil, admissionError(w)
	case <-timer.C:
		s.abortGrant(w, "timeout")
		return nil, fmt.Errorf("%w: admission queue timeout", ErrBusy)
	case <-ctx.Done():
		s.abortGrant(w, "canceled")
		return nil, ctx.Err()
	}
}

func admissionError(w *waiter) error {
	if w.state == waiterCancelled {
		return fmt.Errorf("%w: admission canceled", ErrBusy)
	}
	return ErrBusy
}

func (s *Scheduler) finishStart(w *waiter) (*Job, error) {
	s.mu.Lock()
	if w.state != waiterGranted || w.grant == nil {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: admission canceled", ErrBusy)
	}
	ws := w.grant
	s.mu.Unlock()

	handle, err := ws.worker.Start(context.Background(), w.spec.Key, w.spec.Request)
	if err != nil {
		s.mu.Lock()
		if w.state == waiterGranted {
			s.releaseReservationLocked(ws, w.spec.Owner, w.cost)
			w.state = waiterCancelled
			delete(s.waiting, w.spec.Key)
			s.updateGaugesLocked()
		}
		s.mu.Unlock()
		s.telemetry().Inc(telemetry.MetricTranscodeWorkerError)
		s.telemetry().Emit(telemetry.Event{
			Name: telemetry.EventTranscodeFailed, Owner: w.spec.Owner, DeviceID: w.spec.DeviceID,
			JobKey: w.spec.Key, Worker: ws.worker.ID(), ItemID: w.spec.ItemID, Reason: err.Error(),
		})
		finishedAt := time.Now()
		s.emitHistory(historyEventFromSpec(w.spec, w.cost, "failed", ws.worker.ID(), w.enqueued, time.Time{}, finishedAt,
			nonNegativeMS(finishedAt.Sub(w.enqueued)), 0, err.Error()))
		s.dispatch()
		return nil, err
	}

	s.mu.Lock()
	if w.state != waiterGranted {
		// Stop/timeout won the race while the worker was starting.
		delete(s.waiting, w.spec.Key)
		s.mu.Unlock()
		ws.worker.Stop(w.spec.Key)
		s.telemetry().Emit(telemetry.Event{
			Name: telemetry.EventTranscodeStopped, Owner: w.spec.Owner, JobKey: w.spec.Key,
			Worker: ws.worker.ID(), ItemID: w.spec.ItemID, Reason: "canceled during start",
		})
		finishedAt := time.Now()
		s.emitHistory(historyEventFromSpec(w.spec, w.cost, "stopped", ws.worker.ID(), w.enqueued, time.Time{}, finishedAt,
			nonNegativeMS(finishedAt.Sub(w.enqueued)), 0, "canceled during start"))
		s.dispatch()
		return nil, fmt.Errorf("%w: admission canceled", ErrBusy)
	}
	w.state = waiterStarted
	delete(s.waiting, w.spec.Key)
	completedAt := time.Now()
	s.tracked[w.spec.Key] = &trackedJob{
		spec: w.spec, cost: w.cost, worker: ws, handle: handle,
		state: "running", capacityHeld: true, enqueuedAt: w.enqueued, startedAt: completedAt,
	}
	s.running++
	s.updateGaugesLocked()
	s.mu.Unlock()

	s.telemetry().Observe(telemetry.MetricTranscodeWaitMS, float64(time.Since(w.enqueued).Milliseconds()))
	s.telemetry().Emit(telemetry.Event{
		Name: telemetry.EventTranscodeStarted, Owner: w.spec.Owner, DeviceID: w.spec.DeviceID,
		JobKey: w.spec.Key, Worker: ws.worker.ID(), ItemID: w.spec.ItemID,
		DurationMS: time.Since(w.enqueued).Milliseconds(),
	})
	s.emitHistory(historyEventFromSpec(w.spec, w.cost, "started", ws.worker.ID(), w.enqueued, completedAt, time.Time{},
		nonNegativeMS(completedAt.Sub(w.enqueued)), 0, ""))
	return handle, nil
}

func (s *Scheduler) enqueueLocked(w *waiter) {
	if len(s.queues[w.spec.Owner]) == 0 {
		s.ownerOrder = append(s.ownerOrder, w.spec.Owner)
	}
	s.queues[w.spec.Owner] = append(s.queues[w.spec.Owner], w)
	s.waitingCount++
}

// dispatchLocked grants as many queued jobs as capacity, quota and fairness
// allow. Order is round-robin over owners with queued work, FIFO within one
// owner.
func (s *Scheduler) dispatchLocked() {
	if len(s.ownerOrder) == 0 {
		return
	}
	for {
		granted := false
		n := len(s.ownerOrder)
		for checked := 0; checked < n; checked++ {
			if len(s.ownerOrder) == 0 {
				break
			}
			idx := s.nextOwner % len(s.ownerOrder)
			owner := s.ownerOrder[idx]
			q := s.queues[owner]
			if len(q) == 0 {
				s.removeOwnerLocked(owner)
				continue
			}
			// Owner over the per-user quota: skip to the next owner.
			if s.maxPerUser() >= 0 && s.activeByOwner[owner] >= s.maxPerUser() {
				s.nextOwner = (idx + 1) % len(s.ownerOrder)
				continue
			}
			// Find the first queued request of this owner whose cost fits a worker.
			pick := -1
			var pickWorker *workerState
			for i, w := range q {
				if w.state != waiterQueued {
					continue
				}
				ws := s.pickWorkerLocked(w.cost)
				if ws != nil {
					pick = i
					pickWorker = ws
					break
				}
			}
			if pick < 0 {
				s.nextOwner = (idx + 1) % len(s.ownerOrder)
				continue
			}
			w := q[pick]
			q = append(q[:pick], q[pick+1:]...)
			if len(q) == 0 {
				delete(s.queues, owner)
				s.removeOwnerLocked(owner)
			} else {
				s.queues[owner] = q
				s.nextOwner = (idx + 1) % len(s.ownerOrder)
			}
			w.state = waiterGranted
			w.grant = pickWorker
			s.reserveLocked(pickWorker, owner, w.cost)
			s.waitingCount--
			if s.waitingCount < 0 {
				s.waitingCount = 0
			}
			s.updateGaugesLocked()
			w.ch <- struct{}{}
			granted = true
			break
		}
		if !granted {
			break
		}
	}
}

func (s *Scheduler) removeOwnerLocked(owner string) {
	for i, o := range s.ownerOrder {
		if o == owner {
			s.ownerOrder = append(s.ownerOrder[:i], s.ownerOrder[i+1:]...)
			if len(s.ownerOrder) == 0 {
				s.nextOwner = 0
			} else if s.nextOwner >= len(s.ownerOrder) {
				s.nextOwner = s.nextOwner % len(s.ownerOrder)
			}
			return
		}
	}
}

func (s *Scheduler) pickWorkerLocked(cost Cost) *workerState {
	if len(s.workers) == 0 {
		return nil
	}
	for i := 0; i < len(s.workers); i++ {
		idx := (s.nextWorker + i) % len(s.workers)
		ws := s.workers[idx]
		if fits(Cost{CPU: ws.cap.CPU, GPU: ws.cap.GPU}, ws.used, cost) {
			s.nextWorker = (idx + 1) % len(s.workers)
			return ws
		}
	}
	return nil
}

func fits(cap, used, cost Cost) bool {
	if cap.CPU >= 0 && used.CPU+cost.CPU > cap.CPU {
		return false
	}
	if cap.GPU >= 0 && used.GPU+cost.GPU > cap.GPU {
		return false
	}
	return true
}

func (s *Scheduler) reserveLocked(ws *workerState, owner string, cost Cost) {
	ws.used.CPU += cost.CPU
	ws.used.GPU += cost.GPU
	s.activeByOwner[owner]++
}

func (s *Scheduler) releaseReservationLocked(ws *workerState, owner string, cost Cost) {
	ws.used.CPU -= cost.CPU
	ws.used.GPU -= cost.GPU
	if ws.used.CPU < 0 {
		ws.used.CPU = 0
	}
	if ws.used.GPU < 0 {
		ws.used.GPU = 0
	}
	s.activeByOwner[owner]--
	if s.activeByOwner[owner] <= 0 {
		delete(s.activeByOwner, owner)
	}
}

func (s *Scheduler) updateGaugesLocked() {
	s.telemetry().Gauge(telemetry.MetricTranscodeQueued, float64(s.waitingCount))
	s.telemetry().Gauge(telemetry.MetricTranscodeRunning, float64(s.running))
}

// abortGrant removes a waiter that timed out or was canceled. If dispatch had
// already reserved capacity for it, the reservation is returned and another
// queued job may be admitted.
func (s *Scheduler) abortGrant(w *waiter, reason string) {
	workerID := ""
	s.mu.Lock()
	if w.state == waiterCancelled {
		s.mu.Unlock()
		return
	}
	delete(s.waiting, w.spec.Key)
	if w.state == waiterQueued {
		if q := s.queues[w.spec.Owner]; len(q) > 0 {
			out := q[:0]
			for _, x := range q {
				if x != w {
					out = append(out, x)
				}
			}
			if len(out) == 0 {
				delete(s.queues, w.spec.Owner)
				s.removeOwnerLocked(w.spec.Owner)
			} else {
				s.queues[w.spec.Owner] = out
			}
		}
		s.waitingCount--
		if s.waitingCount < 0 {
			s.waitingCount = 0
		}
	} else if w.state == waiterGranted && w.grant != nil {
		workerID = w.grant.worker.ID()
		s.releaseReservationLocked(w.grant, w.spec.Owner, w.cost)
		w.grant = nil
	}
	w.state = waiterCancelled
	w.cancelSignal()
	s.updateGaugesLocked()
	s.dispatchLocked()
	s.mu.Unlock()
	s.telemetry().Emit(telemetry.Event{
		Name: telemetry.EventTranscodeRejected, Owner: w.spec.Owner, DeviceID: w.spec.DeviceID,
		JobKey: w.spec.Key, ItemID: w.spec.ItemID, Reason: reason,
	})
	finishedAt := time.Now()
	s.emitHistory(historyEventFromSpec(w.spec, w.cost, "rejected", workerID, w.enqueued, time.Time{}, finishedAt,
		nonNegativeMS(finishedAt.Sub(w.enqueued)), 0, reason))
}

func (s *Scheduler) dispatch() {
	s.mu.Lock()
	s.dispatchLocked()
	s.mu.Unlock()
}

// Get returns the job handle for key, if tracked. A finished job (ffmpeg
// exited) remains available until its idle window closes.
func (s *Scheduler) Get(key string) (*Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tracked[key]
	if !ok {
		return nil, false
	}
	return t.handle, true
}

// Stop stops key whether it is running, finished-but-retained, or queued.
// Stopping a key with no job is a no-op.
func (s *Scheduler) Stop(key string) {
	if key == "" {
		return
	}
	var (
		t            *trackedJob
		queued       *waiter
		queuedWorker string
		cb           bool
	)
	s.mu.Lock()
	if q := s.waiting[key]; q != nil {
		delete(s.waiting, key)
		queued = q
		if q.state == waiterQueued {
			if list := s.queues[q.spec.Owner]; len(list) > 0 {
				out := list[:0]
				for _, x := range list {
					if x != q {
						out = append(out, x)
					}
				}
				if len(out) == 0 {
					delete(s.queues, q.spec.Owner)
					s.removeOwnerLocked(q.spec.Owner)
				} else {
					s.queues[q.spec.Owner] = out
				}
			}
			s.waitingCount--
			if s.waitingCount < 0 {
				s.waitingCount = 0
			}
		} else if q.state == waiterGranted && q.grant != nil {
			queuedWorker = q.grant.worker.ID()
			s.releaseReservationLocked(q.grant, q.spec.Owner, q.cost)
			q.grant = nil
		}
		q.state = waiterCancelled
		q.cancelSignal()
	}
	if t0, ok := s.tracked[key]; ok {
		t = t0
		delete(s.tracked, key)
		if t.capacityHeld {
			if t.state == "running" {
				s.running--
				if s.running < 0 {
					s.running = 0
				}
			}
			s.releaseReservationLocked(t.worker, t.spec.Owner, t.cost)
			t.capacityHeld = false
		}
		callback := len(s.callbacks) > 0
		cb = callback
	}
	s.updateGaugesLocked()
	s.dispatchLocked()
	s.mu.Unlock()

	if queued != nil {
		s.telemetry().Emit(telemetry.Event{
			Name: telemetry.EventTranscodeRejected, Owner: queued.spec.Owner, DeviceID: queued.spec.DeviceID,
			JobKey: queued.spec.Key, ItemID: queued.spec.ItemID, Reason: "stopped while queued",
		})
		finishedAt := time.Now()
		s.emitHistory(historyEventFromSpec(queued.spec, queued.cost, "rejected", queuedWorker, queued.enqueued, time.Time{}, finishedAt,
			nonNegativeMS(finishedAt.Sub(queued.enqueued)), 0, "stopped while queued"))
	}
	if t != nil {
		t.worker.worker.Stop(key)
		s.telemetry().Emit(telemetry.Event{
			Name: telemetry.EventTranscodeStopped, Owner: t.spec.Owner, DeviceID: t.spec.DeviceID,
			JobKey: key, Worker: t.worker.worker.ID(), ItemID: t.spec.ItemID, Reason: "stopped",
		})
		if t.state != "finished" {
			s.emitHistory(historyEventFromTracked(t, "stopped", t.worker.worker.ID(), "stopped", time.Now()))
		}
		if cb {
			s.emitStoppedCallbacks(key)
		}
	}
}

// onWorkerStopped handles a worker-side stop (idle watchdog, worker StopAll)
// for a job the scheduler still tracks. Scheduler-initiated Stop removes the
// tracked entry first, so this path does not double-report it.
func (s *Scheduler) onWorkerStopped(key string) {
	s.mu.Lock()
	t, ok := s.tracked[key]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.tracked, key)
	if t.capacityHeld {
		if t.state == "running" {
			s.running--
			if s.running < 0 {
				s.running = 0
			}
		}
		s.releaseReservationLocked(t.worker, t.spec.Owner, t.cost)
		t.capacityHeld = false
	}
	s.updateGaugesLocked()
	s.dispatchLocked()
	s.mu.Unlock()
	s.telemetry().Emit(telemetry.Event{
		Name: telemetry.EventTranscodeStopped, Owner: t.spec.Owner, DeviceID: t.spec.DeviceID,
		JobKey: key, Worker: t.worker.worker.ID(), ItemID: t.spec.ItemID, Reason: "worker cleanup",
	})
	if t.state != "finished" {
		s.emitHistory(historyEventFromTracked(t, "stopped", t.worker.worker.ID(), "worker cleanup", time.Now()))
	}
	s.emitStoppedCallbacks(key)
}

// loop releases capacity of finished jobs, expires idle jobs and drains the
// queue as slots free.
func (s *Scheduler) loop() {
	defer s.wg.Done()
	interval := s.pollInterval()
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.reapOnce()
		}
	}
}

func (s *Scheduler) reapOnce() {
	type snapshot struct {
		key     string
		state   string
		handle  *Job
		tracked *trackedJob
	}
	s.mu.Lock()
	list := make([]snapshot, 0, len(s.tracked))
	for _, t := range s.tracked {
		list = append(list, snapshot{key: t.spec.Key, state: t.state, handle: t.handle, tracked: t})
	}
	idleAfter := s.cfg.IdleAfter
	s.mu.Unlock()

	var doneKeys []struct {
		key string
		t   *trackedJob
		err error
	}
	var idleKeys []string
	for _, snap := range list {
		if snap.handle == nil {
			continue
		}
		if snap.state == "running" && snap.handle.Done() {
			doneKeys = append(doneKeys, struct {
				key string
				t   *trackedJob
				err error
			}{key: snap.key, t: snap.tracked, err: snap.handle.Err()})
		}
		if idleAfter > 0 && snap.handle.Idle() >= idleAfter {
			idleKeys = append(idleKeys, snap.key)
		}
	}
	for _, d := range doneKeys {
		s.markFinished(d.key, d.t, d.err)
	}
	for _, key := range idleKeys {
		s.expireIdle(key)
	}
}

func (s *Scheduler) markFinished(key string, t *trackedJob, err error) {
	s.mu.Lock()
	cur, ok := s.tracked[key]
	if !ok || cur != t || !cur.capacityHeld {
		s.mu.Unlock()
		return
	}
	cur.state = "finished"
	cur.capacityHeld = false
	cur.finishedAt = time.Now()
	finishedAt := cur.finishedAt
	s.running--
	if s.running < 0 {
		s.running = 0
	}
	s.releaseReservationLocked(cur.worker, cur.spec.Owner, cur.cost)
	s.updateGaugesLocked()
	s.dispatchLocked()
	s.mu.Unlock()
	name := telemetry.EventTranscodeFinished
	reason := ""
	if err != nil {
		name = telemetry.EventTranscodeFailed
		reason = err.Error()
	}
	runMS := time.Since(t.startedAt).Milliseconds()
	s.telemetry().Observe(telemetry.MetricTranscodeRunMS, float64(runMS))
	s.telemetry().Emit(telemetry.Event{
		Name: name, Owner: t.spec.Owner, DeviceID: t.spec.DeviceID,
		JobKey: key, Worker: t.worker.worker.ID(), ItemID: t.spec.ItemID,
		Reason: reason, DurationMS: runMS,
	})
	state := "finished"
	if err != nil {
		state = "failed"
	}
	s.emitHistory(historyEventFromTracked(t, state, t.worker.worker.ID(), reason, finishedAt))
}

func (s *Scheduler) expireIdle(key string) {
	s.mu.Lock()
	t, ok := s.tracked[key]
	if !ok {
		s.mu.Unlock()
		return
	}
	delete(s.tracked, key)
	if t.capacityHeld {
		if t.state == "running" {
			s.running--
			if s.running < 0 {
				s.running = 0
			}
		}
		s.releaseReservationLocked(t.worker, t.spec.Owner, t.cost)
		t.capacityHeld = false
	}
	s.updateGaugesLocked()
	s.dispatchLocked()
	s.mu.Unlock()
	t.worker.worker.Stop(key)
	s.telemetry().Emit(telemetry.Event{
		Name: telemetry.EventTranscodeStopped, Owner: t.spec.Owner, DeviceID: t.spec.DeviceID,
		JobKey: key, Worker: t.worker.worker.ID(), ItemID: t.spec.ItemID, Reason: "idle",
	})
	if t.state != "finished" {
		s.emitHistory(historyEventFromTracked(t, "stopped", t.worker.worker.ID(), "idle", time.Now()))
	}
	s.emitStoppedCallbacks(key)
}

// Close stops the scheduler loop, cancels queued admission waiters and stops
// every tracked job on its worker. Safe to call more than once.
func (s *Scheduler) Close() {
	s.closeOnce.Do(func() {
		close(s.stopCh)
		s.mu.Lock()
		s.closed = true
		for _, w := range s.waiting {
			if w.state == waiterQueued || w.state == waiterGranted {
				if w.state == waiterGranted && w.grant != nil {
					w.grant = nil
				}
				w.state = waiterCancelled
				w.cancelSignal()
			}
		}
		s.waiting = map[string]*waiter{}
		s.queues = map[string][]*waiter{}
		s.ownerOrder = nil
		s.waitingCount = 0
		type stopJob struct {
			key    string
			worker Worker
		}
		stops := make([]stopJob, 0, len(s.tracked))
		for key, t := range s.tracked {
			stops = append(stops, stopJob{key: key, worker: t.worker.worker})
		}
		s.tracked = map[string]*trackedJob{}
		s.running = 0
		s.activeByOwner = map[string]int{}
		for _, ws := range s.workers {
			ws.used = Cost{}
		}
		s.updateGaugesLocked()
		s.mu.Unlock()
		for _, sj := range stops {
			sj.worker.Stop(sj.key)
		}
		if s.cfg.LocalManager != nil {
			s.cfg.LocalManager.StopAll()
		}
		s.wg.Wait()
	})
}

// KeyFrames delegates to the in-process LocalManager when present (key-frame
// probing is not part of the worker protocol yet; docs/23).
func (s *Scheduler) KeyFrames(ctx context.Context, itemID, path string) ([]float64, error) {
	if s.cfg.LocalManager == nil {
		return nil, fmt.Errorf("transcode: key frames require an in-process manager")
	}
	return s.cfg.LocalManager.KeyFrames(ctx, itemID, path)
}

// StreamAudio and StreamVideo delegate to LocalManager for the progressive
// routes that have not moved to workers yet (docs/23 "Known gaps").
func (s *Scheduler) StreamAudio(ctx context.Context, req AudioRequest) (*AudioStream, error) {
	if s.cfg.LocalManager == nil {
		return nil, fmt.Errorf("transcode: progressive audio requires an in-process manager")
	}
	return s.cfg.LocalManager.StreamAudio(ctx, req)
}

func (s *Scheduler) StreamVideo(ctx context.Context, req Request, format string) (*AudioStream, error) {
	if s.cfg.LocalManager == nil {
		return nil, fmt.Errorf("transcode: progressive video requires an in-process manager")
	}
	return s.cfg.LocalManager.StreamVideo(ctx, req, format)
}

func (s *Scheduler) SweepOrphans() error {
	if s.cfg.LocalManager == nil {
		return nil
	}
	return s.cfg.LocalManager.SweepOrphans()
}

func validSessionID(id string) error {
	if id == "" {
		return fmt.Errorf("transcode: empty session id")
	}
	if strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return fmt.Errorf("transcode: invalid session id %q", id)
	}
	return nil
}

// Workers returns the configured worker IDs and capacities for diagnostics.
func (s *Scheduler) Workers() []struct {
	ID       string
	Capacity Capacity
} {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]struct {
		ID       string
		Capacity Capacity
	}, 0, len(s.workers))
	for _, ws := range s.workers {
		out = append(out, struct {
			ID       string
			Capacity Capacity
		}{ws.worker.ID(), ws.cap})
	}
	return out
}

// WorkerSnapshot is the safe admin view of one worker: identifiers, kind,
// capacity and current accounting only. It never carries a remote worker URL,
// bearer secret or any request detail.
type WorkerSnapshot struct {
	ID           string
	Kind         string // "local", "remote" or "unknown"
	Capacity     Capacity
	Used         Cost // cost of tracked running jobs
	Reserved     Cost // total reservations, including granted waiters still starting
	RunningJobs  int
	FinishedJobs int // finished-held jobs still tracked until their idle window
}

// JobSnapshot is one tracked job in the scheduler snapshot (running or
// finished-held). It carries identifiers, timing and the non-sensitive stream
// shape (target codecs and client transcode reasons) for display; it never
// carries the Request's media paths or the job's output directory.
type JobSnapshot struct {
	Key              string
	Owner            string
	ItemID           string
	WorkerID         string
	State            string // "running" or "finished"
	Cost             Cost
	EnqueuedAt       time.Time
	StartedAt        time.Time
	FinishedAt       *time.Time
	WaitMS           int64
	RunMS            int64
	VideoCodec       string
	AudioCodec       string
	TranscodeReasons []string
}

// QueuedJobSnapshot is one admission waiter (queued or granted-and-starting).
type QueuedJobSnapshot struct {
	Key              string
	Owner            string
	ItemID           string
	WorkerID         string // set only while state is "starting"
	State            string // "queued" or "starting"
	Cost             Cost
	EnqueuedAt       time.Time
	WaitMS           int64
	VideoCodec       string
	AudioCodec       string
	TranscodeReasons []string
}

// OwnerSnapshot is one owner's current quota accounting. Active counts jobs
// holding or about to hold capacity (running plus starting); Queued counts
// admission waiters. Quota is negative when the per-owner limit is unlimited.
type OwnerSnapshot struct {
	Owner  string
	Active int
	Queued int
	Quota  int
}

// SchedulerSummary is the aggregate view used by the admin jobs route.
type SchedulerSummary struct {
	Workers      int
	Running      int
	Queued       int
	Starting     int
	FinishedHeld int
	Tracked      int
	Owners       int
	MaxPerUser   int // negative means unlimited
}

// SchedulerSnapshot is a consistent point-in-time copy of the scheduler
// (docs/23, docs/24). All slices are non-nil so JSON callers encode [] not
// null. It is taken under the scheduler lock and stops short of calling any
// worker, so it cannot deadlock with admission or worker callbacks.
type SchedulerSnapshot struct {
	GeneratedAt time.Time
	MaxPerUser  int
	Workers     []WorkerSnapshot
	Jobs        []JobSnapshot
	Queued      []QueuedJobSnapshot
	Owners      []OwnerSnapshot
	Summary     SchedulerSummary
}

type workerKinder interface {
	Kind() string
}

func workerKindOf(w Worker) string {
	if k, ok := w.(workerKinder); ok {
		return k.Kind()
	}
	return "unknown"
}

func nonNegativeMS(d time.Duration) int64 {
	if d < 0 {
		return 0
	}
	return d.Milliseconds()
}

// Snapshot returns a safe, consistent read of workers, tracked jobs, queued
// admissions and per-owner quota usage. Safe to call concurrently with
// admission, completion, stop and close paths.
func (s *Scheduler) Snapshot() SchedulerSnapshot {
	if s == nil {
		return SchedulerSnapshot{
			GeneratedAt: time.Now().UTC(), MaxPerUser: 3,
			Workers: []WorkerSnapshot{}, Jobs: []JobSnapshot{}, Queued: []QueuedJobSnapshot{}, Owners: []OwnerSnapshot{},
		}
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := SchedulerSnapshot{
		GeneratedAt: now.UTC(),
		MaxPerUser:  s.maxPerUser(),
		Workers:     make([]WorkerSnapshot, 0, len(s.workers)),
		Jobs:        make([]JobSnapshot, 0, len(s.tracked)),
		Queued:      make([]QueuedJobSnapshot, 0, len(s.waiting)),
		Owners:      []OwnerSnapshot{},
	}
	workerIdx := make(map[*workerState]int, len(s.workers))
	for i, ws := range s.workers {
		workerIdx[ws] = i
		snap.Workers = append(snap.Workers, WorkerSnapshot{
			ID:       ws.worker.ID(),
			Kind:     workerKindOf(ws.worker),
			Capacity: ws.cap,
			Reserved: ws.used,
		})
	}

	for _, t := range s.tracked {
		workerID := ""
		if t.worker != nil {
			workerID = t.worker.worker.ID()
			if idx, ok := workerIdx[t.worker]; ok {
				switch t.state {
				case "running":
					snap.Workers[idx].RunningJobs++
					if t.capacityHeld {
						snap.Workers[idx].Used.CPU += t.cost.CPU
						snap.Workers[idx].Used.GPU += t.cost.GPU
					}
				case "finished":
					snap.Workers[idx].FinishedJobs++
				}
			}
		}
		enqueued := t.enqueuedAt
		if enqueued.IsZero() {
			enqueued = t.startedAt
		}
		started := t.startedAt
		if started.IsZero() {
			started = enqueued
		}
		var finished *time.Time
		runEnd := now
		if t.state == "finished" {
			if !t.finishedAt.IsZero() {
				f := t.finishedAt
				finished = &f
				runEnd = f
			}
		}
		var runMS int64
		if t.state == "finished" || t.capacityHeld {
			runMS = nonNegativeMS(runEnd.Sub(started))
		}
		snap.Jobs = append(snap.Jobs, JobSnapshot{
			Key: t.spec.Key, Owner: t.spec.Owner, ItemID: t.spec.ItemID, WorkerID: workerID,
			State: t.state, Cost: t.cost, EnqueuedAt: enqueued.UTC(), StartedAt: started.UTC(),
			FinishedAt: finished, WaitMS: nonNegativeMS(started.Sub(enqueued)), RunMS: runMS,
			VideoCodec: t.spec.Request.VideoCodec, AudioCodec: t.spec.Request.AudioCodec,
			TranscodeReasons: append([]string(nil), t.spec.TranscodeReasons...),
		})
	}

	queuedByOwner := map[string]int{}
	queuedCount, startingCount := 0, 0
	for _, w := range s.waiting {
		if w == nil {
			continue
		}
		state := "queued"
		if w.state == waiterGranted {
			state = "starting"
		} else if w.state != waiterQueued {
			continue
		}
		workerID := ""
		if state == "starting" {
			startingCount++
			if w.grant != nil {
				workerID = w.grant.worker.ID()
			}
		} else {
			queuedCount++
			queuedByOwner[w.spec.Owner]++
		}
		snap.Queued = append(snap.Queued, QueuedJobSnapshot{
			Key: w.spec.Key, Owner: w.spec.Owner, ItemID: w.spec.ItemID, WorkerID: workerID,
			State: state, Cost: w.cost, EnqueuedAt: w.enqueued.UTC(), WaitMS: nonNegativeMS(now.Sub(w.enqueued)),
			VideoCodec: w.spec.Request.VideoCodec, AudioCodec: w.spec.Request.AudioCodec,
			TranscodeReasons: append([]string(nil), w.spec.TranscodeReasons...),
		})
	}

	ownerSet := map[string]struct{}{}
	for owner := range s.activeByOwner {
		ownerSet[owner] = struct{}{}
	}
	for owner := range queuedByOwner {
		ownerSet[owner] = struct{}{}
	}
	for owner := range ownerSet {
		snap.Owners = append(snap.Owners, OwnerSnapshot{
			Owner: owner, Active: s.activeByOwner[owner], Queued: queuedByOwner[owner], Quota: snap.MaxPerUser,
		})
	}

	sort.Slice(snap.Jobs, func(i, j int) bool {
		if !snap.Jobs[i].EnqueuedAt.Equal(snap.Jobs[j].EnqueuedAt) {
			return snap.Jobs[i].EnqueuedAt.Before(snap.Jobs[j].EnqueuedAt)
		}
		return snap.Jobs[i].Key < snap.Jobs[j].Key
	})
	sort.Slice(snap.Queued, func(i, j int) bool {
		if !snap.Queued[i].EnqueuedAt.Equal(snap.Queued[j].EnqueuedAt) {
			return snap.Queued[i].EnqueuedAt.Before(snap.Queued[j].EnqueuedAt)
		}
		return snap.Queued[i].Key < snap.Queued[j].Key
	})
	sort.Slice(snap.Owners, func(i, j int) bool { return snap.Owners[i].Owner < snap.Owners[j].Owner })

	snap.Summary.Workers = len(snap.Workers)
	snap.Summary.Queued = queuedCount
	snap.Summary.Starting = startingCount
	// Recompute aggregate counters from the copied rows so the summary and
	// arrays can never disagree inside one snapshot.
	snap.Summary.Running, snap.Summary.FinishedHeld = 0, 0
	for _, j := range snap.Jobs {
		switch j.State {
		case "running":
			snap.Summary.Running++
		case "finished":
			snap.Summary.FinishedHeld++
		}
	}
	snap.Summary.Tracked = len(snap.Jobs)
	snap.Summary.Owners = len(snap.Owners)
	snap.Summary.MaxPerUser = snap.MaxPerUser
	return snap
}
