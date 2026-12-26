package thumb

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func solid(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func dims(t *testing.T, jpegData []byte) (int, int) {
	t.Helper()
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpegData))
	if err != nil {
		t.Fatalf("the thumbnail is not a JPEG: %v", err)
	}
	return cfg.Width, cfg.Height
}

func TestShapes(t *testing.T) {
	src := pngBytes(t, solid(400, 200, color.RGBA{200, 30, 30, 255}))
	for _, tc := range []struct {
		name         string
		orientation  int
		opts         Options
		wantW, wantH int
	}{
		{"original shape", 1, Options{Size: 100, Fit: FitOriginal}, 100, 50},
		{"square", 1, Options{Size: 100, Fit: FitSquare}, 100, 100},
		{"turned a quarter", 6, Options{Size: 100, Fit: FitOriginal}, 50, 100},
		{"turned the other way", 8, Options{Size: 100, Fit: FitOriginal}, 50, 100},
		{"mirrored keeps the shape", 2, Options{Size: 100, Fit: FitOriginal}, 100, 50},
		{"never bigger than the picture", 1, Options{Size: 1000, Fit: FitOriginal}, 400, 200},
		{"square never bigger than the picture", 1, Options{Size: 1000, Fit: FitSquare}, 200, 200},
	} {
		data, err := Render(bytes.NewReader(src), tc.orientation, tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if w, h := dims(t, data); w != tc.wantW || h != tc.wantH {
			t.Errorf("%s: got %d x %d, want %d x %d", tc.name, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestOrientMovesTheTopLeftCorner(t *testing.T) {
	// A 3 x 2 picture with a red top-left corner pixel on white.
	img := solid(3, 2, color.White)
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	for o, want := range map[int]image.Point{
		1: {0, 0}, // upright: stays top-left
		2: {2, 0}, // mirrored: top-right
		3: {2, 1}, // turned 180: bottom-right
		4: {0, 1}, // mirrored upside down: bottom-left
		5: {0, 0}, // transposed: top-left
		6: {1, 0}, // turned 90 clockwise: top-right of the 2 x 3 picture
		7: {1, 2}, // transversed: bottom-right of the 2 x 3 picture
		8: {0, 2}, // turned 90 counter-clockwise: bottom-left of the 2 x 3 picture
	} {
		out := orient(img, o)
		if got := out.At(want.X, want.Y); got != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("orientation %d: the red pixel is not at %v", o, want)
		}
		if o >= 5 && (out.Bounds().Dx() != 2 || out.Bounds().Dy() != 3) {
			t.Errorf("orientation %d: size %v", o, out.Bounds())
		}
	}
}

func TestTransparencyBecomesWhite(t *testing.T) {
	data, err := Render(bytes.NewReader(pngBytes(t, image.NewRGBA(image.Rect(0, 0, 64, 64)))), 1, Options{Size: 32})
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(10, 10).RGBA()
	if r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Fatalf("expected white, got %d %d %d", r>>8, g>>8, b>>8)
	}
}

func TestRefusesWhatItCannotRead(t *testing.T) {
	if _, err := Render(bytes.NewReader([]byte("heic-bytes-that-are-not-a-known-format")), 1, Options{Size: 100}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown format: %v", err)
	}
	cut := pngBytes(t, solid(50, 50, color.White))
	cut = cut[:len(cut)/2]
	if _, err := Render(bytes.NewReader(cut), 1, Options{Size: 100}); !errors.Is(err, ErrBroken) {
		t.Fatalf("cut off file: %v", err)
	}
	for _, size := range []int{0, 15, 5000} {
		if _, err := Render(bytes.NewReader(pngBytes(t, solid(4, 4, color.White))), 1, Options{Size: size}); err == nil {
			t.Fatalf("size %d was accepted", size)
		}
	}
}

func TestRenderAllMakesEveryThumbnailFromOneDecode(t *testing.T) {
	src := pngBytes(t, solid(400, 200, color.RGBA{10, 200, 30, 255}))
	opts := []Options{{Size: 100, Fit: FitSquare}, {Size: 50, Fit: FitOriginal}}
	all, err := RenderAll(bytes.NewReader(src), 1, opts)
	if err != nil || len(all) != 2 {
		t.Fatalf("%v %v", len(all), err)
	}
	for i, o := range opts {
		one, err := Render(bytes.NewReader(src), 1, o)
		if err != nil || !bytes.Equal(one, all[i]) {
			t.Fatalf("thumbnail %d is the same as one made alone: %v", i, err)
		}
	}
	if _, err := RenderAll(bytes.NewReader(src), 1, nil); err == nil {
		t.Fatal("asking for nothing is an error")
	}
}
