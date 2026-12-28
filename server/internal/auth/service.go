package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const (
	SessionTTL       = 24 * time.Hour
	setupTTL         = 15 * time.Minute
	maxPendingSetups = 32
	purposeTOTP      = "totp-secret"
)

const (
	ActorAdmin    = "admin"
	ActorAPIToken = "api_token"
)

type Actor struct {
	Type      string
	Name      string
	AdminID   int64
	TokenID   string
	Scopes    []string
	ExpiresAt time.Time
	sessionID string
}

func (a *Actor) IsAdmin() bool { return a.Type == ActorAdmin }

func (a *Actor) HasAny(scopes ...string) bool {
	return slices.ContainsFunc(scopes, func(s string) bool { return slices.Contains(a.Scopes, s) })
}

var (
	ErrUnauthenticated = apperr.New(401, "UNAUTHENTICATED", "authentication required")
	errBadCredentials  = apperr.New(401, "INVALID_CREDENTIALS", "invalid username, password or TOTP code")
	errTOTPInvalid     = apperr.New(401, "TOTP_INVALID", "invalid TOTP code")
	errTOTPReplayed    = apperr.New(401, "TOTP_REPLAYED", "this TOTP code was already used, wait for the next one")
	errAlreadySetup    = apperr.New(409, "ALREADY_INITIALIZED", "an administrator already exists")
)

type pendingSetup struct {
	username, passwordHash string
	secret                 []byte
	expires                time.Time
	tries                  int
}

type Service struct {
	store  *sqlite.Store
	db     *sql.DB
	cipher *Cipher
	now    func() time.Time

	hasAdmin atomic.Bool

	setupMu sync.Mutex
	setups  map[string]*pendingSetup

	loginLimit   *Limiter
	loginIPLimit *Limiter
	stepUpLimit  *Limiter
	deviceLimit  *Limiter

	dummyHash func() string
}

func NewService(store *sqlite.Store, cipher *Cipher, now func() time.Time) *Service {
	return &Service{
		store: store, db: store.DB(), cipher: cipher, now: now,
		setups:       map[string]*pendingSetup{},
		loginLimit:   NewLimiter(5, 15*time.Minute, now),
		loginIPLimit: NewLimiter(50, 15*time.Minute, now),
		stepUpLimit:  NewLimiter(5, 15*time.Minute, now),
		deviceLimit:  NewLimiter(30, 10*time.Minute, now),
		dummyHash:    sync.OnceValue(func() string { return HashPassword("no such account") }),
	}
}

func (s *Service) Cipher() *Cipher { return s.cipher }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	if s.hasAdmin.Load() {
		return false, nil
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM admins").Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		s.hasAdmin.Store(true)
	}
	return n == 0, nil
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]{3,64}$`)

type SetupChallenge struct {
	SetupToken string    `json:"setup_token"`
	TOTPSecret string    `json:"totp_secret"`
	OTPAuthURI string    `json:"otpauth_uri"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func (s *Service) BeginSetup(ctx context.Context, username, password string) (*SetupChallenge, error) {
	if needs, err := s.NeedsSetup(ctx); err != nil {
		return nil, err
	} else if !needs {
		return nil, errAlreadySetup
	}
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) {
		return nil, apperr.BadRequest("username must be 3-64 characters: letters, digits, and _ . @ -")
	}
	if n := len([]rune(password)); n < 10 || len(password) > 1024 {
		return nil, apperr.New(400, "WEAK_PASSWORD", "password must have at least 10 characters")
	}
	p := &pendingSetup{
		username: username, passwordHash: HashPassword(password),
		secret: randomBytes(totpSecretSize), expires: s.now().Add(setupTTL),
	}
	token := randomToken()

	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	oldest := ""
	for t, q := range s.setups {
		if s.now().After(q.expires) {
			delete(s.setups, t)
		} else if oldest == "" || q.expires.Before(s.setups[oldest].expires) {
			oldest = t
		}
	}
	if len(s.setups) >= maxPendingSetups {
		delete(s.setups, oldest)
	}
	s.setups[token] = p
	return &SetupChallenge{
		SetupToken: token, TOTPSecret: EncodeTOTPSecret(p.secret),
		OTPAuthURI: OTPAuthURI(username, p.secret), ExpiresAt: p.expires.UTC(),
	}, nil
}

func (s *Service) VerifySetup(ctx context.Context, setupToken, code, ip, userAgent string) (string, *Actor, error) {
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	p := s.setups[setupToken]
	if p == nil || s.now().After(p.expires) {
		return "", nil, apperr.New(400, "SETUP_TOKEN_INVALID", "setup token is invalid or expired, start again")
	}
	step, res := verifyTOTP(p.secret, code, s.now(), 0)
	if res != totpOK {
		if p.tries++; p.tries >= 10 {
			delete(s.setups, setupToken)
		}
		return "", nil, errTOTPInvalid
	}
	var adminID int64
	err := s.store.WithTx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `INSERT INTO admins(username, password_hash, totp_secret_enc, last_totp_step, created_at)
			SELECT ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM admins)`,
			p.username, p.passwordHash, s.cipher.Seal(p.secret, purposeTOTP), step, s.now().UnixMilli())
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return errAlreadySetup
		}
		adminID, err = r.LastInsertId()
		return err
	})
	if err != nil {
		return "", nil, err
	}
	s.hasAdmin.Store(true)
	clear(s.setups)
	return s.createSession(ctx, adminID, p.username, ip, userAgent)
}

func (s *Service) Login(ctx context.Context, username, password, code, ip, userAgent string) (string, *Actor, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 || len(password) > 1024 {
		return "", nil, errBadCredentials
	}
	key := ip + "|" + strings.ToLower(username)
	if wait := s.loginIPLimit.Attempt(ip); wait > 0 {
		return "", nil, apperr.RateLimited(wait)
	}
	if wait := s.loginLimit.Attempt(key); wait > 0 {
		return "", nil, apperr.RateLimited(wait)
	}

	var id int64
	var name, hash string
	err := s.db.QueryRowContext(ctx, "SELECT id, username, password_hash FROM admins WHERE username = ?", username).
		Scan(&id, &name, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = VerifyPassword(password, s.dummyHash())
		return "", nil, errBadCredentials
	}
	if err != nil {
		return "", nil, err
	}
	if ok, err := VerifyPassword(password, hash); err != nil {
		return "", nil, err
	} else if !ok {
		return "", nil, errBadCredentials
	}
	if err := s.consumeTOTP(ctx, id, code); err != nil {
		if errors.Is(err, errTOTPInvalid) || errors.Is(err, errTOTPReplayed) {
			return "", nil, errBadCredentials
		}
		return "", nil, err
	}
	s.loginLimit.Success(key)
	s.loginIPLimit.Success(ip)
	return s.createSession(ctx, id, name, ip, userAgent)
}

func (s *Service) consumeTOTP(ctx context.Context, adminID int64, code string) error {
	var enc []byte
	var last int64
	if err := s.db.QueryRowContext(ctx, "SELECT totp_secret_enc, last_totp_step FROM admins WHERE id = ?", adminID).
		Scan(&enc, &last); err != nil {
		return err
	}
	secret, err := s.cipher.Open(enc, purposeTOTP)
	if err != nil {
		return apperr.New(500, "TOTP_SECRET_UNREADABLE",
			"the stored TOTP secret cannot be decrypted with the current master key; run `aradgate-server reset-totp`").Wrap(err)
	}
	step, res := verifyTOTP(secret, code, s.now(), last)
	switch res {
	case totpInvalid:
		return errTOTPInvalid
	case totpReplayed:
		return errTOTPReplayed
	}
	r, err := s.db.ExecContext(ctx, "UPDATE admins SET last_totp_step = ? WHERE id = ? AND last_totp_step < ?", step, adminID, step)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errTOTPReplayed
	}
	return nil
}

func (s *Service) StepUp(ctx context.Context, actor *Actor, code string) error {
	if !actor.IsAdmin() {
		return apperr.New(403, "ADMIN_SESSION_REQUIRED", "this operation requires a Web administrator session")
	}
	if code == "" {
		return apperr.New(401, "TOTP_REQUIRED", "this operation requires a TOTP code")
	}
	key := fmt.Sprint(actor.AdminID)
	if wait := s.stepUpLimit.Attempt(key); wait > 0 {
		return apperr.RateLimited(wait)
	}
	if err := s.consumeTOTP(ctx, actor.AdminID, code); err != nil {
		return err
	}
	s.stepUpLimit.Success(key)
	return nil
}

func (s *Service) StepUpUnlessRecent(ctx context.Context, actor *Actor, code string) error {
	loggedIn := actor.ExpiresAt.Add(-SessionTTL)
	if actor.IsAdmin() && code == "" && s.now().Sub(loggedIn) < deviceCodeTTL {
		return nil
	}
	return s.StepUp(ctx, actor, code)
}

func (s *Service) createSession(ctx context.Context, adminID int64, name, ip, userAgent string) (string, *Actor, error) {
	now := s.now()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.UnixMilli()); err != nil {
		return "", nil, err
	}
	token, id := randomToken(), hex.EncodeToString(randomBytes(16))
	expires := now.Add(SessionTTL)
	if len(userAgent) > 256 {
		userAgent = strings.ToValidUTF8(userAgent[:256], "")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO sessions(id, admin_id, token_hash, ip, user_agent, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, adminID, hashToken(token), ip, userAgent, expires.UnixMilli(), now.UnixMilli()); err != nil {
		return "", nil, err
	}
	return token, adminActor(adminID, name, id, expires), nil
}

func adminActor(id int64, name, sessionID string, expires time.Time) *Actor {
	return &Actor{Type: ActorAdmin, Name: name, AdminID: id, Scopes: AllScopes(), ExpiresAt: expires.UTC(), sessionID: sessionID}
}

func (s *Service) AuthenticateSession(ctx context.Context, token string) (*Actor, error) {
	var adminID, expires int64
	var id, name string
	err := s.db.QueryRowContext(ctx, `SELECT s.id, s.admin_id, s.expires_at, a.username
		FROM sessions s JOIN admins a ON a.id = s.admin_id WHERE s.token_hash = ? AND s.expires_at > ?`,
		hashToken(token), s.now().UnixMilli()).Scan(&id, &adminID, &expires, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	if err != nil {
		return nil, err
	}
	return adminActor(adminID, name, id, time.UnixMilli(expires)), nil
}

func (s *Service) Logout(ctx context.Context, actor *Actor) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", actor.sessionID)
	return err
}

func (s *Service) ResetTOTP(ctx context.Context, username string) (secret, uri string, err error) {
	raw := randomBytes(totpSecretSize)
	var name string
	err = s.store.WithTx(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id, username FROM admins WHERE username = ?", username).Scan(&id, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return apperr.NotFound("no administrator named " + username)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE admins SET totp_secret_enc = ?, last_totp_step = 0 WHERE id = ?",
			s.cipher.Seal(raw, purposeTOTP), id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE admin_id = ?", id)
		return err
	})
	if err != nil {
		return "", "", err
	}
	return EncodeTOTPSecret(raw), OTPAuthURI(name, raw), nil
}
