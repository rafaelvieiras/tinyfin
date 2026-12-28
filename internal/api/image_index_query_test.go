package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// newImageIndexTestServer is a server with a real DataDir and store so
// chapter pictures and item image refs can be served and indexed.
func newImageIndexTestServer(t *testing.T) (*httptest.Server, *sqlite.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := sqlite.New(filepath.Join(dir, "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	srv := startTestServer(t, st, Config{ServerName: "TestServer", DataDir: dir})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st, dir
}

func getImageBody(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, body
}

func TestChapterImageReadsQueryImageIndex(t *testing.T) {
	ts, st, dir := newImageIndexTestServer(t)
	libID := createTestLibrary(t, st, "ChapterIndexLib", storage.CollectionTypeMovies)
	item := createTestItem(t, st, storage.Item{
		Type:      storage.ItemTypeMovie,
		LibraryID: libID,
		Name:      "Chapter Index Movie",
		Path:      filepath.Join(dir, "movie.mkv"),
		Chapters: []storage.ChapterRef{
			{Name: "One", StartTicks: 0},
			{Name: "Two", StartTicks: 10_000_000},
		},
	})
	chapDir := filepath.Join(dir, "chapters", string(item.ID))
	if err := os.MkdirAll(chapDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	first := pictureFile(t, chapDir, "0.jpg", 320, 180, "jpg")
	second := pictureFile(t, chapDir, "10000000.jpg", 160, 90, "jpg")
	firstBytes, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("ReadFile first: %v", err)
	}
	secondBytes, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("ReadFile second: %v", err)
	}

	base := ts.URL + "/Items/" + string(item.ID) + "/Images/Chapter"
	// The path route already selects the requested index.
	if st, got := getImageBody(t, base+"/1"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s/1 = %d, %d bytes; want 200 and the second still", base, st, len(got))
	}
	// Query index: the form the Android TV client uses.
	if st, got := getImageBody(t, base+"?imageIndex=1"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s?imageIndex=1 = %d, %d bytes; want 200 and the second still", base, st, len(got))
	}
	if st, got := getImageBody(t, base+"?imageIndex=0"); st != http.StatusOK || string(got) != string(firstBytes) {
		t.Fatalf("GET %s?imageIndex=0 = %d; want the first still", base, st)
	}
	// A path index wins over the query, including a bad query value.
	if st, got := getImageBody(t, base+"/1?imageIndex=x"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s/1?imageIndex=x = %d, %d bytes; want 200 and the second still", base, st, len(got))
	}
	// A bad query index is a validation problem, an out-of-range one is 404.
	status, body := getImageBody(t, base+"?imageIndex=x")
	if status != http.StatusBadRequest || !strings.Contains(string(body), `"imageIndex"`) {
		t.Fatalf("GET %s?imageIndex=x = %d %s; want 400 naming imageIndex", base, status, body)
	}
	var problem struct {
		Errors map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal(body, &problem); err != nil {
		t.Fatalf("decode problem: %v", err)
	}
	if len(problem.Errors["imageIndex"]) == 0 {
		t.Fatalf("validation problem has no imageIndex error: %s", body)
	}
	for _, q := range []string{"2", "-1"} {
		if st, _ := getImageBody(t, base+"?imageIndex="+q); st != http.StatusNotFound {
			t.Fatalf("GET %s?imageIndex=%s = %d; want 404", base, q, st)
		}
	}
}

func TestItemImageReadsQueryImageIndex(t *testing.T) {
	ts, st, dir := newImageIndexTestServer(t)
	libID := createTestLibrary(t, st, "BackdropIndexLib", storage.CollectionTypeMovies)
	item := createTestItem(t, st, storage.Item{
		Type:      storage.ItemTypeMovie,
		LibraryID: libID,
		Name:      "Backdrop Index Movie",
		Path:      filepath.Join(dir, "movie.mkv"),
	})
	first := pictureFile(t, dir, "bd0.jpg", 320, 180, "jpg")
	second := pictureFile(t, dir, "bd1.jpg", 160, 90, "jpg")
	firstBytes, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("ReadFile first: %v", err)
	}
	secondBytes, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("ReadFile second: %v", err)
	}
	for i, ref := range []storage.ImageRef{
		{ItemID: item.ID, Kind: "Backdrop", Index: 0, Path: first, Tag: "tag-bd-0", Width: 320, Height: 180},
		{ItemID: item.ID, Kind: "Backdrop", Index: 1, Path: second, Tag: "tag-bd-1", Width: 160, Height: 90},
	} {
		if err := st.UpsertImageRef(context.Background(), ref); err != nil {
			t.Fatalf("UpsertImageRef %d: %v", i, err)
		}
	}
	base := ts.URL + "/Items/" + string(item.ID) + "/Images/Backdrop"
	if st, got := getImageBody(t, base+"/1"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s/1 = %d; want 200 and the second backdrop", base, st)
	}
	if st, got := getImageBody(t, base+"?imageIndex=1"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s?imageIndex=1 = %d; want 200 and the second backdrop", base, st)
	}
	if st, got := getImageBody(t, base+"?imageIndex=0"); st != http.StatusOK || string(got) != string(firstBytes) {
		t.Fatalf("GET %s?imageIndex=0 = %d; want 200 and the first backdrop", base, st)
	}
	if st, got := getImageBody(t, base+"/1?imageIndex=x"); st != http.StatusOK || string(got) != string(secondBytes) {
		t.Fatalf("GET %s/1?imageIndex=x = %d; want 200 and the second backdrop", base, st)
	}
	status, body := getImageBody(t, base+"?imageIndex=x")
	if status != http.StatusBadRequest || !strings.Contains(string(body), `"imageIndex"`) {
		t.Fatalf("GET %s?imageIndex=x = %d %s; want 400 naming imageIndex", base, status, body)
	}
	if st, _ := getImageBody(t, base+"?imageIndex=2"); st != http.StatusNotFound {
		t.Fatalf("GET %s?imageIndex=2 = %d; want 404", base, st)
	}
}
