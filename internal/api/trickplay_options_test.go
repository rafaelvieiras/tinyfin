package api

import (
	"context"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/trickplay"
)

// TestTrickplayOptionsFollowTheDocument is the API half of issue #80: what the
// Trickplay page saves is what the extractor reads, member by member, and a
// document that never named a member leaves the shipped default in place
// (trickplay.options.R1).
func TestTrickplayOptionsFollowTheDocument(t *testing.T) {
	ts, st := newTestServer(t)
	user := createTestAdminUser(t, st, "tpadmin", "tppass")
	tok := loginToken(t, ts.URL, user.Name, "tppass")

	saved := `{"TrickplayOptions":{"WidthResolutions":[160,640],"Interval":5000,` +
		`"TileWidth":5,"TileHeight":4,"Qscale":8,"JpegQuality":65,"ProcessThreads":2,` +
		`"ScanBehavior":"Blocking","ProcessPriority":"High","EnableKeyFrameOnlyExtraction":true,` +
		`"EnableHwAcceleration":true,"EnableHwEncoding":true}}`
	code, body := doJSON(t, ts.URL, "POST", "/System/Configuration", tok, saved)
	expectStatus(t, "POST /System/Configuration", code, 204, body)

	got := (&Server{store: st}).trickplayOptions(context.Background())
	want := trickplay.Options{
		Widths: []int{160, 640}, IntervalMS: 5000, TileWidth: 5, TileHeight: 4, Qscale: 8,
		JpegQuality: 65, Threads: 2, ScanBehavior: trickplay.ScanBlocking,
		Priority: trickplay.PriorityHigh, KeyFrameOnly: true, HwAcceleration: true, HwEncoding: true,
	}
	if len(got.Widths) != len(want.Widths) || got.Widths[0] != want.Widths[0] || got.Widths[1] != want.Widths[1] ||
		got.IntervalMS != want.IntervalMS || got.TileWidth != want.TileWidth || got.TileHeight != want.TileHeight ||
		got.Qscale != want.Qscale || got.JpegQuality != want.JpegQuality || got.Threads != want.Threads ||
		got.ScanBehavior != want.ScanBehavior || got.Priority != want.Priority ||
		got.KeyFrameOnly != want.KeyFrameOnly || got.HwAcceleration != want.HwAcceleration || got.HwEncoding != want.HwEncoding {
		t.Fatalf("options = %+v, want %+v", got, want)
	}

	// A fresh document names nothing: the shipped defaults, so the sheets of a
	// deployment that never opened the page do not change.
	code, body = doJSON(t, ts.URL, "POST", "/System/Configuration", tok, `{"ServerName":"x"}`)
	expectStatus(t, "POST /System/Configuration", code, 204, body)
	if got := (&Server{store: st}).trickplayOptions(context.Background()); got.IntervalMS != 10000 ||
		got.TileWidth != 10 || got.TileHeight != 10 || got.Qscale != 4 || got.Threads != 1 ||
		got.ScanBehavior != trickplay.ScanNonBlocking {
		t.Fatalf("options after an empty document = %+v, want the shipped defaults", got)
	}
}
