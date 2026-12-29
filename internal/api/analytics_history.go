package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// Analytics history retention (docs/24, D28, DIV-66). The tables are bounded
// by short fixed windows so a long-lived server cannot grow without limit.
const (
	playbackHistoryRetention   = 90 * 24 * time.Hour
	transcodeHistoryRetention  = 90 * 24 * time.Hour
	librarySnapshotRetention   = 365 * 24 * time.Hour
	analyticsHistoryInterval   = 24 * time.Hour
	analyticsHistoryDateLayout = "2006-01-02"
	// snapshotProfileBucketLimit bounds the stored resolution/video_codec
	// buckets per library in a daily snapshot row (docs/24, D30).
	snapshotProfileBucketLimit = 8
)

const maxStoredHistoryID = 191

// historyKey bounds a client-supplied identifier before it is stored. Very
// long values are replaced by a deterministic hash so the start, progress and
// stop reports of one session still map to the same row.
func historyKey(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= maxStoredHistoryID {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:20])
}

func historyPlayMethod(rep playbackReport, kind reportKind) string {
	if rep.PlayMethod != nil && strings.TrimSpace(*rep.PlayMethod) != "" {
		return *rep.PlayMethod
	}
	if kind == reportStart {
		return "DirectPlay"
	}
	return ""
}

func playbackCompleted(rep playbackReport, runtime int64) bool {
	if rep.Failed != nil && *rep.Failed {
		return false
	}
	if rep.PositionTicks == nil {
		return true
	}
	pos := *rep.PositionTicks
	if pos < 0 || runtime <= 0 {
		return false
	}
	pct := float64(pos) * 100 / float64(runtime)
	return pct > maxResumePercent || pos >= runtime-finishedGuardTicks
}

// recordPlaybackHistory upserts one play session row and emits the playback
// lifecycle event (docs/24, D28). Storage failures are logged and never fail
// the playstate report.
func (s *Server) recordPlaybackHistory(ctx context.Context, ac *AuthContext, item storage.Item, rep playbackReport, kind reportKind, now time.Time) {
	if s == nil || s.store == nil || ac == nil || item.ID == "" {
		return
	}
	userID := string(ac.User.ID)
	deviceID := string(ac.DeviceID)
	itemID := string(item.ID)
	sessionID := ""
	if rep.PlaySessionID != nil {
		sessionID = strings.TrimSpace(*rep.PlaySessionID)
	}
	if sessionID == "" {
		sessionID = "adhoc:" + userID + ":" + deviceID + ":" + itemID
	}
	sessionID = historyKey(sessionID)

	var runtime int64
	if item.RunTimeTicks != nil && *item.RunTimeTicks > 0 {
		runtime = *item.RunTimeTicks
	}
	var position int64
	if rep.PositionTicks != nil && *rep.PositionTicks > 0 {
		position = *rep.PositionTicks
	}
	completed := false
	if kind == reportStopped {
		completed = playbackCompleted(rep, runtime)
	}
	record := storage.PlaybackHistoryRecord{
		PlaySessionID:  sessionID,
		DeviceID:       storage.DeviceID(historyKey(deviceID)),
		UserID:         storage.UserID(historyKey(userID)),
		ItemID:         storage.ItemID(historyKey(itemID)),
		PlayMethod:     historyPlayMethod(rep, kind),
		PositionTicks:  position,
		RuntimeTicks:   runtime,
		StartedAt:      now.UTC(),
		LastActivityAt: now.UTC(),
		Completed:      completed,
	}
	if kind == reportStopped {
		ended := now.UTC()
		record.EndedAt = &ended
	}
	if err := s.store.UpsertPlaybackHistory(ctx, record); err != nil {
		log.Printf("api: recording playback history: %v", err)
	}
	if kind == reportStart || kind == reportStopped {
		name := telemetry.EventPlaybackSessionStarted
		result := record.PlayMethod
		if kind == reportStopped {
			name = telemetry.EventPlaybackSessionStopped
			switch {
			case rep.Failed != nil && *rep.Failed:
				result = "failed"
			case completed:
				result = "completed"
			default:
				result = "incomplete"
			}
		}
		if s.telemetry != nil {
			s.telemetry.Emit(telemetry.Event{
				Name: name, At: now.UTC(), Owner: userID, DeviceID: deviceID,
				ItemID: itemID, Result: result,
			})
		}
	}
}

// recordTranscodeHistory persists one scheduler lifecycle update. It is the
// narrow seam wired into transcode.SchedulerConfig.OnHistory so the scheduler
// package stays independent of storage.
func recordTranscodeHistory(ctx context.Context, store storage.AnalyticsHistoryStore, ev transcode.HistoryEvent) error {
	if store == nil {
		return nil
	}
	record := storage.TranscodeHistoryRecord{
		JobKey:           ev.Key,
		Owner:            ev.Owner,
		DeviceID:         storage.DeviceID(ev.DeviceID),
		ItemID:           storage.ItemID(ev.ItemID),
		WorkerID:         ev.WorkerID,
		State:            ev.State,
		CostCPU:          ev.Cost.CPU,
		CostGPU:          ev.Cost.GPU,
		VideoCodec:       ev.VideoCodec,
		AudioCodec:       ev.AudioCodec,
		TranscodeReasons: append([]string(nil), ev.TranscodeReasons...),
		Reason:           ev.Reason,
		WaitMS:           ev.WaitMS,
		RunMS:            ev.RunMS,
		EnqueuedAt:       ev.EnqueuedAt.UTC(),
	}
	if !ev.StartedAt.IsZero() {
		started := ev.StartedAt.UTC()
		record.StartedAt = &started
	}
	if !ev.FinishedAt.IsZero() {
		finished := ev.FinishedAt.UTC()
		record.FinishedAt = &finished
	}
	return store.UpsertTranscodeHistory(ctx, record)
}

// recordDailyLibrarySnapshots writes one row per library for now's UTC day.
// It reuses AnalyticsLibraries and AnalyticsLibraryProfiles so both the
// library totals and the bounded resolution/video_codec profiles come from
// aggregate SQL queries, never a full-catalog walk in Go (docs/24, D30).
func (s *Server) recordDailyLibrarySnapshots(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.store == nil {
		return 0, nil
	}
	libs, err := s.store.AnalyticsLibraries(ctx)
	if err != nil {
		return 0, err
	}
	profiles, err := s.store.AnalyticsLibraryProfiles(ctx, snapshotProfileBucketLimit)
	if err != nil {
		return 0, err
	}
	date := now.UTC().Format(analyticsHistoryDateLayout)
	for _, lib := range libs {
		profile := profiles[lib.LibraryID]
		resolution := profile.Resolution
		if resolution == nil {
			resolution = map[string]int{}
		}
		videoCodec := profile.VideoCodec
		if videoCodec == nil {
			videoCodec = map[string]int{}
		}
		if err := s.store.UpsertLibrarySnapshot(ctx, storage.LibrarySnapshotDaily{
			SnapshotDate:      date,
			LibraryID:         lib.LibraryID,
			Items:             lib.Items,
			TotalBytes:        lib.TotalBytes,
			WatchedItems:      lib.WatchedItems,
			ResolutionProfile: resolution,
			VideoCodecProfile: videoCodec,
		}); err != nil {
			return 0, err
		}
	}
	if len(libs) > 0 && s.telemetry != nil {
		s.telemetry.Emit(telemetry.Event{Name: telemetry.EventAnalyticsSnapshotRecorded, At: now.UTC()})
	}
	return len(libs), nil
}

// pruneAnalyticsHistory applies the three fixed retention windows and emits
// one bounded telemetry event after a successful cleanup.
func (s *Server) pruneAnalyticsHistory(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.store == nil {
		return 0, nil
	}
	now = now.UTC()
	playbackDeleted, err := s.store.PrunePlaybackHistory(ctx, now.Add(-playbackHistoryRetention))
	if err != nil {
		return 0, err
	}
	transcodeDeleted, err := s.store.PruneTranscodeHistory(ctx, now.Add(-transcodeHistoryRetention))
	if err != nil {
		return playbackDeleted, err
	}
	snapshotDeleted, err := s.store.PruneLibrarySnapshots(ctx, now.Add(-librarySnapshotRetention).Format(analyticsHistoryDateLayout))
	if err != nil {
		return playbackDeleted + transcodeDeleted, err
	}
	total := playbackDeleted + transcodeDeleted + snapshotDeleted
	if total > 0 && s.telemetry != nil {
		s.telemetry.Emit(telemetry.Event{
			Name: telemetry.EventAnalyticsHistoryPruned, At: now,
			Reason: fmt.Sprintf("playback=%d transcode=%d snapshots=%d", playbackDeleted, transcodeDeleted, snapshotDeleted),
		})
	}
	return total, nil
}

// runAnalyticsHistory writes a fresh snapshot and prunes expired history once
// a day until ctx ends. Only one pass runs at a time in this single loop.
func (s *Server) runAnalyticsHistory(ctx context.Context) {
	ticker := time.NewTicker(analyticsHistoryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().UTC()
			if _, err := s.recordDailyLibrarySnapshots(ctx, now); err != nil {
				if ctx.Err() == nil {
					log.Printf("api: recording daily library snapshots: %v", err)
				}
			}
			if _, err := s.pruneAnalyticsHistory(ctx, now); err != nil {
				if ctx.Err() == nil {
					log.Printf("api: pruning analytics history: %v", err)
				}
			}
		}
	}
}
