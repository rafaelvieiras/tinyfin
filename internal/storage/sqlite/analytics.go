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

// analyticsOwnPrimaryImageTagSQL selects the catalog item's own Primary image
// tag, normalizing an empty stored tag to "1" the same way the compatibility
// image DTO does. The subquery is a single indexed (item_id, kind) lookup and
// returns NULL when the item has no Primary ref, so COALESCE leaves it empty.
func analyticsOwnPrimaryImageTagSQL(alias string) string {
	return `COALESCE((SELECT CASE WHEN ir.tag = '' THEN '1' ELSE ir.tag END
		FROM image_refs ir WHERE ir.item_id = ` + alias + `.id AND ir.kind = 'Primary'
		ORDER BY ir.idx ASC LIMIT 1), '')`
}

// analyticsPrimaryImageTagSQL resolves the Primary image tag for a media item
// using the same inheritance rules as the compatibility DTO: own Primary image
// first, then Episode/Season -> Series and Audio -> MusicAlbum parent. It
// never reads image paths.
func analyticsPrimaryImageTagSQL(alias string) string {
	return `COALESCE(
		(SELECT CASE WHEN ir.tag = '' THEN '1' ELSE ir.tag END
			FROM image_refs ir WHERE ir.item_id = ` + alias + `.id AND ir.kind = 'Primary'
			ORDER BY ir.idx ASC LIMIT 1),
		(SELECT CASE WHEN ir.tag = '' THEN '1' ELSE ir.tag END
			FROM image_refs ir
			WHERE ` + alias + `.type IN ('Episode','Season')
			  AND ` + alias + `.series_id IS NOT NULL AND ` + alias + `.series_id <> ''
			  AND ir.item_id = ` + alias + `.series_id AND ir.kind = 'Primary'
			ORDER BY ir.idx ASC LIMIT 1),
		(SELECT CASE WHEN ir.tag = '' THEN '1' ELSE ir.tag END
			FROM image_refs ir
			WHERE ` + alias + `.type = 'Audio'
			  AND ` + alias + `.parent_id IS NOT NULL AND ` + alias + `.parent_id <> ''
			  AND ir.item_id = ` + alias + `.parent_id AND ir.kind = 'Primary'
			  AND EXISTS (SELECT 1 FROM items p WHERE p.id = ` + alias + `.parent_id AND p.type = 'MusicAlbum')
			ORDER BY ir.idx ASC LIMIT 1),
		'')`
}

// analyticsPrimaryImageOwnerSQL names the inherited image owner for
// analyticsPrimaryImageTagSQL: empty when the item's own Primary ref was used
// (or no image exists), otherwise the Series or MusicAlbum parent id.
func analyticsPrimaryImageOwnerSQL(alias string) string {
	return `CASE
		WHEN EXISTS (SELECT 1 FROM image_refs ir WHERE ir.item_id = ` + alias + `.id AND ir.kind = 'Primary') THEN ''
		WHEN ` + alias + `.type IN ('Episode','Season')
		  AND ` + alias + `.series_id IS NOT NULL AND ` + alias + `.series_id <> ''
		  AND EXISTS (SELECT 1 FROM image_refs ir WHERE ir.item_id = ` + alias + `.series_id AND ir.kind = 'Primary')
		  THEN ` + alias + `.series_id
		WHEN ` + alias + `.type = 'Audio'
		  AND ` + alias + `.parent_id IS NOT NULL AND ` + alias + `.parent_id <> ''
		  AND EXISTS (SELECT 1 FROM items p WHERE p.id = ` + alias + `.parent_id AND p.type = 'MusicAlbum')
		  AND EXISTS (SELECT 1 FROM image_refs ir WHERE ir.item_id = ` + alias + `.parent_id AND ir.kind = 'Primary')
		  THEN ` + alias + `.parent_id
		ELSE '' END`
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
		i.size, COALESCE(i.run_time_ticks, 0), i.production_year, i.date_created,
		` + analyticsPrimaryImageTagSQL("i") + `, ` + analyticsPrimaryImageOwnerSQL("i") + `
		FROM items i LEFT JOIN libraries l ON l.id = i.library_id
		` + analyticsWhere(conds) + ` ORDER BY ` + order + ` LIMIT 1`
	var (
		item       storage.AnalyticsExtremeItem
		id         string
		typ        string
		libID      string
		year       sql.NullInt64
		created    time.Time
		imageTag   string
		imageOwner string
	)
	err := s.ex.QueryRowContext(ctx, query, args...).Scan(&id, &item.Name, &typ, &libID, &item.LibraryName,
		&item.Size, &item.RuntimeTicks, &year, &created, &imageTag, &imageOwner)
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
	item.PrimaryImageTag = imageTag
	if imageOwner != "" {
		item.ImageItemID = storage.ItemID(imageOwner)
	}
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
		(SELECT MAX(ps.last_played_date) FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1),
		` + analyticsPrimaryImageTagSQL("i") + `, ` + analyticsPrimaryImageOwnerSQL("i") + `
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
			imageTag      string
			imageOwner    string
		)
		if err := rows.Scan(&id, &item.Name, &typ, &libID, &item.LibraryName, &item.Size, &lastPlayedRaw,
			&imageTag, &imageOwner); err != nil {
			return storage.AnalyticsStalePage{}, fmt.Errorf("sqlite: scanning analytics stale: %w", err)
		}
		item.ID = storage.ItemID(id)
		item.Type = storage.ItemType(typ)
		item.LibraryID = storage.LibraryID(libID)
		item.PrimaryImageTag = imageTag
		if imageOwner != "" {
			item.ImageItemID = storage.ItemID(imageOwner)
		}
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

// AnalyticsMovieBlocks implements the bounded movie treemap query. It uses
// the first valid video stream's resolution and codec and marks a movie
// watched when any user's playstate says played.
func (s *Store) AnalyticsMovieBlocks(ctx context.Context, libraryID *storage.LibraryID, limit int) (storage.AnalyticsMovieBlocks, error) {
	if limit <= 0 {
		return storage.AnalyticsMovieBlocks{}, fmt.Errorf("sqlite: AnalyticsMovieBlocks: limit must be > 0, got %d", limit)
	}
	out := storage.AnalyticsMovieBlocks{Items: []storage.AnalyticsMovieBlock{}}
	conds := []string{"i.type = 'Movie'", "i.extra_type = ''"}
	args := []any{}
	if libraryID != nil {
		conds = append(conds, "i.library_id = ?")
		args = append(args, string(*libraryID))
	}
	where := "WHERE " + strings.Join(conds, " AND ")
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(i.size), 0) FROM items i `+where, args...).
		Scan(&out.Total, &out.TotalBytes); err != nil {
		return storage.AnalyticsMovieBlocks{}, fmt.Errorf("sqlite: analytics movie block totals: %w", err)
	}
	query := `SELECT i.id, i.name, i.library_id, COALESCE(l.name, ''), i.size,
		COALESCE((SELECT CAST(json_extract(v.value, '$.Width') AS TEXT) || 'x' || CAST(json_extract(v.value, '$.Height') AS TEXT)
			FROM json_each(i.media_streams) v
			WHERE json_extract(v.value, '$.Type') = 'Video'
			  AND CAST(json_extract(v.value, '$.Width') AS INTEGER) > 0
			  AND CAST(json_extract(v.value, '$.Height') AS INTEGER) > 0 LIMIT 1), 'unknown'),
		COALESCE((SELECT LOWER(json_extract(v.value, '$.Codec'))
			FROM json_each(i.media_streams) v
			WHERE json_extract(v.value, '$.Type') = 'Video'
			  AND TRIM(COALESCE(json_extract(v.value, '$.Codec'), '')) <> '' LIMIT 1), 'unknown'),
		CASE WHEN EXISTS (SELECT 1 FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1) THEN 1 ELSE 0 END,
		` + analyticsOwnPrimaryImageTagSQL("i") + `
		FROM items i LEFT JOIN libraries l ON l.id = i.library_id
		` + where + ` AND i.size > 0
		ORDER BY i.size DESC, i.id ASC LIMIT ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return storage.AnalyticsMovieBlocks{}, fmt.Errorf("sqlite: analytics movie blocks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			block     storage.AnalyticsMovieBlock
			id, libID string
			watched   int
		)
		if err := rows.Scan(&id, &block.Name, &libID, &block.LibraryName, &block.SizeBytes,
			&block.Resolution, &block.VideoCodec, &watched, &block.PrimaryImageTag); err != nil {
			return storage.AnalyticsMovieBlocks{}, fmt.Errorf("sqlite: scanning analytics movie block: %w", err)
		}
		block.ID = storage.ItemID(id)
		block.LibraryID = storage.LibraryID(libID)
		block.Watched = watched != 0
		out.Items = append(out.Items, block)
	}
	if err := rows.Err(); err != nil {
		return storage.AnalyticsMovieBlocks{}, fmt.Errorf("sqlite: iterating analytics movie blocks: %w", err)
	}
	return out, nil
}

// AnalyticsSeriesBlocks implements the bounded series treemap. Series size is
// the sum of their Episode rows' bytes, episode_count counts those rows and
// season_count counts distinct non-empty season_id values; a series is
// watched when the series row or any of its episodes has a played playstate.
func (s *Store) AnalyticsSeriesBlocks(ctx context.Context, libraryID *storage.LibraryID, limit int) (storage.AnalyticsSeriesBlocks, error) {
	if limit <= 0 {
		return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: AnalyticsSeriesBlocks: limit must be > 0, got %d", limit)
	}
	out := storage.AnalyticsSeriesBlocks{Items: []storage.AnalyticsSeriesBlock{}}
	seriesConds := []string{"s.type = 'Series'", "s.extra_type = ''"}
	seriesArgs := []any{}
	if libraryID != nil {
		seriesConds = append(seriesConds, "s.library_id = ?")
		seriesArgs = append(seriesArgs, string(*libraryID))
	}
	seriesWhere := "WHERE " + strings.Join(seriesConds, " AND ")
	if err := s.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM items s `+seriesWhere, seriesArgs...).Scan(&out.Total); err != nil {
		return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: analytics series totals: %w", err)
	}
	bytesQuery := `SELECT COALESCE(SUM(ep.size), 0) FROM items ep
		JOIN items s ON s.id = ep.series_id
		` + seriesWhere + ` AND ep.type = 'Episode' AND ep.extra_type = ''`
	if err := s.ex.QueryRowContext(ctx, bytesQuery, seriesArgs...).Scan(&out.TotalBytes); err != nil {
		return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: analytics series total bytes: %w", err)
	}
	query := `SELECT s.id, s.name, s.library_id, COALESCE(l.name, ''), s.community_rating,
		COALESCE(e.bytes, 0), COALESCE(e.episodes, 0), COALESCE(e.seasons, 0),
		CASE WHEN COALESCE(e.watched, 0) = 1 OR EXISTS (SELECT 1 FROM playstates ps WHERE ps.item_id = s.id AND ps.played = 1) THEN 1 ELSE 0 END,
		` + analyticsOwnPrimaryImageTagSQL("s") + `
		FROM items s
		LEFT JOIN libraries l ON l.id = s.library_id
		LEFT JOIN (
			SELECT ep.series_id AS series_id,
				SUM(ep.size) AS bytes,
				COUNT(*) AS episodes,
				COUNT(DISTINCT CASE WHEN ep.season_id IS NOT NULL AND ep.season_id <> '' THEN ep.season_id END) AS seasons,
				MAX(CASE WHEN EXISTS (SELECT 1 FROM playstates ps WHERE ps.item_id = ep.id AND ps.played = 1) THEN 1 ELSE 0 END) AS watched
			FROM items ep
			WHERE ep.type = 'Episode' AND ep.extra_type = '' AND ep.series_id IS NOT NULL AND ep.series_id <> ''
			GROUP BY ep.series_id
		) e ON e.series_id = s.id
		` + seriesWhere + ` AND COALESCE(e.episodes, 0) > 0
		ORDER BY COALESCE(e.bytes, 0) DESC, COALESCE(e.episodes, 0) DESC, s.name COLLATE NOCASE ASC, s.id ASC
		LIMIT ?`
	rows, err := s.ex.QueryContext(ctx, query, append(seriesArgs, limit)...)
	if err != nil {
		return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: analytics series blocks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			block     storage.AnalyticsSeriesBlock
			id, libID string
			rating    sql.NullFloat64
			watched   int
		)
		if err := rows.Scan(&id, &block.Name, &libID, &block.LibraryName, &rating,
			&block.SizeBytes, &block.EpisodeCount, &block.SeasonCount, &watched, &block.PrimaryImageTag); err != nil {
			return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: scanning analytics series block: %w", err)
		}
		block.ID = storage.ItemID(id)
		block.LibraryID = storage.LibraryID(libID)
		if rating.Valid {
			v := rating.Float64
			block.CommunityRating = &v
		}
		block.Watched = watched != 0
		out.Items = append(out.Items, block)
	}
	if err := rows.Err(); err != nil {
		return storage.AnalyticsSeriesBlocks{}, fmt.Errorf("sqlite: iterating analytics series blocks: %w", err)
	}
	return out, nil
}

// AnalyticsRatingScatter returns bounded rated movie points ordered by
// rating descending, then size descending, then id ascending.
func (s *Store) AnalyticsRatingScatter(ctx context.Context, libraryID *storage.LibraryID, limit int) (storage.AnalyticsRatingScatter, error) {
	if limit <= 0 {
		return storage.AnalyticsRatingScatter{}, fmt.Errorf("sqlite: AnalyticsRatingScatter: limit must be > 0, got %d", limit)
	}
	out := storage.AnalyticsRatingScatter{Items: []storage.AnalyticsRatingPoint{}}
	conds := []string{"i.type = 'Movie'", "i.extra_type = ''"}
	args := []any{}
	if libraryID != nil {
		conds = append(conds, "i.library_id = ?")
		args = append(args, string(*libraryID))
	}
	where := "WHERE " + strings.Join(conds, " AND ")
	if err := s.ex.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(CASE WHEN i.community_rating IS NOT NULL AND i.community_rating > 0 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN i.community_rating IS NULL OR i.community_rating <= 0 THEN 1 ELSE 0 END), 0)
		FROM items i `+where, args...).Scan(&out.Total, &out.Unrated); err != nil {
		return storage.AnalyticsRatingScatter{}, fmt.Errorf("sqlite: analytics rating totals: %w", err)
	}
	query := `SELECT i.id, i.name, i.community_rating, i.production_year, COALESCE(i.run_time_ticks, 0), i.size,
		` + analyticsOwnPrimaryImageTagSQL("i") + `
		FROM items i ` + where + ` AND i.community_rating IS NOT NULL AND i.community_rating > 0
		ORDER BY i.community_rating DESC, i.size DESC, i.id ASC LIMIT ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return storage.AnalyticsRatingScatter{}, fmt.Errorf("sqlite: analytics rating scatter: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			point storage.AnalyticsRatingPoint
			id    string
			year  sql.NullInt64
		)
		if err := rows.Scan(&id, &point.Name, &point.CommunityRating, &year, &point.RuntimeTicks, &point.SizeBytes,
			&point.PrimaryImageTag); err != nil {
			return storage.AnalyticsRatingScatter{}, fmt.Errorf("sqlite: scanning analytics rating point: %w", err)
		}
		point.ID = storage.ItemID(id)
		if year.Valid {
			v := int(year.Int64)
			point.ProductionYear = &v
		}
		out.Items = append(out.Items, point)
	}
	if err := rows.Err(); err != nil {
		return storage.AnalyticsRatingScatter{}, fmt.Errorf("sqlite: iterating analytics rating scatter: %w", err)
	}
	return out, nil
}

// analyticsProfileCounts runs one bounded per-library distribution query: the
// SQL window function keeps at most limit distinct values per library.
func (s *Store) analyticsProfileCounts(ctx context.Context, expr string, limit int) (map[storage.LibraryID]map[string]int, error) {
	query := `SELECT library_id, value, items FROM (
		SELECT library_id, value, items,
			ROW_NUMBER() OVER (PARTITION BY library_id ORDER BY items DESC, value ASC) AS rn
		FROM (
			SELECT i.library_id AS library_id, ` + expr + ` AS value, COUNT(*) AS items
			FROM items i
			WHERE i.extra_type = '' AND i.type IN ('Movie','Episode','Video','MusicVideo')
			GROUP BY i.library_id, value
		)
	) WHERE rn <= ?
	ORDER BY library_id ASC, items DESC, value ASC`
	rows, err := s.ex.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics library profile: %w", err)
	}
	defer rows.Close()
	out := map[storage.LibraryID]map[string]int{}
	for rows.Next() {
		var (
			libraryID, value string
			items            int
		)
		if err := rows.Scan(&libraryID, &value, &items); err != nil {
			return nil, fmt.Errorf("sqlite: scanning analytics library profile: %w", err)
		}
		id := storage.LibraryID(libraryID)
		if out[id] == nil {
			out[id] = map[string]int{}
		}
		out[id][value] = items
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating analytics library profile: %w", err)
	}
	return out, nil
}

// AnalyticsAudioItems returns the largest Audio items in scope ordered by
// size descending, then name and id. A song without its own Primary image
// inherits its MusicAlbum parent's tag; non-album parents are ignored.
func (s *Store) AnalyticsAudioItems(ctx context.Context, libraryID *storage.LibraryID, limit int) ([]storage.AnalyticsAudioItem, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("sqlite: AnalyticsAudioItems: limit must be > 0, got %d", limit)
	}
	conds := []string{"i.type = 'Audio'", "i.extra_type = ''"}
	args := []any{}
	if libraryID != nil {
		conds = append(conds, "i.library_id = ?")
		args = append(args, string(*libraryID))
	}
	query := `SELECT i.id, i.name, i.album, i.album_artist, i.size, COALESCE(i.run_time_ticks, 0),
		CASE WHEN EXISTS (SELECT 1 FROM playstates ps WHERE ps.item_id = i.id AND ps.played = 1) THEN 1 ELSE 0 END,
		` + analyticsPrimaryImageTagSQL("i") + `, ` + analyticsPrimaryImageOwnerSQL("i") + `
		FROM items i ` + analyticsWhere(conds) + `
		ORDER BY i.size DESC, i.name COLLATE NOCASE ASC, i.id ASC LIMIT ?`
	rows, err := s.ex.QueryContext(ctx, query, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: analytics audio items: %w", err)
	}
	defer rows.Close()
	out := []storage.AnalyticsAudioItem{}
	for rows.Next() {
		var (
			item       storage.AnalyticsAudioItem
			id         string
			watched    int
			imageTag   string
			imageOwner string
		)
		if err := rows.Scan(&id, &item.Name, &item.Album, &item.AlbumArtist, &item.SizeBytes, &item.RuntimeTicks,
			&watched, &imageTag, &imageOwner); err != nil {
			return nil, fmt.Errorf("sqlite: scanning analytics audio item: %w", err)
		}
		item.ID = storage.ItemID(id)
		item.Watched = watched != 0
		item.PrimaryImageTag = imageTag
		if imageOwner != "" {
			item.ImageItemID = storage.ItemID(imageOwner)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating analytics audio items: %w", err)
	}
	return out, nil
}

// AnalyticsLibraryProfiles returns bounded resolution and video_codec counts
// for every library that has video-bearing media rows.
func (s *Store) AnalyticsLibraryProfiles(ctx context.Context, limit int) (map[storage.LibraryID]storage.AnalyticsLibraryProfile, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("sqlite: AnalyticsLibraryProfiles: limit must be > 0, got %d", limit)
	}
	resolutionExpr := `COALESCE((SELECT CAST(json_extract(v.value, '$.Width') AS TEXT) || 'x' || CAST(json_extract(v.value, '$.Height') AS TEXT)
		FROM json_each(i.media_streams) v
		WHERE json_extract(v.value, '$.Type') = 'Video'
		  AND CAST(json_extract(v.value, '$.Width') AS INTEGER) > 0
		  AND CAST(json_extract(v.value, '$.Height') AS INTEGER) > 0 LIMIT 1), 'unknown')`
	codecExpr := `COALESCE((SELECT LOWER(json_extract(v.value, '$.Codec'))
		FROM json_each(i.media_streams) v
		WHERE json_extract(v.value, '$.Type') = 'Video'
		  AND TRIM(COALESCE(json_extract(v.value, '$.Codec'), '')) <> '' LIMIT 1), 'unknown')`
	resolution, err := s.analyticsProfileCounts(ctx, resolutionExpr, limit)
	if err != nil {
		return nil, err
	}
	codecs, err := s.analyticsProfileCounts(ctx, codecExpr, limit)
	if err != nil {
		return nil, err
	}
	out := map[storage.LibraryID]storage.AnalyticsLibraryProfile{}
	for libID, counts := range resolution {
		profile := out[libID]
		profile.Resolution = counts
		out[libID] = profile
	}
	for libID, counts := range codecs {
		profile := out[libID]
		profile.VideoCodec = counts
		out[libID] = profile
	}
	return out, nil
}
