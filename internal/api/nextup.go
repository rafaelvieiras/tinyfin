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
// nextUpCandidatesForSeries below for the rules and their tests.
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
// nextUpCandidatesForSeries reads to order them. Deliberately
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

// handleShowsNextUp serves GET /Shows/NextUp. UserId is resolved like every
// other item route (items.user.R1-R5, items.nextup.R7): absent, empty or the
// all-zero id is the caller; another user needs an administrator (403
// otherwise, 404 when unknown, 400 when malformed). The reference resolves
// the id before computing anything and answers the target user's entries.
func (s *Server) handleShowsNextUp(w http.ResponseWriter, r *http.Request) {
	ac, ok := AuthFromContext(r.Context())
	if !ok || ac == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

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

	user, ok := s.itemsContextUser(w, r, q.Get("userid"))
	if !ok {
		return
	}
	userID := user.ID

	// enableResumable defaults true (absent or anything but exactly
	// "false") — confirmed against the real server: an in-progress
	// (resumed, not fully watched) episode appears as its own NextUp entry
	// by default, and is dropped from the response entirely (not replaced
	// by some other candidate) when this is "false". jellyfin-web's own
	// home-screen call (this file's package doc comment) always sends
	// "false" itself — Continue Watching (GET /UserItems/Resume,
	// library.go) is where it wants in-progress items, not this row.
	enableResumable := !strings.EqualFold(q.Get("enableresumable"), "false")

	// enableRewatching defaults false. Read from the reference source at
	// 12.2 (nextUpCandidatesForSeries, step 5): enabled, the response gains
	// per series the first already-played episode after the most recently
	// played one by date — the black-box test that marked every episode
	// played and saw nothing pointed back at episode 1 was seeing exactly
	// this rule, because the newest play was the last episode.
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
	scope, err := s.itemsScopeFor(r.Context(), user)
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
	scopedSeries := seriesIDs != nil
	includeSpecials := s.loadServerConfiguration(r.Context()).DisplaySpecialsWithinSeasons
	if seriesIDs == nil {
		libIDs := scope.libraryIDs()
		parentMatchesNothing := false
		if rawParent := q.Get("parentid"); rawParent != "" {
			// parentId scopes the view (items.nextup.R8): the reference maps
			// a parent that is a library view to its libraries' top parent
			// ids, and a parent that is anything else (a series, a folder) to
			// ancestor ids the NextUp selection never reads — no series.
			norm, ok := normalizeGUID(rawParent)
			if !ok {
				writeInvalidID(w, "parentId", rawParent)
				return
			}
			libIDs = nil
			for _, lib := range scope.libs {
				if strings.EqualFold(string(lib.ID), norm) {
					libIDs = []storage.LibraryID{lib.ID}
					break
				}
			}
			parentMatchesNothing = libIDs == nil
		}
		if parentMatchesNothing {
			// Not a library the caller can see: no series at all (ActiveSeries
			// reads an empty list as "every library", so it cannot express
			// this).
			seriesIDs = []storage.ItemID{}
		} else {
			// Only the series the user has actually watched can produce an
			// entry: step 2 of nextUpCandidatesForSeries' documented rule
			// starts from a played episode, so a series without a playstate
			// produces no entry and walking the rest is work that cannot
			// change the answer. It cost 4.4 seconds of a production home
			// screen, answered with an empty list.
			active, err := s.store.ActiveSeries(r.Context(), userID, libIDs, nextUpSeriesScanLimit)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			seriesIDs = active
		}
	}

	candidates := make([]nextUpCandidate, 0, len(seriesIDs))
	for _, sid := range seriesIDs {
		cs, err := s.nextUpCandidatesForSeries(r.Context(), scope, userID, sid, enableResumable, enableRewatching, includeSpecials)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		for _, c := range cs {
			// The reference applies nextUpDateCutoff inside the series
			// selection only: a request naming a series answers it
			// without the date bound (items.nextup.R4).
			if hasCutoff && !scopedSeries && c.seriesActivity.Before(cutoff) {
				continue
			}
			candidates = append(candidates, c)
		}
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

// nextUpCandidatesForSeries computes seriesID's current NextUp entries (one
// per kind: the next unplayed episode, and with enableRewatching one more),
// or none. The rule is the reference server's (read from jellyfin/jellyfin
// v12.2, NextUpService.GetNextUpEpisodesBatch and TVSeriesManager's episode
// choice) — the earlier black-box reading of "last episode touched, by play
// count" got real states wrong and hid a series whose next episode was fine:
//
//  1. Read every episode of the series, ordered season then episode.
//     Season 0 specials (and episodes with no season number) do not take
//     part in the next-unplayed choice themselves; a special carrying an
//     airs-before/after position is interleaved separately (step 4).
//  2. Normal entry: the starting point is the last regular episode by that
//     order whose playstate has Played true — not the last one with a play
//     count. An episode that was opened and stopped at zero, or whose
//     played mark was undone, is unplayed and does not move the starting
//     point. With no played episode the series starts at its first episode.
//     The candidate is the first unplayed episode after the starting point.
//  3. A candidate with a playback position above zero is resumable: listed
//     only when enableResumable is not false, and with enableResumable=false
//     the series is left out entirely — the candidate is never swapped for
//     the following episode. A candidate at position zero is listed either
//     way.
//  4. Specials interleaving (only while the server configuration member
//     DisplaySpecialsWithinSeasons is on — the default; off, specials take no
//     part at all): a season 0 episode whose AirsBeforeSeasonNumber
//     or AirsAfterSeasonNumber is set joins the starting point and the
//     candidate in the series order (aired episode order: specials placed
//     by their airs position relative to the regular episodes), and the
//     candidate becomes the first unplayed episode after the starting point
//     in that merged order. When nothing is played, a special placed before
//     the first episode is the candidate. Played episodes are passed over.
//  5. Rewatch entry (enableRewatching=true): the starting point is the most
//     recently played regular episode by play date (ties and missing dates:
//     first one in order), and the candidate is the first episode already
//     played after it in that same merged order (Played never filtered
//     here). A rewatch candidate with a position above zero is dropped.
//
// Where the status of the candidate is checked (step 3 and the end of step
// 5), the reference acts on the candidate after the specials merge, as done
// here.
func (s *Server) nextUpCandidatesForSeries(ctx context.Context, scope itemsScope, userID storage.UserID, seriesID storage.ItemID, enableResumable, enableRewatching, includeSpecials bool) ([]nextUpCandidate, error) {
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
	if len(page.Items) == 0 {
		return nil, nil
	}

	states := make(map[storage.ItemID]storage.Playstate, len(page.Items))
	regular := make([]storage.Item, 0, len(page.Items))
	specials := make([]storage.Item, 0)
	var seriesActivity time.Time
	for _, ep := range page.Items {
		st, err := s.store.GetPlaystate(ctx, userID, ep.ID)
		if err != nil {
			st = storage.Playstate{}
		}
		states[ep.ID] = st
		if st.LastPlayedDate != nil && st.LastPlayedDate.After(seriesActivity) {
			seriesActivity = *st.LastPlayedDate
		}
		switch {
		case ep.ParentIndexNumber == nil:
			// No season number: neither a regular episode nor a special.
		case *ep.ParentIndexNumber == 0:
			if includeSpecials && (ep.AirsBeforeSeasonNumber != nil || ep.AirsAfterSeasonNumber != nil) {
				specials = append(specials, ep)
			}
		default:
			regular = append(regular, ep)
		}
	}

	var entries []nextUpCandidate

	// Normal entry.
	lastPlayedIdx := -1
	for i, ep := range regular {
		if states[ep.ID].Played {
			lastPlayedIdx = i
		}
	}
	var nextUnplayed *storage.Item
	for i := lastPlayedIdx + 1; i < len(regular); i++ {
		if !states[regular[i].ID].Played {
			nextUnplayed = &regular[i]
			break
		}
	}
	var lastPlayed *storage.Item
	activity := time.Time{}
	if lastPlayedIdx >= 0 {
		lastPlayed = &regular[lastPlayedIdx]
		if d := states[lastPlayed.ID].LastPlayedDate; d != nil {
			activity = *d
		}
	}
	if cand, ok := interleaveSpecials(specials, lastPlayed, nextUnplayed, states, false); ok {
		if enableResumable || states[cand.ID].PlaybackPositionTicks == 0 {
			entries = append(entries, nextUpCandidate{item: cand, lastActivity: activity, seriesActivity: seriesActivity})
		}
	}

	// Rewatch entry.
	if enableRewatching && len(regular) > 0 {
		recentIdx := -1
		for i, ep := range regular {
			st := states[ep.ID]
			if !st.Played {
				continue
			}
			if recentIdx == -1 {
				recentIdx = i
				continue
			}
			prev := states[regular[recentIdx].ID].LastPlayedDate
			switch {
			case st.LastPlayedDate != nil && prev != nil:
				if st.LastPlayedDate.After(*prev) {
					recentIdx = i
				}
			case st.LastPlayedDate != nil && prev == nil:
				recentIdx = i
			}
		}
		if recentIdx >= 0 {
			recent := regular[recentIdx]
			var nextPlayed *storage.Item
			for i := recentIdx + 1; i < len(regular); i++ {
				if states[regular[i].ID].Played {
					nextPlayed = &regular[i]
					break
				}
			}
			recentActivity := time.Time{}
			if d := states[recent.ID].LastPlayedDate; d != nil {
				recentActivity = *d
			}
			if cand, ok := interleaveSpecials(specials, &recent, nextPlayed, states, true); ok {
				if states[cand.ID].PlaybackPositionTicks == 0 {
					entries = append(entries, nextUpCandidate{item: cand, lastActivity: recentActivity, seriesActivity: seriesActivity})
				}
			}
		}
	}
	return entries, nil
}

// interleaveSpecials reproduces the reference's specials pass: the specials
// with an airs position, the episode the order starts from and the candidate
// found without specials are sorted together by aired episode order; what
// follows the starting episode is the new candidate (the starting episode
// itself is left behind). includePlayed=false passes over played episodes
// (the next-unplayed entry), true keeps them (the rewatch entry). Without
// specials the candidate found without them stands unchanged.
func interleaveSpecials(specials []storage.Item, lastWatched, nextUp *storage.Item, states map[storage.ItemID]storage.Playstate, includePlayed bool) (storage.Item, bool) {
	if len(specials) == 0 {
		if nextUp != nil {
			return *nextUp, true
		}
		return storage.Item{}, false
	}
	considered := make([]storage.Item, 0, len(specials)+2)
	considered = append(considered, specials...)
	if lastWatched != nil {
		considered = append(considered, *lastWatched)
	}
	if nextUp != nil {
		considered = append(considered, *nextUp)
	}
	sort.SliceStable(considered, func(i, j int) bool {
		return airedEpisodeOrderCompare(considered[i], considered[j]) < 0
	})
	if lastWatched != nil {
		k := 0
		for k < len(considered) && considered[k].ID != lastWatched.ID {
			k++
		}
		if k < len(considered) {
			considered = considered[k+1:]
		} else {
			considered = nil
		}
	}
	for _, ep := range considered {
		if !includePlayed && states[ep.ID].Played {
			continue
		}
		return ep, true
	}
	return storage.Item{}, false
}

// airedEpisodeOrderCompare is the reference's AiredEpisodeOrder comparison
// for two episodes: regular episodes by (season, episode) — premiere date
// breaking a tie — and specials by where they air relative to the regular
// run (an after-season position sorts after the season, a before-episode
// position before that episode). It returns a negative number when x comes
// first, zero when they tie and a positive number otherwise.
func airedEpisodeOrderCompare(x, y storage.Item) int {
	xs, ys := isSpecialEpisode(x), isSpecialEpisode(y)
	switch {
	case xs && ys:
		return compareInt64(specialOrderValue(x), specialOrderValue(y))
	case !xs && !ys:
		return compareRegularEpisodes(x, y)
	case !xs:
		return compareEpisodeToSpecial(x, y)
	default:
		return -compareEpisodeToSpecial(y, x)
	}
}

func isSpecialEpisode(ep storage.Item) bool {
	return ep.ParentIndexNumber != nil && *ep.ParentIndexNumber == 0
}

// specialOrderValue pads the airs position into one number: season first,
// then after-season before before-episode, then the episode number and the
// special's own number as the last tie-break.
func specialOrderValue(ep storage.Item) int64 {
	season := int64(0)
	switch {
	case ep.AirsAfterSeasonNumber != nil:
		season = int64(*ep.AirsAfterSeasonNumber)
	case ep.AirsBeforeSeasonNumber != nil:
		season = int64(*ep.AirsBeforeSeasonNumber)
	}
	val := season * 1_000_000_000
	if ep.AirsAfterSeasonNumber != nil {
		val += 1_000_000
	}
	if ep.AirsBeforeEpisodeNumber != nil {
		val += int64(*ep.AirsBeforeEpisodeNumber) * 1_000
	}
	if ep.IndexNumber != nil {
		val += int64(*ep.IndexNumber)
	}
	return val
}

func compareRegularEpisodes(x, y storage.Item) int {
	xSeason, ySeason := -1, -1
	if x.ParentIndexNumber != nil {
		xSeason = *x.ParentIndexNumber
	}
	if y.ParentIndexNumber != nil {
		ySeason = *y.ParentIndexNumber
	}
	xIdx, yIdx := -1, -1
	if x.IndexNumber != nil {
		xIdx = *x.IndexNumber
	}
	if y.IndexNumber != nil {
		yIdx = *y.IndexNumber
	}
	xv := int64(xSeason)*1000 + int64(xIdx)
	yv := int64(ySeason)*1000 + int64(yIdx)
	if v := compareInt64(xv, yv); v != 0 {
		return v
	}
	if x.PremiereDate != nil && y.PremiereDate != nil {
		return x.PremiereDate.Compare(*y.PremiereDate)
	}
	return 0
}

// compareEpisodeToSpecial orders a regular episode (x) against a special (y):
// the season the special airs in decides first; a special airing after a
// season follows every episode of it, a special before the season with no
// episode number precedes it, and one anchored to an episode airs before that
// episode (a tie counts as before).
func compareEpisodeToSpecial(x, y storage.Item) int {
	xSeason := -1
	if x.ParentIndexNumber != nil {
		xSeason = *x.ParentIndexNumber
	}
	ySeason := -1
	switch {
	case y.AirsAfterSeasonNumber != nil:
		ySeason = *y.AirsAfterSeasonNumber
	case y.AirsBeforeSeasonNumber != nil:
		ySeason = *y.AirsBeforeSeasonNumber
	}
	if xSeason != ySeason {
		return compareInt64(int64(xSeason), int64(ySeason))
	}
	if y.AirsAfterSeasonNumber != nil {
		return -1
	}
	if y.AirsBeforeEpisodeNumber == nil {
		return 1
	}
	if x.IndexNumber == nil {
		return 0
	}
	if *x.IndexNumber == *y.AirsBeforeEpisodeNumber {
		return 1
	}
	return compareInt64(int64(*x.IndexNumber), int64(*y.AirsBeforeEpisodeNumber))
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
