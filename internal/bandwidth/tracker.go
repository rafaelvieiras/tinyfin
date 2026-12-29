// Package bandwidth tracks live per-session media bandwidth in process memory
// (docs/24-telemetry-analytics.md, D29). The state is deliberately bounded:
// at most MaxSessions entries, fixed one-second buckets per session and an
// idle TTL after which a session is dropped. Nothing here is persisted, so a
// server restart resets every counter and peak; storage stays untouched.
//
// The tracker is safe for concurrent use and never blocks a media stream:
// Add copies counters under a short mutex and callers keep their original
// bytes and status untouched.
package bandwidth

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultMaxSessions bounds the tracker's cardinality. When the map is
	// full the least recently active session is evicted.
	DefaultMaxSessions = 256
	// DefaultWindowSeconds is the sliding window used for current bitrates.
	// One bucket per second is kept per session.
	DefaultWindowSeconds = 10
	// DefaultIdleTTLSeconds is how long a session with no media bytes stays
	// listed (and active) before cleanup.
	DefaultIdleTTLSeconds = 30
	// DefaultIdleTTL is the default idle window as a duration.
	DefaultIdleTTL = DefaultIdleTTLSeconds * time.Second

	maxIDLength = 128

	// Kind values recorded by the API media byte instrumentation.
	KindHLS         = "hls"
	KindProgressive = "progressive"
	KindDirect      = "direct"
	KindRemote      = "remote"
)

// Config configures a Tracker. Zero values select the documented defaults.
type Config struct {
	MaxSessions   int
	WindowSeconds int
	IdleTTL       time.Duration
	Now           func() time.Time
}

// Meta identifies the stream a media byte write belongs to. PlaySessionID is
// preferred as the session key; when it is absent DeviceID is used; when
// both are absent all such bytes aggregate under one unattributed fallback
// entry so cardinality stays bounded.
type Meta struct {
	PlaySessionID string
	DeviceID      string
	ItemID        string
	Owner         string
	Kind          string
}

// SessionSnapshot is one active session's live counters.
type SessionSnapshot struct {
	PlaySessionID  string
	DeviceID       string
	ItemID         string
	Owner          string
	Kind           string
	Bytes          int64
	BitrateBPS     int64
	PeakBitrateBPS int64
	StartedAt      time.Time
	LastActivity   time.Time
}

// Band is one bitrate-band bucket count across active sessions.
type Band struct {
	Key      string
	Label    string
	MinBPS   int64
	MaxBPS   *int64
	Sessions int
}

// Snapshot is a consistent point-in-time copy of the tracker state.
// Sessions and Bands are always non-nil slices (JSON [] not null).
type Snapshot struct {
	GeneratedAt            time.Time
	ActiveSessions         int
	CombinedBitrateBPS     int64
	PeakCombinedBitrateBPS int64
	WindowSeconds          int
	IdleTTLSeconds         int
	Sessions               []SessionSnapshot
	Bands                  []Band
}

type bucket struct {
	at    time.Time
	bytes int64
}

type sessionState struct {
	meta      Meta
	bytes     int64
	startedAt time.Time
	lastAt    time.Time
	peakBPS   int64
	buckets   []bucket
}

// Tracker holds the bounded in-memory live bandwidth state.
type Tracker struct {
	cfg Config

	mu          sync.Mutex
	sessions    map[string]*sessionState
	peakBPS     int64
	lastSampled time.Time
}

// NewTracker builds a tracker. A zero Config uses the defaults.
func NewTracker(cfg Config) *Tracker {
	cfg = normalizeConfig(cfg)
	return &Tracker{cfg: cfg, sessions: make(map[string]*sessionState)}
}

func normalizeConfig(cfg Config) Config {
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = DefaultMaxSessions
	}
	if cfg.WindowSeconds <= 0 {
		cfg.WindowSeconds = DefaultWindowSeconds
	}
	if cfg.IdleTTL <= 0 {
		cfg.IdleTTL = DefaultIdleTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return cfg
}

func (t *Tracker) now() time.Time { return t.cfg.Now().UTC() }

// Add records n media bytes for meta at the tracker's current clock. Invalid
// byte counts and a nil tracker are ignored. It never returns an error and
// cannot alter the bytes written to a client.
func (t *Tracker) Add(meta Meta, n int) {
	if t == nil || n <= 0 {
		return
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.addLocked(meta, int64(n), now)
	// Sample at most every 100 ms on hot write paths; the API's background
	// sampler also calls Sample every second.
	if t.lastSampled.IsZero() || now.Sub(t.lastSampled) >= 100*time.Millisecond {
		t.sampleLocked(now)
	}
}

func (t *Tracker) addLocked(meta Meta, n int64, now time.Time) {
	meta = normalizeMeta(meta)
	key := sessionKey(meta)
	s := t.sessions[key]
	if s == nil {
		if len(t.sessions) >= t.cfg.MaxSessions {
			t.evictOldestLocked()
		}
		s = &sessionState{meta: meta, startedAt: now}
		t.sessions[key] = s
	} else {
		// Keep the first transport kind for a session; refresh identity fields
		// when a newer request carries them.
		if s.meta.DeviceID == "" {
			s.meta.DeviceID = meta.DeviceID
		} else if meta.DeviceID != "" {
			s.meta.DeviceID = meta.DeviceID
		}
		if meta.ItemID != "" {
			s.meta.ItemID = meta.ItemID
		}
		if meta.Owner != "" {
			s.meta.Owner = meta.Owner
		}
		if s.meta.Kind == "" && meta.Kind != "" {
			s.meta.Kind = meta.Kind
		}
		if s.meta.PlaySessionID == "" && meta.PlaySessionID != "" {
			s.meta.PlaySessionID = meta.PlaySessionID
		}
	}
	s.bytes += n
	s.lastAt = now
	sec := now.Truncate(time.Second)
	if len(s.buckets) > 0 && s.buckets[len(s.buckets)-1].at.Equal(sec) {
		s.buckets[len(s.buckets)-1].bytes += n
	} else if len(s.buckets) == 0 || sec.After(s.buckets[len(s.buckets)-1].at) {
		s.buckets = append(s.buckets, bucket{at: sec, bytes: n})
	} else {
		// Out-of-order clock (tests or wall clock adjustments): attribute to
		// the newest bucket rather than grow the slice unboundedly.
		s.buckets[len(s.buckets)-1].bytes += n
	}
	t.pruneBucketsLocked(s, now)
}

func (t *Tracker) pruneBucketsLocked(s *sessionState, now time.Time) {
	cutoff := now.Add(-time.Duration(t.cfg.WindowSeconds) * time.Second)
	keep := 0
	for keep < len(s.buckets) && !s.buckets[keep].at.After(cutoff) {
		keep++
	}
	if keep > 0 {
		s.buckets = append(s.buckets[:0], s.buckets[keep:]...)
	}
	// Guard against a badly skewed clock adding more than the window.
	maxBuckets := t.cfg.WindowSeconds + 1
	if len(s.buckets) > maxBuckets {
		s.buckets = append(s.buckets[:0], s.buckets[len(s.buckets)-maxBuckets:]...)
	}
}

func (t *Tracker) sessionBitrateLocked(s *sessionState, now time.Time) int64 {
	if s == nil {
		return 0
	}
	t.pruneBucketsLocked(s, now)
	var bytes int64
	for _, b := range s.buckets {
		bytes += b.bytes
	}
	if bytes <= 0 {
		return 0
	}
	return bytes * 8 / int64(t.cfg.WindowSeconds)
}

func (t *Tracker) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	first := true
	for key, s := range t.sessions {
		if first || s.lastAt.Before(oldest) || (s.lastAt.Equal(oldest) && key < oldestKey) {
			oldestKey, oldest, first = key, s.lastAt, false
		}
	}
	if !first {
		delete(t.sessions, oldestKey)
	}
}

func (t *Tracker) cleanupLocked(now time.Time) {
	for key, s := range t.sessions {
		if now.Sub(s.lastAt) > t.cfg.IdleTTL {
			delete(t.sessions, key)
			continue
		}
		t.pruneBucketsLocked(s, now)
	}
}

func (t *Tracker) sampleLocked(now time.Time) {
	t.cleanupLocked(now)
	var combined int64
	for _, s := range t.sessions {
		bps := t.sessionBitrateLocked(s, now)
		if bps > s.peakBPS {
			s.peakBPS = bps
		}
		combined += bps
	}
	if combined > t.peakBPS {
		t.peakBPS = combined
	}
	t.lastSampled = now
}

// Sample advances the sliding windows, removes idle sessions and updates the
// since-start combined peak. Call periodically (the API runs it once a second).
func (t *Tracker) Sample() {
	if t == nil {
		return
	}
	now := t.now()
	t.mu.Lock()
	t.sampleLocked(now)
	t.mu.Unlock()
}

// Forget removes the session of playSessionID (case-insensitive) immediately,
// e.g. when a play session is stopped. An empty id is a no-op.
func (t *Tracker) Forget(playSessionID string) {
	if t == nil {
		return
	}
	ps := normalizeID(playSessionID)
	if ps == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, s := range t.sessions {
		if s.meta.PlaySessionID != "" && strings.EqualFold(s.meta.PlaySessionID, ps) {
			delete(t.sessions, key)
		}
	}
}

// Snapshot returns a consistent copy of the active sessions, band counts and
// combined current/peak bitrates. It also advances the sample at the current
// clock, so a read updates the peak without requiring a separate call.
func (t *Tracker) Snapshot() Snapshot {
	if t == nil {
		return EmptySnapshot(time.Now().UTC())
	}
	now := t.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sampleLocked(now)

	bands := defaultBands()
	bandIndex := make(map[string]int, len(bands))
	for i := range bands {
		bandIndex[bands[i].Key] = i
	}
	sessions := make([]SessionSnapshot, 0, len(t.sessions))
	var combined int64
	for _, s := range t.sessions {
		bps := t.sessionBitrateLocked(s, now)
		combined += bps
		sessions = append(sessions, SessionSnapshot{
			PlaySessionID:  s.meta.PlaySessionID,
			DeviceID:       s.meta.DeviceID,
			ItemID:         s.meta.ItemID,
			Owner:          s.meta.Owner,
			Kind:           s.meta.Kind,
			Bytes:          s.bytes,
			BitrateBPS:     bps,
			PeakBitrateBPS: s.peakBPS,
			StartedAt:      s.startedAt,
			LastActivity:   s.lastAt,
		})
		if idx, ok := bandIndex[bandKeyFor(bps)]; ok {
			bands[idx].Sessions++
		}
	}
	if combined > t.peakBPS {
		t.peakBPS = combined
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].BitrateBPS != sessions[j].BitrateBPS {
			return sessions[i].BitrateBPS > sessions[j].BitrateBPS
		}
		if sessions[i].Bytes != sessions[j].Bytes {
			return sessions[i].Bytes > sessions[j].Bytes
		}
		if sessions[i].PlaySessionID != sessions[j].PlaySessionID {
			return sessions[i].PlaySessionID < sessions[j].PlaySessionID
		}
		if sessions[i].DeviceID != sessions[j].DeviceID {
			return sessions[i].DeviceID < sessions[j].DeviceID
		}
		return sessions[i].ItemID < sessions[j].ItemID
	})
	return Snapshot{
		GeneratedAt:            now,
		ActiveSessions:         len(sessions),
		CombinedBitrateBPS:     combined,
		PeakCombinedBitrateBPS: t.peakBPS,
		WindowSeconds:          t.cfg.WindowSeconds,
		IdleTTLSeconds:         int(t.cfg.IdleTTL / time.Second),
		Sessions:               sessions,
		Bands:                  bands,
	}
}

// EmptySnapshot is the documented zero shape for a server assembled without
// a tracker (or before any media bytes arrived).
func EmptySnapshot(now time.Time) Snapshot {
	return Snapshot{
		GeneratedAt:    now.UTC(),
		WindowSeconds:  DefaultWindowSeconds,
		IdleTTLSeconds: DefaultIdleTTLSeconds,
		Sessions:       []SessionSnapshot{},
		Bands:          defaultBands(),
	}
}

func defaultBands() []Band {
	max2 := int64(2_000_000)
	max5 := int64(5_000_000)
	max10 := int64(10_000_000)
	max20 := int64(20_000_000)
	return []Band{
		{Key: "under_2_mbps", Label: "Under 2 Mbps", MinBPS: 0, MaxBPS: &max2},
		{Key: "2_to_5_mbps", Label: "2-5 Mbps", MinBPS: 2_000_000, MaxBPS: &max5},
		{Key: "5_to_10_mbps", Label: "5-10 Mbps", MinBPS: 5_000_000, MaxBPS: &max10},
		{Key: "10_to_20_mbps", Label: "10-20 Mbps", MinBPS: 10_000_000, MaxBPS: &max20},
		{Key: "over_20_mbps", Label: "20 Mbps and above", MinBPS: 20_000_000, MaxBPS: nil},
	}
}

func bandKeyFor(bps int64) string {
	switch {
	case bps < 2_000_000:
		return "under_2_mbps"
	case bps < 5_000_000:
		return "2_to_5_mbps"
	case bps < 10_000_000:
		return "5_to_10_mbps"
	case bps < 20_000_000:
		return "10_to_20_mbps"
	default:
		return "over_20_mbps"
	}
}

func normalizeMeta(meta Meta) Meta {
	return Meta{
		PlaySessionID: normalizeID(meta.PlaySessionID),
		DeviceID:      normalizeID(meta.DeviceID),
		ItemID:        normalizeID(meta.ItemID),
		Owner:         normalizeID(meta.Owner),
		Kind:          strings.TrimSpace(meta.Kind),
	}
}

func normalizeID(raw string) string {
	s := strings.ToValidUTF8(strings.TrimSpace(raw), "")
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > maxIDLength {
		runes := []rune(s)
		s = string(runes[:maxIDLength])
	}
	return s
}

func sessionKey(meta Meta) string {
	if meta.PlaySessionID != "" {
		return "ps:" + strings.ToLower(meta.PlaySessionID)
	}
	if meta.DeviceID != "" {
		return "dev:" + strings.ToLower(meta.DeviceID)
	}
	return "unattributed"
}
