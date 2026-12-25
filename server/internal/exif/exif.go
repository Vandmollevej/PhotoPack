// Package exif reads the few EXIF fields PhotoPack needs from a JPEG file: when the picture was taken
// and how it is turned.
package exif

import (
	"encoding/binary"
	"io"
	"strings"
	"time"
)

// Info is what could be read.
type Info struct {
	// TakenAt is the clock time the picture was taken, read as UTC because EXIF stores no time zone.
	// It is the zero time when the file has no date.
	TakenAt time.Time
	// Orientation is 1 to 8 as in the EXIF standard (1 is upright). It is 1 when the file does not say.
	Orientation int
}

// Read reads Info from a JPEG file. The bool is false when the file is not a JPEG or has no EXIF block.
func Read(r io.ReaderAt, size int64) (Info, bool) {
	info := Info{Orientation: 1}
	block, ok := findTIFF(r, size)
	if !ok {
		return info, false
	}
	parseTIFF(block, &info)
	return info, true
}

// findTIFF returns the TIFF data inside the EXIF segment of a JPEG.
func findTIFF(r io.ReaderAt, size int64) ([]byte, bool) {
	var soi [2]byte
	if _, err := r.ReadAt(soi[:], 0); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return nil, false
	}
	off := int64(2)
	for off+4 <= size {
		var hdr [4]byte
		if _, err := r.ReadAt(hdr[:], off); err != nil || hdr[0] != 0xFF {
			return nil, false
		}
		marker := hdr[1]
		switch marker {
		case 0xFF: // a fill byte between segments
			off++
			continue
		case 0xD9, 0xDA: // end of image, or the start of the picture data: no EXIF after this
			return nil, false
		}
		segLen := int64(binary.BigEndian.Uint16(hdr[2:4]))
		if segLen < 2 {
			return nil, false
		}
		if marker == 0xE1 && segLen >= 8 {
			buf := make([]byte, segLen-2)
			if _, err := io.ReadFull(io.NewSectionReader(r, off+4, segLen-2), buf); err != nil {
				return nil, false
			}
			if len(buf) >= 6 && string(buf[:6]) == "Exif\x00\x00" {
				return buf[6:], true
			}
		}
		off += 2 + segLen
	}
	return nil, false
}

type entry struct {
	tag, typ uint16
	count    uint32
	raw      [4]byte // the value, or the offset of the value, as stored in the file
}

func (e entry) short(bo binary.ByteOrder) (uint16, bool) {
	const typeShort = 3
	if e.typ != typeShort || e.count < 1 {
		return 0, false
	}
	return bo.Uint16(e.raw[:2]), true
}

func (e entry) long(bo binary.ByteOrder) uint32 { return bo.Uint32(e.raw[:]) }

func readIFD(b []byte, bo binary.ByteOrder, offset uint32) []entry {
	if uint64(offset)+2 > uint64(len(b)) {
		return nil
	}
	n := int(bo.Uint16(b[offset : offset+2]))
	var out []entry
	for i := 0; i < n; i++ {
		at := uint64(offset) + 2 + uint64(i)*12
		if at+12 > uint64(len(b)) {
			break
		}
		e := entry{
			tag:   bo.Uint16(b[at : at+2]),
			typ:   bo.Uint16(b[at+2 : at+4]),
			count: bo.Uint32(b[at+4 : at+8]),
		}
		copy(e.raw[:], b[at+8:at+12])
		out = append(out, e)
	}
	return out
}

func ascii(b []byte, bo binary.ByteOrder, e entry) (string, bool) {
	const typeASCII = 2
	if e.typ != typeASCII || e.count < 2 || e.count > 64 {
		return "", false
	}
	start := uint64(e.long(bo))
	end := start + uint64(e.count)
	if end > uint64(len(b)) {
		return "", false
	}
	return strings.TrimRight(string(b[start:end]), "\x00 "), true
}

func parseTIFF(b []byte, info *Info) {
	if len(b) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	if bo.Uint16(b[2:4]) != 42 {
		return
	}
	ifd0 := readIFD(b, bo, bo.Uint32(b[4:8]))

	var exifIFD []entry
	var fileTime *entry
	for i := range ifd0 {
		switch ifd0[i].tag {
		case 0x0112: // Orientation
			if v, ok := ifd0[i].short(bo); ok && v >= 1 && v <= 8 {
				info.Orientation = int(v)
			}
		case 0x8769: // pointer to the EXIF sub-IFD
			exifIFD = readIFD(b, bo, ifd0[i].long(bo))
		case 0x0132: // DateTime (when the file was last changed)
			fileTime = &ifd0[i]
		}
	}
	for _, wanted := range []uint16{0x9003, 0x9004} { // DateTimeOriginal, then DateTimeDigitized
		for _, e := range exifIFD {
			if e.tag != wanted {
				continue
			}
			if s, ok := ascii(b, bo, e); ok {
				if t, ok := parseTime(s); ok {
					info.TakenAt = t
					return
				}
			}
		}
	}
	if fileTime != nil {
		if s, ok := ascii(b, bo, *fileTime); ok {
			if t, ok := parseTime(s); ok {
				info.TakenAt = t
			}
		}
	}
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006:01:02 15:04:05", s, time.UTC)
	if err != nil || t.Year() < 1900 {
		return time.Time{}, false
	}
	return t, true
}
