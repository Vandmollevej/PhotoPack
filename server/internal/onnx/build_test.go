package onnx

import (
	"encoding/binary"
	"math"
)

// A small writer of ONNX files, only for the tests: it lets a test build a model in memory instead of keeping a file.

type pbWriter struct{ b []byte }

func (w *pbWriter) varint(v uint64) {
	for v >= 0x80 {
		w.b = append(w.b, byte(v)|0x80)
		v >>= 7
	}
	w.b = append(w.b, byte(v))
}

func (w *pbWriter) tag(num, wire int) { w.varint(uint64(num<<3 | wire)) }

func (w *pbWriter) intField(num int, v int64) {
	w.tag(num, 0)
	w.varint(uint64(v))
}

func (w *pbWriter) bytesField(num int, b []byte) {
	w.tag(num, 2)
	w.varint(uint64(len(b)))
	w.b = append(w.b, b...)
}

func (w *pbWriter) stringField(num int, s string) { w.bytesField(num, []byte(s)) }

func (w *pbWriter) floatField(num int, v float32) {
	w.tag(num, 5)
	w.b = binary.LittleEndian.AppendUint32(w.b, math.Float32bits(v))
}

func (w *pbWriter) packedInts(num int, vs []int64) {
	var inner pbWriter
	for _, v := range vs {
		inner.varint(uint64(v))
	}
	w.bytesField(num, inner.b)
}

// floatTensor encodes a float tensor. With raw the numbers go in raw_data, otherwise in float_data.
func floatTensor(name string, shape []int, data []float32, raw bool) []byte {
	var w pbWriter
	dims := make([]int64, len(shape))
	for i, d := range shape {
		dims[i] = int64(d)
	}
	if len(dims) > 0 {
		w.packedInts(1, dims)
	}
	w.intField(2, typeFloat)
	w.stringField(8, name)
	if raw {
		buf := make([]byte, 0, 4*len(data))
		for _, v := range data {
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
		}
		w.bytesField(9, buf)
	} else if len(data) > 0 {
		buf := make([]byte, 0, 4*len(data))
		for _, v := range data {
			buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(v))
		}
		w.bytesField(4, buf)
	}
	return w.b
}

func int64Tensor(name string, vals []int64) []byte {
	var w pbWriter
	w.packedInts(1, []int64{int64(len(vals))})
	w.intField(2, typeInt64)
	w.packedInts(7, vals)
	w.stringField(8, name)
	return w.b
}

type attr struct{ b []byte }

func attrInts(name string, vs ...int64) attr {
	var w pbWriter
	w.stringField(1, name)
	w.packedInts(8, vs)
	w.intField(20, 7)
	return attr{w.b}
}

func attrInt(name string, v int64) attr {
	var w pbWriter
	w.stringField(1, name)
	w.intField(3, v)
	w.intField(20, 2)
	return attr{w.b}
}

func attrFloat(name string, v float32) attr {
	var w pbWriter
	w.stringField(1, name)
	w.floatField(2, v)
	w.intField(20, 1)
	return attr{w.b}
}

func attrString(name, v string) attr {
	var w pbWriter
	w.stringField(1, name)
	w.stringField(4, v)
	w.intField(20, 3)
	return attr{w.b}
}

func nodeBytes(op, name string, in, out []string, attrs ...attr) []byte {
	var w pbWriter
	for _, s := range in {
		w.stringField(1, s)
	}
	for _, s := range out {
		w.stringField(2, s)
	}
	w.stringField(3, name)
	w.stringField(4, op)
	for _, a := range attrs {
		w.bytesField(5, a.b)
	}
	return w.b
}

// valueInfoBytes encodes a graph input or output of float32. A dimension of 0 is written as a name (open).
func valueInfoBytes(name string, dims ...int) []byte {
	var shape pbWriter
	for _, d := range dims {
		var dim pbWriter
		if d > 0 {
			dim.intField(1, int64(d))
		} else {
			dim.stringField(2, "open")
		}
		shape.bytesField(1, dim.b)
	}
	var tensor pbWriter
	tensor.intField(1, typeFloat)
	tensor.bytesField(2, shape.b)
	var typ pbWriter
	typ.bytesField(1, tensor.b)
	var w pbWriter
	w.stringField(1, name)
	w.bytesField(2, typ.b)
	return w.b
}

type modelSpec struct {
	opset   int64
	nodes   [][]byte
	inits   [][]byte
	inputs  [][]byte
	outputs [][]byte
}

func (s modelSpec) bytes() []byte {
	var g pbWriter
	for _, n := range s.nodes {
		g.bytesField(1, n)
	}
	g.stringField(2, "test")
	for _, t := range s.inits {
		g.bytesField(5, t)
	}
	for _, in := range s.inputs {
		g.bytesField(11, in)
	}
	for _, out := range s.outputs {
		g.bytesField(12, out)
	}
	var opset pbWriter
	opset.stringField(1, "")
	opset.intField(2, s.opset)
	var m pbWriter
	m.intField(1, 6)
	m.stringField(2, "test")
	m.bytesField(7, g.b)
	m.bytesField(8, opset.b)
	return m.b
}
