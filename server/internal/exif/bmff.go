package exif

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
)

// HEIC, HEIF and AVIF files are built from boxes (ISO base media file format). The meta box lists the items of the
// file (the picture, its thumbnail, its EXIF data) and says where each one is; the EXIF data is the item of type Exif.
const (
	maxMetaBox  = 8 << 20 // a meta box is a few kilobytes in a real file
	maxExifItem = 1 << 20 // and so is the EXIF item
	maxExtents  = 64      // an item is in one piece, or in a few
)

// bmffTIFF returns the TIFF data of the EXIF item of a HEIC (or HEIF, or AVIF) file.
func bmffTIFF(r io.ReaderAt, size int64) ([]byte, bool) {
	off := int64(0)
	for boxes := 0; boxes < 64 && off+8 <= size; boxes++ {
		typ, header, length, ok := boxAt(r, off, size)
		if !ok {
			return nil, false
		}
		if typ == "meta" {
			payload := length - header
			if payload < 4 || payload > maxMetaBox {
				return nil, false
			}
			meta := make([]byte, payload)
			if _, err := io.ReadFull(io.NewSectionReader(r, off+header, payload), meta); err != nil {
				return nil, false
			}
			return exifFromMeta(r, size, meta[4:]) // the first four bytes are the version and flags of the box
		}
		off += length
	}
	return nil, false
}

// boxAt reads the header of the box that starts at off: its type, the size of its header and the size of the whole box.
func boxAt(r io.ReaderAt, off, size int64) (typ string, header, length int64, ok bool) {
	var h [16]byte
	n, _ := r.ReadAt(h[:], off)
	if n < 8 {
		return "", 0, 0, false
	}
	length = int64(binary.BigEndian.Uint32(h[:4]))
	typ = string(h[4:8])
	header = 8
	switch length {
	case 1: // the size does not fit in four bytes: eight bytes follow the type
		if n < 16 {
			return "", 0, 0, false
		}
		big := binary.BigEndian.Uint64(h[8:16])
		if big > math.MaxInt64 {
			return "", 0, 0, false
		}
		length, header = int64(big), 16
	case 0: // the box goes on to the end of the file
		length = size - off
	}
	if length < header || length > size-off {
		return "", 0, 0, false
	}
	return typ, header, length, true
}

// cursor reads numbers in big-endian order from a slice and remembers that it ran out, so a damaged file can never
// make it read outside the slice.
type cursor struct {
	b      []byte
	p      int
	broken bool
}

func (c *cursor) num(n int) uint64 {
	if c.broken || n < 0 || n > 8 || c.p+n > len(c.b) {
		c.broken = true
		return 0
	}
	var v uint64
	for _, x := range c.b[c.p : c.p+n] {
		v = v<<8 | uint64(x)
	}
	c.p += n
	return v
}

func (c *cursor) skip(n int) {
	if c.broken || n < 0 || c.p+n > len(c.b) {
		c.broken = true
		return
	}
	c.p += n
}

func (c *cursor) bytes(n int) []byte {
	if c.broken || n < 0 || c.p+n > len(c.b) {
		c.broken = true
		return nil
	}
	v := c.b[c.p : c.p+n]
	c.p += n
	return v
}

// children splits the content of a box into the boxes in it. A box that does not fit stops the list.
func children(b []byte) map[string][]byte {
	out := map[string][]byte{}
	for len(b) >= 8 {
		length := int(binary.BigEndian.Uint32(b[:4]))
		if length == 0 {
			length = len(b)
		}
		if length < 8 || length > len(b) { // a size of 1 (eight bytes follow) does not occur inside a meta box
			break
		}
		if _, seen := out[string(b[4:8])]; !seen {
			out[string(b[4:8])] = b[8:length]
		}
		b = b[length:]
	}
	return out
}

// exifFromMeta finds the EXIF item in the meta box and reads it from the file.
func exifFromMeta(r io.ReaderAt, size int64, meta []byte) ([]byte, bool) {
	boxes := children(meta)
	iinf, iloc := boxes["iinf"], boxes["iloc"]
	if iinf == nil || iloc == nil {
		return nil, false
	}
	id, ok := exifItemID(iinf)
	if !ok {
		return nil, false
	}
	extents, ok := itemExtents(iloc, id)
	if !ok {
		return nil, false
	}
	var item []byte
	for _, x := range extents {
		if x.length > maxExifItem-uint64(len(item)) || x.offset > uint64(size) || x.length > uint64(size)-x.offset {
			return nil, false
		}
		part := make([]byte, x.length)
		if _, err := io.ReadFull(io.NewSectionReader(r, int64(x.offset), int64(x.length)), part); err != nil {
			return nil, false
		}
		item = append(item, part...)
	}
	return tiffInExifItem(item)
}

// exifItemID finds the number of the item whose type is Exif in the iinf box (the list of items).
func exifItemID(iinf []byte) (uint32, bool) {
	c := &cursor{b: iinf}
	version := c.num(1)
	c.skip(3) // flags
	if version == 0 {
		c.skip(2) // the number of entries: the entries themselves are read below
	} else {
		c.skip(4)
	}
	if c.broken {
		return 0, false
	}
	for _, body := range childList(iinf[c.p:], "infe") {
		e := &cursor{b: body}
		v := e.num(1)
		e.skip(3)
		if v < 2 { // versions 0 and 1 have no item type
			continue
		}
		var id uint64
		if v == 2 {
			id = e.num(2)
		} else {
			id = e.num(4)
		}
		e.skip(2) // protection index
		if typ := e.bytes(4); !e.broken && string(typ) == "Exif" {
			return uint32(id), true
		}
	}
	return 0, false
}

// childList returns the contents of every box of one type in a list of boxes.
func childList(b []byte, typ string) [][]byte {
	var out [][]byte
	for len(b) >= 8 {
		length := int(binary.BigEndian.Uint32(b[:4]))
		if length == 0 {
			length = len(b)
		}
		if length < 8 || length > len(b) {
			break
		}
		if string(b[4:8]) == typ {
			out = append(out, b[8:length])
		}
		b = b[length:]
	}
	return out
}

type extent struct{ offset, length uint64 }

// itemExtents reads the iloc box (where each item is) and returns where the data of one item is in the file. Only items
// whose offsets are offsets in the file are understood: that is where an iPhone puts the EXIF data.
func itemExtents(iloc []byte, want uint32) ([]extent, bool) {
	c := &cursor{b: iloc}
	version := int(c.num(1))
	c.skip(3)
	if version > 2 {
		return nil, false
	}
	sizes := c.num(1)
	offsetSize, lengthSize := int(sizes>>4), int(sizes&15)
	more := c.num(1)
	baseSize, indexSize := int(more>>4), 0
	if version >= 1 {
		indexSize = int(more & 15)
	}
	for _, n := range []int{offsetSize, lengthSize, baseSize, indexSize} {
		if n != 0 && n != 4 && n != 8 {
			return nil, false
		}
	}
	if offsetSize+lengthSize == 0 { // an extent that says nothing about where it is
		return nil, false
	}
	var count uint64
	if version < 2 {
		count = c.num(2)
	} else {
		count = c.num(4)
	}
	for i := uint64(0); i < count && !c.broken; i++ {
		var id uint64
		if version < 2 {
			id = c.num(2)
		} else {
			id = c.num(4)
		}
		method := uint64(0)
		if version >= 1 {
			method = c.num(2) & 15
		}
		c.skip(2) // data reference index
		base := c.num(baseSize)
		n := c.num(2)
		if n > maxExtents {
			return nil, false
		}
		perExtent := indexSize + offsetSize + lengthSize
		if id != uint64(want) {
			c.skip(int(n) * perExtent)
			continue
		}
		extents := make([]extent, 0, n)
		for j := uint64(0); j < n && !c.broken; j++ {
			c.skip(indexSize)
			off, length := c.num(offsetSize), c.num(lengthSize)
			extents = append(extents, extent{offset: base + off, length: length})
		}
		return extents, !c.broken && method == 0 && len(extents) > 0
	}
	return nil, false
}

// tiffInExifItem returns the TIFF data in the data of an EXIF item. The item starts with the number of bytes between
// that number and the TIFF header (an iPhone writes 6, for the marker "Exif" and two zero bytes).
func tiffInExifItem(item []byte) ([]byte, bool) {
	if len(item) < 4+8 {
		return nil, false
	}
	start := uint64(4) + uint64(binary.BigEndian.Uint32(item[:4]))
	if start+8 <= uint64(len(item)) && isTIFFHeader(item[start:]) {
		return item[start:], true
	}
	// A file that gets the number wrong, but still has the marker, is read by the marker.
	if rest := item[4:]; bytes.HasPrefix(rest, []byte("Exif\x00\x00")) && isTIFFHeader(rest[6:]) {
		return rest[6:], true
	}
	return nil, false
}
