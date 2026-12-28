package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/ops"
)

func pvfOffer(c launcher.Config) ops.PVFOffer {
	switch {
	case !c.HotUpdatePVF:
		return ops.PVFOmitted
	case c.PVFProtection == launcher.PVFEncrypt:
		return ops.PVFEncrypted
	}
	return ops.PVFPlain
}

func (s *Server) expectedPVF(ctx context.Context, mode string) (sum string, size int64) {
	var err error
	switch mode {
	case launcher.PVFVerify:
		var p *ops.PublishedPVF
		if p, err = s.pvf.Published(ctx); p != nil {
			return p.SHA256, p.Size
		}
	case launcher.PVFEncrypt:
		var f *ops.UpdateContent
		if f, err = s.pvfCrypto.OpenEncrypted(ctx); err == nil {
			_ = f.Close()
			return f.SHA256, f.Size
		}
	}
	if err != nil && err != ops.ErrNoPVF && ctx.Err() == nil {
		log.Printf("gateway: the expected PVF hash is unknown: %v", err)
	}
	return "", 0
}

func (s *Server) pvfProtectionStatus(w http.ResponseWriter, r *http.Request) error {
	c, err := s.launcher.Config(r.Context())
	if err != nil {
		return err
	}
	st, err := s.pvfCrypto.Status(r.Context(), c.PVFProtection, c.PVFProtection == launcher.PVFEncrypt)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, st)
}

func (s *Server) pvfProtectionUpdate(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	switch req.Mode {
	case launcher.PVFNone, launcher.PVFVerify, launcher.PVFEncrypt:
	default:
		return apperr.BadRequest(`mode must be "none", "verify" or "encrypt"`)
	}
	err := func() error {
		if req.Mode == launcher.PVFEncrypt {
			if err := s.ensurePVFKey(r); err != nil {
				return err
			}
		}
		patch, err := json.Marshal(map[string]string{"pvf_protection": req.Mode})
		if err != nil {
			return err
		}
		_, err = s.launcher.UpdateConfig(r.Context(), patch)
		return err
	}()
	s.record(r, "ops", "pvf.protection", req.Mode, nil, err)
	if err != nil {
		return err
	}
	return s.pvfProtectionStatus(w, r)
}

func (s *Server) ensurePVFKey(r *http.Request) error {
	key, created, err := s.pvfCrypto.EnsureKey(r.Context())
	if created {
		s.record(r, "ops", "pvf.key_generate", key.Fingerprint(), nil, nil)
	}
	return err
}

func (s *Server) pvfRotateKey(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	if !req.Confirm {
		return apperr.New(http.StatusBadRequest, "CONFIRMATION_REQUIRED",
			`clients cannot read their encrypted Script.pvf any more until they have downloaded it again; repeat the request with "confirm": true`)
	}
	key, err := s.pvfCrypto.RotateKey(context.WithoutCancel(r.Context()))
	target := ""
	if err == nil {
		target = key.Fingerprint()
	}
	s.record(r, "ops", "pvf.rotate_key", target, nil, err)
	if err != nil {
		return err
	}
	return s.pvfProtectionStatus(w, r)
}

func (s *Server) pvfExportEncrypted(w http.ResponseWriter, r *http.Request) error {
	if err := s.ensurePVFKey(r); err != nil {
		return err
	}
	f, err := s.pvfCrypto.OpenEncrypted(r.Context())
	if r.Header.Get("Range") == "" {
		target := ""
		if err == nil {
			target = f.SHA256
		}
		s.record(r, "ops", "pvf.export_encrypted", target, nil, err)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	serveUpdate(w, r, f, `attachment; filename="Script.pvf"`)
	return nil
}
