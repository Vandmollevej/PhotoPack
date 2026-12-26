//go:build amd64 && !purego

package onnx

import (
	"math/rand/v2"
	"testing"
)

// On a processor that has the assembly kernel, the kernel and plain Go must give the same numbers (to the rounding of a
// sum in another order): both are tried here on the same matrices, one after the other.
func TestTheKernelAndPlainGoAgree(t *testing.T) {
	if !haveKernel {
		t.Skip("this processor has no AVX2 and FMA")
	}
	rng := rand.New(rand.NewPCG(9, 10))
	for _, sz := range [][3]int{{4, 16, 16}, {8, 33, 64}, {13, 70, 130}, {64, 27, 400}, {32, 160, 49}, {5, 40, 1}} {
		m, k, n := sz[0], sz[1], sz[2]
		a := randomTensor(rng, m, k)
		b := randomTensor(rng, k, n)
		start := randomTensor(rng, m, n)
		withKernel := append([]float32(nil), start.Data...)
		gemmAcc(m, n, k, a.Data, b.Data, withKernel)
		haveKernel = false
		plain := append([]float32(nil), start.Data...)
		gemmAcc(m, n, k, a.Data, b.Data, plain)
		haveKernel = true
		assertClose(t, "kernel against plain Go", withKernel, plain, 2e-5)
	}
}

func BenchmarkKernel(b *testing.B) {
	if !haveKernel {
		b.Skip("this processor has no AVX2 and FMA")
	}
	rng := rand.New(rand.NewPCG(11, 12))
	const m, k, n = 128, 128, 784
	a := randomTensor(rng, m, k)
	x := randomTensor(rng, k, n)
	c := make([]float32, m*n)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		gemmAcc(m, n, k, a.Data, x.Data, c)
	}
	b.ReportMetric(float64(m*k*n)*float64(b.N)/b.Elapsed().Seconds()/1e9, "GMAC/s")
}
