package indexer

import (
	"encoding/binary"
	"io"
	"strings"
	"time"
)

// exifTakenAt reads the moment a JPEG was taken from its EXIF data.
// EXIF stores the local time without a time zone, so the result is that clock time read as UTC.
// It returns false when the file has no EXIF date.
func exifTakenAt(r io.ReaderAt, size int64) (time.Time, bool) {
	var soi [2]byte
	if _, err := r.ReadAt(soi[:], 0); err != nil || soi[0] != 0xFF || soi[1] != 0xD8 {
		return time.Time{}, false
	}
	off := int64(2)
	for off+4 <= size {
		var hdr [4]byte
		if _, err := r.ReadAt(hdr[:], off); err != nil || hdr[0] != 0xFF {
			return time.Time{}, false
		}
		marker := hdr[1]
		if marker == 0xD9 || marker == 0xDA { // end of image, or start of the picture data: no EXIF after this
			return time.Time{}, false
		}
		segLen := int64(binary.BigEndian.Uint16(hdr[2:4]))
		if segLen < 2 {
			return time.Time{}, false
		}
		if marker == 0xE1 && segLen >= 8 {
			buf := make([]byte, segLen-2)
			if _, err := io.ReadFull(io.NewSectionReader(r, off+4, segLen-2), buf); err != nil {
				return time.Time{}, false
			}
			if len(buf) >= 6 && string(buf[:6]) == "Exif\x00\x00" {
				return parseTIFFDate(buf[6:])
			}
		}
		off += 2 + segLen
	}
	return time.Time{}, false
}

type ifdEntry struct {
	tag, typ uint16
	count    uint32
	value    uint32 // the value itself or an offset, as stored in the file
}

func readIFD(b []byte, bo binary.ByteOrder, offset int) []ifdEntry {
	if offset < 0 || offset+2 > len(b) {
		return nil
	}
	n := int(bo.Uint16(b[offset : offset+2]))
	var out []ifdEntry
	for i := 0; i < n; i++ {
		e := offset + 2 + i*12
		if e+12 > len(b) {
			break
		}
		out = append(out, ifdEntry{
			tag:   bo.Uint16(b[e : e+2]),
			typ:   bo.Uint16(b[e+2 : e+4]),
			count: bo.Uint32(b[e+4 : e+8]),
			value: bo.Uint32(b[e+8 : e+12]),
		})
	}
	return out
}

func asciiAt(b []byte, e ifdEntry) (string, bool) {
	const asciiType = 2
	if e.typ != asciiType || e.count < 2 || e.count > 64 {
		return "", false
	}
	start, end := int(e.value), int(e.value)+int(e.count)
	if start < 0 || end > len(b) || start > end {
		return "", false
	}
	return strings.TrimRight(string(b[start:end]), "\x00 "), true
}

func parseTIFFDate(b []byte) (time.Time, bool) {
	if len(b) < 8 {
		return time.Time{}, false
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return time.Time{}, false
	}
	if bo.Uint16(b[2:4]) != 42 {
		return time.Time{}, false
	}
	ifd0 := readIFD(b, bo, int(bo.Uint32(b[4:8])))

	var exifIFD []ifdEntry
	var plain *ifdEntry
	for i := range ifd0 {
		switch ifd0[i].tag {
		case 0x8769: // pointer to the EXIF sub-IFD
			exifIFD = readIFD(b, bo, int(ifd0[i].value))
		case 0x0132: // DateTime (when the file was last changed)
			plain = &ifd0[i]
		}
	}
	for _, wanted := range []uint16{0x9003, 0x9004} { // DateTimeOriginal, then DateTimeDigitized
		for _, e := range exifIFD {
			if e.tag == wanted {
				if s, ok := asciiAt(b, e); ok {
					if t, ok := parseExifTime(s); ok {
						return t, true
					}
				}
			}
		}
	}
	if plain != nil {
		if s, ok := asciiAt(b, *plain); ok {
			return parseExifTime(s)
		}
	}
	return time.Time{}, false
}

func parseExifTime(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006:01:02 15:04:05", s, time.UTC)
	if err != nil || t.Year() < 1900 {
		return time.Time{}, false
	}
	return t, true
}
