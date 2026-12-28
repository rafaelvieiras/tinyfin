package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

type config struct {
	scenarios           []string
	scenarioArg         string
	list                bool
	ffmpeg              string
	ffprobe             string
	tinyfinBin          string
	fixtureDuration     time.Duration
	longFixtureDuration time.Duration
	segmentLength       int
	maxSegments         int
	outPath             string
	summaryPath         string
	baselinePath        string
	threshold           float64
	check               bool
	cleanupTimeout      time.Duration
	requestTimeout      time.Duration
	keepTemp            bool
}

type scenarioConfig struct {
	APIArgs         []string
	Worker          bool
	WorkerArgs      []string
	ExpectedMode    string
	Expected503     int
	ShutdownCleanup bool
}

type scenarioDef struct {
	Name           string
	Description    string
	RequiresHEVC   bool
	NeedsUserB     bool
	Config         scenarioConfig
	Run            func(context.Context, *scenarioContext) error
	PostInvariants func(*scenarioContext)
}

type trackedSession struct {
	client        *benchClient
	playSessionID string
	deviceID      string
}

type scenarioContext struct {
	b                *benchmark
	name             string
	res              *ScenarioResult
	stats            *runStats
	redactor         *redactor
	api              *serverProcess
	worker           *serverProcess
	apiDir           string
	workerDir        string
	clientA          *benchClient
	clientB          *benchClient
	phaseStart       time.Time
	monitor          *procMonitor
	proc             procMetrics
	activeSessions   map[string]*trackedSession
	observedCommands []string
	segmentDurations []time.Duration
	cleanupStart     time.Time
	cleanupErrs      []string
	stopAttempts     int
}

type benchmark struct {
	cfg           config
	repoRoot      string
	binPath       string
	tempRoot      string
	fixtures      fixtureSet
	fixturesDir   string
	env           Environment
	redactor      *redactor
	hevcAvailable bool
}

func (b *benchmark) runScenario(ctx context.Context, def scenarioDef) ScenarioResult {
	res := ScenarioResult{Name: def.Name}
	if def.RequiresHEVC && !b.hevcAvailable {
		res.Status = "skipped"
		res.SkipReason = "ffmpeg lacks libx265 (HEVC encoder)"
		return res
	}

	root := filepath.Join(b.tempRoot, "scenarios", def.Name)
	b.redactor.addPath(root)
	apiDir := filepath.Join(root, "api")
	workerDir := filepath.Join(root, "worker")
	if err := os.MkdirAll(apiDir, 0o755); err != nil {
		res.Status, res.Error = "failed", b.redactor.clean(err.Error())
		return res
	}
	if def.Config.Worker {
		if err := os.MkdirAll(workerDir, 0o755); err != nil {
			res.Status, res.Error = "failed", b.redactor.clean(err.Error())
			return res
		}
	}

	if err := seedDatabase(ctx, filepath.Join(apiDir, "tinyfin.db"), b.fixtures, b.fixturesDir); err != nil {
		res.Status, res.Error = "failed", b.redactor.clean(err.Error())
		return res
	}

	var secret string
	var worker *serverProcess
	var waddr string
	if def.Config.Worker {
		secret = randomHex(16)
		b.redactor.addSecret(secret)
		var err error
		waddr, err = freeLoopbackAddr()
		if err != nil {
			res.Status, res.Error = "failed", b.redactor.clean(err.Error())
			return res
		}
		worker, err = startServer(ctx, serverOptions{
			Role:      "worker",
			BinPath:   b.binPath,
			DataDir:   workerDir,
			Addr:      waddr,
			FFmpeg:    b.cfg.ffmpeg,
			FFprobe:   b.cfg.ffprobe,
			LogPath:   filepath.Join(workerDir, "worker.log"),
			Secret:    secret,
			ExtraArgs: def.Config.WorkerArgs,
			ProbePath: "/healthz",
		})
		if err != nil {
			res.Status, res.Error = "failed", b.redactor.clean(err.Error())
			return res
		}
	}

	aaddr, err := freeLoopbackAddr()
	if err != nil {
		if worker != nil {
			_ = worker.stop(5 * time.Second)
		}
		res.Status, res.Error = "failed", b.redactor.clean(err.Error())
		return res
	}
	apiArgs := append([]string{}, def.Config.APIArgs...)
	if def.Config.Worker {
		apiArgs = append(apiArgs, "-transcode-workers=http://"+waddr)
	}
	api, err := startServer(ctx, serverOptions{
		Role:      "api",
		BinPath:   b.binPath,
		DataDir:   apiDir,
		Addr:      aaddr,
		FFmpeg:    b.cfg.ffmpeg,
		FFprobe:   b.cfg.ffprobe,
		LogPath:   filepath.Join(apiDir, "api.log"),
		Secret:    secret,
		ExtraArgs: apiArgs,
	})
	if err != nil {
		if worker != nil {
			_ = worker.stop(5 * time.Second)
		}
		res.Status, res.Error = "failed", b.redactor.clean(err.Error())
		return res
	}
	if v := fetchPublicVersion(ctx, api.baseURL); v != "" && (b.env.ServerVersion == "" || b.env.ServerVersion == "unknown") {
		b.env.ServerVersion = v
	}

	sc := &scenarioContext{
		b:              b,
		name:           def.Name,
		res:            &res,
		stats:          &runStats{},
		redactor:       b.redactor,
		api:            api,
		worker:         worker,
		apiDir:         apiDir,
		workerDir:      workerDir,
		activeSessions: make(map[string]*trackedSession),
	}
	sc.clientA = newBenchClient(api.baseURL, benchDeviceA, b.cfg.requestTimeout, sc.stats, b.redactor)
	sc.clientB = newBenchClient(api.baseURL, benchDeviceB, b.cfg.requestTimeout, sc.stats, b.redactor)
	if err := sc.clientA.login(ctx, benchUserA, benchUserPass); err != nil {
		return sc.setupFailed(ctx, err)
	}
	if def.NeedsUserB {
		if err := sc.clientB.login(ctx, benchUserB, benchUserPass); err != nil {
			return sc.setupFailed(ctx, err)
		}
	}

	sc.monitor = startProcMonitor(api.pid(), workerPid(worker))
	sc.phaseStart = time.Now()
	runErr := def.Run(ctx, sc)
	phaseEnd := time.Now()
	res.Metrics.TotalWallMs = msFloat(phaseEnd.Sub(sc.phaseStart))
	sc.finalizeSegmentMetrics()

	// Capture the ffmpeg command line(s) of jobs still on disk before the
	// harness stops them; a scenario whose own stop removed the directory may
	// already have snapshotted it into observedCommands.
	sc.observedCommands = append(sc.observedCommands, snapshotFFmpegCommands(apiDir, workerDir)...)

	hadCleanup := len(sc.activeSessions) > 0 || !sc.cleanupStart.IsZero() || def.Config.ShutdownCleanup
	if sc.cleanupStart.IsZero() {
		sc.cleanupStart = time.Now()
	}
	sc.stopTrackedSessions(ctx)

	var cleanupElapsed time.Duration
	var leftoverDirs, leftoverProcs int
	var timedOut bool
	if !def.Config.ShutdownCleanup {
		cleanupElapsed, leftoverDirs, leftoverProcs, timedOut = sc.waitForCleanup(ctx, b.cfg.cleanupTimeout)
	}

	pm := sc.monitor.Stop()
	sc.proc = pm
	applyProcMetrics(&res.Metrics, pm)

	_ = api.stop(5 * time.Second)
	if worker != nil {
		_ = worker.stop(5 * time.Second)
	}

	finalDirs := workDirCount(apiDir) + workDirCount(workerDir)
	finalProcs := sc.monitor.SurvivingFFmpeg()
	if def.Config.ShutdownCleanup {
		cleanupElapsed = time.Since(sc.cleanupStart)
		timedOut = cleanupElapsed > b.cfg.cleanupTimeout
		leftoverDirs, leftoverProcs = finalDirs, finalProcs
	} else {
		if finalDirs > leftoverDirs {
			leftoverDirs = finalDirs
		}
		if finalProcs > leftoverProcs {
			leftoverProcs = finalProcs
		}
	}
	if hadCleanup {
		v := msFloat(cleanupElapsed)
		res.Metrics.CleanupTimeMs = &v
	}
	res.Metrics.LeftoverWorkDirs = leftoverDirs
	res.Metrics.LeftoverProcesses = leftoverProcs

	sc.stats.apply(&res.Metrics)
	res.Requests = sc.stats.snapshot()

	if runErr != nil {
		res.Error = b.redactor.clean(runErr.Error())
	}

	sc.addInvariant("503-count", sc.stats.status503Count() == def.Config.Expected503,
		fmt.Sprintf("observed %d, expected %d", sc.stats.status503Count(), def.Config.Expected503))
	if def.Config.ExpectedMode != "" {
		passed, detail := checkModeCommands(sc.observedCommands, def.Config.ExpectedMode)
		sc.addInvariant("expected-mode", passed, detail)
	}
	if hadCleanup {
		sc.addInvariant("cleanup-within-timeout", !timedOut,
			fmt.Sprintf("cleaned in %.1fms (limit %.0fms)", msFloat(cleanupElapsed), msFloat(b.cfg.cleanupTimeout)))
	}
	sc.addInvariant("no-leftover-work-dirs", res.Metrics.LeftoverWorkDirs == 0,
		fmt.Sprintf("leftover work dirs: %d", res.Metrics.LeftoverWorkDirs))
	if pm.Available {
		sc.addInvariant("no-leftover-processes", res.Metrics.LeftoverProcesses == 0,
			fmt.Sprintf("leftover ffmpeg processes: %d", res.Metrics.LeftoverProcesses))
	} else {
		sc.addInvariant("no-leftover-processes", true, "process metrics unavailable on this platform")
	}
	if sc.stopAttempts > 0 {
		sc.addInvariant("stop-requests-succeeded", len(sc.cleanupErrs) == 0,
			strings.Join(sc.cleanupErrs, "; "))
	}
	if def.PostInvariants != nil {
		def.PostInvariants(sc)
	}

	for i := range res.Invariants {
		res.Invariants[i].Detail = b.redactor.clean(res.Invariants[i].Detail)
	}

	failed := res.Error != ""
	for _, inv := range res.Invariants {
		if !inv.Passed {
			failed = true
		}
	}
	if failed {
		res.Status = "failed"
	} else {
		res.Status = "passed"
	}
	return res
}

func workerPid(w *serverProcess) int {
	if w == nil {
		return 0
	}
	return w.pid()
}

func (sc *scenarioContext) setupFailed(ctx context.Context, err error) ScenarioResult {
	sc.res.Status = "failed"
	sc.res.Error = sc.redactor.clean(err.Error())
	_ = sc.api.stop(5 * time.Second)
	if sc.worker != nil {
		_ = sc.worker.stop(5 * time.Second)
	}
	return *sc.res
}

func (sc *scenarioContext) addInvariant(name string, passed bool, detail string) {
	sc.res.Invariants = append(sc.res.Invariants, Invariant{Name: name, Passed: passed, Detail: sc.redactor.clean(detail)})
}

func (sc *scenarioContext) trackSession(client *benchClient, playSessionID string) {
	if client == nil || playSessionID == "" {
		return
	}
	key := client.deviceID + "|" + playSessionID
	if _, exists := sc.activeSessions[key]; exists {
		return
	}
	sc.activeSessions[key] = &trackedSession{client: client, playSessionID: playSessionID, deviceID: client.deviceID}
}

func (sc *scenarioContext) untrackSession(client *benchClient, playSessionID string) {
	if client == nil || playSessionID == "" {
		return
	}
	delete(sc.activeSessions, client.deviceID+"|"+playSessionID)
}

func (sc *scenarioContext) beginCleanup() {
	if sc.cleanupStart.IsZero() {
		sc.cleanupStart = time.Now()
	}
}

func (sc *scenarioContext) stopTrackedSessions(ctx context.Context) {
	if len(sc.activeSessions) == 0 {
		return
	}
	keys := make([]string, 0, len(sc.activeSessions))
	for k := range sc.activeSessions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ts := sc.activeSessions[k]
		_, _ = sc.stopSession(ctx, ts.client, ts.playSessionID, "", false)
	}
}

// stopSession sends DELETE /Videos/ActiveEncodings for one play session and
// removes it from the tracked set. record controls whether the request appears
// in the result's request log (cleanup stops are unrecorded; a stop-cleanup
// scenario records its own stop as the measured operation).
func (sc *scenarioContext) stopSession(ctx context.Context, client *benchClient, playSessionID, label string, record bool) (*httpResponse, error) {
	sc.stopAttempts++
	target := "/Videos/ActiveEncodings?DeviceId=" + client.deviceID + "&PlaySessionId=" + playSessionID
	resp, err := client.do(ctx, http.MethodDelete, target, nil, label, "stop", record)
	if err != nil {
		sc.cleanupErrs = append(sc.cleanupErrs, sc.redactor.clean(err.Error()))
		return nil, err
	}
	if resp.Status != http.StatusNoContent {
		sc.cleanupErrs = append(sc.cleanupErrs, fmt.Sprintf("stop returned HTTP %d", resp.Status))
	}
	sc.untrackSession(client, playSessionID)
	return resp, nil
}

func (sc *scenarioContext) waitForCleanup(ctx context.Context, timeout time.Duration) (elapsed time.Duration, leftoverDirs, leftoverProcs int, timedOut bool) {
	start := sc.cleanupStart
	if start.IsZero() {
		start = time.Now()
	}
	roots := []int{sc.api.pid()}
	if sc.worker != nil {
		roots = append(roots, sc.worker.pid())
	}
	deadline := time.Now().Add(timeout)
	for {
		dirs := workDirCount(sc.apiDir)
		if sc.worker != nil {
			dirs += workDirCount(sc.workerDir)
		}
		procs := countFFmpegDescendants(roots)
		if dirs == 0 && procs == 0 {
			return time.Since(start), 0, 0, false
		}
		if time.Now().After(deadline) {
			return time.Since(start), dirs, procs, true
		}
		select {
		case <-ctx.Done():
			return time.Since(start), dirs, procs, true
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// workDirCount counts the per-job directories under dataDir/tinyfin-transcode
// (the internal/transcode manager's fixed job parent directory).
func workDirCount(dataDir string) int {
	if dataDir == "" {
		return 0
	}
	base := filepath.Join(dataDir, "tinyfin-transcode")
	entries, err := os.ReadDir(base)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			n++
		}
	}
	return n
}

// snapshotFFmpegCommands reads the first line of each job's ffmpeg.log under
// dataDir/tinyfin-transcode. The strings stay in memory for mode checks only;
// paths are never written to the result document.
func snapshotFFmpegCommands(dataDirs ...string) []string {
	var out []string
	for _, dataDir := range dataDirs {
		if dataDir == "" {
			continue
		}
		base := filepath.Join(dataDir, "tinyfin-transcode")
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(base, e.Name(), "ffmpeg.log"))
			if err != nil {
				continue
			}
			line := string(data)
			if i := strings.IndexByte(line, '\n'); i >= 0 {
				line = line[:i]
			}
			line = strings.TrimSpace(line)
			if line != "" {
				out = append(out, line)
			}
		}
	}
	sort.Strings(out)
	return out
}

// checkModeCommands verifies the observed ffmpeg command lines match the mode
// the scenario is meant to exercise.
func checkModeCommands(commands []string, mode string) (bool, string) {
	if len(commands) == 0 {
		return false, "no ffmpeg command observed"
	}
	for _, c := range commands {
		if !commandMatchesMode(c, mode) {
			return false, "ffmpeg command did not match expected mode " + mode
		}
	}
	return true, fmt.Sprintf("%d ffmpeg command(s) matched %s", len(commands), mode)
}

func commandMatchesMode(cmd, mode string) bool {
	c := " " + strings.Join(strings.Fields(cmd), " ") + " "
	has := func(s string) bool { return strings.Contains(c, s) }
	switch mode {
	case "remux":
		return has(" -c:v copy ") && has(" -c:a copy ")
	case "direct-stream-audio":
		return has(" -c:v copy ") && !has(" -c:a copy ") && (has(" -c:a aac ") || has(" -c:a libfdk_aac "))
	case "transcode-h264":
		return has(" -c:v libx264 ")
	case "transcode-hevc":
		return has(" -c:v libx265 ")
	case "audio-transcode":
		return has(" -vn ") && (has(" -c:a aac ") || has(" -c:a libfdk_aac "))
	default:
		return false
	}
}

func applyProcMetrics(m *Metrics, pm procMetrics) {
	m.ProcessMetrics = pm.Available
	m.APICpuMs = pm.APICpuMs
	m.WorkerCpuMs = pm.WorkerCpuMs
	m.FFmpegCpuMs = pm.FFmpegCpuMs
	m.APIPeakRssBytes = pm.APIPeakRssBytes
	m.WorkerPeakRssBytes = pm.WorkerPeakRssBytes
	m.FFmpegPeakRssBytes = pm.FFmpegPeakRssBytes
	m.MaxConcurrentFFmpeg = pm.MaxConcurrentFFmpeg
}

func (s *runStats) status503Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status503
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failure is unrecoverable for a secret/identifier.
		panic("tfbench: reading random bytes: " + err.Error())
	}
	return hex.EncodeToString(buf)
}

func fetchPublicVersion(ctx context.Context, baseURL string) string {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/System/Info/Public", nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var out struct {
		Version string `json:"Version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return ""
	}
	return strings.TrimSpace(out.Version)
}

// findRepoRoot locates the module root from the current directory or, when
// tests or a binary run from elsewhere, from this source file's location.
func findRepoRoot() (string, error) {
	if root, ok := walkUpForGoMod(""); ok {
		return root, nil
	}
	_, file, _, ok := runtime.Caller(0)
	if ok {
		if root, ok := walkUpForGoMod(filepath.Dir(file)); ok {
			return root, nil
		}
	}
	return "", errors.New("could not locate repository root (go.mod)")
}

func walkUpForGoMod(start string) (string, bool) {
	dir := start
	if dir == "" {
		var err error
		dir, err = os.Getwd()
		if err != nil {
			return "", false
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func buildTinyfin(ctx context.Context, repoRoot, outPath string) error {
	cmd := exec.CommandContext(ctx, "go", "build", "-o", outPath, "./cmd/tinyfin")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return fmt.Errorf("building tinyfin binary: %w: %s", err, msg)
	}
	return nil
}
