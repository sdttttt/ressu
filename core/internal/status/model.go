// Package status holds reader state that is shown outside the web page.
package status

import (
	"slices"
	"sync"
	"time"

	"github.com/sdttttt/ressu/core/internal/store"
)

// SyncState reports how a refresh is going.
type SyncState struct {
	Active bool   `json:"active"`
	Done   int    `json:"done"`
	Total  int    `json:"total"`
	FeedID int64  `json:"feedId"`
	Feed   string `json:"feed"`
	Error  string `json:"error,omitempty"`
}

// Task is the background task the status bar shows while it runs. Done
// follows the last reported progress and Total is the progress ceiling,
// zero meaning indeterminate.
type Task struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
}

// FeedsSnapshot is the subscription list with the total unread count.
type FeedsSnapshot struct {
	Feeds  []store.Feed `json:"feeds"`
	Unread int          `json:"unread"`
	// TagUnreads carries the unread count of every tag that has one, so
	// native surfaces can badge tag rows without querying the store.
	TagUnreads []TagUnread `json:"tagUnreads,omitempty"`
}

// TagUnread is the unread count of one tag.
type TagUnread struct {
	TagID  int64 `json:"tagId"`
	Unread int   `json:"unread"`
}

// PostSelection identifies the article selected by any reader surface.
type PostSelection struct {
	FeedID int64  `json:"feedId"`
	GUID   string `json:"guid"`
}

// Snapshot is the state needed to draw the native status bar.
type Snapshot struct {
	Sync             SyncState
	Feeds            []store.Feed
	FeedCount        int
	Unread           int
	Tags             []store.Tag
	TagUnreads       map[int64]int
	CurrentFeedID    int64
	CurrentFeed      *store.Feed
	CurrentTagID     int64
	CurrentTag       *store.Tag
	SidebarCollapsed bool
	SidebarTab       string
	SidebarPercent   float32
	ListPercent      float32
	Theme            string
	FontSize         string
	UIFontFamily     string
	ReduceMotion     bool
	PostSort         string
	Version          string
	RelativeStart    time.Time
	PostsVersion     uint64
	PostVersion      uint64
	Post             store.PostSummary
	CurrentPost      PostSelection
	SelectedPost     store.PostSummary
	// Task is the background task currently running; nil means no task is
	// active and the bar keeps its steady layout.
	Task *Task
}

// Model stores the service state mirrored by the native status bar.
type Model struct {
	mu               sync.RWMutex
	sync             SyncState
	feeds            []store.Feed
	unread           int
	tagUnreads       map[int64]int
	tags             []store.Tag
	currentFeed      int64
	currentTag       int64
	currentPost      PostSelection
	sidebarCollapsed bool
	sidebarTab       string
	sidebarPercent   float32
	listPercent      float32
	postsVersion     uint64
	postVersion      uint64
	post             store.PostSummary
	selectedPost     store.PostSummary
	task             *Task
	theme            string
	font             string
	uiFontFamily     string
	reduceMotion     bool
	postSort         string
	version          string
	changed          func()
	now              func() time.Time
}

// New creates a status model showing the application version.
func New(version string) *Model {
	return &Model{
		theme:      store.ThemeSystem,
		font:       store.FontSizeMedium,
		postSort:   store.PostSortPublished,
		sidebarTab: store.SidebarTabFeeds,
		version:    version,
		now:        time.Now,
	}
}

// SetChanged installs the callback used to invalidate the native view.
func (m *Model) SetChanged(changed func()) {
	m.mu.Lock()
	m.changed = changed
	m.mu.Unlock()
}

// SetSync mirrors a refresh progress update.
func (m *Model) SetSync(state SyncState) {
	m.mu.Lock()
	m.sync = state
	changed := m.changed
	m.mu.Unlock()
	if changed != nil {
		changed()
	}
}

// SetFeeds mirrors the subscription list and total unread count.
func (m *Model) SetFeeds(snapshot FeedsSnapshot) {
	m.mu.Lock()
	m.feeds = slices.Clone(snapshot.Feeds)
	m.unread = snapshot.Unread
	m.tagUnreads = tagUnreadMap(snapshot.TagUnreads)
	changed := m.changed
	m.mu.Unlock()
	if changed != nil {
		changed()
	}
}

// SetTask mirrors the background task the status bar shows while it runs.
func (m *Model) SetTask(task Task) {
	m.mu.Lock()
	changed := !sameTask(m.task, &task)
	if changed {
		copied := task
		m.task = &copied
	}
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// ClearTask removes the mirrored background task. The status bar is a
// transient indicator rather than a log, so both successful and failed
// finishes return the bar to its steady state; clearing without a task
// notifies nobody.
func (m *Model) ClearTask() {
	m.mu.Lock()
	changed := m.task != nil
	m.task = nil
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// sameTask reports whether two task states carry the same display fields.
// It stands in for the == that *Task lost to its nil meaning no task.
func sameTask(a, b *Task) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// SetSidebarTab mirrors the pane the native sidebar shows. Values other than
// the tags keyword mean the subscription list.
func (m *Model) SetSidebarTab(tab string) {
	if tab != store.SidebarTabTags {
		tab = store.SidebarTabFeeds
	}
	m.mu.Lock()
	changed := m.sidebarTab != tab
	m.sidebarTab = tab
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// tagUnreadMap flattens the snapshot's unread list into the per-tag map the
// surfaces read. Updates replace the model's map wholesale instead of
// mutating it, so a snapshot holding an older map stays consistent.
func tagUnreadMap(unreads []TagUnread) map[int64]int {
	if len(unreads) == 0 {
		return nil
	}
	counts := make(map[int64]int, len(unreads))
	for _, unread := range unreads {
		counts[unread.TagID] = unread.Unread
	}
	return counts
}

// SetTags mirrors the tag registry. A current selection naming a tag that
// is gone falls back to all posts, so no surface keeps a dangling view.
func (m *Model) SetTags(tags []store.Tag) {
	m.mu.Lock()
	m.tags = slices.Clone(tags)
	changed := false
	if m.currentTag != 0 && slices.IndexFunc(m.tags, func(t store.Tag) bool {
		return t.ID == m.currentTag
	}) < 0 {
		m.currentTag = 0
		changed = true
	}
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetCurrentFeed tells the status bar which feed the reader selected. It
// clears a tag selection: the feed and tag views are mutually exclusive.
func (m *Model) SetCurrentFeed(feedID int64) {
	m.mu.Lock()
	changed := m.currentFeed != feedID || m.currentTag != 0
	m.currentFeed = feedID
	m.currentTag = 0
	if changed {
		m.currentPost = PostSelection{}
		m.selectedPost = store.PostSummary{}
	}
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetCurrentTag tells the status bar which tag the reader selected. It
// clears a feed selection: the feed and tag views are mutually exclusive.
func (m *Model) SetCurrentTag(tagID int64) {
	m.mu.Lock()
	changed := m.currentTag != tagID || m.currentFeed != 0
	m.currentTag = tagID
	m.currentFeed = 0
	if changed {
		m.currentPost = PostSelection{}
		m.selectedPost = store.PostSummary{}
	}
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetAppearance mirrors the reader's theme, interface font size and
// interface font family.
func (m *Model) SetAppearance(theme, fontSize, uiFontFamily string) {
	m.mu.Lock()
	changed := m.theme != theme || m.font != fontSize || m.uiFontFamily != uiFontFamily
	m.theme = theme
	m.font = fontSize
	m.uiFontFamily = uiFontFamily
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetReduceMotion mirrors the preference that cuts animation short.
func (m *Model) SetReduceMotion(reduced bool) {
	m.mu.Lock()
	changed := m.reduceMotion != reduced
	m.reduceMotion = reduced
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetPostSort mirrors the article list's preferred sort field.
func (m *Model) SetPostSort(sort string) {
	m.mu.Lock()
	changed := m.postSort != sort
	m.postSort = sort
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetLayout mirrors the sidebar's collapsed state and docked width.
func (m *Model) SetLayout(collapsed bool, sidebarPercent float32) {
	if sidebarPercent < 5 || sidebarPercent > 90 {
		sidebarPercent = 18
	}
	m.mu.Lock()
	changed := m.sidebarCollapsed != collapsed || m.sidebarPercent != sidebarPercent
	m.sidebarCollapsed = collapsed
	m.sidebarPercent = sidebarPercent
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetListPercent mirrors the article list's docked width percentage.
func (m *Model) SetListPercent(percent float32) {
	if percent < 18 || percent > 55 {
		percent = 30
	}
	m.mu.Lock()
	changed := m.listPercent != percent
	m.listPercent = percent
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// samePost reports whether two summaries carry the same article and the same
// state. It compares every field, tags included, standing in for the ==
// that PostSummary lost when the resolved tags became a slice.
func samePost(a, b store.PostSummary) bool {
	return a.FeedID == b.FeedID &&
		a.GUID == b.GUID &&
		a.Title == b.Title &&
		a.URL == b.URL &&
		a.Author == b.Author &&
		a.Summary == b.Summary &&
		a.Image == b.Image &&
		a.WordCount == b.WordCount &&
		a.PublishedAt.Equal(b.PublishedAt) &&
		a.FetchedAt.Equal(b.FetchedAt) &&
		a.Read == b.Read &&
		a.Starred == b.Starred &&
		slices.Equal(a.Tags, b.Tags)
}

// SetCurrentPost tells native UI which article the reader selected.
func (m *Model) SetCurrentPost(selection PostSelection, post store.PostSummary) {
	m.mu.Lock()
	changed := m.currentPost != selection || !samePost(m.selectedPost, post)
	m.currentPost = selection
	m.selectedPost = post
	callback := m.changed
	m.mu.Unlock()
	if changed && callback != nil {
		callback()
	}
}

// SetPostsChanged records that one feed's article list is stale.
func (m *Model) SetPostsChanged() {
	m.mu.Lock()
	m.postsVersion++
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback()
	}
}

// SetPostUpdated mirrors one article's read or starred state.
func (m *Model) SetPostUpdated(post store.PostSummary) {
	m.mu.Lock()
	m.postVersion++
	m.post = post
	if m.currentPost.FeedID == post.FeedID && m.currentPost.GUID == post.GUID {
		m.selectedPost = post
	}
	callback := m.changed
	m.mu.Unlock()
	if callback != nil {
		callback()
	}
}

// Snapshot clones the state for one view frame.
func (m *Model) Snapshot() Snapshot {
	m.mu.RLock()
	feeds := slices.Clone(m.feeds)
	tags := slices.Clone(m.tags)
	currentFeed := m.currentFeed
	currentTag := m.currentTag
	var task *Task
	if m.task != nil {
		copied := *m.task
		task = &copied
	}
	snapshot := Snapshot{
		Sync:             m.sync,
		Feeds:            feeds,
		FeedCount:        len(feeds),
		Unread:           m.unread,
		Tags:             tags,
		TagUnreads:       m.tagUnreads,
		CurrentFeedID:    currentFeed,
		CurrentTagID:     currentTag,
		SidebarCollapsed: m.sidebarCollapsed,
		SidebarTab:       m.sidebarTab,
		SidebarPercent:   m.sidebarPercent,
		ListPercent:      m.listPercent,
		Theme:            m.theme,
		FontSize:         m.font,
		UIFontFamily:     m.uiFontFamily,
		ReduceMotion:     m.reduceMotion,
		PostSort:         m.postSort,
		Version:          m.version,
		RelativeStart:    m.now(),
		PostsVersion:     m.postsVersion,
		PostVersion:      m.postVersion,
		Post:             m.post,
		CurrentPost:      m.currentPost,
		SelectedPost:     m.selectedPost,
		Task:             task,
	}
	m.mu.RUnlock()

	if currentFeed != 0 {
		index := slices.IndexFunc(feeds, func(feed store.Feed) bool {
			return feed.ID == currentFeed
		})
		if index >= 0 {
			snapshot.CurrentFeed = &feeds[index]
		}
	}
	if currentTag != 0 {
		index := slices.IndexFunc(tags, func(tag store.Tag) bool {
			return tag.ID == currentTag
		})
		if index >= 0 {
			snapshot.CurrentTag = &tags[index]
		}
	}
	return snapshot
}
