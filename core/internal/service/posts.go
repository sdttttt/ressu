package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/extract"
	"github.com/sdttttt/ressu/core/internal/logging"
	"github.com/sdttttt/ressu/core/internal/media"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// defaultLimit bounds a page of posts when the caller asks for none.
const defaultLimit = 100

// maxLimit bounds what a caller may ask for.
const maxLimit = 500

// AggregateFeedID asks for posts from every feed.
const AggregateFeedID = 0

// SortOrder determines whether Posts.List returns newest or oldest first.
type SortOrder string

// SortOrderDescending returns newer posts before older posts.
const SortOrderDescending SortOrder = "desc"

// SortOrderAscending returns older posts before newer posts.
const SortOrderAscending SortOrder = "asc"

// SortField determines which time Posts.List orders posts by: publication
// time or the time Ressu fetched the post.
type SortField string

// SortFieldPublished orders posts by publication time, the default.
const SortFieldPublished SortField = "published"

// SortFieldFetched orders posts by the time Ressu fetched the post.
const SortFieldFetched SortField = "fetched"

// normalize turns unknown and empty orders into the default order.
func (o SortOrder) normalize() SortOrder {
	if o == SortOrderAscending {
		return SortOrderAscending
	}
	return SortOrderDescending
}

// normalize turns unknown and empty fields into the default field.
func (f SortField) normalize() SortField {
	if f == SortFieldFetched {
		return SortFieldFetched
	}
	return SortFieldPublished
}

// maxExtractTitleRunes bounds the article title the extraction label
// carries, so the status bar keeps its single line.
const maxExtractTitleRunes = 24

// Posts is the post service the frontend calls.
type Posts struct {
	store *store.Store
	media *media.Cache
	hub   *appevent.Hub
	queue *task.Queue

	// extractMu guards the identity of the extraction in flight, so a new
	// one cancels it before joining the queue and the article it belongs
	// to is never extracted twice side by side.
	extractMu   sync.Mutex
	extractKey  string
	extractDone chan struct{}
}

// NewPosts serves the posts of st.
func NewPosts(st *store.Store) *Posts {
	return NewPostsWithMediaAndHub(st, nil, nil, nil)
}

// NewPostsWithHub serves posts and publishes changes through hub.
func NewPostsWithHub(st *store.Store, hub *appevent.Hub) *Posts {
	return NewPostsWithMediaAndHub(st, nil, hub, nil)
}

// NewPostsWithMedia serves posts whose remote images are rewritten to local
// protocol URLs before they cross the binding boundary.
func NewPostsWithMedia(st *store.Store, mediaCache *media.Cache) *Posts {
	return NewPostsWithMediaAndHub(st, mediaCache, nil, nil)
}

// NewPostsWithMediaAndHub serves posts, publishes changes through hub, and
// runs extractions on queue. A nil queue keeps the extractions inline; a
// nil hub only skips the broadcasts.
func NewPostsWithMediaAndHub(st *store.Store, mediaCache *media.Cache, hub *appevent.Hub, queue *task.Queue) *Posts {
	return &Posts{store: st, media: mediaCache, hub: hub, queue: queue}
}

// broadcastFeeds publishes the complete subscription state.
func (p *Posts) broadcastFeeds() {
	if p.hub != nil {
		p.hub.FeedsChanged(feedsSnapshot(p.store))
	}
}

// ArticleImage is a validated article image loaded from the local cache.
type ArticleImage struct {
	Data      []byte `json:"data"`
	ViewerURL string `json:"viewerUrl"`
}

// LoadImage validates and loads an article image in Go. Remote images are
// loaded only from the local cache.
func (p *Posts) LoadImage(ctx context.Context, source string) (ArticleImage, error) {
	if p.media == nil {
		return ArticleImage{}, errors.New("the image viewer is unavailable")
	}

	entry, err := p.media.Get(ctx, source)
	if err != nil {
		return ArticleImage{}, fmt.Errorf("could not load the image: %w", err)
	}
	data, err := p.media.Read(entry)
	if err != nil {
		return ArticleImage{}, fmt.Errorf("could not load the image: %w", err)
	}
	return ArticleImage{Data: data, ViewerURL: entry.ViewerURL()}, nil
}

// SearchScope values of PostQuery.SearchScope.
type SearchScope string

// Search scopes of PostQuery.SearchScope.
const (
	SearchScopeTitle    SearchScope = "title"
	SearchScopeFulltext SearchScope = "fulltext"
)

// PostQuery selects a page of posts. FeedID zero selects all feeds, and
// TagID zero selects posts regardless of their tags. Search matches titles
// only unless SearchScope asks for the full text. An unknown SortOrder
// selects the default newest-first order, and an unknown SortField selects
// publication time.
type PostQuery struct {
	FeedID      int64       `json:"feedId"`
	UnreadOnly  bool        `json:"unreadOnly"`
	StarredOnly bool        `json:"starredOnly"`
	TagID       int64       `json:"tagId"` // 0 lists the posts of every tag
	Search      string      `json:"search"`
	SearchScope SearchScope `json:"searchScope"`
	Offset      int         `json:"offset"`
	Limit       int         `json:"limit"`
	SortOrder   SortOrder   `json:"sortOrder"`
	SortBy      SortField   `json:"sortBy"`
}

// PostPage is a page of posts, with how many match the query and how many of
// the feed are unread.
type PostPage struct {
	Posts  []store.PostSummary `json:"posts"`
	Total  int                 `json:"total"`
	Unread int                 `json:"unread"`
}

// List returns the posts of a feed that match the query, newest first unless
// the query asks for oldest first.
func (p *Posts) List(query PostQuery) (PostPage, error) {
	var posts []store.PostSkim
	var err error
	switch {
	case query.TagID != 0 && query.FeedID == AggregateFeedID:
		posts, err = p.store.AllPostSkimsByTag(query.TagID)
	case query.TagID != 0:
		posts, err = p.store.PostSkimsByTag(query.FeedID, query.TagID)
	case query.FeedID == AggregateFeedID:
		posts, err = p.store.AllPostSkims()
	default:
		posts, err = p.store.PostSkims(query.FeedID)
	}
	if err != nil {
		slog.Warn("post list failed", "operation", "posts.list", "error", err)
		return PostPage{}, err
	}

	needle := strings.ToLower(strings.TrimSpace(query.Search))
	var bodyGuids map[string]struct{}
	if needle != "" && query.SearchScope == SearchScopeFulltext {
		bodyGuids, err = p.searchBodies(query.FeedID, needle)
		if err != nil {
			slog.Warn("post body search failed", "operation", "posts.list.searchBodies", "error", err)
			return PostPage{}, err
		}
	}
	matches := make([]store.PostSummary, 0, len(posts))
	unread := 0
	for _, post := range posts {
		if !post.Read {
			unread++
		}
		if query.UnreadOnly && post.Read {
			continue
		}
		if query.StarredOnly && !post.Starred {
			continue
		}
		if needle != "" {
			if bodyGuids != nil {
				if _, ok := bodyGuids[bodyKey(post.FeedID, post.GUID)]; !ok {
					continue
				}
			} else if !postMatches(post, needle) {
				continue
			}
		}
		matches = append(matches, post.ToSummary())
	}
	sortPosts(matches, query)

	total := len(matches)
	offset := max(query.Offset, 0)
	limit := query.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)

	if offset >= total {
		return PostPage{Posts: []store.PostSummary{}, Total: total, Unread: unread}, nil
	}
	end := min(offset+limit, total)
	return PostPage{Posts: matches[offset:end], Total: total, Unread: unread}, nil
}

// Get returns one post with its body. When the preferences ask for it, an
// unread post is marked read before it is returned; a failed update does not
// block reading.
func (p *Posts) Get(feedID int64, guid string) (store.Post, error) {
	post, err := p.store.Post(feedID, guid)
	if err != nil {
		slog.Warn("post lookup failed",
			"operation", "posts.get", "feedId", feedID, "error", err)
		return store.Post{}, err
	}
	if !post.Read && p.store.Prefs().MarkReadOnOpen {
		updated, err := p.store.UpdatePost(feedID, guid, func(post *store.Post) { post.Read = true })
		if err != nil {
			slog.Warn("post read state update failed",
				"operation", "posts.get", "feedId", feedID, "error", err)
		} else {
			post = updated
			if p.hub != nil {
				p.hub.PostUpdated(post.ToSummary())
			}
			p.broadcastFeeds()
		}
	}
	if p.media != nil && p.remoteResourcesGoProxy(post.FeedID) {
		post.Content = p.media.RewriteHTML(post.Content, post.URL)
	}
	return post, nil
}

// ExtractFullText fetches the article page of one post, extracts its readable
// body, and broadcasts the cleaned HTML so reading surfaces can show it in
// place of the feed-provided content. Nothing is stored: reopening the
// article falls back to the stored content. On a queued service the request
// runs as an interactive task that overtakes the background queue, one
// extraction at a time: a request for another article cancels the one in
// flight, and a repeated request for the same article waits for the run it
// joins. The caller context only bounds the wait; the extraction itself
// runs on the queue's context, and the queue releases the wait through the
// task's Done signal whatever becomes of the task.
func (p *Posts) ExtractFullText(ctx context.Context, feedID int64, guid string) error {
	post, err := p.store.Post(feedID, guid)
	if err != nil {
		slog.Warn("full-text post lookup failed",
			"operation", "posts.extractFullText", "feedId", feedID, "error", err)
		return err
	}
	if post.URL == "" {
		return errors.New("the article has no original page")
	}

	if p.queue == nil {
		return p.extractArticle(ctx, post)
	}

	key := extractTaskKey(feedID, guid)
	p.extractMu.Lock()
	if p.extractDone != nil && p.extractKey == key {
		// The same article is already queued or running: the run in
		// flight covers this request.
		done := p.extractDone
		p.extractMu.Unlock()
		return waitTask(ctx, done)
	}
	if p.extractDone != nil {
		// Full-text extraction is exclusive: the user moved on, so the
		// run they left behind stops before this one queues up.
		p.queue.Cancel(p.extractKey)
	}

	var (
		runErr error
		done   = make(chan struct{})
	)
	submitted := p.queue.SubmitInteractive(task.Task{
		Key:   key,
		Label: extractLabel(post.Title),
		Run: func(taskCtx context.Context, _ func(int)) error {
			runErr = p.extractArticle(taskCtx, post)
			return runErr
		},
		Done: done,
	})
	if !submitted {
		p.extractMu.Unlock()
		return errors.New("the extraction queue refused the request")
	}
	p.extractKey, p.extractDone = key, done
	p.extractMu.Unlock()

	if err := waitTask(ctx, done); err != nil {
		p.forgetExtraction(key, done)
		return err
	}
	p.forgetExtraction(key, done)
	return runErr
}

// forgetExtraction releases the extraction slot once its wait has ended, so
// a later request for the same article runs a fresh extraction instead of
// waiting on a task that has already left the queue.
func (p *Posts) forgetExtraction(key string, done chan struct{}) {
	p.extractMu.Lock()
	if p.extractKey == key && p.extractDone == done {
		p.extractKey, p.extractDone = "", nil
	}
	p.extractMu.Unlock()
}

// CancelExtractExcept stops the extraction in flight unless it belongs to
// the article the reader just selected. The app calls it when the selection
// moves, so an extraction the user walked away from stops instead of
// spending the network on a result nobody is reading.
func (p *Posts) CancelExtractExcept(feedID int64, guid string) {
	if p.queue == nil {
		return
	}
	p.extractMu.Lock()
	key := p.extractKey
	p.extractMu.Unlock()
	if key == "" || key == extractTaskKey(feedID, guid) {
		return
	}
	p.queue.Cancel(key)
}

// extractArticle is the core of a full-text extraction, shared by the
// inline path and the queued task: it fetches the page, extracts and cleans
// the readable body, rewrites proxied images, and broadcasts the result.
func (p *Posts) extractArticle(ctx context.Context, post store.Post) error {
	content, err := extract.Article(ctx, post.URL, p.store.Prefs().StripTrackers)
	if err != nil {
		slog.Warn("full-text extraction failed",
			"operation", "posts.extractFullText",
			"feedId", post.FeedID,
			"pageHost", feedHost(post.URL),
			"error", redactedFeedError(post.URL, err))
		return err
	}
	if p.media != nil && p.remoteResourcesGoProxy(post.FeedID) {
		content = p.media.RewriteHTML(content, post.URL)
	}
	logging.Debug("full-text extracted",
		"operation", "posts.extractFullText",
		"feedId", post.FeedID,
		"bytes", len(content),
	)
	if p.hub != nil {
		p.hub.PostFullText(post.FeedID, post.GUID, content)
	}
	return nil
}

// extractTaskKey is the queue key of one article's extraction. The per-
// article key keeps a repeated request merging into the run it joins while
// the exclusive-cancel logic clears the way for every other article.
func extractTaskKey(feedID int64, guid string) string {
	return fmt.Sprintf("extract:%d:%s", feedID, guid)
}

// extractLabel builds the status-bar label of an extraction, trimming the
// article title so the label keeps its single line.
func extractLabel(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "无标题"
	}
	if runes := []rune(title); len(runes) > maxExtractTitleRunes {
		title = string(runes[:maxExtractTitleRunes]) + "…"
	}
	return "提取全文：" + title
}

// remoteResourcesGoProxy reports whether article bodies of the feed should be
// rewritten through the local media cache: the feed's own mode wins, an empty
// one falls back to the global preference.
func (p *Posts) remoteResourcesGoProxy(feedID int64) bool {
	mode := ""
	if feed, err := p.store.Feed(feedID); err == nil {
		mode = feed.RemoteResources
	}
	if mode == "" {
		mode = p.store.Prefs().RemoteResources
	}
	return mode == store.ResourceAccessGoProxy
}

// MarkRead marks a post read or unread.
func (p *Posts) MarkRead(feedID int64, guid string, read bool) error {
	if _, err := p.store.UpdatePost(feedID, guid, func(post *store.Post) { post.Read = read }); err != nil {
		slog.Warn("post read state update failed",
			"operation", "posts.markRead", "feedId", feedID, "error", err)
		return err
	}
	if p.hub != nil {
		if post, err := p.store.Post(feedID, guid); err == nil {
			p.hub.PostUpdated(post.ToSummary())
		}
	}
	p.broadcastFeeds()
	return nil
}

// ToggleRead flips one post's read state and returns its new summary.
func (p *Posts) ToggleRead(feedID int64, guid string) (store.PostSummary, error) {
	post, err := p.store.UpdatePost(feedID, guid, func(post *store.Post) { post.Read = !post.Read })
	if err != nil {
		slog.Warn("post read state update failed",
			"operation", "posts.toggleRead", "feedId", feedID, "error", err)
		return store.PostSummary{}, err
	}
	if p.hub != nil {
		p.hub.PostUpdated(post.ToSummary())
	}
	p.broadcastFeeds()
	return post.ToSummary(), nil
}

// MarkAllRead marks every post of a feed read, and returns how many changed.
// The aggregate id marks every stored post.
func (p *Posts) MarkAllRead(feedID int64) (int, error) {
	if feedID == AggregateFeedID {
		changed := 0
		for _, feed := range p.store.Feeds() {
			feedChanged, err := p.store.MarkAllRead(feed.ID)
			if err != nil {
				slog.Error("all posts read update failed",
					"operation", "posts.markAllRead", "feedId", feed.ID, "error", err)
				return changed, err
			}
			changed += feedChanged
		}
		if changed > 0 {
			p.broadcastFeeds()
		}
		return changed, nil
	}

	changed, err := p.store.MarkAllRead(feedID)
	if err != nil {
		slog.Warn("all posts read update failed",
			"operation", "posts.markAllRead", "feedId", feedID, "error", err)
		return 0, err
	}
	if changed > 0 {
		p.broadcastFeeds()
	}
	return changed, nil
}

// ToggleStar stars or unstars a post, and returns it.
func (p *Posts) ToggleStar(feedID int64, guid string) (store.PostSummary, error) {
	post, err := p.store.UpdatePost(feedID, guid, func(post *store.Post) { post.Starred = !post.Starred })
	if err != nil {
		slog.Warn("post star update failed",
			"operation", "posts.toggleStar", "feedId", feedID, "error", err)
		return store.PostSummary{}, err
	}
	summary := post.ToSummary()
	if p.hub != nil {
		p.hub.PostUpdated(summary)
	}
	return summary, nil
}

// StitchSnapshot joins visible-page captures into one complete PNG.
func (p *Posts) StitchSnapshot(ctx context.Context, tiles []SnapshotTile) ([]byte, error) {
	started := time.Now()
	data, err := stitchSnapshot(tiles, geometryOf(tiles))
	if err != nil {
		slog.Warn("snapshot stitch failed", "operation", "posts.stitchSnapshot", "error", err)
		return data, err
	}
	args := []any{
		"operation", "posts.stitchSnapshot",
		"tiles", len(tiles),
		"bytes", len(data),
		"elapsedMs", time.Since(started).Milliseconds(),
	}
	if config, configErr := png.DecodeConfig(bytes.NewReader(data)); configErr == nil {
		args = append(args, "width", config.Width, "height", config.Height)
	}
	logging.Debug("snapshot stitched", args...)
	return data, nil
}

// sortPosts orders the list by the query's field and direction. Both are
// explicit: the store returns newest-published first, which only matches the
// published descending default.
func sortPosts(posts []store.PostSummary, query PostQuery) {
	var byTime func(first, second store.PostSummary) int
	if query.SortBy.normalize() == SortFieldFetched {
		byTime = func(first, second store.PostSummary) int {
			return first.FetchedAt.Compare(second.FetchedAt)
		}
	} else {
		byTime = func(first, second store.PostSummary) int {
			return first.PublishedAt.Compare(second.PublishedAt)
		}
	}
	if query.SortOrder.normalize() == SortOrderDescending {
		slices.SortStableFunc(posts, func(first, second store.PostSummary) int {
			return -byTime(first, second)
		})
		return
	}
	slices.SortStableFunc(posts, byTime)
}

func postMatches(post store.PostSkim, needle string) bool {
	return strings.Contains(strings.ToLower(post.Title), needle)
}

// searchBodies returns the posts whose title or body contains needle, keyed
// so GUIDs stay unique across feeds. The aggregate id scans every feed.
func (p *Posts) searchBodies(feedID int64, needle string) (map[string]struct{}, error) {
	feedIDs := []int64{feedID}
	if feedID == AggregateFeedID {
		feedIDs = feedIDs[:0]
		for _, feed := range p.store.Feeds() {
			feedIDs = append(feedIDs, feed.ID)
		}
	}
	guids := make(map[string]struct{})
	for _, id := range feedIDs {
		found, err := p.store.SearchPostGUIDs(id, needle)
		if err != nil {
			return nil, err
		}
		for _, guid := range found {
			guids[bodyKey(id, guid)] = struct{}{}
		}
	}
	return guids, nil
}

// bodyKey joins a feed id and a GUID, which is unique only within its feed.
func bodyKey(feedID int64, guid string) string {
	return strconv.FormatInt(feedID, 10) + "/" + guid
}
