// Package facecv finds faces in a picture and turns every face into 128 numbers that tell people apart, in pure Go, with
// the two models of docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md (YuNet finds the faces, SFace describes them).
//
// Biometric data stays inside this program: nothing here writes a file or talks to a network, and nothing is logged.
package facecv

import (
	"image"
	"image/color"
)

// upright is a picture seen as it should be held, whatever its EXIF orientation says. It only maps coordinates, so
// turning a picture of 12 megapixels costs nothing until a pixel is read.
type upright struct {
	src    image.Image
	origin image.Point // the top left corner of the source
	sw, sh int         // the size of the source
	o      int         // the EXIF orientation, 1 to 8
	w, h   int         // the size of the upright picture
}

func newUpright(src image.Image, orientation int) *upright {
	b := src.Bounds()
	u := &upright{src: src, origin: b.Min, sw: b.Dx(), sh: b.Dy(), o: orientation}
	if orientation < 1 || orientation > 8 {
		u.o = 1
	}
	u.w, u.h = u.sw, u.sh
	if u.o >= 5 {
		u.w, u.h = u.sh, u.sw
	}
	return u
}

func (u *upright) ColorModel() color.Model { return color.RGBAModel }

func (u *upright) Bounds() image.Rectangle { return image.Rect(0, 0, u.w, u.h) }

// toSource says where a pixel of the upright picture lies in the source picture (the mapping of each EXIF orientation
// is the one of the thumbnails, see internal/thumb).
func (u *upright) toSource(x, y int) (int, int) {
	switch u.o {
	case 2:
		return u.sw - 1 - x, y
	case 3:
		return u.sw - 1 - x, u.sh - 1 - y
	case 4:
		return x, u.sh - 1 - y
	case 5:
		return y, x
	case 6:
		return y, u.sh - 1 - x
	case 7:
		return u.sw - 1 - y, u.sh - 1 - x
	case 8:
		return u.sw - 1 - y, x
	}
	return x, y
}

func (u *upright) At(x, y int) color.Color {
	sx, sy := u.toSource(x, y)
	return u.src.At(sx+u.origin.X, sy+u.origin.Y)
}

// rgb8 reads a pixel as three numbers from 0 to 255. A pixel outside the picture is black.
func (u *upright) rgb8(x, y int) (r, g, b float32) {
	if x < 0 || y < 0 || x >= u.w || y >= u.h {
		return 0, 0, 0
	}
	sx, sy := u.toSource(x, y)
	sx, sy = sx+u.origin.X, sy+u.origin.Y
	if m, ok := u.src.(*image.RGBA); ok { // the usual case for the small picture of the detector: no colour conversion
		i := m.PixOffset(sx, sy)
		p := m.Pix[i : i+3 : i+3]
		return float32(p[0]), float32(p[1]), float32(p[2])
	}
	cr, cg, cb, _ := u.src.At(sx, sy).RGBA()
	return float32(cr >> 8), float32(cg >> 8), float32(cb >> 8)
}
