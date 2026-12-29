package native

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// Bounds for the admin analytics read routes (docs/17, docs/24).
const (
	defaultAnalyticsEventsLimit = telemetry.DefaultEventsLimit // 50
	maxAnalyticsEventsLimit     = telemetry.MaxEventsLimit     // 200
	defaultTranscodeJobsLimit   = 100
	maxTranscodeJobsLimit       = 500
	maxSummaryRecentEvents      = 20
)

type analyticsEventDTO struct {
	Seq         uint64    `json:"seq"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	At          time.Time `json:"at"`
	Owner       string    `json:"owner"`
	OwnerName   string    `json:"owner_name,omitempty"`
	DeviceID    string    `json:"device_id"`
	JobKey      string    `json:"job_key"`
	Worker      string    `json:"worker"`
	ItemID      string    `json:"item_id"`
	ItemName    string    `json:"item_name,omitempty"`
	Result      string    `json:"result"`
	Reason      string    `json:"reason"`
	DurationMS  int64     `json:"duration_ms"`
}

var analyticsEventDescriptions = func() map[string]string {
	out := map[string]string{}
	for name, def := range telemetry.EventDefs() {
		out[string(name)] = def.Description
	}
	return out
}()

func analyticsEventFrom(ev telemetry.Event, names *analyticsNames) analyticsEventDTO {
	return analyticsEventDTO{
		Seq: ev.Seq, Name: string(ev.Name), Description: analyticsEventDescriptions[string(ev.Name)], At: ev.At.UTC(),
		Owner: ev.Owner, OwnerName: names.owner(ev.Owner), DeviceID: ev.DeviceID, JobKey: ev.JobKey,
		Worker: ev.Worker, ItemID: ev.ItemID, ItemName: names.item(ev.ItemID),
		Result: ev.Result, Reason: ev.Reason, DurationMS: ev.DurationMS,
	}
}

// analyticsNames resolves the display labels for IDs kept in telemetry and
// scheduler snapshots. Lookups are best effort and cached per response: the
// telemetry ring stays compact and does not duplicate mutable names, while
// the admin read API answers the current account and item titles.
type analyticsNames struct {
	server  *Server
	ctx     context.Context
	owners  map[string]string
	items   map[string]string
	devices map[string]string
}

func (s *Server) newAnalyticsNames(ctx context.Context) *analyticsNames {
	return &analyticsNames{server: s, ctx: ctx, owners: map[string]string{}, items: map[string]string{}, devices: map[string]string{}}
}

func (n *analyticsNames) owner(id string) string {
	if id == "" {
		return ""
	}
	if name, ok := n.owners[id]; ok {
		return name
	}
	name := ""
	if n.server != nil && n.server.store != nil {
		if user, err := n.server.store.GetUser(n.ctx, storage.UserID(id)); err == nil {
			name = strings.TrimSpace(user.Name)
		}
	}
	n.owners[id] = name
	return name
}

func (n *analyticsNames) item(id string) string {
	if id == "" {
		return ""
	}
	if name, ok := n.items[id]; ok {
		return name
	}
	name := ""
	if n.server != nil && n.server.store != nil {
		if item, err := n.server.store.GetItem(n.ctx, storage.ItemID(id)); err == nil {
			name = strings.TrimSpace(item.Name)
			if item.Type == storage.ItemTypeEpisode && item.SeriesID != nil {
				if series, err := n.server.store.GetItem(n.ctx, *item.SeriesID); err == nil {
					if title := episodeDisplayTitle(strings.TrimSpace(series.Name), item); title != "" {
						name = title
					}
				}
			}
		}
	}
	n.items[id] = name
	return name
}

func (n *analyticsNames) device(id string) string {
	if id == "" {
		return ""
	}
	if name, ok := n.devices[id]; ok {
		return name
	}
	name := ""
	if n.server != nil && n.server.store != nil {
		if dev, err := n.server.store.GetDevice(n.ctx, storage.DeviceID(id)); err == nil {
			name = strings.TrimSpace(dev.Name)
			if dev.CustomName != nil && strings.TrimSpace(*dev.CustomName) != "" {
				name = strings.TrimSpace(*dev.CustomName)
			}
		}
	}
	n.devices[id] = name
	return name
}

func episodeDisplayTitle(seriesName string, item storage.Item) string {
	if seriesName == "" {
		return ""
	}
	prefix := seriesName
	if item.ParentIndexNumber != nil && item.IndexNumber != nil {
		prefix = fmt.Sprintf("%s S%02dE%02d", seriesName, *item.ParentIndexNumber, *item.IndexNumber)
	} else if item.IndexNumber != nil {
		prefix = fmt.Sprintf("%s E%02d", seriesName, *item.IndexNumber)
	}
	if name := strings.TrimSpace(item.Name); name != "" {
		return prefix + " · " + name
	}
	return prefix
}

type analyticsHistogramDTO struct {
	Metric  string    `json:"metric,omitempty"`
	Unit    string    `json:"unit,omitempty"`
	Count   uint64    `json:"count"`
	Sum     float64   `json:"sum"`
	Buckets []float64 `json:"buckets"`
	Counts  []uint64  `json:"counts"`
}

func analyticsHistogramFrom(h telemetry.HistogramSnapshot) analyticsHistogramDTO {
	buckets := append([]float64{}, h.Buckets...)
	counts := append([]uint64{}, h.Counts...)
	return analyticsHistogramDTO{
		Count: h.Count, Sum: h.Sum, Buckets: buckets, Counts: counts,
	}
}

type analyticsRingDTO struct {
	Capacity      int        `json:"capacity"`
	Retained      int        `json:"retained"`
	OldestEventAt *time.Time `json:"oldest_event_at"`
	NewestEventAt *time.Time `json:"newest_event_at"`
}

type analyticsSummaryDTO struct {
	GeneratedAt  time.Time                        `json:"generated_at"`
	Counters     map[string]int64                 `json:"counters"`
	Gauges       map[string]float64               `json:"gauges"`
	Histograms   map[string]analyticsHistogramDTO `json:"histograms"`
	EventCounts  map[string]int64                 `json:"event_counts"`
	Invalid      uint64                           `json:"invalid"`
	Ring         analyticsRingDTO                 `json:"ring"`
	RecentEvents []analyticsEventDTO              `json:"recent_events"`
}

type analyticsEventsDTO struct {
	Events     []analyticsEventDTO `json:"events"`
	NextCursor *string             `json:"next_cursor"`
}

func copyInt64Map(in map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copyFloat64Map(in map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// recordAnalyticsRead counts one handled admin analytics/transcode read.
func (s *Server) recordAnalyticsRead() {
	s.telemetry.Inc(telemetry.MetricAnalyticsAPIRequests)
}

func (s *Server) routeAnalyticsSummary() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		names := s.newAnalyticsNames(r.Context())
		snap := s.telemetry.Snapshot()
		generatedAt := snap.GeneratedAt
		if generatedAt.IsZero() {
			generatedAt = s.now().UTC()
		}
		dto := analyticsSummaryDTO{
			GeneratedAt: generatedAt.UTC(),
			Counters:    copyInt64Map(snap.Counters),
			Gauges:      copyFloat64Map(snap.Gauges),
			Histograms:  make(map[string]analyticsHistogramDTO, len(snap.Histograms)),
			EventCounts: copyInt64Map(snap.EventCounts),
			Invalid:     snap.Invalid,
			Ring: analyticsRingDTO{
				Capacity: snap.RingSize,
				Retained: len(snap.Events),
			},
			RecentEvents: []analyticsEventDTO{},
		}
		for name, h := range snap.Histograms {
			dto.Histograms[name] = analyticsHistogramFrom(h)
		}
		if len(snap.Events) > 0 {
			oldest := snap.Events[0].At.UTC()
			newest := snap.Events[len(snap.Events)-1].At.UTC()
			dto.Ring.OldestEventAt = &oldest
			dto.Ring.NewestEventAt = &newest
			start := 0
			if len(snap.Events) > maxSummaryRecentEvents {
				start = len(snap.Events) - maxSummaryRecentEvents
			}
			for _, ev := range snap.Events[start:] {
				dto.RecentEvents = append(dto.RecentEvents, analyticsEventFrom(ev, names))
			}
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeAnalyticsEvents() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsEventsLimit, maxAnalyticsEventsLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		query := telemetry.EventQuery{Limit: limit}
		if raw := q.Get("type"); raw != "" {
			if !telemetry.IsEventName(raw) {
				writeValidation(w, http.StatusBadRequest, FieldError{Field: "type", Message: "unknown event type"})
				return
			}
			query.Type = telemetry.EventName(raw)
		}
		if raw := q.Get("cursor"); raw != "" {
			seq, ok := decodeEventsCursor(raw)
			if !ok {
				writeValidation(w, http.StatusBadRequest, FieldError{Field: "cursor", Message: "cursor is invalid"})
				return
			}
			query.AfterSeq = seq
		}
		if raw := q.Get("since"); raw != "" {
			t, ok := parseQueryTime(raw)
			if !ok {
				writeValidation(w, http.StatusBadRequest, FieldError{Field: "since", Message: "must be an RFC 3339 timestamp"})
				return
			}
			query.Since = t
		}
		if raw := q.Get("before"); raw != "" {
			t, ok := parseQueryTime(raw)
			if !ok {
				writeValidation(w, http.StatusBadRequest, FieldError{Field: "before", Message: "must be an RFC 3339 timestamp"})
				return
			}
			query.Before = t
		}
		if !query.Since.IsZero() && !query.Before.IsZero() && query.Before.Before(query.Since) {
			writeValidation(w, http.StatusBadRequest, FieldError{Field: "before", Message: "must not be earlier than since"})
			return
		}
		page := s.telemetry.EventsPage(query)
		names := s.newAnalyticsNames(r.Context())
		dto := analyticsEventsDTO{Events: make([]analyticsEventDTO, 0, len(page.Events))}
		for _, ev := range page.Events {
			dto.Events = append(dto.Events, analyticsEventFrom(ev, names))
		}
		if page.HasMore && page.NextSeq > 0 {
			cursor := encodeEventsCursor(page.NextSeq)
			dto.NextCursor = &cursor
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeAnalyticsHistogram(name string) *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		h, ok := s.telemetry.Histogram(name)
		if !ok {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "no such histogram metric"))
			return
		}
		dto := analyticsHistogramFrom(h)
		dto.Metric = name
		if def, ok := telemetry.MetricDefs()[telemetry.MetricName(name)]; ok {
			dto.Unit = def.Unit
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func parseBoundedLimit(raw string, def, max int, field string) (int, *FieldError) {
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > max {
		return 0, &FieldError{Field: field, Message: fmt.Sprintf("must be between 1 and %d", max)}
	}
	return n, nil
}

func parseQueryTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// Events cursors are opaque base64url tokens wrapping the last returned
// event's recorder sequence number.
func encodeEventsCursor(seq uint64) string {
	return base64.RawURLEncoding.EncodeToString([]byte("s:" + strconv.FormatUint(seq, 10)))
}

func decodeEventsCursor(raw string) (uint64, bool) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, false
	}
	text := string(b)
	if !strings.HasPrefix(text, "s:") {
		return 0, false
	}
	seq, err := strconv.ParseUint(strings.TrimPrefix(text, "s:"), 10, 64)
	if err != nil || seq == 0 {
		return 0, false
	}
	return seq, true
}

// --- transcode read API ---

type transcodeResourcesDTO struct {
	CPU int `json:"cpu"`
	GPU int `json:"gpu"`
}

type transcodeWorkerDTO struct {
	ID           string                `json:"id"`
	Kind         string                `json:"kind"`
	Capacity     transcodeResourcesDTO `json:"capacity"`
	Used         transcodeResourcesDTO `json:"used"`
	Reserved     transcodeResourcesDTO `json:"reserved"`
	RunningJobs  int                   `json:"running_jobs"`
	FinishedJobs int                   `json:"finished_jobs"`
}

type transcodeWorkerListDTO struct {
	GeneratedAt time.Time            `json:"generated_at"`
	Workers     []transcodeWorkerDTO `json:"workers"`
}

type transcodeJobDTO struct {
	Key              string                `json:"key"`
	Owner            string                `json:"owner"`
	OwnerName        string                `json:"owner_name,omitempty"`
	ItemID           string                `json:"item_id"`
	ItemName         string                `json:"item_name,omitempty"`
	WorkerID         *string               `json:"worker_id"`
	State            string                `json:"state"`
	Cost             transcodeResourcesDTO `json:"cost"`
	VideoCodec       string                `json:"video_codec,omitempty"`
	AudioCodec       string                `json:"audio_codec,omitempty"`
	TranscodeReasons []string              `json:"transcode_reasons,omitempty"`
	EnqueuedAt       time.Time             `json:"enqueued_at"`
	StartedAt        *time.Time            `json:"started_at"`
	FinishedAt       *time.Time            `json:"finished_at"`
	WaitMS           int64                 `json:"wait_ms"`
	RunMS            *int64                `json:"run_ms"`
}

type transcodeOwnerDTO struct {
	Owner     string `json:"owner"`
	OwnerName string `json:"owner_name,omitempty"`
	Active    int    `json:"active"`
	Queued    int    `json:"queued"`
	Quota     *int   `json:"quota"`
}

type transcodeSummaryDTO struct {
	Workers      int  `json:"workers"`
	Running      int  `json:"running"`
	Starting     int  `json:"starting"`
	Queued       int  `json:"queued"`
	FinishedHeld int  `json:"finished_held"`
	Tracked      int  `json:"tracked"`
	Owners       int  `json:"owners"`
	MaxPerUser   *int `json:"max_per_user"`
}

type transcodeJobsDTO struct {
	GeneratedAt time.Time           `json:"generated_at"`
	Jobs        []transcodeJobDTO   `json:"jobs"`
	Owners      []transcodeOwnerDTO `json:"owners"`
	Summary     transcodeSummaryDTO `json:"summary"`
	Truncated   bool                `json:"truncated"`
}

func resourcesDTO(cpu, gpu int) transcodeResourcesDTO {
	return transcodeResourcesDTO{CPU: cpu, GPU: gpu}
}

func costDTO(c transcode.Cost) transcodeResourcesDTO {
	return transcodeResourcesDTO{CPU: c.CPU, GPU: c.GPU}
}

func optionalQuota(quota int) *int {
	if quota <= 0 {
		return nil
	}
	v := quota
	return &v
}

func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	out := v
	return &out
}

func (s *Server) currentTranscodeSnapshot() transcode.SchedulerSnapshot {
	var snap transcode.SchedulerSnapshot
	if s.transcodeSnapshots != nil {
		snap = s.transcodeSnapshots()
	}
	if snap.GeneratedAt.IsZero() {
		snap.GeneratedAt = s.now().UTC()
	}
	return snap
}

func (s *Server) routeTranscodeWorkers() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		snap := s.currentTranscodeSnapshot()
		dto := transcodeWorkerListDTO{
			GeneratedAt: snap.GeneratedAt.UTC(),
			Workers:     make([]transcodeWorkerDTO, 0, len(snap.Workers)),
		}
		for _, ws := range snap.Workers {
			kind := ws.Kind
			if kind == "" {
				kind = "unknown"
			}
			dto.Workers = append(dto.Workers, transcodeWorkerDTO{
				ID:           ws.ID,
				Kind:         kind,
				Capacity:     resourcesDTO(ws.Capacity.CPU, ws.Capacity.GPU),
				Used:         costDTO(ws.Used),
				Reserved:     costDTO(ws.Reserved),
				RunningJobs:  ws.RunningJobs,
				FinishedJobs: ws.FinishedJobs,
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeTranscodeJobs() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultTranscodeJobsLimit, maxTranscodeJobsLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		stateFilter := q.Get("state")
		switch stateFilter {
		case "", "queued", "starting", "running", "finished":
		default:
			writeValidation(w, http.StatusBadRequest, FieldError{Field: "state", Message: "must be queued, starting, running or finished"})
			return
		}
		ownerFilter := q.Get("owner")
		snap := s.currentTranscodeSnapshot()
		names := s.newAnalyticsNames(r.Context())

		all := make([]transcodeJobDTO, 0, len(snap.Jobs)+len(snap.Queued))
		for _, j := range snap.Jobs {
			state := j.State
			if state == "" {
				state = "running"
			}
			if stateFilter != "" && stateFilter != state {
				continue
			}
			if ownerFilter != "" && ownerFilter != j.Owner {
				continue
			}
			item := transcodeJobDTO{
				Key: j.Key, Owner: j.Owner, OwnerName: names.owner(j.Owner), ItemID: j.ItemID, ItemName: names.item(j.ItemID),
				WorkerID: optionalString(j.WorkerID), State: state,
				Cost: costDTO(j.Cost), VideoCodec: j.VideoCodec, AudioCodec: j.AudioCodec,
				TranscodeReasons: append([]string(nil), j.TranscodeReasons...),
				EnqueuedAt:       j.EnqueuedAt.UTC(), WaitMS: j.WaitMS, RunMS: &j.RunMS,
			}
			if !j.StartedAt.IsZero() {
				started := j.StartedAt.UTC()
				item.StartedAt = &started
			}
			if j.FinishedAt != nil {
				finished := j.FinishedAt.UTC()
				item.FinishedAt = &finished
			}
			all = append(all, item)
		}
		for _, qj := range snap.Queued {
			state := qj.State
			if state == "" {
				state = "queued"
			}
			if stateFilter != "" && stateFilter != state {
				continue
			}
			if ownerFilter != "" && ownerFilter != qj.Owner {
				continue
			}
			all = append(all, transcodeJobDTO{
				Key: qj.Key, Owner: qj.Owner, OwnerName: names.owner(qj.Owner), ItemID: qj.ItemID, ItemName: names.item(qj.ItemID),
				WorkerID: optionalString(qj.WorkerID), State: state,
				Cost: costDTO(qj.Cost), VideoCodec: qj.VideoCodec, AudioCodec: qj.AudioCodec,
				TranscodeReasons: append([]string(nil), qj.TranscodeReasons...),
				EnqueuedAt:       qj.EnqueuedAt.UTC(), WaitMS: qj.WaitMS,
			})
		}
		sort.SliceStable(all, func(i, j int) bool {
			pi, pj := transcodeStateOrder(all[i].State), transcodeStateOrder(all[j].State)
			if pi != pj {
				return pi < pj
			}
			if !all[i].EnqueuedAt.Equal(all[j].EnqueuedAt) {
				return all[i].EnqueuedAt.Before(all[j].EnqueuedAt)
			}
			return all[i].Key < all[j].Key
		})

		dto := transcodeJobsDTO{
			GeneratedAt: snap.GeneratedAt.UTC(),
			Jobs:        []transcodeJobDTO{},
			Owners:      []transcodeOwnerDTO{},
			Summary: transcodeSummaryDTO{
				Workers:      snap.Summary.Workers,
				Running:      snap.Summary.Running,
				Starting:     snap.Summary.Starting,
				Queued:       snap.Summary.Queued,
				FinishedHeld: snap.Summary.FinishedHeld,
				Tracked:      snap.Summary.Tracked,
				Owners:       snap.Summary.Owners,
				MaxPerUser:   optionalQuota(snap.Summary.MaxPerUser),
			},
		}
		if len(all) > limit {
			dto.Truncated = true
			all = all[:limit]
		}
		dto.Jobs = append(dto.Jobs, all...)

		owners := append([]transcodeOwnerDTO{}, makeOwnersDTO(snap.Owners, names)...)
		sort.SliceStable(owners, func(i, j int) bool { return owners[i].Owner < owners[j].Owner })
		if len(owners) > limit {
			dto.Truncated = true
			owners = owners[:limit]
		}
		dto.Owners = append(dto.Owners, owners...)
		writeJSON(w, http.StatusOK, dto)
	}}
}

func makeOwnersDTO(list []transcode.OwnerSnapshot, names *analyticsNames) []transcodeOwnerDTO {
	out := make([]transcodeOwnerDTO, 0, len(list))
	for _, o := range list {
		out = append(out, transcodeOwnerDTO{
			Owner: o.Owner, OwnerName: names.owner(o.Owner), Active: o.Active, Queued: o.Queued, Quota: optionalQuota(o.Quota),
		})
	}
	return out
}

func transcodeStateOrder(state string) int {
	switch state {
	case "running":
		return 0
	case "starting":
		return 1
	case "queued":
		return 2
	case "finished":
		return 3
	default:
		return 4
	}
}
