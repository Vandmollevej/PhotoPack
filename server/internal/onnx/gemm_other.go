//go:build !amd64 || purego

package onnx

// There is no assembly for this processor: everything is plain Go.
const haveKernel = false

func kern4x16(k int, a *float32, lda int, b *float32, ldb int, c *float32, ldc int) {
	panic("onnx: no kernel on this processor")
}

func axpyAVX(n int, w float32, x *float32, y *float32) {
	panic("onnx: no kernel on this processor")
}
