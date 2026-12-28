package api

import (
	"net/http"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/auth"
)

func (s *Server) health(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": Version})
}

func (s *Server) publicStatus(w http.ResponseWriter, r *http.Request) error {
	needs, err := s.auth.NeedsSetup(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"name": "AradGate", "version": Version, "needs_setup": needs, "restart_mode": s.cfg.RestartMode,
	})
}

func (s *Server) apiNotFound(http.ResponseWriter, *http.Request) error {
	return apperr.NotFound("no such API endpoint")
}

func profile(a *auth.Actor) map[string]any {
	p := map[string]any{"type": a.Type, "name": a.Name, "scopes": a.Scopes, "expires_at": nil}
	if a.IsAdmin() {
		p["username"] = a.Name
	}
	if !a.ExpiresAt.IsZero() {
		p["expires_at"] = a.ExpiresAt
	}
	return p
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge time.Duration) {
	c := &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: s.cfg.CookieSecure || s.isHTTPS(r), MaxAge: int(maxAge.Seconds()),
	}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) setupBegin(w http.ResponseWriter, r *http.Request) error {
	var req struct{ Username, Password string }
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	c, err := s.auth.BeginSetup(r.Context(), req.Username, req.Password)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, c)
}

func (s *Server) setupVerify(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		SetupToken string `json:"setup_token"`
		TOTPCode   string `json:"totp_code"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	ip := clientIP(r, s.cfg.TrustProxy)
	token, actor, err := s.auth.VerifySetup(r.Context(), req.SetupToken, req.TOTPCode, ip, r.UserAgent())
	if err != nil {
		return err
	}
	s.recordEntry(r, audit.Entry{ActorType: actor.Type, ActorName: actor.Name, Module: "auth", Action: "setup", Target: actor.Name,
		Params: audit.Params(map[string]any{"ip": ip})}, nil)
	s.setSessionCookie(w, r, token, auth.SessionTTL)
	return writeJSON(w, http.StatusOK, profile(actor))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	ip := clientIP(r, s.cfg.TrustProxy)
	token, actor, err := s.auth.Login(r.Context(), req.Username, req.Password, req.TOTPCode, ip, r.UserAgent())
	name := req.Username
	if actor != nil {
		name = actor.Name
	} else if len(name) > 64 {
		name = name[:64]
	}
	if apperr.Code(err) != "RATE_LIMITED" {
		s.recordEntry(r, audit.Entry{ActorType: auth.ActorAdmin, ActorName: name, Module: "auth", Action: "login", Target: name,
			Params: audit.Params(map[string]any{"ip": ip})}, err)
	}
	if err != nil {
		return err
	}
	s.setSessionCookie(w, r, token, auth.SessionTTL)
	return writeJSON(w, http.StatusOK, profile(actor))
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	a := actorFrom(r.Context())
	if err := s.auth.Logout(r.Context(), a); err != nil {
		return err
	}
	s.record(r, "auth", "logout", a.Name, nil, nil)
	s.setSessionCookie(w, r, "", 0)
	return writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) error {
	return writeJSON(w, http.StatusOK, profile(actorFrom(r.Context())))
}

func (s *Server) deviceStart(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		DeviceName      string   `json:"device_name"`
		RequestedScopes []string `json:"requested_scopes"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	d, err := s.auth.StartDevice(r.Context(), req.DeviceName, req.RequestedScopes, s.publicBaseURL(r), clientIP(r, s.cfg.TrustProxy))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, d)
}

func (s *Server) devicePoll(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if req.DeviceCode == "" {
		return apperr.BadRequest("device_code is required")
	}
	p, err := s.auth.PollDevice(r.Context(), req.DeviceCode)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, p)
}

func (s *Server) deviceInspect(w http.ResponseWriter, r *http.Request) error {
	d, err := s.auth.InspectDevice(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, d)
}

func (s *Server) deviceApprove(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		UserCode      string   `json:"user_code"`
		Approve       *bool    `json:"approve"`
		TokenName     string   `json:"token_name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
		TOTPCode      string   `json:"totp_code"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if req.Approve == nil {
		return apperr.BadRequest("approve must be true or false")
	}
	var t *auth.Token
	var err error
	if *req.Approve {
		err = s.auth.StepUpUnlessRecent(r.Context(), actorFrom(r.Context()), req.TOTPCode)
	}
	if err == nil {
		t, err = s.auth.DecideDevice(r.Context(), auth.DeviceDecision{
			UserCode: req.UserCode, Approve: *req.Approve, TokenName: req.TokenName, Scopes: req.Scopes, ExpiresInDays: req.ExpiresInDays,
		})
	}
	action := "cli.deny"
	if *req.Approve {
		action = "cli.approve"
	}
	params := map[string]any{"scopes": req.Scopes, "expires_in_days": req.ExpiresInDays}
	if t != nil {
		params["scopes"], params["token_id"], params["name"] = t.Scopes, t.ID, t.Name
	}
	s.record(r, "auth", action, req.UserCode, params, err)
	if err != nil {
		return err
	}
	if t == nil {
		return writeJSON(w, http.StatusOK, map[string]any{"status": auth.DeviceDenied})
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"status": auth.DeviceApproved, "token_id": t.ID, "name": t.Name, "scopes": t.Scopes, "expires_at": t.ExpiresAt,
	})
}

func (s *Server) tokenList(w http.ResponseWriter, r *http.Request) error {
	tokens, err := s.auth.ListTokens(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens, "available_scopes": auth.AllScopes()})
}

func (s *Server) tokenCreate(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
		TOTPCode      string   `json:"totp_code"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	name, scopes, err := auth.ValidateTokenRequest(req.Name, req.Scopes, req.ExpiresInDays)
	if err != nil {
		return err
	}
	var t *auth.Token
	var plaintext string
	if err = s.auth.StepUp(r.Context(), actorFrom(r.Context()), req.TOTPCode); err == nil {
		t, plaintext, err = s.auth.CreateToken(r.Context(), name, scopes, req.ExpiresInDays)
	}
	s.record(r, "auth", "token.create", name, map[string]any{"scopes": scopes, "expires_in_days": req.ExpiresInDays}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, struct {
		*auth.Token
		Plaintext string `json:"token"`
	}{t, plaintext})
}

func (s *Server) tokenRevoke(w http.ResponseWriter, r *http.Request) error {
	code := r.Header.Get("X-AradGate-TOTP")
	if code == "" {
		var req struct {
			TOTPCode string `json:"totp_code"`
		}
		if err := readJSON(w, r, &req, true); err != nil {
			return err
		}
		code = req.TOTPCode
	}
	t, err := s.auth.GetToken(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if err = s.auth.StepUp(r.Context(), actorFrom(r.Context()), code); err == nil {
		err = s.auth.RevokeToken(r.Context(), t.ID)
	}
	s.record(r, "auth", "token.revoke", t.Name, map[string]any{"token_id": t.ID}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": t.ID, "status": "revoked"})
}
