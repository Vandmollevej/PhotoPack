package facecv

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Vandmollevej/PhotoPack/server/internal/onnx"
)

func TestUprightTurnsEveryOrientation(t *testing.T) {
	// A picture of 3 x 2 pixels, every pixel with its own colour: the red value is 10*y + x.
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(10*y + x), G: 0, B: 0, A: 255})
		}
	}
	// What each orientation must show, row by row (EXIF: 1 as stored, 2 mirrored, 3 upside down, 4 mirrored upside down,
	// 5 transposed, 6 turned 90 clockwise, 7 transversed, 8 turned 90 counter-clockwise).
	want := map[int][][]int{
		1: {{0, 1, 2}, {10, 11, 12}},
		2: {{2, 1, 0}, {12, 11, 10}},
		3: {{12, 11, 10}, {2, 1, 0}},
		4: {{10, 11, 12}, {0, 1, 2}},
		5: {{0, 10}, {1, 11}, {2, 12}},
		6: {{10, 0}, {11, 1}, {12, 2}},
		7: {{12, 2}, {11, 1}, {10, 0}},
		8: {{2, 12}, {1, 11}, {0, 10}},
	}
	for o, rows := range want {
		up := newUpright(src, o)
		if up.w != len(rows[0]) || up.h != len(rows) {
			t.Fatalf("orientation %d: size %dx%d, want %dx%d", o, up.w, up.h, len(rows[0]), len(rows))
		}
		for y, row := range rows {
			for x, v := range row {
				r, _, _ := up.rgb8(x, y)
				if int(r) != v {
					t.Errorf("orientation %d, pixel (%d,%d): %v, want %d", o, x, y, r, v)
				}
				if cr, _, _, _ := up.At(x, y).RGBA(); int(cr>>8) != v {
					t.Errorf("orientation %d, At(%d,%d): %v, want %d", o, x, y, cr>>8, v)
				}
			}
		}
	}
	if up := newUpright(src, 0); up.o != 1 || up.w != 3 {
		t.Errorf("a missing orientation must read as 1")
	}
	if r, g, b := newUpright(src, 1).rgb8(-1, 0); r+g+b != 0 {
		t.Errorf("a pixel outside the picture must be black")
	}
}

func TestSimilarityOfTheTemplateIsNothing(t *testing.T) {
	a, b, tx, ty := similarity(template)
	if math.Abs(a-1) > 1e-9 || math.Abs(b) > 1e-9 || math.Abs(tx) > 1e-9 || math.Abs(ty) > 1e-9 {
		t.Fatalf("got a=%v b=%v t=(%v,%v), want the identity", a, b, tx, ty)
	}
}

func TestSimilarityFindsTurnScaleAndShift(t *testing.T) {
	// Put the template through a known turn, scale and shift: the faces in a photo look like this.
	angle, scale := 20*math.Pi/180, 2.5
	ca, sa := scale*math.Cos(angle), scale*math.Sin(angle)
	var pts [5][2]float64
	for i, p := range template {
		pts[i] = [2]float64{ca*p[0] - sa*p[1] + 300, sa*p[0] + ca*p[1] + 150}
	}
	a, b, tx, ty := similarity(pts)
	for i, p := range pts {
		x, y := a*p[0]-b*p[1]+tx, b*p[0]+a*p[1]+ty
		if math.Abs(x-template[i][0]) > 1e-6 || math.Abs(y-template[i][1]) > 1e-6 {
			t.Fatalf("landmark %d goes to (%v,%v), want %v", i, x, y, template[i])
		}
	}
	// With noise on the landmarks the fit is the least squares one: it stays close.
	pts[2][0] += 3
	a, b, tx, ty = similarity(pts)
	x, y := a*pts[2][0]-b*pts[2][1]+tx, b*pts[2][0]+a*pts[2][1]+ty
	if math.Hypot(x-template[2][0], y-template[2][1]) > 5 {
		t.Errorf("a landmark that is 3 pixels off moved the fit too much: (%v,%v)", x, y)
	}
}

func TestAlignedFaceReadsTheRightPixels(t *testing.T) {
	// A picture where the red value is the column and the green value is the row, so the output shows where it was read.
	src := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x / 2), G: uint8(y / 2), B: 7, A: 255})
		}
	}
	// Landmarks that already lie as the template does, only shifted by (100, 50): the face is the picture from there.
	var pts [5][2]float64
	for i, p := range template {
		pts[i] = [2]float64{p[0] + 100, p[1] + 50}
	}
	tensor := alignedFace(newUpright(src, 1), pts)
	if !(len(tensor.Shape) == 4 && tensor.Shape[1] == 3 && tensor.Shape[2] == faceSize && tensor.Shape[3] == faceSize) {
		t.Fatalf("shape %v", tensor.Shape)
	}
	plane := faceSize * faceSize
	for _, p := range [][2]int{{0, 0}, {10, 20}, {56, 56}, {111, 111}} {
		i := p[1]*faceSize + p[0]
		r, g, b := tensor.Data[i], tensor.Data[plane+i], tensor.Data[2*plane+i]
		wantR, wantG := float64(p[0]+100)/2, float64(p[1]+50)/2
		if math.Abs(float64(r)-wantR) > 1 || math.Abs(float64(g)-wantG) > 1 || b != 7 {
			t.Errorf("pixel %v is (%v,%v,%v), want about (%v,%v,7)", p, r, g, b, wantR, wantG)
		}
	}
	// A face partly outside the picture is black there, not a crash.
	for i := range pts {
		pts[i][0] -= 300
	}
	outside := alignedFace(newUpright(src, 1), pts)
	if outside.Data[0] != 0 {
		t.Errorf("a pixel outside the picture must be black, got %v", outside.Data[0])
	}
}

func TestDetectorInputIsPaddedAndInBlueGreenRedOrder(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 70, 50))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 10, 20, 30, 255 // red, green, blue
	}
	tensor, dw, dh := detectorInput(newUpright(src, 1), 640)
	if dw != 70 || dh != 50 {
		t.Fatalf("a small picture must not be made bigger: %dx%d", dw, dh)
	}
	if !(tensor.Shape[2] == 64 && tensor.Shape[3] == 96) {
		t.Fatalf("shape %v, want a height of 64 and a width of 96 (multiples of 32)", tensor.Shape)
	}
	plane := 64 * 96
	if tensor.Data[0] != 30 || tensor.Data[plane] != 20 || tensor.Data[2*plane] != 10 {
		t.Errorf("the planes must be blue, green, red: got %v %v %v", tensor.Data[0], tensor.Data[plane], tensor.Data[2*plane])
	}
	if tensor.Data[0*plane+70] != 0 || tensor.Data[50*96] != 0 {
		t.Errorf("the padding must be zeros")
	}

	big := image.NewRGBA(image.Rect(0, 0, 1280, 960))
	_, dw, dh = detectorInput(newUpright(big, 1), 640)
	if dw != 640 || dh != 480 {
		t.Errorf("a picture of 1280x960 must be shrunk to 640x480, got %dx%d", dw, dh)
	}
	// A picture stored on its side is turned upright before it is shrunk.
	_, dw, dh = detectorInput(newUpright(big, 6), 640)
	if dw != 480 || dh != 640 {
		t.Errorf("a picture stored on its side must come out 480x640, got %dx%d", dw, dh)
	}
}

func TestDecodeAndSuppress(t *testing.T) {
	// A padded picture of 64 x 64: the grids have 8 x 8, 4 x 4 and 2 x 2 cells.
	out := map[string]*onnx.Tensor{}
	for _, s := range []int{8, 16, 32} {
		cells := (64 / s) * (64 / s)
		out["cls_"+itoa(s)] = onnx.NewTensor(1, cells, 1)
		out["obj_"+itoa(s)] = onnx.NewTensor(1, cells, 1)
		out["bbox_"+itoa(s)] = onnx.NewTensor(1, cells, 4)
		out["kps_"+itoa(s)] = onnx.NewTensor(1, cells, 10)
	}
	// Cell (row 2, column 3) of the finest grid holds a face: centre (3 + 0.5) * 8 = 28 and (2 + 0.25) * 8 = 18, size
	// exp(0) * 8 = 8 wide and exp(ln 2) * 8 = 16 high.
	idx := 2*8 + 3
	out["cls_8"].Data[idx], out["obj_8"].Data[idx] = 0.81, 1
	copy(out["bbox_8"].Data[idx*4:], []float32{0.5, 0.25, 0, float32(math.Ln2)})
	copy(out["kps_8"].Data[idx*10:], []float32{-0.5, -0.25, 0.5, -0.25, 0, 0, -0.25, 0.5, 0.25, 0.5})
	// A weaker, nearly identical detection in a neighbour cell, and a weak one elsewhere.
	out["cls_8"].Data[idx+1], out["obj_8"].Data[idx+1] = 0.64, 1
	copy(out["bbox_8"].Data[(idx+1)*4:], []float32{-0.5, 0.25, 0, float32(math.Ln2)})
	out["cls_16"].Data[5], out["obj_16"].Data[5] = 0.1, 0.1

	found := decodeDetections(out, 64, 64, 0.5)
	if len(found) != 2 {
		t.Fatalf("got %d detections, want 2 (the weak one is below the line)", len(found))
	}
	f := found[0]
	if f.score < 0.89 || f.score > 0.91 { // sqrt(0.81 * 1)
		t.Errorf("score %v, want 0.9", f.score)
	}
	if math.Abs(float64(f.x-24)) > 1e-4 || math.Abs(float64(f.y-10)) > 1e-4 || math.Abs(float64(f.w-8)) > 1e-4 || math.Abs(float64(f.h-16)) > 1e-4 {
		t.Errorf("box (%v,%v,%v,%v), want (24,10,8,16)", f.x, f.y, f.w, f.h)
	}
	// The landmarks are (offset + cell) * stride: the first is (-0.5 + 3) * 8 = 20 and (-0.25 + 2) * 8 = 14.
	if f.pts[0] != [2]float32{20, 14} || f.pts[1] != [2]float32{28, 14} || f.pts[2] != [2]float32{24, 16} {
		t.Errorf("landmarks %v", f.pts)
	}

	kept := suppress(found, 0.3, 0)
	if len(kept) != 1 || kept[0].score < 0.89 {
		t.Errorf("two boxes on top of each other must become the best one, got %d", len(kept))
	}
	apart := []rawFace{{x: 0, y: 0, w: 10, h: 10, score: 0.8}, {x: 50, y: 50, w: 10, h: 10, score: 0.9}, {x: 30, y: 0, w: 10, h: 10, score: 0.7}}
	if got := suppress(apart, 0.3, 0); len(got) != 3 || got[0].score != 0.9 {
		t.Errorf("faces apart must all stay, best first: %v", got)
	}
	if got := suppress(apart, 0.3, 2); len(got) != 2 {
		t.Errorf("the limit must cut the list: %d", len(got))
	}
	// Outputs of the wrong size are not decoded, instead of read out of bounds.
	out["kps_32"] = onnx.NewTensor(1, 3, 10)
	if got := decodeDetections(out, 64, 64, 0.5); got != nil {
		t.Errorf("outputs of the wrong size must give nothing")
	}
}

func TestSimilarityOfUnitVectors(t *testing.T) {
	var a, b [EmbeddingSize]float32
	a[0], b[0] = 1, 1
	if got := Similarity(&a, &b); got != 1 {
		t.Errorf("the same vector: %v", got)
	}
	b[0], b[1] = 0, 1
	if got := Similarity(&a, &b); got != 0 {
		t.Errorf("vectors at a right angle: %v", got)
	}
}

func TestCropJPEG(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 0, 0, 255, 255 // blue
	}
	for y := 100; y < 160; y++ { // a white square: the "face"
		for x := 150; x < 210; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	data, err := CropJPEG(src, 1, Face{X: 150, Y: 100, W: 60, H: 60}, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("size %v", b)
	}
	if r, _, _, _ := img.At(32, 32).RGBA(); r>>8 < 200 {
		t.Errorf("the middle of the crop must be the face (white), got red %d", r>>8)
	}
	if r, _, b, _ := img.At(1, 1).RGBA(); r>>8 > 60 || b>>8 < 200 {
		t.Errorf("the corner must show the background (blue)")
	}
	// A face at the edge of the picture still gives a full crop.
	if _, err := CropJPEG(src, 1, Face{X: 0, Y: 0, W: 50, H: 50}, 32); err != nil {
		t.Errorf("a face at the edge: %v", err)
	}
	if _, err := CropJPEG(src, 6, Face{X: 280, Y: 380, W: 10, H: 10}, 32); err != nil {
		t.Errorf("a face in a picture stored on its side: %v", err)
	}
}

func TestAnalyzeRefusesWhatIsTooBig(t *testing.T) {
	e := &Engine{opt: Options{}.withDefaults()}
	big := &fakeBounds{image.Rect(0, 0, 20000, 20000)}
	if _, err := e.Analyze(big, 1); err != ErrTooLarge {
		t.Errorf("got %v, want ErrTooLarge", err)
	}
	res, err := e.Analyze(image.NewRGBA(image.Rect(0, 0, 0, 0)), 1)
	if err != nil || len(res.Faces) != 0 {
		t.Errorf("an empty picture has no faces and is no error: %v %v", res, err)
	}
}

// fakeBounds is a picture that only has a size, to try the guard against huge pictures without making one.
type fakeBounds struct{ r image.Rectangle }

func (f *fakeBounds) ColorModel() color.Model { return color.RGBAModel }
func (f *fakeBounds) Bounds() image.Rectangle { return f.r }
func (f *fakeBounds) At(int, int) color.Color { return color.RGBA{} }

func modelDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("PHOTOPACK_MODELS")
	if dir == "" {
		t.Skip("PHOTOPACK_MODELS is not set, so the real models are not tried")
	}
	return dir
}

func TestLoadChecksTheFiles(t *testing.T) {
	dir := modelDir(t)
	if _, err := loadModel(filepath.Join(dir, YuNetFile), strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Errorf("a file with another checksum must be refused, got %v", err)
	}
	if _, err := Load(filepath.Join(dir, "missing"), Options{}); err == nil {
		t.Error("a missing folder must be an error")
	}
	if _, err := Load(dir, Options{}); err != nil {
		t.Fatalf("the real models must load: %v", err)
	}
}

func TestRealModelsOnASyntheticPicture(t *testing.T) {
	e, err := Load(modelDir(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	// A picture of stripes and noise (made up, not a face): no face, and no crash.
	img := image.NewRGBA(image.Rect(0, 0, 500, 375))
	for y := 0; y < 375; y++ {
		for x := 0; x < 500; x++ {
			v := uint8((x*7+y*13)%251) / 2
			img.SetRGBA(x, y, color.RGBA{R: v + uint8(x%64), G: v, B: uint8(y % 128), A: 255})
		}
	}
	res, err := e.Analyze(img, 1)
	if err != nil {
		t.Fatal(err)
	}
	if res.Width != 500 || res.Height != 375 {
		t.Errorf("size %dx%d", res.Width, res.Height)
	}
	if len(res.Faces) != 0 {
		t.Errorf("found %d faces in a picture without any", len(res.Faces))
	}
}
