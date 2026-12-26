package onnx

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// supported lists the operators this package can run.
var supported = map[string]bool{
	"Conv": true, "BatchNormalization": true, "Relu": true, "PRelu": true, "Sigmoid": true,
	"MaxPool": true, "Resize": true, "Add": true, "Sub": true, "Mul": true,
	"Transpose": true, "Reshape": true, "Flatten": true, "Dropout": true, "Gemm": true,
}

// Model is an ONNX model that is loaded and checked, and can be run. A Model never changes after it is loaded, so
// several goroutines may run it at the same time.
type Model struct {
	nodes   []*nodeProto
	floats  map[string]*Tensor // the constants of the model that are numbers (weights, scales)
	ints    map[string][]int64 // the constants that are whole numbers (the shapes in Reshape)
	inputs  []valueInfo        // the inputs a caller must give (the graph inputs that are not constants)
	outputs []string
	lastUse map[string]int // for every value: the last node that reads it, so it can be freed
}

// Load reads and checks a model. It fails, naming the operator, when the model needs one that is not supported.
func Load(data []byte) (*Model, error) {
	pm, err := parseModel(data)
	if err != nil {
		return nil, err
	}
	if pm.opset > 21 {
		return nil, fmt.Errorf("onnx: operator set %d is newer than this package knows", pm.opset)
	}
	g := pm.graph
	m := &Model{
		nodes:   g.nodes,
		floats:  map[string]*Tensor{},
		ints:    map[string][]int64{},
		lastUse: map[string]int{},
	}
	for _, t := range g.inits {
		switch {
		case t.ints != nil || t.dtype == typeInt64:
			m.ints[t.name] = t.ints
		default:
			m.floats[t.name] = &Tensor{Shape: t.dims, Data: t.floats}
		}
	}
	for _, in := range g.inputs {
		if _, isConst := m.floats[in.name]; isConst {
			continue
		}
		if _, isConst := m.ints[in.name]; isConst {
			continue
		}
		m.inputs = append(m.inputs, in)
	}
	for _, out := range g.outputs {
		m.outputs = append(m.outputs, out.name)
	}
	if len(m.outputs) == 0 {
		return nil, errors.New("onnx: the model has no output")
	}

	// Check the operators and that every value is made before it is read (the file must be in running order).
	known := map[string]bool{}
	for name := range m.floats {
		known[name] = true
	}
	for name := range m.ints {
		known[name] = true
	}
	for _, in := range m.inputs {
		known[in.name] = true
	}
	var missing []string
	for i, n := range m.nodes {
		if n.domain != "" && n.domain != "ai.onnx" {
			return nil, fmt.Errorf("onnx: node %q uses the operator set %q, which is not supported", n.name, n.domain)
		}
		if !supported[n.op] {
			missing = append(missing, n.op)
			continue
		}
		for _, in := range n.in {
			if in == "" {
				continue
			}
			if !known[in] {
				return nil, fmt.Errorf("onnx: node %q (%s) reads %q, which is not made before it", n.name, n.op, in)
			}
			m.lastUse[in] = i
		}
		for _, out := range n.out {
			known[out] = true
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		uniq := missing[:0]
		for i, op := range missing {
			if i == 0 || op != missing[i-1] {
				uniq = append(uniq, op)
			}
		}
		return nil, fmt.Errorf("onnx: the model needs operators that are not supported: %s", strings.Join(uniq, ", "))
	}
	for _, out := range m.outputs {
		if !known[out] {
			return nil, fmt.Errorf("onnx: the output %q is never made", out)
		}
		m.lastUse[out] = len(m.nodes) // an output is never freed
	}
	return m, nil
}

// InputNames lists the inputs a caller must give.
func (m *Model) InputNames() []string {
	out := make([]string, len(m.inputs))
	for i, in := range m.inputs {
		out[i] = in.name
	}
	return out
}

// InputDims says the sizes the model was made for, 0 where a size is open (only known when the model runs).
func (m *Model) InputDims(name string) []int {
	for _, in := range m.inputs {
		if in.name == name {
			return append([]int(nil), in.dims...)
		}
	}
	return nil
}

// OutputNames lists the outputs, in the order of the file.
func (m *Model) OutputNames() []string { return append([]string(nil), m.outputs...) }

// Run runs the model on the given inputs and returns all its outputs by name. The input tensors are only read.
func (m *Model) Run(inputs map[string]*Tensor) (map[string]*Tensor, error) {
	vals := make(map[string]*Tensor, len(m.nodes)+len(m.floats))
	for name, t := range m.floats {
		vals[name] = t
	}
	for _, in := range m.inputs {
		t, ok := inputs[in.name]
		if !ok {
			return nil, fmt.Errorf("onnx: the input %q is missing", in.name)
		}
		if len(in.dims) > 0 && len(in.dims) != len(t.Shape) {
			return nil, fmt.Errorf("onnx: the input %q has %d dimensions, but the model wants %d", in.name, len(t.Shape), len(in.dims))
		}
		for i, d := range in.dims {
			if d > 0 && i < len(t.Shape) && t.Shape[i] != d {
				return nil, fmt.Errorf("onnx: the input %q has the shape %v, but the model wants %v", in.name, t.Shape, in.dims)
			}
		}
		vals[in.name] = t
	}
	for idx, n := range m.nodes {
		outs, err := m.exec(n, vals)
		if err != nil {
			return nil, fmt.Errorf("onnx: %s (%s): %w", n.name, n.op, err)
		}
		for i, name := range n.out {
			if name != "" && i < len(outs) && outs[i] != nil {
				vals[name] = outs[i]
			}
		}
		for _, in := range n.in {
			if in != "" && m.lastUse[in] == idx {
				delete(vals, in) // a constant stays in the model; only this run forgets it
			}
		}
	}
	res := make(map[string]*Tensor, len(m.outputs))
	for _, name := range m.outputs {
		res[name] = vals[name]
	}
	return res, nil
}

func (m *Model) exec(n *nodeProto, vals map[string]*Tensor) ([]*Tensor, error) {
	arg := func(i int) (*Tensor, error) {
		if i >= len(n.in) || n.in[i] == "" {
			return nil, fmt.Errorf("input %d is missing", i)
		}
		t := vals[n.in[i]]
		if t == nil {
			return nil, fmt.Errorf("input %q has no value", n.in[i])
		}
		return t, nil
	}
	optional := func(i int) *Tensor {
		if i >= len(n.in) || n.in[i] == "" {
			return nil
		}
		return vals[n.in[i]]
	}
	one := func(t *Tensor, err error) ([]*Tensor, error) {
		if err != nil {
			return nil, err
		}
		return []*Tensor{t}, nil
	}

	switch n.op {
	case "Conv":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		w, err := arg(1)
		if err != nil {
			return nil, err
		}
		return one(opConv(n, x, w, optional(2)))
	case "BatchNormalization":
		var in [5]*Tensor
		for i := range in {
			t, err := arg(i)
			if err != nil {
				return nil, err
			}
			in[i] = t
		}
		return one(opBatchNorm(n, in[0], in[1], in[2], in[3], in[4]))
	case "Relu", "Sigmoid":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return one(opUnary(n.op, x), nil)
	case "PRelu":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		slope, err := arg(1)
		if err != nil {
			return nil, err
		}
		return one(opPRelu(x, slope))
	case "MaxPool":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return one(opMaxPool(n, x))
	case "Resize":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return one(opResize(n, x, optional(2), optional(3)))
	case "Add", "Sub", "Mul":
		a, err := arg(0)
		if err != nil {
			return nil, err
		}
		b, err := arg(1)
		if err != nil {
			return nil, err
		}
		return one(opBinary(n.op, a, b))
	case "Transpose":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return one(opTranspose(n, x))
	case "Reshape":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		if len(n.in) < 2 {
			return nil, errors.New("the new shape is missing")
		}
		shape, ok := m.ints[n.in[1]]
		if !ok {
			return nil, fmt.Errorf("the new shape %q is not a constant of the model", n.in[1])
		}
		return one(opReshape(n, x, shape))
	case "Flatten":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return one(opFlatten(n, x))
	case "Dropout":
		x, err := arg(0)
		if err != nil {
			return nil, err
		}
		return []*Tensor{x}, nil // when a model is run (not trained) dropout does nothing
	case "Gemm":
		a, err := arg(0)
		if err != nil {
			return nil, err
		}
		b, err := arg(1)
		if err != nil {
			return nil, err
		}
		return one(opGemm(n, a, b, optional(2)))
	}
	return nil, fmt.Errorf("the operator %s is not supported", n.op)
}

func (n *nodeProto) intAttr(name string, def int64) int64 {
	if a, ok := n.attrs[name]; ok && a.hasI {
		return a.i
	}
	return def
}

func (n *nodeProto) floatAttr(name string, def float32) float32 {
	if a, ok := n.attrs[name]; ok && a.hasF {
		return a.f
	}
	return def
}

func (n *nodeProto) stringAttr(name, def string) string {
	if a, ok := n.attrs[name]; ok && a.hasS {
		return a.s
	}
	return def
}

func (n *nodeProto) intsAttr(name string, def []int64) []int64 {
	if a, ok := n.attrs[name]; ok && a.ints != nil {
		return a.ints
	}
	return def
}
