package postlist

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"slices"

	"github.com/egoist/mygo/ui"
)

// thumbMaxSide caps the decoded side of an article thumbnail. Rows show
// thumbnails in a square of roughly 90 DIP, so twice that keeps retina
// sharp; a capped bitmap costs at most 192·192·4 B ≈ 144 KiB where a
// full-size decode of a large photo costs megabytes.
const thumbMaxSide = 192

// decodeThumb decodes an article image to a bitmap no longer on either
// side than thumbMaxSide, so the thumbnail pool holds thumbnails, not
// photos. Pictures without pixel data to shrink (SVG) fall back to
// DecodeImage.
func decodeThumb(data []byte) (ui.ImageSource, error) {
	bitmap, err := ui.DecodeBitmapScaled(data, thumbMaxSide)
	if err == nil {
		return bitmap, nil
	}
	return ui.DecodeImage(data)
}

// thumbRestorer makes the ReleasePixelsWith callback for one decoded
// thumbnail: it refetches the picture from the media cache behind load
// and decodes it again, so the bitmap can drop its CPU pixels once the
// renderer has uploaded it and remake them only if it needs them back.
// image.Decode sees the same registered formats DecodeBitmapScaled does.
// A JPEG whose EXIF orientation asks for a rotation does not get a
// restore (exifRotated): image.Decode returns the stored picture, and
// the renderer declines a restore whose shape does not match the
// upright bitmap's.
func thumbRestorer(load func(context.Context, string) ([]byte, error), source string) func() (image.Image, error) {
	return func() (image.Image, error) {
		data, err := load(context.Background(), source)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errThumbGone
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		return img, err
	}
}

// errThumbGone reports that the media cache no longer holds a picture
// for a bitmap's restore.
var errThumbGone = errors.New("thumbnail picture is gone")

// exifRotated reports whether a JPEG picture's EXIF orientation asks
// for a rotation or mirror (a value over 1) to show upright. Only JPEG
// pictures can carry it, so anything else reports false. DecodeBitmapScaled
// makes such a bitmap upright, while the restore thumbRestorer offers
// decodes the stored picture; the renderer declines a restore whose shape
// does not match the bitmap's, so a rotated picture's thumbnail keeps its
// pixels instead of a restore.
func exifRotated(data []byte) bool {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return false // not a JPEG
	}
	// Walk the marker segments before the picture data; the EXIF block
	// always sits near the file's head. Anything malformed, or any
	// segment past the EXIF block that reaches a frame header or the
	// picture data itself, ends the scan.
	r := bytes.NewReader(data)
	if _, err := r.Seek(2, io.SeekStart); err != nil {
		return false
	}
	var marker [2]byte
	for {
		if _, err := io.ReadFull(r, marker[:]); err != nil {
			return false
		}
		if marker[0] != 0xFF {
			return false
		}
		if marker[1] == 0xFF {
			// A fill byte shifts the marker right by one.
			if err := r.UnreadByte(); err != nil {
				return false
			}
			continue
		}
		switch marker[1] {
		case 0x01, 0xD0, 0xD1, 0xD2, 0xD3, 0xD4, 0xD5, 0xD6, 0xD7:
			continue // a standalone marker, no length follows
		case 0xD8, 0xD9, 0xC0, 0xC1, 0xC2, 0xC3, 0xC5, 0xC6, 0xC7, 0xC9, 0xCA, 0xCB, 0xCD, 0xCE, 0xCF, 0xDA:
			return false // a stray SOI, the EOI, a frame header, or picture data
		}
		var head [2]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return false
		}
		length := int(head[0])<<8 | int(head[1])
		if length < 2 {
			return false
		}
		payload := make([]byte, length-2)
		if _, err := io.ReadFull(r, payload); err != nil {
			return false
		}
		if marker[1] == 0xE1 && exifRotatedAPP1(payload) {
			return true
		}
	}
}

// exifRotatedAPP1 reads the orientation of one JPEG APP1 segment whose
// payload starts the EXIF block: a TIFF header naming the byte order,
// and its first directory of tags, the orientation being tag 0x0112, a
// SHORT whose single value sits in the entry's value field.
func exifRotatedAPP1(payload []byte) bool {
	const exifPrefix = "Exif\x00\x00"
	if !bytes.HasPrefix(payload, []byte(exifPrefix)) {
		return false
	}
	tiff := bytes.NewReader(payload[len(exifPrefix):])
	var orderMark [2]byte
	if err := binary.Read(tiff, binary.LittleEndian, &orderMark); err != nil {
		return false
	}
	var order binary.ByteOrder
	switch string(orderMark[:]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return false
	}
	var header struct {
		Magic uint16
		IFD   uint32
	}
	if err := binary.Read(tiff, order, &header); err != nil || header.Magic != 42 {
		return false
	}
	if _, err := tiff.Seek(int64(header.IFD), io.SeekStart); err != nil {
		return false
	}
	var entries uint16
	if err := binary.Read(tiff, order, &entries); err != nil {
		return false
	}
	for range int(entries) {
		var entry struct {
			Tag   uint16
			Type  uint16
			Count uint32
			Value uint32
		}
		if err := binary.Read(tiff, order, &entry); err != nil {
			return false
		}
		if entry.Tag != 0x0112 {
			continue
		}
		if entry.Type != 3 || entry.Count != 1 {
			return false // the orientation is not the SHORT it must be
		}
		value := entry.Value
		if order == binary.BigEndian {
			value >>= 16 // a SHORT sits in the value field's first bytes
		}
		return uint16(value) > 1
	}
	return false
}

// thumbCache is a bounded cache of decoded article thumbnails, evicting
// by insertion order. Past maxThumbs entries it evicts the single oldest
// one instead of dropping the whole pool, so a long scroll keeps recently
// passed rows' images warm where the old whole-pool reset reloaded every
// visible thumbnail in a sawtooth. Reinserting a key moves it to the
// young end; reads do not refresh it. It runs on the UI thread only, so
// it takes no locking.
type thumbCache struct {
	entries map[string]postThumb
	order   []string // insertion order, oldest first
}

// newThumbCache creates an empty cache bounded at maxThumbs entries.
func newThumbCache() *thumbCache {
	return &thumbCache{entries: make(map[string]postThumb)}
}

// get returns the cached thumbnail for key.
func (c *thumbCache) get(key string) (postThumb, bool) {
	thumb, ok := c.entries[key]
	return thumb, ok
}

// put stores thumb under key. A key already present keeps its entry (moved
// to the young end); a new key past maxThumbs entries evicts the oldest
// one first.
func (c *thumbCache) put(key string, thumb postThumb) {
	if _, ok := c.entries[key]; ok {
		c.remove(key)
	} else if len(c.entries) >= maxThumbs {
		c.remove(c.order[0])
	}
	c.entries[key] = thumb
	c.order = append(c.order, key)
}

// len reports the number of cached entries.
func (c *thumbCache) len() int {
	return len(c.entries)
}

// remove drops key from both the entries and the insertion order.
func (c *thumbCache) remove(key string) {
	delete(c.entries, key)
	if i := slices.Index(c.order, key); i >= 0 {
		c.order = slices.Delete(c.order, i, i+1)
	}
}
