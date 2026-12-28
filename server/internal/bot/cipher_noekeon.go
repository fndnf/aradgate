package bot

import (
	"crypto/cipher"
	"encoding/binary"
	"math/bits"
)

type noekeon struct{ enc, dec [4]uint32 }

var noekeonRC = [17]uint32{0x80, 0x1b, 0x36, 0x6c, 0xd8, 0xab, 0x4d, 0x9a, 0x2f, 0x5e, 0xbc, 0x63, 0xc6, 0x97, 0x35, 0x6a, 0xd4}

func newNoekeon(key []byte) (cipher.Block, error) {
	if len(key) != 16 {
		return nil, errKeySize
	}
	n := &noekeon{enc: [4]uint32(words(binary.BigEndian, key, 4))}
	n.dec = n.enc
	noekeonTheta(&n.dec, &[4]uint32{})
	return n, nil
}

func (*noekeon) BlockSize() int { return 16 }

func noekeonTheta(s, k *[4]uint32) {
	mix := func(x uint32) uint32 { return x ^ bits.RotateLeft32(x, 8) ^ bits.RotateLeft32(x, -8) }
	t := mix(s[0] ^ s[2])
	s[1] ^= t ^ k[1]
	s[3] ^= t ^ k[3]
	t = mix(s[1] ^ s[3])
	s[0] ^= t ^ k[0]
	s[2] ^= t ^ k[2]
}

func noekeonPiGamma(s *[4]uint32) {
	a, b, c, d := bits.RotateLeft32(s[0], 1), s[1], bits.RotateLeft32(s[2], 5), bits.RotateLeft32(s[3], 2)
	b ^= ^(d | c)
	a ^= c & b
	a, d = d, a
	c ^= a ^ b ^ d
	b ^= ^(d | c)
	a ^= c & b
	s[0], s[1], s[2], s[3] = bits.RotateLeft32(a, -1), b, bits.RotateLeft32(c, -5), bits.RotateLeft32(d, -2)
}

func (n *noekeon) Encrypt(dst, src []byte) {
	s := [4]uint32(words(binary.BigEndian, src, 4))
	for r := range 16 {
		s[0] ^= noekeonRC[r]
		noekeonTheta(&s, &n.enc)
		noekeonPiGamma(&s)
	}
	s[0] ^= noekeonRC[16]
	noekeonTheta(&s, &n.enc)
	putWords(binary.BigEndian, dst, s[:]...)
}

func (n *noekeon) Decrypt(dst, src []byte) {
	s := [4]uint32(words(binary.BigEndian, src, 4))
	for r := 16; r > 0; r-- {
		noekeonTheta(&s, &n.dec)
		s[0] ^= noekeonRC[r]
		noekeonPiGamma(&s)
	}
	noekeonTheta(&s, &n.dec)
	s[0] ^= noekeonRC[0]
	putWords(binary.BigEndian, dst, s[:]...)
}
