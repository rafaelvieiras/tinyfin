package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// searchClassFixture builds a catalog whose rows land in every class of the
// ranking (exact, prefix, word-end, season/episode, everything else), including
// the two shapes that only the substring test finds — a sort name and an
// original title whose name key does not match — and names carried only by an
// item the caller cannot see.
func searchClassFixture(t *testing.T) *Store {
	t.Helper()
	st := openTestStore(t)
	ctx := context.Background()
	for _, lib := range []storage.Library{
		{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies},
		{ID: "other", Name: "Other", CollectionType: storage.CollectionTypeMovies},
	} {
		if err := st.UpsertLibrary(ctx, lib); err != nil {
			t.Fatal(err)
		}
	}
	items := []storage.Item{
		// rank 0 — the key is the term
		{ID: "i-exact", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "a", SortName: "a", Genres: []string{"action"}},
		// rank 1 — the key starts with it, several so the page can cut inside the class
		{ID: "i-prefix-1", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Abba", SortName: "abba", Genres: []string{"Action"}},
		{ID: "i-prefix-2", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Abismo", SortName: "abismo"},
		{ID: "i-prefix-3", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Ação", SortName: "acao"},
		// rank 2 — the term ends a word inside the key
		{ID: "i-wordend", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "K a", SortName: "k a", Genres: []string{"k a"}},
		// rank 4 — a substring, not a prefix and not a word end
		{ID: "i-inside", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Zab", SortName: "zab", Genres: []string{"Zab"}},
		// rank 3 — the same shape, but a Season or an Episode
		{ID: "i-episode", Type: storage.ItemTypeEpisode, LibraryID: "lib", Name: "Zab", SortName: "zab"},
		// rank 4 — the key has no term at all: the sort name does
		{ID: "i-sortname", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Rio", SortName: "aaa rio"},
		// rank 4 — neither key has it: the original title does
		{ID: "i-original", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Rio", OriginalTitle: "Caa"},
		// invisible to a scoped caller: carries a name of its own
		{ID: "i-other", Type: storage.ItemTypeMovie, LibraryID: "other", Name: "Aaaa outro", SortName: "aaaa outro", Genres: []string{"Avulso"}},
	}
	for _, it := range items {
		if err := st.UpsertItem(ctx, it); err != nil {
			t.Fatalf("UpsertItem %s: %v", it.ID, err)
		}
	}
	return st
}

// hitKey names one hit the way a comparison can compare it: a media hit by its
// id, a named hit by its kind and name.
func hitKey(h storage.SearchHit) string {
	if h.Item != nil {
		return "item:" + string(h.Item.ID)
	}
	if h.Named != nil {
		return "named:" + string(h.Named.Kind) + ":" + h.Named.Name
	}
	return "empty"
}

// TestSearchHintsClassWalkMatchesTheSingleStatement is the differential #121
// asked for: the rank-class walk and the single statement it replaced are asked
// the same questions and must answer identically — same hits, same order, same
// total — across terms, limits, kind sets and scopes. The single statement is
// the code path that shipped before the walk, kept callable for this.
func TestSearchHintsClassWalkMatchesTheSingleStatement(t *testing.T) {
	st := searchClassFixture(t)
	ctx := context.Background()
	libID := storage.LibraryID("lib")
	terms := []string{"a", "aa", "ab", "ac", "act", "zab", "k a", "zzz", "A", "ação", "zzzz"}
	limits := []int{0, 1, 2, 3, 5, 50, -1}
	kindSets := [][]storage.NamedKind{
		nil,
		{storage.NamedGenre},
		{storage.NamedGenre, storage.NamedPerson, storage.NamedStudio},
	}
	filters := map[string]storage.ItemFilter{
		"global": {},
		"scoped": {LibraryID: &libID},
	}
	for filterName, filter := range filters {
		for _, term := range terms {
			for _, kinds := range kindSets {
				for _, limit := range limits {
					for _, keepCase := range []bool{false, true} {
						q := storage.SearchQuery{Items: filter, Term: term, Kinds: kinds, KeepPersonCase: keepCase, Limit: limit}
						walked, err := st.searchHints(ctx, q, true)
						if err != nil {
							t.Fatalf("%s %q kinds=%v limit=%d: walk: %v", filterName, term, kinds, limit, err)
						}
						plain, err := st.searchHints(ctx, q, false)
						if err != nil {
							t.Fatalf("%s %q kinds=%v limit=%d: single: %v", filterName, term, kinds, limit, err)
						}
						if walked.Total != plain.Total {
							t.Fatalf("%s %q kinds=%v limit=%d keepCase=%v: total %d, single statement %d",
								filterName, term, kinds, limit, keepCase, walked.Total, plain.Total)
						}
						if len(walked.Hits) != len(plain.Hits) {
							t.Fatalf("%s %q kinds=%v limit=%d keepCase=%v: %d hits, single statement %d",
								filterName, term, kinds, limit, keepCase, len(walked.Hits), len(plain.Hits))
						}
						for i := range walked.Hits {
							if a, b := hitKey(walked.Hits[i]), hitKey(plain.Hits[i]); a != b {
								t.Fatalf("%s %q kinds=%v limit=%d keepCase=%v: hit %d is %s, single statement %s",
									filterName, term, kinds, limit, keepCase, i, a, b)
							}
						}
					}
				}
			}
		}
	}
}

// TestSearchHintsWalksTheRankClassesInOrder pins what issue #121 set out to do:
// a term whose prefix already fills the page is answered by the range on the
// stored key and the substring test never runs, while a term the range cannot
// fill still falls through to it.
func TestSearchHintsWalksTheRankClassesInOrder(t *testing.T) {
	st := searchClassFixture(t)
	ctx := context.Background()

	// "a" prefix-matches exact, Abba, Abismo, Ação and the other library's
	// title: a page of 2 is filled inside the index range.
	filled := st.searchMediaClassRowsSQL(t, ctx, storage.SearchQuery{Items: storage.ItemFilter{}, Term: "a", Limit: 2})
	if strings.Contains(filled, "NOT (items.name_key") {
		t.Fatalf("the substring statement ran for a term whose prefix fills the page:\n%s", filled)
	}
	if !strings.Contains(filled, "items.name_key >= ?") {
		t.Fatalf("the range on the stored key did not run:\n%s", filled)
	}

	// "za" prefix-matches two rows, so a page of three must fall through to
	// the classes the range cannot answer.
	rest := st.searchMediaClassRowsSQL(t, ctx, storage.SearchQuery{Items: storage.ItemFilter{}, Term: "za", Limit: 3})
	if !strings.Contains(rest, "NOT (items.name_key") {
		t.Fatalf("the substring statement did not run for a term the range cannot fill:\n%s", rest)
	}

	// The names side walks the same way: the range runs first, and the
	// substring statement follows only when the range could not fill the
	// window.
	names := st.searchNamedClassSQL(t, ctx, "a", 40)
	if len(names) == 0 || !strings.Contains(names[0], "search_key >= ?") || strings.Contains(names[0], "NOT (search_key") {
		t.Fatalf("the names walk did not start with the range on the key:\n%s", strings.Join(names, "\n"))
	}
	miss := st.searchNamedClassSQL(t, ctx, "zzz", 40)
	if len(miss) != 2 || !strings.Contains(miss[0], "search_key >= ?") || !strings.Contains(miss[1], "NOT (search_key") {
		t.Fatalf("a term the range cannot fill did not fall through to the substring statement:\n%s", strings.Join(miss, "\n"))
	}
}

// TestSearchHintsClassRangeUsesTheKeyIndexes is the plan half of the acceptance:
// the class a range can answer must be answered by the index, not by scanning
// the table.
//
// The media half is asked with a library filter, which is the shape that made the
// planner abandon the range: with `library_id IN (...)` in front of it, a plan
// measured on the production catalog searched idx_items_library_type and applied
// the range to every row it scanned, so a term the range could not fill paid a
// scan for the range and another for the rest (80.9 ms before the walk, 137.3 ms
// after). The statement names the index for that reason, and naming it is what
// this test pins: no plan can choose a scan once the statement says which index
// to use.
func TestSearchHintsClassRangeUsesTheKeyIndexes(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	mediaSQL, mediaArgs, ok := searchMediaSQLClass(storage.SearchQuery{Items: storage.ItemFilter{LibraryIDs: []storage.LibraryID{"lib"}}},
		"a", "items.name_key >= ? AND items.name_key < ?", []any{"a", "b"}, "idx_items_name_key")
	if !ok {
		t.Fatal("no media statement")
	}
	if !strings.Contains(mediaSQL, "INDEXED BY idx_items_name_key") {
		t.Fatalf("the prefix statement does not name the key index: %s", mediaSQL)
	}
	namedSQL, namedArgs := searchNamedSQL(storage.SearchQuery{Items: storage.ItemFilter{}, Kinds: []storage.NamedKind{storage.NamedGenre}},
		"a", namedClassPrefix, "a", "b", 10, 0)
	if namedSQL == "" {
		t.Fatal("no names statement")
	}
	for _, c := range []struct {
		name  string
		query string
		args  []any
		want  string
	}{
		{"media", mediaSQL, mediaArgs, "SEARCH items USING INDEX idx_items_name_key"},
		{"names", namedSQL, namedArgs, "USING INDEX idx_named_items_search_key"},
	} {
		rows, err := st.ex.QueryContext(ctx, "EXPLAIN QUERY PLAN "+c.query, c.args...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				rows.Close()
				t.Fatalf("%s: %v", c.name, err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		got := strings.Join(plan, " | ")
		if !strings.Contains(got, c.want) {
			t.Fatalf("%s class plan does not use the key index: %s", c.name, got)
		}
		if strings.Contains(got, "SCAN items") || strings.Contains(got, "SCAN named_items") {
			t.Fatalf("%s class plan scans the table: %s", c.name, got)
		}
	}
}

// searchMediaClassRowsSQL runs the media walk against a store that records its
// statements and answers the SQL it issued, joined by newlines.
func (s *Store) searchMediaClassRowsSQL(t *testing.T, ctx context.Context, q storage.SearchQuery) string {
	t.Helper()
	rec := &recordingDB{dbtx: s.ex}
	orig := s.ex
	s.ex = rec
	defer func() { s.ex = orig }()
	term := storage.SearchKey(q.Term)
	if _, err := s.searchMediaClassRows(ctx, q, term, q.Limit); err != nil {
		t.Fatal(err)
	}
	return strings.Join(rec.queries, "\n")
}

// searchNamedClassSQL runs the names walk the same way and answers the
// statements it issued.
func (s *Store) searchNamedClassSQL(t *testing.T, ctx context.Context, term string, want int) []string {
	t.Helper()
	rec := &recordingDB{dbtx: s.ex}
	orig := s.ex
	s.ex = rec
	defer func() { s.ex = orig }()
	q := storage.SearchQuery{Items: storage.ItemFilter{}, Term: term, Kinds: []storage.NamedKind{storage.NamedGenre, storage.NamedPerson}, KeepPersonCase: true, Limit: want}
	if _, err := s.searchNamedHints(ctx, q, storage.SearchKey(term), want, true); err != nil {
		t.Fatal(err)
	}
	return rec.queries
}

// recordingDB records the statements a Store issues, in order.
type recordingDB struct {
	dbtx
	queries []string
}

func (d *recordingDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	d.queries = append(d.queries, query)
	return d.dbtx.QueryContext(ctx, query, args...)
}

func (d *recordingDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	d.queries = append(d.queries, query)
	return d.dbtx.QueryRowContext(ctx, query, args...)
}

func (d *recordingDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	d.queries = append(d.queries, query)
	return d.dbtx.ExecContext(ctx, query, args...)
}
