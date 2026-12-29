package storage

import (
	"context"
	"time"
)

// AnalyticsStore covers the admin analytics aggregates (docs/24). Every
// method reads the catalog and playstate tables with bounded result sets;
// none loads the whole catalog into Go memory and none returns media paths.
type AnalyticsStore interface {
	// AnalyticsLibraries summarizes every library: media leaf counts, catalog
	// counts, bytes and how many distinct media items at least one user has
	// marked played.
	AnalyticsLibraries(ctx context.Context) ([]AnalyticsLibrarySummary, error)

	// AnalyticsTotals counts the items in scope. MediaTypes empty means every
	// item type in the catalog (so Series can be counted); leaf-only metrics
	// (Items, TotalBytes, RuntimeTicks, WatchedItems) stay restricted to the
	// media leaf types.
	AnalyticsTotals(ctx context.Context, filter AnalyticsItemFilter) (AnalyticsTotals, error)

	// AnalyticsExtremes returns the largest/smallest file, longest/shortest
	// runtime and newest/oldest addition in scope. Missing categories are nil.
	AnalyticsExtremes(ctx context.Context, filter AnalyticsItemFilter) (AnalyticsExtremes, error)

	// AnalyticsDistribution groups the media items in scope by one dimension
	// (resolution, video_codec, audio_codec, container, genre, decade,
	// rating, studio, actor, director or writer), ordered by item count and
	// capped at limit.
	AnalyticsDistribution(ctx context.Context, filter AnalyticsItemFilter, dimension string, limit int) ([]AnalyticsDistribution, error)

	// AnalyticsAdditions counts media items added per month (YYYY-MM) from
	// from onward, ascending.
	AnalyticsAdditions(ctx context.Context, filter AnalyticsItemFilter, from time.Time) ([]AnalyticsDateCount, error)

	// AnalyticsStale pages media items never played by any user or last
	// played before Before, never-played and oldest-played first.
	AnalyticsStale(ctx context.Context, filter AnalyticsStaleFilter) (AnalyticsStalePage, error)

	// AnalyticsActivity returns playback-start activity in [from,to): total
	// plays, distinct active users, and buckets grouped by UTC hour or day.
	AnalyticsActivity(ctx context.Context, from, to time.Time, bucket string, libraryID *LibraryID) (AnalyticsActivity, error)
}

// AnalyticsLibrarySummary is one library's catalog summary.
type AnalyticsLibrarySummary struct {
	LibraryID      LibraryID
	Name           string
	CollectionType CollectionType
	Items          int
	Movies         int
	Series         int
	Episodes       int
	Audio          int
	TotalBytes     int64
	WatchedItems   int
}

// AnalyticsItemFilter narrows the catalog aggregates. MediaTypes empty means
// the method's default scope (documented per method).
type AnalyticsItemFilter struct {
	LibraryID  *LibraryID
	MediaTypes []ItemType
}

// AnalyticsTotals is the summary block of analytics/content.
type AnalyticsTotals struct {
	Items        int
	Movies       int
	Series       int
	Episodes     int
	Audio        int
	TotalBytes   int64
	RuntimeTicks int64
	WatchedItems int
}

// AnalyticsExtremeItem is one item named by an extreme query. It never
// carries media paths.
type AnalyticsExtremeItem struct {
	ID             ItemID
	Name           string
	Type           ItemType
	LibraryID      LibraryID
	LibraryName    string
	Size           int64
	RuntimeTicks   int64
	ProductionYear *int
	DateCreated    time.Time
}

// AnalyticsExtremes is the set of catalog extremes used by the content and
// storage views.
type AnalyticsExtremes struct {
	Largest  *AnalyticsExtremeItem
	Smallest *AnalyticsExtremeItem
	Longest  *AnalyticsExtremeItem
	Shortest *AnalyticsExtremeItem
	Newest   *AnalyticsExtremeItem
	Oldest   *AnalyticsExtremeItem
}

// AnalyticsDistribution is one bucket of a content distribution.
type AnalyticsDistribution struct {
	Value string
	Items int
	Bytes int64
}

// AnalyticsDateCount is one monthly additions bucket.
type AnalyticsDateCount struct {
	Period string
	Count  int
}

// AnalyticsStaleFilter selects stale media and its page.
type AnalyticsStaleFilter struct {
	LibraryID  *LibraryID
	MediaTypes []ItemType
	Before     time.Time
	Limit      int
	Offset     int
}

// AnalyticsStaleItem is one stale media item. LastPlayed is nil when never
// played by any user.
type AnalyticsStaleItem struct {
	ID          ItemID
	Name        string
	Type        ItemType
	LibraryID   LibraryID
	LibraryName string
	Size        int64
	LastPlayed  *time.Time
	NeverPlayed bool
}

// AnalyticsStalePage is a bounded stale-media page.
type AnalyticsStalePage struct {
	Total int
	Items []AnalyticsStaleItem
}

// AnalyticsActivityBucket is one hourly or daily playback-activity bucket.
type AnalyticsActivityBucket struct {
	Period      string
	Plays       int
	ActiveUsers int
}

// AnalyticsActivity is playback activity in a time window.
type AnalyticsActivity struct {
	Plays       int
	ActiveUsers int
	Buckets     []AnalyticsActivityBucket
}
