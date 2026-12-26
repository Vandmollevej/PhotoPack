package onnx

// gemmAcc adds the product of two matrices to c: c (m x n) += a (m x k) * b (k x n). All three are dense and row-major.
//
// On an x86-64 processor that has AVX2 and FMA (the Synology DS925+ has) most of the work is done by a kernel in assembly
// (gemm_amd64.s) on tiles of 4 rows and 16 columns. What does not fill a tile, and every other processor, uses plain Go:
// four rows of a and four steps of k are done together, so every value that is read from b and c is used for several
// multiplications, and the columns are handled in blocks that stay in the processor's first-level cache.
func gemmAcc(m, n, k int, a, b, c []float32) {
	if haveKernel && m >= 4 && n >= 16 && k > 0 {
		m4, n16 := m/4*4, n/16*16
		for i := 0; i < m4; i += 4 {
			for j := 0; j < n16; j += 16 {
				kern4x16(k, &a[i*k], k, &b[j], n, &c[i*n+j], n)
			}
		}
		if n16 < n {
			gemmScalar(0, m4, n16, n, n, k, a, b, c)
		}
		if m4 < m {
			gemmScalar(m4, m, 0, n, n, k, a, b, c)
		}
		return
	}
	gemmScalar(0, m, 0, n, n, k, a, b, c)
}

// gemmScalar does the rows i0 to i1 and the columns j0 to j1 of gemmAcc in plain Go.
func gemmScalar(i0, i1, j0, j1, n, k int, a, b, c []float32) {
	const block = 512 // columns of b and c handled in one go
	for jb := j0; jb < j1; jb += block {
		je := min(jb+block, j1)
		i := i0
		for ; i+4 <= i1; i += 4 {
			c0 := c[i*n+jb : i*n+je]
			c1 := c[(i+1)*n+jb : (i+1)*n+je]
			c2 := c[(i+2)*n+jb : (i+2)*n+je]
			c3 := c[(i+3)*n+jb : (i+3)*n+je]
			c1, c2, c3 = c1[:len(c0)], c2[:len(c0)], c3[:len(c0)]
			a0 := a[i*k : (i+1)*k]
			a1 := a[(i+1)*k : (i+2)*k]
			a2 := a[(i+2)*k : (i+3)*k]
			a3 := a[(i+3)*k : (i+4)*k]
			p := 0
			for ; p+4 <= k; p += 4 {
				b0 := b[p*n+jb : p*n+je]
				b1 := b[(p+1)*n+jb : (p+1)*n+je]
				b2 := b[(p+2)*n+jb : (p+2)*n+je]
				b3 := b[(p+3)*n+jb : (p+3)*n+je]
				b0, b1, b2, b3 = b0[:len(c0)], b1[:len(c0)], b2[:len(c0)], b3[:len(c0)]
				a00, a01, a02, a03 := a0[p], a0[p+1], a0[p+2], a0[p+3]
				a10, a11, a12, a13 := a1[p], a1[p+1], a1[p+2], a1[p+3]
				a20, a21, a22, a23 := a2[p], a2[p+1], a2[p+2], a2[p+3]
				a30, a31, a32, a33 := a3[p], a3[p+1], a3[p+2], a3[p+3]
				for j := range c0 {
					x0, x1, x2, x3 := b0[j], b1[j], b2[j], b3[j]
					c0[j] += a00*x0 + a01*x1 + a02*x2 + a03*x3
					c1[j] += a10*x0 + a11*x1 + a12*x2 + a13*x3
					c2[j] += a20*x0 + a21*x1 + a22*x2 + a23*x3
					c3[j] += a30*x0 + a31*x1 + a32*x2 + a33*x3
				}
			}
			for ; p < k; p++ {
				bp := b[p*n+jb : p*n+je]
				bp = bp[:len(c0)]
				a0p, a1p, a2p, a3p := a0[p], a1[p], a2[p], a3[p]
				for j := range c0 {
					x := bp[j]
					c0[j] += a0p * x
					c1[j] += a1p * x
					c2[j] += a2p * x
					c3[j] += a3p * x
				}
			}
		}
		for ; i < i1; i++ {
			ci := c[i*n+jb : i*n+je]
			ai := a[i*k : (i+1)*k]
			p := 0
			for ; p+4 <= k; p += 4 {
				b0 := b[p*n+jb : p*n+je]
				b1 := b[(p+1)*n+jb : (p+1)*n+je]
				b2 := b[(p+2)*n+jb : (p+2)*n+je]
				b3 := b[(p+3)*n+jb : (p+3)*n+je]
				b0, b1, b2, b3 = b0[:len(ci)], b1[:len(ci)], b2[:len(ci)], b3[:len(ci)]
				a0, a1, a2, a3 := ai[p], ai[p+1], ai[p+2], ai[p+3]
				for j := range ci {
					ci[j] += a0*b0[j] + a1*b1[j] + a2*b2[j] + a3*b3[j]
				}
			}
			for ; p < k; p++ {
				bp := b[p*n+jb : p*n+je]
				bp = bp[:len(ci)]
				av := ai[p]
				for j := range ci {
					ci[j] += av * bp[j]
				}
			}
		}
	}
}

// axpy adds w times x to y (y[i] += w * x[i]); x and y have the same length.
func axpy(w float32, x, y []float32) {
	y = y[:len(x)]
	i := 0
	if haveKernel && len(x) >= 8 {
		i = len(x) / 8 * 8
		axpyAVX(i, w, &x[0], &y[0])
	}
	for ; i < len(x); i++ {
		y[i] += w * x[i]
	}
}

// dot is the dot product of two vectors of the same length.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return (s0 + s1) + (s2 + s3)
}
