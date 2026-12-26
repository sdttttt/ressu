package service

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/sdttttt/ressu/core/internal/task"
)

// maxConcurrent bounds how many feeds are fetched at once.
const maxConcurrent = 2

// autoRefreshInterval is how long a successful fetch suppresses automatic
// refreshes of the same feed.
const autoRefreshInterval = 5 * time.Minute

// iconTTL bounds how long a resolved feed icon is reused.
const iconTTL = 7 * 24 * time.Hour

// syncTaskKey is the queue key of a refresh covering more than one feed.
// Submissions sharing it merge into the running or pending one, so a
// refresh-all absorbs the stale refreshes that fire while it runs.
const syncTaskKey = "sync"

// syncTaskLabel names the whole-subscription refresh in the status bar.
const syncTaskLabel = "刷新订阅源"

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
	queue *task.Queue

	iconMu       sync.Mutex
	iconRequests map[int64]*iconRequest
}

// iconRequest tracks one in-flight icon resolution so repeated calls share
// it. The submitter closes done after the task left the queue, so joined
// waiters always read a final result: the outcome the run wrote, or the
// reason it never ran.
type iconRequest struct {
	done      chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	icon      store.Icon
	err       error
	ran       bool
}

// complete stores the outcome of a run that executed and releases the
// waiters.
func (r *iconRequest) complete(icon store.Icon, err error) {
	r.mu.Lock()
	r.icon, r.err, r.ran = icon, err, true
	r.mu.Unlock()
	r.closeOnce.Do(func() { close(r.done) })
}

// abandon releases the waiters of a task that left the queue without
// running, leaving the outcome of a completed run untouched.
func (r *iconRequest) abandon(err error) {
	r.mu.Lock()
	if !r.ran {
		r.err = err
	}
	r.mu.Unlock()
	r.closeOnce.Do(func() { close(r.done) })
}

// result waits for done and reads the stored outcome.
func (r *iconRequest) result() (store.Icon, error) {
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.icon, r.err
}

// NewFeeds serves the subscriptions of st.
func NewFeeds(st *store.Store) *Feeds {
	return NewFeedsWithHub(st, nil, nil)
}

// NewFeedsWithHub serves subscriptions, publishes changes through hub, and
// queues refreshes on queue. A nil queue runs refreshes inline; a nil hub
// only skips the broadcasts.
func NewFeedsWithHub(st *store.Store, hub *appevent.Hub, queue *task.Queue) *Feeds {
	return &Feeds{store: st, hub: hub, queue: queue, iconRequests: make(map[int64]*iconRequest)}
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

// autoTagFeed runs after posts of a feed changed: on a queued service it
// submits one whole-archive tag-backfill task whose merge semantics absorb
// the rest of the batch, so a refresh of many feeds stacks a single scan
// instead of one per feed; a nil queue tags the feed inline as before. The
// queued scan is additive and idempotent, so covering the untouched feeds
// too costs one redundant pass and keeps every entry point on one task. A
// failure is logged and skipped: the tags are additive data the next
// refresh or backfill catches up on, so a failed match never fails the
// merge itself.
func (f *Feeds) autoTagFeed(feedID int64) {
	if f.queue == nil {
		if _, err := tagFeed(f.store, f.store.Tags(), feedID); err != nil {
			slog.Warn("feed auto-tag failed",
				"operation", "feeds.autoTag", "feedId", feedID, "error", err)
		}
		return
	}
	f.queue.Submit(newTagBackfillTask(f.store, f.hub))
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
// with concurrent calls for the same subscription. On a queued service the
// resolution runs as a background task: icon prefetches line up behind the
// queued refreshes instead of racing them, while a cached icon keeps
// answering synchronously through Icon.
func (f *Feeds) fetchIcon(ctx context.Context, feed store.Feed) (store.Icon, error) {
	f.iconMu.Lock()
	if request, ok := f.iconRequests[feed.ID]; ok {
		f.iconMu.Unlock()
		return request.result()
	}

	request := &iconRequest{done: make(chan struct{})}
	f.iconRequests[feed.ID] = request
	if f.queue == nil {
		f.iconMu.Unlock()
		icon, err := f.resolveIcon(ctx, feed)
		f.forgetInlineIconRequest(feed.ID, request)
		request.complete(icon, err)
		return icon, err
	}

	taskDone := make(chan struct{})
	submitted := f.queue.Submit(task.Task{
		Key:   iconTaskKey(feed.ID),
		Label: "抓取图标：" + feed.Title,
		Run: func(taskCtx context.Context, _ func(int)) error {
			icon, err := f.resolveIcon(taskCtx, feed)
			request.complete(icon, err)
			return err
		},
		Done: taskDone,
	})
	if !submitted {
		// The queue only refuses a closed or saturated one; resolving
		// inline keeps the icon working without it.
		f.iconMu.Unlock()
		icon, err := f.resolveIcon(ctx, feed)
		f.forgetInlineIconRequest(feed.ID, request)
		request.complete(icon, err)
		return icon, err
	}
	f.iconMu.Unlock()

	if err := waitTask(ctx, taskDone); err != nil {
		f.forgetIconRequest(feed.ID, request)
		return store.Icon{}, err
	}
	f.forgetIconRequest(feed.ID, request)
	return request.result()
}

// forgetIconRequest releases the request slot once its wait has ended, so a
// later call resolves afresh instead of joining a task that has already left
// the queue. When the task never ran, the waiters learn why instead of
// reading a zero icon.
func (f *Feeds) forgetIconRequest(id int64, request *iconRequest) {
	f.iconMu.Lock()
	if f.iconRequests[id] == request {
		delete(f.iconRequests, id)
		request.abandon(errors.New("the icon fetch was dropped"))
	}
	f.iconMu.Unlock()
}

// forgetInlineIconRequest releases the request slot of an inline resolution
// once it has stored its outcome, so a later call resolves afresh instead of
// joining the finished one; unlike forgetIconRequest it never abandons,
// because the run always completed.
func (f *Feeds) forgetInlineIconRequest(id int64, request *iconRequest) {
	f.iconMu.Lock()
	if f.iconRequests[id] == request {
		delete(f.iconRequests, id)
	}
	f.iconMu.Unlock()
}

// resolveIcon downloads one feed icon and caches it, without touching the
// request bookkeeping: it is the core the inline path and the queued task
// share.
func (f *Feeds) resolveIcon(ctx context.Context, feed store.Feed) (store.Icon, error) {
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
		return store.Icon{}, err
	}

	resolved := store.Icon{
		Meta: store.IconMeta{
			SourceURL:   image.SourceURL,
			ContentType: image.ContentType,
			FetchedAt:   time.Now(),
		},
		Data: image.Data,
	}
	if err = f.store.PutIcon(feed.ID, resolved); err != nil {
		slog.Error("icon cache write failed",
			"operation", "feeds.icon", "feedId", feed.ID, "error", err)
	}
	logging.Debug("icon fetched",
		"operation", "feeds.icon",
		"feedId", feed.ID,
		"contentType", image.ContentType,
		"bytes", len(image.Data),
	)
	return resolved, nil
}

// iconTaskKey is the queue key of one feed's icon fetch. Submissions sharing
// it merge into the running or pending one.
func iconTaskKey(id int64) string {
	return fmt.Sprintf("icon:%d", id)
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

// Refresh fetches one feed and stores the posts it does not have yet. On a
// queued service the refresh runs as its own task, so it queues behind the
// refresh that is in progress instead of merging into it: the single-feed
// retry keeps its own key.
func (f *Feeds) Refresh(ctx context.Context, id int64) (store.Feed, error) {
	if f.queue == nil {
		if _, err := f.refreshOne(ctx, id); err != nil {
			return store.Feed{}, err
		}
		return f.store.Feed(id)
	}

	feed, err := f.store.Feed(id)
	if err != nil {
		slog.Warn("feed lookup failed",
			"operation", "feeds.refresh", "feedId", id, "error", err)
		return store.Feed{}, err
	}

	var (
		runErr error
		done   = make(chan struct{})
	)
	submitted := f.queue.Submit(task.Task{
		Key:   feedTaskKey(id),
		Label: "刷新 " + feed.Title,
		Total: 1,
		Run: func(taskCtx context.Context, progress func(done int)) error {
			defer close(done)
			if _, err := f.refreshOne(taskCtx, id); err != nil {
				runErr = err
				return err
			}
			progress(1)
			return nil
		},
	})
	if !submitted {
		logging.Debug("refresh skipped, the feed already has one queued",
			"operation", "feeds.refresh", "feedId", id)
		return store.Feed{}, ErrRefreshing
	}
	if err := waitTask(ctx, done); err != nil {
		return store.Feed{}, err
	}
	if runErr != nil {
		return store.Feed{}, runErr
	}
	return f.store.Feed(id)
}

// RefreshAll fetches every feed and reports each one through sync events.
// On a queued service the batch runs as one task whose submissions merge
// while it is pending or running.
func (f *Feeds) RefreshAll(ctx context.Context) (SyncSummary, error) {
	return f.enqueueSync(ctx, syncTaskKey, syncTaskLabel, f.store.Feeds())
}

// RefreshStale fetches feeds whose last successful fetch is missing or at
// least five minutes old. Failed attempts are retried by the next automatic
// refresh. Manual refreshes use RefreshAll or Refresh instead. A refresh
// already in the queue absorbs the batch, so nothing runs twice.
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
	return f.enqueueSync(ctx, syncTaskKey, syncTaskLabel, due)
}

// enqueueSync submits a whole-batch refresh to the queue and waits for it.
// A batch without feeds finishes without a task, a queue-less service runs
// the batch inline, and a submission that merges into a queued or running
// refresh reports ErrRefreshing. The caller context only bounds the wait:
// once submitted, the batch runs on the queue's own context.
func (f *Feeds) enqueueSync(ctx context.Context, key, label string, batch []store.Feed) (SyncSummary, error) {
	total := len(batch)
	if total == 0 {
		f.hub.SyncFinished(SyncState{Total: 0})
		return SyncSummary{}, nil
	}
	if f.queue == nil {
		return f.runRefreshBatch(ctx, batch, func(int) {}), nil
	}

	var (
		summary SyncSummary
		runErr  error
		done    = make(chan struct{})
	)
	submitted := f.queue.Submit(task.Task{
		Key:   key,
		Label: label,
		Total: total,
		Run: func(taskCtx context.Context, progress func(done int)) error {
			defer close(done)
			summary = f.runRefreshBatch(taskCtx, batch, progress)
			if err := taskCtx.Err(); err != nil {
				runErr = err
				return err
			}
			return nil
		},
	})
	if !submitted {
		logging.Debug("refresh skipped, a refresh is already queued",
			"operation", "feeds.refreshAll")
		return SyncSummary{}, ErrRefreshing
	}
	if err := waitTask(ctx, done); err != nil {
		return SyncSummary{}, err
	}
	return summary, runErr
}

// waitTask blocks until done closes or ctx ends. Leaving through the
// context leaves the queued task running: the queue owns its execution.
func waitTask(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// feedTaskKey is the queue key of a single-feed refresh. It stays distinct
// from the whole-batch key so a manual retry never merges into a running
// refresh-all.
func feedTaskKey(id int64) string {
	return fmt.Sprintf("sync:feed:%d", id)
}

// runRefreshBatch fetches the given feeds, two at a time, and reports each
// one through sync events and the task progress callback.
func (f *Feeds) runRefreshBatch(ctx context.Context, feeds []store.Feed, progress func(done int)) SyncSummary {
	total := len(feeds)
	slog.Info("refresh batch started",
		"operation", "feeds.refreshAll",
		"total", total,
	)

	if total == 0 {
		f.hub.SyncFinished(SyncState{Total: 0})
		return SyncSummary{}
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
			progress(done)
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
	return summary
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
