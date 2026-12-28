package bot

import (
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
)

func sbox(s string) *[256]byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return (*[256]byte)(b)
}

func gfMul(a, b byte) (p byte) {
	for ; b != 0; b >>= 1 {
		if b&1 != 0 {
			p ^= a
		}
		carry := a & 0x80
		a <<= 1
		if carry != 0 {
			a ^= 0x1d
		}
	}
	return p
}

const khazadRounds = 8

func khazadDiffusion(x uint64) uint64 { return khazadRound(khazadSub(x)) }

type khazad struct{ enc, dec [khazadRounds + 1]uint64 }

var (
	khazadS = sbox("" +
		"ba542f7453d3d24d50ac8dbf70529a4cead597d133515ba6de48a899db32b7fce39e919be2bb416ea5cb6b95a1f3b102" +
		"ccc41d14c363da5d5fdc7dcd7f5a6c5cf726ffede89d6f8e19a0f0890f07affb08150d040164df7679dd3d163f376d38" +
		"b973e93555717b8c7288f62a3e5e27460c65686103c157d6d958d866d73ac83cfa96a798ecb8c7ae694baba9670a47f2" +
		"b522e5eebe2b8112831b0e23f54521ce492cf9e6b62817821a8bfe8a09c9874ee12ee4e0eb90a41e85600025f4f1940b" +
		"e775ef3431d4d0867eadfd29303b9ff8c6130605c511777c7a78361c39591856b3b02420b292a3c0446210b4844393c2" +
		"4abd8f2dbc9c6a40cfa2804f1fcaaa42")
	khazadT = func() (t [8][256]uint64) {
		matrix := [8]byte{1, 3, 4, 5, 6, 8, 11, 7}
		for i := range t {
			for x, s := range khazadS {
				for j := range 8 {
					t[i][x] = t[i][x]<<8 | uint64(gfMul(s, matrix[i^j]))
				}
			}
		}
		return t
	}()
)

func khazadRound(x uint64) (out uint64) {
	for i := range 8 {
		out ^= khazadT[i][byte(x>>(56-8*i))]
	}
	return out
}

func khazadSub(x uint64) (out uint64) {
	for i := range 8 {
		out = out<<8 | uint64(khazadS[byte(x>>(56-8*i))])
	}
	return out
}

func newKhazad(key []byte) (cipher.Block, error) {
	if len(key) != 16 {
		return nil, errKeySize
	}
	k := &khazad{}
	k2, k1 := binary.BigEndian.Uint64(key), binary.BigEndian.Uint64(key[8:])
	for r := range k.enc {
		k.enc[r] = khazadRound(k1) ^ binary.BigEndian.Uint64(khazadS[8*r:]) ^ k2
		k2, k1 = k1, k.enc[r]
	}
	for r := range k.dec {
		k.dec[r] = k.enc[khazadRounds-r]
		if r > 0 && r < khazadRounds {
			k.dec[r] = khazadDiffusion(k.dec[r])
		}
	}
	return k, nil
}

func (*khazad) BlockSize() int { return 8 }

func khazadCrypt(dst, src []byte, key *[khazadRounds + 1]uint64) {
	x := binary.BigEndian.Uint64(src) ^ key[0]
	for r := 1; r < khazadRounds; r++ {
		x = khazadRound(x) ^ key[r]
	}
	binary.BigEndian.PutUint64(dst, khazadSub(x)^key[khazadRounds])
}

func (k *khazad) Encrypt(dst, src []byte) { khazadCrypt(dst, src, &k.enc) }
func (k *khazad) Decrypt(dst, src []byte) { khazadCrypt(dst, src, &k.dec) }

const anubisRounds = 12

type anubis struct{ enc, dec [anubisRounds + 1][4]uint32 }

var (
	anubisS = sbox("" +
		"a7d3e671d0ac4d793ac991fc1e4754bd8ca57afb63b8ddd4e5b3c5bea9880ca239df29da2ba8cb4c4b22aa244170a6f9" +
		"5ae2b0367de433ff6020088b5eab7f787c2c57d2dc6d7e0d5394c32827065fad675c55480e52ea425b5d305851593c4e" +
		"388a7214e7c6de508e92d17793459ace2d0362b6b9bf966b3f0712ae4034463edbcfecccc1a1c0d61df4613b10d868a0" +
		"b10a696c49fa76c49e9b6e99c2b798bc8f851fb4f8112e00251c2a3d054f7bb23290af19a3f7739d1574eeca9f0f1b75" +
		"86849c4a971a65f6ed09bb2683eb6f81046a430117e187f58de3238044166621fed531d935180264f2f156cd82c8baf0" +
		"efe9e8fd89d7c7b5a42f95130bf3e037")
	anubisT = func() (t [4][256]uint32) {
		matrix := [4]byte{1, 2, 4, 6}
		for i := range t {
			for x, s := range anubisS {
				for j := range 4 {
					t[i][x] = t[i][x]<<8 | uint32(gfMul(s, matrix[i^j]))
				}
			}
		}
		return t
	}()
)

func column(w uint32, i int) byte { return byte(w >> (24 - 8*i)) }

func newAnubis(key []byte) (cipher.Block, error) {
	if len(key) != 16 {
		return nil, errKeySize
	}
	a := &anubis{}
	kappa := [4]uint32(words(binary.BigEndian, key, 4))
	for r := range a.enc {
		for col := range 4 {
			var k [4]byte
			for i := 3; i >= 0; i-- {
				for j, m := range [4]byte{1, 2, 6, 8} {
					k[j] = gfMul(k[j], m) ^ anubisS[column(kappa[i], col)]
				}
			}
			a.enc[r][col] = binary.BigEndian.Uint32(k[:])
		}
		var next [4]uint32
		for i := range next {
			for j := range 4 {
				next[i] ^= anubisT[j][column(kappa[(i-j+4)%4], j)]
			}
		}
		if r < anubisRounds {
			next[0] ^= binary.BigEndian.Uint32(anubisS[4*r:])
		}
		kappa = next
	}
	for r := range a.dec {
		a.dec[r] = a.enc[anubisRounds-r]
		if r == 0 || r == anubisRounds {
			continue
		}
		for i, v := range a.dec[r] {
			a.dec[r][i] = 0
			for j := range 4 {
				a.dec[r][i] ^= anubisT[j][anubisS[column(v, j)]]
			}
		}
	}
	return a, nil
}

func (*anubis) BlockSize() int { return 16 }

func anubisCrypt(dst, src []byte, key *[anubisRounds + 1][4]uint32) {
	state := [4]uint32(words(binary.BigEndian, src, 4))
	for i := range state {
		state[i] ^= key[0][i]
	}
	for r := 1; r <= anubisRounds; r++ {
		next := key[r]
		for i := range next {
			for j := range 4 {
				if v := column(state[j], i); r < anubisRounds {
					next[i] ^= anubisT[j][v]
				} else {
					next[i] ^= uint32(anubisS[v]) << (24 - 8*j)
				}
			}
		}
		state = next
	}
	putWords(binary.BigEndian, dst, state[:]...)
}

func (a *anubis) Encrypt(dst, src []byte) { anubisCrypt(dst, src, &a.enc) }
func (a *anubis) Decrypt(dst, src []byte) { anubisCrypt(dst, src, &a.dec) }
