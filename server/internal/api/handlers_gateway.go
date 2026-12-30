package api

import (
	"bytes"
	"encoding/hex"
	"io"
	"net/http"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/ops"
)

func (s *Server) gatewayConfig(w http.ResponseWriter, r *http.Request) error {
	c, err := s.launcher.Config(r.Context())
	if err != nil {
		return err
	}
	announcement := ""
	if c.AnnouncementEnabled {
		announcement = c.Announcement
	}
	pvfHash, pvfSize := s.expectedPVF(r.Context(), c.PVFProtection)
	return writeJSON(w, http.StatusOK, map[string]any{
		"server_name": c.ServerName, "game_host": c.GameHost, "announcement": announcement, "announcement_enabled": c.AnnouncementEnabled,
		"channels": c.Channels, "hot_update_enabled": c.HotUpdateEnabled,
		"assist_enabled": c.IncludeAssist, "assist_defaults": c.AssistDefaults,
		"publickey_fingerprint": s.gateway.Keys().Info().Fingerprint, "version": Version,
		"pvf_protection": c.PVFProtection, "pvf_expected_sha256": pvfHash, "pvf_expected_size": pvfSize,
		"cdk_enabled": true, "background_sha256": s.launcher.Backgrounds().Get().SHA256,
	})
}

func (s *Server) gatewayPublicKey(w http.ResponseWriter, _ *http.Request) error {
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="publickey.pem"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, s.gateway.Keys().Info().PublicKey)
	return nil
}

func (s *Server) gatewayBackground(w http.ResponseWriter, r *http.Request) error {
	b := s.launcher.Backgrounds().Get()
	if b.SHA256 == "" {
		return apperr.New(http.StatusNotFound, "BACKGROUND_NOT_SET", "no custom launcher background is set")
	}
	w.Header().Set("Content-Type", b.ContentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", `"`+b.SHA256+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b.Data))
	return nil
}

func (s *Server) gatewayRegister(w http.ResponseWriter, r *http.Request) error {
	var req struct{ Username, Password, QQ string }
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	uid, err := s.gateway.Register(r.Context(), req.Username, req.Password, req.QQ)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, map[string]any{"uid": uid, "username": req.Username})
}

func (s *Server) gatewayLogin(w http.ResponseWriter, r *http.Request) error {
	var req struct{ Username, Password string }
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	res, err := s.gateway.Login(r.Context(), req.Username, req.Password, clientIP(r, s.cfg.TrustProxy))
	if err != nil {
		return err
	}
	crypto, err := s.clientPVFCrypto(r)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, struct {
		*gateway.LoginResult
		PVFCrypto *pvfCryptoParams `json:"pvf_crypto,omitempty"`
	}{res, crypto})
}

type pvfCryptoParams struct {
	Alg      string `json:"alg"`
	KeyHex   string `json:"key_hex"`
	NonceHex string `json:"nonce_hex"`
}

func (s *Server) clientPVFCrypto(r *http.Request) (*pvfCryptoParams, error) {
	c, err := s.launcher.Config(r.Context())
	if err != nil || c.PVFProtection != launcher.PVFEncrypt {
		return nil, err
	}
	key, err := s.pvfCrypto.Key(r.Context())
	if err != nil || key == nil {
		return nil, err
	}
	return &pvfCryptoParams{Alg: ops.PVFAlgorithm, KeyHex: hex.EncodeToString(key.Key[:]), NonceHex: hex.EncodeToString(key.Nonce[:])}, nil
}

func (s *Server) gatewayPassword(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Username    string `json:"username"`
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if err := s.gateway.ChangePassword(r.Context(), req.Username, req.OldPassword, req.NewPassword, clientIP(r, s.cfg.TrustProxy)); err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) updateManifest(w http.ResponseWriter, r *http.Request) error {
	c, err := s.launcher.Config(r.Context())
	if err != nil {
		return err
	}
	m := &ops.Manifest{Files: []ops.UpdateFile{}}
	if c.HotUpdateEnabled {
		if m, err = s.updates.Manifest(r.Context(), pvfOffer(c)); err != nil {
			return err
		}
	}
	return writeJSON(w, http.StatusOK, m)
}

func (s *Server) updateFile(w http.ResponseWriter, r *http.Request) error {
	c, err := s.launcher.Config(r.Context())
	if err != nil {
		return err
	}
	if !c.HotUpdateEnabled {
		return apperr.New(http.StatusNotFound, "HOT_UPDATE_DISABLED", "hot updates are disabled")
	}
	f, err := s.updates.Open(r.Context(), r.PathValue("filename"), pvfOffer(c))
	if err != nil {
		return err
	}
	defer f.Close()
	serveUpdate(w, r, f, "attachment")
	return nil
}

func serveUpdate(w http.ResponseWriter, r *http.Request, f *ops.UpdateContent, disposition string) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("ETag", `"`+f.SHA256+`"`)
	http.ServeContent(w, r, "", f.ModTime, f)
}
