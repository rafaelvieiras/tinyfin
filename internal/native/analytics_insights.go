package native

import (
	"net/http"
	"sort"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// Content insights bounds (docs/17, docs/24, D30, DIV-68).
const (
	defaultContentInsightsLimit = 20
	maxContentInsightsLimit     = 100
	defaultSnapshotWindowDays   = 90
	maxSnapshotWindowDays       = 365
	maxQualityProfileBuckets    = 8
	snapshotDateLayout          = "2006-01-02"
)

type analyticsSnapshotWindowDTO struct {
	From string `json:"from"`
	To   string `json:"to"`
	Days int    `json:"days"`
}

type analyticsMovieBlockDTO struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	LibraryID          string `json:"library_id"`
	LibraryName        string `json:"library_name"`
	SizeBytes          int64  `json:"size_bytes"`
	Resolution         string `json:"resolution"`
	VideoCodec         string `json:"video_codec"`
	Watched            bool   `json:"watched"`
	PrimaryImageTag    string `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string `json:"primary_image_item_id,omitempty"`
}

type analyticsMovieTreemapDTO struct {
	Total      int                      `json:"total"`
	TotalBytes int64                    `json:"total_bytes"`
	Returned   int                      `json:"returned"`
	Omitted    int                      `json:"omitted"`
	Truncated  bool                     `json:"truncated"`
	Items      []analyticsMovieBlockDTO `json:"items"`
}

type analyticsSeriesBlockDTO struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	LibraryID          string   `json:"library_id"`
	LibraryName        string   `json:"library_name"`
	SizeBytes          int64    `json:"size_bytes"`
	EpisodeCount       int      `json:"episode_count"`
	SeasonCount        int      `json:"season_count"`
	CommunityRating    *float64 `json:"community_rating"`
	Watched            bool     `json:"watched"`
	PrimaryImageTag    string   `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string   `json:"primary_image_item_id,omitempty"`
}

type analyticsSeriesTreemapDTO struct {
	Total      int                       `json:"total"`
	TotalBytes int64                     `json:"total_bytes"`
	Returned   int                       `json:"returned"`
	Omitted    int                       `json:"omitted"`
	Truncated  bool                      `json:"truncated"`
	Items      []analyticsSeriesBlockDTO `json:"items"`
}

type analyticsRatingPointDTO struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	CommunityRating    float64 `json:"community_rating"`
	ProductionYear     *int    `json:"production_year"`
	RuntimeSeconds     float64 `json:"runtime_seconds"`
	SizeBytes          int64   `json:"size_bytes"`
	PrimaryImageTag    string  `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string  `json:"primary_image_item_id,omitempty"`
}

type analyticsRatingScatterDTO struct {
	Total     int                       `json:"total"`
	Unrated   int                       `json:"unrated"`
	Returned  int                       `json:"returned"`
	Omitted   int                       `json:"omitted"`
	Truncated bool                      `json:"truncated"`
	Items     []analyticsRatingPointDTO `json:"items"`
}

type analyticsGrowthDayDTO struct {
	Date         string `json:"date"`
	Items        int    `json:"items"`
	TotalBytes   int64  `json:"total_bytes"`
	WatchedItems int    `json:"watched_items"`
	Libraries    int    `json:"libraries"`
}

type analyticsGrowthDTO struct {
	Status              string                  `json:"status"`
	From                *string                 `json:"from"`
	To                  *string                 `json:"to"`
	SnapshotDays        int                     `json:"snapshot_days"`
	Days                []analyticsGrowthDayDTO `json:"days"`
	First               *analyticsGrowthDayDTO  `json:"first"`
	Last                *analyticsGrowthDayDTO  `json:"last"`
	DeltaBytes          int64                   `json:"delta_bytes"`
	DeltaItems          int                     `json:"delta_items"`
	EstimatedDailyBytes *int64                  `json:"estimated_daily_bytes"`
}

type analyticsProfileBucketDTO struct {
	Value string `json:"value"`
	Items int    `json:"items"`
}

type analyticsQualityDayDTO struct {
	Date                    string                      `json:"date"`
	Resolutions             []analyticsProfileBucketDTO `json:"resolutions"`
	VideoCodecs             []analyticsProfileBucketDTO `json:"video_codecs"`
	ProfileMissing          bool                        `json:"profile_missing"`
	LibrariesWithProfile    int                         `json:"libraries_with_profile"`
	LibrariesWithoutProfile int                         `json:"libraries_without_profile"`
}

type analyticsQualityDTO struct {
	SnapshotDays int                      `json:"snapshot_days"`
	Days         []analyticsQualityDayDTO `json:"days"`
}

type analyticsAudioItemDTO struct {
	ID                 string  `json:"id"`
	Name               string  `json:"name"`
	Album              string  `json:"album"`
	AlbumArtist        string  `json:"album_artist"`
	SizeBytes          int64   `json:"size_bytes"`
	RuntimeSeconds     float64 `json:"runtime_seconds"`
	Watched            bool    `json:"watched"`
	PrimaryImageTag    string  `json:"primary_image_tag,omitempty"`
	PrimaryImageItemID string  `json:"primary_image_item_id,omitempty"`
}

type analyticsAudioCoverageDTO struct {
	Items          int                                   `json:"items"`
	TotalBytes     int64                                 `json:"total_bytes"`
	RuntimeSeconds float64                               `json:"runtime_seconds"`
	WatchedItems   int                                   `json:"watched_items"`
	WatchedPercent float64                               `json:"watched_percent"`
	Distributions  map[string][]analyticsDistributionDTO `json:"distributions"`
	TopItems       []analyticsAudioItemDTO               `json:"top_items"`
}

type analyticsContentInsightsDTO struct {
	GeneratedAt    time.Time                  `json:"generated_at"`
	Library        string                     `json:"library,omitempty"`
	Limit          int                        `json:"limit"`
	SnapshotWindow analyticsSnapshotWindowDTO `json:"snapshot_window"`
	Movies         analyticsMovieTreemapDTO   `json:"movies"`
	Series         analyticsSeriesTreemapDTO  `json:"series"`
	Ratings        analyticsRatingScatterDTO  `json:"rating_scatter"`
	Growth         analyticsGrowthDTO         `json:"growth"`
	Quality        analyticsQualityDTO        `json:"quality"`
	Audio          analyticsAudioCoverageDTO  `json:"audio"`
}

func analyticsSnapshotWindow(now time.Time, days int) (analyticsSnapshotWindowDTO, string, string) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	from := today.AddDate(0, 0, -(days - 1))
	return analyticsSnapshotWindowDTO{
		From: from.Format(snapshotDateLayout),
		To:   today.Format(snapshotDateLayout),
		Days: days,
	}, from.Format(snapshotDateLayout), today.Format(snapshotDateLayout)
}

func profileBuckets(counts map[string]int) []analyticsProfileBucketDTO {
	out := make([]analyticsProfileBucketDTO, 0, len(counts))
	for value, items := range counts {
		if value == "" || items <= 0 {
			continue
		}
		out = append(out, analyticsProfileBucketDTO{Value: value, Items: items})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Items != out[j].Items {
			return out[i].Items > out[j].Items
		}
		return out[i].Value < out[j].Value
	})
	if len(out) > maxQualityProfileBuckets {
		out = out[:maxQualityProfileBuckets]
	}
	return out
}

func (s *Server) routeAnalyticsContentInsights() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		now := s.now().UTC()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultContentInsightsLimit, maxContentInsightsLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		days, ferr := parseBoundedLimit(q.Get("days"), defaultSnapshotWindowDays, maxSnapshotWindowDays, "days")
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
		ctx := r.Context()
		dto := analyticsContentInsightsDTO{
			GeneratedAt: now, Limit: limit,
			Movies:  analyticsMovieTreemapDTO{Items: []analyticsMovieBlockDTO{}},
			Series:  analyticsSeriesTreemapDTO{Items: []analyticsSeriesBlockDTO{}},
			Ratings: analyticsRatingScatterDTO{Items: []analyticsRatingPointDTO{}},
			Growth: analyticsGrowthDTO{
				Status: "empty", Days: []analyticsGrowthDayDTO{},
			},
			Quality: analyticsQualityDTO{Days: []analyticsQualityDayDTO{}},
			Audio: analyticsAudioCoverageDTO{
				Distributions: map[string][]analyticsDistributionDTO{
					"audio_codec": {}, "container": {}, "genre": {}, "decade": {},
				},
				TopItems: []analyticsAudioItemDTO{},
			},
		}
		if libID != nil {
			dto.Library = string(*libID)
		}
		window, fromDate, toDate := analyticsSnapshotWindow(now, days)
		dto.SnapshotWindow = window

		movieBlocks, err := s.store.AnalyticsMovieBlocks(ctx, libID, limit)
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Movies.Total, dto.Movies.TotalBytes = movieBlocks.Total, movieBlocks.TotalBytes
		for _, block := range movieBlocks.Items {
			dto.Movies.Items = append(dto.Movies.Items, analyticsMovieBlockDTO{
				ID: string(block.ID), Name: block.Name, LibraryID: string(block.LibraryID),
				LibraryName: block.LibraryName, SizeBytes: block.SizeBytes,
				Resolution: block.Resolution, VideoCodec: block.VideoCodec, Watched: block.Watched,
				PrimaryImageTag: block.PrimaryImageTag, PrimaryImageItemID: string(block.ImageItemID),
			})
		}
		dto.Movies.Returned = len(dto.Movies.Items)
		dto.Movies.Omitted = maxInt(0, dto.Movies.Total-dto.Movies.Returned)
		dto.Movies.Truncated = dto.Movies.Omitted > 0

		seriesBlocks, err := s.store.AnalyticsSeriesBlocks(ctx, libID, limit)
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Series.Total, dto.Series.TotalBytes = seriesBlocks.Total, seriesBlocks.TotalBytes
		for _, block := range seriesBlocks.Items {
			dto.Series.Items = append(dto.Series.Items, analyticsSeriesBlockDTO{
				ID: string(block.ID), Name: block.Name, LibraryID: string(block.LibraryID),
				LibraryName: block.LibraryName, SizeBytes: block.SizeBytes,
				EpisodeCount: block.EpisodeCount, SeasonCount: block.SeasonCount,
				CommunityRating: block.CommunityRating, Watched: block.Watched,
				PrimaryImageTag: block.PrimaryImageTag, PrimaryImageItemID: string(block.ImageItemID),
			})
		}
		dto.Series.Returned = len(dto.Series.Items)
		dto.Series.Omitted = maxInt(0, dto.Series.Total-dto.Series.Returned)
		dto.Series.Truncated = dto.Series.Omitted > 0

		ratings, err := s.store.AnalyticsRatingScatter(ctx, libID, limit)
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Ratings.Total, dto.Ratings.Unrated = ratings.Total, ratings.Unrated
		for _, point := range ratings.Items {
			dto.Ratings.Items = append(dto.Ratings.Items, analyticsRatingPointDTO{
				ID: string(point.ID), Name: point.Name, CommunityRating: point.CommunityRating,
				ProductionYear: point.ProductionYear,
				RuntimeSeconds: float64(point.RuntimeTicks) / 1e7, SizeBytes: point.SizeBytes,
				PrimaryImageTag: point.PrimaryImageTag, PrimaryImageItemID: string(point.ImageItemID),
			})
		}
		dto.Ratings.Returned = len(dto.Ratings.Items)
		dto.Ratings.Omitted = maxInt(0, dto.Ratings.Total-dto.Ratings.Returned)
		dto.Ratings.Truncated = dto.Ratings.Omitted > 0

		// Daily snapshots for growth and quality evolution. Rows are bounded
		// by the 365-day retention and the requested window.
		snapshots, err := s.store.AnalyticsLibrarySnapshots(ctx, fromDate, toDate)
		if err != nil {
			writeInternal(w, err)
			return
		}
		type qualityAgg struct {
			resolutions map[string]int
			codecs      map[string]int
			withProfile int
			without     int
		}
		growthByDate := map[string]analyticsGrowthDayDTO{}
		qualityByDate := map[string]*qualityAgg{}
		for _, row := range snapshots {
			if libID != nil && row.LibraryID != *libID {
				continue
			}
			g := growthByDate[row.SnapshotDate]
			g.Date = row.SnapshotDate
			g.Items += row.Items
			g.TotalBytes += row.TotalBytes
			g.WatchedItems += row.WatchedItems
			g.Libraries++
			growthByDate[row.SnapshotDate] = g

			q := qualityByDate[row.SnapshotDate]
			if q == nil {
				q = &qualityAgg{resolutions: map[string]int{}, codecs: map[string]int{}}
				qualityByDate[row.SnapshotDate] = q
			}
			if row.ResolutionProfile != nil || row.VideoCodecProfile != nil {
				q.withProfile++
			} else {
				q.without++
			}
			for value, count := range row.ResolutionProfile {
				q.resolutions[value] += count
			}
			for value, count := range row.VideoCodecProfile {
				q.codecs[value] += count
			}
		}
		dates := make([]string, 0, len(growthByDate))
		for date := range growthByDate {
			dates = append(dates, date)
		}
		sort.Strings(dates)
		for _, date := range dates {
			dto.Growth.Days = append(dto.Growth.Days, growthByDate[date])
			q := qualityByDate[date]
			dto.Quality.Days = append(dto.Quality.Days, analyticsQualityDayDTO{
				Date:                    date,
				Resolutions:             profileBuckets(q.resolutions),
				VideoCodecs:             profileBuckets(q.codecs),
				ProfileMissing:          q.withProfile == 0,
				LibrariesWithProfile:    q.withProfile,
				LibrariesWithoutProfile: q.without,
			})
		}
		dto.Growth.SnapshotDays = len(dto.Growth.Days)
		dto.Quality.SnapshotDays = len(dto.Growth.Days)
		switch {
		case len(dto.Growth.Days) == 0:
			dto.Growth.Status = "empty"
		case len(dto.Growth.Days) == 1:
			dto.Growth.Status = "insufficient"
		default:
			dto.Growth.Status = "ok"
		}
		if n := len(dto.Growth.Days); n > 0 {
			from, to := dto.Growth.Days[0].Date, dto.Growth.Days[n-1].Date
			dto.Growth.From, dto.Growth.To = &from, &to
			first, last := dto.Growth.Days[0], dto.Growth.Days[n-1]
			dto.Growth.First, dto.Growth.Last = &first, &last
			if n >= 2 {
				dto.Growth.DeltaBytes = last.TotalBytes - first.TotalBytes
				dto.Growth.DeltaItems = last.Items - first.Items
				firstDay, firstErr := time.Parse(snapshotDateLayout, first.Date)
				lastDay, lastErr := time.Parse(snapshotDateLayout, last.Date)
				if firstErr == nil && lastErr == nil {
					if elapsed := int(lastDay.Sub(firstDay).Hours() / 24); elapsed > 0 {
						estimate := (last.TotalBytes - first.TotalBytes) / int64(elapsed)
						dto.Growth.EstimatedDailyBytes = &estimate
					}
				}
			}
		}

		// Bounded audio/music coverage: summary plus top codecs, containers,
		// genres and decades for Audio items in the selected library scope.
		audioFilter := storage.AnalyticsItemFilter{LibraryID: libID, MediaTypes: []storage.ItemType{storage.ItemTypeAudio}}
		audioTotals, err := s.store.AnalyticsTotals(ctx, audioFilter)
		if err != nil {
			writeInternal(w, err)
			return
		}
		dto.Audio.Items = audioTotals.Items
		dto.Audio.TotalBytes = audioTotals.TotalBytes
		dto.Audio.RuntimeSeconds = float64(audioTotals.RuntimeTicks) / 1e7
		dto.Audio.WatchedItems = audioTotals.WatchedItems
		dto.Audio.WatchedPercent = roundAnalyticsPercent(audioTotals.WatchedItems, audioTotals.Items)
		for _, dim := range []string{"audio_codec", "container", "genre", "decade"} {
			rows, err := s.store.AnalyticsDistribution(ctx, audioFilter, dim, limit)
			if err != nil {
				writeInternal(w, err)
				return
			}
			out := make([]analyticsDistributionDTO, 0, len(rows))
			for _, row := range rows {
				out = append(out, analyticsDistributionDTO{Value: row.Value, Items: row.Items, Bytes: row.Bytes})
			}
			dto.Audio.Distributions[dim] = out
		}
		audioItems, err := s.store.AnalyticsAudioItems(ctx, libID, limit)
		if err != nil {
			writeInternal(w, err)
			return
		}
		for _, item := range audioItems {
			dto.Audio.TopItems = append(dto.Audio.TopItems, analyticsAudioItemDTO{
				ID: string(item.ID), Name: item.Name, Album: item.Album, AlbumArtist: item.AlbumArtist,
				SizeBytes: item.SizeBytes, RuntimeSeconds: float64(item.RuntimeTicks) / 1e7,
				Watched:         item.Watched,
				PrimaryImageTag: item.PrimaryImageTag, PrimaryImageItemID: string(item.ImageItemID),
			})
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
