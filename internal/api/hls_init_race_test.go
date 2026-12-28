package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// TestHLSFMP4InitSegmentWaitsForContent pins the race that made Chrome's HLS
// player fail with fragParsingError: ffmpeg creates seg_init.mp4 empty before
// writing the fMP4 header, and the handler used to return the zero-byte file
// as soon as it existed.
func TestHLSFMP4InitSegmentWaitsForContent(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "ffmpeg.sh")
	body := "#!" + sh + "\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in -encoders|-hwaccels|-decoders) exit 0;; esac\n" +
		"done\n" +
		": > seg_init.mp4\n" +
		"sleep 0.35\n" +
		"printf 'xxxxftyp' > seg_init.mp4\n" +
		"printf 'seg0' > seg_00000.mp4\n" +
		"printf 'seg1' > seg_00001.mp4\n" +
		"exec sleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "input.mp4")
	if err := os.WriteFile(input, []byte("not-read-by-the-fake-ffmpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{
		ServerName:          "TestServer",
		DataDir:             t.TempDir(),
		TranscodeFFmpegPath: script,
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	user := createTestUser(t, st, "juno", "junopass")
	token := loginToken(t, ts.URL, user.Name, "junopass")
	libID := createTestLibrary(t, st, "JunoLib", storage.CollectionTypeMovies)
	item := createTestItem(t, st, storage.Item{
		Type:         storage.ItemTypeMovie,
		LibraryID:    libID,
		Name:         "Init Race Movie",
		Container:    "mp4",
		Path:         input,
		RunTimeTicks: func() *int64 { v := int64(20_000_000); return &v }(),
		MediaStreams: []storage.MediaStreamRef{
			{Type: storage.StreamTypeVideo, Codec: "h264", IsDefault: true},
			{Type: storage.StreamTypeAudio, Codec: "aac", IsDefault: true},
		},
	})
	get := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", `MediaBrowser Token="`+token+`"`)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return resp
	}
	pl := get("/Videos/" + string(item.ID) + "/main.m3u8?MediaSourceId=" + string(item.ID) + "&SegmentContainer=mp4")
	defer func() { _ = pl.Body.Close() }()
	if pl.StatusCode != http.StatusOK {
		t.Fatalf("main.m3u8 status = %d, want 200", pl.StatusCode)
	}
	raw, err := io.ReadAll(pl.Body)
	if err != nil {
		t.Fatal(err)
	}
	var initURI string
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), `#EXT-X-MAP:URI="`); ok {
			initURI, _, _ = strings.Cut(rest, `"`)
			break
		}
	}
	if initURI == "" {
		t.Fatalf("playlist has no EXT-X-MAP init segment:\n%s", raw)
	}
	resp := get("/Videos/" + string(item.ID) + "/" + initURI)
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("init segment status = %d, want 200", resp.StatusCode)
	}
	if len(got) < 8 || string(got[4:8]) != "ftyp" {
		t.Fatalf("init segment body = %d bytes %q, want the fMP4 header after ffmpeg writes it", len(got), got)
	}
}
