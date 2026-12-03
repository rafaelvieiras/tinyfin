package sqlite

import (
	"context"
	"fmt"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// searchRef is one row of the search union: its source ("i" for a media item,
// the named kind otherwise) and what the source refers to.
type searchRef struct{ src, ref string }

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
func (s *Store) SearchHints(ctx context.Context, q storage.SearchQuery) (storage.SearchPage, error) {
	term := storage.SearchKey(q.Term)
	if term == "" {
		return storage.SearchPage{}, nil
	}
	sortTerm := storage.SortSearchKey(q.Term)

	var selects []string
	var args []any

	if !q.NoMedia {
		parts, empty := buildItemParts(q.Items)
		if !empty {
			rank, rankArgs := searchRankSQL("search_key(items.name)", "items.type", term)
			where := parts.whereSQL
			// The folded keys are stored columns (migration 0067): the same
			// fold, without a Go call per row per column, which no index
			// could have served from a function.
			cond := "(instr(items.name_key, ?) > 0 OR instr(items.sort_name, ?) > 0 OR instr(items.original_title_key, ?) > 0)"
			if where == "" {
				where = "WHERE " + cond
			} else {
				where += " AND " + cond
			}
			selects = append(selects, "SELECT 'i' AS src, items.id AS ref, "+rank+" AS rk, items.sort_name AS sk "+
				"FROM items "+parts.joinSQL+" "+where)
			args = append(args, rankArgs...)
			args = append(args, parts.args...)
			args = append(args, term, sortTerm, term)
		}
	}

	scope := q.Items
	scope.ItemTypes = nil
	scope.NameContains = ""
	for _, kind := range q.Kinds {
		if _, ok := carrierFor(kind); !ok || kind == storage.NamedYear {
			continue
		}
		// A guard: when no name of this kind matches at all, the pass over
		// every item that carries one cannot find anything, and skipping it
		// turns a title search into work proportional to the matched names
		// instead of the catalog. named_items keeps the same spelling rule as
		// the group below (the smallest), so its stored key answers the same
		// question the pass would.
		var any bool
		if err := s.ex.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM named_items WHERE kind = ? AND instr(search_key, ?) > 0)`,
			string(kind), term).Scan(&any); err != nil {
			return storage.SearchPage{}, fmt.Errorf("sqlite: checking names for %q: %w", kind, err)
		}
		if !any {
			continue
		}
		parts, empty := buildItemParts(scope)
		if empty {
			continue
		}
		sk := "lower(nm)"
		if kind == storage.NamedPerson && q.KeepPersonCase {
			sk = "nm"
		}
		rank, rankArgs := searchRankSQL("search_key(nm)", "'"+string(kind)+"'", term)
		// The names that match are found in named_items, whose search_key is
		// a stored column, and only those are grouped over the items that
		// carry them. Grouping every name in the catalog (which is what the
		// union did when it scanned the carriers directly) cost 2.2 s on the
		// host that serves production; the matched set is a handful of rows.
		// CROSS JOIN is what makes SQLite keep that order of evaluation.
		//
		// The answer is unchanged: MIN() still picks the spelling the catalog
		// reports among the items the caller may see, and the group key is
		// still the lower-cased name.
		where := ""
		if parts.whereSQL != "" {
			where = " AND " + strings.TrimPrefix(parts.whereSQL, "WHERE ")
		}
		// The carriers come from item_names, whose primary key answers "which
		// visible items carry this name" directly: the names that match are
		// found in named_items (a dozen candidates out of 62 123 for a word
		// like "sil") and only their rows are visited. Grouping every name in
		// the catalog on every request is what the union did before
		// (migration 0068).
		//
		// CROSS JOIN keeps that order of evaluation. The answer is unchanged:
		// the group key is still lower(name), the reported spelling is still
		// the smallest one among the visible items, and the person case rule
		// is the same.
		selects = append(selects, "SELECT '"+string(kind)+"' AS src, nm AS ref, "+rank+" AS rk, "+sk+" AS sk "+
			"FROM (SELECT MIN(inm.name) AS nm "+
			"FROM (SELECT lower(name) AS k FROM named_items WHERE kind = ? AND instr(search_key, ?) > 0) m "+
			"CROSS JOIN item_names inm "+
			"JOIN items ON items.id = inm.item_id "+parts.joinSQL+" "+
			"WHERE inm.kind = ? AND inm.name_lower = m.k"+where+" GROUP BY m.k) "+
			"WHERE instr(search_key(nm), ?) > 0")
		args = append(args, rankArgs...)
		// order of the placeholders in the statement: the ranking first (it
		// is in the select list), then the derived table, then the carrier
		// kind, then the scope's joins and where, then the outer test
		args = append(args, string(kind), term, string(kind))
		args = append(args, parts.args...)
		args = append(args, term)
	}
	if len(selects) == 0 {
		return storage.SearchPage{}, nil
	}
	union := strings.Join(selects, " UNION ALL ")

	page := storage.SearchPage{}
	if q.Limit < 0 {
		// the documented "count without returning rows" form (storage.SearchQuery)
		if err := s.ex.QueryRowContext(ctx, "SELECT COUNT(*) FROM ("+union+")", args...).Scan(&page.Total); err != nil {
			return storage.SearchPage{}, fmt.Errorf("sqlite: counting search hits: %w", err)
		}
		return page, nil
	}
	// One execution, not two: the union is ranked once and its rows answer both
	// the page and the total. Running SELECT COUNT(*) over the same union first,
	// as this used to, paid for the whole scan (and the whole name aggregation)
	// twice per request — 237 ms against 2.2 s of name work on a 22 545-item
	// catalog, and the count was thrown away whenever a Limit was given
	// (search.hints.R9: the total counts what the limit kept).
	//
	// With a Limit the caller wants the first Limit results and counts those
	// (the handler then applies StartIndex to the kept rows), so the statement
	// stops at Limit and the total is what came back. Without one, the total is
	// every match, so the statement reads them all and the offset skips in Go.
	query := "SELECT src, ref FROM (" + union + ") ORDER BY rk, sk, ref"
	qargs := append([]any{}, args...)
	if q.Limit > 0 {
		query += " LIMIT ?"
		qargs = append(qargs, q.Limit)
	}
	rows, err := s.ex.QueryContext(ctx, query, qargs...)
	if err != nil {
		return storage.SearchPage{}, fmt.Errorf("sqlite: querying search hits: %w", err)
	}
	var hits []searchRef
	for rows.Next() {
		var h searchRef
		if err := rows.Scan(&h.src, &h.ref); err != nil {
			rows.Close()
			return storage.SearchPage{}, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return storage.SearchPage{}, err
	}
	rows.Close()
	if q.Limit <= 0 {
		page.Total = len(hits)
		if q.Offset > 0 {
			if q.Offset > len(hits) {
				hits = nil
			} else {
				hits = hits[q.Offset:]
			}
		}
	} else {
		page.Total = len(hits)
	}
	// The media hits are resolved in one statement: one GetItem per returned
	// hit made the cost of a page follow its length for no reason.
	mediaIDs := make([]storage.ItemID, 0, len(hits))
	for _, h := range hits {
		if h.src == "i" {
			mediaIDs = append(mediaIDs, storage.ItemID(h.ref))
		}
	}
	items, err := s.searchItemsByID(ctx, mediaIDs)
	if err != nil {
		return storage.SearchPage{}, err
	}
	for _, h := range hits {
		if h.src == "i" {
			it, ok := items[storage.ItemID(h.ref)]
			if !ok {
				continue
			}
			page.Hits = append(page.Hits, storage.SearchHit{Item: &it})
			continue
		}
		kind := storage.NamedKind(h.src)
		page.Hits = append(page.Hits, storage.SearchHit{Named: &storage.NamedRef{Kind: kind, Name: h.ref, ID: storage.NamedID(kind, h.ref)}})
	}
	return page, nil
}
