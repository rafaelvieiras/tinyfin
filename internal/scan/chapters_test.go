package scan

import (
	"strconv"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/chapterimg"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func TestChaptersFromProbe(t *testing.T) {
	got := chaptersFromProbe(ffprobeOutput{Chapters: []ffprobeChapter{
		{StartTime: "4.000000", Tags: map[string]string{"TITLE": " Finale "}},
		{StartTime: "0.000000", Tags: map[string]string{"title": "Opening"}},
		{StartTime: "2.500000"},
		{StartTime: "bogus"},
	}})
	if len(got) != 3 {
		t.Fatalf("got %d chapters, want 3: %+v", len(got), got)
	}
	want := []struct {
		ticks int64
		name  string
	}{{0, "Opening"}, {25000000, ""}, {40000000, "Finale"}}
	for i, w := range want {
		if got[i].StartTicks != w.ticks || got[i].Name != w.name {
			t.Errorf("chapter %d = %+v, want %+v", i, got[i], w)
		}
	}
}

func TestWithDummyChapters(t *testing.T) {
	s := &Scanner{}
	own := []storage.ChapterRef{{StartTicks: 0, Name: "Opening"}}
	if got := s.withDummyChapters(own, 200_000_000); len(got) != 1 || got[0].Name != "Opening" {
		t.Errorf("a file with chapters keeps them: %+v", got)
	}
	if got := s.withDummyChapters(nil, 200_000_000); got != nil {
		t.Errorf("no provider, no synthetic chapters: %+v", got)
	}
	s.SetChapterOptions(func() chapterimg.Options { return chapterimg.Options{DummyChapterDuration: 5} })
	got := s.withDummyChapters(nil, 200_000_000)
	if len(got) != 4 {
		t.Fatalf("got %d chapters, want 4: %+v", len(got), got)
	}
	for i, w := range []int64{0, 50_000_000, 100_000_000, 150_000_000} {
		if got[i].StartTicks != w || got[i].Name != "Chapter "+strconv.Itoa(i+1) {
			t.Errorf("chapter %d = %+v, want %d named Chapter %d", i, got[i], w, i+1)
		}
	}
}
