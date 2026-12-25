package exif

import (
	"bytes"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
)

func read(data []byte) (Info, bool) {
	return Read(bytes.NewReader(data), int64(len(data)))
}

func TestDateInBothByteOrders(t *testing.T) {
	want := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	for _, big := range []bool{false, true} {
		info, ok := read(exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", BigEndian: big}))
		if !ok || !info.TakenAt.Equal(want) || info.Orientation != 1 {
			t.Errorf("big-endian=%v: %+v %v", big, info, ok)
		}
	}
}

func TestOrientationInBothByteOrders(t *testing.T) {
	for _, big := range []bool{false, true} {
		for o := 1; o <= 8; o++ {
			info, ok := read(exiftest.JPEG(exiftest.Options{Orientation: o, BigEndian: big}))
			if !ok || info.Orientation != o || !info.TakenAt.IsZero() {
				t.Errorf("big-endian=%v orientation %d: %+v %v", big, o, info, ok)
			}
		}
		info, ok := read(exiftest.JPEG(exiftest.Options{Orientation: 6, Date: "2024:05:06 07:08:09", BigEndian: big}))
		if !ok || info.Orientation != 6 || info.TakenAt.Year() != 2024 {
			t.Errorf("both fields, big-endian=%v: %+v %v", big, info, ok)
		}
	}
}

func TestOrientationOutOfRangeIsIgnored(t *testing.T) {
	for _, o := range []int{9, 200} {
		if info, _ := read(exiftest.JPEG(exiftest.Options{Orientation: o})); info.Orientation != 1 {
			t.Errorf("orientation %d gave %d", o, info.Orientation)
		}
	}
}

func TestFillBytesBetweenSegmentsAreSkipped(t *testing.T) {
	data := exiftest.JPEG(exiftest.Options{Orientation: 3})
	padded := append([]byte{data[0], data[1], 0xFF, 0xFF}, data[2:]...)
	if info, ok := read(padded); !ok || info.Orientation != 3 {
		t.Fatalf("%+v %v", info, ok)
	}
}

func TestMissingOrBrokenData(t *testing.T) {
	good := exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"})
	for name, data := range map[string][]byte{
		"empty":      {},
		"not a jpeg": []byte("hello world"),
		"no exif":    {0xFF, 0xD8, 0xFF, 0xD9},
		"cut short":  good[:20],
	} {
		if info, ok := read(data); ok || !info.TakenAt.IsZero() || info.Orientation != 1 {
			t.Errorf("%s: %+v %v", name, info, ok)
		}
	}
	for name, date := range map[string]string{
		"impossible": "0000:00:00 00:00:00",
		"not a date": "hello, this is not",
	} {
		info, ok := read(exiftest.JPEG(exiftest.Options{Date: date}))
		if !ok || !info.TakenAt.IsZero() {
			t.Errorf("%s: %+v %v", name, info, ok)
		}
	}
}
