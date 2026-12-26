package facecv

import (
	"math"

	"github.com/Vandmollevej/PhotoPack/server/internal/onnx"
)

// faceSize is the side of the aligned face that SFace is given.
const faceSize = 112

// template is where the five landmarks (right eye, left eye, nose tip, right and left mouth corner) must lie in a
// face of 112 x 112 pixels: the standard ArcFace layout that SFace was trained on, and that OpenCV uses for it.
var template = [5][2]float64{
	{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041},
}

// similarity finds the turn, the scale and the shift that bring the five landmarks of a face as close as possible
// (least squares) to the template. A point p goes to (a*x - b*y + tx, b*x + a*y + ty).
func similarity(pts [5][2]float64) (a, b, tx, ty float64) {
	var sx, sy, dx, dy float64
	for i := range pts {
		sx += pts[i][0]
		sy += pts[i][1]
		dx += template[i][0]
		dy += template[i][1]
	}
	sx, sy, dx, dy = sx/5, sy/5, dx/5, dy/5
	var dotSum, crossSum, norm float64
	for i := range pts {
		px, py := pts[i][0]-sx, pts[i][1]-sy
		qx, qy := template[i][0]-dx, template[i][1]-dy
		dotSum += px*qx + py*qy
		crossSum += px*qy - py*qx
		norm += px*px + py*py
	}
	if norm == 0 {
		return 1, 0, dx - sx, dy - sy
	}
	a, b = dotSum/norm, crossSum/norm
	tx = dx - (a*sx - b*sy)
	ty = dy - (b*sx + a*sy)
	return a, b, tx, ty
}

// alignedFace cuts the face out of the upright picture, turned and scaled so that the landmarks lie on the template. The
// result is a tensor of red, green and blue planes from 0 to 255, ready for SFace. Every output pixel is read from the
// full-size picture with bilinear interpolation; what lies outside the picture is black.
func alignedFace(up *upright, pts [5][2]float64) *onnx.Tensor {
	a, b, tx, ty := similarity(pts)
	t := onnx.NewTensor(1, 3, faceSize, faceSize)
	n := a*a + b*b
	if n < 1e-12 {
		return t
	}
	plane := faceSize * faceSize
	for v := 0; v < faceSize; v++ {
		for u := 0; u < faceSize; u++ {
			// The inverse of the transform: where in the picture does this output pixel come from?
			du, dv := float64(u)-tx, float64(v)-ty
			x := (a*du + b*dv) / n
			y := (-b*du + a*dv) / n
			r, g, bl := bilinear(up, x, y)
			i := v*faceSize + u
			t.Data[i], t.Data[plane+i], t.Data[2*plane+i] = r, g, bl
		}
	}
	return t
}

// bilinear reads the picture between its pixels. Pixel (i, j) lies at the coordinates (i, j).
func bilinear(up *upright, x, y float64) (r, g, b float32) {
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := float32(x-x0), float32(y-y0)
	ix, iy := int(x0), int(y0)
	r00, g00, b00 := up.rgb8(ix, iy)
	r10, g10, b10 := up.rgb8(ix+1, iy)
	r01, g01, b01 := up.rgb8(ix, iy+1)
	r11, g11, b11 := up.rgb8(ix+1, iy+1)
	w00, w10, w01, w11 := (1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy
	return r00*w00 + r10*w10 + r01*w01 + r11*w11,
		g00*w00 + g10*w10 + g01*w01 + g11*w11,
		b00*w00 + b10*w10 + b01*w01 + b11*w11
}
