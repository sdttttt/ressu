// Package event defines the unified state event broadcast to every frontend
// and hosts the publisher shared by native and web views.
package event

import (
	"fmt"
	"time"

	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

// EventID identifies how consumers should interpret an Event.
type EventID string

const (
	// EventStateSnapshot replaces every piece of broadcast state.
	EventStateSnapshot EventID = "state.snapshot"

	// Domain events describe reader data and are published by the service
	// layer. Every frontend consumes them.
	// EventFeedsChanged carries the complete subscription state.
	EventFeedsChanged EventID = "feeds.changed"
	// EventPostsChanged says which feed's posts changed.
	EventPostsChanged EventID = "posts.changed"
	// EventTagsChanged carries the complete tag registry.
	EventTagsChanged EventID = "tags.changed"
	// EventSelectionChanged carries the selected feed or tag.
	EventSelectionChanged EventID = "selection.changed"
	// EventPostSelected carries the selected article.
	EventPostSelected EventID = "post.selected"
	// EventPostUpdated carries an article's read or starred state.
	EventPostUpdated EventID = "post.updated"
	// EventPostFullText carries an article body extracted on demand.
	EventPostFullText EventID = "post.fulltext"
	// EventTaskStarted announces that a background task began running.
	EventTaskStarted EventID = "task.started"
	// EventTaskProgress reports the progress of a running background task.
	EventTaskProgress EventID = "task.progress"
	// EventTaskFinished announces the end of a background task. A non-empty
	// Err marks a failure or a cancellation.
	EventTaskFinished EventID = "task.finished"

	// View events are published by the desktop shell rather than the
	// service layer. Alternate frontends may ignore them.
	// EventAppearanceChanged carries the theme, interface font size and
	// interface font family.
	EventAppearanceChanged EventID = "appearance.changed"
	// EventPrefsChanged carries the complete preferences.
	EventPrefsChanged EventID = "prefs.changed"
)

// PostsChanged says which feed's posts changed, and how many are new.
type PostsChanged struct {
	FeedID int64 `json:"feedId"`
	New    int   `json:"new"`
}

// TagsChanged carries the complete tag registry, in creation order.
type TagsChanged struct {
	Tags []store.Tag `json:"tags"`
}

// Appearance is the reader's theme, interface font size and interface
// font family.
type Appearance struct {
	Theme        string `json:"theme"`
	FontSize     string `json:"fontSize"`
	UIFontFamily string `json:"uiFontFamily"`
}

// Selection is the view the reader selected: one feed or one tag. The two
// are mutually exclusive: a non-zero TagID selects the tag's posts and
// FeedID must then be zero, and both being zero selects all posts.
type Selection struct {
	FeedID int64 `json:"feedId"`
	TagID  int64 `json:"tagId"`
}

// PostSelection is the article selected by the page.
type PostSelection = appstatus.PostSelection

// FullText is an article body extracted on demand. It is not stored;
// consumers show it in place of the feed-provided content.
type FullText struct {
	FeedID  int64  `json:"feedId"`
	GUID    string `json:"guid"`
	Content string `json:"content"`
}

// TaskState is the lifecycle state of one background task. Finished events
// carry a non-empty Err when the task failed or was cancelled; Done follows
// the last reported progress, and a successful finish reports Done == Total.
type TaskState struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	Err   string `json:"err"`
}

// StateSnapshot is the complete state a page restoring from scratch needs:
// the subscription list, the appearance and the reader selection.
type StateSnapshot struct {
	Feeds      *appstatus.FeedsSnapshot `json:"feeds"`
	Appearance *Appearance              `json:"appearance"`
	Selection  *Selection               `json:"selection"`
}

// PostSelected is the article a reader surface selected. Direction tells
// surfaces how the new post relates to the previous selection in the
// loaded list: 1 later, -1 earlier, 0 unknown.
type PostSelected struct {
	Selection PostSelection     `json:"selection"`
	Direction int               `json:"direction"`
	Post      store.PostSummary `json:"post"`
}

// Event is the payload the Hub hands to its sink. EID decides which fields
// are set; the other sections are nil. webendpoint fans each EID out to
// its own typed frontend event.
type Event struct {
	EID           EventID                  `json:"eid"`
	Revision      uint64                   `json:"revision"`
	OccurredAt    time.Time                `json:"occurredAt"`
	Feeds         *appstatus.FeedsSnapshot `json:"feeds"`
	Posts         *PostsChanged            `json:"posts"`
	Tags          *TagsChanged             `json:"tags"`
	Appearance    *Appearance              `json:"appearance"`
	Prefs         *store.Prefs             `json:"prefs"`
	Selection     *Selection               `json:"selection"`
	PostSelection *PostSelection           `json:"postSelection"`
	// Direction is where the selected post sits relative to the previously
	// selected one in the loaded list: 1 later, -1 earlier, 0 unknown.
	// Only EventPostSelected sets it.
	Direction int                `json:"direction"`
	Post      *store.PostSummary `json:"post"`
	FullText  *FullText          `json:"fullText"`
	Task      *TaskState         `json:"task"`
}

// Validate reports whether the event contains the fields its EID needs.
func (e Event) Validate() error {
	switch e.EID {
	case EventStateSnapshot:
		if e.Feeds == nil || e.Appearance == nil || e.Selection == nil {
			return fmt.Errorf("event %q is missing snapshot state", e.EID)
		}
	case EventFeedsChanged:
		if e.Feeds == nil {
			return fmt.Errorf("event %q is missing feeds", e.EID)
		}
	case EventPostsChanged:
		if e.Posts == nil {
			return fmt.Errorf("event %q is missing post changes", e.EID)
		}
	case EventTagsChanged:
		if e.Tags == nil {
			return fmt.Errorf("event %q is missing tags", e.EID)
		}
	case EventAppearanceChanged:
		if e.Appearance == nil {
			return fmt.Errorf("event %q is missing appearance", e.EID)
		}
	case EventPrefsChanged:
		if e.Prefs == nil {
			return fmt.Errorf("event %q is missing preferences", e.EID)
		}
	case EventSelectionChanged:
		if e.Selection == nil {
			return fmt.Errorf("event %q is missing selection", e.EID)
		}
	case EventPostSelected:
		if e.PostSelection == nil || e.PostSelection.GUID == "" ||
			e.Post == nil || e.Post.GUID == "" {
			return fmt.Errorf("event %q is missing a post selection", e.EID)
		}
	case EventPostUpdated:
		if e.Post == nil || e.Post.GUID == "" {
			return fmt.Errorf("event %q is missing a post update", e.EID)
		}
	case EventPostFullText:
		if e.FullText == nil || e.FullText.GUID == "" {
			return fmt.Errorf("event %q is missing extracted content", e.EID)
		}
	case EventTaskStarted, EventTaskProgress, EventTaskFinished:
		if e.Task == nil || e.Task.Key == "" {
			return fmt.Errorf("event %q is missing task state", e.EID)
		}
	default:
		return fmt.Errorf("unknown event id %q", e.EID)
	}
	return nil
}
