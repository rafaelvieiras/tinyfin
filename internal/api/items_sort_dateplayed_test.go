package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// This file covers items.sort.R11 (DatePlayed) and the half of items.sort.R4
// that rejects an order list longer than the sort keys: a client that asks to
// sort by a key the reference implements but this server does not, with a
// matching order list, used to get a 400 and lose the whole row.

// TestSortByDatePlayedOrdersByWatchDate is items.sort.R11: the key sorts on the
// requesting user's own last-played date, and an item that was never played
// counts as the zero time — so it comes first ascending and last descending.
func TestSortByDatePlayedOrdersByWatchDate(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "iris", "irispass")
	token := loginToken(t, ts.URL, user.Name, "irispass")

	created := time.Now().UTC().Truncate(time.Second).Add(-90 * 24 * time.Hour)
	older := created.Add(72 * time.Hour)
	newer := created.Add(89 * 24 * time.Hour)
	lib := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	for _, c := range []struct {
		name string
		at   *time.Time
	}{
		{"Never", nil}, {"Older", &older}, {"Newer", &newer},
	} {
		id := upsertMovie(t, st, lib, c.name, created)
		if c.at == nil {
			continue
		}
		if err := st.SetPlaystate(context.Background(), user.ID, id, storage.Playstate{
			Played: true, PlayCount: 1, LastPlayedDate: c.at,
		}); err != nil {
			t.Fatalf("SetPlaystate(%q): %v", c.name, err)
		}
	}

	list := func(query string) []string {
		t.Helper()
		names, status := libraryNames(t, ts.URL, token, "/Items?parentId="+string(lib)+"&includeItemTypes=Movie&"+query)
		if status != 200 {
			t.Fatalf("GET /Items?%s status = %d, want 200", query, status)
		}
		return names
	}
	expect := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s = %q, want %q", what, got, want)
		}
	}

	expect("DatePlayed descending", list("sortBy=DatePlayed&sortOrder=Descending"), "Newer", "Older", "Never")
	expect("DatePlayed ascending", list("sortBy=DatePlayed&sortOrder=Ascending"), "Never", "Older", "Newer")
	expect("DatePlayed, no order (ascending)", list("sortBy=DatePlayed"), "Never", "Older", "Newer")
}

// TestSortOrderListPairsWithEverySortKeyToken is the rejecting half of
// items.sort.R4: the order list is measured against the sort key list, not
// against the keys this server happens to implement, so a key it does not
// index no longer turns a valid request into a 400. The client that surfaced
// this sent sortBy twice and sortOrder twice — the reference reads repeated
// parameters as one comma-delimited list, so both spellings have to answer the
// same.
func TestSortOrderListPairsWithEverySortKeyToken(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "juno", "junopass")
	token := loginToken(t, ts.URL, user.Name, "junopass")

	created := time.Now().UTC().Truncate(time.Second).Add(-90 * 24 * time.Hour)
	played := created.Add(30 * 24 * time.Hour)
	lib := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	// Both played at the same instant, so the second key decides: the pair
	// (DatePlayed descending, SortName ascending) puts Alpha before Zulu.
	for _, name := range []string{"Zulu", "Alpha", "Never"} {
		id := upsertMovie(t, st, lib, name, created)
		if name == "Never" {
			continue
		}
		if err := st.SetPlaystate(context.Background(), user.ID, id, storage.Playstate{
			Played: true, PlayCount: 1, LastPlayedDate: &played,
		}); err != nil {
			t.Fatalf("SetPlaystate(%q): %v", name, err)
		}
	}

	cases := []struct{ what, query, want string }{
		{"repeated parameters", "sortBy=DatePlayed&sortBy=SortName&sortOrder=Descending&sortOrder=Ascending", "Alpha,Zulu,Never"},
		{"comma-separated", "sortBy=DatePlayed,SortName&sortOrder=Descending,Ascending", "Alpha,Zulu,Never"},
		// Budget is a reference sort key that orders nothing here: it keeps
		// its place in the pairing, so the order list lines up with SortName
		// and the listing is a plain ascending name order.
		{"unimplemented key", "sortBy=Budget,SortName&sortOrder=Descending,Ascending", "Alpha,Never,Zulu"},
	}
	for _, c := range cases {
		names, status := libraryNames(t, ts.URL, token, "/Items?parentId="+string(lib)+"&includeItemTypes=Movie&"+c.query)
		if status != 200 {
			t.Errorf("%s: status = %d, want 200", c.what, status)
			continue
		}
		if got := strings.Join(names, ","); got != c.want {
			t.Errorf("%s: names = %q, want %q", c.what, names, c.want)
		}
	}

	// One key with two order values is still rejected, as items.sort.R4 says.
	if _, status := libraryNames(t, ts.URL, token,
		"/Items?parentId="+string(lib)+"&includeItemTypes=Movie&sortBy=SortName&sortOrder=Descending&sortOrder=Ascending"); status != 400 {
		t.Errorf("one key with two order values: status = %d, want 400", status)
	}
	// And an order list with no usable key is still not validated (R5).
	if _, status := libraryNames(t, ts.URL, token,
		"/Items?parentId="+string(lib)+"&includeItemTypes=Movie&sortBy=Bogus&sortOrder=Descending&sortOrder=Ascending"); status != 200 {
		t.Errorf("only unknown keys: status = %d, want 200", status)
	}
}
