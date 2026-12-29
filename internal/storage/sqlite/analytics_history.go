package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// analyticsHistoryTopLimit bounds the top-owner/top-item lists of
// TranscodeStats (docs/24).
const analyticsHistoryTopLimit = 5

var playbackHistoryColumns = `play_session_id, device_id, user_id, item_id, play_method,
	position_ticks, runtime_ticks, started_at, last_activity_at, ended_at, completed`

var transcodeHistoryColumns = `job_key, owner, device_id, item_id, worker_id, state,
	cost_cpu, cost_gpu, video_codec, audio_codec, transcode_reasons, reason,
	wait_ms, run_ms, enqueued_at, started_at, finished_at`

func scanPlaybackHistory(rs rowScanner) (storage.PlaybackHistoryRecord, error) {
	var (
		row                            storage.PlaybackHistoryRecord
		id, device, user, item, method string
		ended                          sql.NullTime
		completed                      int
	)
	if err := rs.Scan(&id, &device, &user, &item, &method, &row.PositionTicks,
		&row.RuntimeTicks, &row.StartedAt, &row.LastActivityAt, &ended, &completed); err != nil {
		return storage.PlaybackHistoryRecord{}, err
	}
	row.PlaySessionID = id
	row.DeviceID = storage.DeviceID(device)
	row.UserID = storage.UserID(user)
	row.ItemID = storage.ItemID(item)
	row.PlayMethod = method
	if ended.Valid {
		t := ended.Time
		row.EndedAt = &t
	}
	row.Completed = completed != 0
	return row, nil
}

// scanPlaybackHistoryArtwork scans a playback history page row: the base
// playback_history columns plus the resolved Primary image tag and inherited
// owner columns selected by PlaybackHistoryPage.
func scanPlaybackHistoryArtwork(rs rowScanner) (storage.PlaybackHistoryRecord, error) {
	var (
		row                            storage.PlaybackHistoryRecord
		id, device, user, item, method string
		ended                          sql.NullTime
		completed                      int
		imageTag, imageOwner           string
	)
	if err := rs.Scan(&id, &device, &user, &item, &method, &row.PositionTicks,
		&row.RuntimeTicks, &row.StartedAt, &row.LastActivityAt, &ended, &completed,
		&imageTag, &imageOwner); err != nil {
		return storage.PlaybackHistoryRecord{}, err
	}
	row.PlaySessionID = id
	row.DeviceID = storage.DeviceID(device)
	row.UserID = storage.UserID(user)
	row.ItemID = storage.ItemID(item)
	row.PlayMethod = method
	if ended.Valid {
		t := ended.Time
		row.EndedAt = &t
	}
	row.Completed = completed != 0
	row.PrimaryImageTag = imageTag
	if imageOwner != "" {
		row.ImageItemID = storage.ItemID(imageOwner)
	}
	return row, nil
}

// UpsertPlaybackHistory stores one play session row. Repeated reports for the
// same play session update the row in place: the earliest start wins and a
// completed flag is sticky.
func (s *Store) UpsertPlaybackHistory(ctx context.Context, record storage.PlaybackHistoryRecord) error {
	if strings.TrimSpace(record.PlaySessionID) == "" {
		return fmt.Errorf("sqlite: playback history requires a play session id")
	}
	completed := 0
	if record.Completed {
		completed = 1
	}
	query := `INSERT INTO playback_history (` + playbackHistoryColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(play_session_id) DO UPDATE SET
			device_id = CASE WHEN excluded.device_id <> '' THEN excluded.device_id ELSE playback_history.device_id END,
			user_id = CASE WHEN excluded.user_id <> '' THEN excluded.user_id ELSE playback_history.user_id END,
			item_id = CASE WHEN excluded.item_id <> '' THEN excluded.item_id ELSE playback_history.item_id END,
			play_method = CASE WHEN excluded.play_method <> '' THEN excluded.play_method ELSE playback_history.play_method END,
			position_ticks = excluded.position_ticks,
			runtime_ticks = CASE WHEN excluded.runtime_ticks > 0 THEN excluded.runtime_ticks ELSE playback_history.runtime_ticks END,
			started_at = CASE WHEN excluded.started_at < playback_history.started_at THEN excluded.started_at ELSE playback_history.started_at END,
			last_activity_at = CASE WHEN excluded.last_activity_at > playback_history.last_activity_at THEN excluded.last_activity_at ELSE playback_history.last_activity_at END,
			ended_at = COALESCE(excluded.ended_at, playback_history.ended_at),
			completed = CASE WHEN excluded.completed > 0 THEN 1 ELSE playback_history.completed END`
	if _, err := s.exec(ctx, query,
		record.PlaySessionID, string(record.DeviceID), string(record.UserID), string(record.ItemID),
		record.PlayMethod, record.PositionTicks, record.RuntimeTicks, record.StartedAt,
		record.LastActivityAt, record.EndedAt, completed); err != nil {
		return fmt.Errorf("sqlite: upserting playback history %q: %w", record.PlaySessionID, err)
	}
	return nil
}

// GetPlaybackHistory returns one play session row.
func (s *Store) GetPlaybackHistory(ctx context.Context, playSessionID string) (storage.PlaybackHistoryRecord, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+playbackHistoryColumns+` FROM playback_history WHERE play_session_id = ?`, playSessionID)
	rec, err := scanPlaybackHistory(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return storage.PlaybackHistoryRecord{}, fmt.Errorf("sqlite: playback history %q not found: %w", playSessionID, err)
		}
		return storage.PlaybackHistoryRecord{}, fmt.Errorf("sqlite: getting playback history %q: %w", playSessionID, err)
	}
	return rec, nil
}

func playbackHistoryWhere(filter storage.PlaybackHistoryFilter) (string, []any) {
	conds := []string{"p.started_at >= ?", "p.started_at < ?"}
	args := []any{filter.From, filter.To}
	if filter.LibraryID != nil {
		conds = append(conds, "p.item_id IN (SELECT id FROM items WHERE library_id = ?)")
		args = append(args, string(*filter.LibraryID))
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

// PlaybackHistoryPage returns one bounded newest-first page in [From, To).
func (s *Store) PlaybackHistoryPage(ctx context.Context, filter storage.PlaybackHistoryFilter) (storage.PlaybackHistoryPage, error) {
	if filter.Limit <= 0 {
		return storage.PlaybackHistoryPage{}, fmt.Errorf("sqlite: PlaybackHistoryPage: Limit must be > 0, got %d", filter.Limit)
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	where, args := playbackHistoryWhere(filter)
	out := storage.PlaybackHistoryPage{Items: []storage.PlaybackHistoryRecord{}}
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM playback_history p `+where, args...).Scan(&out.Total); err != nil {
		return out, fmt.Errorf("sqlite: counting playback history: %w", err)
	}
	query := `SELECT p.play_session_id, p.device_id, p.user_id, p.item_id, p.play_method,
		p.position_ticks, p.runtime_ticks, p.started_at, p.last_activity_at, p.ended_at, p.completed,
		` + analyticsPrimaryImageTagSQL("i") + `, ` + analyticsPrimaryImageOwnerSQL("i") + `
		FROM playback_history p LEFT JOIN items i ON i.id = p.item_id ` + where +
		` ORDER BY p.started_at DESC, p.play_session_id DESC LIMIT ? OFFSET ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, filter.Limit, filter.Offset)...)
	if err != nil {
		return out, fmt.Errorf("sqlite: playback history page: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		rec, err := scanPlaybackHistoryArtwork(rows)
		if err != nil {
			return out, fmt.Errorf("sqlite: scanning playback history: %w", err)
		}
		out.Items = append(out.Items, rec)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("sqlite: iterating playback history: %w", err)
	}
	return out, nil
}

// PlaybackActivityBuckets groups playback sessions by UTC hour or day.
func (s *Store) PlaybackActivityBuckets(ctx context.Context, filter storage.PlaybackHistoryFilter, bucket string) ([]storage.PlaybackActivityBucket, error) {
	var format string
	switch bucket {
	case "hour":
		format = `substr(CAST(p.started_at AS TEXT), 1, 10) || 'T' || substr(CAST(p.started_at AS TEXT), 12, 2) || ':00Z'`
	case "day":
		format = `substr(CAST(p.started_at AS TEXT), 1, 10)`
	default:
		return nil, fmt.Errorf("sqlite: PlaybackActivityBuckets: unknown bucket %q", bucket)
	}
	where, args := playbackHistoryWhere(filter)
	query := `SELECT ` + format + ` AS period, COUNT(*),
		COUNT(DISTINCT CASE WHEN p.user_id <> '' THEN p.user_id END),
		COALESCE(SUM(CASE WHEN p.completed <> 0 THEN 1 ELSE 0 END), 0)
		FROM playback_history p ` + where + ` GROUP BY period ORDER BY period ASC`
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: playback activity buckets: %w", err)
	}
	defer rows.Close()
	out := []storage.PlaybackActivityBucket{}
	for rows.Next() {
		var (
			period sql.NullString
			b      storage.PlaybackActivityBucket
		)
		if err := rows.Scan(&period, &b.Plays, &b.ActiveUsers, &b.Completed); err != nil {
			return nil, fmt.Errorf("sqlite: scanning playback activity bucket: %w", err)
		}
		if period.Valid && period.String != "" {
			b.Period = period.String
			out = append(out, b)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating playback activity buckets: %w", err)
	}
	return out, nil
}

// PrunePlaybackHistory deletes sessions started before before.
func (s *Store) PrunePlaybackHistory(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.exec(ctx, `DELETE FROM playback_history WHERE started_at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("sqlite: pruning playback history: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func encodeTranscodeReasons(reasons []string) string {
	if reasons == nil {
		reasons = []string{}
	}
	b, err := json.Marshal(reasons)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func scanTranscodeHistory(rs rowScanner) (storage.TranscodeHistoryRecord, error) {
	var (
		row                         storage.TranscodeHistoryRecord
		key, owner, device, item    string
		worker, state, video, audio string
		reasonsRaw, reason          string
		started, finished           sql.NullTime
	)
	if err := rs.Scan(&key, &owner, &device, &item, &worker, &state, &row.CostCPU, &row.CostGPU,
		&video, &audio, &reasonsRaw, &reason, &row.WaitMS, &row.RunMS,
		&row.EnqueuedAt, &started, &finished); err != nil {
		return storage.TranscodeHistoryRecord{}, err
	}
	row.JobKey = key
	row.Owner = owner
	row.DeviceID = storage.DeviceID(device)
	row.ItemID = storage.ItemID(item)
	row.WorkerID = worker
	row.State = state
	row.VideoCodec = video
	row.AudioCodec = audio
	row.Reason = reason
	row.TranscodeReasons = []string{}
	if reasonsRaw != "" {
		if err := json.Unmarshal([]byte(reasonsRaw), &row.TranscodeReasons); err != nil {
			return storage.TranscodeHistoryRecord{}, fmt.Errorf("sqlite: decoding transcode history reasons: %w", err)
		}
		if row.TranscodeReasons == nil {
			row.TranscodeReasons = []string{}
		}
	}
	if started.Valid {
		t := started.Time
		row.StartedAt = &t
	}
	if finished.Valid {
		t := finished.Time
		row.FinishedAt = &t
	}
	return row, nil
}

// UpsertTranscodeHistory stores one job's latest lifecycle state. JobKey is
// the unique row key so queued/started/finished for one job never duplicate.
func (s *Store) UpsertTranscodeHistory(ctx context.Context, record storage.TranscodeHistoryRecord) error {
	if strings.TrimSpace(record.JobKey) == "" {
		return fmt.Errorf("sqlite: transcode history requires a job key")
	}
	if strings.TrimSpace(record.State) == "" {
		return fmt.Errorf("sqlite: transcode history requires a state")
	}
	query := `INSERT INTO transcode_history (` + transcodeHistoryColumns + `)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(job_key) DO UPDATE SET
			owner = CASE WHEN excluded.owner <> '' THEN excluded.owner ELSE transcode_history.owner END,
			device_id = CASE WHEN excluded.device_id <> '' THEN excluded.device_id ELSE transcode_history.device_id END,
			item_id = CASE WHEN excluded.item_id <> '' THEN excluded.item_id ELSE transcode_history.item_id END,
			worker_id = CASE WHEN excluded.worker_id <> '' THEN excluded.worker_id ELSE transcode_history.worker_id END,
			state = excluded.state,
			cost_cpu = excluded.cost_cpu,
			cost_gpu = excluded.cost_gpu,
			video_codec = CASE WHEN excluded.video_codec <> '' THEN excluded.video_codec ELSE transcode_history.video_codec END,
			audio_codec = CASE WHEN excluded.audio_codec <> '' THEN excluded.audio_codec ELSE transcode_history.audio_codec END,
			transcode_reasons = CASE WHEN excluded.transcode_reasons <> '[]' THEN excluded.transcode_reasons ELSE transcode_history.transcode_reasons END,
			reason = CASE WHEN excluded.reason <> '' THEN excluded.reason ELSE transcode_history.reason END,
			wait_ms = excluded.wait_ms,
			run_ms = excluded.run_ms,
			enqueued_at = CASE WHEN excluded.enqueued_at < transcode_history.enqueued_at THEN excluded.enqueued_at ELSE transcode_history.enqueued_at END,
			started_at = COALESCE(excluded.started_at, transcode_history.started_at),
			finished_at = COALESCE(excluded.finished_at, transcode_history.finished_at)`
	if _, err := s.exec(ctx, query,
		record.JobKey, record.Owner, string(record.DeviceID), string(record.ItemID), record.WorkerID,
		record.State, record.CostCPU, record.CostGPU, record.VideoCodec, record.AudioCodec,
		encodeTranscodeReasons(record.TranscodeReasons), record.Reason, record.WaitMS, record.RunMS,
		record.EnqueuedAt, record.StartedAt, record.FinishedAt); err != nil {
		return fmt.Errorf("sqlite: upserting transcode history %q: %w", record.JobKey, err)
	}
	return nil
}

// GetTranscodeHistory returns one job's latest state.
func (s *Store) GetTranscodeHistory(ctx context.Context, jobKey string) (storage.TranscodeHistoryRecord, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+transcodeHistoryColumns+` FROM transcode_history WHERE job_key = ?`, jobKey)
	rec, err := scanTranscodeHistory(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return storage.TranscodeHistoryRecord{}, fmt.Errorf("sqlite: transcode history %q not found: %w", jobKey, err)
		}
		return storage.TranscodeHistoryRecord{}, fmt.Errorf("sqlite: getting transcode history %q: %w", jobKey, err)
	}
	return rec, nil
}

// TranscodeHistoryPage returns one bounded newest-first page.
func (s *Store) TranscodeHistoryPage(ctx context.Context, filter storage.TranscodeHistoryFilter) (storage.TranscodeHistoryPage, error) {
	if filter.Limit <= 0 {
		return storage.TranscodeHistoryPage{}, fmt.Errorf("sqlite: TranscodeHistoryPage: Limit must be > 0, got %d", filter.Limit)
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	conds := []string{}
	args := []any{}
	if filter.State != "" {
		conds = append(conds, "state = ?")
		args = append(args, filter.State)
	}
	if filter.Owner != "" {
		conds = append(conds, "owner = ?")
		args = append(args, filter.Owner)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	out := storage.TranscodeHistoryPage{Items: []storage.TranscodeHistoryRecord{}}
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM transcode_history `+where, args...).Scan(&out.Total); err != nil {
		return out, fmt.Errorf("sqlite: counting transcode history: %w", err)
	}
	query := `SELECT ` + transcodeHistoryColumns + ` FROM transcode_history ` + where +
		` ORDER BY enqueued_at DESC, job_key DESC LIMIT ? OFFSET ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, filter.Limit, filter.Offset)...)
	if err != nil {
		return out, fmt.Errorf("sqlite: transcode history page: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		rec, err := scanTranscodeHistory(rows)
		if err != nil {
			return out, fmt.Errorf("sqlite: scanning transcode history: %w", err)
		}
		out.Items = append(out.Items, rec)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("sqlite: iterating transcode history: %w", err)
	}
	return out, nil
}

// transcodePercentile returns the nearest-rank percentile of column over the
// rows selected by where/args, or nil when there are no samples.
func (s *Store) transcodePercentile(ctx context.Context, column, where string, args []any, p float64, samples int) (*int64, error) {
	if samples <= 0 {
		return nil, nil
	}
	rank := int(math.Ceil(p * float64(samples)))
	if rank < 1 {
		rank = 1
	}
	if rank > samples {
		rank = samples
	}
	query := `SELECT ` + column + ` FROM transcode_history WHERE ` + where +
		` ORDER BY ` + column + ` ASC LIMIT 1 OFFSET ?`
	var value int64
	if err := s.ex.QueryRowContext(ctx, query, append(append([]any{}, args...), rank-1)...).Scan(&value); err != nil {
		return nil, err
	}
	return &value, nil
}

// TranscodeStats aggregates jobs enqueued in [from, to). Percentiles use the
// nearest-rank method over non-empty samples; with no samples the percentile
// pointers stay nil.
func (s *Store) TranscodeStats(ctx context.Context, from, to time.Time) (storage.TranscodeStats, error) {
	out := storage.TranscodeStats{
		TopOwners: []storage.TranscodeOwnerCount{},
		TopItems:  []storage.TranscodeItemCount{},
	}
	rangeConds := []string{"enqueued_at >= ?", "enqueued_at < ?"}
	rangeArgs := []any{from, to}
	rangeWhere := strings.Join(rangeConds, " AND ")

	rows, err := s.ex.QueryContext(ctx, `SELECT state, COUNT(*) FROM transcode_history WHERE `+rangeWhere+` GROUP BY state`, rangeArgs...)
	if err != nil {
		return out, fmt.Errorf("sqlite: transcode stats states: %w", err)
	}
	for rows.Next() {
		var (
			state string
			n     int
		)
		if err := rows.Scan(&state, &n); err != nil {
			rows.Close()
			return out, fmt.Errorf("sqlite: scanning transcode stats state: %w", err)
		}
		out.Total += n
		switch state {
		case storage.TranscodeHistoryQueued:
			out.States.Queued = n
		case storage.TranscodeHistoryStarted:
			out.States.Started = n
		case storage.TranscodeHistoryFinished:
			out.States.Finished = n
		case storage.TranscodeHistoryFailed:
			out.States.Failed = n
		case storage.TranscodeHistoryStopped:
			out.States.Stopped = n
		case storage.TranscodeHistoryRejected:
			out.States.Rejected = n
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, fmt.Errorf("sqlite: iterating transcode stats states: %w", err)
	}
	rows.Close()

	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(DISTINCT worker_id) FROM transcode_history WHERE `+rangeWhere+` AND worker_id <> ''`, rangeArgs...).Scan(&out.Workers); err != nil {
		return out, fmt.Errorf("sqlite: transcode stats workers: %w", err)
	}

	waitExtra := `state IN ('started','finished','failed','stopped','rejected')`
	waitWhere := rangeWhere + ` AND ` + waitExtra
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM transcode_history WHERE `+waitWhere, rangeArgs...).Scan(&out.WaitSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode wait samples: %w", err)
	}
	if out.WaitP50MS, err = s.transcodePercentile(ctx, "wait_ms", waitWhere, rangeArgs, 0.50, out.WaitSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode wait p50: %w", err)
	}
	if out.WaitP95MS, err = s.transcodePercentile(ctx, "wait_ms", waitWhere, rangeArgs, 0.95, out.WaitSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode wait p95: %w", err)
	}

	runWhere := rangeWhere + ` AND state IN ('finished','failed','stopped') AND started_at IS NOT NULL`
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM transcode_history WHERE `+runWhere, rangeArgs...).Scan(&out.RunSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode run samples: %w", err)
	}
	if out.RunP50MS, err = s.transcodePercentile(ctx, "run_ms", runWhere, rangeArgs, 0.50, out.RunSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode run p50: %w", err)
	}
	if out.RunP95MS, err = s.transcodePercentile(ctx, "run_ms", runWhere, rangeArgs, 0.95, out.RunSamples); err != nil {
		return out, fmt.Errorf("sqlite: transcode run p95: %w", err)
	}

	ownerRows, err := s.ex.QueryContext(ctx, `SELECT owner, COUNT(*) FROM transcode_history WHERE `+rangeWhere+
		` AND owner <> '' GROUP BY owner ORDER BY COUNT(*) DESC, owner ASC LIMIT ?`, append(rangeArgs, analyticsHistoryTopLimit)...)
	if err != nil {
		return out, fmt.Errorf("sqlite: transcode top owners: %w", err)
	}
	for ownerRows.Next() {
		var row storage.TranscodeOwnerCount
		if err := ownerRows.Scan(&row.Owner, &row.Jobs); err != nil {
			ownerRows.Close()
			return out, fmt.Errorf("sqlite: scanning transcode top owner: %w", err)
		}
		out.TopOwners = append(out.TopOwners, row)
	}
	if err := ownerRows.Err(); err != nil {
		ownerRows.Close()
		return out, fmt.Errorf("sqlite: iterating transcode top owners: %w", err)
	}
	ownerRows.Close()

	itemRows, err := s.ex.QueryContext(ctx, `SELECT item_id, COUNT(*) FROM transcode_history WHERE `+rangeWhere+
		` AND item_id <> '' GROUP BY item_id ORDER BY COUNT(*) DESC, item_id ASC LIMIT ?`, append(rangeArgs, analyticsHistoryTopLimit)...)
	if err != nil {
		return out, fmt.Errorf("sqlite: transcode top items: %w", err)
	}
	for itemRows.Next() {
		var (
			id  string
			row storage.TranscodeItemCount
		)
		if err := itemRows.Scan(&id, &row.Jobs); err != nil {
			itemRows.Close()
			return out, fmt.Errorf("sqlite: scanning transcode top item: %w", err)
		}
		row.ItemID = storage.ItemID(id)
		out.TopItems = append(out.TopItems, row)
	}
	if err := itemRows.Err(); err != nil {
		itemRows.Close()
		return out, fmt.Errorf("sqlite: iterating transcode top items: %w", err)
	}
	itemRows.Close()
	return out, nil
}

// PruneTranscodeHistory deletes jobs enqueued before before.
func (s *Store) PruneTranscodeHistory(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.exec(ctx, `DELETE FROM transcode_history WHERE enqueued_at < ?`, before)
	if err != nil {
		return 0, fmt.Errorf("sqlite: pruning transcode history: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// maxSnapshotProfileKeys bounds the profile maps accepted by storage even if
// a caller hands in a larger distribution (docs/24, D30).
const maxSnapshotProfileKeys = 16

// snapshotProfileValue stores an explicit profile map as a compact bounded
// JSON object, including an empty map as "{}". A nil map is stored as NULL
// so it is distinguishable from a recorded empty profile. Keys are trimmed
// and overlong keys are dropped; a bounded top-N keeps the stored JSON compact.
func snapshotProfileValue(profile map[string]int) any {
	if profile == nil {
		return nil
	}
	if len(profile) == 0 {
		return "{}"
	}
	type entry struct {
		key   string
		count int
	}
	entries := make([]entry, 0, len(profile))
	for key, count := range profile {
		key = strings.TrimSpace(key)
		if key == "" || len(key) > 64 || count <= 0 {
			continue
		}
		entries = append(entries, entry{key: key, count: count})
	}
	if len(entries) == 0 {
		return "{}"
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].count != entries[j].count {
			return entries[i].count > entries[j].count
		}
		return entries[i].key < entries[j].key
	})
	if len(entries) > maxSnapshotProfileKeys {
		entries = entries[:maxSnapshotProfileKeys]
	}
	bounded := make(map[string]int, len(entries))
	for _, e := range entries {
		bounded[e.key] = e.count
	}
	data, err := json.Marshal(bounded)
	if err != nil {
		return "{}"
	}
	return string(data)
}

// decodeSnapshotProfile reads a stored profile object. NULL stays nil (the
// row predates profile capture); "{}" becomes a non-nil empty map.
func decodeSnapshotProfile(raw sql.NullString) (map[string]int, error) {
	if !raw.Valid {
		return nil, nil
	}
	trimmed := strings.TrimSpace(raw.String)
	if trimmed == "" {
		return nil, nil
	}
	var profile map[string]int
	if err := json.Unmarshal([]byte(trimmed), &profile); err != nil {
		return nil, fmt.Errorf("decoding snapshot profile: %w", err)
	}
	if profile == nil {
		profile = map[string]int{}
	}
	return profile, nil
}

// UpsertLibrarySnapshot writes one UTC day snapshot for one library. An
// explicit profile map (even empty) is stored as a JSON object, while a nil
// map stays NULL like an upgraded 0076 row with no recorded profile.
func (s *Store) UpsertLibrarySnapshot(ctx context.Context, snapshot storage.LibrarySnapshotDaily) error {
	if strings.TrimSpace(snapshot.SnapshotDate) == "" || strings.TrimSpace(string(snapshot.LibraryID)) == "" {
		return fmt.Errorf("sqlite: library snapshot requires a date and library id")
	}
	_, err := s.exec(ctx, `INSERT INTO library_snapshot_daily
		(snapshot_date, library_id, items, total_bytes, watched_items, resolution_profile, video_codec_profile)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(snapshot_date, library_id) DO UPDATE SET
			items = excluded.items, total_bytes = excluded.total_bytes, watched_items = excluded.watched_items,
			resolution_profile = excluded.resolution_profile, video_codec_profile = excluded.video_codec_profile`,
		snapshot.SnapshotDate, string(snapshot.LibraryID), snapshot.Items, snapshot.TotalBytes, snapshot.WatchedItems,
		snapshotProfileValue(snapshot.ResolutionProfile), snapshotProfileValue(snapshot.VideoCodecProfile))
	if err != nil {
		return fmt.Errorf("sqlite: upserting library snapshot %s/%s: %w", snapshot.SnapshotDate, snapshot.LibraryID, err)
	}
	return nil
}

// AnalyticsLibrarySnapshots returns snapshots in the inclusive date range with
// the library's current name resolved on read.
func (s *Store) AnalyticsLibrarySnapshots(ctx context.Context, fromDate, toDate string) ([]storage.LibrarySnapshotDaily, error) {
	rows, err := s.ex.QueryContext(ctx, `SELECT s.snapshot_date, s.library_id, COALESCE(l.name, ''),
		s.items, s.total_bytes, s.watched_items, s.resolution_profile, s.video_codec_profile
		FROM library_snapshot_daily s LEFT JOIN libraries l ON l.id = s.library_id
		WHERE s.snapshot_date >= ? AND s.snapshot_date <= ?
		ORDER BY s.snapshot_date ASC, l.name COLLATE NOCASE ASC, s.library_id ASC`, fromDate, toDate)
	if err != nil {
		return nil, fmt.Errorf("sqlite: reading library snapshots: %w", err)
	}
	defer rows.Close()
	out := []storage.LibrarySnapshotDaily{}
	for rows.Next() {
		var (
			row           storage.LibrarySnapshotDaily
			itemID        string
			resolutionRaw sql.NullString
			videoCodecRaw sql.NullString
		)
		if err := rows.Scan(&row.SnapshotDate, &itemID, &row.Name, &row.Items, &row.TotalBytes, &row.WatchedItems,
			&resolutionRaw, &videoCodecRaw); err != nil {
			return nil, fmt.Errorf("sqlite: scanning library snapshot: %w", err)
		}
		row.LibraryID = storage.LibraryID(itemID)
		row.ResolutionProfile, err = decodeSnapshotProfile(resolutionRaw)
		if err != nil {
			return nil, fmt.Errorf("sqlite: snapshot %s/%s resolution profile: %w", row.SnapshotDate, row.LibraryID, err)
		}
		row.VideoCodecProfile, err = decodeSnapshotProfile(videoCodecRaw)
		if err != nil {
			return nil, fmt.Errorf("sqlite: snapshot %s/%s video codec profile: %w", row.SnapshotDate, row.LibraryID, err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating library snapshots: %w", err)
	}
	return out, nil
}

// PruneLibrarySnapshots deletes snapshots dated before beforeDate.
func (s *Store) PruneLibrarySnapshots(ctx context.Context, beforeDate string) (int64, error) {
	res, err := s.exec(ctx, `DELETE FROM library_snapshot_daily WHERE snapshot_date < ?`, beforeDate)
	if err != nil {
		return 0, fmt.Errorf("sqlite: pruning library snapshots: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
