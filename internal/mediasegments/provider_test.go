package mediasegments

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

func ticksPtr(v int64) *int64 { return &v }

func TestDefaultAndCustomPatterns(t *testing.T) {
	p := DefaultPatterns()
	cases := []struct {
		title string
		want  storage.SegmentType
	}{
		{"Opening", storage.SegmentTypeIntro},
		{"OP", storage.SegmentTypeIntro},
		{"a commercial break", storage.SegmentTypeCommercial},
		{"Advert", storage.SegmentTypeCommercial},
		{"Next time on", storage.SegmentTypePreview},
		{"Previously on", storage.SegmentTypeRecap},
		{"Ending", storage.SegmentTypeOutro},
		{"ED", storage.SegmentTypeOutro},
	}
	for _, tc := range cases {
		got, ok := MatchTitle(p, tc.title)
		if !ok || got != tc.want {
			t.Errorf("MatchTitle(%q) = %v, %v; want %v", tc.title, got, ok, tc.want)
		}
	}
	if _, ok := MatchTitle(p, "Chapter 1"); ok {
		t.Error("unmatched title matched")
	}
	if _, ok := MatchTitle(p, ""); ok {
		t.Error("empty title matched")
	}
	// First matching field wins even when a later field also matches.
	got, ok := MatchTitle(p, "opening commercial")
	if !ok || got != storage.SegmentTypeIntro {
		t.Errorf("opening commercial = %v, %v; want Intro", got, ok)
	}
	// An empty field disables that pattern; a later matching field wins.
	custom := p
	custom.Intro = ""
	got, ok = MatchTitle(custom, "opening commercial")
	if !ok || got != storage.SegmentTypeCommercial {
		t.Errorf("opening commercial with Intro disabled = %v, %v; want Commercial", got, ok)
	}
	if _, ok := MatchTitle(custom, "opening"); ok {
		t.Error("opening matched with Intro disabled")
	}
}

func TestParsePatternsDefaultsPartialClearingAndValidation(t *testing.T) {
	p, err := ParsePatterns(nil)
	if err != nil || p != DefaultPatterns() {
		t.Fatalf("ParsePatterns(nil) = %+v, %v", p, err)
	}
	p, err = ParsePatterns([]byte(`{"intro":"custom","outro":null}`))
	if err != nil {
		t.Fatalf("ParsePatterns partial: %v", err)
	}
	if p.Intro != "custom" || p.Outro != "" || p.Commercial != DefaultPatterns().Commercial {
		t.Fatalf("partial patterns = %+v", p)
	}
	base := DefaultPatterns()
	applied, err := ApplyPatterns(base, []byte(`{"recap":""}`))
	if err != nil || applied.Recap != "" || applied.Intro != base.Intro {
		t.Fatalf("ApplyPatterns = %+v, %v", applied, err)
	}
	for _, bad := range []string{
		`{"intro":"[unclosed"}`,
		`{"commercial":12}`,
		`[]`,
		`{`,
	} {
		if _, err := ParsePatterns([]byte(bad)); err == nil {
			t.Errorf("ParsePatterns(%s) succeeded, want error", bad)
		}
	}
	_, err = ParsePatterns([]byte(`{"preview":"[bad"}`))
	var fe *PatternFieldError
	if err == nil || !strings.Contains(err.Error(), "preview") {
		t.Fatalf("invalid preview error = %v", err)
	}
	if ok := errorAs(err, &fe); !ok || fe.Field != "preview" {
		t.Fatalf("error does not name preview field: %v", err)
	}
	enc := EncodePatterns(DefaultPatterns())
	var decoded Patterns
	if err := json.Unmarshal(enc, &decoded); err != nil {
		t.Fatalf("EncodePatterns invalid JSON: %v", err)
	}
	// EncodePatterns uses lowercase keys; re-parsing must round-trip.
	round, err := ParsePatterns(enc)
	if err != nil || round.Intro != DefaultPatterns().Intro || round.Outro != DefaultPatterns().Outro {
		t.Fatalf("round trip = %+v, %v", round, err)
	}
}

func errorAs(err error, target **PatternFieldError) bool {
	for err != nil {
		if e, ok := err.(*PatternFieldError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestChapterProviderGenerateRules(t *testing.T) {
	prov, err := NewChapterProvider(DefaultPatterns())
	if err != nil {
		t.Fatalf("NewChapterProvider: %v", err)
	}
	req := Request{
		RunTimeTicks: ticksPtr(1000),
		Chapters: []Chapter{
			{StartTicks: 0, Name: "Opening"},
			{StartTicks: 100, Name: ""}, // untitled chapter skipped, still bounds the previous
			{StartTicks: 200, Name: "Unmatched"},
			{StartTicks: 300, Name: "Commercial"},
			{StartTicks: 400, Name: "Credits"},
		},
	}
	segs, err := prov.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want := []Segment{
		{Type: storage.SegmentTypeIntro, StartTicks: 0, EndTicks: 100},
		{Type: storage.SegmentTypeCommercial, StartTicks: 300, EndTicks: 400},
		{Type: storage.SegmentTypeOutro, StartTicks: 400, EndTicks: 1000},
	}
	if len(segs) != len(want) {
		t.Fatalf("segments = %+v, want %+v", segs, want)
	}
	for i := range want {
		if segs[i] != want[i] {
			t.Errorf("segment[%d] = %+v, want %+v", i, segs[i], want[i])
		}
	}
	if prov.Name() != ProviderName {
		t.Fatalf("Name = %q", prov.Name())
	}

	// Last chapter without runtime ends at its own start.
	segs, err = prov.Generate(context.Background(), Request{Chapters: []Chapter{{StartTicks: 0, Name: "Intro"}}})
	if err != nil || len(segs) != 1 || segs[0].StartTicks != 0 || segs[0].EndTicks != 0 {
		t.Fatalf("last chapter no runtime = %+v, %v", segs, err)
	}
	// Runtime before a chapter start skips the invalid segment.
	early := int64(50)
	segs, err = prov.Generate(context.Background(), Request{RunTimeTicks: &early, Chapters: []Chapter{{StartTicks: 100, Name: "Intro"}}})
	if err != nil || len(segs) != 0 {
		t.Fatalf("end < start = %+v, %v", segs, err)
	}
	// Context cancellation propagates.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := prov.Generate(cctx, req); err == nil {
		t.Fatal("Generate canceled context succeeded")
	}
}

func TestParseLibraryOptionsProviderEnablementAndOrder(t *testing.T) {
	raw := []byte(`{"DisabledMediaSegmentProviders":["chapter segments provider"],"MediaSegmentProviderOrder":["Other","Chapter Segments Provider"]}`)
	o := ParseLibraryOptions(raw)
	if o.ProviderEnabled(ProviderName) {
		t.Fatal("provider should be disabled case-insensitively")
	}
	o = ParseLibraryOptions([]byte(`{"MediaSegmentProviderOrder":["Second"]}`))
	if !o.ProviderEnabled(ProviderName) {
		t.Fatal("provider should be enabled by default")
	}
	got := o.ExtractionOrder([]string{"First", ProviderName, "Second"})
	want := []string{"Second", "First", ProviderName}
	if len(got) != len(want) {
		t.Fatalf("ExtractionOrder = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ExtractionOrder = %v, want %v", got, want)
		}
	}
	if got := ParseLibraryOptions([]byte(`not json`)); !got.ProviderEnabled(ProviderName) {
		t.Fatal("malformed options should leave provider enabled")
	}
}
