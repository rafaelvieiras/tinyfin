package chapterimg

import (
	"fmt"
	"strconv"
	"strings"
)

// Options are the server members that drive chapter pictures
// (docs/contract/specs/chapters.md#options, issue #81): the size of the still
// (ChapterImageResolution), the synthetic chapters a file without chapters
// gets (DummyChapterDuration) and the per-picture timeout
// (ImageExtractionTimeoutMs). They reach the extractor through a provider, so
// a save on the page applies to the next extraction without a restart.
type Options struct {
	// Resolution is ChapterImageResolution: "MatchSource" keeps the video's
	// own size (with non-square pixels squared, as the reference does), and
	// the enumerated names are the fixed 16:9 sizes the reference writes.
	Resolution string
	// DummyChapterDuration is the spacing in seconds of the synthetic
	// chapters a file without chapters is cut into; 0 (the default) makes
	// none.
	DummyChapterDuration int
	// TimeoutMs is the per-picture extraction timeout in milliseconds; 0
	// (the default) waits as long as ffmpeg takes.
	TimeoutMs int
}

// DefaultOptions are the values the reference ships with.
func DefaultOptions() Options {
	return Options{Resolution: "MatchSource"}
}

// matchSource is the resolution name that keeps the video's own size.
const matchSource = "MatchSource"

// resolutions are the fixed sizes the reference writes for the enumerated
// values of ChapterImageResolution, measured from its own stills (a 16:9
// ladder: the source's aspect is not kept, a small source is enlarged). Its
// own size, squaring non-square pixels, is what "MatchSource" leaves ffmpeg to
// do, so it is not a member here.
var resolutions = map[string][2]int{
	"P144":  {256, 144},
	"P240":  {426, 240},
	"P360":  {640, 360},
	"P480":  {854, 480},
	"P720":  {1280, 720},
	"P1080": {1920, 1080},
}

// Normalized fills in the shipped values for the members that are missing and
// canonicalises the resolution name; an unknown name is MatchSource, the value
// the page can always be read as.
func (o Options) Normalized() Options {
	name, ok := matchResolution(o.Resolution)
	if !ok {
		name = matchSource
	}
	o.Resolution = name
	if o.DummyChapterDuration < 0 {
		o.DummyChapterDuration = 0
	}
	if o.TimeoutMs < 0 {
		o.TimeoutMs = 0
	}
	return o
}

// matchResolution resolves a resolution name ignoring case, returning its
// canonical spelling.
func matchResolution(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, matchSource) {
		return matchSource, true
	}
	for _, want := range resolutionNames {
		if strings.EqualFold(name, want) {
			return want, true
		}
	}
	return "", false
}

// resolutionNames are the accepted names, in the order the enum declares them.
var resolutionNames = []string{"P144", "P240", "P360", "P480", "P720", "P1080", matchSource}

// Size is the size the still is written at: ok is false for MatchSource, where
// the still keeps the video's own size (with non-square pixels squared by
// ffmpeg's own filter, so this server never has to know the sample aspect
// ratio).
func (o Options) Size() (w, h int, ok bool) {
	size, found := resolutions[o.Normalized().Resolution]
	if !found {
		return 0, 0, false
	}
	return size[0], size[1], true
}

// DummyChapters is the synthetic chapter list of a video with no chapters of
// its own: one chapter every d seconds from the start, named "Chapter N" like
// an untitled real one, and one at the very start even when the video is
// shorter than d (both measured: a 20 s file asks for 6 with 3, 5 with 4 and
// one only with 20 or 25). An empty list when the member is 0 or the runtime is
// unknown.
func DummyChapters(runtimeTicks int64, durationSeconds int) []int64 {
	if durationSeconds <= 0 || runtimeTicks <= 0 {
		return nil
	}
	step := int64(durationSeconds) * ticksPerSecond
	n := int(runtimeTicks / step)
	if n < 1 {
		n = 1
	}
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(i) * step
	}
	return out
}

// DummyChapterName is the name of the n-th synthetic chapter (1-based), the
// same "Chapter N" an untitled real chapter carries.
func DummyChapterName(n int) string { return "Chapter " + strconv.Itoa(n) }

// scaleFilter is the filter chain the reference's own extraction carries: the
// coded size with non-square pixels squared (both sides rounded to an even
// number), then the frame picked out of the following ones.
func scaleFilter() string {
	return "scale=round(iw*sar/2)*2:round(ih/2)*2," + fmt.Sprintf("thumbnail=n=%d", sampleFrames)
}
