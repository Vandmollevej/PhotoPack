// Package exiftest builds JPEG files with EXIF data for tests.
package exiftest

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// Options says what goes into the EXIF block.
type Options struct {
	Date        string // "2006:01:02 15:04:05"; empty for none
	Orientation int    // 1 to 8; 0 for none
	BigEndian   bool   // byte order of the TIFF data
}

type entry struct {
	tag, typ uint16
	count    uint32
	value    [4]byte
}

// Insert puts an EXIF segment right after the start of a JPEG file and returns the new file.
func Insert(jpeg []byte, o Options) []byte {
	if len(jpeg) < 2 {
		return jpeg
	}
	var order binary.ByteOrder = binary.LittleEndian
	label := "II"
	if o.BigEndian {
		order = binary.BigEndian
		label = "MM"
	}

	var ifd0 []entry
	if o.Orientation > 0 {
		var v [4]byte
		order.PutUint16(v[:2], uint16(o.Orientation))
		ifd0 = append(ifd0, entry{0x0112, 3, 1, v})
	}
	hasDate := o.Date != ""
	n := len(ifd0)
	if hasDate {
		n++
	}
	exifOff := 8 + 2 + 12*n + 4
	dateOff := exifOff + 2 + 12 + 4
	if hasDate {
		var v [4]byte
		order.PutUint32(v[:], uint32(exifOff))
		ifd0 = append(ifd0, entry{0x8769, 4, 1, v})
	}

	var tiff bytes.Buffer
	tiff.WriteString(label)
	_ = binary.Write(&tiff, order, uint16(42))
	_ = binary.Write(&tiff, order, uint32(8))
	writeIFD := func(entries []entry) {
		_ = binary.Write(&tiff, order, uint16(len(entries)))
		for _, e := range entries {
			_ = binary.Write(&tiff, order, e.tag)
			_ = binary.Write(&tiff, order, e.typ)
			_ = binary.Write(&tiff, order, e.count)
			tiff.Write(e.value[:])
		}
		_ = binary.Write(&tiff, order, uint32(0))
	}
	writeIFD(ifd0)
	if hasDate {
		var v [4]byte
		order.PutUint32(v[:], uint32(dateOff))
		writeIFD([]entry{{0x9003, 2, 20, v}})
		tiff.WriteString(fmt.Sprintf("%-19.19s", o.Date)) // always 19 characters plus the final zero byte
		tiff.WriteByte(0)
	}

	var seg bytes.Buffer
	seg.WriteString("Exif\x00\x00")
	seg.Write(tiff.Bytes())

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
