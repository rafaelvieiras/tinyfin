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
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

type segmentEnv struct {
	t        *testing.T
	ts       *httptest.Server
	srv      *Server
	st       *sqlite.Store
	token    string
	libID    storage.LibraryID
	itemID   storage.ItemID
	filePath string
	runtime  int64
}

func newSegmentEnv(t *testing.T) *segmentEnv {
	t.Helper()
	st, err := sqlite.New(filepath.Join(t.TempDir(), "tinyfin.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := startTestServer(t, st, Config{ServerName: "TestServer"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	createTestAdminUser(t, st, "admin", "adminpass")
	token := loginToken(t, ts.URL, "admin", "adminpass")

	e := &segmentEnv{t: t, ts: ts, srv: srv, st: st, token: token}
	e.libID = "22222222222222222222222222222222"
	if err := st.UpsertLibrary(context.Background(), storage.Library{
		ID: e.libID, Name: "Movies", CollectionType: storage.CollectionTypeMovies,
		LibraryOptions: []byte(`{"DisabledMediaSegmentProviders":[],"MediaSegmentProviderOrder":[]}`),
	}); err != nil {
		t.Fatalf("UpsertLibrary: %v", err)
	}
	e.filePath = filepath.Join(t.TempDir(), "movie.mkv")
	if err := os.WriteFile(e.filePath, []byte("media"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	e.runtime = 1000
	e.itemID = "11111111111111111111111111111111"
	e.upsertItem(t, []storage.ChapterRef{
		{StartTicks: 0, Name: "Opening"},
		{StartTicks: 100, Name: ""},
		{StartTicks: 200, Name: "Making Of"},
		{StartTicks: 300, Name: "Credits"},
	})
	return e
}

func (e *segmentEnv) upsertItem(t *testing.T, chapters []storage.ChapterRef) {
	t.Helper()
	rt := e.runtime
	if err := e.st.UpsertItem(context.Background(), storage.Item{
		ID: e.itemID, Type: storage.ItemTypeMovie, LibraryID: e.libID, Name: "Movie",
		Path: e.filePath, RunTimeTicks: &rt, Chapters: chapters, DateCreated: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("UpsertItem: %v", err)
	}
}

func (e *segmentEnv) do(method, path, body string) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", `MediaBrowser Token="`+e.token+`"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e *segmentEnv) runTask() {
	e.t.Helper()
	status, body := e.do(http.MethodPost, "/ScheduledTasks/Running/f861734dd71b37f9482b52a820e39013", "")
	if status != http.StatusNoContent {
		e.t.Fatalf("POST task = %d %s", status, body)
	}
	e.srv.mediaSegments.Wait()
	if e.srv.mediaSegments.TaskLast().Start.IsZero() {
		e.t.Fatal("task did not record a run")
	}
}

func TestMediaSegmentsTaskAndReadRoute(t *testing.T) {
	e := newSegmentEnv(t)

	// Before the extraction task runs, a library scan leaves no segments and
	// HasSegments is false (chapters.segments.R1).
	status, body := e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET MediaSegments = %d %s", status, body)
	}
	var empty mediaSegmentDtoQueryResult
	if err := json.Unmarshal(body, &empty); err != nil || len(empty.Items) != 0 || empty.TotalRecordCount != 0 {
		t.Fatalf("empty segments = %s, %v", body, err)
	}
	status, body = e.do(http.MethodGet, "/Items/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET item = %d %s", status, body)
	}
	var item struct {
		MediaSources []mediaSourceInfoDto `json:"MediaSources"`
	}
	if err := json.Unmarshal(body, &item); err != nil {
		t.Fatalf("decode item: %v", err)
	}
	if len(item.MediaSources) != 1 || item.MediaSources[0].HasSegments {
		t.Fatalf("before task HasSegments = %+v", item.MediaSources)
	}

	e.runTask()
	status, body = e.do(http.MethodGet, "/ScheduledTasks", "")
	if status != http.StatusOK {
		t.Fatalf("GET ScheduledTasks = %d %s", status, body)
	}
	var tasks []scheduledTaskInfo
	if err := json.Unmarshal(body, &tasks); err != nil {
		t.Fatalf("decode ScheduledTasks: %v", err)
	}
	var segTask *scheduledTaskInfo
	for i := range tasks {
		if tasks[i].Key == "TaskExtractMediaSegments" {
			segTask = &tasks[i]
		}
	}
	if segTask == nil || segTask.State != "Idle" || segTask.LastExecutionResult == nil ||
		segTask.LastExecutionResult.Status != "Completed" {
		t.Fatalf("segment task info = %+v", segTask)
	}
	status, body = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET MediaSegments after task = %d %s", status, body)
	}
	var got mediaSegmentDtoQueryResult
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode segments: %v", err)
	}
	if got.TotalRecordCount != 2 || len(got.Items) != 2 {
		t.Fatalf("segments = %s", body)
	}
	if got.Items[0].Type != "Intro" || got.Items[0].StartTicks != 0 || got.Items[0].EndTicks != 100 ||
		got.Items[0].ItemID != string(e.itemID) || got.Items[0].ID == "" {
		t.Fatalf("first segment = %+v", got.Items[0])
	}
	if got.Items[1].Type != "Outro" || got.Items[1].StartTicks != 300 || got.Items[1].EndTicks != 1000 {
		t.Fatalf("second segment = %+v", got.Items[1])
	}
	firstIDs := []string{got.Items[0].ID, got.Items[1].ID}

	// Type filters, repeatable/comma, preserve order and never invent rows.
	for _, q := range []string{"includeSegmentTypes=Intro", "includeSegmentTypes=intro", "includeSegmentTypes=5", "includeSegmentTypes=Intro,commercial"} {
		status, body = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID)+"?"+q, "")
		if status != http.StatusOK {
			t.Fatalf("filter %s = %d %s", q, status, body)
		}
		var filtered mediaSegmentDtoQueryResult
		if err := json.Unmarshal(body, &filtered); err != nil {
			t.Fatalf("decode filter: %v", err)
		}
		if len(filtered.Items) != 1 || filtered.Items[0].Type != "Intro" {
			t.Fatalf("filter %s = %s", q, body)
		}
	}
	status, _ = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID)+"?includeSegmentTypes=Bogus", "")
	if status != http.StatusBadRequest {
		t.Fatalf("bad filter status = %d", status)
	}

	// HasSegments is exposed on item and playback media sources.
	status, body = e.do(http.MethodGet, "/Items/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET item after task = %d %s", status, body)
	}
	if err := json.Unmarshal(body, &item); err != nil || len(item.MediaSources) != 1 || !item.MediaSources[0].HasSegments {
		t.Fatalf("after task HasSegments = %+v, %v", item.MediaSources, err)
	}
	status, body = e.do(http.MethodGet, "/Items/"+string(e.itemID)+"/PlaybackInfo", "")
	if status != http.StatusOK {
		t.Fatalf("PlaybackInfo = %d %s", status, body)
	}
	var play playbackInfoResponse
	if err := json.Unmarshal(body, &play); err != nil || len(play.MediaSources) != 1 || !play.MediaSources[0].HasSegments {
		t.Fatalf("PlaybackInfo HasSegments = %+v, %v", play.MediaSources, err)
	}

	// Unchanged rerun preserves row ids.
	e.runTask()
	status, body = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET MediaSegments rerun = %d %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.Items) != 2 ||
		got.Items[0].ID != firstIDs[0] || got.Items[1].ID != firstIDs[1] {
		t.Fatalf("rerun ids changed = %s", body)
	}

	// Library-level disable filters rows but leaves HasSegments true; saving
	// through the library options route persists both segment arrays.
	status, body = e.do(http.MethodPost, "/Library/VirtualFolders/LibraryOptions",
		`{"Id":"`+string(e.libID)+`","LibraryOptions":{"DisabledMediaSegmentProviders":["chapter segments provider"],"MediaSegmentProviderOrder":["Chapter Segments Provider"]}}`)
	if status != http.StatusNoContent {
		t.Fatalf("save LibraryOptions disable = %d %s", status, body)
	}
	status, body = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET MediaSegments disabled = %d %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.Items) != 0 {
		t.Fatalf("disabled provider segments = %s", body)
	}
	status, body = e.do(http.MethodGet, "/Items/"+string(e.itemID)+"/PlaybackInfo", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"HasSegments":true`) {
		t.Fatalf("PlaybackInfo disabled provider HasSegments = %d %s", status, body)
	}

	status, body = e.do(http.MethodGet, "/Library/VirtualFolders", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"DisabledMediaSegmentProviders":["chapter segments provider"]`) ||
		!strings.Contains(string(body), `"MediaSegmentProviderOrder":["Chapter Segments Provider"]`) {
		t.Fatalf("saved segment options not echoed = %d %s", status, body)
	}
	// Re-enable, remove chapters, rerun: rows are cleared.
	status, body = e.do(http.MethodPost, "/Library/VirtualFolders/LibraryOptions",
		`{"Id":"`+string(e.libID)+`","LibraryOptions":{}}`)
	if status != http.StatusNoContent {
		t.Fatalf("save LibraryOptions enable = %d %s", status, body)
	}
	e.upsertItem(t, nil)
	e.runTask()
	status, body = e.do(http.MethodGet, "/MediaSegments/"+string(e.itemID), "")
	if status != http.StatusOK {
		t.Fatalf("GET MediaSegments cleared = %d %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.Items) != 0 {
		t.Fatalf("cleared segments = %s", body)
	}
}

func TestLibrariesAvailableOptionsListsSegmentProvider(t *testing.T) {
	e := newSegmentEnv(t)
	status, body := e.do(http.MethodGet, "/Libraries/AvailableOptions?LibraryContentType=movies", "")
	if status != http.StatusOK {
		t.Fatalf("AvailableOptions = %d %s", status, body)
	}
	var got libraryAvailableOptions
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("decode AvailableOptions: %v", err)
	}
	if len(got.MediaSegmentProviders) != 1 || got.MediaSegmentProviders[0].Name != "Chapter Segments Provider" || !got.MediaSegmentProviders[0].DefaultEnabled {
		t.Fatalf("MediaSegmentProviders = %+v", got.MediaSegmentProviders)
	}
}
