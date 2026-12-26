package mediasegments

import (
	"context"
	"log"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/guid"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// TaskResult is the outcome of the last extraction batch.
type TaskResult struct {
	Start, End time.Time
	Cancelled  bool
}

// Generator extracts media segments for eligible items and persists them.
// It owns the task state reported by GET /ScheduledTasks.
type Generator struct {
	store    storage.Store
	patterns func(context.Context) (Patterns, error)

	wg sync.WaitGroup

	taskMu     sync.Mutex
	taskJobs   int
	taskCancel context.CancelFunc
	taskLast   TaskResult
	taskDone   int
	taskTotal  int
}

// New returns a Generator reading its current pattern set through patterns
// (nil uses DefaultPatterns).
func New(store storage.Store, patterns func(context.Context) (Patterns, error)) *Generator {
	if patterns == nil {
		patterns = func(context.Context) (Patterns, error) { return DefaultPatterns(), nil }
	}
	return &Generator{store: store, patterns: patterns}
}

var taskItemTypes = []storage.ItemType{
	storage.ItemTypeMovie,
	storage.ItemTypeEpisode,
	storage.ItemTypeAudio,
}

// TaskRunning reports whether a task-initiated batch is in flight.
func (g *Generator) TaskRunning() bool {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	return g.taskJobs > 0
}

// TaskProgress reports how much of the in-flight batch is done (share of the
// items it set out to examine); ok is false while idle or with no items.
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

// TaskLast returns the last finished batch (zero Start when none yet).
func (g *Generator) TaskLast() TaskResult {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	return g.taskLast
}

// CancelTask stops the in-flight batch; it reports whether one was running.
func (g *Generator) CancelTask() bool {
	g.taskMu.Lock()
	defer g.taskMu.Unlock()
	if g.taskJobs == 0 || g.taskCancel == nil {
		return false
	}
	g.taskCancel()
	return true
}

// Wait blocks until every running batch has finished (tests and Shutdown).
func (g *Generator) Wait() { g.wg.Wait() }

// RunTask starts extraction for the enabled libraries and returns at once.
func (g *Generator) RunTask(libs []storage.Library) {
	g.taskMu.Lock()
	if g.taskJobs > 0 {
		g.taskMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	total := g.countItems(ctx, libs)
	g.taskCancel = cancel
	g.taskJobs = 1
	g.taskDone, g.taskTotal = 0, total
	start := time.Now().UTC()
	g.taskMu.Unlock()

	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		g.runBatch(ctx, libs)
		g.taskMu.Lock()
		g.taskLast = TaskResult{Start: start, End: time.Now().UTC(), Cancelled: ctx.Err() != nil}
		g.taskJobs = 0
		g.taskCancel = nil
		g.taskMu.Unlock()
		cancel()
	}()
}

func (g *Generator) runBatch(ctx context.Context, libs []storage.Library) {
	if g.store == nil {
		return
	}
	p, err := g.patterns(ctx)
	if err != nil {
		log.Printf("mediasegments: reading pattern configuration: %v", err)
		return
	}
	provider, err := NewChapterProvider(p)
	if err != nil {
		log.Printf("mediasegments: compiling pattern configuration: %v", err)
		return
	}
	for _, lib := range libs {
		if ctx.Err() != nil {
			return
		}
		opts := ParseLibraryOptions(lib.LibraryOptions)
		if !opts.ProviderEnabled(ProviderName) {
			continue
		}
		g.eachItem(ctx, lib, func(it storage.Item) {
			if ctx.Err() == nil {
				g.process(ctx, it, provider)
			}
			g.stepTask()
		})
	}
}

func (g *Generator) stepTask() {
	g.taskMu.Lock()
	g.taskDone++
	g.taskMu.Unlock()
}

func (g *Generator) countItems(ctx context.Context, libs []storage.Library) int {
	total := 0
	for _, lib := range libs {
		if !ParseLibraryOptions(lib.LibraryOptions).ProviderEnabled(ProviderName) {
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
		if ctx.Err() != nil {
			return
		}
		page, err := g.store.QueryItems(ctx, storage.ItemFilter{
			LibraryID: &id, Recursive: true, Limit: 500, Offset: off, ItemTypes: taskItemTypes,
		})
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("mediasegments: listing library %q: %v", lib.Name, err)
			}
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

func (g *Generator) process(ctx context.Context, item storage.Item, provider *ChapterProvider) {
	if ctx.Err() != nil || item.Path == "" || item.RemoteURL != "" {
		return
	}
	info, err := os.Stat(item.Path)
	if err != nil || info.IsDir() {
		return
	}
	existing, err := g.store.ListMediaSegmentsForProvider(ctx, item.ID, provider.Name())
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("mediasegments: reading segments of %s: %v", item.ID, err)
		}
		return
	}
	chapters := make([]Chapter, 0, len(item.Chapters))
	for _, ch := range item.Chapters {
		chapters = append(chapters, Chapter{StartTicks: ch.StartTicks, Name: ch.Name})
	}
	generated, err := provider.Generate(ctx, Request{RunTimeTicks: item.RunTimeTicks, Chapters: chapters})
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("mediasegments: extracting segments of %s: %v", item.ID, err)
		}
		return
	}
	if sameSegments(existing, generated) {
		return
	}
	rows := make([]storage.MediaSegment, 0, len(generated))
	for _, seg := range generated {
		rows = append(rows, storage.MediaSegment{
			ID: guid.New(), ItemID: item.ID, Type: seg.Type,
			StartTicks: seg.StartTicks, EndTicks: seg.EndTicks, Provider: provider.Name(),
		})
	}
	if err := g.store.ReplaceMediaSegments(ctx, item.ID, provider.Name(), rows); err != nil && ctx.Err() == nil {
		log.Printf("mediasegments: storing segments of %s: %v", item.ID, err)
	}
}

type segmentKey struct {
	typ        storage.SegmentType
	start, end int64
}

func sameSegments(existing []storage.MediaSegment, generated []Segment) bool {
	if len(existing) != len(generated) {
		return false
	}
	a := make([]segmentKey, len(existing))
	for i, s := range existing {
		a[i] = segmentKey{s.Type, s.StartTicks, s.EndTicks}
	}
	b := make([]segmentKey, len(generated))
	for i, s := range generated {
		b[i] = segmentKey{s.Type, s.StartTicks, s.EndTicks}
	}
	less := func(s []segmentKey) func(i, j int) bool {
		return func(i, j int) bool {
			if s[i].start != s[j].start {
				return s[i].start < s[j].start
			}
			if s[i].end != s[j].end {
				return s[i].end < s[j].end
			}
			return s[i].typ < s[j].typ
		}
	}
	sort.Slice(a, less(a))
	sort.Slice(b, less(b))
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
