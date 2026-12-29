package bandwidth

import (
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func bandCount(s Snapshot, key string) int {
	for _, b := range s.Bands {
		if b.Key == key {
			return b.Sessions
		}
	}
	return -1
}

func TestTrackerSlidingWindowBandsPeakAndCleanup(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	tr := NewTracker(Config{WindowSeconds: 2, MaxSessions: 8, IdleTTL: 5 * time.Second, Now: clock.now})

	empty := tr.Snapshot()
	if empty.ActiveSessions != 0 || empty.CombinedBitrateBPS != 0 || empty.PeakCombinedBitrateBPS != 0 ||
		len(empty.Sessions) != 0 || len(empty.Bands) != 5 || empty.WindowSeconds != 2 || empty.IdleTTLSeconds != 5 {
		t.Fatalf("empty snapshot = %+v", empty)
	}
	if !empty.GeneratedAt.Equal(base) {
		t.Fatalf("generated_at = %v, want %v", empty.GeneratedAt, base)
	}

	ps1 := Meta{PlaySessionID: "ps-1", DeviceID: "dev-1", ItemID: "item-1", Owner: "user-1", Kind: KindHLS}
	tr.Add(ps1, 400_000)
	snap := tr.Snapshot()
	if snap.ActiveSessions != 1 || len(snap.Sessions) != 1 || snap.Sessions[0].BitrateBPS != 1_600_000 ||
		snap.Sessions[0].Bytes != 400_000 || snap.Sessions[0].PeakBitrateBPS != 1_600_000 ||
		snap.CombinedBitrateBPS != 1_600_000 || snap.PeakCombinedBitrateBPS != 1_600_000 {
		t.Fatalf("one sample snapshot = %+v", snap)
	}
	if got := bandCount(snap, "under_2_mbps"); got != 1 {
		t.Fatalf("under_2_mbps = %d, want 1 (%+v)", got, snap.Bands)
	}

	clock.advance(time.Second)
	tr.Add(ps1, 500_000)
	snap = tr.Snapshot()
	if snap.Sessions[0].BitrateBPS != 3_600_000 || snap.Sessions[0].Bytes != 900_000 ||
		snap.CombinedBitrateBPS != 3_600_000 || snap.PeakCombinedBitrateBPS != 3_600_000 {
		t.Fatalf("two-second snapshot = %+v", snap)
	}
	if got := bandCount(snap, "2_to_5_mbps"); got != 1 {
		t.Fatalf("2_to_5_mbps = %d, want 1", got)
	}

	ps2 := Meta{PlaySessionID: "ps-2", DeviceID: "dev-2", ItemID: "item-2", Owner: "user-2", Kind: KindProgressive}
	tr.Add(ps2, 2_500_000)
	snap = tr.Snapshot()
	if snap.ActiveSessions != 2 || len(snap.Sessions) != 2 || snap.Sessions[0].PlaySessionID != "ps-2" ||
		snap.Sessions[0].BitrateBPS != 10_000_000 || snap.Sessions[1].BitrateBPS != 3_600_000 ||
		snap.CombinedBitrateBPS != 13_600_000 || snap.PeakCombinedBitrateBPS != 13_600_000 {
		t.Fatalf("combined snapshot = %+v", snap)
	}
	if got := bandCount(snap, "10_to_20_mbps"); got != 1 {
		t.Fatalf("10_to_20_mbps = %d, want 1", got)
	}

	// Two seconds later the window is empty: bitrates fall to zero but the
	// sessions remain until the idle TTL and the peak stays since start.
	clock.advance(2 * time.Second)
	snap = tr.Snapshot()
	if snap.ActiveSessions != 2 || snap.CombinedBitrateBPS != 0 || snap.PeakCombinedBitrateBPS != 13_600_000 ||
		snap.Sessions[0].BitrateBPS != 0 || snap.Sessions[1].BitrateBPS != 0 {
		t.Fatalf("idle window snapshot = %+v", snap)
	}
	if got := bandCount(snap, "under_2_mbps"); got != 2 {
		t.Fatalf("zero-bitrate bands = %+v", snap.Bands)
	}

	// At five seconds since the last byte the session is still retained; one
	// more second cleans both idle entries while keeping the process peak.
	clock.advance(3 * time.Second)
	if snap = tr.Snapshot(); snap.ActiveSessions != 2 {
		t.Fatalf("at idle ttl boundary = %+v", snap)
	}
	clock.advance(time.Second)
	snap = tr.Snapshot()
	if snap.ActiveSessions != 0 || len(snap.Sessions) != 0 || snap.CombinedBitrateBPS != 0 ||
		snap.PeakCombinedBitrateBPS != 13_600_000 {
		t.Fatalf("after idle cleanup = %+v", snap)
	}
}

func TestTrackerBoundedSessionsEvictsOldest(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	tr := NewTracker(Config{WindowSeconds: 1, MaxSessions: 2, IdleTTL: time.Minute, Now: clock.now})
	tr.Add(Meta{PlaySessionID: "ps-1"}, 100)
	clock.advance(time.Second)
	tr.Add(Meta{PlaySessionID: "ps-2"}, 100)
	clock.advance(time.Second)
	tr.Add(Meta{PlaySessionID: "ps-3"}, 100)
	snap := tr.Snapshot()
	if len(snap.Sessions) != 2 {
		t.Fatalf("sessions = %d, want 2: %+v", len(snap.Sessions), snap.Sessions)
	}
	for _, sess := range snap.Sessions {
		if sess.PlaySessionID == "ps-1" {
			t.Fatalf("oldest session was not evicted: %+v", snap.Sessions)
		}
	}
}

func TestTrackerFallbackKeysMetadataAndTruncation(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{t: base}
	tr := NewTracker(Config{WindowSeconds: 1, MaxSessions: 8, IdleTTL: time.Minute, Now: clock.now})

	tr.Add(Meta{}, 100)
	tr.Add(Meta{}, 50)
	tr.Add(Meta{DeviceID: "dev-1"}, 200)
	tr.Add(Meta{PlaySessionID: "PS-A", DeviceID: "dev-1", ItemID: "item-1", Owner: "owner-1", Kind: KindHLS}, 300)
	tr.Add(Meta{PlaySessionID: "ps-a", Kind: KindDirect}, 100)
	long := make([]byte, 300)
	for i := range long {
		long[i] = 'a'
	}
	tr.Add(Meta{PlaySessionID: string(long)}, 10)

	snap := tr.Snapshot()
	if len(snap.Sessions) != 4 {
		t.Fatalf("sessions = %d, want 4: %+v", len(snap.Sessions), snap.Sessions)
	}
	var unattributed, deviceOnly, playSession *SessionSnapshot
	for i := range snap.Sessions {
		sess := &snap.Sessions[i]
		switch {
		case sess.PlaySessionID == "" && sess.DeviceID == "":
			unattributed = sess
		case sess.PlaySessionID == "" && sess.DeviceID == "dev-1":
			deviceOnly = sess
		case sess.PlaySessionID == "PS-A":
			playSession = sess
		}
		if len(sess.PlaySessionID) > maxIDLength || len(sess.DeviceID) > maxIDLength {
			t.Fatalf("session id not truncated: %+v", sess)
		}
	}
	if unattributed == nil || unattributed.Bytes != 150 {
		t.Fatalf("unattributed = %+v", unattributed)
	}
	if deviceOnly == nil || deviceOnly.Bytes != 200 {
		t.Fatalf("device-only = %+v", deviceOnly)
	}
	if playSession == nil || playSession.Bytes != 400 || playSession.DeviceID != "dev-1" ||
		playSession.ItemID != "item-1" || playSession.Owner != "owner-1" || playSession.Kind != KindHLS {
		t.Fatalf("play-session metadata/bytes = %+v", playSession)
	}

	tr.Forget("ps-a")
	snap = tr.Snapshot()
	for _, sess := range snap.Sessions {
		if sess.PlaySessionID == "PS-A" {
			t.Fatalf("forgotten session still present: %+v", snap.Sessions)
		}
	}
	if len(snap.Sessions) != 3 {
		t.Fatalf("after forget sessions = %d, want 3", len(snap.Sessions))
	}
}

func TestTrackerConcurrentAddSnapshot(t *testing.T) {
	tr := NewTracker(Config{WindowSeconds: 1, MaxSessions: 16, IdleTTL: time.Minute})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		ps := "ps-" + string(rune('a'+i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				tr.Add(Meta{PlaySessionID: ps, DeviceID: "dev"}, 100)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = tr.Snapshot()
			_ = EmptySnapshot(time.Now().UTC())
		}
	}()
	wg.Wait()
	snap := tr.Snapshot()
	if len(snap.Sessions) != 8 {
		t.Fatalf("sessions = %d, want 8", len(snap.Sessions))
	}
	var total int64
	for _, sess := range snap.Sessions {
		total += sess.Bytes
	}
	if total != 8*200*100 {
		t.Fatalf("total bytes = %d, want %d", total, 8*200*100)
	}
}

func TestEmptySnapshotShape(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	snap := EmptySnapshot(now)
	if snap.ActiveSessions != 0 || snap.CombinedBitrateBPS != 0 || snap.PeakCombinedBitrateBPS != 0 ||
		snap.Sessions == nil || len(snap.Sessions) != 0 || len(snap.Bands) != 5 || snap.WindowSeconds != DefaultWindowSeconds ||
		snap.IdleTTLSeconds != DefaultIdleTTLSeconds || !snap.GeneratedAt.Equal(now) {
		t.Fatalf("EmptySnapshot = %+v", snap)
	}
	for _, b := range snap.Bands {
		if b.Sessions != 0 {
			t.Fatalf("empty band count = %+v", b)
		}
	}
}
