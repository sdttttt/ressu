package service

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	appevent "github.com/sdttttt/ressu/core/internal/event"
	"github.com/sdttttt/ressu/core/internal/logging"
	"github.com/sdttttt/ressu/core/internal/store"
	"github.com/sdttttt/ressu/core/internal/task"
)

// ErrTagLimit reports an attach that would push a post past the tags it may
// carry.
var ErrTagLimit = errors.New("the post already carries the maximum number of tags")

// tagBackfillTaskKey is the queue key of the whole-archive tag backfill.
// Submissions while one is pending or running merge into it and are dropped,
// so a refresh batch or a burst of tag creations stacks at most one scan.
const tagBackfillTaskKey = "tag-backfill"

// tagBackfillTaskLabel names the tag backfill in the status bar. The task
// has no total, so the bar shows the label with an indeterminate progress
// bar only.
const tagBackfillTaskLabel = "匹配文章标签"

// PostRef identifies one stored post across feeds.
type PostRef struct {
	FeedID int64  `json:"feedId"`
	GUID   string `json:"guid"`
}

// Tags is the tag service the frontend calls.
type Tags struct {
	store *store.Store
	hub   *appevent.Hub
	queue *task.Queue
}

// NewTags serves the tags of st.
func NewTags(st *store.Store) *Tags {
	return NewTagsWithHub(st, nil, nil)
}

// NewTagsWithHub serves tags, publishes changes through hub, and queues the
// backfills on queue. A nil queue keeps the bare-goroutine backfill of the
// queue-less constructors; a nil hub only skips the broadcasts.
func NewTagsWithHub(st *store.Store, hub *appevent.Hub, queue *task.Queue) *Tags {
	return &Tags{store: st, hub: hub, queue: queue}
}

// List returns every tag in creation order.
func (t *Tags) List() []store.Tag {
	return t.store.Tags()
}

// Tag returns the stored tag with the id.
func (t *Tags) Tag(id int64) (store.Tag, error) {
	for _, tag := range t.store.Tags() {
		if tag.ID == id {
			return tag, nil
		}
	}
	return store.Tag{}, store.ErrNotFound
}

// Create stores a new tag and returns it with its ID. The name must be
// unique; CreateAndAttach is the only caller that reuses one. An empty color
// picks a palette color from the name. The keywords are fixed once the tag
// is stored: entries are trimmed, and blank and repeated entries are dropped.
// Once stored, the existing posts are matched against the keywords by a
// queued backfill, so the tag covers the whole archive as soon as it exists
// without holding the create; the startup backfill only covers the tags of
// earlier runs. A backfill already queued or running absorbs the request:
// its scan starts after the create and reads the full registry, so the new
// tag is covered unless the scan had already begun, in which case the next
// trigger or the next start catches up.
func (t *Tags) Create(name string, keywords []string, color string) (store.Tag, error) {
	name = strings.TrimSpace(name)
	tag, err := t.store.AddTag(store.Tag{
		Name:     name,
		Color:    resolveColor(name, color),
		Keywords: normalizeKeywords(keywords),
	})
	if err != nil {
		slog.Warn("tag create failed",
			"operation", "tags.create", "error", err)
		return store.Tag{}, err
	}
	t.broadcastTags()
	t.EnqueueBackfill()
	return tag, nil
}

// EnqueueBackfill queues a whole-archive tag backfill behind the running and
// pending tasks, so a startup refresh runs before the tags catch up. While a
// backfill is pending or running the submission merges into it and is
// dropped: the merge keeps one scan per trigger burst, and a scan that
// started before the newest tag only misses it until the next trigger or
// the next start, because the backfill is additive and idempotent.
func (t *Tags) EnqueueBackfill() {
	if t.queue == nil {
		go func() {
			if _, err := t.Backfill(); err != nil {
				slog.Warn("tag backfill failed",
					"operation", "tags.backfill", "error", err)
			}
		}()
		return
	}
	t.queue.Submit(newTagBackfillTask(t.store, t.hub))
}

// resolveColor keeps an explicit color; an empty one picks a palette color
// from the tag name.
func resolveColor(name, color string) string {
	if color = strings.TrimSpace(color); color != "" {
		return color
	}
	return PaletteColorFor(name)
}

// normalizeKeywords trims every keyword and drops the blank and repeated
// ones, keeping the first occurrence of each.
func normalizeKeywords(keywords []string) []string {
	var kept []string
	for _, keyword := range keywords {
		keyword = strings.TrimSpace(keyword)
		if keyword == "" || slices.Contains(kept, keyword) {
			continue
		}
		kept = append(kept, keyword)
	}
	return kept
}

// UpdateColor replaces the palette color of a tag.
func (t *Tags) UpdateColor(id int64, color string) error {
	if err := t.store.UpdateTagColor(id, color); err != nil {
		slog.Warn("tag color update failed",
			"operation", "tags.updateColor", "tagId", id, "error", err)
		return err
	}
	t.broadcastTags()
	return nil
}

// Delete removes a tag from the registry and from every post that carries
// it. The removal cannot be undone.
func (t *Tags) Delete(id int64) error {
	if err := t.store.DeleteTag(id); err != nil {
		slog.Warn("tag delete failed",
			"operation", "tags.delete", "tagId", id, "error", err)
		return err
	}
	t.broadcastTags()
	if t.hub != nil {
		// Every post that carried the tag lost it, so the unread counts and
		// the tagged lists follow through the feed snapshot.
		t.hub.FeedsChanged(feedsSnapshot(t.store))
	}
	return nil
}

// Attach adds a tag to one post. Attaching a tag the post already carries
// keeps the post as it is, and a full post refuses the attach.
func (t *Tags) Attach(ref PostRef, tagID int64) error {
	if !t.tagExists(tagID) {
		return store.ErrNotFound
	}
	post, err := t.store.Post(ref.FeedID, ref.GUID)
	if err != nil {
		slog.Warn("tag post lookup failed",
			"operation", "tags.attach", "feedId", ref.FeedID, "error", err)
		return err
	}
	if slices.Contains(post.TagIDs, tagID) {
		return nil
	}
	if len(post.TagIDs) >= MaxTagsPerPost {
		return ErrTagLimit
	}
	updated, err := t.store.UpdatePost(ref.FeedID, ref.GUID, func(post *store.Post) {
		post.TagIDs = append(post.TagIDs, tagID)
	})
	if err != nil {
		slog.Warn("tag attach failed",
			"operation", "tags.attach", "feedId", ref.FeedID, "error", err)
		return err
	}
	t.broadcastPost(updated)
	return nil
}

// Detach removes a tag from one post. Detaching a tag the post does not
// carry keeps the post as it is.
func (t *Tags) Detach(ref PostRef, tagID int64) error {
	post, err := t.store.Post(ref.FeedID, ref.GUID)
	if err != nil {
		slog.Warn("tag post lookup failed",
			"operation", "tags.detach", "feedId", ref.FeedID, "error", err)
		return err
	}
	if !slices.Contains(post.TagIDs, tagID) {
		return nil
	}
	updated, err := t.store.UpdatePost(ref.FeedID, ref.GUID, func(post *store.Post) {
		post.TagIDs = slices.DeleteFunc(post.TagIDs, func(id int64) bool { return id == tagID })
	})
	if err != nil {
		slog.Warn("tag detach failed",
			"operation", "tags.detach", "feedId", ref.FeedID, "error", err)
		return err
	}
	t.broadcastPost(updated)
	return nil
}

// CreateAndAttach creates a tag and attaches it to one post, for the
// selection-based creation flow. A stored tag with the same name is attached
// instead of creating a new one. The post must have room for one more tag;
// the check runs before the tag is created, so a full post never leaves a
// new tag behind.
func (t *Tags) CreateAndAttach(name string, keywords []string, color string, ref PostRef) (store.Tag, error) {
	post, err := t.store.Post(ref.FeedID, ref.GUID)
	if err != nil {
		slog.Warn("tag post lookup failed",
			"operation", "tags.createAndAttach", "feedId", ref.FeedID, "error", err)
		return store.Tag{}, err
	}
	if len(post.TagIDs) >= MaxTagsPerPost {
		return store.Tag{}, ErrTagLimit
	}

	name = strings.TrimSpace(name)
	tag, found := t.byName(name)
	if !found {
		if tag, err = t.Create(name, keywords, color); err != nil {
			return store.Tag{}, err
		}
	}
	if err := t.Attach(ref, tag.ID); err != nil {
		return store.Tag{}, err
	}
	return tag, nil
}

// Backfill matches every stored post against the tag keywords once and
// appends the hits to the tags the posts already carry. Running it again
// finds nothing new: it is additive and idempotent. It reports how many
// posts gained a tag, and the change is broadcast once.
func (t *Tags) Backfill() (int, error) {
	return backfillTags(t.store, t.hub)
}

// newTagBackfillTask builds the background task that matches every stored
// post against the tag keywords. The merge semantics of the queue collapse
// repeated submissions into one scan; a scan that already started works on
// the tag registry it read at its start, so a tag created mid-scan is only
// matched by the next trigger or the next startup backfill. That gap is
// accepted for now: wiring a re-check after every finished backfill costs
// more state than the missed tags of an additive, idempotent scan justify.
func newTagBackfillTask(st *store.Store, hub *appevent.Hub) task.Task {
	return task.Task{
		Key:   tagBackfillTaskKey,
		Label: tagBackfillTaskLabel,
		Run: func(_ context.Context, _ func(int)) error {
			_, err := backfillTags(st, hub)
			return err
		},
	}
}

// backfillTags is the whole-archive scan behind Tags.Backfill and the
// tag-backfill task: it appends the keyword hits of every stored post and
// broadcasts one aggregate change when something moved.
func backfillTags(st *store.Store, hub *appevent.Hub) (int, error) {
	tags := st.Tags()
	if len(tags) == 0 {
		return 0, nil
	}
	tagged := 0
	for _, feed := range st.Feeds() {
		changed, err := tagFeed(st, tags, feed.ID)
		if err != nil {
			slog.Error("tag backfill failed",
				"operation", "tags.backfill", "feedId", feed.ID, "error", err)
			return tagged, err
		}
		tagged += changed
	}
	if tagged > 0 && hub != nil {
		hub.PostsChanged(appevent.PostsChanged{FeedID: AggregateFeedID})
	}
	logging.Debug("tag backfill finished",
		"operation", "tags.backfill", "tagged", tagged)
	return tagged, nil
}

// tagExists reports whether the registry holds the tag.
func (t *Tags) tagExists(tagID int64) bool {
	for _, tag := range t.store.Tags() {
		if tag.ID == tagID {
			return true
		}
	}
	return false
}

// byName returns the stored tag with the given name.
func (t *Tags) byName(name string) (store.Tag, bool) {
	for _, tag := range t.store.Tags() {
		if tag.Name == name {
			return tag, true
		}
	}
	return store.Tag{}, false
}

// broadcastTags publishes the complete tag registry.
func (t *Tags) broadcastTags() {
	if t.hub != nil {
		t.hub.TagsChanged(t.store.Tags())
	}
}

// broadcastPost publishes one post whose tags or flags changed. The tagged
// lists and the per-tag unread counts follow the change, so the posts
// version and the feed snapshot refresh alongside the post itself.
func (t *Tags) broadcastPost(post store.Post) {
	if t.hub == nil {
		return
	}
	t.hub.PostUpdated(post.ToSummary())
	t.hub.PostsChanged(appevent.PostsChanged{FeedID: post.FeedID})
	t.hub.FeedsChanged(feedsSnapshot(t.store))
}

// tagFeed matches every stored post of a feed against the tag keywords and
// appends the ids of the tags the posts do not carry yet. It reports how
// many posts changed. Tags the user attached are never removed, and nothing
// is broadcast here: merge callers bundle the change into their own event.
func tagFeed(st *store.Store, tags []store.Tag, feedID int64) (int, error) {
	posts, err := st.Posts(feedID)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, post := range posts {
		merged := mergeTagIDs(post.TagIDs, MatchTags(tags, post.Title, post.Summary))
		if slices.Equal(merged, post.TagIDs) {
			continue
		}
		if _, err := st.UpdatePost(feedID, post.GUID, func(post *store.Post) {
			post.TagIDs = merged
		}); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
