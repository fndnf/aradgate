package bot

import (
	"crypto/cipher"
	"encoding/binary"
)

type skipjack [10]byte

var skipjackF = sbox("" +
	"a3d70983f848f6f4b321157899b1aff9e72d4d8ace4cca2e5295d91e4e3844280adf02a017f1606812b77ac3e9fa3d53" +
	"96846bbaf2639a197caee5f5f7166aa239b67b0fc193811beeb41aead0912fb855b9da853f41bfe05a58805f660bd890" +
	"35d5c0a733066569450094566d989b7697fcb2c2b0fedb20e1ebd6e4dd474a1d42ed9e6e493ccd4327d207d4dec76718" +
	"89cb301f8dc68faac874dcc95d5c31a47088612c9f0d2b8750825464267d0340344b1c73d1c4fd3bccfb7fabe63e5ba5" +
	"ad04239c145122f02979717eff8c0ee20cefbc72756f37a1ecd38e628b8610e8087711be924f24c532369dcff3a6bbac" +
	"5e6ca9135725b5e3bda83a0105592a46")

func newSkipjack(key []byte) (cipher.Block, error) {
	if len(key) != 10 {
		return nil, errKeySize
	}
	return (*skipjack)(key[:10:10]), nil
}

func (*skipjack) BlockSize() int { return 8 }

func usesRuleA(round int) bool { return round/8%2 == 0 }

func (k *skipjack) g(n int, w uint16) uint16 {
	hi, lo := byte(w>>8), byte(w)
	hi ^= skipjackF[lo^k[4*n%10]]
	lo ^= skipjackF[hi^k[(4*n+1)%10]]
	hi ^= skipjackF[lo^k[(4*n+2)%10]]
	lo ^= skipjackF[hi^k[(4*n+3)%10]]
	return uint16(hi)<<8 | uint16(lo)
}

func (k *skipjack) invG(n int, w uint16) uint16 {
	hi, lo := byte(w>>8), byte(w)
	lo ^= skipjackF[hi^k[(4*n+3)%10]]
	hi ^= skipjackF[lo^k[(4*n+2)%10]]
	lo ^= skipjackF[hi^k[(4*n+1)%10]]
	hi ^= skipjackF[lo^k[4*n%10]]
	return uint16(hi)<<8 | uint16(lo)
}

func (k *skipjack) Encrypt(dst, src []byte) {
	w1, w2, w3, w4 := loadBlock16(src)
	for n := range 32 {
		counter, t := uint16(n+1), k.g(n, w1)
		if usesRuleA(n) {
			w1, w2, w3, w4 = t^w4^counter, t, w2, w3
		} else {
			w1, w2, w3, w4 = w4, t, w1^w2^counter, w3
		}
	}
	storeBlock16(dst, w1, w2, w3, w4)
}

func (k *skipjack) Decrypt(dst, src []byte) {
	w1, w2, w3, w4 := loadBlock16(src)
	for n := 31; n >= 0; n-- {
		counter, t := uint16(n+1), k.invG(n, w2)
		if usesRuleA(n) {
			w1, w2, w3, w4 = t, w3, w4, w1^w2^counter
		} else {
			w1, w2, w3, w4 = t, t^w3^counter, w4, w1
		}
	}
	storeBlock16(dst, w1, w2, w3, w4)
}

func loadBlock16(b []byte) (w1, w2, w3, w4 uint16) {
	e := binary.BigEndian
	return e.Uint16(b), e.Uint16(b[2:]), e.Uint16(b[4:]), e.Uint16(b[6:])
}

func storeBlock16(b []byte, w ...uint16) {
	for i, v := range w {
		binary.BigEndian.PutUint16(b[2*i:], v)
	}
}
