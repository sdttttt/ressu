package store

import "testing"

func TestPrefsNormalizeSidebarTab(t *testing.T) {
	prefs := DefaultPrefs()
	prefs.SidebarTab = SidebarTabTags
	prefs.Normalize()
	if prefs.SidebarTab != SidebarTabTags {
		t.Fatalf("Normalize lost the tags tab: %q", prefs.SidebarTab)
	}

	for _, junk := range []string{"", "feed", "Feeds", "junk"} {
		prefs := DefaultPrefs()
		prefs.SidebarTab = junk
		prefs.Normalize()
		if prefs.SidebarTab != SidebarTabFeeds {
			t.Errorf("Normalize(%q) = %q; want feeds", junk, prefs.SidebarTab)
		}
	}

	prefs = DefaultPrefs()
	if prefs.SidebarTab != SidebarTabFeeds {
		t.Errorf("DefaultPrefs sidebar tab = %q; want feeds", prefs.SidebarTab)
	}
}

func TestTagUnreadCounts(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Error(err)
		}
	})
	first, err := st.AddTag(Tag{Name: "一", Color: "red"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.AddTag(Tag{Name: "二", Color: "blue"})
	if err != nil {
		t.Fatal(err)
	}
	feed, err := st.AddFeed(Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.MergePosts(feed.ID, []Post{
		{GUID: "unread-tagged", TagIDs: []int64{first.ID}},
		{GUID: "unread-shared", TagIDs: []int64{first.ID, second.ID}},
		{GUID: "read-tagged", Read: true, TagIDs: []int64{first.ID}},
		{GUID: "untagged"},
	}); err != nil {
		t.Fatal(err)
	}

	counts := st.TagUnreadCounts()
	if counts[first.ID] != 2 {
		t.Errorf("first tag unread = %d; want 2", counts[first.ID])
	}
	if counts[second.ID] != 1 {
		t.Errorf("second tag unread = %d; want 1", counts[second.ID])
	}
}
