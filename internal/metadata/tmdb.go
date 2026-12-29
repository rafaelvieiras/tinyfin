package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// tmdbImageBase is where TMDB's poster_path/backdrop_path/still_path
// values (root-relative, e.g. "/abc123.jpg") resolve against — TMDB's
// publicly documented image CDN, not configurable per-request.
const tmdbImageBase = "https://image.tmdb.org/t/p/original"

// tmdbProfileBase is where a person's profile_path resolves. TMDb publishes
// profile photos at a fixed set of widths; w300 is the largest the reference
// server's own client draws an actor avatar at, and a full-resolution original
// would be several megabytes for a thumbnail no page ever shows bigger.
const tmdbProfileBase = "https://image.tmdb.org/t/p/w300"

// tmdbLogoBase is the fixed image bucket for Logo artwork. TMDB's original
// logo PNGs can be several megabytes wide (often wider than 4000px); w500 is
// plenty for any client brand strip and stays well inside imagefetch's body
// ceiling.
const tmdbLogoBase = "https://image.tmdb.org/t/p/w500"

// tmdbImageLanguage asks TMDB's images resource for the languages this
// project serves: Brazilian Portuguese, English and language-neutral art.
// TMDB returns no other language when this is set.
const tmdbImageLanguage = "pt,en,null"

// TMDBProvider is the direct-provider reference implementation D3 calls
// for (docs/00-decision-log.md, docs/08) — queries The Movie Database's
// public v3 REST API directly over HTTP. This is ordinary third-party API
// integration against TMDB's own published contract; it has no bearing on
// (and no proximity to) this project's Jellyfin clean-room requirement,
// which is about the *reference media server's* source, not an unrelated
// metadata API Jellyfin itself also happens to integrate with.
type TMDBProvider struct {
	apiKey     string
	baseURL    string // overridable in tests; defaults to TMDB's real API root
	httpClient *http.Client
}

// NewTMDBProvider builds a TMDBProvider. apiKey is required — construct a
// NoopProvider instead if none is configured (see that type's doc
// comment); this constructor does not silently degrade into one, so a
// caller can't accidentally end up with a "provider" that can never
// succeed without realizing why.
func NewTMDBProvider(apiKey string) *TMDBProvider {
	return NewTMDBProviderWithBaseURL(apiKey, "")
}

// NewTMDBProviderWithBaseURL is NewTMDBProvider with an optional API root
// override (empty means TMDB's public v3 API). The metadata plugin uses it
// with its optional base_url config; production normally leaves it empty.
func NewTMDBProviderWithBaseURL(apiKey, baseURL string) *TMDBProvider {
	if baseURL == "" {
		baseURL = "https://api.themoviedb.org/3"
	}
	return &TMDBProvider{
		apiKey:     apiKey,
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (p *TMDBProvider) Lookup(ctx context.Context, q Query) (Result, error) {
	switch q.Kind {
	case KindMovie:
		return p.lookupMovie(ctx, q)
	case KindSeries:
		return p.lookupSeries(ctx, q)
	case KindSeason:
		return p.lookupSeason(ctx, q)
	case KindEpisode:
		return p.lookupEpisode(ctx, q)
	default:
		return Result{}, &ProviderError{Code: "bad_query", Message: "unknown Kind: " + string(q.Kind)}
	}
}

type tmdbSearchResult struct {
	ID            int     `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title"`
	Name          string  `json:"name"` // TV search uses Name, not Title
	OriginalName  string  `json:"original_name"`
	Overview      string  `json:"overview"`
	ReleaseDate   string  `json:"release_date"`   // movies
	FirstAirDate  string  `json:"first_air_date"` // TV
	VoteAverage   float64 `json:"vote_average"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
}

type tmdbSearchResponse struct {
	Results []tmdbSearchResult `json:"results"`
}

type tmdbGenre struct {
	Name string `json:"name"`
}

// tmdbNetwork mirrors the "networks" array GET /tv/{id} returns natively
// (no append_to_response needed, unlike credits/external_ids) — TMDB's
// closest equivalent to a movie's production companies for a TV series.
type tmdbNetwork struct {
	Name string `json:"name"`
}

// tmdbImage is one entry of TMDB's images resource. Only the fields the
// selection rules use are decoded; iso_639_1 is carried for diagnostics and
// tests even though the request already filters to tmdbImageLanguage.
type tmdbImage struct {
	FilePath    string  `json:"file_path"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	AspectRatio float64 `json:"aspect_ratio"`
	Language    string  `json:"iso_639_1"`
	VoteAverage float64 `json:"vote_average"`
	VoteCount   int     `json:"vote_count"`
}

// tmdbImagesResponse mirrors the images resource folded into details via
// append_to_response=images (season and episode details support it too).
type tmdbImagesResponse struct {
	Backdrops []tmdbImage `json:"backdrops"`
	Posters   []tmdbImage `json:"posters"`
	Logos     []tmdbImage `json:"logos"`
	Stills    []tmdbImage `json:"stills"`
}

type tmdbDetailsResponse struct {
	tmdbSearchResult
	Genres   []tmdbGenre        `json:"genres"`
	Tagline  string             `json:"tagline"`
	Networks []tmdbNetwork      `json:"networks"`
	Images   tmdbImagesResponse `json:"images"`

	// LastAirDate/Status are TV-only fields GET /tv/{id} returns natively
	// — Status feeds lookupSeries' "only set EndDate once the series has
	// actually ended" check (seriesHasEnded below); a movie response
	// simply omits both, leaving them zero.
	LastAirDate string `json:"last_air_date"`
	Status      string `json:"status"`

	// Credits is populated by requesting append_to_response=credits on
	// the details call (lookupMovie/lookupSeries) — TMDB's documented way
	// to fold a second endpoint's response into the first request instead
	// of issuing /movie/{id}/credits (or /tv/{id}/credits) separately.
	Credits tmdbCredits `json:"credits"`

	// ExternalIDs is populated the same way, via
	// append_to_response=external_ids (lookupSeries only — lookupMovie
	// has no use for it today, TMDB's own movie ID already being what
	// ExternalIDs["Tmdb"] carries).
	ExternalIDs struct {
		ImdbID string `json:"imdb_id"`
	} `json:"external_ids"`
}

// tmdbCredits mirrors the shape TMDB's /movie/{id}/credits endpoint (or
// append_to_response=credits on /movie/{id}) returns — trimmed to the
// fields creditsToPeople below actually uses.
type tmdbCredits struct {
	Cast []tmdbCastMember `json:"cast"`
	Crew []tmdbCrewMember `json:"crew"`
}

type tmdbCastMember struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Character   string `json:"character"`
	Order       int    `json:"order"`
	ProfilePath string `json:"profile_path"`
}

type tmdbCrewMember struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Job         string `json:"job"`
	ProfilePath string `json:"profile_path"`
}

// profileURL turns a credit's TMDB profile_path into the absolute URL its
// photo is published at, or "" when the provider has none for that person
// (which is common for crew and for minor cast).
func profileURL(profilePath string) string {
	if profilePath == "" {
		return ""
	}
	return tmdbProfileBase + profilePath
}

// maxCastCredits bounds how many cast entries lookupMovie carries onto a
// Result.People — a movie's full TMDB cast list can run to 50+ people, most
// of them uncredited bit parts a detail page never needs; this project's
// own instruction for this feature calls out this exact bound to avoid an
// oversized item response.
const maxCastCredits = 20

// crewTypeForJob maps a TMDB crew "job" string to the Person.Type enum a
// BaseItemPerson's Type field uses on the wire (docs/12-adjacent: same
// enum the reference server's own OpenAPI schema documents for
// BaseItemPerson, confirmed independently of this project's TMDB
// integration). Only the jobs this project's own task instruction calls
// out map to something — every other TMDB crew department (camera, sound,
// costume, ...) is deliberately left unmapped rather than guessing at a
// Type value the reference server wouldn't recognize.
func crewTypeForJob(job string) (string, bool) {
	switch job {
	case "Director":
		return "Director", true
	case "Writer", "Screenplay", "Story":
		return "Writer", true
	case "Producer":
		return "Producer", true
	default:
		return "", false
	}
}

// personTypePriority orders a People list the same way the reference
// server does (confirmed by reading its DTO-assembly source under D12's
// Phase 1 — a behavior no OpenAPI schema or public doc describes, since
// it's a response-ordering rule, not a wire shape): actors first, then
// directors, then writers, then producers, everything else last. The
// reference server's own tie-break for two people at the same priority is
// each one's own billing-order field (present for actors, absent — so tied
// — for crew); this project has no such field for crew, so
// sort.SliceStable's original-order tie-break (TMDB's own crew list order)
// stands in for it, matching the reference server's own behavior for
// crew members that are equally unordered on its side too.
var personTypePriority = map[string]int{
	"Actor": 0, "GuestStar": 1, "Director": 2, "Writer": 3, "Producer": 4, "Composer": 4,
}

func personPriority(personType string) int {
	if p, ok := personTypePriority[personType]; ok {
		return p
	}
	return 10
}

// creditsToPeople converts TMDB's cast/crew shape into this package's own
// Result.People — cast ordered by TMDB's own "order" field (billing
// order), capped at maxCastCredits; crew filtered down to only the jobs
// crewTypeForJob recognizes, then the combined list is stable-sorted by
// personTypePriority so crew comes out Director/Writer/Producer-ordered
// regardless of the order TMDB's own crew array happened to list them in.
func creditsToPeople(c tmdbCredits) []Person {
	cast := append([]tmdbCastMember(nil), c.Cast...)
	sort.Slice(cast, func(i, j int) bool { return cast[i].Order < cast[j].Order })
	if len(cast) > maxCastCredits {
		cast = cast[:maxCastCredits]
	}

	people := make([]Person, 0, len(cast)+len(c.Crew))
	for _, m := range cast {
		people = append(people, Person{Name: m.Name, Role: m.Character, Type: "Actor", TMDBID: m.ID, ImageURL: profileURL(m.ProfilePath)})
	}
	for _, m := range c.Crew {
		t, ok := crewTypeForJob(m.Job)
		if !ok {
			continue
		}
		people = append(people, Person{Name: m.Name, Type: t, TMDBID: m.ID, ImageURL: profileURL(m.ProfilePath)})
	}
	sort.SliceStable(people, func(i, j int) bool {
		return personPriority(people[i].Type) < personPriority(people[j].Type)
	})
	return people
}

type tmdbEpisodeResponse struct {
	Name        string             `json:"name"`
	Overview    string             `json:"overview"`
	AirDate     string             `json:"air_date"`
	VoteAverage float64            `json:"vote_average"`
	StillPath   string             `json:"still_path"`
	Images      tmdbImagesResponse `json:"images"`
}

// tmdbSeasonResponse mirrors GET /tv/{id}/season/{season_number} — Name is
// the localized season name (e.g. "Season 1", or "Temporada 1" were this
// project's request to send language=pt-BR like q.SeriesTitle's request
// resolveSeriesID makes; neither this call nor any other TMDBProvider call
// sets a language parameter today, so TMDB's own default (en-US) applies
// throughout — a possible later enhancement, not this task's scope).
type tmdbSeasonResponse struct {
	Name       string             `json:"name"`
	Overview   string             `json:"overview"`
	PosterPath string             `json:"poster_path"`
	Images     tmdbImagesResponse `json:"images"`
}

func (p *TMDBProvider) lookupMovie(ctx context.Context, q Query) (Result, error) {
	// An already-resolved TMDb id (e.g. a ProviderIDs["Tmdb"] entry from an
	// .nfo) is authoritative: fetch that movie directly instead of searching
	// by a localized title, which can select a different record and rating.
	movieID := 0
	if v, ok := q.ExternalIDs["Tmdb"]; ok && v != "" {
		if id, err := strconv.Atoi(v); err == nil && id > 0 {
			movieID = id
		}
	}
	if movieID == 0 {
		search, err := p.get(ctx, "/search/movie", url.Values{
			"query": {q.Title},
			"year":  {yearParam(q.Year)},
		})
		if err != nil {
			return Result{}, err
		}
		var sr tmdbSearchResponse
		if err := json.Unmarshal(search, &sr); err != nil {
			return Result{}, &ProviderError{Code: "bad_response", Message: err.Error()}
		}
		if len(sr.Results) == 0 {
			return Result{}, ErrNotFound
		}
		movieID = sr.Results[0].ID
	}

	// append_to_response folds credits and images into this same call —
	// TMDB's documented way to do exactly this (this method stays a single
	// HTTP round trip either way). include_image_language limits posters,
	// backdrops and logos to pt/en/language-neutral art.
	details, err := p.get(ctx, fmt.Sprintf("/movie/%d", movieID), url.Values{
		"append_to_response":     {"credits,images"},
		"include_image_language": {tmdbImageLanguage},
	})
	if err != nil {
		return Result{}, err
	}
	var d tmdbDetailsResponse
	if err := json.Unmarshal(details, &d); err != nil {
		return Result{}, &ProviderError{Code: "bad_response", Message: err.Error()}
	}

	res := detailsToResult(d)
	res.Title = d.Title
	res.OriginalTitle = d.OriginalTitle
	if d.Tagline != "" {
		res.Tags = []string{d.Tagline}
	}
	res.PremiereDateUnix = parseTMDBDate(d.ReleaseDate)
	res.ExternalIDs = map[string]string{"Tmdb": strconv.Itoa(d.ID)}
	res.People = creditsToPeople(d.Credits)
	return res, nil
}

func (p *TMDBProvider) lookupSeries(ctx context.Context, q Query) (Result, error) {
	id, err := p.resolveSeriesID(ctx, q)
	if err != nil {
		return Result{}, err
	}

	// append_to_response folds credits, external_ids and images into this
	// same call, same technique lookupMovie uses — TMDB accepts a
	// comma-separated list of resources in one append_to_response parameter.
	details, err := p.get(ctx, fmt.Sprintf("/tv/%d", id), url.Values{
		"append_to_response":     {"credits,external_ids,images"},
		"include_image_language": {tmdbImageLanguage},
	})
	if err != nil {
		return Result{}, err
	}
	var d tmdbDetailsResponse
	if err := json.Unmarshal(details, &d); err != nil {
		return Result{}, &ProviderError{Code: "bad_response", Message: err.Error()}
	}

	res := detailsToResult(d)
	res.Title = d.Name
	res.OriginalTitle = d.OriginalName
	res.PremiereDateUnix = parseTMDBDate(d.FirstAirDate)
	res.People = creditsToPeople(d.Credits)
	res.ExternalIDs = map[string]string{"Tmdb": strconv.Itoa(id)}
	if d.ExternalIDs.ImdbID != "" {
		res.ExternalIDs["Imdb"] = d.ExternalIDs.ImdbID
	}
	if seriesHasEnded(d.Status) {
		res.EndDate = parseTMDBDate(d.LastAirDate)
	}
	return res, nil
}

// seriesHasEnded reports whether status — TMDB's TV "status" field — means
// the series has stopped producing new episodes, the only case
// lookupSeries sets Result.EndDate for: "Ended"/"Canceled" are TMDB's
// documented terminal values, while "Returning Series"/"In Production"/
// "Planned"/"Pilot" all mean more episodes are still expected, so an
// EndDate would be wrong (or at best a guess) for those.
func seriesHasEnded(status string) bool {
	switch status {
	case "Ended", "Canceled":
		return true
	default:
		return false
	}
}

func (p *TMDBProvider) lookupEpisode(ctx context.Context, q Query) (Result, error) {
	seriesID, err := p.resolveSeriesID(ctx, q)
	if err != nil {
		return Result{}, err
	}

	body, err := p.get(ctx, fmt.Sprintf("/tv/%d/season/%d/episode/%d", seriesID, q.SeasonNumber, q.EpisodeNumber), url.Values{
		"append_to_response":     {"images"},
		"include_image_language": {tmdbImageLanguage},
	})
	if err != nil {
		return Result{}, err
	}
	var e tmdbEpisodeResponse
	if err := json.Unmarshal(body, &e); err != nil {
		return Result{}, &ProviderError{Code: "bad_response", Message: err.Error()}
	}
	if e.Name == "" && e.Overview == "" {
		return Result{}, ErrNotFound
	}

	images := primaryArtwork(e.Images.Stills, e.StillPath, tmdbImageBase)
	return Result{
		Title:            e.Name,
		Overview:         e.Overview,
		CommunityRating:  e.VoteAverage,
		PremiereDateUnix: parseTMDBDate(e.AirDate),
		Images:           images,
		ExternalIDs:      map[string]string{"Tmdb": strconv.Itoa(seriesID)},
	}, nil
}

// lookupSeason resolves q's parent series the same way lookupEpisode does,
// then fetches that one season's own details — TMDB has no
// append_to_response=credits/external_ids for a season, so Result carries
// only Title/Overview/Images here, same scope as lookupEpisode's Result.
func (p *TMDBProvider) lookupSeason(ctx context.Context, q Query) (Result, error) {
	seriesID, err := p.resolveSeriesID(ctx, q)
	if err != nil {
		return Result{}, err
	}

	body, err := p.get(ctx, fmt.Sprintf("/tv/%d/season/%d", seriesID, q.SeasonNumber), url.Values{
		"append_to_response":     {"images"},
		"include_image_language": {tmdbImageLanguage},
	})
	if err != nil {
		return Result{}, err
	}
	var sn tmdbSeasonResponse
	if err := json.Unmarshal(body, &sn); err != nil {
		return Result{}, &ProviderError{Code: "bad_response", Message: err.Error()}
	}
	if sn.Name == "" && sn.Overview == "" {
		return Result{}, ErrNotFound
	}

	images := primaryArtwork(sn.Images.Posters, sn.PosterPath, tmdbImageBase)
	return Result{
		Title:       sn.Name,
		Overview:    sn.Overview,
		Images:      images,
		ExternalIDs: map[string]string{"Tmdb": strconv.Itoa(seriesID)},
	}, nil
}

// resolveSeriesID returns the TMDB series ID for q's parent series: reused
// from q.ExternalIDs["Tmdb"] if the caller already resolved it (a prior
// Series-kind Lookup in the same scan — see internal/scan), otherwise
// searched fresh by SeriesTitle so an episode Lookup is correct standalone
// too.
func (p *TMDBProvider) resolveSeriesID(ctx context.Context, q Query) (int, error) {
	if v, ok := q.ExternalIDs["Tmdb"]; ok && v != "" {
		if id, err := strconv.Atoi(v); err == nil {
			return id, nil
		}
	}

	// Scan sets Title/Year for a series and SeriesTitle for a season or an
	// episode's parent series; both spellings name the same search term.
	title := q.SeriesTitle
	if title == "" {
		title = q.Title
	}
	search, err := p.get(ctx, "/search/tv", url.Values{"query": {title}})
	if err != nil {
		return 0, err
	}
	var sr tmdbSearchResponse
	if err := json.Unmarshal(search, &sr); err != nil {
		return 0, &ProviderError{Code: "bad_response", Message: err.Error()}
	}
	if len(sr.Results) == 0 {
		return 0, ErrNotFound
	}
	return sr.Results[0].ID, nil
}

func detailsToResult(d tmdbDetailsResponse) Result {
	genres := make([]string, 0, len(d.Genres))
	for _, g := range d.Genres {
		genres = append(genres, g.Name)
	}
	studios := make([]string, 0, len(d.Networks))
	for _, n := range d.Networks {
		studios = append(studios, n.Name)
	}
	images := artworkImages(d.Images, d.PosterPath, d.BackdropPath)
	return Result{
		Overview:        d.Overview,
		Genres:          genres,
		Studios:         studios,
		CommunityRating: d.VoteAverage,
		Images:          images,
	}
}

// tmdbImageUsable rejects empty paths and SVG files. imagefetch only accepts
// raster image bodies, and a logo in SVG format is not something the client
// image pipeline can decode as a bitmap anyway.
func tmdbImageUsable(img tmdbImage) bool {
	p := strings.ToLower(strings.TrimSpace(img.FilePath))
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	return !strings.HasSuffix(p, ".svg")
}

// betterTMDBImage ranks artwork deterministically: highest TMDB vote first,
// then vote count, then pixel area, then path. TMDB offers no popularity for
// artwork beyond those; voting is the community signal it publishes for the
// image itself.
func betterTMDBImage(a, b tmdbImage) bool {
	if a.VoteAverage != b.VoteAverage {
		return a.VoteAverage > b.VoteAverage
	}
	if a.VoteCount != b.VoteCount {
		return a.VoteCount > b.VoteCount
	}
	if a.Width*a.Height != b.Width*b.Height {
		return a.Width*a.Height > b.Width*b.Height
	}
	return a.FilePath < b.FilePath
}

func pickTMDBImage(candidates []tmdbImage) (tmdbImage, bool) {
	var best tmdbImage
	found := false
	for _, img := range candidates {
		if !tmdbImageUsable(img) {
			continue
		}
		if !found || betterTMDBImage(img, best) {
			best, found = img, true
		}
	}
	return best, found
}

// artworkImages builds the Result.Images list in a stable order: Primary,
// Backdrop, Logo. Each kind takes TMDB's highest-voted usable image from the
// folded images resource and falls back to the details response's own path
// when the images list is absent or contains only SVG files.
func artworkImages(images tmdbImagesResponse, posterPath, backdropPath string) []Image {
	var out []Image
	if img, ok := pickTMDBImage(images.Posters); ok {
		out = append(out, Image{Kind: "Primary", URL: tmdbImageBase + img.FilePath})
	} else if posterPath != "" {
		out = append(out, Image{Kind: "Primary", URL: tmdbImageBase + posterPath})
	}
	if img, ok := pickTMDBImage(images.Backdrops); ok {
		out = append(out, Image{Kind: "Backdrop", URL: tmdbImageBase + img.FilePath})
	} else if backdropPath != "" {
		out = append(out, Image{Kind: "Backdrop", URL: tmdbImageBase + backdropPath})
	}
	if img, ok := pickTMDBImage(images.Logos); ok {
		out = append(out, Image{Kind: "Logo", URL: tmdbLogoBase + img.FilePath})
	}
	return out
}

// primaryArtwork is artworkImages for a single picture kind (season posters
// and episode stills): highest-voted usable image or the detail path.
func primaryArtwork(candidates []tmdbImage, fallbackPath, base string) []Image {
	if img, ok := pickTMDBImage(candidates); ok {
		return []Image{{Kind: "Primary", URL: base + img.FilePath}}
	}
	if fallbackPath != "" {
		return []Image{{Kind: "Primary", URL: base + fallbackPath}}
	}
	return nil
}

func yearParam(year int) string {
	if year <= 0 {
		return ""
	}
	return strconv.Itoa(year)
}

// parseTMDBDate converts TMDB's "YYYY-MM-DD" date strings to Unix seconds
// (Result.PremiereDateUnix's doc comment) — 0 on empty/unparseable input,
// matching Query/Result's "zero value means unknown" convention throughout
// this package.
func parseTMDBDate(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return 0
	}
	return t.Unix()
}

// get performs an authenticated GET against the TMDB API and returns the
// raw response body, translating non-2xx responses into a *ProviderError
// rather than letting a caller's json.Unmarshal fail on an HTML/plain-text
// error page.
func (p *TMDBProvider) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("api_key", p.apiKey)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, &ProviderError{Code: "transport", Message: err.Error()}
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, &ProviderError{Code: "transport", Message: err.Error()}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &ProviderError{Code: "transport", Message: err.Error()}
	}

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &ProviderError{Code: "rate_limited", Message: "TMDB API rate limit exceeded"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &ProviderError{Code: "tmdb_error", Message: fmt.Sprintf("TMDB API returned status %d", resp.StatusCode)}
	}
	return body, nil
}
