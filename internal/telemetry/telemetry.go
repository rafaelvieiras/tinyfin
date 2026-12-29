// Package telemetry is Tinyfin's stdlib-only in-process telemetry recorder
// and contract catalog (docs/24-telemetry-analytics.md, D25).
//
// It is deliberately bounded: a fixed-size recent-event ring, registered
// counters/gauges and fixed-bucket histograms. No full-catalog or per-request
// history grows in memory, and every emitted name must exist in the catalog
// defined in events.go. The package never imports storage, api or any other
// Tinyfin package.
package telemetry

import (
	"sync"
	"time"
)

// Event is one structured telemetry event. Fields hold identifiers already
// visible to an administrator; never put secrets, token values, media paths,
// request bodies or query strings here (docs/24). Seq is assigned by the
// recorder in emission order and is the stable cursor key for paginated reads.
type Event struct {
	Seq        uint64    `json:"seq,omitempty"`
	Name       EventName `json:"name"`
	At         time.Time `json:"at"`
	Owner      string    `json:"owner,omitempty"`
	DeviceID   string    `json:"deviceId,omitempty"`
	JobKey     string    `json:"jobKey,omitempty"`
	Worker     string    `json:"worker,omitempty"`
	ItemID     string    `json:"itemId,omitempty"`
	Result     string    `json:"result,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	DurationMS int64     `json:"durationMs,omitempty"`
}

// Sink is the optional export seam for a future JSONL/OTLP/Prometheus
// adapter. The default recorder works with a nil sink.
type Sink interface {
	Event(Event)
	Metric(MetricName, float64)
}

// Recorder owns the bounded in-process telemetry state. The zero value is not
// usable; construct with NewRecorder. A nil *Recorder is a no-op for all
// methods so callers can leave telemetry unset in focused tests.
type Recorder struct {
	mu      sync.Mutex
	ring    []Event
	next    int
	filled  int
	seq     uint64
	events  map[EventName]int64
	metrics map[MetricName]*metricState
	invalid uint64
	sink    Sink
	now     func() time.Time
}

type metricState struct {
	def MetricDef
	// counters/gauges use count/value; histograms use sum/buckets/count.
	count   int64
	value   float64
	sum     float64
	buckets []uint64
}

// NewRecorder returns a recorder keeping at most ringSize recent events in
// memory. ringSize <= 0 uses DefaultRingSize.
func NewRecorder(ringSize int) *Recorder {
	if ringSize <= 0 {
		ringSize = DefaultRingSize
	}
	r := &Recorder{
		ring:    make([]Event, ringSize),
		events:  make(map[EventName]int64),
		metrics: make(map[MetricName]*metricState),
		now:     time.Now,
	}
	for name, def := range metricCatalog {
		st := &metricState{def: def}
		if def.Kind == MetricHistogram {
			st.buckets = make([]uint64, len(metricBounds(def))+1)
		}
		r.metrics[name] = st
	}
	return r
}

// SetSink installs an optional export sink. It is called outside the recorder
// lock; the sink is responsible for not blocking the caller.
func (r *Recorder) SetSink(s Sink) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.sink = s
	r.mu.Unlock()
}

// Emit records one catalog-validated event. Unknown names or missing required
// fields increment the invalid counter and are dropped (never panic).
func (r *Recorder) Emit(ev Event) {
	if r == nil {
		return
	}
	def, ok := eventCatalog[ev.Name]
	if !ok || !validEvent(def, ev) {
		r.mu.Lock()
		r.invalid++
		r.mu.Unlock()
		return
	}
	if ev.At.IsZero() {
		ev.At = r.now().UTC()
	}
	r.mu.Lock()
	r.seq++
	ev.Seq = r.seq
	r.events[ev.Name]++
	r.ring[r.next] = ev
	r.next = (r.next + 1) % len(r.ring)
	if r.filled < len(r.ring) {
		r.filled++
	}
	sink := r.sink
	r.mu.Unlock()
	if sink != nil {
		sink.Event(ev)
	}
}

// Inc increments a counter metric by one.
func (r *Recorder) Inc(name MetricName) { r.Add(name, 1) }

// Add adds delta to a counter metric.
func (r *Recorder) Add(name MetricName, delta int64) {
	if r == nil {
		return
	}
	def, ok := metricCatalog[name]
	if !ok || def.Kind != MetricCounter {
		r.invalidMetric(name)
		return
	}
	r.mu.Lock()
	st := r.metrics[name]
	st.count += delta
	sink := r.sink
	r.mu.Unlock()
	if sink != nil {
		sink.Metric(name, float64(delta))
	}
}

// Gauge sets a gauge metric to value.
func (r *Recorder) Gauge(name MetricName, value float64) {
	if r == nil {
		return
	}
	def, ok := metricCatalog[name]
	if !ok || def.Kind != MetricGauge {
		r.invalidMetric(name)
		return
	}
	r.mu.Lock()
	st := r.metrics[name]
	st.value = value
	sink := r.sink
	r.mu.Unlock()
	if sink != nil {
		sink.Metric(name, value)
	}
}

// Observe adds one histogram observation in the metric's documented unit.
func (r *Recorder) Observe(name MetricName, value float64) {
	if r == nil {
		return
	}
	def, ok := metricCatalog[name]
	if !ok || def.Kind != MetricHistogram {
		r.invalidMetric(name)
		return
	}
	r.mu.Lock()
	st := r.metrics[name]
	st.count++
	st.sum += value
	bounds := metricBounds(st.def)
	idx := len(bounds)
	for i, b := range bounds {
		if value <= b {
			idx = i
			break
		}
	}
	st.buckets[idx]++
	sink := r.sink
	r.mu.Unlock()
	if sink != nil {
		sink.Metric(name, value)
	}
}

func (r *Recorder) invalidMetric(MetricName) {
	r.mu.Lock()
	r.invalid++
	r.mu.Unlock()
}

// Snapshot is a point-in-time copy of the bounded telemetry state. Events are
// ordered oldest to newest.
type Snapshot struct {
	GeneratedAt time.Time                    `json:"generatedAt"`
	RingSize    int                          `json:"ringSize"`
	Events      []Event                      `json:"events"`
	EventCounts map[string]int64             `json:"eventCounts"`
	Counters    map[string]int64             `json:"counters"`
	Gauges      map[string]float64           `json:"gauges"`
	Histograms  map[string]HistogramSnapshot `json:"histograms"`
	Invalid     uint64                       `json:"invalid"`
}

// HistogramSnapshot is a bucketed histogram in the metric's unit.
type HistogramSnapshot struct {
	Count   uint64    `json:"count"`
	Sum     float64   `json:"sum"`
	Buckets []float64 `json:"buckets"` // upper bounds; last Counts slot is +Inf
	Counts  []uint64  `json:"counts"`
}

// Snapshot returns a deep-enough copy for concurrent readers.
func (r *Recorder) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{GeneratedAt: time.Now().UTC()}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := Snapshot{
		GeneratedAt: r.now().UTC(),
		RingSize:    len(r.ring),
		EventCounts: make(map[string]int64, len(r.events)),
		Counters:    map[string]int64{},
		Gauges:      map[string]float64{},
		Histograms:  map[string]HistogramSnapshot{},
		Invalid:     r.invalid,
	}
	for name, n := range r.events {
		s.EventCounts[string(name)] = n
	}
	for name, st := range r.metrics {
		switch st.def.Kind {
		case MetricCounter:
			s.Counters[string(name)] = st.count
		case MetricGauge:
			s.Gauges[string(name)] = st.value
		case MetricHistogram:
			bounds := append([]float64(nil), metricBounds(st.def)...)
			counts := append([]uint64(nil), st.buckets...)
			s.Histograms[string(name)] = HistogramSnapshot{
				Count:   uint64(st.count),
				Sum:     st.sum,
				Buckets: bounds,
				Counts:  counts,
			}
		}
	}
	if r.filled > 0 {
		s.Events = make([]Event, 0, r.filled)
		start := (r.next - r.filled + len(r.ring)) % len(r.ring)
		for i := 0; i < r.filled; i++ {
			s.Events = append(s.Events, r.ring[(start+i)%len(r.ring)])
		}
	}
	return s
}

// EventsSince is a small helper for handlers/tests that want events after a
// point in time without walking the whole snapshot twice.
func (r *Recorder) EventsSince(t time.Time) []Event {
	s := r.Snapshot()
	var out []Event
	for _, ev := range s.Events {
		if !ev.At.Before(t) {
			out = append(out, ev)
		}
	}
	return out
}

// Event page bounds for EventsPage. The route layer validates the client's
// limit against these same bounds so the response is always bounded.
const (
	DefaultEventsLimit = 50
	MaxEventsLimit     = 200
)

// EventQuery selects a bounded slice of the recent-event ring. Zero values
// mean no filter; Limit <= 0 uses DefaultEventsLimit and values above
// MaxEventsLimit are clamped so a read can never return an unbounded list.
// Since is inclusive, Before is exclusive and AfterSeq returns events emitted
// later than that sequence number (the pagination cursor key).
type EventQuery struct {
	Limit    int
	Type     EventName
	Since    time.Time
	Before   time.Time
	AfterSeq uint64
}

// EventPage is one chronological page (oldest to newest) plus the sequence
// cursor for the following page when more matching events remain.
type EventPage struct {
	Events  []Event
	HasMore bool
	NextSeq uint64
}

// EventsPage reads at most one bounded page of the ring under the recorder
// lock. The returned slice is always non-nil so JSON callers encode [] not
// null.
func (r *Recorder) EventsPage(q EventQuery) EventPage {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultEventsLimit
	}
	if limit > MaxEventsLimit {
		limit = MaxEventsLimit
	}
	out := EventPage{Events: []Event{}}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.filled == 0 {
		return out
	}
	start := (r.next - r.filled + len(r.ring)) % len(r.ring)
	for i := 0; i < r.filled; i++ {
		ev := r.ring[(start+i)%len(r.ring)]
		if q.Type != "" && ev.Name != q.Type {
			continue
		}
		if !q.Since.IsZero() && ev.At.Before(q.Since) {
			continue
		}
		if !q.Before.IsZero() && !ev.At.Before(q.Before) {
			continue
		}
		if q.AfterSeq > 0 && ev.Seq <= q.AfterSeq {
			continue
		}
		if len(out.Events) == limit {
			out.HasMore = true
			break
		}
		out.Events = append(out.Events, ev)
	}
	if out.HasMore && len(out.Events) > 0 {
		out.NextSeq = out.Events[len(out.Events)-1].Seq
	}
	return out
}

// Histogram returns one registered histogram snapshot by name. Unknown
// names and non-histogram metrics return ok=false. A nil recorder still
// answers the registered catalog's zero-value histogram.
func (r *Recorder) Histogram(name string) (HistogramSnapshot, bool) {
	def, ok := metricCatalog[MetricName(name)]
	if !ok || def.Kind != MetricHistogram {
		return HistogramSnapshot{}, false
	}
	if r == nil {
		bounds := append([]float64(nil), metricBounds(def)...)
		return HistogramSnapshot{Buckets: bounds, Counts: make([]uint64, len(bounds)+1)}, true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.metrics[MetricName(name)]
	if st == nil {
		bounds := append([]float64(nil), metricBounds(def)...)
		return HistogramSnapshot{Buckets: bounds, Counts: make([]uint64, len(bounds)+1)}, true
	}
	return HistogramSnapshot{
		Count:   uint64(st.count),
		Sum:     st.sum,
		Buckets: append([]float64(nil), metricBounds(st.def)...),
		Counts:  append([]uint64(nil), st.buckets...),
	}, true
}

// metricBounds returns the histogram bounds a metric def uses: its own
// Bounds when declared, else the shared millisecond histogramBounds.
func metricBounds(def MetricDef) []float64 {
	if len(def.Bounds) > 0 {
		return def.Bounds
	}
	return histogramBounds
}

// IsEventName reports whether name is in the event catalog.
func IsEventName(name string) bool {
	_, ok := eventCatalog[EventName(name)]
	return ok
}
