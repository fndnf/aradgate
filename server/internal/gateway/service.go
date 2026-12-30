package gateway

import (
	"context"
	"crypto/md5"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

const (
	firstUID         = 18000001
	useAutoIncrement = 0
)

const (
	queryTimeout            = 15 * time.Second
	registerLock            = "aradgate_register"
	registerLockWaitSeconds = 10
)

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,20}$`)
	passwordPattern = regexp.MustCompile(`^[\x21-\x7e]{6,32}$`)
	qqPattern       = regexp.MustCompile(`^[0-9]{0,15}$`)

	errUserExists     = apperr.New(409, "USERNAME_EXISTS", "this account name is already taken")
	errBadCredentials = apperr.New(401, "INVALID_CREDENTIALS", "wrong account name or password")
)

type Service struct {
	db      *sql.DB
	keys    *KeyStore
	limiter *auth.Limiter
}

func NewService(store *mysql.Store, keys *KeyStore) *Service {
	return &Service{db: store.DB(), keys: keys, limiter: auth.NewLimiter(10, 5*time.Minute, time.Now)}
}

func (s *Service) Keys() *KeyStore { return s.keys }

// The game server reads d_taiwan.accounts.password as unsalted MD5.
func HashPassword(password string) string {
	sum := md5.Sum([]byte(password))
	return hex.EncodeToString(sum[:])
}

func CheckNewPassword(password string) error {
	if !passwordPattern.MatchString(password) {
		return apperr.New(400, "INVALID_PASSWORD", "password must be 6-32 printable ASCII characters without spaces")
	}
	return nil
}

// The game server looks an account up by member_info.user_id, which must hold the UID as
// text: with anything else, such as the account name, it disconnects the player at login.
var accountTables = []struct{ insert, table, key string }{
	{"INSERT INTO d_taiwan.limit_create_character (m_id, count) VALUES (?, 0)", "d_taiwan.limit_create_character", "m_id"},
	{"INSERT INTO d_taiwan.member_info (m_id, user_id) VALUES (?, ?)", "d_taiwan.member_info", "m_id"},
	{"INSERT INTO d_taiwan.member_join_info (m_id) VALUES (?)", "d_taiwan.member_join_info", "m_id"},
	{"INSERT INTO d_taiwan.member_miles (m_id) VALUES (?)", "d_taiwan.member_miles", "m_id"},
	{"INSERT INTO d_taiwan.member_white_account (m_id) VALUES (?)", "d_taiwan.member_white_account", "m_id"},
	{"INSERT INTO taiwan_login.member_login (m_id) VALUES (?)", "taiwan_login.member_login", "m_id"},
	{"INSERT INTO taiwan_billing.cash_cera (account, cera, reg_date, mod_date) VALUES (?, 0, NOW(), NOW())", "taiwan_billing.cash_cera", "account"},
	{"INSERT INTO taiwan_billing.cash_cera_point (account, cera_point, reg_date, mod_date) VALUES (?, 0, NOW(), NOW())", "taiwan_billing.cash_cera_point", "account"},
}

func (s *Service) Register(ctx context.Context, username, password, qq string) (int64, error) {
	if !usernamePattern.MatchString(username) {
		return 0, apperr.New(400, "INVALID_USERNAME", "account name must be 3-20 letters, digits or underscores")
	}
	if err := CheckNewPassword(password); err != nil {
		return 0, err
	}
	if !qqPattern.MatchString(qq) {
		return 0, apperr.BadRequest("qq must contain digits only")
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout+registerLockWaitSeconds*time.Second)
	defer cancel()
	uid, err := s.register(ctx, username, password, qq)
	if err != nil {
		return 0, mysql.ClassifyError(err)
	}
	return uid, nil
}

func (s *Service) register(ctx context.Context, username, password, qq string) (uid int64, err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	// Some server builds have no unique key on accountname and no AUTO_INCREMENT UID.
	var locked sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK(?, ?)", registerLock, registerLockWaitSeconds).Scan(&locked); err != nil {
		return 0, err
	}
	if locked.Int64 != 1 {
		return 0, apperr.New(503, "REGISTRATION_BUSY", "registration is busy, try again")
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(ctx, "SELECT RELEASE_LOCK(?)", registerLock)
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	inserted := 0
	defer func() {
		if err == nil {
			return
		}
		_ = tx.Rollback()
		if uid != 0 {
			undoRegister(context.WithoutCancel(ctx), conn, uid, username, inserted)
		}
	}()

	var exists int
	switch err := tx.QueryRowContext(ctx, "SELECT 1 FROM d_taiwan.accounts WHERE accountname = ? LIMIT 1", username).Scan(&exists); {
	case err == nil:
		return 0, errUserExists
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}

	next, err := nextUID(ctx, tx)
	if err != nil {
		return 0, err
	}
	hash := HashPassword(password)
	if next != useAutoIncrement {
		if _, err := tx.ExecContext(ctx, "INSERT INTO d_taiwan.accounts (UID, accountname, password, qq) VALUES (?, ?, ?, ?)", next, username, hash, qq); err != nil {
			return 0, accountInsertError(err)
		}
		uid = next
	} else {
		res, err := tx.ExecContext(ctx, "INSERT INTO d_taiwan.accounts (accountname, password, qq) VALUES (?, ?, ?)", username, hash, qq)
		if err != nil {
			return 0, accountInsertError(err)
		}
		if uid, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	}
	if uid <= 0 || uid > math.MaxUint32 {
		return uid, fmt.Errorf("allocated UID %d does not fit the login token", uid)
	}
	for _, t := range accountTables {
		args := []any{uid}
		if strings.Count(t.insert, "?") == 2 {
			args = append(args, strconv.FormatInt(uid, 10))
		}
		if _, err := tx.ExecContext(ctx, t.insert, args...); err != nil {
			return uid, fmt.Errorf("initialize %s: %w", t.table, err)
		}
		inserted++
	}
	return uid, tx.Commit()
}

func accountInsertError(err error) error {
	if mysql.IsDuplicate(err) {
		return errUserExists
	}
	return err
}

func nextUID(ctx context.Context, tx *sql.Tx) (int64, error) {
	var maxUID sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT MAX(UID) FROM d_taiwan.accounts").Scan(&maxUID); err != nil {
		return 0, err
	}
	if !maxUID.Valid {
		return firstUID, nil
	}
	var auto int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = 'd_taiwan' AND TABLE_NAME = 'accounts' AND COLUMN_NAME = 'UID' AND EXTRA LIKE '%auto_increment%'`).Scan(&auto); err != nil {
		return 0, err
	}
	if auto > 0 {
		return useAutoIncrement, nil
	}
	return maxUID.Int64 + 1, nil
}

// Stock DNF schemas contain MyISAM tables, which ignore ROLLBACK.
func undoRegister(ctx context.Context, conn *sql.Conn, uid int64, username string, n int) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var owner string
	err := conn.QueryRowContext(ctx, "SELECT accountname FROM d_taiwan.accounts WHERE UID = ?", uid).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) || err == nil && owner != username {
		return
	}
	for _, t := range accountTables[:n] {
		if _, err := conn.ExecContext(ctx, "DELETE FROM "+t.table+" WHERE "+t.key+" = ?", uid); err != nil {
			log.Printf("gateway: undo registration of UID %d in %s: %v", uid, t.table, err)
		}
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM d_taiwan.accounts WHERE UID = ? AND accountname = ?", uid, username); err != nil {
		log.Printf("gateway: undo registration of UID %d: %v", uid, err)
	}
}

type LoginResult struct {
	UID                  int64  `json:"uid"`
	Username             string `json:"username"`
	RSAToken             string `json:"rsa_token"`
	PublicKeyFingerprint string `json:"publickey_fingerprint"`
}

func (s *Service) Login(ctx context.Context, username, password, ip string) (*LoginResult, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	res, err := s.login(ctx, username, password, ip)
	return res, mysql.ClassifyError(err)
}

func (s *Service) login(ctx context.Context, username, password, ip string) (*LoginResult, error) {
	p, err := s.player(ctx, username, password, ip)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE d_taiwan.limit_create_character SET count = 0 WHERE m_id = ?", p.UID); err != nil {
		return nil, err
	}
	token, err := s.keys.Sign(uint32(p.UID))
	if err != nil {
		return nil, err
	}
	return &LoginResult{UID: p.UID, Username: p.Username, RSAToken: token, PublicKeyFingerprint: s.keys.Info().Fingerprint}, nil
}

type Player struct {
	UID      int64
	Username string
}

func (s *Service) Authenticate(ctx context.Context, username, password, ip string) (*Player, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	p, err := s.player(ctx, username, password, ip)
	return p, mysql.ClassifyError(err)
}

func (s *Service) player(ctx context.Context, username, password, ip string) (*Player, error) {
	uid, name, err := s.authenticate(ctx, username, password, ip)
	if err != nil {
		return nil, err
	}
	var until, reason sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT CAST(end_time AS CHAR), reason FROM d_taiwan.member_punish_info
		WHERE m_id = ? AND apply_flag > 0 AND end_time > NOW() ORDER BY end_time DESC LIMIT 1`, uid).Scan(&until, &reason)
	if err == nil {
		return nil, apperr.New(403, "ACCOUNT_BANNED", "this account is banned").
			With(map[string]any{"end_time": until.String, "reason": strings.ToValidUTF8(reason.String, "?")})
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return &Player{UID: uid, Username: name}, nil
}

func (s *Service) authenticate(ctx context.Context, username, password, ip string) (int64, string, error) {
	if username == "" || len(username) > 64 || password == "" || len(password) > 128 {
		return 0, "", errBadCredentials
	}
	key := ip + "|" + strings.ToLower(username)
	if wait := s.limiter.Attempt(key); wait > 0 {
		return 0, "", apperr.RateLimited(wait)
	}
	var uid int64
	var name, stored string
	err := s.db.QueryRowContext(ctx, "SELECT UID, accountname, password FROM d_taiwan.accounts WHERE accountname = ? LIMIT 1", username).
		Scan(&uid, &name, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", errBadCredentials
	}
	if err != nil {
		s.limiter.Success(key)
		return 0, "", err
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(stored)), []byte(HashPassword(password))) != 1 {
		return 0, "", errBadCredentials
	}
	if uid <= 0 || uid > math.MaxUint32 {
		return 0, "", fmt.Errorf("account UID %d does not fit the login token", uid)
	}
	s.limiter.Success(key)
	return uid, name, nil
}

func (s *Service) ChangePassword(ctx context.Context, username, oldPassword, newPassword, ip string) error {
	if err := CheckNewPassword(newPassword); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	uid, _, err := s.authenticate(ctx, username, oldPassword, ip)
	if err != nil {
		return mysql.ClassifyError(err)
	}
	_, err = s.db.ExecContext(ctx, "UPDATE d_taiwan.accounts SET password = ? WHERE UID = ?", HashPassword(newPassword), uid)
	return mysql.ClassifyError(err)
}
