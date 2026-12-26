package exif

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// Writing is the only thing in this package that makes a new file, and it is as small as it can be: of a JPEG file it
// changes the EXIF segment and nothing else. Everything before the segment and everything after it is kept byte for byte,
// and inside the segment everything that was there is still there, at the place where it was (the GPS block is added at
// the end of the TIFF data, and a first directory that has to grow is copied to the end), so the offsets of the maker notes
// and of the thumbnail stay right.

// Errors of the writer.
var (
	// ErrNotJPEG is returned for a file that is not a JPEG file.
	ErrNotJPEG = errors.New("not a JPEG file")
	// ErrDamaged is returned for a JPEG file or EXIF data that cannot be read as they should be.
	ErrDamaged = errors.New("the EXIF data of the file is damaged")
	// ErrTooLarge is returned when the EXIF data would not fit in the 64 kilobytes that a JPEG segment can hold.
	ErrTooLarge = errors.New("the EXIF data would be too large for a JPEG segment")
	// ErrNotChanged is returned when the file does not have the position that it is said to have.
	ErrNotChanged = errors.New("the file does not have the position that was written")
)

// Segment is the EXIF segment of a JPEG file as it was, from the marker to the end of its data. Present is false for a
// file that had none.
type Segment struct {
	Present bool
	Bytes   []byte
}

// jpegSegments finds the EXIF segment of a JPEG file: where it starts (at its 0xFF) and ends, and where a new one is to go
// when there is none (after the start of the image and after a JFIF segment, as cameras put it).
func jpegSegments(data []byte) (start, end, insertAt int, found bool, err error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, 0, false, ErrNotJPEG
	}
	insertAt = 2
	off := 2
	for off+4 <= len(data) {
		if data[off] != 0xFF {
			return 0, 0, 0, false, ErrDamaged
		}
		marker := data[off+1]
		if marker == 0xFF { // a fill byte
			off++
			continue
		}
		if marker == 0xD9 || marker == 0xDA { // the end of the image, or the start of its data: no more segments
			return 0, 0, insertAt, false, nil
		}
		length := int(binary.BigEndian.Uint16(data[off+2 : off+4]))
		if length < 2 || off+2+length > len(data) {
			return 0, 0, 0, false, ErrDamaged
		}
		payload := data[off+4 : off+2+length]
		switch {
		case marker == 0xE1 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")):
			return off, off + 2 + length, insertAt, true, nil
		case marker == 0xE0 && bytes.HasPrefix(payload, []byte("JFIF\x00")) && off == insertAt:
			insertAt = off + 2 + length
		}
		off += 2 + length
	}
	return 0, 0, insertAt, false, nil
}

// SetPosition returns the JPEG file with a position in its EXIF data (a GPS block with the latitude and the longitude, in
// degrees: north and east are positive), and the EXIF segment that the file had, so that [RestoreSegment] can put it back.
// The file is checked before it is given back: reading it must give the position, and everything of the file outside the
// EXIF segment must be the same.
func SetPosition(data []byte, lat, lon float64) ([]byte, Segment, error) {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil, Segment{}, errors.New("that is not a position")
	}
	start, end, insertAt, found, err := jpegSegments(data)
	if err != nil {
		return nil, Segment{}, err
	}
	var before Segment
	var tiff []byte
	if found {
		before = Segment{Present: true, Bytes: append([]byte(nil), data[start:end]...)}
		tiff, err = tiffWithGPS(data[start+4+6:end], lat, lon)
		if err != nil {
			return nil, Segment{}, err
		}
	} else {
		tiff = newTIFFWithGPS(lat, lon)
		start, end = insertAt, insertAt
	}
	segment, err := exifSegment(tiff)
	if err != nil {
		return nil, Segment{}, err
	}
	out := make([]byte, 0, len(data)-(end-start)+len(segment))
	out = append(out, data[:start]...)
	out = append(out, segment...)
	out = append(out, data[end:]...)

	info, ok := Read(bytes.NewReader(out), int64(len(out)))
	if !ok || !info.HasPosition || math.Abs(info.Latitude-lat) > 1e-6 || math.Abs(info.Longitude-lon) > 1e-6 {
		return nil, Segment{}, errors.New("the position that was written cannot be read back")
	}
	return out, before, nil
}

// RestoreSegment returns the JPEG file with the EXIF segment that it had before [SetPosition]: the segment that was there is
// replaced by it, or taken out when the file had none. The file must still have the position that was written (lat and lon),
// or it has been changed by somebody else since, and ErrNotChanged is returned.
func RestoreSegment(data []byte, before Segment, lat, lon float64) ([]byte, error) {
	start, end, _, found, err := jpegSegments(data)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotChanged
	}
	info, ok := Read(bytes.NewReader(data), int64(len(data)))
	if !ok || !info.HasPosition || math.Abs(info.Latitude-lat) > 1e-6 || math.Abs(info.Longitude-lon) > 1e-6 {
		return nil, ErrNotChanged
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[:start]...)
	if before.Present {
		out = append(out, before.Bytes...)
	}
	out = append(out, data[end:]...)
	return out, nil
}

// exifSegment wraps TIFF data in an EXIF segment.
func exifSegment(tiff []byte) ([]byte, error) {
	length := 2 + 6 + len(tiff)
	if length > 0xFFFF {
		return nil, ErrTooLarge
	}
	seg := make([]byte, 0, 2+length)
	seg = append(seg, 0xFF, 0xE1, byte(length>>8), byte(length))
	seg = append(seg, "Exif\x00\x00"...)
	return append(seg, tiff...), nil
}

// gpsBlock is the GPS directory of a position at the offset base of TIFF data: the version, the two letters and the two
// numbers (degrees, minutes and seconds as fractions), with the numbers after the directory.
func gpsBlock(bo binary.ByteOrder, base uint32, lat, lon float64) []byte {
	const entries = 5
	dataAt := base + 2 + entries*12 + 4
	var b bytes.Buffer
	put16 := func(v uint16) { var t [2]byte; bo.PutUint16(t[:], v); b.Write(t[:]) }
	put32 := func(v uint32) { var t [4]byte; bo.PutUint32(t[:], v); b.Write(t[:]) }
	entry := func(tag, typ uint16, count uint32, value [4]byte) {
		put16(tag)
		put16(typ)
		put32(count)
		b.Write(value[:])
	}
	offset := func(v uint32) (out [4]byte) { bo.PutUint32(out[:], v); return }
	letters := func(a byte) [4]byte { return [4]byte{a, 0, 0, 0} }

	latRef, lonRef := byte('N'), byte('E')
	if lat < 0 {
		latRef = 'S'
	}
	if lon < 0 {
		lonRef = 'W'
	}
	put16(entries)
	entry(0x0000, 1, 4, [4]byte{2, 3, 0, 0})
	entry(0x0001, typeASCII, 2, letters(latRef))
	entry(0x0002, typeRational, 3, offset(dataAt))
	entry(0x0003, typeASCII, 2, letters(lonRef))
	entry(0x0004, typeRational, 3, offset(dataAt+24))
	put32(0) // no next directory
	for _, v := range []float64{lat, lon} {
		for _, r := range degreesMinutesSeconds(math.Abs(v)) {
			put32(r[0])
			put32(r[1])
		}
	}
	return b.Bytes()
}

// degreesMinutesSeconds splits an angle into whole degrees, whole minutes and seconds with four decimals, as fractions.
func degreesMinutesSeconds(v float64) [3][2]uint32 {
	d := math.Floor(v)
	m := math.Floor((v - d) * 60)
	s := math.Round(((v-d)*60 - m) * 60 * 10000) // seconds, in units of 0.0001
	if s >= 600000 {                             // rounding gave 60 seconds
		s -= 600000
		m++
	}
	if m >= 60 {
		m -= 60
		d++
	}
	return [3][2]uint32{{uint32(d), 1}, {uint32(m), 1}, {uint32(s), 10000}}
}

func align2(n int) int { return n + n%2 }

// tiffWithGPS returns the TIFF data of the EXIF segment with a GPS block for the position. The data that was there is kept
// as it was: the block goes at the end, and the first directory points to it. When the first directory has no pointer to a
// GPS block it is copied to the end, with one more entry, and the header points to the copy.
func tiffWithGPS(tiff []byte, lat, lon float64) ([]byte, error) {
	if len(tiff) < 8 {
		return nil, ErrDamaged
	}
	var bo binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return nil, ErrDamaged
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return nil, ErrDamaged
	}
	ifd0 := int(bo.Uint32(tiff[4:8]))
	if ifd0 < 8 || ifd0+2 > len(tiff) {
		return nil, ErrDamaged
	}
	n := int(bo.Uint16(tiff[ifd0 : ifd0+2]))
	entriesEnd := ifd0 + 2 + 12*n
	if entriesEnd+4 > len(tiff) {
		return nil, ErrDamaged
	}

	out := append([]byte(nil), tiff...)
	for len(out)%2 != 0 {
		out = append(out, 0)
	}
	gpsAt := len(out)
	out = append(out, gpsBlock(bo, uint32(gpsAt), lat, lon)...)

	pointer := [12]byte{}
	bo.PutUint16(pointer[0:2], 0x8825)
	bo.PutUint16(pointer[2:4], 4) // LONG
	bo.PutUint32(pointer[4:8], 1)
	bo.PutUint32(pointer[8:12], uint32(gpsAt))

	for i := 0; i < n; i++ { // a first directory that already points to a GPS block now points to the new one
		at := ifd0 + 2 + 12*i
		if bo.Uint16(out[at:at+2]) == 0x8825 {
			copy(out[at:at+12], pointer[:])
			return out, nil
		}
	}

	// A copy of the first directory, with the pointer in the place that keeps the tags in order.
	for len(out)%2 != 0 {
		out = append(out, 0)
	}
	copyAt := len(out)
	var dir bytes.Buffer
	var count [2]byte
	bo.PutUint16(count[:], uint16(n+1))
	dir.Write(count[:])
	inserted := false
	for i := 0; i < n; i++ {
		entry := tiff[ifd0+2+12*i : ifd0+2+12*i+12]
		if !inserted && bo.Uint16(entry[0:2]) > 0x8825 {
			dir.Write(pointer[:])
			inserted = true
		}
		dir.Write(entry)
	}
	if !inserted {
		dir.Write(pointer[:])
	}
	dir.Write(tiff[entriesEnd : entriesEnd+4]) // the pointer to the next directory
	out = append(out, dir.Bytes()...)
	bo.PutUint32(out[4:8], uint32(copyAt))
	return out, nil
}

// newTIFFWithGPS is the TIFF data of a file that had no EXIF data: a first directory with only the pointer, and the block.
func newTIFFWithGPS(lat, lon float64) []byte {
	bo := binary.LittleEndian
	b := make([]byte, 8, 64)
	copy(b, "II*\x00")
	bo.PutUint32(b[4:8], 8)
	var dir [2 + 12 + 4]byte
	bo.PutUint16(dir[0:2], 1)
	bo.PutUint16(dir[2:4], 0x8825)
	bo.PutUint16(dir[4:6], 4)
	bo.PutUint32(dir[6:10], 1)
	bo.PutUint32(dir[10:14], uint32(len(b)+len(dir)))
	b = append(b, dir[:]...)
	return append(b, gpsBlock(bo, uint32(len(b)), lat, lon)...)
}
