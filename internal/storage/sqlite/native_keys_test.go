package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func TestNativeKeyCRUDAndNameRules(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	key := storage.NativeKey{
		ID: "k_aaaaaaaaaaaaaaaaaaaaaaaa", OwnerUserID: "user-1", Name: "arr-stack",
		Scopes: []string{"catalog:read"}, TokenHash: "hash-1", TokenPrefix: "tfk_12345678",
		CreatedAt: now, ExpiresAt: now.Add(90 * 24 * time.Hour), CreatedBy: "user-1",
	}
	created, err := st.CreateNativeKey(ctx, key)
	if err != nil {
		t.Fatalf("CreateNativeKey: %v", err)
	}
	if created.ID != key.ID || len(created.Scopes) != 1 || created.Scopes[0] != "catalog:read" {
		t.Fatalf("created = %+v", created)
	}

	// Duplicate active name within one owner is refused.
	dup := key
	dup.ID = "k_bbbbbbbbbbbbbbbbbbbbbbbb"
	dup.TokenHash = "hash-2"
	if _, err := st.CreateNativeKey(ctx, dup); !errors.Is(err, storage.ErrNativeKeyNameTaken) {
		t.Fatalf("duplicate name err = %v, want ErrNativeKeyNameTaken", err)
	}
	// Same name for another owner is fine.
	other := dup
	other.OwnerUserID = "user-2"
	other.CreatedBy = "user-2"
	if _, err := st.CreateNativeKey(ctx, other); err != nil {
		t.Fatalf("other owner same name: %v", err)
	}

	if got, err := st.LookupNativeKeyByHash(ctx, "hash-1"); err != nil || got.ID != key.ID {
		t.Fatalf("LookupNativeKeyByHash = %+v, %v", got, err)
	}
	if _, err := st.LookupNativeKeyByHash(ctx, "missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing hash err = %v, want ErrNotFound", err)
	}

	// Update settings without touching counters.
	if err := st.RecordNativeKeyUse(ctx, key.ID, 3, now.Add(time.Minute), "192.0.2.1", "agent/1"); err != nil {
		t.Fatalf("RecordNativeKeyUse: %v", err)
	}
	got, _ := st.GetNativeKey(ctx, key.ID)
	got.Name = "renamed"
	got.Scopes = []string{"catalog:read", "state:write"}
	got.ExpiresAt = now.Add(30 * 24 * time.Hour)
	if err := st.UpdateNativeKey(ctx, got); err != nil {
		t.Fatalf("UpdateNativeKey: %v", err)
	}
	after, _ := st.GetNativeKey(ctx, key.ID)
	if after.Name != "renamed" || len(after.Scopes) != 2 || after.UseCount != 3 || after.LastIP != "192.0.2.1" {
		t.Fatalf("after update = %+v", after)
	}

	// Renaming onto another active key of the same owner is a conflict.
	other2 := storage.NativeKey{
		ID: "k_cccccccccccccccccccccccc", OwnerUserID: "user-1", Name: "second",
		TokenHash: "hash-3", TokenPrefix: "tfk_cccccccc",
		CreatedAt: now.Add(2 * time.Second), ExpiresAt: now.Add(90 * 24 * time.Hour), CreatedBy: "user-1",
	}
	if _, err := st.CreateNativeKey(ctx, other2); err != nil {
		t.Fatalf("second key: %v", err)
	}
	after.Name = "second"
	if err := st.UpdateNativeKey(ctx, after); !errors.Is(err, storage.ErrNativeKeyNameTaken) {
		t.Fatalf("rename conflict err = %v, want ErrNativeKeyNameTaken", err)
	}

	// Revoking frees the name for a replacement row.
	revokedAt := now.Add(3 * time.Second)
	after.Name = "renamed"
	after.RevokedAt = &revokedAt
	if err := st.UpdateNativeKey(ctx, after); err != nil {
		t.Fatalf("revoking: %v", err)
	}
	replacement := key
	replacement.ID = "k_dddddddddddddddddddddddd"
	replacement.TokenHash = "hash-4"
	replacement.CreatedAt = now.Add(4 * time.Second)
	if _, err := st.CreateNativeKey(ctx, replacement); err != nil {
		t.Fatalf("reusing a revoked name: %v", err)
	}
}

func TestQueryNativeKeysPagingAndVisibility(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		owner := storage.UserID("user-1")
		if i >= 3 {
			owner = "user-2"
		}
		k := storage.NativeKey{
			ID: storage.NativeKeyID(fmt.Sprintf("k_%024d", i)), OwnerUserID: owner, Name: fmt.Sprintf("key-%d", i),
			TokenHash: fmt.Sprintf("hash-%d", i), TokenPrefix: "tfk_prefix",
			CreatedAt: base.Add(time.Duration(i) * time.Second), ExpiresAt: base.Add(90 * 24 * time.Hour), CreatedBy: owner,
		}
		if _, err := st.CreateNativeKey(ctx, k); err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}

	// Newest first, keyset cursor pages without overlap.
	page1, err := st.QueryNativeKeys(ctx, storage.NativeKeyQuery{Limit: 2})
	if err != nil {
		t.Fatalf("QueryNativeKeys page1: %v", err)
	}
	if len(page1.Keys) != 2 || page1.Keys[0].Name != "key-4" || page1.Keys[1].Name != "key-3" {
		t.Fatalf("page1 = %+v", page1.Keys)
	}
	if page1.NextCursor == "" {
		t.Fatal("page1 NextCursor is empty")
	}
	last := page1.Keys[len(page1.Keys)-1]
	page2, err := st.QueryNativeKeys(ctx, storage.NativeKeyQuery{Limit: 2, BeforeCreatedAt: &last.CreatedAt, BeforeID: last.ID})
	if err != nil {
		t.Fatalf("QueryNativeKeys page2: %v", err)
	}
	if len(page2.Keys) != 2 || page2.Keys[0].Name != "key-2" || page2.Keys[1].Name != "key-1" {
		t.Fatalf("page2 = %+v", page2.Keys)
	}

	visible, err := st.QueryNativeKeys(ctx, storage.NativeKeyQuery{Limit: 10, VisibleTo: "user-2"})
	if err != nil {
		t.Fatalf("visible query: %v", err)
	}
	if len(visible.Keys) != 2 {
		t.Fatalf("visible keys = %d, want 2", len(visible.Keys))
	}
	for _, k := range visible.Keys {
		if k.OwnerUserID != "user-2" {
			t.Fatalf("visible key with other owner: %+v", k)
		}
	}
}

func TestNativeKeyUsageAndPrune(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	key := storage.NativeKey{
		ID: "k_aaaaaaaaaaaaaaaaaaaaaaaa", OwnerUserID: "user-1", Name: "key",
		TokenHash: "hash", TokenPrefix: "tfk_prefix",
		CreatedAt: now, ExpiresAt: now.Add(90 * 24 * time.Hour), CreatedBy: "user-1",
	}
	if _, err := st.CreateNativeKey(ctx, key); err != nil {
		t.Fatalf("create: %v", err)
	}

	old := now.Add(-40 * 24 * time.Hour)
	for i := 0; i < 3; i++ {
		if err := st.AppendNativeKeyUsage(ctx, storage.NativeKeyUsage{
			KeyID: key.ID, At: old.Add(time.Duration(i) * time.Minute), Method: "POST", Path: "/v1/keys", Status: 201,
		}); err != nil {
			t.Fatalf("append old usage: %v", err)
		}
	}
	for i := 0; i < 4; i++ {
		if err := st.AppendNativeKeyUsage(ctx, storage.NativeKeyUsage{
			KeyID: key.ID, At: now.Add(time.Duration(i) * time.Minute), Method: "PATCH", Path: "/v1/keys/x", Status: 200,
		}); err != nil {
			t.Fatalf("append recent usage: %v", err)
		}
	}
	recent, err := st.QueryNativeKeyUsage(ctx, key.ID, 10)
	if err != nil {
		t.Fatalf("QueryNativeKeyUsage: %v", err)
	}
	if len(recent) != 7 || !recent[0].At.After(recent[len(recent)-1].At) {
		t.Fatalf("recent usage = %+v", recent)
	}

	// Keeping 2 newest rows per key plus dropping anything older than 30
	// days leaves the newest 2.
	usageDeleted, keysDeleted, err := st.PruneNativeKeys(ctx, now.Add(-30*24*time.Hour), 2, now.Add(-90*24*time.Hour))
	if err != nil {
		t.Fatalf("PruneNativeKeys: %v", err)
	}
	if usageDeleted != 5 || keysDeleted != 0 {
		t.Fatalf("prune = %d usage, %d keys; want 5, 0", usageDeleted, keysDeleted)
	}
	left, _ := st.QueryNativeKeyUsage(ctx, key.ID, 10)
	if len(left) != 2 {
		t.Fatalf("left usage = %d, want 2", len(left))
	}

	// A key revoked before the retention cutoff is deleted with its usage.
	revokedAt := now.Add(-100 * 24 * time.Hour)
	k, _ := st.GetNativeKey(ctx, key.ID)
	k.RevokedAt = &revokedAt
	if err := st.UpdateNativeKey(ctx, k); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	usageDeleted, keysDeleted, err = st.PruneNativeKeys(ctx, now, 500, now.Add(-90*24*time.Hour))
	if err != nil {
		t.Fatalf("PruneNativeKeys revoked: %v", err)
	}
	if keysDeleted != 1 {
		t.Fatalf("prune revoked keys = %d, want 1", keysDeleted)
	}
	if usageDeleted != 0 {
		t.Fatalf("prune revoked explicit usage deletions = %d, want 0 (cascade)", usageDeleted)
	}
	if _, err := st.GetNativeKey(ctx, key.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("revoked key after prune err = %v, want ErrNotFound", err)
	}
	if rows, err := st.QueryNativeKeyUsage(ctx, key.ID, 10); err != nil || len(rows) != 0 {
		t.Fatalf("usage after key prune = %v, %v; want empty", rows, err)
	}
}

// TestNativeKeysMigrationFreshAndUpgrade covers a fresh database and an
// upgrade from the schema before migration 0073.
func TestNativeKeysMigrationFreshAndUpgrade(t *testing.T) {
	ctx := context.Background()
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	fresh, err := New(freshPath)
	if err != nil {
		t.Fatalf("New fresh: %v", err)
	}
	var n int
	if err := fresh.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('native_keys','native_key_usage','installed_plugins')`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("fresh plugin tables = %d, %v", n, err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatalf("close fresh: %v", err)
	}

	upgradePath := filepath.Join(t.TempDir(), "upgrade.db")
	st, err := New(upgradePath)
	if err != nil {
		t.Fatalf("New for upgrade: %v", err)
	}
	// Roll the schema back to the state just before 0073, then reopen.
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS library_snapshot_daily`,
		`DROP TABLE IF EXISTS transcode_history`,
		`DROP TABLE IF EXISTS playback_history`,
		`DROP TABLE IF EXISTS media_segments`,
		`DROP TABLE installed_plugins`,
		`DROP TABLE native_key_usage`,
		`DROP TABLE native_keys`,
		`DELETE FROM schema_migrations WHERE version >= 73`,
	} {
		if _, err := st.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close upgrade: %v", err)
	}
	upgraded, err := New(upgradePath)
	if err != nil {
		t.Fatalf("reopen upgrade: %v", err)
	}
	defer upgraded.Close()
	if err := upgraded.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version IN (73, 74)`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("migration 73/74 rows = %d, %v", n, err)
	}
	key := storage.NativeKey{
		ID: "k_aaaaaaaaaaaaaaaaaaaaaaaa", OwnerUserID: "user-1", Name: "key", TokenHash: "hash",
		TokenPrefix: "tfk_prefix", CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour), CreatedBy: "user-1",
	}
	if _, err := upgraded.CreateNativeKey(ctx, key); err != nil {
		t.Fatalf("CreateNativeKey after upgrade: %v", err)
	}
}
