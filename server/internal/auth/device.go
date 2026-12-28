package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
)

const (
	deviceCodeTTL      = 10 * time.Minute
	devicePollInterval = 2
	purposeDeviceToken = "device-token:"
	userCodeAlphabet   = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
)

const (
	DevicePending  = "pending"
	DeviceApproved = "approved"
	DeviceDenied   = "denied"
	DeviceExpired  = "expired"
)

type DeviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type DeviceRequest struct {
	UserCode        string    `json:"user_code"`
	DeviceName      string    `json:"device_name"`
	RequestedScopes []string  `json:"requested_scopes"`
	AvailableScopes []string  `json:"available_scopes"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type DevicePoll struct {
	Status    string     `json:"status"`
	Interval  int        `json:"interval,omitempty"`
	Token     string     `json:"token,omitempty"`
	TokenID   string     `json:"token_id,omitempty"`
	Name      string     `json:"name,omitempty"`
	Scopes    []string   `json:"scopes,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func newUserCode() string {
	var b strings.Builder
	for i := range 8 {
		if i == 4 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(userCodeAlphabet))))
		if err != nil {
			panic(err)
		}
		b.WriteByte(userCodeAlphabet[n.Int64()])
	}
	return b.String()
}

func normalizeUserCode(code string) string {
	code = strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToUpper(code))
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

func (s *Service) StartDevice(ctx context.Context, deviceName string, scopes []string, baseURL, ip string) (*DeviceStart, error) {
	if wait := s.deviceLimit.Attempt(ip); wait > 0 {
		return nil, apperr.RateLimited(wait)
	}
	if len(scopes) == 0 {
		scopes = defaultDeviceScopes
	}
	scopes, err := normalizeScopes(scopes)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(scopes)
	if err != nil {
		return nil, err
	}
	deviceName = cleanLabel(deviceName)
	if deviceName == "" {
		deviceName = "aradgate CLI"
	}
	if err := s.purgeDevices(ctx); err != nil {
		return nil, err
	}
	now := s.now()
	out := &DeviceStart{DeviceCode: randomToken(), UserCode: newUserCode(), ExpiresIn: int(deviceCodeTTL.Seconds()), Interval: devicePollInterval}
	_, err = s.db.ExecContext(ctx, `INSERT INTO cli_device_codes(device_code, user_code, device_name, requested_scopes_json, status, expires_at, created_at)
		VALUES (?, ?, ?, ?, 'pending', ?, ?)`, hashToken(out.DeviceCode), out.UserCode, deviceName, string(raw),
		now.Add(deviceCodeTTL).UnixMilli(), now.UnixMilli())
	if err != nil {
		return nil, err
	}
	out.VerificationURL = strings.TrimRight(baseURL, "/") + "/cli-auth?code=" + out.UserCode
	return out, nil
}

func (s *Service) purgeDevices(ctx context.Context) error {
	now := s.now().UnixMilli()
	return s.store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE revoked_at IS NULL AND id IN
			(SELECT approved_token_id FROM cli_device_codes WHERE status = 'approved' AND expires_at <= ?)`, now, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM cli_device_codes WHERE expires_at <= ?", now)
		return err
	})
}

func (s *Service) PollDevice(ctx context.Context, deviceCode string) (*DevicePoll, error) {
	hash := hashToken(deviceCode)
	out := &DevicePoll{Status: DeviceExpired}
	var status string
	var expires int64
	err := s.db.QueryRowContext(ctx, "SELECT status, expires_at FROM cli_device_codes WHERE device_code = ?", hash).Scan(&status, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if expires <= s.now().UnixMilli() {
		return out, s.purgeDevices(ctx)
	}
	switch status {
	case DevicePending:
		return &DevicePoll{Status: DevicePending, Interval: devicePollInterval}, nil
	case DeviceDenied:
		return &DevicePoll{Status: DeviceDenied}, nil
	case DeviceApproved:
	default:
		return out, nil
	}
	err = s.store.WithTx(ctx, func(tx *sql.Tx) error {
		var enc []byte
		var tokenID string
		err := tx.QueryRowContext(ctx, `SELECT plaintext_token_enc, approved_token_id FROM cli_device_codes
			WHERE device_code = ? AND status = 'approved'`, hash).Scan(&enc, &tokenID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		plaintext, err := s.cipher.Open(enc, purposeDeviceToken+hash)
		if err != nil {
			return err
		}
		t, err := s.scanToken(tx.QueryRowContext(ctx, "SELECT "+tokenColumns+" FROM api_tokens WHERE id = ?", tokenID))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE cli_device_codes SET status = 'consumed', plaintext_token_enc = NULL WHERE device_code = ?", hash); err != nil {
			return err
		}
		if t.Status == "active" {
			out = &DevicePoll{Status: DeviceApproved, Token: string(plaintext), TokenID: t.ID, Name: t.Name, Scopes: t.Scopes, ExpiresAt: t.ExpiresAt}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

var errDeviceNotFound = apperr.New(404, "DEVICE_REQUEST_NOT_FOUND", "this confirmation code is unknown or has expired")

func (s *Service) InspectDevice(ctx context.Context, userCode string) (*DeviceRequest, error) {
	d := &DeviceRequest{AvailableScopes: AllScopes()}
	var scopes string
	var created, expires int64
	err := s.db.QueryRowContext(ctx, `SELECT user_code, device_name, requested_scopes_json, status, created_at, expires_at
		FROM cli_device_codes WHERE user_code = ? AND expires_at > ?`, normalizeUserCode(userCode), s.now().UnixMilli()).
		Scan(&d.UserCode, &d.DeviceName, &scopes, &d.Status, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errDeviceNotFound
	}
	if err != nil {
		return nil, err
	}
	if d.Status == "consumed" {
		d.Status = DeviceApproved
	}
	d.CreatedAt, d.ExpiresAt = time.UnixMilli(created).UTC(), time.UnixMilli(expires).UTC()
	return d, json.Unmarshal([]byte(scopes), &d.RequestedScopes)
}

type DeviceDecision struct {
	UserCode      string
	Approve       bool
	TokenName     string
	Scopes        []string
	ExpiresInDays int
}

func (s *Service) DecideDevice(ctx context.Context, d DeviceDecision) (*Token, error) {
	var token *Token
	err := s.store.WithTx(ctx, func(tx *sql.Tx) error {
		var hash, name, scopesJSON, status string
		err := tx.QueryRowContext(ctx, `SELECT device_code, device_name, requested_scopes_json, status FROM cli_device_codes
			WHERE user_code = ? AND expires_at > ?`, normalizeUserCode(d.UserCode), s.now().UnixMilli()).
			Scan(&hash, &name, &scopesJSON, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return errDeviceNotFound
		}
		if err != nil {
			return err
		}
		if status != DevicePending {
			return apperr.New(409, "DEVICE_REQUEST_DECIDED", "this request was already approved or denied")
		}
		if !d.Approve {
			_, err := tx.ExecContext(ctx, "UPDATE cli_device_codes SET status = 'denied' WHERE device_code = ?", hash)
			return err
		}
		scopes := d.Scopes
		if scopes == nil {
			if err := json.Unmarshal([]byte(scopesJSON), &scopes); err != nil {
				return err
			}
		}
		if cleanLabel(d.TokenName) != "" {
			name = d.TokenName
		}
		var plaintext string
		token, plaintext, err = s.insertToken(ctx, tx, name, scopes, d.ExpiresInDays)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE cli_device_codes SET status = 'approved', approved_token_id = ?, plaintext_token_enc = ?
			WHERE device_code = ?`, token.ID, s.cipher.Seal([]byte(plaintext), purposeDeviceToken+hash), hash)
		return err
	})
	if err != nil {
		return nil, err
	}
	return token, nil
}
