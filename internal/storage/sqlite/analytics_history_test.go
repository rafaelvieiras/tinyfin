package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func TestMigration0076AnalyticsHistoryUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	migs, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migs {
		if m.version >= 76 {
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			t.Fatalf("apply %s: %v", m.name, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO libraries (id, name, collection_type) VALUES ('lib-old', 'Old Library', 'movies')`); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, table := range []string{"playback_history", "transcode_history", "library_snapshot_daily"} {
		var name string
		if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Errorf("table %s missing after upgrade: %v", table, err)
		}
	}
	var version int
	if err := db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version < 76 {
		t.Fatalf("schema version = %d, want at least 76", version)
	}
	var libName string
	if err := db.QueryRowContext(ctx, `SELECT name FROM libraries WHERE id='lib-old'`).Scan(&libName); err != nil || libName != "Old Library" {
		t.Fatalf("existing library after upgrade = %q, %v", libName, err)
	}
}

func TestPlaybackHistoryUpsertPageBucketsAndPrune(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib-a", Name: "Movies"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "item-a", Type: storage.ItemTypeMovie, LibraryID: "lib-a", Name: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertItem(ctx, storage.Item{ID: "item-b", Type: storage.ItemTypeMovie, LibraryID: "lib-a", Name: "B"}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 20, 10, 5, 0, 0, time.UTC)
	ended := t0.Add(30 * time.Minute)
	rows := []storage.PlaybackHistoryRecord{
		{PlaySessionID: "ps-1", DeviceID: "dev-1", UserID: "u-1", ItemID: "item-a", PlayMethod: "DirectPlay",
			PositionTicks: 100, RuntimeTicks: 1000, StartedAt: t0, LastActivityAt: t0.Add(10 * time.Minute), Completed: false},
		{PlaySessionID: "ps-2", DeviceID: "dev-2", UserID: "u-2", ItemID: "item-b", PlayMethod: "Transcode",
			PositionTicks: 1000, RuntimeTicks: 1000, StartedAt: t0.Add(20 * time.Minute), LastActivityAt: ended, EndedAt: &ended, Completed: true},
	}
	for _, row := range rows {
		if err := st.UpsertPlaybackHistory(ctx, row); err != nil {
			t.Fatalf("UpsertPlaybackHistory: %v", err)
		}
	}
	// Re-upserting ps-1 updates in place and keeps the earliest start.
	update := rows[0]
	update.StartedAt = t0.Add(5 * time.Minute)
	update.LastActivityAt = t0.Add(40 * time.Minute)
	update.EndedAt = &ended
	update.Completed = true
	if err := st.UpsertPlaybackHistory(ctx, update); err != nil {
		t.Fatalf("re-upsert playback: %v", err)
	}
	got, err := st.GetPlaybackHistory(ctx, "ps-1")
	if err != nil {
		t.Fatalf("GetPlaybackHistory: %v", err)
	}
	if !got.StartedAt.Equal(t0) || got.EndedAt == nil || !got.Completed || got.PlayMethod != "DirectPlay" {
		t.Fatalf("updated playback row = %+v", got)
	}

	page, err := st.PlaybackHistoryPage(ctx, storage.PlaybackHistoryFilter{
		From: t0.Add(-time.Hour), To: t0.Add(time.Hour), Limit: 10,
	})
	if err != nil {
		t.Fatalf("PlaybackHistoryPage: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.Items[0].PlaySessionID != "ps-2" || page.Items[1].PlaySessionID != "ps-1" {
		t.Fatalf("playback page = %+v", page)
	}
	lib := storage.LibraryID("lib-a")
	page, err = st.PlaybackHistoryPage(ctx, storage.PlaybackHistoryFilter{
		From: t0.Add(-time.Hour), To: t0.Add(time.Hour), LibraryID: &lib, Limit: 1, Offset: 0,
	})
	if err != nil || page.Total != 2 || len(page.Items) != 1 {
		t.Fatalf("library page = %+v err=%v", page, err)
	}
	page, err = st.PlaybackHistoryPage(ctx, storage.PlaybackHistoryFilter{
		From: t0.Add(-time.Hour), To: t0.Add(time.Hour), LibraryID: &lib, Limit: 1, Offset: 1,
	})
	if err != nil || page.Total != 2 || len(page.Items) != 1 || page.Items[0].PlaySessionID != "ps-1" {
		t.Fatalf("offset page = %+v err=%v", page, err)
	}

	buckets, err := st.PlaybackActivityBuckets(ctx, storage.PlaybackHistoryFilter{
		From: t0.Add(-time.Hour), To: t0.Add(time.Hour),
	}, "hour")
	if err != nil {
		t.Fatalf("PlaybackActivityBuckets: %v", err)
	}
	if len(buckets) != 1 || buckets[0].Period != "2026-12-20T10:00Z" || buckets[0].Plays != 2 ||
		buckets[0].ActiveUsers != 2 || buckets[0].Completed != 2 {
		t.Fatalf("buckets = %+v", buckets)
	}

	deleted, err := st.PrunePlaybackHistory(ctx, t0.Add(1*time.Minute))
	if err != nil {
		t.Fatalf("prune playback: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("pruned playback = %d, want 1 (ps-1 kept earliest start t0)", deleted)
	}
}

func TestTranscodeHistoryLifecycleStatsAndPrune(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	rec := func(key, owner, item, worker, state string, wait, run int64, started *time.Time) storage.TranscodeHistoryRecord {
		r := storage.TranscodeHistoryRecord{
			JobKey: key, Owner: owner, DeviceID: storage.DeviceID("dev-" + owner), ItemID: storage.ItemID(item), WorkerID: worker,
			State: state, CostCPU: 1, CostGPU: 1, VideoCodec: "h264", AudioCodec: "aac",
			TranscodeReasons: []string{"AudioCodecNotSupported"}, WaitMS: wait, RunMS: run, EnqueuedAt: t0,
			StartedAt: started,
		}
		if state == "finished" || state == "failed" || state == "stopped" || state == "rejected" {
			f := t0.Add(time.Duration(wait+run) * time.Millisecond)
			r.FinishedAt = &f
		}
		return r
	}
	// One job going queued -> started -> finished must stay one row.
	started := t0.Add(10 * time.Millisecond)
	if err := st.UpsertTranscodeHistory(ctx, rec("j-1", "alice", "item-a", "", "queued", 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTranscodeHistory(ctx, rec("j-1", "alice", "item-a", "local", "started", 10, 0, &started)); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTranscodeHistory(ctx, rec("j-1", "alice", "item-a", "local", "finished", 10, 100, &started)); err != nil {
		t.Fatal(err)
	}
	started2 := t0.Add(20 * time.Millisecond)
	if err := st.UpsertTranscodeHistory(ctx, rec("j-2", "alice", "item-a", "local", "failed", 20, 200, &started2)); err != nil {
		t.Fatal(err)
	}
	started3 := t0.Add(30 * time.Millisecond)
	if err := st.UpsertTranscodeHistory(ctx, rec("j-3", "bob", "item-b", "remote-1", "stopped", 30, 300, &started3)); err != nil {
		t.Fatal(err)
	}
	started4 := t0.Add(40 * time.Millisecond)
	if err := st.UpsertTranscodeHistory(ctx, rec("j-4", "bob", "item-b", "local", "finished", 40, 400, &started4)); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTranscodeHistory(ctx, rec("j-5", "carol", "item-a", "", "rejected", 50, 0, nil)); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetTranscodeHistory(ctx, "j-1")
	if err != nil || got.State != "finished" || got.RunMS != 100 || len(got.TranscodeReasons) != 1 || got.TranscodeReasons[0] != "AudioCodecNotSupported" {
		t.Fatalf("j-1 = %+v err=%v", got, err)
	}
	page, err := st.TranscodeHistoryPage(ctx, storage.TranscodeHistoryFilter{Limit: 2})
	if err != nil {
		t.Fatalf("TranscodeHistoryPage: %v", err)
	}
	if page.Total != 5 || len(page.Items) != 2 {
		t.Fatalf("history page = %+v", page)
	}
	page, err = st.TranscodeHistoryPage(ctx, storage.TranscodeHistoryFilter{State: "finished", Owner: "bob", Limit: 10})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].JobKey != "j-4" {
		t.Fatalf("filtered history page = %+v err=%v", page, err)
	}

	stats, err := st.TranscodeStats(ctx, t0.Add(-time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("TranscodeStats: %v", err)
	}
	if stats.Total != 5 || stats.States.Finished != 2 || stats.States.Failed != 1 || stats.States.Stopped != 1 || stats.States.Rejected != 1 {
		t.Fatalf("stats states = %+v total=%d", stats.States, stats.Total)
	}
	if stats.Workers != 2 {
		t.Fatalf("stats workers = %d, want 2", stats.Workers)
	}
	if stats.WaitSamples != 5 || stats.WaitP50MS == nil || *stats.WaitP50MS != 30 || stats.WaitP95MS == nil || *stats.WaitP95MS != 50 {
		t.Fatalf("wait stats = %+v", stats)
	}
	if stats.RunSamples != 4 || stats.RunP50MS == nil || *stats.RunP50MS != 200 || stats.RunP95MS == nil || *stats.RunP95MS != 400 {
		t.Fatalf("run stats = %+v", stats)
	}
	if len(stats.TopOwners) != 3 || stats.TopOwners[0].Owner != "alice" || stats.TopOwners[0].Jobs != 2 ||
		stats.TopOwners[1].Owner != "bob" || stats.TopOwners[1].Jobs != 2 {
		t.Fatalf("top owners = %+v", stats.TopOwners)
	}
	if len(stats.TopItems) != 2 || stats.TopItems[0].ItemID != "item-a" || stats.TopItems[0].Jobs != 3 {
		t.Fatalf("top items = %+v", stats.TopItems)
	}

	empty, err := st.TranscodeStats(ctx, t0.Add(48*time.Hour), t0.Add(49*time.Hour))
	if err != nil {
		t.Fatalf("empty TranscodeStats: %v", err)
	}
	if empty.Total != 0 || empty.WaitSamples != 0 || empty.WaitP50MS != nil || empty.WaitP95MS != nil ||
		empty.RunP50MS != nil || empty.RunP95MS != nil || len(empty.TopOwners) != 0 || len(empty.TopItems) != 0 {
		t.Fatalf("empty stats = %+v", empty)
	}

	deleted, err := st.PruneTranscodeHistory(ctx, t0.Add(time.Nanosecond))
	if err != nil || deleted != 5 {
		t.Fatalf("prune transcode = %d, %v", deleted, err)
	}
}

func TestLibrarySnapshotUpsertReadDelete(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib-a", Name: "Movies"}); err != nil {
		t.Fatal(err)
	}
	day := "2026-12-20"
	for _, snap := range []storage.LibrarySnapshotDaily{
		{SnapshotDate: day, LibraryID: "lib-a", Items: 3, TotalBytes: 100, WatchedItems: 1},
		{SnapshotDate: day, LibraryID: "lib-a", Items: 4, TotalBytes: 200, WatchedItems: 2},
		{SnapshotDate: "2026-12-21", LibraryID: "lib-a", Items: 5, TotalBytes: 300, WatchedItems: 3},
	} {
		if err := st.UpsertLibrarySnapshot(ctx, snap); err != nil {
			t.Fatalf("UpsertLibrarySnapshot: %v", err)
		}
	}
	if err := st.UpsertLibrary(ctx, storage.Library{ID: "lib-a", Name: "Renamed Movies"}); err != nil {
		t.Fatal(err)
	}
	rows, err := st.AnalyticsLibrarySnapshots(ctx, "2026-12-20", "2026-12-21")
	if err != nil {
		t.Fatalf("AnalyticsLibrarySnapshots: %v", err)
	}
	if len(rows) != 2 || rows[0].Items != 4 || rows[0].TotalBytes != 200 || rows[0].Name != "Renamed Movies" || rows[1].SnapshotDate != "2026-12-21" {
		t.Fatalf("snapshots = %+v", rows)
	}
	deleted, err := st.PruneLibrarySnapshots(ctx, "2026-12-21")
	if err != nil || deleted != 1 {
		t.Fatalf("prune snapshots = %d, %v", deleted, err)
	}
	rows, _ = st.AnalyticsLibrarySnapshots(ctx, "2026-12-20", "2026-12-21")
	if len(rows) != 1 || rows[0].SnapshotDate != "2026-12-21" {
		t.Fatalf("snapshots after prune = %+v", rows)
	}
}
