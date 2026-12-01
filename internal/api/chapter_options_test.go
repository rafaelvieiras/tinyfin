package api

import (
	"context"
	"testing"
)

// TestChapterOptionsFollowTheDocument is the API half of issue #81: what the
// page saves is what the extractor and the scanner read, member by member, and
// a document that never named a member leaves the shipped default in place
// (chapters.images.options.R1).
func TestChapterOptionsFollowTheDocument(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "chaadmin", "chapass")
	tok := loginToken(t, ts.URL, user.Name, "chapass")

	saved := `{"ChapterImageResolution":"P480","DummyChapterDuration":5,"ImageExtractionTimeoutMs":2500}`
	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok, saved)
	expectStatus(t, "POST /System/Configuration", code, 204, body)

	got := (&Server{store: st}).chapterOptions(context.Background())
	if got.Resolution != "P480" || got.DummyChapterDuration != 5 || got.TimeoutMs != 2500 {
		t.Fatalf("options = %+v, want the saved members", got)
	}
	if w, h, ok := got.Size(); !ok || w != 854 || h != 480 {
		t.Fatalf("size = %dx%d ok=%v, want 854x480", w, h, ok)
	}

	// A fresh document names nothing: the shipped defaults, so the stills of a
	// deployment that never opened the page do not change.
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok, `{"ServerName":"x"}`)
	expectStatus(t, "POST /System/Configuration", code, 204, body)
	got = (&Server{store: st}).chapterOptions(context.Background())
	if got.Resolution != "MatchSource" || got.DummyChapterDuration != 0 || got.TimeoutMs != 0 {
		t.Fatalf("options after an empty document = %+v, want the shipped defaults", got)
	}
	if _, _, ok := got.Size(); ok {
		t.Fatal("MatchSource must not pin a size")
	}
}
