package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/trickplay"
)

// trickplayOptions is the stored TrickplayOptions member of the server
// configuration document (the Trickplay page, GET|POST /System/Configuration)
// as the extractor takes it (docs/contract/specs/trickplay.md, issue #80). The
// generator calls this for every item, so a change on the page reaches the
// next extraction without a restart; a member the page never touched keeps the
// value the reference ships with, which leaves the sheets of a deployment that
// never opened the page exactly what they were.
func (s *Server) trickplayOptions(ctx context.Context) trickplay.Options {
	cfg := s.loadServerConfiguration(ctx).TrickplayOptions
	return trickplay.Options{
		Widths:         cfg.WidthResolutions,
		IntervalMS:     cfg.Interval,
		TileWidth:      cfg.TileWidth,
		TileHeight:     cfg.TileHeight,
		Qscale:         cfg.Qscale,
		JpegQuality:    cfg.JpegQuality,
		Threads:        cfg.ProcessThreads,
		ScanBehavior:   cfg.ScanBehavior,
		Priority:       cfg.ProcessPriority,
		KeyFrameOnly:   cfg.EnableKeyFrameOnlyExtraction,
		HwAcceleration: cfg.EnableHwAcceleration,
		HwEncoding:     cfg.EnableHwEncoding,
	}
}
