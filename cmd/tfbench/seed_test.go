package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func testFixtureSet(t *testing.T) (fixtureSet, string) {
	t.Helper()
	dir := t.TempDir()
	makeFile := func(name string, size int) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ticks := int64(8 * time.Second / (100 * time.Nanosecond))
	bitrate := int64(128000)
	videoBitrate := int64(500000)
	ch := 2
	w, h := 320, 240
	videoStream := func(codec string) storage.MediaStreamRef {
		return storage.MediaStreamRef{Index: 0, Type: storage.StreamTypeVideo, Codec: codec, IsDefault: true, Width: &w, Height: &h, BitRate: &videoBitrate}
	}
	audioStream := func(index int, codec string, def bool) storage.MediaStreamRef {
		return storage.MediaStreamRef{Index: index, Type: storage.StreamTypeAudio, Codec: codec, IsDefault: def, Channels: &ch, BitRate: &bitrate}
	}
	fs := fixtureSet{
		"direct": {Spec: fixtureSpec{Key: "direct", Container: "mp4"}, Path: makeFile("direct.mp4", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{videoStream("h264"), audioStream(1, "aac", true)}},
		"remux": {Spec: fixtureSpec{Key: "remux", Container: "mkv"}, Path: makeFile("remux.mkv", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{videoStream("h264"), audioStream(1, "aac", true)}},
		"direct-stream-audio": {Spec: fixtureSpec{Key: "direct-stream-audio", Container: "mp4"}, Path: makeFile("dsa.mp4", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{videoStream("h264"), audioStream(1, "ac3", true)}},
		"transcode-source": {Spec: fixtureSpec{Key: "transcode-source", Container: "mp4"}, Path: makeFile("transcode.mp4", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{videoStream("hevc"), audioStream(1, "aac", true)}},
		"audio": {Spec: fixtureSpec{Key: "audio", Container: "flac"}, Path: makeFile("audio.flac", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{audioStream(0, "flac", true)}},
		"long": {Spec: fixtureSpec{Key: "long", Container: "mp4"}, Path: makeFile("long.mp4", 100), Size: 100, RunTimeTicks: ticks,
			Streams: []storage.MediaStreamRef{videoStream("hevc"), audioStream(1, "aac", true), audioStream(2, "aac", false)}},
	}
	return fs, dir
}

func TestSeedDatabase(t *testing.T) {
	fs, dir := testFixtureSet(t)
	dbPath := filepath.Join(t.TempDir(), "tinyfin.db")
	if err := seedDatabase(context.Background(), dbPath, fs, dir); err != nil {
		t.Fatalf("seedDatabase: %v", err)
	}
	store, err := sqlite.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()

	for _, name := range []string{benchUserA, benchUserB} {
		u, err := store.GetUserByName(ctx, name)
		if err != nil {
			t.Errorf("user %s: %v", name, err)
			continue
		}
		if u.PasswordHash == "" || !u.IsAdministrator {
			t.Errorf("user %s = %+v", name, u)
		}
	}
	libs, err := store.QueryLibraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(libs) != 2 {
		t.Fatalf("libraries = %d, want 2", len(libs))
	}
	for _, def := range benchmarkItemDefs() {
		id := benchItemID(def.Key)
		if _, ok := guid.Normalize(string(id)); !ok {
			t.Errorf("item %s id %q is not a GUID", def.Key, id)
		}
		item, err := store.GetItem(ctx, id)
		if err != nil {
			t.Errorf("item %s: %v", def.Key, err)
			continue
		}
		if item.Name == "" || item.Path == "" || item.Size != 100 || len(item.MediaStreams) == 0 || item.RunTimeTicks == nil {
			t.Errorf("item %s = %+v", def.Key, item)
		}
		wantType := storage.ItemTypeMovie
		if def.AudioOnly {
			wantType = storage.ItemTypeAudio
		}
		if item.Type != wantType {
			t.Errorf("item %s type = %q, want %q", def.Key, item.Type, wantType)
		}
		if item.ID != id {
			t.Errorf("item %s id = %q, want %q", def.Key, item.ID, id)
		}
	}
	firstID := benchItemID("direct-play")
	secondID := benchItemID("direct-play")
	if firstID != secondID {
		t.Error("benchItemID is not deterministic")
	}
	if benchItemID("direct-play") == benchItemID("remux") {
		t.Error("two keys share an item id")
	}
}

func TestSeedDatabaseMissingFixture(t *testing.T) {
	fs, dir := testFixtureSet(t)
	delete(fs, "long")
	if err := seedDatabase(context.Background(), filepath.Join(t.TempDir(), "tinyfin.db"), fs, dir); err == nil {
		t.Fatal("seedDatabase succeeded with a missing fixture")
	}
}
