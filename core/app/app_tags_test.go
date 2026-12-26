package app

import (
	"context"
	"errors"
	"testing"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/service"
	appstatus "github.com/sdttttt/ressu/core/internal/status"
	"github.com/sdttttt/ressu/core/internal/store"
)

// newTagTestActions builds an App whose tag and selection broadcasts reach a
// status mirror model, like the running application wires them.
func newTagTestActions(t *testing.T) (*App, *fakeUI, *store.Store, *appstatus.Model) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	model := appstatus.New("test")
	hub := appevent.NewHub(model, nil)
	tags := service.NewTagsWithHub(st, hub, nil)
	status := service.NewStatus(hub, nil)
	ui := &fakeUI{}
	actions := New(nil, nil, tags, service.NewSettings(st), status, hub, ui)
	return actions, ui, st, model
}

func addTaggedPost(t *testing.T, st *store.Store, feedID int64, guid string, tagIDs []int64, read bool) {
	t.Helper()
	if _, err := st.MergePosts(feedID, []store.Post{{
		FeedID: feedID,
		GUID:   guid,
		Title:  guid,
		Read:   read,
		TagIDs: tagIDs,
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestSelectFeedAndTagViewsAreMutuallyExclusive(t *testing.T) {
	actions, _, _, model := newTagTestActions(t)

	actions.SelectFeed(context.Background(), 1)
	snapshot := model.Snapshot()
	if snapshot.CurrentFeedID != 1 || snapshot.CurrentTagID != 0 {
		t.Fatalf("feed selection = (%d, %d); want (1, 0)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}

	actions.SelectTag(2)
	snapshot = model.Snapshot()
	if snapshot.CurrentFeedID != 0 || snapshot.CurrentTagID != 2 {
		t.Fatalf("tag selection = (%d, %d); want (0, 2)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}

	actions.SelectTag(0)
	snapshot = model.Snapshot()
	if snapshot.CurrentFeedID != 0 || snapshot.CurrentTagID != 0 {
		t.Fatalf("cleared selection = (%d, %d); want (0, 0)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}
}

func TestConfirmRemoveTagFallsBackToAllPosts(t *testing.T) {
	actions, ui, st, model := newTagTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	addTaggedPost(t, st, feed.ID, "post-1", []int64{tag.ID}, false)
	actions.SelectTag(tag.ID)
	if snapshot := model.Snapshot(); snapshot.CurrentTagID != tag.ID {
		t.Fatalf("tag selection = %d; want %d", snapshot.CurrentTagID, tag.ID)
	}
	ui.confirmed = true

	if err := actions.ConfirmRemoveTag(context.Background(), WindowHandle{}, tag.ID); err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("ConfirmRemoveTag bypassed confirmation")
	}
	if got := ui.confirmation.Title; got != "删除标签「技术」？" {
		t.Errorf("confirmation title = %q; want %q", got, "删除标签「技术」？")
	}
	if !ui.confirmation.Destructive {
		t.Error("destructive confirmation did not reach the UI")
	}
	if tags := st.Tags(); len(tags) != 0 {
		t.Fatalf("tags = %v; want none", tags)
	}
	if snapshot := model.Snapshot(); snapshot.CurrentTagID != 0 {
		t.Errorf("selection after removal = %d; want 0 (all posts)", snapshot.CurrentTagID)
	}
}

func TestConfirmRemoveTagKeepsTagWhenCanceled(t *testing.T) {
	actions, ui, st, _ := newTagTestActions(t)
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := actions.ConfirmRemoveTag(context.Background(), WindowHandle{}, tag.ID); err != nil {
		t.Fatal(err)
	}
	if !ui.confirmCalled {
		t.Fatal("canceled tag removal did not reach the UI")
	}
	if tags := st.Tags(); len(tags) != 1 {
		t.Fatalf("canceled removal deleted the tag: %v", tags)
	}
}

func TestConfirmRemoveTagRejectsMissingTag(t *testing.T) {
	actions, ui, _, _ := newTagTestActions(t)

	if err := actions.ConfirmRemoveTag(context.Background(), WindowHandle{}, 1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ConfirmRemoveTag(1) = %v; want ErrNotFound", err)
	}
	if ui.confirmCalled {
		t.Error("a missing tag showed a confirmation")
	}
}

func TestAttachAndDetachTagUpdatePost(t *testing.T) {
	actions, _, st, _ := newTagTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	addTaggedPost(t, st, feed.ID, "post-1", nil, false)
	ref := service.PostRef{FeedID: feed.ID, GUID: "post-1"}

	if err := actions.AttachTag(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	post, err := st.Post(feed.ID, "post-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != 1 || post.TagIDs[0] != tag.ID {
		t.Fatalf("attached tag ids = %v; want [%d]", post.TagIDs, tag.ID)
	}

	if err := actions.DetachTag(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	post, err = st.Post(feed.ID, "post-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != 0 {
		t.Fatalf("detached tag ids = %v; want none", post.TagIDs)
	}
}

func TestUpdateTagColorStoresKeyword(t *testing.T) {
	actions, _, _, _ := newTagTestActions(t)
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}

	if err := actions.UpdateTagColor(tag.ID, "teal"); err != nil {
		t.Fatal(err)
	}
	stored, err := actions.tags.Tag(tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Color != "teal" {
		t.Errorf("color = %q; want teal", stored.Color)
	}
}

func TestListTagsKeepsCreationOrder(t *testing.T) {
	actions, _, _, _ := newTagTestActions(t)
	for _, name := range []string{"甲", "乙", "丙"} {
		if _, err := actions.CreateTag(name, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	tags := actions.ListTags()
	if len(tags) != 3 || tags[0].Name != "甲" || tags[2].Name != "丙" {
		t.Fatalf("ListTags = %v; want 甲, 乙, 丙", tagNames(tags))
	}
}

func TestSetSidebarTabPersistsPreference(t *testing.T) {
	actions, _, st, _ := newTagTestActions(t)

	actions.SetSidebarTab(store.SidebarTabTags)
	if got := st.Prefs().SidebarTab; got != store.SidebarTabTags {
		t.Fatalf("saved tab = %q; want tags", got)
	}

	actions.SetSidebarTab(store.SidebarTabTags)
	actions.SetSidebarTab("junk")
	if got := st.Prefs().SidebarTab; got != store.SidebarTabFeeds {
		t.Fatalf("saved tab after unknown value = %q; want feeds", got)
	}
}

func TestFeedsSnapshotCarriesTagUnreads(t *testing.T) {
	actions, _, st, model := newTagTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := actions.CreateTag("生活", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	addTaggedPost(t, st, feed.ID, "unread-1", nil, false)
	addTaggedPost(t, st, feed.ID, "unread-2", nil, false)
	addTaggedPost(t, st, feed.ID, "read-1", nil, true)

	// Attaching through the app broadcasts the post and the feed snapshot,
	// like the running application does.
	for _, attach := range []struct {
		ref service.PostRef
		tag int64
	}{
		{service.PostRef{FeedID: feed.ID, GUID: "unread-1"}, tag.ID},
		{service.PostRef{FeedID: feed.ID, GUID: "unread-2"}, tag.ID},
		{service.PostRef{FeedID: feed.ID, GUID: "unread-2"}, other.ID},
		{service.PostRef{FeedID: feed.ID, GUID: "read-1"}, tag.ID},
	} {
		if err := actions.AttachTag(attach.ref, attach.tag); err != nil {
			t.Fatal(err)
		}
	}

	counts := model.Snapshot().TagUnreads
	if counts[tag.ID] != 2 {
		t.Errorf("tag unread = %d; want 2", counts[tag.ID])
	}
	if counts[other.ID] != 1 {
		t.Errorf("other tag unread = %d; want 1", counts[other.ID])
	}
}

func tagNames(tags []store.Tag) []string {
	names := make([]string, 0, len(tags))
	for _, tag := range tags {
		names = append(names, tag.Name)
	}
	return names
}

func TestTagUnreadIgnoresDetachedTag(t *testing.T) {
	actions, _, st, model := newTagTestActions(t)
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed.xml", Title: "测试源"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := actions.CreateTag("技术", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	addTaggedPost(t, st, feed.ID, "unread-1", nil, false)
	ref := service.PostRef{FeedID: feed.ID, GUID: "unread-1"}
	if err := actions.AttachTag(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	if got := model.Snapshot().TagUnreads[tag.ID]; got != 1 {
		t.Fatalf("tag unread = %d; want 1", got)
	}

	if err := actions.DetachTag(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	if got := model.Snapshot().TagUnreads[tag.ID]; got != 0 {
		t.Errorf("tag unread after detach = %d; want 0", got)
	}
}
