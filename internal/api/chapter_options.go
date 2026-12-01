package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/chapterimg"
)

// chapterOptions is the part of the server configuration document that drives
// chapter pictures (docs/contract/specs/chapters.md#options, issue #81):
// ChapterImageResolution, DummyChapterDuration and ImageExtractionTimeoutMs.
// The extractor and the scanner read it through a provider, so a save on the
// page reaches the next scan or task without a restart; a member the page never
// touched keeps the value the reference ships with, which leaves the stills of
// a deployment that never opened the page exactly what they were.
//
// ParallelImageEncodingLimit is deliberately not read here: measured on the
// reference, it does not bound chapter still extraction (with it set to 1 its
// own scan still ran three extractions at once), so both servers extract one
// still at a time per item and this server runs one item at a time (DIV-47).
func (s *Server) chapterOptions(ctx context.Context) chapterimg.Options {
	cfg := s.loadServerConfiguration(ctx)
	return chapterimg.Options{
		Resolution:           cfg.ChapterImageResolution,
		DummyChapterDuration: cfg.DummyChapterDuration,
		TimeoutMs:            cfg.ImageExtractionTimeoutMs,
	}
}
