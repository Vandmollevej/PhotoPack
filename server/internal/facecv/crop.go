package facecv

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
)

// cropMargin is how much room is left around the box of a face, as a share of its longer side, so that hair, ears and
// chin are in the picture of the face.
const cropMargin = 0.3

// CropJPEG cuts a square picture of a face out of the picture and returns it as a JPEG of size x size pixels. The
// square is the face box with room around it, moved inside the picture if it would stick out.
func CropJPEG(img image.Image, orientation int, f Face, size int) ([]byte, error) {
	up := newUpright(img, orientation)
	if size < 16 {
		size = 16
	}
	side := float64(max(f.W, f.H)) * (1 + 2*cropMargin)
	side = math.Min(side, float64(min(up.w, up.h)))
	side = math.Max(side, 8)
	cx, cy := float64(f.X+f.W/2), float64(f.Y+f.H/2)
	x0 := math.Min(math.Max(cx-side/2, 0), float64(up.w)-side)
	y0 := math.Min(math.Max(cy-side/2, 0), float64(up.h)-side)

	out := image.NewRGBA(image.Rect(0, 0, size, size))
	step := side / float64(size)
	for v := 0; v < size; v++ {
		for u := 0; u < size; u++ {
			// The average of the part of the picture that this pixel covers (a pixel of the face is a block of the picture).
			sx0, sy0 := x0+float64(u)*step, y0+float64(v)*step
			var r, g, b, n float32
			if step <= 1.5 {
				r, g, b = bilinear(up, sx0+step/2-0.5, sy0+step/2-0.5)
				n = 1
			} else {
				bx0, by0 := int(sx0), int(sy0)
				bx1, by1 := int(math.Ceil(sx0+step)), int(math.Ceil(sy0+step))
				for y := by0; y < by1; y++ {
					for x := bx0; x < bx1; x++ {
						pr, pg, pb := up.rgb8(x, y)
						r, g, b, n = r+pr, g+pg, b+pb, n+1
					}
				}
			}
			out.SetRGBA(u, v, color.RGBA{R: uint8(r/n + 0.5), G: uint8(g/n + 0.5), B: uint8(b/n + 0.5), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
