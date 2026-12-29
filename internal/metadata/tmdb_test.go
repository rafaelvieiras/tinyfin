package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// newTestTMDBProvider points a TMDBProvider at a local httptest.Server
// instead of the real TMDB API — no network access, no real API key
// needed, deterministic canned responses.
func newTestTMDBProvider(t *testing.T, mux *http.ServeMux) *TMDBProvider {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p := NewTMDBProvider("test-key")
	p.baseURL = srv.URL
	return p
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatalf("encoding test response: %v", err)
	}
}

func TestTMDBProviderLookupMovie(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("api_key"); got != "test-key" {
			t.Errorf("search/movie api_key = %q, want test-key", got)
		}
		if got := r.URL.Query().Get("query"); got != "The Matrix" {
			t.Errorf("search/movie query = %q, want %q", got, "The Matrix")
		}
		if got := r.URL.Query().Get("year"); got != "1999" {
			t.Errorf("search/movie year = %q, want 1999", got)
		}
		writeJSON(t, w, tmdbSearchResponse{Results: []tmdbSearchResult{{ID: 603, Title: "The Matrix"}}})
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbDetailsResponse{
			tmdbSearchResult: tmdbSearchResult{
				ID: 603, Title: "The Matrix", OriginalTitle: "The Matrix",
				Overview:    "A hacker discovers reality is a simulation.",
				ReleaseDate: "1999-03-31", VoteAverage: 8.2,
				PosterPath: "/poster.jpg", BackdropPath: "/backdrop.jpg",
			},
			Genres: []tmdbGenre{{Name: "Action"}, {Name: "Science Fiction"}},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindMovie, Title: "The Matrix", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "The Matrix" {
		t.Errorf("Title = %q, want %q", res.Title, "The Matrix")
	}
	if res.Overview == "" {
		t.Error("Overview is empty")
	}
	if len(res.Genres) != 2 {
		t.Errorf("len(Genres) = %d, want 2", len(res.Genres))
	}
	if res.ExternalIDs["Tmdb"] != "603" {
		t.Errorf("ExternalIDs[Tmdb] = %q, want 603", res.ExternalIDs["Tmdb"])
	}
	if res.PremiereDateUnix == 0 {
		t.Error("PremiereDateUnix is zero, want the parsed release date")
	}
	if len(res.Images) != 2 {
		t.Fatalf("len(Images) = %d, want 2", len(res.Images))
	}
	if res.Images[0].URL != tmdbImageBase+"/poster.jpg" {
		t.Errorf("Images[0].URL = %q, want %q", res.Images[0].URL, tmdbImageBase+"/poster.jpg")
	}
}

// TestTMDBProviderLookupMovieUsesExternalID proves a movie query carrying an
// already-resolved TMDb id skips /search/movie and fetches that exact movie,
// so a localized title cannot pick a different record.
func TestTMDBProviderLookupMovieUsesExternalID(t *testing.T) {
	searchCalled := false
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		searchCalled = true
		http.Error(w, "search should not be called", http.StatusInternalServerError)
	})
	mux.HandleFunc("/movie/615457", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "credits,images" {
			t.Errorf("append_to_response = %q, want credits,images", got)
		}
		writeJSON(t, w, tmdbDetailsResponse{
			tmdbSearchResult: tmdbSearchResult{
				ID: 615457, Title: "Nobody", OriginalTitle: "Nobody",
				ReleaseDate: "2021-03-26", VoteAverage: 7.9,
			},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{
		Kind: KindMovie, Title: "Anônimo", Year: 2021,
		ExternalIDs: map[string]string{"Tmdb": "615457"},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if searchCalled {
		t.Error("search/movie was called despite an external Tmdb id")
	}
	if res.Title != "Nobody" || res.CommunityRating != 7.9 {
		t.Errorf("result = %q / %v, want Nobody / 7.9", res.Title, res.CommunityRating)
	}
	if res.ExternalIDs["Tmdb"] != "615457" {
		t.Errorf("ExternalIDs[Tmdb] = %q, want 615457", res.ExternalIDs["Tmdb"])
	}
}

// TestTMDBProviderLookupMovieIncludesCredits proves lookupMovie's
// append_to_response=credits integration maps TMDB's cast/crew shape into
// Result.People: cast becomes Actor entries in billing order, and only the
// crew jobs crewTypeForJob recognizes (Director/Writer family/Producer)
// come through — everything else is dropped.
func TestTMDBProviderLookupMovieIncludesCredits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSearchResponse{Results: []tmdbSearchResult{{ID: 603, Title: "The Matrix"}}})
	})
	mux.HandleFunc("/movie/603", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "credits,images" {
			t.Errorf("append_to_response = %q, want credits,images", got)
		}
		writeJSON(t, w, tmdbDetailsResponse{
			tmdbSearchResult: tmdbSearchResult{ID: 603, Title: "The Matrix", ReleaseDate: "1999-03-31"},
			Credits: tmdbCredits{
				Cast: []tmdbCastMember{
					{ID: 8, Name: "Carrie-Anne Moss", Character: "Trinity", Order: 1, ProfilePath: "/moss.jpg"},
					{ID: 6384, Name: "Keanu Reeves", Character: "Neo", Order: 0, ProfilePath: "/reeves.jpg"},
				},
				Crew: []tmdbCrewMember{
					{ID: 9, Name: "Lana Wachowski", Job: "Director"},
					{ID: 10, Name: "Lilly Wachowski", Job: "Writer"},
					{ID: 11, Name: "Joel Silver", Job: "Producer"},
					{ID: 12, Name: "Bill Pope", Job: "Director of Photography"},
				},
			},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindMovie, Title: "The Matrix", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}

	// 2 cast (Actor, billing order) + 3 recognized crew jobs; "Director of
	// Photography" is dropped.
	if len(res.People) != 5 {
		t.Fatalf("len(People) = %d, want 5; got %+v", len(res.People), res.People)
	}
	if got := res.People[0]; got.Name != "Keanu Reeves" || got.Role != "Neo" || got.Type != "Actor" || got.TMDBID != 6384 {
		t.Errorf("People[0] = %+v, want {Keanu Reeves, Neo, Actor, 6384} (billing order 0 first)", got)
	}
	if got := res.People[1]; got.Name != "Carrie-Anne Moss" || got.Role != "Trinity" || got.Type != "Actor" {
		t.Errorf("People[1] = %+v, want {Carrie-Anne Moss, Trinity, Actor, ...}", got)
	}
	// profile_path is carried through as the absolute URL the person's photo
	// is published at, which is what becomes BaseItemPerson.PrimaryImageTag.
	if got, want := res.People[0].ImageURL, tmdbProfileBase+"/reeves.jpg"; got != want {
		t.Errorf("People[0].ImageURL = %q, want %q", got, want)
	}
	// A credit with no profile_path has no image source at all, so nothing
	// advertises an image that does not exist.
	if got := res.People[2].ImageURL; got != "" {
		t.Errorf("People[2] (%s) has ImageURL %q, want empty (no profile_path)", res.People[2].Name, got)
	}
	var gotTypes []string
	for _, p := range res.People[2:] {
		gotTypes = append(gotTypes, p.Type)
	}
	wantTypes := []string{"Director", "Writer", "Producer"}
	if len(gotTypes) != len(wantTypes) {
		t.Fatalf("crew types = %v, want %v", gotTypes, wantTypes)
	}
	for i, wt := range wantTypes {
		if gotTypes[i] != wt {
			t.Errorf("crew[%d].Type = %q, want %q", i, gotTypes[i], wt)
		}
	}
}

// TestCreditsToPeopleCapsCastAndOrdersByBilling proves creditsToPeople
// bounds cast to maxCastCredits and sorts by TMDB's "order" field
// regardless of input order.
func TestCreditsToPeopleCapsCastAndOrdersByBilling(t *testing.T) {
	var cast []tmdbCastMember
	for i := 0; i < maxCastCredits+5; i++ {
		// Deliberately reversed input order so a passing test proves
		// creditsToPeople sorts, not just passes input through.
		order := maxCastCredits + 5 - i
		cast = append(cast, tmdbCastMember{Name: fmt.Sprintf("Actor %d", order), Order: order})
	}
	people := creditsToPeople(tmdbCredits{Cast: cast})
	if len(people) != maxCastCredits {
		t.Fatalf("len(people) = %d, want %d (capped)", len(people), maxCastCredits)
	}
	if people[0].Name != "Actor 1" {
		t.Errorf("people[0].Name = %q, want %q (lowest Order first)", people[0].Name, "Actor 1")
	}
	for i, p := range people {
		wantName := fmt.Sprintf("Actor %d", i+1)
		if p.Name != wantName {
			t.Errorf("people[%d].Name = %q, want %q", i, p.Name, wantName)
		}
		if p.Type != "Actor" {
			t.Errorf("people[%d].Type = %q, want Actor", i, p.Type)
		}
	}
}

// TestCreditsToPeopleOrdersCrewByTypePriority proves creditsToPeople
// reorders crew into Director/Writer/Producer order regardless of the
// order TMDB's own crew array lists them in — the reference server's own
// People-assembly rule (confirmed by reading its source under D12's Phase
// 1, not derivable from the OpenAPI schema alone, since it's a response
// ordering rule rather than a wire shape). Crew is deliberately fed in
// reverse (Producer, Writer, Director) so a passing test proves
// creditsToPeople actually reorders, not just passes input through.
func TestCreditsToPeopleOrdersCrewByTypePriority(t *testing.T) {
	people := creditsToPeople(tmdbCredits{
		Cast: []tmdbCastMember{{Name: "Lead Actor", Order: 0}},
		Crew: []tmdbCrewMember{
			{Name: "A Producer", Job: "Producer"},
			{Name: "A Writer", Job: "Writer"},
			{Name: "A Director", Job: "Director"},
		},
	})
	wantOrder := []string{"Lead Actor", "A Director", "A Writer", "A Producer"}
	if len(people) != len(wantOrder) {
		t.Fatalf("len(people) = %d, want %d; got %+v", len(people), len(wantOrder), people)
	}
	for i, name := range wantOrder {
		if people[i].Name != name {
			t.Errorf("people[%d].Name = %q, want %q (Actor, then Director/Writer/Producer order)", i, people[i].Name, name)
		}
	}
}

// TestTMDBProviderLookupSeriesIncludesStudiosCreditsAndImdb proves
// lookupSeries' append_to_response=credits,external_ids integration maps
// TMDB's networks/credits/external_ids into Result.Studios/People/
// ExternalIDs["Imdb"], and that EndDate is only set once Status is a
// terminal value ("Ended").
func TestTMDBProviderLookupSeriesIncludesStudiosCreditsAndImdb(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSearchResponse{Results: []tmdbSearchResult{{ID: 1396, Name: "Breaking Bad"}}})
	})
	mux.HandleFunc("/tv/1396", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "credits,external_ids,images" {
			t.Errorf("append_to_response = %q, want credits,external_ids,images", got)
		}
		writeJSON(t, w, tmdbDetailsResponse{
			tmdbSearchResult: tmdbSearchResult{
				ID: 1396, Name: "Breaking Bad", OriginalName: "Breaking Bad",
				Overview: "A chemistry teacher turns to crime.", FirstAirDate: "2008-01-20",
				PosterPath: "/poster.jpg",
			},
			Networks:    []tmdbNetwork{{Name: "AMC"}},
			LastAirDate: "2013-09-29",
			Status:      "Ended",
			Credits: tmdbCredits{
				Cast: []tmdbCastMember{{ID: 17419, Name: "Bryan Cranston", Character: "Walter White", Order: 0}},
			},
			ExternalIDs: struct {
				ImdbID string `json:"imdb_id"`
			}{ImdbID: "tt0903747"},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindSeries, SeriesTitle: "Breaking Bad"})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}

	if len(res.Studios) != 1 || res.Studios[0] != "AMC" {
		t.Errorf("Studios = %v, want [AMC]", res.Studios)
	}
	if len(res.People) != 1 || res.People[0].Name != "Bryan Cranston" || res.People[0].Type != "Actor" {
		t.Errorf("People = %+v, want one Actor entry for Bryan Cranston", res.People)
	}
	if res.ExternalIDs["Tmdb"] != "1396" {
		t.Errorf("ExternalIDs[Tmdb] = %q, want 1396", res.ExternalIDs["Tmdb"])
	}
	if res.ExternalIDs["Imdb"] != "tt0903747" {
		t.Errorf("ExternalIDs[Imdb] = %q, want tt0903747", res.ExternalIDs["Imdb"])
	}
	if res.EndDate == 0 {
		t.Error("EndDate is zero, want the parsed last_air_date (Status = Ended)")
	}
}

// TestTMDBProviderLookupSeriesOmitsEndDateWhenOngoing proves lookupSeries
// leaves Result.EndDate at zero for a non-terminal Status, even when TMDB
// still returns a last_air_date (the date of the most recently aired
// episode, not a series finale, for a still-running show).
func TestTMDBProviderLookupSeriesOmitsEndDateWhenOngoing(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSearchResponse{Results: []tmdbSearchResult{{ID: 1399, Name: "Ongoing Show"}}})
	})
	mux.HandleFunc("/tv/1399", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbDetailsResponse{
			tmdbSearchResult: tmdbSearchResult{ID: 1399, Name: "Ongoing Show"},
			LastAirDate:      "2026-01-01",
			Status:           "Returning Series",
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindSeries, SeriesTitle: "Ongoing Show"})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.EndDate != 0 {
		t.Errorf("EndDate = %d, want 0 (Status = Returning Series, still airing)", res.EndDate)
	}
}

func TestTMDBProviderLookupSeason(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/1396/season/1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSeasonResponse{Name: "Season 1", Overview: "The first season.", PosterPath: "/season1.jpg"})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{
		Kind: KindSeason, SeriesTitle: "Breaking Bad", SeasonNumber: 1,
		ExternalIDs: map[string]string{"Tmdb": "1396"},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "Season 1" {
		t.Errorf("Title = %q, want %q", res.Title, "Season 1")
	}
	if len(res.Images) != 1 || res.Images[0].Kind != "Primary" || res.Images[0].URL != tmdbImageBase+"/season1.jpg" {
		t.Errorf("Images = %+v, want one Primary image at %s", res.Images, tmdbImageBase+"/season1.jpg")
	}
}

func TestTMDBProviderLookupSeasonNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/1396/season/99", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSeasonResponse{})
	})

	p := newTestTMDBProvider(t, mux)
	_, err := p.Lookup(context.Background(), Query{
		Kind: KindSeason, SeriesTitle: "Breaking Bad", SeasonNumber: 99,
		ExternalIDs: map[string]string{"Tmdb": "1396"},
	})
	if err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTMDBProviderLookupMovieNotFound(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbSearchResponse{Results: nil})
	})

	p := newTestTMDBProvider(t, mux)
	_, err := p.Lookup(context.Background(), Query{Kind: KindMovie, Title: "Some Obscure Title Nobody Made", Year: 1900})
	if err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestTMDBProviderLookupEpisodeUsesKnownSeriesID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		t.Error("search/tv should not be called when ExternalIDs already has a Tmdb series ID")
	})
	mux.HandleFunc("/tv/1396/season/1/episode/1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbEpisodeResponse{
			Name: "Pilot", Overview: "A high school chemistry teacher...",
			AirDate: "2008-01-20", VoteAverage: 9.0, StillPath: "/still.jpg",
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{
		Kind: KindEpisode, SeriesTitle: "Breaking Bad", SeasonNumber: 1, EpisodeNumber: 1,
		ExternalIDs: map[string]string{"Tmdb": "1396"},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "Pilot" {
		t.Errorf("Title = %q, want %q", res.Title, "Pilot")
	}
	if len(res.Images) != 1 || res.Images[0].Kind != "Primary" {
		t.Errorf("Images = %+v, want one Primary image", res.Images)
	}
}

func TestTMDBProviderLookupEpisodeResolvesSeriesIDWhenUnknown(t *testing.T) {
	mux := http.NewServeMux()
	searchCalled := false
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		searchCalled = true
		writeJSON(t, w, tmdbSearchResponse{Results: []tmdbSearchResult{{ID: 1396, Name: "Breaking Bad"}}})
	})
	mux.HandleFunc("/tv/1396/season/1/episode/1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, tmdbEpisodeResponse{Name: "Pilot", Overview: "..."})
	})

	p := newTestTMDBProvider(t, mux)
	_, err := p.Lookup(context.Background(), Query{
		Kind: KindEpisode, SeriesTitle: "Breaking Bad", SeasonNumber: 1, EpisodeNumber: 1,
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !searchCalled {
		t.Error("expected /search/tv to be called when no Tmdb series ID was already known")
	}
}

func TestTMDBProviderLookupRateLimited(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})

	p := newTestTMDBProvider(t, mux)
	_, err := p.Lookup(context.Background(), Query{Kind: KindMovie, Title: "X", Year: 2000})
	var pe *ProviderError
	if err == nil {
		t.Fatal("err = nil, want a *ProviderError")
	}
	if !asProviderError(err, &pe) || pe.Code != "rate_limited" {
		t.Errorf("err = %v, want ProviderError{Code: rate_limited}", err)
	}
}

func TestTMDBProviderLookupMovieSelectsArtworkFromImages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/movie", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{
			"results": []map[string]any{{"id": 550, "title": "Fight Club"}},
		})
	})
	mux.HandleFunc("/movie/550", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "credits,images" {
			t.Errorf("append_to_response = %q, want %q", got, "credits,images")
		}
		if got := r.URL.Query().Get("include_image_language"); got != "pt,en,null" {
			t.Errorf("include_image_language = %q, want %q", got, "pt,en,null")
		}
		writeJSON(t, w, map[string]any{
			"id": 550, "title": "Fight Club", "release_date": "1999-10-15",
			"poster_path": "/fallback-poster.jpg", "backdrop_path": "/fallback-backdrop.jpg",
			"images": map[string]any{
				"posters": []map[string]any{
					{"file_path": "/low-poster.jpg", "vote_average": 2.0, "width": 500, "height": 750},
					{"file_path": "/best-poster.jpg", "vote_average": 8.0, "width": 2000, "height": 3000},
				},
				"backdrops": []map[string]any{
					{"file_path": "/low-backdrop.jpg", "vote_average": 3.0, "width": 1280, "height": 720},
					{"file_path": "/best-backdrop.jpg", "vote_average": 7.0, "width": 3840, "height": 2160},
				},
				"logos": []map[string]any{
					{"file_path": "/high-vote.svg", "vote_average": 9.9, "width": 1000, "height": 300},
					{"file_path": "/other-logo.png", "vote_average": 4.0, "width": 800, "height": 250},
					{"file_path": "/best-logo.png", "vote_average": 6.0, "width": 500, "height": 200},
				},
			},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindMovie, Title: "Fight Club", Year: 1999})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(res.Images) != 3 {
		t.Fatalf("Images = %+v, want Primary, Backdrop and Logo", res.Images)
	}
	want := []Image{
		{Kind: "Primary", URL: tmdbImageBase + "/best-poster.jpg"},
		{Kind: "Backdrop", URL: tmdbImageBase + "/best-backdrop.jpg"},
		{Kind: "Logo", URL: "https://image.tmdb.org/t/p/w500/best-logo.png"},
	}
	for i := range want {
		if res.Images[i] != want[i] {
			t.Errorf("Images[%d] = %+v, want %+v", i, res.Images[i], want[i])
		}
	}
}

func TestTMDBProviderLookupSeriesUsesTitleAndSelectsArtwork(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/tv", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("query"); got != "Breaking Bad" {
			t.Errorf("search/tv query = %q, want %q (scan supplies Title for a series)", got, "Breaking Bad")
		}
		writeJSON(t, w, map[string]any{
			"results": []map[string]any{{"id": 1396, "name": "Breaking Bad"}},
		})
	})
	mux.HandleFunc("/tv/1396", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "credits,external_ids,images" {
			t.Errorf("append_to_response = %q, want %q", got, "credits,external_ids,images")
		}
		if got := r.URL.Query().Get("include_image_language"); got != "pt,en,null" {
			t.Errorf("include_image_language = %q, want %q", got, "pt,en,null")
		}
		writeJSON(t, w, map[string]any{
			"id": 1396, "name": "Breaking Bad", "overview": "Chemistry teacher.",
			"first_air_date": "2008-01-20", "status": "Ended",
			"networks": []map[string]any{{"name": "AMC"}},
			"credits": map[string]any{
				"cast": []map[string]any{{"id": 17419, "name": "Bryan Cranston", "character": "Walter White", "order": 0, "profile_path": "/cranston.jpg"}},
			},
			"external_ids": map[string]any{"imdb_id": "tt0903747"},
			"images": map[string]any{
				"posters": []map[string]any{
					{"file_path": "/series-poster.jpg", "vote_average": 7.0, "width": 1000, "height": 1500},
				},
				"backdrops": []map[string]any{
					{"file_path": "/series-backdrop.jpg", "vote_average": 6.4, "width": 1920, "height": 1080},
				},
				"logos": []map[string]any{
					{"file_path": "/series-logo.png", "vote_average": 6.3, "width": 1000, "height": 600},
				},
			},
		})
	})

	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{Kind: KindSeries, Title: "Breaking Bad", Year: 2008})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if res.Title != "Breaking Bad" || res.ExternalIDs["Tmdb"] != "1396" {
		t.Fatalf("result = %+v", res)
	}
	if len(res.People) != 1 || res.People[0].ImageURL != tmdbProfileBase+"/cranston.jpg" {
		t.Errorf("People = %+v, want Bryan Cranston with profile photo", res.People)
	}
	want := []Image{
		{Kind: "Primary", URL: tmdbImageBase + "/series-poster.jpg"},
		{Kind: "Backdrop", URL: tmdbImageBase + "/series-backdrop.jpg"},
		{Kind: "Logo", URL: "https://image.tmdb.org/t/p/w500/series-logo.png"},
	}
	if len(res.Images) != len(want) {
		t.Fatalf("Images = %+v, want %+v", res.Images, want)
	}
	for i := range want {
		if res.Images[i] != want[i] {
			t.Errorf("Images[%d] = %+v, want %+v", i, res.Images[i], want[i])
		}
	}
}

func TestTMDBProviderLookupSeasonSelectsPosterFromImages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/1396/season/1", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "images" {
			t.Errorf("append_to_response = %q, want images", got)
		}
		if got := r.URL.Query().Get("include_image_language"); got != "pt,en,null" {
			t.Errorf("include_image_language = %q, want %q", got, "pt,en,null")
		}
		writeJSON(t, w, map[string]any{
			"name": "Season 1", "overview": "The first season.", "poster_path": "/fallback-season.jpg",
			"images": map[string]any{
				"posters": []map[string]any{
					{"file_path": "/low-season.jpg", "vote_average": 2.0},
					{"file_path": "/best-season.jpg", "vote_average": 8.0},
				},
			},
		})
	})
	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{
		Kind: KindSeason, SeriesTitle: "Breaking Bad", SeasonNumber: 1,
		ExternalIDs: map[string]string{"Tmdb": "1396"},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(res.Images) != 1 || res.Images[0] != (Image{Kind: "Primary", URL: tmdbImageBase + "/best-season.jpg"}) {
		t.Errorf("Images = %+v, want the highest-voted season poster", res.Images)
	}
}

func TestTMDBProviderLookupEpisodeSelectsStillFromImages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/tv/1396/season/1/episode/1", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("append_to_response"); got != "images" {
			t.Errorf("append_to_response = %q, want images", got)
		}
		if got := r.URL.Query().Get("include_image_language"); got != "pt,en,null" {
			t.Errorf("include_image_language = %q, want %q", got, "pt,en,null")
		}
		writeJSON(t, w, map[string]any{
			"name": "Pilot", "overview": "First episode.", "still_path": "/fallback-still.jpg",
			"images": map[string]any{
				"stills": []map[string]any{
					{"file_path": "/low-still.jpg", "vote_average": 2.0},
					{"file_path": "/best-still.jpg", "vote_average": 9.0},
				},
			},
		})
	})
	p := newTestTMDBProvider(t, mux)
	res, err := p.Lookup(context.Background(), Query{
		Kind: KindEpisode, SeriesTitle: "Breaking Bad", SeasonNumber: 1, EpisodeNumber: 1,
		ExternalIDs: map[string]string{"Tmdb": "1396"},
	})
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(res.Images) != 1 || res.Images[0] != (Image{Kind: "Primary", URL: tmdbImageBase + "/best-still.jpg"}) {
		t.Errorf("Images = %+v, want the highest-voted still", res.Images)
	}
}

func asProviderError(err error, target **ProviderError) bool {
	pe, ok := err.(*ProviderError)
	if !ok {
		return false
	}
	*target = pe
	return true
}
