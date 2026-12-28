package bot

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"

	"golang.org/x/crypto/blowfish" //nolint:staticcheck // dictated by the game protocol
	"golang.org/x/crypto/cast5"    //nolint:staticcheck // dictated by the game protocol
	"golang.org/x/crypto/twofish"  //nolint:staticcheck // dictated by the game protocol
	"golang.org/x/crypto/xtea"     //nolint:staticcheck // dictated by the game protocol
)

const KeySize = 334

const cipherCount = 14

// The DNF protocol selects a cipher by packet type % 14, so the order is fixed.
var cipherSpecs = [cipherCount]struct {
	name    string
	keySize int
	open    func(key []byte) (cipher.Block, error)
}{
	{"Shift", 8, newShift},
	{"Rijndael", 16, aes.NewCipher},
	{"BlowFish", 56, func(k []byte) (cipher.Block, error) { return blowfish.NewCipher(k) }},
	{"RC6", 60, newRC6},
	{"TwoFish", 32, func(k []byte) (cipher.Block, error) { return twofish.NewCipher(k) }},
	{"TEA", 16, newTEA},
	{"Kasumi", 16, newKasumi},
	{"XTEA", 16, newXTEA},
	{"Noekeon", 16, newNoekeon},
	{"Khazad", 16, newKhazad},
	{"Cast5", 16, func(k []byte) (cipher.Block, error) { return cast5.NewCipher(k) }},
	{"Skipjack", 10, newSkipjack},
	{"Multi2", 40, newMulti2},
	{"Anubis", 16, newAnubis},
}

type Cipher struct {
	blocks [cipherCount]cipher.Block
}

func NewCipher(key []byte) (*Cipher, error) {
	if len(key) < KeySize {
		return nil, fmt.Errorf("the cipher key has %d bytes, want %d", len(key), KeySize)
	}
	c := &Cipher{}
	for i, spec := range cipherSpecs {
		b, err := spec.open(key[:spec.keySize:spec.keySize])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", spec.name, err)
		}
		c.blocks[i], key = b, key[spec.keySize:]
	}
	return c, nil
}

func (c *Cipher) BlockSize(typ uint16) int { return c.blocks[typ%cipherCount].BlockSize() }

func (c *Cipher) Encrypt(typ uint16, src []byte) ([]byte, error) {
	b := c.blocks[typ%cipherCount]
	return ecb(b.BlockSize(), b.Encrypt, src)
}

func (c *Cipher) Decrypt(typ uint16, src []byte) ([]byte, error) {
	b := c.blocks[typ%cipherCount]
	return ecb(b.BlockSize(), b.Decrypt, src)
}

func ecb(size int, crypt func(dst, src []byte), src []byte) ([]byte, error) {
	if len(src)%size != 0 {
		return nil, fmt.Errorf("the payload has %d bytes, which is not a multiple of the block size %d", len(src), size)
	}
	dst := make([]byte, len(src))
	for i := 0; i < len(src); i += size {
		crypt(dst[i:i+size], src[i:i+size])
	}
	return dst, nil
}

var errKeySize = errors.New("invalid key size")

func words(order binary.ByteOrder, b []byte, n int) []uint32 {
	w := make([]uint32, n)
	for i := range w {
		w[i] = order.Uint32(b[4*i:])
	}
	return w
}

type shift struct {
	rot int
	xor uint32
}

func newShift(key []byte) (cipher.Block, error) {
	if len(key) != 8 {
		return nil, errKeySize
	}
	return shift{int(binary.LittleEndian.Uint32(key) & 0x1f), binary.LittleEndian.Uint32(key[4:])}, nil
}

func (shift) BlockSize() int { return 4 }

func (s shift) Encrypt(dst, src []byte) {
	binary.LittleEndian.PutUint32(dst, bits.RotateLeft32(binary.LittleEndian.Uint32(src), -s.rot)^s.xor)
}

func (s shift) Decrypt(dst, src []byte) {
	binary.LittleEndian.PutUint32(dst, bits.RotateLeft32(binary.LittleEndian.Uint32(src)^s.xor, s.rot))
}

// DNF's RC6-32/20 variant: round keys keep only their low byte, and only 32 of the
// 60 key bytes are used.
type rc6 [44]uint8

func newRC6(key []byte) (cipher.Block, error) {
	if len(key) != 60 {
		return nil, errKeySize
	}
	l := words(binary.LittleEndian, key, 8)
	s := &rc6{0: 0x63}
	for i := 1; i < len(s); i++ {
		s[i] = s[i-1] + 0xb9
	}
	var a, b uint32
	for n := range 3 * len(s) {
		i, j := n%len(s), n%len(l)
		s[i] = uint8(bits.RotateLeft32(uint32(s[i])+a+b, 3))
		a = uint32(s[i])
		l[j] = bits.RotateLeft32(l[j]+a+b, int((a+b)&31))
		b = l[j]
	}
	return s, nil
}

func (*rc6) BlockSize() int { return 16 }

func (s *rc6) Encrypt(dst, src []byte) {
	w := words(binary.LittleEndian, src, 4)
	a, b, c, d := w[0], w[1]+uint32(s[0]), w[2], w[3]+uint32(s[1])
	for i := 2; i <= 40; i += 2 {
		t, u := bits.RotateLeft32(b*(2*b+1), 5), bits.RotateLeft32(d*(2*d+1), 5)
		a = bits.RotateLeft32(a^t, int(u&31)) + uint32(s[i])
		c = bits.RotateLeft32(c^u, int(t&31)) + uint32(s[i+1])
		a, b, c, d = b, c, d, a
	}
	putWords(binary.LittleEndian, dst, a+uint32(s[42]), b, c+uint32(s[43]), d)
}

func (s *rc6) Decrypt(dst, src []byte) {
	w := words(binary.LittleEndian, src, 4)
	a, b, c, d := w[0]-uint32(s[42]), w[1], w[2]-uint32(s[43]), w[3]
	for i := 40; i >= 2; i -= 2 {
		a, b, c, d = d, a, b, c
		t, u := bits.RotateLeft32(b*(2*b+1), 5), bits.RotateLeft32(d*(2*d+1), 5)
		c = bits.RotateLeft32(c-uint32(s[i+1]), -int(t&31)) ^ u
		a = bits.RotateLeft32(a-uint32(s[i]), -int(u&31)) ^ t
	}
	putWords(binary.LittleEndian, dst, a, b-uint32(s[0]), c, d-uint32(s[1]))
}

func putWords(order binary.ByteOrder, dst []byte, w ...uint32) {
	for i, v := range w {
		order.PutUint32(dst[4*i:], v)
	}
}

// What DNF calls TEA is big-endian XTEA over both halves of a 16-byte block.
type tea struct{ c *xtea.Cipher }

func newTEA(key []byte) (cipher.Block, error) {
	c, err := xtea.NewCipher(key)
	return tea{c}, err
}

func (tea) BlockSize() int { return 16 }

func (t tea) Encrypt(dst, src []byte) {
	t.c.Encrypt(dst[:8], src[:8])
	t.c.Encrypt(dst[8:], src[8:])
}

func (t tea) Decrypt(dst, src []byte) {
	t.c.Decrypt(dst[:8], src[:8])
	t.c.Decrypt(dst[8:], src[8:])
}

type xteaLE struct{ c *xtea.Cipher }

func newXTEA(key []byte) (cipher.Block, error) {
	if len(key) != 16 {
		return nil, errKeySize
	}
	c, err := xtea.NewCipher(swapWords(key))
	return xteaLE{c}, err
}

func swapWords(b []byte) []byte {
	out := make([]byte, len(b))
	putWords(binary.BigEndian, out, words(binary.LittleEndian, b, len(b)/4)...)
	return out
}

func (xteaLE) BlockSize() int { return 8 }

func (x xteaLE) Encrypt(dst, src []byte) {
	b := swapWords(src)
	x.c.Encrypt(b, b)
	copy(dst, swapWords(b))
}

func (x xteaLE) Decrypt(dst, src []byte) {
	b := swapWords(src)
	x.c.Decrypt(b, b)
	copy(dst, swapWords(b))
}
