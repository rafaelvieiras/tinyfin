package native

import (
	"net/http"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const (
	defaultAnalyticsPlaybackLimit = 50
	maxAnalyticsPlaybackLimit     = 200
	defaultTranscodeHistoryLimit  = 50
	maxTranscodeHistoryLimit      = 200
	maxAnalyticsOwnerFilterLen    = 200
)

type analyticsHistoryActivityBucketDTO struct {
	Period      string `json:"period"`
	Plays       int    `json:"plays"`
	ActiveUsers int    `json:"active_users"`
	Completed   int    `json:"completed"`
}

type analyticsPlaybackHistoryItemDTO struct {
	PlaySessionID      string     `json:"play_session_id"`
	Owner              string     `json:"owner"`
	OwnerName          string     `json:"owner_name,omitempty"`
	DeviceID           string     `json:"device_id"`
	DeviceName         string     `json:"device_name,omitempty"`
	ItemID             string     `json:"item_id"`
	ItemName           string     `json:"item_name,omitempty"`
	PlayMethod         string     `json:"play_method"`
	PositionTicks      int64      `json:"position_ticks"`
	PositionSeconds    float64    `json:"position_seconds"`
	RuntimeTicks       int64      `json:"runtime_ticks"`
	RuntimeSeconds     float64    `json:"runtime_seconds"`
	DurationSeconds    float64    `json:"duration_seconds"`
	StartedAt          time.Time  `json:"started_at"`
	LastActivityAt     time.Time  `json:"last_activity_at"`
	EndedAt            *time.Time `json:"ended_at"`
	Completed          bool       `json:"completed"`
	PrimaryImageTag    string     `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string     `json:"primary_image_item_id,omitempty"`
}

type analyticsActivityHistoryDTO struct {
	GeneratedAt time.Time                           `json:"generated_at"`
	Range       analyticsRangeDTO                   `json:"range"`
	Library     string                              `json:"library,omitempty"`
	Limit       int                                 `json:"limit"`
	Offset      int                                 `json:"offset"`
	Total       int                                 `json:"total"`
	HasMore     bool                                `json:"has_more"`
	Buckets     []analyticsHistoryActivityBucketDTO `json:"buckets"`
	History     []analyticsPlaybackHistoryItemDTO   `json:"history"`
}

type transcodeHistoryItemDTO struct {
	JobKey           string                `json:"job_key"`
	Owner            string                `json:"owner"`
	OwnerName        string                `json:"owner_name,omitempty"`
	DeviceID         string                `json:"device_id"`
	DeviceName       string                `json:"device_name,omitempty"`
	ItemID           string                `json:"item_id"`
	ItemName         string                `json:"item_name,omitempty"`
	WorkerID         string                `json:"worker_id"`
	State            string                `json:"state"`
	Cost             transcodeResourcesDTO `json:"cost"`
	VideoCodec       string                `json:"video_codec,omitempty"`
	AudioCodec       string                `json:"audio_codec,omitempty"`
	TranscodeReasons []string              `json:"transcode_reasons,omitempty"`
	Reason           string                `json:"reason,omitempty"`
	WaitMS           int64                 `json:"wait_ms"`
	RunMS            int64                 `json:"run_ms"`
	EnqueuedAt       time.Time             `json:"enqueued_at"`
	StartedAt        *time.Time            `json:"started_at"`
	FinishedAt       *time.Time            `json:"finished_at"`
}

type transcodeHistoryDTO struct {
	GeneratedAt time.Time                 `json:"generated_at"`
	Total       int                       `json:"total"`
	Limit       int                       `json:"limit"`
	Offset      int                       `json:"offset"`
	HasMore     bool                      `json:"has_more"`
	Items       []transcodeHistoryItemDTO `json:"items"`
}

type transcodeLatencyDTO struct {
	Samples int    `json:"samples"`
	P50MS   *int64 `json:"p50_ms"`
	P95MS   *int64 `json:"p95_ms"`
}

type transcodeStateCountsDTO struct {
	Queued   int `json:"queued"`
	Started  int `json:"started"`
	Finished int `json:"finished"`
	Failed   int `json:"failed"`
	Stopped  int `json:"stopped"`
	Rejected int `json:"rejected"`
}

type transcodeTopOwnerDTO struct {
	Owner     string `json:"owner"`
	OwnerName string `json:"owner_name,omitempty"`
	Jobs      int    `json:"jobs"`
}

type transcodeTopItemDTO struct {
	ItemID   string `json:"item_id"`
	ItemName string `json:"item_name,omitempty"`
	Jobs     int    `json:"jobs"`
}

type transcodeStatsDTO struct {
	GeneratedAt time.Time               `json:"generated_at"`
	Range       analyticsRangeDTO       `json:"range"`
	Total       int                     `json:"total"`
	States      transcodeStateCountsDTO `json:"states"`
	Finished    int                     `json:"finished"`
	Failed      int                     `json:"failed"`
	Stopped     int                     `json:"stopped"`
	Rejected    int                     `json:"rejected"`
	Workers     int                     `json:"workers"`
	WaitMS      transcodeLatencyDTO     `json:"wait_ms"`
	RunMS       transcodeLatencyDTO     `json:"run_ms"`
	TopOwners   []transcodeTopOwnerDTO  `json:"top_owners"`
	TopItems    []transcodeTopItemDTO   `json:"top_items"`
}

// validAnalyticsOwnerFilter bounds the optional owner filter to the character
// set used by stable account, device and anonymous owner ids.
func validAnalyticsOwnerFilter(raw string) bool {
	if len(raw) > maxAnalyticsOwnerFilterLen {
		return false
	}
	for _, r := range raw {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			continue
		}
		switch r {
		case '-', '_', '.', ':', '@', '|', '+':
			continue
		}
		return false
	}
	return true
}

func validTranscodeHistoryState(state string) bool {
	switch state {
	case "", storage.TranscodeHistoryQueued, storage.TranscodeHistoryStarted,
		storage.TranscodeHistoryFinished, storage.TranscodeHistoryFailed,
		storage.TranscodeHistoryStopped, storage.TranscodeHistoryRejected:
		return true
	}
	return false
}

func secondsFromTicks(ticks int64) float64 {
	if ticks <= 0 {
		return 0
	}
	return float64(ticks) / 1e7
}

func secondsBetween(from, to time.Time) float64 {
	if from.IsZero() || to.IsZero() || !to.After(from) {
		return 0
	}
	return to.Sub(from).Seconds()
}

func (s *Server) routeAnalyticsActivity() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		now := s.now().UTC()
		window, ferr := parseAnalyticsRange(q.Get("range"), now)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsPlaybackLimit, maxAnalyticsPlaybackLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		offset, ferr := parseAnalyticsOffset(q.Get("offset"))
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		libID, libName, ferr, notFound := s.analyticsLibraryParam(r.Context(), r)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		if notFound {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "library not found"))
			return
		}
		filter := storage.PlaybackHistoryFilter{From: window.From, To: window.To, LibraryID: libID, Limit: limit, Offset: offset}
		buckets, err := s.store.PlaybackActivityBuckets(r.Context(), filter, window.Bucket)
		if err != nil {
			writeInternal(w, err)
			return
		}
		page, err := s.store.PlaybackHistoryPage(r.Context(), filter)
		if err != nil {
			writeInternal(w, err)
			return
		}
		byPeriod := make(map[string]storage.PlaybackActivityBucket, len(buckets))
		for _, b := range buckets {
			byPeriod[b.Period] = b
		}
		names := s.newAnalyticsNames(r.Context())
		dto := analyticsActivityHistoryDTO{
			GeneratedAt: now, Range: window.analyticsRangeDTO,
			Limit: limit, Offset: offset, Total: page.Total,
			HasMore: offset+len(page.Items) < page.Total,
			Buckets: make([]analyticsHistoryActivityBucketDTO, 0, len(window.Periods)),
			History: make([]analyticsPlaybackHistoryItemDTO, 0, len(page.Items)),
		}
		if libID != nil {
			dto.Library = string(*libID)
			_ = libName
		}
		for _, period := range window.Periods {
			b := byPeriod[period]
			dto.Buckets = append(dto.Buckets, analyticsHistoryActivityBucketDTO{
				Period: period, Plays: b.Plays, ActiveUsers: b.ActiveUsers, Completed: b.Completed,
			})
		}
		for _, row := range page.Items {
			end := row.LastActivityAt
			if row.EndedAt != nil {
				end = *row.EndedAt
			}
			var endedAt *time.Time
			if row.EndedAt != nil {
				t := row.EndedAt.UTC()
				endedAt = &t
			}
			dto.History = append(dto.History, analyticsPlaybackHistoryItemDTO{
				PlaySessionID: row.PlaySessionID,
				Owner:         string(row.UserID), OwnerName: names.owner(string(row.UserID)),
				DeviceID: string(row.DeviceID), DeviceName: names.device(string(row.DeviceID)),
				ItemID: string(row.ItemID), ItemName: names.item(string(row.ItemID)),
				PlayMethod:    row.PlayMethod,
				PositionTicks: row.PositionTicks, PositionSeconds: secondsFromTicks(row.PositionTicks),
				RuntimeTicks: row.RuntimeTicks, RuntimeSeconds: secondsFromTicks(row.RuntimeTicks),
				DurationSeconds: secondsBetween(row.StartedAt, end),
				StartedAt:       row.StartedAt.UTC(), LastActivityAt: row.LastActivityAt.UTC(), EndedAt: endedAt,
				Completed:       row.Completed,
				PrimaryImageTag: row.PrimaryImageTag, PrimaryImageItemID: string(row.ImageItemID),
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeTranscodeHistory() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultTranscodeHistoryLimit, maxTranscodeHistoryLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		offset, ferr := parseAnalyticsOffset(q.Get("offset"))
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		state := strings.TrimSpace(q.Get("state"))
		if !validTranscodeHistoryState(state) {
			writeValidation(w, http.StatusBadRequest, FieldError{Field: "state", Message: "must be queued, started, finished, failed, stopped or rejected"})
			return
		}
		owner := strings.TrimSpace(q.Get("owner"))
		if owner != "" && !validAnalyticsOwnerFilter(owner) {
			writeValidation(w, http.StatusBadRequest, FieldError{Field: "owner", Message: "must be 1 to 200 characters of letters, digits or -_.:@|+"})
			return
		}
		page, err := s.store.TranscodeHistoryPage(r.Context(), storage.TranscodeHistoryFilter{
			State: state, Owner: owner, Limit: limit, Offset: offset,
		})
		if err != nil {
			writeInternal(w, err)
			return
		}
		names := s.newAnalyticsNames(r.Context())
		dto := transcodeHistoryDTO{
			GeneratedAt: s.now().UTC(), Total: page.Total, Limit: limit, Offset: offset,
			HasMore: offset+len(page.Items) < page.Total,
			Items:   make([]transcodeHistoryItemDTO, 0, len(page.Items)),
		}
		for _, row := range page.Items {
			var started, finished *time.Time
			if row.StartedAt != nil {
				t := row.StartedAt.UTC()
				started = &t
			}
			if row.FinishedAt != nil {
				t := row.FinishedAt.UTC()
				finished = &t
			}
			dto.Items = append(dto.Items, transcodeHistoryItemDTO{
				JobKey: row.JobKey, Owner: row.Owner, OwnerName: names.owner(row.Owner),
				DeviceID: string(row.DeviceID), DeviceName: names.device(string(row.DeviceID)),
				ItemID: string(row.ItemID), ItemName: names.item(string(row.ItemID)),
				WorkerID: row.WorkerID, State: row.State,
				Cost:       resourcesDTO(row.CostCPU, row.CostGPU),
				VideoCodec: row.VideoCodec, AudioCodec: row.AudioCodec,
				TranscodeReasons: append([]string(nil), row.TranscodeReasons...),
				Reason:           row.Reason, WaitMS: row.WaitMS, RunMS: row.RunMS,
				EnqueuedAt: row.EnqueuedAt.UTC(), StartedAt: started, FinishedAt: finished,
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeTranscodeStats() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		now := s.now().UTC()
		window, ferr := parseAnalyticsRange(r.URL.Query().Get("range"), now)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		stats, err := s.store.TranscodeStats(r.Context(), window.From, window.To)
		if err != nil {
			writeInternal(w, err)
			return
		}
		names := s.newAnalyticsNames(r.Context())
		dto := transcodeStatsDTO{
			GeneratedAt: now, Range: window.analyticsRangeDTO,
			Total: stats.Total,
			States: transcodeStateCountsDTO{
				Queued: stats.States.Queued, Started: stats.States.Started, Finished: stats.States.Finished,
				Failed: stats.States.Failed, Stopped: stats.States.Stopped, Rejected: stats.States.Rejected,
			},
			Finished: stats.States.Finished, Failed: stats.States.Failed,
			Stopped: stats.States.Stopped, Rejected: stats.States.Rejected,
			Workers:   stats.Workers,
			WaitMS:    transcodeLatencyDTO{Samples: stats.WaitSamples, P50MS: stats.WaitP50MS, P95MS: stats.WaitP95MS},
			RunMS:     transcodeLatencyDTO{Samples: stats.RunSamples, P50MS: stats.RunP50MS, P95MS: stats.RunP95MS},
			TopOwners: make([]transcodeTopOwnerDTO, 0, len(stats.TopOwners)),
			TopItems:  make([]transcodeTopItemDTO, 0, len(stats.TopItems)),
		}
		for _, row := range stats.TopOwners {
			dto.TopOwners = append(dto.TopOwners, transcodeTopOwnerDTO{
				Owner: row.Owner, OwnerName: names.owner(row.Owner), Jobs: row.Jobs,
			})
		}
		for _, row := range stats.TopItems {
			dto.TopItems = append(dto.TopItems, transcodeTopItemDTO{
				ItemID: string(row.ItemID), ItemName: names.item(string(row.ItemID)), Jobs: row.Jobs,
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}
