// Copyright (c) 2019 Binance
// Copyright (c) 2026 Hemi Labs, Inc.
// Use of this source code is governed by the MIT License,
// which can be found in the LICENSE file.

package facproof

import (
	"crypto/elliptic"
	"errors"
	"fmt"
	"io"
	"math/big"

	"github.com/hemilabs/x/tss/v3/common"
)

const (
	ProofFacBytesParts = 11
)

type (
	ProofFac struct {
		P, Q, A, B, T, Sigma, Z1, Z2, W1, W2, V *big.Int
	}
)

// NewProof implements prooffac. Session provides SSID domain separation (replay prevention).
func NewProof(Session []byte, ec elliptic.Curve, N0, NCap, s, t, N0p, N0q *big.Int, rand io.Reader) (*ProofFac, error) {
	if ec == nil || N0 == nil || NCap == nil || s == nil || t == nil || N0p == nil || N0q == nil {
		return nil, errors.New("ProveFac constructor received nil value(s)")
	}

	q := ec.Params().N
	q3 := new(big.Int).Mul(q, q)
	q3 = new(big.Int).Mul(q, q3)
	qNCap := new(big.Int).Mul(q, NCap)
	qN0NCap := new(big.Int).Mul(qNCap, N0)
	q3NCap := new(big.Int).Mul(q3, NCap)
	q3N0NCap := new(big.Int).Mul(q3NCap, N0)
	sqrtN0 := new(big.Int).Sqrt(N0)
	q3SqrtN0 := new(big.Int).Mul(q3, sqrtN0)

	// Fig 28.1 sample
	alpha := common.GetRandomPositiveInt(rand, q3SqrtN0)
	beta := common.GetRandomPositiveInt(rand, q3SqrtN0)
	mu := common.GetRandomPositiveInt(rand, qNCap)
	nu := common.GetRandomPositiveInt(rand, qNCap)
	sigma := common.GetRandomPositiveInt(rand, qN0NCap)
	r := common.GetRandomPositiveRelativelyPrimeInt(rand, q3N0NCap)
	x := common.GetRandomPositiveInt(rand, q3NCap)
	y := common.GetRandomPositiveInt(rand, q3NCap)

	// Fig 28.1 compute
	modNCap := common.ModInt(NCap)
	P := modNCap.Exp(s, N0p)
	P = modNCap.Mul(P, modNCap.Exp(t, mu))

	Q := modNCap.Exp(s, N0q)
	Q = modNCap.Mul(Q, modNCap.Exp(t, nu))

	A := modNCap.Exp(s, alpha)
	A = modNCap.Mul(A, modNCap.Exp(t, x))

	B := modNCap.Exp(s, beta)
	B = modNCap.Mul(B, modNCap.Exp(t, y))

	T := modNCap.Exp(Q, alpha)
	T = modNCap.Mul(T, modNCap.Exp(t, r))

	// Fig 28.2 e
	var e *big.Int
	{
		eHash := common.SHA512_256i_TAGGED(Session, N0, NCap, s, t, P, Q, A, B, T, sigma)
		e = common.RejectionSample(q, eHash)
	}

	// Fig 28.3
	z1 := new(big.Int).Mul(e, N0p)
	z1 = new(big.Int).Add(z1, alpha)

	z2 := new(big.Int).Mul(e, N0q)
	z2 = new(big.Int).Add(z2, beta)

	w1 := new(big.Int).Mul(e, mu)
	w1 = new(big.Int).Add(w1, x)

	w2 := new(big.Int).Mul(e, nu)
	w2 = new(big.Int).Add(w2, y)

	v := new(big.Int).Mul(nu, N0p)
	v = new(big.Int).Sub(sigma, v)
	v = new(big.Int).Mul(e, v)
	v = new(big.Int).Add(v, r)

	return &ProofFac{P: P, Q: Q, A: A, B: B, T: T, Sigma: sigma, Z1: z1, Z2: z2, W1: w1, W2: w2, V: v}, nil
}

func NewProofFromBytes(bzs [][]byte) (*ProofFac, error) {
	if !common.NonEmptyMultiBytes(bzs, ProofFacBytesParts) {
		return nil, fmt.Errorf("expected %d byte parts to construct ProofFac", ProofFacBytesParts)
	}
	// [FORK] V uses sign-magnitude encoding: first byte is 0x00 (positive) or 0x01 (negative).
	// Upstream uses SetBytes which cannot represent negative V, silently truncating
	// to |V| and causing verification failures for ~50% of honest proofs.
	vBz := bzs[10] //nolint:gosec // len(bzs) >= 11 checked above
	if len(vBz) < 1 {
		return nil, fmt.Errorf("v field too short for sign-magnitude decoding")
	}
	vSign := vBz[0]
	if vSign != 0x00 && vSign != 0x01 {
		return nil, fmt.Errorf("invalid V sign byte: 0x%02x", vSign)
	}
	vAbs := new(big.Int).SetBytes(vBz[1:])
	if vSign == 0x01 {
		if vAbs.Sign() == 0 {
			return nil, fmt.Errorf("negative zero V encoding is not canonical")
		}
		vAbs.Neg(vAbs)
	}
	return &ProofFac{
		P:     new(big.Int).SetBytes(bzs[0]), //nolint:gosec // guarded by NonEmptyMultiBytes
		Q:     new(big.Int).SetBytes(bzs[1]), //nolint:gosec // guarded by NonEmptyMultiBytes
		A:     new(big.Int).SetBytes(bzs[2]), //nolint:gosec // guarded by NonEmptyMultiBytes
		B:     new(big.Int).SetBytes(bzs[3]), //nolint:gosec // guarded by NonEmptyMultiBytes
		T:     new(big.Int).SetBytes(bzs[4]), //nolint:gosec // guarded by NonEmptyMultiBytes
		Sigma: new(big.Int).SetBytes(bzs[5]), //nolint:gosec // guarded by NonEmptyMultiBytes
		Z1:    new(big.Int).SetBytes(bzs[6]), //nolint:gosec // guarded by NonEmptyMultiBytes
		Z2:    new(big.Int).SetBytes(bzs[7]), //nolint:gosec // guarded by NonEmptyMultiBytes
		W1:    new(big.Int).SetBytes(bzs[8]), //nolint:gosec // guarded by NonEmptyMultiBytes
		W2:    new(big.Int).SetBytes(bzs[9]), //nolint:gosec // guarded by NonEmptyMultiBytes
		V:     vAbs,
	}, nil
}

func (pf *ProofFac) Verify(Session []byte, ec elliptic.Curve, N0, NCap, s, t *big.Int) bool {
	if pf == nil || !pf.ValidateBasic() || ec == nil || N0 == nil || NCap == nil || s == nil || t == nil {
		return false
	}
	if N0.Sign() != 1 {
		return false
	}
	// [FORK] Reject undersized moduli — FacProof is only sound when N0 is the
	// product of two large primes (>= 2048-bit modulus). Upstream does not check.
	if N0.BitLen() < 2048 {
		return false
	}
	// [FORK] NCap (the Pedersen commitment modulus) must also be sufficiently large.
	// Upstream does not check.
	if NCap.BitLen() < 2048 {
		return false
	}
	// s and t must be distinct units mod NCap in (1, NCap).  With
	// t = 0 a degenerate proof passes, and with a t that has no inverse
	// Exp returns nil for a negative exponent.
	one := big.NewInt(1)
	for _, b := range []*big.Int{s, t} {
		if b.Cmp(one) != 1 || b.Cmp(NCap) != -1 ||
			new(big.Int).GCD(nil, nil, b, NCap).Cmp(one) != 0 {
			return false
		}
	}
	if s.Cmp(t) == 0 {
		return false
	}

	q := ec.Params().N
	q3 := new(big.Int).Mul(q, q)
	q3 = new(big.Int).Mul(q, q3)
	sqrtN0 := new(big.Int).Sqrt(N0)
	q3SqrtN0 := new(big.Int).Mul(q3, sqrtN0)

	// Fig 28. Range Check
	if !common.IsInInterval(pf.Z1, q3SqrtN0) {
		return false
	}

	if !common.IsInInterval(pf.Z2, q3SqrtN0) {
		return false
	}

	// Bound the other exponents before any Exp, because the CPU time
	// of Exp grows with the exponent size.  The bounds follow from the
	// ranges that NewProof samples from, with e < q:
	//   W1, W2 = e*mu + x, e*nu + y      in [0, 2*q^3*NCap)
	//   Sigma                            in [0, q*N0*NCap)
	//   V      = e*(sigma - nu*p) + r    in (-2*q^3*N0*NCap, 2*q^3*N0*NCap)
	q3NCap := new(big.Int).Mul(q3, NCap)
	wMax := new(big.Int).Lsh(q3NCap, 1)
	sigmaMax := new(big.Int).Mul(new(big.Int).Mul(q, N0), NCap)
	vMax := new(big.Int).Lsh(new(big.Int).Mul(q3NCap, N0), 1)
	if !common.IsInInterval(pf.W1, wMax) || !common.IsInInterval(pf.W2, wMax) ||
		!common.IsInInterval(pf.Sigma, sigmaMax) || pf.V.CmpAbs(vMax) >= 0 {
		return false
	}

	var e *big.Int
	{
		eHash := common.SHA512_256i_TAGGED(Session, N0, NCap, s, t, pf.P, pf.Q, pf.A, pf.B, pf.T, pf.Sigma)
		e = common.RejectionSample(q, eHash)
	}

	// Fig 28. Equality Check
	modNCap := common.ModInt(NCap)
	{
		LHS := modNCap.Mul(modNCap.Exp(s, pf.Z1), modNCap.Exp(t, pf.W1))
		RHS := modNCap.Mul(pf.A, modNCap.Exp(pf.P, e))

		if LHS.Cmp(RHS) != 0 {
			return false
		}
	}

	{
		LHS := modNCap.Mul(modNCap.Exp(s, pf.Z2), modNCap.Exp(t, pf.W2))
		RHS := modNCap.Mul(pf.B, modNCap.Exp(pf.Q, e))

		if LHS.Cmp(RHS) != 0 {
			return false
		}
	}

	{
		R := modNCap.Mul(modNCap.Exp(s, N0), modNCap.Exp(t, pf.Sigma))
		// [FORK] V can be negative (v = e*(sigma - nu*p) + r). Upstream silently drops the
		// sign via SetBytes, causing ~50% of honest proofs to fail. We handle negative
		// exponents explicitly: compute t^(-1) mod NCap then raise to |V|. The nil check
		// on tInv prevents a panic if t is not invertible mod NCap.
		var tExpV *big.Int
		if pf.V.Sign() < 0 {
			tInv := modNCap.ModInverse(t)
			if tInv == nil {
				return false // t not invertible mod NCap
			}
			tExpV = modNCap.Exp(tInv, new(big.Int).Abs(pf.V))
		} else {
			tExpV = modNCap.Exp(t, pf.V)
		}
		LHS := modNCap.Mul(modNCap.Exp(pf.Q, pf.Z1), tExpV)
		RHS := modNCap.Mul(pf.T, modNCap.Exp(R, e))

		if LHS.Cmp(RHS) != 0 {
			return false
		}
	}

	return true
}

func (pf *ProofFac) ValidateBasic() bool {
	return pf.P != nil &&
		pf.Q != nil &&
		pf.A != nil &&
		pf.B != nil &&
		pf.T != nil &&
		pf.Sigma != nil &&
		pf.Z1 != nil &&
		pf.Z2 != nil &&
		pf.W1 != nil &&
		pf.W2 != nil &&
		pf.V != nil
}

func (pf *ProofFac) Bytes() [ProofFacBytesParts][]byte {
	// [FORK] V can be negative (v = e*(sigma - nu*p) + r). Use sign-magnitude
	// encoding: prefix 0x00 for non-negative, 0x01 for negative.
	// Upstream uses big.Int.Bytes() which discards the sign, corrupting negative values.
	vBytes := pf.V.Bytes()
	if pf.V.Sign() < 0 {
		vBytes = append([]byte{0x01}, vBytes...)
	} else {
		vBytes = append([]byte{0x00}, vBytes...)
	}
	return [...][]byte{
		pf.P.Bytes(),
		pf.Q.Bytes(),
		pf.A.Bytes(),
		pf.B.Bytes(),
		pf.T.Bytes(),
		pf.Sigma.Bytes(),
		pf.Z1.Bytes(),
		pf.Z2.Bytes(),
		pf.W1.Bytes(),
		pf.W2.Bytes(),
		vBytes,
	}
}
