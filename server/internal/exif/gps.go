package exif

import (
	"encoding/binary"
	"math"
)

const (
	typeASCII     = 2
	typeRational  = 5
	typeSRational = 10
)

// position reads where the picture was taken from the GPS directory of the EXIF data. The bool is false when the
// directory holds no usable position: a camera that has no fix writes a directory without one, or with 0, 0.
func position(b []byte, bo binary.ByteOrder, gps []entry) (lat, lon float64, ok bool) {
	var latRef, lonRef byte
	var latValues, lonValues []float64
	for _, e := range gps {
		switch e.tag {
		case 0x0001:
			latRef = reference(e)
		case 0x0002:
			latValues, _ = rationals(b, bo, e)
		case 0x0003:
			lonRef = reference(e)
		case 0x0004:
			lonValues, _ = rationals(b, bo, e)
		}
	}
	lat, latOK := degrees(latValues)
	lon, lonOK := degrees(lonValues)
	if !latOK || !lonOK {
		return 0, 0, false
	}
	switch latRef {
	case 'N':
	case 'S':
		lat = -lat
	default: // without N or S the hemisphere is a guess, and a wrong guess puts the picture on another continent
		return 0, 0, false
	}
	switch lonRef {
	case 'E':
	case 'W':
		lon = -lon
	default:
		return 0, 0, false
	}
	if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return 0, 0, false
	}
	if lat == 0 && lon == 0 { // what a camera writes when it has no fix
		return 0, 0, false
	}
	return lat, lon, true
}

// reference reads the letter that says north or south, east or west. It is zero when the entry is not a letter.
func reference(e entry) byte {
	if e.typ != typeASCII || e.count < 1 || e.count > 4 { // up to four characters are kept in the entry itself
		return 0
	}
	c := e.raw[0]
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	return c
}

// rationals reads the numbers of an entry that holds fractions (RATIONAL, or SRATIONAL as a few programs write them).
// A fraction with 0 below the line is not a number.
func rationals(b []byte, bo binary.ByteOrder, e entry) ([]float64, bool) {
	if (e.typ != typeRational && e.typ != typeSRational) || e.count < 1 || e.count > 3 {
		return nil, false
	}
	start := uint64(e.long(bo))
	end := start + 8*uint64(e.count)
	if end > uint64(len(b)) {
		return nil, false
	}
	out := make([]float64, e.count)
	for i := range out {
		at := start + 8*uint64(i)
		num, den := bo.Uint32(b[at:at+4]), bo.Uint32(b[at+4:at+8])
		if den == 0 {
			return nil, false
		}
		if e.typ == typeSRational {
			out[i] = float64(int32(num)) / float64(int32(den))
		} else {
			out[i] = float64(num) / float64(den)
		}
	}
	return out, true
}

// degrees turns degrees, minutes and seconds into degrees. Minutes and seconds may be left out: some programs write
// decimal degrees alone, or degrees with decimal minutes. The sign comes from the reference letter, so a negative
// number is not a position.
func degrees(v []float64) (float64, bool) {
	if len(v) == 0 {
		return 0, false
	}
	total := v[0]
	if len(v) > 1 {
		total += v[1] / 60
	}
	if len(v) > 2 {
		total += v[2] / 3600
	}
	for i, x := range v {
		if x < 0 || math.IsNaN(x) || math.IsInf(x, 0) || (i > 0 && x > 60) {
			return 0, false
		}
	}
	return total, true
}
