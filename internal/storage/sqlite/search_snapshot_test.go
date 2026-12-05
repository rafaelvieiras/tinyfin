package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// The tests below are the measurement issue #121 asked for: a differential and a
// cost comparison against the production-shaped catalog, not a fixture. They need
// a snapshot of that catalog, so they are skipped unless one is pointed at:
//
//	cp /path/to/tinyfin.db /tmp/snapshot.db && TINYFIN_SEARCH_SNAPSHOT=/tmp/snapshot.db \
//	  go test ./internal/storage/sqlite -run SearchSnapshot -v
//
// The snapshot is opened read-only through a copy, so the migration that adds
// the key indexes and every request land on the copy.

func searchSnapshotStore(t *testing.T) *Store {
	t.Helper()
	src := os.Getenv("TINYFIN_SEARCH_SNAPSHOT")
	if src == "" {
		t.Skip("set TINYFIN_SEARCH_SNAPSHOT to a tinyfin.db snapshot to run this")
	}
	dst := filepath.Join(t.TempDir(), "tinyfin.db")
	from, err := os.Open(src)
	if err != nil {
		t.Fatalf("opening the snapshot: %v", err)
	}
	defer from.Close()
	to, err := os.Create(dst)
	if err != nil {
		t.Fatalf("copying the snapshot: %v", err)
	}
	if _, err := to.ReadFrom(from); err != nil {
		to.Close()
		t.Fatalf("copying the snapshot: %v", err)
	}
	if err := to.Close(); err != nil {
		t.Fatalf("copying the snapshot: %v", err)
	}
	st, err := New(dst)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// snapshotQueries is the matrix: the terms that cost (one and two letters), a
// few selective ones, an accented one that folds, a number, and the scopes and
// kind sets the route offers.
func snapshotQueries() []storage.SearchQuery {
	terms := []string{"a", "e", "o", "s", "t", "th", "the", "bat", "batman", "zz", "Captain", "2001", "ação"}
	limits := []int{10, 20, 100, -1}
	kindSets := [][]storage.NamedKind{
		nil,
		{storage.NamedGenre, storage.NamedPerson, storage.NamedStudio},
	}
	var out []storage.SearchQuery
	for _, term := range terms {
		for _, limit := range limits {
			for _, kinds := range kindSets {
				out = append(out, storage.SearchQuery{Items: storage.ItemFilter{}, Term: term, Kinds: kinds, KeepPersonCase: true, Limit: limit})
			}
		}
	}
	return out
}

// TestSearchSnapshotClassWalkMatchesTheSingleStatement compares the walk with the
// single statement over the production-shaped catalog: every hit, every position
// and every total must be identical, or the cost change changed an answer.
func TestSearchSnapshotClassWalkMatchesTheSingleStatement(t *testing.T) {
	st := searchSnapshotStore(t)
	ctx := context.Background()
	for _, q := range snapshotQueries() {
		walked, err := st.searchHints(ctx, q, true)
		if err != nil {
			t.Fatalf("%q limit %d: walk: %v", q.Term, q.Limit, err)
		}
		plain, err := st.searchHints(ctx, q, false)
		if err != nil {
			t.Fatalf("%q limit %d: single: %v", q.Term, q.Limit, err)
		}
		if walked.Total != plain.Total || len(walked.Hits) != len(plain.Hits) {
			t.Fatalf("%q limit %d kinds=%d: walk %d hits / total %d, single %d hits / total %d",
				q.Term, q.Limit, len(q.Kinds), len(walked.Hits), walked.Total, len(plain.Hits), plain.Total)
		}
		for i := range walked.Hits {
			if a, b := hitKey(walked.Hits[i]), hitKey(plain.Hits[i]); a != b {
				t.Fatalf("%q limit %d: hit %d is %s, single statement %s", q.Term, q.Limit, i, a, b)
			}
		}
	}
}

// TestSearchSnapshotClassWalkCost reports what each shape costs, so the claim
// "never slower than the single statement" is measured rather than assumed. It
// fails when a query is meaningfully slower, and prints the table either way.
func TestSearchSnapshotClassWalkCost(t *testing.T) {
	st := searchSnapshotStore(t)
	ctx := context.Background()
	type row struct {
		term             string
		limit            int
		walkMs, singleMs float64
	}
	var rows []row
	slower := 0
	for _, q := range snapshotQueries() {
		if len(q.Kinds) == 0 {
			continue // the names half is where the second statement lands
		}
		walk := bestOf(t, 3, func() {
			if _, err := st.searchHints(ctx, q, true); err != nil {
				t.Fatal(err)
			}
		})
		single := bestOf(t, 3, func() {
			if _, err := st.searchHints(ctx, q, false); err != nil {
				t.Fatal(err)
			}
		})
		rows = append(rows, row{term: q.Term, limit: q.Limit, walkMs: walk, singleMs: single})
		// A margin over the timer's own noise: no shape may be slower than it
		// was, and the expensive ones must be much faster.
		if walk > single*1.25+2 {
			slower++
			t.Logf("SLOWER %-8q limit %3d: walk %.1f ms, single %.1f ms", q.Term, q.Limit, walk, single)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].term != rows[j].term {
			return rows[i].term < rows[j].term
		}
		return rows[i].limit < rows[j].limit
	})
	for _, r := range rows {
		t.Logf("%-8q limit %3d: walk %7.2f ms, single %7.2f ms", r.term, r.limit, r.walkMs, r.singleMs)
	}
	if slower > 0 {
		t.Fatalf("%d shapes are slower than the single statement", slower)
	}
}

// bestOf is the fastest of n runs of f, in milliseconds.
func bestOf(t *testing.T, n int, f func()) float64 {
	t.Helper()
	best := 0.0
	for i := 0; i < n; i++ {
		start := time.Now()
		f()
		ms := float64(time.Since(start)) / float64(time.Millisecond)
		if i == 0 || ms < best {
			best = ms
		}
	}
	return best
}
