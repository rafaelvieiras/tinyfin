package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/mediasegments"
	"github.com/rafaelvieiras/tinyfin/internal/pluginregistry"
	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// chapterSegmentPatterns reads the bundled provider's current expressions
// from the plugin configuration store; absent configuration means defaults.
func (s *Server) chapterSegmentPatterns(ctx context.Context) (mediasegments.Patterns, error) {
	if s == nil || s.pluginManager == nil {
		return mediasegments.DefaultPatterns(), nil
	}
	raw, ok, err := s.pluginManager.PluginConfig(ctx, mediasegments.PluginID)
	if err != nil {
		return mediasegments.Patterns{}, err
	}
	if !ok || len(raw) == 0 {
		return mediasegments.DefaultPatterns(), nil
	}
	return mediasegments.ParsePatterns(raw)
}

// registerChapterSegmentsPlugin exposes the bundled chapter-segment provider
// in the shared registry (docs/22).
func (s *Server) registerChapterSegmentsPlugin() {
	if s.plugins == nil {
		return
	}
	s.plugins.Register(pluginregistry.Entry{
		ID:           mediasegments.PluginID,
		Kind:         "mediasegment",
		Name:         mediasegments.PluginID,
		DisplayName:  mediasegments.ProviderName,
		Description:  "Create media segments based on chapters.",
		Developer:    "Tinyfin",
		Category:     "General",
		Repository:   "Bundled",
		CanUninstall: false,
		Configurable: true,
		Status: func() pluginregistry.Status {
			return pluginregistry.Status{State: "ready", Mode: "in-process", Source: "built-in"}
		},
	})
}

// segmentMediaType reports whether an item type carries a media source that
// can hold media segments (video or audio).
func segmentMediaType(t storage.ItemType) bool {
	switch t {
	case storage.ItemTypeMovie, storage.ItemTypeEpisode, storage.ItemTypeVideo,
		storage.ItemTypeMusicVideo, storage.ItemTypeTrailer, storage.ItemTypeAudio:
		return true
	}
	return false
}

// sourceHasSegments answers MediaSourceInfo.HasSegments: any stored row for
// an eligible local source (docs/22). The provider-disabled filter is not
// applied here, matching the reference.
func (s *Server) sourceHasSegments(ctx context.Context, item storage.Item) bool {
	if s == nil || s.store == nil || item.Path == "" || item.RemoteURL != "" || !segmentMediaType(item.Type) {
		return false
	}
	ok, err := s.store.ItemHasMediaSegments(ctx, item.ID)
	return err == nil && ok
}

// mediaSegmentProviderOptions is the AvailableOptions catalog for segment
// providers (docs/22).
func mediaSegmentProviderOptions() []libraryFetcherInfo {
	return []libraryFetcherInfo{{Name: mediasegments.ProviderName, DefaultEnabled: true}}
}
