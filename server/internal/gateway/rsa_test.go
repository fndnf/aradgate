package gateway

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rsaPublicDecrypt(t *testing.T, publicPEM, token string) []byte {
	t.Helper()
	pub, err := parsePublicKey(publicPEM)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(token, "\r\n") {
		t.Fatal("token contains line breaks")
	}
	c, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 256 {
		t.Fatalf("signature is %d bytes, want 256", len(c))
	}
	m := new(big.Int).Exp(new(big.Int).SetBytes(c), big.NewInt(int64(pub.E)), pub.N).FillBytes(make([]byte, 256))
	if m[0] != 0 || m[1] != 1 {
		t.Fatalf("bad block header % x", m[:2])
	}
	end := bytes.IndexByte(m[2:], 0) + 2
	if want := bytes.Repeat([]byte{0xff}, 256-3-46); !bytes.Equal(m[2:end], want) {
		t.Fatalf("bad padding: % x", m[2:end])
	}
	return m[end+1:]
}

func TestTokenRoundTrip(t *testing.T) {
	ks, err := OpenKeyStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tail := []byte{0x55, 0x91, 0x45, 0x10, 0x01, 0x04, 0x03, 0x03, 0x01, 0x01}
	for _, uid := range []uint32{1, 18000001, 0x01020304, 0xffffffff} {
		token, err := ks.Sign(uid)
		if err != nil {
			t.Fatal(err)
		}
		payload := rsaPublicDecrypt(t, ks.Info().PublicKey, token)
		if len(payload) != 46 {
			t.Fatalf("payload is %d bytes, want 46", len(payload))
		}
		if got := binary.BigEndian.Uint32(payload); got != uid {
			t.Fatalf("uid = %d, want %d", got, uid)
		}
		if !bytes.Equal(payload[4:36], bytes.Repeat([]byte{1}, 32)) || !bytes.Equal(payload[36:], tail) {
			t.Fatalf("unexpected payload % x", payload)
		}
		want, err := rsa.SignPKCS1v15(nil, ks.key, crypto.Hash(0), payload)
		if err != nil {
			t.Fatal(err)
		}
		if token != base64.StdEncoding.EncodeToString(want) {
			t.Fatal("token differs from crypto/rsa")
		}
	}
}

func TestKeyStorePersistsAndImports(t *testing.T) {
	dir := t.TempDir()
	ks, err := OpenKeyStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	first := ks.Info()
	onDisk, err := os.ReadFile(filepath.Join(dir, "keys", "publickey.pem"))
	if err != nil || string(onDisk) != first.PublicKey || !strings.HasPrefix(first.PublicKey, "-----BEGIN PUBLIC KEY-----\n") {
		t.Fatalf("publickey.pem mismatch: %v", err)
	}
	if ks, err = OpenKeyStore(dir); err != nil || ks.Info() != first {
		t.Fatalf("key changed after reopen: %v", err)
	}

	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(other)}))
	if err := ks.Import(pkcs1, first.PublicKey); err == nil {
		t.Fatal("mismatched public key accepted")
	}
	small, _ := rsa.GenerateKey(rand.Reader, 1024)
	if err := ks.Import(string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(small)})), ""); err == nil {
		t.Fatal("1024-bit key accepted")
	}
	if ks.Info() != first {
		t.Fatal("a rejected import changed the active key")
	}
	if err := ks.Import(pkcs1, ""); err != nil {
		t.Fatal(err)
	}
	if ks.Info().Fingerprint == first.Fingerprint {
		t.Fatal("import did not change the key")
	}
	token, err := ks.Sign(7)
	if err != nil {
		t.Fatal(err)
	}
	rsaPublicDecrypt(t, ks.Info().PublicKey, token)
	if baks, _ := filepath.Glob(filepath.Join(dir, "keys", "*.bak")); len(baks) != 1 {
		t.Fatalf("previous private key not backed up: %v", baks)
	}
	if reopened, err := OpenKeyStore(dir); err != nil || reopened.Info() != ks.Info() {
		t.Fatalf("imported key not persisted: %v", err)
	}
}

func TestCorruptPrivateKeyIsNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keys", "privatekey.pem")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("garbage"), 0o600)
	if _, err := OpenKeyStore(dir); err == nil {
		t.Fatal("corrupt key accepted")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "garbage" {
		t.Fatal("corrupt key was overwritten")
	}
}
