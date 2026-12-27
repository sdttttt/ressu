package webendpoint

import (
	"context"
	"errors"
	"testing"

	"github.com/sdttttt/ressu/core/app"
)

func TestStitchSnapshotRequiresCallerWindow(t *testing.T) {
	posts := NewPosts(nil)

	if err := posts.StitchSnapshot(context.Background(), "", nil); !errors.Is(err, ErrNoSnapshotWindow) {
		t.Fatalf("StitchSnapshot without caller = %v; want ErrNoSnapshotWindow", err)
	}
}

// TestBroadcastEventFansOutByEID routes one well-formed event per EID, plus
// an unknown EID. Broadcast without windows encodes each payload and
// returns, so a nil result asserts the branch exists, the payload encodes,
// and the fields BroadcastEvent dereferences are the ones the EID carries.
func TestBroadcastEventFansOutByEID(t *testing.T) {
	events := []app.Event{
		{
			EID:        app.EventStateSnapshot,
			Feeds:      &app.FeedsSnapshot{},
			Appearance: &app.Appearance{},
			Selection:  &app.Selection{},
		},
		{EID: app.EventFeedsChanged, Feeds: &app.FeedsSnapshot{}},
		{EID: app.EventPostsChanged, Posts: &app.PostsChanged{}},
		{EID: app.EventTagsChanged, Tags: &app.TagsChanged{}},
		{EID: app.EventAppearanceChanged, Appearance: &app.Appearance{}},
		{EID: app.EventPrefsChanged, Prefs: &app.Prefs{}},
		{EID: app.EventSelectionChanged, Selection: &app.Selection{}},
		{
			EID:           app.EventPostSelected,
			PostSelection: &app.PostSelection{GUID: "g"},
			Post:          &app.PostSummary{GUID: "g"},
		},
		{EID: app.EventPostUpdated, Post: &app.PostSummary{GUID: "g"}},
		{EID: app.EventPostFullText, FullText: &app.FullText{GUID: "g"}},
		{EID: app.EventTaskStarted, Task: &app.TaskState{Key: "sync"}},
		{EID: app.EventTaskProgress, Task: &app.TaskState{Key: "sync"}},
		{EID: app.EventTaskFinished, Task: &app.TaskState{Key: "sync"}},
	}

	for _, e := range events {
		if err := BroadcastEvent(e); err != nil {
			t.Errorf("BroadcastEvent(%s) = %v; want nil", e.EID, err)
		}
	}

	if err := BroadcastEvent(app.Event{EID: "unknown"}); err != nil {
		t.Errorf("BroadcastEvent(unknown) = %v; want nil", err)
	}
}
