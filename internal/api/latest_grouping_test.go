package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// upsertSeries/upsertSeason/upsertEpisode are small test-only helpers that
// wrap st.UpsertItem for the three TV item types latest_grouping.go cares
// about, letting each scenario below set an explicit DateCreated (the
// grouping window/bulk rule, docs/12, is entirely driven by that field) and
// look the minted ID back up via mustFindItemByName immediately after.

func upsertSeries(t *testing.T, st storage.ItemStore, libID storage.LibraryID, name string, dateCreated time.Time) storage.ItemID {
	t.Helper()
	item := storage.Item{
		Type: storage.ItemTypeSeries, LibraryID: libID, Name: name,
		Path: "/media/series/" + name, DateCreated: dateCreated,
	}
	if err := st.UpsertItem(context.Background(), item); err != nil {
		t.Fatalf("UpsertItem series %q: %v", name, err)
	}
	return mustFindItemByName(t, st, libID, name)
}

func upsertSeason(t *testing.T, st storage.ItemStore, libID storage.LibraryID, seriesID storage.ItemID, name string, index int, dateCreated time.Time) storage.ItemID {
	t.Helper()
	idx := index
	item := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID,
		Name: name, IndexNumber: &idx, Path: "/media/series/" + name, DateCreated: dateCreated,
	}
	if err := st.UpsertItem(context.Background(), item); err != nil {
		t.Fatalf("UpsertItem season %q: %v", name, err)
	}
	return mustFindItemByName(t, st, libID, name)
}

func upsertEpisode(t *testing.T, st storage.ItemStore, libID storage.LibraryID, seriesID, seasonID storage.ItemID, name string, index int, dateCreated time.Time) storage.ItemID {
	t.Helper()
	idx := index
	item := storage.Item{
		Type: storage.ItemTypeEpisode, LibraryID: libID, ParentID: &seasonID, SeriesID: &seriesID, SeasonID: &seasonID,
		Name: name, IndexNumber: &idx, Path: "/media/series/" + name + ".mkv", DateCreated: dateCreated,
	}
	if err := st.UpsertItem(context.Background(), item); err != nil {
		t.Fatalf("UpsertItem episode %q: %v", name, err)
	}
	return mustFindItemByName(t, st, libID, name)
}

// latestGrouped issues GET /Items/Latest?parentId=<libID>[&limit=n] and
// decodes the bare BaseItemDto array handleItemsLatest returns.
func latestGrouped(t *testing.T, get func(method, path string) *http.Response, libID storage.LibraryID, extraQuery string) []baseItemDto {
	t.Helper()
	resp := get(http.MethodGet, "/Items/Latest?parentId="+string(libID)+extraQuery)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /Items/Latest status = %d, want 200", resp.StatusCode)
	}
	var items []baseItemDto
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		t.Fatalf("decoding /Items/Latest: %v", err)
	}
	return items
}

// TestItemsLatestSeriesGroupingBulkSingleSeason: several episodes landing in
// one season of a multi-season series within the 24h window collapse to a
// single card representing that SEASON (docs/12: "On a bulk addition, in a
// series that has more than one season total, the card represents the
// season").
func TestItemsLatestSeriesGroupingBulkSingleSeason(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Bulk Season Show", now.Add(-100*24*time.Hour))
	season1ID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-100*24*time.Hour))
	season2ID := upsertSeason(t, st, libID, seriesID, "Season 2", 2, now.Add(-1*time.Hour))

	// Season 1: old episodes, well outside any 24h window relative to the
	// series' latest addition below — must never factor into the bulk
	// decision.
	upsertEpisode(t, st, libID, seriesID, season1ID, "BS1E1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesID, season1ID, "BS1E2", 2, now.Add(-100*24*time.Hour))

	// Season 2: three episodes landing together, minutes apart, well inside
	// the 24h window — a bulk single-season addition.
	upsertEpisode(t, st, libID, seriesID, season2ID, "BS2E1", 1, now.Add(-50*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season2ID, "BS2E2", 2, now.Add(-40*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season2ID, "BS2E3", 3, now.Add(-30*time.Minute))

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card", items)
	}
	if items[0].Type != "Season" || items[0].ID != string(season2ID) {
		t.Errorf("card = %+v, want Season %q", items[0], season2ID)
	}
}

// TestItemsLatestSeriesGroupingBulkMultiSeason: a burst that spans more than
// one season within the window collapses to the SERIES card instead (docs/12:
// "If the window's items span more than one season, the card represents the
// series").
func TestItemsLatestSeriesGroupingBulkMultiSeason(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Multi Season Burst Show", now.Add(-2*time.Hour))
	season1ID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-2*time.Hour))
	season2ID := upsertSeason(t, st, libID, seriesID, "Season 2", 2, now.Add(-2*time.Hour))

	// Season 1's episode and Season 2's episode both land within the same
	// 24h window (minutes apart) — a burst spanning two seasons.
	upsertEpisode(t, st, libID, seriesID, season1ID, "MS1E1", 1, now.Add(-90*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season1ID, "MS1E2", 2, now.Add(-80*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season2ID, "MS2E1", 1, now.Add(-70*time.Minute))

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card", items)
	}
	if items[0].Type != "Series" || items[0].ID != string(seriesID) {
		t.Errorf("card = %+v, want Series %q", items[0], seriesID)
	}
}

// TestItemsLatestSeriesGroupingSingleEpisode: exactly one episode lands in
// the window, and it is not its season's only episode — the card is that
// single episode directly, per docs/12.
func TestItemsLatestSeriesGroupingSingleEpisode(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Single Episode Show", now.Add(-100*24*time.Hour))
	season1ID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-100*24*time.Hour))

	// Older siblings in the same season, outside the 24h window — the
	// season has more than one episode total, so the new arrival alone
	// isn't "the entirety of a short/complete season" either.
	upsertEpisode(t, st, libID, seriesID, season1ID, "SE1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesID, season1ID, "SE2", 2, now.Add(-100*24*time.Hour))
	newEpID := upsertEpisode(t, st, libID, seriesID, season1ID, "SE3", 3, now.Add(-10*time.Minute))

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card", items)
	}
	if items[0].Type != "Episode" || items[0].ID != string(newEpID) {
		t.Errorf("card = %+v, want Episode %q", items[0], newEpID)
	}
}

// TestItemsLatestSeriesGroupingSingleSeasonShowBulk: a bulk addition in a
// series that only has one season total represents the SERIES, not the
// season — docs/12: "there's no useful 'season' distinction to show for a
// single-season show".
func TestItemsLatestSeriesGroupingSingleSeasonShowBulk(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Single Season Show", now.Add(-1*time.Hour))
	season1ID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-1*time.Hour))

	upsertEpisode(t, st, libID, seriesID, season1ID, "OS1E1", 1, now.Add(-50*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season1ID, "OS1E2", 2, now.Add(-40*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season1ID, "OS1E3", 3, now.Add(-30*time.Minute))

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card", items)
	}
	if items[0].Type != "Series" || items[0].ID != string(seriesID) {
		t.Errorf("card = %+v, want Series %q (single-season show, still bulk)", items[0], seriesID)
	}
}

// TestItemsLatestMoviesNotGrouped confirms a movies-library request is
// entirely unaffected by the TV-shows grouping added here — docs/12:
// "Movies — confirmed, no grouping": every distinct movie is its own card.
func TestItemsLatestMoviesNotGrouped(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	now := time.Now().UTC()

	for i, name := range []string{"Movie A", "Movie B", "Movie C"} {
		item := storage.Item{
			Type: storage.ItemTypeMovie, LibraryID: libID, Name: name,
			Path: "/media/movies/" + name + ".mkv", DateCreated: now.Add(-time.Duration(i) * time.Minute),
		}
		if err := st.UpsertItem(context.Background(), item); err != nil {
			t.Fatalf("UpsertItem %q: %v", name, err)
		}
	}

	items := latestGrouped(t, get, libID, "")
	if len(items) != 3 {
		t.Fatalf("Items/Latest = %+v, want 3 ungrouped movie cards", items)
	}
	for _, it := range items {
		if it.Type != "Movie" {
			t.Errorf("card %+v: Type = %q, want Movie", it, it.Type)
		}
	}
}

// TestItemsLatestLimitCountsGroupsNotItems: docs/12 step 2, "limit counts
// series/groups, not raw episodes" — a bulk addition of many episodes in
// one series still only consumes one of the requested slots, and a small
// limit truncates by GROUP.
func TestItemsLatestLimitCountsGroupsNotItems(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	// Series A: a genuine bulk addition of 12 episodes across two seasons —
	// would be 12 rows in the old flat behavior, must be exactly one group
	// here (a Series-level card, multi-season burst).
	seriesAID := upsertSeries(t, st, libID, "Series A", now.Add(-30*time.Minute))
	aSeason1 := upsertSeason(t, st, libID, seriesAID, "A Season 1", 1, now.Add(-30*time.Minute))
	aSeason2 := upsertSeason(t, st, libID, seriesAID, "A Season 2", 2, now.Add(-30*time.Minute))
	for i := 1; i <= 6; i++ {
		upsertEpisode(t, st, libID, seriesAID, aSeason1, "AS1E"+itoa(i), i, now.Add(-time.Duration(30-i)*time.Minute))
	}
	for i := 1; i <= 6; i++ {
		upsertEpisode(t, st, libID, seriesAID, aSeason2, "AS2E"+itoa(i), i, now.Add(-time.Duration(24-i)*time.Minute))
	}

	// Series B: a single newer episode, but still older than Series A's own
	// most recent addition (-18min) above, so Series A ranks first.
	seriesBID := upsertSeries(t, st, libID, "Series B", now.Add(-100*24*time.Hour))
	bSeason1 := upsertSeason(t, st, libID, seriesBID, "B Season 1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesBID, bSeason1, "BS1E1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesBID, bSeason1, "BS1E2", 2, now.Add(-45*time.Minute))

	// Unbounded: both series' cards show up, one each.
	all := latestGrouped(t, get, libID, "")
	if len(all) != 2 {
		t.Fatalf("Items/Latest (no limit) = %+v, want 2 cards (one per series)", all)
	}
	if all[0].ID != string(seriesAID) {
		t.Errorf("all[0] = %+v, want Series A first (its own latest addition is newer)", all[0])
	}

	// limit=1: only the single newest GROUP, even though Series A alone
	// represents 12 underlying episode rows.
	oneOnly := latestGrouped(t, get, libID, "&limit=1")
	if len(oneOnly) != 1 {
		t.Fatalf("Items/Latest (limit=1) = %+v, want exactly 1 card", oneOnly)
	}
	if oneOnly[0].ID != string(seriesAID) {
		t.Errorf("Items/Latest (limit=1) = %+v, want Series A's card", oneOnly[0])
	}
}

// TestItemsLatestGroupItemsFalse confirms the groupItems=false escape hatch
// (docs/12's "What determines 'grouped at all'") returns the original flat,
// ungrouped item list even for a TV-shows library — every recently-scanned
// row (series, season, and episode alike, exactly what handleItemsLatest
// returned before this grouping existed), not collapsed to one card.
func TestItemsLatestGroupItemsFalse(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Ungrouped Show", now.Add(-1*time.Hour))
	season1ID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-1*time.Hour))
	upsertEpisode(t, st, libID, seriesID, season1ID, "UE1", 1, now.Add(-50*time.Minute))
	upsertEpisode(t, st, libID, seriesID, season1ID, "UE2", 2, now.Add(-40*time.Minute))

	// Grouped (the default): the whole burst collapses to one Series card,
	// confirming this fixture would otherwise group.
	grouped := latestGrouped(t, get, libID, "")
	if len(grouped) != 1 || grouped[0].Type != "Series" {
		t.Fatalf("Items/Latest (grouped) = %+v, want exactly 1 Series card", grouped)
	}

	// groupItems=false lists the episodes themselves — and nothing else. Measured
	// on the reference: the ungrouped row never carries a Season or a Series
	// item of its own, only the concrete media (items.latest.R5).
	items := latestGrouped(t, get, libID, "&groupItems=false")
	if len(items) != 2 {
		t.Fatalf("Items/Latest?groupItems=false = %+v, want the 2 episode rows", items)
	}
	types := map[string]int{}
	for _, it := range items {
		types[it.Type]++
	}
	if types["Episode"] != 2 || types["Season"] != 0 || types["Series"] != 0 {
		t.Errorf("Items/Latest?groupItems=false type counts = %+v, want 2 Episode and no Season or Series", types)
	}
}

// itoa avoids pulling in strconv just for these small loop indices in test
// name construction above.
func itoa(n int) string {
	digits := "0123456789"
	if n < 10 {
		return string(digits[n])
	}
	return string(digits[n/10]) + string(digits[n%10])
}

// markPlayed sets PlayCount=1/Played=true on every itemID given, for userID
// — the same "touched" convention nextUpCandidateForSeries (nextup.go)
// reads via GetPlaystate. Used below to fully or partially watch a series'
// episodes.
func markPlayed(t *testing.T, st storage.PlaystateStore, userID storage.UserID, itemIDs ...storage.ItemID) {
	t.Helper()
	for _, id := range itemIDs {
		if err := st.SetPlaystate(context.Background(), userID, id, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
			t.Fatalf("SetPlaystate(%q): %v", id, err)
		}
	}
}

// TestItemsLatestSeriesGroupingExcludesFullyWatchedSeries: docs/12's
// "Implementation findings" — a series every one of whose episodes is
// played for the requesting user never appears in the grouped result, even
// though its own recency would otherwise place it ahead of a series that
// still has unwatched episodes.
func TestItemsLatestSeriesGroupingExcludesFullyWatchedSeries(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	// Watched Show: newest addition of the two series below, but every
	// episode (including ones outside the window) is marked played.
	watchedSeriesID := upsertSeries(t, st, libID, "Watched Show", now.Add(-100*24*time.Hour))
	watchedSeasonID := upsertSeason(t, st, libID, watchedSeriesID, "Watched Season 1", 1, now.Add(-100*24*time.Hour))
	watchedOldEp := upsertEpisode(t, st, libID, watchedSeriesID, watchedSeasonID, "WS1E1", 1, now.Add(-100*24*time.Hour))
	watchedNewEp := upsertEpisode(t, st, libID, watchedSeriesID, watchedSeasonID, "WS1E2", 2, now.Add(-5*time.Minute))
	markPlayed(t, st, user.ID, watchedOldEp, watchedNewEp)

	// Unwatched Show: older addition than Watched Show, but has no playstate
	// at all — must still appear since Watched Show is excluded.
	unwatchedSeriesID := upsertSeries(t, st, libID, "Unwatched Show", now.Add(-100*24*time.Hour))
	unwatchedSeasonID := upsertSeason(t, st, libID, unwatchedSeriesID, "Unwatched Season 1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, unwatchedSeriesID, unwatchedSeasonID, "US1E1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, unwatchedSeriesID, unwatchedSeasonID, "US1E2", 2, now.Add(-100*24*time.Hour))
	unwatchedNewEp := upsertEpisode(t, st, libID, unwatchedSeriesID, unwatchedSeasonID, "US1E3", 3, now.Add(-15*time.Minute))

	// limit=5, far larger than the number of series that will appear (1) —
	// Watched Show must not consume a slot by being excluded.
	items := latestGrouped(t, get, libID, "&limit=5")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card (fully watched series excluded)", items)
	}
	if items[0].Type != "Episode" || items[0].ID != string(unwatchedNewEp) {
		t.Errorf("card = %+v, want Unwatched Show's episode %q", items[0], unwatchedNewEp)
	}
}

// TestItemsLatestSeriesGroupingPartiallyWatchedSeriesAppears: a series with
// at least one unwatched episode still appears normally, even though other
// episodes of that same series are played.
func TestItemsLatestSeriesGroupingPartiallyWatchedSeriesAppears(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Partial Show", now.Add(-100*24*time.Hour))
	seasonID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-100*24*time.Hour))
	watchedEp := upsertEpisode(t, st, libID, seriesID, seasonID, "PS1E1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesID, seasonID, "PS1E2", 2, now.Add(-100*24*time.Hour)) // left unwatched
	newEp := upsertEpisode(t, st, libID, seriesID, seasonID, "PS1E3", 3, now.Add(-10*time.Minute))
	markPlayed(t, st, user.ID, watchedEp) // only one of three episodes played

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card (partially watched series still appears)", items)
	}
	if items[0].Type != "Episode" || items[0].ID != string(newEp) {
		t.Errorf("card = %+v, want %q", items[0], newEp)
	}
}

// TestItemsLatestSeriesGroupingNeverWatchedSeriesAppears: a series with no
// playstate rows at all for the requesting user appears normally — the
// exclusion only triggers when every episode is explicitly played, not as a
// default for "no watch history".
func TestItemsLatestSeriesGroupingNeverWatchedSeriesAppears(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)
	_ = user

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	seriesID := upsertSeries(t, st, libID, "Never Watched Show", now.Add(-1*time.Hour))
	seasonID := upsertSeason(t, st, libID, seriesID, "Season 1", 1, now.Add(-1*time.Hour))
	// This series' single season has exactly one episode total, so this
	// addition is bulk (episodeCount == seasonTotal, docs/12) and, being a
	// single-season show, the card represents the SERIES.
	upsertEpisode(t, st, libID, seriesID, seasonID, "NW1E1", 1, now.Add(-10*time.Minute))

	items := latestGrouped(t, get, libID, "")
	if len(items) != 1 {
		t.Fatalf("Items/Latest = %+v, want exactly 1 card (never-watched series appears)", items)
	}
	if items[0].Type != "Series" || items[0].ID != string(seriesID) {
		t.Errorf("card = %+v, want Never Watched Show's Series card %q", items[0], seriesID)
	}
}

// TestItemsLatestSeriesGroupingLimitCountsOnlyEligibleSeries: a fully
// watched series excluded ahead of the limit truncation must not consume
// one of the requested slots — with limit=2 and three series (one fully
// watched, ranked first by recency), both remaining eligible series must
// still appear.
func TestItemsLatestSeriesGroupingLimitCountsOnlyEligibleSeries(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	// Series A: newest addition, but fully watched — must be skipped and
	// must not eat into the limit=2 budget below.
	seriesAID := upsertSeries(t, st, libID, "Series A", now.Add(-100*24*time.Hour))
	aSeasonID := upsertSeason(t, st, libID, seriesAID, "A Season 1", 1, now.Add(-100*24*time.Hour))
	aEp := upsertEpisode(t, st, libID, seriesAID, aSeasonID, "AS1E1", 1, now.Add(-5*time.Minute))
	markPlayed(t, st, user.ID, aEp)

	// Series B: next newest, unwatched.
	seriesBID := upsertSeries(t, st, libID, "Series B", now.Add(-100*24*time.Hour))
	bSeasonID := upsertSeason(t, st, libID, seriesBID, "B Season 1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesBID, bSeasonID, "BS1E1", 1, now.Add(-10*time.Minute))

	// Series C: oldest of the three, unwatched.
	seriesCID := upsertSeries(t, st, libID, "Series C", now.Add(-100*24*time.Hour))
	cSeasonID := upsertSeason(t, st, libID, seriesCID, "C Season 1", 1, now.Add(-100*24*time.Hour))
	upsertEpisode(t, st, libID, seriesCID, cSeasonID, "CS1E1", 1, now.Add(-20*time.Minute))

	// Each series here has exactly one season with exactly one episode, so
	// that lone episode is "the entirety of a short/complete season"
	// (docs/12's bulk rule) — the card representing each eligible series is
	// the SERIES itself, not the episode directly (same rule
	// TestItemsLatestSeriesGroupingSingleSeasonShowBulk covers).
	items := latestGrouped(t, get, libID, "&limit=2")
	if len(items) != 2 {
		t.Fatalf("Items/Latest (limit=2) = %+v, want exactly 2 cards (Series A excluded, doesn't consume a slot)", items)
	}
	if items[0].ID != string(seriesBID) {
		t.Errorf("items[0] = %+v, want Series B's card %q", items[0], seriesBID)
	}
	if items[1].ID != string(seriesCID) {
		t.Errorf("items[1] = %+v, want Series C's card %q", items[1], seriesCID)
	}
	for _, it := range items {
		if it.ID == string(seriesAID) {
			t.Errorf("Series A's card leaked into the result: %+v", it)
		}
	}
}

// TestItemsLatestSeriesGroupingHighEpisodeCountSeriesDoesNotHideOthers is a
// regression test for a real production bug (reported live, reproduced
// against a long-lived test deployment with these exact episode counts): tvShowsLatestGrouped
// used to build its candidate pool from a single raw-item-count-bounded
// QueryItems call across the whole library (latestSeriesGroupingPoolSize,
// ~200 items for the default limit=20). A handful of series scanned
// together, with a lopsided episode-count split, could fill that pool
// entirely with the high-episode-count series' own rows — a
// lower-episode-count series scanned moments earlier (so its rows sort
// just past the pool's cutoff) never contributed a single row to the pool,
// and therefore never got grouped into a card at all, at any limit. Fixed
// by ranking series first (QuerySeriesLatestActivity, a GROUP BY series_id
// aggregate) and only then fetching each ranked series' own items — a
// series' presence in the ranking no longer depends on how many rows
// other series in the same scan happen to contribute.
func TestItemsLatestSeriesGroupingHighEpisodeCountSeriesDoesNotHideOthers(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Kids Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	// Four single-season series scanned back-to-back (same real-world
	// shape as the report: four shows scanned within a couple of seconds
	// of each other), oldest-scanned first, with episode counts lopsided
	// enough that the old 200-item pool would have been entirely consumed
	// by the three larger shows before ever reaching the smallest/oldest
	// one — 13 + 50 + 150 = 213, already past the pool's cap, leaving zero
	// room for "Long Series"'s 103 episodes even though it's a perfectly
	// legitimate 4th-most-recent addition among only four series total.
	//
	// Builds items with explicit, self-chosen IDs directly via
	// st.UpsertItem rather than the upsertSeries/upsertSeason/upsertEpisode
	// helpers above: those helpers look their item back up by scanning the
	// library's first 100 items by name (mustFindItemByName), which
	// doesn't scale to this test's 300+ item library.
	seedShow := func(slug, name string, episodeCount int, blockStart time.Time) storage.ItemID {
		seriesID := storage.ItemID(slug + "-series")
		if err := st.UpsertItem(context.Background(), storage.Item{
			ID: seriesID, Type: storage.ItemTypeSeries, LibraryID: libID,
			Name: name, Path: "/media/series/" + slug, DateCreated: blockStart,
		}); err != nil {
			t.Fatalf("UpsertItem series %q: %v", name, err)
		}
		seasonID := storage.ItemID(slug + "-season1")
		if err := st.UpsertItem(context.Background(), storage.Item{
			ID: seasonID, Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID,
			Name: name + " Season 1", Path: "/media/series/" + slug + "/season1", DateCreated: blockStart,
		}); err != nil {
			t.Fatalf("UpsertItem season %q: %v", name, err)
		}
		for i := 0; i < episodeCount; i++ {
			idx := i + 1
			epID := storage.ItemID(fmt.Sprintf("%s-ep%d", slug, idx))
			if err := st.UpsertItem(context.Background(), storage.Item{
				ID: epID, Type: storage.ItemTypeEpisode, LibraryID: libID, ParentID: &seasonID, SeriesID: &seriesID, SeasonID: &seasonID,
				Name: fmt.Sprintf("%s E%d", name, idx), IndexNumber: &idx,
				Path:        fmt.Sprintf("/media/series/%s/season1/e%d.mkv", slug, idx),
				DateCreated: blockStart.Add(time.Duration(i) * time.Millisecond),
			}); err != nil {
				t.Fatalf("UpsertItem episode %q #%d: %v", name, idx, err)
			}
		}
		return seriesID
	}

	longSeriesID := seedShow("longseries", "Long Series", 103, now.Add(-40*time.Second)) // scanned first (oldest)
	exampleShowID := seedShow("exampleshow", "Example Show", 150, now.Add(-30*time.Second))
	misID := seedShow("mis", "MIS", 50, now.Add(-20*time.Second))
	omegaID := seedShow("omega", "Omega Series", 13, now.Add(-10*time.Second)) // scanned last (newest)

	items := latestGrouped(t, get, libID, "&limit=4")
	if len(items) != 4 {
		t.Fatalf("Items/Latest (limit=4) = %+v, want exactly 4 cards (one per series)", items)
	}

	gotIDs := make([]string, len(items))
	for i, it := range items {
		gotIDs[i] = it.ID
	}
	wantIDs := []string{string(omegaID), string(misID), string(exampleShowID), string(longSeriesID)}
	for i, want := range wantIDs {
		if gotIDs[i] != want {
			t.Errorf("items[%d].ID = %q, want %q (newest-series-addition-first order: %v)", i, gotIDs[i], want, gotIDs)
		}
	}

	found := false
	for _, it := range items {
		if it.ID == string(longSeriesID) {
			found = true
		}
	}
	if !found {
		t.Errorf("Long Series's 103-episode series never appeared despite being the 4th-most-recent of only 4 series — the crowding-out bug regressed: %+v", items)
	}
}

// upsertMovie is upsertSeries without the show plumbing.
func upsertMovie(t *testing.T, st storage.ItemStore, libID storage.LibraryID, name string, dateCreated time.Time) storage.ItemID {
	t.Helper()
	item := storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: name,
		Path: "/media/movies/" + name + ".mp4", DateCreated: dateCreated,
	}
	if err := st.UpsertItem(context.Background(), item); err != nil {
		t.Fatalf("UpsertItem movie %q: %v", name, err)
	}
	return mustFindItemByName(t, st, libID, name)
}

// TestItemsLatestGroupsSeriesWithoutParent: the home row asks for
// /Items/Latest with no parentId, and it gets one card per series there too
// (items.latest.R4). Before this, the unscoped row listed every episode, its
// season and the series itself. Order is each series' newest addition, so a
// show added after a movie sits above it even though the series item itself
// is older. Measured on the reference.
func TestItemsLatestGroupsSeriesWithoutParent(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "erin", "erinpass")
	token := loginToken(t, ts.URL, user.Name, "erinpass")
	get := authedClient(t, ts.URL, token)

	now := time.Now().UTC().Truncate(time.Second)
	moviesLib := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	showsLib := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)

	upsertMovie(t, st, moviesLib, "Old Movie", now.Add(-3*time.Hour))
	upsertMovie(t, st, moviesLib, "New Movie", now.Add(-30*time.Minute))

	showA := upsertSeries(t, st, showsLib, "Show A", now.Add(-6*time.Hour))
	seasonA := upsertSeason(t, st, showsLib, showA, "Season 1", 1, now.Add(-6*time.Hour))
	upsertEpisode(t, st, showsLib, showA, seasonA, "A1", 1, now.Add(-2*time.Hour))
	upsertEpisode(t, st, showsLib, showA, seasonA, "A2", 2, now.Add(-1*time.Hour))

	showB := upsertSeries(t, st, showsLib, "Show B", now.Add(-5*time.Hour))
	seasonB := upsertSeason(t, st, showsLib, showB, "Season 1", 1, now.Add(-5*time.Hour))
	upsertEpisode(t, st, showsLib, showB, seasonB, "B1", 1, now.Add(-10*time.Minute))
	upsertEpisode(t, st, showsLib, showB, seasonB, "B2", 2, now.Add(-5*time.Minute))

	row := latestRow(t, get, "?limit=50")
	if len(row) != 4 {
		t.Fatalf("/Items/Latest = %+v, want Show B, New Movie, Show A, Old Movie", row)
	}
	want := []string{"Show B", "New Movie", "Show A", "Old Movie"}
	for i, w := range want {
		if row[i].Name != w {
			t.Fatalf("/Items/Latest = %v, want %v", rowNames(row), want)
		}
	}
	for _, it := range row {
		if it.Type == "Episode" || it.Type == "Season" {
			t.Fatalf("/Items/Latest returned a %s row: %v", it.Type, rowNames(row))
		}
	}
	if row[0].Type != "Series" || row[2].Type != "Series" {
		t.Fatalf("/Items/Latest = %v, want the show rows to be Series cards", rowNames(row))
	}

	// limit counts cards: two series worth of episodes must not eat the row.
	short := latestRow(t, get, "?limit=2")
	if len(short) != 2 || short[0].Name != "Show B" || short[1].Name != "New Movie" {
		t.Fatalf("/Items/Latest?limit=2 = %v, want Show B and New Movie", rowNames(short))
	}

	// groupItems=false lists the episodes and no Season or Series (R5).
	flat := latestRow(t, get, "?limit=50&groupItems=false")
	types := map[string]int{}
	for _, it := range flat {
		types[it.Type]++
	}
	if types["Episode"] != 4 || types["Season"] != 0 || types["Series"] != 0 {
		t.Fatalf("/Items/Latest?groupItems=false types = %+v, want 4 Episode and no Season or Series", types)
	}
}

// latestRow issues GET /Items/Latest with a raw query string and decodes the
// array handleItemsLatest returns.
func latestRow(t *testing.T, get func(method, path string) *http.Response, query string) []baseItemDto {
	t.Helper()
	resp := get(http.MethodGet, "/Items/Latest"+query)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /Items/Latest%s status = %d, want 200", query, resp.StatusCode)
	}
	var items []baseItemDto
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		t.Fatalf("decoding /Items/Latest%s: %v", query, err)
	}
	return items
}

func rowNames(items []baseItemDto) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Type+":"+it.Name)
	}
	return out
}

// TestItemsLatestNeverCardsAnItemWithNoMedia: a series folder that holds no
// media still becomes a Series row (and an empty Season folder still becomes a
// Season row) — measured on the reference, which lists both in /Items and in
// /Shows/{id}/Seasons — but neither is a card in the row: activity here is
// media arriving, and a row with nothing inside never answers one
// (items.latest.R7). A season of a series that does have episodes is not carded
// either while it holds none.
func TestItemsLatestNeverCardsAnItemWithNoMedia(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "gina", "ginapass")
	token := loginToken(t, ts.URL, user.Name, "ginapass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Legacy Shows", storage.CollectionTypeTVShows)
	now := time.Now().UTC()

	// A leftover folder: a series and a season, no episode anywhere.
	emptySeriesID := upsertSeries(t, st, libID, "Empty Show", now.Add(-2*time.Hour))
	emptySeasonID := upsertSeason(t, st, libID, emptySeriesID, "Season 1", 1, now.Add(-90*time.Minute))

	if cards := latestGrouped(t, get, libID, "&limit=10"); len(cards) != 0 {
		t.Fatalf("/Items/Latest carded a show that holds no episode: %v", rowNames(cards))
	}

	// The catalog still has both rows: this rule moves the row, not the items.
	root := "/Items?parentId=" + string(libID) + "&recursive=true&includeItemTypes="
	if series := itemByID(t, get, root+"Series", string(emptySeriesID)); series.Name != "Empty Show" {
		t.Fatalf("the Series row must survive: %+v", series)
	}
	if season := itemByID(t, get, "/Items?parentId="+string(emptySeriesID)+"&includeItemTypes=Season", string(emptySeasonID)); season.Name != "Season 1" {
		t.Fatalf("the Season row must survive: %+v", season)
	}

	// A series with media, and a second season folder that arrived later but
	// holds nothing: the card belongs to the media, never to the empty season.
	halfSeriesID := upsertSeries(t, st, libID, "Half Show", now.Add(-3*time.Hour))
	halfSeasonID := upsertSeason(t, st, libID, halfSeriesID, "Season 1", 1, now.Add(-3*time.Hour))
	episodeID := upsertEpisode(t, st, libID, halfSeriesID, halfSeasonID, "HS1E1", 1, now.Add(-1*time.Hour))
	emptyLateSeasonID := upsertSeason(t, st, libID, halfSeriesID, "Season 2", 2, now.Add(-30*time.Minute))

	cards := latestGrouped(t, get, libID, "&limit=10")
	if len(cards) != 1 {
		t.Fatalf("/Items/Latest = %v, want one card for the series that has an episode", rowNames(cards))
	}
	if cards[0].ID == string(emptyLateSeasonID) {
		t.Fatalf("the card is the empty Season 2, want the series or its episode")
	}
	if cards[0].ID != string(episodeID) && cards[0].ID != string(halfSeriesID) {
		t.Fatalf("card = %s:%s, want Half Show's episode or the series", cards[0].Type, cards[0].Name)
	}
}
