package bot

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"hash"
	"hash/fnv"
	"testing"
)

func testKey() []byte {
	key := make([]byte, KeySize)
	for i := range key {
		key[i] = byte(i*7 + 13)
	}
	return key
}

func testPlaintext() []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i*29 + 5)
	}
	return b
}

var independentCipherVectors = [cipherCount]string{
	"d0d11d2eb5b5f98d11115d69f2f43acd56509ea832347a0c9797dfeb7373bb4f",
	"03582e0afec14480bfd8a9df40c4e71d1f2a37053abbdc2fbc645e48c0700900",
	"ce1cc258b9e00c1e6e9b09ab318c4296edbe79a5d6010deed5af4be848caabd7",
	"b872cc6f64e752087ab26080a5099c6029fabef79c56cb82c34c161e9208e617",
	"134a324672d524231036405082afeeabba7284d2782a0ed9343185b1f41f53f8",
	"295dd9a6fdc03f54e6c4396e81601a5e46d848f20b9acf2533eee4da7ac80870",
	"2e6b6a4607cc84f0daab45995cd6049cc741e1b76bf0e0a0f440908fe4e38b0d",
	"cbbc18f4325b0f60320739ca13f25618b645c7dfc49ae39fcee5d1d81c270198",
	"c4cde0f7c703ea544e6c8aebb49d04f7f522d2e15c5b34b5e9617a8f677889b6",
	"cb9f96eae0ce58e3f660924323c3033cebfd386e4f02fd6525bcc9ce9a9b3578",
	"6357ce4dc5cfa8d7525a8f009bea066f7c826929f493c1dab34a942eae90474e",
	"6fcfd3d7c513533c11a6d9e2e7b8545361e6306590c47e98807978b0fd7a6aa3",
	"ee4020ab3607b3723a7b8c62915adb7b0aa7395131673f91b1f4ed1e8d52a43b",
	"3e09cf4655b347fc0dfc7819cb32ff9a05553bf128f7ef2a39b8637bdb2fd904",
}

var blockSizes = [cipherCount]int{4, 16, 8, 16, 16, 16, 8, 8, 16, 8, 8, 8, 8, 16}

func TestCipherVectorsAndRoundtrip(t *testing.T) {
	total := 0
	for _, s := range cipherSpecs {
		total += s.keySize
	}
	if total != KeySize {
		t.Fatalf("the keys add up to %d bytes", total)
	}
	c, err := NewCipher(testKey())
	if err != nil {
		t.Fatal(err)
	}
	for i, spec := range cipherSpecs {
		t.Run(fmt.Sprintf("%02d_%s", i, spec.name), func(t *testing.T) {
			if c.BlockSize(uint16(i)) != blockSizes[i] {
				t.Fatalf("block size %d", c.BlockSize(uint16(i)))
			}
			for _, typ := range []uint16{uint16(i), uint16(i + 14*3)} {
				ct, err := c.Encrypt(typ, testPlaintext())
				if err != nil || hex.EncodeToString(ct) != independentCipherVectors[i] {
					t.Fatalf("type %d: got %x (%v), want %s", typ, ct, err, independentCipherVectors[i])
				}
				pt, err := c.Decrypt(typ, ct)
				if err != nil || !bytes.Equal(pt, testPlaintext()) {
					t.Fatalf("type %d decrypts to %x (%v)", typ, pt, err)
				}
			}
			if _, err := c.Encrypt(uint16(i), make([]byte, blockSizes[i]+1)); err == nil {
				t.Fatal("an unaligned payload was accepted")
			}
		})
	}
	digests := [cipherCount]hash.Hash64{}
	for i := range digests {
		digests[i] = fnv.New64a()
	}
	for seed := range 50 {
		key := make([]byte, KeySize+2)
		msg := make([]byte, 400)
		for i := range key {
			key[i] = byte(i*(2*seed+1) + seed*seed)
		}
		for i := range msg {
			msg[i] = byte(i*i + seed)
		}
		c, err := NewCipher(key)
		if err != nil {
			t.Fatal(err)
		}
		for typ := range uint16(cipherCount) {
			ct, err := c.Encrypt(typ, msg)
			if err != nil || bytes.Equal(ct, msg) {
				t.Fatalf("type %d: %v", typ, err)
			}
			_, _ = digests[typ].Write(ct)
			if pt, err := c.Decrypt(typ, ct); err != nil || !bytes.Equal(pt, msg) {
				t.Fatalf("seed %d type %d does not round-trip: %v", seed, typ, err)
			}
		}
	}
	for i, want := range [cipherCount]uint64{
		0xe401b01c44c5372d, 0x3bb716ea532aacc8, 0xb05a9da2198f6381, 0x9601ca843525e583, 0x31f3a54bf37c22a3,
		0xb85fb38eb976cea4, 0xdd4e0b26112acadb, 0xc462b9896abbef84, 0x81f6049d8ee96c0d, 0xf03c3493a0508601,
		0x3a559762f531c572, 0x274e5d21536b4ca8, 0xf4b79f1dbe43f606, 0xde91ae8b24cda3dc,
	} {
		if got := digests[i].Sum64(); got != want {
			t.Errorf("type %d: digest %#x, want %#x", i, got, want)
		}
	}
	if _, err := NewCipher(testKey()[:KeySize-1]); err == nil {
		t.Fatal("a short key was accepted")
	}
}
