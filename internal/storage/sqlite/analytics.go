package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const analyticsLeafTypesSQL = `('Movie','Episode','Video','Audio','MusicVideo')`

var analyticsDefaultLeafTypes = []storage.ItemType{
	storage.ItemTypeMovie, storage.ItemTypeEpisode, storage.ItemTypeVideo,
	storage.ItemTypeAudio, storage.ItemTypeMusicVideo,
}

// analyticsConditions builds the shared WHERE conditions for an item alias.
// Empty MediaTypes uses the media leaf types when defaultLeaves is true; when
// defaultLeaves is false only the explicit types (if any) are applied.
func analyticsConditions(alias string, libraryID *storage.LibraryID, mediaTypes []storage.ItemType, defaultLeaves bool) ([]string, []any) {
	conds := []string{alias + ".extra_type = ''"}
	var args []any
	if libraryID != nil {
		conds = append(conds, alias+".library_id = ?")
		args = append(args, string(*libraryID))
	}
	types := mediaTypes
	if len(types) == 0 && defaultLeaves {
		types = analyticsDefaultLeafTypes
	}
	if len(types) > 0 {
		ph := make([]string, len(types))
		for i, t := range types {
			ph[i] = "?"
			args = append(args, string(t))
		}
		conds = append(conds, alias+".type IN ("+strings.Join(ph, ",")+")")
	}
	return conds, args
}

func analyticsWhere(conds []string) string {
	if len(conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(conds, " AND ")
}

// AnalyticsLibraries summarizes every library from the catalog without
// loading any rows into Go.
func (s *Store) AnalyticsLibraries(ctx context.Context) ([]storage.AnalyticsLibrarySummary, error) {
	query := `SELECT l.id, l.name, l.collection_type,
		COALESCE(SUM(CASE WHEN i.type IN ` + analyticsLeafTypesSQL + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Movie' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Series' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Episode' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Audio' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type IN ` + analyticsLeafTypesSQL + ` THEN i.size ELSE 0 END), 0),
		(SELECT COUNT(DISTINCT ps.item_id) FROM playstates ps
		 JOIN items pi ON pi.id = ps.item_id
		 WHERE ps.played = 1 AND pi.library_id = l.id AND pi.extra_type = '' AND pi.type IN ` + analyticsLeafTypesSQL + `)
		FROM libraries l
		LEFT JOIN items i ON i.library_id = l.id AND i.extra_type = ''
		GROUP BY l.id, l.name, l.collection_type
		ORDER BY l.name COLLATE NOCASE ASC, l.id ASC`
	rows, err := s.ex.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics libraries: %w", err)
	}
	defer rows.Close()
	out := []storage.AnalyticsLibrarySummary{}
	for rows.Next() {
		var (
			row  storage.AnalyticsLibrarySummary
			id   string
			kind string
		)
		if err := rows.Scan(&id, &row.Name, &kind, &row.Items, &row.Movies, &row.Series,
			&row.Episodes, &row.Audio, &row.TotalBytes, &row.WatchedItems); err != nil {
			return nil, fmt.Errorf("sqlite: scanning analytics library: %w", err)
		}
		row.LibraryID = storage.LibraryID(id)
		row.CollectionType = storage.CollectionType(kind)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating analytics libraries: %w", err)
	}
	return out, nil
}

// AnalyticsTotals counts the catalog items in scope. The outer query has no
// default type restriction so Series can be counted when MediaTypes is empty;
// watched items stay restricted to media leaves.
func (s *Store) AnalyticsTotals(ctx context.Context, filter storage.AnalyticsItemFilter) (storage.AnalyticsTotals, error) {
	conds, args := analyticsConditions("i", filter.LibraryID, filter.MediaTypes, false)
	query := `SELECT
		COALESCE(SUM(CASE WHEN i.type IN ` + analyticsLeafTypesSQL + ` THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Movie' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Series' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Episode' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type = 'Audio' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type IN ` + analyticsLeafTypesSQL + ` THEN i.size ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.type IN ` + analyticsLeafTypesSQL + ` THEN COALESCE(i.run_time_ticks, 0) ELSE 0 END), 0)
		FROM items i ` + analyticsWhere(conds)
	var total storage.AnalyticsTotals
	if err := s.ex.QueryRowContext(ctx, query, args...).Scan(&total.Items, &total.Movies, &total.Series,
		&total.Episodes, &total.Audio, &total.TotalBytes, &total.RuntimeTicks); err != nil {
		return total, fmt.Errorf("sqlite: analytics totals: %w", err)
	}
	wconds, wargs := analyticsConditions("pi", filter.LibraryID, filter.MediaTypes, true)
	wquery := `SELECT COUNT(DISTINCT ps.item_id) FROM playstates ps
		JOIN items pi ON pi.id = ps.item_id
		WHERE ps.played = 1 AND ` + strings.Join(wconds, " AND ")
	if err := s.ex.QueryRowContext(ctx, wquery, wargs...).Scan(&total.WatchedItems); err != nil {
		return total, fmt.Errorf("sqlite: analytics watched items: %w", err)
	}
	return total, nil
}

func (s *Store) analyticsExtreme(ctx context.Context, filter storage.AnalyticsItemFilter, condition, order string) (*storage.AnalyticsExtremeItem, error) {
	conds, args := analyticsConditions("i", filter.LibraryID, filter.MediaTypes, true)
	if condition != "" {
		conds = append(conds, condition)
	}
	query := `SELECT i.id, i.name, i.type, i.library_id, COALESCE(l.name, ''),
		i.size, COALESCE(i.run_time_ticks, 0), i.production_year, i.date_created
		FROM items i LEFT JOIN libraries l ON l.id = i.library_id
		` + analyticsWhere(conds) + ` ORDER BY ` + order + ` LIMIT 1`
	var (
		item    storage.AnalyticsExtremeItem
		id      string
		typ     string
		libID   string
		year    sql.NullInt64
		created time.Time
	)
	err := s.ex.QueryRowContext(ctx, query, args...).Scan(&id, &item.Name, &typ, &libID, &item.LibraryName,
		&item.Size, &item.RuntimeTicks, &year, &created)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics extreme: %w", err)
	}
	item.ID = storage.ItemID(id)
	item.Type = storage.ItemType(typ)
	item.LibraryID = storage.LibraryID(libID)
	item.DateCreated = created
	if year.Valid {
		v := int(year.Int64)
		item.ProductionYear = &v
	}
	return &item, nil
}

// AnalyticsExtremes runs the bounded extreme-item queries (six single-row
// lookups) with the shared scope filter.
func (s *Store) AnalyticsExtremes(ctx context.Context, filter storage.AnalyticsItemFilter) (storage.AnalyticsExtremes, error) {
	var out storage.AnalyticsExtremes
	var err error
	if out.Largest, err = s.analyticsExtreme(ctx, filter, "i.size > 0", "i.size DESC, i.id ASC"); err != nil {
		return out, err
	}
	if out.Smallest, err = s.analyticsExtreme(ctx, filter, "i.size > 0", "i.size ASC, i.id ASC"); err != nil {
		return out, err
	}
	if out.Longest, err = s.analyticsExtreme(ctx, filter, "COALESCE(i.run_time_ticks, 0) > 0", "i.run_time_ticks DESC, i.id ASC"); err != nil {
		return out, err
	}
	if out.Shortest, err = s.analyticsExtreme(ctx, filter, "COALESCE(i.run_time_ticks, 0) > 0", "i.run_time_ticks ASC, i.id ASC"); err != nil {
		return out, err
	}
	if out.Newest, err = s.analyticsExtreme(ctx, filter, "", "i.date_created DESC, i.id DESC"); err != nil {
		return out, err
	}
	if out.Oldest, err = s.analyticsExtreme(ctx, filter, "", "i.date_created ASC, i.id ASC"); err != nil {
		return out, err
	}
	return out, nil
}

// AnalyticsDistribution implements one content distribution dimension.
func (s *Store) AnalyticsDistribution(ctx context.Context, filter storage.AnalyticsItemFilter, dimension string, limit int) ([]storage.AnalyticsDistribution, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("sqlite: AnalyticsDistribution: limit must be > 0, got %d", limit)
	}
	conds, args := analyticsConditions("i", filter.LibraryID, filter.MediaTypes, true)
	where := analyticsWhere(conds)

	var query string
	switch dimension {
	case "resolution":
		query = `SELECT COALESCE((SELECT CAST(json_extract(v.value, '$.Width') AS TEXT) || 'x' || CAST(json_extract(v.value, '$.Height') AS TEXT)
			FROM json_each(i.media_streams) v
			WHERE json_extract(v.value, '$.Type') = 'Video'
			  AND CAST(json_extract(v.value, '$.Width') AS INTEGER) > 0
			  AND CAST(json_extract(v.value, '$.Height') AS INTEGER) > 0 LIMIT 1), 'unknown') AS value,
			COUNT(*), COALESCE(SUM(i.size), 0)
			FROM items i ` + where + ` GROUP BY value ORDER BY COUNT(*) DESC, SUM(i.size) DESC, value ASC LIMIT ?`
	case "video_codec", "audio_codec":
		streamType := "Video"
		if dimension == "audio_codec" {
			streamType = "Audio"
		}
		query = `SELECT COALESCE((SELECT LOWER(json_extract(v.value, '$.Codec'))
			FROM json_each(i.media_streams) v
			WHERE json_extract(v.value, '$.Type') = '` + streamType + `'
			  AND TRIM(COALESCE(json_extract(v.value, '$.Codec'), '')) <> '' LIMIT 1), 'unknown') AS value,
			COUNT(*), COALESCE(SUM(i.size), 0)
			FROM items i ` + where + ` GROUP BY value ORDER BY COUNT(*) DESC, SUM(i.size) DESC, value ASC LIMIT ?`
	case "container":
		query = `SELECT COALESCE(NULLIF(LOWER(TRIM(i.container)), ''), 'unknown') AS value,
			COUNT(*), COALESCE(SUM(i.size), 0)
			FROM items i ` + where + ` GROUP BY value ORDER BY COUNT(*) DESC, SUM(i.size) DESC, value ASC LIMIT ?`
	case "rating":
		query = `SELECT COALESCE(NULLIF(TRIM(i.official_rating), ''), 'Unrated') AS value,
			COUNT(*), COALESCE(SUM(i.size), 0)
			FROM items i ` + where + ` GROUP BY value ORDER BY COUNT(*) DESC, SUM(i.size) DESC, value ASC LIMIT ?`
	case "decade":
		query = `SELECT CASE WHEN i.production_year IS NULL OR i.production_year <= 0 THEN 'unknown'
			ELSE CAST((i.production_year / 10) * 10 AS TEXT) || 's' END AS value,
			COUNT(*), COALESCE(SUM(i.size), 0)
			FROM items i ` + where + ` GROUP BY value ORDER BY COUNT(*) DESC, SUM(i.size) DESC, value ASC LIMIT ?`
	case "genre", "studio":
		col := "genres"
		if dimension == "studio" {
			col = "studios"
		}
		// Group per distinct item first so an item carrying the same tag twice
		// counts once; bytes per bucket may sum across buckets as expected for
		// a multi-valued dimension.
		query = `SELECT value, COUNT(*), COALESCE(SUM(size), 0) FROM (
			SELECT LOWER(TRIM(je.value)) AS value, i.id, MAX(i.size) AS size
			FROM items i, json_each(i.` + col + `) je ` + where + ` AND TRIM(COALESCE(je.value, '')) <> ''
			GROUP BY LOWER(TRIM(je.value)), i.id
		) GROUP BY value ORDER BY COUNT(*) DESC, SUM(size) DESC, value ASC LIMIT ?`
	case "actor", "director", "writer":
		role := "Actor"
		if dimension == "director" {
			role = "Director"
		} else if dimension == "writer" {
			role = "Writer"
		}
		query = `SELECT value, COUNT(*), COALESCE(SUM(size), 0) FROM (
			SELECT LOWER(TRIM(json_extract(je.value, '$.Name'))) AS value, i.id, MAX(i.size) AS size
			FROM items i, json_each(i.people) je ` + where + `
			  AND json_extract(je.value, '$.Type') = '` + role + `'
			  AND TRIM(COALESCE(json_extract(je.value, '$.Name'), '')) <> ''
			GROUP BY LOWER(TRIM(json_extract(je.value, '$.Name'))), i.id
		) GROUP BY value ORDER BY COUNT(*) DESC, SUM(size) DESC, value ASC LIMIT ?`
	default:
		return nil, fmt.Errorf("sqlite: AnalyticsDistribution: unknown dimension %q", dimension)
	}
	rows, err := s.ex.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics distribution %s: %w", dimension, err)
	}
	defer rows.Close()
	out := []storage.AnalyticsDistribution{}
	for rows.Next() {
		var d storage.AnalyticsDistribution
		if err := rows.Scan(&d.Value, &d.Items, &d.Bytes); err != nil {
			return nil, fmt.Errorf("sqlite: scanning analytics distribution %s: %w", dimension, err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating analytics distribution %s: %w", dimension, err)
	}
	return out, nil
}

// AnalyticsAdditions counts media items added per month from from onward.
func (s *Store) AnalyticsAdditions(ctx context.Context, filter storage.AnalyticsItemFilter, from time.Time) ([]storage.AnalyticsDateCount, error) {
	conds, args := analyticsConditions("i", filter.LibraryID, filter.MediaTypes, true)
	conds = append(conds, "i.date_created >= ?")
	args = append(args, from)
	query := `SELECT substr(CAST(i.date_created AS TEXT), 1, 7) AS period, COUNT(*)
		FROM items i ` + analyticsWhere(conds) + ` GROUP BY period ORDER BY period ASC`
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics additions: %w", err)
	}
	defer rows.Close()
	out := []storage.AnalyticsDateCount{}
	for rows.Next() {
		var (
			period sql.NullString
			count  int
		)
		if err := rows.Scan(&period, &count); err != nil {
			return nil, fmt.Errorf("sqlite: scanning analytics additions: %w", err)
		}
		if !period.Valid || period.String == "" {
			continue
		}
		out = append(out, storage.AnalyticsDateCount{Period: period.String, Count: count})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating analytics additions: %w", err)
	}
	return out, nil
}

// AnalyticsStale pages media items that no user has played or whose latest
// played date is before Before.
func (s *Store) AnalyticsStale(ctx context.Context, filter storage.AnalyticsStaleFilter) (storage.AnalyticsStalePage, error) {
	if filter.Limit <= 0 {
		return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: AnalyticsStale: Limit must be > 0, got %d", filter.Limit)
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	conds, args := analyticsConditions("i", filter.LibraryID, filter.MediaTypes, true)
	staleCond := `NOT EXISTS (SELECT 1 FROM playstates ps
		WHERE ps.item_id = i.id AND ps.played = 1 AND ps.last_played_date >= ?)`
	conds = append(conds, staleCond)
	args = append(args, filter.Before)
	where := analyticsWhere(conds)

	var total int
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM items i `+where, args...).Scan(&total); err != nil {
		return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: counting analytics stale: %w", err)
	}
	query := `SELECT i.id, i.name, i.type, i.library_id, COALESCE(l.name, ''), i.size,
		(SELECT MAX(ps.last_played_date) FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1)
		FROM items i LEFT JOIN libraries l ON l.id = i.library_id ` + where + `
		ORDER BY CASE WHEN (SELECT MAX(ps.last_played_date) FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1) IS NULL THEN 0 ELSE 1 END ASC,
			(SELECT MAX(ps.last_played_date) FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1) ASC,
			i.size DESC, i.name COLLATE NOCASE ASC, i.id ASC
		LIMIT ? OFFSET ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, filter.Limit, filter.Offset)...)
	if err != nil {
		return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: analytics stale: %w", err)
	}
	defer rows.Close()
	out := storage.AnalyticsStalePage{Total: total, Items: []storage.AnalyticsStaleItem{}}
	for rows.Next() {
		var (
			item          storage.AnalyticsStaleItem
			id, typ       string
			libID         string
			lastPlayedRaw sql.NullString
		)
		if err := rows.Scan(&id, &item.Name, &typ, &libID, &item.LibraryName, &item.Size, &lastPlayedRaw); err != nil {
			return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: scanning analytics stale: %w", err)
		}
		item.ID = storage.ItemID(id)
		item.Type = storage.ItemType(typ)
		item.LibraryID = storage.LibraryID(libID)
		if lastPlayedRaw.Valid && lastPlayedRaw.String != "" {
			t, err := parseAggregateTime(lastPlayedRaw.String)
			if err != nil {
				return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: parsing stale last played %q: %w", lastPlayedRaw.String, err)
			}
			item.LastPlayed = &t
		}
		item.NeverPlayed = item.LastPlayed == nil
		out.Items = append(out.Items, item)
	}
	if err := rows.Err(); err != nil {
		return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: iterating analytics stale: %w", err)
	}
	return out, nil
}

// AnalyticsActivity counts playback starts and distinct active users in
// [from,to), with hourly or daily UTC buckets.
func (s *Store) AnalyticsActivity(ctx context.Context, from, to time.Time, bucket string, libraryID *storage.LibraryID) (storage.AnalyticsActivity, error) {
	var format string
	switch bucket {
	case "hour":
		format = `substr(CAST(a.date AS TEXT), 1, 10) || 'T' || substr(CAST(a.date AS TEXT), 12, 2) || ':00Z'`
	case "day":
		format = `substr(CAST(a.date AS TEXT), 1, 10)`
	default:
		return storage.AnalyticsActivity{}, fmt.Errorf("sqlite: AnalyticsActivity: unknown bucket %q", bucket)
	}
	conds := []string{`a.type IN ('VideoPlayback','AudioPlayback','Playback')`, `a.date >= ?`, `a.date < ?`}
	args := []any{from, to}
	if libraryID != nil {
		conds = append(conds, `a.item_id IN (SELECT id FROM items WHERE library_id = ?)`)
		args = append(args, string(*libraryID))
	}
	where := "WHERE " + strings.Join(conds, " AND ")
	out := storage.AnalyticsActivity{Buckets: []storage.AnalyticsActivityBucket{}}
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(DISTINCT a.user_id) FROM activity_log a `+where, args...).
		Scan(&out.Plays, &out.ActiveUsers); err != nil {
		return out, fmt.Errorf("sqlite: analytics activity totals: %w", err)
	}
	query := `SELECT ` + format + ` AS period, COUNT(*), COUNT(DISTINCT a.user_id)
		FROM activity_log a ` + where + ` GROUP BY period ORDER BY period ASC`
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return out, fmt.Errorf("sqlite: analytics activity buckets: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			period sql.NullString
			b      storage.AnalyticsActivityBucket
		)
		if err := rows.Scan(&period, &b.Plays, &b.ActiveUsers); err != nil {
			return out, fmt.Errorf("sqlite: scanning analytics activity bucket: %w", err)
		}
		if period.Valid && period.String != "" {
			b.Period = period.String
			out.Buckets = append(out.Buckets, b)
		}
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("sqlite: iterating analytics activity buckets: %w", err)
	}
	return out, nil
}
