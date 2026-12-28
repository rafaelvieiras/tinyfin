// Command tinyfin runs the Tinyfin server: API/metadata role, transcode
// worker role, and (single-node default) embedded storage, all in one
// process (docs/03).
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/api"
	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/logfile"
	"github.com/rafaelvieiras/tinyfin/internal/plugin/bundled"
	"github.com/rafaelvieiras/tinyfin/internal/storage/sqlite"
	"github.com/rafaelvieiras/tinyfin/internal/transcode"
)

// envOrDefault reads key from the environment, falling back to def if
// unset or empty — lets TINYFIN_WEB_DIR (an operational deployment knob,
// not application config) set a flag's default without a separate env-var
// parsing path for every flag.
func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt reads a non-negative integer env var, 0 when unset or invalid.
func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

// envIntAllowNegative is envInt for flags where negative has a meaning
// (unlimited capacities, unlimited per-user quota).
func envIntAllowNegative(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// envDuration reads a time.Duration env var, falling back to def when unset
// or invalid.
func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

// envBool reads a boolean env var, falling back to def when unset or not a
// valid boolean.
func envBool(key string, def bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

// splitList parses a comma-separated flag value into its non-empty entries.
func splitList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func main() {
	if handled, err := runBundledPlugin(os.Args[1:]); handled {
		if err != nil {
			log.Printf("tinyfin %s: %v", bundled.CommandName, err)
			os.Exit(1)
		}
		return
	}
	dataPath := flag.String("data", "tinyfin.db", "path to the SQLite database file")
	addr := flag.String("addr", ":8096", "address to listen on")
	// Client discovery: the UDP port a Jellyfin client broadcasts to when it
	// does not know the server's address yet (docs/16). The reference fixes
	// this port at 7359 and offers no setting; the flag exists so a second
	// instance on one host can move it, and an empty value turns the
	// responder off. The dashboard's AutoDiscovery switch gates the answers.
	discoveryAddr := flag.String("discovery-addr", envOrDefault("TINYFIN_DISCOVERY_ADDR", ":7359"),
		"UDP address to answer client discovery broadcasts on (Jellyfin clients broadcast to port 7359); "+
			"empty disables it. Overridable via TINYFIN_DISCOVERY_ADDR.")
	webDir := flag.String("web-dir", envOrDefault("TINYFIN_WEB_DIR", "/web"),
		"directory containing a built jellyfin-web (dist/) to serve at /web/; "+
			"skipped if the directory doesn't exist. Overridable via TINYFIN_WEB_DIR.")
	// Default matches the Dockerfile's COPY destination for the bundled
	// jellyfin-ffmpeg portable build (docs/00-decision-log.md's D10) — if
	// that path doesn't actually exist (a non-Docker/local dev run), main
	// falls back to internal/transcode.Config's own "ffmpeg on $PATH"
	// behavior below rather than pointing it at a file that isn't there.
	ffmpegPath := flag.String("ffmpeg-path", envOrDefault("TINYFIN_FFMPEG_PATH", "/usr/lib/jellyfin-ffmpeg/ffmpeg"),
		"path to the jellyfin-ffmpeg binary (docs/07's transcode worker role); "+
			"falls back to \"ffmpeg\" on $PATH if this path doesn't exist. Overridable via TINYFIN_FFMPEG_PATH.")
	// jellyfin-ffmpeg's portable build (D10, same bundle as ffmpegPath
	// above) ships ffprobe alongside ffmpeg in the same directory — reuse
	// that install rather than requiring a second explicit flag/env var
	// pointing at what is, in practice, always the same directory.
	ffprobePath := flag.String("ffprobe-path", envOrDefault("TINYFIN_FFPROBE_PATH", "/usr/lib/jellyfin-ffmpeg/ffprobe"),
		"path to the ffprobe binary internal/scan uses to catalog media info (docs/08's scanner); "+
			"falls back to \"ffprobe\" on $PATH if this path doesn't exist. Overridable via TINYFIN_FFPROBE_PATH.")
	fontsDir := flag.String("fonts-dir", envOrDefault("TINYFIN_FONTS_DIR", ""),
		"directory of fonts for burned-in text subtitles (libass fontsdir); empty uses the system fonts "+
			"through fontconfig, so the image/host needs a font package. Overridable via TINYFIN_FONTS_DIR.")
	transcodeWorkers := flag.String("transcode-workers", envOrDefault("TINYFIN_TRANSCODE_WORKERS", ""),
		"comma-separated remote transcode worker base URLs (docs/23); empty uses the embedded local worker. "+
			"Overridable via TINYFIN_TRANSCODE_WORKERS.")
	transcodeSecret := flag.String("transcode-secret", envOrDefault("TINYFIN_TRANSCODE_SECRET", ""),
		"shared bearer secret for remote transcode workers; required when -transcode-workers is set. Never logged.")
	transcodeWorker := flag.Bool("transcode-worker", envBool("TINYFIN_TRANSCODE_WORKER", false),
		"run the transcode worker role instead of the API role (docs/23).")
	transcodeWorkerAddr := flag.String("transcode-worker-addr", envOrDefault("TINYFIN_TRANSCODE_WORKER_ADDR", "127.0.0.1:8097"),
		"listen address for the transcode worker role.")
	transcodeWorkerID := flag.String("transcode-worker-id", envOrDefault("TINYFIN_TRANSCODE_WORKER_ID", ""),
		"reported transcode worker id (default worker).")
	transcodeCapacityCPU := flag.Int("transcode-capacity-cpu", envIntAllowNegative("TINYFIN_TRANSCODE_CAPACITY_CPU", 0),
		"CPU units of each transcode worker; 0 uses the host CPU count, negative means unlimited.")
	transcodeCapacityGPU := flag.Int("transcode-capacity-gpu", envIntAllowNegative("TINYFIN_TRANSCODE_CAPACITY_GPU", 0),
		"GPU units of each transcode worker; 0 is the default, negative means unlimited.")
	transcodeMaxPerUser := flag.Int("transcode-max-per-user", envIntAllowNegative("TINYFIN_TRANSCODE_MAX_PER_USER", 3),
		"maximum running transcode jobs per owner; negative disables the quota (default 3).")
	transcodeQueueTimeout := flag.Duration("transcode-queue-timeout", envDuration("TINYFIN_TRANSCODE_QUEUE_TIMEOUT", 15*time.Second),
		"maximum admission queue wait before 503 (default 15s).")
	tmdbAPIKey := flag.String("tmdb-api-key", envOrDefault("TINYFIN_TMDB_API_KEY", ""),
		"TMDB API key for the direct metadata provider (docs/08's D3 reference provider); "+
			"empty disables remote enrichment — the scanner still catalogs every item from "+
			"filename-derived data alone (internal/scan's package doc comment). Overridable via TINYFIN_TMDB_API_KEY.")
	metadataPlugin := flag.String("metadata-plugin", envOrDefault("TINYFIN_METADATA_PLUGIN", ""),
		"path to an external metadata provider plugin executable (docs/18-metadata-plugins.md). "+
			"Empty uses the bundled TMDB plugin embedded in this executable when a TMDB key is set; "+
			"without a key remote enrichment is disabled. Overridable via TINYFIN_METADATA_PLUGIN.")
	noQuickConnect := flag.Bool("no-quickconnect", envOrDefault("TINYFIN_NO_QUICKCONNECT", "") != "",
		"disable the QuickConnect sign-in flow (enabled by default). Set TINYFIN_NO_QUICKCONNECT to any non-empty value for the same effect.")
	scanConc := flag.Int("scan-concurrency", envInt("TINYFIN_SCAN_CONCURRENCY", 0),
		"library scan workers per library (default 8; I/O bound, raise for slow remote filesystems). Overridable via TINYFIN_SCAN_CONCURRENCY.")
	scanProbeConc := flag.Int("scan-probe-concurrency", envInt("TINYFIN_SCAN_PROBE_CONCURRENCY", 0),
		"max simultaneous ffprobe processes across all scans (default: same as scan concurrency). Overridable via TINYFIN_SCAN_PROBE_CONCURRENCY.")
	scanLibPar := flag.Int("scan-library-parallelism", envInt("TINYFIN_SCAN_LIBRARY_PARALLELISM", 0),
		"libraries scanned at the same time during a refresh (default 3). Overridable via TINYFIN_SCAN_LIBRARY_PARALLELISM.")
	scanForceProbe := flag.Bool("scan-force-probe", envOrDefault("TINYFIN_SCAN_FORCE_PROBE", "") != "",
		"re-run ffprobe on every file even when size and mtime are unchanged. Overridable via TINYFIN_SCAN_FORCE_PROBE.")
	trickplayConc := flag.Int("trickplay-concurrency", envInt("TINYFIN_TRICKPLAY_CONCURRENCY", 0),
		"max simultaneous ffmpeg processes generating trickplay sheets (default 1; each one uses ffmpeg's own thread count). Overridable via TINYFIN_TRICKPLAY_CONCURRENCY.")
	imageHosts := flag.String("image-hosts", envOrDefault("TINYFIN_IMAGE_HOSTS", ""),
		"comma-separated hosts, IPs or CIDRs a downloaded image may come from beyond public addresses")
	nativeUI := flag.Bool("native-ui", envBool("TINYFIN_NATIVE_UI", true),
		"serve the native Tinyfin dashboard group and API keys page shell (docs/17-native-api.md). "+
			"Set -native-ui=false (or TINYFIN_NATIVE_UI=false) to leave the served web client byte-for-byte as it is "+
			"without this feature; the page stays reachable under Plugins.")

	imageCacheMB := flag.Int("image-cache-size", envInt("TINYFIN_IMAGE_CACHE_MB", 2048),
		"size budget in megabytes for the served-image cache kept next to the database; 0 disables it. "+
			"The cache exists so a client scrolling a library does not re-read the same poster off a remote media "+
			"mount on every request. Overridable via TINYFIN_IMAGE_CACHE_MB.")
	flag.Parse()

	if *transcodeWorker {
		runTranscodeWorker(*transcodeWorkerAddr, *transcodeSecret, *transcodeWorkerID, *ffmpegPath, *fontsDir,
			filepath.Dir(*dataPath), *transcodeCapacityCPU, *transcodeCapacityGPU)
		return
	}
	if len(splitList(*transcodeWorkers)) > 0 && *transcodeSecret == "" {
		log.Fatal("tinyfin: -transcode-workers requires -transcode-secret or TINYFIN_TRANSCODE_SECRET")
	}

	resolvedMetadataPlugin, resolvedMetadataPluginArgs, metadataPluginConfig, metadataPluginBundled :=
		resolveMetadataPlugin(*metadataPlugin, *tmdbAPIKey)

	// Tee the log into <data dir>/log/log_YYYYMMDD.log so the admin log
	// routes (GET /System/Logs) have files to serve.
	logFiles := logfile.New(filepath.Join(filepath.Dir(*dataPath), "log"))
	defer logFiles.Close()
	log.SetOutput(io.MultiWriter(os.Stderr, logFiles))

	store, err := sqlite.New(*dataPath)
	if err != nil {
		log.Fatalf("tinyfin: opening storage at %s: %v", *dataPath, err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("tinyfin: closing storage: %v", err)
		}
	}()

	serverID, err := loadOrCreateServerID(*dataPath)
	if err != nil {
		log.Fatalf("tinyfin: loading server ID: %v", err)
	}

	resolvedFFmpegPath := ""
	if info, err := os.Stat(*ffmpegPath); err == nil && !info.IsDir() {
		resolvedFFmpegPath = *ffmpegPath
	} else {
		log.Printf("tinyfin: %s not found, falling back to \"ffmpeg\" on $PATH", *ffmpegPath)
	}

	resolvedFFprobePath := ""
	if info, err := os.Stat(*ffprobePath); err == nil && !info.IsDir() {
		resolvedFFprobePath = *ffprobePath
	} else {
		log.Printf("tinyfin: %s not found, falling back to \"ffprobe\" on $PATH", *ffprobePath)
	}

	// Cached scan-time artwork lives next to the database, not inside the
	// data directory (which the sqlite package treats as one file, not a
	// directory of its own) — same relationship loadOrCreateServerID's
	// sidecar file already has to *dataPath.
	scanImageDir := *dataPath + ".images"

	resolvedWebDir := ""
	if info, err := os.Stat(*webDir); err == nil && info.IsDir() {
		resolvedWebDir = *webDir
	}

	// The port this process serves on, for the discovery reply: announcing
	// the dashboard's InternalHttpPort instead would send a client to a port
	// nothing answers on when the two disagree (DIV-38).
	listenPort := 0
	if _, portText, err := net.SplitHostPort(*addr); err == nil {
		if n, err := strconv.Atoi(portText); err == nil && n > 0 {
			listenPort = n
		}
	}

	application := buildApp(store, api.Config{
		ServerID:               serverID,
		TranscodeFFmpegPath:    resolvedFFmpegPath,
		TranscodeFontsDir:      *fontsDir,
		TranscodeWorkers:       splitList(*transcodeWorkers),
		TranscodeSecret:        *transcodeSecret,
		TranscodeCapacityCPU:   *transcodeCapacityCPU,
		TranscodeCapacityGPU:   *transcodeCapacityGPU,
		TranscodeMaxPerUser:    *transcodeMaxPerUser,
		TranscodeQueueTimeout:  *transcodeQueueTimeout,
		ScanFFprobePath:        resolvedFFprobePath,
		ScanImageDir:           scanImageDir,
		ImageHosts:             splitList(*imageHosts),
		ImageCacheDir:          filepath.Join(scanImageDir, "cache"),
		ImageCacheBytes:        int64(*imageCacheMB) << 20,
		ScanConcurrency:        *scanConc,
		ScanProbeConcurrency:   *scanProbeConc,
		ScanLibraryParallelism: *scanLibPar,
		ScanForceProbe:         *scanForceProbe,
		TrickplayConcurrency:   *trickplayConc,
		TMDBAPIKey:             *tmdbAPIKey,
		MetadataPluginPath:     resolvedMetadataPlugin,
		MetadataPluginArgs:     resolvedMetadataPluginArgs,
		MetadataPluginBundled:  metadataPluginBundled,
		MetadataPluginConfig:   metadataPluginConfig,
		DataDir:                filepath.Dir(*dataPath),
		WebDir:                 resolvedWebDir,
		QuickConnectDisabled:   *noQuickConnect,
		DiscoveryUDPAddr:       *discoveryAddr,
		ListenPort:             listenPort,
	}, resolvedWebDir, *nativeUI)
	server := application.api
	nativeSrv := application.native
	if resolvedWebDir != "" {
		log.Printf("tinyfin: serving jellyfin-web from %s at /web/", resolvedWebDir)
	}

	httpServer := &http.Server{
		Addr:    *addr,
		Handler: application.handler,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go nativeSrv.Run(ctx)
	defer nativeSrv.FlushUsage(context.Background())

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("tinyfin: listening on %s (data: %s)", *addr, *dataPath)
		serveErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("tinyfin: server error: %v", err)
		}
	case <-ctx.Done():
		log.Print("tinyfin: shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Printf("tinyfin: shutdown error: %v", err)
		}
		// The watchdog, the library monitor, the task scheduler and any
		// extraction batch still running outlive the http server; stopping
		// them here is what keeps a container stop from leaving a half
		// written extraction or a task cancelled by the process exit.
		server.Shutdown()
	}
}

// loadOrCreateServerID reads the server's persistent identity from a
// sidecar file next to dataPath (e.g. "/data/tinyfin.db" ->
// "/data/tinyfin.db.server-id"), minting and persisting a new one on first
// run. This exists because api.Config.ServerID, left empty, mints a random
// one for the life of the process (server.go's doc comment) — fine for a
// single long-lived run, but every restart would then present a different
// Id to clients.
//
// That instability isn't cosmetic: real Jellyfin clients (jellyfin-web's
// legacy jellyfin-apiclient, credentials.js) key their stored server list
// by AuthenticationResult.ServerId, merging into an existing entry only on
// an exact Id match — a changed Id makes them append a new entry instead of
// updating the old one. The official Android app's WebView shell then
// reads back element [0] of that list (not the most recently used one) to
// decide whether the current session is valid, right after login. Found by
// reading jellyfin-android's JellyfinWebViewClient.kt and
// jellyfin-apiclient-javascript's credentials.js after repeated container
// rebuilds left stale, mismatched-Id entries in a real
// device's WebView storage: server-side logs showed a fully successful
// login on every rebuild, but the app kept reopening its native
// "can't connect" screen anyway, because it was reading a leftover entry
// from a previous rebuild's (now-nonexistent) server Id.
func loadOrCreateServerID(dataPath string) (string, error) {
	idPath := dataPath + ".server-id"

	if b, err := os.ReadFile(idPath); err == nil {
		// An id persisted in the older dashed form is folded to the
		// canonical 32-hex wire form (wire.id.R1).
		if n, ok := guid.Normalize(string(b)); ok {
			return n, nil
		}
		return string(b), nil
	} else if !os.IsNotExist(err) {
		return "", err
	}

	id := guid.New()

	if dir := filepath.Dir(idPath); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(idPath, []byte(id), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// runTranscodeWorker serves the internal worker protocol (docs/23) instead of
// the API role. It needs no storage and no server id: a worker owns only its
// jellyfin-ffmpeg subprocesses and their output directory. A secret is
// mandatory so the listener cannot be driven anonymously on a shared network.
func runTranscodeWorker(addr, secret, id, ffmpegPath, fontsDir, workDir string, cpuCapacity, gpuCapacity int) {
	if secret == "" {
		log.Fatal("tinyfin: -transcode-worker requires -transcode-secret or TINYFIN_TRANSCODE_SECRET")
	}
	if id == "" {
		id = "worker"
	}
	ffmpeg := ""
	if info, err := os.Stat(ffmpegPath); err == nil && !info.IsDir() {
		ffmpeg = ffmpegPath
	} else {
		log.Printf("tinyfin worker: %s not found, falling back to \"ffmpeg\" on $PATH", ffmpegPath)
	}
	capacity := transcode.Capacity{CPU: cpuCapacity, GPU: gpuCapacity}
	if capacity.CPU == 0 {
		capacity.CPU = transcode.DefaultCPUCapacity()
	}
	mgr := transcode.New(transcode.Config{
		FFmpegPath: ffmpeg,
		FontsDir:   fontsDir,
		WorkDir:    workDir,
	})
	if err := mgr.SweepOrphans(); err != nil {
		log.Printf("tinyfin worker: sweeping leftover job directories: %v", err)
	}
	handler := transcode.NewWorkerHandler(transcode.WorkerConfig{
		ID:       id,
		Capacity: capacity,
		Secret:   secret,
		Manager:  mgr,
	})
	srv := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		mgr.StopAll()
	}()
	log.Printf("tinyfin worker %s: listening on %s (capacity cpu=%d gpu=%d)", id, addr, capacity.CPU, capacity.GPU)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("tinyfin worker: %v", err)
	}
	mgr.StopAll()
}
