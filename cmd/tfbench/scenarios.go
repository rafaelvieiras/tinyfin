package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/deviceprofile"
)

// playbackResponse is the subset of PlaybackInfoResponse the harness reads.
type playbackResponse struct {
	MediaSources  []mediaSource `json:"MediaSources"`
	PlaySessionID string        `json:"PlaySessionId"`
	ErrorCode     string        `json:"ErrorCode"`
}

type mediaSource struct {
	ID                     string `json:"Id"`
	Container              string `json:"Container"`
	SupportsDirectPlay     bool   `json:"SupportsDirectPlay"`
	SupportsTranscoding    bool   `json:"SupportsTranscoding"`
	TranscodingURL         string `json:"TranscodingUrl"`
	TranscodingContainer   string `json:"TranscodingContainer"`
	TranscodingSubProtocol string `json:"TranscodingSubProtocol"`
}

type hlsSession struct {
	mediaSource   mediaSource
	playSessionID string
	masterURL     string
	playlistURL   string
	segments      []string
}

type hlsOpenOptions struct {
	itemKey             string
	profile             deviceprofile.DeviceProfile
	audioIndex          *int
	labelPrefix         string
	playSessionOverride string
}

func videoProfile(dpContainer, dpVideo, dpAudio, targetVideo string, segmentLength int) deviceprofile.DeviceProfile {
	return deviceprofile.DeviceProfile{
		Name: "Tfbench",
		DirectPlayProfiles: []deviceprofile.DirectPlayProfile{{
			Container:  dpContainer,
			AudioCodec: dpAudio,
			VideoCodec: dpVideo,
			Type:       "Video",
		}},
		TranscodingProfiles: []deviceprofile.TranscodingProfile{{
			Container:           "ts",
			Type:                "Video",
			VideoCodec:          targetVideo,
			AudioCodec:          "aac",
			Protocol:            "hls",
			Context:             "Streaming",
			SegmentLength:       segmentLength,
			BreakOnNonKeyFrames: true,
		}},
	}
}

func audioProfile() deviceprofile.DeviceProfile {
	return deviceprofile.DeviceProfile{
		Name: "Tfbench Audio",
		DirectPlayProfiles: []deviceprofile.DirectPlayProfile{{
			Container:  "mp3",
			AudioCodec: "mp3",
			Type:       "Audio",
		}},
		TranscodingProfiles: []deviceprofile.TranscodingProfile{{
			Container:  "ts",
			Type:       "Audio",
			AudioCodec: "aac",
			Protocol:   "hls",
			Context:    "Streaming",
		}},
	}
}

func (sc *scenarioContext) playbackInfo(ctx context.Context, c *benchClient, itemKey string, profile deviceprofile.DeviceProfile, audioIndex *int, labelPrefix string) (mediaSource, string, error) {
	body := struct {
		DeviceProfile    deviceprofile.DeviceProfile `json:"DeviceProfile"`
		MediaSourceID    string                      `json:"MediaSourceId"`
		AudioStreamIndex *int                        `json:"AudioStreamIndex,omitempty"`
	}{
		DeviceProfile:    profile,
		MediaSourceID:    string(benchItemID(itemKey)),
		AudioStreamIndex: audioIndex,
	}
	data, err := json.Marshal(body)
	if err != nil {
		return mediaSource{}, "", err
	}
	label := "playback-info"
	if labelPrefix != "" {
		label = labelPrefix + "-playback-info"
	}
	target := "/Items/" + string(benchItemID(itemKey)) + "/PlaybackInfo"
	resp, err := c.do(ctx, http.MethodPost, target, data, label, "playback_info", true)
	if err != nil {
		return mediaSource{}, "", err
	}
	if resp.Status != http.StatusOK {
		return mediaSource{}, "", fmt.Errorf("playback info returned HTTP %d", resp.Status)
	}
	var out playbackResponse
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return mediaSource{}, "", fmt.Errorf("decode playback info: %w", err)
	}
	if out.ErrorCode != "" {
		return mediaSource{}, "", fmt.Errorf("playback info error code: %s", out.ErrorCode)
	}
	if len(out.MediaSources) == 0 {
		return mediaSource{}, "", fmt.Errorf("playback info returned no media source")
	}
	return out.MediaSources[0], out.PlaySessionID, nil
}

func (sc *scenarioContext) openHLS(ctx context.Context, c *benchClient, opts hlsOpenOptions) (*hlsSession, error) {
	ms, psID, err := sc.playbackInfo(ctx, c, opts.itemKey, opts.profile, opts.audioIndex, opts.labelPrefix)
	if err != nil {
		return nil, err
	}
	if ms.TranscodingURL == "" {
		return nil, fmt.Errorf("playback info offered direct play instead of HLS")
	}
	if opts.playSessionOverride != "" {
		ms.TranscodingURL = replaceQueryParam(ms.TranscodingURL, "PlaySessionId", opts.playSessionOverride)
		psID = opts.playSessionOverride
	}
	masterURL, err := resolveURL(c.baseURL, ms.TranscodingURL)
	if err != nil {
		return nil, err
	}
	labelMaster := "master"
	labelPlaylist := "playlist"
	if opts.labelPrefix != "" {
		labelMaster = opts.labelPrefix + "-master"
		labelPlaylist = opts.labelPrefix + "-playlist"
	}
	masterResp, err := c.do(ctx, http.MethodGet, masterURL, nil, labelMaster, "master", true)
	if err != nil {
		return nil, err
	}
	if masterResp.Status != http.StatusOK {
		return nil, fmt.Errorf("master playlist returned HTTP %d", masterResp.Status)
	}
	variants := parsePlaylistURIs(masterResp.Body)
	if len(variants) == 0 {
		return nil, fmt.Errorf("master playlist listed no variant")
	}
	playlistURL, err := resolveURL(masterURL, variants[0])
	if err != nil {
		return nil, err
	}
	playlistResp, err := c.do(ctx, http.MethodGet, playlistURL, nil, labelPlaylist, "playlist", true)
	if err != nil {
		return nil, err
	}
	if playlistResp.Status != http.StatusOK {
		return nil, fmt.Errorf("media playlist returned HTTP %d", playlistResp.Status)
	}
	uris := parsePlaylistURIs(playlistResp.Body)
	if len(uris) == 0 {
		return nil, fmt.Errorf("media playlist listed no segment")
	}
	segments := make([]string, 0, len(uris))
	for _, ref := range uris {
		segURL, err := resolveURL(playlistURL, ref)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segURL)
	}
	if sc.res.Metrics.TimeToFirstPlaylistMs == nil {
		sc.res.Metrics.TimeToFirstPlaylistMs = msPtr(nonNegative(playlistResp.CompletedAt.Sub(sc.phaseStart)))
	}
	return &hlsSession{
		mediaSource:   ms,
		playSessionID: psID,
		masterURL:     masterURL,
		playlistURL:   playlistURL,
		segments:      segments,
	}, nil
}

func (sc *scenarioContext) fetchSegment(ctx context.Context, c *benchClient, hls *hlsSession, index int, label string) (*httpResponse, error) {
	if index < 0 || index >= len(hls.segments) {
		return nil, fmt.Errorf("segment index %d out of range (%d segments)", index, len(hls.segments))
	}
	resp, err := c.do(ctx, http.MethodGet, hls.segments[index], nil, label, "segment", true)
	if err != nil {
		return nil, err
	}
	if resp.Status == http.StatusOK {
		sc.segmentDurations = append(sc.segmentDurations, resp.Duration)
		if index == 0 && sc.res.Metrics.TimeToFirstSegmentMs == nil {
			sc.res.Metrics.TimeToFirstSegmentMs = msPtr(nonNegative(resp.CompletedAt.Sub(sc.phaseStart)))
		}
	}
	return resp, nil
}

func nonNegative(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}

// finalizeSegmentMetrics fills the segment latency distribution from every
// successful segment request recorded during the scenario.
func (sc *scenarioContext) finalizeSegmentMetrics() {
	if len(sc.segmentDurations) == 0 || sc.res.Metrics.SegmentLatencyMs != nil {
		return
	}
	sc.res.Metrics.SegmentLatencyMs = summarizeDurations(sc.segmentDurations)
	if len(sc.segmentDurations) > 1 {
		if v, ok := medianDuration(sc.segmentDurations[1:]); ok {
			sc.res.Metrics.SteadyStateSegmentMs = &v
		}
	}
}

// replaceQueryParam returns rawPath with query key set to value. The path may
// still carry an embedded ApiKey query token; that value is preserved and
// never logged.
func replaceQueryParam(rawPath, key, value string) string {
	u, err := url.Parse(rawPath)
	if err != nil {
		return rawPath
	}
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}

func (sc *scenarioContext) runHLSPlayback(ctx context.Context, c *benchClient, opts hlsOpenOptions, maxSegments int) (*hlsSession, error) {
	hls, err := sc.openHLS(ctx, c, opts)
	if err != nil {
		return nil, err
	}
	sc.trackSession(c, hls.playSessionID)
	limit := len(hls.segments)
	if maxSegments > 0 && limit > maxSegments {
		limit = maxSegments
	}
	if limit <= 0 {
		return nil, fmt.Errorf("no segments to fetch")
	}
	for i := 0; i < limit; i++ {
		label := "segment-" + strconv.Itoa(i)
		resp, err := sc.fetchSegment(ctx, c, hls, i, label)
		if err != nil {
			return nil, err
		}
		if resp.Status != http.StatusOK {
			return nil, fmt.Errorf("segment %d returned HTTP %d", i, resp.Status)
		}
	}
	sc.stats.noteAdmission()
	return hls, nil
}

func (sc *scenarioContext) maxSegmentsForScenario() int {
	return sc.b.cfg.maxSegments
}

func directPlayScenario() scenarioDef {
	return scenarioDef{
		Name:        "direct-play",
		Description: "Direct Play byte stream of a synthetic H.264/AAC MP4",
		Config: scenarioConfig{
			APIArgs: []string{"-transcode-max-per-user=-1"},
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			ms, _, err := sc.playbackInfo(ctx, sc.clientA, "direct-play", profile, nil, "")
			if err != nil {
				return err
			}
			sc.addInvariant("direct-play-offered", ms.SupportsDirectPlay && ms.TranscodingURL == "",
				fmt.Sprintf("supportsDirectPlay=%t transcodingUrlSet=%t", ms.SupportsDirectPlay, ms.TranscodingURL != ""))
			if !ms.SupportsDirectPlay {
				return fmt.Errorf("playback info did not offer direct play")
			}
			itemID := benchItemID("direct-play")
			target := "/Videos/" + string(itemID) + "/stream?static=true&MediaSourceId=" + string(itemID) + "&DeviceId=" + sc.clientA.deviceID
			resp, err := sc.clientA.do(ctx, http.MethodGet, target, nil, "stream", "stream", true)
			if err != nil {
				return err
			}
			if resp.Status != http.StatusOK && resp.Status != http.StatusPartialContent {
				return fmt.Errorf("direct stream returned HTTP %d", resp.Status)
			}
			firstByte := resp.FirstByteAt
			if firstByte.IsZero() {
				firstByte = resp.CompletedAt
			}
			sc.res.Metrics.TimeToFirstByteMs = msPtr(firstByte.Sub(sc.phaseStart))
			expected := sc.b.fixtures["direct"].Size
			sc.addInvariant("full-file-served", resp.Bytes == expected, fmt.Sprintf("%d of %d bytes", resp.Bytes, expected))
			return nil
		},
		PostInvariants: func(sc *scenarioContext) {
			if !sc.proc.Available {
				sc.addInvariant("no-ffmpeg-started", true, "process metrics unavailable on this platform")
				return
			}
			sc.addInvariant("no-ffmpeg-started", sc.proc.MaxConcurrentFFmpeg == 0 && !sc.proc.SeenAPIFfmpeg && !sc.proc.SeenWorkerFfmpeg,
				fmt.Sprintf("maxConcurrentFFmpeg=%d", sc.proc.MaxConcurrentFFmpeg))
		},
	}
}

func hlsPlaybackScenario(name, desc, itemKey string, profile deviceprofile.DeviceProfile, expectedMode string, requiresHEVC bool, maxSegments int, shutdownCleanup bool) scenarioDef {
	return scenarioDef{
		Name:         name,
		Description:  desc,
		RequiresHEVC: requiresHEVC,
		Config: scenarioConfig{
			APIArgs:         []string{"-transcode-max-per-user=-1"},
			ExpectedMode:    expectedMode,
			ShutdownCleanup: shutdownCleanup,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			_, err := sc.runHLSPlayback(ctx, sc.clientA, hlsOpenOptions{
				itemKey: itemKey,
				profile: profile,
			}, maxSegments)
			return err
		},
	}
}

func schedulerFairnessScenario() scenarioDef {
	return scenarioDef{
		Name:        "scheduler-fairness",
		Description: "Capacity 1 with queued jobs from two owners: round-robin fairness",
		NeedsUserB:  true,
		Config: scenarioConfig{
			APIArgs: []string{
				"-transcode-capacity-cpu=1",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=-1",
				"-transcode-queue-timeout=15s",
			},
			ExpectedMode: "transcode-h264",
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			open := func(c *benchClient, prefix string) (*hlsSession, error) {
				return sc.openHLS(ctx, c, hlsOpenOptions{itemKey: "long", profile: profile, labelPrefix: prefix})
			}
			hA1, err := open(sc.clientA, "a1")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hA1.playSessionID)
			resp0, err := sc.fetchSegment(ctx, sc.clientA, hA1, 0, "a1-segment-0")
			if err != nil {
				return err
			}
			if resp0.Status != http.StatusOK {
				return fmt.Errorf("initial admission returned HTTP %d", resp0.Status)
			}
			sc.stats.noteAdmission()

			hA2, err := open(sc.clientA, "a2")
			if err != nil {
				return err
			}
			hA3, err := open(sc.clientA, "a3")
			if err != nil {
				return err
			}
			hB1, err := open(sc.clientB, "b1")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hA2.playSessionID)
			sc.trackSession(sc.clientA, hA3.playSessionID)
			sc.trackSession(sc.clientB, hB1.playSessionID)

			type segmented struct {
				label string
				resp  *httpResponse
				err   error
			}
			ch := make(chan segmented, 3)
			launch := func(delay time.Duration, label string, c *benchClient, h *hlsSession) {
				go func() {
					select {
					case <-ctx.Done():
						ch <- segmented{label: label, err: ctx.Err()}
						return
					case <-time.After(delay):
					}
					resp, err := sc.fetchSegment(ctx, c, h, 0, label)
					ch <- segmented{label: label, resp: resp, err: err}
				}()
			}
			launch(80*time.Millisecond, "a2", sc.clientA, hA2)
			launch(160*time.Millisecond, "a3", sc.clientA, hA3)
			launch(240*time.Millisecond, "b1", sc.clientB, hB1)

			var order []string
			var firstErr error
			for i := 0; i < 3; i++ {
				r := <-ch
				if r.err != nil {
					if firstErr == nil {
						firstErr = r.err
					}
					continue
				}
				if r.resp.Status != http.StatusOK {
					if firstErr == nil {
						firstErr = fmt.Errorf("queued request %s returned HTTP %d", r.label, r.resp.Status)
					}
					continue
				}
				sc.stats.noteAdmission()
				sc.stats.noteQueuedWait(r.resp.Duration)
				order = append(order, r.label)
			}
			wantOrder := "a2,b1,a3"
			gotOrder := strings.Join(order, ",")
			sc.addInvariant("round-robin-admission-order", gotOrder == wantOrder,
				fmt.Sprintf("observed %s, expected %s", gotOrder, wantOrder))
			if firstErr != nil {
				return firstErr
			}
			return nil
		},
	}
}

func schedulerQuotaScenario() scenarioDef {
	return scenarioDef{
		Name:        "scheduler-quota",
		Description: "Per-user running quota rejects a second same-user job while another user is admitted",
		NeedsUserB:  true,
		Config: scenarioConfig{
			APIArgs: []string{
				"-transcode-capacity-cpu=4",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=1",
				"-transcode-queue-timeout=300ms",
			},
			ExpectedMode: "transcode-h264",
			Expected503:  1,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			open := func(c *benchClient, prefix string) (*hlsSession, error) {
				return sc.openHLS(ctx, c, hlsOpenOptions{itemKey: "long", profile: profile, labelPrefix: prefix})
			}
			hA1, err := open(sc.clientA, "a1")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hA1.playSessionID)
			respA1, err := sc.fetchSegment(ctx, sc.clientA, hA1, 0, "a1-segment-0")
			if err != nil {
				return err
			}
			if respA1.Status != http.StatusOK {
				return fmt.Errorf("first job returned HTTP %d", respA1.Status)
			}
			sc.stats.noteAdmission()

			hB1, err := open(sc.clientB, "b1")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientB, hB1.playSessionID)
			respB1, err := sc.fetchSegment(ctx, sc.clientB, hB1, 0, "b1-segment-0")
			if err != nil {
				return err
			}
			sc.addInvariant("other-user-admitted", respB1.Status == http.StatusOK, fmt.Sprintf("status %d", respB1.Status))
			if respB1.Status == http.StatusOK {
				sc.stats.noteAdmission()
			}

			hA2, err := open(sc.clientA, "a2")
			if err != nil {
				return err
			}
			respA2, err := sc.fetchSegment(ctx, sc.clientA, hA2, 0, "a2-segment-0")
			if err != nil {
				return err
			}
			sc.stats.noteQueuedWait(respA2.Duration)
			sc.addInvariant("second-same-user-quota-503", respA2.Status == http.StatusServiceUnavailable, fmt.Sprintf("status %d", respA2.Status))
			if respA2.Status == http.StatusOK {
				sc.trackSession(sc.clientA, hA2.playSessionID)
			}

			// Releasing the first user's only job must free the quota.
			stopResp, err := sc.stopSession(ctx, sc.clientA, hA1.playSessionID, "stop-a1", true)
			if err != nil {
				return err
			}
			if stopResp.Status != http.StatusNoContent {
				return fmt.Errorf("stop first job returned HTTP %d", stopResp.Status)
			}
			hA3, err := open(sc.clientA, "a3")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hA3.playSessionID)
			respA3, err := sc.fetchSegment(ctx, sc.clientA, hA3, 0, "a3-segment-0")
			if err != nil {
				return err
			}
			admitted := respA3.Status == http.StatusOK
			if admitted {
				sc.stats.noteAdmission()
			}
			sc.addInvariant("quota-released-after-stop", admitted, fmt.Sprintf("status %d", respA3.Status))
			return nil
		},
	}
}

func schedulerTimeoutScenario() scenarioDef {
	return scenarioDef{
		Name:        "scheduler-timeout-503",
		Description: "Capacity 1 with a short queue timeout returns 503 without evicting the active job",
		NeedsUserB:  true,
		Config: scenarioConfig{
			APIArgs: []string{
				"-transcode-capacity-cpu=1",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=-1",
				"-transcode-queue-timeout=300ms",
			},
			ExpectedMode: "transcode-h264",
			Expected503:  1,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			open := func(c *benchClient, prefix string) (*hlsSession, error) {
				return sc.openHLS(ctx, c, hlsOpenOptions{itemKey: "long", profile: profile, labelPrefix: prefix})
			}
			hA1, err := open(sc.clientA, "a1")
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hA1.playSessionID)
			respA1, err := sc.fetchSegment(ctx, sc.clientA, hA1, 0, "a1-segment-0")
			if err != nil {
				return err
			}
			if respA1.Status != http.StatusOK {
				return fmt.Errorf("active job returned HTTP %d", respA1.Status)
			}
			sc.stats.noteAdmission()

			hB1, err := open(sc.clientB, "b1")
			if err != nil {
				return err
			}
			respB1, err := sc.fetchSegment(ctx, sc.clientB, hB1, 0, "b1-segment-0")
			if err != nil {
				return err
			}
			sc.stats.noteQueuedWait(respB1.Duration)
			sc.addInvariant("queued-request-503", respB1.Status == http.StatusServiceUnavailable, fmt.Sprintf("status %d", respB1.Status))
			if respB1.Status == http.StatusOK {
				sc.trackSession(sc.clientB, hB1.playSessionID)
			}
			sc.addInvariant("queue-wait-bounded", respB1.Duration >= 150*time.Millisecond && respB1.Duration <= 2*time.Second,
				fmt.Sprintf("%.0fms", msFloat(respB1.Duration)))

			// The admitted job must survive the rejected request.
			respNext, err := sc.fetchSegment(ctx, sc.clientA, hA1, 1, "a1-segment-1")
			if err != nil {
				return err
			}
			sc.addInvariant("active-stream-continues", respNext.Status == http.StatusOK, fmt.Sprintf("status %d", respNext.Status))
			return nil
		},
	}
}

func zappingScenario() scenarioDef {
	return scenarioDef{
		Name:        "zapping-12",
		Description: "12 rapid track switches on one play session under capacity 1",
		Config: scenarioConfig{
			APIArgs: []string{
				"-transcode-capacity-cpu=1",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=-1",
				"-transcode-queue-timeout=5s",
			},
			ExpectedMode: "transcode-h264",
			Expected503:  0,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			audio1, audio2 := 1, 2
			first, err := sc.openHLS(ctx, sc.clientA, hlsOpenOptions{
				itemKey: "long", profile: profile, audioIndex: &audio1, labelPrefix: "zap-1",
			})
			if err != nil {
				return err
			}
			sessionID := first.playSessionID
			sc.trackSession(sc.clientA, sessionID)
			successes := 0
			for i := 0; i < 12; i++ {
				var hls *hlsSession
				if i == 0 {
					hls = first
				} else {
					idx := &audio1
					if i%2 == 1 {
						idx = &audio2
					}
					hls, err = sc.openHLS(ctx, sc.clientA, hlsOpenOptions{
						itemKey: "long", profile: profile, audioIndex: idx,
						labelPrefix: fmt.Sprintf("zap-%d", i+1), playSessionOverride: sessionID,
					})
					if err != nil {
						return err
					}
				}
				resp, err := sc.fetchSegment(ctx, sc.clientA, hls, 0, fmt.Sprintf("zap-%d-segment-0", i+1))
				if err != nil {
					return err
				}
				if resp.Status == http.StatusOK {
					successes++
					sc.stats.noteAdmission()
				}
			}
			sc.addInvariant("all-12-switches-succeeded", successes == 12, fmt.Sprintf("%d of 12 succeeded", successes))
			return nil
		},
		PostInvariants: func(sc *scenarioContext) {
			if !sc.proc.Available {
				return
			}
			// Capacity 1 means at most one admitted job; allow one transient
			// still-exiting process while the old job is being killed.
			sc.addInvariant("no-ffmpeg-stacking", sc.proc.MaxConcurrentFFmpeg <= 2,
				fmt.Sprintf("max concurrent ffmpeg: %d", sc.proc.MaxConcurrentFFmpeg))
		},
	}
}

func stopCleanupScenario() scenarioDef {
	return scenarioDef{
		Name:        "stop-cleanup",
		Description: "DELETE /Videos/ActiveEncodings stops a running transcode and removes its work dir",
		Config: scenarioConfig{
			APIArgs: []string{
				"-transcode-capacity-cpu=1",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=-1",
				"-transcode-queue-timeout=5s",
			},
			ExpectedMode: "transcode-h264",
			Expected503:  0,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			hls, err := sc.openHLS(ctx, sc.clientA, hlsOpenOptions{
				itemKey: "long", profile: profile, labelPrefix: "stop",
			})
			if err != nil {
				return err
			}
			sc.trackSession(sc.clientA, hls.playSessionID)
			resp, err := sc.fetchSegment(ctx, sc.clientA, hls, 0, "segment-0")
			if err != nil {
				return err
			}
			if resp.Status != http.StatusOK {
				return fmt.Errorf("start segment returned HTTP %d", resp.Status)
			}
			sc.stats.noteAdmission()
			sc.observedCommands = append(sc.observedCommands, snapshotFFmpegCommands(sc.apiDir)...)
			if runtime.GOOS == "linux" {
				// countFFmpegDescendants reads /proc directly; the monitor's
				// flags are only filled in at Stop, so sample now.
				running := countFFmpegDescendants([]int{sc.api.pid()})
				sc.addInvariant("job-running-before-stop", running > 0, fmt.Sprintf("ffmpeg processes: %d", running))
			} else {
				sc.addInvariant("job-running-before-stop", true, "process metrics unavailable on this platform")
			}
			sc.beginCleanup()
			stopResp, err := sc.stopSession(ctx, sc.clientA, hls.playSessionID, "stop-active-encodings", true)
			if err != nil {
				return err
			}
			sc.addInvariant("delete-active-encodings-204", stopResp.Status == http.StatusNoContent, fmt.Sprintf("status %d", stopResp.Status))
			return nil
		},
	}
}

func remoteWorkerScenario() scenarioDef {
	return scenarioDef{
		Name:        "remote-worker",
		Description: "Transcode over the remote worker HTTP protocol with a temporary secret",
		Config: scenarioConfig{
			Worker:     true,
			WorkerArgs: []string{"-transcode-capacity-cpu=1", "-transcode-capacity-gpu=0"},
			APIArgs: []string{
				"-transcode-capacity-cpu=1",
				"-transcode-capacity-gpu=0",
				"-transcode-max-per-user=-1",
				"-transcode-queue-timeout=5s",
			},
			ExpectedMode: "transcode-h264",
			Expected503:  0,
		},
		Run: func(ctx context.Context, sc *scenarioContext) error {
			profile := videoProfile("mp4", "h264", "aac", "h264", sc.b.cfg.segmentLength)
			_, err := sc.runHLSPlayback(ctx, sc.clientA, hlsOpenOptions{
				itemKey: "long", profile: profile,
			}, 2)
			return err
		},
		PostInvariants: func(sc *scenarioContext) {
			if !sc.proc.Available {
				sc.addInvariant("worker-ran-ffmpeg", true, "process metrics unavailable on this platform")
				return
			}
			ok := sc.proc.SeenWorkerFfmpeg && !sc.proc.SeenAPIFfmpeg
			sc.addInvariant("worker-ran-ffmpeg", ok,
				fmt.Sprintf("workerSawFfmpeg=%t apiSawFfmpeg=%t", sc.proc.SeenWorkerFfmpeg, sc.proc.SeenAPIFfmpeg))
		},
	}
}

func scenarioRegistryFor(cfg config) []scenarioDef {
	seg := cfg.segmentLength
	maxSeg := cfg.maxSegments
	return []scenarioDef{
		directPlayScenario(),
		hlsPlaybackScenario("remux", "Remux a Matroska H.264/AAC source to HLS with both streams copied",
			"remux", videoProfile("mp4", "h264", "aac", "h264", seg), "remux", false, maxSeg, false),
		hlsPlaybackScenario("direct-stream-audio", "Direct-stream a source whose H.264 picture is copied and AC-3 audio is encoded",
			"direct-stream-audio", videoProfile("mp4", "h264", "aac", "h264", seg), "direct-stream-audio", false, maxSeg, false),
		hlsPlaybackScenario("transcode-h264", "Transcode an HEVC/AAC source to H.264/AAC HLS",
			"transcode-h264", videoProfile("mp4", "h264", "aac", "h264", seg), "transcode-h264", false, maxSeg, false),
		hlsPlaybackScenario("transcode-hevc", "Transcode an H.264/AAC source to HEVC/AAC HLS",
			"transcode-hevc", videoProfile("mp4", "hevc", "aac", "hevc", seg), "transcode-hevc", true, maxSeg, false),
		hlsPlaybackScenario("audio-transcode", "Transcode a FLAC audio track to AAC HLS",
			"audio-transcode", audioProfile(), "audio-transcode", false, maxSeg, true),
		schedulerFairnessScenario(),
		schedulerQuotaScenario(),
		schedulerTimeoutScenario(),
		zappingScenario(),
		stopCleanupScenario(),
		remoteWorkerScenario(),
	}
}
