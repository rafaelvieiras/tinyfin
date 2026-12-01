package trickplay

import "sort"

// Options are the members of the server configuration's TrickplayOptions
// (the Trickplay page, docs/contract/specs/trickplay.md) that decide what is
// extracted and how, measured against the reference (issue #80):
//
//	WidthResolutions              one sprite set per width, ascending
//	Interval                      spacing of the thumbnails, milliseconds
//	TileWidth, TileHeight         the grid of one sheet
//	Qscale                        quality of the extracted thumbnails
//	JpegQuality                   quality of the composed sheet
//	ProcessThreads                threads of each ffmpeg step
//	ScanBehavior                  NonBlocking | Blocking
//	ProcessPriority               priority of the extraction process
//	EnableKeyFrameOnlyExtraction  only key frames are sampled
//	EnableHwAcceleration          decode with hardware, when the host has it
//	EnableHwEncoding              encode with hardware, when the host has it
//
// A zero value means "as shipped": every member the operator never touched
// keeps the reference's default, so a deployment that never opened the page
// extracts exactly what it always did.
type Options struct {
	Widths         []int
	IntervalMS     int
	TileWidth      int
	TileHeight     int
	Qscale         int
	JpegQuality    int
	Threads        int
	ScanBehavior   string
	Priority       string
	KeyFrameOnly   bool
	HwAcceleration bool
	HwEncoding     bool
}

// Scan behaviour and process priority, as the page spells them.
const (
	ScanNonBlocking = "NonBlocking"
	ScanBlocking    = "Blocking"

	PriorityIdle        = "Idle"
	PriorityBelowNormal = "BelowNormal"
	PriorityNormal      = "Normal"
	PriorityAboveNormal = "AboveNormal"
	PriorityHigh        = "High"
	PriorityRealTime    = "RealTime"
)

// DefaultJpegQuality is the shipped quality of a composed sheet.
const DefaultJpegQuality = 90

// DefaultOptions is the document the reference ships with.
func DefaultOptions() Options {
	return Options{
		Widths:       []int{DefaultWidth},
		IntervalMS:   DefaultIntervalMS,
		TileWidth:    DefaultTileWidth,
		TileHeight:   DefaultTileHeight,
		Qscale:       defaultQscale,
		JpegQuality:  DefaultJpegQuality,
		Threads:      1,
		ScanBehavior: ScanNonBlocking,
		Priority:     PriorityBelowNormal,
	}
}

// Normalized fills every member the operator left zero with its default and
// puts the width list in the order the reference extracts: ascending, without
// repeats, without values that are not a width.
func (o Options) Normalized() Options {
	d := DefaultOptions()
	if o.IntervalMS <= 0 {
		o.IntervalMS = d.IntervalMS
	}
	if o.TileWidth <= 0 {
		o.TileWidth = d.TileWidth
	}
	if o.TileHeight <= 0 {
		o.TileHeight = d.TileHeight
	}
	if o.Qscale <= 0 || o.Qscale > 31 {
		o.Qscale = d.Qscale
	}
	if o.JpegQuality <= 0 || o.JpegQuality > 100 {
		o.JpegQuality = d.JpegQuality
	}
	if o.Threads <= 0 {
		o.Threads = d.Threads
	}
	if o.ScanBehavior == "" {
		o.ScanBehavior = d.ScanBehavior
	}
	if o.Priority == "" {
		o.Priority = d.Priority
	}
	widths := make([]int, 0, len(o.Widths))
	seen := map[int]bool{}
	for _, w := range o.Widths {
		if w <= 0 || seen[w] {
			continue
		}
		seen[w] = true
		widths = append(widths, w)
	}
	if len(widths) == 0 {
		widths = d.Widths
	}
	sort.Ints(widths)
	o.Widths = widths
	return o
}

// Blocking reports ScanBehavior Blocking: the library scan does not finish
// before the sheets of the scanned items are written. The reference's default
// is NonBlocking, where the scan returns while extraction continues.
func (o Options) Blocking() bool { return o.ScanBehavior == ScanBlocking }

// niceValue is the Unix nice value a process priority maps to, the way the
// reference's runtime maps its priority classes.
func (o Options) niceValue() int {
	switch o.Priority {
	case PriorityIdle:
		return 19
	case PriorityBelowNormal:
		return 10
	case PriorityAboveNormal:
		return -5
	case PriorityHigh:
		return -10
	case PriorityRealTime:
		return -20
	}
	return 0
}

// jpegQscaleFromQuality turns a JPEG quality (0-100, higher is better) into
// the qscale mjpeg takes (2-31, lower is better). The reference composes the
// sheet with its own encoder and only the resulting file differs; this server
// composes it with ffmpeg, so the quality is translated rather than copied.
func jpegQscaleFromQuality(quality int) int {
	if quality <= 0 {
		quality = DefaultJpegQuality
	}
	if quality > 100 {
		quality = 100
	}
	q := 31 - (quality*29+50)/100
	if q < 2 {
		q = 2
	}
	if q > 31 {
		q = 31
	}
	return q
}
