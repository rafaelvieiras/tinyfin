package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	os.Exit(mainExit())
}

func mainExit() int {
	cfg, showList, err := parseFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "tfbench:", err)
		return 2
	}
	if showList {
		printScenarioList(os.Stdout, cfg)
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runBenchmark(ctx, cfg)
}

func parseFlags(args []string) (config, bool, error) {
	var cfg config
	fs := flag.NewFlagSet("tfbench", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.StringVar(&cfg.scenarioArg, "scenarios", "all", "comma-separated scenario names, or all")
	fs.BoolVar(&cfg.list, "list", false, "list available scenarios and exit")
	fs.StringVar(&cfg.ffmpeg, "ffmpeg", "ffmpeg", "ffmpeg binary (default resolved on PATH)")
	fs.StringVar(&cfg.ffprobe, "ffprobe", "ffprobe", "ffprobe binary (default resolved on PATH)")
	fs.StringVar(&cfg.tinyfinBin, "tinyfin-bin", "", "existing tinyfin binary to use instead of building ./cmd/tinyfin")
	fs.DurationVar(&cfg.fixtureDuration, "fixture-duration", 8*time.Second, "duration of the standard synthetic fixtures")
	fs.DurationVar(&cfg.longFixtureDuration, "long-fixture-duration", 60*time.Second, "duration of the long scheduler/zapping fixture")
	fs.IntVar(&cfg.segmentLength, "segment-length", 2, "HLS segment length in seconds")
	fs.IntVar(&cfg.maxSegments, "max-segments", 4, "maximum media segments fetched per HLS playback scenario (0 = all)")
	fs.StringVar(&cfg.outPath, "out", "tfbench-results.json", "path for the machine-readable JSON results (empty skips)")
	fs.StringVar(&cfg.summaryPath, "summary", "tfbench-summary.md", "path for the Markdown summary (empty skips)")
	fs.StringVar(&cfg.baselinePath, "baseline", "", "baseline JSON results to compare against")
	fs.Float64Var(&cfg.threshold, "threshold", 20.0, "regression threshold in percent when comparing with -baseline")
	fs.BoolVar(&cfg.check, "check", false, "exit nonzero when a metric regresses past -threshold against -baseline")
	fs.DurationVar(&cfg.cleanupTimeout, "cleanup-timeout", 5*time.Second, "maximum allowed time for stop/cleanup to remove processes and work dirs")
	fs.DurationVar(&cfg.requestTimeout, "request-timeout", 60*time.Second, "timeout for one benchmark HTTP request")
	fs.BoolVar(&cfg.keepTemp, "keep-temp", false, "keep the temporary fixture/data directory for inspection")
	fs.Usage = func() {
		out := fs.Output()
		_, _ = fmt.Fprintln(out, "Usage: tfbench [flags]")
		_, _ = fmt.Fprintln(out, "")
		_, _ = fmt.Fprintln(out, "Repeatable benchmark harness for the Tinyfin server binary, synthetic ffmpeg fixtures")
		_, _ = fmt.Fprintln(out, "and real playback/HLS requests. Progress goes to stderr; results to -out and -summary.")
		_, _ = fmt.Fprintln(out, "")
		_, _ = fmt.Fprintln(out, "Scenarios:")
		for _, d := range scenarioRegistryFor(cfg) {
			_, _ = fmt.Fprintf(out, "  %-24s %s\n", d.Name, d.Description)
		}
		_, _ = fmt.Fprintln(out, "")
		_, _ = fmt.Fprintln(out, "Flags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return cfg, false, err
	}
	if fs.NArg() > 0 {
		return cfg, false, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return cfg, cfg.list, nil
}

func printScenarioList(w *os.File, cfg config) {
	for _, d := range scenarioRegistryFor(cfg) {
		_, _ = fmt.Fprintf(w, "%-24s %s\n", d.Name, d.Description)
	}
}

func resolveScenarioSelection(arg string, defs []scenarioDef) ([]string, []scenarioDef, error) {
	byName := make(map[string]scenarioDef, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
	}
	if strings.TrimSpace(arg) == "" || strings.EqualFold(strings.TrimSpace(arg), "all") {
		names := make([]string, 0, len(defs))
		ordered := make([]scenarioDef, 0, len(defs))
		for _, d := range defs {
			names = append(names, d.Name)
			ordered = append(ordered, d)
		}
		return names, ordered, nil
	}
	var names []string
	var ordered []scenarioDef
	seen := map[string]bool{}
	for _, part := range strings.Split(arg, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		def, ok := byName[name]
		if !ok {
			return nil, nil, fmt.Errorf("unknown scenario %q (use -list to see available scenarios)", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		ordered = append(ordered, def)
	}
	if len(ordered) == 0 {
		return nil, nil, fmt.Errorf("no scenarios selected")
	}
	return names, ordered, nil
}

func runBenchmark(ctx context.Context, cfg config) int {
	if cfg.threshold < 0 {
		fmt.Fprintln(os.Stderr, "tfbench: -threshold must be >= 0")
		return 2
	}
	if cfg.fixtureDuration <= 0 || cfg.longFixtureDuration <= 0 {
		fmt.Fprintln(os.Stderr, "tfbench: fixture durations must be > 0")
		return 2
	}
	if cfg.segmentLength <= 0 {
		fmt.Fprintln(os.Stderr, "tfbench: -segment-length must be > 0")
		return 2
	}
	if cfg.maxSegments < 0 {
		fmt.Fprintln(os.Stderr, "tfbench: -max-segments must be >= 0")
		return 2
	}
	if cfg.cleanupTimeout <= 0 || cfg.requestTimeout <= 0 {
		fmt.Fprintln(os.Stderr, "tfbench: timeouts must be > 0")
		return 2
	}
	if cfg.check && cfg.baselinePath == "" {
		fmt.Fprintln(os.Stderr, "tfbench: -check requires -baseline")
		return 2
	}

	defs := scenarioRegistryFor(cfg)
	names, ordered, err := resolveScenarioSelection(cfg.scenarioArg, defs)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tfbench:", err)
		return 2
	}
	cfg.scenarios = names

	ffmpegPath, err := exec.LookPath(cfg.ffmpeg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tfbench: ffmpeg not found (%s)\n", cfg.ffmpeg)
		return 2
	}
	ffprobePath, err := exec.LookPath(cfg.ffprobe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tfbench: ffprobe not found (%s)\n", cfg.ffprobe)
		return 2
	}
	cfg.ffmpeg, cfg.ffprobe = ffmpegPath, ffprobePath

	repoRoot, err := findRepoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tfbench:", err)
		return 2
	}

	red := &redactor{}
	tempRoot, err := os.MkdirTemp("", "tfbench-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tfbench: creating temp directory:", err)
		return 2
	}
	red.addPath(tempRoot)
	if cfg.keepTemp {
		defer func() { fmt.Fprintln(os.Stderr, "tfbench: kept temporary directory:", tempRoot) }()
	} else {
		defer func() { _ = os.RemoveAll(tempRoot) }()
	}

	binPath := cfg.tinyfinBin
	if binPath != "" {
		abs, err := filepath.Abs(binPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "tfbench: resolving -tinyfin-bin:", err)
			return 2
		}
		binPath = abs
		red.addPath(binPath)
		if st, err := os.Stat(binPath); err != nil || st.IsDir() {
			fmt.Fprintln(os.Stderr, "tfbench: -tinyfin-bin does not name a file")
			return 2
		}
	} else {
		binPath = filepath.Join(tempRoot, "tinyfin-bin")
		red.addPath(binPath)
		if err := buildTinyfin(ctx, repoRoot, binPath); err != nil {
			fmt.Fprintln(os.Stderr, "tfbench:", red.clean(err.Error()))
			return 2
		}
	}

	fixturesDir := filepath.Join(tempRoot, "fixtures")
	red.addPath(fixturesDir)
	fixtures, err := generateFixtures(ctx, cfg.ffmpeg, cfg.ffprobe, fixturesDir, defaultFixtureSpecs(cfg.fixtureDuration, cfg.longFixtureDuration, cfg.segmentLength))
	if err != nil {
		fmt.Fprintln(os.Stderr, "tfbench:", red.clean(err.Error()))
		return 2
	}

	env := collectEnvironment(ctx, repoRoot, cfg.ffmpeg, cfg.ffprobe, tempRoot)
	bench := &benchmark{
		cfg:           cfg,
		repoRoot:      repoRoot,
		binPath:       binPath,
		tempRoot:      tempRoot,
		fixtures:      fixtures,
		fixturesDir:   fixturesDir,
		env:           env,
		redactor:      red,
		hevcAvailable: ffmpegHasEncoder(ctx, cfg.ffmpeg, "libx265"),
	}

	results := make([]ScenarioResult, 0, len(ordered))
	var failures []string
	for _, def := range ordered {
		if ctx.Err() != nil {
			break
		}
		fmt.Fprintf(os.Stderr, "tfbench: running %s\n", def.Name)
		res := bench.runScenario(ctx, def)
		results = append(results, res)
		if res.Status == "failed" {
			detail := res.Error
			for _, inv := range res.Invariants {
				if !inv.Passed {
					entry := fmt.Sprintf("%s: %s", def.Name, inv.Name)
					if inv.Detail != "" {
						entry += " (" + inv.Detail + ")"
					}
					failures = append(failures, entry)
				}
			}
			if detail != "" {
				failures = append(failures, def.Name+": "+detail)
			}
			fmt.Fprintf(os.Stderr, "tfbench: %s FAILED\n", def.Name)
		} else {
			fmt.Fprintf(os.Stderr, "tfbench: %s %s (wall=%.1fms)\n", def.Name, res.Status, res.Metrics.TotalWallMs)
		}
	}

	out := Results{
		SchemaVersion: schemaVersion,
		Tool:          "tfbench",
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Config: RunConfig{
			Scenarios:                  names,
			FixtureDurationSeconds:     cfg.fixtureDuration.Seconds(),
			LongFixtureDurationSeconds: cfg.longFixtureDuration.Seconds(),
			SegmentLengthSeconds:       cfg.segmentLength,
			MaxSegments:                cfg.maxSegments,
			Check:                      cfg.check,
			ThresholdPercent:           cfg.threshold,
			CleanupTimeoutMs:           msFloat(cfg.cleanupTimeout),
			RequestTimeoutMs:           msFloat(cfg.requestTimeout),
		},
		Environment:       bench.env,
		Scenarios:         results,
		InvariantFailures: failures,
	}

	failed := len(failures) > 0
	for _, r := range results {
		if r.Status == "failed" {
			failed = true
		}
	}

	if cfg.baselinePath != "" {
		base, err := loadBaseline(cfg.baselinePath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tfbench: reading baseline: %v\n", red.clean(err.Error()))
			return 2
		}
		report := compareResults(&out, base, cfg.threshold)
		out.Baseline = report
		if cfg.check && len(report.Regressions) > 0 {
			failed = true
		}
	}

	if failed {
		out.Status = "failed"
	} else {
		out.Status = "passed"
	}

	if err := writeArtifacts(&out, cfg.outPath, cfg.summaryPath); err != nil {
		fmt.Fprintln(os.Stderr, "tfbench:", red.clean(err.Error()))
		return 2
	}
	fmt.Fprintf(os.Stderr, "tfbench: %s (%d scenario(s))\n", out.Status, len(results))
	if failed {
		return 1
	}
	return 0
}

// loadBaseline reads a prior tfbench JSON result document.
func loadBaseline(path string) (*Results, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out Results
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid baseline JSON: %w", err)
	}
	if out.SchemaVersion != schemaVersion {
		return nil, fmt.Errorf("unsupported baseline schema version %d", out.SchemaVersion)
	}
	return &out, nil
}
