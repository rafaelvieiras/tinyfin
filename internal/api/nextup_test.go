package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// seedTestEpisode inserts a series -> season -> episode chain (creating the
// series/season the first time a given name pair is seen, reusing them
// otherwise) and returns the episode's ID. Mirrors the shape
// TestShowSeasonsAndEpisodes (library_test.go) already builds by hand, but
// callable per-episode so nextup_test.go's setup functions read as a plain
// list of episodes rather than a hand-rolled nested loop each time.
func seedTestEpisode(t *testing.T, st storage.ItemStore, libID storage.LibraryID, seriesID, seasonID storage.ItemID, season, episode int, name string) storage.ItemID {
	t.Helper()
	seasonIdx := season
	epIdx := episode
	ep := storage.Item{
		Type:              storage.ItemTypeEpisode,
		LibraryID:         libID,
		ParentID:          &seasonID,
		SeriesID:          &seriesID,
		SeasonID:          &seasonID,
		ParentIndexNumber: &seasonIdx,
		IndexNumber:       &epIdx,
		Name:              name,
		Path:              "/media/" + name,
	}
	if err := st.UpsertItem(context.Background(), ep); err != nil {
		t.Fatalf("UpsertItem(%q): %v", name, err)
	}
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{
		SeriesID:  &seriesID,
		ItemTypes: []storage.ItemType{storage.ItemTypeEpisode},
		Limit:     1000,
	})
	if err != nil {
		t.Fatalf("QueryItems finding %q: %v", name, err)
	}
	for _, it := range page.Items {
		if it.Name == name {
			return it.ID
		}
	}
	t.Fatalf("could not find just-inserted episode %q", name)
	return ""
}

// seedTestSeries creates a series with one season and returns
// (seriesID, seasonID).
func seedTestSeries(t *testing.T, st storage.ItemStore, libID storage.LibraryID, seriesName, seasonName string) (storage.ItemID, storage.ItemID) {
	t.Helper()
	series := storage.Item{Type: storage.ItemTypeSeries, LibraryID: libID, Name: seriesName, Path: "/media/" + seriesName}
	if err := st.UpsertItem(context.Background(), series); err != nil {
		t.Fatalf("UpsertItem series %q: %v", seriesName, err)
	}
	seriesID := mustFindItemByName(t, st, libID, seriesName)

	idx := 1
	season := storage.Item{Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID, Name: seasonName, IndexNumber: &idx, Path: "/media/" + seriesName + "/" + seasonName}
	if err := st.UpsertItem(context.Background(), season); err != nil {
		t.Fatalf("UpsertItem season %q: %v", seasonName, err)
	}
	seasonID := mustFindItemByName(t, st, libID, seasonName)
	return seriesID, seasonID
}

// TestNextUpNothingWatched regression-guards the naive-but-wrong reading of
// "next up" as "the first unwatched episode of every series" — confirmed
// against a real Jellyfin server (reference server) that a series with zero
// playback activity produces no NextUp entry at all.
func TestNextUpNothingWatched(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Untouched Series", "Season 1")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Untouched Episode 1")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Untouched Episode 2")

	resp := get(http.MethodGet, "/Shows/NextUp")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 0 {
		t.Errorf("Items = %+v, want empty (no series has any playback activity)", result.Items)
	}
}

// TestNextUpAdvancesSequentially regression-guards the core rule: after
// watching episode N, NextUp reports episode N+1 — confirmed against a real
// Jellyfin server the same way.
func TestNextUpAdvancesSequentially(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Sequential Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Sequential Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Sequential Episode 2")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 3, "Sequential Episode 3")

	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate ep1: %v", err)
	}

	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(ep2) {
		t.Fatalf("Items = %+v, want exactly episode 2 (%s)", result.Items, ep2)
	}
	if result.Items[0].SeriesName != "Sequential Series" {
		t.Errorf("SeriesName = %q, want %q", result.Items[0].SeriesName, "Sequential Series")
	}
}

// TestNextUpSkipsAheadByOrderNotFirstUnwatched regression-guards a
// non-obvious rule confirmed against a real Jellyfin server (reference server): marking episode 5 of an otherwise-untouched series played
// advances NextUp straight to episode 6 — it does NOT fall back to episode
// 1 (the first unwatched episode overall), even though 1-4 were never
// watched. A naive "earliest unwatched" implementation of this endpoint
// would fail this test.
func TestNextUpSkipsAheadByOrderNotFirstUnwatched(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Skip Ahead Series", "Season 1")
	for i := 1; i <= 4; i++ {
		seedTestEpisode(t, st, libID, seriesID, seasonID, 1, i, "Skip Episode "+string(rune('0'+i)))
	}
	ep5 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 5, "Skip Episode 5")
	ep6 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 6, "Skip Episode 6")

	if err := st.SetPlaystate(context.Background(), user.ID, ep5, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate ep5: %v", err)
	}

	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(ep6) {
		t.Fatalf("Items = %+v, want exactly episode 6 (%s), not episode 1", result.Items, ep6)
	}
}

// TestNextUpCrossesSeasonBoundary regression-guards the season-boundary
// case, confirmed against a real Jellyfin server: finishing every episode
// of season 1 advances NextUp to season 2 episode 1, using the same
// ParentIndexNumber-then-IndexNumber order handleShowEpisodes already
// applies for a series' flattened episode list (library.go).
func TestNextUpCrossesSeasonBoundary(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	series := storage.Item{Type: storage.ItemTypeSeries, LibraryID: libID, Name: "Multi-Season Series", Path: "/media/multi"}
	if err := st.UpsertItem(context.Background(), series); err != nil {
		t.Fatalf("UpsertItem series: %v", err)
	}
	seriesID := mustFindItemByName(t, st, libID, "Multi-Season Series")

	s1idx, s2idx := 1, 2
	season1 := storage.Item{Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID, Name: "Season One", IndexNumber: &s1idx, Path: "/media/multi/s1"}
	if err := st.UpsertItem(context.Background(), season1); err != nil {
		t.Fatalf("UpsertItem season1: %v", err)
	}
	season1ID := mustFindItemByName(t, st, libID, "Season One")
	season2 := storage.Item{Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID, Name: "Season Two", IndexNumber: &s2idx, Path: "/media/multi/s2"}
	if err := st.UpsertItem(context.Background(), season2); err != nil {
		t.Fatalf("UpsertItem season2: %v", err)
	}
	season2ID := mustFindItemByName(t, st, libID, "Season Two")

	s1e1 := seedTestEpisode(t, st, libID, seriesID, season1ID, 1, 1, "S1E1")
	s1e2 := seedTestEpisode(t, st, libID, seriesID, season1ID, 1, 2, "S1E2")
	s2e1 := seedTestEpisode(t, st, libID, seriesID, season2ID, 2, 1, "S2E1")

	for _, id := range []storage.ItemID{s1e1, s1e2} {
		if err := st.SetPlaystate(context.Background(), user.ID, id, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
			t.Fatalf("SetPlaystate %s: %v", id, err)
		}
	}

	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(s2e1) {
		t.Fatalf("Items = %+v, want exactly season 2 episode 1 (%s)", result.Items, s2e1)
	}
}

// TestNextUpResumableEpisode regression-guards the in-progress case,
// confirmed against a real Jellyfin server: an episode with a saved,
// unfinished resume position (touched — PlayCount > 0 — but not Played)
// surfaces as its own NextUp entry, even with no other episode of the
// series ever watched. enableResumable=false excludes the series entirely
// instead (not falling back to any other candidate) — also confirmed.
func TestNextUpResumableEpisode(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Resumable Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Resumable Episode 1")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Resumable Episode 2")

	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{
		Played:                false,
		PlayCount:             1,
		PlaybackPositionTicks: 3_000_000_000,
	}); err != nil {
		t.Fatalf("SetPlaystate ep1: %v", err)
	}

	// Default (enableResumable absent, defaults true): episode 1 itself.
	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(ep1) {
		t.Fatalf("Items = %+v, want exactly the resumable episode 1 (%s)", result.Items, ep1)
	}

	// enableResumable=false: series excluded entirely, not episode 2.
	resp2 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID)+"&enableResumable=false")
	defer resp2.Body.Close()
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result2.Items) != 0 {
		t.Fatalf("Items = %+v, want empty with enableResumable=false", result2.Items)
	}
}

// TestNextUpSeriesIDFilter regression-guards the seriesId query param
// scoping the response to just that series (the series detail page's call
// shape), confirmed against a real Jellyfin server.
func TestNextUpSeriesIDFilter(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)

	seriesAID, seasonAID := seedTestSeries(t, st, libID, "Series A", "Season 1")
	epA1 := seedTestEpisode(t, st, libID, seriesAID, seasonAID, 1, 1, "A Episode 1")
	epA2 := seedTestEpisode(t, st, libID, seriesAID, seasonAID, 1, 2, "A Episode 2")

	seriesBID, seasonBID := seedTestSeries(t, st, libID, "Series B", "Season 1")
	epB1 := seedTestEpisode(t, st, libID, seriesBID, seasonBID, 1, 1, "B Episode 1")
	epB2 := seedTestEpisode(t, st, libID, seriesBID, seasonBID, 1, 2, "B Episode 2")

	if err := st.SetPlaystate(context.Background(), user.ID, epA1, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate A1: %v", err)
	}
	if err := st.SetPlaystate(context.Background(), user.ID, epB1, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate B1: %v", err)
	}

	// No seriesId: both series' candidates come back.
	all := get(http.MethodGet, "/Shows/NextUp")
	defer all.Body.Close()
	var allResult baseItemDtoQueryResult
	if err := json.NewDecoder(all.Body).Decode(&allResult); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(allResult.Items) != 2 {
		t.Fatalf("Items = %+v, want 2 (one per series)", allResult.Items)
	}

	// seriesId=A: only A's candidate.
	scoped := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesAID))
	defer scoped.Body.Close()
	var scopedResult baseItemDtoQueryResult
	if err := json.NewDecoder(scoped.Body).Decode(&scopedResult); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(scopedResult.Items) != 1 || scopedResult.Items[0].ID != string(epA2) {
		t.Fatalf("Items = %+v, want exactly A's episode 2 (%s)", scopedResult.Items, epA2)
	}

	// SeriesId=A, PascalCase — the casing jellyfin-web's series-detail-page
	// call actually sends (confirmed live via Playwright). Regression
	// guard for the bug where handleShowsNextUp read the raw,
	// case-sensitive r.URL.Query() and so never matched "SeriesId",
	// silently falling back to "every series" and leaking another
	// series' episode into this series' "Next Up" widget.
	pascalScoped := get(http.MethodGet, "/Shows/NextUp?SeriesId="+string(seriesAID))
	defer pascalScoped.Body.Close()
	var pascalResult baseItemDtoQueryResult
	if err := json.NewDecoder(pascalScoped.Body).Decode(&pascalResult); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(pascalResult.Items) != 1 || pascalResult.Items[0].ID != string(epA2) {
		t.Fatalf("Items (SeriesId, PascalCase) = %+v, want exactly A's episode 2 (%s)", pascalResult.Items, epA2)
	}

	_ = epB2
}

// TestNextUpEnableTotalRecordCountFalse regression-guards a genuine
// divergence from GET /Items' own EnableTotalRecordCount=false behavior
// (resolveTotalRecordCount, library.go): confirmed against a real Jellyfin
// server that GET /Shows/NextUp reports TotalRecordCount 0 (not the
// current page's own item count) when this is "false".
func TestNextUpEnableTotalRecordCountFalse(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Count Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Count Episode 1")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Count Episode 2")
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{Played: true, PlayCount: 1}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}

	resp := get(http.MethodGet, "/Shows/NextUp?enableTotalRecordCount=false")
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("len(Items) = %d, want 1", len(result.Items))
	}
	if result.TotalRecordCount != 0 {
		t.Errorf("TotalRecordCount = %d, want 0 (NextUp's EnableTotalRecordCount=false always reports 0, unlike GET /Items)", result.TotalRecordCount)
	}

	resp2 := get(http.MethodGet, "/Shows/NextUp")
	defer resp2.Body.Close()
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if result2.TotalRecordCount != 1 {
		t.Errorf("TotalRecordCount (no param) = %d, want 1", result2.TotalRecordCount)
	}
}

// TestNextUpDateCutoffExcludesStaleProgress regression-guards
// nextUpDateCutoff, confirmed against a real Jellyfin server to be a
// *minimum* bound: a series is only included when its last playback
// activity is at or after the cutoff, not before it.
func TestNextUpDateCutoffExcludesStaleProgress(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Stale Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Stale Episode 1")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Stale Episode 2")

	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{
		Played: true, PlayCount: 1, LastPlayedDate: &old,
	}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}

	// Cutoff in the future relative to the watch date: excluded from the
	// all-series list (the cutoff is applied inside the reference's series
	// selection). UTC so the formatted value ends in "Z" rather than a
	// "+HH:MM" offset — a literal "+" in a raw query string (not passed
	// through url.Values.Encode) would otherwise be read back as a space by
	// the server's query parser.
	future := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	resp := get(http.MethodGet, "/Shows/NextUp?nextUpDateCutoff="+future)
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 0 {
		t.Errorf("Items = %+v, want empty (cutoff after last activity)", result.Items)
	}

	// Cutoff before the watch date: included.
	past := time.Now().Add(-60 * 24 * time.Hour).UTC().Format(time.RFC3339)
	resp2 := get(http.MethodGet, "/Shows/NextUp?nextUpDateCutoff="+past)
	defer resp2.Body.Close()
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result2.Items) != 1 {
		t.Errorf("Items = %+v, want 1 (cutoff before last activity)", result2.Items)
	}

	// Named series: the reference answers that series directly and never
	// applies the cutoff (items.nextup.R4), so the same future cutoff still
	// lists the series' candidate.
	resp3 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID)+"&nextUpDateCutoff="+future)
	defer resp3.Body.Close()
	var result3 baseItemDtoQueryResult
	if err := json.NewDecoder(resp3.Body).Decode(&result3); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result3.Items) != 1 {
		t.Errorf("Items = %+v, want 1 (seriesId skips the cutoff)", result3.Items)
	}
}

// TestNextUpUnplayedEpisodeWithAPlayCountDoesNotHideTheNext reproduces the
// production shape of 21/dez/2026: E1 is fully played, E2 carries a playstate
// that is not played, has no position and a play count of one (the episode
// was started and stopped at zero, or a played mark was undone). The
// reference server answers E2 with enableResumable both true and false: the
// starting point is the last episode the user *played*, and a candidate at
// position zero is not resumable.
func TestNextUpUnplayedEpisodeWithAPlayCountDoesNotHideTheNext(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Zero Position Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Zero Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Zero Episode 2")
	seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 3, "Zero Episode 3")

	earlier := time.Now().Add(-8 * time.Hour).UTC()
	later := time.Now().Add(-1 * time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{
		Played: true, PlayCount: 2, LastPlayedDate: &later,
	}); err != nil {
		t.Fatalf("SetPlaystate ep1: %v", err)
	}
	if err := st.SetPlaystate(context.Background(), user.ID, ep2, storage.Playstate{
		Played: false, PlayCount: 1, LastPlayedDate: &earlier,
	}); err != nil {
		t.Fatalf("SetPlaystate ep2: %v", err)
	}

	for _, path := range []string{
		"/Shows/NextUp?seriesId=" + string(seriesID),
		"/Shows/NextUp?seriesId=" + string(seriesID) + "&enableResumable=false",
	} {
		resp := get(http.MethodGet, path)
		var result baseItemDtoQueryResult
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			resp.Body.Close()
			t.Fatalf("%s: decoding response: %v", path, err)
		}
		resp.Body.Close()
		if len(result.Items) != 1 || result.Items[0].ID != string(ep2) {
			t.Fatalf("%s: Items = %+v, want exactly episode 2 (%s)", path, result.Items, ep2)
		}
	}
}

// TestNextUpWithoutAPlayedEpisodeStartsAtTheFirstEpisode pins the other half
// of the same rule: with no played episode the start of the series is the
// starting point, whatever episode carries unplayed activity — so an
// unplayed episode at position zero does not move the candidate further in.
func TestNextUpWithoutAPlayedEpisodeStartsAtTheFirstEpisode(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "No Played Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "No Played Episode 1")
	ep3 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 3, "No Played Episode 3")

	at := time.Now().Add(-2 * time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, ep3, storage.Playstate{
		Played: false, PlayCount: 1, LastPlayedDate: &at,
	}); err != nil {
		t.Fatalf("SetPlaystate ep3: %v", err)
	}

	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID)+"&enableResumable=false")
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(ep1) {
		t.Fatalf("Items = %+v, want episode 1 (%s): nothing is played, so the series starts at its first episode", result.Items, ep1)
	}
}

// TestNextUpIgnoresSeasonZeroSpecials guards the reference's own
// ParentIndexNumber != 0 filter: a special in season 0 is neither the
// starting point nor the candidate, even though it sorts first.
func TestNextUpIgnoresSeasonZeroSpecials(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	token := loginToken(t, ts.URL, user.Name, "davepass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "Specials Series", "Season 1")
	zero := 0
	specials := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID,
		Name: "Specials", IndexNumber: &zero, Path: "/media/Specials Series/Specials",
	}
	if err := st.UpsertItem(context.Background(), specials); err != nil {
		t.Fatalf("UpsertItem specials season: %v", err)
	}
	specialsID := mustFindItemByName(t, st, libID, "Specials")
	ep01 := seedTestEpisode(t, st, libID, seriesID, specialsID, 0, 1, "Special Episode 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Specialless Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Specialless Episode 2")
	_ = ep01

	watchedAt := time.Now().Add(-time.Hour)
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{
		Played: true, PlayCount: 2, LastPlayedDate: &watchedAt,
	}); err != nil {
		t.Fatalf("SetPlaystate ep1: %v", err)
	}
	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID)+"&enableResumable=false")
	defer resp.Body.Close()
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result.Items) != 1 || result.Items[0].ID != string(ep2) {
		t.Fatalf("Items = %+v, want episode 2 (%s), never the season 0 special", result.Items, ep2)
	}

	// Same series with only a resumed first regular episode: the special
	// must not stand in for it, so the series is dropped with
	// enableResumable=false.
	second, season2 := seedTestSeries(t, st, libID, "Specials Resume Series", "Season 1")
	specials2 := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &second, SeriesID: &second,
		Name: "Specials 2", IndexNumber: &zero, Path: "/media/Specials Resume Series/Specials",
	}
	if err := st.UpsertItem(context.Background(), specials2); err != nil {
		t.Fatalf("UpsertItem specials2: %v", err)
	}
	specials2ID := mustFindItemByName(t, st, libID, "Specials 2")
	seedTestEpisode(t, st, libID, second, specials2ID, 0, 1, "Special Resume Episode 1")
	epR1 := seedTestEpisode(t, st, libID, second, season2, 1, 1, "Resumed Episode 1")
	seedTestEpisode(t, st, libID, second, season2, 1, 2, "Resumed Episode 2")
	resumedAt := time.Now().Add(-30 * time.Minute)
	if err := st.SetPlaystate(context.Background(), user.ID, epR1, storage.Playstate{
		Played: false, PlayCount: 1, PlaybackPositionTicks: 3_000_000_000,
		LastPlayedDate: &resumedAt,
	}); err != nil {
		t.Fatalf("SetPlaystate epR1: %v", err)
	}
	resp2 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(second)+"&enableResumable=false")
	defer resp2.Body.Close()
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(result2.Items) != 0 {
		t.Fatalf("Items = %+v, want empty (candidate is the resumed regular episode, not a season 0 special)", result2.Items)
	}
}

// airsPtr is a local helper for the airs positions of a special.
func airsPtr(v int) *int { return &v }

// seedSpecialEpisode inserts a season 0 episode carrying an airs position
// relative to the regular run, and returns its identifier.
func seedSpecialEpisode(t *testing.T, st storage.ItemStore, libID storage.LibraryID, seriesID, seasonID storage.ItemID, index int, beforeSeason, beforeEpisode, afterSeason *int, name string) storage.ItemID {
	t.Helper()
	zero := 0
	ep := storage.Item{
		Type:                    storage.ItemTypeEpisode,
		LibraryID:               libID,
		ParentID:                &seasonID,
		SeriesID:                &seriesID,
		SeasonID:                &seasonID,
		ParentIndexNumber:       &zero,
		IndexNumber:             &index,
		AirsBeforeSeasonNumber:  beforeSeason,
		AirsBeforeEpisodeNumber: beforeEpisode,
		AirsAfterSeasonNumber:   afterSeason,
		Name:                    name,
		Path:                    "/media/" + name,
	}
	if err := st.UpsertItem(context.Background(), ep); err != nil {
		t.Fatalf("UpsertItem(%q): %v", name, err)
	}
	page, err := st.QueryItems(context.Background(), storage.ItemFilter{
		SeriesID:  &seriesID,
		ItemTypes: []storage.ItemType{storage.ItemTypeEpisode},
		Limit:     1000,
	})
	if err != nil {
		t.Fatalf("QueryItems finding %q: %v", name, err)
	}
	for _, it := range page.Items {
		if it.Name == name {
			return it.ID
		}
	}
	t.Fatalf("could not find just-inserted special %q", name)
	return ""
}

// TestNextUpUserIdHonored guards UserId on NextUp being resolved like every
// other item route (items.nextup.R7, items.user.R1-R5): an administrator
// reads another user's entries, a non-administrator gets 403 for another user,
// an unknown id 404 and a malformed id 400; own and all-zero ids are the
// caller's own.
func TestNextUpUserIdHonored(t *testing.T) {
	ts, st := newTestServer(t)
	admin := createTestAdminUser(t, st, "admin", "adminpass")
	dave := createTestUser(t, st, "dave", "davepass")
	adminGet := authedClient(t, ts.URL, loginToken(t, ts.URL, admin.Name, "adminpass"))
	daveGet := authedClient(t, ts.URL, loginToken(t, ts.URL, dave.Name, "davepass"))

	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)
	seriesID, seasonID := seedTestSeries(t, st, libID, "User Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "User Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "User Episode 2")
	at := time.Now().Add(-time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), dave.ID, ep1, storage.Playstate{
		Played: true, PlayCount: 1, LastPlayedDate: &at,
	}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}

	// Administrator naming dave: dave's candidate (episode 2).
	resp := adminGet(http.MethodGet, "/Shows/NextUp?userId="+string(dave.ID))
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp.Body.Close()
	if len(result.Items) != 1 || result.Items[0].ID != string(ep2) {
		t.Fatalf("admin userId=dave: Items = %+v, want episode 2 (%s)", result.Items, ep2)
	}

	// Administrator with no userId: the administrator's own (empty) list.
	resp = adminGet(http.MethodGet, "/Shows/NextUp")
	_ = json.NewDecoder(resp.Body).Decode(&result)
	resp.Body.Close()
	if len(result.Items) != 0 {
		t.Fatalf("admin own: Items = %+v, want empty", result.Items)
	}

	// Non-administrator naming the administrator: 403.
	resp = daveGet(http.MethodGet, "/Shows/NextUp?userId="+string(admin.ID))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("non-admin asking for another user: status = %d, want 403", resp.StatusCode)
	}

	// Administrator naming nobody: 404.
	resp = adminGet(http.MethodGet, "/Shows/NextUp?userId=0123456789abcdef0123456789abcdef")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown userId: status = %d, want 404", resp.StatusCode)
	}

	// Malformed id: 400.
	resp = adminGet(http.MethodGet, "/Shows/NextUp?userId=not-a-guid")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed userId: status = %d, want 400", resp.StatusCode)
	}

	// Own id and the all-zero id behave as absent: dave's own list.
	for _, q := range []string{"?userId=" + string(dave.ID), "?userId=00000000000000000000000000000000"} {
		resp = daveGet(http.MethodGet, "/Shows/NextUp"+q)
		_ = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if len(result.Items) != 1 || result.Items[0].ID != string(ep2) {
			t.Errorf("dave NextUp%s: Items = %+v, want episode 2 (%s)", q, result.Items, ep2)
		}
	}
}

// TestNextUpEnableRewatching guards the reference's rewatch rule (items.nextup.R5):
// the entry is the first episode already played after the most recently played
// one by date, added next to the normal entry, and ordered by that date. All
// played in their original order leaves nothing after the most recent one.
func TestNextUpEnableRewatching(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	get := authedClient(t, ts.URL, loginToken(t, ts.URL, user.Name, "davepass"))
	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)

	seriesID, seasonID := seedTestSeries(t, st, libID, "Rewatch Series", "Season 1")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Rewatch Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Rewatch Episode 2")
	ep3 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 3, "Rewatch Episode 3")
	ep4 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 4, "Rewatch Episode 4")

	older := time.Now().Add(-3 * time.Hour).UTC()
	newer := time.Now().Add(-1 * time.Hour).UTC()
	// E1 played most recently, E3 played earlier: the normal entry follows E3
	// (E4), and with enableRewatching the rewatch entry is the first played
	// episode after E1 — E3 — listed first because E1's date is newer.
	for _, ps := range []struct {
		id storage.ItemID
		at time.Time
	}{{ep1, newer}, {ep3, older}} {
		if err := st.SetPlaystate(context.Background(), user.ID, ps.id, storage.Playstate{
			Played: true, PlayCount: 1, LastPlayedDate: &ps.at,
		}); err != nil {
			t.Fatalf("SetPlaystate: %v", err)
		}
	}
	_ = ep2

	plain := get(http.MethodGet, "/Shows/NextUp")
	var plainResult baseItemDtoQueryResult
	if err := json.NewDecoder(plain.Body).Decode(&plainResult); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	plain.Body.Close()
	if len(plainResult.Items) != 1 || plainResult.Items[0].ID != string(ep4) {
		t.Fatalf("without rewatch: Items = %+v, want only episode 4 (%s)", plainResult.Items, ep4)
	}

	resp := get(http.MethodGet, "/Shows/NextUp?enableRewatching=true")
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp.Body.Close()
	if len(result.Items) != 2 || result.Items[0].ID != string(ep3) || result.Items[1].ID != string(ep4) {
		t.Fatalf("with rewatch: Items = %+v, want [episode 3 (%s), episode 4 (%s)]", result.Items, ep3, ep4)
	}

	// Played in the order they aired: nothing comes after the most recent
	// played episode, so no rewatch entry.
	series2, season2 := seedTestSeries(t, st, libID, "Ordered Rewatch Series", "Season 1")
	o1 := seedTestEpisode(t, st, libID, series2, season2, 1, 1, "Ordered Rewatch Episode 1")
	o2 := seedTestEpisode(t, st, libID, series2, season2, 1, 2, "Ordered Rewatch Episode 2")
	first := time.Now().Add(-4 * time.Hour).UTC()
	second := time.Now().Add(-2 * time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, o1, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &first}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}
	if err := st.SetPlaystate(context.Background(), user.ID, o2, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &second}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}
	resp2 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(series2)+"&enableRewatching=true")
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp2.Body.Close()
	if len(result2.Items) != 0 {
		t.Fatalf("ordered rewatch: Items = %+v, want empty", result2.Items)
	}
}

// TestNextUpSpecialsAirsInterleaving guards the reference's specials pass
// (items.nextup.R6): a season 0 special with an airs position joins the order
// around the regular episodes; the candidate is the first unplayed episode
// after the starting point in that merged order.
func TestNextUpSpecialsAirsInterleaving(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	get := authedClient(t, ts.URL, loginToken(t, ts.URL, user.Name, "davepass"))
	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)

	seriesID, seasonID := seedTestSeries(t, st, libID, "Specials Order Series", "Season 1")
	specials := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID,
		Name: "Specials", IndexNumber: airsPtr(0), Path: "/media/Specials Order Series/Specials",
	}
	if err := st.UpsertItem(context.Background(), specials); err != nil {
		t.Fatalf("UpsertItem specials: %v", err)
	}
	specialsID := mustFindItemByName(t, st, libID, "Specials")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Order Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Order Episode 2")
	ep3 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 3, "Order Episode 3")
	// A special placed before S1E2, and one placed after season 1.
	beforeEp2 := seedSpecialEpisode(t, st, libID, seriesID, specialsID, 1, airsPtr(1), airsPtr(2), nil, "Special Before Episode 2")
	afterSeason := seedSpecialEpisode(t, st, libID, seriesID, specialsID, 2, nil, nil, airsPtr(1), "Special After Season 1")

	at := time.Now().Add(-time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{
		Played: true, PlayCount: 1, LastPlayedDate: &at,
	}); err != nil {
		t.Fatalf("SetPlaystate ep1: %v", err)
	}

	// After E1 the merged order is: the special before E2, then E2, E3, and
	// the after-season special last — so the special is the candidate.
	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp.Body.Close()
	if len(result.Items) != 1 || result.Items[0].ID != string(beforeEp2) {
		t.Fatalf("Items = %+v, want the special before episode 2 (%s)", result.Items, beforeEp2)
	}

	// Once E1 and E2 are played the next one is E3 — the after-season
	// special sorts after every episode of the season, never before E3.
	if err := st.SetPlaystate(context.Background(), user.ID, ep2, storage.Playstate{
		Played: true, PlayCount: 1, LastPlayedDate: &at,
	}); err != nil {
		t.Fatalf("SetPlaystate ep2: %v", err)
	}
	resp2 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp2.Body.Close()
	if len(result2.Items) != 1 || result2.Items[0].ID != string(ep3) {
		t.Fatalf("Items = %+v, want episode 3 (%s), not the after-season special (%s)", result2.Items, ep3, afterSeason)
	}

	// With a position on the special it is resumable like any candidate:
	// dropped with enableResumable=false.
	series2, season2 := seedTestSeries(t, st, libID, "Specials Resume Series", "Season 1")
	specials2 := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &series2, SeriesID: &series2,
		Name: "Specials 2", IndexNumber: airsPtr(0), Path: "/media/Specials Resume Series/Specials",
	}
	if err := st.UpsertItem(context.Background(), specials2); err != nil {
		t.Fatalf("UpsertItem specials2: %v", err)
	}
	specials2ID := mustFindItemByName(t, st, libID, "Specials 2")
	resumeSpecial := seedSpecialEpisode(t, st, libID, series2, specials2ID, 1, airsPtr(1), airsPtr(1), nil, "Special Before First Episode")
	r1 := seedTestEpisode(t, st, libID, series2, season2, 1, 1, "Resume Order Episode 1")
	seedTestEpisode(t, st, libID, series2, season2, 1, 2, "Resume Order Episode 2")
	if err := st.SetPlaystate(context.Background(), user.ID, resumeSpecial, storage.Playstate{
		Played: false, PlayCount: 1, PlaybackPositionTicks: 3_000_000_000, LastPlayedDate: &at,
	}); err != nil {
		t.Fatalf("SetPlaystate special: %v", err)
	}
	_ = r1
	resp3 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(series2))
	var result3 baseItemDtoQueryResult
	if err := json.NewDecoder(resp3.Body).Decode(&result3); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp3.Body.Close()
	if len(result3.Items) != 1 || result3.Items[0].ID != string(resumeSpecial) {
		t.Fatalf("resumable special (default): Items = %+v, want the special (%s)", result3.Items, resumeSpecial)
	}
	resp4 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(series2)+"&enableResumable=false")
	var result4 baseItemDtoQueryResult
	if err := json.NewDecoder(resp4.Body).Decode(&result4); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp4.Body.Close()
	if len(result4.Items) != 0 {
		t.Fatalf("resumable special with enableResumable=false: Items = %+v, want empty", result4.Items)
	}
}

// TestNextUpParentIDSlicesToALibrary guards parentId being honoured like the
// reference's view scoping (items.nextup.R8): naming a library restricts the
// list to that library's series, naming anything else (a series, a folder, an
// unknown id) leaves no series, a malformed id is 400, and an explicit
// seriesId still wins over parentId.
func TestNextUpParentIDSlicesToALibrary(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	get := authedClient(t, ts.URL, loginToken(t, ts.URL, user.Name, "davepass"))
	libA := createTestLibrary(t, st, "Shows A", storage.CollectionTypeTVShows)
	libB := createTestLibrary(t, st, "Shows B", storage.CollectionTypeTVShows)

	seriesA, seasonA := seedTestSeries(t, st, libA, "Parent Series A", "Season 1")
	epA1 := seedTestEpisode(t, st, libA, seriesA, seasonA, 1, 1, "Parent Episode A1")
	epA2 := seedTestEpisode(t, st, libA, seriesA, seasonA, 1, 2, "Parent Episode A2")
	seriesB, seasonB := seedTestSeries(t, st, libB, "Parent Series B", "Season 1")
	epB1 := seedTestEpisode(t, st, libB, seriesB, seasonB, 1, 1, "Parent Episode B1")
	epB2 := seedTestEpisode(t, st, libB, seriesB, seasonB, 1, 2, "Parent Episode B2")

	older := time.Now().Add(-2 * time.Hour).UTC()
	newer := time.Now().Add(-1 * time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, epA1, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &older}); err != nil {
		t.Fatalf("SetPlaystate A: %v", err)
	}
	if err := st.SetPlaystate(context.Background(), user.ID, epB1, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &newer}); err != nil {
		t.Fatalf("SetPlaystate B: %v", err)
	}

	ids := func(q string) []string {
		t.Helper()
		resp := get(http.MethodGet, "/Shows/NextUp"+q)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200", q, resp.StatusCode)
		}
		var result baseItemDtoQueryResult
		if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		out := make([]string, 0, len(result.Items))
		for _, it := range result.Items {
			out = append(out, it.ID)
		}
		return out
	}

	if got := ids(""); len(got) != 2 || got[0] != string(epB2) || got[1] != string(epA2) {
		t.Fatalf("no parentId: %v, want [%s %s]", got, epB2, epA2)
	}
	if got := ids("?parentId=" + string(libA)); len(got) != 1 || got[0] != string(epA2) {
		t.Errorf("parentId library A: %v, want [%s]", got, epA2)
	}
	if got := ids("?ParentId=" + string(libB)); len(got) != 1 || got[0] != string(epB2) {
		t.Errorf("ParentId library B: %v, want [%s]", got, epB2)
	}
	if got := ids("?parentId=" + string(seriesA)); len(got) != 0 {
		t.Errorf("parentId series: %v, want empty", got)
	}
	if got := ids("?parentId=0123456789abcdef0123456789abcdef"); len(got) != 0 {
		t.Errorf("parentId unknown: %v, want empty", got)
	}
	if got := ids("?seriesId=" + string(seriesB) + "&parentId=" + string(libA)); len(got) != 1 || got[0] != string(epB2) {
		t.Errorf("seriesId beats parentId: %v, want [%s]", got, epB2)
	}
	resp := get(http.MethodGet, "/Shows/NextUp?parentId=not-a-guid")
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("malformed parentId: status = %d, want 400", resp.StatusCode)
	}
}

// TestNextUpDisplaySpecialsWithinSeasonsOff guards the configuration member
// controlling the specials pass (items.nextup.R9): with it false, a special
// with an airs position is not interleaved and the plain next unplayed
// episode is the entry.
func TestNextUpDisplaySpecialsWithinSeasonsOff(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "dave", "davepass")
	get := authedClient(t, ts.URL, loginToken(t, ts.URL, user.Name, "davepass"))
	libID := createTestLibrary(t, st, "Shows", storage.CollectionTypeTVShows)

	seriesID, seasonID := seedTestSeries(t, st, libID, "Config Specials Series", "Season 1")
	specials := storage.Item{
		Type: storage.ItemTypeSeason, LibraryID: libID, ParentID: &seriesID, SeriesID: &seriesID,
		Name: "Specials", IndexNumber: airsPtr(0), Path: "/media/Config Specials Series/Specials",
	}
	if err := st.UpsertItem(context.Background(), specials); err != nil {
		t.Fatalf("UpsertItem specials: %v", err)
	}
	specialsID := mustFindItemByName(t, st, libID, "Specials")
	ep1 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 1, "Config Episode 1")
	ep2 := seedTestEpisode(t, st, libID, seriesID, seasonID, 1, 2, "Config Episode 2")
	beforeEp2 := seedSpecialEpisode(t, st, libID, seriesID, specialsID, 1, airsPtr(1), airsPtr(2), nil, "Config Special Before Episode 2")

	at := time.Now().Add(-time.Hour).UTC()
	if err := st.SetPlaystate(context.Background(), user.ID, ep1, storage.Playstate{Played: true, PlayCount: 1, LastPlayedDate: &at}); err != nil {
		t.Fatalf("SetPlaystate: %v", err)
	}

	// Default (member absent from the stored document): specials interleaved.
	resp := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	var result baseItemDtoQueryResult
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp.Body.Close()
	if len(result.Items) != 1 || result.Items[0].ID != string(beforeEp2) {
		t.Fatalf("default: Items = %+v, want the special (%s)", result.Items, beforeEp2)
	}

	// Administrator turns the member off: no interleaving, the plain next
	// unplayed episode answers.
	if err := st.SetSetting(context.Background(), settingServerConfiguration, `{"DisplaySpecialsWithinSeasons": false}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	resp2 := get(http.MethodGet, "/Shows/NextUp?seriesId="+string(seriesID))
	var result2 baseItemDtoQueryResult
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	resp2.Body.Close()
	if len(result2.Items) != 1 || result2.Items[0].ID != string(ep2) {
		t.Fatalf("DisplaySpecialsWithinSeasons=false: Items = %+v, want episode 2 (%s)", result2.Items, ep2)
	}
}
