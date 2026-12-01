// Package trickplay generates and locates seek-thumbnail sprite sheets
// (docs/contract/specs/trickplay.md): one JPEG per Tile grid of
// thumbnails, taken at a fixed interval, per item and per width.
//
// Generation is opt-in per library (LibraryOptions.EnableTrickplayImageExtraction),
// runs in the background with bounded concurrency (one ffmpeg at a time by
// default) and is incremental: an item whose file is unchanged since the last
// run is not processed again. What is extracted and how follows the server's
// TrickplayOptions (Options), never a compile-time constant.
package trickplay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// Defaults of the reference server's trickplay options (not configurable
// here, see the spec's "Known differences").
const (
	DefaultWidth      = 320
	DefaultTileWidth  = 10
	DefaultTileHeight = 10
	DefaultIntervalMS = 10000
	defaultQscale     = 4
	stampName         = ".stamp"
)

// LibraryOptions are the members of a library's LibraryOptions that drive
// trickplay.
type LibraryOptions struct {
	// Enable is EnableTrickplayImageExtraction.
	Enable bool
	// DuringScan is ExtractTrickplayImagesDuringLibraryScan: generation
	// follows each library scan instead of waiting for an explicit request.
	DuringScan bool
	// SaveWithMedia is SaveTrickplayWithMedia: the sheets are written beside
	// the video instead of in the data directory.
	SaveWithMedia bool
}

// ParseLibraryOptions reads the trickplay members of the raw LibraryOptions
// JSON; absent or malformed means everything off.
func ParseLibraryOptions(raw []byte) LibraryOptions {
	var in struct {
		Enable        bool `json:"EnableTrickplayImageExtraction"`
		DuringScan    bool `json:"ExtractTrickplayImagesDuringLibraryScan"`
		SaveWithMedia bool `json:"SaveTrickplayWithMedia"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &in) != nil {
		return LibraryOptions{}
	}
	return LibraryOptions{Enable: in.Enable, DuringScan: in.DuringScan, SaveWithMedia: in.SaveWithMedia}
}

// Plan is the geometry and the quality of the sheets of one video at one
// width.
type Plan struct {
	Width, Height         int // one thumbnail
	TileWidth, TileHeight int
	IntervalMS            int
	Qscale                int  // -qscale:v of the extracted thumbnails
	JpegQuality           int  // quality of the composed sheet (0-100)
	Threads               int  // -threads of each ffmpeg step
	KeyFrameOnly          bool // -skip_frame nokey: only key frames are sampled
	Priority              int  // nice value of the extraction process
}

// PlanFor is Plans with the shipped options: the geometry of a video that
// never had a TrickplayOptions document behind it.
func PlanFor(srcW, srcH int, durationTicks int64) (Plan, bool) {
	plans := Plans(srcW, srcH, durationTicks, DefaultOptions())
	if len(plans) == 0 {
		return Plan{}, false
	}
	return plans[0], true
}

// Plans is one plan per width of the option document, ascending, for a video
// of srcW x srcH. A width wider than the picture is capped at the picture
// (never upscaled, trickplay.generate.R3), so the widths of a narrow video
// collapse into one and the widths of a source with no picture size yield
// none.
func Plans(srcW, srcH int, durationTicks int64, o Options) []Plan {
	if srcW <= 0 || srcH <= 0 || durationTicks <= 0 {
		return nil
	}
	o = o.Normalized()
	var out []Plan
	seen := map[int]bool{}
	for _, want := range o.Widths {
		w := want
		if srcW < w {
			w = srcW
		}
		w = w / 2 * 2
		h := int(float64(w)*float64(srcH)/float64(srcW)/2) * 2
		if w < 2 || h < 2 || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, Plan{
			Width: w, Height: h,
			TileWidth: o.TileWidth, TileHeight: o.TileHeight,
			IntervalMS: o.IntervalMS, Qscale: o.Qscale,
			JpegQuality: o.JpegQuality, Threads: o.Threads,
			KeyFrameOnly: o.KeyFrameOnly,
			Priority:     o.niceValue(),
		})
	}
	return out
}

// Bandwidth is the peak bits per second a sheet costs to fetch while it
// plays: the biggest file over the time its grid covers, rounded up.
func Bandwidth(p Plan, maxFileBytes int64) int {
	per := float64(p.TileWidth*p.TileHeight) * float64(p.IntervalMS) / 1000
	return int(math.Ceil(float64(maxFileBytes) * 8 / per))
}

// Generator produces sheets in the background.
type Generator struct {
	store   storage.Store
	ffmpeg  string
	dataDir string
	sem     chan struct{}
	// options reads the current TrickplayOptions document; nil means the
	// shipped defaults.
	options func() Options

	mu       sync.Mutex
	inflight map[storage.ItemID]bool
	wg       sync.WaitGroup

	// taskMu guards the manual-run (scheduled task) state: how many task
	// jobs are in flight, the cancel func of the current batch and when it
	// last finished.
	taskMu     sync.Mutex
	taskJobs   int
	taskCancel context.CancelFunc
	taskCtx    context.Context
	taskLast   TaskResult
	// taskDone/taskTotal are the examined and expected item counts of the
	// in-flight batch, the denominator of TaskProgress.
	taskDone, taskTotal int
}

// TaskResult describes the most recently finished task batch.
type TaskResult struct {
	Start, End time.Time
	Cancelled  bool
}

// New returns a Generator that writes under dataDir/trickplay, runs at most
// concurrency ffmpeg processes at a time (<= 0 means 1) and reads the options
// document through options at the start of every pass, so a save on the page
// reaches the next extraction (nil means the shipped defaults).
func New(store storage.Store, ffmpegPath, dataDir string, concurrency int, options func() Options) *Generator {
	if concurrency <= 0 {
		concurrency = 1
	}
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	return &Generator{
		store: store, ffmpeg: ffmpegPath, dataDir: dataDir,
		sem: make(chan struct{}, concurrency), options: options,
		inflight: map[storage.ItemID]bool{},
	}
}

// optionSet is the options of the moment, normalized.
func (g *Generator) optionSet() Options {
	if g.options == nil {
		return DefaultOptions()
	}
	return g.options().Normalized()
}

// TaskRunning reports whether a task-initiated batch (RunTask) is in flight.
func (g *Generator) TaskRunning() bool {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	return g.taskJobs > 0
}

// TaskProgress reports how much of the in-flight task batch is done: the
// share of the items it set out to examine. ok is false while no batch runs
// and when the selection is empty (nothing to be a share of).
func (g *Generator) TaskProgress() (pct float64, ok bool) {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	if g.taskJobs == 0 || g.taskTotal <= 0 {
		return 0, false
	}
	pct = float64(g.taskDone) * 100 / float64(g.taskTotal)
	if pct > 100 {
		pct = 100
	}
	return pct, true
}

// stepTask counts one more examined item towards the batch's progress.
func (g *Generator) stepTask() {
	g.taskMu.Lock()
	g.taskDone++
	g.taskMu.Unlock()
}

// TaskLast returns the last finished batch (zero Start when none yet).
func (g *Generator) TaskLast() TaskResult {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	return g.taskLast
}

// CancelTask stops the in-flight task batch; it reports whether there was one.
func (g *Generator) CancelTask() bool {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	if g.taskJobs == 0 || g.taskCancel == nil {
		return false
	}
	g.taskCancel()
	return true
}

// RunTask generates missing sheets for every library that has trickplay
// enabled, regardless of the DuringScan option, as the "Generate Trickplay
// Images" task does. It returns immediately; the work runs in the background.
func (g *Generator) RunTask(libs []storage.Library) {
	g.taskMu.Lock()
	if g.taskJobs > 0 {
		g.taskMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	total := g.countItems(ctx, libs)
	g.taskCtx, g.taskCancel = ctx, cancel
	g.taskJobs = 1
	g.taskDone, g.taskTotal = 0, total
	start := time.Now().UTC()
	g.taskMu.Unlock()
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		o := g.optionSet()
		for _, lib := range libs {
			opts := ParseLibraryOptions(lib.LibraryOptions)
			if !opts.Enable || ctx.Err() != nil {
				continue
			}
			g.eachItem(ctx, lib, func(it storage.Item) {
				if ctx.Err() == nil {
					g.process(ctx, it, opts, o, false)
				}
				g.stepTask()
			})
		}
		g.taskMu.Lock()
		g.taskLast = TaskResult{Start: start, End: time.Now().UTC(), Cancelled: ctx.Err() != nil}
		g.taskJobs = 0
		g.taskMu.Unlock()
		cancel()
	}()
}

// Wait blocks until every queued job has finished (tests).
func (g *Generator) Wait() { g.wg.Wait() }

// DataRoot is the directory sheets are kept in unless a library asks to
// save them with the media.
func (g *Generator) DataRoot() string { return filepath.Join(g.dataDir, "trickplay") }

func widthDir(root string, p Plan) string { return filepath.Join(root, strconv.Itoa(p.Width)) }

// DirFor locates the directory that holds the sheets of item at width, the
// data directory first and the one beside the media second. "" when neither
// exists.
func (g *Generator) DirFor(item storage.Item, info storage.TrickplayInfo) string {
	cands := []string{
		filepath.Join(g.DataRoot(), string(item.ID), strconv.Itoa(info.Width)),
		sidecarDir(item, info.Width, info.TileWidth, info.TileHeight),
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "0.jpg")); err == nil {
			return c
		}
	}
	return ""
}

func sidecarDir(item storage.Item, w, tw, th int) string {
	if item.Path == "" {
		return ""
	}
	base := strings.TrimSuffix(filepath.Base(item.Path), filepath.Ext(item.Path))
	return filepath.Join(filepath.Dir(item.Path), base+".trickplay", fmt.Sprintf("%d - %dx%d", w, tw, th))
}

// EnqueueLibrary starts a background pass over the library's videos. When the
// library has trickplay switched off, what an earlier pass wrote is removed.
// force regenerates even an unchanged item and ignores DuringScan.
func (g *Generator) EnqueueLibrary(lib storage.Library, force bool) {
	opts := ParseLibraryOptions(lib.LibraryOptions)
	// ScanBehavior Blocking keeps the library scan open until the sheets are
	// written (trickplay.options.R5); the reference's default, NonBlocking,
	// lets the scan return while extraction continues.
	o := g.optionSet()
	blocking := o.Blocking()
	run := func(fn func(context.Context, storage.Item)) {
		pass := func() { g.eachItem(context.Background(), lib, func(it storage.Item) { fn(context.Background(), it) }) }
		if blocking {
			pass()
			return
		}
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			pass()
		}()
	}
	if !opts.Enable {
		run(g.remove)
		return
	}
	if !opts.DuringScan && !force {
		return
	}
	run(func(ctx context.Context, it storage.Item) { g.process(ctx, it, opts, o, force) })
}

// EnqueueItem starts a background job for one item of lib (a forced
// regeneration, the RegenerateTrickplay refresh).
func (g *Generator) EnqueueItem(lib storage.Library, item storage.Item, force bool) {
	opts := ParseLibraryOptions(lib.LibraryOptions)
	if !opts.Enable {
		return
	}
	o := g.optionSet()
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		g.process(context.Background(), item, opts, o, force)
	}()
}

// taskItemTypes are the item types a trickplay batch examines.
var taskItemTypes = []storage.ItemType{storage.ItemTypeMovie, storage.ItemTypeEpisode, storage.ItemTypeVideo, storage.ItemTypeMusicVideo}

// countItems is how many items the batch will examine: the size of every
// library whose trickplay is on. It is the denominator of TaskProgress, so a
// library that cannot be counted (a store error) is left out of both sides.
func (g *Generator) countItems(ctx context.Context, libs []storage.Library) int {
	total := 0
	for _, lib := range libs {
		if !ParseLibraryOptions(lib.LibraryOptions).Enable {
			continue
		}
		id := lib.ID
		page, err := g.store.QueryItems(ctx, storage.ItemFilter{
			LibraryID: &id, Recursive: true, Limit: 1, ItemTypes: taskItemTypes,
		})
		if err != nil {
			continue
		}
		total += page.TotalCount
	}
	return total
}

func (g *Generator) eachItem(ctx context.Context, lib storage.Library, fn func(storage.Item)) {
	id := lib.ID
	for off := 0; ; off += 500 {
		page, err := g.store.QueryItems(ctx, storage.ItemFilter{
			LibraryID: &id, Recursive: true, Limit: 500, Offset: off,
			ItemTypes: taskItemTypes,
		})
		if err != nil {
			log.Printf("trickplay: listing library %q: %v", lib.Name, err)
			return
		}
		for _, it := range page.Items {
			fn(it)
		}
		if len(page.Items) < 500 {
			return
		}
	}
}

func (g *Generator) remove(ctx context.Context, item storage.Item) {
	infos, err := g.store.QueryTrickplay(ctx, item.ID)
	if err != nil || len(infos) == 0 {
		return
	}
	for _, in := range infos {
		if d := g.DirFor(item, in); d != "" {
			_ = os.RemoveAll(d)
		}
		_ = os.RemoveAll(filepath.Join(g.DataRoot(), string(item.ID), strconv.Itoa(in.Width)))
		_ = g.store.DeleteTrickplayInfo(ctx, item.ID, in.Width)
	}
	_ = os.Remove(filepath.Join(g.DataRoot(), string(item.ID)))
}

func videoSize(item storage.Item) (w, h int) {
	for _, s := range item.MediaStreams {
		if s.Type == storage.StreamTypeVideo && s.Width != nil && s.Height != nil {
			return *s.Width, *s.Height
		}
	}
	return 0, 0
}

func stampOf(fi os.FileInfo, p Plan) string {
	return fmt.Sprintf("%d:%d:%d:%dx%d:%d:q%d:j%d:t%d:k%t",
		fi.Size(), fi.ModTime().UnixNano(), p.Width, p.TileWidth, p.TileHeight, p.IntervalMS,
		p.Qscale, p.JpegQuality, p.Threads, p.KeyFrameOnly)
}

// process makes the sheets of one item when they are missing or stale.
func (g *Generator) process(ctx context.Context, item storage.Item, opts LibraryOptions, o Options, force bool) {
	if item.RemoteURL != "" || item.VideoType != "" || item.ExtraType != "" || item.Path == "" {
		return
	}
	srcW, srcH := videoSize(item)
	var ticks int64
	if item.RunTimeTicks != nil {
		ticks = *item.RunTimeTicks
	}
	plans := Plans(srcW, srcH, ticks, o)
	if len(plans) == 0 {
		return
	}
	fi, err := os.Stat(item.Path)
	if err != nil || fi.IsDir() {
		return
	}
	g.mu.Lock()
	if g.inflight[item.ID] {
		g.mu.Unlock()
		return
	}
	g.inflight[item.ID] = true
	g.mu.Unlock()
	defer func() { g.mu.Lock(); delete(g.inflight, item.ID); g.mu.Unlock() }()

	for _, p := range plans {
		g.processPlan(ctx, item, opts, p, fi, force)
	}
}

// processPlan makes the sheets of one item at one width.
func (g *Generator) processPlan(ctx context.Context, item storage.Item, opts LibraryOptions, p Plan, fi os.FileInfo, force bool) {
	dir := widthDir(filepath.Join(g.DataRoot(), string(item.ID)), p)
	if opts.SaveWithMedia {
		dir = sidecarDir(item, p.Width, p.TileWidth, p.TileHeight)
	}
	stamp := stampOf(fi, p)
	if !force {
		if b, err := os.ReadFile(filepath.Join(dir, stampName)); err == nil && string(b) == stamp {
			if infos, _ := g.store.QueryTrickplay(ctx, item.ID); hasWidth(infos, p.Width) {
				return
			}
		}
	}

	g.sem <- struct{}{}
	defer func() { <-g.sem }()
	info, err := g.generate(ctx, item.Path, dir, p, stamp)
	if err != nil {
		log.Printf("trickplay: %s: %v", item.Path, err)
		return
	}
	// A pass that switched sides (data dir <-> beside the media) drops the old copy.
	other := filepath.Join(g.DataRoot(), string(item.ID), strconv.Itoa(p.Width))
	if opts.SaveWithMedia {
		_ = os.RemoveAll(other)
	}
	if err := g.store.UpsertTrickplayInfo(ctx, item.ID, info); err != nil {
		log.Printf("trickplay: %s: recording: %v", item.Path, err)
	}
}

func hasWidth(infos []storage.TrickplayInfo, w int) bool {
	for _, i := range infos {
		if i.Width == w {
			return true
		}
	}
	return false
}

func (g *Generator) generate(ctx context.Context, input, dir string, p Plan, stamp string) (storage.TrickplayInfo, error) {
	tmp := dir + ".tmp"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return storage.TrickplayInfo{}, err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(ctx, 6*time.Hour)
	defer cancel()
	// First the thumbnails one by one (their number is what ffmpeg's fps
	// filter makes of the video, not something to compute), then the sheets.
	thumbs := filepath.Join(tmp, "thumbs")
	if err := os.MkdirAll(thumbs, 0o755); err != nil {
		return storage.TrickplayInfo{}, err
	}
	if err := g.run(ctx, p.Priority, extractionArgs(p, input, filepath.Join(thumbs, "%d.jpg"))...); err != nil {
		return storage.TrickplayInfo{}, err
	}
	count := 0
	for {
		if _, err := os.Stat(filepath.Join(thumbs, strconv.Itoa(count)+".jpg")); err != nil {
			break
		}
		count++
	}
	if count == 0 {
		return storage.TrickplayInfo{}, fmt.Errorf("ffmpeg produced no thumbnail")
	}
	if err := g.run(ctx, p.Priority, sheetArgs(p, filepath.Join(thumbs, "%d.jpg"), filepath.Join(tmp, "%d.jpg"))...); err != nil {
		return storage.TrickplayInfo{}, err
	}
	_ = os.RemoveAll(thumbs)
	files, _ := filepath.Glob(filepath.Join(tmp, "*.jpg"))
	per := p.TileWidth * p.TileHeight
	if len(files) != (count+per-1)/per {
		return storage.TrickplayInfo{}, fmt.Errorf("ffmpeg made %d sheets for %d thumbnails", len(files), count)
	}
	var maxSize int64
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Size() > maxSize {
			maxSize = fi.Size()
		}
	}
	p2 := p
	if err := os.WriteFile(filepath.Join(tmp, stampName), []byte(stamp), 0o644); err != nil {
		return storage.TrickplayInfo{}, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return storage.TrickplayInfo{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return storage.TrickplayInfo{}, err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return storage.TrickplayInfo{}, err
	}
	if f, err := os.Open(filepath.Join(dir, "0.jpg")); err == nil {
		if cfg, err := jpeg.DecodeConfig(f); err == nil && cfg.Width%p.TileWidth == 0 && cfg.Height%p.TileHeight == 0 {
			p2.Width, p2.Height = cfg.Width/p.TileWidth, cfg.Height/p.TileHeight
		}
		f.Close()
	}
	return storage.TrickplayInfo{
		Width: p2.Width, Height: p2.Height, TileWidth: p.TileWidth, TileHeight: p.TileHeight,
		ThumbnailCount: count, Interval: p.IntervalMS, Bandwidth: Bandwidth(p, maxSize),
	}, nil
}

// extractionArgs is the step that samples one thumbnail per interval out of
// the whole video (trickplay.options.R1-R3). Every flag below was measured on
// the reference's own command line: only key frames under
// EnableKeyFrameOnlyExtraction, ProcessThreads in both positions, and Qscale
// as the mjpeg quality.
func extractionArgs(p Plan, input, outPattern string) []string {
	args := make([]string, 0, 24)
	if p.KeyFrameOnly {
		args = append(args, "-skip_frame", "nokey")
	}
	args = append(args, threadArgs(p)...)
	args = append(args,
		"-i", input, "-map", "0:v:0", "-an", "-sn",
		"-vf", extractionFilter(p))
	args = append(args, threadArgs(p)...)
	args = append(args,
		"-c:v", "mjpeg", "-qscale:v", strconv.Itoa(p.Qscale),
		"-start_number", "0", "-f", "image2", outPattern)
	return args
}

// extractionFilter is the sampling filter: one frame every IntervalMS, scaled
// to the plan's thumbnail size.
func extractionFilter(p Plan) string {
	return fmt.Sprintf("fps=1000/%d,scale=%d:%d", p.IntervalMS, p.Width, p.Height)
}

// sheetArgs is the step that lays the thumbnails out on one sprite grid.
// JpegQuality is translated to the mjpeg qscale the sheet is written with.
func sheetArgs(p Plan, inPattern, outPattern string) []string {
	return []string{
		"-start_number", "0", "-i", inPattern,
		"-vf", fmt.Sprintf("tile=%dx%d", p.TileWidth, p.TileHeight),
		"-c:v", "mjpeg", "-q:v", strconv.Itoa(jpegQscaleFromQuality(p.JpegQuality)),
		"-start_number", "0", "-f", "image2", outPattern,
	}
}

// threadArgs is the thread pin of one step. The shipped ProcessThreads is 1,
// and the reference writes -threads 1 twice for it; this server leaves the
// count to ffmpeg at that default, because pinning the whole-video decode to
// one thread measured about four times slower on a 1080p source. Any other
// value is written the way the reference writes it (docs/13, DIV-45).
func threadArgs(p Plan) []string {
	if p.Threads <= 1 {
		return nil
	}
	return []string{"-threads", strconv.Itoa(p.Threads)}
}

// run executes one ffmpeg step, at the requested priority when the platform
// lets it (best effort: the reference logs a failure and carries on too).
func (g *Generator) run(ctx context.Context, nice int, args ...string) error {
	full := append([]string{"-v", "error", "-nostdin"}, args...)
	cmd := exec.CommandContext(ctx, g.ffmpeg, full...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ffmpeg: %v", err)
	}
	setProcessPriority(cmd.Process.Pid, nice)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, tail(out.String()))
	}
	return nil
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}
