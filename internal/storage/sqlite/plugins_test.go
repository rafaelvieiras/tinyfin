package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func TestInstalledPluginCRUD(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	row := storage.InstalledPlugin{
		ID: "example-metadata", Name: "Example metadata", Version: "1.0.0",
		Developer: "Example", Description: "Example description", Category: "MoviesAndShows",
		ImageURL: "https://example.invalid/icon.png", Repository: "Example repo",
		RepositoryURL: "https://example.invalid/manifest.json", Changelog: "First release.",
		ExecutablePath: "/data/plugins/example-metadata/1.0.0/example-metadata",
		Checksum:       "sha256:abc", Enabled: true, InstalledAt: now, UpdatedAt: now,
	}
	if err := st.UpsertInstalledPlugin(ctx, row); err != nil {
		t.Fatalf("UpsertInstalledPlugin: %v", err)
	}
	got, ok, err := st.GetInstalledPlugin(ctx, row.ID)
	if err != nil || !ok {
		t.Fatalf("GetInstalledPlugin = %+v, %v, %v", got, ok, err)
	}
	if got.Name != row.Name || got.Version != row.Version || got.Repository != row.Repository ||
		got.ExecutablePath != row.ExecutablePath || !got.Enabled || !got.InstalledAt.Equal(now) {
		t.Fatalf("got = %+v", got)
	}

	list, err := st.ListInstalledPlugins(ctx)
	if err != nil || len(list) != 1 || list[0].ID != row.ID {
		t.Fatalf("ListInstalledPlugins = %+v, %v", list, err)
	}

	row.Version = "1.1.0"
	row.Enabled = false
	row.Changelog = "Updated."
	row.UpdatedAt = now.Add(time.Hour)
	if err := st.UpsertInstalledPlugin(ctx, row); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	got, ok, err = st.GetInstalledPlugin(ctx, row.ID)
	if err != nil || !ok || got.Version != "1.1.0" || got.Enabled || got.Changelog != "Updated." {
		t.Fatalf("updated = %+v, %v, %v", got, ok, err)
	}

	if err := st.DeleteInstalledPlugin(ctx, row.ID); err != nil {
		t.Fatalf("DeleteInstalledPlugin: %v", err)
	}
	_, ok, err = st.GetInstalledPlugin(ctx, row.ID)
	if err != nil || ok {
		t.Fatalf("after delete ok=%v err=%v", ok, err)
	}
	if err := st.DeleteInstalledPlugin(ctx, "missing"); !errors.Is(err, storage.ErrPluginNotFound) {
		t.Fatalf("missing delete err = %v", err)
	}
}
