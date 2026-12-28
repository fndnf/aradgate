package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
)

const pvfUpdateName = "Script.pvf"

type UpdateFile struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	URL       string `json:"url"`
}

type Manifest struct {
	Enabled bool         `json:"enabled"`
	Version string       `json:"version,omitempty"`
	Files   []UpdateFile `json:"files"`
}

type Updates struct {
	dir    string
	pvf    *PVFManager
	crypto *PVFCrypto
	hashes hashCache
}

type PVFOffer int

const (
	PVFOmitted PVFOffer = iota
	PVFPlain
	PVFEncrypted
)

func NewUpdates(dataDir string, pvf *PVFManager, crypto *PVFCrypto) (*Updates, error) {
	u := &Updates{dir: filepath.Join(dataDir, "updates"), pvf: pvf, crypto: crypto}
	return u, os.MkdirAll(u.dir, 0o700)
}

func (u *Updates) Manifest(ctx context.Context, offer PVFOffer) (*Manifest, error) {
	m := &Manifest{Enabled: true, Files: []UpdateFile{}}
	add := func(name string, size int64, sum string) {
		m.Files = append(m.Files, UpdateFile{Name: name, Size: size, SizeBytes: size, SHA256: sum, URL: "/api/v1/updates/files/" + url.PathEscape(name)})
	}
	if offer != PVFOmitted {
		f, err := u.openPVF(ctx, offer)
		if err != nil && !errors.Is(err, ErrNoPVF) {
			return nil, err
		}
		if err == nil {
			_ = f.Close()
			add(pvfUpdateName, f.Size, f.SHA256)
		}
	}
	entries, err := os.ReadDir(u.dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !validUpdateName(e.Name()) || (offer != PVFOmitted && strings.EqualFold(e.Name(), pvfUpdateName)) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		sum, err := u.hashes.sum(ctx, filepath.Join(u.dir, e.Name()))
		if err != nil {
			return nil, err
		}
		add(e.Name(), info.Size(), sum)
	}
	h := sha256.New()
	for _, f := range m.Files {
		fmt.Fprintf(h, "%s\x00%s\n", f.Name, f.SHA256)
	}
	m.Version = hex.EncodeToString(h.Sum(nil))[:16]
	return m, nil
}

func validUpdateName(name string) bool {
	return name != "" && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:\x00") && filepath.IsLocal(name)
}

type UpdateContent struct {
	io.ReadSeekCloser
	Name    string
	ModTime time.Time
	SHA256  string
	Size    int64
}

func (u *Updates) openPVF(ctx context.Context, offer PVFOffer) (*UpdateContent, error) {
	if offer == PVFEncrypted {
		return u.crypto.OpenEncrypted(ctx)
	}
	v, err := u.pvf.Active(ctx)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ErrNoPVF
	}
	f, err := os.Open(u.pvf.file(v))
	if errors.Is(err, os.ErrNotExist) {
		log.Printf("ops: the archived file of the deployed PVF %s is missing", v.ID)
		return nil, ErrNoPVF
	}
	if err != nil {
		return nil, err
	}
	return &UpdateContent{ReadSeekCloser: f, Name: pvfUpdateName, ModTime: v.CreatedAt, SHA256: v.SHA256, Size: v.SizeBytes}, nil
}

func (u *Updates) Open(ctx context.Context, name string, offer PVFOffer) (*UpdateContent, error) {
	errMissing := apperr.NotFound("no such update file")
	if !validUpdateName(name) {
		return nil, errMissing
	}
	if offer != PVFOmitted && strings.EqualFold(name, pvfUpdateName) {
		return u.openPVF(ctx, offer)
	}
	path := filepath.Join(u.dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return nil, errMissing
	}
	if err != nil {
		return nil, err
	}
	sum, err := u.hashes.sum(ctx, path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &UpdateContent{ReadSeekCloser: f, Name: name, ModTime: info.ModTime(), SHA256: sum, Size: info.Size()}, nil
}
