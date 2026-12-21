// nextup.go implements GET /Shows/NextUp — the home screen's "next episode"
// row for series with in-progress watching, and the series detail page's
// equivalent widget (seriesId param). Found 404ing, not just unpolished, by
// testing a real jellyfin-web build via Playwright: the bundle calls this
// unconditionally on every home-screen load.
//
// There is no stored "next up" concept anywhere in storage (docs/05) — this
// is entirely a derived, query-time computation over ItemStore (episode
// order) and PlaystateStore (watched/resume state), the same "derive, don't
// store" approach dto.go's isFolderType/mediaTypeFor already take for other
// query-time aggregates.
//
// The exact rule below was not guessed from the field names in the request
// jellyfin-web sends — it was reverse-engineered by black-box testing
// against a real Jellyfin server (reference server, AGENTS.md's preferred
// verification method): marking episodes played/resumed in various orders
// and diffing the NextUp response each time. See handleShowsNextUp and
// nextUpCandidateForSeries below for what each test established.
package api

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// nextUpEpisodeScanLimit bounds how many of one series' episodes
// nextUpCandidateForSeries reads to find the last-touched one. Deliberately
// larger than defaultItemsLimit (100): a long-running series (recorded
// during testing here — a test catalog's own long-running series has
// 103 episodes across 3 seasons) can exceed that page size, and truncating
// here would silently miss touched episodes past the cut, corrupting the
// "last touched, by order" computation this whole handler depends on. Still
// a bounded query, not the unbounded "ListAll" ItemStore's doc comment
// forbids (AGENTS.md principle 1): one series' episode count is
// content-scale (bounded by how many episodes a show ever airs), not
// catalog-scale, the same reasoning QueryLibraries' unbounded call in
// library.go already relies on for library count.
const nextUpEpisodeScanLimit = 5000

// nextUpSeriesScanLimit bounds the "every series" query used when no
// seriesId is given. Series count, like library count, is operator/catalog
// scale rather than something that grows unbounded per request — this just
// needs to be larger than any real deployment's series count, not
// literally unbounded.
const nextUpSeriesScanLimit = 5000

// defaultNextUpLimit is GET /Shows/NextUp's own page-size default when the
// client doesn't specify limit — jellyfin-web's own call always sends
// limit=24 (this file's package doc comment example), so this default is
// never actually exercised by that call site; kept for parity with every
// other paginated handler in this package (defaultItemsLimit,
// defaultLatestLimit) rather than left unbounded.
const defaultNextUpLimit = defaultItemsLimit

// nextUpCandidate is one series' current "next up" episode plus the
// timestamp that decides both its place in nextUpDateCutoff filtering and
// the response's ordering.
type nextUpCandidate struct {
	item storage.Item
	// lastActivity is the LastPlayedDate of the series' last played episode
	// (the one the candidate follows, by order) — the reference orders the
	// response by that date and the candidate's own UserData usually carries
	// none. Zero when no episode of the series is played: the reference
	// leaves such a series at the end of the list (DateTime.MinValue).
	lastActivity time.Time
	// seriesActivity is the newest LastPlayedDate among all of the series'
	// playstates — the value the reference compares against
	// nextUpDateCutoff (it selects series by the newest user-data row, not
	// by the played episode), which can be the in-progress episode's date
	// and therefore newer than lastActivity.
	seriesActivity time.Time
}

// handleShowsNextUp serves GET /Shows/NextUp. userId is accepted but
// ignored — confirmed against the real server, not assumed, same
// simplification already applied elsewhere in this package (e.g.
// handleUserItemsResume's doc comment): a request carrying a syntactically
// invalid userId (too long to be a real GUID) came back with the same
// three in-progress series' NextUp entries as a request with the param
// left off entirely, both scoped to the token's own user — the reference
// server evidently never even attempts to resolve the param against a
// different account here.
func (s *Server) handleShowsNextUp(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok || ac == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	userID := ac.User.ID

	// caseInsensitiveQuery (library.go): jellyfin-web's series-detail-page
	// call sends "SeriesId" (PascalCase), not "seriesId" — confirmed live
	// via Playwright against a real jellyfin-web build; reading the raw,
	// case-sensitive r.URL.Query() here meant that param never matched,
	// silently falling through to "no series requested" (every series'
	// NextUp entry) and producing a cross-series leak on the series detail
	// page's own "Next Up" widget. Applied to every param this handler
	// reads, not just seriesId, since the same client is the source of all
	// of them and there is no reason to expect the others are safe.
	q := caseInsensitiveQuery(r)

	// enableResumable defaults true (absent or anything but exactly
	// "false") — confirmed against the real server: an in-progress
	// (resumed, not fully watched) episode appears as its own NextUp entry
	// by default, and is dropped from the response entirely (not replaced
	// by some other candidate) when this is "false". jellyfin-web's own
	// home-screen call (this file's package doc comment) always sends
	// "false" itself — Continue Watching (GET /UserItems/Resume,
	// library.go) is where it wants in-progress items, not this row.
	enableResumable := !strings.EqualFold(q.Get("enableresumable"), "false")

	// enableRewatching defaults false. Confirmed only partially against the
	// real server: with every episode of a series marked played and this
	// set to "true", the series still did not reappear pointing back at
	// episode 1 — contrary to the behavior this flag's name implies.
	// Several repeats of that test (different casing, with/without
	// nextUpDateCutoff) all came back the same empty result, so this isn't
	// a one-off fluke, but nothing in a black-box test can rule out some
	// other precondition the reference server requires that this test
	// catalog's data never happened to satisfy. Decision (not a guess left
	// unflagged): implement the documented/standard interpretation anyway —
	// enabled and the series has no next episode, restart at episode 1 —
	// since it is a strict superset of confirmed default behavior (off
	// changes nothing observable) and doing nothing here would leave the
	// flag a silent no-op forever. If this turns out wrong once a
	// reproducible real-server case is found, it's a one-line fix isolated
	// to nextUpCandidateForSeries below.
	enableRewatching := strings.EqualFold(q.Get("enablerewatching"), "true")

	var cutoff time.Time
	hasCutoff := false
	if v := q.Get("nextupdatecutoff"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			cutoff = t
			hasCutoff = true
		} else if t, err := time.Parse("2006-01-02", v); err == nil {
			// jellyfin-web's own call (package doc comment) sends a bare
			// date, not a full timestamp ("2025-09-02", not RFC3339) —
			// accept that shape too rather than silently dropping the
			// filter for the one caller this was built for.
			cutoff = t
			hasCutoff = true
		}
		// An unparseable value is treated as "no cutoff" rather than a 400
		// — consistent with how every other query param in this package
		// (limit, startIndex, ...) degrades to a default instead of
		// erroring on a malformed value.
	}

	// seriesId scopes the whole computation to one series (the series
	// detail page's call, package doc comment) instead of every series with
	// progress (the home screen's call). Confirmed against the real server:
	// this filter only takes effect when the id actually resolves to an
	// existing item — a syntactically well-formed but non-existent id (32
	// hex characters, matching no item) came back with every series'
	// NextUp entry, identical to the param being left off entirely, not an
	// empty result. Replicated here rather than "fixed" to only filter
	// when valid: AGENTS.md principle 4, wire compatibility is the
	// product, and a client that only ever sends ids it got from this same
	// server (the real, intended use) never observes the difference
	// anyway.
	scope, err := s.callerScope(r.Context())
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var seriesIDs []storage.ItemID
	if v := q.Get("seriesid"); v != "" {
		// A series the caller may not read counts as unresolved (the
		// all-series fallback below), so it never confirms it exists.
		if it, err := s.store.GetItem(r.Context(), storage.ItemID(v)); err == nil && s.itemReadable(r.Context(), scope, it) {
			seriesIDs = []storage.ItemID{storage.ItemID(v)}
		}
	}
	if seriesIDs == nil {
		// Only the series the user has actually watched can produce an entry:
		// step 3 of nextUpCandidateForSeries' documented rule is "a series with
		// no touched episode produces no candidate", so walking the rest is
		// work that cannot change the answer. It cost 4.4 seconds of a
		// production home screen, answered with an empty list.
		active, err := s.store.ActiveSeries(r.Context(), userID, scope.libraryIDs(), nextUpSeriesScanLimit)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		seriesIDs = active
	}

	candidates := make([]nextUpCandidate, 0, len(seriesIDs))
	for _, sid := range seriesIDs {
		c, err := s.nextUpCandidateForSeries(r.Context(), scope, userID, sid, enableResumable, enableRewatching)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if c == nil {
			continue
		}
		if hasCutoff && c.seriesActivity.Before(cutoff) {
			continue
		}
		candidates = append(candidates, *c)
	}

	// Most-recently-active series first — confirmed against the real
	// server: three series with progress, touched in a known order, came
	// back in the reverse of that order (most recent touch first), not
	// e.g. alphabetically or by series id.
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].lastActivity.After(candidates[j].lastActivity)
	})

	total := len(candidates)

	offset := 0
	if v := q.Get("startindex"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	limit := defaultNextUpLimit
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	start := offset
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := candidates[start:end]

	items := make([]baseItemDto, 0, len(page))
	for _, c := range page {
		items = append(items, s.baseItemDto(r.Context(), c.item))
	}

	writeJSON(w, http.StatusOK, baseItemDtoQueryResult{
		Items:            items,
		TotalRecordCount: nextUpTotalRecordCount(q.Get("enabletotalrecordcount"), total),
		StartIndex:       offset,
	})
}

// nextUpTotalRecordCount decides GET /Shows/NextUp's TotalRecordCount.
// Deliberately NOT resolveTotalRecordCount (library.go) reused unchanged,
// despite this endpoint accepting the same EnableTotalRecordCount param:
// confirmed against the real server that the two endpoints disagree on
// what "false" means. GET /Items?EnableTotalRecordCount=false reports the
// current page's own item count (resolveTotalRecordCount's doc comment);
// GET /Shows/NextUp?EnableTotalRecordCount=false with limit=1 against three
// real in-progress series came back with TotalRecordCount 0, not 1 — the
// page's own item count — every time this was retested. Reusing the other
// function's rule here would have been a plausible-looking but wrong guess
// this black-box check exists specifically to catch.
func nextUpTotalRecordCount(enableParam string, realTotal int) int {
	if strings.EqualFold(enableParam, "false") {
		return 0
	}
	return realTotal
}

// nextUpCandidateForSeries computes seriesID's current NextUp entry, or nil
// if it has none. The rule below is the reference server's (read from
// jellyfin/jellyfin v12.2, NextUpService.GetNextUpEpisodesBatch and
// TVSeriesManager.DetermineNextEpisode) — the earlier black-box reading of
// "last episode touched, by play count" got one real state wrong and hid a
// series whose next episode was fine:
//
//  1. Read every episode of the series, ordered the same way
//     handleShowEpisodes already does (ParentIndexNumber then IndexNumber —
//     season then episode).
//  2. The starting point is the last episode by that order whose playstate
//     has Played true — not the last one with a play count. An episode that
//     was opened and stopped at zero, or whose played mark was undone, is
//     unplayed and does not move the starting point. With no played episode
//     the series starts at its first episode.
//  3. The candidate is the first unplayed episode after the starting point
//     (or the series' first unplayed episode when nothing is played). A
//     series the user has never touched has no playstate at all and is not
//     listed (ActiveSeries only selects series with a dated playstate).
//  4. A candidate with a playback position above zero is resumable: listed
//     only when enableResumable is not false, and when it is false the
//     series is left out entirely — the candidate is never swapped for the
//     following episode. A candidate at position zero is listed either way.
//  5. No candidate (every episode from the starting point on is played) ->
//     nothing, unless enableRewatching asks for episode 1 (see
//     handleShowsNextUp's note: that branch is a documented decision, not a
//     reference-observed behavior).
//
// Season 0 specials (and episodes with no season number) are left out of
// both the starting point and the candidates, as the reference does. The
// reference also re-reads specials that carry an airs-before/airs-after
// position when DisplaySpecialsWithinSeasons is on; this implementation does
// not interleave those, a known difference recorded in docs/12.
func (s *Server) nextUpCandidateForSeries(ctx context.Context, scope itemsScope, userID storage.UserID, seriesID storage.ItemID, enableResumable, enableRewatching bool) (*nextUpCandidate, error) {
	epFilter := storage.ItemFilter{
		ItemTypes: []storage.ItemType{storage.ItemTypeEpisode},
		SeriesID:  &seriesID,
		SortBy:    []storage.SortField{{By: storage.SortByParentIndexNumber}, {By: storage.SortByIndexNumber}},
		Limit:     nextUpEpisodeScanLimit,
	}
	scope.apply(&epFilter)
	page, err := s.store.QueryItems(ctx, epFilter)
	if err != nil {
		return nil, err
	}

	// Season 0 (specials) and episodes with no season number do not count:
	// the reference filters ParentIndexNumber != 0 out of both the starting
	// point and the candidates before reading specials separately.
	eps := make([]storage.Item, 0, len(page.Items))
	for _, ep := range page.Items {
		if ep.ParentIndexNumber == nil || *ep.ParentIndexNumber == 0 {
			continue
		}
		eps = append(eps, ep)
	}
	if len(eps) == 0 {
		return nil, nil
	}

	states := make([]storage.Playstate, len(eps))
	lastPlayedIdx := -1
	var lastPlayedState storage.Playstate
	var seriesActivity time.Time
	for i, ep := range eps {
		st, err := s.store.GetPlaystate(ctx, userID, ep.ID)
		if err != nil {
			continue
		}
		states[i] = st
		if st.LastPlayedDate != nil && st.LastPlayedDate.After(seriesActivity) {
			seriesActivity = *st.LastPlayedDate
		}
		if st.Played {
			lastPlayedIdx = i
			lastPlayedState = st
		}
	}

	activity := time.Time{}
	if lastPlayedIdx >= 0 && lastPlayedState.LastPlayedDate != nil {
		activity = *lastPlayedState.LastPlayedDate
	}

	start := 0
	if lastPlayedIdx >= 0 {
		start = lastPlayedIdx + 1
	}
	candidateIdx := -1
	for i := start; i < len(eps); i++ {
		if !states[i].Played {
			candidateIdx = i
			break
		}
	}
	if candidateIdx == -1 {
		if !enableRewatching {
			return nil, nil
		}
		return &nextUpCandidate{item: eps[0], lastActivity: activity, seriesActivity: seriesActivity}, nil
	}

	if !enableResumable && states[candidateIdx].PlaybackPositionTicks > 0 {
		return nil, nil
	}
	return &nextUpCandidate{item: eps[candidateIdx], lastActivity: activity, seriesActivity: seriesActivity}, nil
}
