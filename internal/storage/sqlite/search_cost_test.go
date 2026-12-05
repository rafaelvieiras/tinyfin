package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// countingDB counts the statements a Store issues, so a test can pin how the
// cost of a read scales instead of asserting a wall-clock time. It decorates
// the dbtx the Store talks to, which is the only place that sees every
// statement a single call makes.
type countingDB struct {
	dbtx
	mu    sync.Mutex
	query int
}

func (c *countingDB) count() {
	c.mu.Lock()
	c.query++
	c.mu.Unlock()
}

func (c *countingDB) reset() {
	c.mu.Lock()
	c.query = 0
	c.mu.Unlock()
}

func (c *countingDB) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.query
}

func (c *countingDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	c.count()
	return c.dbtx.QueryContext(ctx, query, args...)
}

func (c *countingDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.count()
	return c.dbtx.QueryRowContext(ctx, query, args...)
}

// searchScaleFixture is a store of n movies whose names all match "the", each
// carrying a genre of its own so the names half of the union has work to do.
func searchScaleFixture(t *testing.T, n int) (*Store, *countingDB) {
	t.Helper()
	st := openTestStore(t)
	counter := &countingDB{dbtx: st.ex}
	st.ex = counter
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		it := storage.Item{
			ID:        storage.ItemID(fmt.Sprintf("m%03d", i)),
			Type:      storage.ItemTypeMovie,
			LibraryID: "lib",
			Name:      fmt.Sprintf("The Film %03d", i),
			SortName:  fmt.Sprintf("film %03d", i),
			Genres:    []string{fmt.Sprintf("Genre %03d", i)},
		}
		if err := st.UpsertItem(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	counter.reset()
	return st, counter
}

// TestSearchHintsRunsOneStatementPerSide pins the property issue #18 broke: the
// name aggregation and the item scan used to be executed twice (a COUNT over
// the union, then the page) and every returned media hit cost its own GetItem,
// so a page of 10 hits issued 12 statements. A page is now the union, one
// statement for its media rows and one guard per named kind (which decides
// whether that kind's pass over the catalog runs at all), whatever its length.
//
// The rank-class walk (issue #121) adds at most one more statement per side: the
// range on the stored key runs first and the substring classes only run after it
// when the range did not fill the page. That is a constant, not a function of the
// page: four statements for a page of one and for a page of ten.
func TestSearchHintsRunsOneStatementPerSide(t *testing.T) {
	st, counter := searchScaleFixture(t, 40)
	ctx := context.Background()
	page, err := st.SearchHints(ctx, storage.SearchQuery{
		Items:          storage.ItemFilter{},
		Term:           "the",
		Kinds:          []storage.NamedKind{storage.NamedGenre},
		KeepPersonCase: true,
		Limit:          10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Hits) != 10 {
		t.Fatalf("hits = %d, want 10", len(page.Hits))
	}
	// the union, one query for the media rows of the page, one guard, and the
	// substring class the range did not fill
	if got := counter.total(); got > 4 {
		t.Fatalf("SearchHints issued %d statements for a 10-hit page, want at most 4", got)
	}

	// The count must not follow the page either: a smaller page is the same
	// two statements.
	counter.reset()
	if _, err := st.SearchHints(ctx, storage.SearchQuery{
		Items: storage.ItemFilter{}, Term: "the",
		Kinds: []storage.NamedKind{storage.NamedGenre}, KeepPersonCase: true, Limit: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if got := counter.total(); got > 4 {
		t.Fatalf("SearchHints issued %d statements for a 1-hit page, want at most 4", got)
	}
}

// TestSearchHintsTotalCountsWhatTheLimitKept covers search.hints.R9's total on
// both sides of the limit: kept when there is one, every match when there is
// none, and the offset skipping from those matches.
func TestSearchHintsTotalCountsWhatTheLimitKept(t *testing.T) {
	st, _ := searchScaleFixture(t, 12)
	ctx := context.Background()
	q := func(mut func(*storage.SearchQuery)) storage.SearchPage {
		t.Helper()
		sq := storage.SearchQuery{Items: storage.ItemFilter{}, Term: "the", KeepPersonCase: true}
		mut(&sq)
		page, err := st.SearchHints(ctx, sq)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	// A limit below the matches: the answer is the limit, and so is the total.
	if page := q(func(sq *storage.SearchQuery) { sq.Limit = 5 }); len(page.Hits) != 5 || page.Total != 5 {
		t.Fatalf("limit 5 of 12: hits %d total %d, want 5 and 5", len(page.Hits), page.Total)
	}
	// A limit above the matches: the total is the matches.
	if page := q(func(sq *storage.SearchQuery) { sq.Limit = 50 }); len(page.Hits) != 12 || page.Total != 12 {
		t.Fatalf("limit 50 of 12: hits %d total %d, want 12 and 12", len(page.Hits), page.Total)
	}
	// No limit: the total counts every match and the offset skips from them,
	// so the rows and the total answer different questions.
	if page := q(func(sq *storage.SearchQuery) { sq.Offset = 3 }); len(page.Hits) != 9 || page.Total != 12 {
		t.Fatalf("offset 3 without limit: hits %d total %d, want 9 and 12", len(page.Hits), page.Total)
	}
	// An offset past the end is an empty page with the full total.
	if page := q(func(sq *storage.SearchQuery) { sq.Offset = 99 }); len(page.Hits) != 0 || page.Total != 12 {
		t.Fatalf("offset 99: hits %d total %d, want 0 and 12", len(page.Hits), page.Total)
	}
}

// TestSearchHintsKeepsTheRankingWhenPaging checks the cut is taken from the
// ranked list, not from an arbitrary slice of it: the first hit of a limited
// page is the first hit of the unlimited one.
func TestSearchHintsKeepsTheRankingWhenPaging(t *testing.T) {
	st, _ := searchScaleFixture(t, 8)
	ctx := context.Background()
	all, err := st.SearchHints(ctx, storage.SearchQuery{Items: storage.ItemFilter{}, Term: "the", KeepPersonCase: true})
	if err != nil {
		t.Fatal(err)
	}
	page, err := st.SearchHints(ctx, storage.SearchQuery{Items: storage.ItemFilter{}, Term: "the", KeepPersonCase: true, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Hits) != 8 || len(page.Hits) != 3 {
		t.Fatalf("unlimited %d, limited %d", len(all.Hits), len(page.Hits))
	}
	for i := range page.Hits {
		if all.Hits[i].Item == nil || page.Hits[i].Item == nil || all.Hits[i].Item.ID != page.Hits[i].Item.ID {
			t.Fatalf("hit %d differs between the unlimited and the limited page", i)
		}
	}
}
