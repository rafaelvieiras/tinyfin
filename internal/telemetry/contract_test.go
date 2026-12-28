package telemetry

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecorderRejectsUnknownNamesAndBoundsMemory(t *testing.T) {
	r := NewRecorder(2)
	for i := 0; i < 5; i++ {
		r.Emit(Event{Name: EventTranscodeQueued, JobKey: "job", Owner: "u"})
	}
	r.Emit(Event{Name: "not.registered", JobKey: "job"})
	r.Emit(Event{Name: EventTranscodeStarted, JobKey: "job"}) // missing Worker
	r.Observe(MetricName("not.registered"), 1)
	r.Inc(MetricName("also.not.registered"))
	snap := r.Snapshot()
	if len(snap.Events) != 2 {
		t.Fatalf("ring kept %d events, want 2", len(snap.Events))
	}
	if snap.EventCounts[string(EventTranscodeQueued)] != 5 {
		t.Fatalf("queued count = %d, want 5", snap.EventCounts[string(EventTranscodeQueued)])
	}
	if snap.Invalid != 4 {
		t.Fatalf("invalid count = %d, want 4", snap.Invalid)
	}
	if snap.Events[0].At.IsZero() || snap.Events[1].At.IsZero() {
		t.Fatal("events have no timestamp")
	}
}

func TestRecorderMetricsAndSink(t *testing.T) {
	r := NewRecorder(4)
	r.Inc(MetricTranscodeWorkerError)
	r.Inc(MetricTranscodeWorkerError)
	r.Gauge(MetricTranscodeRunning, 2)
	r.Observe(MetricTranscodeWaitMS, 12)
	r.Observe(MetricTranscodeWaitMS, 400)
	snap := r.Snapshot()
	if snap.Counters[string(MetricTranscodeWorkerError)] != 2 {
		t.Fatalf("worker error counter = %d, want 2", snap.Counters[string(MetricTranscodeWorkerError)])
	}
	if snap.Gauges[string(MetricTranscodeRunning)] != 2 {
		t.Fatalf("running gauge = %v, want 2", snap.Gauges[string(MetricTranscodeRunning)])
	}
	h := snap.Histograms[string(MetricTranscodeWaitMS)]
	if h.Count != 2 || h.Sum != 412 || len(h.Counts) != len(histogramBounds)+1 {
		t.Fatalf("histogram = %+v", h)
	}
	if h.Counts[3] != 1 || h.Counts[7] != 1 { // 12 -> <=25, 400 -> <=500
		t.Fatalf("histogram counts = %v", h.Counts)
	}
}

func TestRecorderSinkAndEventsSince(t *testing.T) {
	r := NewRecorder(4)
	sink := &captureSink{}
	r.SetSink(sink)
	t0 := time.Now().UTC().Add(-time.Second)
	r.Emit(Event{Name: EventTranscodeQueued, JobKey: "j1"})
	r.Emit(Event{Name: EventTranscodeStarted, JobKey: "j1", Worker: "w1"})
	if len(sink.events) != 2 || len(sink.metrics) != 0 {
		t.Fatalf("sink calls = %d events, %d metrics", len(sink.events), len(sink.metrics))
	}
	if got := r.EventsSince(t0); len(got) != 2 {
		t.Fatalf("EventsSince = %d events, want 2", len(got))
	}
}

type captureSink struct {
	events  []Event
	metrics []MetricName
}

func (s *captureSink) Event(ev Event)                    { s.events = append(s.events, ev) }
func (s *captureSink) Metric(name MetricName, _ float64) { s.metrics = append(s.metrics, name) }

// TestAnalyticsContract is the machine ratchet from docs/24: every declared
// event and metric must be in the catalog, referenced by a non-test emitter
// outside internal/telemetry, and referenced by a test outside that package.
// Adding a constant without wiring it into real code and a test fails here.
func TestAnalyticsContract(t *testing.T) {
	defs := EventDefs()
	mdefs := MetricDefs()
	if len(defs) == 0 || len(mdefs) == 0 {
		t.Fatal("empty telemetry catalog")
	}
	for name, def := range defs {
		if def.Description == "" {
			t.Errorf("event %q has no description", name)
		}
	}
	for name, def := range mdefs {
		if def.Description == "" || def.Kind == "" || def.Unit == "" {
			t.Errorf("metric %q incomplete: %+v", name, def)
		}
	}

	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	emitters := map[string]bool{}
	testRefs := map[string]bool{}
	fset := token.NewFileSet()
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" || info.Name() == "e2e" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		inTelemetryPkg := strings.HasPrefix(filepath.ToSlash(rel), "internal/telemetry/")
		if inTelemetryPkg {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		isTest := strings.HasSuffix(path, "_test.go")
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != "telemetry" {
				return true
			}
			if isTest {
				testRefs[sel.Sel.Name] = true
			} else {
				emitters[sel.Sel.Name] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range defs {
		constName := eventConstName(t, "telemetry.go", name)
		if !emitters[constName] {
			t.Errorf("event %q (%s) has no production emitter outside internal/telemetry", name, constName)
		}
		if !testRefs[constName] {
			t.Errorf("event %q (%s) is not referenced by a test outside internal/telemetry", name, constName)
		}
	}
	for name := range mdefs {
		constName := metricConstName(t, "telemetry.go", name)
		if !emitters[constName] {
			t.Errorf("metric %q (%s) has no production user outside internal/telemetry", name, constName)
		}
		if !testRefs[constName] {
			t.Errorf("metric %q (%s) is not referenced by a test outside internal/telemetry", name, constName)
		}
	}
}

// eventConstName / metricConstName map a catalog value to the exported Go
// constant name so the gate can tell which identifier a file must reference.
func eventConstName(t *testing.T, _ string, name EventName) string {
	t.Helper()
	return eventConsts[name]
}

func metricConstName(t *testing.T, _ string, name MetricName) string {
	t.Helper()
	return metricConsts[name]
}
