// hls.go implements the HLS half of docs/07's Remux/Direct Stream/Transcode
// ladder: docs/03's transcode worker role, wired in-process via
// internal/transcode (single-node deployment — see that package's doc
// comment for why nothing here assumes it's the only Manager instance).
// Direct Play never reaches this file at all — playback.go's
// handleVideoStream serves it directly, no subprocess involved.
package api

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/playback"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// hlsPlaylistWaitTimeout bounds how long handleHLSPlaylist blocks waiting
// for jellyfin-ffmpeg to write its first segment before giving up. A real
// client (ExoPlayer, hls.js) treats a slow-but-eventually-successful
// response the same as an instant one — there is no reason to fail fast
// here, as long as the wait has *some* bound, since an ffmpeg process that
// never produces output (bad input, missing codec) needs to eventually
// surface as an error rather than hang the request forever.
const hlsPlaylistWaitTimeout = 15 * time.Second

// segmentFilePattern matches exactly the filenames internal/transcode's
// buildArgs produces via -hls_segment_filename ("seg_%05d.<container>") —
// checked before handleVideoStream (playback.go) joins the {file} wildcard
// segment into a filesystem path, since unlike item.Path (never built from
// request input — see handleVideoStream's own doc comment on that trust
// boundary) this value comes directly off the wire.
var segmentFilePattern = regexp.MustCompile(`^seg_\d{5}\.[a-zA-Z0-9]+$`)

// hlsRequest is everything a master/main/segment request resolves to: the
// media source, the playback decision and the key of its transcode job.
type hlsRequest struct {
	item     storage.Item
	decision playback.Decision
	key      string
	req      transcode.Request
}

// resolveHLS works out what an HLS request asks for. The codecs, track
// selection and subtitle method in the query (what PlaybackInfo's
// TranscodingUrl carries) are authoritative; a bare URL falls back to the
// decision the device profile gives.
func (s *Server) resolveHLS(r *http.Request, item storage.Item) hlsRequest {
	q := hlsQuery(r)
	if v, ok := s.versionFor(r.Context(), r, item); ok {
		item = v
	}
	profile := s.resolveDeviceProfile(r)
	audioIdx := atoiPtr(q.Get("audiostreamindex"))
	subIdx := atoiPtr(q.Get("subtitlestreamindex"))
	// the track is burned in when the URL says Encode, or when the client asked
	// for it to be burned in whenever the video is transcoded
	burn := subIdx != nil && *subIdx >= 0 &&
		(strings.EqualFold(q.Get("subtitlemethod"), "Encode") || strings.EqualFold(q.Get("alwaysburninsubtitlewhentranscoding"), "true"))
	var track *transcode.Subtitle
	if burn {
		track = burnRequest(item, *subIdx)
		burn = track != nil
	}

	dec := playback.DecideWith(item, profile, playback.Options{AudioStreamIndex: audioIdx, BurnSubtitle: burn})
	if vcq, acq := q.Get("videocodec"), q.Get("audiocodec"); vcq != "" || acq != "" {
		video, audio := streamsFor(item, audioIdx)
		vc := planVideoCodec(vcq, video, q, burn)
		ac := planAudioCodec(acq, audio, q)
		dec = playback.Decision{Mode: playback.ModeTranscode, Container: hlsContainer(profile, q.Get("segmentcontainer")), VideoCodec: vc, AudioCodec: ac}
		if vc == "copy" {
			dec.Mode = playback.ModeDirectStream
		}
	} else if dec.Mode == playback.ModeNone || dec.Mode == playback.ModeDirectPlay {
		// Nothing asks for a conversion: the playlists carry the streams as they are.
		dec = playback.Decision{Mode: playback.ModeRemux, Container: hlsContainer(profile, q.Get("segmentcontainer")), VideoCodec: "copy", AudioCodec: "copy"}
	}
	if dec.Mode != playback.ModeNone && dec.Mode != playback.ModeDirectPlay {
		// The segment container is the request's when it names one: the HLS
		// routes carry no device profile (the reference reads the member off
		// the query, and a client that asks for fragmented MP4 must get it
		// whatever the profile said when the URL it was given was built).
		if c := q.Get("segmentcontainer"); c != "" {
			dec.Container = c
		} else {
			dec.Container = hlsContainer(profile, dec.Container)
		}
	}
	dec.VideoRange = playback.TargetVideoRange(item, dec.Mode)

	out := hlsRequest{item: item, decision: dec, key: hlsJobKey(item.ID, q)}
	throttleEnabled, throttleDelay := s.throttleSettings(r.Context())
	out.req = transcode.Request{
		InputPath:  mediaInput(item),
		VideoCodec: dec.VideoCodec,
		AudioCodec: dec.AudioCodec,
		Container:  dec.Container,

		VideoBitrate: numParam(q, "videobitrate"),
		AudioBitrate: numParam(q, "audiobitrate"),

		SegmentSeconds: hlsSegmentSeconds(q),
		// the decision layer says whether the delivered picture is SDR; a
		// re-encode of an HDR source for it is tone mapped when the operator
		// enabled that (issue #85)
		VideoTargetSDR: dec.VideoRange == "SDR",
		// the reference suspends an encoder that runs more than
		// max(ThrottleDelaySeconds, 60) seconds ahead of the client, which is
		// what an HLS client's segment requests track
		EnableThrottling:     throttleEnabled,
		ThrottleDelaySeconds: throttleDelay,
		// a request that refuses the quality mode of the sound
		// (EnableAudioVbrEncoding=false) is encoded to its bit rate instead
		NoAudioVBR: audioVBRRefused(q),
		Encoding:   s.encoderSettings(r.Context()),
	}
	if dec.VideoCodec != "copy" && dec.VideoCodec != "none" {
		out.req.MaxWidth, out.req.MaxHeight = effectiveMaxSize(q)
		if v, _ := streamsFor(item, audioIdx); v != nil {
			if v.Width != nil && v.Height != nil {
				out.req.SourceWidth, out.req.SourceHeight = *v.Width, *v.Height
			}
			if v.BitRate != nil {
				out.req.VideoSourceBitrate = int(*v.BitRate)
			}
			out.req.VideoSourceCodec = v.Codec
			out.req.VideoSourceProfile = v.Profile
			out.req.Interlaced = v.IsInterlaced
			rng, _ := storage.VideoRangeOf(*v)
			out.req.VideoSourceHDR = rng == "HDR"
			out.req.VideoSourceColorPrimaries = v.ColorPrimaries
			out.req.VideoSourceColorTransfer = v.ColorTransfer
			out.req.VideoSourceColorSpace = v.ColorSpace
			if v.BitDepth != nil {
				out.req.VideoSourceBitDepth = *v.BitDepth
			}
			if v.FrameRate != nil && *v.FrameRate > 0 {
				out.req.VideoSourceFrameRate = *v.FrameRate
			} else if v.RealFrameRate != nil && *v.RealFrameRate > 0 {
				out.req.VideoSourceFrameRate = *v.RealFrameRate
			}
		}
		out.req.H264Profile, out.req.H264Level = encoderProfile(q, dec.VideoCodec)
	}
	if dec.AudioCodec != "copy" && dec.AudioCodec != "" {
		_, a := streamsFor(item, audioIdx)
		out.req.AudioChannels, out.req.AudioBitrate, out.req.AudioBoost = audioPlan(a, q)
	}
	if audioIdx != nil && streamOfType(item.MediaStreams, *audioIdx, storage.StreamTypeAudio) {
		f := fileStreamIndex(item, *audioIdx)
		out.req.AudioStreamIndex = &f
	}
	if burn {
		out.req.Subtitle = track
	}
	return out
}

// ensureTranscodeJob returns the running job for h, starting it when there
// is none (or the previous one failed). A request that belongs to a play
// session (PlaySessionId) replaces the job that session was served from
// before: choosing another audio or subtitle track within a session starts a
// new transcode and stops the old one.
func (s *Server) ensureTranscodeJob(r *http.Request, h hlsRequest) (*transcode.Job, error) {
	unlock := s.lockJobKey(h.key)
	defer unlock()
	if ps := hlsQuery(r).Get("playsessionid"); ps != "" {
		sk := string(h.item.ID) + "|" + ps
		s.encMu.Lock()
		prev := s.hlsSessions[sk]
		s.encMu.Unlock()
		if prev != "" && prev != h.key {
			s.transcode.Stop(prev)
		}
	}
	if job, ok := s.transcode.Get(h.key); ok && (!job.Done() || job.Err() == nil) {
		s.rememberHLSSession(string(h.item.ID), h.key, hlsQuery(r))
		return job, nil
	}
	job, err := s.transcode.StartFor(r.Context(), s.transcodeSpec(r, h.key, string(h.item.ID), h.req))
	if err == nil {
		s.noteHLSEncoding(h.key, hlsQuery(r))
		s.rememberHLSSession(string(h.item.ID), h.key, hlsQuery(r))
		s.noteTranscodeSession(r, h)
	}
	return job, err
}

// writeHLSFailure is the opaque plain-text failure the reference answers an
// HLS request it cannot serve with.
func writeHLSFailure(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("Error processing request."))
}

// hlsSegmentSeconds is the segment length a request asks for (default 6).
func hlsSegmentSeconds(q url.Values) int {
	if n := numParam(q, "segmentlength"); n > 0 {
		return n
	}
	return defaultSegmentSeconds
}

// audioVBRRefused is the request's EnableAudioVbrEncoding, read as the refusal
// it is: an absent, unreadable or true member leaves the server's own
// EnableAudioVbr in charge (an unreadable one never reaches here, it is a 400
// of the preflight).
func audioVBRRefused(q url.Values) bool {
	v, ok := booleanParam(q.Get("enableaudiovbrencoding"))
	return ok && !v
}

// booleanParam reads a member the reference takes only as the words "true"
// and "false" (any letter case): ok is false for anything else, including the
// "1" and "0" strconv.ParseBool also accepts.
func booleanParam(v string) (value, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

const (
	// defaultSegmentSeconds is the segment length of a request that names
	// none, and of a transcoding entry that states none (the reference's own
	// default, written into the offer; playback.offer.R13).
	defaultSegmentSeconds = 6
	// defaultMinSegments is the MinSegments of an entry that states none, also
	// the reference's own default (playback.offer.R13).
	defaultMinSegments = 1
)

// hlsPreflight validates what the master and media playlists share
// (playback.hls.R6): the item id, the numeric query values and, for the
// master, the media source. It writes the failure and returns false when
// the request cannot be served.
func (s *Server) hlsPreflight(w http.ResponseWriter, r *http.Request, needSource bool) (storage.Item, bool) {
	rawID := r.PathValue("itemId")
	id, ok := normalizeGUID(rawID)
	if !ok {
		writeInvalidID(w, "itemId", rawID)
		return storage.Item{}, false
	}
	q := hlsQuery(r)
	errs := map[string][]string{}
	for _, f := range [][2]string{{"segmentlength", "segmentLength"}, {"starttimeticks", "startTimeTicks"}, {"audiostreamindex", "audioStreamIndex"}, {"subtitlestreamindex", "subtitleStreamIndex"}} {
		if v := q.Get(f[0]); v != "" {
			if _, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err != nil {
				errs[f[1]] = []string{"The value '" + v + "' is not valid."}
			}
		}
	}
	// EnableAudioVbrEncoding is a real boolean: any spelling of true or false
	// (any letter case) is taken, anything else is refused by name
	// (playback.hls.R19). The reference takes no other spelling: "0", "1" and
	// a word are all refused, so strconv.ParseBool (which takes 1/0) is not
	// the reader here.
	if v := q.Get("enableaudiovbrencoding"); v != "" {
		if _, ok := booleanParam(v); !ok {
			errs["EnableAudioVbrEncoding"] = []string{"The value '" + v + "' is not valid."}
		}
	}
	if needSource && q.Get("mediasourceid") == "" {
		errs["mediaSourceId"] = []string{"The mediaSourceId field is required."}
	}
	if len(errs) > 0 {
		writeValidationErrors(w, errs)
		return storage.Item{}, false
	}
	if id == "00000000000000000000000000000000" {
		writeHLSFailure(w, http.StatusBadRequest)
		return storage.Item{}, false
	}
	item, err := s.store.GetItem(r.Context(), storage.ItemID(id))
	if err != nil { // policy.stream.R1: no library/tag/rating gate
		writeHLSFailure(w, http.StatusNotFound)
		return storage.Item{}, false
	}
	if raw := q.Get("mediasourceid"); raw != "" {
		norm, ok := normalizeGUID(raw)
		if !ok {
			writeHLSFailure(w, http.StatusInternalServerError)
			return storage.Item{}, false
		}
		if norm != string(item.ID) {
			if _, ok := s.versionFor(r.Context(), r, item); !ok {
				writeHLSFailure(w, http.StatusBadRequest)
				return storage.Item{}, false
			}
		}
	}
	if !item.HasMediaFile() {
		writeHLSFailure(w, http.StatusBadRequest)
		return storage.Item{}, false
	}
	return item, true
}

// requestAPIKey is the token the follow-up links of a playlist carry: the
// request's own ApiKey, else the token it was authenticated with.
func requestAPIKey(r *http.Request, q url.Values) string {
	if k := q.Get("apikey"); k != "" {
		return k
	}
	if ac, ok := AuthFromContext(r.Context()); ok && ac != nil {
		return ac.Token
	}
	return ""
}

// handleHLSMaster is GET /Videos/{itemId}/master.m3u8 — the entry point a
// real client fetches first to begin HLS playback. Tinyfin produces one
// rendition per item, so the playlist has a single variant (playback.hls.R2):
// the subtitle group when the request's SubtitleMethod is Hls, then the
// variant with its bandwidth, codecs, resolution and frame rate. Nothing is
// transcoded yet: the transcode starts at the segment the client asks for.
func (s *Server) handleHLSMaster(w http.ResponseWriter, r *http.Request) {
	item, ok := s.hlsPreflight(w, r, true)
	if !ok {
		return
	}
	q := hlsQuery(r)
	h := s.resolveHLS(r, item)
	audioIdx, subIdx := atoiPtr(q.Get("audiostreamindex")), atoiPtr(q.Get("subtitlestreamindex"))
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	_, _ = io.WriteString(w, buildMaster(h.item, q, r.URL.RawQuery, requestAPIKey(r, q), h.decision.VideoCodec, h.decision.AudioCodec, audioIdx, subIdx))
}

// handleHLSPlaylist is GET /Videos/{itemId}/main.m3u8 — the VOD media
// playlist (playback.hls.R3). The segment list is laid out up front over the
// run time (see segmentPlan), so no transcode has to run for it; only a file
// of unknown length waits for ffmpeg to write the list.
func (s *Server) handleHLSPlaylist(w http.ResponseWriter, r *http.Request) {
	item, ok := s.hlsPreflight(w, r, false)
	if !ok {
		return
	}
	q := hlsQuery(r)
	h := s.resolveHLS(r, item)
	seg := hlsSegmentSeconds(q)
	durations, _ := s.segmentPlan(r.Context(), h, seg)
	if len(durations) == 0 {
		job, err := s.ensureTranscodeJob(r, h)
		if err != nil {
			writeTranscodeError(w, err)
			return
		}
		job.Touch()
		if !waitForFinished(job, 2*hlsPlaylistWaitTimeout) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if data, err := job.ReadPlaylist(); err == nil {
			durations = playlistDurations(data)
		}
		if len(durations) == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	target := 0
	for _, d := range durations {
		if c := int(math.Ceil(d)); c > target {
			target = c
		}
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	_, _ = io.WriteString(w, buildMediaPlaylist(durations, target, h.decision.Container, r.URL.RawQuery, transcode.IsFMP4(h.decision.Container)))
}

// isMatroska reports whether the source is a Matroska/WebM file, the
// container whose key frame positions the reference reads for its playlists.
func isMatroska(item storage.Item) bool {
	c := strings.ToLower(item.Container)
	if strings.Contains(c, "matroska") || strings.Contains(c, "webm") || c == "mkv" {
		return true
	}
	switch strings.ToLower(filepath.Ext(item.Path)) {
	case ".mkv", ".mka", ".webm":
		return true
	}
	return false
}

// segmentPlan is how the picture is cut into segments. cuts are the cut
// points (ticks) of a copied picture, taken from the key frames of the file
// (nil when it is not copied or the key frames cannot be read: the HLS muxer
// then cuts on its grid). durations is what the media playlist lists: the key
// frame plan for a copied picture in a Matroska file, else the grid of
// SegmentLength seconds (nil when the run time is unknown).
func (s *Server) segmentPlan(ctx context.Context, h hlsRequest, seg int) (durations []float64, cuts []int64) {
	if h.decision.VideoCodec == "copy" && h.item.RemoteURL == "" {
		if kf, err := s.transcode.KeyFrames(ctx, string(h.item.ID), h.req.InputPath); err == nil {
			cuts = transcode.SegmentCuts(kf, seg)
		}
	}
	if h.item.RunTimeTicks == nil || *h.item.RunTimeTicks <= 0 {
		return nil, cuts
	}
	if cuts != nil && isMatroska(h.item) {
		return cutDurations(cuts, *h.item.RunTimeTicks), cuts
	}
	return gridDurations(*h.item.RunTimeTicks, seg), cuts
}

// cutDurations are the segment lengths (seconds) of a file of runtimeTicks cut
// at the given points; the last segment runs to the end.
func cutDurations(cuts []int64, runtimeTicks int64) []float64 {
	var out []float64
	var prev int64
	for _, c := range cuts {
		if c >= runtimeTicks {
			break
		}
		out = append(out, float64(c-prev)/ticksPerSecond)
		prev = c
	}
	return append(out, float64(runtimeTicks-prev)/ticksPerSecond)
}

// waitForFinished blocks until the job's playlist is complete (ffmpeg exited
// and wrote it), the job fails or timeout elapses.
func waitForFinished(job *transcode.Job, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if job.Done() {
			if job.Err() != nil {
				return false
			}
			_, err := job.ReadPlaylist()
			return err == nil
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// hlsSegmentWaitTimeout bounds how long a segment request waits for ffmpeg
// to reach it.
const hlsSegmentWaitTimeout = 60 * time.Second

// hlsSegmentLookahead is how many segments past the one ffmpeg is writing a
// request may ask for and still be served by the running transcode; one
// further on starts a transcode at its own position (a seek).
const hlsSegmentLookahead = 3

// hlsPastEndTicks is how far before the end a segment request past it starts.
const hlsPastEndTicks = 5 * ticksPerSecond

// segmentJob returns the transcode that serves segment n, whose position in
// the file is startTicks. A running transcode of the same stream serves it
// when it is at it or will be soon; otherwise (a seek forward past what it
// has done, a seek back, a transcode that failed or is over) a new one starts
// at startTicks, numbering its segments from n, and replaces the old one.
func (s *Server) segmentJob(r *http.Request, h hlsRequest, n int, startTicks int64) (*transcode.Job, error) {
	unlock := s.lockJobKey(h.key)
	defer unlock()
	var cuts []int64
	// an fMP4 job is cut by the HLS muxer on the grid: the segment muxer
	// writes no initialization segment, and its cut list would have to carry
	// the moov as a separate file (playback.hls.R22)
	if h.decision.VideoCodec == "copy" && !transcode.IsFMP4(h.decision.Container) {
		_, cuts = s.segmentPlan(r.Context(), h, h.req.SegmentSeconds)
	}
	if ps := hlsQuery(r).Get("playsessionid"); ps != "" {
		sk := string(h.item.ID) + "|" + ps
		s.encMu.Lock()
		prev := s.hlsSessions[sk]
		s.encMu.Unlock()
		if prev != "" && prev != h.key {
			s.transcode.Stop(prev)
		}
	}
	ext := h.decision.Container
	if job, ok := s.transcode.Get(h.key); ok && (!job.Done() || job.Err() == nil) && n >= job.StartNumber() {
		last := job.Written(ext)
		if job.Done() {
			if job.FileExists(fmt.Sprintf("seg_%05d.%s", n, ext)) {
				s.rememberHLSSession(string(h.item.ID), h.key, hlsQuery(r))
				s.renoteTranscodeSession(r, h)
				return job, nil
			}
		} else if n <= last+hlsSegmentLookahead {
			s.rememberHLSSession(string(h.item.ID), h.key, hlsQuery(r))
			s.renoteTranscodeSession(r, h)
			return job, nil
		}
	}
	// a position at or past the end is the last few seconds of the file (the
	// reference answers such a segment with them, not with a failure)
	if rt := h.item.RunTimeTicks; rt != nil && *rt > 0 && startTicks >= *rt && h.decision.VideoCodec == "copy" {
		startTicks = max(0, *rt-hlsPastEndTicks)
	}
	req := h.req
	if h.decision.VideoCodec != "copy" && h.decision.VideoCodec != "none" {
		// an encoded picture never starts less than 5 s before the end of the
		// file; a copied sound still starts at the position asked for
		if rt := h.item.RunTimeTicks; rt != nil && *rt > 0 {
			if limit := max(0, *rt-hlsPastEndTicks); startTicks > limit {
				req.AudioDropTicks = startTicks - limit
				startTicks = limit
			}
		}
	}
	req.StartTimeTicks, req.StartNumber, req.Cuts = startTicks, n, cuts
	job, err := s.transcode.StartFor(r.Context(), s.transcodeSpec(r, h.key, string(h.item.ID), req))
	if err == nil {
		s.noteHLSEncoding(h.key, hlsQuery(r))
		s.rememberHLSSession(string(h.item.ID), h.key, hlsQuery(r))
		s.noteTranscodeSession(r, h)
	}
	return job, err
}

// handleHLSNumberedSegment is GET /Videos/{itemId}/hls1/{playlistId}/{N}.{ext},
// the segments the media playlist names (playback.hls.R4). runtimeTicks is the
// position of the segment in the file: a transcode starts there (segmentJob)
// instead of at the beginning, and the segment is served once ffmpeg has
// finished writing it. Whatever the number, the answer is the transcode's
// segment: one past the end of the file is the last bit of it, not a failure.
func (s *Server) handleHLSNumberedSegment(w http.ResponseWriter, r *http.Request) {
	rawID := r.PathValue("itemId")
	id, ok := normalizeGUID(rawID)
	if !ok {
		writeInvalidID(w, "itemId", rawID)
		return
	}
	q := hlsQuery(r)
	errs := map[string][]string{}
	var startTicks int64
	for _, f := range [][2]string{{"runtimeticks", "runtimeTicks"}, {"actualsegmentlengthticks", "actualSegmentLengthTicks"}} {
		v := q.Get(f[0])
		if v == "" {
			errs[f[1]] = []string{"The " + f[1] + " field is required."}
		} else if t, err := strconv.ParseInt(v, 10, 64); err != nil {
			errs[f[1]] = []string{"The value '" + v + "' is not valid."}
		} else if f[0] == "runtimeticks" {
			startTicks = t
		}
	}
	name := r.PathValue("segment")
	num, _, _ := strings.Cut(name, ".")
	n, err := strconv.Atoi(num)
	if err != nil {
		errs["segmentId"] = []string{"The value '" + num + "' is not valid."}
	}
	if len(errs) > 0 {
		writeValidationErrors(w, errs)
		return
	}
	if v := q.Get("starttimeticks"); v != "" && v != "0" {
		writeHLSFailure(w, http.StatusBadRequest)
		return
	}
	item, err := s.store.GetItem(r.Context(), storage.ItemID(id))
	if err != nil {
		writeHLSFailure(w, http.StatusNotFound)
		return
	}
	if startTicks < 0 {
		startTicks = 0
	}
	h := s.resolveHLS(r, item)
	// segment -1 is the initialization segment of an fMP4 job: it carries the
	// codec configuration and the timescale every media segment leans on
	// (playback.hls.R22), so it is the one file a request may name that is not
	// a media segment. Any other negative number, and -1 itself outside fMP4,
	// is not a segment of any job.
	initSeg := n == -1 && transcode.IsFMP4(h.decision.Container)
	if n < 0 && !initSeg {
		writeHLSFailure(w, http.StatusNotFound)
		return
	}
	deadline := time.Now().Add(hlsSegmentWaitTimeout)
	for attempt := 0; ; attempt++ {
		var job *transcode.Job
		var err error
		if initSeg {
			job, err = s.ensureTranscodeJob(r, h)
		} else {
			job, err = s.segmentJob(r, h, n, startTicks)
		}
		if err != nil {
			writeTranscodeError(w, err)
			return
		}
		var file string
		var status int
		if initSeg {
			file, status = waitForInitSegment(r.Context(), job, h.decision.Container, deadline)
		} else {
			file, status = waitForSegment(r.Context(), job, n, h.decision.Container, deadline)
		}
		if status == 0 {
			// the client is alive and playing from here on: the idle watchdog
			// of the job counts from this request, and the throttler compares
			// the encoder against this position (internal/transcode)
			job.Touch()
			job.WatchClientPosition(startTicks)
			cw := s.trackMedia(w, r, item.ID, bandwidth.KindHLS)
			if ct := segmentContentType(file); ct != "" {
				cw.Header().Set("Content-Type", ct)
			}
			if err := job.ServeFile(cw, r, file); err != nil {
				http.Error(cw, "Error processing request.", http.StatusBadGateway)
			}
			return
		}
		// a transcode replaced by a seek while this request waited: ask again
		if cur, ok := s.transcode.Get(h.key); status == http.StatusInternalServerError && attempt < 3 && (!ok || cur != job) {
			continue
		}
		writeHLSFailure(w, status)
		return
	}
}

// waitForSegment waits for ffmpeg to finish segment n of job (the next one
// exists, or ffmpeg is over). It returns the file, or the failure status.
func waitForSegment(ctx context.Context, job *transcode.Job, n int, ext string, deadline time.Time) (string, int) {
	file := fmt.Sprintf("seg_%05d.%s", n, ext)
	next := fmt.Sprintf("seg_%05d.%s", n+1, ext)
	for {
		done := job.Done()
		if job.FileExists(file) && (job.FileExists(next) || done) {
			return file, 0
		}
		if done {
			if job.FileExists(file) {
				return file, 0
			}
			if job.Err() != nil {
				return "", http.StatusInternalServerError
			}
			return "", http.StatusNotFound
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return "", http.StatusServiceUnavailable
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// segmentContentType is the type of a segment file, read from the extension
// the playlist named: an fMP4 segment and its initialization segment are
// video/mp4, an MPEG-TS one video/mp2t, whatever case the extension carries
// (the reference takes the container name as given, so "MP4" is a real
// request). Everything else is left to the file's own extension.
func segmentContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ts":
		return "video/mp2t"
	case ".mp4":
		return "video/mp4"
	}
	return ""
}

// waitForInitSegment waits for the initialization segment of an fMP4 job,
// which ffmpeg writes before the first media segment.
func waitForInitSegment(ctx context.Context, job *transcode.Job, ext string, deadline time.Time) (string, int) {
	file := transcode.InitFileName(ext)
	for {
		if size, ok := job.FileSize(file); ok && size > 0 {
			return file, 0
		}
		if job.Done() {
			if job.Err() != nil {
				return "", http.StatusInternalServerError
			}
			return "", http.StatusNotFound
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return "", http.StatusServiceUnavailable
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// "copy" when the picture can pass through (its codec is on the list and it
// fits every limit the request names), else the first codec on the list
// ("h264" when it is there or the list names none).
func planVideoCodec(list string, v *storage.MediaStreamRef, q url.Values, noCopy bool) string {
	if !noCopy && v != nil && (strings.TrimSpace(list) == "" || listHas(list, strings.ToLower(v.Codec))) && videoCopyAllowed(v, q) {
		return "copy"
	}
	c := pickTargetCodec(list, "", true)
	if c != "h264" && strings.Contains(","+strings.ToLower(strings.ReplaceAll(list, " ", ""))+",", ",vp9,") {
		c = "vp9"
	}
	if c == "copy" {
		return "h264"
	}
	return c
}

// planAudioCodec is planVideoCodec for the sound: copied when the codec is on
// the list, the channel count and the bit rate fit.
func planAudioCodec(list string, a *storage.MediaStreamRef, q url.Values) string {
	if a != nil && (strings.TrimSpace(list) == "" || listHas(list, strings.ToLower(a.Codec))) && audioCopyAllowed(a, q) {
		return "copy"
	}
	for _, c := range strings.Split(list, ",") {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" && c != "copy" {
			return c
		}
	}
	return "aac"
}

// rewritePlaylistSegmentQueries appends rawQuery (this request's own
// PlaySessionId/ApiKey — see hlsMasterURL's doc comment) to every segment
// line in playlist. ffmpeg writes segment URIs as plain relative filenames
// with no query string (internal/transcode's buildArgs doc comment), so
// without this a real HLS client resolves each one to a bare
// "/Videos/{itemId}/seg_00000.ts" — carrying none of the auth token that
// got it this far — and 401s on the very first segment fetch.
func rewritePlaylistSegmentQueries(playlist []byte, rawQuery string) []byte {
	if rawQuery == "" {
		return playlist
	}
	lines := strings.Split(string(playlist), "\n")
	for i, line := range lines {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines[i] = line + "?" + rawQuery
	}
	return []byte(strings.Join(lines, "\n"))
}

// waitForPlaylist polls for job's playlist file to exist, giving up early
// if the job has already exited with an error (no point waiting out the
// full timeout for a file that will never be written) or once timeout
// elapses. Returns whether the file is present.
func waitForPlaylist(job *transcode.Job, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if size, ok := job.FileSize("main.m3u8"); ok && size > 0 {
			return true
		}
		if job.Done() && job.Err() != nil {
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// handleHLSSegment serves one HLS segment file from an already-running
// transcode job's output directory — reached via playback.go's
// handleVideoStream, which routes any {file} matching segmentFilePattern
// here rather than treating it as a Direct Play stream request. Segment
// filenames in the playlist handleHLSPlaylist serves are plain relative
// names (internal/transcode runs jellyfin-ffmpeg with its working
// directory set to the job dir — see internal/transcode's buildArgs/Start),
// which is exactly what lets a real HLS client resolve them as siblings of
// main.m3u8's own URL and land here without this project needing its own
// URL-rewriting layer.
func (s *Server) handleHLSSegment(w http.ResponseWriter, r *http.Request, itemID storage.ItemID, file string) {
	job, ok := s.transcode.Get(hlsJobKey(itemID, hlsQuery(r)))
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	// internal/transcode.buildArgs only ever produces MPEG-TS segments
	// today (-hls_segment_type mpegts) — video/mp2t is that container's
	// registered MIME type. Set explicitly rather than relying on
	// http.ServeFile's extension-based sniffing, which has no built-in
	// mapping for ".ts" and would otherwise fall back to a generic
	// application/octet-stream that some HLS client implementations reject.
	cw := s.trackMedia(w, r, itemID, bandwidth.KindHLS)
	if strings.HasSuffix(file, ".ts") {
		cw.Header().Set("Content-Type", "video/mp2t")
	}
	if err := job.ServeFile(cw, r, file); err != nil {
		http.Error(cw, "Error processing request.", http.StatusBadGateway)
	}
}

// mediaInput is what ffmpeg reads for item: the file, or the address a .strm
// file holds.
func mediaInput(item storage.Item) string {
	if item.RemoteURL != "" {
		return item.RemoteURL
	}
	return item.Path
}

// sourceCodec is the codec of the stream of type t the request plays (the
// selected audio track, else the default one of the type); "" when none.
func sourceCodec(item storage.Item, t storage.StreamType, audioIdx *int) string {
	var first, def string
	for _, st := range item.MediaStreams {
		if st.Type != t {
			continue
		}
		if t == storage.StreamTypeAudio && audioIdx != nil && st.Index == *audioIdx {
			return strings.ToLower(st.Codec)
		}
		if first == "" {
			first = strings.ToLower(st.Codec)
		}
		if st.IsDefault && def == "" {
			def = strings.ToLower(st.Codec)
		}
	}
	if def != "" {
		return def
	}
	return first
}

// pickTargetCodec reads a codec list of a TranscodingUrl (VideoCodec,
// AudioCodec): "copy" when the source codec is on it (the stream passes
// through as it is; never for a picture that is filtered), else the first
// codec it names. An empty list copies.
func pickTargetCodec(list, source string, noCopy bool) string {
	var first string
	for _, c := range strings.Split(list, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		if first == "" || c == "h264" {
			// h264 is the encoder every build has: it wins over the other names
			if first == "" || first != "h264" {
				first = c
			}
		}
		if !noCopy && (c == "copy" || c == source) {
			return "copy"
		}
	}
	if first == "" || first == "copy" {
		if noCopy {
			return "h264"
		}
		return "copy"
	}
	return first
}
