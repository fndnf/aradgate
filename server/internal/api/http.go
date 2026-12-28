package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/auth"
)

const (
	sessionCookie = "aradgate_session"
	maxJSONBody   = 1 << 20
)

type handlerFunc func(http.ResponseWriter, *http.Request) error

func (s *Server) handle(h handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		holder := &actorHolder{}
		r = r.WithContext(context.WithValue(r.Context(), actorKey{}, holder))
		if err := h(w, r); err != nil {
			writeError(w, r, err, holder.actor != nil)
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
	return nil
}

func writeError(w http.ResponseWriter, r *http.Request, err error, authenticated bool) {
	var e *apperr.Error
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &tooLarge):
		e = apperr.New(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "the request body is too large")
	case r.Context().Err() != nil:
		return
	default:
		msg := "internal server error"
		if authenticated {
			msg = err.Error()
		}
		e = apperr.New(http.StatusInternalServerError, "INTERNAL", msg).Wrap(err)
	}
	if e.Status >= 500 {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
	}
	if e.Status == http.StatusUnauthorized && r.Header.Get("Authorization") != "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	body := map[string]any{"code": e.Code, "message": e.Message}
	if len(e.Details) > 0 {
		body["details"] = e.Details
	}
	_ = writeJSON(w, e.Status, body)
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBody))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		if optional {
			return nil
		}
		return apperr.BadRequest("a JSON request body is required")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return apperr.BadRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

type actorKey struct{}
type actorHolder struct{ actor *auth.Actor }

func actorFrom(ctx context.Context) *auth.Actor {
	if h, ok := ctx.Value(actorKey{}).(*actorHolder); ok {
		return h.actor
	}
	return nil
}

func (s *Server) authenticate(r *http.Request) (*auth.Actor, error) {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, token, _ := strings.Cut(h, " ")
		if !strings.EqualFold(scheme, "Bearer") {
			return nil, auth.ErrUnauthenticated
		}
		return s.auth.AuthenticateToken(r.Context(), strings.TrimSpace(token))
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, auth.ErrUnauthenticated
	}
	if err := checkSameOrigin(r); err != nil {
		return nil, err
	}
	return s.auth.AuthenticateSession(r.Context(), c.Value)
}

// SameSite=Lax still sends the cookie across ports of one host. X-Forwarded-Host is
// trustworthy here: browsers only let a foreign page set it after a CORS preflight.
func checkSameOrigin(r *http.Request) error {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return nil
	}
	errCross := apperr.New(http.StatusForbidden, "CROSS_ORIGIN_REQUEST", "cross-origin request rejected")
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return nil
	case "":
	default:
		return errCross
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Host != r.Host && u.Host != r.Header.Get("X-Forwarded-Host")) {
		return errCross
	}
	return nil
}

func (s *Server) withActor(r *http.Request) (*auth.Actor, error) {
	a, err := s.authenticate(r)
	if err != nil {
		return nil, err
	}
	r.Context().Value(actorKey{}).(*actorHolder).actor = a
	return a, nil
}

func (s *Server) requireScope(h handlerFunc, scopes ...string) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.withActor(r)
		if err != nil {
			return err
		}
		if len(scopes) > 0 && !a.HasAny(scopes...) {
			return apperr.New(http.StatusForbidden, "INSUFFICIENT_SCOPE", "this API token lacks the required scope").
				With(map[string]any{"required_any_of": scopes})
		}
		return h(w, r)
	}
}

func (s *Server) requireAdmin(h handlerFunc) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.withActor(r)
		if err != nil {
			return err
		}
		if !a.IsAdmin() {
			return apperr.New(http.StatusForbidden, "ADMIN_SESSION_REQUIRED", "this operation requires a Web administrator session")
		}
		return h(w, r)
	}
}

func (s *Server) requireSetup(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/") && p != "/api/v1/public/status" && !strings.HasPrefix(p, "/api/v1/auth/setup/") {
			needs, err := s.auth.NeedsSetup(r.Context())
			if err == nil && needs {
				err = apperr.New(http.StatusForbidden, "SETUP_REQUIRED", "create the administrator account first")
			}
			if err != nil {
				writeError(w, r, err, false)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		addedByOwnProxy := hops[len(hops)-1]
		if ip := net.ParseIP(strings.TrimSpace(addedByOwnProxy)); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) isHTTPS(r *http.Request) bool {
	return r.TLS != nil || (s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"))
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if u, err := url.Parse(s.cfg.PublicURL); err == nil && u.Host != "" && !isLoopback(u.Hostname()) {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	if r.Host == "" {
		return strings.TrimRight(s.cfg.PublicURL, "/")
	}
	scheme := "http"
	if s.isHTTPS(r) {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: r.Host}).String()
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

func queryInt(r *http.Request, name string, fallback, low, high int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, apperr.BadRequest(name + " must be an integer")
	}
	return max(low, min(high, n)), nil
}

func queryBool(r *http.Request, name string) (bool, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return false, apperr.BadRequest(name + " must be true or false")
	}
	return b, nil
}

func spaHandler(files fs.FS) http.Handler {
	server := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if info, err := fs.Stat(files, name); err == nil && !info.IsDir() && name != "index.html" && path.Ext(name) != ".go" {
			if strings.HasPrefix(name, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			server.ServeHTTP(w, r)
			return
		}
		if slices.Contains([]string{".js", ".css", ".map", ".go", ".png", ".svg", ".ico", ".woff2"}, path.Ext(name)) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, files, "index.html")
	})
}
