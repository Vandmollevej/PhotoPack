package exif

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/Vandmollevej/PhotoPack/server/internal/exif/exiftest"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.0001 }

func TestPositionInAllFourHemispheresAndBothByteOrders(t *testing.T) {
	places := []struct {
		name     string
		lat, lon float64
	}{
		{"north east", 55.6761, 12.5683},
		{"south east", -33.8688, 151.2093},
		{"north west", 40.7128, -74.0060},
		{"south west", -34.6037, -58.3816},
		{"just off the equator and the meridian", 0.0001, -0.0001},
	}
	for _, p := range places {
		for _, big := range []bool{false, true} {
			info, ok := read(exiftest.JPEG(exiftest.Options{GPS: exiftest.Position(p.lat, p.lon), BigEndian: big}))
			if !ok || !info.HasPosition || !near(info.Latitude, p.lat) || !near(info.Longitude, p.lon) {
				t.Errorf("%s, big-endian=%v: %+v %v", p.name, big, info, ok)
			}
		}
	}
}

func TestPositionIsReadAlongsideTheDateAndTheOrientation(t *testing.T) {
	for _, big := range []bool{false, true} {
		info, ok := read(exiftest.JPEG(exiftest.Options{
			Date: "2024:05:06 07:08:09", Orientation: 6, GPS: exiftest.Position(48.8566, 2.3522), BigEndian: big,
		}))
		if !ok || !info.HasPosition || !near(info.Latitude, 48.8566) || !near(info.Longitude, 2.3522) {
			t.Errorf("big-endian=%v position: %+v", big, info)
		}
		if info.Orientation != 6 || !info.TakenAt.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
			t.Errorf("big-endian=%v date and orientation: %+v", big, info)
		}
	}
}

func TestAFileWithNoGPSBlockHasNoPosition(t *testing.T) {
	info, ok := read(exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09"}))
	if !ok || info.HasPosition || info.Latitude != 0 || info.Longitude != 0 {
		t.Fatalf("%+v %v", info, ok)
	}
}

func r(n, d uint32) exiftest.Rational { return exiftest.Rational{Num: n, Den: d} }

func TestPositionWithFewerNumbers(t *testing.T) {
	for name, tc := range map[string]struct {
		lat, lon []exiftest.Rational
		wantLat  float64
		wantLon  float64
	}{
		"decimal degrees alone":          {[]exiftest.Rational{r(556761, 10000)}, []exiftest.Rational{r(125683, 10000)}, 55.6761, 12.5683},
		"degrees and decimal minutes":    {[]exiftest.Rational{r(55, 1), r(40566, 1000)}, []exiftest.Rational{r(12, 1), r(34098, 1000)}, 55.6761, 12.5683},
		"degrees, minutes and seconds":   {[]exiftest.Rational{r(55, 1), r(40, 1), r(3396, 100)}, []exiftest.Rational{r(12, 1), r(34, 1), r(588, 100)}, 55.6761, 12.5683},
		"a large denominator everywhere": {[]exiftest.Rational{r(55000000, 1000000), r(40, 1), r(33960000, 1000000)}, []exiftest.Rational{r(12, 1), r(34, 1), r(5880000, 1000000)}, 55.6761, 12.5683},
	} {
		for _, signed := range []bool{false, true} {
			gps := &exiftest.GPS{LatRef: "N", LonRef: "E", Lat: tc.lat, Lon: tc.lon, Signed: signed}
			info, ok := read(exiftest.JPEG(exiftest.Options{GPS: gps}))
			if !ok || !info.HasPosition || !near(info.Latitude, tc.wantLat) || !near(info.Longitude, tc.wantLon) {
				t.Errorf("%s (signed=%v): %+v %v", name, signed, info, ok)
			}
		}
	}
}

func TestReferenceLettersMayBeLowerCase(t *testing.T) {
	gps := exiftest.Position(-12.5, -45.25)
	gps.LatRef, gps.LonRef = "s", "w"
	info, ok := read(exiftest.JPEG(exiftest.Options{GPS: gps}))
	if !ok || !info.HasPosition || !near(info.Latitude, -12.5) || !near(info.Longitude, -45.25) {
		t.Fatalf("%+v %v", info, ok)
	}
}

// A camera with no fix writes a GPS block without a position, or with 0, 0. Neither is where the picture was taken, and a
// position that cannot be told which side of the equator it is on, or is not a position at all, must not be guessed.
func TestWhatIsNotAPosition(t *testing.T) {
	good := func() *exiftest.GPS { return exiftest.Position(55.6761, 12.5683) }
	for name, mutate := range map[string]func(g *exiftest.GPS){
		"no latitude reference":  func(g *exiftest.GPS) { g.LatRef = "" },
		"no longitude reference": func(g *exiftest.GPS) { g.LonRef = "" },
		"an unknown reference":   func(g *exiftest.GPS) { g.LatRef = "X" },
		"no latitude":            func(g *exiftest.GPS) { g.Lat = nil },
		"no longitude":           func(g *exiftest.GPS) { g.Lon = nil },
		"nothing but the version": func(g *exiftest.GPS) {
			*g = exiftest.GPS{}
		},
		"zero below the line":                           func(g *exiftest.GPS) { g.Lat = []exiftest.Rational{r(55, 1), r(40, 0), r(0, 1)} },
		"0 over 0, as a camera without a fix writes it": func(g *exiftest.GPS) { g.Lon = []exiftest.Rational{r(0, 0), r(0, 0), r(0, 0)} },
		"the north pole and then some":                  func(g *exiftest.GPS) { g.Lat = []exiftest.Rational{r(91, 1), r(0, 1), r(0, 1)} },
		"beyond the date line":                          func(g *exiftest.GPS) { g.Lon = []exiftest.Rational{r(181, 1), r(0, 1), r(0, 1)} },
		"sixty-one minutes":                             func(g *exiftest.GPS) { g.Lat = []exiftest.Rational{r(55, 1), r(61, 1), r(0, 1)} },
		"a negative number": func(g *exiftest.GPS) {
			g.Signed = true
			g.Lat = []exiftest.Rational{r(55, 1), r(40, 1), r(0xFFFFFFFF, 1)} // minus one, as a signed fraction
		},
		"four numbers": func(g *exiftest.GPS) { g.Lat = append(g.Lat, r(1, 1)) },
	} {
		g := good()
		mutate(g)
		info, ok := read(exiftest.JPEG(exiftest.Options{Date: "2024:05:06 07:08:09", GPS: g}))
		if !ok || info.HasPosition || info.Latitude != 0 || info.Longitude != 0 {
			t.Errorf("%s: %+v %v", name, info, ok)
		}
		// The rest of the file is still read.
		if info.TakenAt.Year() != 2024 {
			t.Errorf("%s: the date was lost: %+v", name, info)
		}
	}

	// Exactly 0, 0 is where cameras put a picture they could not place.
	zero := &exiftest.GPS{LatRef: "N", LonRef: "E", Lat: []exiftest.Rational{r(0, 1), r(0, 1), r(0, 1)}, Lon: []exiftest.Rational{r(0, 1), r(0, 1), r(0, 1)}}
	if info, _ := read(exiftest.JPEG(exiftest.Options{GPS: zero})); info.HasPosition {
		t.Errorf("0, 0 was taken as a position: %+v", info)
	}
	// ... but 0 on one side is a place (a picture on the equator).
	equator := &exiftest.GPS{LatRef: "N", LonRef: "E", Lat: []exiftest.Rational{r(0, 1), r(0, 1), r(0, 1)}, Lon: []exiftest.Rational{r(12, 1), r(0, 1), r(0, 1)}}
	if info, _ := read(exiftest.JPEG(exiftest.Options{GPS: equator})); !info.HasPosition || info.Latitude != 0 || info.Longitude != 12 {
		t.Errorf("a position on the equator was lost: %+v", info)
	}
}

func TestHEICInEveryShapeOfContainer(t *testing.T) {
	want := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	for _, ilocVersion := range []int{0, 1, 2} {
		for _, infeVersion := range []int{2, 3} {
			for _, iinfVersion := range []int{0, 1} {
				for _, flags := range []int{0, 1, 2, 3} {
					c := exiftest.Container{
						ILOCVersion: ilocVersion, INFEVersion: infeVersion, IINFVersion: iinfVersion,
						ExifFirst: flags&1 != 0, NoPrefix: flags&2 != 0,
					}
					for _, big := range []bool{false, true} {
						name := fmt.Sprintf("%+v big-endian=%v", c, big)
						data := exiftest.HEICWith(exiftest.Options{
							Date: "2024:05:06 07:08:09", Orientation: 6, GPS: exiftest.Position(-33.8688, 151.2093), BigEndian: big,
						}, c)
						info, ok := read(data)
						if !ok || !info.HasPosition || !near(info.Latitude, -33.8688) || !near(info.Longitude, 151.2093) {
							t.Errorf("%s: position: %+v %v", name, info, ok)
						}
						if !info.TakenAt.Equal(want) || info.Orientation != 6 {
							t.Errorf("%s: date and orientation: %+v", name, info)
						}
					}
				}
			}
		}
	}
}

func TestHEICWithTheMetaBoxAfterTheMediaData(t *testing.T) {
	data := exiftest.HEICWith(exiftest.Options{GPS: exiftest.Position(55.6761, 12.5683)}, exiftest.Container{MetaAtEnd: true})
	if info, ok := read(data); !ok || !info.HasPosition || !near(info.Latitude, 55.6761) {
		t.Fatalf("%+v %v", info, ok)
	}
}

func TestHEICWithoutAnExifItem(t *testing.T) {
	data := exiftest.HEICWith(exiftest.Options{GPS: exiftest.Position(55.6761, 12.5683)}, exiftest.Container{NoExif: true})
	if info, ok := read(data); ok || info.HasPosition || info.Orientation != 1 {
		t.Fatalf("%+v %v", info, ok)
	}
}

func TestHEICPictureWithoutAPositionHasNoPosition(t *testing.T) {
	info, ok := read(exiftest.HEIC(exiftest.Options{Date: "2024:05:06 07:08:09"}))
	if !ok || info.HasPosition || info.TakenAt.Year() != 2024 {
		t.Fatalf("%+v %v", info, ok)
	}
}

func TestATIFFFileIsReadFromItsFirstByte(t *testing.T) {
	data := exiftest.TIFF(exiftest.Options{Date: "2024:05:06 07:08:09", GPS: exiftest.Position(41.9028, 12.4964)})
	info, ok := read(data)
	if !ok || !info.HasPosition || !near(info.Latitude, 41.9028) || !near(info.Longitude, 12.4964) || info.TakenAt.Year() != 2024 {
		t.Fatalf("%+v %v", info, ok)
	}
}

func TestFilesThatAreNotReadAreSaidSo(t *testing.T) {
	for name, data := range map[string][]byte{
		"text":        []byte("hello, this is not a picture at all"),
		"a PNG":       []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"),
		"a GIF":       []byte("GIF89a\x01\x00\x01\x00"),
		"a movie":     []byte("\x00\x00\x00\x14ftypqt  \x00\x00\x00\x00qt  "),
		"a short one": {0xFF},
	} {
		if info, ok := read(data); ok || info.HasPosition {
			t.Errorf("%s: %+v %v", name, info, ok)
		}
	}
}

// A damaged or cut-off file must give no answer and never a crash: the scanner reads every file of a library, and
// one broken picture cannot stop it.
func TestDamagedFilesNeverCrashTheReader(t *testing.T) {
	opts := exiftest.Options{Date: "2024:05:06 07:08:09", Orientation: 6, GPS: exiftest.Position(55.6761, 12.5683)}
	for name, data := range map[string][]byte{
		"jpeg":      exiftest.JPEG(opts),
		"heic":      exiftest.HEIC(opts),
		"heic v2":   exiftest.HEICWith(opts, exiftest.Container{ILOCVersion: 2, INFEVersion: 3, IINFVersion: 1}),
		"heic late": exiftest.HEICWith(opts, exiftest.Container{MetaAtEnd: true}),
		"tiff":      exiftest.TIFF(opts),
	} {
		for n := 0; n <= len(data); n++ { // cut off at every length
			read(data[:n])
		}
		for i := range data { // and with every byte spoiled, in three ways
			for _, b := range []byte{0x00, 0x7F, 0xFF} {
				spoiled := append([]byte(nil), data...)
				spoiled[i] = b
				read(spoiled)
			}
		}
		_ = name
	}
}
