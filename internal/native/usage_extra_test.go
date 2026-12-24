package native

import (
	"context"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
)

func TestUsageTrackerBoundedAndConcurrent(t *testing.T) {
	st, err := sqlite.New(filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatalf("sqlite.New: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	mk := func(i int) storage.NativeKeyID {
		id := storage.NativeKeyID("k_" + string(rune('a'+i)) + "0000000000000000000000")
		if _, err := st.CreateNativeKey(ctx, storage.NativeKey{
			ID: id, OwnerUserID: "u", Name: "k" + string(rune('a'+i)), TokenHash: "h" + string(rune('a'+i)),
			TokenPrefix: "tfk_x", CreatedAt: now, ExpiresAt: now.Add(time.Hour), CreatedBy: "u",
		}); err != nil {
			t.Fatalf("CreateNativeKey %d: %v", i, err)
		}
		return id
	}
	k1, k2, k3 := mk(0), mk(1), mk(2)
	tracker := newUsageTracker(st, 2, time.Minute, func() time.Time { return now })
	tracker.touch(ctx, k1, "192.0.2.1", "a") // flushed immediately
	now = now.Add(10 * time.Second)
	tracker.touch(ctx, k1, "192.0.2.1", "a") // pending
	now = now.Add(60 * time.Second)          // past the throttle window
	tracker.touch(ctx, k2, "192.0.2.2", "b") // flushed, fills capacity
	tracker.touch(ctx, k3, "192.0.2.3", "c") // evicts k1 (window passed: pending flushed), adds k3
	if len(tracker.entries) > 2 {
		t.Fatalf("bounded map has %d entries, want <= 2", len(tracker.entries))
	}
	stored, _ := st.GetNativeKey(ctx, k1)
	if stored.UseCount != 2 {
		t.Fatalf("evicted key use_count = %d, want 2", stored.UseCount)
	}

	// Concurrent touches do not race and the final flush leaves the counts
	// on disk.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tracker.touch(ctx, k2, "192.0.2.9", "concurrent")
		}(i)
	}
	wg.Wait()
	tracker.flush(ctx)
	stored, _ = st.GetNativeKey(ctx, k2)
	if stored.UseCount < 16 {
		t.Fatalf("k2 use_count after concurrent touches = %d, want >= 16", stored.UseCount)
	}
}

func TestPruneNowDropsOldUsageAndRevokedKeys(t *testing.T) {
	e := newNativeEnv(t)
	adminSess := sessionHeader(e.adminT)
	key, _, status, raw := e.createKey(adminSess, "pruned", []string{scopes.CatalogRead}, "")
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, raw)
	}
	// Revoke, then move the clock past the 90-day revoked retention.
	if st, _, b := e.do(http.MethodDelete, "/v1/keys/"+key.ID, adminSess, nil); st != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", st, b)
	}
	_ = e.srv.PruneNow(context.Background())
	if _, err := e.st.GetNativeKey(context.Background(), storage.NativeKeyID(key.ID)); err != nil {
		t.Fatalf("recent revoked key was pruned too early: %v", err)
	}
	e.clock.advance(100 * 24 * time.Hour)
	if err := e.srv.PruneNow(context.Background()); err != nil {
		t.Fatalf("PruneNow: %v", err)
	}
	if _, err := e.st.GetNativeKey(context.Background(), storage.NativeKeyID(key.ID)); err == nil {
		t.Fatal("revoked key older than 90 days survived PruneNow")
	}
}
