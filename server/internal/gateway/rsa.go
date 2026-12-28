package gateway

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/fsutil"
)

const rsaBits = 2048

const payloadSize = 46

var payloadTail = [10]byte{0x55, 0x91, 0x45, 0x10, 0x01, 0x04, 0x03, 0x03, 0x01, 0x01}

func tokenPayload(uid uint32) []byte {
	p := binary.BigEndian.AppendUint32(make([]byte, 0, payloadSize), uid)
	p = append(p, bytes.Repeat([]byte{0x01}, 32)...)
	return append(p, payloadTail[:]...)
}

// DNF.exe expects OpenSSL RSA_private_encrypt output: PKCS#1 v1.5 block type 1 over
// 46 bytes (big-endian UID, 32 x 0x01, the fixed 10-byte tail).
func signToken(key *rsa.PrivateKey, uid uint32) (string, error) {
	payload := tokenPayload(uid)
	k := key.Size()
	if k < len(payload)+11 {
		return "", errors.New("RSA key is too small")
	}
	block := bytes.Repeat([]byte{0xff}, k)
	block[0], block[1] = 0x00, 0x01
	block[k-len(payload)-1] = 0x00
	copy(block[k-len(payload):], payload)

	// math/big is not constant time, hence the blinding.
	n := key.N
	var r, rInv *big.Int
	for rInv == nil {
		var err error
		if r, err = rand.Int(rand.Reader, n); err != nil {
			return "", err
		}
		rInv = new(big.Int).ModInverse(r, n)
	}
	c := new(big.Int).Exp(r, big.NewInt(int64(key.E)), n)
	c.Mul(c, new(big.Int).SetBytes(block)).Mod(c, n)
	c.Exp(c, key.D, n)
	c.Mul(c, rInv).Mod(c, n)
	return base64.StdEncoding.EncodeToString(c.FillBytes(make([]byte, k))), nil
}

type KeyInfo struct {
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"public_key_pem"`
}

type KeyStore struct {
	dir string

	mu   sync.RWMutex
	key  *rsa.PrivateKey
	info KeyInfo
}

func OpenKeyStore(dataDir string) (*KeyStore, error) {
	ks := &KeyStore{dir: filepath.Join(dataDir, "keys")}
	if err := os.MkdirAll(ks.dir, 0o700); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(ks.privatePath())
	if errors.Is(err, os.ErrNotExist) {
		return ks, ks.Regenerate()
	}
	if err != nil {
		return nil, err
	}
	key, err := parsePrivateKey(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ks.privatePath(), err)
	}
	if err := ks.activate(key); err != nil {
		return nil, err
	}
	return ks, ks.writePublic()
}

func (ks *KeyStore) privatePath() string { return filepath.Join(ks.dir, "privatekey.pem") }

func (ks *KeyStore) activate(key *rsa.PrivateKey) error {
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(der)
	ks.key = key
	ks.info = KeyInfo{
		Bits:        key.N.BitLen(),
		Fingerprint: hex.EncodeToString(sum[:]),
		PublicKey:   string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}
	return nil
}

func (ks *KeyStore) writePublic() error {
	return fsutil.WriteFileAtomic(filepath.Join(ks.dir, "publickey.pem"), []byte(ks.info.PublicKey), 0o644)
}

func (ks *KeyStore) replace(key *rsa.PrivateKey) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if old, err := os.ReadFile(ks.privatePath()); err == nil {
		backup := ks.privatePath() + "." + time.Now().UTC().Format("20060102T150405.000000000") + ".bak"
		if err := fsutil.WriteFileAtomic(backup, old, 0o600); err != nil {
			return fmt.Errorf("back up current private key: %w", err)
		}
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := fsutil.WriteFileAtomic(ks.privatePath(), raw, 0o600); err != nil {
		return err
	}
	if err := ks.activate(key); err != nil {
		return err
	}
	return ks.writePublic()
}

func (ks *KeyStore) Regenerate() error {
	key, err := rsa.GenerateKey(rand.Reader, rsaBits)
	if err != nil {
		return err
	}
	return ks.replace(key)
}

func (ks *KeyStore) Import(privatePEM, publicPEM string) error {
	key, err := parsePrivateKey(privatePEM)
	if err != nil {
		return apperr.New(400, "INVALID_RSA_KEY", err.Error())
	}
	if strings.TrimSpace(publicPEM) != "" {
		pub, err := parsePublicKey(publicPEM)
		if err != nil {
			return apperr.New(400, "INVALID_RSA_KEY", err.Error())
		}
		if !key.PublicKey.Equal(pub) {
			return apperr.New(400, "RSA_KEY_MISMATCH", "the public key does not belong to the private key")
		}
	}
	return ks.replace(key)
}

func (ks *KeyStore) Info() KeyInfo {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	return ks.info
}

func (ks *KeyStore) Sign(uid uint32) (string, error) {
	ks.mu.RLock()
	key := ks.key
	ks.mu.RUnlock()
	return signToken(key, uid)
}

func parsePrivateKey(text string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the private key is not PEM encoded")
	}
	var key *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		if block.Headers["DEK-Info"] != "" {
			return nil, errors.New("encrypted private keys are not supported")
		}
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("invalid private key: %w", err)
		}
		key = k
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("invalid private key: %w", err)
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("the private key is not an RSA key")
		}
		key = rk
	default:
		return nil, fmt.Errorf("unsupported PEM type %q", block.Type)
	}
	if key.N.BitLen() != rsaBits {
		return nil, fmt.Errorf("DNF 70 clients need a %d-bit RSA key, got %d bits", rsaBits, key.N.BitLen())
	}
	if err := key.Validate(); err != nil {
		return nil, fmt.Errorf("invalid private key: %w", err)
	}
	return key, nil
}

func parsePublicKey(text string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(text))
	if block == nil {
		return nil, errors.New("the public key is not PEM encoded")
	}
	if block.Type == "RSA PUBLIC KEY" {
		return x509.ParsePKCS1PublicKey(block.Bytes)
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("invalid public key: %w", err)
	}
	pub, ok := k.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("the public key is not an RSA key")
	}
	return pub, nil
}
