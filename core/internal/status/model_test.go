package status

import (
	"testing"
	"time"

	"github.com/sdttttt/ressu/core/internal/store"
)

func TestModelMirrorsStatusState(t *testing.T) {
	model := New("1.2.3")
	changed := make(chan struct{}, 4)
	model.SetChanged(func() { changed <- struct{}{} })

	fetched := time.Date(2026, time.November, 9, 12, 0, 0, 0, time.UTC)
	feeds := []store.Feed{{ID: 1, Title: "A", LastFetchedAt: &fetched}}
	model.SetFeeds(FeedsSnapshot{Feeds: feeds, Unread: 3})
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetFeeds did not notify")
	}

	model.SetCurrentFeed(1)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetCurrentFeed did not notify")
	}

	snapshot := model.Snapshot()
	if snapshot.Version != "1.2.3" || snapshot.FeedCount != 1 || snapshot.Unread != 3 ||
		snapshot.Theme != store.ThemeSystem || snapshot.FontSize != store.FontSizeMedium {
		t.Fatalf("unexpected snapshot counts: %+v", snapshot)
	}
	if len(snapshot.Feeds) != 1 || snapshot.Feeds[0].ID != 1 || snapshot.CurrentFeedID != 1 {
		t.Fatalf("unexpected snapshot feeds: %+v", snapshot)
	}
	if snapshot.CurrentFeed == nil || snapshot.CurrentFeed.ID != 1 || snapshot.CurrentFeed.LastFetchedAt != &fetched {
		t.Fatalf("unexpected current feed: %+v", snapshot.CurrentFeed)
	}

	model.SetAppearance(store.ThemeSepia, store.FontSizeLarge, store.FontFamilySerif)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetAppearance did not notify")
	}
	if snapshot := model.Snapshot(); snapshot.Theme != store.ThemeSepia || snapshot.FontSize != store.FontSizeLarge ||
		snapshot.UIFontFamily != store.FontFamilySerif {
		t.Fatalf("appearance was not mirrored: %+v", snapshot)
	}

	model.SetLayout(true, 27)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetLayout did not notify")
	}
	layout := model.Snapshot()
	if !layout.SidebarCollapsed || layout.SidebarPercent != 27 {
		t.Fatalf("layout was not mirrored: %+v", layout)
	}

	model.SetLayout(false, 101)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetLayout did not notify")
	}
	if layout := model.Snapshot(); layout.SidebarCollapsed || layout.SidebarPercent != 18 {
		t.Fatalf("out-of-range sidebar percent was not clamped: %+v", layout)
	}

	selected := store.PostSummary{FeedID: 1, GUID: "first", Title: "First", Read: false}
	model.SetCurrentPost(PostSelection{FeedID: 1, GUID: "first"}, selected)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetCurrentPost did not notify")
	}
	if selected := model.Snapshot().SelectedPost; selected.GUID != "first" || selected.Read {
		t.Fatalf("article header summary was not mirrored: %+v", selected)
	}

	model.SetPostUpdated(store.PostSummary{FeedID: 1, GUID: "first", Title: "First", Read: true})
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetPostUpdated did not notify")
	}
	if selected := model.Snapshot().SelectedPost; !selected.Read {
		t.Fatalf("post update did not refresh the selected summary: %+v", selected)
	}

	model.SetCurrentFeed(1)
	select {
	case <-changed:
		t.Fatal("unchanged current feed notified")
	default:
	}
	if current := model.Snapshot().CurrentPost; current.GUID != "first" {
		t.Fatalf("unchanged feed cleared the article selection: %+v", current)
	}

	model.SetCurrentFeed(2)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("changing the feed did not notify")
	}
	if current := model.Snapshot().CurrentPost; current.GUID != "" {
		t.Fatalf("changing the feed kept the article selection: %+v", current)
	}
	if selected := model.Snapshot().SelectedPost; selected.GUID != "" {
		t.Fatalf("changing the feed kept the selected summary: %+v", selected)
	}
}

func TestModelMirrorsReduceMotion(t *testing.T) {
	model := New("")
	if model.Snapshot().ReduceMotion {
		t.Fatal("reduce motion is on by default")
	}

	changed := make(chan struct{}, 2)
	model.SetChanged(func() { changed <- struct{}{} })

	model.SetReduceMotion(true)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetReduceMotion did not notify")
	}
	if !model.Snapshot().ReduceMotion {
		t.Fatal("reduce motion was not mirrored")
	}

	model.SetReduceMotion(true)
	select {
	case <-changed:
		t.Fatal("unchanged reduce motion notified")
	default:
	}
}

func TestModelFeedAndTagViewsAreMutuallyExclusive(t *testing.T) {
	model := New("")
	changed := make(chan struct{}, 4)
	model.SetChanged(func() { changed <- struct{}{} })

	model.SetCurrentFeed(1)
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("SetCurrentFeed did not notify")
	}
	if snapshot := model.Snapshot(); snapshot.CurrentFeedID != 1 || snapshot.CurrentTagID != 0 {
		t.Fatalf("feed selection = (%d, %d); want (1, 0)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}

	model.SetCurrentTag(2)
	if snapshot := model.Snapshot(); snapshot.CurrentFeedID != 0 || snapshot.CurrentTagID != 2 {
		t.Fatalf("tag selection = (%d, %d); want (0, 2)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}

	model.SetCurrentFeed(1)
	if snapshot := model.Snapshot(); snapshot.CurrentFeedID != 1 || snapshot.CurrentTagID != 0 {
		t.Fatalf("feed selection again = (%d, %d); want (1, 0)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}

	model.SetCurrentTag(0)
	if snapshot := model.Snapshot(); snapshot.CurrentFeedID != 0 || snapshot.CurrentTagID != 0 {
		t.Fatalf("cleared selection = (%d, %d); want (0, 0)",
			snapshot.CurrentFeedID, snapshot.CurrentTagID)
	}
}

func TestModelFallsBackToAllPostsWhenTagVanishes(t *testing.T) {
	model := New("")
	model.SetTags([]store.Tag{{ID: 1, Name: "技术"}, {ID: 2, Name: "生活"}})
	model.SetCurrentTag(1)

	model.SetTags([]store.Tag{{ID: 2, Name: "生活"}})
	snapshot := model.Snapshot()
	if snapshot.CurrentTagID != 0 || snapshot.CurrentTag != nil {
		t.Fatalf("selection after the tag vanished = (%d, %v); want (0, nil)",
			snapshot.CurrentTagID, snapshot.CurrentTag)
	}
	if len(snapshot.Tags) != 1 || snapshot.Tags[0].ID != 2 {
		t.Fatalf("tags after the update = %+v", snapshot.Tags)
	}
}

func TestModelMirrorsSidebarTabAndTagUnreads(t *testing.T) {
	model := New("")
	if tab := model.Snapshot().SidebarTab; tab != store.SidebarTabFeeds {
		t.Fatalf("default sidebar tab = %q; want feeds", tab)
	}

	model.SetSidebarTab(store.SidebarTabTags)
	if tab := model.Snapshot().SidebarTab; tab != store.SidebarTabTags {
		t.Fatalf("sidebar tab = %q; want tags", tab)
	}

	model.SetSidebarTab("junk")
	if tab := model.Snapshot().SidebarTab; tab != store.SidebarTabFeeds {
		t.Fatalf("sidebar tab after junk = %q; want feeds", tab)
	}

	model.SetFeeds(FeedsSnapshot{Unread: 2, TagUnreads: []TagUnread{
		{TagID: 1, Unread: 2},
	}})
	snapshot := model.Snapshot()
	if snapshot.TagUnreads[1] != 2 {
		t.Fatalf("tag 1 unread = %d; want 2", snapshot.TagUnreads[1])
	}
	if _, ok := snapshot.TagUnreads[2]; ok {
		t.Fatalf("unread tag 2 was present: %v", snapshot.TagUnreads[2])
	}
}
