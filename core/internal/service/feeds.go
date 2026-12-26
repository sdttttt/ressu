package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/icon"
	"github.com/sdttttt/ressu/core/internal/logging"
	"github.com/sdttttt/ressu/core/internal/rss"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

// maxConcurrent bounds how many feeds are fetched at once.
const maxConcurrent = 2

// autoRefreshInterval is how long a successful fetch suppresses automatic
// refreshes of the same feed.
const autoRefreshInterval = 5 * time.Minute

// iconTTL bounds how long a resolved feed icon is reused.
const iconTTL = 7 * 24 * time.Hour

// ErrRefreshing reports a refresh that is already running.
var ErrRefreshing = errors.New("a refresh is already running")

// SyncSummary is what a refresh of every feed did.
type SyncSummary struct {
	Updated int `json:"updated"`
	Failed  int `json:"failed"`
	New     int `json:"new"`
}

// FeedPreview is the subscribable metadata of a fetched feed.
type FeedPreview struct {
	Title       string `json:"title"`
	SiteURL     string `json:"siteUrl"`
	Description string `json:"description"`
	IconURL     string `json:"iconUrl"`
	Language    string `json:"language"`
}

// Feeds is the subscription service the frontend calls.
type Feeds struct {
	store *store.Store
	hub   *appevent.Hub

	mu           sync.Mutex
	refreshing   bool
	iconMu       sync.Mutex
	iconRequests map[int64]*iconRequest
}

// iconRequest tracks one in-flight icon resolution so repeated calls share it.
type iconRequest struct {
	done chan struct{}
	icon store.Icon
	err  error
}

// NewFeeds serves the subscriptions of st.
func NewFeeds(st *store.Store) *Feeds {
	return NewFeedsWithHub(st, nil)
}

// NewFeedsWithHub serves subscriptions and publishes changes through hub.
func NewFeedsWithHub(st *store.Store, hub *appevent.Hub) *Feeds {
	return &Feeds{store: st, hub: hub, iconRequests: make(map[int64]*iconRequest)}
}

// List returns every subscription, with its unread count.
func (f *Feeds) List() FeedsSnapshot {
	return feedsSnapshot(f.store)
}

// Feed returns one subscription.
func (f *Feeds) Feed(id int64) (store.Feed, error) {
	return f.store.Feed(id)
}

// broadcastFeeds publishes the complete subscription state.
func (f *Feeds) broadcastFeeds() {
	if f.hub != nil {
		f.hub.FeedsChanged(feedsSnapshot(f.store))
	}
}

// autoTagFeed matches the stored posts of a feed against the tag keywords
// and appends the hits to their tags. A failure is logged and skipped: the
// tags are additive data the next refresh or backfill catches up on, so a
// failed match never fails the merge itself.
func (f *Feeds) autoTagFeed(feedID int64) {
	if _, err := tagFeed(f.store, f.store.Tags(), feedID); err != nil {
		slog.Warn("feed auto-tag failed",
			"operation", "feeds.autoTag", "feedId", feedID, "error", err)
	}
}

// feedsSnapshot combines the subscriptions and their total unread count with
// the per-tag unread counts the native surfaces badge with.
func feedsSnapshot(st *store.Store) FeedsSnapshot {
	return FeedsSnapshot{
		Feeds:      st.Feeds(),
		Unread:     st.Unread(),
		TagUnreads: tagUnreads(st),
	}
}

// tagUnreads flattens the store's per-tag unread counts into the snapshot's
// list form, in creation order, skipping the tags nothing unread carries.
func tagUnreads(st *store.Store) []appstatus.TagUnread {
	counts := st.TagUnreadCounts()
	if len(counts) == 0 {
		return nil
	}
	out := make([]appstatus.TagUnread, 0, len(counts))
	for _, tag := range st.Tags() {
		if unread, ok := counts[tag.ID]; ok {
			out = append(out, appstatus.TagUnread{TagID: tag.ID, Unread: unread})
		}
	}
	return out
}

// Icon returns the local icon of a feed, fetching it when the cache is absent,
// stale, or based on a changed feed icon address.
func (f *Feeds) Icon(ctx context.Context, id int64) (store.Icon, error) {
	if err := ctx.Err(); err != nil {
		return store.Icon{}, err
	}

	feed, err := f.store.Feed(id)
	if err != nil {
		slog.Warn("icon feed lookup failed",
			"operation", "feeds.icon", "feedId", id, "error", err)
		return store.Icon{}, err
	}
	cached, err := f.store.Icon(id)
	if err == nil && iconFresh(cached, feed.IconURL) {
		return cached, nil
	}

	return f.fetchIcon(ctx, feed)
}

// fetchIcon resolves one feed's icon once, sharing a single network request
// with concurrent calls for the same subscription.
func (f *Feeds) fetchIcon(ctx context.Context, feed store.Feed) (store.Icon, error) {
	f.iconMu.Lock()
	if request, ok := f.iconRequests[feed.ID]; ok {
		f.iconMu.Unlock()
		<-request.done
		return request.icon, request.err
	}

	request := &iconRequest{done: make(chan struct{})}
	f.iconRequests[feed.ID] = request
	f.iconMu.Unlock()

	image, err := icon.Fetch(ctx, icon.Source{
		FeedURL: feed.URL,
		SiteURL: feed.SiteURL,
		IconURL: feed.IconURL,
	})
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("icon fetch failed",
				"operation", "feeds.icon", "feedId", feed.ID, "error", err)
		}
	} else {
		request.icon = store.Icon{
			Meta: store.IconMeta{
				SourceURL:   image.SourceURL,
				ContentType: image.ContentType,
				FetchedAt:   time.Now(),
			},
			Data: image.Data,
		}
		if err = f.store.PutIcon(feed.ID, request.icon); err != nil {
			slog.Error("icon cache write failed",
				"operation", "feeds.icon", "feedId", feed.ID, "error", err)
		}
		logging.Debug("icon fetched",
			"operation", "feeds.icon",
			"feedId", feed.ID,
			"contentType", image.ContentType,
			"bytes", len(image.Data),
		)
	}
	request.err = err

	f.iconMu.Lock()
	delete(f.iconRequests, feed.ID)
	f.iconMu.Unlock()
	close(request.done)

	return request.icon, request.err
}

// iconFresh reports whether a cached icon is complete, fresh, and still tied
// to the feed's explicit icon address.
func iconFresh(icon store.Icon, feedIconURL string) bool {
	return len(icon.Data) > 0 && icon.Meta.FetchedAt.Add(iconTTL).After(time.Now()) &&
		(feedIconURL == "" || icon.Meta.SourceURL == feedIconURL)
}

// Test fetches and parses a feed without subscribing to it. A stored feed
// whose ID equals excludeID does not count as a duplicate, which lets the
// edit surface re-test the address it already owns.
func (f *Feeds) Test(ctx context.Context, feedURL string, excludeID int64) (FeedPreview, error) {
	feedURL = strings.TrimSpace(feedURL)
	if err := rss.ValidateURL(feedURL); err != nil {
		return FeedPreview{}, err
	}
	if f.duplicateFeed(feedURL, excludeID) {
		return FeedPreview{}, store.ErrDuplicate
	}

	result, err := rss.Fetch(ctx, feedURL, "", "", f.store.Prefs().StripTrackers)
	if err != nil {
		slog.Warn("feed test failed",
			"operation", "feeds.test",
			"feedHost", feedHost(feedURL),
			"error", redactedFeedError(feedURL, err),
		)
		return FeedPreview{}, err
	}

	return FeedPreview{
		Title:       titleOf(result.Feed, feedURL),
		SiteURL:     result.Feed.Meta.SiteURL,
		Description: result.Feed.Meta.Description,
		IconURL:     result.Feed.Meta.IconURL,
		Language:    result.Feed.Meta.Language,
	}, nil
}

// duplicateFeed reports whether a feed is already stored by address, ignoring
// the subscription excludeID when it is not zero.
func (f *Feeds) duplicateFeed(feedURL string, excludeID int64) bool {
	for _, exist := range f.store.Feeds() {
		if exist.ID != excludeID && exist.URL == feedURL {
			return true
		}
	}
	return false
}

// Add subscribes to a feed: it fetches the address once, stores the channel
// and its posts. A non-empty title replaces the feed's channel title. An empty
// remoteResources stores the current global remote-resource mode. A
// non-positive keepCount stores 0, following the global posts-kept limit.
func (f *Feeds) Add(ctx context.Context, title, feedURL, remoteResources string, keepCount int) (store.Feed, error) {
	feedURL = strings.TrimSpace(feedURL)
	if err := rss.ValidateURL(feedURL); err != nil {
		return store.Feed{}, err
	}
	if f.duplicateFeed(feedURL, 0) {
		return store.Feed{}, store.ErrDuplicate
	}
	if remoteResources == "" {
		remoteResources = f.store.Prefs().RemoteResources
	}

	result, err := rss.Fetch(ctx, feedURL, "", "", f.store.Prefs().StripTrackers)
	if err != nil {
		slog.Warn("feed add failed",
			"operation", "feeds.add", "feedHost", feedHost(feedURL),
			"error", redactedFeedError(feedURL, err))
		return store.Feed{}, err
	}

	now := time.Now()
	title = strings.TrimSpace(title)
	feed, err := f.store.AddFeed(store.Feed{
		URL:             feedURL,
		Title:           firstNonEmpty(title, titleOf(result.Feed, feedURL)),
		CustomTitle:     title != "",
		RemoteResources: remoteResources,
		KeepCount:       normalizeKeepCount(keepCount),
		SiteURL:         result.Feed.Meta.SiteURL,
		Description:     result.Feed.Meta.Description,
		IconURL:         result.Feed.Meta.IconURL,
		Language:        result.Feed.Meta.Language,
		ETag:            result.ETag,
		LastModified:    result.LastModified,
		LastFetchedAt:   &now,
	})
	if err != nil {
		slog.Error("feed add save failed",
			"operation", "feeds.add", "error", err)
		return store.Feed{}, err
	}

	added, err := f.store.MergePosts(feed.ID, toPosts(result.Feed.Items))
	if err != nil {
		slog.Error("stored feed posts failed",
			"operation", "feeds.add", "feedId", feed.ID, "error", err)
		return store.Feed{}, err
	}
	f.autoTagFeed(feed.ID)

	f.broadcastFeeds()
	f.hub.PostsChanged(appevent.PostsChanged{FeedID: feed.ID, New: added})
	return f.store.Feed(feed.ID)
}

// Update changes the address or title of a subscription. A changed address is
// fetched once and its posts are merged in; a cleared title falls back to the
// channel title on the next refresh. An empty remoteResources keeps the stored
// mode. keepCount replaces the per-feed posts-kept limit: non-positive stores
// 0, following the global preference again.
func (f *Feeds) Update(ctx context.Context, id int64, title, feedURL, remoteResources string, keepCount int) (store.Feed, error) {
	feedURL = strings.TrimSpace(feedURL)
	if err := rss.ValidateURL(feedURL); err != nil {
		return store.Feed{}, err
	}
	feed, err := f.store.Feed(id)
	if err != nil {
		return store.Feed{}, err
	}
	if f.duplicateFeed(feedURL, id) {
		return store.Feed{}, store.ErrDuplicate
	}

	title = strings.TrimSpace(title)
	urlChanged := feedURL != feed.URL
	var added int
	if urlChanged {
		result, err := rss.Fetch(ctx, feedURL, "", "", f.store.Prefs().StripTrackers)
		if err != nil {
			slog.Warn("feed update failed",
				"operation", "feeds.update", "feedId", id, "feedHost", feedHost(feedURL),
				"error", redactedFeedError(feedURL, err))
			return store.Feed{}, err
		}
		now := time.Now()
		feed.URL = feedURL
		feed.SiteURL = result.Feed.Meta.SiteURL
		feed.Description = result.Feed.Meta.Description
		feed.IconURL = result.Feed.Meta.IconURL
		feed.Language = result.Feed.Meta.Language
		feed.ETag = result.ETag
		feed.LastModified = result.LastModified
		feed.LastFetchedAt = &now
		feed.LastError = ""
		if title == "" {
			feed.Title = titleOf(result.Feed, feedURL)
		}
		if added, err = f.store.MergePosts(feed.ID, toPosts(result.Feed.Items)); err != nil {
			slog.Error("stored feed posts failed",
				"operation", "feeds.update", "feedId", feed.ID, "error", err)
			return store.Feed{}, err
		}
		f.autoTagFeed(feed.ID)
	}
	feed.CustomTitle = title != ""
	if feed.CustomTitle {
		feed.Title = title
	}
	if remoteResources != "" {
		feed.RemoteResources = remoteResources
	}
	feed.KeepCount = normalizeKeepCount(keepCount)
	if err := f.store.UpdateFeed(feed); err != nil {
		slog.Error("feed update save failed",
			"operation", "feeds.update", "feedId", id, "error", err)
		return store.Feed{}, err
	}

	f.broadcastFeeds()
	if urlChanged {
		f.hub.PostsChanged(appevent.PostsChanged{FeedID: feed.ID, New: added})
	}
	return f.store.Feed(feed.ID)
}

// Remove unsubscribes from a feed and deletes its posts.
func (f *Feeds) Remove(id int64) error {
	if err := f.store.RemoveFeed(id); err != nil {
		slog.Warn("feed remove failed",
			"operation", "feeds.remove", "feedId", id, "error", err)
		return err
	}
	f.broadcastFeeds()
	f.hub.PostsChanged(appevent.PostsChanged{FeedID: id})
	return nil
}

// Move places the subscription id at index to in the subscription list.
func (f *Feeds) Move(id int64, to int) error {
	if err := f.store.MoveFeed(id, to); err != nil {
		slog.Warn("feed move failed",
			"operation", "feeds.move", "feedId", id, "error", err)
		return err
	}
	f.broadcastFeeds()
	return nil
}

// Refresh fetches one feed and stores the posts it does not have yet.
func (f *Feeds) Refresh(ctx context.Context, id int64) (store.Feed, error) {
	if _, err := f.refreshOne(ctx, id); err != nil {
		return store.Feed{}, err
	}
	return f.store.Feed(id)
}

// RefreshAll fetches every feed, two at a time, and reports each one through
// sync events.
func (f *Feeds) RefreshAll(ctx context.Context) (SyncSummary, error) {
	return f.refreshFeeds(ctx, f.store.Feeds())
}

// RefreshStale fetches feeds whose last successful fetch is missing or at
// least five minutes old. Failed attempts are retried by the next automatic
// refresh. Manual refreshes use RefreshAll or Refresh instead.
func (f *Feeds) RefreshStale(ctx context.Context) (SyncSummary, error) {
	now := time.Now()
	feeds := f.store.Feeds()
	due := make([]store.Feed, 0, len(feeds))
	for _, feed := range feeds {
		if feed.LastFetchedAt == nil || now.Sub(*feed.LastFetchedAt) >= autoRefreshInterval {
			due = append(due, feed)
		}
	}
	if len(due) == 0 {
		logging.Debug("automatic refresh skipped, no feed is due",
			"operation", "feeds.refreshStale",
			"feeds", len(feeds),
		)
		return SyncSummary{}, nil
	}
	return f.refreshFeeds(ctx, due)
}

// refreshFeeds fetches the given feeds, two at a time, and reports each one
// through sync events.
func (f *Feeds) refreshFeeds(ctx context.Context, feeds []store.Feed) (SyncSummary, error) {
	f.mu.Lock()
	if f.refreshing {
		f.mu.Unlock()
		logging.Debug("refresh skipped, a refresh is already running",
			"operation", "feeds.refreshAll")
		return SyncSummary{}, ErrRefreshing
	}
	f.refreshing = true
	f.mu.Unlock()
	total := len(feeds)
	slog.Info("refresh batch started",
		"operation", "feeds.refreshAll",
		"total", total,
	)
	defer func() {
		f.mu.Lock()
		f.refreshing = false
		f.mu.Unlock()
	}()

	if total == 0 {
		f.hub.SyncFinished(SyncState{Total: 0})
		return SyncSummary{}, nil
	}
	f.hub.SyncStarted(SyncState{Active: true, Total: total})

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		summary SyncSummary
		done    int
	)
	sem := make(chan struct{}, maxConcurrent)

	for _, feed := range feeds {
		wg.Add(1)
		go func(feed store.Feed) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			added, err := f.refreshOne(ctx, feed.ID)

			mu.Lock()
			done++
			state := SyncState{Active: true, Done: done, Total: total, FeedID: feed.ID, Feed: feed.Title}
			if err != nil {
				summary.Failed++
				state.Error = err.Error()
			} else {
				summary.Updated++
				summary.New += added
			}
			f.hub.SyncProgress(state)
			mu.Unlock()
		}(feed)
	}

	wg.Wait()
	f.hub.SyncFinished(SyncState{Total: total, Done: total})
	slog.Info("refresh batch finished",
		"operation", "feeds.refreshAll",
		"updated", summary.Updated,
		"failed", summary.Failed,
		"new", summary.New,
	)
	return summary, nil
}

// refreshOne fetches a feed and returns how many posts were new. A feed that
// did not change keeps its posts; a feed that failed keeps its error, which the
// page shows.
func (f *Feeds) refreshOne(ctx context.Context, id int64) (int, error) {
	feed, err := f.store.Feed(id)
	if err != nil {
		slog.Warn("feed lookup failed",
			"operation", "feeds.refresh", "feedId", id, "error", err)
		return 0, err
	}

	started := time.Now()
	result, err := rss.Fetch(ctx, feed.URL, feed.ETag, feed.LastModified, f.store.Prefs().StripTrackers)
	if errors.Is(err, rss.ErrNotModified) {
		feed.LastFetchedAt = &started
		feed.LastError = ""
		logging.Debug("feed not modified",
			"operation", "feeds.refresh",
			"feedId", feed.ID,
			"elapsedMs", time.Since(started).Milliseconds(),
		)
		return 0, f.store.UpdateFeed(feed)
	}
	if err != nil {
		feed.LastError = err.Error()
		if updateErr := f.store.UpdateFeed(feed); updateErr != nil {
			slog.Error("feed failure state update failed",
				"operation", "feeds.refresh", "feedId", feed.ID, "error", updateErr)
			return 0, updateErr
		}
		f.broadcastFeeds()
		slog.Warn("feed refresh failed",
			"operation", "feeds.refresh",
			"feedId", feed.ID,
			"feedHost", feedHost(feed.URL),
			"elapsedMs", time.Since(started).Milliseconds(),
			"error", redactedFeedError(feed.URL, err),
		)
		return 0, err
	}

	added, err := f.store.MergePosts(id, toPosts(result.Feed.Items))
	if err != nil {
		slog.Error("feed merge failed",
			"operation", "feeds.refresh", "feedId", feed.ID, "error", err)
		return 0, err
	}
	f.autoTagFeed(id)

	// MergePosts refreshed the unread count, so read the feed again.
	feed, err = f.store.Feed(id)
	if err != nil {
		return 0, err
	}

	if !feed.CustomTitle {
		feed.Title = titleOf(result.Feed, feed.URL)
	}
	feed.SiteURL = firstNonEmpty(result.Feed.Meta.SiteURL, feed.SiteURL)
	feed.Description = firstNonEmpty(result.Feed.Meta.Description, feed.Description)
	feed.IconURL = firstNonEmpty(result.Feed.Meta.IconURL, feed.IconURL)
	feed.Language = firstNonEmpty(result.Feed.Meta.Language, feed.Language)
	if result.ETag != "" {
		feed.ETag = result.ETag
	}
	if result.LastModified != "" {
		feed.LastModified = result.LastModified
	}
	feed.LastFetchedAt = &started
	feed.LastError = ""
	if err := f.store.UpdateFeed(feed); err != nil {
		slog.Error("feed update failed",
			"operation", "feeds.refresh", "feedId", feed.ID, "error", err)
		return 0, err
	}

	logging.Debug("feed refreshed",
		"operation", "feeds.refresh",
		"feedId", feed.ID,
		"items", len(result.Feed.Items),
		"added", added,
		"elapsedMs", time.Since(started).Milliseconds(),
	)

	f.broadcastFeeds()
	f.hub.PostsChanged(appevent.PostsChanged{FeedID: id, New: added})
	return added, nil
}

// ImportOPML reads an OPML document and subscribes to every feed it lists.
// Duplicates and unreachable feeds are counted but do not stop the import.
func (f *Feeds) ImportOPML(ctx context.Context, reader io.Reader) (ImportSummary, error) {
	urls, err := rss.ReadOPML(reader)
	if err != nil {
		slog.Warn("OPML parse failed", "operation", "feeds.importOPML", "error", err)
		return ImportSummary{}, err
	}

	return f.importOPMLURLs(ctx, urls)
}

// BuildOPML encodes every subscription as an OPML document.
func (f *Feeds) BuildOPML() ([]byte, error) {
	data, err := rss.ExportOPML(opmlFeeds(f.store.Feeds()))
	if err != nil {
		slog.Error("OPML encode failed", "operation", "feeds.exportOPML", "error", err)
		return nil, err
	}
	return data, nil
}

// importOPMLURLs subscribes to every URL in the list, counting results.
func (f *Feeds) importOPMLURLs(ctx context.Context, urls []string) (ImportSummary, error) {
	var summary ImportSummary
	for _, feedURL := range urls {
		if _, err := f.Add(ctx, "", feedURL, "", 0); err != nil {
			if err == store.ErrDuplicate {
				summary.Skipped++
			} else {
				summary.Failed++
				summary.Errors = append(summary.Errors, feedURL+": "+err.Error())
			}
			continue
		}
		summary.Imported++
	}
	return summary, nil
}

func toPosts(items []rss.Item) []store.Post {
	posts := make([]store.Post, 0, len(items))
	for _, item := range items {
		posts = append(posts, store.Post{
			GUID:        item.GUID,
			Title:       item.Title,
			URL:         item.URL,
			Author:      item.Author,
			Summary:     item.Summary,
			Content:     item.Content,
			Image:       item.Image,
			WordCount:   item.WordCount,
			PublishedAt: item.PublishedAt,
			Enclosures:  toEnclosures(item.Enclosures),
		})
	}
	return posts
}

// toEnclosures copies parsed attachments into stored values.
func toEnclosures(items []rss.Enclosure) []store.Enclosure {
	if len(items) == 0 {
		return nil
	}
	enclosures := make([]store.Enclosure, 0, len(items))
	for _, item := range items {
		enclosures = append(enclosures, store.Enclosure(item))
	}
	return enclosures
}

func titleOf(feed *rss.Feed, feedURL string) string {
	if feed.Meta.Title != "" {
		return feed.Meta.Title
	}
	return feedURL
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// normalizeKeepCount maps a per-feed posts-kept limit to its stored value:
// non-positive follows the global preference, positive values are clamped to
// the same range the global preference allows.
func normalizeKeepCount(keepCount int) int {
	if keepCount <= 0 {
		return 0
	}
	return min(max(keepCount, store.MinPostsPerFeed), store.MaxPostsPerFeed)
}

// feedHost returns only the host of an address, keeping post and query data
// out of logs.
func feedHost(feedURL string) string {
	parsed, err := url.Parse(feedURL)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// redactedFeedError replaces the complete feed address with its host while
// keeping the diagnostic part of the error message.
func redactedFeedError(feedURL string, err error) string {
	detail := err.Error()
	if host := feedHost(feedURL); host != "" {
		return strings.ReplaceAll(detail, feedURL, host)
	}
	return detail
}
