// Package exiftest builds JPEG, HEIC and TIFF files with EXIF data for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
)

// Options says what goes into the EXIF block.
type Options struct {
	Date        string // "2006:01:02 15:04:05"; empty for none
	Orientation int    // 1 to 8; 0 for none
	BigEndian   bool   // byte order of the TIFF data
	GPS         *GPS   // the position the picture was taken at; nil for no GPS block
}

// Rational is a fraction as EXIF stores numbers: numerator over denominator.
type Rational struct{ Num, Den uint32 }

// GPS is the GPS block of the EXIF data. The fields are what a camera writes, so a test can also write what a broken
// camera writes: no reference letters, a denominator of zero, or a block without a position.
type GPS struct {
	LatRef, LonRef string     // "N" or "S", "E" or "W"; empty leaves the tag out
	Lat, Lon       []Rational // degrees, minutes and seconds: one to three numbers each; none leaves the tag out
	Signed         bool       // store the numbers as signed fractions (SRATIONAL), as a few programs do
}

// Position returns the GPS block that a camera writes for a place: degrees, minutes and seconds, and the sign as a letter.
func Position(lat, lon float64) *GPS {
	ref := func(v float64, positive, negative string) string {
		if v < 0 {
			return negative
		}
		return positive
	}
	return &GPS{
		LatRef: ref(lat, "N", "S"), Lat: dms(lat),
		LonRef: ref(lon, "E", "W"), Lon: dms(lon),
	}
}

// dms splits an angle into whole degrees, whole minutes and seconds with four decimals.
func dms(v float64) []Rational {
	v = math.Abs(v)
	d := math.Floor(v)
	m := math.Floor((v - d) * 60)
	s := ((v-d)*60 - m) * 60
	return []Rational{{uint32(d), 1}, {uint32(m), 1}, {uint32(math.Round(s * 10000)), 10000}}
}

// A field is one entry of an image file directory (IFD). data holds the value already in the byte order of the file.
type field struct {
	tag, typ uint16
	count    uint32
	data     []byte
}

type ifd []field

// size is the number of bytes the directory takes, with the values that do not fit in the entry itself.
func (d ifd) size() int {
	n := 2 + 12*len(d) + 4
	for _, f := range d {
		if len(f.data) > 4 {
			n += len(f.data) + len(f.data)%2
		}
	}
	return n
}

// write puts the directory at the end of w, so its offset is w.Len() before the call.
func (d ifd) write(w *bytes.Buffer, order binary.ByteOrder) {
	next := uint32(w.Len() + 2 + 12*len(d) + 4) // where the first value that does not fit in its entry goes
	_ = binary.Write(w, order, uint16(len(d)))
	var tail bytes.Buffer
	for _, f := range d {
		_ = binary.Write(w, order, f.tag)
		_ = binary.Write(w, order, f.typ)
		_ = binary.Write(w, order, f.count)
		if len(f.data) > 4 {
			_ = binary.Write(w, order, next)
			tail.Write(f.data)
			if len(f.data)%2 == 1 {
				tail.WriteByte(0)
			}
			next += uint32(len(f.data) + len(f.data)%2)
		} else {
			var v [4]byte
			copy(v[:], f.data)
			w.Write(v[:])
		}
	}
	_ = binary.Write(w, order, uint32(0)) // no next directory
	w.Write(tail.Bytes())
}

func shortField(order binary.ByteOrder, tag, v uint16) field {
	b := make([]byte, 2)
	order.PutUint16(b, v)
	return field{tag, 3, 1, b}
}

func longField(order binary.ByteOrder, tag uint16, v uint32) field {
	b := make([]byte, 4)
	order.PutUint32(b, v)
	return field{tag, 4, 1, b}
}

func asciiField(tag uint16, s string) field {
	return field{tag, 2, uint32(len(s) + 1), append([]byte(s), 0)}
}

func rationalField(order binary.ByteOrder, tag uint16, rs []Rational, signed bool) field {
	typ := uint16(5)
	if signed {
		typ = 10
	}
	b := make([]byte, 8*len(rs))
	for i, r := range rs {
		order.PutUint32(b[8*i:], r.Num)
		order.PutUint32(b[8*i+4:], r.Den)
	}
	return field{tag, typ, uint32(len(rs)), b}
}

func gpsFields(order binary.ByteOrder, g *GPS) ifd {
	// Version 2.3.0.0, which every GPS block has.
	fields := ifd{{0x0000, 1, 4, []byte{2, 3, 0, 0}}}
	if g.LatRef != "" {
		fields = append(fields, asciiField(0x0001, g.LatRef))
	}
	if len(g.Lat) > 0 {
		fields = append(fields, rationalField(order, 0x0002, g.Lat, g.Signed))
	}
	if g.LonRef != "" {
		fields = append(fields, asciiField(0x0003, g.LonRef))
	}
	if len(g.Lon) > 0 {
		fields = append(fields, rationalField(order, 0x0004, g.Lon, g.Signed))
	}
	return fields
}

// TIFF returns the TIFF data that holds the EXIF fields: the byte order, the first directory, the EXIF directory
// (for the date) and the GPS directory.
func TIFF(o Options) []byte {
	var order binary.ByteOrder = binary.LittleEndian
	label := "II"
	if o.BigEndian {
		order = binary.BigEndian
		label = "MM"
	}

	var ifd0, exifIFD, gpsIFD ifd
	if o.Orientation > 0 {
		ifd0 = append(ifd0, shortField(order, 0x0112, uint16(o.Orientation)))
	}
	hasDate := o.Date != ""
	if hasDate {
		ifd0 = append(ifd0, longField(order, 0x8769, 0)) // the offset is filled in below
		exifIFD = ifd{asciiField(0x9003, fmt.Sprintf("%-19.19s", o.Date))}
	}
	if o.GPS != nil {
		ifd0 = append(ifd0, longField(order, 0x8825, 0))
		gpsIFD = gpsFields(order, o.GPS)
	}
	exifOffset := 8 + ifd0.size()
	gpsOffset := exifOffset
	if hasDate {
		gpsOffset += exifIFD.size()
	}
	for i := range ifd0 {
		switch ifd0[i].tag {
		case 0x8769:
			order.PutUint32(ifd0[i].data, uint32(exifOffset))
		case 0x8825:
			order.PutUint32(ifd0[i].data, uint32(gpsOffset))
		}
	}

	var tiff bytes.Buffer
	tiff.WriteString(label)
	_ = binary.Write(&tiff, order, uint16(42))
	_ = binary.Write(&tiff, order, uint32(8))
	ifd0.write(&tiff, order)
	if hasDate {
		exifIFD.write(&tiff, order)
	}
	if o.GPS != nil {
		gpsIFD.write(&tiff, order)
	}
	return tiff.Bytes()
}

// Insert puts an EXIF segment right after the start of a JPEG file and returns the new file.
func Insert(jpeg []byte, o Options) []byte {
	if len(jpeg) < 2 {
		return jpeg
	}
	var seg bytes.Buffer
	seg.WriteString("Exif\x00\x00")
	seg.Write(TIFF(o))

	var out bytes.Buffer
	out.Write(jpeg[:2])
	out.Write([]byte{0xFF, 0xE1})
	_ = binary.Write(&out, binary.BigEndian, uint16(seg.Len()+2))
	out.Write(seg.Bytes())
	out.Write(jpeg[2:])
	return out.Bytes()
}

// JPEG returns a file that starts like a JPEG and holds an EXIF block. It has no picture data.
func JPEG(o Options) []byte {
	return Insert([]byte{0xFF, 0xD8, 0xFF, 0xD9}, o)
}

// Container says how a HEIC file is put together. Real files differ in these details.
type Container struct {
	ILOCVersion int  // 0, 1 or 2: the version of the box that says where each item is
	INFEVersion int  // 2 or 3: the version of the entries that name each item (3 has four-byte item numbers)
	IINFVersion int  // 0 or 1: the version of the box that lists the items (1 has a four-byte count)
	ExifFirst   bool // list the EXIF item before the picture item
	NoPrefix    bool // the EXIF data starts at the TIFF header, with no "Exif" marker before it (the offset field is 0)
	NoExif      bool // leave the EXIF item out
	MetaAtEnd   bool // put the meta box after the media data, as a file written for streaming does not
}

// HEIC returns a file shaped like a HEIC picture, as an iPhone writes it: a ftyp box, a meta box that lists the items
// of the file, and a mdat box that holds their data. The EXIF data is one of the items. It has no picture.
func HEIC(o Options) []byte { return HEICWith(o, Container{INFEVersion: 2}) }

// HEICWith is HEIC for a container that is put together in another way.
func HEICWith(o Options, c Container) []byte {
	if c.INFEVersion == 0 {
		c.INFEVersion = 2
	}
	exifItem := make([]byte, 4)
	if c.NoPrefix {
		exifItem = append(exifItem, TIFF(o)...)
	} else {
		binary.BigEndian.PutUint32(exifItem, 6)
		exifItem = append(exifItem, "Exif\x00\x00"...)
		exifItem = append(exifItem, TIFF(o)...)
	}
	picture := []byte("not a real picture")

	ftyp := box("ftyp", []byte("heic"), []byte{0, 0, 0, 0}, []byte("mif1"), []byte("heic"))
	mdatHeader := 8
	// The meta box has the same size whatever the offsets in it are, so it is built twice: once to measure it.
	meta := func(offsetOfData int) []byte {
		return metaBox(c, offsetOfData, len(picture), offsetOfData+len(picture), len(exifItem))
	}
	metaLen := len(meta(0))
	var out bytes.Buffer
	out.Write(ftyp)
	if c.MetaAtEnd {
		dataStart := out.Len() + mdatHeader
		out.Write(box("mdat", picture, exifItem))
		out.Write(meta(dataStart))
		return out.Bytes()
	}
	dataStart := out.Len() + metaLen + mdatHeader
	out.Write(meta(dataStart))
	out.Write(box("mdat", picture, exifItem))
	return out.Bytes()
}

func box(typ string, parts ...[]byte) []byte {
	var payload []byte
	for _, p := range parts {
		payload = append(payload, p...)
	}
	b := make([]byte, 8, 8+len(payload))
	binary.BigEndian.PutUint32(b, uint32(8+len(payload)))
	copy(b[4:], typ)
	return append(b, payload...)
}

func fullBox(typ string, version byte, parts ...[]byte) []byte {
	return box(typ, append([][]byte{{version, 0, 0, 0}}, parts...)...)
}

func be16(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }
func be32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }

func metaBox(c Container, pictureAt, pictureLen, exifAt, exifLen int) []byte {
	type item struct {
		id      int
		typ     string
		at, len int
	}
	items := []item{{1, "hvc1", pictureAt, pictureLen}}
	if !c.NoExif {
		items = append(items, item{2, "Exif", exifAt, exifLen})
		if c.ExifFirst {
			items[0], items[1] = items[1], items[0]
		}
	}

	// iinf: the list of items
	iinf := [][]byte{}
	if c.IINFVersion == 0 {
		iinf = append(iinf, be16(len(items)))
	} else {
		iinf = append(iinf, be32(len(items)))
	}
	for _, it := range items {
		var entry [][]byte
		if c.INFEVersion == 3 {
			entry = [][]byte{be32(it.id), be16(0), []byte(it.typ), {0}}
		} else {
			entry = [][]byte{be16(it.id), be16(0), []byte(it.typ), {0}}
		}
		iinf = append(iinf, fullBox("infe", byte(c.INFEVersion), entry...))
	}

	// iloc: where each item is. Four-byte offsets and lengths, no base offset, no extent index.
	iloc := [][]byte{{0x44, 0x00}}
	if c.ILOCVersion < 2 {
		iloc = append(iloc, be16(len(items)))
	} else {
		iloc = append(iloc, be32(len(items)))
	}
	for _, it := range items {
		if c.ILOCVersion < 2 {
			iloc = append(iloc, be16(it.id))
		} else {
			iloc = append(iloc, be32(it.id))
		}
		if c.ILOCVersion >= 1 {
			iloc = append(iloc, be16(0)) // construction method 0: the offset is in the file
		}
		iloc = append(iloc, be16(0), be16(1), be32(it.at), be32(it.len)) // data reference, one extent
	}

	hdlr := fullBox("hdlr", 0, be32(0), []byte("pict"), make([]byte, 12), []byte{0})
	pitm := fullBox("pitm", 0, be16(1))
	return fullBox("meta", 0, hdlr, pitm, fullBox("iinf", byte(c.IINFVersion), iinf...), fullBox("iloc", byte(c.ILOCVersion), iloc...))
}
