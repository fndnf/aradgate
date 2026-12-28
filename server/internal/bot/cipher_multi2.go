package bot

import (
	"crypto/cipher"
	"encoding/binary"
	"math/bits"
)

const multi2Rounds = 128

type multi2 [8]uint32

func newMulti2(key []byte) (cipher.Block, error) {
	if len(key) != 40 {
		return nil, errKeySize
	}
	k := words(binary.BigEndian, key, 10)
	l, r := k[8], k[9]
	uk := &multi2{}
	for half := 0; half < 8; half += 4 {
		sk := k[half : half+4]
		if half == 0 {
			r ^= l
		}
		l ^= multi2Pi2(r, sk)
		uk[half] = l
		r ^= multi2Pi3(l, sk)
		uk[half+1] = r
		l ^= multi2Pi4(r, sk)
		uk[half+2] = l
		r ^= l
		uk[half+3] = r
	}
	return uk, nil
}

func (*multi2) BlockSize() int { return 8 }

func multi2Pi2(r uint32, k []uint32) uint32 {
	t := r + k[0]
	t += bits.RotateLeft32(t, 1) - 1
	return t ^ bits.RotateLeft32(t, 4)
}

func multi2Pi3(l uint32, k []uint32) uint32 {
	t := l + k[1]
	t += bits.RotateLeft32(t, 2) + 1
	t ^= bits.RotateLeft32(t, 8)
	t += k[2]
	t = bits.RotateLeft32(t, 1) - t
	return bits.RotateLeft32(t, 16) ^ (l | t)
}

func multi2Pi4(r uint32, k []uint32) uint32 {
	t := r + k[3]
	return t + bits.RotateLeft32(t, 2) + 1
}

func (uk *multi2) round(n int, l, r uint32) (uint32, uint32) {
	k := uk[n%8/4*4:][:4]
	switch n % 4 {
	case 0:
		r ^= l
	case 1:
		l ^= multi2Pi2(r, k)
	case 2:
		r ^= multi2Pi3(l, k)
	case 3:
		l ^= multi2Pi4(r, k)
	}
	return l, r
}

func (uk *multi2) Encrypt(dst, src []byte) {
	l, r := binary.BigEndian.Uint32(src), binary.BigEndian.Uint32(src[4:])
	for n := range multi2Rounds {
		l, r = uk.round(n, l, r)
	}
	putWords(binary.BigEndian, dst, l, r)
}

func (uk *multi2) Decrypt(dst, src []byte) {
	l, r := binary.BigEndian.Uint32(src), binary.BigEndian.Uint32(src[4:])
	for n := multi2Rounds - 1; n >= 0; n-- {
		l, r = uk.round(n, l, r)
	}
	putWords(binary.BigEndian, dst, l, r)
}
