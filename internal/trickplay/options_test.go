package trickplay

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The flags below are the ones the reference's own extraction command line
// carries, measured member by member (issue #80, docs/contract/specs/
// trickplay.md). A member the operator never touched reproduces the command
// line this server had before the options existed.

func joinArgs(args []string) string { return strings.Join(args, " ") }

// TestDefaultOptionsReproduceTheCommandLine: with no option changed, the two
// steps are what the extractor always ran — no thread pin, no key-frame skip,
// qscale 4, the 10 s interval and the 10x10 grid.
func TestDefaultOptionsReproduceTheCommandLine(t *testing.T) {
	p, ok := Plans(320, 240, 25_500_0000, DefaultOptions())[0], true
	if !ok {
		t.Fatal("no plan")
	}
	extraction := joinArgs(extractionArgs(p, "/media/a.mkv", "/tmp/t/%d.jpg"))
	want := "-i /media/a.mkv -map 0:v:0 -an -sn -vf fps=1000/10000,scale=320:240 -c:v mjpeg -qscale:v 4 -start_number 0 -f image2 /tmp/t/%d.jpg"
	if extraction != want {
		t.Errorf("extraction = %q, want %q", extraction, want)
	}
	sheet := joinArgs(sheetArgs(p, "/tmp/t/%d.jpg", "/tmp/s/%d.jpg"))
	wantSheet := "-start_number 0 -i /tmp/t/%d.jpg -vf tile=10x10 -c:v mjpeg -q:v 5 -start_number 0 -f image2 /tmp/s/%d.jpg"
	if sheet != wantSheet {
		t.Errorf("sheet = %q, want %q", sheet, wantSheet)
	}
}

// TestProcessThreadsAreWrittenInBothPositions: the reference writes
// -threads N before the input and again before the encoder. The shipped value
// of 1 is not written at all (DIV-45: pinning the whole-video decode to one
// thread measured about four times slower).
func TestProcessThreadsAreWrittenInBothPositions(t *testing.T) {
	o := DefaultOptions()
	o.Threads = 3
	plans := Plans(320, 240, 25_500_0000, o)
	got := joinArgs(extractionArgs(plans[0], "in.mkv", "out/%d.jpg"))
	if strings.Count(got, "-threads 3") != 2 {
		t.Errorf("extraction = %q, want -threads 3 twice", got)
	}
	if strings.Index(got, "-threads 3") > strings.Index(got, "-i in.mkv") {
		t.Errorf("extraction = %q, want one -threads before the input", got)
	}
	one := joinArgs(extractionArgs(Plans(320, 240, 25_500_0000, DefaultOptions())[0], "in.mkv", "out/%d.jpg"))
	if strings.Contains(one, "-threads") {
		t.Errorf("the shipped thread count must not be written: %q", one)
	}
}

// TestKeyFrameOnlySkipsToKeyFrames: EnableKeyFrameOnlyExtraction adds
// -skip_frame nokey before the input, which is what makes the extraction yield
// fewer thumbnails than the interval alone would.
func TestKeyFrameOnlySkipsToKeyFrames(t *testing.T) {
	o := DefaultOptions()
	o.KeyFrameOnly = true
	got := extractionArgs(Plans(320, 240, 25_500_0000, o)[0], "in.mkv", "out/%d.jpg")
	if len(got) < 2 || got[0] != "-skip_frame" || got[1] != "nokey" {
		t.Fatalf("args = %v, want -skip_frame nokey first", got)
	}
}

// TestQscaleAndJpegQuality: Qscale reaches the extraction as -qscale:v, and
// JpegQuality reaches the sheet as its qscale counterpart.
func TestQscaleAndJpegQuality(t *testing.T) {
	o := DefaultOptions()
	o.Qscale = 8
	o.JpegQuality = 65
	plans := Plans(320, 240, 25_500_0000, o)
	if got := joinArgs(extractionArgs(plans[0], "in.mkv", "out/%d.jpg")); !strings.Contains(got, "-qscale:v 8") {
		t.Errorf("extraction = %q, want -qscale:v 8", got)
	}
	if got := joinArgs(sheetArgs(plans[0], "in/%d.jpg", "out/%d.jpg")); !strings.Contains(got, "-q:v 12") {
		t.Errorf("sheet = %q, want the quality 65 translated to -q:v 12", got)
	}
}

// TestJpegQualityTranslation pins the quality to qscale table: 100 is the best
// mjpeg has (2), 0 is the worst (31), and the shipped 90 sits near the top.
func TestJpegQualityTranslation(t *testing.T) {
	cases := []struct{ quality, want int }{
		{100, 2}, {90, 5}, {65, 12}, {50, 16}, {1, 31}, {0, 5}, {120, 2},
	}
	for _, c := range cases {
		if got := jpegQscaleFromQuality(c.quality); got != c.want {
			t.Errorf("jpegQscaleFromQuality(%d) = %d, want %d", c.quality, got, c.want)
		}
	}
}

// TestIntervalDrivesTheSamplingRate: the fps filter is 1000/Interval.
func TestIntervalDrivesTheSamplingRate(t *testing.T) {
	o := DefaultOptions()
	o.IntervalMS = 5000
	got := joinArgs(extractionArgs(Plans(320, 240, 25_500_0000, o)[0], "in.mkv", "out/%d.jpg"))
	if !strings.Contains(got, "fps=1000/5000") {
		t.Errorf("extraction = %q, want fps=1000/5000", got)
	}
}

// TestOnePlanPerWidthAscending: every width of WidthResolutions is extracted,
// ascending, capped at the picture width so a narrow source collapses to one
// plan and never upscales.
func TestOnePlanPerWidthAscending(t *testing.T) {
	o := DefaultOptions()
	o.Widths = []int{640, 160, 320}
	plans := Plans(1280, 720, 40_000_0000, o)
	got := make([]int, 0, len(plans))
	for _, p := range plans {
		got = append(got, p.Width)
	}
	want := []int{160, 320, 640}
	if len(got) != len(want) {
		t.Fatalf("widths = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("widths = %v, want %v", got, want)
		}
	}
	if plans[2].Height != 360 {
		t.Errorf("640 wide plan height = %d, want 360", plans[2].Height)
	}

	narrow := Plans(320, 180, 40_000_0000, o)
	if len(narrow) != 2 || narrow[0].Width != 160 || narrow[1].Width != 320 {
		t.Errorf("a 320-wide source plans = %+v, want 160 and 320 only", narrow)
	}
}

// TestGridComesFromTheOptions: TileWidth/TileHeight reach the sheet step.
func TestGridComesFromTheOptions(t *testing.T) {
	o := DefaultOptions()
	o.TileWidth, o.TileHeight = 5, 4
	got := joinArgs(sheetArgs(Plans(320, 180, 40_000_0000, o)[0], "in/%d.jpg", "out/%d.jpg"))
	if !strings.Contains(got, "tile=5x4") {
		t.Errorf("sheet = %q, want tile=5x4", got)
	}
}

// TestNormalizedFillsZeroMembers: a document that names nothing (or an older
// one) means the shipped defaults, never a zero-width or zero-interval sheet.
func TestNormalizedFillsZeroMembers(t *testing.T) {
	got := Options{Widths: []int{0, -1}}.Normalized()
	d := DefaultOptions()
	if len(got.Widths) != 1 || got.Widths[0] != d.Widths[0] || got.IntervalMS != d.IntervalMS ||
		got.TileWidth != d.TileWidth || got.TileHeight != d.TileHeight || got.Qscale != d.Qscale ||
		got.JpegQuality != d.JpegQuality || got.Threads != d.Threads || got.ScanBehavior != d.ScanBehavior ||
		got.Priority != d.Priority {
		t.Errorf("normalized = %+v, want the defaults %+v", got, d)
	}
}

// TestScanBehaviorBlocking: only Blocking keeps the scan open.
func TestScanBehaviorBlocking(t *testing.T) {
	o := DefaultOptions()
	if o.Blocking() {
		t.Error("the shipped ScanBehavior must be NonBlocking")
	}
	o.ScanBehavior = ScanBlocking
	if !o.Blocking() {
		t.Error("ScanBehavior Blocking must block")
	}
}

// TestProcessPriorityMapsToNice: the page's priority classes are the process
// priorities the reference applies to ffmpeg, never an argument.
func TestProcessPriorityMapsToNice(t *testing.T) {
	cases := map[string]int{
		PriorityIdle: 19, PriorityBelowNormal: 10, PriorityNormal: 0,
		PriorityAboveNormal: -5, PriorityHigh: -10, PriorityRealTime: -20, "": 10,
	}
	for prio, want := range cases {
		o := DefaultOptions()
		o.Priority = prio
		if got := o.Normalized().niceValue(); got != want {
			t.Errorf("priority %q = nice %d, want %d", prio, got, want)
		}
	}
}

// TestTheProviderReachesTheArguments: the generator asks for the options on
// every item, so a page save reaches the next extraction without a restart.
func TestTheProviderReachesTheArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in is a shell script")
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "args.txt")
	stub := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> " + record + "; done\nexit 1\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := DefaultOptions()
	saved.IntervalMS = 5000
	saved.Widths = []int{160}
	saved.KeyFrameOnly = true
	g := New(nil, stub, dir, 1, func() Options { return saved })
	plans := Plans(320, 240, 40_000_0000, g.optionSet())
	if len(plans) != 1 || plans[0].Width != 160 {
		t.Fatalf("plans = %+v, want one at 160", plans)
	}
	// A failing stand-in stops generate after the extraction step, which is the
	// one that carries the options.
	_, _ = g.generate(context.Background(), filepath.Join(dir, "film.mkv"), filepath.Join(dir, "trick"), plans[0], "stamp")
	raw, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the stand-in recorded nothing: %v", err)
	}
	args := strings.Join(strings.Split(strings.TrimSpace(string(raw)), "\n"), " ")
	for _, want := range []string{"-skip_frame nokey", "fps=1000/5000", "scale=160:120"} {
		if !strings.Contains(args, want) {
			t.Errorf("extraction args = %q, want %q", args, want)
		}
	}
}
