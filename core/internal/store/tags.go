package store

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Tag errors.
var (
	// ErrTagDuplicate reports an AddTag call whose name is already taken.
	ErrTagDuplicate = errors.New("this tag name is already in use")

	// ErrTagInvalid reports a tag whose name or color is missing.
	ErrTagInvalid = errors.New("the tag name and color are required")
)

// tagKey encodes a tag id the same way feedKey encodes a feed id, so the
// bucket keys sort in id order, which is the order the tags were created in.
func tagKey(id int64) []byte {
	return feedKey(id)
}

func (s *Store) tagIndex(id int64) int {
	return slices.IndexFunc(s.tags, func(t Tag) bool { return t.ID == id })
}

func (s *Store) nextTagID() int64 {
	var maxID int64
	for _, t := range s.tags {
		maxID = max(maxID, t.ID)
	}
	return maxID + 1
}

// Tags returns every tag in creation order.
func (s *Store) Tags() []Tag {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneTags(s.tags)
}

// cloneTags copies the registry, deep-copying the keywords so callers can
// never reach into the memory the store shares.
func cloneTags(tags []Tag) []Tag {
	out := slices.Clone(tags)
	for i := range out {
		out[i].Keywords = slices.Clone(out[i].Keywords)
	}
	return out
}

// AddTag stores a new tag and returns it with its ID. The name and the color
// are required, and the name must be unique. The keywords are part of the
// tag's identity: a differently tagged label is a new tag, not a rename.
func (s *Store) AddTag(t Tag) (Tag, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t.Name = strings.TrimSpace(t.Name)
	t.Color = strings.TrimSpace(t.Color)
	if t.Name == "" || t.Color == "" {
		return Tag{}, ErrTagInvalid
	}
	for _, exist := range s.tags {
		if exist.Name == t.Name {
			return Tag{}, ErrTagDuplicate
		}
	}
	t.ID = s.nextTagID()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	// The store owns the record: the caller keeps its own keywords.
	t.Keywords = slices.Clone(t.Keywords)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return put(tx.Bucket([]byte(tagsBucket)), tagKey(t.ID), t)
	}); err != nil {
		return Tag{}, err
	}
	s.tags = append(s.tags, t)
	return t, nil
}

// UpdateTagColor replaces the palette color of a tag. The name and the
// keywords of a tag are locked when it is created, so the color is the only
// field a tag lets the user edit afterwards.
func (s *Store) UpdateTagColor(id int64, color string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.tagIndex(id)
	if i < 0 {
		return ErrNotFound
	}
	color = strings.TrimSpace(color)
	if color == "" {
		return ErrTagInvalid
	}
	updated := s.tags[i]
	updated.Color = color
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return put(tx.Bucket([]byte(tagsBucket)), tagKey(id), updated)
	}); err != nil {
		return err
	}
	s.tags[i] = updated
	return nil
}

// DeleteTag removes a tag and clears it from every stored post. Posts keep
// the ids of their remaining tags.
func (s *Store) DeleteTag(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	i := s.tagIndex(id)
	if i < 0 {
		return ErrNotFound
	}
	remaining := slices.Delete(slices.Clone(s.tags), i, i+1)
	if err := s.db.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket([]byte(tagsBucket)).Delete(tagKey(id)); err != nil {
			return err
		}
		return removeTagFromPosts(tx, id)
	}); err != nil {
		return err
	}
	s.tags = remaining
	return nil
}

// removeTagFromPosts drops tagID from the tag ids of every stored post, no
// matter which feed keeps it. Only the posts that carry the tag are rewritten.
func removeTagFromPosts(tx *bolt.Tx, tagID int64) error {
	parent := tx.Bucket([]byte(postsBucket))
	if parent == nil {
		return nil
	}
	return parent.ForEach(func(key, value []byte) error {
		if value != nil {
			return nil
		}
		posts := parent.Bucket(key)
		if posts == nil {
			return nil
		}
		return posts.ForEach(func(guid, value []byte) error {
			if value == nil {
				return nil
			}
			var post Post
			if err := json.Unmarshal(value, &post); err != nil {
				return err
			}
			if !slices.Contains(post.TagIDs, tagID) {
				return nil
			}
			post.TagIDs = slices.DeleteFunc(post.TagIDs, func(id int64) bool { return id == tagID })
			return put(posts, guid, post)
		})
	})
}

// TagUnreadCounts reports how many unread posts carry each tag, across every
// feed. A tag no unread post carries is absent from the map. It reads every
// stored post once, so callers should reuse the result instead of recomputing
// it per frame.
func (s *Store) TagUnreadCounts() map[int64]int {
	skims, err := s.AllPostSkims()
	if err != nil {
		return nil
	}
	counts := make(map[int64]int)
	for _, post := range skims {
		if post.Read {
			continue
		}
		for _, id := range post.TagIDs {
			counts[id]++
		}
	}
	return counts
}

// PostSkimsByTag returns the posts of a feed that carry tagID, without their
// bodies, newest first. A tag that no post of the feed carries yields an
// empty list.
func (s *Store) PostSkimsByTag(feedID, tagID int64) ([]PostSkim, error) {
	posts, err := s.PostSkims(feedID)
	if err != nil {
		return nil, err
	}
	return taggedSkims(posts, tagID), nil
}

// AllPostSkimsByTag returns every post that carries tagID, from every feed,
// without their bodies, newest first. A tag that no post carries yields an
// empty list.
func (s *Store) AllPostSkimsByTag(tagID int64) ([]PostSkim, error) {
	posts, err := s.AllPostSkims()
	if err != nil {
		return nil, err
	}
	return taggedSkims(posts, tagID), nil
}

// taggedSkims keeps the skims whose tag ids contain tagID.
func taggedSkims(posts []PostSkim, tagID int64) []PostSkim {
	return slices.DeleteFunc(posts, func(p PostSkim) bool {
		return !slices.Contains(p.TagIDs, tagID)
	})
}

// tagMap indexes the registry by id.
func tagMap(tags []Tag) map[int64]Tag {
	byID := make(map[int64]Tag, len(tags))
	for _, t := range tags {
		byID[t.ID] = t
	}
	return byID
}

// tagRefs resolves tag ids against the registry, silently dropping the ids
// of tags that no longer exist.
func tagRefs(ids []int64, byID map[int64]Tag) []TagRef {
	var refs []TagRef
	for _, id := range ids {
		if t, ok := byID[id]; ok {
			refs = append(refs, TagRef{ID: t.ID, Name: t.Name, Color: t.Color})
		}
	}
	return refs
}

// resolveSkimTags fills the Tags of every skim from the in-memory registry,
// dropping the ids of tags that no longer exist.
func (s *Store) resolveSkimTags(skims []PostSkim) {
	if len(skims) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tags) == 0 {
		return
	}
	byID := tagMap(s.tags)
	for i := range skims {
		skims[i].Tags = tagRefs(skims[i].TagIDs, byID)
	}
}

// resolvePostTags fills the Tags of every post from the in-memory registry,
// dropping the ids of tags that no longer exist.
func (s *Store) resolvePostTags(posts []Post) {
	if len(posts) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tags) == 0 {
		return
	}
	byID := tagMap(s.tags)
	for i := range posts {
		posts[i].Tags = tagRefs(posts[i].TagIDs, byID)
	}
}
