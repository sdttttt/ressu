package event

import (
	"log/slog"
	"sync"
	"time"

	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

// Hub serializes broadcasts and mirrors each event into the native UI model.
// The sink hands events to frontend surfaces; a nil sink only mirrors.
type Hub struct {
	mu       sync.Mutex
	revision uint64
	model    *appstatus.Model
	now      func() time.Time
	sink     func(Event) error
}

// NewHub creates a publisher that updates the model before handing each event
// to sink. Pass nil to keep model mirroring without broadcasting.
func NewHub(model *appstatus.Model, sink func(Event) error) *Hub {
	return &Hub{
		model: model,
		now:   time.Now,
		sink:  sink,
	}
}

// SyncStarted broadcasts the beginning of a refresh batch.
func (h *Hub) SyncStarted(state appstatus.SyncState) {
	h.Publish(Event{EID: EventSyncStarted, Sync: &state})
}

// SyncProgress broadcasts one completed feed in a refresh batch.
func (h *Hub) SyncProgress(state appstatus.SyncState) {
	h.Publish(Event{EID: EventSyncProgress, Sync: &state})
}

// SyncFinished broadcasts the end of a refresh batch.
func (h *Hub) SyncFinished(state appstatus.SyncState) {
	h.Publish(Event{EID: EventSyncFinished, Sync: &state})
}

// FeedsChanged broadcasts the complete subscription state.
func (h *Hub) FeedsChanged(snapshot appstatus.FeedsSnapshot) {
	h.Publish(Event{EID: EventFeedsChanged, Feeds: &snapshot})
}

// PostsChanged broadcasts which feed's posts changed.
func (h *Hub) PostsChanged(change PostsChanged) {
	h.Publish(Event{EID: EventPostsChanged, Posts: &change})
}

// TagsChanged broadcasts the complete tag registry.
func (h *Hub) TagsChanged(tags []store.Tag) {
	h.Publish(Event{EID: EventTagsChanged, Tags: &TagsChanged{Tags: tags}})
}

// AppearanceChanged broadcasts the current theme, interface font size and
// interface font family.
func (h *Hub) AppearanceChanged(theme, fontSize, uiFontFamily string) {
	h.Publish(Event{
		EID:        EventAppearanceChanged,
		Appearance: &Appearance{Theme: theme, FontSize: fontSize, UIFontFamily: uiFontFamily},
	})
}

// PrefsChanged broadcasts the complete preferences.
func (h *Hub) PrefsChanged(prefs store.Prefs) {
	h.Publish(Event{EID: EventPrefsChanged, Prefs: &prefs})
}

// SelectionChanged broadcasts the feed selected by a reader surface.
func (h *Hub) SelectionChanged(feedID int64) {
	h.Publish(Event{
		EID:       EventSelectionChanged,
		Selection: &Selection{FeedID: feedID},
	})
}

// TagSelectionChanged broadcasts the tag selected by a reader surface.
// Zero selects all posts again.
func (h *Hub) TagSelectionChanged(tagID int64) {
	h.Publish(Event{
		EID:       EventSelectionChanged,
		Selection: &Selection{TagID: tagID},
	})
}

// PostSelected broadcasts the article selected by a reader surface. The
// direction tells surfaces how the new post relates to the previous
// selection in the list: 1 later, -1 earlier, 0 unknown.
func (h *Hub) PostSelected(selection appstatus.PostSelection, post store.PostSummary, direction int) {
	h.Publish(Event{
		EID:           EventPostSelected,
		PostSelection: &selection,
		Direction:     direction,
		Post:          &post,
	})
}

// PostUpdated broadcasts an article's read or starred state.
func (h *Hub) PostUpdated(post store.PostSummary) {
	h.Publish(Event{EID: EventPostUpdated, Post: &post})
}

// PostFullText broadcasts an article body extracted on demand.
func (h *Hub) PostFullText(feedID int64, guid, content string) {
	h.Publish(Event{EID: EventPostFullText, FullText: &FullText{
		FeedID:  feedID,
		GUID:    guid,
		Content: content,
	}})
}

// TaskStarted broadcasts that a background task began running.
func (h *Hub) TaskStarted(state TaskState) {
	h.Publish(Event{EID: EventTaskStarted, Task: &state})
}

// TaskProgress broadcasts the progress a running background task reported.
func (h *Hub) TaskProgress(state TaskState) {
	h.Publish(Event{EID: EventTaskProgress, Task: &state})
}

// TaskFinished broadcasts the end of a background task. A non-empty Err
// marks a failure or a cancellation.
func (h *Hub) TaskFinished(state TaskState) {
	h.Publish(Event{EID: EventTaskFinished, Task: &state})
}

// SelectedPost reports the article a reader surface selected last.
func (h *Hub) SelectedPost() (appstatus.PostSelection, store.PostSummary) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.model == nil {
		return appstatus.PostSelection{}, store.PostSummary{}
	}
	snapshot := h.model.Snapshot()
	return snapshot.CurrentPost, snapshot.SelectedPost
}

// PublishSnapshot broadcasts the complete current state.
func (h *Hub) PublishSnapshot() {
	if h == nil || h.model == nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishLocked(h.snapshotLocked())
}

// Publish validates, stamps, applies, and broadcasts one event.
func (h *Hub) Publish(e Event) {
	if h == nil {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishLocked(e)
}

func (h *Hub) publishLocked(e Event) {
	if err := e.Validate(); err != nil {
		slog.Error("event validation failed", "operation", "event.publish", "error", err)
		return
	}

	h.revision++
	e.Revision = h.revision
	e.OccurredAt = h.now().UTC()
	h.applyLocked(e)

	if h.sink == nil {
		return
	}
	if err := h.sink(e); err != nil {
		slog.Warn("event broadcast failed",
			"operation", "event.publish", "eid", e.EID, "error", err)
	}
}

func (h *Hub) applyLocked(e Event) {
	if h.model == nil {
		return
	}

	switch e.EID {
	case EventSyncStarted, EventSyncProgress, EventSyncFinished:
		h.model.SetSync(*e.Sync)
	case EventFeedsChanged:
		h.model.SetFeeds(*e.Feeds)
	case EventTagsChanged:
		h.model.SetTags(e.Tags.Tags)
	case EventAppearanceChanged:
		h.model.SetAppearance(e.Appearance.Theme, e.Appearance.FontSize, e.Appearance.UIFontFamily)
	case EventPrefsChanged:
		sidebarPercent := float32(18)
		if len(e.Prefs.PaneSizes) == 2 {
			sidebarPercent = float32(e.Prefs.PaneSizes[0])
		}
		h.model.SetLayout(e.Prefs.SidebarCollapsed, sidebarPercent)
		listPercent := float32(30)
		if len(e.Prefs.PaneSizes) == 2 {
			listPercent = float32(e.Prefs.PaneSizes[1])
		}
		h.model.SetListPercent(listPercent)
		h.model.SetPostSort(e.Prefs.PostSort)
		h.model.SetReduceMotion(e.Prefs.ReduceMotion)
		h.model.SetSidebarTab(e.Prefs.SidebarTab)
	case EventSelectionChanged:
		// The setters clear their counterpart: calling both on one event
		// would have the second wipe the first, so route by the tag half.
		if e.Selection.TagID != 0 {
			h.model.SetCurrentTag(e.Selection.TagID)
		} else {
			h.model.SetCurrentFeed(e.Selection.FeedID)
		}
	case EventPostsChanged:
		h.model.SetPostsChanged()
	case EventPostSelected:
		h.model.SetCurrentPost(*e.PostSelection, *e.Post)
	case EventPostUpdated:
		h.model.SetPostUpdated(*e.Post)
	case EventTaskStarted, EventTaskProgress:
		h.model.SetTask(appstatus.Task{
			Key:   e.Task.Key,
			Label: e.Task.Label,
			Done:  e.Task.Done,
			Total: e.Task.Total,
		})
	case EventTaskFinished:
		// The bar is a transient indicator, not a log: a finished task
		// leaves it, successful or not.
		h.model.ClearTask()
	}
}

func (h *Hub) snapshotLocked() Event {
	snapshot := h.model.Snapshot()
	return Event{
		EID:  EventStateSnapshot,
		Sync: &snapshot.Sync,
		Feeds: &appstatus.FeedsSnapshot{
			Feeds:  snapshot.Feeds,
			Unread: snapshot.Unread,
		},
		Appearance: &Appearance{
			Theme:        snapshot.Theme,
			FontSize:     snapshot.FontSize,
			UIFontFamily: snapshot.UIFontFamily,
		},
		Selection: &Selection{FeedID: snapshot.CurrentFeedID, TagID: snapshot.CurrentTagID},
	}
}
