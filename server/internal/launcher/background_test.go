package launcher

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func picture(t *testing.T, format string, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBackgroundSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenBackgroundStore(dir)
	if err != nil || s.Get().SHA256 != "" {
		t.Fatalf("%+v, %v", s.Get(), err)
	}
	for _, format := range []string{"jpeg", "png"} {
		data := picture(t, format, 520, 484)
		sum := sha256.Sum256(data)
		if _, err := s.Set(data); err != nil {
			t.Fatal(err)
		}
		if s, err = OpenBackgroundStore(dir); err != nil {
			t.Fatal(err)
		}
		b := s.Get()
		if b.SHA256 != hex.EncodeToString(sum[:]) || b.ContentType != "image/"+format || b.Width != 520 || b.Height != 484 || !bytes.Equal(b.Data, data) {
			t.Fatalf("%s: %s %s %dx%d", format, b.SHA256, b.ContentType, b.Width, b.Height)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, backgroundFile), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = OpenBackgroundStore(dir); err != nil || s.Get().SHA256 != "" {
		t.Fatalf("a damaged file: %+v, %v", s.Get(), err)
	}
	for range 2 {
		if err := s.Clear(); err != nil {
			t.Fatal(err)
		}
	}
	if s, err = OpenBackgroundStore(dir); err != nil || s.Get().SHA256 != "" {
		t.Fatalf("%+v, %v", s.Get(), err)
	}
}

func TestBackgroundRejectsBadImages(t *testing.T) {
	s, err := OpenBackgroundStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	good := picture(t, "jpeg", 520, 484)
	if _, err := s.Set(good); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"empty":     nil,
		"not image": []byte("<svg/>"),
		"truncated": good[:len(good)/2],
		"tiny":      picture(t, "png", 199, 484),
		"huge":      picture(t, "png", 4097, 200),
		"too large": append(bytes.Clone(good), make([]byte, MaxBackgroundBytes)...),
	} {
		if _, err := s.Set(data); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if !bytes.Equal(s.Get().Data, good) {
		t.Fatal("a rejected image replaced the current one")
	}
}

func TestBuildIncludesBackground(t *testing.T) {
	s, bins := newService(t)
	_ = os.WriteFile(filepath.Join(bins, "aradgate-launcher-windows-amd64.exe"), []byte("MZ"), 0o600)
	const req = `{"arch":"amd64","server_name":"x","gateway_url":"http://gate.example.com"}`
	if _, ok := build(t, s, req)["aradgate/background.img"]; ok {
		t.Fatal("background without a custom picture")
	}
	data := picture(t, "jpeg", 520, 484)
	if _, err := s.Backgrounds().Set(data); err != nil {
		t.Fatal(err)
	}
	if build(t, s, req)["aradgate/background.img"] != string(data) {
		t.Fatal("the custom background is missing from the ZIP")
	}
}
