// Package transcode implements the transcode worker role described in
// docs/03-architecture.md ("Transcode worker role") and
// docs/07-transcoding-pipeline.md ("Execution"): given a Request built by
// internal/playback's decision logic (the Remux/Direct Stream/Transcode
// ladder — Direct Play never reaches this package, since it needs no
// server-side process at all), it builds a jellyfin-ffmpeg command line,
// runs it as a subprocess that writes an HLS playlist and segments into a
// per-job directory, and manages that subprocess's lifecycle: start, track
// running/exited state, and tear down on Stop or context cancellation.
//
// jellyfin-ffmpeg does 100% of the actual encode/decode work (docs/07,
// "Division of responsibility") — this package's own logic is limited to
// argument construction and process supervision; it never touches codec
// internals itself. It is deliberately stateless across jobs (docs/03:
// "nothing about a given transcode job depends on any other job's state"):
// Manager's job map is bookkeeping so a caller can look a running job up
// again by session ID, not shared state one job's execution depends on.
// That's also what keeps horizontal scaling of this role a deployment
// change rather than a code change (docs/03, decision D6) — nothing here
// assumes it's the only Manager instance in existence.
//
// This package works with plain paths and strings, not storage.Item or
// deviceprofile.DeviceProfile — turning a playback decision into a Request
// is the caller's job (internal/api, once it wires this package in), which
// keeps transcode usable standalone and unit-testable without either of
// those types.
package transcode

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// jobDirName is the fixed subdirectory name under Config.WorkDir (or
// os.TempDir()) that all job directories live under, so Tinyfin's own
// output is trivially distinguishable from unrelated files a shared temp
// directory might contain.
const jobDirName = "tinyfin-transcode"

// defaultSegmentSeconds is used when Request.SegmentSeconds is 0. 6 seconds
// is the same ballpark most HLS packagers (including jellyfin-ffmpeg's own
// defaults) use as a compromise between seek granularity and per-segment
// overhead.
const defaultSegmentSeconds = 6

// defaultIdleKillSeconds is how long a job survives without the client asking
// for anything, measured on the reference: a 60000 ms timer that every served
// segment restarts, after which the encoder is stopped and its directory
// removed (playback.encodings.R3).
const defaultIdleKillSeconds = 60

// defaultMaxConcurrentJobs bounds how many HLS transcodes can run at once.
// The reference leaves abandoned jobs alone until their idle timer fires; a
// client that zaps through many streams can start dozens of encoders within
// that minute, each holding a full frame pipeline in memory. Evicting the
// least recently requested job keeps the server responsive (DIV-62).
const defaultMaxConcurrentJobs = 8

// Config is process-wide transcode configuration, constructed once at
// server startup and passed to New.
type Config struct {
	// FFmpegPath is the path to the jellyfin-ffmpeg binary. Empty means
	// look up "ffmpeg" on $PATH (local/dev fallback) — exec.Command
	// resolves a bare name against $PATH itself, so no separate lookup is
	// needed here.
	FFmpegPath string
	// FFprobePath is the ffprobe binary the key frame scan uses. Empty means
	// the one next to FFmpegPath, else "ffprobe" on $PATH.
	FFprobePath string
	// WorkDir is the parent directory under which each job gets its own
	// subdirectory for HLS output (playlist + segments). Empty means
	// os.TempDir().
	WorkDir string
	// KeyFrames is where the key frame positions read from a file are kept
	// between runs (the catalog database). nil keeps them in memory only,
	// which is what a standalone use of this package and the tests want.
	KeyFrames KeyFrameStore
	// FontsDir is a directory of fonts for burned-in text subtitles
	// (libass' fontsdir). Empty means fontconfig's system fonts, which is
	// what a container with fonts installed (e.g. fonts-dejavu) wants.
	FontsDir string
	// IdleKillAfter is how long a job survives without the client asking for
	// anything (playback.encodings.R3). Zero means the reference's 60
	// seconds; a negative value keeps abandoned jobs running, which only a
	// test wants.
	IdleKillAfter time.Duration
	// MaxConcurrentJobs bounds how many transcode jobs may run at once. Zero
	// means the default of 8; a negative value allows any number (only tests
	// want that). When a new job takes the count over the limit, the job no
	// client has asked anything from for the longest time is stopped and its
	// directory removed (DIV-62).
	MaxConcurrentJobs int
}

// ffmpegPath returns the binary to invoke, applying the FFmpegPath-empty
// fallback described on Config.
func (c Config) ffmpegPath() string {
	if c.FFmpegPath != "" {
		return c.FFmpegPath
	}
	return "ffmpeg"
}

// baseDir returns the parent directory all job directories are created
// under, applying the WorkDir-empty fallback described on Config.
func (c Config) baseDir() string {
	dir := c.WorkDir
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, jobDirName)
}

// idleKillAfter applies the IdleKillAfter-empty default described on Config.
func (c Config) idleKillAfter() time.Duration {
	if c.IdleKillAfter == 0 {
		return defaultIdleKillSeconds * time.Second
	}
	return c.IdleKillAfter
}

// maxConcurrentJobs applies the MaxConcurrentJobs-empty default described on
// Config.
func (c Config) maxConcurrentJobs() int {
	if c.MaxConcurrentJobs == 0 {
		return defaultMaxConcurrentJobs
	}
	return c.MaxConcurrentJobs
}

// Request describes one Direct-Stream/Remux/Transcode job — the parameters
// internal/playback's decision logic (Phase 2 ladder, being extended
// separately) hands off, per docs/07's "Execution" section: source file
// reference, target mode, and the specific parameters that mode requires.
//
// A mode isn't its own field: it falls out of which of VideoCodec/
// AudioCodec are "copy" versus a real codec name (both copy → Remux; video
// copy only → Direct Stream; neither copy → Transcode), matching how
// buildArgs actually has to branch to build a correct command line anyway.
type Request struct {
	InputPath    string // source media file, read-only
	VideoCodec   string // target video codec, or "copy" for Direct Stream/Remux
	AudioCodec   string // target audio codec, or "copy" for Remux
	Container    string // target segment container, e.g. "ts"; "mp4" (any case) is fragmented MP4
	VideoBitrate int    // bits/sec, 0 = unset/unbounded
	AudioBitrate int    // bits/sec, 0 = unset/unbounded
	MaxHeight    int    // 0 = no scaling
	MaxWidth     int    // 0 = no width limit (the picture is scaled down to it)
	// H264Profile ("baseline", "main", "high"; "main" for HEVC) and H264Level
	// (the text of -level, "41" for 4.1) pin the encoder when the request names
	// them; empty leaves the choice to the encoder (High, the level that fits).
	H264Profile string
	H264Level   string
	// VideoSourceBitrate is the bit rate of the source's picture (bits/s, 0 =
	// unknown): the video bit rate is held to ten times it.
	VideoSourceBitrate int
	VideoSourceCodec   string
	// VideoSourceProfile is the codec profile of the source picture (e.g.
	// "Main 10" for HEVC, "Rext" for the HEVC range-extension profiles): it
	// decides the hardware decoding gates (issue #83) together with the depth.
	VideoSourceProfile string
	// VideoSourceBitDepth is the sample depth of the source's picture (0 =
	// unknown): above 8 bits the rate cap is raised (CapVideoBitrate) and the
	// 10-bit hardware decoding gate applies.
	VideoSourceBitDepth int
	// VideoSourceFrameRate is the average frame rate of the source picture
	// (frames/s, 0 unknown): the hardware encoders' GOP length is the segment
	// length times this rate (issue #84).
	VideoSourceFrameRate float64
	// VideoSourceHDR marks a source picture whose dynamic range is HDR (PQ,
	// HLG or Dolby Vision). VideoTargetSDR marks the target picture the
	// decision layer chose: SDR. Tone mapping is applied only when both are
	// true and the operator enabled it (issue #85).
	VideoSourceHDR bool
	VideoTargetSDR bool
	// VideoSourceColorPrimaries, VideoSourceColorTransfer and
	// VideoSourceColorSpace are the source picture's declared colour tags,
	// used by the setparams stage of a tone-mapping filter chain.
	VideoSourceColorPrimaries string
	VideoSourceColorTransfer  string
	VideoSourceColorSpace     string
	// AudioChannels is the channel count of a re-encoded sound (0: stereo),
	// AudioBoost doubles its volume (a surround mix folded down to stereo) and
	// AudioEncoder, when set, is the encoder named in place of AudioCodec.
	AudioChannels int
	AudioBoost    bool
	AudioEncoder  string
	// NoAudioVBR is the client's refusal of a quality mode (the request's
	// EnableAudioVbrEncoding=false): the sound is then encoded to the bit rate
	// even when the server asks for variable bit rate (Encoding.AudioVBR).
	NoAudioVBR bool
	// AudioDropTicks, with a copied sound, is how far past the seek offset the
	// sound starts: the picture of a seek close to the end of the file begins
	// earlier than the position asked for, the sound does not.
	AudioDropTicks int64
	StartTimeTicks int64 // seek offset, 100ns ticks (Jellyfin's tick unit), 0 = from start
	SegmentSeconds int   // HLS segment target duration, 0 = package default (6s)
	// EnableThrottling suspends the subprocess while it is more than
	// max(ThrottleDelaySeconds, 60) seconds ahead of the position the client
	// last asked for, and resumes it when the client catches up
	// (internal/transcode/throttle.go). Off, the encoder always runs to the
	// end, which is what both servers did before issue #78.
	EnableThrottling     bool
	ThrottleDelaySeconds int // the server's ThrottleDelaySeconds, ignored unless EnableThrottling
	// StartNumber numbers the first segment the job writes (the segment the
	// request that started it asked for).
	StartNumber int
	// Cuts are the places (100 ns ticks of the source's own time) a copied
	// picture is cut at, the key frame plan of the file (see SegmentCuts).
	// nil: the HLS muxer cuts at the first key frame after SegmentSeconds.
	Cuts []int64

	// AudioStreamIndex is the index, within InputPath, of the audio stream
	// to map (ffmpeg's "0:N"); nil means the file's first audio stream.
	AudioStreamIndex *int
	// Subtitle, when set, is burned into the picture. It only takes effect
	// together with a re-encoded video (VideoCodec not "copy").
	Subtitle *Subtitle
	// FontsDir is filled from Config.FontsDir by Start.
	FontsDir string
	// SourceWidth and SourceHeight are the size of the source picture; Start
	// fills them for a picture subtitle burn-in, which needs the size of the
	// picture it overlays.
	SourceWidth, SourceHeight int
	// Interlaced marks a source whose picture is interlaced (the media
	// info's IsInterlaced): a re-encode of it is deinterlaced first, with the
	// method Encoding names.
	Interlaced bool
	// Encoding is the server's encoding configuration (the Transcoding page,
	// GET|POST /System/Configuration/encoding) as far as it decides this
	// command line. Its zero value writes the flags this server has always
	// written, so a Request built without it keeps its old output.
	Encoding EncodingSettings
}

// EncodingSettings is the part of the server's encoding configuration that
// decides the ffmpeg command line. Every field measures the reference server
// (jellyfin/jellyfin 12.2): the comments carry the flag it writes and the
// default of a fresh install.
type EncodingSettings struct {
	// H264Crf and H265Crf are the constant quality of a re-encode (23 and 28;
	// -crf).
	H264Crf, H265Crf int
	// Preset is the encoder preset (-preset): "auto" leaves the encoder on
	// the cheap preset this server writes, anything else is passed through.
	Preset string
	// Threads is the encoder thread count (-threads); 0 lets ffmpeg decide,
	// which is what the reference's -1 (auto) amounts to.
	Threads int
	// MaxMuxingQueueSize is how many packets may queue per output stream
	// (-max_muxing_queue_size, 2048). ffmpeg's own default is 128, which is
	// too small for a high-bitrate source; 0 writes no flag.
	MaxMuxingQueueSize int
	// AudioVBR encodes the sound at a quality instead of a bit rate (-vbr:a,
	// only the encoders that have it: libfdk_aac).
	AudioVBR bool
	// DownMixBoost is the gain applied when a surround mix is folded down to
	// stereo (volume=); nil keeps the value this server has always written
	// (2, the reference's default).
	DownMixBoost *float64
	// DownMixAlgorithm is the matrix used for that fold-down
	// (DownMixStereoAlgorithm): "None" (and an empty value) writes a plain
	// stereo downmix, the named matrices write a pan filter instead.
	DownMixAlgorithm string
	// DeinterlaceMethod ("yadif" or "bwdif") and DeinterlaceDoubleRate (the
	// frame rate doubled, the filter's first argument) decide the deinterlacing
	// of a re-encoded interlaced source.
	DeinterlaceMethod     string
	DeinterlaceDoubleRate bool

	// HardwareAccelerationType is the Transcoding page's accelerator (issue
	// #83): "none" (or empty) writes no hardware decoding flag at all, the
	// other values select the input decoder of a re-encoded picture through
	// hardwareDecodeArgs (internal/transcode/hwdecode.go).
	HardwareAccelerationType string
	// HardwareDecodingCodecs lists the source codecs the operator allows to
	// be decoded in hardware; nil means the shipped default (["h264","vc1"]).
	HardwareDecodingCodecs []string
	// EnableDecodingColorDepth10Hevc and EnableDecodingColorDepth10Vp9 gate
	// the 10-bit HEVC and VP9 hardware decoders.
	EnableDecodingColorDepth10Hevc bool
	EnableDecodingColorDepth10Vp9  bool
	// EnableDecodingColorDepth10HevcRext (HEVC RExt 8/10-bit) and
	// EnableDecodingColorDepth12HevcRext (HEVC RExt 12-bit) gate the HEVC
	// range-extension hardware decoders (nvenc, qsv, vaapi).
	EnableDecodingColorDepth10HevcRext bool
	EnableDecodingColorDepth12HevcRext bool
	// EnableEnhancedNvdecDecoder picks the enhanced NVDEC path on nvenc
	// (-hwaccel cuda); false asks for the explicit cuvid decoder instead.
	EnableEnhancedNvdecDecoder bool
	// PreferSystemNativeHwDecoder picks the OS-native VA-API decoder path on
	// qsv; false selects the qsv hwaccel and its explicit decoders.
	PreferSystemNativeHwDecoder bool
	// VaapiDevice and QsvDevice are the device paths the Transcoding page
	// configures (/dev/dri/renderD128 by default for VAAPI).
	VaapiDevice string
	QsvDevice   string
	// EnableHardwareEncoding lets the selected accelerator encode the output
	// picture when it has a hardware encoder for the target codec; false keeps
	// the software encoder (issue #84).
	EnableHardwareEncoding bool
	// EnableIntelLowPowerH264HwEncoder and EnableIntelLowPowerHevcHwEncoder
	// switch QSV to the low-power variants of the H.264 and HEVC encoders.
	EnableIntelLowPowerH264HwEncoder bool
	EnableIntelLowPowerHevcHwEncoder bool

	// Tone mapping of an HDR source to an SDR target (issue #85): the
	// Transcoding page members and their defaults (admin.config.R2).
	EnableTonemapping             bool
	EnableVppTonemapping          bool
	EnableVideoToolboxTonemapping bool
	TonemappingAlgorithm          string
	TonemappingMode               string
	TonemappingRange              string
	TonemappingDesat              float64
	TonemappingPeak               float64
	TonemappingParam              float64
	VppTonemappingBrightness      float64
	VppTonemappingContrast        float64
}

// Subtitle describes the track to burn in.
type Subtitle struct {
	// Path is the file the text is read from: the video itself for an
	// embedded track, the sidecar file for an external one (Embedded false).
	Path string
	// Embedded: the track is a stream of Path; Index is then its position
	// among the subtitle streams of that file (the subtitles filter's si=).
	Embedded bool
	Index    int
	// Bitmap marks picture subtitles (PGS, DVD, DVB), rendered with the
	// overlay filter from the stream StreamIndex of the input.
	Bitmap bool
	// StreamIndex is the stream of the input (of the sidecar file when
	// External) the pictures are read from.
	StreamIndex int
	// External: the pictures come from the sidecar file Path (idx, sup, mks),
	// a second input of the job. Filled by Start from what the file holds.
	External bool
	// Charset is the encoding of an external text file, for the charenc option
	// ("" leaves it out). Filled by Start.
	Charset string
	// Width and Height are the canvas size of a picture track, as ffprobe
	// reports it (0 when unknown). Filled by Start.
	Width, Height int
}

// Manager starts and tracks jobs, keyed by an opaque session ID the caller
// supplies (the API layer uses Jellyfin's PlaySessionId). The zero value is
// not usable; construct with New.
type Manager struct {
	cfg Config

	mu        sync.Mutex
	jobs      map[string]*Job
	onStopped func(string)
	kf        kfCache

	encOnce  sync.Once
	encoders map[string]bool

	dropOnce sync.Once
	dropOK   bool

	hwOnce     sync.Once
	hwaccels   map[string]bool
	decoders   map[string]bool
	hwEncoders map[string]bool
}

// New constructs a Manager from cfg. cfg is copied; later mutation of a cfg
// value passed by the caller has no effect.
func New(cfg Config) *Manager {
	return &Manager{
		cfg:  cfg,
		jobs: make(map[string]*Job),
	}
}

// SetOnStopped registers a callback invoked once for every job that ends by
// being stopped, evicted or expired by the idle watchdog. The callback runs
// outside the manager's locks so it can touch caller bookkeeping.
func (m *Manager) SetOnStopped(fn func(sessionID string)) {
	m.mu.Lock()
	m.onStopped = fn
	m.mu.Unlock()
}

// Start launches a new jellyfin-ffmpeg subprocess for req under sessionID
// and returns the running Job. The subprocess runs under a context derived
// from ctx: canceling ctx (or a later call to Stop) kills it.
//
// If a job already exists for sessionID, Start stops it first and replaces
// it (see Stop) rather than returning the existing job or rejecting the
// call. A client re-issuing a playback request under the same
// PlaySessionId — a seek past the encoded window, a bitrate/profile
// renegotiation, a reconnect after a dropped connection — legitimately
// wants a fresh stream from new parameters, not the stale one; silently
// keeping the old subprocess running would leak both the process and its
// output directory once the caller stops referencing it.
func (m *Manager) Start(ctx context.Context, sessionID string, req Request) (*Job, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("transcode: empty session id")
	}
	// sessionID becomes a directory name component (jobDir); reject
	// anything that could escape m.cfg.baseDir() via path traversal or an
	// embedded separator, since it's caller-supplied (ultimately a value
	// off the wire, however indirectly) rather than something this
	// package generates itself.
	if strings.ContainsAny(sessionID, `/\`) || sessionID == "." || sessionID == ".." {
		return nil, fmt.Errorf("transcode: invalid session id %q", sessionID)
	}

	if req.FontsDir == "" {
		req.FontsDir = m.cfg.FontsDir
	}
	if req.FontsDir == "" && req.Subtitle != nil {
		req.FontsDir = defaultFontsDir()
	}
	if req.AudioEncoder == "" && req.AudioCodec != "" && req.AudioCodec != "copy" {
		req.AudioEncoder = m.audioEncoder(req.AudioCodec)
	}
	if req.AudioDropTicks > 0 && !m.audioDropSupported() {
		req.AudioDropTicks = 0
	}

	m.resolveHardwareDecode(sessionID, &req)
	m.resolveHardwareEncode(sessionID, &req)

	// Stop+replace (see doc comment above). Safe even if no job exists yet
	// for this sessionID — Stop is a no-op in that case.
	m.Stop(sessionID)

	jobDir, err := filepath.Abs(filepath.Join(m.cfg.baseDir(), sessionID))
	if err != nil {
		return nil, fmt.Errorf("transcode: resolve job dir: %w", err)
	}
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		return nil, fmt.Errorf("transcode: create job dir: %w", err)
	}

	if req.Subtitle != nil {
		sub := *req.Subtitle
		req.Subtitle = &sub
		m.cfg.resolveBurn(&req, jobDir)
	}

	logFile, err := os.Create(filepath.Join(jobDir, "ffmpeg.log"))
	if err != nil {
		os.RemoveAll(jobDir)
		return nil, fmt.Errorf("transcode: create ffmpeg log: %w", err)
	}

	// The job log starts with the exact command line the server ran. It is
	// what the device-gated hardware matrix asserts on (docs/07): a silent
	// fallback to software leaves the expected hardware component out of the
	// log, and a running operator can reproduce the invocation verbatim.
	args := buildArgs(req)
	_, _ = fmt.Fprintf(logFile, "command: %s %s\n", m.cfg.ffmpegPath(), strings.Join(args, " "))

	jobCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(jobCtx, m.cfg.ffmpegPath(), args...)
	// Run ffmpeg with its working directory set to jobDir rather than
	// joining jobDir into each output path (see buildArgs's doc comment):
	// this is what makes the playlist it writes reference segments by
	// plain relative name instead of an absolute filesystem path.
	cmd.Dir = jobDir
	if req.Subtitle != nil && !req.Subtitle.Bitmap {
		cmd.Env = fontEnv(jobDir, req.FontsDir, m.cfg.FontsDir, defaultFontsDir())
	}
	// ffmpeg logs everything (progress, warnings, errors) to stderr;
	// stdout is unused for this invocation. Both are redirected to a file
	// in the job dir rather than piped: a pipe nobody reads blocks the
	// subprocess once its OS buffer fills, and this package has no reason
	// to consume the output live — the file is there for diagnosability
	// (job crashed, wrong codec, bad input) if/when someone needs it.
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	job := &Job{
		startNumber:    req.StartNumber,
		startTicks:     req.StartTimeTicks,
		segmentSeconds: req.SegmentSeconds,
		throttleDelay:  req.ThrottleDelaySeconds,
		ext:            req.Container,
		// the client is at the position that started the job: a job opened
		// by a seek must not read as 240 seconds ahead of a client that is
		// sitting at 240 seconds, or the throttler stops it on sight
		clientTicks: req.StartTimeTicks,
		lastRequest: time.Now(),
		ctx:         jobCtx,
		sessionID:   sessionID,
		dir:         jobDir,
		cancel:      cancel,
	}
	if job.ext == "" {
		job.ext = "ts"
	}

	if err := cmd.Start(); err != nil {
		logFile.Close()
		cancel()
		os.RemoveAll(jobDir)
		return nil, fmt.Errorf("transcode: start ffmpeg: %w", err)
	}
	job.pid = cmd.Process.Pid
	if req.EnableThrottling {
		// a job that is throttled watches its own gap until it ends
		go m.throttle(job)
	}

	m.mu.Lock()
	m.jobs[sessionID] = job
	m.mu.Unlock()
	m.evictOverLimit(job)

	// a client that goes away without saying so (a closed tab, a dropped
	// connection, a pause nobody comes back from) leaves this job encoding or
	// suspended with no reader: the watchdog ends it after the idle window
	go m.killIdle(job)

	// Run the wait in the background: Start must return the Job
	// immediately so the caller (the API layer) can begin polling for the
	// playlist file to appear, rather than blocking for however long the
	// whole transcode takes. The goroutine records the outcome on the Job
	// itself (mutex-protected — read from Get callers, written from here)
	// so a crashed job is observable instead of leaving a poller waiting
	// forever for a playlist file that will never be written.
	hardwarePlan, hardwareEncode := hardwareEncodeSelection(req)
	hardwareToneMap := false
	if !hardwareEncode {
		if tonePlan, toneActive := toneMappingSelection(req); toneActive && tonePlan.kind != toneMapSoftware && tonePlan.kind != toneMapVideoToolbox {
			hardwareToneMap = true
		}
	}
	go func() {
		waitErr := cmd.Wait()
		logFile.Close()
		if waitErr != nil && (hardwareEncode || hardwareToneMap) && jobCtx.Err() == nil {
			waitErr = m.fallbackHardwareEncode(job, req, hardwarePlan, waitErr)
		}
		job.setExited(waitErr)
	}()

	return job, nil
}

// fallbackHardwareEncode restarts a job whose hardware encoder failed in
// software (issue #84). The client waiting for a segment keeps waiting on the
// same Job and sees the software encoder's segment; a hardware that cannot
// open its device or fails mid-job therefore does not turn into a dead
// playlist. Partial output is removed and the restarted process begins at the
// last segment that was being written, so a mid-job failure does not re-encode
// the whole file. It returns the error the job should report: nil when the
// software fallback succeeds.
func (m *Manager) fallbackHardwareEncode(job *Job, req Request, plan hardwareEncodePlan, cause error) error {
	failed := plan.encoder
	if failed == "" {
		failed = "hardware tone mapping"
	}
	log.Printf("transcode: session %s: %s failed (%v); falling back to software encoding", job.sessionID, failed, cause)
	seg := req.SegmentSeconds
	if seg <= 0 {
		seg = defaultSegmentSeconds
	}
	ext := req.Container
	if ext == "" {
		ext = "ts"
	}
	last := job.Written(ext)
	restartN := req.StartNumber
	if last >= req.StartNumber {
		restartN = last
	}
	restartTicks := req.StartTimeTicks + int64(restartN-req.StartNumber)*int64(seg)*ticksPerSecond
	// Remove the playlist and every segment from the restart point on: the
	// last segment may have been cut short by the failure, while the earlier
	// ones are complete and can still be served if the client asks again.
	_ = os.Remove(filepath.Join(job.dir, "main.m3u8"))
	if files, err := filepath.Glob(filepath.Join(job.dir, "seg_*")); err == nil {
		for _, f := range files {
			base := filepath.Base(f)
			var n int
			if _, err := fmt.Sscanf(base, "seg_%05d."+ext, &n); err == nil && n < restartN {
				continue
			}
			_ = os.Remove(f)
		}
	}
	fbReq := req
	fbReq.Encoding.HardwareAccelerationType = "none"
	fbReq.Encoding.EnableHardwareEncoding = false
	fbReq.StartNumber = restartN
	fbReq.StartTimeTicks = restartTicks
	args := buildArgs(fbReq)
	logFile, err := os.OpenFile(filepath.Join(job.dir, "ffmpeg.log"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("%v; fallback log: %w", cause, err)
	}
	_, _ = fmt.Fprintf(logFile, "fallback command: %s %s\n", m.cfg.ffmpegPath(), strings.Join(args, " "))
	cmd := exec.CommandContext(job.ctx, m.cfg.ffmpegPath(), args...)
	cmd.Dir = job.dir
	if fbReq.Subtitle != nil && !fbReq.Subtitle.Bitmap {
		cmd.Env = fontEnv(job.dir, fbReq.FontsDir, m.cfg.FontsDir, defaultFontsDir())
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		logFile.Close()
		return fmt.Errorf("%v; fallback start: %w", cause, err)
	}
	job.mu.Lock()
	job.pid = cmd.Process.Pid
	job.paused = false
	job.mu.Unlock()
	waitErr := cmd.Wait()
	logFile.Close()
	return waitErr
}

// audioEncoder is the ffmpeg encoder that writes codec: the external library
// the reference uses when the build has it (libfdk_aac for AAC, libopus,
// libvorbis and libmp3lame), else the codec's own name.
func (m *Manager) audioEncoder(codec string) string {
	m.encOnce.Do(func() {
		m.encoders = map[string]bool{}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, m.cfg.ffmpegPath(), "-hide_banner", "-encoders").CombinedOutput()
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(out), "\n") {
			if f := strings.Fields(line); len(f) > 1 && strings.HasPrefix(f[0], "A") {
				m.encoders[f[1]] = true
			}
		}
	})
	for _, lib := range map[string][]string{"aac": {"libfdk_aac"}, "opus": {"libopus"}, "vorbis": {"libvorbis"}, "mp3": {"libmp3lame"}}[strings.ToLower(codec)] {
		if m.encoders[lib] {
			return lib
		}
	}
	return codec
}

// audioDropSupported tells whether the ffmpeg binary can drop the packets of a
// copied sound before a time (the "drop" option of the noise bit stream
// filter, which ffmpeg builds older than jellyfin-ffmpeg's do not have):
// without it the sound of a seek close to the end of the file starts with the
// picture.
func (m *Manager) audioDropSupported() bool {
	m.dropOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, m.cfg.ffmpegPath(), "-hide_banner", "-h", "bsf=noise").CombinedOutput()
		m.dropOK = err == nil && strings.Contains(string(out), "-drop ")
	})
	return m.dropOK
}

// evictOverLimit stops the jobs nobody has asked anything from for the
// longest time until the map is back within Config.MaxConcurrentJobs. The
// just-started job is never its own victim.
func (m *Manager) evictOverLimit(current *Job) {
	limit := m.cfg.maxConcurrentJobs()
	if limit <= 0 {
		return
	}
	var evicted []*Job
	m.mu.Lock()
	for len(m.jobs) > limit {
		var victim *Job
		var oldest time.Time
		for _, j := range m.jobs {
			if j == current {
				continue
			}
			t := j.lastRequestTime()
			if victim == nil || t.Before(oldest) || (t.Equal(oldest) && j.sessionID < victim.sessionID) {
				victim = j
				oldest = t
			}
		}
		if victim == nil {
			break
		}
		delete(m.jobs, victim.sessionID)
		evicted = append(evicted, victim)
	}
	cb := m.onStopped
	m.mu.Unlock()
	for _, victim := range evicted {
		log.Printf("transcode: session %s: evicted (over %d concurrent jobs)", victim.sessionID, limit)
		teardown(victim)
		if cb != nil {
			cb(victim.sessionID)
		}
	}
}

// Get returns the running/finished job for sessionID, if any.
func (m *Manager) Get(sessionID string) (*Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[sessionID]
	return j, ok
}

// Stop kills the ffmpeg subprocess (if still running) for sessionID and
// removes its output directory. Safe to call more than once, and safe to
// call for a sessionID with no job (both are no-ops) — callers don't need
// to track whether a job exists before tearing it down (e.g. a session
// close handler that fires unconditionally).
func (m *Manager) Stop(sessionID string) {
	m.mu.Lock()
	job, ok := m.jobs[sessionID]
	cb := m.onStopped
	if ok {
		delete(m.jobs, sessionID)
	}
	m.mu.Unlock()
	if !ok {
		return
	}

	teardown(job)
	if cb != nil {
		cb(sessionID)
	}
}

// killIdle ends the job once the client has not asked for anything for the
// idle window (playback.encodings.R3), and returns when the job ends for any
// other reason first. A job the client keeps asking from is touched on every
// request and never reaches the window; a throttled one is resumed before it
// is killed, so no stopped process is left behind.
func (m *Manager) killIdle(job *Job) {
	after := m.cfg.idleKillAfter()
	if after <= 0 {
		return
	}
	for {
		// poll fine enough that the client's own request cadence (a segment
		// every few seconds) never reads as idle, and coarse enough not to
		// busy-wait on a job that is simply encoding
		wait := min(max(after/10, 100*time.Millisecond), time.Second)
		select {
		case <-job.ctx.Done():
			return
		case <-time.After(wait):
		}
		if job.Idle() < after {
			continue
		}
		m.stopIfCurrent(job)
		return
	}
}

// stopIfCurrent tears job down if it is still the one registered under its
// session ID — a job replaced by a later request under the same key must not
// be killed by the watchdog of the job it replaced.
func (m *Manager) stopIfCurrent(job *Job) {
	m.mu.Lock()
	cur, ok := m.jobs[job.sessionID]
	cb := m.onStopped
	if ok && cur == job {
		delete(m.jobs, job.sessionID)
	} else {
		ok = false
	}
	m.mu.Unlock()
	if ok {
		teardown(job)
		if cb != nil {
			cb(job.sessionID)
		}
	}
}

// teardown kills job's subprocess and removes its output directory.
//
// Canceling the job's context runs exec.CommandContext's default Cancel
// behavior (Process.Kill), which is immediate — this does not wait for the
// subprocess to actually exit before removing the directory. That's
// deliberate: waiting would make teardown's latency depend on how promptly a
// killed ffmpeg process tears down, which is exactly the kind of per-job
// dependency docs/03 says this role shouldn't have. Removing files a
// still-exiting process has open is safe on the filesystems this project
// targets (Linux unlink semantics); the background goroutine from Start still
// runs cmd.Wait and closes the log file independently.
func teardown(job *Job) {
	// a suspended encoder is resumed first: a job that was throttled when it
	// was killed must not leave a stopped process behind
	job.resume()
	job.cancel()
	os.RemoveAll(job.dir)
}
