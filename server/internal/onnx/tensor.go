// Package onnx runs small ONNX neural networks on the CPU, in pure Go (no cgo, no shared libraries).
//
// It exists for one purpose: the face models of PhotoPack (docs/PEOPLE-AND-FACE-TRAINING-ANALYSIS-AND-DESIGN.md) have to
// run inside the Synology package, which is one static Go program. It reads ONNX files and runs the few operators that
// those models use (convolutions, batch normalisation, pooling, activations and a fully connected layer). An operator
// that is not here makes loading fail with its name, so a model that needs more is refused instead of run wrongly.
// It is not a general ONNX runtime, and it runs on float32 only.
package onnx

import "fmt"

// Tensor is a dense array of float32 in row-major order (the last dimension changes fastest).
type Tensor struct {
	Shape []int
	Data  []float32
}

// NewTensor returns a tensor of zeros.
func NewTensor(shape ...int) *Tensor {
	return &Tensor{Shape: append([]int(nil), shape...), Data: make([]float32, sizeOf(shape))}
}

// FromData wraps data in a tensor. It panics when the size does not fit the shape: that is a mistake in the caller.
func FromData(data []float32, shape ...int) *Tensor {
	if sizeOf(shape) != len(data) {
		panic(fmt.Sprintf("onnx: %d values do not fit the shape %v", len(data), shape))
	}
	return &Tensor{Shape: append([]int(nil), shape...), Data: data}
}

// Size is the number of values.
func (t *Tensor) Size() int { return len(t.Data) }

// sizeOf is the number of values in a shape. An empty shape is a single value.
func sizeOf(shape []int) int {
	n := 1
	for _, d := range shape {
		n *= d
	}
	return n
}

func sameShape(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
