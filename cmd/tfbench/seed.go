package main

import (
	"context"
	"fmt"

	"golang.org/x/crypto/bcrypt"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

// Fixed synthetic benchmark accounts. They are throwaway test credentials for
// a database created fresh in a temporary directory on every run -- not a
// secret and never used outside the harness.
const (
	benchUserA      = "tfbench-a"
	benchUserB      = "tfbench-b"
	benchUserPass   = "TfbenchTest123!"
	benchDeviceA    = "tfbench-device-a"
	benchDeviceB    = "tfbench-device-b"
	benchClientName = "Tfbench"
	benchClientVer  = "1.0.0"
)

func benchLibraryID(key string) storage.LibraryID {
	return storage.LibraryID(guid.Derive("tfbench:library:" + key))
}

func benchItemID(key string) storage.ItemID {
	return storage.ItemID(guid.Derive("tfbench:item:" + key))
}

// benchmarkItemDef maps a deterministic synthetic item to a fixture key.
type benchmarkItemDef struct {
	Key       string
	Fixture   string
	Name      string
	AudioOnly bool
}

func benchmarkItemDefs() []benchmarkItemDef {
	return []benchmarkItemDef{
		{Key: "direct-play", Fixture: "direct", Name: "Tfbench Direct Play Sample"},
		{Key: "remux", Fixture: "remux", Name: "Tfbench Remux Sample"},
		{Key: "direct-stream-audio", Fixture: "direct-stream-audio", Name: "Tfbench Direct Stream Audio Sample"},
		{Key: "transcode-h264", Fixture: "transcode-source", Name: "Tfbench Transcode H264 Sample"},
		{Key: "transcode-hevc", Fixture: "direct", Name: "Tfbench Transcode HEVC Sample"},
		{Key: "audio-transcode", Fixture: "audio", Name: "Tfbench Audio Transcode Sample", AudioOnly: true},
		{Key: "long", Fixture: "long", Name: "Tfbench Scheduler Long Sample"},
	}
}

// seedDatabase creates the fixed synthetic users, libraries and items in a
// fresh SQLite database using the repository's storage package directly
// (following cmd/e2eseed). It writes no personal or real media metadata.
func seedDatabase(ctx context.Context, dbPath string, fixtures fixtureSet, fixturesDir string) error {
	store, err := sqlite.New(dbPath)
	if err != nil {
		return fmt.Errorf("opening benchmark database: %w", err)
	}
	defer func() { _ = store.Close() }()

	hash, err := bcrypt.GenerateFromPassword([]byte(benchUserPass), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hashing benchmark password: %w", err)
	}
	for _, name := range []string{benchUserA, benchUserB} {
		if _, err := store.CreateUser(ctx, storage.User{
			Name:            name,
			PasswordHash:    string(hash),
			IsAdministrator: true,
		}); err != nil {
			return fmt.Errorf("creating benchmark user %q: %w", name, err)
		}
	}

	moviesLib := storage.Library{
		ID:             benchLibraryID("movies"),
		Name:           "Tfbench Movies",
		CollectionType: storage.CollectionTypeMovies,
		Paths:          []string{fixturesDir},
	}
	musicLib := storage.Library{
		ID:             benchLibraryID("music"),
		Name:           "Tfbench Music",
		CollectionType: storage.CollectionTypeMusic,
		Paths:          []string{fixturesDir},
	}
	if err := store.UpsertLibrary(ctx, moviesLib); err != nil {
		return fmt.Errorf("upserting movies library: %w", err)
	}
	if err := store.UpsertLibrary(ctx, musicLib); err != nil {
		return fmt.Errorf("upserting music library: %w", err)
	}

	for _, def := range benchmarkItemDefs() {
		fixture, ok := fixtures[def.Fixture]
		if !ok {
			return fmt.Errorf("benchmark item %q needs fixture %q", def.Key, def.Fixture)
		}
		itemType := storage.ItemTypeMovie
		libraryID := moviesLib.ID
		if def.AudioOnly {
			itemType = storage.ItemTypeAudio
			libraryID = musicLib.ID
		}
		streams := append([]storage.MediaStreamRef(nil), fixture.Streams...)
		item := storage.Item{
			ID:           benchItemID(def.Key),
			Type:         itemType,
			LibraryID:    libraryID,
			Name:         def.Name,
			SortName:     def.Name,
			Path:         fixture.Path,
			Container:    fixture.Spec.Container,
			Size:         fixture.Size,
			MediaStreams: streams,
			RunTimeTicks: int64Ptr(fixture.RunTimeTicks),
		}
		if err := store.UpsertItem(ctx, item); err != nil {
			return fmt.Errorf("upserting benchmark item %q: %w", def.Key, err)
		}
	}
	return nil
}

func int64Ptr(v int64) *int64 { return &v }
