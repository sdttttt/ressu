package store

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

const (
	dbFileName       = "ressu.db"
	feedsBucket      = "feeds"
	postsBucket      = "posts"
	iconsBucket      = "icons"
	tombstonesBucket = "tombstones"
	tagsBucket       = "tags"
	settingsBucket   = "settings"
	prefsKey         = "prefs"
	feedOrderKey     = "feedOrder"
	schemaVersionKey = "schemaVersion"
	iconDataKey      = "data"
	iconMetaKey      = "meta"
)

// currentSchemaVersion marks the newest data layout and cleanup behavior.
const currentSchemaVersion = 7

// maxIconBytes bounds the raw image kept in the local cache.
const maxIconBytes = 256 << 10

// Errors of the store.
var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("this feed is already subscribed")
)

// Store keeps the subscriptions, the tags and the preferences in memory, and
// the posts of every feed in a bbolt database. Every method is safe for
// concurrent use.
type Store struct {
	db *bolt.DB

	mu    sync.Mutex
	feeds []Feed
	tags  []Tag
	prefs Prefs
}

// Open opens the database in dir, creating it with the default preferences
// when it is missing.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	db, err := bolt.Open(filepath.Join(dir, dbFileName), 0o600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, err
	}

	s := &Store{db: db, prefs: DefaultPrefs()}
	if err := db.Update(func(tx *bolt.Tx) error { return s.init(tx) }); err != nil {
		if closeErr := db.Close(); closeErr != nil {
			slog.Warn("database close failed after init error",
				"operation", "store.open",
				"error", closeErr,
			)
		}
		return nil, err
	}
	slog.Info("database opened",
		"operation", "store.open",
		"feeds", len(s.Feeds()),
	)
	return s, nil
}

// init creates the buckets, migrates the data, then loads the subscriptions
// and preferences.
func (s *Store) init(tx *bolt.Tx) error {
	feeds, err := tx.CreateBucketIfNotExists([]byte(feedsBucket))
	if err != nil {
		return err
	}
	if _, err := tx.CreateBucketIfNotExists([]byte(postsBucket)); err != nil {
		return err
	}
	if _, err := tx.CreateBucketIfNotExists([]byte(iconsBucket)); err != nil {
		return err
	}
	settings, err := tx.CreateBucketIfNotExists([]byte(settingsBucket))
	if err != nil {
		return err
	}

	if err := migrate(tx); err != nil {
		return err
	}

	if err := feeds.ForEach(func(_, value []byte) error {
		var f Feed
		if err := json.Unmarshal(value, &f); err != nil {
			return err
		}
		s.feeds = append(s.feeds, f)
		return nil
	}); err != nil {
		return err
	}

	// Load the tag registry into memory. Tag ids are encoded big-endian, so
	// the bucket iterates in creation order.
	tags := tx.Bucket([]byte(tagsBucket))
	if tags == nil {
		return errors.New("tags bucket is missing")
	}
	if err := tags.ForEach(func(_, value []byte) error {
		var t Tag
		if err := json.Unmarshal(value, &t); err != nil {
			return err
		}
		s.tags = append(s.tags, t)
		return nil
	}); err != nil {
		return err
	}

	// Derive every unread count from the stored posts. The counter cached in
	// each feed record is maintained in memory only; whatever sits on disk
	// is a snapshot that must never be trusted, so opening always heals it.
	for i := range s.feeds {
		posts, err := readPosts(tx, s.feeds[i].ID)
		if err != nil {
			return err
		}
		s.feeds[i].Unread = countUnread(posts)
		if err := put(feeds, feedKey(s.feeds[i].ID), s.feeds[i]); err != nil {
			return err
		}
	}

	order, err := readFeedOrder(settings)
	if err != nil {
		return err
	}
	s.orderFeeds(order)
	if err := putFeedOrder(settings, s.feeds); err != nil {
		return err
	}

	if _, err := get(settings, []byte(prefsKey), &s.prefs); err != nil {
		return err
	}
	s.prefs.Normalize()
	return put(settings, []byte(prefsKey), s.prefs)
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Dir returns the directory holding the database.
func (s *Store) Dir() string {
	return filepath.Dir(s.db.Path())
}

// DBSize returns the on-disk size of the database file in bytes.
func (s *Store) DBSize() (int64, error) {
	info, err := os.Stat(s.db.Path())
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// feedKey encodes a feed id: big-endian bytes keep the keys in id order.
func feedKey(id int64) []byte {
	var key [8]byte
	// IDs come from a monotonic in-process counter and never go negative, so
	// the int64/uint64 round trip cannot overflow.
	binary.BigEndian.PutUint64(key[:], uint64(id)) //nolint:gosec // G115
	return key[:]
}

func put(b *bolt.Bucket, key []byte, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return b.Put(key, data)
}

func get(b *bolt.Bucket, key []byte, v any) (found bool, err error) {
	data := b.Get(key)
	if data == nil {
		return false, nil
	}
	return true, json.Unmarshal(data, v)
}

// readFeedOrder loads the stored subscription order.
func readFeedOrder(settings *bolt.Bucket) ([]int64, error) {
	var order []int64
	_, err := get(settings, []byte(feedOrderKey), &order)
	return order, err
}

// putFeedOrder stores the order of feeds as their ids.
func putFeedOrder(settings *bolt.Bucket, feeds []Feed) error {
	order := make([]int64, len(feeds))
	for i, f := range feeds {
		order[i] = f.ID
	}
	return put(settings, []byte(feedOrderKey), order)
}

// orderFeeds sorts the subscriptions by their stored positions. Ids missing
// from order keep their relative order at the end, so subscriptions added by
// a build predating the order land last instead of vanishing.
func (s *Store) orderFeeds(order []int64) {
	position := make(map[int64]int, len(order))
	for i, id := range order {
		position[id] = i
	}
	unknown := len(order)
	slices.SortStableFunc(s.feeds, func(a, b Feed) int {
		pa, ok := position[a.ID]
		if !ok {
			pa = unknown
		}
		pb, ok := position[b.ID]
		if !ok {
			pb = unknown
		}
		return cmp.Compare(pa, pb)
	})
}

func (s *Store) putFeed(tx *bolt.Tx, f Feed) error {
	return put(tx.Bucket([]byte(feedsBucket)), feedKey(f.ID), f)
}

// updateUnread stores n as the unread count of a feed.
func (s *Store) updateUnread(tx *bolt.Tx, feedID int64, n int) error {
	i := s.feedIndex(feedID)
	if i < 0 {
		return ErrNotFound
	}
	f := s.feeds[i]
	f.Unread = n
	return s.putFeed(tx, f)
}

func (s *Store) feedIndex(id int64) int {
	return slices.IndexFunc(s.feeds, func(f Feed) bool { return f.ID == id })
}

func (s *Store) nextFeedID() int64 {
	var maxID int64
	for _, f := range s.feeds {
		maxID = max(maxID, f.ID)
	}
	return maxID + 1
}

// Feeds returns the subscriptions.
func (s *Store) Feeds() []Feed {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.feeds)
}

// Unread returns how many posts are unread across every feed.
func (s *Store) Unread() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, f := range s.feeds {
		total += f.Unread
	}
	return total
}

// Feed returns one subscription.
func (s *Store) Feed(id int64) (Feed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.feedIndex(id)
	if i < 0 {
		return Feed{}, ErrNotFound
	}
	return s.feeds[i], nil
}

// AddFeed stores a new subscription and returns it with its ID.
func (s *Store) AddFeed(f Feed) (Feed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, exist := range s.feeds {
		if exist.URL == f.URL {
			return Feed{}, ErrDuplicate
		}
	}
	f.ID = s.nextFeedID()
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if err := s.putFeed(tx, f); err != nil {
			return err
		}
		order := make([]int64, 0, len(s.feeds)+1)
		for _, exist := range s.feeds {
			order = append(order, exist.ID)
		}
		return put(tx.Bucket([]byte(settingsBucket)), []byte(feedOrderKey), append(order, f.ID))
	}); err != nil {
		return Feed{}, err
	}
	s.feeds = append(s.feeds, f)
	return f, nil
}

// UpdateFeed replaces the metadata of a subscription. The unread count is
// derived from the stored posts and owned by the store, so the caller's
// Unread field is ignored: merging or trimming posts may have refreshed it
// after the caller read the feed.
func (s *Store) UpdateFeed(f Feed) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.feedIndex(f.ID)
	if i < 0 {
		return ErrNotFound
	}
	f.Unread = s.feeds[i].Unread
	if err := s.db.Update(func(tx *bolt.Tx) error { return s.putFeed(tx, f) }); err != nil {
		return err
	}
	s.feeds[i] = f
	return nil
}

// RemoveFeed deletes a subscription and its posts.
func (s *Store) RemoveFeed(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.feedIndex(id)
	if i < 0 {
		return ErrNotFound
	}
	remaining := slices.Delete(slices.Clone(s.feeds), i, i+1)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if err := deletePosts(tx, id); err != nil {
			return err
		}
		if err := deleteIcon(tx, id); err != nil {
			return err
		}
		if err := deleteTombstones(tx, id); err != nil {
			return err
		}
		if err := tx.Bucket([]byte(feedsBucket)).Delete(feedKey(id)); err != nil {
			return err
		}
		return putFeedOrder(tx.Bucket([]byte(settingsBucket)), remaining)
	}); err != nil {
		return err
	}
	s.feeds = remaining
	return nil
}

// MoveFeed moves the subscription id to index to in the subscription list
// and persists the new order. to is clamped to the list; the subscription
// takes that index in the resulting list.
func (s *Store) MoveFeed(id int64, to int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	from := s.feedIndex(id)
	if from < 0 {
		return ErrNotFound
	}
	to = min(max(to, 0), len(s.feeds)-1)
	if from == to {
		return nil
	}
	feeds := slices.Clone(s.feeds)
	feed := feeds[from]
	feeds = slices.Delete(feeds, from, from+1)
	feeds = slices.Insert(feeds, to, feed)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return putFeedOrder(tx.Bucket([]byte(settingsBucket)), feeds)
	}); err != nil {
		return err
	}
	s.feeds = feeds
	return nil
}

// Icon returns the cached icon of a feed.
func (s *Store) Icon(feedID int64) (Icon, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.feedIndex(feedID) < 0 {
		return Icon{}, ErrNotFound
	}

	var icon Icon
	if err := s.db.View(func(tx *bolt.Tx) error {
		data, meta, err := readIcon(tx, feedID)
		if err != nil {
			return err
		}
		icon = Icon{Meta: meta, Data: slices.Clone(data)}
		return nil
	}); err != nil {
		return Icon{}, err
	}
	return icon, nil
}

// PutIcon replaces the cached icon of an existing feed.
func (s *Store) PutIcon(feedID int64, icon Icon) error {
	if len(icon.Data) > maxIconBytes {
		return errors.New("icon is too large")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.feedIndex(feedID) < 0 {
		return ErrNotFound
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		feeds := tx.Bucket([]byte(iconsBucket))
		if feeds == nil {
			return errors.New("icons bucket is missing")
		}
		feed, err := feeds.CreateBucketIfNotExists(feedKey(feedID))
		if err != nil {
			return err
		}
		if err := feed.Put([]byte(iconDataKey), slices.Clone(icon.Data)); err != nil {
			return err
		}
		return put(feed, []byte(iconMetaKey), icon.Meta)
	})
}

// DeleteIcon removes the cached icon of a feed.
func (s *Store) DeleteIcon(feedID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.feedIndex(feedID) < 0 {
		return ErrNotFound
	}
	return s.db.Update(func(tx *bolt.Tx) error { return deleteIcon(tx, feedID) })
}

// Prefs returns the preferences.
func (s *Store) Prefs() Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prefs
	p.PaneSizes = slices.Clone(s.prefs.PaneSizes)
	return p
}

// SetPrefs stores the preferences.
func (s *Store) SetPrefs(p Prefs) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p.Normalize()
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return put(tx.Bucket([]byte(settingsBucket)), []byte(prefsKey), p)
	}); err != nil {
		return err
	}
	s.prefs = p
	return nil
}

// Posts returns every post of a feed, newest first.
func (s *Store) Posts(feedID int64) ([]Post, error) {
	var posts []Post
	if err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		posts, err = readPosts(tx, feedID)
		return err
	}); err != nil {
		return nil, err
	}
	s.resolvePostTags(posts)
	slices.SortStableFunc(posts, byPublishedDesc)
	return posts, nil
}

// PostSkims returns the posts of a feed without their bodies, newest first.
func (s *Store) PostSkims(feedID int64) ([]PostSkim, error) {
	var posts []PostSkim
	if err := s.db.View(func(tx *bolt.Tx) error {
		var err error
		posts, err = readPostSkims(tx, feedID)
		return err
	}); err != nil {
		return nil, err
	}
	s.resolveSkimTags(posts)
	slices.SortStableFunc(posts, byPublishedDescForSkim)
	return posts, nil
}

// AllPostSkims returns every post of every feed without bodies, newest first.
func (s *Store) AllPostSkims() ([]PostSkim, error) {
	var posts []PostSkim
	if err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(postsBucket)).ForEach(func(key, _ []byte) error {
			// Bucket keys are encoded by feedKey from non-negative int64 IDs.
			feedID := int64(binary.BigEndian.Uint64(key)) //nolint:gosec // G115
			feedPosts, err := readPostSkims(tx, feedID)
			if err != nil {
				return err
			}
			posts = append(posts, feedPosts...)
			return nil
		})
	}); err != nil {
		return nil, err
	}
	s.resolveSkimTags(posts)
	slices.SortStableFunc(posts, byPublishedDescForSkim)
	return posts, nil
}

// SearchPostGUIDs returns the GUIDs of a feed's posts whose title or body
// contains needle, matched case-insensitively. An empty needle matches
// nothing.
func (s *Store) SearchPostGUIDs(feedID int64, needle string) ([]string, error) {
	needle = strings.ToLower(needle)
	var guids []string
	if err := s.db.View(func(tx *bolt.Tx) error {
		b := feedPosts(tx, feedID)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, value []byte) error {
			var p struct {
				GUID    string `json:"guid"`
				Title   string `json:"title"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(value, &p); err != nil {
				return err
			}
			if textMatches(p.Title, needle) || textMatches(p.Content, needle) {
				guids = append(guids, p.GUID)
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}
	return guids, nil
}

// textMatches reports whether text contains needle, matched
// case-insensitively. The raw check hits caseless scripts such as Chinese
// without allocating; the lowercased check covers case-folded text.
func textMatches(text, needle string) bool {
	return strings.Contains(text, needle) || strings.Contains(strings.ToLower(text), needle)
}

func readPostSkims(tx *bolt.Tx, feedID int64) ([]PostSkim, error) {
	b := feedPosts(tx, feedID)
	if b == nil {
		return nil, nil
	}
	var posts []PostSkim
	if err := b.ForEach(func(_, value []byte) error {
		var p PostSkim
		if err := json.Unmarshal(value, &p); err != nil {
			return err
		}
		posts = append(posts, p)
		return nil
	}); err != nil {
		return nil, err
	}
	return posts, nil
}

// AllPosts returns every post of every feed, newest first.
func (s *Store) AllPosts() ([]Post, error) {
	var posts []Post
	if err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(postsBucket)).ForEach(func(key, _ []byte) error {
			// Bucket keys are encoded by feedKey from non-negative int64 IDs.
			feedID := int64(binary.BigEndian.Uint64(key)) //nolint:gosec // G115
			feedPosts, err := readPosts(tx, feedID)
			if err != nil {
				return err
			}
			posts = append(posts, feedPosts...)
			return nil
		})
	}); err != nil {
		return nil, err
	}
	s.resolvePostTags(posts)
	slices.SortStableFunc(posts, byPublishedDesc)
	return posts, nil
}

// Post returns one post of a feed.
func (s *Store) Post(feedID int64, guid string) (Post, error) {
	var post Post
	var found bool
	if err := s.db.View(func(tx *bolt.Tx) error {
		b := feedPosts(tx, feedID)
		if b == nil {
			return nil
		}
		var err error
		found, err = get(b, []byte(guid), &post)
		return err
	}); err != nil {
		return Post{}, err
	}
	if !found {
		return Post{}, ErrNotFound
	}
	posts := []Post{post}
	s.resolvePostTags(posts)
	return posts[0], nil
}

// UpdatePost changes one post of a feed.
func (s *Store) UpdatePost(feedID int64, guid string, change func(*Post)) (Post, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.feedIndex(feedID)
	if i < 0 {
		return Post{}, ErrNotFound
	}

	var updated Post
	var unread int
	if err := s.db.Update(func(tx *bolt.Tx) error {
		b := feedPosts(tx, feedID)
		if b == nil {
			return ErrNotFound
		}
		var post Post
		found, err := get(b, []byte(guid), &post)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}

		read := post.Read
		change(&post)
		if err := put(b, []byte(guid), post); err != nil {
			return err
		}

		unread = s.feeds[i].Unread
		switch {
		case !read && post.Read:
			unread--
		case read && !post.Read:
			unread++
		}
		unread = max(unread, 0)
		updated = post
		return s.updateUnread(tx, feedID, unread)
	}); err != nil {
		return Post{}, err
	}
	s.feeds[i].Unread = unread
	// The store lock is held, so the registry can be read directly. The
	// resolved tags are derived data: only the post itself is stored.
	if len(s.tags) > 0 {
		updated.Tags = tagRefs(updated.TagIDs, tagMap(s.tags))
	}
	return updated, nil
}

// MarkAllRead marks every post of a feed as read, and returns how many changed.
func (s *Store) MarkAllRead(feedID int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.feedIndex(feedID)
	if i < 0 {
		return 0, ErrNotFound
	}

	changed := 0
	if err := s.db.Update(func(tx *bolt.Tx) error {
		posts, err := readPosts(tx, feedID)
		if err != nil {
			return err
		}
		for j := range posts {
			if !posts[j].Read {
				posts[j].Read = true
				changed++
			}
		}
		if changed == 0 {
			return nil
		}
		if err := replacePosts(tx, feedID, posts); err != nil {
			return err
		}
		return s.updateUnread(tx, feedID, 0)
	}); err != nil {
		return 0, err
	}
	if changed == 0 {
		return 0, nil
	}
	s.feeds[i].Unread = 0
	return changed, nil
}

// MergePosts adds the incoming posts that are new, refreshes the ones that are
// already stored while keeping their read and starred flags, their tags, the
// time they were first fetched, and their publication time, and saves the
// feed's posts. It returns how many posts were new. Posts cut by the retention
// limit are remembered with their state: a later merge does not count them as
// new, and they come back as they were once the limit has room for them.
func (s *Store) MergePosts(feedID int64, incoming []Post) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.feedIndex(feedID)
	if i < 0 {
		return 0, ErrNotFound
	}

	added := 0
	var unread int
	if err := s.db.Update(func(tx *bolt.Tx) error {
		posts, err := readPosts(tx, feedID)
		if err != nil {
			return err
		}
		tombstones, err := readTombstones(tx, feedID)
		if err != nil {
			return err
		}
		posts = foldLegacyGUIDs(posts, incoming)

		index := make(map[string]int, len(posts))
		for j, p := range posts {
			index[p.GUID] = j
		}

		added = 0
		now := time.Now()
		for _, p := range incoming {
			p.FeedID = feedID
			if j, ok := index[p.GUID]; ok {
				kept := posts[j]
				p.Read = kept.Read
				p.Starred = kept.Starred
				p.FetchedAt = kept.FetchedAt
				// The tags survive a re-merge like the read and starred
				// flags do: refreshes must not reset how posts are grouped.
				p.TagIDs = kept.TagIDs
				// A stored post keeps its publication time. A feed that
				// re-dates an item, or gives it none, would otherwise move
				// it to the top of the list on every refresh.
				p.PublishedAt = kept.PublishedAt
				posts[j] = p
				continue
			}
			p.FetchedAt = now
			if state, remembered := tombstones[p.GUID]; remembered {
				// The limit cut this post before. It returns as it was, and
				// is cut again unless the limit has room for it now.
				p.Read = state&tombstoneRead != 0
				p.Starred = state&tombstoneStarred != 0
			} else {
				added++
			}
			posts = append(posts, p)
			index[p.GUID] = len(posts) - 1
		}

		slices.SortStableFunc(posts, byPublishedDesc)
		kept, cut := s.trimPosts(feedID, posts)
		if err := replacePosts(tx, feedID, kept); err != nil {
			return err
		}
		if err := writeTombstones(tx, feedID, cut, tombstones); err != nil {
			return err
		}
		unread = countUnread(kept)
		return s.updateUnread(tx, feedID, unread)
	}); err != nil {
		return 0, err
	}
	s.feeds[i].Unread = unread
	return added, nil
}

// feedPosts returns the bucket holding the posts of a feed, or nil.
func feedPosts(tx *bolt.Tx, feedID int64) *bolt.Bucket {
	return tx.Bucket([]byte(postsBucket)).Bucket(feedKey(feedID))
}

// readPosts decodes every post of a feed.
func readPosts(tx *bolt.Tx, feedID int64) ([]Post, error) {
	b := feedPosts(tx, feedID)
	if b == nil {
		return nil, nil
	}
	var posts []Post
	if err := b.ForEach(func(_, value []byte) error {
		var p Post
		if err := json.Unmarshal(value, &p); err != nil {
			return err
		}
		posts = append(posts, p)
		return nil
	}); err != nil {
		return nil, err
	}
	return posts, nil
}

// replacePosts writes the posts of a feed as a bucket keyed by GUID.
func replacePosts(tx *bolt.Tx, feedID int64, posts []Post) error {
	if err := deletePosts(tx, feedID); err != nil {
		return err
	}
	if len(posts) == 0 {
		return nil
	}
	b, err := tx.Bucket([]byte(postsBucket)).CreateBucket(feedKey(feedID))
	if err != nil {
		return err
	}
	for _, p := range posts {
		if err := put(b, []byte(p.GUID), p); err != nil {
			return err
		}
	}
	return nil
}

func deletePosts(tx *bolt.Tx, feedID int64) error {
	parent := tx.Bucket([]byte(postsBucket))
	key := feedKey(feedID)
	if parent.Bucket(key) == nil {
		return nil
	}
	return parent.DeleteBucket(key)
}

// trimPosts cuts posts beyond the per-feed limit and returns the ones that
// stay, then the ones cut. The limit is the feed's own KeepCount when set,
// otherwise the global preference. Starred posts are exempt from the limit and
// always kept.
func (s *Store) trimPosts(feedID int64, posts []Post) (kept, cut []Post) {
	limit := s.prefs.PostsPerFeed
	if i := s.feedIndex(feedID); i >= 0 && s.feeds[i].KeepCount > 0 {
		limit = s.feeds[i].KeepCount
	}
	if limit <= 0 || len(posts) <= limit {
		return posts, nil
	}
	kept = make([]Post, 0, limit)
	cut = make([]Post, 0, len(posts)-limit)
	remaining := limit
	for _, p := range posts {
		switch {
		case p.Starred:
			kept = append(kept, p)
		case remaining > 0:
			kept = append(kept, p)
			remaining--
		default:
			cut = append(cut, p)
		}
	}
	return kept, cut
}

// foldLegacyGUIDs folds the copies earlier versions stored for an item without
// a GUID, a link, or a date. Its fallback GUID carried the time of the fetch,
// so every refresh stored another copy. Such an item now arrives under a GUID
// without a time, which is how a stored copy is recognized: the copy fetched
// first keeps its place under the new GUID and absorbs the read and starred
// flags of the others.
func foldLegacyGUIDs(posts, incoming []Post) []Post {
	known := make(map[string]bool, len(posts))
	for _, p := range posts {
		known[p.GUID] = true
	}
	var wanted []string
	for _, p := range incoming {
		if !known[p.GUID] && strings.Contains(p.GUID, "|") && !slices.Contains(wanted, p.GUID) {
			wanted = append(wanted, p.GUID)
		}
	}
	if len(wanted) == 0 {
		return posts
	}

	copies := map[string][]int{}
	for j, p := range posts {
		if stable, ok := legacyFallbackGUID(p); ok && slices.Contains(wanted, stable) {
			copies[stable] = append(copies[stable], j)
		}
	}
	if len(copies) == 0 {
		return posts
	}

	folded := false
	removed := make([]bool, len(posts))
	for stable, group := range copies {
		first := group[0]
		for _, j := range group[1:] {
			if posts[j].FetchedAt.Before(posts[first].FetchedAt) {
				first = j
			}
		}
		survivor := &posts[first]
		untitled := survivor.Title == survivor.GUID
		for _, j := range group {
			survivor.Read = survivor.Read || posts[j].Read
			survivor.Starred = survivor.Starred || posts[j].Starred
			if j != first {
				removed[j] = true
				folded = true
			}
		}
		survivor.GUID = stable
		if untitled {
			survivor.Title = stable
		}
	}
	if !folded {
		return posts
	}

	kept := make([]Post, 0, len(posts))
	for j, p := range posts {
		if !removed[j] {
			kept = append(kept, p)
		}
	}
	return kept
}

// legacyFallbackGUID returns the GUID without a time that replaced the one an
// earlier version gave a post without a GUID or a link: its title, a time, and
// a content hash joined by "|". The time was the item's date, or the fetch time
// when it had none. ok is false for any other GUID.
func legacyFallbackGUID(p Post) (string, bool) {
	last := strings.LastIndexByte(p.GUID, '|')
	if last < 0 {
		return "", false
	}
	middle := strings.LastIndexByte(p.GUID[:last], '|')
	if middle < 0 || p.GUID[middle+1:last] != p.PublishedAt.Format(time.RFC3339Nano) {
		return "", false
	}
	return p.GUID[:middle+1] + p.GUID[last+1:], true
}

func countUnread(posts []Post) int {
	n := 0
	for _, p := range posts {
		if !p.Read {
			n++
		}
	}
	return n
}

func byPublishedDesc(a, b Post) int {
	switch {
	case a.PublishedAt.After(b.PublishedAt):
		return -1
	case a.PublishedAt.Before(b.PublishedAt):
		return 1
	default:
		return 0
	}
}

func byPublishedDescForSkim(a, b PostSkim) int {
	switch {
	case a.PublishedAt.After(b.PublishedAt):
		return -1
	case a.PublishedAt.Before(b.PublishedAt):
		return 1
	default:
		return 0
	}
}
