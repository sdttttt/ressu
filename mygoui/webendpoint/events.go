package webendpoint

import (
	"github.com/egoist/mygo"

	"github.com/sdttttt/ressu/core/app"
)

// The typed event channels the reader page subscribes to, one per Hub EID.
// Declaring them here keeps the event package free of UI-framework
// imports: the Hub sinks into BroadcastEvent, which fans each event out to
// its channel below.
var (
	// StateSnapshotEvent replaces every piece of page state on attach.
	StateSnapshotEvent = mygo.NewEvent[app.StateSnapshot]("state.snapshot")
	// FeedsChangedEvent carries the complete subscription state.
	FeedsChangedEvent = mygo.NewEvent[app.FeedsSnapshot]("feeds.changed")
	// PostsChangedEvent says which feed's posts changed.
	PostsChangedEvent = mygo.NewEvent[app.PostsChanged]("posts.changed")
	// TagsChangedEvent carries the complete tag registry.
	TagsChangedEvent = mygo.NewEvent[app.TagsChanged]("tags.changed")
	// AppearanceChangedEvent carries the theme and interface fonts.
	AppearanceChangedEvent = mygo.NewEvent[app.Appearance]("appearance.changed")
	// PrefsChangedEvent carries the complete preferences.
	PrefsChangedEvent = mygo.NewEvent[app.Prefs]("prefs.changed")
	// SelectionChangedEvent carries the selected feed or tag.
	SelectionChangedEvent = mygo.NewEvent[app.Selection]("selection.changed")
	// PostSelectedEvent carries the selected article.
	PostSelectedEvent = mygo.NewEvent[app.PostSelected]("post.selected")
	// PostUpdatedEvent carries an article's read or starred state.
	PostUpdatedEvent = mygo.NewEvent[app.PostSummary]("post.updated")
	// PostFullTextEvent carries an article body extracted on demand.
	PostFullTextEvent = mygo.NewEvent[app.FullText]("post.fulltext")
	// TaskStartedEvent announces that a background task began running.
	TaskStartedEvent = mygo.NewEvent[app.TaskState]("task.started")
	// TaskProgressEvent reports the progress of a running task.
	TaskProgressEvent = mygo.NewEvent[app.TaskState]("task.progress")
	// TaskFinishedEvent announces the end of a background task. A non-empty
	// Err marks a failure or a cancellation.
	TaskFinishedEvent = mygo.NewEvent[app.TaskState]("task.finished")
)

// BroadcastEvent fans one Hub event out to the typed event channel its EID
// maps to. The Hub calls it serially and mygo delivers each window's
// broadcasts in the order they enqueue, so pages observe events in publish
// order across channels, including the initial snapshot ahead of any
// increment that follows it. The Event the Hub hands over has already
// passed Validate, so the fields each branch reads are non-nil.
func BroadcastEvent(e app.Event) error {
	switch e.EID {
	case app.EventStateSnapshot:
		return StateSnapshotEvent.Broadcast(app.StateSnapshot{
			Feeds:      e.Feeds,
			Appearance: e.Appearance,
			Selection:  e.Selection,
		})
	case app.EventFeedsChanged:
		return FeedsChangedEvent.Broadcast(*e.Feeds)
	case app.EventPostsChanged:
		return PostsChangedEvent.Broadcast(*e.Posts)
	case app.EventTagsChanged:
		return TagsChangedEvent.Broadcast(*e.Tags)
	case app.EventAppearanceChanged:
		return AppearanceChangedEvent.Broadcast(*e.Appearance)
	case app.EventPrefsChanged:
		return PrefsChangedEvent.Broadcast(*e.Prefs)
	case app.EventSelectionChanged:
		return SelectionChangedEvent.Broadcast(*e.Selection)
	case app.EventPostSelected:
		return PostSelectedEvent.Broadcast(app.PostSelected{
			Selection: *e.PostSelection,
			Direction: e.Direction,
			Post:      *e.Post,
		})
	case app.EventPostUpdated:
		return PostUpdatedEvent.Broadcast(*e.Post)
	case app.EventPostFullText:
		return PostFullTextEvent.Broadcast(*e.FullText)
	case app.EventTaskStarted:
		return TaskStartedEvent.Broadcast(*e.Task)
	case app.EventTaskProgress:
		return TaskProgressEvent.Broadcast(*e.Task)
	case app.EventTaskFinished:
		return TaskFinishedEvent.Broadcast(*e.Task)
	}
	return nil
}
