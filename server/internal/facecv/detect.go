package facecv

import (
	"image"
	"image/draw"
	"math"
	"sort"

	xdraw "golang.org/x/image/draw"

	"github.com/Vandmollevej/PhotoPack/server/internal/onnx"
)

// rawFace is a face as the detector sees it, in pixels of the picture that the detector was given.
type rawFace struct {
	x, y, w, h float32
	pts        [5][2]float32 // right eye, left eye, nose tip, right mouth corner, left mouth corner (as the picture shows them)
	score      float32
}

// detectorInput makes the picture that YuNet looks at: the upright picture, shrunk so that its longer side is at most
// side pixels (a smaller picture is not made bigger), as three planes of blue, green and red from 0 to 255, and padded with
// zeros at the right and the bottom to a multiple of 32, which the network needs. It returns the tensor and the size of the
// picture inside it.
func detectorInput(up *upright, side int) (t *onnx.Tensor, dw, dh int) {
	scale := 1.0
	if m := max(up.w, up.h); m > side {
		scale = float64(side) / float64(m)
	}
	dw = max(1, int(math.Round(float64(up.w)*scale)))
	dh = max(1, int(math.Round(float64(up.h)*scale)))
	sw, sh := dw, dh // the size in the way the source is stored
	if up.o >= 5 {
		sw, sh = dh, dw
	}
	small := image.NewRGBA(image.Rect(0, 0, sw, sh))
	if scale < 1 {
		xdraw.BiLinear.Scale(small, small.Bounds(), up.src, up.src.Bounds(), xdraw.Src, nil)
	} else {
		draw.Draw(small, small.Bounds(), up.src, up.src.Bounds().Min, draw.Src)
	}
	view := newUpright(small, up.o)

	pw, ph := (dw+31)/32*32, (dh+31)/32*32
	t = onnx.NewTensor(1, 3, ph, pw)
	plane := ph * pw
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			r, g, b := view.rgb8(x, y)
			i := y*pw + x
			t.Data[i], t.Data[plane+i], t.Data[2*plane+i] = b, g, r
		}
	}
	return t, dw, dh
}

// decodeDetections turns the 12 outputs of YuNet into faces. The network looks at the picture on three grids (every 8th,
// 16th and 32nd pixel); every cell says how sure it is of a face (class and object score), where the box lies relative
// to the cell, and where the five landmarks are.
func decodeDetections(out map[string]*onnx.Tensor, padW, padH int, minScore float32) []rawFace {
	var faces []rawFace
	for _, stride := range []int{8, 16, 32} {
		cols, rows := padW/stride, padH/stride
		cls := out["cls_"+itoa(stride)]
		obj := out["obj_"+itoa(stride)]
		bbox := out["bbox_"+itoa(stride)]
		kps := out["kps_"+itoa(stride)]
		if cls == nil || obj == nil || bbox == nil || kps == nil ||
			cls.Size() != rows*cols || obj.Size() != rows*cols || bbox.Size() != rows*cols*4 || kps.Size() != rows*cols*10 {
			return nil
		}
		s := float32(stride)
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				idx := r*cols + c
				score := float32(math.Sqrt(float64(clamp01(cls.Data[idx]) * clamp01(obj.Data[idx]))))
				if score < minScore {
					continue
				}
				b := bbox.Data[idx*4 : idx*4+4]
				cx := (float32(c) + b[0]) * s
				cy := (float32(r) + b[1]) * s
				w := float32(math.Exp(float64(b[2]))) * s
				h := float32(math.Exp(float64(b[3]))) * s
				f := rawFace{x: cx - w/2, y: cy - h/2, w: w, h: h, score: score}
				k := kps.Data[idx*10 : idx*10+10]
				for n := 0; n < 5; n++ {
					f.pts[n][0] = (k[2*n] + float32(c)) * s
					f.pts[n][1] = (k[2*n+1] + float32(r)) * s
				}
				faces = append(faces, f)
			}
		}
	}
	return faces
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func itoa(n int) string {
	switch n {
	case 8:
		return "8"
	case 16:
		return "16"
	}
	return "32"
}

// suppress keeps the best of the boxes that lie on top of each other: the faces are taken from the most certain, and a face
// whose box overlaps a kept one by more than maxOverlap (intersection over union) is dropped. At most limit faces are kept.
func suppress(faces []rawFace, maxOverlap float32, limit int) []rawFace {
	sort.SliceStable(faces, func(i, j int) bool { return faces[i].score > faces[j].score })
	var kept []rawFace
	for _, f := range faces {
		ok := true
		for _, k := range kept {
			if overlap(f, k) > maxOverlap {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, f)
			if limit > 0 && len(kept) >= limit {
				break
			}
		}
	}
	return kept
}

func overlap(a, b rawFace) float32 {
	x1, y1 := max(a.x, b.x), max(a.y, b.y)
	x2, y2 := min(a.x+a.w, b.x+b.w), min(a.y+a.h, b.y+b.h)
	if x2 <= x1 || y2 <= y1 {
		return 0
	}
	inter := (x2 - x1) * (y2 - y1)
	union := a.w*a.h + b.w*b.h - inter
	if union <= 0 {
		return 0
	}
	return inter / union
}
