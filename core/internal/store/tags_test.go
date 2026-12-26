package store

import (
	"errors"
	"slices"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// addTag adds a valid tag and fails the test when it is rejected.
func addTag(t *testing.T, s *Store, name, color string, keywords ...string) Tag {
	t.Helper()
	tag, err := s.AddTag(Tag{Name: name, Color: color, Keywords: keywords})
	if err != nil {
		t.Fatal(err)
	}
	return tag
}

// mergePosts adds n posts to a feed, newest last.
func mergePosts(t *testing.T, s *Store, feedID int64, n int) {
	t.Helper()
	if _, err := s.MergePosts(feedID, numberedPosts(n)); err != nil {
		t.Fatal(err)
	}
}

// tagPost attaches tag ids to one stored post.
func tagPost(t *testing.T, s *Store, feedID int64, guid string, ids ...int64) {
	t.Helper()
	if _, err := s.UpdatePost(feedID, guid, func(post *Post) {
		post.TagIDs = append(post.TagIDs, ids...)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAddTagAssignsIDsInCreationOrder(t *testing.T) {
	s := openTemp(t)

	first := addTag(t, s, "Rust", "red", "rust", "rustlang")
	if first.ID != 1 {
		t.Errorf("first id = %d, want 1", first.ID)
	}
	if first.CreatedAt.IsZero() {
		t.Error("CreatedAt was left zero")
	}
	if !slices.Equal(first.Keywords, []string{"rust", "rustlang"}) {
		t.Errorf("keywords = %v", first.Keywords)
	}

	second := addTag(t, s, "Go", "blue")
	if second.ID != 2 {
		t.Errorf("second id = %d, want 2", second.ID)
	}

	tags := s.Tags()
	if len(tags) != 2 || tags[0].Name != "Rust" || tags[1].Name != "Go" {
		t.Fatalf("tags = %+v, want Rust then Go", tags)
	}

	// The registry must not share memory with the returned tags.
	tags[0].Keywords[0] = "mutated"
	tags[0].Name = "mutated"
	if got := s.Tags()[0].Keywords; !slices.Equal(got, []string{"rust", "rustlang"}) {
		t.Errorf("keywords after caller mutation = %v", got)
	}
	if got := s.Tags()[0].Name; got != "Rust" {
		t.Errorf("name after caller mutation = %q", got)
	}

	// A tag without keywords keeps them empty, not nil-shared.
	if _, err := s.AddTag(Tag{Name: "Later", Color: "green", Keywords: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Tags()[2].Keywords, []string{"x"}) {
		t.Errorf("third tag keywords = %v", s.Tags()[2].Keywords)
	}
}

func TestAddTagRejectsInvalidNames(t *testing.T) {
	s := openTemp(t)
	addTag(t, s, "Rust", "red")

	if _, err := s.AddTag(Tag{Name: "", Color: "red"}); !errors.Is(err, ErrTagInvalid) {
		t.Errorf("empty name error = %v", err)
	}
	if _, err := s.AddTag(Tag{Name: "   ", Color: "red"}); !errors.Is(err, ErrTagInvalid) {
		t.Errorf("blank name error = %v", err)
	}
	if _, err := s.AddTag(Tag{Name: "News", Color: ""}); !errors.Is(err, ErrTagInvalid) {
		t.Errorf("empty color error = %v", err)
	}
	if _, err := s.AddTag(Tag{Name: "Rust", Color: "blue"}); !errors.Is(err, ErrTagDuplicate) {
		t.Errorf("duplicate error = %v", err)
	}
	// The name is compared trimmed, so padding cannot dodge the check.
	if _, err := s.AddTag(Tag{Name: "  Rust ", Color: "blue"}); !errors.Is(err, ErrTagDuplicate) {
		t.Errorf("padded duplicate error = %v", err)
	}
	if len(s.Tags()) != 1 {
		t.Errorf("tags = %d, want the one original", len(s.Tags()))
	}
}

func TestUpdateTagColor(t *testing.T) {
	s := openTemp(t)
	tag := addTag(t, s, "Rust", "red", "rust")

	if err := s.UpdateTagColor(tag.ID, "amber"); err != nil {
		t.Fatal(err)
	}
	got := s.Tags()
	if len(got) != 1 || got[0].Color != "amber" {
		t.Fatalf("tags = %+v, want the amber Rust", got)
	}
	// The name and the keywords are locked at creation.
	if got[0].Name != "Rust" || !slices.Equal(got[0].Keywords, []string{"rust"}) {
		t.Errorf("locked fields = %+v", got[0])
	}

	if err := s.UpdateTagColor(tag.ID, ""); !errors.Is(err, ErrTagInvalid) {
		t.Errorf("empty color error = %v", err)
	}
	if err := s.UpdateTagColor(9999, "red"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown tag error = %v", err)
	}
	if got := s.Tags()[0].Color; got != "amber" {
		t.Errorf("color after failed updates = %q, want amber", got)
	}
}

func TestTagsSurviveReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	created := addTag(t, s, "周记", "teal", "weekly", "journal")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	tags := reopened.Tags()
	if len(tags) != 1 {
		t.Fatalf("tags = %+v", tags)
	}
	got := tags[0]
	if got.ID != created.ID || got.Name != created.Name || got.Color != created.Color {
		t.Errorf("tag = %+v, want %+v", got, created)
	}
	if !slices.Equal(got.Keywords, []string{"weekly", "journal"}) {
		t.Errorf("keywords = %v", got.Keywords)
	}
	if !got.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("created at = %s, want %s", got.CreatedAt, created.CreatedAt)
	}

	// A tag added after the reopen continues the id sequence.
	if next := addTag(t, reopened, "Go", "blue"); next.ID != created.ID+1 {
		t.Errorf("next id = %d, want %d", next.ID, created.ID+1)
	}
}

func TestDeleteTagClearsEveryPost(t *testing.T) {
	s := openTemp(t)
	a, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFeed(Feed{URL: "https://b.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, a.ID, 3)
	mergePosts(t, s, b.ID, 2)

	tag := addTag(t, s, "Rust", "red")
	other := addTag(t, s, "Go", "blue")
	// The same tag hangs on posts of both feeds; one post carries two tags.
	tagPost(t, s, a.ID, "post-0", tag.ID, other.ID)
	tagPost(t, s, a.ID, "post-2", tag.ID)
	tagPost(t, s, b.ID, "post-1", tag.ID)

	if err := s.DeleteTag(tag.ID); err != nil {
		t.Fatal(err)
	}

	// The tag is gone from the registry...
	if got := s.Tags(); len(got) != 1 || got[0].ID != other.ID {
		t.Fatalf("tags = %+v, want only Go", got)
	}
	// ...and from every post, while the other tags survive.
	for _, feed := range []int64{a.ID, b.ID} {
		posts, err := s.Posts(feed)
		if err != nil {
			t.Fatal(err)
		}
		for _, post := range posts {
			if slices.Contains(post.TagIDs, tag.ID) {
				t.Errorf("%s of feed %d still carries the deleted tag: %v", post.GUID, feed, post.TagIDs)
			}
		}
	}
	first, err := s.Post(a.ID, "post-0")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first.TagIDs, []int64{other.ID}) {
		t.Errorf("post-0 tags = %v, want only Go", first.TagIDs)
	}
	if got := first.Tags; len(got) != 1 || got[0].Name != "Go" {
		t.Errorf("post-0 resolved tags = %+v, want Go", got)
	}

	if err := s.DeleteTag(tag.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete error = %v", err)
	}
}

func TestToSummaryResolvesTags(t *testing.T) {
	s := openTemp(t)
	feed, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, feed.ID, 2)

	rust := addTag(t, s, "Rust", "red")
	go_ := addTag(t, s, "Go", "blue")
	tagPost(t, s, feed.ID, "post-0", rust.ID, go_.ID, 999) // 999 is an orphan
	tagPost(t, s, feed.ID, "post-1", rust.ID)

	skims, err := s.PostSkims(feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(skims) != 2 {
		t.Fatalf("skims = %d", len(skims))
	}
	tagged := skims[0] // post-1, newest
	if tagged.GUID != "post-1" || !slices.Equal(tagged.TagIDs, []int64{rust.ID}) {
		t.Fatalf("newest skim = %+v", tagged)
	}
	want := []TagRef{{ID: rust.ID, Name: "Rust", Color: "red"}}
	if !slices.Equal(tagged.Tags, want) {
		t.Errorf("resolved tags = %+v, want %+v", tagged.Tags, want)
	}
	if !slices.Equal(tagged.ToSummary().Tags, want) {
		t.Errorf("summary tags = %+v, want %+v", tagged.ToSummary().Tags, want)
	}

	both := skims[1] // post-0
	if both.GUID != "post-0" {
		t.Fatalf("oldest skim = %+v", both)
	}
	// The orphan id is dropped, the real ones resolve in registry order.
	wantBoth := []TagRef{
		{ID: rust.ID, Name: "Rust", Color: "red"},
		{ID: go_.ID, Name: "Go", Color: "blue"},
	}
	if !slices.Equal(both.Tags, wantBoth) {
		t.Errorf("resolved tags = %+v, want %+v", both.Tags, wantBoth)
	}
	if !slices.Equal(both.ToSummary().Tags, wantBoth) {
		t.Errorf("summary tags = %+v, want %+v", both.ToSummary().Tags, wantBoth)
	}

	// The same resolution applies to the full post and its summary.
	post, err := s.Post(feed.ID, "post-0")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(post.Tags, wantBoth) {
		t.Errorf("post tags = %+v, want %+v", post.Tags, wantBoth)
	}
	if !slices.Equal(post.ToSummary().Tags, wantBoth) {
		t.Errorf("post summary tags = %+v, want %+v", post.ToSummary().Tags, wantBoth)
	}
}

func TestMergePostsKeepsTagIDs(t *testing.T) {
	s := openTemp(t)
	feed, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, feed.ID, 3)
	rust := addTag(t, s, "Rust", "red")
	tagPost(t, s, feed.ID, "post-1", rust.ID)

	// post-1 arrives again from the feed with a changed title; the tagging
	// must survive like the read and starred flags do.
	if _, err := s.MergePosts(feed.ID, numberedPosts(4)); err != nil {
		t.Fatal(err)
	}

	posts, err := s.Posts(feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 4 {
		t.Fatalf("posts = %d", len(posts))
	}
	for _, post := range posts {
		want := post.GUID == "post-1"
		if slices.Contains(post.TagIDs, rust.ID) != want {
			t.Errorf("%s tags = %v, want tagged=%v", post.GUID, post.TagIDs, want)
		}
	}

	skims, err := s.PostSkims(feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, skim := range skims {
		if skim.GUID != "post-1" {
			continue
		}
		want := []TagRef{{ID: rust.ID, Name: "Rust", Color: "red"}}
		if !slices.Equal(skim.Tags, want) {
			t.Errorf("skim tags after merge = %+v, want %+v", skim.Tags, want)
		}
	}
}

func TestUpdatePostSetsTagIDs(t *testing.T) {
	s := openTemp(t)
	feed, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, feed.ID, 1)
	tag := addTag(t, s, "Rust", "red")

	updated, err := s.UpdatePost(feed.ID, "post-0", func(post *Post) {
		post.TagIDs = []int64{tag.ID}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(updated.TagIDs, []int64{tag.ID}) {
		t.Errorf("updated tags = %v", updated.TagIDs)
	}

	// The change persists and resolves through every read path.
	post, err := s.Post(feed.ID, "post-0")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.Tags) != 1 || post.Tags[0].Name != "Rust" {
		t.Errorf("post tags = %+v", post.Tags)
	}
	if _, err := s.UpdatePost(feed.ID, "post-0", func(post *Post) {
		post.TagIDs = nil
	}); err != nil {
		t.Fatal(err)
	}
	post, err = s.Post(feed.ID, "post-0")
	if err != nil {
		t.Fatal(err)
	}
	if len(post.TagIDs) != 0 || len(post.Tags) != 0 {
		t.Errorf("untagged post = %v %+v", post.TagIDs, post.Tags)
	}
}

func TestPostSkimsByTag(t *testing.T) {
	s := openTemp(t)
	a, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddFeed(Feed{URL: "https://b.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, a.ID, 4)
	mergePosts(t, s, b.ID, 2)
	rust := addTag(t, s, "Rust", "red")
	lonely := addTag(t, s, "空", "gray")
	tagPost(t, s, a.ID, "post-1", rust.ID)
	tagPost(t, s, a.ID, "post-3", rust.ID)
	tagPost(t, s, b.ID, "post-0", rust.ID)

	skims, err := s.PostSkimsByTag(a.ID, rust.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Only the tagged posts of feed a, newest first.
	got := make([]string, 0, len(skims))
	for _, skim := range skims {
		got = append(got, skim.GUID)
	}
	if !slices.Equal(got, []string{"post-3", "post-1"}) {
		t.Errorf("feed a guids = %v, want post-3 then post-1", got)
	}
	for _, skim := range skims {
		if len(skim.Tags) != 1 || skim.Tags[0].Name != "Rust" {
			t.Errorf("%s resolved tags = %+v", skim.GUID, skim.Tags)
		}
	}

	// The aggregate path reaches across the feeds, newest first.
	all, err := s.AllPostSkimsByTag(rust.ID)
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, skim := range all {
		got = append(got, skim.GUID)
	}
	if len(got) != 3 {
		t.Fatalf("aggregate guids = %v, want 3 tagged posts", got)
	}

	// A tag that nothing carries yields an empty list, and an unknown feed
	// yields none either.
	if got, err := s.PostSkimsByTag(a.ID, lonely.ID); err != nil || len(got) != 0 {
		t.Errorf("untagged filter = %v, %v; want empty", got, err)
	}
	if got, err := s.AllPostSkimsByTag(lonely.ID); err != nil || len(got) != 0 {
		t.Errorf("aggregate untagged filter = %v, %v; want empty", got, err)
	}
	if got, err := s.PostSkimsByTag(9999, rust.ID); err != nil || len(got) != 0 {
		t.Errorf("unknown feed filter = %v, %v; want empty", got, err)
	}
}

func TestMigrationCreatesTagsBucket(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	feed, err := s.AddFeed(Feed{URL: "https://a.example/feed"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, feed.ID, 2)

	// Simulate a v6 database: drop the bucket and downgrade the version.
	err = s.db.Update(func(tx *bolt.Tx) error {
		if err := tx.DeleteBucket([]byte(tagsBucket)); err != nil {
			return err
		}
		return put(tx.Bucket([]byte(settingsBucket)), []byte(schemaVersionKey), 6)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	err = reopened.db.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte(tagsBucket)) == nil {
			return errors.New("tags bucket is missing")
		}
		var version int
		_, err := get(tx.Bucket([]byte(settingsBucket)), []byte(schemaVersionKey), &version)
		if err != nil {
			return err
		}
		if version != currentSchemaVersion {
			t.Errorf("schema version = %d, want %d", version, currentSchemaVersion)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The data the v6 database held is untouched by the migration.
	feeds := reopened.Feeds()
	if len(feeds) != 1 || feeds[0].ID != feed.ID {
		t.Fatalf("feeds = %+v", feeds)
	}
	posts, err := reopened.Posts(feed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(posts) != 2 || posts[0].GUID != "post-1" || posts[1].GUID != "post-0" {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestMigrationPreservesTaggedData(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	feed, err := s.AddFeed(Feed{URL: "https://a.example/feed", Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	mergePosts(t, s, feed.ID, 2)
	rust := addTag(t, s, "Rust", "red", "rust")
	go_ := addTag(t, s, "Go", "blue")
	tagPost(t, s, feed.ID, "post-0", rust.ID, go_.ID)
	if _, err := s.UpdatePost(feed.ID, "post-0", func(post *Post) { post.Read = true }); err != nil {
		t.Fatal(err)
	}
	prefs := s.Prefs()
	prefs.Theme = ThemeDark
	if err := s.SetPrefs(prefs); err != nil {
		t.Fatal(err)
	}

	// Downgrade to a v6 marker while keeping every record: the migration
	// must be a no-op for data it does not touch.
	err = s.db.Update(func(tx *bolt.Tx) error {
		return put(tx.Bucket([]byte(settingsBucket)), []byte(schemaVersionKey), 6)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	tags := reopened.Tags()
	if len(tags) != 2 || tags[0].Name != "Rust" || tags[1].Name != "Go" {
		t.Fatalf("tags = %+v", tags)
	}
	if !slices.Equal(tags[0].Keywords, []string{"rust"}) || tags[0].Color != "red" {
		t.Errorf("Rust tag = %+v", tags[0])
	}

	post, err := reopened.Post(feed.ID, "post-0")
	if err != nil {
		t.Fatal(err)
	}
	if !post.Read {
		t.Error("post-0 lost its read flag")
	}
	if !slices.Equal(post.TagIDs, []int64{rust.ID, go_.ID}) {
		t.Errorf("post-0 tags = %v", post.TagIDs)
	}
	want := []TagRef{
		{ID: rust.ID, Name: "Rust", Color: "red"},
		{ID: go_.ID, Name: "Go", Color: "blue"},
	}
	if !slices.Equal(post.Tags, want) {
		t.Errorf("post-0 resolved tags = %+v, want %+v", post.Tags, want)
	}

	if got := reopened.Prefs().Theme; got != ThemeDark {
		t.Errorf("theme = %q, want dark", got)
	}

	// The migrated store keeps working: new tags join the registry normally.
	if next := addTag(t, reopened, "周记", "teal"); next.ID != go_.ID+1 {
		t.Errorf("next id after migration = %d, want %d", next.ID, go_.ID+1)
	}
}
