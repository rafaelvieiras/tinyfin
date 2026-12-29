// Package api implements the HTTP surface described in
// docs/04-api-compatibility.md, on top of the storage.Store interface
// (internal/storage). It is built entirely on stdlib net/http, using Go
// 1.22+ method+pattern routing on http.ServeMux — no third-party router,
// per AGENTS.md principle 2 ("single binary, zero required dependencies by
// default").
//
// Scope for this package right now: authentication (Authorization
// header parsing and token lookup) plus the System/Users endpoints needed to prove
// the auth flow end to end. Library/playback/session endpoints are later
// slices (see the package-level TODO markers, none — deliberately not
// stubbed here at all, to avoid dead routes).
package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/rafaelvieiras/tinyfin/internal/bandwidth"
	"github.com/rafaelvieiras/tinyfin/internal/chapterimg"
	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/imagefetch"
	"github.com/rafaelvieiras/tinyfin/internal/mediasegments"
	"github.com/rafaelvieiras/tinyfin/internal/metadata"
	"github.com/rafaelvieiras/tinyfin/internal/pluginmanager"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/scan"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
	"github.com/rafaelvieiras/tinyfin/internal/telemetry"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
	"github.com/rafaelvieiras/tinyfin/internal/trickplay"
)

// Version is the wire-visible server version reported in PublicSystemInfo
// and SystemInfo. It is the Jellyfin generation Tinyfin implements
// (wire.identity.R1: the reference 12.2 image reports 12.2.0), not a Tinyfin
// release number: jellyfin-web gates features on this value, so a lower one
// makes it offer the older feature set. Two constraints on its shape, both
// found by testing against a real jellyfin-web build:
//
//   - Must be a plain numeric-only semver (no "-dev"/pre-release suffix)
//     — the reference client SDK's compareVersions rejects anything else.
//   - Must be >= @jellyfin/sdk's compiled-in MINIMUM_VERSION, or the
//     client refuses to connect at all ("this server needs to be
//     updated").
const Version = "12.2.0"

// ProductName is the wire-visible product name (PublicSystemInfo.ProductName
// / SystemInfo.ProductName). This is NOT Tinyfin's own identity — it's a
// literal string real Jellyfin clients check against. Confirmed by testing
// against a real jellyfin-android build: jellyfin-sdk-kotlin's
// RecommendedServerDiscovery scores any candidate whose ProductName isn't
// exactly "Jellyfin Server" as BAD (see its PRODUCT_NAME constant), which
// silently sinks an otherwise-perfectly-good connection with no visible
// error beyond a generic "couldn't connect" — jellyfin-web and curl never
// hit this because they don't do this scoring pass at all. Tinyfin's own
// identity is reported instead via ServerName below.
const ProductName = "Jellyfin Server"

// DefaultServerName is Config.ServerName's default when left unset —
// Tinyfin's actual human-facing identity, independent of the wire-protocol
// ProductName constant above.
const DefaultServerName = "Tinyfin"

// Config carries the small set of server-identity knobs main assembles
// before constructing a Server. Everything here has a sensible default so
// a caller can pass a zero Config.
type Config struct {
	// ServerName is the human-facing name reported to clients
	// (PublicSystemInfo.ServerName / SystemInfo.ServerName). Defaults to
	// DefaultServerName.
	ServerName string

	// ServerID is the stable identifier reported as PublicSystemInfo.Id,
	// SystemInfo.Id, AuthenticationResult.ServerId, and UserDto.ServerId.
	// There is no SystemStore/server-identity table yet (only the stores
	// storage.Store composes today), so there is nowhere to persist one —
	// if left empty, NewServer mints a random one for the life of the
	// process. Known simplification: this value is not stable across
	// restarts unless a caller supplies one explicitly.
	ServerID string

	// TranscodeFFmpegPath is the jellyfin-ffmpeg binary path passed through
	// to internal/transcode.Config (docs/07's transcode worker role,
	// Phase 2). Empty means that package's own fallback: look up "ffmpeg"
	// on $PATH.
	TranscodeFFmpegPath string

	// TranscodeFontsDir is a directory of fonts libass uses to burn text
	// subtitles in (internal/transcode.Config.FontsDir). Empty means the
	// system fonts through fontconfig.
	TranscodeFontsDir string

	// TranscodeWorkers is the comma-separated list of remote worker base
	// URLs (docs/23). Empty registers the embedded local worker.
	TranscodeWorkers []string

	// TranscodeSecret is the shared bearer secret sent to remote workers.
	// Never logged. Required when TranscodeWorkers is non-empty.
	TranscodeSecret string

	// TranscodeCapacityCPU/GPU configure each worker's advertised capacity
	// (docs/23). CPU 0 means the embedded local worker uses NumCPU; negative
	// means unlimited. GPU defaults to 0.
	TranscodeCapacityCPU int
	TranscodeCapacityGPU int

	// TranscodeMaxPerUser bounds running jobs per owner. Zero uses the
	// scheduler default (3); negative disables the quota.
	TranscodeMaxPerUser int

	// TranscodeQueueTimeout bounds admission wait before ErrBusy/503. Zero
	// uses the scheduler default (15s).
	TranscodeQueueTimeout time.Duration

	// Telemetry is the recorder used by the scheduler and future analytics
	// endpoints (docs/24). Nil creates a new bounded recorder in NewServer.
	Telemetry *telemetry.Recorder

	// TMDBAPIKey configures internal/scan's metadata.Provider (Phase 3,
	// docs/08 and docs/00-decision-log.md's D3) as a metadata.TMDBProvider.
	// Empty means metadata.NoopProvider{}: the scanner still catalogs
	// every item from filename-derived data alone (see that package's doc
	// comment), just without remote enrichment. When MetadataPluginPath is
	// set the key is passed in MetadataPluginConfig instead and this field
	// only remains the fallback for an in-process deployment with no plugin.
	TMDBAPIKey string

	// MetadataPluginPath is a metadata plugin executable started as a
	// subprocess (docs/18-metadata-plugins.md, D18, docs/20-bundled-plugins.md).
	// Empty uses the in-process TMDBProvider or NoopProvider above.
	MetadataPluginPath string

	// MetadataPluginArgs are arguments passed to MetadataPluginPath. For the
	// bundled plugin they are `plugin tmdb` (docs/20); configuration never
	// travels here.
	MetadataPluginArgs []string

	// MetadataPluginBundled marks MetadataPluginPath as the server executable
	// re-entered as a bundled plugin, reported as source "bundled" in the
	// registry instead of "configured".
	MetadataPluginBundled bool

	// MetadataPluginConfig is the raw JSON object passed once to the
	// plugin's initialize request. It may carry credentials (for the TMDB
	// plugin: {"api_key":"..."}); it never appears in process arguments.
	MetadataPluginConfig string

	// Plugins is the process-local registry exposed by /v1/plugins and the
	// plugins page (docs/19). Nil leaves the server's native surface with
	// an empty registry.
	Plugins *pluginregistry.Registry

	// PluginManager owns installed external plugins, repositories and the
	// write-only TMDB configuration (docs/21). Nil keeps the flag/env-only
	// metadata provider behavior.
	PluginManager *pluginmanager.Manager

	// ScanFFprobePath is the ffprobe binary internal/scan uses to extract
	// technical media info while cataloging. Empty means "ffprobe" on
	// $PATH, matching TranscodeFFmpegPath's analogous fallback.
	ScanFFprobePath string

	// ScanImageDir is where internal/scan downloads and caches
	// metadata.Provider-returned artwork. Empty disables provider image
	// download (see scan.Config.ImageDir's doc comment) — items are still
	// fully cataloged, just without downloaded artwork beyond whatever a
	// library folder's own poster.jpg/fanart.jpg already provides.
	ScanImageDir string

	// ImageHosts is the operator's allowlist of hosts a downloaded image may
	// come from beyond public addresses — a host name, an IP or a CIDR each
	// (TINYFIN_IMAGE_HOSTS / -image-hosts). It covers both downloads the
	// server makes on its own: the scanner's provider artwork, and an actor
	// photo an NFO file names, which is untrusted input from inside the
	// library. Empty allows public addresses only (internal/imagefetch).
	ImageHosts []string

	// ScanConcurrency bounds per-library scan workers (0 = scanner default).
	ScanConcurrency int
	// ScanProbeConcurrency bounds simultaneous ffprobe processes across all
	// scans (0 = ScanConcurrency).
	ScanProbeConcurrency int
	// ScanLibraryParallelism bounds how many libraries scan at once during
	// a refresh (0 = 3).
	ScanLibraryParallelism int
	// ScanForceProbe disables the incremental skip (re-probes every file).
	ScanForceProbe bool

	// TrickplayConcurrency bounds the ffmpeg processes generating trickplay
	// sheets at once (0 = 1; each runs single-threaded).
	TrickplayConcurrency int

	// DataDir is the real directory holding the SQLite database file and
	// its sidecar files (server-id, scan image cache) — cmd/tinyfin/main.go
	// passes filepath.Dir of its -data flag. Tinyfin has no separate
	// config/cache/log/metadata directory taxonomy the way the reference
	// server does (it keeps everything next to the database), so this one
	// path is the honest answer for every one of those concepts where a
	// caller (system_info_storage.go) needs to report on them. Empty is a
	// valid zero value only in tests that don't exercise that handler.
	DataDir string

	// WebDir is the resolved, existence-checked jellyfin-web directory
	// main.go serves at /web/ (empty/unset if no web UI is bundled — the
	// common non-WITH_WEB deployment, docs/00's D9). Kept here, rather than
	// re-stat'd independently, so system_info_storage.go's "is there a web
	// bundle to report on at all" question always agrees with what main.go
	// actually decided to serve.
	WebDir string

	// QuickConnectDisabled turns the QuickConnect sign-in flow off: the
	// zero value leaves it enabled, as the official clients expect.
	QuickConnectDisabled bool

	// ImageCacheDir is where served item images are copied so a client that
	// scrolls a library does not pull the same poster off a remote media
	// mount on every request (imagecache.go). Empty, or ImageCacheBytes
	// zero/negative, disables the cache: the image routes keep working
	// straight from the library, only slower.
	ImageCacheDir string

	// ImageCacheBytes is the cache's size budget in bytes; past it the least
	// recently used copies are deleted. cmd/tinyfin/main.go passes the
	// -image-cache-size flag (megabytes) scaled here.
	ImageCacheBytes int64

	// ListenPort is the TCP port this process serves HTTP on, when the
	// caller knows it (cmd/tinyfin splits it out of -addr). The discovery
	// reply announces it, so a client is never sent to a port nothing
	// answers on; zero means "not known" and the network section's
	// InternalHttpPort applies instead (DIV-38, docs/16).
	ListenPort int

	// DiscoveryUDPAddr is the UDP address the client discovery responder
	// listens on ("[host]:7359"), the port a Jellyfin client broadcasts to
	// when it does not know the server's address yet. Empty disables the
	// responder — production sets it (cmd/tinyfin's -discovery-addr flag),
	// while tests that build a server leave it empty so they never race for
	// the one fixed port. See internal/api/discovery.go and docs/16.
	DiscoveryUDPAddr string

	// Native is the optional bridge to the native /v1 surface
	// (docs/17-native-api.md). nil means no native surface: native tokens
	// resolve as unknown, the configuration-page routes answer [] and 404.
	Native NativeBridge
}

// Server is the API/metadata role's HTTP surface (docs/03). The zero value
// is not usable — construct with NewServer.
type Server struct {
	// monitorKick wakes the real-time monitor's reconcile loop (kickMonitor).
	monitorKick chan struct{}

	store     storage.Store
	cfg       Config
	mux       *http.ServeMux
	transcode *transcode.Scheduler
	telemetry *telemetry.Recorder
	// bandwidth tracks live per-session media bytes in process memory
	// (docs/24, D29); nil tests may set their own tracker.
	bandwidth *bandwidth.Tracker
	// encMu guards encodings (the play session of each running encode) and
	// hlsSessions ("<item>|<PlaySessionId>" -> the transcode job key it is
	// currently served from, so a change of track in a session stops the old
	// job).
	encMu       sync.Mutex
	encodings   activeEncodings
	hlsSessions map[string]string
	// jobStripes serializes the lookup/start/replace path for the same HLS
	// job key without a global lock: queue admission may wait, and requests
	// for other keys/users must not block behind it.
	jobStripes [64]sync.Mutex
	scanner    *scan.Scanner
	// imageCache holds copies of the images already served (imagecache.go);
	// nil when the cache is disabled.
	imageCache *imageCache
	// personImageFetcher downloads an actor photo the first time a client
	// asks for it (person_image.go); the flights collapse concurrent
	// requests for the same person into one download.
	personImageFetcher personImageFetcher
	personFlights      personImageFlights
	// personSources remembers, briefly, which path sources name a file that is
	// really there (person_image.go).
	personSources personSourceLookup
	// personImageClock is time.Now in production and a fixed clock in tests,
	// so the negative cache's retry window is testable.
	personImageClock func() time.Time
	trickplay        *trickplay.Generator
	chapterimg       *chapterimg.Generator
	mediaSegments    *mediasegments.Generator
	scanState        *scanTracker
	taskRTOnce       sync.Once
	taskRTv          *taskRuntime
	// scanLibSem bounds libraries scanning concurrently (runScan).
	scanLibSem chan struct{}
	sessions   *sessionRegistry
	hub        *wsHub
	libPush    libraryPush
	quick      *quickConnectState
	// qcOverride is the runtime QuickConnect setting: 0 unset (the
	// command-line default applies), 1 enabled, 2 disabled.
	qcOverride atomic.Int32
	pinLimit   *pinThrottle
	// localNet is the runtime LocalNetworkSubnets setting (nil: unset).
	localNet atomic.Pointer[localNetwork]
	// remoteAccessOff is the network EnableRemoteAccess=false setting: a
	// caller outside the local network is answered 503.
	remoteAccessOff atomic.Bool
	// discoveryConn is the bound client-discovery socket (nil when the
	// responder is disabled or failed to bind) and discoveryAddr its
	// address, kept for GET-on-tests and for Shutdown's unbind.
	discoveryConn atomic.Pointer[net.UDPConn]
	discoveryAddr atomic.Pointer[string]
	// serverName is the runtime ServerName setting (startup wizard or
	// POST /System/Configuration); nil means cfg.ServerName applies.
	serverName atomic.Pointer[string]
	// wizardDone latches once setup is known complete, so the hot
	// StartupWizardCompleted reads never touch the store afterwards.
	wizardDone atomic.Bool
	// wizardMu serializes the wizard's state transitions (first account,
	// completion) so two concurrent posts cannot both win.
	wizardMu sync.Mutex
	// baseCtx is the context the server's long-lived loops run under, and
	// baseCancel is how Shutdown ends them; bg counts those loops so
	// Shutdown waits for them. A server that nobody shuts down (every test
	// that builds one) keeps writing to its data directory until the
	// process ends, which is how a temp directory removal used to race a
	// background write.
	baseCtx    context.Context
	baseCancel context.CancelFunc
	bg         sync.WaitGroup
	// native is the bridge to the native surface, set from Config.Native or
	// SetNative (cmd/tinyfin wires the circular PolicySource/NativeBridge
	// pair after both servers exist). Guarded because tests may set it
	// while another goroutine reads it.
	nativeMu sync.RWMutex
	native   NativeBridge

	// providerCloser closes a metadata plugin subprocess on Shutdown.
	providerCloser    io.Closer
	providerCloseOnce sync.Once
	providerManager   *metadataProviderManager
	// plugins is the shared plugin registry (docs/19); nil is an empty one.
	plugins *pluginregistry.Registry
	// pluginManager owns installed plugin subprocesses (docs/21).
	pluginManager *pluginmanager.Manager
}

// NewServer builds a Server backed by store, applying cfg defaults where
// left zero. Call Handler to get the http.Handler to pass to
// http.ListenAndServe (or http.Server.Handler).
func NewServer(store storage.Store, cfg Config) *Server {
	if cfg.ServerName == "" {
		cfg.ServerName = DefaultServerName
	}
	if cfg.ServerID == "" {
		cfg.ServerID = randomID()
	} else if n, ok := guid.Normalize(cfg.ServerID); ok {
		cfg.ServerID = n
	}

	providerManager := newMetadataProviderManagerWithStore(cfg, store, cfg.PluginManager)
	if cfg.PluginManager != nil {
		cfg.PluginManager.AddConfigListener("tmdb", func(ctx context.Context) {
			if err := providerManager.Reload(ctx); err != nil {
				log.Printf("tinyfin: reloading metadata provider: %v", err)
			}
		})
	}

	telemetryRecorder := cfg.Telemetry
	if telemetryRecorder == nil {
		telemetryRecorder = telemetry.NewRecorder(0)
	}
	localTranscode := transcode.New(transcode.Config{
		FFmpegPath: cfg.TranscodeFFmpegPath,
		FontsDir:   cfg.TranscodeFontsDir,
		KeyFrames:  keyFrameStore{store: store},
		// job output lives under the data directory, beside the stills
		// and the cache, the way the reference keeps its transcodes
		// inside its own config volume rather than in a temporary
		// directory nobody owns (issue #78 sweeps them at startup)
		WorkDir: cfg.DataDir,
	})
	var workers []transcode.Worker
	if len(cfg.TranscodeWorkers) == 0 {
		cpu := cfg.TranscodeCapacityCPU
		if cpu == 0 {
			cpu = transcode.DefaultCPUCapacity()
		}
		workers = append(workers, transcode.NewLocalWorker("local", localTranscode, transcode.Capacity{
			CPU: cpu,
			GPU: cfg.TranscodeCapacityGPU,
		}))
	} else {
		if cfg.TranscodeSecret == "" {
			log.Printf("tinyfin: remote transcode workers configured without a transcode secret")
		}
		for _, baseURL := range cfg.TranscodeWorkers {
			w, err := transcode.NewRemoteWorker(baseURL, cfg.TranscodeSecret, nil)
			if err != nil {
				log.Printf("tinyfin: transcode worker unavailable: %v", err)
				continue
			}
			workers = append(workers, w)
		}
		if len(workers) == 0 {
			log.Printf("tinyfin: no remote transcode worker reachable; using the embedded local worker")
			cpu := cfg.TranscodeCapacityCPU
			if cpu == 0 {
				cpu = transcode.DefaultCPUCapacity()
			}
			workers = append(workers, transcode.NewLocalWorker("local", localTranscode, transcode.Capacity{
				CPU: cpu,
				GPU: cfg.TranscodeCapacityGPU,
			}))
		}
	}
	scheduler := transcode.NewScheduler(transcode.SchedulerConfig{
		Workers:      workers,
		MaxPerUser:   cfg.TranscodeMaxPerUser,
		QueueTimeout: cfg.TranscodeQueueTimeout,
		Telemetry:    telemetryRecorder,
		LocalManager: localTranscode,
		OnHistory: []func(transcode.HistoryEvent){func(ev transcode.HistoryEvent) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := recordTranscodeHistory(ctx, store, ev); err != nil {
				log.Printf("api: recording transcode history: %v", err)
			}
		}},
	})

	s := &Server{
		store:     store,
		cfg:       cfg,
		mux:       http.NewServeMux(),
		transcode: scheduler,
		telemetry: telemetryRecorder,
		bandwidth: bandwidth.NewTracker(bandwidth.Config{}),
		scanner: scan.New(store, providerManager, scan.Config{
			FFprobePath:      cfg.ScanFFprobePath,
			ImageDir:         cfg.ScanImageDir,
			ImageHosts:       cfg.ImageHosts,
			Concurrency:      cfg.ScanConcurrency,
			ProbeConcurrency: cfg.ScanProbeConcurrency,
			ForceProbe:       cfg.ScanForceProbe,
			DataDir:          cfg.DataDir,
			ProviderFor: func(lib storage.Library) metadata.Provider {
				return newLibraryMetadataProvider(providerManager, lib.LibraryOptions)
			},
		}),
		personImageFetcher: imagefetch.New(cfg.ImageHosts),
		personImageClock:   time.Now,
		scanLibSem:         make(chan struct{}, scanLibParallelism(cfg.ScanLibraryParallelism)),
		scanState:          &scanTracker{},
		sessions:           newSessionRegistry(store),
		hub:                newWSHub(),
		quick:              newQuickConnectState(),
		pinLimit:           newPinThrottle(),
		native:             cfg.Native,
		providerCloser:     providerManager,
		providerManager:    providerManager,
		plugins:            cfg.Plugins,
		pluginManager:      cfg.PluginManager,
	}
	s.registerMetadataPlugin(cfg, providerManager)
	// Sessions persisted by a previous run are listed again before any client
	// reports (sessions.go's restore): a restart must not empty GET /Sessions.
	s.sessions.restore(context.Background())
	s.imageCache = newImageCache(cfg.ImageCacheDir, cfg.ImageCacheBytes)
	s.trickplay = trickplay.New(store, cfg.TranscodeFFmpegPath, cfg.DataDir, cfg.TrickplayConcurrency,
		func() trickplay.Options { return s.trickplayOptions(context.Background()) })
	s.chapterimg = chapterimg.New(store, cfg.TranscodeFFmpegPath, cfg.DataDir,
		func() chapterimg.Options { return s.chapterOptions(context.Background()) })
	s.mediaSegments = mediasegments.New(store, s.chapterSegmentPatterns)
	s.registerChapterSegmentsPlugin()
	s.scanner.SetChapterOptions(func() chapterimg.Options { return s.chapterOptions(context.Background()) })
	// the job directories of a previous run are nobody's: their ffmpeg is
	// gone, so a directory that exists here is a film's worth of segments
	// nobody will ever serve (issue #78; the reference sweeps them from a
	// scheduled task instead)
	s.transcode.AddOnStopped(s.forgetHLSEncoding)
	if err := s.transcode.SweepOrphans(); err != nil {
		log.Printf("transcode: leftover job directories were not swept: %v", err)
	}
	s.loadRuntimeSettings()
	s.monitorKick = make(chan struct{}, 1)
	s.loadLocalNetwork()
	s.routes()
	s.baseCtx, s.baseCancel = context.WithCancel(context.Background())
	// Ensure today's library snapshot and the retained history window exist
	// before the first request is served (docs/24, D28). This runs before the
	// background loops start so startup latency never races their timers.
	startupNow := time.Now().UTC()
	if _, err := s.recordDailyLibrarySnapshots(context.Background(), startupNow); err != nil {
		log.Printf("api: recording startup library snapshots: %v", err)
	}
	if _, err := s.pruneAnalyticsHistory(context.Background(), startupNow); err != nil {
		log.Printf("api: pruning analytics history at startup: %v", err)
	}
	s.background(s.runWSWatchdog)
	s.background(s.runLibraryMonitor)
	s.background(s.runTaskScheduler)
	s.background(s.runAnalyticsHistory)
	s.background(s.runBandwidthSampler)
	if cfg.DiscoveryUDPAddr != "" {
		s.background(s.runDiscovery)
	}
	return s
}

// background starts one of the server's long-lived loops under baseCtx and
// counts it, so Shutdown can wait for it to return.
func (s *Server) background(loop func(context.Context)) {
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		loop(s.baseCtx)
	}()
}

// Shutdown ends what the server started in the background and waits for it:
// the socket watchdog, the library monitor, the task scheduler, and any
// chapter or trickplay batch still running, which is stopped the way the stop
// button stops it. Requests in flight belong to http.Server.Serve, so close
// that first (cmd/tinyfin does). Calling it twice is harmless.
func (s *Server) Shutdown() {
	if s.baseCancel == nil {
		return
	}
	s.baseCancel()
	if s.transcode != nil {
		s.transcode.Close()
	}
	s.closeDiscovery()
	s.scanState.cancelAll()
	s.chapterimg.CancelTask()
	s.trickplay.CancelTask()
	if s.mediaSegments != nil {
		s.mediaSegments.CancelTask()
	}
	s.bg.Wait()
	s.chapterimg.Wait()
	s.trickplay.Wait()
	if s.mediaSegments != nil {
		s.mediaSegments.Wait()
	}
	s.providerCloseOnce.Do(func() {
		if s.providerCloser != nil {
			if err := s.providerCloser.Close(); err != nil {
				log.Printf("tinyfin: closing metadata plugin: %v", err)
			}
		}
		if s.pluginManager != nil {
			if err := s.pluginManager.Close(); err != nil {
				log.Printf("tinyfin: closing plugin manager: %v", err)
			}
		}
	})
}

// Telemetry returns the shared in-process recorder the native analytics
// routes read (docs/24).
func (s *Server) Telemetry() *telemetry.Recorder {
	if s == nil {
		return nil
	}
	return s.telemetry
}

// PlaybackActivity reports the current in-process session count and how
// many sessions are playing an item, for the admin analytics overview.
func (s *Server) PlaybackActivity() (sessions, playing int) {
	if s.sessions == nil {
		return 0, 0
	}
	return s.sessions.activity()
}

// BandwidthSnapshot returns the live per-session bandwidth snapshot for the
// native analytics read routes (docs/24, D29). A nil tracker answers the
// documented empty shape.
func (s *Server) BandwidthSnapshot() bandwidth.Snapshot {
	if s == nil || s.bandwidth == nil {
		return bandwidth.EmptySnapshot(time.Now().UTC())
	}
	return s.bandwidth.Snapshot()
}

// runBandwidthSampler samples the live bandwidth window once a second so the
// since-start combined peak and the telemetry gauges/histogram stay current
// even when nobody polls the read route. Shutdown stops it through baseCtx.
func (s *Server) runBandwidthSampler(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.sampleBandwidth()
		}
	}
}

// sampleBandwidth snapshots the tracker and emits the catalogued bandwidth
// telemetry metrics. The snapshot itself advances the peak calculation.
func (s *Server) sampleBandwidth() {
	if s == nil || s.bandwidth == nil {
		return
	}
	snap := s.bandwidth.Snapshot()
	if s.telemetry == nil {
		return
	}
	s.telemetry.Gauge(telemetry.MetricBandwidthCombinedBPS, float64(snap.CombinedBitrateBPS))
	s.telemetry.Gauge(telemetry.MetricBandwidthActiveSessions, float64(snap.ActiveSessions))
	for _, session := range snap.Sessions {
		s.telemetry.Observe(telemetry.MetricBandwidthSessionBPS, float64(session.BitrateBPS))
	}
}

// TranscodeSnapshot returns a consistent snapshot of the scheduler/queue
// state for the native transcode read routes (docs/23, docs/24). A nil
// scheduler answers an empty snapshot.
func (s *Server) TranscodeSnapshot() transcode.SchedulerSnapshot {
	if s == nil || s.transcode == nil {
		return transcode.SchedulerSnapshot{GeneratedAt: time.Now().UTC()}
	}
	return s.transcode.Snapshot()
}

// scanRun is one library scan in the current batch: which library it reads,
// the percentage the scanner last reported for it, and the last whole
// percentage that was pushed to the sockets (so a scan that reports hundreds
// of small steps still sends at most one task-list update per percentage
// point). A finished run stays in the batch — at 100% — until the batch goes
// idle, which is what keeps the task's percentage from falling when a fast
// library finishes ahead of the slow ones: dropping it from the average would
// move the bar backwards, and a dashboard showing a scan going from 47% to 38%
// looks broken.
type scanRun struct {
	libID    storage.LibraryID
	progress float64
	pushed   float64
	finished bool
}

// scanTracker records the in-process state of the one background operation
// this project has today — a library scan (runScan) — so GET /ScheduledTasks
// (scheduled_tasks.go) can honestly report whether one is currently running,
// how far along it is, and when one last finished, without a real
// task-scheduling engine behind it. runScan always executes on its own
// goroutine (library_admin.go, item_refresh.go), and more than one can run
// concurrently (POST /Library/Refresh fires one per library) — runs counts
// concurrent scans rather than being a bool, so the "is anything running"
// answer stays correct until every one of them has finished, and the task's
// percentage is the mean of their own reported percentages.
//
// The same runs also answer GET /Library/VirtualFolders's per-library
// RefreshStatus/RefreshProgress (libProgress): the reference server reports a
// single-library refresh there — observed live, POST
// /Items/{libraryId}/Refresh made that one library report Active 0 -> 18.64 ->
// 75.41 while the RefreshLibrary task stayed Idle. Tinyfin deliberately keeps
// the batch task reporting that scan too (docs/00-decision-log.md's D- entry),
// because a dashboard watching only the task would otherwise show nothing at
// all for a single-library scan; the per-library fields are reported as well,
// so both readers see the truth.
//
// lastStart/lastEnd/lastErr describe only the single most recently
// started/finished scan, not a per-run history — a known simplification that
// matches this type's existing scope, not a new one.
type scanTracker struct {
	mu            sync.Mutex
	runs          map[int]*scanRun
	cancels       map[int]context.CancelFunc
	seq           int
	lastStart     time.Time
	lastEnd       time.Time
	lastErr       error
	lastCancelled bool
}

// begin registers a scan of lib and stores cancel so cancelAll can stop it.
// The returned id addresses the run for progress updates and end.
func (t *scanTracker) begin(libID storage.LibraryID, cancel context.CancelFunc) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.runs == nil {
		t.runs = map[int]*scanRun{}
		t.cancels = map[int]context.CancelFunc{}
	}
	if !t.anyRunningLocked() {
		// A new batch starts once every scan of the previous one has
		// finished; the finished runs are kept until then (see scanRun).
		t.runs = map[int]*scanRun{}
		t.lastCancelled = false
	}
	t.seq++
	id := t.seq
	t.runs[id] = &scanRun{libID: libID}
	t.cancels[id] = cancel
	t.lastStart = time.Now().UTC()
	return id
}

// setProgress records the percentage the scanner reported for one run and
// reports whether a whole percentage point has been crossed since the last
// push — the caller publishes the task list to the sockets on those steps,
// which is what makes a dashboard's progress bar move during a long scan.
func (t *scanTracker) setProgress(id int, pct float64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	run, ok := t.runs[id]
	if !ok || run.finished {
		return false
	}
	if pct > run.progress {
		run.progress = pct
	}
	if run.progress-run.pushed < 1 {
		return false
	}
	run.pushed = run.progress
	return true
}

// end marks a run finished and records its outcome. The run itself stays in
// the batch until the batch goes idle (scanRun's doc comment).
func (t *scanTracker) end(id int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if run, ok := t.runs[id]; ok {
		run.finished = true
		run.progress = 100
	}
	delete(t.cancels, id)
	t.lastEnd = time.Now().UTC()
	t.lastErr = err
}

// anyRunningLocked reports whether any run of the current batch is still in
// flight. Callers hold t.mu.
func (t *scanTracker) anyRunningLocked() bool {
	for _, run := range t.runs {
		if !run.finished {
			return true
		}
	}
	return false
}

// cancelAll cancels every in-flight scan and reports whether there was one.
func (t *scanTracker) cancelAll() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.cancels {
		c()
	}
	if len(t.cancels) > 0 {
		t.lastCancelled = true
	}
	return len(t.cancels) > 0
}

// progress returns the task's CurrentProgressPercentage: the mean of the
// batch's scans, a finished one counting as 100. A batch of libraries therefore
// creeps up as each one advances instead of jumping only when a whole library
// finishes, it never goes backwards, and a scan of exactly one library reports
// that library's own progress — the case that used to sit frozen at 0% for the
// whole run.
func (t *scanTracker) progress() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.runs) == 0 {
		return 0
	}
	var sum float64
	for _, run := range t.runs {
		sum += run.progress
	}
	return sum / float64(len(t.runs))
}

// libProgress reports one library's own RefreshStatus and RefreshProgress:
// Active plus the percentage of the scan reading it, or Idle. A finished run
// no longer counts as scanning its library, and the newest unfinished run wins
// when the same library is somehow scanning twice.
func (t *scanTracker) libProgress(libID storage.LibraryID) (status string, pct float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	status = "Idle"
	newest := 0
	for id, run := range t.runs {
		if run.finished || run.libID != libID || id < newest {
			continue
		}
		status, pct, newest = "Active", run.progress, id
	}
	return status, pct
}

// snapshot reports whether a scan is currently in flight and the start/
// outcome of the most recently finished one (zero time.Time for both if
// none has finished yet this process's lifetime).
func (t *scanTracker) snapshot() (running bool, lastStart, lastEnd time.Time, lastErr error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.anyRunningLocked(), t.lastStart, t.lastEnd, t.lastErr
}

func scanLibParallelism(n int) int {
	if n <= 0 {
		return 3
	}
	return n
}

// runScan runs a full Scanner pass over lib in the background, logging its
// outcome — the same "outlives the triggering request" pattern
// hls.go/ensureTranscodeJob's doc comment documents for transcode jobs:
// library_admin.go's handlers return as soon as the scan is *queued*, not
// once it *completes*, matching how a real client's dashboard expects
// Library/Refresh and a refreshLibrary=true VirtualFolders call to behave
// (a background operation it can poll/observe progress on, once this
// project has a task-progress endpoint — not yet, a known gap).
func (s *Server) runScan(lib storage.Library) {
	s.runScanCtx(context.Background(), lib)
}

// runScanCtx is runScan with a caller-prepared context (scan.WithoutCollections).
func (s *Server) runScanCtx(ctx context.Context, lib storage.Library) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	runID := s.scanState.begin(lib.ID, cancel)
	s.notifyScheduledTasks(ctx, true)
	// Bound how many libraries scan at once; the scan counts as running
	// while it waits for a slot.
	s.scanLibSem <- struct{}{}
	defer func() { <-s.scanLibSem }()
	var stats scan.Stats
	var err error
	s.trackLibraryChanges(ctx, lib.ID, func() {
		stats, err = s.scanner.ScanLibraryWithProgress(ctx, lib, func(pct float64) {
			// One task-list push per percentage point crossed: a scan that
			// reports many small steps must not flood the socket.
			if s.scanState.setProgress(runID, pct) {
				s.notifyScheduledTasks(ctx, false)
			}
		})
	})
	s.scanState.end(runID, err)
	s.notifyScanEnded(ctx)
	if err == nil {
		// The library's card image is composed from its own artwork, so it can
		// only be built once the pass has cataloged what the library holds
		// (library_image.go).
		s.ensureLibraryImage(context.WithoutCancel(ctx), lib)
	}
	if err != nil {
		log.Printf("api: scanning library %q: %v", lib.Name, err)
		return
	}
	// Seek thumbnails follow the scan (and, when the library switched them
	// off, are removed). The options are read again: they may have been
	// saved while the scan was queued.
	if fresh, err := s.store.GetLibrary(ctx, lib.ID); err == nil {
		lib = fresh
	}
	s.trickplay.EnqueueLibrary(lib, forceTrickplay(ctx))
	s.chapterimg.EnqueueLibrary(lib)
	log.Printf("api: scanned library %q: %d items cataloged (%d probed, %d unchanged) in %s, %d enriched, %d warnings",
		lib.Name, stats.ItemsScanned, stats.ItemsProbed, stats.ItemsSkipped, stats.Duration.Round(time.Millisecond), stats.ItemsEnriched, len(stats.Errors))
}

// notifyScanEnded pushes the task list after a scan finished. The push must
// outlive a cancelled scan: with the cancelled ctx the websocket write fails
// and a dashboard that stopped the task never learns it is idle (its
// progress readout would stay on screen, admin.tasks.R12).
func (s *Server) notifyScanEnded(ctx context.Context) {
	s.notifyScheduledTasks(context.WithoutCancel(ctx), true)
}

// runItemRefresh re-enriches one catalog item against the configured
// metadata.Provider (scanner.RefreshItem) in the background.
//
// Deliberately does NOT touch scanState/notifyScheduledTasks the way runScan
// does: an early version of this function did, on the reasoning that
// item_refresh.go's single-item branch used to be an honest no-op and
// sharing scanState would at least make *something* show as running once it
// stopped being one. a reporter caught the real bug that introduced: GET
// /ScheduledTasks reports exactly one synthetic task, "Scan Media
// Libraries" (Key/Id "RefreshLibrary", scheduled_tasks.go), and
// jellyfin-web's Dashboard "Scan All Libraries" button spins/disables
// itself for as long as that one task's State isn't Idle — sharing
// scanState meant refreshing any single item's metadata made that button
// spin too, with no library scan running at all, a variant of the exact bug
// this session opened with. Confirmed live in jellyfin-web's own source: a
// single-item refresh never touches GET /ScheduledTasks or the
// ScheduledTasksInfo WebSocket message at all — it's tracked entirely
// separately, via BaseItemDto.RefreshProgress/RefreshStatus fields on the
// item itself plus a per-item RefreshProgress WebSocket message
// (react-client's emby-itemrefreshindicator/RefreshIndicator.tsx,
// subscribing by ItemId). Tinyfin doesn't implement that per-item
// mechanism yet — a documented gap (docs/11), not something this function
// should paper over by borrowing the library-scan tracker.
func (s *Server) runItemRefresh(itemID storage.ItemID, replaceImages bool) {
	// What the refresh changes is pushed to the sockets as a LibraryChanged
	// batch (ws.library.R*): the item itself is always an update, and what
	// the re-walk of a folder added or forgot comes with it.
	if item, err := s.store.GetItem(context.Background(), itemID); err == nil && item.LibraryID != "" {
		s.trackLibraryChanges(context.Background(), item.LibraryID, func() { s.refreshItemNow(itemID, replaceImages) })
		d := newLibDelta()
		d.updated[string(itemID)] = item.LibraryID
		s.queueLibraryChange(d)
		return
	}
	s.refreshItemNow(itemID, replaceImages)
}

func (s *Server) refreshItemNow(itemID storage.ItemID, replaceImages bool) {
	// A folder (series, season, folder of a library) is re-walked first: what
	// is new on disk is cataloged and what is gone is forgotten, like a
	// library scan does for the part of the library it stands for.
	if present, err := s.scanner.RescanFolder(context.Background(), itemID); err != nil {
		log.Printf("api: rescanning folder %s: %v", itemID, err)
	} else if !present {
		return
	}
	if err := s.scanner.RefreshItem(context.Background(), itemID, replaceImages); err != nil {
		log.Printf("api: refreshing item %s: %v", itemID, err)
	}
}

// Handler returns the complete http.Handler for the server: case-insensitive
// path normalization (routing.go), then route dispatch wrapped in the
// auth-parsing middleware (see auth.go for why this is a single
// always-applied wrapper rather than N per-route wrappers), all wrapped in
// CORS handling (cors.go) so a browser-hosted client on another origin can
// reach any route, auth-preflight included, with access logging outermost
// so it sees the request exactly as the client sent it and the real final
// status code. The path shape rule (one trailing slash ignored, empty
// segments refused: wire.path.R1-R2) runs just inside CORS, before anything
// else looks at the path.
func (s *Server) Handler() http.Handler {
	// withGzip sits closest to the routes: it must see the Content-Type a
	// handler set and must not sit between a websocket upgrade and the
	// concrete writer.
	return withAccessLog(withCORS(withTrailingSlash(withCanonicalIDs(s.withAuthContext(s.withNativeScope(withCaseInsensitivePaths(withGzip(s.mux))))))))
}

// statusRecorder captures the status code a handler wrote, since
// http.ResponseWriter has no getter for it — withAccessLog needs the real
// value, not an assumption of 200, to be useful for diagnosing exactly
// which request a client-side "404"/"source error" corresponds to.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap exposes the underlying ResponseWriter to net/http's
// http.ResponseController — the standard-library-documented mechanism for
// a wrapper type to stay transparent to a capability check on the
// concrete writer it wraps (Hijack, Flush, ...). Without this,
// websocket.Accept (websocket.go) can't upgrade the connection at all: it
// only ever sees this wrapper, not the concrete *http.response underneath
// that actually implements http.Hijacker, and fails the upgrade with a 501
// — found by a real test (websocket_test.go) dialing /socket through the
// full middleware chain, not by inspection.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// withAccessLog logs method, path+query, status, duration and the client that
// made the request for every request. Added while debugging a real
// jellyfin-android client's video playback failing with "Source error" / HTTP
// 404: nothing in this project logged incoming requests at all, so there was no
// way to see what URL the native ExoPlayer data source actually requested (its
// own logcat trace doesn't include it) without this.
//
// The client naming came later, from a second real triage: a production server
// answered a repeated ~130 MB library sweep every fifteen minutes, and the log
// could not say which of the clients on that network was asking. Nothing in a
// path distinguishes them — four different apps can request the same
// /Items?Recursive=true — but the client-identification header every official
// client already sends does.
func withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("tinyfin: %s %s %d %s%s", r.Method, r.URL.RequestURI(), rec.status, time.Since(start), accessLogClient(r))
	})
}

// accessLogClientFieldMax bounds each client-identification value in the access
// log. The values are the client's own bytes and nothing in this server limits
// their length; a line that one request can make megabytes long is a line that
// buries the request after it.
const accessLogClientFieldMax = 64

// accessLogClient renders the client, version and device off the request's
// MediaBrowser authorization header as a suffix for the access log — empty when
// the request carries no such header (an API key, a discovery probe, an
// anonymous request), so those lines stay exactly as short as they were.
//
// Parsed here rather than read out of AuthContext because withAccessLog is the
// outermost middleware, on purpose: it has to log the requests that the handler
// chain below it rejects, and those never reach withAuthContext.
func accessLogClient(r *http.Request) string {
	client, device, _, version, _ := parseEmbyAuth(r.Header.Get("Authorization"))
	var b strings.Builder
	for _, f := range []struct{ name, value string }{
		{"client", client},
		{"version", version},
		{"device", device},
	} {
		if f.value == "" {
			continue
		}
		b.WriteString(" ")
		b.WriteString(f.name)
		b.WriteString("=")
		b.WriteString(strconv.Quote(accessLogField(f.value)))
	}
	return b.String()
}

// accessLogField truncates and leaves escaping to strconv.Quote: a client name
// carrying a newline must not be able to start a second, forged log line.
func accessLogField(v string) string {
	if utf8.RuneCountInString(v) <= accessLogClientFieldMax {
		return v
	}
	runes := []rune(v)
	return string(runes[:accessLogClientFieldMax]) + "..."
}

// withTrailingSlash implements wire.path.R1-R2: a request path that ends in
// one slash is served exactly like the same path without it, for every
// route and method; a path with an empty segment (two slashes in a row,
// anywhere) is a plain 404. Without the second half http.ServeMux would
// answer such paths with a redirect to the cleaned form.
func withTrailingSlash(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.Contains(p, "//") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(p) > 1 && strings.HasSuffix(p, "/") {
			r2 := new(http.Request)
			*r2 = *r
			u := *r.URL
			u.Path = strings.TrimSuffix(p, "/")
			u.RawPath = ""
			r2.URL = &u
			r = r2
		}
		next.ServeHTTP(w, r)
	})
}

// withCaseInsensitivePaths rewrites r.URL.Path to a registered route's exact
// casing before it reaches the mux, if one matches case-insensitively — see
// normalizePathCase for why this is necessary.
func withCaseInsensitivePaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = normalizePathCase(r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	// Public — no token required, either because it's the login route
	// itself or because the reference server exposes it unauthenticated.
	s.mux.HandleFunc("GET /System/Info/Public", s.handleSystemInfoPublic)
	s.mux.HandleFunc("POST /Users/AuthenticateByName", s.handleAuthenticateByName)
	// Registered as a literal path, not caught by GET /Users/{userId} below
	// — http.ServeMux (Go 1.22+) resolves the literal segment as more
	// specific than the wildcard regardless of registration order.
	s.mux.HandleFunc("GET /Users/Public", s.handleUsersPublic)
	s.mux.HandleFunc("GET /QuickConnect/Enabled", s.handleQuickConnectEnabled)
	s.mux.HandleFunc("POST /QuickConnect/Initiate", s.handleQuickConnectInitiate)
	s.mux.HandleFunc("GET /QuickConnect/Connect", s.handleQuickConnectConnect)
	s.mux.HandleFunc("POST /QuickConnect/Authorize", requireAuth(s.handleQuickConnectAuthorize))
	s.mux.HandleFunc("POST /Users/AuthenticateWithQuickConnect", s.handleAuthenticateWithQuickConnect)
	// Anonymous recovery flow: the PIN, read from the server, is the
	// credential.
	s.mux.HandleFunc("POST /Users/ForgotPassword", s.handleForgotPassword)
	s.mux.HandleFunc("POST /Users/ForgotPassword/Pin", s.handleForgotPasswordPin)
	s.mux.HandleFunc("GET /Branding/Configuration", s.handleBrandingConfiguration)

	// Everything else in this slice's scope requires a valid token.
	s.mux.HandleFunc("GET /System/Info", s.openUntilSetUp(s.handleSystemInfo))
	s.registerStartupRoutes()
	// Called once per session right after sign-in by every official client
	// (system.go's handleSystemEndpoint doc comment) — found 404ing by
	// testing a real jellyfin-web build via Playwright.
	s.mux.HandleFunc("GET /System/Endpoint", requireAuth(s.handleSystemEndpoint))
	s.mux.HandleFunc("GET /System/Info/Storage", requireAdmin(s.handleSystemInfoStorage))
	s.mux.HandleFunc("GET /ScheduledTasks", requireAdmin(s.handleScheduledTasks))
	// The Dashboard "Scan All Libraries" button's actual call (jellyfin-web
	// resolves the task by Key first — see scheduledTaskLibraryScanID's doc
	// comment in scheduled_tasks.go — then starts it by Id here). Cancel
	// (DELETE on this same path) and per-task GET/Triggers stay a documented
	// gap (docs/11) — no scan cancellation exists, and nothing today calls
	// them for this project's one synthetic task.
	s.mux.HandleFunc("DELETE /ScheduledTasks/Running/{taskId}", requireAdmin(s.handleScheduledTaskStop))
	s.mux.HandleFunc("GET /ScheduledTasks/{taskId}", requireAdmin(s.handleScheduledTaskGet))
	// "Running/{taskId}" and "{taskId}/Triggers" overlap for ServeMux, so
	// one pattern dispatches both.
	s.mux.HandleFunc("POST /ScheduledTasks/{first}/{second}", requireAdmin(s.handleScheduledTaskPost))
	s.mux.HandleFunc("GET /System/Logs", requireAdmin(s.handleSystemLogs))
	s.mux.HandleFunc("GET /System/Logs/Log", requireAdmin(s.handleSystemLogFile))
	s.mux.HandleFunc("GET /Backup", requireAdmin(s.handleBackupList))
	s.mux.HandleFunc("POST /Backup/Create", requireAdmin(s.handleBackupCreate))
	s.mux.HandleFunc("GET /Backup/Manifest", requireAdmin(s.handleBackupManifest))
	s.mux.HandleFunc("POST /Backup/Restore", requireAdmin(s.handleBackupRestore))
	s.mux.HandleFunc("GET /Plugins", requireAdmin(s.handleEmptyList))
	s.mux.HandleFunc("GET /Packages", requireAdmin(s.handleEmptyList))
	s.mux.HandleFunc("GET /Repositories", requireAdmin(s.handleEmptyList))
	s.mux.HandleFunc("GET /System/ActivityLog/Entries", requireAdmin(s.handleActivityLogEntries))
	// Dashboard overview page, called unconditionally on mount — see
	// handleConfigurationPages' doc comment (system.go).
	s.mux.HandleFunc("GET /web/ConfigurationPages", requireAuth(s.handleConfigurationPages))
	s.mux.HandleFunc("GET /web/ConfigurationPage", s.handleConfigurationPage)
	s.mux.HandleFunc("GET /Users/Me", requireAuth(s.handleUsersMe))
	// Create and delete are administrator-only (users.create, users.delete.R2);
	// list still only requires a valid token — a known simplification to be
	// tightened with the rest of the permission rules.
	s.mux.HandleFunc("GET /Users", requireAuth(s.handleUsersList))
	s.mux.HandleFunc("POST /Users/New", requireAdmin(s.handleUsersCreate))
	s.mux.HandleFunc("GET /Users/{userId}", requireAuth(s.handleUsersGet))
	// items.views.R1: the legacy form of GET /UserViews, which older clients
	// (and the published SDK's getUserViews) still call.
	s.mux.HandleFunc("GET /Users/{userId}/Views", requireAuth(s.handleUserViewsLegacy))
	// items.latest.R5: the per-user spelling of GET /Items/Latest, which the
	// home screen calls alongside the unscoped one.
	s.mux.HandleFunc("GET /Users/{userId}/Items/Latest", requireAuth(s.handleUserItemsLatest))
	s.mux.HandleFunc("DELETE /Users/{userId}", requireAdmin(s.handleUsersDelete))
	s.mux.HandleFunc("POST /Users/{userId}/Policy", requireAdmin(s.handleUsersPolicy))
	// Update and configuration: self or administrator (users.update,
	// users.configuration). The {userId} forms are the legacy aliases the
	// official web client still calls; the literal "New", "Configuration"
	// and "AuthenticateByName" paths win over the wildcard.
	s.mux.HandleFunc("POST /Users", requireAuth(s.handleUsersUpdate))
	s.mux.HandleFunc("POST /Users/{userId}", requireAuth(s.handleUsersUpdate))
	s.mux.HandleFunc("POST /Users/Configuration", requireAuth(s.handleUsersConfiguration))
	s.mux.HandleFunc("POST /Users/Password", requireAuth(s.handleUsersPassword))
	s.mux.HandleFunc("POST /Users/{userId}/Password", requireAuth(s.handleUsersPassword))
	s.mux.HandleFunc("POST /Users/{userId}/Configuration", requireAuth(s.handleUsersConfiguration))
	// The account's profile picture (user-image.md). GET and HEAD are
	// anonymous — a client draws the picture from an <img src> — while the
	// writes require a token and check the target (self with preference
	// access, or an administrator).
	s.mux.HandleFunc("GET /UserImage", s.handleUserImage)
	s.mux.HandleFunc("HEAD /UserImage", s.handleUserImage)
	s.mux.HandleFunc("POST /UserImage", requireAuth(s.handleUserImageUpload))
	s.mux.HandleFunc("DELETE /UserImage", requireAuth(s.handleUserImageDelete))
	// The legacy spellings jellyfin-web's own profile page still calls: the
	// image type and the index are accepted and ignored, a user has one
	// picture (user.image.R9).
	s.mux.HandleFunc("GET /Users/{userId}/Images/{imageType}", s.handleUserImage)
	s.mux.HandleFunc("HEAD /Users/{userId}/Images/{imageType}", s.handleUserImage)
	s.mux.HandleFunc("GET /Users/{userId}/Images/{imageType}/{imageIndex}", s.handleUserImage)
	s.mux.HandleFunc("HEAD /Users/{userId}/Images/{imageType}/{imageIndex}", s.handleUserImage)
	s.mux.HandleFunc("POST /Users/{userId}/Images/{imageType}", requireAuth(s.handleUserImageUpload))
	s.mux.HandleFunc("POST /Users/{userId}/Images/{imageType}/{imageIndex}", requireAuth(s.handleUserImageUpload))
	s.mux.HandleFunc("DELETE /Users/{userId}/Images/{imageType}", requireAuth(s.handleUserImageDelete))
	s.mux.HandleFunc("DELETE /Users/{userId}/Images/{imageType}/{imageIndex}", requireAuth(s.handleUserImageDelete))

	// Remote control of another session (session-control.md): every route
	// answers 204 and pushes the command over the target session's socket.
	// Not administrator-only — the permission is EnableRemoteControlOfOtherUsers
	// plus being in the target session, not the administrator flag.
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Message", requireAuth(s.handleSessionMessage))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Playing", requireAuth(s.handleSessionPlay))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Playing/{command}", requireAuth(s.handleSessionPlaystate))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Command", requireAuth(s.handleSessionCommandFull))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Command/{command}", requireAuth(s.handleSessionGeneralCommand))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/System/{command}", requireAuth(s.handleSessionGeneralCommand))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/Viewing", requireAuth(s.handleSessionViewing))
	s.mux.HandleFunc("POST /Sessions/{sessionId}/User/{userId}", requireAuth(s.handleSessionAddUser))
	s.mux.HandleFunc("DELETE /Sessions/{sessionId}/User/{userId}", requireAuth(s.handleSessionRemoveUser))

	// Library and item navigation (library.go) — docs/04's highest-priority
	// group.
	s.mux.HandleFunc("GET /UserViews", requireAuth(s.handleUserViews))
	// items.grouping.R1/R4: the library folders a user may group into one
	// view, in both the form the current SDK calls and the older one
	// jellyfin-web's preferences page still uses.
	s.mux.HandleFunc("GET /UserViews/GroupingOptions", requireAuth(s.handleUserViewsGroupingOptions))
	s.mux.HandleFunc("GET /Users/{userId}/GroupingOptions", requireAuth(s.handleUserGroupingOptionsLegacy))
	s.mux.HandleFunc("GET /Items", requireAuth(s.handleItemsList))
	// Same handler as GET /Items above, {userId} accepted but ignored —
	// exactly the precedent GET /Users/{userId}/Items/{itemId} below already
	// sets for the single-item form (both key off AuthFromContext(ctx).User.ID
	// for anything per-user, never the path segment). Needed because
	// jellyfin-web's Favorites screen (#/home?tab=1) calls this per-user
	// LISTING form, not GET /Items — found missing (plain 404, not a bad
	// response) by testing that screen against a real jellyfin-web build.
	s.mux.HandleFunc("GET /Users/{userId}/Items", requireAuth(s.handleItemsList))
	// Must precede GET /Items/{itemId} in registration only for the sake of
	// routing.go's routePaths (case-insensitive normalization needs the
	// literal checked before the wildcard would swallow it, same as
	// "/Users/Public" above) — http.ServeMux itself always resolves a
	// literal segment ahead of a wildcard regardless of order.
	s.mux.HandleFunc("GET /Items/Latest", requireAuth(s.handleItemsLatest))
	s.mux.HandleFunc("GET /Items/Root", requireAuth(s.handleItemsRoot))
	s.mux.HandleFunc("GET /Items/Filters", requireAuth(s.handleItemsFilters))
	s.mux.HandleFunc("GET /Items/Filters2", requireAuth(s.handleItemsFilters2))
	s.mux.HandleFunc("GET /Items/Counts", requireAuth(s.handleItemsCounts))
	s.mux.HandleFunc("GET /Items/{itemId}", requireAuth(s.handleItemGet))
	s.mux.HandleFunc("GET /Items/{itemId}/Ancestors", requireAuth(s.handleItemAncestors))
	s.mux.HandleFunc("GET /Items/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	// theme_media.go — found 404ing on every single item detail page load
	// by testing against a real jellyfin-web build (docs/11's route
	// coverage table, docs/12's "Movie detail page — Theme Media" section).
	s.mux.HandleFunc("GET /Items/{itemId}/ThemeMedia", requireAuth(s.handleThemeMedia))
	s.mux.HandleFunc("GET /Items/{itemId}/LocalTrailers", requireAuth(s.handleLocalTrailers))
	s.mux.HandleFunc("GET /Items/{itemId}/SpecialFeatures", requireAuth(s.handleSpecialFeatures))
	s.mux.HandleFunc("GET /Items/{itemId}/ThemeSongs", requireAuth(s.handleThemeSongs))
	s.mux.HandleFunc("GET /Items/{itemId}/ThemeVideos", requireAuth(s.handleThemeVideos))
	s.mux.HandleFunc("GET /Users/{userId}/Items/{itemId}/LocalTrailers", requireAuth(s.handleLocalTrailers))
	s.mux.HandleFunc("GET /Users/{userId}/Items/{itemId}/SpecialFeatures", requireAuth(s.handleSpecialFeatures))
	s.mux.HandleFunc("GET /Videos/{itemId}/AdditionalParts", requireAuth(s.handleAdditionalParts))
	s.mux.HandleFunc("GET /UserItems/Resume", requireAuth(s.handleUserItemsResume))
	s.mux.HandleFunc("GET /UserItems/{itemId}/UserData", requireAuth(s.handleUserItemDataGet))
	s.mux.HandleFunc("POST /UserItems/{itemId}/UserData", requireAuth(s.handleUserItemDataPost))
	// Legacy aliases the official web client still calls (items.userdata.R14).
	s.mux.HandleFunc("GET /Users/{userId}/Items/{itemId}/UserData", requireAuth(s.handleLegacyUserItemDataGet))
	s.mux.HandleFunc("POST /Users/{userId}/Items/{itemId}/UserData", requireAuth(s.handleLegacyUserItemDataPost))
	s.mux.HandleFunc("GET /Shows/{seriesId}/Seasons", requireAuth(s.handleShowSeasons))
	s.mux.HandleFunc("GET /Shows/{seriesId}/Episodes", requireAuth(s.handleShowEpisodes))
	// Home screen's "next episode" row and the series detail page's
	// equivalent (nextup.go) — found 404ing by testing a real jellyfin-web
	// build via Playwright. No registration-order requirement:
	// "/Shows/NextUp" splits into 3 segments (counting the leading empty
	// one, same convention routing.go's routePaths uses), while both
	// routes above split into 4 — different segment counts mean
	// http.ServeMux (and routing.go's own normalizePathCase) can't confuse
	// this route with either regardless of registration order.
	s.mux.HandleFunc("GET /Shows/NextUp", requireAuth(s.handleShowsNextUp))
	s.mux.HandleFunc("GET /Studios", requireAuth(s.handleStudios))
	s.mux.HandleFunc("GET /Studios/{name}", requireAuth(s.handleStudioByName))
	s.mux.HandleFunc("GET /Artists", requireAuth(s.handleArtists("Artist")))
	s.mux.HandleFunc("GET /Artists/AlbumArtists", requireAuth(s.handleArtists("AlbumArtist")))
	s.mux.HandleFunc("GET /Artists/{name}", requireAuth(s.handleArtistByName))
	s.mux.HandleFunc("GET /Artists/InstantMix", requireAuth(s.handleInstantMixByIDs))
	s.mux.HandleFunc("GET /MusicGenres/InstantMix", requireAuth(s.handleInstantMixByIDs))
	s.mux.HandleFunc("GET /MusicGenres/{genreName}/InstantMix", requireAuth(s.handleInstantMixGenreName))
	s.mux.HandleFunc("GET /Items/{itemId}/InstantMix", requireAuth(s.handleInstantMixItem))
	s.mux.HandleFunc("GET /Songs/{itemId}/InstantMix", requireAuth(s.handleInstantMixItem))
	s.mux.HandleFunc("GET /Albums/{itemId}/InstantMix", requireAuth(s.handleInstantMixItem))
	s.mux.HandleFunc("GET /Artists/{itemId}/InstantMix", requireAuth(s.handleInstantMixItem))
	s.mux.HandleFunc("GET /Playlists/{itemId}/InstantMix", requireAuth(s.handleInstantMixItem))
	s.mux.HandleFunc("GET /MusicGenres", requireAuth(s.handleMusicGenres))
	s.mux.HandleFunc("GET /MusicGenres/{genreName}", requireAuth(s.handleMusicGenreByName))
	s.mux.HandleFunc("GET /Audio/{itemId}/Lyrics", requireAuth(s.handleAudioLyrics))
	s.mux.HandleFunc("GET /Audio/{itemId}/universal", requireAuth(s.handleAudioUniversal))
	s.mux.HandleFunc("GET /Audio/{itemId}/master.m3u8", requireAuth(s.handleAudioHLSMaster))
	s.mux.HandleFunc("GET /Audio/{itemId}/main.m3u8", requireAuth(s.handleAudioHLSPlaylist))
	s.mux.HandleFunc("GET /Genres", requireAuth(s.handleGenres))
	s.mux.HandleFunc("GET /Genres/{genreName}", requireAuth(s.handleGenreByName))
	s.mux.HandleFunc("GET /Persons", requireAuth(s.handlePersons))
	s.mux.HandleFunc("GET /Persons/{name}", requireAuth(s.handlePersonByName))
	s.mux.HandleFunc("GET /Years", requireAuth(s.handleYears))
	s.mux.HandleFunc("GET /Years/{year}", requireAuth(s.handleYearByNumber))
	s.mux.HandleFunc("GET /Search/Hints", requireAuth(s.handleSearchHints))
	s.mux.HandleFunc("GET /Movies/Recommendations", requireAuth(s.handleMovieRecommendations))
	s.mux.HandleFunc("GET /Items/Suggestions", requireAuth(s.handleItemsSuggestions))
	s.mux.HandleFunc("GET /Movies/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	s.mux.HandleFunc("GET /Shows/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	s.mux.HandleFunc("GET /Trailers/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	s.mux.HandleFunc("GET /Artists/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	s.mux.HandleFunc("GET /Albums/{itemId}/Similar", requireAuth(s.handleItemSimilar))
	s.mux.HandleFunc("GET /Items/{itemId}/Intros", requireAuth(s.handleItemIntros))
	s.mux.HandleFunc("GET /Users/{userId}/Items/{itemId}/Intros", requireAuth(s.handleItemIntros))
	s.mux.HandleFunc("GET /Items/{itemId}/Collections", requireAuth(s.handleItemCollections))
	// Playlists (playlists.go).
	s.mux.HandleFunc("POST /Playlists", requireAuth(s.handleCreatePlaylist))
	s.mux.HandleFunc("GET /Playlists/{playlistId}", requireAuth(s.handleGetPlaylist))
	s.mux.HandleFunc("POST /Playlists/{playlistId}", requireAuth(s.handleUpdatePlaylist))
	s.mux.HandleFunc("GET /Playlists/{playlistId}/Items", requireAuth(s.handlePlaylistItems))
	s.mux.HandleFunc("POST /Playlists/{playlistId}/Items", requireAuth(s.handleAddToPlaylist))
	s.mux.HandleFunc("DELETE /Playlists/{playlistId}/Items", requireAuth(s.handleRemoveFromPlaylist))
	s.mux.HandleFunc("POST /Playlists/{playlistId}/Items/{itemId}/Move/{newIndex}", requireAuth(s.handleMovePlaylistItem))
	s.mux.HandleFunc("GET /Playlists/{playlistId}/Users", requireAuth(s.handlePlaylistUsers))
	s.mux.HandleFunc("GET /Playlists/{playlistId}/Users/{userId}", requireAuth(s.handlePlaylistUser))
	s.mux.HandleFunc("POST /Playlists/{playlistId}/Users/{userId}", requireAuth(s.handleSetPlaylistUser))
	s.mux.HandleFunc("DELETE /Playlists/{playlistId}/Users/{userId}", requireAuth(s.handleDeletePlaylistUser))
	// Small utility routes (misc_routes.go).
	s.mux.HandleFunc("GET /System/Ping", s.handleSystemPing)
	s.mux.HandleFunc("POST /System/Ping", s.handleSystemPing)
	s.mux.HandleFunc("GET /GetUtcTime", s.handleGetUtcTime)
	s.mux.HandleFunc("GET /Localization/Options", s.openUntilSetUp(s.handleLocalizationOptions))
	s.mux.HandleFunc("GET /Localization/ParentalRatings", s.openUntilSetUp(s.handleLocalizationParentalRatings))
	// LiveTv/Programs — jellyfin-web's series detail page calls this
	// unconditionally even though no LiveTV tuner is ever configured here.
	// See library.go's handleLiveTvPrograms doc comment.
	s.mux.HandleFunc("GET /LiveTv/Programs", requireAuth(s.handleLiveTvPrograms))
	// The home page asks for the recommended programs and the SyncPlay groups
	// before it lays out its rows; a 404 on either stops the page after the
	// library tiles (no "Recently Added" rows).
	s.mux.HandleFunc("GET /LiveTv/Programs/Recommended", requireAuth(s.handleLiveTvPrograms))
	s.mux.HandleFunc("GET /SyncPlay/List", requireAuth(s.handleSyncPlayList))
	// Not in the current OpenAPI spec (docs/04's verification source), but
	// still sent by a real client: jellyfin-web's item-details page uses
	// the legacy jellyfin-apiclient package (same one behind the
	// lowercase Users/authenticatebyname call — see routing.go) to fetch
	// the item it's displaying, and that package calls this older
	// per-user form rather than plain GET /Items/{itemId}. Found by
	// testing against a real jellyfin-web build: left 404, it aborts the
	// whole details page instead of falling back. userId is accepted but
	// ignored, same as handleItemGet's plain form — no per-user
	// aggregate (PlayedPercentage, ...) exists yet to key off it.
	s.mux.HandleFunc("GET /Users/{userId}/Items/{itemId}", requireAuth(s.handleItemGet))
	// Public, unlike every other route in this slice — see handleItemImage's
	// doc comment in library.go for why: a browser's plain <img src=...>
	// can't attach the Authorization header this project's other routes
	// require, and testing against a real jellyfin-web build confirmed the
	// image URLs it renders never carry a token or ApiKey query param
	// either, so requiring auth here makes every image 401 silently
	// (broken poster/backdrop, no console-visible crash).
	s.mux.HandleFunc("GET /Items/{itemId}/Images/{imageType}", s.handleItemImage)
	s.mux.HandleFunc("GET /Items/{itemId}/Images/{imageType}/{imageIndex}", s.handleItemImage)
	s.mux.HandleFunc("GET /Items/{itemId}/Images/{imageType}/{imageIndex}/{tag}/{format}/{maxWidth}/{maxHeight}/{percentPlayed}/{unplayedCount}", s.handleItemImage)
	// Admin-only counterparts (item_images_admin.go) — list/upload/delete,
	// unlike the public byte-serving GET routes above.
	s.mux.HandleFunc("GET /Items/{itemId}/Images", requireAdmin(s.handleListItemImages))
	s.mux.HandleFunc("POST /Items/{itemId}/Images/{imageType}", requireAdmin(s.handleUploadItemImage))
	s.mux.HandleFunc("POST /Items/{itemId}/Images/{imageType}/{imageIndex}", requireAdmin(s.handleUploadItemImage))
	s.mux.HandleFunc("DELETE /Items/{itemId}/Images/{imageType}", requireAdmin(s.handleDeleteItemImage))
	s.mux.HandleFunc("DELETE /Items/{itemId}/Images/{imageType}/{imageIndex}", requireAdmin(s.handleDeleteItemImage))

	// Direct Play negotiation and streaming (playback.go). "GET" patterns
	// also match HEAD per net/http.ServeMux's documented behavior, so the
	// stream routes don't need a separate HEAD registration.
	s.mux.HandleFunc("GET /Items/{itemId}/PlaybackInfo", requireAuth(s.handlePlaybackInfo))
	s.mux.HandleFunc("POST /Items/{itemId}/PlaybackInfo", requireAuth(s.handlePlaybackInfo))
	// Must precede GET /Videos/{itemId}/{file} below in registration only
	// for the sake of routing.go's routePaths (case-insensitive
	// normalization needs the literal checked before the wildcard would
	// swallow it, same reasoning as "/Items/Latest" above) — http.ServeMux
	// itself always resolves a literal segment ahead of a wildcard
	// regardless of order. Remux/Direct Stream/Transcode (hls.go, docs/07's
	// ladder past Direct Play) — the transcode worker role, wired
	// in-process via internal/transcode.
	s.mux.HandleFunc("GET /Videos/{itemId}/Trickplay/{width}/tiles.m3u8", requireAuth(s.handleTrickplayTiles))
	s.mux.HandleFunc("GET /Videos/{itemId}/Trickplay/{width}/{file}", requireAuth(s.handleTrickplaySheet))
	s.mux.HandleFunc("DELETE /Videos/ActiveEncodings", requireAuth(s.handleDeleteActiveEncodings))
	s.mux.HandleFunc("GET /Videos/{itemId}/master.m3u8", requireAuth(s.handleHLSMaster))
	s.mux.HandleFunc("GET /Videos/{itemId}/hls1/{playlistId}/{segment}", requireAuth(s.handleHLSNumberedSegment))
	s.mux.HandleFunc("GET /Videos/{itemId}/main.m3u8", requireAuth(s.handleHLSPlaylist))
	// http.ServeMux wildcards must occupy a whole path segment — "stream.
	// {container}" mixes a literal suffix with a wildcard in one segment,
	// which ServeMux rejects at registration time. A single {file}
	// wildcard covers both /stream and /stream.{container}, and — since
	// hls.go — HLS segment files (seg_00000.ts) too; handleVideoStream
	// itself dispatches on the segment shape (see playback.go).
	s.mux.HandleFunc("GET /Items/{itemId}/Download", requireAuth(s.handleItemDownload))
	// requireAuthOrStream, not requireAuth: /stream and /stream.{container}
	// answer without a credential, matching the reference, because the
	// official clients' players request them with no credential at all. The
	// segment files the same wildcard reaches stay behind the token
	// (auth.go has the measurement).
	s.mux.HandleFunc("GET /Videos/{itemId}/{file}", requireAuthOrStream(s.handleVideoStream))
	s.mux.HandleFunc("GET /Audio/{itemId}/{file}", requireAuthOrStream(s.handleAudioStream))
	// Subtitles (subtitles.go). The file segment is "Stream.{format}" or
	// "subtitles.m3u8": ServeMux wildcards cover whole segments, so the
	// handler splits it itself. Unlike /Videos/{itemId}/stream above, the
	// reference does not serve these anonymously under a plain request, so
	// Tinyfin keeps the token requirement (divergence, specs/subtitles.md
	// subtitles.auth.R1) — the delivery URLs carry the ApiKey.
	s.mux.HandleFunc("GET /Videos/{itemId}/{mediaSourceId}/Subtitles/{index}/{file}", requireAuth(s.handleSubtitleStream))
	s.mux.HandleFunc("GET /Videos/{itemId}/{mediaSourceId}/Subtitles/{index}/{startTicks}/{file}", requireAuth(s.handleSubtitleStream))
	s.mux.HandleFunc("POST /Videos/{itemId}/Subtitles", requireSubtitleManagement(s.handleSubtitleUpload))
	s.mux.HandleFunc("DELETE /Videos/{itemId}/Subtitles/{index}", requireAdmin(s.handleSubtitleDelete))
	s.mux.HandleFunc("GET /Items/{itemId}/RemoteSearch/Subtitles/{language}", requireSubtitleManagement(s.handleRemoteSubtitleSearch))
	s.mux.HandleFunc("POST /Items/{itemId}/RemoteSearch/Subtitles/{subtitleId}", requireSubtitleManagement(s.handleRemoteSubtitleDownload))
	s.mux.HandleFunc("GET /Providers/Subtitles/Subtitles/{subtitleId}", requireSubtitleManagement(s.handleRemoteSubtitleGet))
	s.mux.HandleFunc("GET /FallbackFont/Fonts", requireAuth(s.handleFallbackFontList))
	s.mux.HandleFunc("GET /FallbackFont/Fonts/{name}", requireAuth(s.handleFallbackFont))
	// Bandwidth probe fired before a playback session starts
	// (playback.go's handlePlaybackBitrateTest doc comment) — found
	// 404ing by testing a real jellyfin-web build via Playwright.
	s.mux.HandleFunc("GET /Playback/BitrateTest", requireAuth(s.handlePlaybackBitrateTest))

	// Per-user, per-client UI settings (users.go's UserStore doc comment) —
	// requested by every jellyfin-web session immediately after login, and
	// left unhandled it fails hard enough to block the post-login redirect
	// entirely (found by testing against a real jellyfin-web build).
	s.mux.HandleFunc("GET /DisplayPreferences/{displayPreferencesId}", requireAuth(s.handleDisplayPreferencesGet))
	s.mux.HandleFunc("POST /DisplayPreferences/{displayPreferencesId}", requireAuth(s.handleDisplayPreferencesUpdate))

	// Session capability registration (system.go's handleSessionsCapabilitiesFull
	// doc comment) — called unconditionally by every official client right
	// after sign-in.
	s.mux.HandleFunc("POST /Sessions/Capabilities/Full", requireAuth(s.handleSessionsCapabilitiesFull))
	// The short form of the same route, with the state in the query: the
	// Android TV client posts it after sign-in (system.go's
	// handleSessionsCapabilities).
	s.mux.HandleFunc("POST /Sessions/Capabilities", requireAuth(s.handleSessionsCapabilities))
	// An authenticated client uploading its own log (usually a crash report)
	// after something went wrong on its side (clientlog.go).
	s.mux.HandleFunc("POST /ClientLog/Document", requireAuth(s.handleClientLogDocument))
	// users.token.R7-R8: ends the session of the token the request carries.
	s.mux.HandleFunc("POST /Sessions/Logout", requireAuth(s.handleSessionsLogout))
	// requireAdmin, not requireAuth: this lists every tracked session across
	// every user (IP address, device name, client) — the admin Dashboard
	// "Devices" widget this implements is the only confirmed caller, and
	// exposing that to any authenticated non-admin user would be a real
	// information-disclosure regression, not a scope simplification.
	s.mux.HandleFunc("GET /Sessions", requireAdmin(s.handleSessionsList))
	// Realtime session channel (websocket.go, docs/06, docs/12's "Dashboard
	// overview — the GET /socket realtime channel" section). requireAuth
	// rejects an unauthenticated upgrade attempt (401) before the socket is
	// ever accepted, matching docs/12's "auth reuses the same mechanism as
	// every other route" — including the ApiKey query-param fallback,
	// since withAuthContext resolves that unconditionally before this
	// handler runs.
	s.mux.HandleFunc("GET /socket", s.handleSocket)

	// API keys and runtime server configuration (administrator only).
	s.mux.HandleFunc("GET /Auth/Keys", requireAdmin(s.handleAuthKeysList))
	s.mux.HandleFunc("POST /Auth/Keys", requireAdmin(s.handleAuthKeysCreate))
	s.mux.HandleFunc("DELETE /Auth/Keys/{key}", requireAdmin(s.handleAuthKeysRevoke))
	s.mux.HandleFunc("GET /System/Configuration", requireAuth(s.handleSystemConfigurationGet))
	s.mux.HandleFunc("POST /System/Configuration", requireAdmin(s.handleSystemConfigurationPost))
	s.mux.HandleFunc("GET /System/Configuration/network", requireAuth(s.handleNetworkConfigurationGet))
	s.mux.HandleFunc("GET /System/Configuration/encoding", requireAuth(s.handleEncodingConfigurationGet))
	s.mux.HandleFunc("POST /System/Configuration/encoding", requireAdmin(s.handleEncodingConfigurationPost))
	s.mux.HandleFunc("GET /System/Configuration/branding", requireAuth(s.handleBrandingConfigurationGet))
	s.mux.HandleFunc("POST /System/Configuration/branding", requireAdmin(s.handleBrandingConfigurationPost))
	// The two sections the library settings pages load: the Display tab
	// (metadata) and the NFO tab (xbmcmetadata). Before these existed both
	// pages stopped at their load-error alert, because the wildcard below
	// answered 404 for them.
	s.mux.HandleFunc("GET /System/Configuration/metadata", requireAuth(s.handleMetadataConfigurationGet))
	s.mux.HandleFunc("POST /System/Configuration/metadata", requireAdmin(s.handleMetadataConfigurationPost))
	s.mux.HandleFunc("GET /System/Configuration/xbmcmetadata", requireAuth(s.handleXbmcMetadataOptionsGet))
	s.mux.HandleFunc("POST /System/Configuration/xbmcmetadata", requireAdmin(s.handleXbmcMetadataOptionsPost))
	// An unknown section: refused for non-administrators like the named ones
	// (403), 404 for administrators (the reference answers 500; admin.config.R6).
	unknownSection := func(w http.ResponseWriter, r *http.Request) {
		writeProblemDoc(w, http.StatusNotFound, problemTypeNotFound, "Not Found", nil)
	}
	s.mux.HandleFunc("POST /System/Configuration/{key}", requireAdmin(unknownSection))
	s.mux.HandleFunc("GET /System/Configuration/{key}", requireAuth(unknownSection))
	s.mux.HandleFunc("GET /Branding/Css", s.handleBrandingCss)
	s.mux.HandleFunc("GET /Branding/Css.css", s.handleBrandingCss)
	s.mux.HandleFunc("GET /Devices", requireAdmin(s.handleDevices))
	s.mux.HandleFunc("GET /Devices/Info", requireAdmin(s.handleDeviceInfo))
	s.mux.HandleFunc("DELETE /Devices", requireAdmin(s.handleDeviceDelete))
	s.mux.HandleFunc("GET /Devices/Options", requireAdmin(s.handleDeviceOptionsGet))
	s.mux.HandleFunc("POST /Devices/Options", requireAdmin(s.handleDeviceOptionsPost))
	s.mux.HandleFunc("GET /Library/MediaFolders", requireAdmin(s.handleMediaFolders))
	s.mux.HandleFunc("GET /Auth/Providers", requireAdmin(s.handleAuthProviders))
	s.mux.HandleFunc("GET /Auth/PasswordResetProviders", requireAdmin(s.handlePasswordResetProviders))
	s.mux.HandleFunc("GET /LiveTv/Info", requireAuth(s.handleLiveTvInfo))
	s.mux.HandleFunc("GET /Channels", requireAuth(s.handleChannels))
	s.mux.HandleFunc("POST /System/Configuration/network", requireAdmin(s.handleNetworkConfigurationPost))

	// Playstate reporting and media segments (sessions_playback.go) — found
	// missing while mapping the whole native playback flow for coverage,
	// not by an individual crash report: the native player calls all four
	// of these around every playback, and their absence silently breaks
	// resume position/watched-state rather than visibly failing.
	s.mux.HandleFunc("POST /Sessions/Playing", requireAuth(s.handleSessionsPlaying))
	s.mux.HandleFunc("POST /Sessions/Playing/Progress", requireAuth(s.handleSessionsPlayingProgress))
	s.mux.HandleFunc("POST /Sessions/Playing/Stopped", requireAuth(s.handleSessionsPlayingStopped))
	s.mux.HandleFunc("POST /UserPlayedItems/{itemId}", requireAuth(s.handleUserPlayedItemsMark))
	// playstate.auth.R1: the remaining playstate routes answer 401 to an
	// anonymous caller too.
	s.mux.HandleFunc("DELETE /UserPlayedItems/{itemId}", requireAuth(s.handleUserPlayedItemsUnmark))
	s.mux.HandleFunc("POST /UserFavoriteItems/{itemId}", requireAuth(s.handleUserFavoriteItemAdd))
	s.mux.HandleFunc("DELETE /UserFavoriteItems/{itemId}", requireAuth(s.handleUserFavoriteItemRemove))
	s.mux.HandleFunc("POST /UserItems/{itemId}/Rating", requireAuth(s.handleUserItemRatingSet))
	s.mux.HandleFunc("DELETE /UserItems/{itemId}/Rating", requireAuth(s.handleUserItemRatingDelete))
	s.mux.HandleFunc("POST /Users/{userId}/Items/{itemId}/Rating", requireAuth(s.handleLegacyUserItemRatingSet))
	s.mux.HandleFunc("DELETE /Users/{userId}/Items/{itemId}/Rating", requireAuth(s.handleLegacyUserItemRatingDelete))
	s.mux.HandleFunc("POST /Sessions/Playing/Ping", requireAuth(s.handleSessionsPlayingPing))
	s.mux.HandleFunc("GET /MediaSegments/{itemId}", requireAuth(s.handleMediaSegments))

	// Legacy per-user favorite/watched routes (userdata.go) — the actual
	// paths jellyfin-web's bundled client calls for the item-detail page's
	// favorite/mark-watched buttons, distinct from the newer/SDK-shaped
	// POST /UserPlayedItems/{itemId} above. {userId} accepted, ignored —
	// same simplification as GET /Users/{userId}/Items/{itemId} above.
	s.mux.HandleFunc("POST /Users/{userId}/FavoriteItems/{itemId}", requireAuth(s.handleFavoriteItemAdd))
	s.mux.HandleFunc("DELETE /Users/{userId}/FavoriteItems/{itemId}", requireAuth(s.handleFavoriteItemRemove))
	s.mux.HandleFunc("POST /Users/{userId}/PlayedItems/{itemId}", requireAuth(s.handleLegacyPlayedItemAdd))
	s.mux.HandleFunc("DELETE /Users/{userId}/PlayedItems/{itemId}", requireAuth(s.handleLegacyPlayedItemRemove))

	// Library management (library_admin.go, Phase 3) — admin-only, unlike
	// every other route above: these create/remove libraries and trigger
	// scans, not just read the catalog.
	s.mux.HandleFunc("GET /Library/VirtualFolders", requireAdmin(s.handleGetVirtualFolders))
	s.mux.HandleFunc("POST /Library/VirtualFolders", requireAdmin(s.handleAddVirtualFolder))
	s.mux.HandleFunc("DELETE /Library/VirtualFolders", requireAdmin(s.handleRemoveVirtualFolder))
	s.mux.HandleFunc("POST /Library/VirtualFolders/LibraryOptions", requireAdmin(s.handleSaveLibraryOptions))
	s.mux.HandleFunc("POST /Library/VirtualFolders/Name", requireAdmin(s.handleRenameVirtualFolder))
	s.mux.HandleFunc("POST /Library/Refresh", requireAdmin(s.handleLibraryRefresh))

	// Collections (collections.go): management needs the user's
	// EnableCollectionManagement (or an administrator).
	s.mux.HandleFunc("POST /Collections", requireCollectionManagement(s.handleCreateCollection))
	s.mux.HandleFunc("POST /Collections/{collectionId}/Items", requireCollectionManagement(s.handleAddToCollection))
	s.mux.HandleFunc("DELETE /Collections/{collectionId}/Items", requireCollectionManagement(s.handleRemoveFromCollection))
	s.mux.HandleFunc("DELETE /Items/{itemId}", requireAuth(s.handleDeleteItem))
	// jellyfin-web's per-library "Rastrear biblioteca" menu action, distinct
	// from POST /Library/Refresh above (which scans every library) — see
	// item_refresh.go.
	s.mux.HandleFunc("POST /Items/{itemId}/Refresh", requireAdmin(s.handleItemRefresh))

	// Dashboard "Add/Manage Media Library" modal support (environment.go,
	// localization.go) — the folder browser and the language/country/
	// metadata-fetcher pickers the modal's "Library Settings" section is
	// gated on. Environment/* stays admin-only (filesystem browsing);
	// Localization/Libraries carry no library-management side effect, so
	// they're wired with requireAuth like any other "list of options" GET.
	s.mux.HandleFunc("GET /Environment/DefaultDirectoryBrowser", requireAdmin(s.handleDefaultDirectoryBrowser))
	s.mux.HandleFunc("GET /Environment/Drives", requireAdmin(s.handleEnvironmentDrives))
	s.mux.HandleFunc("GET /Environment/DirectoryContents", requireAdmin(s.handleDirectoryContents))
	s.mux.HandleFunc("GET /Environment/ParentPath", requireAdmin(s.handleParentPath))
	s.mux.HandleFunc("POST /Environment/ValidatePath", requireAdmin(s.handleValidatePath))
	s.mux.HandleFunc("GET /Localization/cultures", requireAuth(s.handleLocalizationCultures))
	s.mux.HandleFunc("GET /Localization/countries", requireAuth(s.handleLocalizationCountries))
	s.mux.HandleFunc("GET /Libraries/AvailableOptions", requireAuth(s.handleLibrariesAvailableOptions))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// randomID mints an opaque identifier in the canonical wire form: 32
// lowercase hex digits (internal/guid).
func randomID() string { return guid.New() }
