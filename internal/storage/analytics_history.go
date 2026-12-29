package storage

import (
	"context"
	"time"
)

// PlaybackHistory states (docs/24, D28). Playback history keeps one bounded
// row per play session with identifiers only; display names are resolved from
// the current catalog/account rows on read.
type PlaybackHistoryRecord struct {
	PlaySessionID  string
	DeviceID       DeviceID
	UserID         UserID
	ItemID         ItemID
	PlayMethod     string
	PositionTicks  int64
	RuntimeTicks   int64
	StartedAt      time.Time
	LastActivityAt time.Time
	EndedAt        *time.Time
	Completed      bool
	// PrimaryImageTag is the resolved Primary image tag for the item (own or
	// inherited Episode -> Series / Audio -> MusicAlbum); ImageItemID names
	// the inherited owner when the tag does not belong to the item itself.
	PrimaryImageTag string
	ImageItemID     ItemID
}

// PlaybackHistoryFilter selects a bounded page or activity buckets.
type PlaybackHistoryFilter struct {
	From      time.Time
	To        time.Time
	LibraryID *LibraryID
	Limit     int
	Offset    int
}

// PlaybackHistoryPage is one bounded page of playback history.
type PlaybackHistoryPage struct {
	Total int
	Items []PlaybackHistoryRecord
}

// PlaybackActivityBucket is one UTC hour/day bucket of playback sessions.
type PlaybackActivityBucket struct {
	Period      string
	Plays       int
	ActiveUsers int
	Completed   int
}

// TranscodeHistory states persisted by the scheduler history seam.
const (
	TranscodeHistoryQueued   = "queued"
	TranscodeHistoryStarted  = "started"
	TranscodeHistoryFinished = "finished"
	TranscodeHistoryFailed   = "failed"
	TranscodeHistoryStopped  = "stopped"
	TranscodeHistoryRejected = "rejected"
)

// TranscodeHistoryRecord is one transcode job's latest lifecycle state.
// JobKey is the unique key: later lifecycle updates replace the same row.
type TranscodeHistoryRecord struct {
	JobKey           string
	Owner            string
	DeviceID         DeviceID
	ItemID           ItemID
	WorkerID         string
	State            string
	CostCPU          int
	CostGPU          int
	VideoCodec       string
	AudioCodec       string
	TranscodeReasons []string
	Reason           string
	WaitMS           int64
	RunMS            int64
	EnqueuedAt       time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

// TranscodeHistoryFilter selects a bounded transcode history page.
type TranscodeHistoryFilter struct {
	State  string
	Owner  string
	Limit  int
	Offset int
}

// TranscodeHistoryPage is one bounded page of transcode history.
type TranscodeHistoryPage struct {
	Total int
	Items []TranscodeHistoryRecord
}

// TranscodeStateCounts counts jobs by latest lifecycle state.
type TranscodeStateCounts struct {
	Queued   int
	Started  int
	Finished int
	Failed   int
	Stopped  int
	Rejected int
}

// TranscodeOwnerCount is one top-owner aggregate.
type TranscodeOwnerCount struct {
	Owner string
	Jobs  int
}

// TranscodeItemCount is one top-item aggregate.
type TranscodeItemCount struct {
	ItemID ItemID
	Jobs   int
}

// TranscodeStats is the bounded aggregate view of transcode history in a
// time window. Percentiles are nil when there are no samples.
type TranscodeStats struct {
	Total       int
	States      TranscodeStateCounts
	Workers     int
	WaitSamples int
	WaitP50MS   *int64
	WaitP95MS   *int64
	RunSamples  int
	RunP50MS    *int64
	RunP95MS    *int64
	TopOwners   []TranscodeOwnerCount
	TopItems    []TranscodeItemCount
}

// LibrarySnapshotDaily is one library's storage summary for one UTC day.
// Name is resolved from the current libraries row on read, never stored.
// ResolutionProfile and VideoCodecProfile carry bounded item counts per
// resolution/codec; nil means the row predates profile capture (migration
// 0077) or has no stored profile, while a non-nil empty map is an explicit
// recorded empty profile.
type LibrarySnapshotDaily struct {
	SnapshotDate      string
	LibraryID         LibraryID
	Name              string
	Items             int
	TotalBytes        int64
	WatchedItems      int
	ResolutionProfile map[string]int
	VideoCodecProfile map[string]int
}

// AnalyticsHistoryStore covers the bounded persisted analytics history tables
// (docs/24, D28, DIV-66): playback history, transcode history and daily
// library snapshots. No method returns media paths, URLs, credentials, tokens,
// request bodies or remote IPs.
type AnalyticsHistoryStore interface {
	// UpsertPlaybackHistory inserts or updates one play session row.
	UpsertPlaybackHistory(ctx context.Context, record PlaybackHistoryRecord) error
	// GetPlaybackHistory returns one play session row.
	GetPlaybackHistory(ctx context.Context, playSessionID string) (PlaybackHistoryRecord, error)
	// PlaybackHistoryPage returns one bounded newest-first page in [From,To).
	PlaybackHistoryPage(ctx context.Context, filter PlaybackHistoryFilter) (PlaybackHistoryPage, error)
	// PlaybackActivityBuckets groups playback sessions in [From,To) by UTC
	// hour or day (bucket is "hour" or "day").
	PlaybackActivityBuckets(ctx context.Context, filter PlaybackHistoryFilter, bucket string) ([]PlaybackActivityBucket, error)
	// PrunePlaybackHistory deletes sessions started before the cutoff.
	PrunePlaybackHistory(ctx context.Context, before time.Time) (int64, error)

	// UpsertTranscodeHistory inserts or updates one job's latest state.
	UpsertTranscodeHistory(ctx context.Context, record TranscodeHistoryRecord) error
	// GetTranscodeHistory returns one job key's latest state.
	GetTranscodeHistory(ctx context.Context, jobKey string) (TranscodeHistoryRecord, error)
	// TranscodeHistoryPage returns one bounded newest-first page.
	TranscodeHistoryPage(ctx context.Context, filter TranscodeHistoryFilter) (TranscodeHistoryPage, error)
	// TranscodeStats aggregates jobs enqueued in [from,to).
	TranscodeStats(ctx context.Context, from, to time.Time) (TranscodeStats, error)
	// PruneTranscodeHistory deletes jobs enqueued before the cutoff.
	PruneTranscodeHistory(ctx context.Context, before time.Time) (int64, error)

	// UpsertLibrarySnapshot writes one (day, library) snapshot row.
	UpsertLibrarySnapshot(ctx context.Context, snapshot LibrarySnapshotDaily) error
	// AnalyticsLibrarySnapshots returns snapshots in the inclusive date range
	// (YYYY-MM-DD) with the library's current name resolved on read.
	AnalyticsLibrarySnapshots(ctx context.Context, fromDate, toDate string) ([]LibrarySnapshotDaily, error)
	// PruneLibrarySnapshots deletes snapshots dated before beforeDate (YYYY-MM-DD).
	PruneLibrarySnapshots(ctx context.Context, beforeDate string) (int64, error)
}
