package service

import (
	"hash/fnv"
	"slices"
	"strings"

	"github.com/sdttttt/ressu/core/internal/store"
)

// MaxTagsPerPost bounds how many tags a post may carry, whether the user
// attached them or the matcher found them.
const MaxTagsPerPost = 8

// TagPalette lists the color keywords a tag may use. The interface maps each
// keyword to its theme colors; the order decides the automatic assignment.
var TagPalette = []string{
	"red", "orange", "amber", "yellow", "lime", "green",
	"teal", "cyan", "blue", "indigo", "violet", "pink",
}

// PaletteColorFor picks the palette color of a tag name by hashing it, so a
// name always lands on the same color without one being stored.
func PaletteColorFor(name string) string {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(name))
	// The palette size is a compile-time constant, so the conversion cannot overflow.
	return TagPalette[int(hash.Sum32()%uint32(len(TagPalette)))] //nolint:gosec // G115
}

// MatchTags returns the ids of the tags whose keywords occur in the title or
// the summary of a post. A keyword matches as a plain substring, case folded
// for latin scripts and untouched for scripts without case such as Chinese.
// The tags are asked in order and the ids keep that order, so a post that
// hits more tags than it may carry keeps the earliest created ones.
func MatchTags(tags []store.Tag, title, summary string) []int64 {
	title = strings.ToLower(title)
	summary = strings.ToLower(summary)
	var ids []int64
	for _, tag := range tags {
		if len(ids) == MaxTagsPerPost {
			break
		}
		if tagHits(tag.Keywords, title, summary) {
			ids = append(ids, tag.ID)
		}
	}
	return ids
}

// tagHits reports whether any keyword of a tag occurs in the title or the
// summary. Keywords are trimmed; blank ones never match.
func tagHits(keywords []string, title, summary string) bool {
	for _, keyword := range keywords {
		keyword = strings.ToLower(strings.TrimSpace(keyword))
		if keyword == "" {
			continue
		}
		if strings.Contains(title, keyword) || strings.Contains(summary, keyword) {
			return true
		}
	}
	return false
}

// mergeTagIDs appends the ids a post does not carry yet, keeping both the
// existing order and the matcher order. The existing ids never move, so the
// tags the user attached keep their places.
func mergeTagIDs(existing, hits []int64) []int64 {
	merged := slices.Clone(existing)
	for _, id := range hits {
		if !slices.Contains(merged, id) {
			merged = append(merged, id)
		}
	}
	return merged
}
