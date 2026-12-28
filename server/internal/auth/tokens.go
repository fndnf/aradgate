package auth

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/aradgate/aradgate/internal/apperr"
)

const TokenPrefix = "ag_pat_"

const maxTokenDays = 3650

type Token struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Scopes     []string   `json:"scopes"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func nullTime(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func cleanLabel(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	return s
}

func ValidateTokenRequest(name string, scopes []string, expiresInDays int) (string, []string, error) {
	name = cleanLabel(name)
	if name == "" {
		return "", nil, apperr.BadRequest("token name is required")
	}
	scopes, err := normalizeScopes(scopes)
	if err != nil {
		return "", nil, err
	}
	if len(scopes) == 0 {
		return "", nil, apperr.New(400, "INVALID_SCOPE", "at least one scope is required")
	}
	if expiresInDays < 0 || expiresInDays > maxTokenDays {
		return "", nil, apperr.BadRequest("expires_in_days must be between 0 (never) and 3650")
	}
	return name, scopes, nil
}

func (s *Service) CreateToken(ctx context.Context, name string, scopes []string, expiresInDays int) (*Token, string, error) {
	return s.insertToken(ctx, s.db, name, scopes, expiresInDays)
}

func (s *Service) insertToken(ctx context.Context, ex execer, name string, scopes []string, expiresInDays int) (*Token, string, error) {
	name, scopes, err := ValidateTokenRequest(name, scopes, expiresInDays)
	if err != nil {
		return nil, "", err
	}
	plaintext := TokenPrefix + randomToken()
	now := s.now()
	t := &Token{ID: "tok_" + hex.EncodeToString(randomBytes(12)), Name: name, Scopes: scopes, Status: "active", CreatedAt: now.UTC()}
	var expires sql.NullInt64
	if expiresInDays > 0 {
		expires = sql.NullInt64{Int64: now.AddDate(0, 0, expiresInDays).UnixMilli(), Valid: true}
		t.ExpiresAt = nullTime(expires)
	}
	raw, err := json.Marshal(scopes)
	if err != nil {
		return nil, "", err
	}
	_, err = ex.ExecContext(ctx, `INSERT INTO api_tokens(id, name, token_hash, scopes_json, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, t.ID, t.Name, hashToken(plaintext), string(raw), expires, now.UnixMilli())
	if err != nil {
		return nil, "", err
	}
	return t, plaintext, nil
}

const tokenColumns = "id, name, scopes_json, expires_at, last_used_at, revoked_at, created_at"

func (s *Service) scanToken(row interface{ Scan(...any) error }) (*Token, error) {
	var t Token
	var scopes string
	var expires, used, revoked sql.NullInt64
	var created int64
	if err := row.Scan(&t.ID, &t.Name, &scopes, &expires, &used, &revoked, &created); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopes), &t.Scopes); err != nil {
		return nil, err
	}
	t.CreatedAt = time.UnixMilli(created).UTC()
	t.ExpiresAt, t.LastUsedAt, t.RevokedAt = nullTime(expires), nullTime(used), nullTime(revoked)
	switch {
	case t.RevokedAt != nil:
		t.Status = "revoked"
	case t.ExpiresAt != nil && !s.now().Before(*t.ExpiresAt):
		t.Status = "expired"
	default:
		t.Status = "active"
	}
	return &t, nil
}

func (s *Service) ListTokens(ctx context.Context) ([]*Token, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+tokenColumns+" FROM api_tokens ORDER BY created_at DESC, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Token{}
	for rows.Next() {
		t, err := s.scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) GetToken(ctx context.Context, id string) (*Token, error) {
	t, err := s.scanToken(s.db.QueryRowContext(ctx, "SELECT "+tokenColumns+" FROM api_tokens WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no such API token")
	}
	return t, err
}

func (s *Service) RevokeToken(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL", s.now().UnixMilli(), id)
	return err
}

func (s *Service) AuthenticateToken(ctx context.Context, plaintext string) (*Actor, error) {
	errInvalid := apperr.New(401, "INVALID_TOKEN", "the API token is invalid, expired or revoked")
	if !strings.HasPrefix(plaintext, TokenPrefix) {
		return nil, errInvalid
	}
	t, err := s.scanToken(s.db.QueryRowContext(ctx, "SELECT "+tokenColumns+" FROM api_tokens WHERE token_hash = ?", hashToken(plaintext)))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && t.Status != "active") {
		return nil, errInvalid
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= time.Minute {
		if _, err := s.db.ExecContext(ctx, "UPDATE api_tokens SET last_used_at = ? WHERE id = ?", now.UnixMilli(), t.ID); err != nil {
			return nil, err
		}
	}
	a := &Actor{Type: ActorAPIToken, Name: t.Name, TokenID: t.ID, Scopes: t.Scopes}
	if t.ExpiresAt != nil {
		a.ExpiresAt = *t.ExpiresAt
	}
	return a, nil
}
