package native

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/scopes"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
)

// Bounds for the live analytics read routes (docs/17, docs/24).
const (
	defaultAnalyticsLiveLimit = 100
	maxAnalyticsLiveLimit     = 500
	defaultDeviceActivityDays = 7
	maxDeviceActivityDays     = 90
	maxDeviceActivityEntries  = 500

	defaultAlertMaxQueue      = 5
	maxAlertMaxQueue          = 10000
	defaultAlertFailureRatio  = 0.25
	defaultAlertWaitP95MS     = 5000
	maxAlertWaitP95MS         = 3_600_000
	defaultAlertCapacityPct   = 90
	defaultAlertInvalidEvents = 0
	maxAlertInvalidEvents     = 1_000_000
)

// --- bandwidth route ---

type bandwidthBandDTO struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	MinBPS   int64  `json:"min_bps"`
	MaxBPS   *int64 `json:"max_bps"`
	Sessions int    `json:"sessions"`
}

type bandwidthSessionDTO struct {
	PlaySessionID  string    `json:"play_session_id"`
	DeviceID       string    `json:"device_id"`
	DeviceName     string    `json:"device_name,omitempty"`
	ItemID         string    `json:"item_id"`
	ItemName       string    `json:"item_name,omitempty"`
	Owner          string    `json:"owner"`
	OwnerName      string    `json:"owner_name,omitempty"`
	Kind           string    `json:"kind"`
	Bytes          int64     `json:"bytes"`
	BitrateBPS     int64     `json:"bitrate_bps"`
	PeakBitrateBPS int64     `json:"peak_bitrate_bps"`
	StartedAt      time.Time `json:"started_at"`
	LastActivity   time.Time `json:"last_activity"`
}

type analyticsBandwidthDTO struct {
	SampledAt              time.Time             `json:"sampled_at"`
	WindowSeconds          int                   `json:"window_seconds"`
	IdleTTLSeconds         int                   `json:"idle_ttl_seconds"`
	ActiveSessions         int                   `json:"active_sessions"`
	CombinedBitrateBPS     int64                 `json:"combined_bitrate_bps"`
	PeakCombinedBitrateBPS int64                 `json:"peak_combined_bitrate_bps"`
	BitrateBands           []bandwidthBandDTO    `json:"bitrate_bands"`
	Sessions               []bandwidthSessionDTO `json:"sessions"`
	Truncated              bool                  `json:"truncated"`
}

func (s *Server) currentBandwidthSnapshot() bandwidth.Snapshot {
	if s.bandwidthSnapshots != nil {
		snap := s.bandwidthSnapshots()
		if snap.GeneratedAt.IsZero() {
			snap.GeneratedAt = s.now().UTC()
		}
		return snap
	}
	return bandwidth.EmptySnapshot(s.now().UTC())
}

func sortedBandwidthSessions(list []bandwidth.SessionSnapshot) []bandwidth.SessionSnapshot {
	out := append([]bandwidth.SessionSnapshot(nil), list...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].BitrateBPS != out[j].BitrateBPS {
			return out[i].BitrateBPS > out[j].BitrateBPS
		}
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		if out[i].PlaySessionID != out[j].PlaySessionID {
			return out[i].PlaySessionID < out[j].PlaySessionID
		}
		if out[i].DeviceID != out[j].DeviceID {
			return out[i].DeviceID < out[j].DeviceID
		}
		return out[i].ItemID < out[j].ItemID
	})
	return out
}

// resolveDeviceNameMap returns custom device names when set, else the live
// session's device name, else the durable device name. Best effort: a store
// read error simply leaves names unresolved. Remote endpoints are never read.
func (s *Server) resolveDeviceNameMap(ctx context.Context) map[string]string {
	out := map[string]string{}
	if s.store == nil {
		return out
	}
	if sessions, err := s.store.QuerySessions(ctx); err == nil {
		for _, sv := range sessions {
			if id := strings.TrimSpace(string(sv.DeviceID)); id != "" {
				if name := strings.TrimSpace(sv.DeviceName); name != "" {
					out[id] = name
				}
			}
		}
	}
	if devices, err := s.store.QueryDevices(ctx, ""); err == nil {
		for _, d := range devices {
			id := strings.TrimSpace(string(d.ID))
			if id == "" {
				continue
			}
			if d.CustomName != nil && strings.TrimSpace(*d.CustomName) != "" {
				out[id] = strings.TrimSpace(*d.CustomName)
			} else if out[id] == "" {
				if name := strings.TrimSpace(d.Name); name != "" {
					out[id] = name
				}
			}
		}
	}
	return out
}

func (s *Server) routeAnalyticsBandwidth() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsLiveLimit, maxAnalyticsLiveLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		snap := s.currentBandwidthSnapshot()
		now := snap.GeneratedAt
		if now.IsZero() {
			now = s.now().UTC()
		}
		bands := snap.Bands
		if len(bands) == 0 {
			bands = bandwidth.EmptySnapshot(now).Bands
		}
		window := snap.WindowSeconds
		if window <= 0 {
			window = bandwidth.DefaultWindowSeconds
		}
		idle := snap.IdleTTLSeconds
		if idle <= 0 {
			idle = bandwidth.DefaultIdleTTLSeconds
		}
		names := s.newAnalyticsNames(r.Context())
		deviceNames := s.resolveDeviceNameMap(r.Context())
		all := sortedBandwidthSessions(snap.Sessions)
		truncated := len(all) > limit
		if truncated {
			all = all[:limit]
		}
		sessions := make([]bandwidthSessionDTO, 0, len(all))
		for _, sess := range all {
			item := bandwidthSessionDTO{
				PlaySessionID: sess.PlaySessionID, DeviceID: sess.DeviceID, DeviceName: deviceNames[sess.DeviceID],
				ItemID: sess.ItemID, ItemName: names.item(sess.ItemID),
				Owner: sess.Owner, OwnerName: names.owner(sess.Owner), Kind: sess.Kind,
				Bytes: sess.Bytes, BitrateBPS: sess.BitrateBPS, PeakBitrateBPS: sess.PeakBitrateBPS,
				StartedAt: sess.StartedAt.UTC(), LastActivity: sess.LastActivity.UTC(),
			}
			if item.Kind == "" {
				item.Kind = "unknown"
			}
			sessions = append(sessions, item)
		}
		bandDTOs := make([]bandwidthBandDTO, 0, len(bands))
		for _, b := range bands {
			var max *int64
			if b.MaxBPS != nil {
				v := *b.MaxBPS
				max = &v
			}
			bandDTOs = append(bandDTOs, bandwidthBandDTO{
				Key: b.Key, Label: b.Label, MinBPS: b.MinBPS, MaxBPS: max, Sessions: b.Sessions,
			})
		}
		dto := analyticsBandwidthDTO{
			SampledAt: now.UTC(), WindowSeconds: window, IdleTTLSeconds: idle,
			ActiveSessions: snap.ActiveSessions, CombinedBitrateBPS: snap.CombinedBitrateBPS,
			PeakCombinedBitrateBPS: snap.PeakCombinedBitrateBPS,
			BitrateBands:           bandDTOs, Sessions: sessions, Truncated: truncated,
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

// --- devices route ---

type deviceHealthComponentDTO struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Score  int    `json:"score"`
	Max    int    `json:"max"`
	Detail string `json:"detail"`
}

type deviceHealthDTO struct {
	Score      int                        `json:"score"`
	Components []deviceHealthComponentDTO `json:"components"`
}

type analyticsDeviceDTO struct {
	DeviceID            string          `json:"device_id"`
	Name                string          `json:"name"`
	AppName             string          `json:"app_name"`
	AppVersion          string          `json:"app_version"`
	Client              string          `json:"client"`
	Platform            string          `json:"platform"`
	LastUserID          string          `json:"last_user_id"`
	LastUserName        string          `json:"last_user_name"`
	LastActivity        *time.Time      `json:"last_activity"`
	HasSession          bool            `json:"has_session"`
	ActiveStreams       int             `json:"active_streams"`
	StreamingBytes      int64           `json:"streaming_bytes"`
	BitrateBPS          int64           `json:"bitrate_bps"`
	RecentActivityCount int             `json:"recent_activity_count"`
	RecentActivityAt    *time.Time      `json:"recent_activity_at"`
	HealthScore         int             `json:"health_score"`
	Health              deviceHealthDTO `json:"health"`
}

type analyticsPlatformCountDTO struct {
	Platform      string `json:"platform"`
	Devices       int    `json:"devices"`
	Sessions      int    `json:"sessions"`
	ActiveStreams int    `json:"active_streams"`
}

type analyticsCodecRowDTO struct {
	VideoCodec    string `json:"video_codec"`
	AudioCodec    string `json:"audio_codec"`
	ActiveStreams int    `json:"active_streams"`
	Devices       int    `json:"devices"`
	Items         int    `json:"items"`
}

type analyticsTranscodeHotspotDTO struct {
	Reason     string `json:"reason"`
	VideoCodec string `json:"video_codec"`
	AudioCodec string `json:"audio_codec"`
	Jobs       int    `json:"jobs"`
}

type analyticsDevicesDTO struct {
	GeneratedAt       time.Time                      `json:"generated_at"`
	ActivityDays      int                            `json:"activity_days"`
	ActivityEntries   int                            `json:"activity_entries"`
	Total             int                            `json:"total"`
	Truncated         bool                           `json:"truncated"`
	Devices           []analyticsDeviceDTO           `json:"devices"`
	Platforms         []analyticsPlatformCountDTO    `json:"platforms"`
	CodecMatrix       []analyticsCodecRowDTO         `json:"codec_matrix"`
	TranscodeHotspots []analyticsTranscodeHotspotDTO `json:"transcode_hotspots"`
}

type deviceRosterEntry struct {
	id               string
	deviceName       string
	customName       string
	deviceAppName    string
	deviceAppVersion string
	deviceUserID     string
	deviceUserName   string
	deviceDate       time.Time
	hasDevice        bool

	sessionName       string
	sessionClient     string
	sessionAppVersion string
	sessionUserID     string
	sessionUserName   string
	sessionDate       time.Time
	hasSession        bool

	activeStreams  int
	streamingBytes int64
	bitrateBPS     int64
}

type deviceActivityAgg struct {
	count  int
	latest time.Time
}

func parseQueryIntRange(raw, field string, def, min, max int) (int, *FieldError) {
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, &FieldError{Field: field, Message: fmt.Sprintf("must be between %d and %d", min, max)}
	}
	return n, nil
}

func parseQueryFloatRange(raw, field string, def, min, max float64) (float64, *FieldError) {
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < min || v > max {
		return 0, &FieldError{Field: field, Message: fmt.Sprintf("must be between %g and %g", min, max)}
	}
	return v, nil
}

func normalizeCodec(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return "unknown"
	}
	return v
}

func sourceCodecs(item storage.Item) (video, audio string) {
	video, audio = "unknown", "unknown"
	for _, st := range item.MediaStreams {
		switch st.Type {
		case storage.StreamTypeVideo:
			if video == "unknown" && strings.TrimSpace(st.Codec) != "" {
				video = normalizeCodec(st.Codec)
			}
		case storage.StreamTypeAudio:
			if audio == "unknown" && strings.TrimSpace(st.Codec) != "" {
				audio = normalizeCodec(st.Codec)
			}
		}
	}
	return video, audio
}

func computeDeviceHealth(now, lastActivity time.Time, hasSession, activeStream bool, activeStreams int, bitrateBPS int64, recentCount int, recentAt time.Time, activityDays int, name, appName, appVersion, userID, userName string) deviceHealthDTO {
	components := make([]deviceHealthComponentDTO, 0, 5)

	// Activity recency (30).
	recency := 0
	recencyDetail := "no activity timestamp"
	if !lastActivity.IsZero() {
		age := now.Sub(lastActivity)
		if age < 0 {
			age = 0
		}
		switch {
		case age <= time.Hour:
			recency = 30
		case age <= 24*time.Hour:
			recency = 22
		case age <= 7*24*time.Hour:
			recency = 14
		case age <= 30*24*time.Hour:
			recency = 7
		}
		recencyDetail = "last activity " + age.Truncate(time.Second).String() + " ago"
	}
	components = append(components, deviceHealthComponentDTO{Key: "recency", Label: "Activity recency", Score: recency, Max: 30, Detail: recencyDetail})

	// Session presence (20).
	sessionScore := 0
	sessionDetail := "no session or durable device record"
	if hasSession || activeStream {
		sessionScore = 20
		sessionDetail = "active session registered"
	} else {
		sessionScore = 10
		sessionDetail = "durable device record only"
	}
	components = append(components, deviceHealthComponentDTO{Key: "session", Label: "Session", Score: sessionScore, Max: 20, Detail: sessionDetail})

	// Live stream (20).
	streamScore := 0
	streamDetail := "no session or active stream"
	if activeStream {
		if bitrateBPS > 0 {
			streamScore = 20
			streamDetail = fmt.Sprintf("%d active stream(s) at %d bps", activeStreams, bitrateBPS)
		} else {
			streamScore = 12
			streamDetail = fmt.Sprintf("%d active stream(s) with no current bitrate", activeStreams)
		}
	} else if hasSession {
		streamScore = 8
		streamDetail = "session registered with no active stream"
	}
	components = append(components, deviceHealthComponentDTO{Key: "stream", Label: "Live stream", Score: streamScore, Max: 20, Detail: streamDetail})

	// Recent activity log for the device's last user (20). The activity log
	// carries no device id, so this signal is user-scoped by design (docs/17).
	activityScore := 0
	activityDetail := fmt.Sprintf("no activity-log entries for the last user in %d day(s)", activityDays)
	if recentCount > 0 {
		if !recentAt.IsZero() && now.Sub(recentAt) <= 24*time.Hour {
			activityScore = 20
			activityDetail = fmt.Sprintf("%d activity-log entr(ies) for the last user within 24 h", recentCount)
		} else {
			activityScore = 12
			activityDetail = fmt.Sprintf("%d activity-log entr(ies) for the last user in %d day(s)", recentCount, activityDays)
		}
	}
	components = append(components, deviceHealthComponentDTO{Key: "activity_log", Label: "Activity log", Score: activityScore, Max: 20, Detail: activityDetail})

	// Identity metadata (10).
	metaScore, fields := 0, 0
	if strings.TrimSpace(name) != "" {
		metaScore += 3
		fields++
	}
	if strings.TrimSpace(appName) != "" {
		metaScore += 3
		fields++
	}
	if strings.TrimSpace(appVersion) != "" {
		metaScore += 2
		fields++
	}
	if strings.TrimSpace(userID) != "" && strings.TrimSpace(userName) != "" {
		metaScore += 2
		fields++
	}
	components = append(components, deviceHealthComponentDTO{
		Key: "metadata", Label: "Identity metadata", Score: metaScore, Max: 10,
		Detail: fmt.Sprintf("%d of 4 identity fields present", fields),
	})

	score := 0
	for _, c := range components {
		score += c.Score
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return deviceHealthDTO{Score: score, Components: components}
}

func (s *Server) routeAnalyticsDevices() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		limit, ferr := parseBoundedLimit(q.Get("limit"), defaultAnalyticsLiveLimit, maxAnalyticsLiveLimit, "limit")
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		activityDays, ferr := parseQueryIntRange(q.Get("activity_days"), "activity_days", defaultDeviceActivityDays, 1, maxDeviceActivityDays)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		ctx := r.Context()
		now := s.now().UTC()

		devices, err := s.store.QueryDevices(ctx, "")
		if err != nil {
			writeInternal(w, err)
			return
		}
		sessions, err := s.store.QuerySessions(ctx)
		if err != nil {
			writeInternal(w, err)
			return
		}
		since := now.AddDate(0, 0, -activityDays)
		entries, activityEntries, err := s.store.QueryActivityEntries(ctx, storage.ActivityEntryFilter{MinDate: &since, Limit: maxDeviceActivityEntries})
		if err != nil {
			writeInternal(w, err)
			return
		}
		activityByUser := map[string]*deviceActivityAgg{}
		for _, entry := range entries {
			if entry.UserID == nil || string(*entry.UserID) == "" {
				continue
			}
			id := string(*entry.UserID)
			agg := activityByUser[id]
			if agg == nil {
				agg = &deviceActivityAgg{}
				activityByUser[id] = agg
			}
			agg.count++
			if entry.Date.After(agg.latest) {
				agg.latest = entry.Date
			}
		}

		roster := map[string]*deviceRosterEntry{}
		getEntry := func(id string) *deviceRosterEntry {
			rec := roster[id]
			if rec == nil {
				rec = &deviceRosterEntry{id: id}
				roster[id] = rec
			}
			return rec
		}
		for _, d := range devices {
			id := strings.TrimSpace(string(d.ID))
			if id == "" {
				continue
			}
			rec := getEntry(id)
			if !rec.hasDevice || d.DateLastActivity.After(rec.deviceDate) {
				rec.deviceName = strings.TrimSpace(d.Name)
				rec.deviceAppName = strings.TrimSpace(d.AppName)
				rec.deviceAppVersion = strings.TrimSpace(d.AppVersion)
				rec.deviceUserID = strings.TrimSpace(string(d.LastUserID))
				rec.deviceUserName = strings.TrimSpace(d.LastUserName)
				rec.deviceDate = d.DateLastActivity
				rec.hasDevice = true
			}
			if d.CustomName != nil && strings.TrimSpace(*d.CustomName) != "" {
				rec.customName = strings.TrimSpace(*d.CustomName)
			}
		}
		for _, sv := range sessions {
			id := strings.TrimSpace(string(sv.DeviceID))
			if id == "" {
				continue
			}
			rec := getEntry(id)
			rec.hasSession = true
			if rec.sessionDate.IsZero() || sv.LastActivityDate.After(rec.sessionDate) {
				rec.sessionName = strings.TrimSpace(sv.DeviceName)
				rec.sessionClient = strings.TrimSpace(sv.Client)
				rec.sessionAppVersion = strings.TrimSpace(sv.AppVersion)
				rec.sessionUserID = strings.TrimSpace(string(sv.UserID))
				rec.sessionUserName = strings.TrimSpace(sv.UserName)
				rec.sessionDate = sv.LastActivityDate
			}
		}

		bwSnap := s.currentBandwidthSnapshot()
		bwSessions := sortedBandwidthSessions(bwSnap.Sessions)
		for _, live := range bwSessions {
			id := strings.TrimSpace(live.DeviceID)
			if id == "" {
				continue
			}
			rec := getEntry(id)
			rec.activeStreams++
			rec.streamingBytes += live.Bytes
			rec.bitrateBPS += live.BitrateBPS
		}

		type codecAgg struct {
			row     analyticsCodecRowDTO
			devices map[string]struct{}
			items   map[string]struct{}
		}
		codecMap := map[string]*codecAgg{}
		itemCache := map[string]*storage.Item{}
		for _, live := range bwSessions {
			video, audio := "unknown", "unknown"
			itemID := strings.TrimSpace(live.ItemID)
			if itemID != "" {
				item, ok := itemCache[itemID]
				if !ok {
					if loaded, err := s.store.GetItem(ctx, storage.ItemID(itemID)); err == nil {
						item = &loaded
					}
					itemCache[itemID] = item
				}
				if item != nil {
					video, audio = sourceCodecs(*item)
				}
			}
			key := video + "\x00" + audio
			agg := codecMap[key]
			if agg == nil {
				agg = &codecAgg{
					row:     analyticsCodecRowDTO{VideoCodec: video, AudioCodec: audio},
					devices: map[string]struct{}{}, items: map[string]struct{}{},
				}
				codecMap[key] = agg
			}
			agg.row.ActiveStreams++
			if id := strings.TrimSpace(live.DeviceID); id != "" {
				agg.devices[id] = struct{}{}
			}
			if itemID != "" {
				agg.items[itemID] = struct{}{}
			}
		}
		codecRows := make([]analyticsCodecRowDTO, 0, len(codecMap))
		for _, agg := range codecMap {
			row := agg.row
			row.Devices = len(agg.devices)
			row.Items = len(agg.items)
			codecRows = append(codecRows, row)
		}
		sort.Slice(codecRows, func(i, j int) bool {
			if codecRows[i].ActiveStreams != codecRows[j].ActiveStreams {
				return codecRows[i].ActiveStreams > codecRows[j].ActiveStreams
			}
			if codecRows[i].VideoCodec != codecRows[j].VideoCodec {
				return codecRows[i].VideoCodec < codecRows[j].VideoCodec
			}
			return codecRows[i].AudioCodec < codecRows[j].AudioCodec
		})

		// Transcode hotspots are aggregated from the current scheduler
		// snapshot only (no persisted transcode history exists in Phase 2).
		transcodeSnap := s.currentTranscodeSnapshot()
		type hotspotKey struct{ reason, video, audio string }
		hotspotCounts := map[hotspotKey]int{}
		addHotspot := func(video, audio string, reasons []string) {
			v, a := normalizeCodec(video), normalizeCodec(audio)
			cleaned := make([]string, 0, len(reasons))
			seen := map[string]bool{}
			for _, reason := range reasons {
				r := strings.TrimSpace(reason)
				if r == "" || seen[r] {
					continue
				}
				seen[r] = true
				cleaned = append(cleaned, r)
			}
			if len(cleaned) == 0 {
				cleaned = []string{"unspecified"}
			}
			for _, reason := range cleaned {
				hotspotCounts[hotspotKey{reason: reason, video: v, audio: a}]++
			}
		}
		for _, job := range transcodeSnap.Jobs {
			addHotspot(job.VideoCodec, job.AudioCodec, job.TranscodeReasons)
		}
		for _, job := range transcodeSnap.Queued {
			addHotspot(job.VideoCodec, job.AudioCodec, job.TranscodeReasons)
		}
		hotspots := make([]analyticsTranscodeHotspotDTO, 0, len(hotspotCounts))
		for key, count := range hotspotCounts {
			hotspots = append(hotspots, analyticsTranscodeHotspotDTO{
				Reason: key.reason, VideoCodec: key.video, AudioCodec: key.audio, Jobs: count,
			})
		}
		sort.Slice(hotspots, func(i, j int) bool {
			if hotspots[i].Jobs != hotspots[j].Jobs {
				return hotspots[i].Jobs > hotspots[j].Jobs
			}
			if hotspots[i].Reason != hotspots[j].Reason {
				return hotspots[i].Reason < hotspots[j].Reason
			}
			if hotspots[i].VideoCodec != hotspots[j].VideoCodec {
				return hotspots[i].VideoCodec < hotspots[j].VideoCodec
			}
			return hotspots[i].AudioCodec < hotspots[j].AudioCodec
		})

		allDevices := make([]analyticsDeviceDTO, 0, len(roster))
		type platformAgg struct{ devices, sessions, activeStreams int }
		platformMap := map[string]*platformAgg{}
		for _, rec := range roster {
			name := rec.customName
			if name == "" {
				name = rec.sessionName
			}
			if name == "" {
				name = rec.deviceName
			}
			client := rec.sessionClient
			if client == "" {
				client = rec.deviceAppName
			}
			appVersion := rec.sessionAppVersion
			if appVersion == "" {
				appVersion = rec.deviceAppVersion
			}
			platform := client
			if platform == "" {
				platform = "unknown"
			}
			userID := rec.sessionUserID
			if userID == "" {
				userID = rec.deviceUserID
			}
			userName := rec.sessionUserName
			if userName == "" {
				userName = rec.deviceUserName
			}
			lastActivity := rec.deviceDate
			if rec.sessionDate.After(lastActivity) {
				lastActivity = rec.sessionDate
			}
			var lastPtr *time.Time
			if !lastActivity.IsZero() {
				t := lastActivity.UTC()
				lastPtr = &t
			}
			recent := activityByUser[userID]
			recentCount := 0
			recentLatest := time.Time{}
			var recentPtr *time.Time
			if recent != nil {
				recentCount = recent.count
				recentLatest = recent.latest
				if !recent.latest.IsZero() {
					t := recent.latest.UTC()
					recentPtr = &t
				}
			}
			hasActive := rec.activeStreams > 0
			health := computeDeviceHealth(now, lastActivity, rec.hasSession, hasActive, rec.activeStreams, rec.bitrateBPS, recentCount, recentLatest, activityDays, name, client, appVersion, userID, userName)
			dev := analyticsDeviceDTO{
				DeviceID: rec.id, Name: name, AppName: client, AppVersion: appVersion, Client: client, Platform: platform,
				LastUserID: userID, LastUserName: userName, LastActivity: lastPtr, HasSession: rec.hasSession,
				ActiveStreams: rec.activeStreams, StreamingBytes: rec.streamingBytes, BitrateBPS: rec.bitrateBPS,
				RecentActivityCount: recentCount, RecentActivityAt: recentPtr, HealthScore: health.Score, Health: health,
			}
			allDevices = append(allDevices, dev)
			pagg := platformMap[platform]
			if pagg == nil {
				pagg = &platformAgg{}
				platformMap[platform] = pagg
			}
			pagg.devices++
			if rec.hasSession {
				pagg.sessions++
			}
			pagg.activeStreams += rec.activeStreams
		}
		sort.Slice(allDevices, func(i, j int) bool {
			if allDevices[i].HealthScore != allDevices[j].HealthScore {
				return allDevices[i].HealthScore > allDevices[j].HealthScore
			}
			ti, tj := time.Time{}, time.Time{}
			if allDevices[i].LastActivity != nil {
				ti = *allDevices[i].LastActivity
			}
			if allDevices[j].LastActivity != nil {
				tj = *allDevices[j].LastActivity
			}
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return allDevices[i].DeviceID < allDevices[j].DeviceID
		})
		platforms := make([]analyticsPlatformCountDTO, 0, len(platformMap))
		for platform, agg := range platformMap {
			platforms = append(platforms, analyticsPlatformCountDTO{
				Platform: platform, Devices: agg.devices, Sessions: agg.sessions, ActiveStreams: agg.activeStreams,
			})
		}
		sort.Slice(platforms, func(i, j int) bool {
			if platforms[i].Devices != platforms[j].Devices {
				return platforms[i].Devices > platforms[j].Devices
			}
			return platforms[i].Platform < platforms[j].Platform
		})

		total := len(allDevices)
		truncated := false
		if len(allDevices) > limit {
			allDevices = allDevices[:limit]
			truncated = true
		}
		if len(platforms) > limit {
			platforms = platforms[:limit]
			truncated = true
		}
		if len(codecRows) > limit {
			codecRows = codecRows[:limit]
			truncated = true
		}
		if len(hotspots) > limit {
			hotspots = hotspots[:limit]
			truncated = true
		}
		dto := analyticsDevicesDTO{
			GeneratedAt: now, ActivityDays: activityDays, ActivityEntries: activityEntries,
			Total: total, Truncated: truncated, Devices: allDevices, Platforms: platforms,
			CodecMatrix: codecRows, TranscodeHotspots: hotspots,
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}

// --- alerts route ---

type alertThresholdsDTO struct {
	MaxQueue      int     `json:"max_queue"`
	FailureRatio  float64 `json:"failure_ratio"`
	WaitP95MS     int     `json:"wait_p95_ms"`
	CapacityPct   float64 `json:"capacity_pct"`
	InvalidEvents int     `json:"invalid_events"`
}

type analyticsAlertDTO struct {
	Code      string  `json:"code"`
	Severity  string  `json:"severity"`
	Message   string  `json:"message"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
	Unit      string  `json:"unit"`
}

type analyticsAlertsDTO struct {
	GeneratedAt time.Time           `json:"generated_at"`
	Thresholds  alertThresholdsDTO  `json:"thresholds"`
	Alerts      []analyticsAlertDTO `json:"alerts"`
}

func roundAlertValue(v float64, places int) float64 {
	pow := math.Pow10(places)
	return math.Round(v*pow) / pow
}

// histogramPercentile estimates a percentile from the recorder's fixed
// buckets: it returns the upper bound of the bucket where the cumulative
// count reaches p, or the mean for the +Inf overflow bucket. The estimate is
// coarse by construction and documented as such (docs/17).
func histogramPercentile(h telemetry.HistogramSnapshot, p float64) (float64, bool) {
	if h.Count == 0 {
		return 0, false
	}
	target := uint64(math.Ceil(float64(h.Count) * p))
	if target == 0 {
		target = 1
	}
	var cum uint64
	for i, count := range h.Counts {
		cum += count
		if cum < target {
			continue
		}
		if i < len(h.Buckets) {
			return h.Buckets[i], true
		}
		if h.Count > 0 {
			mean := h.Sum / float64(h.Count)
			if len(h.Buckets) > 0 && mean < h.Buckets[len(h.Buckets)-1] {
				mean = h.Buckets[len(h.Buckets)-1]
			}
			return mean, true
		}
		return h.Sum / float64(h.Count), true
	}
	if len(h.Buckets) > 0 {
		return h.Buckets[len(h.Buckets)-1], true
	}
	return h.Sum / float64(h.Count), true
}

func (s *Server) routeAnalyticsAlerts() *route {
	return &route{scope: scopes.SystemRead, handler: func(w http.ResponseWriter, r *http.Request, _ *principal, _ storage.NativeKeyID) {
		s.recordAnalyticsRead()
		q := r.URL.Query()
		maxQueue, ferr := parseQueryIntRange(q.Get("max_queue"), "max_queue", defaultAlertMaxQueue, 0, maxAlertMaxQueue)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		failureRatio, ferr := parseQueryFloatRange(q.Get("failure_ratio"), "failure_ratio", defaultAlertFailureRatio, 0, 1)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		waitP95, ferr := parseQueryIntRange(q.Get("wait_p95_ms"), "wait_p95_ms", defaultAlertWaitP95MS, 0, maxAlertWaitP95MS)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		capacityPct, ferr := parseQueryFloatRange(q.Get("capacity_pct"), "capacity_pct", defaultAlertCapacityPct, 0, 100)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}
		invalidEvents, ferr := parseQueryIntRange(q.Get("invalid_events"), "invalid_events", defaultAlertInvalidEvents, 0, maxAlertInvalidEvents)
		if ferr != nil {
			writeValidation(w, http.StatusBadRequest, *ferr)
			return
		}

		now := s.now().UTC()
		tele := s.telemetry.Snapshot()
		sched := s.currentTranscodeSnapshot()
		alerts := []analyticsAlertDTO{}

		invalid := int64(tele.Invalid)
		if invalid > int64(invalidEvents) {
			alerts = append(alerts, analyticsAlertDTO{
				Code: "telemetry_invalid_events", Severity: "warning",
				Message: fmt.Sprintf("%d invalid telemetry call(s) were rejected (threshold %d).", invalid, invalidEvents),
				Value:   float64(invalid), Threshold: float64(invalidEvents), Unit: "events",
			})
		}

		queued := sched.Summary.Queued
		if queued > maxQueue {
			alerts = append(alerts, analyticsAlertDTO{
				Code: "transcode_queue_depth", Severity: "warning",
				Message: fmt.Sprintf("%d transcode job(s) are waiting in the admission queue (threshold %d).", queued, maxQueue),
				Value:   float64(queued), Threshold: float64(maxQueue), Unit: "jobs",
			})
		}

		finished := tele.EventCounts[string(telemetry.EventTranscodeFinished)]
		failed := tele.EventCounts[string(telemetry.EventTranscodeFailed)]
		if failed+finished > 0 {
			ratio := roundAlertValue(float64(failed)/float64(failed+finished), 4)
			if ratio > failureRatio {
				alerts = append(alerts, analyticsAlertDTO{
					Code: "transcode_failure_ratio", Severity: "warning",
					Message: fmt.Sprintf("%d failure(s) of %d completed job(s) (ratio %.4g, threshold %.4g).", failed, failed+finished, ratio, failureRatio),
					Value:   ratio, Threshold: failureRatio, Unit: "ratio",
				})
			}
		}

		if h, ok := tele.Histograms[string(telemetry.MetricTranscodeWaitMS)]; ok {
			if p95, valid := histogramPercentile(h, 0.95); valid {
				p95 = roundAlertValue(p95, 2)
				if p95 > float64(waitP95) {
					alerts = append(alerts, analyticsAlertDTO{
						Code: "transcode_wait_p95", Severity: "warning",
						Message: fmt.Sprintf("Admission wait p95 estimate is %.2f ms (threshold %d ms).", p95, waitP95),
						Value:   p95, Threshold: float64(waitP95), Unit: "ms",
					})
				}
			}
		}

		// Capacity utilization is the larger of total reserved CPU percentage
		// and total reserved GPU percentage across workers that advertise a
		// positive capacity in that dimension. Unlimited (negative) or zero
		// capacities are ignored; snapshots with no positive capacity produce
		// no capacity alert.
		var cpuCap, cpuUsed, gpuCap, gpuUsed int
		for _, worker := range sched.Workers {
			if worker.Capacity.CPU > 0 {
				cpuCap += worker.Capacity.CPU
				cpuUsed += worker.Reserved.CPU
			}
			if worker.Capacity.GPU > 0 {
				gpuCap += worker.Capacity.GPU
				gpuUsed += worker.Reserved.GPU
			}
		}
		capacityValue := -1.0
		if cpuCap > 0 {
			capacityValue = float64(cpuUsed) * 100 / float64(cpuCap)
		}
		if gpuCap > 0 {
			gpuPct := float64(gpuUsed) * 100 / float64(gpuCap)
			if gpuPct > capacityValue {
				capacityValue = gpuPct
			}
		}
		if capacityValue >= 0 {
			capacityValue = roundAlertValue(capacityValue, 2)
			if capacityValue > capacityPct {
				alerts = append(alerts, analyticsAlertDTO{
					Code: "transcode_capacity_utilization", Severity: "warning",
					Message: fmt.Sprintf("Transcode worker capacity is %.2f%% reserved (threshold %.2f%%).", capacityValue, capacityPct),
					Value:   capacityValue, Threshold: capacityPct, Unit: "percent",
				})
			}
		}

		pending := sched.Summary.Running + sched.Summary.Starting + sched.Summary.Queued
		if sched.Summary.Workers == 0 && pending > 0 {
			alerts = append(alerts, analyticsAlertDTO{
				Code: "transcode_no_workers", Severity: "critical",
				Message: fmt.Sprintf("%d transcode job(s) are pending with no worker configured.", pending),
				Value:   float64(pending), Threshold: 0, Unit: "jobs",
			})
		}

		sort.SliceStable(alerts, func(i, j int) bool { return alerts[i].Code < alerts[j].Code })
		dto := analyticsAlertsDTO{
			GeneratedAt: now,
			Thresholds: alertThresholdsDTO{
				MaxQueue: maxQueue, FailureRatio: failureRatio, WaitP95MS: waitP95,
				CapacityPct: capacityPct, InvalidEvents: invalidEvents,
			},
			Alerts: alerts,
		}
		writeJSON(w, http.StatusOK, dto)
	}}
}
