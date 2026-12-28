package ops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"sync"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/fsutil"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

// client/assist decrypts with the same keystream: RFC 8439 ChaCha20 blocks, where file
// offset pos is byte pos%64 of block uint32(pos/64).
const PVFAlgorithm = "chacha20-rfc8439"

const pvfKeySetting = "pvf.crypto_key"

const (
	chachaKeySize   = 32
	chachaNonceSize = 12
	chachaBlockSize = 64
)

type PVFKey struct {
	Key   [chachaKeySize]byte
	Nonce [chachaNonceSize]byte
}

func (k *PVFKey) Fingerprint() string {
	sum := sha256.Sum256(k.bytes())
	return hex.EncodeToString(sum[:])
}

func (k *PVFKey) bytes() []byte { return append(k.Key[:], k.Nonce[:]...) }

func quarterRound(a, b, c, d uint32) (uint32, uint32, uint32, uint32) {
	a += b
	d = bits.RotateLeft32(d^a, 16)
	c += d
	b = bits.RotateLeft32(b^c, 12)
	a += b
	d = bits.RotateLeft32(d^a, 8)
	c += d
	b = bits.RotateLeft32(b^c, 7)
	return a, b, c, d
}

func (k *PVFKey) block(counter uint32, out *[chachaBlockSize]byte) {
	s := [16]uint32{0x61707865, 0x3320646e, 0x79622d32, 0x6b206574}
	for i := range 8 {
		s[4+i] = binary.LittleEndian.Uint32(k.Key[4*i:])
	}
	s[12] = counter
	for i := range 3 {
		s[13+i] = binary.LittleEndian.Uint32(k.Nonce[4*i:])
	}
	x := s
	for range 10 {
		x[0], x[4], x[8], x[12] = quarterRound(x[0], x[4], x[8], x[12])
		x[1], x[5], x[9], x[13] = quarterRound(x[1], x[5], x[9], x[13])
		x[2], x[6], x[10], x[14] = quarterRound(x[2], x[6], x[10], x[14])
		x[3], x[7], x[11], x[15] = quarterRound(x[3], x[7], x[11], x[15])
		x[0], x[5], x[10], x[15] = quarterRound(x[0], x[5], x[10], x[15])
		x[1], x[6], x[11], x[12] = quarterRound(x[1], x[6], x[11], x[12])
		x[2], x[7], x[8], x[13] = quarterRound(x[2], x[7], x[8], x[13])
		x[3], x[4], x[9], x[14] = quarterRound(x[3], x[4], x[9], x[14])
	}
	for i := range x {
		binary.LittleEndian.PutUint32(out[4*i:], x[i]+s[i])
	}
}

func (k *PVFKey) XORAt(buf []byte, pos uint64) {
	var ks [chachaBlockSize]byte
	for len(buf) > 0 {
		k.block(uint32(pos/chachaBlockSize), &ks)
		n := subtle.XORBytes(buf, buf, ks[pos%chachaBlockSize:])
		buf, pos = buf[n:], pos+uint64(n)
	}
}

type xorReader struct {
	r   io.Reader
	key *PVFKey
	pos uint64
}

func (x *xorReader) Read(p []byte) (int, error) {
	n, err := x.r.Read(p)
	x.key.XORAt(p[:n], x.pos)
	x.pos += uint64(n)
	return n, err
}

var ErrNoPVF = apperr.NotFound("there is no Script.pvf yet")

type PVFCrypto struct {
	store  *sqlite.Store
	cipher *auth.Cipher
	pvf    *PVFManager
	dir    string

	mu     sync.Mutex
	hashes hashCache
}

func NewPVFCrypto(store *sqlite.Store, cipher *auth.Cipher, dataDir string, pvf *PVFManager) (*PVFCrypto, error) {
	c := &PVFCrypto{store: store, cipher: cipher, pvf: pvf, dir: filepath.Join(dataDir, "pvf", "encrypted")}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, err
	}
	stale, _ := filepath.Glob(filepath.Join(c.dir, "*.tmp"))
	for _, f := range stale {
		_ = os.Remove(f)
	}
	return c, nil
}

func (c *PVFCrypto) Key(ctx context.Context) (*PVFKey, error) {
	var sealed []byte
	if ok, err := c.store.GetSetting(ctx, pvfKeySetting, &sealed); err != nil || !ok {
		return nil, err
	}
	raw, err := c.cipher.Open(sealed, pvfKeySetting)
	if err == nil && len(raw) != chachaKeySize+chachaNonceSize {
		err = errors.New("unexpected length")
	}
	if err != nil {
		return nil, fmt.Errorf("the stored PVF key cannot be decrypted, was the master key changed? %w", err)
	}
	k := &PVFKey{}
	copy(k.Nonce[:], raw[copy(k.Key[:], raw):])
	return k, nil
}

func (c *PVFCrypto) generate(ctx context.Context) (*PVFKey, error) {
	k := &PVFKey{}
	for _, b := range [][]byte{k.Key[:], k.Nonce[:]} {
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
	}
	return k, c.store.SetSetting(ctx, pvfKeySetting, c.cipher.Seal(k.bytes(), pvfKeySetting))
}

func (c *PVFCrypto) EnsureKey(ctx context.Context) (key *PVFKey, created bool, err error) {
	if key, err = c.Key(ctx); key != nil || err != nil {
		return key, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if key, err = c.Key(ctx); key != nil || err != nil {
		return key, false, err
	}
	key, err = c.generate(ctx)
	return key, err == nil, err
}

func (c *PVFCrypto) RotateKey(ctx context.Context) (*PVFKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, err := c.generate(ctx)
	if err != nil {
		return nil, err
	}
	c.prune("")
	return k, nil
}

func (c *PVFCrypto) prune(keep string) {
	files, _ := filepath.Glob(filepath.Join(c.dir, "*"))
	for _, f := range files {
		if f != keep {
			_ = os.Remove(f)
		}
	}
}

func (c *PVFCrypto) OpenEncrypted(ctx context.Context) (*UpdateContent, error) {
	ctx = context.WithoutCancel(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	key, err := c.Key(ctx)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, apperr.New(409, "PVF_KEY_MISSING", "no PVF key has been generated yet")
	}
	src, err := c.pvf.Published(ctx)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, ErrNoPVF
	}
	path := filepath.Join(c.dir, src.SHA256+"_"+key.Fingerprint()[:16]+".pvf")
	if info, err := os.Stat(path); err != nil || info.Size() != src.Size {
		if err := c.derive(ctx, key, src, path); err != nil {
			return nil, fmt.Errorf("encrypt the PVF: %w", err)
		}
		c.prune(path)
	}
	sum, err := c.hashes.sum(ctx, path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &UpdateContent{ReadSeekCloser: f, Name: pvfUpdateName, ModTime: info.ModTime(), SHA256: sum, Size: info.Size()}, nil
}

func (c *PVFCrypto) derive(ctx context.Context, key *PVFKey, src *PublishedPVF, path string) error {
	f, err := os.Open(src.path)
	if err != nil {
		return err
	}
	defer f.Close()
	plain := sha256.New()
	staged, err := c.pvf.stage(c.dir, "encrypt-*.tmp", &xorReader{r: io.TeeReader(ctxReader{ctx, f}, plain), key: key})
	if err != nil {
		return err
	}
	defer staged.discard()
	if hex.EncodeToString(plain.Sum(nil)) != src.SHA256 {
		return apperr.New(409, "LIVE_PVF_CHANGED", "the PVF changed while it was being encrypted, try again")
	}
	if err := fsutil.Replace(staged.path, path); err != nil {
		return err
	}
	return c.hashes.put(path, staged.sha)
}

type PVFProtectionStatus struct {
	Mode            string `json:"mode"`
	HasKey          bool   `json:"has_key"`
	KeyFingerprint  string `json:"key_fingerprint"`
	PlainSHA256     string `json:"live_plain_sha256"`
	EncryptedSHA256 string `json:"live_encrypted_sha256"`
	SizeBytes       int64  `json:"live_size_bytes"`
}

func (c *PVFCrypto) Status(ctx context.Context, mode string, encrypt bool) (*PVFProtectionStatus, error) {
	st := &PVFProtectionStatus{Mode: mode}
	key, err := c.Key(ctx)
	if err != nil {
		return nil, err
	}
	if key != nil {
		st.HasKey, st.KeyFingerprint = true, key.Fingerprint()
	}
	src, err := c.pvf.Published(ctx)
	if err != nil || src == nil {
		return st, err
	}
	st.PlainSHA256, st.SizeBytes = src.SHA256, src.Size
	if encrypt && key != nil {
		f, err := c.OpenEncrypted(ctx)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		st.EncryptedSHA256 = f.SHA256
	}
	return st, nil
}

type PublishedPVF struct {
	SHA256 string
	Size   int64
	path   string
}

func (m *PVFManager) Published(ctx context.Context) (*PublishedPVF, error) {
	v, err := m.Active(ctx)
	if err != nil {
		return nil, err
	}
	if v != nil {
		return &PublishedPVF{SHA256: v.SHA256, Size: v.SizeBytes, path: m.file(v)}, nil
	}
	info, err := os.Stat(m.livePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sum, err := m.hashes.sum(ctx, m.livePath)
	if err != nil {
		return nil, err
	}
	return &PublishedPVF{SHA256: sum, Size: info.Size(), path: m.livePath}, nil
}
