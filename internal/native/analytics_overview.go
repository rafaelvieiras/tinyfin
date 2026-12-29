package native

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

const (
	defaultAnalyticsDistributionLimit = 10
	maxAnalyticsDistributionLimit     = 50
	defaultAnalyticsStaleDays         = 30
	maxAnalyticsStaleDays             = 3650
	defaultAnalyticsStaleLimit        = 50
	maxAnalyticsStaleLimit            = 200
	maxAnalyticsStaleOffset           = 1_000_000
)

var analyticsDistributionDimensions = []string{
	"resolution", "video_codec", "audio_codec", "container", "genre",
	"decade", "rating", "studio", "actor", "director", "writer",
}

var analyticsMediaLeafTypes = []storage.ItemType{
	storage.ItemTypeMovie, storage.ItemTypeEpisode, storage.ItemTypeVideo,
	storage.ItemTypeAudio, storage.ItemTypeMusicVideo,
}

type analyticsRangeDTO struct {
	Key  string    `json:"key"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

type analyticsActivityBucketDTO struct {
	Period      string `json:"period"`
	Plays       int    `json:"plays"`
	ActiveUsers int    `json:"active_users"`
}

type analyticsWarningDTO struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

type analyticsTranscodeOverviewDTO struct {
	Workers      int   `json:"workers"`
	Running      int   `json:"running"`
	Starting     int   `json:"starting"`
	Queued       int   `json:"queued"`
	FinishedHeld int   `json:"finished_held"`
	Failed       int64 `json:"failed"`
	Rejected     int64 `json:"rejected"`
}

type analyticsOverviewDTO struct {
	GeneratedAt   time.Time                     `json:"generated_at"`
	Range         analyticsRangeDTO             `json:"range"`
	Sessions      int                           `json:"sessions"`
	ActiveStreams int                           `json:"active_streams"`
	Plays         int                           `json:"plays"`
	ActiveUsers   int                           `json:"active_users"`
	Libraries     int                           `json:"libraries"`
	Items         int                           `json:"items"`
	Movies        int                           `json:"movies"`
	Series        int                           `json:"series"`
	Episodes      int                           `json:"episodes"`
	Audio         int                           `json:"audio"`
	TotalBytes    int64                         `json:"total_bytes"`
	WatchedItems  int                           `json:"watched_items"`
	StaleItems    int                           `json:"stale_items"`
	StaleDays     int                           `json:"stale_days"`
	Transcode     analyticsTranscodeOverviewDTO `json:"transcode"`
	Activity      []analyticsActivityBucketDTO  `json:"activity"`
	Warnings      []analyticsWarningDTO         `json:"warnings"`
}

type analyticsItemSummaryDTO struct {
	Items        int     `json:"items"`
	Movies       int     `json:"movies"`
	Series       int     `json:"series"`
	Episodes     int     `json:"episodes"`
	Audio        int     `json:"audio"`
	TotalBytes   int64   `json:"total_bytes"`
	RuntimeSecs  float64 `json:"runtime_seconds"`
	WatchedItems int     `json:"watched_items"`
	WatchedPct   float64 `json:"watched_percent"`
}

type analyticsItemRefDTO struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Type               string     `json:"type"`
	LibraryID          string     `json:"library_id"`
	LibraryName        string     `json:"library_name"`
	SizeBytes          int64      `json:"size_bytes"`
	RuntimeSeconds     float64    `json:"runtime_seconds"`
	ProductionYear     *int       `json:"production_year,omitempty"`
	DateCreated        *time.Time `json:"date_created,omitempty"`
	PrimaryImageTag    string     `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string     `json:"primary_image_item_id,omitempty"`
}

type analyticsExtremesDTO struct {
	Largest  *analyticsItemRefDTO `json:"largest"`
	Smallest *analyticsItemRefDTO `json:"smallest"`
	Longest  *analyticsItemRefDTO `json:"longest"`
	Shortest *analyticsItemRefDTO `json:"shortest"`
	Newest   *analyticsItemRefDTO `json:"newest"`
	Oldest   *analyticsItemRefDTO `json:"oldest"`
}

type analyticsDistributionDTO struct {
	Value string `json:"value"`
	Items int    `json:"items"`
	Bytes int64  `json:"bytes"`
}

type analyticsDateCountDTO struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

type analyticsContentDTO struct {
	GeneratedAt   time.Time                             `json:"generated_at"`
	Library       string                                `json:"library,omitempty"`
	MediaType     string                                `json:"media_type"`
	Summary       analyticsItemSummaryDTO               `json:"summary"`
	Extremes      analyticsExtremesDTO                  `json:"extremes"`
	Distributions map[string][]analyticsDistributionDTO `json:"distributions"`
	Additions     []analyticsDateCountDTO               `json:"additions"`
}

type analyticsLibrarySummaryDTO struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	CollectionType string `json:"collection_type"`
	Items          int    `json:"items"`
	Movies         int    `json:"movies"`
	Series         int    `json:"series"`
	Episodes       int    `json:"episodes"`
	Audio          int    `json:"audio"`
	TotalBytes     int64  `json:"total_bytes"`
	WatchedItems   int    `json:"watched_items"`
}

type analyticsStorageDTO struct {
	GeneratedAt time.Time                    `json:"generated_at"`
	TotalBytes  int64                        `json:"total_bytes"`
	Items       int                          `json:"items"`
	Libraries   []analyticsLibrarySummaryDTO `json:"libraries"`
	Largest     *analyticsItemRefDTO         `json:"largest"`
	Smallest    *analyticsItemRefDTO         `json:"smallest"`
}

type analyticsStaleItemDTO struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Type               string     `json:"type"`
	LibraryID          string     `json:"library_id"`
	LibraryName        string     `json:"library_name"`
	SizeBytes          int64      `json:"size_bytes"`
	LastPlayed         *time.Time `json:"last_played_at"`
	NeverPlayed        bool       `json:"never_played"`
	PrimaryImageTag    string     `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string     `json:"primary_image_item_id,omitempty"`
}

type analyticsStaleDTO struct {
	GeneratedAt time.Time               `json:"generated_at"`
	Days        int                     `json:"days"`
	Total       int                     `json:"total"`
	Items       []analyticsStaleItemDTO `json:"items"`
}

type analyticsRangeWindow struct {
	analyticsRangeDTO
	Bucket  string
	Periods []string
}

func parseAnalyticsRange(key string, now time.Time) (analyticsRangeWindow, *FieldError) {
	if key == "" {
		key = "24h"
	}
	now = now.UTC()
	switch key {
	case "24h":
		hour := now.Truncate(time.Hour)
		from := hour.Add(-23 * time.Hour)
		periods := make([]string, 0, 24)
		for i := 0; i < 24; i++ {
			periods = append(periods, hour.Add(time.Duration(i-23)*time.Hour).Format("2006-01-02T15:00Z"))
		}
		return analyticsRangeWindow{analyticsRangeDTO{Key: key, From: from, To: now}, "hour", periods}, nil
	case "7d", "30d", "90d":
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		days := 7
		switch key {
		case "30d":
			days = 30
		case "90d":
			days = 90
		}
		from := day.AddDate(0, 0, -(days - 1))
		periods := make([]string, 0, days)
		for i := 0; i < days; i++ {
			periods = append(periods, day.AddDate(0, 0, -(days-1)+i).Format("2006-01-02"))
		}
		return analyticsRangeWindow{analyticsRangeDTO{Key: key, From: from, To: now}, "day", periods}, nil
	default:
		return analyticsRangeWindow{}, &FieldError{Field: "range", Message: "must be 24h, 7d, 30d or 90d"}
	}
}

// analyticsLibraryParam validates the optional library query member. It
// returns (nil, nil) when absent, a FieldError for a malformed id, and
// notFound when the id is well formed but no library has it.
func (s *Server) analyticsLibraryParam(ctx context.Context, r *http.Request) (*storage.LibraryID, string, *FieldError, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("library"))
	if raw == "" {
		return nil, "", nil, false
	}
	normalized, ok := guid.Normalize(raw)
	if !ok {
		return nil, "", &FieldError{Field: "library", Message: "must be a GUID"}, false
	}
	id := storage.LibraryID(normalized)
	lib, err := s.store.GetLibrary(ctx, id)
	if err != nil {
		return nil, "", nil, true
	}
	return &id, lib.Name, nil, false
}

func parseAnalyticsMediaType(raw string) (string, []storage.ItemType, *FieldError) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		raw = "all"
	}
	switch raw {
	case "all":
		return raw, nil, nil
	case "movie":
		return raw, []storage.ItemType{storage.ItemTypeMovie}, nil
	case "episode":
		return raw, []storage.ItemType{storage.ItemTypeEpisode}, nil
	case "audio":
		return raw, []storage.ItemType{storage.ItemTypeAudio}, nil
	case "video":
		return raw, []storage.ItemType{storage.ItemTypeVideo}, nil
	case "musicvideo":
		return raw, []storage.ItemType{storage.ItemTypeMusicVideo}, nil
	default:
		return "", nil, &FieldError{Field: "media_type", Message: "must be all, movie, episode, audio, video or musicvideo"}
	}
}

func parseAnalyticsDays(raw, field string) (int, *FieldError) {
	if raw == "" {
		return defaultAnalyticsStaleDays, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > maxAnalyticsStaleDays {
		return 0, &FieldError{Field: field, Message: fmt.Sprintf("must be between 1 and %d", maxAnalyticsStaleDays)}
	}
	return days, nil
}

func parseAnalyticsOffset(raw string) (int, *FieldError) {
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > maxAnalyticsStaleOffset {
		return 0, &FieldError{Field: "offset", Message: fmt.Sprintf("must be between 0 and %d", maxAnalyticsStaleOffset)}
	}
	return n, nil
}

func analyticsItemRef(b *storage.AnalyticsExtremeItem) *analyticsItemRefDTO {
	if b == nil {
		return nil
	}
	dto := &analyticsItemRefDTO{
		ID: string(b.ID), Name: b.Name, Type: string(b.Type),
		LibraryID: string(b.LibraryID), LibraryName: b.LibraryName,
		SizeBytes: b.Size, RuntimeSeconds: float64(b.RuntimeTicks) / 1e7,
		ProductionYear:  b.ProductionYear,
		PrimaryImageTag: b.PrimaryImageTag, PrimaryImageItemID: string(b.ImageItemID),
	}
	if !b.DateCreated.IsZero() {
		t := b.DateCreated.UTC()
		dto.DateCreated = &t
	}
	return dto
}

func roundAnalyticsPercent(part, total int) float64 {
	if total <= 0 {
		return 0
	}
	// Two decimals are enough for the admin panel and keep JSON stable.
	return float64(int(math.Round(float64(part)*10000/float64(total)))) / 100
}

func (s *Server) routeAnalyticsOverview() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		now := s.now().UTC()
		window, ferr := parseAnalyticsRange(q.Get("range"), now)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		staleDays, ferr := parseAnalyticsDays(q.Get("stale_days"), "stale_days")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		libID, _, ferr, notFound := s.analyticsLibraryParam(r.Context(), r)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		if notFound {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "library not found"))
			return
		}
		libs, err := s.store.AnalyticsLibraries(r.Context())
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto := analyticsOverviewDTO{
			GeneratedAt: now, Range: window.analyticsRangeDTO,
			StaleDays: staleDays,
			Activity:  []analyticsActivityBucketDTO{},
			Warnings:  []analyticsWarningDTO{},
		}
		for _, lib := range libs {
			if libID != nil && lib.LibraryID != *libID {
				continue
			}
			dto.Libraries++
			dto.Items += lib.Items
			dto.Movies += lib.Movies
			dto.Series += lib.Series
			dto.Episodes += lib.Episodes
			dto.Audio += lib.Audio
			dto.TotalBytes += lib.TotalBytes
			dto.WatchedItems += lib.WatchedItems
		}
		stalePage, err := s.store.AnalyticsStale(r.Context(), storage.AnalyticsStaleFilter{
			LibraryID: libID, Before: now.AddDate(0, 0, -staleDays), Limit: 1,
		})
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.StaleItems = stalePage.Total

		activity, err := s.store.AnalyticsActivity(r.Context(), window.From, window.To, window.Bucket, libID)
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Plays, dto.ActiveUsers = activity.Plays, activity.ActiveUsers
		byPeriod := make(map[string]storage.AnalyticsActivityBucket, len(activity.Buckets))
		for _, b := range activity.Buckets {
			byPeriod[b.Period] = b
		}
		for _, period := range window.Periods {
			b := byPeriod[period]
			dto.Activity = append(dto.Activity, analyticsActivityBucketDTO{Period: period, Plays: b.Plays, ActiveUsers: b.ActiveUsers})
		}

		snap := s.currentTranscodeSnapshot()
		tele := s.telemetry.Snapshot()
		dto.Transcode = analyticsTranscodeOverviewDTO{
			Workers: snap.Summary.Workers, Running: snap.Summary.Running, Starting: snap.Summary.Starting,
			Queued: snap.Summary.Queued, FinishedHeld: snap.Summary.FinishedHeld,
			Failed:   tele.EventCounts[string(telemetry.EventTranscodeFailed)],
			Rejected: tele.EventCounts[string(telemetry.EventTranscodeRejected)],
		}
		if s.playbackActivity != nil {
			dto.Sessions, dto.ActiveStreams = s.playbackActivity()
		}
		if dto.Transcode.Queued > 0 {
			dto.Warnings = append(dto.Warnings, analyticsWarningDTO{
				Code: "transcode_queue_waiting", Severity: "info",
				Message: fmt.Sprintf("%d transcode request(s) waiting in the admission queue.", dto.Transcode.Queued),
			})
		}
		if dto.Transcode.Failed > 0 || dto.Transcode.Rejected > 0 {
			dto.Warnings = append(dto.Warnings, analyticsWarningDTO{
				Code: "transcode_failures", Severity: "warning",
				Message: fmt.Sprintf("%d transcode failure(s) and %d rejection(s) since server start.", dto.Transcode.Failed, dto.Transcode.Rejected),
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeAnalyticsContent() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		now := s.now().UTC()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsDistributionLimit, maxAnalyticsDistributionLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		mediaType, mediaTypes, ferr := parseAnalyticsMediaType(q.Get("media_type"))
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		libID, _, ferr, notFound := s.analyticsLibraryParam(r.Context(), r)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		if notFound {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "library not found"))
			return
		}
		filter := storage.AnalyticsItemFilter{LibraryID: libID, MediaTypes: mediaTypes}
		totals, err := s.store.AnalyticsTotals(r.Context(), filter)
		if err != nil {
			writeInternal(w, err)
			return
		}
		extremes, err := s.store.AnalyticsExtremes(r.Context(), filter)
		if err != nil {
			writeInternal(w, err)
			return
		}
		monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		from := monthStart.AddDate(0, -11, 0)
		adds, err := s.store.AnalyticsAdditions(r.Context(), filter, from)
		if err != nil {
			writeInternal(w, err)
			return
		}
		addMap := make(map[string]int, len(adds))
		for _, a := range adds {
			addMap[a.Period] = a.Count
		}
		dto := analyticsContentDTO{
			GeneratedAt: now, MediaType: mediaType,
			Summary: analyticsItemSummaryDTO{
				Items: totals.Items, Movies: totals.Movies, Series: totals.Series, Episodes: totals.Episodes,
				Audio: totals.Audio, TotalBytes: totals.TotalBytes, RuntimeSecs: float64(totals.RuntimeTicks) / 1e7,
				WatchedItems: totals.WatchedItems, WatchedPct: roundAnalyticsPercent(totals.WatchedItems, totals.Items),
			},
			Extremes: analyticsExtremesDTO{
				Largest: analyticsItemRef(extremes.Largest), Smallest: analyticsItemRef(extremes.Smallest),
				Longest: analyticsItemRef(extremes.Longest), Shortest: analyticsItemRef(extremes.Shortest),
				Newest: analyticsItemRef(extremes.Newest), Oldest: analyticsItemRef(extremes.Oldest),
			},
			Distributions: make(map[string][]analyticsDistributionDTO, len(analyticsDistributionDimensions)),
			Additions:     make([]analyticsDateCountDTO, 0, 12),
		}
		if libID != nil {
			dto.Library = string(*libID)
		}
		for i := 0; i < 12; i++ {
			month := monthStart.AddDate(0, i-11, 0).Format("2006-01")
			dto.Additions = append(dto.Additions, analyticsDateCountDTO{Month: month, Count: addMap[month]})
		}
		for _, dim := range analyticsDistributionDimensions {
			rows, err := s.store.AnalyticsDistribution(r.Context(), filter, dim, limit)
			if err != nil {
				writeInternal(w, err)
				return
			}
			out := make([]analyticsDistributionDTO, 0, len(rows))
			for _, row := range rows {
				out = append(out, analyticsDistributionDTO{Value: row.Value, Items: row.Items, Bytes: row.Bytes})
			}
			dto.Distributions[dim] = out
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeAnalyticsStorage() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		libID, _, ferr, notFound := s.analyticsLibraryParam(r.Context(), r)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		if notFound {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "library not found"))
			return
		}
		libs, err := s.store.AnalyticsLibraries(r.Context())
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto := analyticsStorageDTO{GeneratedAt: s.now().UTC(), Libraries: []analyticsLibrarySummaryDTO{}}
		for _, lib := range libs {
			if libID != nil && lib.LibraryID != *libID {
				continue
			}
			dto.Libraries = append(dto.Libraries, analyticsLibrarySummaryDTO{
				ID: string(lib.LibraryID), Name: lib.Name, CollectionType: string(lib.CollectionType),
				Items: lib.Items, Movies: lib.Movies, Series: lib.Series, Episodes: lib.Episodes,
				Audio: lib.Audio, TotalBytes: lib.TotalBytes, WatchedItems: lib.WatchedItems,
			})
			dto.TotalBytes += lib.TotalBytes
			dto.Items += lib.Items
		}
		extremes, err := s.store.AnalyticsExtremes(r.Context(), storage.AnalyticsItemFilter{LibraryID: libID})
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Largest, dto.Smallest = analyticsItemRef(extremes.Largest), analyticsItemRef(extremes.Smallest)
		writeJSON(w, http.StatusOK, dto)
	}}
}

func (s *Server) routeAnalyticsStale() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		now := s.now().UTC()
		days, ferr := parseAnalyticsDays(q.Get("days"), "days")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsStaleLimit, maxAnalyticsStaleLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		offset, ferr := parseAnalyticsOffset(q.Get("offset"))
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		libID, _, ferr, notFound := s.analyticsLibraryParam(r.Context(), r)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		if notFound {
			writeProblem(w, newProblem(http.StatusNotFound, CodeNotFound, "library not found"))
			return
		}
		page, err := s.store.AnalyticsStale(r.Context(), storage.AnalyticsStaleFilter{
			LibraryID: libID, Before: now.AddDate(0, 0, -days), Limit: limit, Offset: offset,
		})
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto := analyticsStaleDTO{GeneratedAt: now, Days: days, Total: page.Total, Items: make([]analyticsStaleItemDTO, 0, len(page.Items))}
		for _, item := range page.Items {
			dto.Items = append(dto.Items, analyticsStaleItemDTO{
				ID: string(item.ID), Name: item.Name, Type: string(item.Type),
				LibraryID: string(item.LibraryID), LibraryName: item.LibraryName,
				SizeBytes: item.Size, LastPlayed: item.LastPlayed, NeverPlayed: item.NeverPlayed,
				PrimaryImageTag: item.PrimaryImageTag, PrimaryImageItemID: string(item.ImageItemID),
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}
