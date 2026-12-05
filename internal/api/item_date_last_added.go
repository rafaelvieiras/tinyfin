package api

import (
	"context"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// dateLastMediaAdded answers "when did the media inside this folder last
// change", the field the reference publishes as DateLastMediaAdded. Measured on
// the reference:
//
//   - a Series reports the newest addition inside it (the newest episode's
//     DateCreated), while its own DateCreated stays the day the series item was
//     created — the two are different values and the home row is ordered by
//     this one;
//   - a Series with no episode at all reports the zero time, not an absent
//     member: the scan writes a Series row for a folder that holds no media,
//     and the reference still answers the member (items.latest.R6);
//   - every other folder reports the zero time — measured on a Season, a
//     library's root folder, a plain Folder and a BoxSet;
//   - a Playlist is the one folder whose value is not the zero time: the
//     reference reports the instant entries were last added to it, so adding
//     moves the value forward while removing an entry, reordering and renaming
//     leave it alone, and a playlist nothing was ever added to publishes no
//     member at all instead of the zero time (measured, playlists.item.R5);
//   - a Movie, an Episode and the named items (Genre, Studio, Person) are not
//     folders and do not report the member at all.
//
// A listing publishes the value only when Fields asks for it (items.latest.R6);
// a route that is not a listing publishes it whether Fields names it or not
// (items.get.R11), which is what the callers of setDateLastMediaAdded and
// setFolderDateLastMediaAdded below are.
func (s *Server) dateLastMediaAdded(ctx context.Context, item storage.Item) *wireTime {
	switch {
	case item.Type == storage.ItemTypeSeries:
		seriesID := item.ID
		page, err := s.store.QueryItems(ctx, storage.ItemFilter{
			SeriesID: &seriesID,
			// Episodes only: a Season row is written the day its folder
			// appears, and the member is the newest *media*, so a series
			// whose season folder arrived later than its last episode still
			// reports the episode's date (items.latest.R6, measured).
			ItemTypes: []storage.ItemType{storage.ItemTypeEpisode},
			SortBy:    []storage.SortField{{By: storage.SortByDateCreated, Descending: true}},
			Limit:     1,
		})
		if err != nil || len(page.Items) == 0 {
			// No episode inside: the reference answers the zero time rather
			// than omitting the member (measured on a series folder that holds
			// no media) — items.latest.R6.
			return folderDateLastMediaAdded()
		}
		latest := wireTime{page.Items[0].DateCreated}
		return &latest
	case item.Type == storage.ItemTypePlaylist:
		at, ok, err := s.store.PlaylistLastAdded(ctx, item.ID)
		if err != nil || !ok {
			// Nothing was ever added: the reference omits the member rather
			// than answering the zero time (playlists.item.R5).
			return nil
		}
		v := wireTime{at}
		return &v
	case isFolderType(item.Type):
		return folderDateLastMediaAdded()
	}
	return nil
}

// folderDateLastMediaAdded is the value a folder that does not track its own
// additions reports: the zero time, published rather than omitted.
func folderDateLastMediaAdded() *wireTime {
	zero := wireTime{}
	return &zero
}

// setDateLastMediaAdded publishes the member for an item, unconditionally: the
// routes that are not listings answer it without being asked (items.get.R11).
func (s *Server) setDateLastMediaAdded(ctx context.Context, dto *baseItemDto, item storage.Item) {
	if v := s.dateLastMediaAdded(ctx, item); v != nil {
		dto.DateLastMediaAdded = v
	}
}

// setFolderDateLastMediaAdded publishes the zero time on a folder-shaped
// answer that has no stored row behind it: the user's root folder, and a
// library root read through GET /Items/{itemId} or GET /Users/{userId}/Views
// (items.get.R11).
func setFolderDateLastMediaAdded(dto *baseItemDto) {
	dto.DateLastMediaAdded = folderDateLastMediaAdded()
}

// applyDateLastMediaAdded sets the member when the caller asked for it through
// Fields, which is how a listing publishes it (items.latest.R6).
func (s *Server) applyDateLastMediaAdded(ctx context.Context, dto *baseItemDto, item storage.Item, fields map[string]bool) {
	if !fields["datelastmediaadded"] {
		return
	}
	s.setDateLastMediaAdded(ctx, dto, item)
}
