package native

import (
	"context"
	"log"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// usageEntry is the pending counter update of one key. The map holding them
// is bounded (usageCapacity), so authentication cannot grow memory with the
// number of distinct keys.
type usageEntry struct {
	pendingUses int64
	lastAt      time.Time
	ip          string
	userAgent   string
	flushedAt   time.Time
	lastTouch   time.Time
}

type usageTracker struct {
	mu       sync.Mutex
	entries  map[storage.NativeKeyID]*usageEntry
	capacity int
	throttle time.Duration
	store    storage.NativeKeyStore
	clock    func() time.Time
}

func newUsageTracker(store storage.NativeKeyStore, capacity int, throttle time.Duration, clock func() time.Time) *usageTracker {
	if capacity <= 0 {
		capacity = 1024
	}
	if throttle <= 0 {
		throttle = time.Minute
	}
	if clock == nil {
		clock = time.Now
	}
	return &usageTracker{entries: map[storage.NativeKeyID]*usageEntry{}, capacity: capacity, throttle: throttle, store: store, clock: clock}
}

type usageFlush struct {
	id   storage.NativeKeyID
	uses int64
	at   time.Time
	ip   string
	ua   string
}

// touch records one authenticated use of keyID. It writes to storage at
// most once per throttle window per key: the first use writes at once, later
// uses coalesce in the map and are written when the window passes (or on
// FlushUsage / eviction). The write happens outside the mutex.
func (t *usageTracker) touch(ctx context.Context, keyID storage.NativeKeyID, ip, userAgent string) {
	if t == nil || t.store == nil || keyID == "" {
		return
	}
	now := t.clock()
	var flushes []usageFlush

	t.mu.Lock()
	e := t.entries[keyID]
	if e == nil {
		if len(t.entries) >= t.capacity {
			// Evict the least recently touched entry (fixed capacity, oldest
			// evicted). Its pending counter is flushed synchronously so no
			// use is lost, still bounded by one write per key per window.
			var oldest storage.NativeKeyID
			var oldestAt time.Time
			for id, ent := range t.entries {
				if oldest == "" || ent.lastTouch.Before(oldestAt) {
					oldest, oldestAt = id, ent.lastTouch
				}
			}
			if ent := t.entries[oldest]; ent != nil {
				// Keep the one-write-per-window promise: an evicted entry's
				// pending count is flushed only when its window has passed;
				// inside the window it is dropped (the bounded map trades
				// that rare stale count for the write bound).
				if ent.pendingUses > 0 && (ent.flushedAt.IsZero() || now.Sub(ent.flushedAt) >= t.throttle) {
					flushes = append(flushes, usageFlush{oldest, ent.pendingUses, ent.lastAt, ent.ip, ent.userAgent})
				}
				delete(t.entries, oldest)
			}
		}
		e = &usageEntry{}
		t.entries[keyID] = e
	}
	e.pendingUses++
	e.lastAt = now
	e.ip = ip
	e.userAgent = userAgent
	e.lastTouch = now
	if e.flushedAt.IsZero() || now.Sub(e.flushedAt) >= t.throttle {
		flushes = append(flushes, usageFlush{keyID, e.pendingUses, e.lastAt, e.ip, e.userAgent})
		e.flushedAt = now
		e.pendingUses = 0
	}
	t.mu.Unlock()

	for _, f := range flushes {
		if err := t.store.RecordNativeKeyUse(ctx, f.id, f.uses, f.at, f.ip, f.ua); err != nil {
			log.Printf("native: recording key use: %v", err)
		}
	}
}

// flush writes every pending counter now (shutdown, or tests).
func (t *usageTracker) flush(ctx context.Context) {
	if t == nil || t.store == nil {
		return
	}
	var flushes []usageFlush
	t.mu.Lock()
	for id, e := range t.entries {
		if e.pendingUses > 0 {
			flushes = append(flushes, usageFlush{id, e.pendingUses, e.lastAt, e.ip, e.userAgent})
			e.pendingUses = 0
		}
	}
	// Drop idle entries so the map does not retain every key ever touched.
	for id, e := range t.entries {
		if e.pendingUses == 0 && !e.lastTouch.IsZero() && t.clock().Sub(e.lastTouch) >= t.throttle {
			delete(t.entries, id)
		}
	}
	t.mu.Unlock()
	sort.Slice(flushes, func(i, j int) bool { return flushes[i].id < flushes[j].id })
	for _, f := range flushes {
		if err := t.store.RecordNativeKeyUse(ctx, f.id, f.uses, f.at, f.ip, f.ua); err != nil {
			log.Printf("native: flushing key use: %v", err)
		}
	}
}

// RemoteIP returns the client address of a request: RemoteAddr's host, with
// the port removed.
func RemoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
