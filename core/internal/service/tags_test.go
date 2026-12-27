package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// matcherTags are the tags the matcher tests ask for, in creation order.
var matcherTags = []store.Tag{
	{ID: 1, Name: "Rust", Keywords: []string{"rust", "rustlang"}},
	{ID: 2, Name: "Go", Keywords: []string{"golang", "go 语言"}},
	{ID: 3, Name: "AI", Keywords: []string{"人工智能", "ai"}},
	{ID: 4, Name: "Blank", Keywords: []string{"", "   "}},
}

func TestMatchTags(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		summary string
		want    []int64
	}{
		{"title hit", "Rust 1.0 发布", "", []int64{1}},
		{"case folded keyword", "RUSTLANG 新闻", "", []int64{1}},
		{"summary hit", "本周荐文", "聊一聊 golang 的并发", []int64{2}},
		{"chinese keyword", "人工智能时代", "", []int64{3}},
		{"uppercase chinese text", " weekly ", "GO 语言实践", []int64{2}},
		{"or keywords", "rust", "今天聊聊 golang", []int64{1, 2}},
		{"blank keywords never match", "空白", "空白", nil},
		{"no hit", "日常随笔", "今天天气不错", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := MatchTags(matcherTags, test.title, test.summary)
			if !slices.Equal(got, test.want) {
				t.Errorf("MatchTags(%q, %q) = %v, want %v", test.title, test.summary, got, test.want)
			}
		})
	}
}

func TestMatchTagsCapsAtEightByCreationOrder(t *testing.T) {
	var tags []store.Tag
	var keywords []string
	for i := range 12 {
		keyword := fmt.Sprintf("kw%02d", i)
		tags = append(tags, store.Tag{ID: int64(i + 1), Name: keyword, Keywords: []string{keyword}})
		keywords = append(keywords, keyword)
	}

	got := MatchTags(tags, strings.Join(keywords, " "), "")
	want := []int64{1, 2, 3, 4, 5, 6, 7, 8}
	if !slices.Equal(got, want) {
		t.Errorf("MatchTags(...) = %v, want %v", got, want)
	}

	// Removing the earliest hits promotes the later tags into the cap.
	kept := MatchTags(tags[2:], strings.Join(keywords, " "), "")
	if !slices.Equal(kept, []int64{3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Errorf("MatchTags(tags[2:], ...) = %v", kept)
	}
}

// eventCollector records the events a hub publishes.
type eventCollector struct {
	mu     sync.Mutex
	events []appevent.Event
}

func (c *eventCollector) record(e appevent.Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
	return nil
}

// of returns the recorded events with the given id.
func (c *eventCollector) of(eid appevent.EventID) []appevent.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var found []appevent.Event
	for _, e := range c.events {
		if e.EID == eid {
			found = append(found, e)
		}
	}
	return found
}

// lenOf counts the recorded events with the given id.
func (c *eventCollector) lenOf(eid appevent.EventID) int {
	return len(c.of(eid))
}

func newTagsWithEvents(t *testing.T) (*Tags, *store.Store, *eventCollector) {
	t.Helper()
	st := openStore(t)
	collector := &eventCollector{}
	return NewTagsWithHub(st, appevent.NewHub(nil, collector.record), nil), st, collector
}

// mergePost stores one post in a feed.
func mergePost(t *testing.T, st *store.Store, feedID int64, post store.Post) {
	t.Helper()
	if _, err := st.MergePosts(feedID, []store.Post{post}); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls cond until it holds or the deadline passes. It is for the
// background work a service starts on its own, where no channel announces
// completion.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + what)
}

// aggregateBackfills counts the aggregate posts.changed broadcasts, the one
// kind a backfill issues; the per-feed ones of an attach are not scans.
func aggregateBackfills(c *eventCollector) int {
	n := 0
	for _, e := range c.of(appevent.EventPostsChanged) {
		if e.Posts.FeedID == AggregateFeedID {
			n++
		}
	}
	return n
}

// publishedAt is a stable publication time the list tests can order by.
func publishedAt(offset time.Duration) time.Time {
	return time.Date(2024, 10, 1, 12, 0, 0, 0, time.UTC).Add(offset)
}

func TestTagsCreate(t *testing.T) {
	tags, st, _ := newTagsWithEvents(t)

	tag, err := tags.Create("  Go  ", []string{" go ", "", "golang", "go"}, " ")
	if err != nil {
		t.Fatal(err)
	}
	if tag.Name != "Go" {
		t.Errorf("name = %q, want %q", tag.Name, "Go")
	}
	if want := []string{"go", "golang"}; !slices.Equal(tag.Keywords, want) {
		t.Errorf("keywords = %v, want %v", tag.Keywords, want)
	}
	if !slices.Contains(TagPalette, tag.Color) {
		t.Errorf("color = %q is not a palette keyword", tag.Color)
	}
	if want := PaletteColorFor("Go"); tag.Color != want {
		t.Errorf("color = %q, want the stable palette color %q", tag.Color, want)
	}

	// An explicit color replaces the palette pick; the name is still trimmed.
	red, err := tags.Create("Red", nil, " red ")
	if err != nil {
		t.Fatal(err)
	}
	if red.Color != "red" {
		t.Errorf("color = %q, want %q", red.Color, "red")
	}

	if _, err := tags.Create("Go", nil, "blue"); err == nil {
		t.Error("a duplicate name should be refused")
	}
	if _, err := tags.Create("   ", nil, "blue"); err == nil {
		t.Error("a blank name should be refused")
	}
	if len(st.Tags()) != 2 {
		t.Errorf("tags = %d, want 2", len(st.Tags()))
	}
}

func TestTagsUpdateColor(t *testing.T) {
	tags, st, collector := newTagsWithEvents(t)

	tag, err := tags.Create("Go", []string{"golang"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	if err := tags.UpdateColor(tag.ID, " blue "); err != nil {
		t.Fatal(err)
	}
	if got := st.Tags()[0].Color; got != "blue" {
		t.Errorf("color = %q, want %q", got, "blue")
	}
	if err := tags.UpdateColor(tag.ID, "   "); err == nil {
		t.Error("a blank color should be refused")
	}
	if err := tags.UpdateColor(999, "blue"); err == nil {
		t.Error("an unknown tag should be refused")
	}
	// The create and the color change each broadcast the registry once.
	changed := collector.of(appevent.EventTagsChanged)
	if len(changed) != 2 || changed[1].Tags.Tags[0].Color != "blue" {
		t.Errorf("tags.changed events = %+v, want one create and one color broadcast", changed)
	}
}

func TestTagsDelete(t *testing.T) {
	tags, st, _ := newTagsWithEvents(t)

	first, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	second, err := tags.Create("Go", []string{"golang"}, "blue")
	if err != nil {
		t.Fatal(err)
	}

	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "第一篇", PublishedAt: publishedAt(0)})
	ref := PostRef{FeedID: feed.ID, GUID: "a"}
	if err := tags.Attach(ref, first.ID); err != nil {
		t.Fatal(err)
	}

	if err := tags.Delete(first.ID); err != nil {
		t.Fatal(err)
	}
	if left := tags.List(); len(left) != 1 || left[0].ID != second.ID {
		t.Fatalf("tags = %+v, want only %d", left, second.ID)
	}
	post, err := st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != 0 || len(post.Tags) != 0 {
		t.Errorf("post after delete = %+v", post)
	}
	if err := tags.Delete(first.ID); err == nil {
		t.Error("deleting a deleted tag should be refused")
	}
}

func TestTagsAttachDetach(t *testing.T) {
	tags, st, collector := newTagsWithEvents(t)

	tag, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "第一篇", PublishedAt: publishedAt(0)})
	ref := PostRef{FeedID: feed.ID, GUID: "a"}

	if err := tags.Attach(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	if err := tags.Attach(ref, tag.ID); err != nil {
		t.Fatal("attaching a carried tag should be a no-op:", err)
	}
	post, err := st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(post.TagIDs, []int64{tag.ID}) {
		t.Errorf("tag ids = %v, want [%d]", post.TagIDs, tag.ID)
	}
	if len(post.Tags) != 1 || post.Tags[0].Name != "Rust" {
		t.Errorf("resolved tags = %+v", post.Tags)
	}

	if err := tags.Attach(ref, 999); err == nil {
		t.Error("an unknown tag should be refused")
	}
	if err := tags.Attach(PostRef{FeedID: feed.ID, GUID: "missing"}, tag.ID); err == nil {
		t.Error("an unknown post should be refused")
	}

	// A post carrying the limit refuses one more tag.
	var full []int64
	for i := range MaxTagsPerPost - 1 {
		extra, err := tags.Create(fmt.Sprintf("T%d", i), nil, "blue")
		if err != nil {
			t.Fatal(err)
		}
		full = append(full, extra.ID)
	}
	if _, err := st.UpdatePost(feed.ID, "a", func(post *store.Post) {
		post.TagIDs = append(post.TagIDs, full...)
	}); err != nil {
		t.Fatal(err)
	}
	oneMore, err := tags.Create("One more", nil, "blue")
	if err != nil {
		t.Fatal(err)
	}
	if err := tags.Attach(ref, oneMore.ID); err != ErrTagLimit {
		t.Errorf("attach on a full post = %v, want ErrTagLimit", err)
	}

	if err := tags.Detach(ref, tag.ID); err != nil {
		t.Fatal(err)
	}
	if err := tags.Detach(ref, tag.ID); err != nil {
		t.Fatal("detaching an absent tag should be a no-op:", err)
	}
	post, err = st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != MaxTagsPerPost-1 {
		t.Errorf("tag ids after detach = %v", post.TagIDs)
	}

	updates := collector.of(appevent.EventPostUpdated)
	if len(updates) != 2 { // one attach, one detach
		t.Fatalf("post.updated events = %d, want 2", len(updates))
	}
	if got := updates[0].Post.Tags; len(got) != 1 || got[0].ID != tag.ID {
		t.Errorf("attached summary tags = %+v", got)
	}
	// The detach summary carries the seven tags that stayed.
	if got := updates[1].Post.Tags; len(got) != MaxTagsPerPost-1 ||
		slices.ContainsFunc(got, func(ref store.TagRef) bool { return ref.ID == tag.ID }) {
		t.Errorf("detached summary tags = %+v", got)
	}
}

func TestTagsCreateAndAttach(t *testing.T) {
	tags, st, _ := newTagsWithEvents(t)

	existing, err := tags.Create("Go", []string{"golang"}, "blue")
	if err != nil {
		t.Fatal(err)
	}
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "第一篇", PublishedAt: publishedAt(0)})
	ref := PostRef{FeedID: feed.ID, GUID: "a"}

	// A new name creates the tag and attaches it.
	tag, err := tags.CreateAndAttach("Rust", []string{" rust "}, "", ref)
	if err != nil {
		t.Fatal(err)
	}
	if tag.ID == existing.ID || tag.Keywords == nil || !slices.Equal(tag.Keywords, []string{"rust"}) {
		t.Errorf("created tag = %+v", tag)
	}
	if !slices.Contains(TagPalette, tag.Color) {
		t.Errorf("color = %q is not a palette keyword", tag.Color)
	}
	post, err := st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(post.TagIDs, []int64{tag.ID}) {
		t.Errorf("tag ids = %v, want [%d]", post.TagIDs, tag.ID)
	}

	// A stored name attaches the existing tag and keeps it as it is.
	reused, err := tags.CreateAndAttach("Go", []string{"other"}, "red", ref)
	if err != nil {
		t.Fatal(err)
	}
	if reused.ID != existing.ID || reused.Color != "blue" || !slices.Equal(reused.Keywords, []string{"golang"}) {
		t.Errorf("reused tag = %+v, want %+v", reused, existing)
	}
	if len(tags.List()) != 2 {
		t.Errorf("tags = %d, want 2", len(tags.List()))
	}
	post, err = st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(post.TagIDs, []int64{tag.ID, existing.ID}) {
		t.Errorf("tag ids = %v, want [%d %d]", post.TagIDs, tag.ID, existing.ID)
	}

	// A full post refuses the attach before a new tag is created.
	for range MaxTagsPerPost - len(post.TagIDs) {
		extra, err := tags.Create(fmt.Sprintf("T%d", len(tags.List())), nil, "blue")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdatePost(feed.ID, "a", func(post *store.Post) {
			post.TagIDs = append(post.TagIDs, extra.ID)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tags.CreateAndAttach("Fresh", nil, "", ref); err != ErrTagLimit {
		t.Errorf("create on a full post = %v, want ErrTagLimit", err)
	}
	if len(tags.List()) != MaxTagsPerPost { // 2 stored + 6 fillers, no orphan
		t.Errorf("tags = %d, want %d", len(tags.List()), MaxTagsPerPost)
	}
}

func TestTagsCreateBackfillsExistingPosts(t *testing.T) {
	tags, st, collector := newTagsWithEvents(t)

	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "rust 发布", PublishedAt: publishedAt(0)})

	// The stored post carries the tag as soon as the create returns: the
	// background backfill must not wait for the next start.
	rust, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the created tag to reach the stored posts", func() bool {
		post, err := st.Post(feed.ID, "a")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Equal(post.TagIDs, []int64{rust.ID})
	})

	// The change reaches the UI as one aggregate broadcast, next to the one
	// registry broadcast of the create itself.
	if changed := collector.lenOf(appevent.EventPostsChanged); changed != 1 ||
		collector.of(appevent.EventPostsChanged)[0].Posts.FeedID != AggregateFeedID {
		t.Errorf("posts.changed events = %+v, want one aggregate broadcast", collector.of(appevent.EventPostsChanged))
	}
	if collector.lenOf(appevent.EventTagsChanged) != 1 {
		t.Errorf("tags.changed events = %d, want 1", collector.lenOf(appevent.EventTagsChanged))
	}

	// The background run already did the work, so a backfill right after
	// finds nothing new and adds no broadcast.
	tagged, err := tags.Backfill()
	if err != nil {
		t.Fatal(err)
	}
	if tagged != 0 {
		t.Errorf("backfill after create tagged = %d, want 0", tagged)
	}
	if changed := collector.lenOf(appevent.EventPostsChanged); changed != 1 {
		t.Errorf("posts.changed events after the second backfill = %d, want 1", changed)
	}
}

func TestTagsCreateAndAttachReuseSkipsRescan(t *testing.T) {
	tags, st, collector := newTagsWithEvents(t)

	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "rust 发布", PublishedAt: publishedAt(0)})
	refA := PostRef{FeedID: feed.ID, GUID: "a"}

	rust, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	// The wait also proves the background backfill has finished, so every
	// change below is deterministic.
	waitFor(t, "the created tag to reach the stored posts", func() bool {
		post, err := st.Post(feed.ID, "a")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Equal(post.TagIDs, []int64{rust.ID})
	})

	// A post that arrived after the create: only a rescan would tag it.
	mergePost(t, st, feed.ID, store.Post{GUID: "b", Title: "rust 与 go", PublishedAt: publishedAt(time.Hour)})

	// A stored name attaches the tag as it is; its keywords were already
	// applied when it was created, so no second scan may run.
	reused, err := tags.CreateAndAttach("Rust", []string{"ignored"}, "red", refA)
	if err != nil {
		t.Fatal(err)
	}
	if reused.ID != rust.ID {
		t.Errorf("reused tag id = %d, want %d", reused.ID, rust.ID)
	}
	post, err := st.Post(feed.ID, "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != 0 {
		t.Errorf("late post tag ids after reuse = %v, want none", post.TagIDs)
	}
	if backfills := aggregateBackfills(collector); backfills != 1 {
		t.Errorf("aggregate posts.changed events after reuse = %d, want only the create backfill", backfills)
	}

	// A new name through the same entry point still backfills: the
	// selection flow carries the same whole-archive promise.
	goTag, err := tags.CreateAndAttach("Go", []string{"go"}, "blue", refA)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the new tag to reach the late posts", func() bool {
		post, err := st.Post(feed.ID, "b")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(post.TagIDs, goTag.ID)
	})
	if backfills := aggregateBackfills(collector); backfills != 2 {
		t.Errorf("aggregate posts.changed events after the new name = %d, want one per tag", backfills)
	}
}

func TestTagsBackfillIsIdempotent(t *testing.T) {
	st := openStore(t)
	collector := &eventCollector{}
	tags := NewTagsWithHub(st, appevent.NewHub(nil, collector.record), nil)

	// The tags are added through the store so the backfill under test is the
	// only scanner running: a Create would start its own background backfill
	// and race the one this test drives by hand.
	rust, err := st.AddTag(store.Tag{Name: "Rust", Color: "red", Keywords: []string{"rust"}})
	if err != nil {
		t.Fatal(err)
	}
	goTag, err := st.AddTag(store.Tag{Name: "Go", Color: "blue", Keywords: []string{"go"}})
	if err != nil {
		t.Fatal(err)
	}

	first, err := st.AddFeed(store.Feed{URL: "https://example.com/first", Title: "一"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, first.ID, store.Post{GUID: "a", Title: "rust 发布", PublishedAt: publishedAt(time.Hour)})
	mergePost(t, st, first.ID, store.Post{GUID: "b", Title: "go 发布", PublishedAt: publishedAt(0)})
	second, err := st.AddFeed(store.Feed{URL: "https://example.com/second", Title: "二"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, second.ID, store.Post{GUID: "c", Title: "rust 与 go", PublishedAt: publishedAt(0)})

	// The user attached Go to "a" by hand before the backfill ran.
	if _, err := st.UpdatePost(first.ID, "a", func(post *store.Post) {
		post.TagIDs = []int64{goTag.ID}
	}); err != nil {
		t.Fatal(err)
	}

	tagged, err := tags.Backfill()
	if err != nil {
		t.Fatal(err)
	}
	if tagged != 3 {
		t.Errorf("tagged = %d, want 3", tagged)
	}
	want := map[string][]int64{
		"a": {goTag.ID, rust.ID}, // the manual tag keeps its place
		"b": {goTag.ID},
		"c": {rust.ID, goTag.ID},
	}
	for _, feed := range []store.Feed{first, second} {
		posts, err := st.Posts(feed.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, post := range posts {
			if !slices.Equal(post.TagIDs, want[post.GUID]) {
				t.Errorf("post %s tag ids = %v, want %v", post.GUID, post.TagIDs, want[post.GUID])
			}
		}
	}

	// Running it again finds nothing new and leaves the posts as they were.
	tagged, err = tags.Backfill()
	if err != nil {
		t.Fatal(err)
	}
	if tagged != 0 {
		t.Errorf("second backfill tagged = %d, want 0", tagged)
	}
	postsChanged := collector.of(appevent.EventPostsChanged)
	if len(postsChanged) != 1 || postsChanged[0].Posts.FeedID != AggregateFeedID {
		t.Errorf("posts.changed events = %+v, want one aggregate broadcast", postsChanged)
	}
}

func TestMergeAutoTagsPosts(t *testing.T) {
	st := openStore(t)
	collector := &eventCollector{}
	tags := NewTagsWithHub(st, appevent.NewHub(nil, collector.record), nil)
	rust, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	manual, err := tags.Create("手工", []string{"never matched"}, "blue")
	if err != nil {
		t.Fatal(err)
	}

	var body atomic.Value
	body.Store(feedXML(
		itemXML("a", "Rust 1.0 发布"),
		itemXML("b", "旧闻"),
	))
	var version atomic.Value
	version.Store(`"v1"`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == version.Load().(string) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", version.Load().(string))
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	defer server.Close()

	feeds := NewFeedsWithHub(st, appevent.NewHub(nil, collector.record), nil)
	feed, err := feeds.Add(context.Background(), "", server.URL, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	post, err := st.Post(feed.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(post.TagIDs, []int64{rust.ID}) {
		t.Errorf("auto tag ids = %v, want [%d]", post.TagIDs, rust.ID)
	}

	// The user attaches a tag by hand; refreshes must keep it.
	if _, err := st.UpdatePost(feed.ID, "a", func(post *store.Post) {
		post.TagIDs = append(post.TagIDs, manual.ID)
	}); err != nil {
		t.Fatal(err)
	}

	body.Store(feedXML(
		itemXML("a", "Rust 1.0 发布"),
		itemXML("b", "旧闻"),
		itemXML("c", "rust 又更新了"),
	))
	version.Store(`"v2"`)

	before := collector.lenOf(appevent.EventPostsChanged)
	if _, err := feeds.Refresh(context.Background(), feed.ID); err != nil {
		t.Fatal(err)
	}
	// The merged feed announced its change once, not once per tagged post.
	if got := collector.lenOf(appevent.EventPostsChanged); got != before+1 {
		t.Errorf("posts.changed events after refresh = %d, want %d", got, before+1)
	}

	posts, err := st.Posts(feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	byGUID := make(map[string][]int64, len(posts))
	for _, post := range posts {
		byGUID[post.GUID] = post.TagIDs
	}
	if got := byGUID["a"]; !slices.Equal(got, []int64{rust.ID, manual.ID}) {
		t.Errorf("post a tag ids = %v, want [%d %d]", got, rust.ID, manual.ID)
	}
	if got := byGUID["b"]; len(got) != 0 {
		t.Errorf("post b tag ids = %v, want none", got)
	}
	if got := byGUID["c"]; !slices.Equal(got, []int64{rust.ID}) {
		t.Errorf("post c tag ids = %v, want [%d]", got, rust.ID)
	}
}

func TestPostsListFiltersByTag(t *testing.T) {
	tags, st, _ := newTagsWithEvents(t)

	tag, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "p0", Title: "一", PublishedAt: publishedAt(time.Hour)})
	mergePost(t, st, feed.ID, store.Post{GUID: "p1", Title: "二", PublishedAt: publishedAt(2 * time.Hour)})
	mergePost(t, st, feed.ID, store.Post{GUID: "p2", Title: "三", PublishedAt: publishedAt(3 * time.Hour)})
	for _, guid := range []string{"p0", "p2"} {
		if err := tags.Attach(PostRef{FeedID: feed.ID, GUID: guid}, tag.ID); err != nil {
			t.Fatal(err)
		}
	}
	posts := NewPosts(st)

	page, err := posts.List(PostQuery{FeedID: feed.ID, TagID: tag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"p2", "p0"}; !slices.Equal(guidsOf(page.Posts), want) {
		t.Errorf("tagged feed page = %v, want %v", guidsOf(page.Posts), want)
	}

	page, err = posts.List(PostQuery{FeedID: AggregateFeedID, TagID: tag.ID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 {
		t.Errorf("tagged aggregate total = %d, want 2", page.Total)
	}

	// The tag filter composes with the unread filter and counts only the
	// tagged posts.
	if err := posts.MarkRead(feed.ID, "p0", true); err != nil {
		t.Fatal(err)
	}
	page, err = posts.List(PostQuery{FeedID: feed.ID, TagID: tag.ID, UnreadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Unread != 1 || page.Posts[0].GUID != "p2" {
		t.Errorf("tagged unread page = %+v", page)
	}

	page, err = posts.List(PostQuery{FeedID: feed.ID})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 {
		t.Errorf("unfiltered total = %d, want 3", page.Total)
	}
	page, err = posts.List(PostQuery{FeedID: feed.ID, TagID: 999})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 0 || len(page.Posts) != 0 {
		t.Errorf("unknown tag page = %+v", page)
	}
}

func TestTagsBroadcastsRegistryChanges(t *testing.T) {
	tags, _, collector := newTagsWithEvents(t)

	tag, err := tags.Create("Go", []string{"golang"}, "blue")
	if err != nil {
		t.Fatal(err)
	}
	if changed := collector.of(appevent.EventTagsChanged); len(changed) != 1 ||
		len(changed[0].Tags.Tags) != 1 || changed[0].Tags.Tags[0].Name != "Go" {
		t.Fatalf("create broadcast = %+v", collector.of(appevent.EventTagsChanged))
	}

	if err := tags.UpdateColor(tag.ID, "red"); err != nil {
		t.Fatal(err)
	}
	if changed := collector.of(appevent.EventTagsChanged); len(changed) != 2 ||
		changed[1].Tags.Tags[0].Color != "red" {
		t.Fatalf("color broadcast = %+v", collector.of(appevent.EventTagsChanged))
	}

	if err := tags.Delete(tag.ID); err != nil {
		t.Fatal(err)
	}
	changed := collector.of(appevent.EventTagsChanged)
	if len(changed) != 3 || len(changed[2].Tags.Tags) != 0 {
		t.Fatalf("delete broadcast = %+v", changed)
	}
}

// newQueuedTags serves st through a started task queue and records every
// broadcast the hub publishes.
func newQueuedTags(t *testing.T) (*Tags, *store.Store, *eventCollector, *task.Queue) {
	t.Helper()
	st := openStore(t)
	collector := &eventCollector{}
	hub := appevent.NewHub(nil, collector.record)
	queue := task.NewQueue(hub)
	tags := NewTagsWithHub(st, hub, queue)
	queue.Run()
	t.Cleanup(queue.Close)
	return tags, st, collector, queue
}

// backfillStarts counts how often the tag backfill task started.
func backfillStarts(c *eventCollector) int {
	n := 0
	for _, e := range c.of(appevent.EventTaskStarted) {
		if e.Task != nil && e.Task.Key == tagBackfillTaskKey {
			n++
		}
	}
	return n
}

func TestTagsCreateQueuesTheBackfillTask(t *testing.T) {
	tags, st, collector, _ := newQueuedTags(t)

	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "rust 发布", PublishedAt: publishedAt(0)})

	rust, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}

	// The queued backfill reaches the stored posts without any caller
	// waiting on it.
	waitFor(t, "the created tag to reach the stored posts", func() bool {
		post, err := st.Post(feed.ID, "a")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Equal(post.TagIDs, []int64{rust.ID})
	})

	// The task carries the backfill identity with an indeterminate total,
	// so the status bar shows its label with an indeterminate progress bar.
	started := collector.of(appevent.EventTaskStarted)
	if len(started) != 1 || started[0].Task == nil ||
		started[0].Task.Key != tagBackfillTaskKey ||
		started[0].Task.Label != tagBackfillTaskLabel ||
		started[0].Task.Total != 0 {
		t.Fatalf("task started = %+v; want one indeterminate %q task", started, tagBackfillTaskKey)
	}
	finished := collector.of(appevent.EventTaskFinished)
	if len(finished) != 1 || finished[0].Task == nil ||
		finished[0].Task.Key != tagBackfillTaskKey || finished[0].Task.Err != "" {
		t.Fatalf("task finished = %+v; want a clean %q run", finished, tagBackfillTaskKey)
	}
}

// TestTagsQueuedBackfillMergesWhilePending pins the merge-drops-submissions
// tradeoff: a create during a pending backfill is absorbed, and the scan
// still covers both tags because it reads the registry when it starts. A
// create after the scan began is the accepted gap the task comments describe.
func TestTagsQueuedBackfillMergesWhilePending(t *testing.T) {
	tags, st, collector, queue := newQueuedTags(t)

	feed, err := st.AddFeed(store.Feed{URL: "https://example.com/feed", Title: "源"})
	if err != nil {
		t.Fatal(err)
	}
	mergePost(t, st, feed.ID, store.Post{GUID: "a", Title: "rust 与 go", PublishedAt: publishedAt(0)})

	// Occupy the consumer so the backfill stays pending while the second
	// create lands.
	holderStarted := make(chan struct{})
	release := make(chan struct{})
	queue.Submit(task.Task{Key: "long", Label: "long", Run: func(context.Context, func(int)) error {
		close(holderStarted)
		<-release
		return nil
	}})
	<-holderStarted

	rust, err := tags.Create("Rust", []string{"rust"}, "red")
	if err != nil {
		t.Fatal(err)
	}
	goTag, err := tags.Create("Go", []string{"go"}, "blue")
	if err != nil {
		t.Fatal(err)
	}
	if backfillStarts(collector) != 0 {
		t.Fatal("the backfill started while the queue was busy")
	}

	close(release)
	waitFor(t, "both tags to reach the stored posts", func() bool {
		post, err := st.Post(feed.ID, "a")
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(post.TagIDs, rust.ID) && slices.Contains(post.TagIDs, goTag.ID)
	})
	if backfillStarts(collector) != 1 {
		t.Fatalf("tag-backfill starts = %d; want the merged pair to run once", backfillStarts(collector))
	}
}
