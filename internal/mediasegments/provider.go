package mediasegments

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// Chapter is one stored chapter mark passed to a provider.
type Chapter struct {
	StartTicks int64
	Name       string
}

// Request is what a segment provider extracts from. Existing segments are
// deliberately not part of the request: generation is a pure function of
// chapters and runtime (docs/22).
type Request struct {
	RunTimeTicks *int64
	Chapters     []Chapter
}

// Segment is one generated marker before persistence assigns it an id.
type Segment struct {
	Type       storage.SegmentType
	StartTicks int64
	EndTicks   int64
}

// Provider extracts segments for one item.
type Provider interface {
	Name() string
	Generate(ctx context.Context, req Request) ([]Segment, error)
}

// ChapterProvider matches chapter titles against configured expressions and
// emits segments bounded by the next chapter's start (docs/22).
type ChapterProvider struct {
	patterns []compiledPattern
}

// NewChapterProvider compiles patterns; an invalid expression is rejected.
func NewChapterProvider(p Patterns) (*ChapterProvider, error) {
	compiled, err := compilePatterns(p)
	if err != nil {
		return nil, err
	}
	return &ChapterProvider{patterns: compiled}, nil
}

// Name is the provider name used in LibraryOptions and stored rows.
func (p *ChapterProvider) Name() string { return ProviderName }

// Generate implements the chapter extraction rules (docs/22): empty titles
// and unmatched titles are skipped, the first matching pattern in fixed order
// wins, and a segment ends at the next chapter start, otherwise the runtime,
// otherwise its own start.
func (p *ChapterProvider) Generate(ctx context.Context, req Request) ([]Segment, error) {
	var out []Segment
	for i, ch := range req.Chapters {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ch.Name == "" {
			continue
		}
		var typ storage.SegmentType
		matched := false
		for _, pat := range p.patterns {
			if pat.re.MatchString(ch.Name) {
				typ, matched = pat.typ, true
				break
			}
		}
		if !matched {
			continue
		}
		start := ch.StartTicks
		end := start
		if i+1 < len(req.Chapters) {
			end = req.Chapters[i+1].StartTicks
		} else if req.RunTimeTicks != nil {
			end = *req.RunTimeTicks
		}
		if end < start {
			continue
		}
		out = append(out, Segment{Type: typ, StartTicks: start, EndTicks: end})
	}
	return out, nil
}

// MatchTitle reports the segment type for a title using DefaultPatterns; an
// empty string means no pattern matched. It is a small convenience for tests
// and callers that only need the classification.
func MatchTitle(p Patterns, title string) (storage.SegmentType, bool) {
	if title == "" {
		return storage.SegmentTypeUnknown, false
	}
	compiled, err := compilePatterns(p)
	if err != nil {
		return storage.SegmentTypeUnknown, false
	}
	for _, pat := range compiled {
		if pat.re.MatchString(title) {
			return pat.typ, true
		}
	}
	return storage.SegmentTypeUnknown, false
}
