package facecv

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"

	"github.com/Vandmollevej/PhotoPack/server/internal/onnx"
)

// The two model files, with the SHA-256 that they must have. A file that differs (a damaged copy, or a changed file at the
// place it was fetched from) is refused, so the faces of one library are always described by the same model.
const (
	YuNetFile   = "face_detection_yunet_2026may.onnx"
	YuNetSHA256 = "ebafce4e3c118d6554634be5c27ab333b4c047a9a8c3faf1d7cf93101c22f0f0"
	SFaceFile   = "face_recognition_sface_2021dec.onnx"
	SFaceSHA256 = "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79"
)

// ModelVersion changes whenever what is stored for a face would come out different: other models, other pre-processing,
// other alignment. Faces that were made with an older version are made again.
const ModelVersion = 1

// EmbeddingSize is how many numbers describe one face.
const EmbeddingSize = 128

// maxPixels keeps a huge or crafted picture from using all memory on the NAS (the same limit as the thumbnails).
const maxPixels = 120_000_000

// ErrTooLarge means the picture has too many pixels to be read safely.
var ErrTooLarge = errors.New("the picture is too large")

// Options tune the engine. Zero values mean the defaults.
type Options struct {
	DetectSide int     // the longer side of the picture that the detector looks at (default 640)
	MinScore   float32 // how sure the detector must be of a face (default 0.7)
	Overlap    float32 // two boxes that overlap more than this are one face (default 0.3)
	MinFace    int     // the shorter side of the smallest face that is kept, in pixels of the full picture (default 36)
	MaxFaces   int     // the most faces taken from one picture (default 60)
}

func (o Options) withDefaults() Options {
	if o.DetectSide <= 0 {
		o.DetectSide = 640
	}
	if o.MinScore <= 0 {
		o.MinScore = 0.7
	}
	if o.Overlap <= 0 {
		o.Overlap = 0.3
	}
	if o.MinFace <= 0 {
		o.MinFace = 36
	}
	if o.MaxFaces <= 0 {
		o.MaxFaces = 60
	}
	return o
}

// Face is one face in a picture. The numbers are in pixels of the upright picture (the picture turned as the EXIF
// orientation says), at full size.
type Face struct {
	X, Y, W, H float32
	Landmarks  [5][2]float32 // right eye, left eye, nose tip, right mouth corner, left mouth corner (as the picture shows them)
	Score      float32       // how sure the detector is, 0 to 1
	Embedding  [EmbeddingSize]float32
}

// Size is the shorter side of the box.
func (f Face) Size() float32 { return min(f.W, f.H) }

// Analysis is what was found in one picture.
type Analysis struct {
	Width, Height int // the size of the upright picture
	Faces         []Face
}

// Engine finds faces and describes them. It never changes after it is loaded, so several goroutines may use it.
type Engine struct {
	yunet, sface   *onnx.Model
	yIn, sIn, sOut string
	opt            Options
}

// Load reads the two model files from dir and checks them against the SHA-256 above.
func Load(dir string, opt Options) (*Engine, error) {
	yunet, err := loadModel(filepath.Join(dir, YuNetFile), YuNetSHA256)
	if err != nil {
		return nil, err
	}
	sface, err := loadModel(filepath.Join(dir, SFaceFile), SFaceSHA256)
	if err != nil {
		return nil, err
	}
	return newEngine(yunet, sface, opt)
}

func loadModel(path, wantSum string) (*onnx.Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("face model: %w", err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != wantSum {
		return nil, fmt.Errorf("face model %s is not the file that was expected (its SHA-256 is %s)", filepath.Base(path), got)
	}
	m, err := onnx.Load(data)
	if err != nil {
		return nil, fmt.Errorf("face model %s: %w", filepath.Base(path), err)
	}
	return m, nil
}

func newEngine(yunet, sface *onnx.Model, opt Options) (*Engine, error) {
	e := &Engine{yunet: yunet, sface: sface, opt: opt.withDefaults()}
	if in := yunet.InputNames(); len(in) == 1 {
		e.yIn = in[0]
	} else {
		return nil, errors.New("face model: the detector must have one input")
	}
	if in, out := sface.InputNames(), sface.OutputNames(); len(in) == 1 && len(out) == 1 {
		e.sIn, e.sOut = in[0], out[0]
	} else {
		return nil, errors.New("face model: the recogniser must have one input and one output")
	}
	return e, nil
}

// Analyze finds the faces in a picture and describes each. orientation is the EXIF orientation (1 to 8; anything else
// is read as 1). Faces smaller than the minimum are left out.
func (e *Engine) Analyze(img image.Image, orientation int) (*Analysis, error) {
	b := img.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 {
		return &Analysis{}, nil
	}
	if int64(b.Dx())*int64(b.Dy()) > maxPixels {
		return nil, ErrTooLarge
	}
	up := newUpright(img, orientation)
	res := &Analysis{Width: up.w, Height: up.h}

	input, dw, dh := detectorInput(up, e.opt.DetectSide)
	out, err := e.yunet.Run(map[string]*onnx.Tensor{e.yIn: input})
	if err != nil {
		return nil, fmt.Errorf("finding faces: %w", err)
	}
	raw := decodeDetections(out, input.Shape[3], input.Shape[2], e.opt.MinScore)
	raw = suppress(raw, e.opt.Overlap, 0)

	// From the picture of the detector back to the full picture.
	fx, fy := float32(up.w)/float32(dw), float32(up.h)/float32(dh)
	for _, r := range raw {
		f := Face{X: r.x * fx, Y: r.y * fy, W: r.w * fx, H: r.h * fy, Score: r.score}
		if f.Size() < float32(e.opt.MinFace) {
			continue
		}
		var pts [5][2]float64
		for i, p := range r.pts {
			f.Landmarks[i] = [2]float32{p[0] * fx, p[1] * fy}
			pts[i] = [2]float64{float64(f.Landmarks[i][0]), float64(f.Landmarks[i][1])}
		}
		emb, err := e.describe(up, pts)
		if err != nil {
			return nil, err
		}
		f.Embedding = emb
		res.Faces = append(res.Faces, f)
		if len(res.Faces) >= e.opt.MaxFaces {
			break
		}
	}
	return res, nil
}

// describe makes the 128 numbers of one face (length one, so a dot product of two is their cosine).
func (e *Engine) describe(up *upright, pts [5][2]float64) ([EmbeddingSize]float32, error) {
	var emb [EmbeddingSize]float32
	out, err := e.sface.Run(map[string]*onnx.Tensor{e.sIn: alignedFace(up, pts)})
	if err != nil {
		return emb, fmt.Errorf("describing a face: %w", err)
	}
	v := out[e.sOut]
	if v == nil || v.Size() != EmbeddingSize {
		return emb, errors.New("describing a face: the model gave an answer of the wrong size")
	}
	var sum float64
	for _, x := range v.Data {
		sum += float64(x) * float64(x)
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return emb, errors.New("describing a face: the model gave no usable answer")
	}
	inv := float32(1 / math.Sqrt(sum))
	for i, x := range v.Data {
		emb[i] = x * inv
	}
	return emb, nil
}

// Similarity is the cosine of the angle between two faces: 1 for the same description, about 0 for unrelated faces.
// Both must come from Analyze (length one).
func Similarity(a, b *[EmbeddingSize]float32) float32 {
	var s0, s1, s2, s3 float32
	for i := 0; i < EmbeddingSize; i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	return (s0 + s1) + (s2 + s3)
}
