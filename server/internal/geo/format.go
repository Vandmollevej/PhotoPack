package geo

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// The data file holds the borders of the countries and the cities that the lookup is made from. It is made by
// cmd/geogen from public data sets and is read here. Angles are whole numbers in units of 0.00001 degrees (about a
// metre), so they are stored exactly.
//
// The file is gzip-compressed. Inside it:
//
//	"PPGEO1"
//	text    where the data comes from
//	number  how many countries
//	  per country: two letters (ISO 3166-1 alpha-2), text (the name), number (how many rings),
//	               per ring: number (how many points), then per point the change in longitude and in latitude
//	               from the point before (the first point from 0, 0)
//	number  how many cities
//	  per city: two letters (the country), text (the name), longitude, latitude, number (the population)
//
// A number is a variable-length unsigned integer, an angle (and a change in an angle) is a zigzag-coded signed one, and
// a text is its length as a number and then its bytes.
const magic = "PPGEO1"

// Unit is how many whole numbers an angle of one degree is stored as.
const Unit = 100000

// Point is a position in units of 0.00001 degrees.
type Point struct{ Lon, Lat int32 }

// Country is the border of a country: rings of points, outer borders and holes alike. A position is inside the country
// when it is inside an odd number of its rings.
type Country struct {
	Code  string // two upper-case letters, ISO 3166-1 alpha-2
	Name  string
	Rings [][]Point
}

// City is a place with people in it.
type City struct {
	Country    string // two upper-case letters
	Name       string
	Lon, Lat   int32 // in units of 0.00001 degrees
	Population uint32
}

// Data is everything the lookup is made from.
type Data struct {
	Source    string // says where the data comes from, as the licences of the data sets ask
	Countries []Country
	Cities    []City
}

type writer struct{ bytes.Buffer }

func (w *writer) number(v uint64) {
	var b [binary.MaxVarintLen64]byte
	w.Write(b[:binary.PutUvarint(b[:], v)])
}

func (w *writer) angle(v int64) {
	var b [binary.MaxVarintLen64]byte
	w.Write(b[:binary.PutVarint(b[:], v)])
}

func (w *writer) text(s string) {
	w.number(uint64(len(s)))
	w.WriteString(s)
}

// Encode makes the data file.
func Encode(d Data) ([]byte, error) {
	var w writer
	w.WriteString(magic)
	w.text(d.Source)
	w.number(uint64(len(d.Countries)))
	for _, c := range d.Countries {
		if len(c.Code) != 2 {
			return nil, fmt.Errorf("country %q has no two-letter code", c.Name)
		}
		w.WriteString(c.Code)
		w.text(c.Name)
		w.number(uint64(len(c.Rings)))
		for _, ring := range c.Rings {
			w.number(uint64(len(ring)))
			var last Point
			for _, p := range ring {
				w.angle(int64(p.Lon) - int64(last.Lon))
				w.angle(int64(p.Lat) - int64(last.Lat))
				last = p
			}
		}
	}
	w.number(uint64(len(d.Cities)))
	for _, c := range d.Cities {
		if len(c.Country) != 2 {
			return nil, fmt.Errorf("city %q has no two-letter country", c.Name)
		}
		w.WriteString(c.Country)
		w.text(c.Name)
		w.angle(int64(c.Lon))
		w.angle(int64(c.Lat))
		w.number(uint64(c.Population))
	}
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(w.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var errDamaged = errors.New("the geography data is damaged")

// reader reads what writer wrote. It remembers that the data ran out or made no sense, so damaged data gives an error
// and never a crash or an enormous allocation.
type reader struct {
	b   []byte
	p   int
	bad bool
}

func (r *reader) fail() { r.bad = true }

func (r *reader) number() uint64 {
	if r.bad {
		return 0
	}
	v, n := binary.Uvarint(r.b[r.p:])
	if n <= 0 {
		r.fail()
		return 0
	}
	r.p += n
	return v
}

func (r *reader) angle() int64 {
	if r.bad {
		return 0
	}
	v, n := binary.Varint(r.b[r.p:])
	if n <= 0 {
		r.fail()
		return 0
	}
	r.p += n
	return v
}

func (r *reader) bytes(n uint64) []byte {
	if r.bad || n > uint64(len(r.b)-r.p) {
		r.fail()
		return nil
	}
	v := r.b[r.p : r.p+int(n)]
	r.p += int(n)
	return v
}

func (r *reader) text() string { return string(r.bytes(r.number())) }

// count reads a number of things that each take at least one byte, so it can never be more than what is left.
func (r *reader) count() int {
	n := r.number()
	if n > uint64(len(r.b)-r.p) {
		r.fail()
		return 0
	}
	return int(n)
}

func (r *reader) coordinate(last int32) int32 {
	v := int64(last) + r.angle()
	if v < -180*Unit*2 || v > 180*Unit*2 {
		r.fail()
		return 0
	}
	return int32(v)
}

// Decode reads the data file.
func Decode(file []byte) (Data, error) {
	zr, err := gzip.NewReader(bytes.NewReader(file))
	if err != nil {
		return Data{}, fmt.Errorf("%w: %v", errDamaged, err)
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 64<<20))
	if err != nil {
		return Data{}, fmt.Errorf("%w: %v", errDamaged, err)
	}
	if !bytes.HasPrefix(raw, []byte(magic)) {
		return Data{}, fmt.Errorf("%w: it is not a data file of this program", errDamaged)
	}
	r := &reader{b: raw, p: len(magic)}
	var d Data
	d.Source = r.text()
	for i, n := 0, r.count(); i < n && !r.bad; i++ {
		c := Country{Code: string(r.bytes(2)), Name: r.text()}
		for j, rings := 0, r.count(); j < rings && !r.bad; j++ {
			points := r.count()
			ring := make([]Point, 0, min(points, 1<<16))
			var last Point
			for k := 0; k < points && !r.bad; k++ {
				last.Lon = r.coordinate(last.Lon)
				last.Lat = r.coordinate(last.Lat)
				ring = append(ring, last)
			}
			c.Rings = append(c.Rings, ring)
		}
		d.Countries = append(d.Countries, c)
	}
	for i, n := 0, r.count(); i < n && !r.bad; i++ {
		c := City{Country: string(r.bytes(2)), Name: r.text()}
		c.Lon = int32(r.angle())
		c.Lat = int32(r.angle())
		c.Population = uint32(r.number())
		d.Cities = append(d.Cities, c)
	}
	if r.bad {
		return Data{}, errDamaged
	}
	return d, nil
}
