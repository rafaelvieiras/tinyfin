package sqlite

import (
	"context"
	"fmt"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// searchItemNames runs a search and returns the names of the media hits.
func searchItemNames(t *testing.T, st *Store, q storage.SearchQuery) []string {
	t.Helper()
	page, err := st.SearchHints(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, h := range page.Hits {
		if h.Item != nil {
			out = append(out, h.Item.Name)
		}
	}
	return out
}

// TestSearchKeysFollowAnItemThroughWriteAndUpdate covers the stored keys of the
// media half: an item is found by its folded name and original title, and a
// rename makes the old key stop matching (the keys are a cache of the fold, so
// they are rewritten with the row).
func TestSearchKeysFollowAnItemThroughWriteAndUpdate(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMovie, LibraryID: "lib",
		Name: "Acao Total", OriginalTitle: "Ámélie Original"}); err != nil {
		t.Fatal(err)
	}
	q := func(term string) []string {
		return searchItemNames(t, st, storage.SearchQuery{Items: storage.ItemFilter{}, Term: term})
	}
	// accents and case do not matter, as before the keys were stored
	if got := q("acao"); len(got) != 1 {
		t.Fatalf("searching acao = %v, want the movie", got)
	}
	if got := q("amelie"); len(got) != 1 {
		t.Fatalf("searching the original title = %v, want the movie", got)
	}
	if got := q("nada"); len(got) != 0 {
		t.Fatalf("searching nada = %v, want nothing", got)
	}
	// a rename rewrites the keys with the row
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMovie, LibraryID: "lib", Name: "Beta Nova"}); err != nil {
		t.Fatal(err)
	}
	if got := q("acao"); len(got) != 0 {
		t.Fatalf("searching the old name = %v, want nothing", got)
	}
	if got := q("beta"); len(got) != 1 {
		t.Fatalf("searching the new name = %v, want the movie", got)
	}
}

// TestEnsureSearchKeysFillsARowWrittenWithoutThem covers a database that
// predates the columns: rows written by the old code have no keys, and the
// startup pass fills them so the catalog is searchable again. Without it the
// names half finds nothing, because its pre-filter reads named_items.search_key.
func TestEnsureSearchKeysFillsARowWrittenWithoutThem(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMovie, LibraryID: "lib",
		Name: "Old Row", Genres: []string{"Velho Genero"}}); err != nil {
		t.Fatal(err)
	}
	// what an older binary left behind: the rows exist, the keys do not
	if _, err := st.db.Exec(`UPDATE items SET name_key = '', original_title_key = ''`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE named_items SET search_key = ''`); err != nil {
		t.Fatal(err)
	}
	// the marker is what a database that predates the columns does not have
	if _, err := st.db.Exec(`DELETE FROM store_state`); err != nil {
		t.Fatal(err)
	}
	genres := func(term string) []string {
		page, err := st.SearchHints(ctx, storage.SearchQuery{
			Items: storage.ItemFilter{}, Term: term,
			Kinds: []storage.NamedKind{storage.NamedGenre}, NoMedia: true, KeepPersonCase: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range page.Hits {
			if h.Named != nil {
				out = append(out, h.Named.Name)
			}
		}
		return out
	}
	if got := genres("velho"); len(got) != 0 {
		t.Fatalf("a name without a key matched %v, which is the state the fill exists to fix", got)
	}
	if err := st.ensureSearchKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if got := genres("velho"); len(got) != 1 || got[0] != "Velho Genero" {
		t.Fatalf("after the fill, searching a genre = %v, want Velho Genero", got)
	}
	var nameKey, titleKey, searchKey string
	if err := st.db.QueryRow(`SELECT name_key, original_title_key FROM items WHERE id = 'm1'`).Scan(&nameKey, &titleKey); err != nil {
		t.Fatal(err)
	}
	if nameKey != storage.SearchKey("Old Row") || titleKey != "" {
		t.Fatalf("item keys = %q / %q", nameKey, titleKey)
	}
	if err := st.db.QueryRow(`SELECT search_key FROM named_items WHERE kind = 'Genre'`).Scan(&searchKey); err != nil {
		t.Fatal(err)
	}
	if searchKey != storage.SearchKey("Velho Genero") {
		t.Fatalf("name key = %q", searchKey)
	}
	// A second pass has nothing to do, and says so by leaving the rows alone.
	if _, err := st.db.Exec(`UPDATE items SET name_key = 'sentinel' WHERE id = 'm1'`); err != nil {
		t.Fatal(err)
	}
	if err := st.ensureSearchKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT name_key FROM items WHERE id = 'm1'`).Scan(&nameKey); err != nil {
		t.Fatal(err)
	}
	if nameKey != "sentinel" {
		t.Fatalf("name_key = %q, want the fill to leave a complete row alone", nameKey)
	}
}

// TestSearchHintsLeavesOutNamesOutsideTheScope covers the names half's
// pre-filter: the candidate names come from named_items, but a name still has
// to be carried by an item the caller may see (search.hints.R11).
func TestSearchHintsLeavesOutNamesOutsideTheScope(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	for _, lib := range []string{"lib-a", "lib-b"} {
		if err := st.UpsertLibrary(ctx, storage.Library{ID: storage.LibraryID(lib), Name: lib, CollectionType: storage.CollectionTypeMovies}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "a1", Type: storage.ItemTypeMovie, LibraryID: "lib-a", Name: "Inside", Genres: []string{"Samba"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "b1", Type: storage.ItemTypeMovie, LibraryID: "lib-b", Name: "Outside", Genres: []string{"Sertanejo"}}); err != nil {
		t.Fatal(err)
	}
	lib := storage.LibraryID("lib-a")
	page, err := st.SearchHints(ctx, storage.SearchQuery{
		Items: storage.ItemFilter{LibraryID: &lib}, Term: "s",
		Kinds: []storage.NamedKind{storage.NamedGenre}, KeepPersonCase: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range page.Hits {
		if h.Named != nil {
			names = append(names, h.Named.Name)
		}
	}
	if len(names) != 1 || names[0] != "Samba" {
		t.Fatalf("genres in scope = %v, want only Samba", names)
	}
}

// TestSearchHintsKeepsTheCatalogSpellingOfAName covers the answer the names
// half must not change while it stops grouping the whole catalog: two items
// carry the same genre in different cases, and the hint reports the spelling
// named_items kept (the smallest), once.
func TestSearchHintsKeepsTheCatalogSpellingOfAName(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	for i, genre := range []string{"action", "Action", "ACTION"} {
		id := storage.ItemID(fmt.Sprintf("m%d", i))
		if err := st.UpsertItem(ctx, storage.Item{ID: id, Type: storage.ItemTypeMovie, LibraryID: "lib",
			Name: fmt.Sprintf("Film %d", i), Genres: []string{genre}}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.SearchHints(ctx, storage.SearchQuery{
		Items: storage.ItemFilter{}, Term: "act",
		Kinds: []storage.NamedKind{storage.NamedGenre}, KeepPersonCase: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, h := range page.Hits {
		if h.Named != nil {
			names = append(names, h.Named.Name)
		}
	}
	if len(names) != 1 || names[0] != "ACTION" {
		t.Fatalf("genre hints = %v, want one hint spelled ACTION (the smallest of the three)", names)
	}
}

// TestItemNamesFollowAnItemThroughRenameAndDelete covers the reverse index
// (migration 0068): the carriers of a name are rewritten when an item's names
// change, so a search cannot find a genre the item no longer carries, and they
// go with the item when it is deleted.
func TestItemNamesFollowAnItemThroughRenameAndDelete(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMovie, LibraryID: "lib",
		Name: "Film", Genres: []string{"Drama"}}); err != nil {
		t.Fatal(err)
	}
	genres := func(term string) []string {
		page, err := st.SearchHints(ctx, storage.SearchQuery{
			Items: storage.ItemFilter{}, Term: term,
			Kinds: []storage.NamedKind{storage.NamedGenre}, NoMedia: true, KeepPersonCase: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range page.Hits {
			if h.Named != nil {
				out = append(out, h.Named.Name)
			}
		}
		return out
	}
	if got := genres("drama"); len(got) != 1 {
		t.Fatalf("searching the genre = %v, want it", got)
	}
	// the item drops Drama and picks up Comedy
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMovie, LibraryID: "lib",
		Name: "Film", Genres: []string{"Comedy"}}); err != nil {
		t.Fatal(err)
	}
	if got := genres("drama"); len(got) != 0 {
		t.Fatalf("searching a genre the item no longer carries = %v, want nothing", got)
	}
	if got := genres("comedy"); len(got) != 1 {
		t.Fatalf("searching the new genre = %v, want it", got)
	}
	// and the rows go with the item
	var rows int
	if err := st.db.QueryRow(`SELECT count(*) FROM item_names WHERE item_id = 'm1'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("item_names rows for the item = %d, want 1", rows)
	}
	if err := st.DeleteItem(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow(`SELECT count(*) FROM item_names WHERE item_id = 'm1'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("item_names rows after the delete = %d, want 0", rows)
	}
}

// TestEnsureSearchKeysRemembersThatItRan covers migration 0069: the fill is
// recorded rather than inferred, because a name made only of punctuation folds
// to an empty key and "no row is empty" would never be true — the catalog would
// be walked on every start.
func TestEnsureSearchKeysRemembersThatItRan(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib", Name: "Movies", CollectionType: storage.CollectionTypeMovies}); err != nil {
		t.Fatal(err)
	}
	// a name that folds to nothing, like the album "<|°_°|>" in a real catalog
	if err := st.UpsertItem(ctx, storage.Item{ID: "m1", Type: storage.ItemTypeMusicAlbum, LibraryID: "lib", Name: "<|°_°|>"}); err != nil {
		t.Fatal(err)
	}
	var marker int
	if err := st.db.QueryRow(`SELECT count(*) FROM store_state WHERE key = 'search_keys_filled'`).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if marker != 1 {
		t.Fatalf("store_state rows = %d, want the fill to be recorded", marker)
	}
	// a row whose key an older binary never wrote, after the marker exists:
	// the fill does not run again, which is the point of the marker
	if _, err := st.db.Exec(`UPDATE items SET name_key = ''`); err != nil {
		t.Fatal(err)
	}
	if err := st.ensureSearchKeys(ctx); err != nil {
		t.Fatal(err)
	}
	var key string
	if err := st.db.QueryRow(`SELECT name_key FROM items WHERE id = 'm1'`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if key != "" {
		t.Fatalf("name_key = %q, want the fill to be skipped once recorded", key)
	}
}
