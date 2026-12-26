//go:build amd64 && !purego

package onnx

import "golang.org/x/sys/cpu"

// haveKernel says whether the assembly below may run: it needs AVX2 and FMA, which every x86-64 processor of the last ten
// years has, but the program is checked at run time, so an older one falls back to plain Go instead of stopping.
var haveKernel = cpu.X86.HasAVX2 && cpu.X86.HasFMA

// kern4x16 adds the product of 4 rows of a (k long, rows lda apart) and a panel of b (k rows, ldb apart, 16 columns) to
// 4 rows of 16 values of c (rows ldc apart). The three distances are in numbers, not bytes.
//
//go:noescape
func kern4x16(k int, a *float32, lda int, b *float32, ldb int, c *float32, ldc int)

// axpyAVX adds w times the n values at x to the n values at y. n must be a multiple of 8.
//
//go:noescape
func axpyAVX(n int, w float32, x *float32, y *float32)
