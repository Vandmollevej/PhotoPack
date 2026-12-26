// Package thumb makes JPEG thumbnails of pictures, in pure Go.
package thumb

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // register the decoders that image.Decode needs
	"image/jpeg"
	_ "image/png" // register the decoders that image.Decode needs
	"io"
	"math"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/tiff" // register the decoders that image.Decode needs
	_ "golang.org/x/image/webp" // register the decoders that image.Decode needs
)

// Fit says how the picture is fitted into the thumbnail.
type Fit int

const (
	// FitOriginal keeps the shape of the picture: its longest side becomes Size.
	FitOriginal Fit = iota
	// FitSquare cuts a square out of the middle of the picture.
	FitSquare
)

// Options says how big the thumbnail is.
type Options struct {
	Size int // the longest side, or the side of the square, in pixels (16 to 4096)
	Fit  Fit
}

var (
	// ErrUnsupported means the file is not a picture format this package can read (HEIC and RAW for example).
	ErrUnsupported = errors.New("unsupported picture format")
	// ErrBroken means the file could not be decoded, or is too big to decode safely.
	ErrBroken = errors.New("the picture could not be decoded")
)

// maxPixels keeps a huge or crafted file from using all memory on the NAS.
const maxPixels = 120_000_000

// Render decodes a picture and returns a JPEG thumbnail of it. orientation is the EXIF orientation (1 to 8);
// the thumbnail is turned upright. Transparent areas become white. A picture is never made bigger.
func Render(src io.ReadSeeker, orientation int, o Options) ([]byte, error) {
	all, err := RenderAll(src, orientation, []Options{o})
	if err != nil {
		return nil, err
	}
	return all[0], nil
}

// RenderAll is Render for several thumbnails of the same picture. The picture is decoded once, which is the slow part,
// so making two thumbnails costs little more than making one. The thumbnails come back in the order of opts.
func RenderAll(src io.ReadSeeker, orientation int, opts []Options) ([][]byte, error) {
	if len(opts) == 0 {
		return nil, errors.New("thumb: no thumbnail was asked for")
	}
	for _, o := range opts {
		if o.Size < 16 || o.Size > 4096 {
			return nil, fmt.Errorf("thumb: size %d is out of range", o.Size)
		}
	}
	cfg, _, err := image.DecodeConfig(src)
	if err != nil {
		return nil, classify(err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, fmt.Errorf("%w: %d x %d pixels", ErrBroken, cfg.Width, cfg.Height)
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(src)
	if err != nil {
		return nil, classify(err)
	}
	out := make([][]byte, 0, len(opts))
	for _, o := range opts {
		// Shrink first and turn afterwards: turning a small picture is cheap, and cutting the middle square
		// of a picture gives the same pixels whether it is turned before or after.
		small := orient(shrink(img, o), orientation)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, small, &jpeg.Options{Quality: 82}); err != nil {
			return nil, err
		}
		out = append(out, buf.Bytes())
	}
	return out, nil
}

func classify(err error) error {
	if errors.Is(err, image.ErrFormat) {
		return ErrUnsupported
	}
	return fmt.Errorf("%w: %v", ErrBroken, err)
}

func shrink(img image.Image, o Options) *image.RGBA {
	b := img.Bounds()
	src := b
	w, h := b.Dx(), b.Dy()
	if o.Fit == FitSquare {
		s := min(w, h)
		x0, y0 := b.Min.X+(w-s)/2, b.Min.Y+(h-s)/2
		src = image.Rect(x0, y0, x0+s, y0+s)
		w, h = s, s
	}
	dw, dh := w, h
	if m := max(w, h); m > o.Size {
		dw = max(1, int(math.Round(float64(w)*float64(o.Size)/float64(m))))
		dh = max(1, int(math.Round(float64(h)*float64(o.Size)/float64(m))))
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, src, xdraw.Over, nil)
	return dst
}

// orient turns a picture upright, given its EXIF orientation:
// 1 upright, 2 mirrored, 3 turned 180, 4 mirrored upside down, 5 transposed, 6 turned 90 clockwise,
// 7 transversed, 8 turned 90 counter-clockwise.
func orient(img *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			dst.Set(nx, ny, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}
