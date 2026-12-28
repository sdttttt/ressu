package postlist

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

// encodedPNG is a w×h RGBA picture as PNG bytes.
func encodedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestThumbCacheEvictsOldestSingleEntry(t *testing.T) {
	cache := newThumbCache()
	for i := range maxThumbs {
		cache.put(strconv.Itoa(i), postThumb{})
	}
	if cache.len() != maxThumbs {
		t.Fatalf("cache holds %d entries, want %d", cache.len(), maxThumbs)
	}

	cache.put("new", postThumb{})
	if _, ok := cache.get("0"); ok {
		t.Error("the oldest entry survived a full cache")
	}
	if _, ok := cache.get("1"); !ok {
		t.Error("the second-oldest entry was evicted instead of the oldest")
	}
	if _, ok := cache.get("new"); !ok {
		t.Error("the newly put entry is not cached")
	}
	if cache.len() != maxThumbs {
		t.Errorf("cache holds %d entries after eviction, want %d", cache.len(), maxThumbs)
	}
}

func TestThumbCacheReinsertDefersEviction(t *testing.T) {
	cache := newThumbCache()
	cache.put("refreshed", postThumb{})
	for i := range maxThumbs - 1 {
		cache.put("key"+strconv.Itoa(i), postThumb{})
	}
	// The cache is full and "refreshed" is its oldest entry; putting it
	// again moves it to the young end, so the next eviction takes the
	// second-oldest entry instead.
	cache.put("refreshed", postThumb{})
	cache.put("fresh", postThumb{})
	if _, ok := cache.get("refreshed"); !ok {
		t.Error("a reinserted entry was evicted as if still oldest")
	}
	if _, ok := cache.get("key0"); ok {
		t.Error("eviction took the young end instead of the oldest entry")
	}
}

func TestThumbCacheGetMissing(t *testing.T) {
	cache := newThumbCache()
	cache.put("known", postThumb{missing: true})
	if _, ok := cache.get("unknown"); ok {
		t.Error("an absent key looked cached")
	}
	if thumb, ok := cache.get("known"); !ok || !thumb.missing {
		t.Error("a cached missing note did not read back")
	}
}

func TestDecodeThumbCapsLongerSide(t *testing.T) {
	source, err := decodeThumb(encodedPNG(t, 1000, 400))
	if err != nil {
		t.Fatal(err)
	}
	w, h := ui.ImageSize(source)
	if w != thumbMaxSide || h != 76 {
		t.Errorf("1000×400 decoded to %gx%g, want %dx76", w, h, thumbMaxSide)
	}
}

func TestDecodeThumbDoesNotEnlarge(t *testing.T) {
	source, err := decodeThumb(encodedPNG(t, 8, 8))
	if err != nil {
		t.Fatal(err)
	}
	if w, h := ui.ImageSize(source); w != 8 || h != 8 {
		t.Errorf("8×8 decoded to %gx%g, want 8x8", w, h)
	}
}

// jpegWithExif builds the head of a JPEG whose first APP1 carries a
// minimal EXIF block: a TIFF directory of one entry, the orientation.
// No picture data follows; exifRotated reads only the markers before it.
func jpegWithExif(orientation uint16) []byte {
	tiff := []byte{
		'I', 'I', 42, 0, // little-endian, TIFF magic
		8, 0, 0, 0, // IFD0 starts at 8
		1, 0, // one entry
		0x12, 0x01, 3, 0, // tag 0x0112 (orientation), SHORT
		1, 0, 0, 0, // one value
		byte(orientation), byte(orientation >> 8), 0, 0, // inline SHORT
		0, 0, 0, 0, // no next IFD
	}
	app1 := append([]byte("Exif\x00\x00"), tiff...)
	head := []byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(app1) + 2) >> 8), byte(len(app1) + 2)}
	return append(append(head, app1...), 0xFF, 0xD9)
}

func TestExifRotated(t *testing.T) {
	if exifRotated(jpegWithExif(1)) {
		t.Error("orientation 1 counted as a rotation")
	}
	for orientation := uint16(2); orientation <= 8; orientation++ {
		if !exifRotated(jpegWithExif(orientation)) {
			t.Errorf("orientation %d not counted as a rotation", orientation)
		}
	}
	if exifRotated(encodedPNG(t, 4, 4)) {
		t.Error("a PNG counted as a rotated JPEG")
	}
	if exifRotated([]byte{0xFF, 0xD8, 0xFF, 0xD9}) {
		t.Error("a JPEG without EXIF counted as rotated")
	}
	if exifRotated([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x04}) {
		t.Error("a truncated APP1 did not fail safe")
	}
	if exifRotated(jpegWithExif(6)[:len(jpegWithExif(6))/2]) {
		t.Error("a half EXIF block did not fail safe")
	}
}
