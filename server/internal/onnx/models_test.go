package onnx

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These tests run the two real face models and compare with ONNX Runtime (Microsoft's reference runtime), which made the
// numbers below from the same made-up input. They need the model files (docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md
// says where they come from): set PHOTOPACK_MODELS to the folder that holds them. Without it the tests are skipped, and
// CI sets it after it has fetched the files.

const (
	yunetFile = "face_detection_yunet_2026may.onnx"
	sfaceFile = "face_recognition_sface_2021dec.onnx"
)

func loadModel(tb testing.TB, file string) *Model {
	tb.Helper()
	dir := os.Getenv("PHOTOPACK_MODELS")
	if dir == "" {
		tb.Skip("PHOTOPACK_MODELS is not set, so the real models are not tried")
	}
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		tb.Fatalf("the model file: %v", err)
	}
	m, err := Load(data)
	if err != nil {
		tb.Fatalf("load %s: %v", file, err)
	}
	return m
}

func closeTo(got, want, tol float64) bool {
	return math.Abs(got-want) <= tol*(1+math.Abs(want))
}

func sumOf(d []float32) float64 {
	var s float64
	for _, v := range d {
		s += float64(v)
	}
	return s
}

func TestSFaceMatchesOnnxRuntime(t *testing.T) {
	m := loadModel(t, sfaceFile)
	x := NewTensor(1, 3, 112, 112)
	for i := range x.Data {
		x.Data[i] = float32((i*7919 + 13) % 256)
	}
	out, err := m.Run(map[string]*Tensor{"data": x})
	if err != nil {
		t.Fatal(err)
	}
	got := out["fc1"]
	if !sameShape(got.Shape, []int{1, 128}) {
		t.Fatalf("shape %v", got.Shape)
	}
	wantFirst := []float32{0.5002654790878296, 0.3797018229961395, 0.00031147897243499756, -0.31053316593170166,
		0.28330886363983154, 0.04633414372801781, -0.20798742771148682, -0.7335095405578613}
	assertClose(t, "first values", got.Data[:8], wantFirst, 2e-3)
	var sumsq float64
	for _, v := range got.Data {
		sumsq += float64(v) * float64(v)
	}
	if !closeTo(sumOf(got.Data), 4.05523157119751, 2e-3) || !closeTo(sumsq, 15.17596435546875, 2e-3) {
		t.Errorf("sum %v and sum of squares %v differ from ONNX Runtime (4.0552, 15.1760)", sumOf(got.Data), sumsq)
	}
}

func TestYuNetMatchesOnnxRuntime(t *testing.T) {
	m := loadModel(t, yunetFile)
	x := NewTensor(1, 3, 96, 128)
	for i := range x.Data {
		x.Data[i] = float32((i*104729 + 7) % 256)
	}
	out, err := m.Run(map[string]*Tensor{"input": x})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		shape  []int
		sum    float64
		first4 []float32
		last2  []float32
	}{
		{"cls_8", []int{1, 192, 1}, 99.93376922607422, []float32{0.5865691304206848, 0.5974111557006836, 0.5826758742332458, 0.5692263841629028}, []float32{0.4910169839859009, 0.5229337215423584}},
		{"cls_16", []int{1, 48, 1}, 21.741775512695312, []float32{0.5270177721977234, 0.5018979907035828, 0.5069632530212402, 0.5110691785812378}, []float32{0.4339422881603241, 0.4635477066040039}},
		{"cls_32", []int{1, 12, 1}, 6.449488162994385, []float32{0.5534307956695557, 0.5668526887893677, 0.5580760836601257, 0.5428826808929443}, []float32{0.5257129669189453, 0.5345879793167114}},
		{"obj_8", []int{1, 192, 1}, 0.00047579407691955566, []float32{1.0728836059570312e-06, 2.682209014892578e-07, 1.0132789611816406e-06, 2.384185791015625e-07}, []float32{8.940696716308594e-07, 5.692243576049805e-06}},
		{"obj_16", []int{1, 48, 1}, 0.0002665519714355469, []float32{1.58846378326416e-05, 4.649162292480469e-06, 1.0848045349121094e-05, 7.808208465576172e-06}, []float32{1.3679265975952148e-05, 2.828240394592285e-05}},
		{"obj_32", []int{1, 12, 1}, 0.0005936622619628906, []float32{2.4259090423583984e-05, 3.737211227416992e-05, 4.553794860839844e-05, 5.868077278137207e-05}, []float32{5.093216896057129e-05, 0.0001169741153717041}},
		{"bbox_8", []int{1, 192, 4}, 496.3074645996094, []float32{0.22642359137535095, 0.19359946250915527, 0.7031899094581604, 0.922867476940155}, []float32{0.6615282297134399, 0.8884814381599426}},
		{"bbox_16", []int{1, 48, 4}, 31.76993751525879, []float32{0.40253227949142456, 0.3781189024448395, -0.15117335319519043, 0.029623761773109436}, []float32{-0.15744942426681519, -0.13141761720180511}},
		{"bbox_32", []int{1, 12, 4}, 38.88005447387695, []float32{1.0774900913238525, 1.135319471359253, 0.9768218398094177, 1.1421515941619873}, []float32{0.9142496585845947, 1.0272047519683838}},
		{"kps_8", []int{1, 192, 10}, 1018.592529296875, []float32{-0.2594815790653229, -0.16527505218982697, 0.3419843912124634, -0.23153573274612427}, []float32{1.025224208831787, 0.8287277817726135}},
		{"kps_16", []int{1, 48, 10}, 220.43148803710938, []float32{0.20036354660987854, -0.0010346323251724243, 0.31258729100227356, -0.0026249289512634277}, []float32{0.4342455267906189, 0.48121243715286255}},
		{"kps_32", []int{1, 12, 10}, 88.2457275390625, []float32{-0.07440920174121857, 0.2860639989376068, 1.18329656124115, 0.18248754739761353}, []float32{0.8520708084106445, 0.9533495903015137}},
	}
	for _, c := range cases {
		got := out[c.name]
		if got == nil {
			t.Fatalf("%s: no output", c.name)
		}
		if !sameShape(got.Shape, c.shape) {
			t.Fatalf("%s: shape %v, want %v", c.name, got.Shape, c.shape)
		}
		if !closeTo(sumOf(got.Data), c.sum, 2e-3) {
			t.Errorf("%s: sum %v, want %v", c.name, sumOf(got.Data), c.sum)
		}
		for i, w := range c.first4 {
			if math.Abs(float64(got.Data[i]-w)) > 2e-3*(1+math.Abs(float64(w))) {
				t.Errorf("%s: value %d is %v, want %v", c.name, i, got.Data[i], w)
			}
		}
		for i, w := range c.last2 {
			g := got.Data[len(got.Data)-2+i]
			if math.Abs(float64(g-w)) > 2e-3*(1+math.Abs(float64(w))) {
				t.Errorf("%s: last value %d is %v, want %v", c.name, i, g, w)
			}
		}
	}
}

// TestSpeedOfTheModels only prints how long the real models take on this machine (run with -v). It is no check.
func TestSpeedOfTheModels(t *testing.T) {
	sface := loadModel(t, sfaceFile)
	yunet := loadModel(t, yunetFile)
	face := NewTensor(1, 3, 112, 112)
	picture := NewTensor(1, 3, 480, 640)
	for i := range face.Data {
		face.Data[i] = float32(i % 255)
	}
	for i := range picture.Data {
		picture.Data[i] = float32(i % 253)
	}
	timeIt := func(name string, runs int, f func() error) {
		if err := f(); err != nil { // the first run also warms up the memory
			t.Fatal(err)
		}
		start := time.Now()
		for i := 0; i < runs; i++ {
			if err := f(); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%s: %v per run (%d runs)", name, time.Since(start)/time.Duration(runs), runs)
	}
	timeIt("SFace, one face of 112x112", 5, func() error {
		_, err := sface.Run(map[string]*Tensor{"data": face})
		return err
	})
	timeIt("YuNet, one picture of 640x480", 5, func() error {
		_, err := yunet.Run(map[string]*Tensor{"input": picture})
		return err
	})
}
