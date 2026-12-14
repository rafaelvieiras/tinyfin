package api

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TestPersonDTOCarriesItsOwnPhoto covers browse.persons.R6: a credit's own
// details page is built from the named-item DTO, which used to answer with an
// empty ImageTags whatever the person had. The client builds the avatar URL
// from that tag and only then asks for the bytes, so an empty map means a
// blank portrait on every cast page while the server is holding the picture
// and serving it perfectly well at /Items/{id}/Images/Primary.
func TestPersonDTOCarriesItsOwnPhoto(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestUser(t, st, "nina", "ninapass")
	token := loginToken(t, ts.URL, user.Name, "ninapass")
	get := authedClient(t, ts.URL, token)

	libID := createTestLibrary(t, st, "Movies", storage.CollectionTypeMovies)
	createTestItem(t, st, storage.Item{
		Type: storage.ItemTypeMovie, LibraryID: libID, Name: "Shot", SortName: "shot",
		Path: "/media/movies/Shot/Shot.mkv",
		People: []storage.Person{
			{Name: "Ann Actor", Role: "Lead", Type: "Actor"},
			{Name: "Bob Actor", Role: "Friend", Type: "Actor"},
		},
	})

	photo := filepath.Join(t.TempDir(), "ann.jpg")
	if err := os.WriteFile(photo, personImagePNG(t, 40, 60), 0o644); err != nil {
		t.Fatalf("writing the photo: %v", err)
	}
	annID := personID("Ann Actor")
	if err := st.UpsertPersonImage(t.Context(), storage.PersonImage{
		PersonID: storage.ItemID(annID), Source: photo,
	}); err != nil {
		t.Fatalf("UpsertPersonImage: %v", err)
	}

	person := func(id, what string) baseItemDto {
		t.Helper()
		resp := get(http.MethodGet, "/Items/"+id)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: GET /Items/%s status = %d, want 200", what, id, resp.StatusCode)
		}
		var dto baseItemDto
		if err := json.NewDecoder(resp.Body).Decode(&dto); err != nil {
			t.Fatalf("%s: decoding: %v", what, err)
		}
		if dto.Type != string(storage.ItemTypePerson) {
			t.Fatalf("%s: Type = %q, want Person", what, dto.Type)
		}
		return dto
	}

	// A credit with a photo publishes it, tag and all.
	withPhoto := person(annID, "a credit with a photo")
	want := personImageTag(photo)
	if got := withPhoto.ImageTags["Primary"]; got != want {
		t.Fatalf("Ann Actor ImageTags.Primary = %q, want %q — the client never asks for an untagged image", got, want)
	}
	// Before the bytes are here the ratio is unknown and stays unset; once the
	// download has recorded the picture's size, the page can reserve its box.
	if withPhoto.PrimaryImageAspectRatio != nil {
		t.Errorf("Ann Actor PrimaryImageAspectRatio = %v before the picture was stored, want absent", *withPhoto.PrimaryImageAspectRatio)
	}
	if err := st.UpsertPersonImage(t.Context(), storage.PersonImage{
		PersonID: storage.ItemID(annID), Source: photo, Tag: want, Width: 40, Height: 60,
	}); err != nil {
		t.Fatalf("UpsertPersonImage (downloaded): %v", err)
	}
	downloaded := person(annID, "a credit whose photo was downloaded")
	if downloaded.PrimaryImageAspectRatio == nil {
		t.Fatalf("Ann Actor PrimaryImageAspectRatio missing after the picture was stored")
	}
	if got := *downloaded.PrimaryImageAspectRatio; math.Abs(got-40.0/60.0) > 1e-9 {
		t.Errorf("Ann Actor PrimaryImageAspectRatio = %v, want %v", got, 40.0/60.0)
	}
	if got := downloaded.ImageTags["Primary"]; got != want {
		t.Errorf("Ann Actor ImageTags.Primary = %q after the download, want %q", got, want)
	}

	// A credit without one advertises nothing, so the client draws its
	// placeholder instead of asking for a picture that is not there.
	bob := person(personID("Bob Actor"), "a credit without a photo")
	if tag, ok := bob.ImageTags["Primary"]; ok {
		t.Errorf("Bob Actor ImageTags.Primary = %q, want absent", tag)
	}
}
