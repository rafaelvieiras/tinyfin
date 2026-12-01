package chapterimg

import (
	"context"
	"image"
	_ "image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func TestSizeTable(t *testing.T) {
	// Measured from the reference's own stills for every accepted name: a
	// fixed 16:9 ladder, whatever the source's aspect and size.
	want := map[string][2]int{
		"P144": {256, 144}, "P240": {426, 240}, "P360": {640, 360},
		"P480": {854, 480}, "P720": {1280, 720}, "P1080": {1920, 1080},
	}
	for name, size := range want {
		w, h, ok := Options{Resolution: name}.Size()
		if !ok || w != size[0] || h != size[1] {
			t.Errorf("%s: got %dx%d ok=%v, want %dx%d", name, w, h, ok, size[0], size[1])
		}
	}
	if _, _, ok := (Options{Resolution: "MatchSource"}).Size(); ok {
		t.Error("MatchSource must not pin a size: the video's own one is kept")
	}
	if _, _, ok := (Options{Resolution: "P999"}).Normalized().Size(); ok {
		t.Error("an unknown name falls back to MatchSource")
	}
}

func TestNormalized(t *testing.T) {
	for _, in := range []string{"p1080", "  P1080 ", "P1080"} {
		if got := (Options{Resolution: in}).Normalized().Resolution; got != "P1080" {
			t.Errorf("%q normalised to %q", in, got)
		}
	}
	if got := (Options{}).Normalized().Resolution; got != "MatchSource" {
		t.Errorf("missing member: %q", got)
	}
	if got := (Options{Resolution: "Full"}).Normalized().Resolution; got != "MatchSource" {
		t.Errorf("Full is not an accepted name (measured): %q", got)
	}
	o := Options{DummyChapterDuration: -5, TimeoutMs: -1}.Normalized()
	if o.DummyChapterDuration != 0 || o.TimeoutMs != 0 {
		t.Errorf("negative members: %+v", o)
	}
}

func TestDummyChapters(t *testing.T) {
	const sec = int64(10_000_000)
	// Measured on a 20 s file: 5 asks for 4, 3 for 6, 7 for 2, 20 for 1 and
	// anything longer than the runtime for one at the very start.
	cases := []struct {
		runtime int64
		dummy   int
		want    []int64
	}{
		{20 * sec, 5, []int64{0, 5 * sec, 10 * sec, 15 * sec}},
		{20 * sec, 3, []int64{0, 3 * sec, 6 * sec, 9 * sec, 12 * sec, 15 * sec}},
		{20 * sec, 7, []int64{0, 7 * sec}},
		{20 * sec, 20, []int64{0}},
		{20 * sec, 25, []int64{0}},
		{20 * sec, 0, nil},
		{0, 5, nil},
	}
	for _, c := range cases {
		got := DummyChapters(c.runtime, c.dummy)
		if len(got) != len(c.want) {
			t.Fatalf("runtime %d dummy %d: %v, want %v", c.runtime, c.dummy, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("runtime %d dummy %d: %v, want %v", c.runtime, c.dummy, got, c.want)
			}
		}
	}
	if got := DummyChapterName(3); got != "Chapter 3" {
		t.Errorf("name: %q", got)
	}
}

func TestStillArgsCarriesTheFilterAndTheSize(t *testing.T) {
	args := strings.Join(StillArgs("/media/film.mkv", 10_000_000, "/tmp/out.jpg", ""), " ")
	want := "-vf scale=round(iw*sar/2)*2:round(ih/2)*2,thumbnail=n=24"
	if !strings.Contains(args, want) {
		t.Errorf("StillArgs() = %q, want %q", args, want)
	}
	if strings.Contains(args, "-s ") {
		t.Errorf("MatchSource must not pin a size: %q", args)
	}
	sized := strings.Join(StillArgs("/media/film.mkv", 10_000_000, "/tmp/out.jpg", "256x144"), " ")
	if !strings.Contains(sized, "-s 256x144") {
		t.Errorf("an explicit resolution writes -s: %q", sized)
	}
}

// fakeFFmpeg writes a JPEG of the size the arguments ask for and records the
// command line it was given.
func fakeFFmpeg(t *testing.T, dir string) (string, func() string) {
	t.Helper()
	logPath := filepath.Join(dir, "calls.log")
	script := filepath.Join(dir, "ffmpeg")
	body := `#!/bin/sh
printf '%s\n' "$*" >> ` + logPath + `
w=64; h=64
prev=""
for a in "$@"; do
  if [ "$prev" = "-s" ]; then w="${a%x*}"; h="${a#*x}"; fi
  prev="$a"
done
out=""
for a in "$@"; do out="$a"; done
` + ffmpegStubWriteJPEG + `
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		b, _ := os.ReadFile(logPath)
		return string(b)
	}
	return script, read
}

func TestProcessWritesTheChosenSizeAndRepeatsOnChange(t *testing.T) {
	dir := t.TempDir()
	stub, calls := fakeFFmpeg(t, dir)
	vid := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(vid, []byte("not really a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := storage.Item{ID: "abc", Path: vid, Type: storage.ItemTypeMovie,
		Chapters: []storage.ChapterRef{{StartTicks: 10_000_000}}}
	options := Options{Resolution: "P144"}
	g := New(nil, stub, filepath.Join(dir, "data"), func() Options { return options })
	g.process(context.Background(), item, options.Normalized())

	got := calls()
	if !strings.Contains(got, "-s 256x144") {
		t.Fatalf("the still was not written at the chosen size: %s", got)
	}
	img, err := os.Open(g.Path(item.ID, 10_000_000))
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	cfg, _, err := image.DecodeConfig(img)
	if err != nil || cfg.Width != 256 || cfg.Height != 144 {
		t.Fatalf("still is %dx%d (%v), want 256x144", cfg.Width, cfg.Height, err)
	}

	// The same options again do not extract again.
	before := len(strings.Split(strings.TrimSpace(got), "\n"))
	g.process(context.Background(), item, options.Normalized())
	if after := len(strings.Split(strings.TrimSpace(calls()), "\n")); after != before {
		t.Fatalf("extracted again although nothing changed: %d -> %d calls", before, after)
	}

	// Another resolution does, and it lands on the new size.
	options = Options{Resolution: "P240"}
	g.process(context.Background(), item, options.Normalized())
	if !strings.Contains(calls(), "-s 426x240") {
		t.Fatalf("a resolution change did not re-extract: %s", calls())
	}
	if tagBefore, tagAfter := Tag(g.Path(item.ID, 10_000_000), time.Now()), Tag(g.Path(item.ID, 10_000_000), time.Now().Add(time.Second)); tagBefore == tagAfter {
		t.Error("the tag must follow the picture's date")
	}
}

func TestProcessHonoursTheTimeout(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "ffmpeg")
	// A still that takes a second, against a 20 ms timeout.
	body := `#!/bin/sh
sleep 1
` + ffmpegStubWriteJPEG + `
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	vid := filepath.Join(dir, "v.mkv")
	if err := os.WriteFile(vid, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	item := storage.Item{ID: "abc", Path: vid, Type: storage.ItemTypeMovie,
		Chapters: []storage.ChapterRef{{StartTicks: 10_000_000}}}
	g := New(nil, script, filepath.Join(dir, "data"), nil)
	g.process(context.Background(), item, Options{TimeoutMs: 20}.Normalized())
	if _, _, ok := g.Picture(item.ID, item.Chapters[0]); ok {
		t.Fatal("a timed-out still must not be kept")
	}
}

// ffmpegStubWriteJPEG is the tail of the fake ffmpeg: it writes a JPEG of
// size $w x $h to the last argument, using ffmpeg when it is available and a
// minimal 1x1 JPEG otherwise (the test that reads the size stubs -s itself).
const ffmpegStubWriteJPEG = `if command -v ffmpeg >/dev/null 2>&1; then
  ffmpeg -v error -y -f lavfi -i "color=c=gray:s=${w}x${h}" -frames:v 1 "$out" 2>/dev/null
fi
if [ ! -s "$out" ]; then
  printf '\377\330\377\340\000\020JFIF\000\001\001\000\000\001\000\001\000\000\377\333\000C\000\377\331' > "$out"
fi
`
