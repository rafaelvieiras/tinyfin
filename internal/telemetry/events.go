package telemetry

import "fmt"

// DefaultRingSize is the fixed number of recent events retained in memory.
const DefaultRingSize = 512

// Hidden watch: histogramBounds are fixed milliseconds buckets for admission
// wait and future operation durations; the extra bucket is +Inf.
var histogramBounds = []float64{1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 15000, 30000}

// MetricKind is the shape of a registered metric.
type MetricKind string

const (
	MetricCounter   MetricKind = "counter"
	MetricGauge     MetricKind = "gauge"
	MetricHistogram MetricKind = "histogram"
)

// EventName is a catalog event name.
type EventName string

// MetricName is a catalog metric name.
type MetricName string

// Catalog event names. Add new constants here and register them in
// eventCatalog; the analytics gate rejects orphans in either direction.
const (
	EventTranscodeQueued   EventName = "transcode.job.queued"
	EventTranscodeStarted  EventName = "transcode.job.started"
	EventTranscodeFinished EventName = "transcode.job.finished"
	EventTranscodeFailed   EventName = "transcode.job.failed"
	EventTranscodeStopped  EventName = "transcode.job.stopped"
	EventTranscodeRejected EventName = "transcode.job.rejected"

	EventPlaybackSessionStarted EventName = "playback.session.started"
	EventPlaybackSessionStopped EventName = "playback.session.stopped"

	EventAnalyticsSnapshotRecorded EventName = "analytics.snapshot.recorded"
	EventAnalyticsHistoryPruned    EventName = "analytics.history.pruned"
)

// Catalog metric names. Observe values for transcode.job.wait_ms are
// milliseconds; future histograms document their unit in docs/24.
const (
	MetricTranscodeWaitMS      MetricName = "transcode.job.wait_ms"
	MetricTranscodeRunMS       MetricName = "transcode.job.run_ms"
	MetricTranscodeRunning     MetricName = "transcode.jobs.running"
	MetricTranscodeQueued      MetricName = "transcode.jobs.queued"
	MetricTranscodeWorkerError MetricName = "transcode.worker.errors"
	MetricAnalyticsAPIRequests MetricName = "analytics.api.requests"

	MetricBandwidthSessionBPS     MetricName = "bandwidth.session_bitrate_bps"
	MetricBandwidthCombinedBPS    MetricName = "bandwidth.combined_bitrate_bps"
	MetricBandwidthActiveSessions MetricName = "bandwidth.active_sessions"
)

// EventDef describes the required contract of an event.
type EventDef struct {
	Name        EventName
	Description string
	Required    []string
}

// MetricDef describes a metric's kind and unit. Bounds optionally overrides
// the shared millisecond histogram bounds for a histogram whose unit is not
// milliseconds (for example bitrate in bits per second); nil keeps the
// default bounds. The last counts slot is always +Inf.
type MetricDef struct {
	Name        MetricName
	Kind        MetricKind
	Unit        string
	Description string
	Bounds      []float64
}

var eventCatalog = map[EventName]EventDef{
	EventTranscodeQueued: {
		Name:        EventTranscodeQueued,
		Description: "A transcode request entered the fair admission queue.",
		Required:    []string{"JobKey"},
	},
	EventTranscodeStarted: {
		Name:        EventTranscodeStarted,
		Description: "A transcode job was admitted to a worker and started.",
		Required:    []string{"JobKey", "Worker"},
	},
	EventTranscodeFinished: {
		Name:        EventTranscodeFinished,
		Description: "A transcode job's ffmpeg process exited cleanly.",
		Required:    []string{"JobKey", "Worker"},
	},
	EventTranscodeFailed: {
		Name:        EventTranscodeFailed,
		Description: "A transcode worker or ffmpeg process failed.",
		Required:    []string{"JobKey"},
	},
	EventTranscodeStopped: {
		Name:        EventTranscodeStopped,
		Description: "A transcode job was stopped or removed after its idle window.",
		Required:    []string{"JobKey"},
	},
	EventTranscodeRejected: {
		Name:        EventTranscodeRejected,
		Description: "A transcode request could not be admitted (timeout, cancel or capacity).",
		Required:    []string{"JobKey", "Reason"},
	},
	EventPlaybackSessionStarted: {
		Name:        EventPlaybackSessionStarted,
		Description: "A client reported the start of a playback session.",
		Required:    []string{"Owner", "ItemID"},
	},
	EventPlaybackSessionStopped: {
		Name:        EventPlaybackSessionStopped,
		Description: "A client reported the end of a playback session.",
		Required:    []string{"Owner", "ItemID"},
	},
	EventAnalyticsSnapshotRecorded: {
		Name:        EventAnalyticsSnapshotRecorded,
		Description: "Daily library storage snapshots were recorded.",
		Required:    []string{},
	},
	EventAnalyticsHistoryPruned: {
		Name:        EventAnalyticsHistoryPruned,
		Description: "Expired playback, transcode and snapshot history rows were pruned.",
		Required:    []string{},
	},
}

var metricCatalog = map[MetricName]MetricDef{
	MetricTranscodeWaitMS: {
		Name:        MetricTranscodeWaitMS,
		Kind:        MetricHistogram,
		Unit:        "ms",
		Description: "Time a transcode request waited in the admission queue.",
	},
	MetricTranscodeRunMS: {
		Name:        MetricTranscodeRunMS,
		Kind:        MetricHistogram,
		Unit:        "ms",
		Description: "Time a transcode job spent running until ffmpeg exited (finished or failed).",
	},
	MetricTranscodeRunning: {
		Name:        MetricTranscodeRunning,
		Kind:        MetricGauge,
		Unit:        "jobs",
		Description: "Transcode jobs currently holding compute capacity.",
	},
	MetricTranscodeQueued: {
		Name:        MetricTranscodeQueued,
		Kind:        MetricGauge,
		Unit:        "jobs",
		Description: "Transcode requests currently waiting in the fair queue.",
	},
	MetricTranscodeWorkerError: {
		Name:        MetricTranscodeWorkerError,
		Kind:        MetricCounter,
		Unit:        "errors",
		Description: "Worker protocol, reservation or start failures.",
	},
	MetricAnalyticsAPIRequests: {
		Name:        MetricAnalyticsAPIRequests,
		Kind:        MetricCounter,
		Unit:        "requests",
		Description: "Authenticated analytics and transcode read API requests served.",
	},
	MetricBandwidthSessionBPS: {
		Name:        MetricBandwidthSessionBPS,
		Kind:        MetricHistogram,
		Unit:        "bps",
		Description: "Sampled live media bitrate of each active play session.",
		Bounds:      []float64{500_000, 1_000_000, 2_000_000, 5_000_000, 10_000_000, 20_000_000, 50_000_000},
	},
	MetricBandwidthCombinedBPS: {
		Name:        MetricBandwidthCombinedBPS,
		Kind:        MetricGauge,
		Unit:        "bps",
		Description: "Combined current bitrate across active media sessions.",
	},
	MetricBandwidthActiveSessions: {
		Name:        MetricBandwidthActiveSessions,
		Kind:        MetricGauge,
		Unit:        "sessions",
		Description: "Active media sessions tracked by the in-memory bandwidth tracker.",
	},
}

// EventDefs returns a copy of the event catalog (for docs/gates/tests).
func EventDefs() map[EventName]EventDef {
	out := make(map[EventName]EventDef, len(eventCatalog))
	for k, v := range eventCatalog {
		v.Required = append([]string(nil), v.Required...)
		out[k] = v
	}
	return out
}

// MetricDefs returns a copy of the metric catalog.
func MetricDefs() map[MetricName]MetricDef {
	out := make(map[MetricName]MetricDef, len(metricCatalog))
	for k, v := range metricCatalog {
		out[k] = v
	}
	return out
}

func validEvent(def EventDef, ev Event) bool {
	for _, field := range def.Required {
		switch field {
		case "JobKey":
			if ev.JobKey == "" {
				return false
			}
		case "Worker":
			if ev.Worker == "" {
				return false
			}
		case "Reason":
			if ev.Reason == "" {
				return false
			}
		case "Owner":
			if ev.Owner == "" {
				return false
			}
		case "DeviceID":
			if ev.DeviceID == "" {
				return false
			}
		case "ItemID":
			if ev.ItemID == "" {
				return false
			}
		default:
			panic(fmt.Sprintf("telemetry: unknown required event field %q", field))
		}
	}
	return true
}

// eventConsts/metricConsts map catalog values to the exported Go constant
// names. The analytics contract test uses them to check that each declared
// name is actually referenced by an emitter and a test.
var eventConsts = map[EventName]string{
	EventTranscodeQueued:   "EventTranscodeQueued",
	EventTranscodeStarted:  "EventTranscodeStarted",
	EventTranscodeFinished: "EventTranscodeFinished",
	EventTranscodeFailed:   "EventTranscodeFailed",
	EventTranscodeStopped:  "EventTranscodeStopped",
	EventTranscodeRejected: "EventTranscodeRejected",

	EventPlaybackSessionStarted:    "EventPlaybackSessionStarted",
	EventPlaybackSessionStopped:    "EventPlaybackSessionStopped",
	EventAnalyticsSnapshotRecorded: "EventAnalyticsSnapshotRecorded",
	EventAnalyticsHistoryPruned:    "EventAnalyticsHistoryPruned",
}

var metricConsts = map[MetricName]string{
	MetricTranscodeWaitMS:      "MetricTranscodeWaitMS",
	MetricTranscodeRunMS:       "MetricTranscodeRunMS",
	MetricTranscodeRunning:     "MetricTranscodeRunning",
	MetricTranscodeQueued:      "MetricTranscodeQueued",
	MetricTranscodeWorkerError: "MetricTranscodeWorkerError",
	MetricAnalyticsAPIRequests: "MetricAnalyticsAPIRequests",

	MetricBandwidthSessionBPS:     "MetricBandwidthSessionBPS",
	MetricBandwidthCombinedBPS:    "MetricBandwidthCombinedBPS",
	MetricBandwidthActiveSessions: "MetricBandwidthActiveSessions",
}
