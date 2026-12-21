package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

const itemColumns = `items.id, items.type, items.library_id, items.parent_id, items.name, items.original_title, items.sort_name, items.overview,
	items.taglines, items.genres, items.tags, items.studios,
	items.production_year, items.premiere_date, items.end_date, items.official_rating, items.community_rating, items.critic_rating, items.run_time_ticks,
	items.index_number, items.parent_index_number, items.index_number_end,
	items.airs_before_season_number, items.airs_before_episode_number, items.airs_after_season_number,
	items.series_id, items.season_id,
	items.album, items.album_artist, items.artists,
	items.provider_ids,
	items.path, items.container, items.size,
	items.collection_type,
	items.media_streams,
	items.chapters,
	items.people,
	items.set_name,
	items.date_created, items.extra_type, items.owner_id,
	items.video_type, items.iso_type, items.remote_url, items.bit_rate,
	items.format, items.ts_timestamp`

// rowScanner is satisfied by both *sql.Row and *sql.Rows, so scanItem works
// for both GetItem (a single row) and QueryItems (a cursor).
type rowScanner interface {
	Scan(dest ...any) error
}

func scanItem(rs rowScanner) (storage.Item, error) {
	var (
		id, typ, libraryID                      string
		parentID                                sql.NullString
		name, originalTitle, sortName, overview string
		taglinesJSON, genresJSON, tagsJSON      string
		studiosJSON                             string
		productionYear                          sql.NullInt64
		premiereDate, endDate                   sql.NullTime
		officialRating                          string
		communityRating, criticRating           sql.NullFloat64
		runTimeTicks                            sql.NullInt64
		indexNumber, parentIndexNumber          sql.NullInt64
		indexNumberEnd                          sql.NullInt64
		airsBeforeSeason, airsBeforeEpisode     sql.NullInt64
		airsAfterSeason                         sql.NullInt64
		seriesID, seasonID                      sql.NullString
		album, albumArtist                      string
		artistsJSON                             string
		providerIDsJSON                         string
		path, container                         string
		size                                    int64
		collectionType                          string
		mediaStreamsJSON                        string
		chaptersJSON                            string
		peopleJSON                              string
		setName                                 string
		dateCreated                             time.Time
		extraType                               string
		ownerID                                 sql.NullString
		videoType, isoType, remoteURL           string
		bitRate                                 sql.NullInt64
		format, tsTimestamp                     string
	)

	if err := rs.Scan(
		&id, &typ, &libraryID, &parentID, &name, &originalTitle, &sortName, &overview,
		&taglinesJSON, &genresJSON, &tagsJSON, &studiosJSON,
		&productionYear, &premiereDate, &endDate, &officialRating, &communityRating, &criticRating, &runTimeTicks,
		&indexNumber, &parentIndexNumber, &indexNumberEnd,
		&airsBeforeSeason, &airsBeforeEpisode, &airsAfterSeason,
		&seriesID, &seasonID,
		&album, &albumArtist, &artistsJSON,
		&providerIDsJSON,
		&path, &container, &size,
		&collectionType,
		&mediaStreamsJSON,
		&chaptersJSON,
		&peopleJSON,
		&setName,
		&dateCreated,
		&extraType, &ownerID,
		&videoType, &isoType, &remoteURL, &bitRate,
		&format, &tsTimestamp,
	); err != nil {
		return storage.Item{}, err
	}

	item := storage.Item{
		ID:             storage.ItemID(id),
		Type:           storage.ItemType(typ),
		LibraryID:      storage.LibraryID(libraryID),
		Name:           name,
		OriginalTitle:  originalTitle,
		SortName:       sortName,
		Overview:       overview,
		OfficialRating: officialRating,
		Album:          album,
		AlbumArtist:    albumArtist,
		Path:           path,
		Container:      container,
		Size:           size,
		CollectionType: storage.CollectionType(collectionType),
		SetName:        setName,
		DateCreated:    dateCreated,
		ExtraType:      extraType,
		VideoType:      videoType,
		IsoType:        isoType,
		RemoteURL:      remoteURL,
		Format:         format,
		TSTimestamp:    tsTimestamp,
	}
	if bitRate.Valid {
		item.BitRate = &bitRate.Int64
	}
	if ownerID.Valid {
		v := storage.ItemID(ownerID.String)
		item.OwnerID = &v
	}

	if parentID.Valid {
		v := storage.ItemID(parentID.String)
		item.ParentID = &v
	}
	if airsBeforeSeason.Valid {
		v := int(airsBeforeSeason.Int64)
		item.AirsBeforeSeasonNumber = &v
	}
	if airsBeforeEpisode.Valid {
		v := int(airsBeforeEpisode.Int64)
		item.AirsBeforeEpisodeNumber = &v
	}
	if airsAfterSeason.Valid {
		v := int(airsAfterSeason.Int64)
		item.AirsAfterSeasonNumber = &v
	}
	if seriesID.Valid {
		v := storage.ItemID(seriesID.String)
		item.SeriesID = &v
	}
	if seasonID.Valid {
		v := storage.ItemID(seasonID.String)
		item.SeasonID = &v
	}
	if productionYear.Valid {
		v := int(productionYear.Int64)
		item.ProductionYear = &v
	}
	if premiereDate.Valid {
		v := premiereDate.Time
		item.PremiereDate = &v
	}
	if endDate.Valid {
		v := endDate.Time
		item.EndDate = &v
	}
	if communityRating.Valid {
		v := communityRating.Float64
		item.CommunityRating = &v
	}
	if criticRating.Valid {
		v := criticRating.Float64
		item.CriticRating = &v
	}
	if runTimeTicks.Valid {
		v := runTimeTicks.Int64
		item.RunTimeTicks = &v
	}
	if indexNumber.Valid {
		v := int(indexNumber.Int64)
		item.IndexNumber = &v
	}
	if parentIndexNumber.Valid {
		v := int(parentIndexNumber.Int64)
		item.ParentIndexNumber = &v
	}
	if indexNumberEnd.Valid {
		v := int(indexNumberEnd.Int64)
		item.IndexNumberEnd = &v
	}

	if err := unmarshalJSONInto(taglinesJSON, &item.Taglines); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(genresJSON, &item.Genres); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(tagsJSON, &item.Tags); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(studiosJSON, &item.Studios); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(artistsJSON, &item.Artists); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(providerIDsJSON, &item.ProviderIDs); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(mediaStreamsJSON, &item.MediaStreams); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(chaptersJSON, &item.Chapters); err != nil {
		return storage.Item{}, err
	}
	if err := unmarshalJSONInto(peopleJSON, &item.People); err != nil {
		return storage.Item{}, err
	}

	return item, nil
}

func (s *Store) GetItem(ctx context.Context, id storage.ItemID) (storage.Item, error) {
	row := s.ex.QueryRowContext(ctx, `SELECT `+itemColumns+` FROM items WHERE items.id = ?`, string(id))
	item, err := scanItem(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return storage.Item{}, fmt.Errorf("sqlite: item %q not found: %w", id, err)
		}
		return storage.Item{}, fmt.Errorf("sqlite: getting item %q: %w", id, err)
	}
	return item, nil
}

func ptrToAny[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func idPtrToAny(p *storage.ItemID) any {
	if p == nil {
		return nil
	}
	return string(*p)
}

func itemSearchText(item storage.Item) string {
	parts := []string{
		item.Name, item.OriginalTitle, item.SortName, item.Overview,
		item.Album, item.AlbumArtist,
		strings.Join(item.Tags, " "),
		strings.Join(item.Genres, " "),
		strings.Join(item.Artists, " "),
		strings.Join(item.Taglines, " "),
	}
	return strings.Join(parts, " ")
}

// UpsertItem inserts item, or updates it in place if item.ID already exists.
//
// date_created is deliberately absent from the ON CONFLICT DO UPDATE SET
// clause below: every scan pass (not just first discovery) upserts every
// item it walks, so treating date_created like every other column would
// reset "date added" to the scan's wall-clock time on every single rescan,
// scrambling the reference server's /Users/{userId}/Items/Latest ordering
// into scan/traversal order instead of true historical add order (found live
// on a long-lived test deployment). Once a row exists, its stored date_created always
// wins; only a brand-new row takes the value passed in here (falling back to
// time.Now() below if the caller left it zero).
func (s *Store) UpsertItem(ctx context.Context, item storage.Item) error {
	if item.ID == "" {
		item.ID = storage.ItemID(newID())
	}
	if item.DateCreated.IsZero() {
		item.DateCreated = time.Now().UTC()
	}

	taglinesJSON, err := marshalJSON(item.Taglines)
	if err != nil {
		return err
	}
	genresJSON, err := marshalJSON(item.Genres)
	if err != nil {
		return err
	}
	tagsJSON, err := marshalJSON(item.Tags)
	if err != nil {
		return err
	}
	studiosJSON, err := marshalJSON(item.Studios)
	if err != nil {
		return err
	}
	artistsJSON, err := marshalJSON(item.Artists)
	if err != nil {
		return err
	}
	providerIDsJSON, err := marshalJSON(item.ProviderIDs)
	if err != nil {
		return err
	}
	mediaStreamsJSON, err := marshalJSON(item.MediaStreams)
	if err != nil {
		return err
	}
	chaptersJSON, err := marshalJSON(item.Chapters)
	if err != nil {
		return err
	}
	peopleJSON, err := marshalJSON(item.People)
	if err != nil {
		return err
	}

	const query = `INSERT INTO items (
		id, type, library_id, parent_id, name, original_title, sort_name, overview,
		taglines, genres, tags, studios,
		production_year, premiere_date, end_date, official_rating, community_rating, critic_rating, run_time_ticks,
		index_number, parent_index_number, index_number_end,
		airs_before_season_number, airs_before_episode_number, airs_after_season_number,
		series_id, season_id,
		album, album_artist, artists,
		provider_ids,
		path, container, size,
		collection_type,
		media_streams,
		chapters,
		people,
		set_name,
		search_text,
		name_key,
		original_title_key,
		date_created,
		extra_type, owner_id,
		video_type, iso_type, remote_url, bit_rate,
		format, ts_timestamp
	) VALUES (?,?,?,?,?,?,?,?, ?,?,?,?, ?,?,?,?,?,?,?, ?,?,?, ?,?, ?,?,?, ?, ?,?,?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET
		type=excluded.type, library_id=excluded.library_id, parent_id=excluded.parent_id, name=excluded.name,
		original_title=excluded.original_title, sort_name=excluded.sort_name, overview=excluded.overview,
		taglines=excluded.taglines, genres=excluded.genres, tags=excluded.tags, studios=excluded.studios,
		production_year=excluded.production_year, premiere_date=excluded.premiere_date, end_date=excluded.end_date,
		official_rating=excluded.official_rating, community_rating=excluded.community_rating, critic_rating=excluded.critic_rating,
		run_time_ticks=excluded.run_time_ticks, index_number=excluded.index_number, parent_index_number=excluded.parent_index_number, index_number_end=excluded.index_number_end,
		airs_before_season_number=excluded.airs_before_season_number, airs_before_episode_number=excluded.airs_before_episode_number, airs_after_season_number=excluded.airs_after_season_number,
		series_id=excluded.series_id, season_id=excluded.season_id,
		album=excluded.album, album_artist=excluded.album_artist, artists=excluded.artists,
		provider_ids=excluded.provider_ids,
		path=excluded.path, container=excluded.container, size=excluded.size,
		collection_type=excluded.collection_type,
		media_streams=excluded.media_streams,
		chapters=excluded.chapters,
		people=excluded.people,
		set_name=excluded.set_name,
		search_text=excluded.search_text,
		name_key=excluded.name_key, original_title_key=excluded.original_title_key,
		extra_type=excluded.extra_type, owner_id=excluded.owner_id,
		video_type=excluded.video_type, iso_type=excluded.iso_type, remote_url=excluded.remote_url, bit_rate=excluded.bit_rate,
		format=excluded.format, ts_timestamp=excluded.ts_timestamp`

	// The stored sort name is the normalized ordering key, not the raw
	// title (items.sort.R8). Search text still sees the title as given.
	searchText := itemSearchText(item)
	sortKey := item.SortKey()
	// The folded keys the search-hints predicate compares against
	// (migration 0067): stored, because the fold is a Go function that no
	// index can serve from a call per row.
	nameKey := storage.SearchKey(item.Name)
	originalTitleKey := storage.SearchKey(item.OriginalTitle)

	err = s.withTx(ctx, func(ex dbtx) error {
		if _, err := ex.ExecContext(ctx, query,
			string(item.ID), string(item.Type), string(item.LibraryID), idPtrToAny(item.ParentID), item.Name, item.OriginalTitle, sortKey, item.Overview,
			taglinesJSON, genresJSON, tagsJSON, studiosJSON,
			ptrToAny(item.ProductionYear), ptrToAny(item.PremiereDate), ptrToAny(item.EndDate), item.OfficialRating, ptrToAny(item.CommunityRating), ptrToAny(item.CriticRating), ptrToAny(item.RunTimeTicks),
			ptrToAny(item.IndexNumber), ptrToAny(item.ParentIndexNumber), ptrToAny(item.IndexNumberEnd),
			ptrToAny(item.AirsBeforeSeasonNumber), ptrToAny(item.AirsBeforeEpisodeNumber), ptrToAny(item.AirsAfterSeasonNumber),
			idPtrToAny(item.SeriesID), idPtrToAny(item.SeasonID),
			item.Album, item.AlbumArtist, artistsJSON,
			providerIDsJSON,
			item.Path, item.Container, item.Size,
			string(item.CollectionType),
			mediaStreamsJSON,
			chaptersJSON,
			peopleJSON,
			item.SetName,
			searchText,
			nameKey, originalTitleKey,
			item.DateCreated,
			item.ExtraType, idPtrToAny(item.OwnerID),
			item.VideoType, item.IsoType, item.RemoteURL, ptrToAny(item.BitRate),
			item.Format, item.TSTimestamp,
		); err != nil {
			return fmt.Errorf("sqlite: upserting item %q: %w", item.ID, err)
		}

		if err := recomputeAncestors(ctx, ex, item.ID); err != nil {
			return fmt.Errorf("sqlite: recomputing ancestors for item %q: %w", item.ID, err)
		}
		if err := registerNamed(ctx, ex, item); err != nil {
			return fmt.Errorf("sqlite: indexing names of item %q: %w", item.ID, err)
		}
		return nil
	})
	return err
}

func (s *Store) DeleteItem(ctx context.Context, id storage.ItemID) error {
	// Descendants, item_ancestors rows, image/subtitle/lyric refs, and
	// item_relations all reference items.id with ON DELETE CASCADE, so a
	// single delete here cleans up the whole subtree. Playstates are not
	// among them: a user's play state outlives the item (migration 0022).
	if _, err := s.exec(ctx, `DELETE FROM items WHERE id = ?`, string(id)); err != nil {
		return fmt.Errorf("sqlite: deleting item %q: %w", id, err)
	}
	return nil
}

// ancestorChain walks Item.ParentID upward from id (exclusive) and returns
// every ancestor id encountered, nearest first. A seen-set guards against a
// corrupt cycle turning this into an infinite loop.
func ancestorChain(ctx context.Context, ex dbtx, id storage.ItemID) ([]storage.ItemID, error) {
	var chain []storage.ItemID
	seen := map[storage.ItemID]bool{id: true}
	current := id

	for {
		var parent sql.NullString
		err := ex.QueryRowContext(ctx, `SELECT parent_id FROM items WHERE id = ?`, string(current)).Scan(&parent)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				break
			}
			return nil, err
		}
		if !parent.Valid || parent.String == "" {
			break
		}
		p := storage.ItemID(parent.String)
		if seen[p] {
			break
		}
		seen[p] = true
		chain = append(chain, p)
		current = p
	}
	return chain, nil
}

// recomputeAncestors rebuilds id's row(s) in item_ancestors from the
// current items.parent_id chain, then recurses into every existing direct
// child so a parent move/rename propagates through the whole subtree — the
// materialized-ancestor-closure write-time maintenance docs/05 calls for.
func recomputeAncestors(ctx context.Context, ex dbtx, id storage.ItemID) error {
	chain, err := ancestorChain(ctx, ex, id)
	if err != nil {
		return err
	}

	if _, err := ex.ExecContext(ctx, `DELETE FROM item_ancestors WHERE item_id = ?`, string(id)); err != nil {
		return err
	}
	for _, a := range chain {
		if _, err := ex.ExecContext(ctx, `INSERT INTO item_ancestors (item_id, ancestor_id) VALUES (?, ?)`, string(id), string(a)); err != nil {
			return err
		}
	}
	// Collections the item (or any of its ancestors) is a member of are
	// ancestors too: a recursive listing of a collection reaches the members
	// and everything below them.
	boxes, err := collectionsHolding(ctx, ex, append([]storage.ItemID{id}, chain...))
	if err != nil {
		return err
	}
	for _, b := range boxes {
		if _, err := ex.ExecContext(ctx, `INSERT OR IGNORE INTO item_ancestors (item_id, ancestor_id) VALUES (?, ?)`, string(id), string(b)); err != nil {
			return err
		}
	}

	rows, err := ex.QueryContext(ctx, `SELECT id FROM items WHERE parent_id = ?`, string(id))
	if err != nil {
		return err
	}
	var children []storage.ItemID
	for rows.Next() {
		var cid string
		if err := rows.Scan(&cid); err != nil {
			rows.Close()
			return err
		}
		children = append(children, storage.ItemID(cid))
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, c := range children {
		if err := recomputeAncestors(ctx, ex, c); err != nil {
			return err
		}
	}
	return nil
}

var sortColumns = map[storage.SortBy]string{
	storage.SortByName:        "items.sort_name",
	storage.SortByDateCreated: "items.date_created",
	// A missing premiere date falls back to January 1st of the production
	// year, so items known only by year still order sensibly.
	storage.SortByPremiereDate:      "COALESCE(items.premiere_date, printf('%04d-01-01', items.production_year))",
	storage.SortByProductionYear:    "items.production_year",
	storage.SortByCommunityRating:   "items.community_rating",
	storage.SortByRuntime:           "items.run_time_ticks",
	storage.SortByIndexNumber:       "items.index_number",
	storage.SortByParentIndexNumber: "items.parent_index_number",
	// series_sort.sort_name is only non-NULL when the series self-join
	// below was added (an item whose series_id doesn't resolve, or a
	// Movie/Series with no series_id at all, leaves it NULL) — COALESCE
	// falls back to the item's own sort_name so a type with no series
	// context still sorts sensibly, matching the reference server's
	// behavior for SortBy=SeriesSortName on non-episode types.
	storage.SortBySeriesName: "COALESCE(series_sort.sort_name, items.sort_name)",
	// The one key that reads a playstate column instead of an item column
	// (the ps join below). A never-played item has no row, and the empty
	// string sorts before every timestamp — the same place the reference
	// puts its DateTime.MinValue — so an ascending sort lists unplayed items
	// first and a descending one last.
	storage.SortByDatePlayed: "COALESCE(ps.last_played_date, '')",
}

// needsPlaystateSortJoin reports whether fields asks to sort by a playstate
// column, which no item row carries: without a user there is no playstate to
// join and the key orders nothing (the reference's own comparer requires a
// user for it).
// withoutPlaystateSortFields is fields minus the keys that need the playstate
// join, for the no-user case above.
func withoutPlaystateSortFields(fields []storage.SortField) []storage.SortField {
	kept := make([]storage.SortField, 0, len(fields))
	for _, sf := range fields {
		if sf.By != storage.SortByDatePlayed {
			kept = append(kept, sf)
		}
	}
	return kept
}

func needsPlaystateSortJoin(fields []storage.SortField) bool {
	for _, sf := range fields {
		if sf.By == storage.SortByDatePlayed {
			return true
		}
	}
	return false
}

// needsSeriesSortJoin reports whether fields asks to sort by
// storage.SortBySeriesName, the one sort key that isn't a plain items
// column (buildSeriesSortJoin's doc comment).
func needsSeriesSortJoin(fields []storage.SortField) bool {
	for _, sf := range fields {
		if sf.By == storage.SortBySeriesName {
			return true
		}
	}
	return false
}

func buildOrderBy(fields []storage.SortField) string {
	parts := make([]string, 0, len(fields)+1)
	for _, sf := range fields {
		if sf.By == storage.SortByRandom {
			parts = append(parts, "RANDOM()")
			continue
		}
		col, ok := sortColumns[sf.By]
		if !ok {
			continue
		}
		dir := "ASC"
		if sf.Descending {
			dir = "DESC"
		}
		parts = append(parts, col+" "+dir)
	}
	// Ties are always broken by sort name ascending (then id, so paging is
	// stable across requests).
	parts = append(parts, "items.sort_name ASC", "items.id ASC")
	return "ORDER BY " + strings.Join(parts, ", ")
}

// ftsMatchQuery turns free-text search input into an FTS5 MATCH expression:
// each whitespace-separated token becomes a quoted prefix term, so "the mat"
// matches names/overviews containing a word starting with "mat" and a word
// starting with "the" (implicit AND between terms in FTS5).
func ftsMatchQuery(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return `""`
	}
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"*`
	}
	return strings.Join(parts, " ")
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sqlPlaceholders returns "?,?,..." for n values.
func sqlPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// folderTypeSQL is the parenthesised IN list of storage.FolderItemTypes.
func folderTypeSQL() string {
	q := make([]string, len(storage.FolderItemTypes))
	for i, t := range storage.FolderItemTypes {
		q[i] = "'" + string(t) + "'"
	}
	return "(" + strings.Join(q, ",") + ")"
}

// videoStreamExists renders an EXISTS over the item's video streams with
// an extra predicate on the stream's json fields.
func videoStreamExists(pred string) string {
	return "EXISTS (SELECT 1 FROM json_each(items.media_streams) vs WHERE json_extract(vs.value,'$.Type') = 'Video' AND " + pred + ")"
}

// itemParts is the FROM-clause tail of an item query: joins, WHERE and the
// bind values of both (joins first), plus the lower-cased search term when
// the filter carries one.
type itemParts struct {
	joinSQL    string
	whereSQL   string
	args       []any
	searchTerm string
	// rankSQL/rankArgs: the similarity score expression, when asked for.
	rankSQL  string
	rankArgs []any
}

// buildItemParts turns an ItemFilter into the join and where clauses every
// item-returning query shares (QueryItems, QueryNamed, SearchHints). empty
// reports a filter nothing can satisfy.
func buildItemParts(filter storage.ItemFilter) (itemParts, bool) {
	if filter.NoMatch || (filter.RestrictToLibraries && len(filter.LibraryIDs) == 0) {
		return itemParts{}, true
	}

	var (
		joins, wheres       []string
		joinArgs, whereArgs []any
	)
	addWhere := func(sql string, args ...any) {
		wheres = append(wheres, sql)
		whereArgs = append(whereArgs, args...)
	}
	idArgs := func(ids []storage.ItemID) []any {
		out := make([]any, len(ids))
		for i, id := range ids {
			out[i] = string(id)
		}
		return out
	}

	if filter.LibraryID != nil {
		if filter.LibraryBoxSets {
			lib := string(*filter.LibraryID)
			addWhere("(items.library_id = ? OR (items.type = 'BoxSet' AND EXISTS (SELECT 1 FROM item_relations lr JOIN items lc ON lc.id = lr.child_id "+
				"WHERE lr.parent_id = items.id AND lr.kind = 'collection' AND lc.library_id = ?)))", lib, lib)
		} else {
			addWhere("items.library_id = ?", string(*filter.LibraryID))
		}
	}
	var libArgs []any
	if filter.RestrictToLibraries {
		libArgs = make([]any, len(filter.LibraryIDs))
		for i, id := range filter.LibraryIDs {
			libArgs[i] = string(id)
		}
		addWhere("items.library_id IN ("+sqlPlaceholders(len(libArgs))+")", libArgs...)
		// A collection that has members is visible only when the user can
		// see at least one of them; an empty one is visible to everybody
		// who can see the collections library.
		addWhere("(items.type <> 'BoxSet' OR NOT EXISTS (SELECT 1 FROM item_relations vr WHERE vr.parent_id = items.id AND vr.kind = 'collection') "+
			"OR EXISTS (SELECT 1 FROM item_relations vr JOIN items vc ON vc.id = vr.child_id WHERE vr.parent_id = items.id AND vr.kind = 'collection' "+
			"AND vc.library_id IN ("+sqlPlaceholders(len(libArgs))+")))", libArgs...)
	}
	if filter.TopLevelOnly {
		if len(filter.RootFolderPaths) > 0 {
			args := make([]any, len(filter.RootFolderPaths))
			for i, p := range filter.RootFolderPaths {
				args[i] = p
			}
			placeholders := sqlPlaceholders(len(args))
			// A direct child is parented to the row of the library's own
			// directory, or has no parent at all when that row is missing.
			addWhere("(items.parent_id IS NULL OR items.parent_id IN ("+
				"SELECT root_row.id FROM items root_row WHERE root_row.type = 'Folder' AND root_row.path IN ("+placeholders+")))"+
				" AND NOT (items.type = 'Folder' AND items.path IN ("+placeholders+"))", append(append([]any{}, args...), args...)...)
		} else {
			// Without the paths: the rows of the libraries' own
			// directories are the Folder items that have no parent, and
			// what hangs off them is a direct child. Items with no parent
			// at all still count, for a library whose root row is not
			// written yet.
			addWhere("(items.parent_id IS NULL OR items.parent_id IN (" +
				"SELECT root_row.id FROM items root_row WHERE root_row.type = 'Folder' AND root_row.parent_id IS NULL))" +
				" AND items.type <> 'Folder'")
		}
	}

	if filter.ParentID != nil && filter.SeasonMembers != nil {
		member := "(items.type = 'Episode' AND items.series_id = ? AND items.parent_index_number = ?)"
		if filter.Recursive {
			addWhere("(items.id IN (SELECT item_id FROM item_ancestors WHERE ancestor_id = ?) OR "+member+")",
				string(*filter.ParentID), string(filter.SeasonMembers.SeriesID), filter.SeasonMembers.Index)
		} else {
			addWhere("(items.parent_id = ? OR "+member+")",
				string(*filter.ParentID), string(filter.SeasonMembers.SeriesID), filter.SeasonMembers.Index)
		}
	} else if filter.ParentID != nil {
		if filter.Recursive {
			joins = append(joins, "JOIN item_ancestors ia ON ia.item_id = items.id")
			addWhere("ia.ancestor_id = ?", string(*filter.ParentID))
		} else {
			// A collection's members are linked, not parented.
			addWhere("(items.parent_id = ? OR items.id IN (SELECT lm.child_id FROM item_relations lm WHERE lm.parent_id = ? AND lm.kind = 'collection'))",
				string(*filter.ParentID), string(*filter.ParentID))
		}
	}

	if filter.SeriesID != nil {
		addWhere("items.series_id = ?", string(*filter.SeriesID))
	}
	if filter.Path != "" {
		addWhere("items.path = ?", filter.Path)
	}
	// Timestamps are stored in time.Time.String() layout (conn.go's
	// formatTime), which sorts correctly as text: the same layout the rows
	// were written in is what the bound is written in.
	if filter.DateCreatedAfter != nil {
		addWhere("items.date_created >= ?", filter.DateCreatedAfter.UTC().String())
	}

	if len(filter.IDs) > 0 {
		addWhere("items.id IN ("+sqlPlaceholders(len(filter.IDs))+")", idArgs(filter.IDs)...)
	}
	// Extras belong to the item that owns them, not to the catalog: a
	// listing, count or search never returns them unless asked for by owner,
	// by id or explicitly.
	switch {
	case filter.OwnerID != nil:
		addWhere("items.owner_id = ?", string(*filter.OwnerID))
		if len(filter.ExtraTypes) > 0 {
			args := make([]any, len(filter.ExtraTypes))
			for i, t := range filter.ExtraTypes {
				args[i] = t
			}
			addWhere("items.extra_type IN ("+sqlPlaceholders(len(args))+")", args...)
		}
	case filter.IncludeExtras || len(filter.IDs) > 0:
	default:
		addWhere("items.extra_type = ''")
	}
	if len(filter.ExcludeIDs) > 0 {
		addWhere("items.id NOT IN ("+sqlPlaceholders(len(filter.ExcludeIDs))+")", idArgs(filter.ExcludeIDs)...)
	}

	if len(filter.ItemTypes) > 0 {
		args := make([]any, len(filter.ItemTypes))
		for i, t := range filter.ItemTypes {
			args[i] = string(t)
		}
		addWhere("items.type IN ("+sqlPlaceholders(len(args))+")", args...)
	}
	if len(filter.ExcludeItemTypes) > 0 {
		args := make([]any, len(filter.ExcludeItemTypes))
		for i, t := range filter.ExcludeItemTypes {
			args[i] = string(t)
		}
		addWhere("items.type NOT IN ("+sqlPlaceholders(len(args))+")", args...)
	}
	if filter.IsFolder != nil {
		if *filter.IsFolder {
			addWhere("items.type IN " + folderTypeSQL())
		} else {
			addWhere("items.type NOT IN " + folderTypeSQL())
		}
	}

	if len(filter.Genres) > 0 {
		args := make([]any, len(filter.Genres))
		for i, g := range filter.Genres {
			args[i] = strings.ToLower(g)
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.genres) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+"))", args...)
	}
	if len(filter.Studios) > 0 {
		args := make([]any, len(filter.Studios))
		for i, g := range filter.Studios {
			args[i] = strings.ToLower(g)
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.studios) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+"))", args...)
	}
	if len(filter.Tags) > 0 {
		args := make([]any, len(filter.Tags))
		for i, t := range filter.Tags {
			args[i] = strings.ToLower(t)
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.tags) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+"))", args...)
	}
	if len(filter.BlockedTags) > 0 {
		args := make([]any, len(filter.BlockedTags))
		for i, t := range filter.BlockedTags {
			args[i] = strings.ToLower(t)
		}
		addWhere("NOT EXISTS (SELECT 1 FROM json_each(items.tags) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+"))", args...)
	}
	if len(filter.AllowedTags) > 0 {
		args := make([]any, len(filter.AllowedTags))
		for i, t := range filter.AllowedTags {
			args[i] = strings.ToLower(t)
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.tags) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+"))", args...)
	}
	if len(filter.OfficialRatings) > 0 {
		args := make([]any, len(filter.OfficialRatings))
		for i, r := range filter.OfficialRatings {
			args[i] = r
		}
		addWhere("items.official_rating IN ("+sqlPlaceholders(len(args))+")", args...)
	}
	if names := append(append([]string{}, filter.PersonNames...), nonEmptyStrings(filter.PersonName)...); len(names) > 0 {
		args := make([]any, 0, len(names)+len(filter.PersonTypes))
		for _, n := range names {
			args = append(args, n)
		}
		cond := "json_extract(value,'$.Name') IN (" + sqlPlaceholders(len(names)) + ")"
		if len(filter.PersonTypes) > 0 {
			cond += " AND lower(json_extract(value,'$.Type')) IN (" + sqlPlaceholders(len(filter.PersonTypes)) + ")"
			for _, t := range filter.PersonTypes {
				args = append(args, strings.ToLower(t))
			}
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.people) WHERE "+cond+")", args...)
	}
	if len(filter.ArtistNames) > 0 {
		args := make([]any, 0, 2*len(filter.ArtistNames))
		for _, n := range filter.ArtistNames {
			args = append(args, strings.ToLower(n))
		}
		for _, n := range filter.ArtistNames {
			args = append(args, strings.ToLower(n))
		}
		ph := sqlPlaceholders(len(filter.ArtistNames))
		addWhere("(EXISTS (SELECT 1 FROM json_each(items.artists) WHERE lower(value) IN ("+ph+")) OR lower(items.album_artist) IN ("+ph+"))", args...)
	}
	if len(filter.AlbumArtistNames) > 0 {
		args := make([]any, len(filter.AlbumArtistNames))
		for i, n := range filter.AlbumArtistNames {
			args[i] = strings.ToLower(n)
		}
		addWhere("lower(items.album_artist) IN ("+sqlPlaceholders(len(args))+")", args...)
	}
	if len(filter.ContributingNames) > 0 {
		args := make([]any, len(filter.ContributingNames))
		for i, n := range filter.ContributingNames {
			args[i] = strings.ToLower(n)
		}
		addWhere("EXISTS (SELECT 1 FROM json_each(items.artists) WHERE lower(value) IN ("+sqlPlaceholders(len(args))+") AND lower(value) <> lower(items.album_artist))", args...)
	}
	switch filter.ArtistRole {
	case "Artist":
		addWhere(`EXISTS (SELECT 1 FROM items t WHERE t.library_id = items.library_id AND t.type IN ('Audio', 'MusicVideo')
			AND EXISTS (SELECT 1 FROM json_each(t.artists) WHERE lower(value) = lower(items.name)))`)
	case "AlbumArtist":
		addWhere(`EXISTS (SELECT 1 FROM items t WHERE t.library_id = items.library_id AND t.type IN ('Audio', 'MusicAlbum')
			AND lower(t.album_artist) = lower(items.name))`)
	}
	if len(filter.AlbumIDs) > 0 {
		args := make([]any, len(filter.AlbumIDs))
		for i, id := range filter.AlbumIDs {
			args[i] = string(id)
		}
		addWhere("items.parent_id IN ("+sqlPlaceholders(len(args))+")", args...)
	}
	var rankSQL string
	var rankArgs []any
	if sp := filter.Similar; sp != nil {
		var terms []string
		part := func(source, col string, vals []string) {
			if len(vals) == 0 {
				return
			}
			terms = append(terms, "(SELECT COUNT(DISTINCT "+col+") FROM json_each("+source+") sj WHERE "+col+" IN ("+sqlPlaceholders(len(vals))+"))")
			for _, v := range vals {
				rankArgs = append(rankArgs, strings.ToLower(v))
			}
		}
		part("items.genres", "lower(sj.value)", sp.Genres)
		part("items.studios", "lower(sj.value)", sp.Studios)
		part("items.people", "lower(json_extract(sj.value,'$.Name'))", sp.People)
		part("items.tags", "lower(sj.value)", sp.Tags)
		if len(terms) == 0 {
			return itemParts{}, true
		}
		rankSQL = "(" + strings.Join(terms, " + ") + ")"
		addWhere(rankSQL+" > 0", rankArgs...)
	}
	if filter.PlaylistViewer != nil {
		u := string(*filter.PlaylistViewer)
		addWhere("(items.type <> 'Playlist' OR EXISTS (SELECT 1 FROM playlist_access pa WHERE pa.playlist_id = items.id AND "+
			"(pa.open_access = 1 OR pa.owner_id = ? OR EXISTS (SELECT 1 FROM playlist_shares ps WHERE ps.playlist_id = pa.playlist_id AND ps.user_id = ?))))", u, u)
	}
	if len(filter.Years) > 0 {
		args := make([]any, len(filter.Years))
		for i, y := range filter.Years {
			args[i] = y
		}
		addWhere("items.production_year IN ("+sqlPlaceholders(len(args))+")", args...)
	}

	if filter.NameStartsWith != "" {
		addWhere("lower(items.sort_name) LIKE ? ESCAPE '\\'", escapeLike(strings.ToLower(filter.NameStartsWith))+"%")
	}
	if filter.NameStartsWithOrGreater != "" {
		addWhere("lower(items.sort_name) >= ?", strings.ToLower(filter.NameStartsWithOrGreater))
	}
	if filter.NameLessThan != "" {
		addWhere("lower(items.sort_name) < ?", strings.ToLower(filter.NameLessThan))
	}

	var searchTerm string
	if filter.NameContains != "" {
		// A name matches when its search key contains the term's, or its
		// stored sort key contains the term's sort form (which drops
		// punctuation the search key turns into spaces), or its original
		// title's search key does (the reference searches the original
		// title too, measured: a movie whose <originaltitle> is "Ultimate
		// Factories" answers the term "Ultimate"; search.hints.R3). A term
		// with no letter or digit restricts nothing.
		searchTerm = storage.SearchKey(filter.NameContains)
		switch {
		case searchTerm == "":
		default:
			addWhere("(instr(search_key(items.name), ?) > 0 OR instr(items.sort_name, ?) > 0 OR instr(search_key(ifnull(items.original_title, '')), ?) > 0)",
				searchTerm, storage.SortSearchKey(filter.NameContains), searchTerm)
		}
	}
	if filter.SearchText != "" {
		joins = append(joins, "JOIN items_fts ON items_fts.rowid = items.rowid")
		addWhere("items_fts MATCH ?", ftsMatchQuery(filter.SearchText))
	}

	if filter.ParentIndexNumber != nil {
		addWhere("items.parent_index_number = ?", *filter.ParentIndexNumber)
	}
	if filter.IndexNumber != nil {
		addWhere("items.index_number = ?", *filter.IndexNumber)
	}

	if filter.MinWidth != nil {
		addWhere(videoStreamExists("json_extract(vs.value,'$.Width') >= ?"), *filter.MinWidth)
	}
	if filter.MinHeight != nil {
		addWhere(videoStreamExists("json_extract(vs.value,'$.Height') >= ?"), *filter.MinHeight)
	}
	if filter.MaxWidth != nil {
		addWhere(videoStreamExists("json_extract(vs.value,'$.Width') <= ?"), *filter.MaxWidth)
	}
	if filter.MaxHeight != nil {
		addWhere(videoStreamExists("json_extract(vs.value,'$.Height') <= ?"), *filter.MaxHeight)
	}
	if filter.IsHD != nil || filter.Is4K != nil {
		// IsHd and Is4K select resolution buckets (items.filter.R17) and
		// the selected buckets are united: SD is width below 1200, HD width
		// of 1200 or more that is not 4K, 4K width of 3800 or more or height
		// of 2100 or more. Is4K=false selects no bucket of its own, so it
		// alone matches nothing.
		const is4K = "(json_extract(vs.value,'$.Width') >= 3800 OR json_extract(vs.value,'$.Height') >= 2100)"
		var buckets []string
		if filter.IsHD != nil {
			if *filter.IsHD {
				buckets = append(buckets, "(json_extract(vs.value,'$.Width') >= 1200 AND NOT "+is4K+")")
			} else {
				buckets = append(buckets, "json_extract(vs.value,'$.Width') < 1200")
			}
		}
		if filter.Is4K != nil && *filter.Is4K {
			buckets = append(buckets, is4K)
		}
		if len(buckets) == 0 {
			addWhere("0")
		} else {
			addWhere(videoStreamExists("(" + strings.Join(buckets, " OR ") + ")"))
		}
	}

	if filter.HasOverview != nil {
		if *filter.HasOverview {
			addWhere("items.overview <> ''")
		} else {
			addWhere("items.overview = ''")
		}
	}
	if filter.HasSubtitles != nil {
		sub := "EXISTS (SELECT 1 FROM json_each(items.media_streams) ss WHERE json_extract(ss.value,'$.Type') = 'Subtitle') OR EXISTS (SELECT 1 FROM subtitle_refs sr WHERE sr.item_id = items.id)"
		if *filter.HasSubtitles {
			addWhere("(" + sub + ")")
		} else {
			addWhere("NOT (" + sub + ")")
		}
	}
	for _, pf := range []struct {
		v    *bool
		prov string
	}{{filter.HasImdbID, "Imdb"}, {filter.HasTmdbID, "Tmdb"}} {
		if pf.v == nil {
			continue
		}
		expr := "COALESCE(json_extract(items.provider_ids, '$." + pf.prov + "'), '') <> ''"
		if *pf.v {
			addWhere(expr)
		} else {
			addWhere("NOT (" + expr + ")")
		}
	}
	if filter.ParentalMax != nil || filter.RatingMax != nil || filter.RatingMin != nil || len(filter.BlockUnratedTypes) > 0 {
		// The effective rating of an item is its own, else its series'
		// (episodes and seasons carry series_id). NULL means unrated.
		joins = append(joins, "LEFT JOIN items rating_series ON rating_series.id = items.series_id")
		eff := "COALESCE(parental_score(items.official_rating), parental_score(rating_series.official_rating))"
		if filter.ParentalMax != nil {
			addWhere("("+eff+" IS NULL OR "+eff+" <= ?)", ratingScoreInt(*filter.ParentalMax))
		}
		if filter.RatingMax != nil {
			addWhere("("+eff+" IS NULL OR "+eff+" <= ?)", ratingScoreInt(*filter.RatingMax))
		}
		if filter.RatingMin != nil {
			addWhere("("+eff+" IS NULL OR "+eff+" >= ?)", ratingScoreInt(*filter.RatingMin))
		}
		if len(filter.BlockUnratedTypes) > 0 {
			args := make([]any, len(filter.BlockUnratedTypes))
			for i, t := range filter.BlockUnratedTypes {
				args[i] = string(t)
			}
			addWhere("NOT (items.type IN ("+sqlPlaceholders(len(args))+") AND "+eff+" IS NULL)", args...)
		}
	}
	if filter.HasParentalRating != nil {
		if *filter.HasParentalRating {
			addWhere("items.official_rating <> ''")
		} else {
			addWhere("items.official_rating = ''")
		}
	}
	if filter.MinCommunityRating != nil {
		addWhere("items.community_rating >= ?", *filter.MinCommunityRating)
	}
	if filter.MinPremiereDate != nil {
		addWhere("items.premiere_date >= ?", *filter.MinPremiereDate)
	}
	if len(filter.ImageTypes) > 0 {
		args := make([]any, len(filter.ImageTypes))
		for i, t := range filter.ImageTypes {
			args[i] = t
		}
		addWhere("EXISTS (SELECT 1 FROM image_refs ir WHERE ir.item_id = items.id AND ir.kind IN ("+sqlPlaceholders(len(args))+"))", args...)
	}

	if needsSeriesSortJoin(filter.SortBy) {
		// Self-join to the owning series' row so ORDER BY can read its
		// sort_name (sortColumns' storage.SortBySeriesName entry above) —
		// items.series_id is populated on both Episode and Season rows
		// (scan.go), so this covers both without a type-specific case.
		joins = append(joins, "LEFT JOIN items series_sort ON series_sort.id = items.series_id")
	}

	if filter.UserID != nil {
		joins = append(joins, "LEFT JOIN playstates ps ON ps.item_id = items.id AND ps.user_id = ?")
		joinArgs = append(joinArgs, string(*filter.UserID))
		if filter.Played != nil {
			// A folder (series, season) is played only when it has at
			// least one leaf and every leaf below it is played, where a
			// leaf is seen through its ancestors' folder marks.
			leaf := "SELECT 1 FROM item_ancestors fa JOIN items fl ON fl.id = fa.item_id WHERE fa.ancestor_id = items.id AND fl.type NOT IN " + folderTypeSQL()
			played := "CASE WHEN items.type IN " + folderTypeSQL() + " THEN (EXISTS (" + leaf + ") AND NOT EXISTS (" + leaf +
				" AND " + effectivePlayedSQL("fl.id") + " = 0))" +
				" ELSE COALESCE(ps.played, 0) = 1 END"
			uid := string(*filter.UserID)
			addWhere("("+played+") = ?", uid, uid, uid, boolToInt(*filter.Played))
		}
		if filter.Favorite != nil {
			addWhere("COALESCE(ps.is_favorite, 0) = ?", boolToInt(*filter.Favorite))
		}
		if filter.Resume {
			addWhere("ps.playback_position_ticks > 0 AND COALESCE(ps.played, 0) = 0")
		}
		if filter.Resumable {
			addWhere("COALESCE(ps.playback_position_ticks, 0) > 0")
		}
	} else if filter.Resumable {
		return itemParts{}, true
	}

	if filter.CollapseBoxSets {
		// Members of a visible collection give way to the collection: the
		// base query (every filter above) is kept as a subquery, the members
		// it returns are dropped and the collections holding one of them
		// are added, whatever the type filter says.
		base := "SELECT items.id FROM items " + strings.Join(joins, " ")
		if len(wheres) > 0 {
			base += " WHERE " + strings.Join(wheres, " AND ")
		}
		baseArgs := make([]any, 0, len(joinArgs)+len(whereArgs))
		baseArgs = append(baseArgs, joinArgs...)
		baseArgs = append(baseArgs, whereArgs...)
		visible := "SELECT vb.id FROM items vb WHERE vb.type = 'BoxSet'"
		var visArgs []any
		if filter.RestrictToLibraries {
			visible += " AND vb.library_id IN (" + sqlPlaceholders(len(libArgs)) + ")"
			visArgs = libArgs
		}
		var collapsed []any
		collapsed = append(collapsed, baseArgs...)
		collapsed = append(collapsed, visArgs...)
		collapsed = append(collapsed, baseArgs...)
		collapsed = append(collapsed, visArgs...)
		joins, joinArgs = nil, nil
		if needsSeriesSortJoin(filter.SortBy) {
			joins = append(joins, "LEFT JOIN items series_sort ON series_sort.id = items.series_id")
		}
		wheres = []string{"(items.id IN (SELECT cb.id FROM (" + base + ") cb WHERE cb.id NOT IN " +
			"(SELECT cr.child_id FROM item_relations cr WHERE cr.kind = 'collection' AND cr.parent_id IN (" + visible + "))) " +
			"OR items.id IN (SELECT cr2.parent_id FROM item_relations cr2 WHERE cr2.kind = 'collection' " +
			"AND cr2.child_id IN (" + base + ") AND cr2.parent_id IN (" + visible + ")))"}
		whereArgs = collapsed
	}

	joinSQL := strings.Join(joins, " ")
	whereSQL := ""
	if len(wheres) > 0 {
		whereSQL = "WHERE " + strings.Join(wheres, " AND ")
	}

	args := make([]any, 0, len(joinArgs)+len(whereArgs))
	args = append(args, joinArgs...)
	args = append(args, whereArgs...)

	return itemParts{joinSQL: joinSQL, whereSQL: whereSQL, args: args, searchTerm: searchTerm, rankSQL: rankSQL, rankArgs: rankArgs}, false
}

func (s *Store) QueryItems(ctx context.Context, filter storage.ItemFilter) (storage.ItemPage, error) {
	if filter.Limit <= 0 {
		return storage.ItemPage{}, fmt.Errorf("sqlite: QueryItems: Limit must be > 0, got %d", filter.Limit)
	}
	parts, empty := buildItemParts(filter)
	if empty {
		return storage.ItemPage{Offset: filter.Offset}, nil
	}
	joinSQL, whereSQL, args, searchTerm := parts.joinSQL, parts.whereSQL, parts.args, parts.searchTerm

	sortFields := filter.SortBy
	if filter.UserID == nil && needsPlaystateSortJoin(sortFields) {
		sortFields = withoutPlaystateSortFields(sortFields)
	}
	orderBy := buildOrderBy(sortFields)
	var orderArgs []any
	switch {
	case filter.OrderByIDs && len(filter.IDs) > 0 && len(filter.SortBy) == 0:
		// Requested order: rank by position in the id list.
		var b strings.Builder
		b.WriteString("ORDER BY CASE items.id")
		for i, id := range filter.IDs {
			b.WriteString(" WHEN ? THEN ")
			b.WriteString(strconv.Itoa(i))
			orderArgs = append(orderArgs, string(id))
		}
		b.WriteString(" END, items.id ASC")
		orderBy = b.String()
	case parts.rankSQL != "" && len(filter.SortBy) == 0:
		// Most shared values first.
		orderBy = "ORDER BY " + parts.rankSQL + " DESC, items.sort_name ASC, items.id ASC"
		orderArgs = parts.rankArgs
	case searchTerm != "" && len(filter.SortBy) == 0:
		// Best match first (searchRankSQL), ties by sort name.
		rank, rankArgs := searchRankSQL("search_key(items.name)", "items.type", searchTerm)
		orderBy = "ORDER BY " + rank + ", items.sort_name ASC, items.id ASC"
		orderArgs = rankArgs
	}
	return s.runItemQuery(ctx, filter, joinSQL, whereSQL, args, orderBy, orderArgs)
}

// searchRankSQL is the relevance of a name for a search term (lower is
// better): exact, starts with, has the term at the end of a word followed by
// a space, then (seasons and episodes) any other match, then the rest. nameKey
// is an SQL expression of the name's search key, typeCol the item type.
func searchRankSQL(nameKey, typeCol, term string) (string, []any) {
	return "CASE WHEN " + nameKey + " = ? THEN 0 WHEN instr(" + nameKey + ", ?) = 1 THEN 1 " +
			"WHEN instr(" + nameKey + ", ? || ' ') > 0 THEN 2 " +
			"WHEN " + typeCol + " IN ('Season','Episode') THEN 3 ELSE 4 END",
		[]any{term, term, term}
}

// nonEmptyStrings is s as a one-element slice, or nothing when s is empty.
func nonEmptyStrings(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// escapeLike escapes LIKE wildcards in s for use with ESCAPE '\'.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// runItemQuery executes the count and data queries assembled by QueryItems.
// orderArgs are the bind values of orderBy (bound after the WHERE args).
func (s *Store) runItemQuery(ctx context.Context, filter storage.ItemFilter, joinSQL, whereSQL string, args []any, orderBy string, orderArgs []any) (storage.ItemPage, error) {
	if filter.Resume && filter.UserID != nil && len(filter.SortBy) == 0 && filter.SearchText == "" {
		orderBy = "ORDER BY ps.last_played_date DESC, items.sort_name ASC, items.id ASC"
		orderArgs = nil
	}
	var total int
	countQuery := "SELECT COUNT(*) FROM items " + joinSQL + " " + whereSQL
	if err := s.ex.QueryRowContext(ctx, countQuery, args...).Scan(&total); err != nil {
		return storage.ItemPage{}, fmt.Errorf("sqlite: counting items: %w", err)
	}

	var dataQuery string
	dataArgs := append([]any{}, args...)
	if filter.AdjacentTo != nil {
		// Rank the whole candidate set in the requested order, then keep
		// the anchor and its neighbours.
		dataQuery = "WITH ranked AS (SELECT items.id AS rid, ROW_NUMBER() OVER (" + orderBy + ") AS rn FROM items " + joinSQL + " " + whereSQL + ") " +
			"SELECT " + itemColumns + " FROM items JOIN ranked ON ranked.rid = items.id " +
			"WHERE ranked.rn BETWEEN (SELECT rn - 1 FROM ranked WHERE rid = ?) AND (SELECT rn + 1 FROM ranked WHERE rid = ?) " +
			"ORDER BY ranked.rn ASC LIMIT ? OFFSET ?"
		dataArgs = append(dataArgs, orderArgs...)
		dataArgs = append(dataArgs, string(*filter.AdjacentTo), string(*filter.AdjacentTo), filter.Limit, filter.Offset)
		// The count query above counted the candidate set; the page total
		// is the number of items returned by the neighbour window.
		rows, err := s.ex.QueryContext(ctx, dataQuery, dataArgs...)
		if err != nil {
			return storage.ItemPage{}, fmt.Errorf("sqlite: querying adjacent items: %w", err)
		}
		defer rows.Close()
		var items []storage.Item
		for rows.Next() {
			item, err := scanItem(rows)
			if err != nil {
				return storage.ItemPage{}, fmt.Errorf("sqlite: scanning item row: %w", err)
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return storage.ItemPage{}, fmt.Errorf("sqlite: iterating item rows: %w", err)
		}
		return storage.ItemPage{Items: items, TotalCount: len(items), Offset: filter.Offset}, nil
	}

	dataQuery = "SELECT " + itemColumns + " FROM items " + joinSQL + " " + whereSQL + " " + orderBy + " LIMIT ? OFFSET ?"
	dataArgs = append(dataArgs, orderArgs...)
	dataArgs = append(dataArgs, filter.Limit, filter.Offset)

	rows, err := s.ex.QueryContext(ctx, dataQuery, dataArgs...)
	if err != nil {
		return storage.ItemPage{}, fmt.Errorf("sqlite: querying items: %w", err)
	}
	defer rows.Close()

	var items []storage.Item
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return storage.ItemPage{}, fmt.Errorf("sqlite: scanning item row: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return storage.ItemPage{}, fmt.Errorf("sqlite: iterating item rows: %w", err)
	}

	return storage.ItemPage{Items: items, TotalCount: total, Offset: filter.Offset}, nil
}

// sqliteAggregateTimeLayout is the format modernc.org/sqlite writes a bound
// time.Time parameter as (conn.go's formatTime, which defaults to
// t.String() — this driver isn't configured with an explicit
// _time_format DSN param, store.go's DSN). A plain column selection
// (itemColumns/scanItem) never needs this: the driver auto-converts a
// column with a TIMESTAMP decltype straight to a time.Time value. An
// aggregate like MAX(date_created) has no decltype, though, so the driver
// hands the raw stored text back unconverted instead — parseAggregateTime
// is that missing conversion step, done explicitly.
const sqliteAggregateTimeLayout = "2006-01-02 15:04:05.999999999 -0700 MST"

// parseAggregateTime parses raw (sqliteAggregateTimeLayout's format) back
// into a time.Time. Every DateCreated this project writes goes through
// time.Now().UTC() (UpsertItem's own zero-value default, item.go, and
// every explicit caller — internal/scan/scan.go, cmd/devseed), so in
// practice raw is always the "+0000 UTC" shape and carries no monotonic
// reading. The "m=" strip below is defense in depth, not load-bearing
// today: .UTC() already strips a time.Time's monotonic clock reading
// before formatTime ever sees it (a bare, non-UTC time.Now() does carry
// one, which t.String() appends as a trailing " m=+<seconds>" this
// layout doesn't otherwise account for) — matching the driver's own read
// path for a plain time.Time column (parseTimeString, conn.go), which
// strips the identical suffix before parsing.
func parseAggregateTime(raw string) (time.Time, error) {
	if i := strings.Index(raw, "m="); i > 0 {
		raw = strings.TrimSpace(raw[:i])
	}
	return time.Parse(sqliteAggregateTimeLayout, raw)
}

// QuerySeriesLatestActivity implements storage.ItemStore's method of the
// same name: a GROUP BY series_id aggregate ranking distinct series by
// their own MAX(date_created), rather than QueryItems' per-item ranking —
// see storage.SeriesActivity's doc comment for why the two aren't
// interchangeable for GET /Items/Latest's grouping.
func (s *Store) QuerySeriesLatestActivity(ctx context.Context, libraryID storage.LibraryID, itemTypes []storage.ItemType, limit int) ([]storage.SeriesActivity, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("sqlite: QuerySeriesLatestActivity: limit must be > 0, got %d", limit)
	}

	wheres := []string{"items.library_id = ?", "items.series_id IS NOT NULL"}
	args := []any{string(libraryID)}

	if len(itemTypes) > 0 {
		ph := make([]string, len(itemTypes))
		for i, t := range itemTypes {
			ph[i] = "?"
			args = append(args, string(t))
		}
		wheres = append(wheres, "items.type IN ("+strings.Join(ph, ",")+")")
	}

	query := "SELECT items.series_id, MAX(items.date_created) AS latest FROM items WHERE " +
		strings.Join(wheres, " AND ") +
		" GROUP BY items.series_id ORDER BY latest DESC, items.series_id ASC LIMIT ?"
	args = append(args, limit)

	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying series latest activity: %w", err)
	}
	defer rows.Close()

	var out []storage.SeriesActivity
	for rows.Next() {
		var seriesID, latestRaw string
		if err := rows.Scan(&seriesID, &latestRaw); err != nil {
			return nil, fmt.Errorf("sqlite: scanning series activity row: %w", err)
		}
		latest, err := parseAggregateTime(latestRaw)
		if err != nil {
			return nil, fmt.Errorf("sqlite: parsing series activity timestamp %q: %w", latestRaw, err)
		}
		out = append(out, storage.SeriesActivity{SeriesID: storage.ItemID(seriesID), Latest: latest})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating series activity rows: %w", err)
	}
	return out, nil
}

// SeriesRecentItems answers several series' trailing windows in one statement:
// a VALUES list of (series, since) joined to items, with a per-series row
// number so perSeriesLimit still caps each series independently. Bounding by
// the series list (not by a global date) is what keeps a bulk import from
// pushing another series' rows out of the answer.
func (s *Store) SeriesRecentItems(ctx context.Context, windows []storage.SeriesWindow, itemTypes []storage.ItemType, perSeriesLimit int) (map[storage.ItemID][]storage.Item, error) {
	if len(windows) == 0 {
		return map[storage.ItemID][]storage.Item{}, nil
	}
	if perSeriesLimit <= 0 {
		return nil, fmt.Errorf("sqlite: SeriesRecentItems: perSeriesLimit must be > 0, got %d", perSeriesLimit)
	}

	var b strings.Builder
	b.WriteString("WITH w(series_id, since) AS (VALUES ")
	args := make([]any, 0, len(windows)*2+len(itemTypes)+1)
	for i, w := range windows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("(?, ?)")
		args = append(args, string(w.SeriesID), w.Since.UTC().String())
	}
	b.WriteString("), picked AS (SELECT ")
	b.WriteString(itemColumns)
	b.WriteString(", ROW_NUMBER() OVER (PARTITION BY items.series_id ORDER BY items.date_created DESC, items.id ASC) AS rn")
	b.WriteString(" FROM items JOIN w ON w.series_id = items.series_id WHERE items.date_created >= w.since AND items.extra_type = ''")
	if len(itemTypes) > 0 {
		ph := make([]string, len(itemTypes))
		for i, t := range itemTypes {
			ph[i] = "?"
			args = append(args, string(t))
		}
		b.WriteString(" AND items.type IN (" + strings.Join(ph, ",") + ")")
	}
	b.WriteString(") SELECT ")
	b.WriteString(itemColumns)
	b.WriteString(" FROM picked AS items WHERE items.rn <= ?")
	b.WriteString(" ORDER BY items.series_id ASC, items.date_created DESC, items.id ASC")
	args = append(args, perSeriesLimit)

	rows, err := s.ex.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying series windows: %w", err)
	}
	defer rows.Close()

	out := make(map[storage.ItemID][]storage.Item, len(windows))
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		if it.SeriesID == nil {
			continue
		}
		out[*it.SeriesID] = append(out[*it.SeriesID], it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating series windows: %w", err)
	}
	return out, nil
}

// ChildItemCounts counts direct children of one item type for several parents
// in one grouped statement — the batched form of the count QueryItems used to
// answer one parent at a time.
func (s *Store) ChildItemCounts(ctx context.Context, parentIDs []storage.ItemID, itemType storage.ItemType) (map[storage.ItemID]int, error) {
	if len(parentIDs) == 0 {
		return map[storage.ItemID]int{}, nil
	}
	args := make([]any, 0, len(parentIDs)+1)
	for _, id := range parentIDs {
		args = append(args, string(id))
	}
	args = append(args, string(itemType))
	query := "SELECT items.parent_id, COUNT(*) FROM items WHERE items.parent_id IN (" +
		sqlPlaceholders(len(parentIDs)) + ") AND items.type = ? AND items.extra_type = '' GROUP BY items.parent_id"

	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: counting children: %w", err)
	}
	defer rows.Close()

	out := make(map[storage.ItemID]int, len(parentIDs))
	for rows.Next() {
		var parentID string
		var n int
		if err := rows.Scan(&parentID, &n); err != nil {
			return nil, fmt.Errorf("sqlite: scanning child count: %w", err)
		}
		out[storage.ItemID(parentID)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating child counts: %w", err)
	}
	return out, nil
}

func (s *Store) QueryRelations(ctx context.Context, itemID storage.ItemID, kind string, asParent bool) ([]storage.ItemRelation, error) {
	col := "parent_id"
	if !asParent {
		col = "child_id"
	}

	query := `SELECT id, parent_id, child_id, kind, sort_index FROM item_relations WHERE ` + col + ` = ?`
	args := []any{string(itemID)}
	if kind != "" {
		query += " AND kind = ?"
		args = append(args, kind)
	}
	query += " ORDER BY sort_index ASC"

	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying relations for item %q: %w", itemID, err)
	}
	defer rows.Close()

	var rels []storage.ItemRelation
	for rows.Next() {
		var rel storage.ItemRelation
		var id, parentID, childID, k string
		if err := rows.Scan(&id, &parentID, &childID, &k, &rel.SortIndex); err != nil {
			return nil, fmt.Errorf("sqlite: scanning relation row: %w", err)
		}
		rel.ID = storage.ItemRelationID(id)
		rel.ParentID = storage.ItemID(parentID)
		rel.ChildID = storage.ItemID(childID)
		rel.Kind = k
		rels = append(rels, rel)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: iterating relation rows: %w", err)
	}
	return rels, nil
}

func (s *Store) UpsertRelation(ctx context.Context, rel storage.ItemRelation) error {
	if rel.ID == "" {
		rel.ID = storage.ItemRelationID(newID())
	}

	const query = `INSERT INTO item_relations (id, parent_id, child_id, kind, sort_index) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET parent_id=excluded.parent_id, child_id=excluded.child_id, kind=excluded.kind, sort_index=excluded.sort_index`

	if _, err := s.exec(ctx, query, string(rel.ID), string(rel.ParentID), string(rel.ChildID), rel.Kind, rel.SortIndex); err != nil {
		return fmt.Errorf("sqlite: upserting relation %q: %w", rel.ID, err)
	}
	return nil
}

func (s *Store) DeleteRelation(ctx context.Context, id storage.ItemRelationID) error {
	if _, err := s.exec(ctx, `DELETE FROM item_relations WHERE id = ?`, string(id)); err != nil {
		return fmt.Errorf("sqlite: deleting relation %q: %w", id, err)
	}
	return nil
}

// SeriesWatchStates implements storage.ItemStore's method of the same name: one
// grouped query answers the episode and unwatched tallies of every series asked
// for, instead of a query per episode.
func (s *Store) SeriesWatchStates(ctx context.Context, userID storage.UserID, seriesIDs []storage.ItemID) (map[storage.ItemID]storage.SeriesWatchState, error) {
	out := make(map[storage.ItemID]storage.SeriesWatchState, len(seriesIDs))
	if len(seriesIDs) == 0 {
		return out, nil
	}
	ids := make([]any, 0, len(seriesIDs)+1)
	ids = append(ids, string(userID))
	for _, id := range seriesIDs {
		ids = append(ids, string(id))
	}
	rows, err := s.ex.QueryContext(ctx, `SELECT items.series_id, COUNT(*),
			SUM(CASE WHEN COALESCE(p.play_count, 0) <= 0 THEN 1 ELSE 0 END)
		FROM items
		LEFT JOIN playstates p ON p.item_id = items.id AND p.user_id = ?
		WHERE items.type = 'Episode' AND items.series_id IN (`+sqlPlaceholders(len(seriesIDs))+`)
		GROUP BY items.series_id`, ids...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: reading series watch states: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var state storage.SeriesWatchState
		if err := rows.Scan(&id, &state.Episodes, &state.Unwatched); err != nil {
			return nil, fmt.Errorf("sqlite: scanning a series watch state: %w", err)
		}
		out[storage.ItemID(id)] = state
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: reading series watch states: %w", err)
	}
	return out, nil
}

// ActiveSeries implements storage.ItemStore's method of the same name.
func (s *Store) ActiveSeries(ctx context.Context, userID storage.UserID, libraryIDs []storage.LibraryID, limit int) ([]storage.ItemID, error) {
	args := []any{string(userID)}
	where := "items.type = 'Episode' AND items.series_id IS NOT NULL AND p.play_count > 0"
	if len(libraryIDs) > 0 {
		ids := make([]any, 0, len(libraryIDs))
		for _, id := range libraryIDs {
			ids = append(ids, string(id))
		}
		where += " AND items.library_id IN (" + sqlPlaceholders(len(ids)) + ")"
		args = append(args, ids...)
	}
	query := `SELECT DISTINCT items.series_id FROM items
		JOIN playstates p ON p.item_id = items.id AND p.user_id = ?
		WHERE ` + where
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: reading the series with play activity: %w", err)
	}
	defer rows.Close()
	var out []storage.ItemID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("sqlite: scanning a series with play activity: %w", err)
		}
		out = append(out, storage.ItemID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: reading the series with play activity: %w", err)
	}
	return out, nil
}
