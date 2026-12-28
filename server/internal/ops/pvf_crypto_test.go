package ops

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/chacha20"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/auth"
)

func newCrypto(t *testing.T, m *PVFManager, data string) *PVFCrypto {
	t.Helper()
	cipher, err := auth.NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewPVFCrypto(m.store, cipher, data, m)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.Join(strings.Fields(s), ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testKey(nonce []byte) *PVFKey {
	k := &PVFKey{}
	for i := range k.Key {
		k.Key[i] = byte(i)
	}
	copy(k.Nonce[:], nonce)
	return k
}

func TestChaCha20Vectors(t *testing.T) {
	var block [64]byte
	testKey(unhex(t, "000000090000004a00000000")).block(1, &block)
	if want := unhex(t, `10 f1 e7 e4 d1 3b 59 15 50 0f dd 1f a3 20 71 c4 c7 d1 f4 c7 33 c0 68 03 04 22 aa 9a c3 d4 6c 4e
		d2 82 64 46 07 9f aa 09 14 c2 d7 05 d9 8b 02 a2 b5 12 9c d1 de 16 4e b9 cb d0 83 e8 a2 50 3c 4e`); !bytes.Equal(block[:], want) {
		t.Fatalf("block:\n got %x\nwant %x", block, want)
	}

	k := testKey(unhex(t, "000000000000004a00000000"))
	plain := "Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it."
	want := unhex(t, `6e 2e 35 9a 25 68 f9 80 41 ba 07 28 dd 0d 69 81 e9 7e 7a ec 1d 43 60 c2 0a 27 af cc fd 9f ae 0b
		f9 1b 65 c5 52 47 33 ab 8f 59 3d ab cd 62 b3 57 16 39 d6 24 e6 51 52 ab 8f 53 0c 35 9f 08 61 d8
		07 ca 0d bf 50 0d 6a 61 56 a3 8e 08 8a 22 b6 5e 52 bc 51 4d 16 cc f8 06 81 8c e9 1a b7 79 37 36
		5a f9 0b bf 74 a3 5b e6 b4 0b 8e ed f2 78 5e 42 87 4d`)
	buf := []byte(plain)
	k.XORAt(buf, 64)
	if !bytes.Equal(buf, want) {
		t.Fatalf("ciphertext:\n got %x\nwant %x", buf, want)
	}
	k.XORAt(buf, 64)
	if string(buf) != plain {
		t.Fatalf("decrypted %q", buf)
	}
}

func TestXORAtRandomAccess(t *testing.T) {
	k := testKey([]byte("0123456789ab"))
	plain := make([]byte, 5000)
	for i := range plain {
		plain[i] = byte(i * 7)
	}
	ref, err := chacha20.NewUnauthenticatedCipher(k.Key[:], k.Nonce[:])
	if err != nil {
		t.Fatal(err)
	}
	want := make([]byte, len(plain))
	ref.XORKeyStream(want, plain)

	rng := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		got := bytes.Clone(plain)
		for pos := 0; pos < len(got); {
			n := min(1+rng.IntN(200), len(got)-pos)
			k.XORAt(got[pos:pos+n], uint64(pos))
			pos += n
		}
		if !bytes.Equal(got, want) {
			t.Fatal("a split pass differs")
		}
	}

	const far = uint64(5)<<30 + 3
	got := make([]byte, 10)
	k.XORAt(got, far)
	ref, _ = chacha20.NewUnauthenticatedCipher(k.Key[:], k.Nonce[:])
	ref.SetCounter(uint32(far / 64))
	pad := make([]byte, 13)
	ref.XORKeyStream(pad, pad)
	if !bytes.Equal(got, pad[3:]) {
		t.Fatal("wrong keystream at 5 GiB")
	}
}

func BenchmarkXORAt(b *testing.B) {
	k, buf := testKey(nil), make([]byte, 1<<20)
	b.SetBytes(1 << 20)
	for b.Loop() {
		k.XORAt(buf, 0)
	}
}

func readContent(t *testing.T, f *UpdateContent, err error) []byte {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if f.SHA256 != shaOf(b) || f.Size != int64(len(b)) {
		t.Fatalf("announced %s (%d bytes), got %s (%d bytes)", f.SHA256, f.Size, shaOf(b), len(b))
	}
	return b
}

func TestEncryptedCopies(t *testing.T) {
	m, data, live := newManager(t, 1<<22)
	c := newCrypto(t, m, data)
	ctx := context.Background()
	if k, err := c.Key(ctx); k != nil || err != nil {
		t.Fatalf("%v %v", k, err)
	}
	if _, err := c.OpenEncrypted(ctx); apperr.Code(err) != "PVF_KEY_MISSING" {
		t.Fatal(err)
	}
	key, created, err := c.EnsureKey(ctx)
	if err != nil || !created {
		t.Fatal(created, err)
	}
	if again, created, err := c.EnsureKey(ctx); err != nil || created || *again != *key {
		t.Fatal("the key is not stable")
	}
	var stored string
	if err := m.db.QueryRow("SELECT value FROM settings WHERE key = ?", pvfKeySetting).Scan(&stored); err != nil ||
		strings.Contains(stored, hex.EncodeToString(key.Key[:])) || len(stored) < 60 {
		t.Fatalf("stored key %q %v", stored, err)
	}
	if _, err := c.OpenEncrypted(ctx); err != ErrNoPVF {
		t.Fatal(err)
	}

	plain := bytes.Repeat([]byte("live script "), 1<<17)
	if err := os.WriteFile(live, plain, 0o644); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			if f, err := c.OpenEncrypted(cancelled); err != nil {
				t.Error(err)
			} else {
				_ = f.Close()
			}
		}()
	}
	wg.Wait()
	f, err := c.OpenEncrypted(ctx)
	enc := readContent(t, f, err)
	if len(enc) != len(plain) || bytes.Equal(enc, plain) {
		t.Fatal("not encrypted in place")
	}
	key.XORAt(enc, 0)
	if !bytes.Equal(enc, plain) {
		t.Fatal("decryption failed")
	}
	if now, _ := os.ReadFile(live); !bytes.Equal(now, plain) {
		t.Fatal("the live PVF was modified")
	}
	cached := func() []string {
		files, _ := filepath.Glob(filepath.Join(data, "pvf", "encrypted", "*"))
		for i := range files {
			files[i] = filepath.Base(files[i])
		}
		return files
	}
	if got := cached(); len(got) != 1 || got[0] != shaOf(plain)+"_"+key.Fingerprint()[:16]+".pvf" {
		t.Fatalf("cache: %q", got)
	}

	v := upload(t, m, "deployed script", "")
	if _, err := m.Deploy(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	st, err := c.Status(ctx, "encrypt", true)
	if err != nil || !st.HasKey || st.KeyFingerprint != key.Fingerprint() || st.PlainSHA256 != v.SHA256 || st.SizeBytes != v.SizeBytes || len(cached()) != 1 {
		t.Fatalf("%+v %v %q", st, err, cached())
	}

	next, err := c.RotateKey(ctx)
	if err != nil || *next == *key || len(cached()) != 0 {
		t.Fatalf("%v %q", err, cached())
	}
	f, err = c.OpenEncrypted(ctx)
	enc = readContent(t, f, err)
	if f.SHA256 == st.EncryptedSHA256 {
		t.Fatal("the old key is still used")
	}
	next.XORAt(enc, 0)
	if string(enc) != "deployed script" {
		t.Fatalf("%q", enc)
	}

	restarted := newCrypto(t, m, data)
	g, err := restarted.OpenEncrypted(ctx)
	if readContent(t, g, err); g.SHA256 != f.SHA256 || !g.ModTime.Equal(f.ModTime) {
		t.Fatal("encrypted again after a restart")
	}
	other, _ := auth.NewCipher(bytes.Repeat([]byte{8}, 32))
	restarted.cipher = other
	if _, err := restarted.Key(ctx); err == nil {
		t.Fatal("key opened with another master key")
	}
}

func TestManifestOffersEncryptedPVF(t *testing.T) {
	u, m, _ := newUpdates(t)
	ctx := context.Background()
	if _, _, err := u.crypto.EnsureKey(ctx); err != nil {
		t.Fatal(err)
	}
	if man, err := u.Manifest(ctx, PVFEncrypted); err != nil || len(man.Files) != 0 {
		t.Fatalf("%+v %v", man, err)
	}
	v := upload(t, m, "script", "")
	if _, err := m.Deploy(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	plain, err := u.Manifest(ctx, PVFPlain)
	if err != nil || plain.Files[0].SHA256 != v.SHA256 {
		t.Fatalf("%+v %v", plain, err)
	}
	enc, err := u.Manifest(ctx, PVFEncrypted)
	if err != nil {
		t.Fatal(err)
	}
	f, err := u.Open(ctx, "script.PVF", PVFEncrypted)
	readContent(t, f, err)
	if enc.Files[0].SHA256 != f.SHA256 || enc.Files[0].Size != 6 || enc.Files[0].SHA256 == v.SHA256 || enc.Version == plain.Version {
		t.Fatalf("%+v", enc)
	}
	if man, err := u.Manifest(ctx, PVFOmitted); err != nil || len(man.Files) != 0 {
		t.Fatalf("%+v %v", man, err)
	}
	if err := os.Remove(m.file(v)); err != nil {
		t.Fatal(err)
	}
	if man, err := u.Manifest(ctx, PVFPlain); err != nil || len(man.Files) != 0 {
		t.Fatalf("%+v %v", man, err)
	}
}
