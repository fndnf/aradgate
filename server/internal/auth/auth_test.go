package auth

import (
	"bytes"
	"context"
	"encoding/base32"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) advance(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

const testPassword = "correct horse battery"

func newTestService(t *testing.T) (*Service, *clock) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cipher, err := NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}
	return NewService(store, cipher, c.now), c
}

func decodeSecret(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setupAdmin(t *testing.T, s *Service, c *clock) (secret []byte, actor *Actor) {
	t.Helper()
	ch, err := s.BeginSetup(context.Background(), "admin", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	secret = decodeSecret(t, ch.TOTPSecret)
	_, actor, err = s.VerifySetup(context.Background(), ch.SetupToken, TOTPCode(secret, TOTPStep(c.now())), "ip", "ua")
	if err != nil {
		t.Fatal(err)
	}
	c.advance(time.Minute)
	return secret, actor
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || apperr.Code(err) != code {
		t.Fatalf("got error %v, want %s", err, code)
	}
}

func TestMasterKey(t *testing.T) {
	dir := t.TempDir()
	key, err := LoadMasterKey("", dir)
	if err != nil || len(key) != 32 {
		t.Fatalf("%d bytes, %v", len(key), err)
	}
	info, _ := os.Stat(filepath.Join(dir, "master.key"))
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	if again, err := LoadMasterKey("", dir); err != nil || !bytes.Equal(key, again) {
		t.Fatalf("key not stable: %v", err)
	}
	for _, v := range []string{strings.Repeat("ab", 32), "q6urq6urq6urq6urq6urq6urq6urq6urq6urq6urq6s="} {
		if k, err := LoadMasterKey(v, dir); err != nil || !bytes.Equal(k, bytes.Repeat([]byte{0xab}, 32)) {
			t.Errorf("%s: %x %v", v, k, err)
		}
	}
	if _, err := LoadMasterKey("short", dir); err == nil {
		t.Error("weak key accepted")
	}
	_ = os.WriteFile(filepath.Join(dir, "master.key"), []byte("damaged"), 0o600)
	if _, err := LoadMasterKey("", dir); err == nil {
		t.Error("damaged key file accepted")
	}
}

func TestCipherBindsPurpose(t *testing.T) {
	c, _ := NewCipher(bytes.Repeat([]byte{1}, 32))
	sealed := c.Seal([]byte("data"), "a")
	if got, err := c.Open(sealed, "a"); err != nil || string(got) != "data" {
		t.Fatal(err)
	}
	if _, err := c.Open(sealed, "b"); err == nil {
		t.Error("opened with the wrong purpose")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := c.Open(sealed, "a"); err == nil {
		t.Error("tampering not detected")
	}
}

func TestPasswordHash(t *testing.T) {
	h := HashPassword(testPassword)
	if !strings.HasPrefix(h, "$argon2id$v=19$") || h == HashPassword(testPassword) {
		t.Fatalf("unexpected hash %s", h)
	}
	if ok, err := VerifyPassword(testPassword, h); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := VerifyPassword("other", h); ok {
		t.Fatal("wrong password accepted")
	}
	if _, err := VerifyPassword("x", "$argon2id$broken"); err == nil {
		t.Fatal("malformed hash accepted")
	}
}

func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for unix, want := range map[int64]string{59: "287082", 1111111109: "081804", 1234567890: "005924", 20000000000: "353130"} {
		if got := TOTPCode(secret, TOTPStep(time.Unix(unix, 0))); got != want {
			t.Errorf("t=%d: got %s want %s", unix, got, want)
		}
	}
}

func TestTOTPWindowAndReplay(t *testing.T) {
	secret, now := []byte("12345678901234567890"), time.Unix(1_900_000_000, 0)
	cur := TOTPStep(now)
	for d, want := range map[int64]totpResult{-2: totpInvalid, -1: totpOK, 0: totpOK, 1: totpOK, 2: totpInvalid} {
		if _, got := verifyTOTP(secret, TOTPCode(secret, cur+d), now, 0); got != want {
			t.Errorf("offset %d: got %v want %v", d, got, want)
		}
	}
	if _, got := verifyTOTP(secret, TOTPCode(secret, cur), now, cur); got != totpReplayed {
		t.Errorf("replay: got %v", got)
	}
	if _, got := verifyTOTP(secret, TOTPCode(secret, cur-1), now, cur); got != totpReplayed {
		t.Errorf("older code: got %v", got)
	}
}

func TestSetupFlow(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	if needs, err := s.NeedsSetup(ctx); err != nil || !needs {
		t.Fatal(needs, err)
	}
	_, err := s.BeginSetup(ctx, "admin", "short")
	wantCode(t, err, "WEAK_PASSWORD")
	a, err := s.BeginSetup(ctx, "admin", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.BeginSetup(ctx, "intruder", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if want := "otpauth://totp/AradGate:admin?secret=" + a.TOTPSecret + "&issuer=AradGate"; !strings.HasPrefix(a.OTPAuthURI, want) {
		t.Errorf("uri %s", a.OTPAuthURI)
	}
	_, _, err = s.VerifySetup(ctx, a.SetupToken, "000000", "", "")
	wantCode(t, err, "TOTP_INVALID")
	if needs, _ := s.NeedsSetup(ctx); !needs {
		t.Fatal("setup finished without a valid code")
	}
	secret := decodeSecret(t, a.TOTPSecret)
	token, _, err := s.VerifySetup(ctx, a.SetupToken, TOTPCode(secret, TOTPStep(c.now())), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if actor, err := s.AuthenticateSession(ctx, token); err != nil || actor.Name != "admin" || len(actor.Scopes) != len(allScopes) {
		t.Fatal(actor, err)
	}
	_, _, err = s.VerifySetup(ctx, b.SetupToken, TOTPCode(decodeSecret(t, b.TOTPSecret), TOTPStep(c.now())), "", "")
	wantCode(t, err, "SETUP_TOKEN_INVALID")
	_, err = s.BeginSetup(ctx, "other", testPassword)
	wantCode(t, err, "ALREADY_INITIALIZED")

	var enc []byte
	if err := s.db.QueryRow("SELECT totp_secret_enc FROM admins").Scan(&enc); err != nil || bytes.Contains(enc, secret) {
		t.Fatal("TOTP secret stored in the clear", err)
	}
}

func TestLoginRequiresAllFactorsAndRejectsReplay(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	secret, _ := setupAdmin(t, s, c)
	code := TOTPCode(secret, TOTPStep(c.now()))

	_, _, err := s.Login(ctx, "admin", "wrong password", code, "ip", "")
	wantCode(t, err, "INVALID_CREDENTIALS")
	_, _, err = s.Login(ctx, "admin", testPassword, "", "ip", "")
	wantCode(t, err, "INVALID_CREDENTIALS")
	_, _, err = s.Login(ctx, "nobody", testPassword, code, "ip", "")
	wantCode(t, err, "INVALID_CREDENTIALS")
	token, _, err := s.Login(ctx, "ADMIN", testPassword, code, "ip", "")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Login(ctx, "admin", testPassword, code, "ip", "")
	wantCode(t, err, "INVALID_CREDENTIALS")

	actor, err := s.AuthenticateSession(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Logout(ctx, actor); err != nil {
		t.Fatal(err)
	}
	_, err = s.AuthenticateSession(ctx, token)
	wantCode(t, err, "UNAUTHENTICATED")

	c.advance(time.Minute)
	token, _, err = s.Login(ctx, "admin", testPassword, TOTPCode(secret, TOTPStep(c.now())), "ip", "")
	if err != nil {
		t.Fatal(err)
	}
	c.advance(SessionTTL)
	_, err = s.AuthenticateSession(ctx, token)
	wantCode(t, err, "UNAUTHENTICATED")
}

func TestConcurrentTOTPUseSucceedsOnce(t *testing.T) {
	s, c := newTestService(t)
	secret, actor := setupAdmin(t, s, c)
	s.stepUpLimit.Max = 100
	code := TOTPCode(secret, TOTPStep(c.now()))
	var wg sync.WaitGroup
	var ok sync.Map
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.StepUp(context.Background(), actor, code) == nil {
				ok.Store(i, true)
			}
		}()
	}
	wg.Wait()
	n := 0
	ok.Range(func(_, _ any) bool { n++; return true })
	if n != 1 {
		t.Fatalf("one code was accepted %d times", n)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	secret, _ := setupAdmin(t, s, c)
	good := func() string { return TOTPCode(secret, TOTPStep(c.now())) }
	for range 5 {
		_, _, err := s.Login(ctx, "admin", "wrong password", good(), "ip", "")
		wantCode(t, err, "INVALID_CREDENTIALS")
	}
	_, _, err := s.Login(ctx, "admin", testPassword, good(), "ip", "")
	wantCode(t, err, "RATE_LIMITED")
	if _, _, err := s.Login(ctx, "admin", testPassword, good(), "ip2", ""); err != nil {
		t.Fatal(err)
	}
	c.advance(15*time.Minute + time.Second)
	if _, _, err := s.Login(ctx, "admin", testPassword, good(), "ip", ""); err != nil {
		t.Fatalf("still locked: %v", err)
	}
}

func TestLimiterBacksOffExponentially(t *testing.T) {
	c := &clock{t: time.Unix(1_900_000_000, 0)}
	l := NewLimiter(5, 15*time.Minute, c.now)
	for _, want := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour} {
		for range 5 {
			if l.Attempt("k") != 0 {
				t.Fatal("locked too early")
			}
		}
		if got := l.Attempt("k"); got != want {
			t.Fatalf("lock %v, want %v", got, want)
		}
		c.advance(want)
	}
}

func TestResetTOTP(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	old, _ := setupAdmin(t, s, c)
	token, _, err := s.Login(ctx, "admin", testPassword, TOTPCode(old, TOTPStep(c.now())), "ip", "")
	if err != nil {
		t.Fatal(err)
	}
	secret, uri, err := s.ResetTOTP(ctx, "admin")
	if err != nil || !strings.Contains(uri, secret) {
		t.Fatal(uri, err)
	}
	_, err = s.AuthenticateSession(ctx, token)
	wantCode(t, err, "UNAUTHENTICATED")
	c.advance(time.Minute)
	_, _, err = s.Login(ctx, "admin", testPassword, TOTPCode(old, TOTPStep(c.now())), "ip", "")
	wantCode(t, err, "INVALID_CREDENTIALS")
	if _, _, err := s.Login(ctx, "admin", testPassword, TOTPCode(decodeSecret(t, secret), TOTPStep(c.now())), "ip", ""); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.ResetTOTP(ctx, "nobody")
	wantCode(t, err, "NOT_FOUND")
}

func TestTokenLifecycle(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	_, _, err := s.CreateToken(ctx, "ci", []string{"root"}, 0)
	wantCode(t, err, "INVALID_SCOPE")
	_, _, err = s.CreateToken(ctx, "ci", nil, 0)
	wantCode(t, err, "INVALID_SCOPE")
	tok, plain, err := s.CreateToken(ctx, "ci", []string{ScopeOpsPVF, ScopeGMRead, ScopeOpsPVF}, 30)
	if err != nil || !strings.HasPrefix(plain, "ag_pat_") {
		t.Fatal(plain, err)
	}
	var leaked int
	if err := s.db.QueryRow("SELECT count(*) FROM api_tokens WHERE token_hash = ? OR token_hash LIKE 'ag_pat_%'", plain).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("plaintext stored", err)
	}
	a, err := s.AuthenticateToken(ctx, plain)
	if err != nil || a.IsAdmin() || !slices.Equal(a.Scopes, []string{ScopeGMRead, ScopeOpsPVF}) {
		t.Fatal(a, err)
	}
	if !a.HasAny(ScopeOpsPVF) || a.HasAny(ScopeGMWrite) {
		t.Fatal("wrong scope evaluation")
	}
	wantCode(t, s.StepUp(ctx, a, "123456"), "ADMIN_SESSION_REQUIRED")
	if got, _ := s.GetToken(ctx, tok.ID); got.LastUsedAt == nil {
		t.Error("last_used_at not recorded")
	}
	if err := s.RevokeToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.AuthenticateToken(ctx, plain)
	wantCode(t, err, "INVALID_TOKEN")

	_, plain, _ = s.CreateToken(ctx, "short", []string{ScopeGMRead}, 1)
	c.advance(24*time.Hour + time.Second)
	_, err = s.AuthenticateToken(ctx, plain)
	wantCode(t, err, "INVALID_TOKEN")
}

func TestDeviceFlow(t *testing.T) {
	s, c := newTestService(t)
	ctx := context.Background()
	start := func() *DeviceStart {
		t.Helper()
		d, err := s.StartDevice(ctx, "lap\ntop", []string{ScopeGMRead, ScopeOpsPVF}, "http://gate.example.com/", "ip")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	poll := func(d *DeviceStart, want string) *DevicePoll {
		t.Helper()
		p, err := s.PollDevice(ctx, d.DeviceCode)
		if err != nil || p.Status != want {
			t.Fatalf("poll = %+v, %v; want %s", p, err, want)
		}
		return p
	}

	d := start()
	if d.VerificationURL != "http://gate.example.com/cli-auth?code="+d.UserCode || len(d.UserCode) != 9 {
		t.Fatalf("%+v", d)
	}
	poll(d, DevicePending)
	req, err := s.InspectDevice(ctx, strings.ToLower(strings.ReplaceAll(d.UserCode, "-", "")))
	if err != nil || req.DeviceName != "laptop" || req.Status != DevicePending || !slices.Equal(req.RequestedScopes, []string{ScopeGMRead, ScopeOpsPVF}) {
		t.Fatal(req, err)
	}
	tok, err := s.DecideDevice(ctx, DeviceDecision{UserCode: d.UserCode, Approve: true, Scopes: []string{ScopeGMRead}, ExpiresInDays: 30})
	if err != nil || tok.ExpiresAt == nil {
		t.Fatal(tok, err)
	}
	_, err = s.DecideDevice(ctx, DeviceDecision{UserCode: d.UserCode, Approve: true})
	wantCode(t, err, "DEVICE_REQUEST_DECIDED")
	var enc []byte
	if err := s.db.QueryRow("SELECT plaintext_token_enc FROM cli_device_codes").Scan(&enc); err != nil || bytes.Contains(enc, []byte(TokenPrefix)) {
		t.Fatal("token kept in the clear", err)
	}
	p := poll(d, DeviceApproved)
	a, err := s.AuthenticateToken(ctx, p.Token)
	if err != nil || !slices.Equal(a.Scopes, []string{ScopeGMRead}) {
		t.Fatal(a, err)
	}
	if again := poll(d, DeviceExpired); again.Token != "" {
		t.Fatal("token delivered twice")
	}

	d = start()
	if tok, err := s.DecideDevice(ctx, DeviceDecision{UserCode: d.UserCode}); err != nil || tok != nil {
		t.Fatal(tok, err)
	}
	poll(d, DeviceDenied)

	d = start()
	tok, err = s.DecideDevice(ctx, DeviceDecision{UserCode: d.UserCode, Approve: true})
	if err != nil {
		t.Fatal(err)
	}
	c.advance(deviceCodeTTL)
	poll(d, DeviceExpired)
	if got, _ := s.GetToken(ctx, tok.ID); got.Status != "revoked" {
		t.Fatalf("uncollected token is still %s", got.Status)
	}
	_, err = s.InspectDevice(ctx, d.UserCode)
	wantCode(t, err, "DEVICE_REQUEST_NOT_FOUND")
	poll(&DeviceStart{DeviceCode: "unknown"}, DeviceExpired)
}
