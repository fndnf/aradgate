package api

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/cdk"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/ops"
	"github.com/aradgate/aradgate/internal/store/mysql"

	"github.com/DATA-DOG/go-sqlmock"
)

func (e *env) download(c *http.Client, path string, header ...string) (string, *http.Response) {
	e.t.Helper()
	resp := e.request(c, "GET", path, nil, header...)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b), resp
}

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func (e *gmEnv) useGameDB(t *testing.T) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil && !t.Failed() {
			t.Error(err)
		}
	})
	e.server.gateway = gateway.NewService(mysql.New(db), e.server.gateway.Keys())
	e.server.cdk = cdk.NewService(e.server.store, e.server.gateway, e.server.gm, time.Now)
	e.players = mock
}

func (e *gmEnv) expectPlayer() {
	e.players.ExpectQuery("SELECT UID, accountname, password").WithArgs("alice").
		WillReturnRows(rows(3, testUID, "alice", gateway.HashPassword("secret123")))
	e.players.ExpectQuery("member_punish_info").WithArgs(testUID).WillReturnError(sql.ErrNoRows)
}

func TestPVFProtection(t *testing.T) {
	e := newGMEnv(t)
	e.useGameDB(t)
	const base, plain = "/api/v1/ops/pvf/protection", "0123456789 the script"
	config := func() map[string]any { return e.call(anon, "GET", "/api/v1/gateway/config", nil, 200) }
	login := func() map[string]any {
		e.expectPlayer()
		e.players.ExpectExec("limit_create_character").WillReturnResult(sqlmock.NewResult(0, 1))
		return e.call(anon, "POST", "/api/v1/gateway/login", m{"username": "alice", "password": "secret123"}, 200)
	}

	c := config()
	if c["pvf_protection"] != "none" || c["pvf_expected_sha256"] != "" || c["pvf_expected_size"] != 0.0 || c["cdk_enabled"] != true || c["version"] != "1.1.0" {
		t.Fatalf("%v", c)
	}
	if st := e.call(e.admin, "GET", base, nil, 200); st["mode"] != "none" || st["has_key"] != false || st["key_fingerprint"] != "" || st["live_encrypted_sha256"] != "" || st["live_plain_sha256"] == "" {
		t.Fatalf("%v", st)
	}
	id := e.uploadPVF(plain)
	e.call(e.admin, "POST", "/api/v1/ops/pvf/versions/"+id+"/deploy", nil, 200)

	e.call(e.admin, "PUT", base, m{"mode": "rot13"}, 400)
	st := e.call(e.admin, "PUT", base, m{"mode": "verify"}, 200)
	if c = config(); st["has_key"] != false || c["pvf_protection"] != "verify" || c["pvf_expected_sha256"] != sum(plain) || c["pvf_expected_size"] != float64(len(plain)) {
		t.Fatalf("%v %v", st, c)
	}
	if res := login(); res["pvf_crypto"] != nil || res["rsa_token"] == "" || res["uid"] != float64(testUID) {
		t.Fatalf("%v", res)
	}

	st = e.call(e.admin, "PUT", base, m{"mode": "encrypt"}, 200)
	enc, _ := st["live_encrypted_sha256"].(string)
	if st["has_key"] != true || st["live_plain_sha256"] != sum(plain) || len(enc) != 64 || enc == sum(plain) || st["live_size_bytes"] != float64(len(plain)) {
		t.Fatalf("%v", st)
	}
	if c = config(); c["pvf_expected_sha256"] != enc || c["pvf_expected_size"] != float64(len(plain)) {
		t.Fatalf("%v", c)
	}
	crypto := login()["pvf_crypto"].(map[string]any)
	key := &ops.PVFKey{}
	k, _ := hex.DecodeString(crypto["key_hex"].(string))
	n, _ := hex.DecodeString(crypto["nonce_hex"].(string))
	if copy(key.Key[:], k) != 32 || copy(key.Nonce[:], n) != 12 || len(k) != 32 || len(n) != 12 || crypto["alg"] != "chacha20-rfc8439" || key.Fingerprint() != st["key_fingerprint"] {
		t.Fatalf("%v", crypto)
	}

	e.call(e.admin, "PUT", "/api/v1/ops/launcher/config", m{"hot_update_enabled": true}, 200)
	entry := obj(e.call(anon, "GET", "/api/v1/updates/manifest", nil, 200), "files", "0").(map[string]any)
	if entry["sha256"] != enc || entry["size"] != float64(len(plain)) {
		t.Fatalf("%v", entry)
	}
	for path, client := range map[string]*http.Client{"/api/v1/ops/pvf/export-encrypted": e.admin, entry["url"].(string): anon} {
		body, resp := e.download(client, path)
		if resp.StatusCode != 200 || sum(body) != enc || resp.Header.Get("ETag") != `"`+enc+`"` {
			t.Fatalf("%s: %d %v", path, resp.StatusCode, resp.Header)
		}
		if rest, resp := e.download(client, path, "Range", "bytes=5-", "If-Range", `"`+enc+`"`); resp.StatusCode != 206 || body[:5]+rest != body {
			t.Fatalf("%s: resume: %d", path, resp.StatusCode)
		}
		raw := []byte(body)
		if key.XORAt(raw, 0); string(raw) != plain {
			t.Fatalf("%s decrypts to %q", path, raw)
		}
	}
	if _, resp := e.download(e.admin, "/api/v1/ops/pvf/export-encrypted"); resp.Header.Get("Content-Disposition") != `attachment; filename="Script.pvf"` {
		t.Fatal(resp.Header)
	}
	if live, _ := os.ReadFile(e.cfg.GamePVFPath); string(live) != plain {
		t.Fatal("the live PVF was modified")
	}

	if got := e.call(e.admin, "POST", base+"/rotate-key", m{}, 400); got["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("%v", got)
	}
	next := e.call(e.admin, "POST", base+"/rotate-key", m{"confirm": true}, 200)
	if next["key_fingerprint"] == st["key_fingerprint"] || next["live_encrypted_sha256"] == enc || config()["pvf_expected_sha256"] != next["live_encrypted_sha256"] {
		t.Fatalf("%v", next)
	}
	log, _ := e.download(e.admin, "/api/v1/audit/logs/export")
	for _, action := range []string{`"pvf.protection"`, `"pvf.key_generate"`, `"pvf.rotate_key"`, `"pvf.export_encrypted"`} {
		if !strings.Contains(log, action) {
			t.Errorf("%s is not in the audit log", action)
		}
	}
	if strings.Contains(log, crypto["key_hex"].(string)) {
		t.Error("the key is in the audit log")
	}

	tok, _ := e.token("gm:write", "ops:launcher")
	for _, route := range []string{"GET " + base, "PUT " + base, "POST " + base + "/rotate-key", "GET /api/v1/ops/pvf/export-encrypted"} {
		method, path, _ := strings.Cut(route, " ")
		e.call(anon, method, path, m{}, 403, "Authorization", "Bearer "+tok)
	}
}

func TestPVFProtectionWithoutPVF(t *testing.T) {
	e := newEnv(t, nil)
	_ = os.WriteFile(filepath.Join(e.cfg.ClientBinsDir, "x"), nil, 0o600)
	e.setup()
	e.call(e.admin, "GET", "/api/v1/ops/pvf/export-encrypted", nil, 404)
	e.call(e.admin, "PUT", "/api/v1/ops/launcher/config", m{"pvf_protection": "encrypt"}, 200)
	if st := e.call(e.admin, "GET", "/api/v1/ops/pvf/protection", nil, 200); st["mode"] != "encrypt" || st["has_key"] != true || st["live_size_bytes"] != 0.0 {
		t.Fatalf("%v", st)
	}
	if c := e.call(anon, "GET", "/api/v1/gateway/config", nil, 200); c["pvf_protection"] != "encrypt" || c["pvf_expected_sha256"] != "" {
		t.Fatalf("%v", c)
	}
}

func TestCDKEndpoints(t *testing.T) {
	e := newGMEnv(t)
	e.useGameDB(t)
	created := e.api("POST", "/cdk/batches", m{
		"name": "开服礼包", "code_mode": "single_use", "count": 3,
		"reward": m{"gold": 500, "cera": 100, "items": []m{{"kind": "avatar", "item_id": 20001}}},
	}, 201)
	e.check(created, "3", "batch", "total_codes")
	e.check(created, "AG", "batch", "prefix")
	e.check(created, "CDK 礼包兑换", "batch", "reward", "mail_title")
	code := obj(created, "codes", "0").(string)
	e.check(e.api("POST", "/cdk/batches", m{"name": "x", "code_mode": "single_use", "reward": m{"items": []m{{"kind": "basic", "item_id": 20001}}}}, 400), "KIND_MISMATCH", "code")

	list := func(charge, mail error) {
		e.expectPlayer()
		e.query("FROM taiwan_cain.charac_info WHERE m_id = ? AND delete_flag = 0", testUID).WillReturnRows(rows(5, testCID, []byte("剑圣"), 60, 0, 17))
		e.expectAccount(true)
		e.query("SELECT cera", "18000001").WillReturnRows(rows(2, 10, nil))
		e.query("SELECT cera_point", "18000001").WillReturnRows(rows(1, 0))
		if charge != nil {
			e.exec("INSERT INTO taiwan_billing.cash_cera (").WillReturnError(charge)
			return
		}
		e.exec("INSERT INTO taiwan_billing.cash_cera (", "18000001", 100)
		e.query("SELECT cera", "18000001").WillReturnRows(rows(2, 110, nil))
		e.query("SELECT cera_point", "18000001").WillReturnRows(rows(1, 0))
		e.expectCharacter(true, false)
		if mail != nil {
			e.exec("INSERT INTO taiwan_cain_2nd.user_items").WillReturnError(mail)
			e.exec("UPDATE taiwan_billing.cash_cera SET cera = cera - ? WHERE account = ? AND cera >= ?", 100, "18000001", 100)
			return
		}
		e.exec("INSERT INTO taiwan_cain_2nd.user_items", testCID, 20001, "9999-12-31 23:59:59")
		e.exec("INSERT INTO taiwan_cain_2nd.letter", testCID, "CDK 礼包兑换", "感谢游玩，请查收您的兑换奖励。")
		e.exec("INSERT INTO taiwan_cain_2nd.postal")
		e.exec("INSERT INTO taiwan_cain_2nd.postal", "CDK 礼包兑换", testCID, 0, 0, 0, 0, 0, 500, "0000-00-00 00:00:00", 0, 0, 0, 1, 0, 0)
	}
	req := m{"username": "alice", "password": "secret123", "charac_no": 101, "code": strings.ToLower(code)}
	const redeem = "/api/v1/gateway/cdk/redeem"
	list(errors.New("disk full"), nil)
	e.check(e.call(anon, "POST", redeem, req, 503), "CDK_DELIVERY_FAILED", "code")
	list(nil, errors.New("disk full"))
	e.check(e.call(anon, "POST", redeem, req, 503), "CDK_DELIVERY_FAILED", "code")
	list(nil, nil)
	res := e.call(anon, "POST", redeem, req, 200)
	e.check(res, code, "code")
	e.check(res, "剑圣", "charac_name")
	e.check(res, "500", "reward", "gold")
	e.check(res, "true", "ok")

	req["charac_no"], req["code"] = 999, obj(created, "codes", "1")
	e.expectPlayer()
	e.query("FROM taiwan_cain.charac_info WHERE m_id = ?").WillReturnRows(rows(5, testCID, []byte("剑圣"), 60, 0, 17))
	e.check(e.call(anon, "POST", redeem, req, 400), "CHARACTER_INVALID", "code")

	entries := e.call(e.admin, "GET", "/api/v1/audit/logs?module=cdk&action=redeem", nil, 200)
	e.check(entries, "4", "meta", "total")
	e.check(entries, "player", "items", "0", "actor_type")
	e.check(entries, "alice", "items", "1", "actor_name")
	e.check(entries, "success", "items", "1", "status")
	history := e.api("GET", "/cdk/redemptions?uid=18000001&batch_id=1", nil, 200)
	e.check(history, "3", "meta", "total")
	e.check(history, "success", "items", "0", "status")
	e.check(history, "failed", "items", "1", "status")
	e.api("GET", "/cdk/redemptions?uid=x", nil, 400)

	e.players.ExpectQuery("SELECT UID, accountname").WillReturnRows(rows(3, testUID, "alice", gateway.HashPassword("secret123")))
	e.players.ExpectQuery("member_punish_info").WillReturnRows(rows(2, "2099-01-01 00:00:00", "cheating"))
	e.check(e.call(anon, "POST", "/api/v1/gateway/characters", req, 403), "ACCOUNT_BANNED", "code")
	e.players.ExpectQuery("SELECT UID, accountname").WillReturnRows(rows(3, testUID, "alice", "other"))
	e.check(e.call(anon, "POST", redeem, req, 401), "INVALID_CREDENTIALS", "code")
	e.expectPlayer()
	e.query("FROM taiwan_cain.charac_info WHERE m_id = ?").WillReturnRows(rows(5, testCID, []byte("剑圣"), 60, 0, 17))
	who := e.call(anon, "POST", "/api/v1/gateway/characters", req, 200)
	if got, _ := who["characters"].([]any); len(got) != 1 || len(who) != 3 {
		t.Fatalf("%v", who)
	}
	e.check(who, "map[charac_name:剑圣 charac_no:101 job:0 job_name:剑魂·一次觉醒 level:60]", "characters", "0")

	e.check(e.api("GET", "/cdk/batches", nil, 200), "1", "meta", "total")
	e.check(e.api("PATCH", "/cdk/batches/1", m{"enabled": false}, 200), "false", "enabled")
	e.api("PATCH", "/cdk/batches/1", m{"reward": m{}}, 400)
	more := e.api("POST", "/cdk/batches/1/codes/generate", m{"count": 2, "prefix": "VIP"}, 201)
	e.check(more, "2", "count")
	e.check(e.api("GET", "/cdk/batches/1/codes?status=active&q=vip", nil, 200), "2", "meta", "total")
	e.check(e.api("POST", "/cdk/codes/"+obj(more, "codes", "0").(string)+"/revoke", nil, 200), "revoked", "status")
	e.api("POST", "/cdk/codes/NOPE/revoke", nil, 404)
	txt, resp := e.download(e.admin, "/api/v1/gm/cdk/batches/1/codes/export")
	if strings.Count(txt, "\n") != 3 || strings.Contains(txt, code) || resp.Header.Get("Content-Disposition") != `attachment; filename="cdk-batch-1.txt"` {
		t.Fatalf("%q %v", txt, resp.Header)
	}
	if csv, _ := e.download(e.admin, "/api/v1/gm/cdk/batches/1/codes/export?format=csv&status=all"); strings.Count(csv, "\n") != 6 {
		t.Fatalf("%q", csv)
	}
	e.api("GET", "/cdk/batches/1/codes/export?format=pdf", nil, 400)
	e.api("GET", "/cdk/batches/9/codes/export", nil, 404)
	e.check(e.api("GET", "/cdk/batches/1", nil, 200), "1", "redemption_count")

	reader, _ := e.token("gm:read")
	bearer := []string{"Authorization", "Bearer " + reader}
	e.call(anon, "GET", "/api/v1/gm/cdk/batches", nil, 200, bearer...)
	for _, path := range []string{"/batches/1/codes", "/batches/1/codes/export"} {
		e.call(anon, "GET", "/api/v1/gm/cdk"+path, nil, 403, bearer...)
	}
	e.check(e.api("DELETE", "/cdk/batches/1", nil, 400), "CONFIRMATION_REQUIRED", "code")
	e.check(e.api("DELETE", "/cdk/batches/1", m{"confirm": true}, 200), "5", "deleted_codes")
	e.api("GET", "/cdk/batches/1", nil, 404)
}
