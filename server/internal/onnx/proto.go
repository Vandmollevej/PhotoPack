package onnx

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// This file reads the protocol buffer format of ONNX files by hand. It needs only the few messages and fields below
// (ModelProto, GraphProto, NodeProto, AttributeProto, TensorProto, ValueInfoProto), so no protobuf library is pulled in.

var errDamaged = errors.New("onnx: the file is cut short or damaged")

type pbReader struct{ b []byte }

func (r *pbReader) more() bool { return len(r.b) > 0 }

func (r *pbReader) varint() (uint64, error) {
	var x uint64
	for i, shift := 0, uint(0); i < len(r.b) && i < 10; i, shift = i+1, shift+7 {
		c := r.b[i]
		x |= uint64(c&0x7f) << shift
		if c < 0x80 {
			r.b = r.b[i+1:]
			return x, nil
		}
	}
	return 0, errDamaged
}

// tag reads the key of a field: its number and its wire type.
func (r *pbReader) tag() (num, wire int, err error) {
	k, err := r.varint()
	if err != nil {
		return 0, 0, err
	}
	return int(k >> 3), int(k & 7), nil
}

func (r *pbReader) bytes() ([]byte, error) {
	n, err := r.varint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(r.b)) {
		return nil, errDamaged
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out, nil
}

func (r *pbReader) fixed32() (uint32, error) {
	if len(r.b) < 4 {
		return 0, errDamaged
	}
	v := binary.LittleEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v, nil
}

func (r *pbReader) skip(wire int) error {
	switch wire {
	case 0:
		_, err := r.varint()
		return err
	case 1:
		if len(r.b) < 8 {
			return errDamaged
		}
		r.b = r.b[8:]
		return nil
	case 2:
		_, err := r.bytes()
		return err
	case 5:
		_, err := r.fixed32()
		return err
	}
	return fmt.Errorf("onnx: unknown wire type %d", wire)
}

// ints reads a repeated integer field, which is either packed (one block) or one value at a time.
func (r *pbReader) ints(wire int, into *[]int64) error {
	if wire == 2 {
		blk, err := r.bytes()
		if err != nil {
			return err
		}
		sub := pbReader{blk}
		for sub.more() {
			v, err := sub.varint()
			if err != nil {
				return err
			}
			*into = append(*into, int64(v))
		}
		return nil
	}
	v, err := r.varint()
	if err != nil {
		return err
	}
	*into = append(*into, int64(v))
	return nil
}

// floats reads a repeated float field, packed or one value at a time.
func (r *pbReader) floats(wire int, into *[]float32) error {
	if wire == 2 {
		blk, err := r.bytes()
		if err != nil {
			return err
		}
		if len(blk)%4 != 0 {
			return errDamaged
		}
		for i := 0; i < len(blk); i += 4 {
			*into = append(*into, math.Float32frombits(binary.LittleEndian.Uint32(blk[i:])))
		}
		return nil
	}
	v, err := r.fixed32()
	if err != nil {
		return err
	}
	*into = append(*into, math.Float32frombits(v))
	return nil
}

// The ONNX data types that the reader knows.
const (
	typeFloat  = 1
	typeInt32  = 6
	typeInt64  = 7
	typeDouble = 11
)

type tensorProto struct {
	name   string
	dims   []int
	dtype  int
	floats []float32 // a float tensor (also doubles, rounded to float32)
	ints   []int64   // an integer tensor
}

func parseTensor(b []byte) (*tensorProto, error) {
	t := &tensorProto{}
	var raw []byte
	var int32s, int64s []int64
	var doubles []float64
	var dims []int64
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1:
			err = r.ints(wire, &dims)
		case num == 2 && wire == 0:
			var v uint64
			v, err = r.varint()
			t.dtype = int(v)
		case num == 4:
			err = r.floats(wire, &t.floats)
		case num == 5:
			err = r.ints(wire, &int32s)
		case num == 7:
			err = r.ints(wire, &int64s)
		case num == 8 && wire == 2:
			var s []byte
			s, err = r.bytes()
			t.name = string(s)
		case num == 9 && wire == 2:
			raw, err = r.bytes()
		case num == 10 && wire == 2:
			var blk []byte
			blk, err = r.bytes()
			if err == nil {
				for i := 0; i+8 <= len(blk); i += 8 {
					doubles = append(doubles, math.Float64frombits(binary.LittleEndian.Uint64(blk[i:])))
				}
			}
		default:
			err = r.skip(wire)
		}
		if err != nil {
			return nil, err
		}
	}
	size := 1
	for _, d := range dims {
		if d < 0 || d > 1<<31 {
			return nil, fmt.Errorf("onnx: tensor %q has a size that makes no sense", t.name)
		}
		t.dims = append(t.dims, int(d))
		size *= int(d)
	}

	switch t.dtype {
	case typeFloat:
		if raw != nil {
			if len(raw) != 4*size {
				return nil, fmt.Errorf("onnx: tensor %q holds %d bytes, but its shape needs %d", t.name, len(raw), 4*size)
			}
			t.floats = make([]float32, size)
			for i := range t.floats {
				t.floats[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
			}
		}
		if len(t.floats) != size {
			return nil, fmt.Errorf("onnx: tensor %q holds %d values, but its shape needs %d", t.name, len(t.floats), size)
		}
	case typeDouble:
		if raw != nil {
			for i := 0; i+8 <= len(raw); i += 8 {
				doubles = append(doubles, math.Float64frombits(binary.LittleEndian.Uint64(raw[i:])))
			}
		}
		if len(doubles) != size {
			return nil, fmt.Errorf("onnx: tensor %q holds %d values, but its shape needs %d", t.name, len(doubles), size)
		}
		t.dtype = typeFloat
		t.floats = make([]float32, size)
		for i, v := range doubles {
			t.floats[i] = float32(v)
		}
	case typeInt64:
		if raw != nil {
			if len(raw) != 8*size {
				return nil, fmt.Errorf("onnx: tensor %q holds %d bytes, but its shape needs %d", t.name, len(raw), 8*size)
			}
			for i := 0; i < size; i++ {
				int64s = append(int64s, int64(binary.LittleEndian.Uint64(raw[8*i:])))
			}
		}
		if len(int64s) != size {
			return nil, fmt.Errorf("onnx: tensor %q holds %d values, but its shape needs %d", t.name, len(int64s), size)
		}
		t.ints = int64s
	case typeInt32:
		if raw != nil {
			if len(raw) != 4*size {
				return nil, fmt.Errorf("onnx: tensor %q holds %d bytes, but its shape needs %d", t.name, len(raw), 4*size)
			}
			for i := 0; i < size; i++ {
				int32s = append(int32s, int64(int32(binary.LittleEndian.Uint32(raw[4*i:]))))
			}
		}
		if len(int32s) != size {
			return nil, fmt.Errorf("onnx: tensor %q holds %d values, but its shape needs %d", t.name, len(int32s), size)
		}
		t.dtype = typeInt64
		t.ints = int32s
	default:
		return nil, fmt.Errorf("onnx: tensor %q has data type %d, which is not supported (only float32, float64, int32 and int64)", t.name, t.dtype)
	}
	return t, nil
}

type attribute struct {
	name   string
	f      float32
	i      int64
	s      string
	ints   []int64
	floats []float32
	t      *tensorProto
	hasF   bool
	hasI   bool
	hasS   bool
}

func parseAttribute(b []byte) (*attribute, error) {
	a := &attribute{}
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wire == 2:
			var s []byte
			s, err = r.bytes()
			a.name = string(s)
		case num == 2 && wire == 5:
			var v uint32
			v, err = r.fixed32()
			a.f, a.hasF = math.Float32frombits(v), true
		case num == 3 && wire == 0:
			var v uint64
			v, err = r.varint()
			a.i, a.hasI = int64(v), true
		case num == 4 && wire == 2:
			var s []byte
			s, err = r.bytes()
			a.s, a.hasS = string(s), true
		case num == 5 && wire == 2:
			var blk []byte
			blk, err = r.bytes()
			if err == nil {
				a.t, err = parseTensor(blk)
			}
		case num == 7:
			err = r.floats(wire, &a.floats)
		case num == 8:
			err = r.ints(wire, &a.ints)
		default:
			err = r.skip(wire)
		}
		if err != nil {
			return nil, err
		}
	}
	return a, nil
}

type nodeProto struct {
	name   string
	op     string
	domain string
	in     []string
	out    []string
	attrs  map[string]*attribute
}

func parseNode(b []byte) (*nodeProto, error) {
	n := &nodeProto{attrs: map[string]*attribute{}}
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		if wire != 2 {
			if err := r.skip(wire); err != nil {
				return nil, err
			}
			continue
		}
		blk, err := r.bytes()
		if err != nil {
			return nil, err
		}
		switch num {
		case 1:
			n.in = append(n.in, string(blk))
		case 2:
			n.out = append(n.out, string(blk))
		case 3:
			n.name = string(blk)
		case 4:
			n.op = string(blk)
		case 7:
			n.domain = string(blk)
		case 5:
			a, err := parseAttribute(blk)
			if err != nil {
				return nil, err
			}
			n.attrs[a.name] = a
		}
	}
	return n, nil
}

type valueInfo struct {
	name string
	dims []int // 0 where the size is a name (a size that is only known when the model runs)
}

func parseValueInfo(b []byte) (valueInfo, error) {
	var v valueInfo
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return v, err
		}
		if wire != 2 {
			if err := r.skip(wire); err != nil {
				return v, err
			}
			continue
		}
		blk, err := r.bytes()
		if err != nil {
			return v, err
		}
		switch num {
		case 1:
			v.name = string(blk)
		case 2: // TypeProto
			v.dims, err = parseTypeDims(blk)
			if err != nil {
				return v, err
			}
		}
	}
	return v, nil
}

// parseTypeDims reads TypeProto.tensor_type.shape.dim[].dim_value.
func parseTypeDims(b []byte) ([]int, error) {
	var dims []int
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		if wire != 2 || num != 1 { // tensor_type
			if err := r.skip(wire); err != nil {
				return nil, err
			}
			continue
		}
		tt, err := r.bytes()
		if err != nil {
			return nil, err
		}
		tr := pbReader{tt}
		for tr.more() {
			n2, w2, err := tr.tag()
			if err != nil {
				return nil, err
			}
			if w2 != 2 || n2 != 2 { // shape
				if err := tr.skip(w2); err != nil {
					return nil, err
				}
				continue
			}
			shape, err := tr.bytes()
			if err != nil {
				return nil, err
			}
			sr := pbReader{shape}
			for sr.more() {
				n3, w3, err := sr.tag()
				if err != nil {
					return nil, err
				}
				if w3 != 2 || n3 != 1 { // dim
					if err := sr.skip(w3); err != nil {
						return nil, err
					}
					continue
				}
				dim, err := sr.bytes()
				if err != nil {
					return nil, err
				}
				d := 0
				dr := pbReader{dim}
				for dr.more() {
					n4, w4, err := dr.tag()
					if err != nil {
						return nil, err
					}
					if n4 == 1 && w4 == 0 {
						v, err := dr.varint()
						if err != nil {
							return nil, err
						}
						d = int(v)
						continue
					}
					if err := dr.skip(w4); err != nil {
						return nil, err
					}
				}
				dims = append(dims, d)
			}
		}
	}
	return dims, nil
}

type graphProto struct {
	nodes   []*nodeProto
	inits   []*tensorProto
	inputs  []valueInfo
	outputs []valueInfo
}

func parseGraph(b []byte) (*graphProto, error) {
	g := &graphProto{}
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		if wire != 2 {
			if err := r.skip(wire); err != nil {
				return nil, err
			}
			continue
		}
		blk, err := r.bytes()
		if err != nil {
			return nil, err
		}
		switch num {
		case 1:
			n, err := parseNode(blk)
			if err != nil {
				return nil, err
			}
			g.nodes = append(g.nodes, n)
		case 5:
			t, err := parseTensor(blk)
			if err != nil {
				return nil, err
			}
			g.inits = append(g.inits, t)
		case 11:
			v, err := parseValueInfo(blk)
			if err != nil {
				return nil, err
			}
			g.inputs = append(g.inputs, v)
		case 12:
			v, err := parseValueInfo(blk)
			if err != nil {
				return nil, err
			}
			g.outputs = append(g.outputs, v)
		}
	}
	return g, nil
}

type modelProto struct {
	opset int64 // of the default operator set
	graph *graphProto
}

func parseModel(b []byte) (*modelProto, error) {
	m := &modelProto{}
	r := pbReader{b}
	for r.more() {
		num, wire, err := r.tag()
		if err != nil {
			return nil, err
		}
		if wire != 2 {
			if err := r.skip(wire); err != nil {
				return nil, err
			}
			continue
		}
		blk, err := r.bytes()
		if err != nil {
			return nil, err
		}
		switch num {
		case 8: // OperatorSetIdProto
			var domain string
			var version int64
			or := pbReader{blk}
			for or.more() {
				n2, w2, err := or.tag()
				if err != nil {
					return nil, err
				}
				switch {
				case n2 == 1 && w2 == 2:
					s, err := or.bytes()
					if err != nil {
						return nil, err
					}
					domain = string(s)
				case n2 == 2 && w2 == 0:
					v, err := or.varint()
					if err != nil {
						return nil, err
					}
					version = int64(v)
				default:
					if err := or.skip(w2); err != nil {
						return nil, err
					}
				}
			}
			if domain == "" || domain == "ai.onnx" {
				m.opset = version
			}
		case 7:
			g, err := parseGraph(blk)
			if err != nil {
				return nil, err
			}
			m.graph = g
		}
	}
	if m.graph == nil {
		return nil, errors.New("onnx: the file holds no graph, so it is not an ONNX model")
	}
	return m, nil
}
