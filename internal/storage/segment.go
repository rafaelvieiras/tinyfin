package storage

import (
	"context"
	"strings"
)

// SegmentType is the media-segment kind. The numeric values and names are the
// wire enum shared with clients (chapters.segments.R2, docs/22).
type SegmentType int

const (
	SegmentTypeUnknown    SegmentType = 0
	SegmentTypeCommercial SegmentType = 1
	SegmentTypePreview    SegmentType = 2
	SegmentTypeRecap      SegmentType = 3
	SegmentTypeOutro      SegmentType = 4
	SegmentTypeIntro      SegmentType = 5
)

var segmentTypeNames = [...]string{
	SegmentTypeUnknown:    "Unknown",
	SegmentTypeCommercial: "Commercial",
	SegmentTypePreview:    "Preview",
	SegmentTypeRecap:      "Recap",
	SegmentTypeOutro:      "Outro",
	SegmentTypeIntro:      "Intro",
}

// String returns the wire enum name, or "Unknown" for an out-of-range value.
func (t SegmentType) String() string {
	if int(t) >= 0 && int(t) < len(segmentTypeNames) {
		return segmentTypeNames[t]
	}
	return "Unknown"
}

// Valid reports whether t is one of the six wire values 0..5.
func (t SegmentType) Valid() bool { return t >= SegmentTypeUnknown && t <= SegmentTypeIntro }

// ParseSegmentTypeName parses a wire enum name in any case.
func ParseSegmentTypeName(name string) (SegmentType, bool) {
	for i, n := range segmentTypeNames {
		if strings.EqualFold(name, n) {
			return SegmentType(i), true
		}
	}
	return 0, false
}

// MediaSegment is one persisted media segment row (docs/22). Provider is the
// display name of the provider that produced it, used to apply per-library
// provider enablement at read time; it is not part of the wire DTO.
type MediaSegment struct {
	ID         string
	ItemID     ItemID
	Type       SegmentType
	StartTicks int64
	EndTicks   int64
	Provider   string
}

// SegmentStore covers persisted media segments (docs/22).
type SegmentStore interface {
	// ListMediaSegments returns every segment of item ordered by start ticks,
	// then id.
	ListMediaSegments(ctx context.Context, itemID ItemID) ([]MediaSegment, error)
	// ListMediaSegmentsForProvider returns one provider's rows for item in the
	// same order.
	ListMediaSegmentsForProvider(ctx context.Context, itemID ItemID, provider string) ([]MediaSegment, error)
	// ReplaceMediaSegments atomically replaces all rows of item belonging to
	// provider with segments. An empty segments slice removes them.
	ReplaceMediaSegments(ctx context.Context, itemID ItemID, provider string, segments []MediaSegment) error
	// ItemHasMediaSegments reports whether any stored segment exists for item.
	ItemHasMediaSegments(ctx context.Context, itemID ItemID) (bool, error)
}
