package onnx

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

func randomTensor(rng *rand.Rand, shape ...int) *Tensor {
	t := NewTensor(shape...)
	for i := range t.Data {
		t.Data[i] = float32(rng.Float64()*2 - 1)
	}
	return t
}

func assertClose(t *testing.T, name string, got, want []float32, tol float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", name, len(got), len(want))
	}
	for i := range got {
		if d := math.Abs(float64(got[i] - want[i])); d > tol*(1+math.Abs(float64(want[i]))) {
			t.Fatalf("%s: value %d is %v, want %v", name, i, got[i], want[i])
		}
	}
}

// runSingle builds a model of one operator, loads it from bytes and runs it.
func runSingle(t *testing.T, op string, in map[string]*Tensor, consts map[string]*Tensor, ints map[string][]int64, attrs ...attr) *Tensor {
	t.Helper()
	spec := modelSpec{opset: 11}
	var names []string
	for name, tensor := range in {
		names = append(names, name)
		spec.inputs = append(spec.inputs, valueInfoBytes(name, tensor.Shape...))
	}
	var constNames []string
	for name, c := range consts {
		constNames = append(constNames, name)
		spec.inits = append(spec.inits, floatTensor(name, c.Shape, c.Data, len(name)%2 == 0))
	}
	for name, v := range ints {
		constNames = append(constNames, name)
		spec.inits = append(spec.inits, int64Tensor(name, v))
	}
	order := func(n string) int {
		switch n {
		case "x", "a":
			return 0
		case "w", "b":
			return 1
		}
		return 2
	}
	all := append(append([]string{}, names...), constNames...)
	// Operators read their inputs in a fixed order: x, w/b, then the rest by name.
	for i := 0; i < len(all); i++ {
		for j := i + 1; j < len(all); j++ {
			if order(all[j]) < order(all[i]) || (order(all[j]) == order(all[i]) && all[j] < all[i]) {
				all[i], all[j] = all[j], all[i]
			}
		}
	}
	spec.nodes = [][]byte{nodeBytes(op, "n", all, []string{"y"}, attrs...)}
	spec.outputs = [][]byte{valueInfoBytes("y")}
	m, err := Load(spec.bytes())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	out, err := m.Run(in)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return out["y"]
}

// naiveConv is the plain definition of a convolution, to check the fast ones against.
func naiveConv(x, w *Tensor, bias []float32, group, sh, sw, pt, pl, pb, pr int) *Tensor {
	n, c, h, wd := x.Shape[0], x.Shape[1], x.Shape[2], x.Shape[3]
	m, cg, kh, kw := w.Shape[0], w.Shape[1], w.Shape[2], w.Shape[3]
	oh := (h+pt+pb-kh)/sh + 1
	ow := (wd+pl+pr-kw)/sw + 1
	out := NewTensor(n, m, oh, ow)
	mg := m / group
	for b := 0; b < n; b++ {
		for oc := 0; oc < m; oc++ {
			g := oc / mg
			for oy := 0; oy < oh; oy++ {
				for ox := 0; ox < ow; ox++ {
					var s float64
					if bias != nil {
						s = float64(bias[oc])
					}
					for ic := 0; ic < cg; ic++ {
						for ky := 0; ky < kh; ky++ {
							for kx := 0; kx < kw; kx++ {
								iy, ix := oy*sh-pt+ky, ox*sw-pl+kx
								if iy < 0 || iy >= h || ix < 0 || ix >= wd {
									continue
								}
								xv := x.Data[((b*c+g*cg+ic)*h+iy)*wd+ix]
								wv := w.Data[((oc*cg+ic)*kh+ky)*kw+kx]
								s += float64(xv) * float64(wv)
							}
						}
					}
					out.Data[((b*m+oc)*oh+oy)*ow+ox] = float32(s)
				}
			}
		}
	}
	return out
}

func TestConvMatchesTheDefinition(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	cases := []struct {
		name                         string
		n, c, h, w, m, kh, kw, group int
		sh, sw, pt, pl, pb, pr       int
		bias                         bool
	}{
		{"pointwise", 1, 8, 7, 9, 12, 1, 1, 1, 1, 1, 0, 0, 0, 0, false},
		{"pointwise with bias and odd sizes", 2, 5, 3, 31, 7, 1, 1, 1, 1, 1, 0, 0, 0, 0, true},
		{"wide pointwise (more than one block of columns)", 1, 6, 30, 40, 9, 1, 1, 1, 1, 1, 0, 0, 0, 0, true},
		{"3x3 with padding", 1, 3, 10, 12, 5, 3, 3, 1, 1, 1, 1, 1, 1, 1, true},
		{"3x3 with stride 2", 1, 3, 11, 13, 4, 3, 3, 1, 2, 2, 1, 1, 1, 1, false},
		{"depthwise", 1, 6, 9, 11, 6, 3, 3, 6, 1, 1, 1, 1, 1, 1, false},
		{"depthwise with bias", 1, 4, 8, 8, 4, 3, 3, 4, 1, 1, 1, 1, 1, 1, true},
		{"depthwise with stride 2", 1, 5, 12, 10, 5, 3, 3, 5, 2, 2, 1, 1, 1, 1, false},
		{"depthwise 5x5, no padding", 1, 3, 9, 9, 3, 5, 5, 3, 1, 1, 0, 0, 0, 0, false},
		{"grouped", 1, 8, 6, 6, 12, 3, 3, 4, 1, 1, 1, 1, 1, 1, true},
		{"channel multiplier", 1, 3, 6, 6, 6, 3, 3, 3, 1, 1, 1, 1, 1, 1, false},
		{"asymmetric padding", 1, 2, 7, 7, 3, 3, 3, 1, 1, 1, 2, 0, 0, 2, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := randomTensor(rng, tc.n, tc.c, tc.h, tc.w)
			w := randomTensor(rng, tc.m, tc.c/tc.group, tc.kh, tc.kw)
			var bias *Tensor
			var biasData []float32
			in := map[string]*Tensor{"x": x}
			consts := map[string]*Tensor{"w": w}
			if tc.bias {
				bias = randomTensor(rng, tc.m)
				biasData = bias.Data
				consts["bias"] = bias
			}
			got := runSingle(t, "Conv", in, consts, nil,
				attrInts("kernel_shape", int64(tc.kh), int64(tc.kw)),
				attrInts("strides", int64(tc.sh), int64(tc.sw)),
				attrInts("pads", int64(tc.pt), int64(tc.pl), int64(tc.pb), int64(tc.pr)),
				attrInt("group", int64(tc.group)))
			want := naiveConv(x, w, biasData, tc.group, tc.sh, tc.sw, tc.pt, tc.pl, tc.pb, tc.pr)
			if !sameShape(got.Shape, want.Shape) {
				t.Fatalf("shape %v, want %v", got.Shape, want.Shape)
			}
			assertClose(t, "conv", got.Data, want.Data, 1e-5)
		})
	}
}

func TestGemmMatchesTheDefinition(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, sz := range [][3]int{
		{1, 1, 1}, {4, 4, 4}, {5, 7, 3}, {9, 13, 1030}, {3, 2, 600}, {17, 16, 513},
		// The sizes of the tiles of the assembly kernel (4 rows, 16 columns), and the sizes around them.
		{4, 1, 16}, {4, 3, 16}, {8, 32, 64}, {12, 100, 48}, {5, 9, 17}, {7, 5, 31}, {64, 27, 100}, {16, 128, 49},
	} {
		m, k, n := sz[0], sz[1], sz[2]
		a := randomTensor(rng, m, k)
		b := randomTensor(rng, k, n)
		c := randomTensor(rng, m, n) // gemmAcc adds to what is there
		want := make([]float32, m*n)
		for i := 0; i < m; i++ {
			for j := 0; j < n; j++ {
				s := float64(c.Data[i*n+j])
				for p := 0; p < k; p++ {
					s += float64(a.Data[i*k+p]) * float64(b.Data[p*n+j])
				}
				want[i*n+j] = float32(s)
			}
		}
		gemmAcc(m, n, k, a.Data, b.Data, c.Data)
		assertClose(t, "gemm", c.Data, want, 1e-5)
	}
}

func TestAxpyMatchesTheDefinition(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for n := 0; n <= 41; n++ {
		x := randomTensor(rng, max(n, 1)).Data[:n]
		y := randomTensor(rng, max(n, 1)).Data[:n]
		want := make([]float32, n)
		for i := range want {
			want[i] = y[i] + 0.75*x[i]
		}
		axpy(0.75, x, y)
		assertClose(t, "axpy", y, want, 1e-6)
	}
}

func TestGemmOperator(t *testing.T) {
	// y = alpha * a * b^T + beta * c, with a of 2x3 and b of 4x3.
	a := FromData([]float32{1, 2, 3, 4, 5, 6}, 2, 3)
	b := FromData([]float32{1, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 1}, 4, 3)
	c := FromData([]float32{10, 20, 30, 40}, 4)
	got := runSingle(t, "Gemm", map[string]*Tensor{"a": a}, map[string]*Tensor{"b": b, "c": c}, nil,
		attrFloat("alpha", 2), attrFloat("beta", 0.5), attrInt("transB", 1))
	want := []float32{2*1 + 5, 2*2 + 10, 2*3 + 15, 2*6 + 20, 2*4 + 5, 2*5 + 10, 2*6 + 15, 2*15 + 20}
	assertClose(t, "gemm", got.Data, want, 1e-6)
	if !sameShape(got.Shape, []int{2, 4}) {
		t.Fatalf("shape %v", got.Shape)
	}
	// Without transpose, with a bias of one value per row.
	b2 := FromData([]float32{1, 2, 3, 4, 5, 6}, 3, 2)
	c2 := FromData([]float32{100, 200}, 2, 1)
	got = runSingle(t, "Gemm", map[string]*Tensor{"a": a}, map[string]*Tensor{"b": b2, "c": c2}, nil)
	assertClose(t, "gemm plain", got.Data, []float32{22 + 100, 28 + 100, 49 + 200, 64 + 200}, 1e-6)
}

func TestBatchNormalization(t *testing.T) {
	x := FromData([]float32{1, 2, 3, 4, 5, 6, 7, 8}, 1, 2, 2, 2)
	scale := FromData([]float32{2, 1}, 2)
	bias := FromData([]float32{1, -1}, 2)
	mean := FromData([]float32{2.5, 6.5}, 2)
	variance := FromData([]float32{1, 4}, 2)
	spec := modelSpec{opset: 11,
		nodes: [][]byte{nodeBytes("BatchNormalization", "bn", []string{"x", "s", "b", "m", "v"}, []string{"y"}, attrFloat("epsilon", 0))},
		inits: [][]byte{
			floatTensor("s", scale.Shape, scale.Data, true), floatTensor("b", bias.Shape, bias.Data, false),
			floatTensor("m", mean.Shape, mean.Data, true), floatTensor("v", variance.Shape, variance.Data, true),
		},
		inputs:  [][]byte{valueInfoBytes("x", 1, 2, 2, 2)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	m, err := Load(spec.bytes())
	if err != nil {
		t.Fatal(err)
	}
	out, err := m.Run(map[string]*Tensor{"x": x})
	if err != nil {
		t.Fatal(err)
	}
	// Channel 0: 2*(x-2.5)/1+1; channel 1: 1*(x-6.5)/2-1.
	assertClose(t, "bn", out["y"].Data, []float32{-2, 0, 2, 4, -1.75, -1.25, -0.75, -0.25}, 1e-6)
}

func TestSmallOperators(t *testing.T) {
	x := FromData([]float32{-2, -1, 0, 1, 2, 3}, 1, 2, 3)
	t.Run("relu", func(t *testing.T) {
		got := runSingle(t, "Relu", map[string]*Tensor{"x": x}, nil, nil)
		assertClose(t, "relu", got.Data, []float32{0, 0, 0, 1, 2, 3}, 0)
	})
	t.Run("sigmoid", func(t *testing.T) {
		got := runSingle(t, "Sigmoid", map[string]*Tensor{"x": FromData([]float32{0, 100, -100}, 3)}, nil, nil)
		assertClose(t, "sigmoid", got.Data, []float32{0.5, 1, 0}, 1e-6)
	})
	t.Run("prelu per channel", func(t *testing.T) {
		got := runSingle(t, "PRelu", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{0.5, 2}, 2, 1)}, nil)
		assertClose(t, "prelu", got.Data, []float32{-1, -0.5, 0, 1, 2, 3}, 0)
		got = runSingle(t, "PRelu", map[string]*Tensor{"x": FromData([]float32{-4, 4}, 1, 2, 1, 1)}, map[string]*Tensor{"s": FromData([]float32{0.25, 3}, 2, 1, 1)}, nil)
		assertClose(t, "prelu 4d", got.Data, []float32{-1, 4}, 0)
	})
	t.Run("add, sub and mul with a single value and with the same shape", func(t *testing.T) {
		got := runSingle(t, "Sub", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{127.5}, 1)}, nil)
		assertClose(t, "sub", got.Data, []float32{-129.5, -128.5, -127.5, -126.5, -125.5, -124.5}, 1e-6)
		got = runSingle(t, "Mul", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{2}, 1)}, nil)
		assertClose(t, "mul", got.Data, []float32{-4, -2, 0, 2, 4, 6}, 0)
		got = runSingle(t, "Add", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{1, 1, 1, 1, 1, 1}, 1, 2, 3)}, nil)
		assertClose(t, "add", got.Data, []float32{-1, 0, 1, 2, 3, 4}, 0)
	})
	t.Run("add with broadcasting", func(t *testing.T) {
		got := runSingle(t, "Add", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{10, 20, 30}, 3)}, nil)
		assertClose(t, "add row", got.Data, []float32{8, 19, 30, 11, 22, 33}, 0)
		got = runSingle(t, "Add", map[string]*Tensor{"x": x}, map[string]*Tensor{"s": FromData([]float32{100, 200}, 2, 1)}, nil)
		assertClose(t, "add column", got.Data, []float32{98, 99, 100, 201, 202, 203}, 0)
	})
	t.Run("max pooling", func(t *testing.T) {
		in := FromData([]float32{
			1, 2, 5, 0,
			3, 4, 1, 1,
			9, 0, 2, 2,
			1, 1, 3, 8,
		}, 1, 1, 4, 4)
		got := runSingle(t, "MaxPool", map[string]*Tensor{"x": in}, nil, nil,
			attrInts("kernel_shape", 2, 2), attrInts("strides", 2, 2))
		assertClose(t, "maxpool", got.Data, []float32{4, 5, 9, 8}, 0)
		// An odd size is cut (not rounded up), as ceil_mode 0 says.
		odd := FromData(make([]float32, 25), 1, 1, 5, 5)
		got = runSingle(t, "MaxPool", map[string]*Tensor{"x": odd}, nil, nil, attrInts("kernel_shape", 2, 2), attrInts("strides", 2, 2))
		if !sameShape(got.Shape, []int{1, 1, 2, 2}) {
			t.Fatalf("shape %v", got.Shape)
		}
	})
	t.Run("resize to twice the size, nearest", func(t *testing.T) {
		in := FromData([]float32{1, 2, 3, 4}, 1, 1, 2, 2)
		got := runSingle(t, "Resize", map[string]*Tensor{"x": in},
			map[string]*Tensor{"r": FromData(nil, 0), "s": FromData([]float32{1, 1, 2, 2}, 4)}, nil,
			attrString("mode", "nearest"), attrString("coordinate_transformation_mode", "asymmetric"), attrString("nearest_mode", "floor"))
		assertClose(t, "resize", got.Data, []float32{
			1, 1, 2, 2,
			1, 1, 2, 2,
			3, 3, 4, 4,
			3, 3, 4, 4,
		}, 0)
	})
	t.Run("transpose", func(t *testing.T) {
		in := FromData([]float32{1, 2, 3, 4, 5, 6}, 1, 2, 3, 1) // N C H W
		got := runSingle(t, "Transpose", map[string]*Tensor{"x": in}, nil, nil, attrInts("perm", 0, 2, 3, 1))
		if !sameShape(got.Shape, []int{1, 3, 1, 2}) {
			t.Fatalf("shape %v", got.Shape)
		}
		assertClose(t, "transpose", got.Data, []float32{1, 4, 2, 5, 3, 6}, 0)
	})
	t.Run("reshape with -1 and 0", func(t *testing.T) {
		in := FromData([]float32{1, 2, 3, 4, 5, 6}, 2, 3)
		got := runSingle(t, "Reshape", map[string]*Tensor{"x": in}, nil, map[string][]int64{"sh": {0, -1, 1}})
		if !sameShape(got.Shape, []int{2, 3, 1}) {
			t.Fatalf("shape %v", got.Shape)
		}
	})
	t.Run("flatten", func(t *testing.T) {
		in := FromData(make([]float32, 24), 2, 3, 2, 2)
		got := runSingle(t, "Flatten", map[string]*Tensor{"x": in}, nil, nil)
		if !sameShape(got.Shape, []int{2, 12}) {
			t.Fatalf("shape %v", got.Shape)
		}
	})
}

func TestLoadRefusesWhatItCannotRun(t *testing.T) {
	spec := modelSpec{opset: 11,
		nodes:   [][]byte{nodeBytes("LSTM", "n", []string{"x"}, []string{"y"}), nodeBytes("NonMaxSuppression", "m", []string{"x"}, []string{"z"})},
		inputs:  [][]byte{valueInfoBytes("x", 1, 3)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	_, err := Load(spec.bytes())
	if err == nil || !strings.Contains(err.Error(), "LSTM") || !strings.Contains(err.Error(), "NonMaxSuppression") {
		t.Fatalf("got %v, want an error naming both operators", err)
	}

	spec = modelSpec{opset: 11,
		nodes:   [][]byte{nodeBytes("Relu", "n", []string{"never_made"}, []string{"y"})},
		inputs:  [][]byte{valueInfoBytes("x", 1, 3)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	if _, err := Load(spec.bytes()); err == nil || !strings.Contains(err.Error(), "never_made") {
		t.Fatalf("got %v, want an error about a value that is not made", err)
	}

	spec.opset = 99
	if _, err := Load(spec.bytes()); err == nil {
		t.Fatal("a model of a newer operator set was accepted")
	}
}

func TestLoadRefusesDamagedFiles(t *testing.T) {
	spec := modelSpec{opset: 11,
		nodes:   [][]byte{nodeBytes("Relu", "n", []string{"x"}, []string{"y"})},
		inputs:  [][]byte{valueInfoBytes("x", 1, 3)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	good := spec.bytes()
	if _, err := Load(good); err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{1, 5, len(good) / 2, len(good) - 1} {
		if _, err := Load(good[:cut]); err == nil {
			t.Errorf("a file cut at %d of %d bytes was accepted", cut, len(good))
		}
	}
	if _, err := Load(nil); err == nil {
		t.Error("an empty file was accepted")
	}
	if _, err := Load([]byte("this is not an onnx file at all, only text")); err == nil {
		t.Error("a text file was accepted")
	}
}

func TestRunChecksTheInput(t *testing.T) {
	spec := modelSpec{opset: 11,
		nodes:   [][]byte{nodeBytes("Relu", "n", []string{"x"}, []string{"y"})},
		inputs:  [][]byte{valueInfoBytes("x", 1, 3, 0, 0)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	m, err := Load(spec.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got := m.InputNames(); len(got) != 1 || got[0] != "x" {
		t.Fatalf("inputs %v", got)
	}
	if d := m.InputDims("x"); len(d) != 4 || d[1] != 3 || d[2] != 0 {
		t.Fatalf("dims %v", d)
	}
	if _, err := m.Run(map[string]*Tensor{}); err == nil {
		t.Error("a missing input was accepted")
	}
	if _, err := m.Run(map[string]*Tensor{"x": NewTensor(1, 4, 2, 2)}); err == nil {
		t.Error("a wrong number of channels was accepted")
	}
	if _, err := m.Run(map[string]*Tensor{"x": NewTensor(3, 2)}); err == nil {
		t.Error("a wrong rank was accepted")
	}
	out, err := m.Run(map[string]*Tensor{"x": FromData([]float32{-1, 2, -3, 4, 5, -6, 7, 8, 9, -1, -2, 3}, 1, 3, 2, 2)})
	if err != nil {
		t.Fatal(err)
	}
	if out["y"].Data[0] != 0 || out["y"].Data[1] != 2 {
		t.Errorf("got %v", out["y"].Data)
	}
}

// A model with several operators one after the other, checked by hand: a 1x1 convolution that adds the channels, a
// ReLU, a transpose and a reshape, as the face detector ends its branches.
func TestSmallNetworkEndToEnd(t *testing.T) {
	spec := modelSpec{opset: 11,
		nodes: [][]byte{
			nodeBytes("Conv", "c", []string{"x", "w"}, []string{"a"}, attrInts("kernel_shape", 1, 1)),
			nodeBytes("Relu", "r", []string{"a"}, []string{"b"}),
			nodeBytes("Transpose", "t", []string{"b"}, []string{"c"}, attrInts("perm", 0, 2, 3, 1)),
			nodeBytes("Reshape", "s", []string{"c", "shape"}, []string{"y"}),
		},
		inits: [][]byte{
			floatTensor("w", []int{1, 2, 1, 1}, []float32{1, 1}, true),
			int64Tensor("shape", []int64{1, -1, 1}),
		},
		inputs:  [][]byte{valueInfoBytes("x", 1, 2, 0, 0), valueInfoBytes("w", 1, 2, 1, 1)}, // the weights are also listed as inputs, as older exporters do
		outputs: [][]byte{valueInfoBytes("y")},
	}
	m, err := Load(spec.bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.InputNames()) != 1 {
		t.Fatalf("a weight listed as an input must not be asked for: %v", m.InputNames())
	}
	x := FromData([]float32{1, -5, 3, 4, 1, 2, -9, 1}, 1, 2, 2, 2)
	out, err := m.Run(map[string]*Tensor{"x": x})
	if err != nil {
		t.Fatal(err)
	}
	// Sum of the two channels: [2, -3, -6, 5], after ReLU [2, 0, 0, 5].
	if !sameShape(out["y"].Shape, []int{1, 4, 1}) {
		t.Fatalf("shape %v", out["y"].Shape)
	}
	assertClose(t, "y", out["y"].Data, []float32{2, 0, 0, 5}, 0)
	// The input must not have been changed.
	assertClose(t, "x", x.Data, []float32{1, -5, 3, 4, 1, 2, -9, 1}, 0)
}

func TestRunIsSafeToRepeatAndToShare(t *testing.T) {
	spec := modelSpec{opset: 11,
		nodes: [][]byte{
			nodeBytes("Conv", "c", []string{"x", "w"}, []string{"a"}, attrInts("kernel_shape", 1, 1)),
			nodeBytes("Relu", "r", []string{"a"}, []string{"y"}),
		},
		inits:   [][]byte{floatTensor("w", []int{2, 1, 1, 1}, []float32{1, -1}, true)},
		inputs:  [][]byte{valueInfoBytes("x", 1, 1, 0, 0)},
		outputs: [][]byte{valueInfoBytes("y")},
	}
	m, err := Load(spec.bytes())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []float32, 8)
	for i := 0; i < 8; i++ {
		go func() {
			out, err := m.Run(map[string]*Tensor{"x": FromData([]float32{1, 2, 3, 4}, 1, 1, 2, 2)})
			if err != nil {
				done <- nil
				return
			}
			done <- out["y"].Data
		}()
	}
	for i := 0; i < 8; i++ {
		got := <-done
		assertClose(t, "y", got, []float32{1, 2, 3, 4, 0, 0, 0, 0}, 0)
	}
}

func BenchmarkPointwise(b *testing.B) {
	rng := rand.New(rand.NewPCG(5, 6))
	x := randomTensor(rng, 1, 128, 28, 28)
	w := randomTensor(rng, 256, 128, 1, 1)
	n := &nodeProto{attrs: map[string]*attribute{}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := opConv(n, x, w, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(256*128*28*28)*float64(b.N)/b.Elapsed().Seconds()/1e9, "GMAC/s")
}
