package onnx

import (
	"errors"
	"fmt"
	"math"
)

// The operators. Each one reads its inputs and returns a new tensor: an input is never changed, so a tensor may be
// shared by several values (Reshape and Dropout hand on the same numbers).

func opConv(n *nodeProto, x, w, bias *Tensor) (*Tensor, error) {
	if len(x.Shape) != 4 || len(w.Shape) != 4 {
		return nil, errors.New("only convolutions of pictures (four dimensions) are supported")
	}
	if ap := n.stringAttr("auto_pad", "NOTSET"); ap != "NOTSET" {
		return nil, fmt.Errorf("auto_pad %q is not supported", ap)
	}
	batch, c, h, wd := x.Shape[0], x.Shape[1], x.Shape[2], x.Shape[3]
	m, cg, kh, kw := w.Shape[0], w.Shape[1], w.Shape[2], w.Shape[3]
	if kh != int(firstOr(n.intsAttr("kernel_shape", nil), int64(kh))) {
		return nil, errors.New("kernel_shape does not match the weights")
	}
	group := int(n.intAttr("group", 1))
	if group < 1 || c != cg*group || m%group != 0 {
		return nil, fmt.Errorf("the weights %v do not fit an input of %d channels in %d groups", w.Shape, c, group)
	}
	strides := n.intsAttr("strides", []int64{1, 1})
	pads := n.intsAttr("pads", []int64{0, 0, 0, 0})
	dil := n.intsAttr("dilations", []int64{1, 1})
	if len(strides) != 2 || len(pads) != 4 || len(dil) != 2 {
		return nil, errors.New("strides, pads or dilations have the wrong length")
	}
	if dil[0] != 1 || dil[1] != 1 {
		return nil, errors.New("dilations other than 1 are not supported")
	}
	sh, sw := int(strides[0]), int(strides[1])
	pt, pl, pb, pr := int(pads[0]), int(pads[1]), int(pads[2]), int(pads[3])
	if sh < 1 || sw < 1 || pt < 0 || pl < 0 || pb < 0 || pr < 0 {
		return nil, errors.New("strides or pads make no sense")
	}
	oh := (h+pt+pb-kh)/sh + 1
	ow := (wd+pl+pr-kw)/sw + 1
	if h+pt+pb < kh || wd+pl+pr < kw || oh < 1 || ow < 1 {
		return nil, fmt.Errorf("the picture of %dx%d is too small for the filter %dx%d", h, wd, kh, kw)
	}
	if bias != nil && bias.Size() != m {
		return nil, errors.New("the bias does not fit the weights")
	}
	out := NewTensor(batch, m, oh, ow)
	hw, ohw := h*wd, oh*ow
	for b := 0; b < batch; b++ {
		xb := x.Data[b*c*hw : (b+1)*c*hw]
		yb := out.Data[b*m*ohw : (b+1)*m*ohw]
		switch {
		case group == 1 && kh == 1 && kw == 1 && sh == 1 && sw == 1 && pt == 0 && pl == 0 && pb == 0 && pr == 0:
			// A filter of 1x1 is a matrix product: y (m x hw) = w (m x c) times x (c x hw).
			fillBias(yb, bias, m, ohw)
			gemmAcc(m, ohw, c, w.Data, xb, yb)
		case group == c && cg == 1 && m == c:
			fillBias(yb, bias, m, ohw)
			depthwise(xb, c, h, wd, w.Data, kh, kw, sh, sw, pt, pl, oh, ow, yb)
		default:
			mg := m / group
			k := cg * kh * kw
			col := make([]float32, k*ohw)
			for g := 0; g < group; g++ {
				im2col(xb[g*cg*hw:(g+1)*cg*hw], cg, h, wd, kh, kw, sh, sw, pt, pl, oh, ow, col)
				yg := yb[g*mg*ohw : (g+1)*mg*ohw]
				fillBias(yg, sliceBias(bias, g*mg, mg), mg, ohw)
				gemmAcc(mg, ohw, k, w.Data[g*mg*k:(g+1)*mg*k], col, yg)
			}
		}
	}
	return out, nil
}

func firstOr(v []int64, def int64) int64 {
	if len(v) == 0 {
		return def
	}
	return v[0]
}

func sliceBias(b *Tensor, from, n int) *Tensor {
	if b == nil {
		return nil
	}
	return &Tensor{Shape: []int{n}, Data: b.Data[from : from+n]}
}

// fillBias sets every value of y (m rows of n) to the bias of its row, or to zero without a bias.
func fillBias(y []float32, bias *Tensor, m, n int) {
	if bias == nil {
		clear(y)
		return
	}
	for i := 0; i < m; i++ {
		row := y[i*n : (i+1)*n]
		v := bias.Data[i]
		for j := range row {
			row[j] = v
		}
	}
}

// im2col lays out the windows of one group of channels as the columns of a matrix, so a convolution becomes a matrix product.
func im2col(x []float32, c, h, w, kh, kw, sh, sw, pt, pl, oh, ow int, col []float32) {
	ohw := oh * ow
	for ch := 0; ch < c; ch++ {
		xc := x[ch*h*w : (ch+1)*h*w]
		for ky := 0; ky < kh; ky++ {
			for kx := 0; kx < kw; kx++ {
				row := col[((ch*kh+ky)*kw+kx)*ohw : ((ch*kh+ky)*kw+kx+1)*ohw]
				for oy := 0; oy < oh; oy++ {
					dst := row[oy*ow : (oy+1)*ow]
					iy := oy*sh - pt + ky
					if iy < 0 || iy >= h {
						clear(dst)
						continue
					}
					src := xc[iy*w : (iy+1)*w]
					for ox := range dst {
						ix := ox*sw - pl + kx
						if ix < 0 || ix >= w {
							dst[ox] = 0
						} else {
							dst[ox] = src[ix]
						}
					}
				}
			}
		}
	}
}

// depthwise adds the convolution of every channel with its own filter to y (which holds the bias already).
func depthwise(x []float32, c, h, w int, wt []float32, kh, kw, sh, sw, pt, pl, oh, ow int, y []float32) {
	for ch := 0; ch < c; ch++ {
		xc := x[ch*h*w : (ch+1)*h*w]
		yc := y[ch*oh*ow : (ch+1)*oh*ow]
		wc := wt[ch*kh*kw : (ch+1)*kh*kw]
		for ky := 0; ky < kh; ky++ {
			for kx := 0; kx < kw; kx++ {
				wv := wc[ky*kw+kx]
				// The columns of the output whose input column lies inside the picture.
				lo := 0
				if d := pl - kx; d > 0 {
					lo = (d + sw - 1) / sw
				}
				hiNum := w - 1 + pl - kx
				if hiNum < 0 {
					continue
				}
				hi := min(ow-1, hiNum/sw)
				if lo > hi {
					continue
				}
				for oy := 0; oy < oh; oy++ {
					iy := oy*sh - pt + ky
					if iy < 0 || iy >= h {
						continue
					}
					xrow := xc[iy*w : (iy+1)*w]
					yrow := yc[oy*ow : (oy+1)*ow]
					if sw == 1 {
						ix0 := lo - pl + kx
						src := xrow[ix0 : ix0+hi-lo+1]
						dst := yrow[lo : hi+1]
						src = src[:len(dst)]
						for i := range dst {
							dst[i] += wv * src[i]
						}
						continue
					}
					for ox := lo; ox <= hi; ox++ {
						yrow[ox] += wv * xrow[ox*sw-pl+kx]
					}
				}
			}
		}
	}
}

func opBatchNorm(n *nodeProto, x, scale, bias, mean, variance *Tensor) (*Tensor, error) {
	if len(x.Shape) < 2 {
		return nil, errors.New("the input needs a channel dimension")
	}
	c := x.Shape[1]
	for _, t := range []*Tensor{scale, bias, mean, variance} {
		if t.Size() != c {
			return nil, errors.New("scale, bias, mean and variance must hold one value per channel")
		}
	}
	eps := float64(n.floatAttr("epsilon", 1e-5))
	out := NewTensor(x.Shape...)
	inner := 1
	for _, d := range x.Shape[2:] {
		inner *= d
	}
	for b := 0; b < x.Shape[0]; b++ {
		for ch := 0; ch < c; ch++ {
			a := float32(float64(scale.Data[ch]) / math.Sqrt(float64(variance.Data[ch])+eps))
			s := bias.Data[ch] - mean.Data[ch]*a
			off := (b*c + ch) * inner
			src := x.Data[off : off+inner]
			dst := out.Data[off : off+inner]
			for i := range dst {
				dst[i] = src[i]*a + s
			}
		}
	}
	return out, nil
}

func opUnary(op string, x *Tensor) *Tensor {
	out := NewTensor(x.Shape...)
	switch op {
	case "Relu":
		for i, v := range x.Data {
			if v > 0 {
				out.Data[i] = v
			}
		}
	case "Sigmoid":
		for i, v := range x.Data {
			out.Data[i] = float32(1 / (1 + math.Exp(-float64(v))))
		}
	}
	return out
}

func opPRelu(x, slope *Tensor) (*Tensor, error) {
	out := NewTensor(x.Shape...)
	switch {
	case slope.Size() == 1:
		s := slope.Data[0]
		for i, v := range x.Data {
			if v < 0 {
				v *= s
			}
			out.Data[i] = v
		}
	case len(x.Shape) >= 2 && slope.Size() == x.Shape[1]:
		// One slope for every channel, however the slope is shaped ([C], [C,1,1] or [1,C,1,1]).
		c := x.Shape[1]
		inner := 1
		for _, d := range x.Shape[2:] {
			inner *= d
		}
		for b := 0; b < x.Shape[0]; b++ {
			for ch := 0; ch < c; ch++ {
				s := slope.Data[ch]
				off := (b*c + ch) * inner
				src := x.Data[off : off+inner]
				dst := out.Data[off : off+inner]
				for i, v := range src {
					if v < 0 {
						v *= s
					}
					dst[i] = v
				}
			}
		}
	case slope.Size() == x.Size():
		for i, v := range x.Data {
			if v < 0 {
				v *= slope.Data[i]
			}
			out.Data[i] = v
		}
	default:
		return nil, fmt.Errorf("a slope of shape %v does not fit an input of shape %v", slope.Shape, x.Shape)
	}
	return out, nil
}

func opMaxPool(n *nodeProto, x *Tensor) (*Tensor, error) {
	if len(x.Shape) != 4 {
		return nil, errors.New("only pooling of pictures (four dimensions) is supported")
	}
	if n.intAttr("ceil_mode", 0) != 0 {
		return nil, errors.New("ceil_mode is not supported")
	}
	if ap := n.stringAttr("auto_pad", "NOTSET"); ap != "NOTSET" {
		return nil, fmt.Errorf("auto_pad %q is not supported", ap)
	}
	ks := n.intsAttr("kernel_shape", nil)
	if len(ks) != 2 {
		return nil, errors.New("kernel_shape is missing")
	}
	strides := n.intsAttr("strides", []int64{1, 1})
	pads := n.intsAttr("pads", []int64{0, 0, 0, 0})
	if d := n.intsAttr("dilations", nil); len(d) == 2 && (d[0] != 1 || d[1] != 1) {
		return nil, errors.New("dilations other than 1 are not supported")
	}
	if len(strides) != 2 || len(pads) != 4 || strides[0] < 1 || strides[1] < 1 {
		return nil, errors.New("strides or pads are wrong")
	}
	kh, kw := int(ks[0]), int(ks[1])
	sh, sw := int(strides[0]), int(strides[1])
	pt, pl, pb, pr := int(pads[0]), int(pads[1]), int(pads[2]), int(pads[3])
	batch, c, h, w := x.Shape[0], x.Shape[1], x.Shape[2], x.Shape[3]
	if h+pt+pb < kh || w+pl+pr < kw {
		return nil, errors.New("the picture is too small for the pooling window")
	}
	oh := (h+pt+pb-kh)/sh + 1
	ow := (w+pl+pr-kw)/sw + 1
	out := NewTensor(batch, c, oh, ow)
	negInf := float32(math.Inf(-1))
	for bc := 0; bc < batch*c; bc++ {
		src := x.Data[bc*h*w : (bc+1)*h*w]
		dst := out.Data[bc*oh*ow : (bc+1)*oh*ow]
		for oy := 0; oy < oh; oy++ {
			for ox := 0; ox < ow; ox++ {
				best := negInf
				for ky := 0; ky < kh; ky++ {
					iy := oy*sh - pt + ky
					if iy < 0 || iy >= h {
						continue
					}
					for kx := 0; kx < kw; kx++ {
						ix := ox*sw - pl + kx
						if ix < 0 || ix >= w {
							continue
						}
						if v := src[iy*w+ix]; v > best {
							best = v
						}
					}
				}
				dst[oy*ow+ox] = best
			}
		}
	}
	return out, nil
}

// opResize makes a picture bigger (or smaller) by taking the nearest value. Only the setting that the face models use is
// supported: asymmetric coordinates and rounding down, with the new size given as scales.
func opResize(n *nodeProto, x, scales, sizes *Tensor) (*Tensor, error) {
	if mode := n.stringAttr("mode", "nearest"); mode != "nearest" {
		return nil, fmt.Errorf("the resize mode %q is not supported", mode)
	}
	if cm := n.stringAttr("coordinate_transformation_mode", "half_pixel"); cm != "asymmetric" {
		return nil, fmt.Errorf("the coordinate mode %q is not supported (only asymmetric)", cm)
	}
	if nm := n.stringAttr("nearest_mode", "round_prefer_floor"); nm != "floor" {
		return nil, fmt.Errorf("the nearest mode %q is not supported (only floor)", nm)
	}
	if len(x.Shape) != 4 {
		return nil, errors.New("only pictures (four dimensions) are supported")
	}
	if sizes != nil && sizes.Size() > 0 {
		return nil, errors.New("a new size given as sizes is not supported, only as scales")
	}
	if scales == nil || scales.Size() != 4 || scales.Data[0] != 1 || scales.Data[1] != 1 {
		return nil, errors.New("scales must be four numbers that keep batch and channels")
	}
	batch, c, h, w := x.Shape[0], x.Shape[1], x.Shape[2], x.Shape[3]
	sy, sx := scales.Data[2], scales.Data[3]
	if sy <= 0 || sx <= 0 {
		return nil, errors.New("scales must be positive")
	}
	oh := int(math.Floor(float64(h) * float64(sy)))
	ow := int(math.Floor(float64(w) * float64(sx)))
	if oh < 1 || ow < 1 {
		return nil, errors.New("the new picture would be empty")
	}
	// The column and row of the input that every column and row of the output takes.
	cols := make([]int, ow)
	for ox := range cols {
		cols[ox] = min(w-1, int(math.Floor(float64(float32(ox)/sx))))
	}
	rows := make([]int, oh)
	for oy := range rows {
		rows[oy] = min(h-1, int(math.Floor(float64(float32(oy)/sy))))
	}
	out := NewTensor(batch, c, oh, ow)
	for bc := 0; bc < batch*c; bc++ {
		src := x.Data[bc*h*w : (bc+1)*h*w]
		dst := out.Data[bc*oh*ow : (bc+1)*oh*ow]
		for oy := 0; oy < oh; oy++ {
			srow := src[rows[oy]*w : (rows[oy]+1)*w]
			drow := dst[oy*ow : (oy+1)*ow]
			for ox := range drow {
				drow[ox] = srow[cols[ox]]
			}
		}
	}
	return out, nil
}

// opBinary adds, subtracts or multiplies two tensors; the shapes may differ the way numpy allows (a missing or
// one-sized dimension is repeated).
func opBinary(op string, a, b *Tensor) (*Tensor, error) {
	f := func(x, y float32) float32 {
		switch op {
		case "Add":
			return x + y
		case "Sub":
			return x - y
		}
		return x * y
	}
	if sameShape(a.Shape, b.Shape) {
		out := NewTensor(a.Shape...)
		switch op {
		case "Add":
			for i := range out.Data {
				out.Data[i] = a.Data[i] + b.Data[i]
			}
		case "Sub":
			for i := range out.Data {
				out.Data[i] = a.Data[i] - b.Data[i]
			}
		default:
			for i := range out.Data {
				out.Data[i] = a.Data[i] * b.Data[i]
			}
		}
		return out, nil
	}
	if b.Size() == 1 {
		out := NewTensor(a.Shape...)
		y := b.Data[0]
		for i, x := range a.Data {
			out.Data[i] = f(x, y)
		}
		return out, nil
	}
	if a.Size() == 1 {
		out := NewTensor(b.Shape...)
		x := a.Data[0]
		for i, y := range b.Data {
			out.Data[i] = f(x, y)
		}
		return out, nil
	}
	// The general case.
	rank := max(len(a.Shape), len(b.Shape))
	shape := make([]int, rank)
	as := make([]int, rank) // the step in a for every dimension (0 where a is repeated)
	bs := make([]int, rank)
	stepA, stepB := 1, 1
	for i := rank - 1; i >= 0; i-- {
		da, db := 1, 1
		if j := i - (rank - len(a.Shape)); j >= 0 {
			da = a.Shape[j]
		}
		if j := i - (rank - len(b.Shape)); j >= 0 {
			db = b.Shape[j]
		}
		switch {
		case da == db:
			shape[i] = da
		case da == 1:
			shape[i] = db
		case db == 1:
			shape[i] = da
		default:
			return nil, fmt.Errorf("the shapes %v and %v cannot be combined", a.Shape, b.Shape)
		}
		if da != 1 {
			as[i] = stepA
		}
		if db != 1 {
			bs[i] = stepB
		}
		stepA *= da
		stepB *= db
	}
	out := NewTensor(shape...)
	idx := make([]int, rank)
	offA, offB := 0, 0
	for i := range out.Data {
		out.Data[i] = f(a.Data[offA], b.Data[offB])
		for d := rank - 1; d >= 0; d-- {
			idx[d]++
			offA += as[d]
			offB += bs[d]
			if idx[d] < shape[d] {
				break
			}
			offA -= as[d] * shape[d]
			offB -= bs[d] * shape[d]
			idx[d] = 0
		}
	}
	return out, nil
}

func opTranspose(n *nodeProto, x *Tensor) (*Tensor, error) {
	rank := len(x.Shape)
	perm := make([]int, rank)
	if p := n.intsAttr("perm", nil); p != nil {
		if len(p) != rank {
			return nil, errors.New("perm has the wrong length")
		}
		for i, v := range p {
			perm[i] = int(v)
		}
	} else {
		for i := range perm {
			perm[i] = rank - 1 - i
		}
	}
	seen := make([]bool, rank)
	shape := make([]int, rank)
	for i, p := range perm {
		if p < 0 || p >= rank || seen[p] {
			return nil, errors.New("perm is not a permutation")
		}
		seen[p] = true
		shape[i] = x.Shape[p]
	}
	inStride := make([]int, rank)
	s := 1
	for i := rank - 1; i >= 0; i-- {
		inStride[i] = s
		s *= x.Shape[i]
	}
	step := make([]int, rank) // the step in x for one step along a dimension of the result
	for i, p := range perm {
		step[i] = inStride[p]
	}
	out := NewTensor(shape...)
	idx := make([]int, rank)
	off := 0
	for i := range out.Data {
		out.Data[i] = x.Data[off]
		for d := rank - 1; d >= 0; d-- {
			idx[d]++
			off += step[d]
			if idx[d] < shape[d] {
				break
			}
			off -= step[d] * shape[d]
			idx[d] = 0
		}
	}
	return out, nil
}

func opReshape(n *nodeProto, x *Tensor, target []int64) (*Tensor, error) {
	if n.intAttr("allowzero", 0) != 0 {
		return nil, errors.New("allowzero is not supported")
	}
	shape := make([]int, len(target))
	infer := -1
	known := 1
	for i, d := range target {
		switch {
		case d == 0:
			if i >= len(x.Shape) {
				return nil, errors.New("a 0 in the new shape has no dimension to copy")
			}
			shape[i] = x.Shape[i]
		case d == -1:
			if infer >= 0 {
				return nil, errors.New("only one dimension of the new shape may be -1")
			}
			infer = i
			continue
		case d < 0:
			return nil, errors.New("the new shape makes no sense")
		default:
			shape[i] = int(d)
		}
		known *= shape[i]
	}
	if infer >= 0 {
		if known == 0 || x.Size()%known != 0 {
			return nil, fmt.Errorf("%d values do not fit the new shape %v", x.Size(), target)
		}
		shape[infer] = x.Size() / known
	} else if known != x.Size() {
		return nil, fmt.Errorf("%d values do not fit the new shape %v", x.Size(), target)
	}
	return &Tensor{Shape: shape, Data: x.Data}, nil
}

func opFlatten(n *nodeProto, x *Tensor) (*Tensor, error) {
	axis := int(n.intAttr("axis", 1))
	if axis < 0 {
		axis += len(x.Shape)
	}
	if axis < 0 || axis > len(x.Shape) {
		return nil, errors.New("axis is out of range")
	}
	return &Tensor{Shape: []int{sizeOf(x.Shape[:axis]), sizeOf(x.Shape[axis:])}, Data: x.Data}, nil
}

// opGemm is a fully connected layer: alpha * A * B + beta * C, where A and B may be transposed first.
func opGemm(n *nodeProto, a, b, c *Tensor) (*Tensor, error) {
	if len(a.Shape) != 2 || len(b.Shape) != 2 {
		return nil, errors.New("the inputs must be matrices")
	}
	alpha := n.floatAttr("alpha", 1)
	beta := n.floatAttr("beta", 1)
	transA := n.intAttr("transA", 0) != 0
	transB := n.intAttr("transB", 0) != 0
	am, ak := a.Shape[0], a.Shape[1]
	if transA {
		am, ak = ak, am
	}
	bk, bn := b.Shape[0], b.Shape[1]
	if transB {
		bk, bn = bn, bk
	}
	if ak != bk {
		return nil, fmt.Errorf("the matrices %v and %v cannot be multiplied", a.Shape, b.Shape)
	}
	m, k, nn := am, ak, bn

	// Lay both out as plain (m x k) and (k x n).
	ad := a.Data
	if transA {
		ad = transpose2D(a.Data, a.Shape[0], a.Shape[1])
	}
	out := NewTensor(m, nn)
	if transB {
		// The rows of B are the columns of the result: every value is the dot product of two rows, which are in a row
		// each in memory. That is the usual fully connected layer, and needs no copy of the (big) weights.
		for i := 0; i < m; i++ {
			row := ad[i*k : (i+1)*k]
			for j := 0; j < nn; j++ {
				out.Data[i*nn+j] = dot(row, b.Data[j*k:(j+1)*k])
			}
		}
	} else {
		gemmAcc(m, nn, k, ad, b.Data, out.Data)
	}
	if alpha != 1 {
		for i := range out.Data {
			out.Data[i] *= alpha
		}
	}
	if c != nil && beta != 0 {
		for i := 0; i < m; i++ {
			for j := 0; j < nn; j++ {
				var cv float32
				switch {
				case c.Size() == 1:
					cv = c.Data[0]
				case c.Size() == nn && (len(c.Shape) == 1 || c.Shape[0] == 1):
					cv = c.Data[j]
				case c.Size() == m && len(c.Shape) == 2 && c.Shape[1] == 1:
					cv = c.Data[i]
				case c.Size() == m*nn:
					cv = c.Data[i*nn+j]
				default:
					return nil, fmt.Errorf("the bias of shape %v does not fit the result %dx%d", c.Shape, m, nn)
				}
				out.Data[i*nn+j] += beta * cv
			}
		}
	}
	return out, nil
}

func transpose2D(d []float32, rows, cols int) []float32 {
	t := make([]float32, len(d))
	for i := 0; i < rows; i++ {
		for j := 0; j < cols; j++ {
			t[j*rows+i] = d[i*cols+j]
		}
	}
	return t
}
