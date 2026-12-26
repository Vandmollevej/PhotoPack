package exif

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
)

// A JPEG file that starts with the JFIF segment that cameras write, and has no EXIF data.
func jfifOnly() []byte {
	jfif := []byte{0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
	out := []byte{0xFF, 0xD8}
	out = append(out, jfif...)
	return append(out, 0xFF, 0xDA, 0x00, 0x02, 0x11, 0x22, 0x33, 0xFF, 0xD9)
}

// withXMP puts an XMP segment, as editing programs write, right after the start of the file.
func withXMP(jpeg []byte) []byte {
	xmp := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), "<x:xmpmeta/>"...)
	seg := []byte{0xFF, 0xE1, byte((len(xmp) + 2) >> 8), byte(len(xmp) + 2)}
	seg = append(seg, xmp...)
	out := append([]byte{}, jpeg[:2]...)
	out = append(out, seg...)
	return append(out, jpeg[2:]...)
}

func closeTo(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestAPositionIsWrittenIntoFilesAndTakenOutAgainByteForByte(t *testing.T) {
	files := map[string][]byte{
		"no EXIF at all":                      {0xFF, 0xD8, 0xFF, 0xD9},
		"JFIF and no EXIF":                    jfifOnly(),
		"date and turn, no position":          exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6}),
		"the same, big-endian":                exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6, BigEndian: true}),
		"turn only":                           exiftest.JPEG(exiftest.Options{Orientation: 3}),
		"another position":                    exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", GPS: exiftest.Position(10.5, 20.25)}),
		"another position, big-endian":        exiftest.JPEG(exiftest.Options{GPS: exiftest.Position(-33.8, 151.2), BigEndian: true}),
		"a block that has no position in it":  exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", GPS: &exiftest.GPS{}}),
		"XMP before the EXIF data":            withXMP(exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"})),
		"XMP and no EXIF data":                withXMP(jfifOnly()),
		"a picture after the end of the file": append(exiftest.JPEG(exiftest.Options{Orientation: 8}), "a video that is tied to the end of the file"...),
	}
	positions := [][2]float64{{55.6761, 12.5683}, {-33.8688, 151.2093}, {40.7128, -74.006}, {-34.6037, -58.3816}, {0.00001, -0.00001}}
	for name, data := range files {
		for _, p := range positions {
			out, before, err := SetPosition(data, p[0], p[1])
			if err != nil {
				t.Fatalf("%s %v: %v", name, p, err)
			}
			info, ok := Read(bytes.NewReader(out), int64(len(out)))
			if !ok || !info.HasPosition || !closeTo(info.Latitude, p[0]) || !closeTo(info.Longitude, p[1]) {
				t.Fatalf("%s %v: read back %+v %v", name, p, info, ok)
			}
			// What the file said besides the position is still there.
			was, _ := Read(bytes.NewReader(data), int64(len(data)))
			if info.Orientation != was.Orientation || !info.TakenAt.Equal(was.TakenAt) {
				t.Errorf("%s: the date or the turn changed: %+v, was %+v", name, info, was)
			}
			// Nothing outside the EXIF segment changed.
			start, end, insertAt, found, _ := jpegSegments(data)
			if !found {
				start, end = insertAt, insertAt
			}
			if !bytes.Equal(out[:start], data[:start]) || !bytes.HasSuffix(out, data[end:]) {
				t.Errorf("%s: something outside the EXIF segment changed", name)
			}
			if before.Present != found || (found && !bytes.Equal(before.Bytes, data[start:end])) {
				t.Errorf("%s: the segment that was there is not given back: %+v", name, before)
			}
			// And the file can be given back what it was, to the last byte.
			restored, err := RestoreSegment(out, before, p[0], p[1])
			if err != nil || !bytes.Equal(restored, data) {
				t.Fatalf("%s %v: the file is not what it was: %v", name, p, err)
			}
		}
	}
}

func TestWhatWasInTheExifDataStaysWhereItWas(t *testing.T) {
	// The offsets inside the EXIF data (maker notes, the thumbnail) keep being right only if nothing moves: the old data is a
	// prefix of the new, but for the pointer of the header that says where the first directory is.
	data := exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6})
	out, _, err := SetPosition(data, 55.6761, 12.5683)
	if err != nil {
		t.Fatal(err)
	}
	oldTIFF, _ := findTIFF(bytes.NewReader(data), int64(len(data)))
	newTIFF, _ := findTIFF(bytes.NewReader(out), int64(len(out)))
	if len(newTIFF) <= len(oldTIFF) || !bytes.Equal(newTIFF[:4], oldTIFF[:4]) || !bytes.Equal(newTIFF[8:len(oldTIFF)], oldTIFF[8:]) {
		t.Fatalf("the old EXIF data was moved or changed: %d bytes became %d", len(oldTIFF), len(newTIFF))
	}

	// With a first directory that already points to a GPS block, only that pointer changes.
	data = exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", GPS: exiftest.Position(10, 20)})
	out, _, err = SetPosition(data, 55.6761, 12.5683)
	if err != nil {
		t.Fatal(err)
	}
	oldTIFF, _ = findTIFF(bytes.NewReader(data), int64(len(data)))
	newTIFF, _ = findTIFF(bytes.NewReader(out), int64(len(out)))
	differing := 0
	for i := range oldTIFF {
		if oldTIFF[i] != newTIFF[i] {
			differing++
		}
	}
	if differing > 4 || len(newTIFF) <= len(oldTIFF) {
		t.Fatalf("only the pointer to the block should change, and %d bytes did", differing)
	}
	info, _ := Read(bytes.NewReader(out), int64(len(out)))
	if !info.TakenAt.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
		t.Fatalf("the date was lost: %+v", info)
	}
}

func TestAPositionNearTheEdgesOfTheNumbersIsWrittenRight(t *testing.T) {
	for _, p := range [][2]float64{
		{59.99999999, 179.99999999}, {-89.99999999, -179.99999999}, {89.99999, 0.00001}, {10.999999999, 11.0000000001},
		{44.9999999, 12.999999995}, {1.0 / 3, 2.0 / 3}, {90, 180}, {-90, -180},
	} {
		out, _, err := SetPosition(exiftest.JPEG(exiftest.Options{Orientation: 1}), p[0], p[1])
		if err != nil {
			t.Fatalf("%v: %v", p, err)
		}
		info, ok := Read(bytes.NewReader(out), int64(len(out)))
		if !ok || !info.HasPosition || math.Abs(info.Latitude-p[0]) > 1e-5 || math.Abs(info.Longitude-p[1]) > 1e-5 {
			t.Errorf("%v: %+v %v", p, info, ok)
		}
	}
}

func TestWhatCannotBeWrittenIsRefusedAndNeverHalfWritten(t *testing.T) {
	good := exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"})
	nan := math.NaN()
	for name, tc := range map[string]struct {
		data     []byte
		lat, lon float64
		want     error
	}{
		"text":                   {[]byte("hello, this is not a picture"), 1, 2, ErrNotJPEG},
		"nothing":                {nil, 1, 2, ErrNotJPEG},
		"a HEIC file":            {exiftest.HEIC(exiftest.Options{Date: "2024:05:06 07:08:09"}), 1, 2, ErrNotJPEG},
		"a segment that is cut":  {good[:len(good)-3], 1, 2, ErrDamaged},
		"north of the pole":      {good, 91, 2, nil},
		"beyond the date line":   {good, 1, 181, nil},
		"not a number":           {good, nan, 2, nil},
		"the position 0, 0":      {good, 0, 0, nil},
		"EXIF data that is damaged": {damagedTIFF(), 1, 2, ErrDamaged},
	} {
		out, _, err := SetPosition(tc.data, tc.lat, tc.lon)
		if err == nil || out != nil {
			t.Errorf("%s: written", name)
			continue
		}
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
}

// damagedTIFF is a JPEG file whose EXIF segment says that the first directory is far outside the data.
func damagedTIFF() []byte {
	tiff := []byte("II*\x00\xFF\xFF\xFF\x7F")
	seg := append([]byte{0xFF, 0xE1, 0, byte(2 + 6 + len(tiff))}, "Exif\x00\x00"...)
	seg = append(seg, tiff...)
	return append(append([]byte{0xFF, 0xD8}, seg...), 0xFF, 0xD9)
}

func TestExifDataThatWouldNotFitInTheSegmentIsRefused(t *testing.T) {
	// A segment that is as long as a segment can be: the block of the position has no room.
	tiff := exiftest.TIFF(exiftest.Options{Date: "2024:05:06 07:08:09"})
	tiff = append(tiff, make([]byte, 0xFFFF-2-6-len(tiff))...)
	seg := []byte{0xFF, 0xE1, 0xFF, 0xFF}
	seg = append(seg, "Exif\x00\x00"...)
	seg = append(seg, tiff...)
	data := append(append([]byte{0xFF, 0xD8}, seg...), 0xFF, 0xD9)
	if _, _, err := SetPosition(data, 55, 12); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("%v", err)
	}
}

func TestAFileThatHasChangedIsNotGivenBackItsOldSegment(t *testing.T) {
	data := exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"})
	out, before, err := SetPosition(data, 55.6761, 12.5683)
	if err != nil {
		t.Fatal(err)
	}
	// Somebody gave the file another position since.
	other, _, err := SetPosition(out, 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSegment(other, before, 55.6761, 12.5683); !errors.Is(err, ErrNotChanged) {
		t.Fatalf("a file with another position: %v", err)
	}
	// Somebody took the EXIF data out.
	if _, err := RestoreSegment([]byte{0xFF, 0xD8, 0xFF, 0xD9}, before, 55.6761, 12.5683); !errors.Is(err, ErrNotChanged) {
		t.Fatalf("a file without EXIF data: %v", err)
	}
	if _, err := RestoreSegment([]byte("not a picture"), before, 55.6761, 12.5683); !errors.Is(err, ErrNotJPEG) {
		t.Fatalf("a file that is not a picture: %v", err)
	}
}

// A file that is cut off, or has a byte spoiled, is an error or a file; it is never a crash.
func TestDamagedFilesNeverCrashTheWriter(t *testing.T) {
	for name, data := range map[string][]byte{
		"exif":   exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6, GPS: exiftest.Position(1, 2)}),
		"no gps": exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6}),
		"jfif":   jfifOnly(),
	} {
		for n := 0; n <= len(data); n++ {
			SetPosition(data[:n], 55, 12)
			RestoreSegment(data[:n], Segment{Present: true, Bytes: []byte{0xFF, 0xE1, 0, 2}}, 55, 12)
		}
		for i := range data {
			for _, b := range []byte{0x00, 0x7F, 0xFF} {
				spoiled := append([]byte(nil), data...)
				spoiled[i] = b
				SetPosition(spoiled, 55, 12)
			}
		}
		_ = name
	}
}
