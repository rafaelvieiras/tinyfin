package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// searchRow is one ranked row of one side of the search-hints answer: its
// source ("i" for a media item, the named kind otherwise), what the source
// refers to, and the two keys the two sides are merged by — the relevance rank
// (searchRankSQL) and the sort name, compared byte-wise (search.hints.R5).
type searchRow struct {
	src, ref, sk string
	rk           int
}

// sortSearchRows orders rows the way search.hints.R5 does, then by reference so
// the order is total: no two rows of a page share a rank and a sort name.
func sortSearchRows(rows []searchRow) {
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.rk != b.rk {
			return a.rk < b.rk
		}
		if a.sk != b.sk {
			return a.sk < b.sk
		}
		return a.ref < b.ref
	})
}

// searchItemsByID resolves the media references of a page in one statement per
// chunk of ids. One GetItem per hit made the cost of a page follow its length
// for no reason, and QueryItems was not usable here because it also counts what
// it selected — a second scan of the same rows for a number nothing reads.
func (s *Store) searchItemsByID(ctx context.Context, ids []storage.ItemID) (map[storage.ItemID]storage.Item, error) {
	out := make(map[storage.ItemID]storage.Item, len(ids))
	const chunk = 500
	for start := 0; start < len(ids); start += chunk {
		part := ids[start:]
		if len(part) > chunk {
			part = part[:chunk]
		}
		args := make([]any, len(part))
		for i, id := range part {
			args[i] = string(id)
		}
		rows, err := s.ex.QueryContext(ctx,
			"SELECT "+itemColumns+" FROM items WHERE items.id IN ("+sqlPlaceholders(len(part))+")", args...)
		if err != nil {
			return nil, fmt.Errorf("sqlite: loading search hits: %w", err)
		}
		for rows.Next() {
			it, err := scanItem(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("sqlite: loading search hits: %w", err)
			}
			out[it.ID] = it
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("sqlite: loading search hits: %w", err)
		}
		rows.Close()
	}
	return out, nil
}

// SearchHints ranks media items and names against a term. The result is the
// union of the media items of q.Items that match and, for each requested
// kind, the distinct names carried by the items of q.Items (item types
// cleared) that match, ordered by relevance (searchRankSQL), then by sort
// name (binary comparison).
//
// The two sides are ranked apart and merged here, and with a Limit each side is
// cut to it before the merge: a row past position Limit of one side's ordering
// cannot be among the first Limit of the union, so neither side has to rank
// what the page cannot show. That is where the cost of a term that matches most
// of the catalog went — searching `a` on a 22 545-item, 62 123-name snapshot
// spent ~880 ms aggregating every matched name over its carriers for a page of
// twenty. The names side cannot be cut before its carriers are resolved (a name
// only visible items do not carry is not a hit), so it is cut by walking the
// candidate names in order and resolving a window of them: searchNamedHints.
func (s *Store) SearchHints(ctx context.Context, q storage.SearchQuery) (storage.SearchPage, error) {
	return s.searchHints(ctx, q, true)
}

// searchHints is SearchHints with the rank-class walk switchable: walk=false
// evaluates the media and the names sides in one statement each, which is what
// this answered before the classes were walked (issue #121). The differential
// test asks both forms the same questions and compares the answers, so a cost
// change cannot quietly change what a search returns.
func (s *Store) searchHints(ctx context.Context, q storage.SearchQuery, walk bool) (storage.SearchPage, error) {
	term := storage.SearchKey(q.Term)
	if term == "" {
		return storage.SearchPage{}, nil
	}
	sortTerm := storage.SortSearchKey(q.Term)
	mediaSQL, mediaArgs, hasMedia := searchMediaSQL(q, term, sortTerm)

	if q.Limit < 0 {
		// the documented "count without returning rows" form (storage.SearchQuery)
		page := storage.SearchPage{}
		if hasMedia {
			n, err := s.countSearchRows(ctx, "SELECT COUNT(*) FROM ("+mediaSQL+")", mediaArgs)
			if err != nil {
				return storage.SearchPage{}, err
			}
			page.Total += n
		}
		if namedSQL, namedArgs := searchNamedSQL(q, term, namedClassAll, "", "", -1, 0); namedSQL != "" {
			// A candidate whose every carrier is out of scope resolves to no
			// name, and it is not a hit.
			n, err := s.countSearchRows(ctx, "SELECT COUNT(*) FROM ("+namedSQL+") WHERE ref IS NOT NULL", namedArgs)
			if err != nil {
				return storage.SearchPage{}, err
			}
			page.Total += n
		}
		return page, nil
	}

	var rows []searchRow
	if hasMedia {
		if walk && q.Limit > 0 {
			media, err := s.searchMediaClassRows(ctx, q, term, q.Limit)
			if err != nil {
				return storage.SearchPage{}, err
			}
			rows = append(rows, media...)
		} else {
			args := mediaArgs
			if q.Limit > 0 {
				mediaSQL += " LIMIT ?"
				args = append(append([]any{}, mediaArgs...), q.Limit)
			}
			media, err := s.searchRows(ctx, mediaSQL, args)
			if err != nil {
				return storage.SearchPage{}, err
			}
			rows = append(rows, media...)
		}
	}
	named, err := s.searchNamedHints(ctx, q, term, q.Limit, walk)
	if err != nil {
		return storage.SearchPage{}, err
	}
	rows = append(rows, named...)
	sortSearchRows(rows)

	page := storage.SearchPage{}
	if q.Limit > 0 && len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	page.Total = len(rows)
	if q.Limit <= 0 {
		// Without a Limit the total is every match, so the offset skips from
		// all of them; with one the caller skips from the rows the limit kept.
		if q.Offset > 0 {
			if q.Offset > len(rows) {
				rows = nil
			} else {
				rows = rows[q.Offset:]
			}
		}
	}
	// The media hits are resolved in one statement: one GetItem per returned
	// hit made the cost of a page follow its length for no reason.
	mediaIDs := make([]storage.ItemID, 0, len(rows))
	for _, r := range rows {
		if r.src == "i" {
			mediaIDs = append(mediaIDs, storage.ItemID(r.ref))
		}
	}
	items, err := s.searchItemsByID(ctx, mediaIDs)
	if err != nil {
		return storage.SearchPage{}, err
	}
	for _, r := range rows {
		if r.src == "i" {
			it, ok := items[storage.ItemID(r.ref)]
			if !ok {
				continue
			}
			page.Hits = append(page.Hits, storage.SearchHit{Item: &it})
			continue
		}
		kind := storage.NamedKind(r.src)
		page.Hits = append(page.Hits, storage.SearchHit{Named: &storage.NamedRef{Kind: kind, Name: r.ref, ID: storage.NamedID(kind, r.ref)}})
	}
	return page, nil
}

// searchPrefixUpper answers the exclusive upper bound of the range of stored
// keys that start with term, and false when there is none: term is a folded key
// (storage.SearchKey), so it is valid UTF-8, and incrementing its last rune
// gives the first key that sorts after every key term is a prefix of. A term
// ending in the largest rune has no such key, and the walk falls back to the
// substring test.
func searchPrefixUpper(term string) (string, bool) {
	r, size := utf8.DecodeLastRuneInString(term)
	if r == utf8.MaxRune {
		return "", false
	}
	return term[:len(term)-size] + string(r+1), true
}

// searchMediaClassRows answers the media side of a page by rank class: the two
// classes an index can serve — exact and prefix, which are one range on the
// stored name key — run first, and the substring classes run only if that range
// did not fill the page (issue #121).
//
// The classes are the rank's own cases (searchRankSQL), so a row belongs to
// exactly one of them and walking them in rank order produces the order the
// single statement produced: what changes is that a term whose prefix already
// fills the page never runs the substring test over the whole match set.
func (s *Store) searchMediaClassRows(ctx context.Context, q storage.SearchQuery, term string, limit int) ([]searchRow, error) {
	sortTerm := storage.SortSearchKey(q.Term)
	upper, ok := searchPrefixUpper(term)
	if !ok {
		query, args, ok := searchMediaSQL(q, term, sortTerm)
		if !ok {
			return nil, nil
		}
		query += " LIMIT ?"
		return s.searchRows(ctx, query, append(args, limit))
	}
	prefixSQL, prefixArgs, ok := searchMediaSQLClass(q, term, "items.name_key >= ? AND items.name_key < ?", []any{term, upper}, "idx_items_name_key")
	if !ok {
		return nil, nil
	}
	rows, err := s.searchRows(ctx, prefixSQL+" LIMIT ?", append(prefixArgs, limit))
	if err != nil {
		return nil, err
	}
	if len(rows) >= limit {
		return rows, nil
	}
	// Everything the range did not answer: the word-end class, the season and
	// episode class and the rest, in one statement with the substring test it
	// has always used.
	restPred := searchMediaMatchSQL + " AND NOT (items.name_key >= ? AND items.name_key < ?)"
	restSQL, restArgs, ok := searchMediaSQLWhere(q, term, restPred, []any{term, sortTerm, term, term, upper})
	if !ok {
		return rows, nil
	}
	rest, err := s.searchRows(ctx, restSQL+" LIMIT ?", append(restArgs, limit-len(rows)))
	if err != nil {
		return nil, err
	}
	return append(rows, rest...), nil
}

// searchMediaMatchSQL is the substring test that decides whether a media item
// matches the term at all: the stored name key, the sort name and the stored
// original title, the three the rank reads.
const searchMediaMatchSQL = "(instr(items.name_key, ?) > 0 OR instr(items.sort_name, ?) > 0 OR instr(items.original_title_key, ?) > 0)"

// countSearchRows answers how many rows a side's ranked query returns.
func (s *Store) countSearchRows(ctx context.Context, query string, args []any) (int, error) {
	var n int
	if err := s.ex.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("sqlite: counting search hits: %w", err)
	}
	return n, nil
}

// searchRows runs one side's ranked query and reads its rows.
func (s *Store) searchRows(ctx context.Context, query string, args []any) ([]searchRow, error) {
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying search hits: %w", err)
	}
	defer rows.Close()
	var out []searchRow
	for rows.Next() {
		var r searchRow
		if err := rows.Scan(&r.src, &r.ref, &r.rk, &r.sk); err != nil {
			return nil, fmt.Errorf("sqlite: querying search hits: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: querying search hits: %w", err)
	}
	return out, nil
}

// searchMediaSQL builds the media side of the hints answer: the items of
// q.Items that match the term, ranked and ordered. Both ordering keys come from
// the item row itself — the rank folds a stored key (migration 0067), the sort
// name is a column — so SQLite can order and cut this side in one pass, before
// anything is resolved.
//
// ok is false when the request leaves media out or the filter matches nothing,
// which is not an error: the names side still answers.
func searchMediaSQL(q storage.SearchQuery, term, sortTerm string) (query string, args []any, ok bool) {
	return searchMediaSQLWhere(q, term, searchMediaMatchSQL, []any{term, sortTerm, term})
}

// searchMediaSQLWhere builds the media side of the hints answer for one class of
// the rank: cond is the class's predicate, whose bind values are condArgs, and
// the rows come back ordered and ranked exactly as the union is ordered, so a
// walk over the classes concatenates into that order.
func searchMediaSQLWhere(q storage.SearchQuery, term, cond string, condArgs []any) (query string, args []any, ok bool) {
	return searchMediaSQLClass(q, term, cond, condArgs, "")
}

// searchMediaSQLClass is searchMediaSQLWhere with an index named for the items
// table. The prefix class asks for idx_items_name_key by name: the range on the
// stored key is the only thing that makes that statement read a handful of rows
// instead of the catalog, and with a scope that filters by library the planner
// otherwise picks the library index and applies the range to every row it scans
// (issue #129 follow-up: a page of ten hints for a term the range cannot fill
// cost two scans of the catalog, one for the range and one for the rest).
func searchMediaSQLClass(q storage.SearchQuery, term, cond string, condArgs []any, indexedBy string) (query string, args []any, ok bool) {
	if q.NoMedia {
		return "", nil, false
	}
	parts, empty := buildItemParts(q.Items)
	if empty {
		return "", nil, false
	}
	// The rank folds the name; that fold is the stored column the predicate
	// already reads (migration 0067), so it costs the same as reading the
	// column instead of a Go call per row.
	rank, rankArgs := searchRankSQL("items.name_key", "items.type", term)
	where := parts.whereSQL
	if where == "" {
		where = "WHERE " + cond
	} else {
		where += " AND " + cond
	}
	from := "FROM items "
	if indexedBy != "" {
		from = "FROM items INDEXED BY " + indexedBy + " "
	}
	query = "SELECT 'i' AS src, items.id AS ref, " + rank + " AS rk, items.sort_name AS sk " +
		from + parts.joinSQL + " " + where + " ORDER BY rk, sk, ref"
	args = append(args, rankArgs...)
	args = append(args, parts.args...)
	args = append(args, condArgs...)
	return query, args, true
}

// namedClass is which rank classes a names-side pass asks for: the whole match
// set, the classes an index can serve (exact and prefix, one range on the stored
// search key), or everything the range did not answer.
type namedClass int

const (
	namedClassAll namedClass = iota
	namedClassPrefix
	namedClassRest
)

// searchNamedSQL builds the names side of the hints answer: one row per
// spelling of each requested kind that matches the term, with the spelling the
// caller may see of that name (NULL when no visible item carries it) and the
// two ordering keys. limit < 0 reads every candidate; limit 0 reads none.
//
// The order is what makes a window exact: (rank, sort key, spelling, kind),
// where a row's sort key is the sort name its kind reports — the lower-cased
// name for genres and studios, the name as written for a person when the caller
// keeps the case. A name's reported sort key is never smaller than the sort key
// of any spelling of it, so a spelling past the window sorts no earlier than
// the window's last row, and no name the window did not reach can rank ahead of
// a page the last row already ranks behind.
func searchNamedSQL(q storage.SearchQuery, term string, class namedClass, lo, hi string, limit, offset int) (query string, args []any) {
	var kinds []any
	var inKinds []string
	for _, kind := range q.Kinds {
		if _, ok := carrierFor(kind); !ok || kind == storage.NamedYear {
			continue
		}
		kinds = append(kinds, string(kind))
		inKinds = append(inKinds, "?")
	}
	if len(kinds) == 0 {
		return "", nil
	}
	scope := q.Items
	scope.ItemTypes = nil
	scope.NameContains = ""
	// The carriers are the visible items of q.Items with its item types
	// cleared: the type list narrows the media side, never a name
	// (search.hints.R4).
	parts, empty := buildItemParts(scope)
	if empty {
		return "", nil
	}
	sortKeyRow := "lower(name)"
	sortKeyRef := "lower(ref)"
	if q.KeepPersonCase {
		// A person's sort name is the name as written (search.hints.R5).
		sortKeyRow = "CASE WHEN kind = 'Person' THEN name ELSE lower(name) END"
		sortKeyRef = "CASE WHEN kind = 'Person' THEN ref ELSE lower(ref) END"
	}
	// The rank's type test is dead for a name — no name is a season or an
	// episode — so it is passed NULL and the ranking stays in one place.
	rank, rankArgs := searchRankSQL("search_key", "NULL", term)
	where := ""
	if parts.whereSQL != "" {
		where = " AND " + strings.TrimPrefix(parts.whereSQL, "WHERE ")
	}
	match := "instr(search_key, ?) > 0"
	matchArgs := []any{term}
	switch class {
	case namedClassPrefix:
		// The exact and the prefix classes are one range on the stored key,
		// which is the only part of this side an index can answer.
		match = "search_key >= ? AND search_key < ?"
		matchArgs = []any{lo, hi}
	case namedClassRest:
		match += " AND NOT (search_key >= ? AND search_key < ?)"
		matchArgs = append(matchArgs, lo, hi)
	}
	query = "WITH w AS (" +
		"SELECT kind AS kind, lower(name) AS k, name AS name, " + sortKeyRow + " AS skr, " + rank + " AS rk " +
		"FROM named_items WHERE " + match + " AND +kind IN (" + strings.Join(inKinds, ",") + ") " +
		"ORDER BY rk, skr, name, kind LIMIT ? OFFSET ?" +
		"), r AS (" +
		"SELECT kind, k, name, skr, rk, (SELECT MIN(v.name) FROM (SELECT inm.name AS name FROM item_names inm " +
		"JOIN items ON items.id = inm.item_id " + parts.joinSQL + " " +
		"WHERE inm.kind = w.kind AND inm.name_lower = w.k" + where + ") v) AS ref " +
		"FROM w" +
		") " +
		"SELECT kind, k, name, skr, rk, ref, " + sortKeyRef + " AS sk FROM r"
	// the placeholders in the order they appear in the statement: the rank (in
	// the window's select list), the name test, the kinds, the window, then the
	// carriers' joins and where (inside the scalar subquery)
	args = append(args, rankArgs...)
	args = append(args, matchArgs...)
	args = append(args, kinds...)
	args = append(args, limit, offset)
	args = append(args, parts.args...)
	return query, args
}

// namedWindowRow is one row of the names walk: a spelling of a name of a kind,
// the key that name is grouped by (its lower-cased form), the ones the answer
// is ranked by, and the spelling the caller may see of that name.
type namedWindowRow struct {
	kind, k, name, skr string
	rk                 int
	ref, sk            sql.NullString
}

// searchNamedHints returns the names side of a page: the distinct names of
// every requested kind carried by an item the caller may see, ranked.
//
// With a limit the names are walked in their ranking order and only a window of
// the candidate names is resolved against the carriers at a time, because a
// name is a hit only if a visible item carries it — the page cannot be cut
// before that join, but a window of candidates can. The window holds twice the
// page so the handful of names only invisible items carry does not force a
// second walk; it doubles when one is needed, and when a window yields nothing
// at all the pass runs untruncated, because it is then visibility and not the
// window that decides the page.
//
// With walk the candidates are asked for class by class: the exact and prefix
// classes come from a range on the stored search key, and the substring classes
// only run when that range did not fill a window (issue #121). The classes are
// contiguous blocks of the ranking order, so walking them in turn is the order
// one statement produced.
func (s *Store) searchNamedHints(ctx context.Context, q storage.SearchQuery, term string, want int, walk bool) ([]searchRow, error) {
	segments := []namedSegment{{class: namedClassAll}}
	if walk && want > 0 {
		if upper, ok := searchPrefixUpper(term); ok {
			segments = []namedSegment{{class: namedClassPrefix, lo: term, hi: upper}, {class: namedClassRest, lo: term, hi: upper}}
		}
	}
	seen := make(map[string]bool)
	var kept []searchRow
walk:
	for _, seg := range segments {
		window := -1
		if want > 0 {
			window = 2*want + 8
		}
		offset := 0
		for {
			query, args := searchNamedSQL(q, term, seg.class, seg.lo, seg.hi, window, offset)
			if query == "" {
				return nil, nil
			}
			rows, err := s.searchNamedWindow(ctx, query, args)
			if err != nil {
				return nil, err
			}
			added := 0
			for _, r := range rows {
				key := r.kind + "\x00" + r.k
				if seen[key] {
					// the window is walked in an order where the first spelling
					// of a name seen is the one the catalog spells it with
					continue
				}
				seen[key] = true
				if !r.ref.Valid {
					continue
				}
				added++
				kept = append(kept, searchRow{src: r.kind, ref: r.ref.String, sk: r.sk.String, rk: r.rk})
			}
			if window < 0 || len(rows) < window {
				// this class is exhausted
				break
			}
			if len(kept) >= want {
				sortSearchRows(kept)
				// Every name past the window sorts no earlier than the window's
				// last row, so once that row ranks behind the page, the page is
				// decided — and so are the classes after this one, which rank
				// no earlier.
				last, cut := rows[len(rows)-1], kept[want-1]
				if last.rk > cut.rk || (last.rk == cut.rk && last.skr > cut.sk) {
					break walk
				}
			}
			if added == 0 {
				window, offset = -1, 0
				continue
			}
			offset += window
			window *= 2
		}
	}
	sortSearchRows(kept)
	if want > 0 && len(kept) > want {
		kept = kept[:want]
	}
	return kept, nil
}

// namedSegment is one class of the names walk and, for the classes an index
// serves, the range of stored keys it covers.
type namedSegment struct {
	class  namedClass
	lo, hi string
}

// searchNamedWindow runs one window of the names walk. The rows are put back in
// the window's order here: the statement's outer query only adds the reported
// spelling and the sort key, and SQLite does not promise to keep the order of a
// subquery once it is not the only source of the answer.
func (s *Store) searchNamedWindow(ctx context.Context, query string, args []any) ([]namedWindowRow, error) {
	rows, err := s.ex.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: querying search hints: %w", err)
	}
	defer rows.Close()
	var out []namedWindowRow
	for rows.Next() {
		var r namedWindowRow
		if err := rows.Scan(&r.kind, &r.k, &r.name, &r.skr, &r.rk, &r.ref, &r.sk); err != nil {
			return nil, fmt.Errorf("sqlite: querying search hints: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlite: querying search hints: %w", err)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.rk != b.rk {
			return a.rk < b.rk
		}
		if a.skr != b.skr {
			return a.skr < b.skr
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.kind < b.kind
	})
	return out, nil
}
