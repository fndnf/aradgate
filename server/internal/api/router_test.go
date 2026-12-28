package api

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/config"
)

const adminPassword = "a-long-admin-password"

type env struct {
	t      *testing.T
	cfg    config.Config
	server *Server
	http   *httptest.Server
	admin  *http.Client
	secret []byte
	offset atomic.Int64
}

func newEnv(t *testing.T, mutate func(*config.Config)) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, cfg: config.Config{
		PublicURL: "http://localhost:8080", DataDir: filepath.Join(dir, "data"), ClientBinsDir: filepath.Join(dir, "bins"),
		DockerHost: "http://127.0.0.1:1", DockerContainer: "dnf70", RestartMode: "exec", RestartCmd: "true",
		GamePVFPath: filepath.Join(dir, "Script.pvf"), MaxPVFBytes: 1 << 20,
		MySQLHost: "127.0.0.1", MySQLPort: 1, MySQLUser: "game",
	}}
	_ = os.Mkdir(e.cfg.ClientBinsDir, 0o700)
	if mutate != nil {
		mutate(&e.cfg)
	}
	s, err := newServer(e.cfg, func() time.Time { return time.Now().Add(time.Duration(e.offset.Load()) * time.Second) })
	if err != nil {
		t.Fatal(err)
	}
	e.server = s
	e.http = httptest.NewServer(s)
	jar, _ := cookiejar.New(nil)
	e.admin = &http.Client{Jar: jar}
	t.Cleanup(func() { s.StopStreams(); e.http.Close(); _ = s.Close() })
	return e
}

func (e *env) code() string {
	e.offset.Add(60)
	return auth.TOTPCode(e.secret, auth.TOTPStep(time.Now().Add(time.Duration(e.offset.Load())*time.Second)))
}

func (e *env) request(c *http.Client, method, path string, body any, header ...string) *http.Response {
	e.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		r = b
	case string:
		r = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.http.URL+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func (e *env) call(c *http.Client, method, path string, body any, status int, header ...string) map[string]any {
	e.t.Helper()
	resp := e.request(c, method, path, body, header...)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != status {
		e.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, status, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		e.t.Fatalf("%s %s: invalid JSON %q", method, path, raw)
	}
	return out
}

func (e *env) setup() {
	e.t.Helper()
	ch := e.call(e.admin, "POST", "/api/v1/auth/setup/begin", map[string]string{"username": "admin", "password": adminPassword}, 200)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(ch["totp_secret"].(string))
	if err != nil {
		e.t.Fatal(err)
	}
	e.secret = secret
	resp := e.request(e.admin, "POST", "/api/v1/auth/setup/verify", map[string]any{"setup_token": ch["setup_token"], "totp_code": e.code()})
	defer resp.Body.Close()
	if resp.StatusCode != 200 || len(resp.Cookies()) != 1 {
		e.t.Fatalf("setup/verify: %d", resp.StatusCode)
	}
	if c := resp.Cookies()[0]; c.Name != "aradgate_session" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		e.t.Fatalf("unsafe cookie %+v", c)
	}
}

func (e *env) token(scopes ...string) (plaintext, id string) {
	e.t.Helper()
	res := e.call(e.admin, "POST", "/api/v1/tokens", map[string]any{"name": "ci", "scopes": scopes, "totp_code": e.code()}, 201)
	return res["token"].(string), res["id"].(string)
}

var anon = &http.Client{}

func TestHealthAndPublicStatus(t *testing.T) {
	e := newEnv(t, nil)
	if e.call(anon, "GET", "/healthz", nil, 200)["status"] != "ok" {
		t.Fatal("unhealthy")
	}
	st := e.call(anon, "GET", "/api/v1/public/status", nil, 200)
	if st["name"] != "AradGate" || st["needs_setup"] != true {
		t.Fatalf("%v", st)
	}
	for _, p := range []string{"/api/v1/gateway/config", "/api/v1/auth/me", "/api/v1/ops/pvf/versions"} {
		if got := e.call(anon, "GET", p, nil, 403); got["code"] != "SETUP_REQUIRED" {
			t.Errorf("%s before setup: %v", p, got)
		}
	}
	e.setup()
	if e.call(anon, "GET", "/api/v1/public/status", nil, 200)["needs_setup"] != false {
		t.Fatal("still needs setup")
	}
	e.call(anon, "POST", "/api/v1/auth/setup/begin", map[string]string{"username": "evil", "password": adminPassword}, 409)
}

func TestSessionLoginLogout(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	if me := e.call(e.admin, "GET", "/api/v1/auth/me", nil, 200); me["username"] != "admin" || len(me["scopes"].([]any)) != 8 {
		t.Fatalf("%v", me)
	}
	e.call(e.admin, "POST", "/api/v1/auth/logout", nil, 200)
	e.call(e.admin, "GET", "/api/v1/auth/me", nil, 401)

	creds := map[string]string{"username": "admin", "password": adminPassword, "totp_code": e.code()}
	e.call(e.admin, "POST", "/api/v1/auth/login", creds, 200)
	e.call(e.admin, "GET", "/api/v1/auth/me", nil, 200)
	e.call(anon, "POST", "/api/v1/auth/login", creds, 401)
	creds["password"] = "wrong"
	for range 4 {
		e.call(anon, "POST", "/api/v1/auth/login", creds, 401)
	}
	creds["password"], creds["totp_code"] = adminPassword, e.code()
	resp := e.request(anon, "POST", "/api/v1/auth/login", creds)
	_ = resp.Body.Close()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("status %d after 5 failures", resp.StatusCode)
	}
}

func TestCrossOriginWritesRejected(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	const path = "/api/v1/ops/launcher/config"
	body := `{"server_name":"x"}`
	e.call(e.admin, "PUT", path, body, 403, "Origin", "http://evil.example")
	e.call(e.admin, "PUT", path, body, 403, "Sec-Fetch-Site", "same-site")
	e.call(e.admin, "PUT", path, body, 200, "Origin", e.http.URL)
	e.call(e.admin, "PUT", path, body, 200, "Sec-Fetch-Site", "same-origin", "Origin", "http://dev-proxy.example")
}

func TestScopedTokens(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	create := map[string]any{"name": "ci", "scopes": []string{"ops:pvf"}, "totp_code": "000000"}
	e.call(e.admin, "POST", "/api/v1/tokens", create, 401)
	delete(create, "totp_code")
	if got := e.call(e.admin, "POST", "/api/v1/tokens", create, 401); got["code"] != "TOTP_REQUIRED" {
		t.Fatalf("%v", got)
	}
	pvf, id := e.token("ops:pvf")
	manage, manageID := e.token("token:manage")
	bearer := func(tok string) []string { return []string{"Authorization", "Bearer " + tok} }

	if me := e.call(anon, "GET", "/api/v1/auth/me", nil, 200, bearer(pvf)...); me["type"] != "api_token" || me["name"] != "ci" {
		t.Fatalf("%v", me)
	}
	e.call(anon, "GET", "/api/v1/ops/pvf/versions", nil, 200, bearer(pvf)...)
	for _, route := range []string{"GET /api/v1/ops/channel/status", "GET /api/v1/ops/rsa", "PUT /api/v1/ops/launcher/config",
		"POST /api/v1/ops/launcher/build", "GET /api/v1/audit/logs", "DELETE /api/v1/audit/logs", "GET /api/v1/tokens",
		"POST /api/v1/tokens", "DELETE /api/v1/tokens/" + id, "GET /api/v1/cli-auth/inspect", "POST /api/v1/cli-auth/approve", "POST /api/v1/auth/logout"} {
		method, path, _ := strings.Cut(route, " ")
		e.call(anon, method, path, nil, 403, bearer(pvf)...)
		e.call(anon, method, path, nil, 401)
	}
	list := e.call(anon, "GET", "/api/v1/tokens", nil, 200, bearer(manage)...)
	if raw, _ := json.Marshal(list); len(list["tokens"].([]any)) != 2 || bytes.Contains(raw, []byte("ag_pat_")) {
		t.Fatalf("%s", raw)
	}
	e.call(anon, "POST", "/api/v1/tokens", create, 403, bearer(manage)...)

	e.call(e.admin, "GET", "/api/v1/auth/me", nil, 401, "Authorization", "Bearer ag_pat_bogus")

	e.call(e.admin, "DELETE", "/api/v1/tokens/"+id, nil, 401)
	e.call(e.admin, "DELETE", "/api/v1/tokens/"+id, nil, 200, "X-AradGate-TOTP", e.code())
	e.call(anon, "GET", "/api/v1/auth/me", nil, 401, bearer(pvf)...)
	e.call(e.admin, "DELETE", "/api/v1/tokens/"+manageID, map[string]string{"totp_code": e.code()}, 200)
	e.call(anon, "GET", "/api/v1/auth/me", nil, 401, bearer(manage)...)
}

func TestDeviceFlowOverHTTP(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	d := e.call(anon, "POST", "/api/v1/cli-auth/start", map[string]any{"device_name": "laptop", "requested_scopes": []string{"gm:read", "ops:pvf"}}, 200)
	if want := e.http.URL + "/cli-auth?code=" + d["user_code"].(string); d["verification_url"] != want {
		t.Fatalf("%v, want %s", d, want)
	}
	poll := map[string]any{"device_code": d["device_code"]}
	if p := e.call(anon, "POST", "/api/v1/cli-auth/poll", poll, 200); p["status"] != "pending" {
		t.Fatalf("%v", p)
	}
	inspect := "/api/v1/cli-auth/inspect?code=" + d["user_code"].(string)
	e.call(anon, "GET", inspect, nil, 401)
	if got := e.call(e.admin, "GET", inspect, nil, 200); got["device_name"] != "laptop" {
		t.Fatalf("%v", got)
	}
	approve := map[string]any{"user_code": d["user_code"], "approve": true, "scopes": []string{"ops:pvf"}, "expires_in_days": 30}
	e.call(anon, "POST", "/api/v1/cli-auth/approve", approve, 401)
	res := e.call(e.admin, "POST", "/api/v1/cli-auth/approve", approve, 200)
	if raw, _ := json.Marshal(res); bytes.Contains(raw, []byte("ag_pat_")) {
		t.Fatal("the browser received the CLI's token")
	}
	p := e.call(anon, "POST", "/api/v1/cli-auth/poll", poll, 200)
	if p["status"] != "approved" {
		t.Fatalf("%v", p)
	}
	h := []string{"Authorization", "Bearer " + p["token"].(string)}
	e.call(anon, "GET", "/api/v1/ops/pvf/versions", nil, 200, h...)
	e.call(anon, "GET", "/api/v1/ops/channel/status", nil, 403, h...)
	if p := e.call(anon, "POST", "/api/v1/cli-auth/poll", poll, 200); p["token"] != nil {
		t.Fatal("token delivered twice")
	}
}

func TestDeviceApprovalStepUp(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	start := func() map[string]any {
		d := e.call(anon, "POST", "/api/v1/cli-auth/start", map[string]any{"device_name": "laptop", "requested_scopes": []string{"gm:read"}}, 200)
		return map[string]any{"user_code": d["user_code"], "approve": true}
	}
	const path = "/api/v1/cli-auth/approve"
	e.call(e.admin, "POST", path, start(), 200)

	e.offset.Add(11 * 60)
	req := start()
	if got := e.call(e.admin, "POST", path, req, 401); got["code"] != "TOTP_REQUIRED" {
		t.Fatalf("%v", got)
	}
	req["totp_code"] = "000000"
	e.call(e.admin, "POST", path, req, 401)
	code := e.code()
	req["totp_code"] = code
	e.call(e.admin, "POST", path, req, 200)
	req = start()
	req["totp_code"] = code
	if got := e.call(e.admin, "POST", path, req, 401); got["code"] != "TOTP_REPLAYED" {
		t.Fatalf("%v", got)
	}
	req["approve"] = false
	delete(req, "totp_code")
	e.call(e.admin, "POST", path, req, 200)
	if n := len(e.call(e.admin, "GET", "/api/v1/tokens", nil, 200)["tokens"].([]any)); n != 2 {
		t.Fatalf("%d tokens, want 2", n)
	}
}

func (e *env) uploadPVF(content string) string {
	e.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	f, _ := w.CreateFormFile("file", "Script.pvf")
	_, _ = io.WriteString(f, content)
	_ = w.Close()
	return e.call(e.admin, "POST", "/api/v1/ops/pvf/versions", &buf, 201, "Content-Type", w.FormDataContentType())["id"].(string)
}

func TestPVFDeployRollbackAndHotUpdate(t *testing.T) {
	e := newEnv(t, nil)
	_ = os.WriteFile(e.cfg.GamePVFPath, []byte("original"), 0o644)
	e.setup()
	live := func() string { b, _ := os.ReadFile(e.cfg.GamePVFPath); return string(b) }
	v1 := e.uploadPVF("0123456789")
	base := "/api/v1/ops/pvf/versions/"

	dry := e.call(e.admin, "POST", base+v1+"/deploy", map[string]bool{"dry_run": true, "restart_channel": true}, 200)
	if dry["dry_run"] != true || dry["affected_count"] != 1.0 || live() != "original" {
		t.Fatalf("%v", dry)
	}
	res := e.call(e.admin, "POST", base+v1+"/deploy", map[string]bool{"restart_channel": true}, 200)
	if live() != "0123456789" || res["backup_created"] != true {
		t.Fatalf("%v", res)
	}
	if restart := res["restart"].(map[string]any); restart["ok"] != false || restart["code"] != "DOCKER_UNAVAILABLE" {
		t.Fatalf("%v", restart)
	}

	const file = "/api/v1/updates/files/Script.pvf"
	if m := e.call(anon, "GET", "/api/v1/updates/manifest", nil, 200); m["enabled"] != false || len(m["files"].([]any)) != 0 {
		t.Fatalf("hot update must be off by default: %v", m)
	}
	e.call(anon, "GET", file, nil, 404)
	e.call(e.admin, "PUT", "/api/v1/ops/launcher/config", map[string]bool{"hot_update_enabled": true}, 200)
	m := e.call(anon, "GET", "/api/v1/updates/manifest", nil, 200)
	entry := m["files"].([]any)[0].(map[string]any)
	if m["enabled"] != true || entry["url"] != file || entry["size_bytes"] != 10.0 {
		t.Fatalf("%v", m)
	}
	resp := e.request(anon, "GET", file, nil, "Range", "bytes=4-")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 206 || string(body) != "456789" || resp.Header.Get("Content-Range") != "bytes 4-9/10" {
		t.Fatalf("range: %d %q", resp.StatusCode, body)
	}
	for _, p := range []string{"..%2Faradgate.db", "..%2F..%2Fdata%2Fmaster.key", "%2Fetc%2Fhosts", "..%5Cmaster.key"} {
		e.call(anon, "GET", "/api/v1/updates/files/"+p, nil, 404)
	}

	e.call(e.admin, "POST", base+res["backup_version_id"].(string)+"/rollback", nil, 200)
	if live() != "original" {
		t.Fatal("rollback failed")
	}
	list := e.call(e.admin, "GET", "/api/v1/ops/pvf/versions", nil, 200)
	if list["live"].(map[string]any)["version_id"] != res["backup_version_id"] || len(list["versions"].([]any)) != 2 {
		t.Fatalf("%v", list)
	}
}

func TestLauncherBuildMatchesGatewayKey(t *testing.T) {
	e := newEnv(t, nil)
	_ = os.WriteFile(filepath.Join(e.cfg.ClientBinsDir, "aradgate-launcher-windows-amd64.exe"), []byte("MZ exe"), 0o600)
	e.setup()
	before := e.call(e.admin, "GET", "/api/v1/ops/rsa", nil, 200)["fingerprint"]
	e.call(e.admin, "PUT", "/api/v1/ops/rsa", `{}`, 400)
	after := e.call(e.admin, "PUT", "/api/v1/ops/rsa", `{"regenerate":true}`, 200)["fingerprint"]
	if before == after {
		t.Fatal("key not regenerated")
	}
	req := map[string]any{"arch": "amd64", "server_name": "S", "gateway_url": "http://gate.example.com", "include_publickey": true}
	resp := e.request(e.admin, "POST", "/api/v1/ops/launcher/build", req)
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("%d %s", resp.StatusCode, raw)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	resp = e.request(anon, "GET", "/api/v1/gateway/publickey", nil)
	want, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	got, err := fs.ReadFile(zr, "publickey.pem")
	if err != nil || !bytes.Equal(got, want) || !bytes.Contains(want, []byte("BEGIN PUBLIC KEY")) {
		t.Fatalf("publickey.pem in the package differs: %v", err)
	}
	if e.call(anon, "GET", "/api/v1/gateway/config", nil, 200)["publickey_fingerprint"] != after {
		t.Fatal("gateway config announces another key")
	}
	req["arch"] = "arm64"
	e.call(e.admin, "POST", "/api/v1/ops/launcher/build", req, 503)
}

func TestGatewayConfigGameHost(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	gameHost := func() any { return e.call(anon, "GET", "/api/v1/gateway/config", nil, 200)["game_host"] }
	if got := gameHost(); got != "" {
		t.Errorf("default game_host = %v", got)
	}
	const path = "/api/v1/ops/launcher/config"
	if c := e.call(e.admin, "PUT", path, `{"game_host":" game.example.com. "}`, 200); c["game_host"] != "game.example.com" {
		t.Errorf("%v", c)
	}
	e.call(e.admin, "PUT", path, `{"game_host":"http://game.example.com"}`, 400)
	if got := gameHost(); got != "game.example.com" {
		t.Errorf("game_host = %v", got)
	}
}

func TestGameDatabaseDown(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	st := e.call(e.admin, "GET", "/api/v1/ops/channel/status", nil, 200)
	if st["database"].(map[string]any)["connected"] != false || st["container"].(map[string]any)["available"] != false {
		t.Fatalf("%v", st)
	}
	creds := map[string]string{"username": "player1", "password": "secret123"}
	for _, p := range []string{"login", "register"} {
		if got := e.call(anon, "POST", "/api/v1/gateway/"+p, creds, 503); got["code"] != "GAME_DB_UNAVAILABLE" {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestChannelLogs(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		return append(binary.BigEndian.AppendUint32([]byte{stream, 0, 0, 0}, uint32(len(s))), s...)
	}
	release := make(chan struct{})
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/json") {
			_, _ = io.WriteString(w, `{"State":{"Running":true}}`)
			return
		}
		_, _ = w.Write(frame(1, "line "+r.URL.Query().Get("tail")+"\n"))
		if r.URL.Query().Get("follow") == "1" {
			w.(http.Flusher).Flush()
			<-release
			_, _ = w.Write(frame(2, "late\n"))
		}
	}))
	defer docker.Close()
	e := newEnv(t, func(c *config.Config) { c.DockerHost = docker.URL })
	e.setup()

	got := e.call(e.admin, "GET", "/api/v1/ops/channel/logs?tail=7", nil, 200)
	if s := fmt.Sprint(got["lines"]); s != "[map[line:line 7 stream:stdout]]" {
		t.Fatalf("%v", s)
	}
	e.call(e.admin, "GET", "/api/v1/ops/channel/logs?tail=x", nil, 400)

	resp := e.request(e.admin, "GET", "/api/v1/ops/channel/logs?follow=true&tail=7", nil)
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatal(ct)
	}
	br := bufio.NewReader(resp.Body)
	if l, _ := br.ReadString('\n'); l != "data: {\"stream\":\"stdout\",\"line\":\"line 7\"}\n" {
		t.Fatalf("%q", l)
	}
	close(release)
	rest, _ := io.ReadAll(br)
	if want := "\ndata: {\"stream\":\"stderr\",\"line\":\"late\"}\n\nevent: end\ndata: "; !strings.HasPrefix(string(rest), want) {
		t.Fatalf("%q", rest)
	}
}

func TestAuditEndpoints(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	tok, _ := e.token("ops:launcher")
	e.call(anon, "PUT", "/api/v1/ops/launcher/config", `{"server_name":"via token"}`, 200, "Authorization", "Bearer "+tok)
	got := e.call(e.admin, "GET", "/api/v1/audit/logs?module=ops", nil, 200)
	item := got["items"].([]any)[0].(map[string]any)
	if item["actor_type"] != "api_token" || item["actor_name"] != "ci" || item["action"] != "launcher.config" || item["status"] != "success" {
		t.Fatalf("%v", item)
	}
	if got["meta"].(map[string]any)["total"] != 1.0 {
		t.Fatalf("%v", got["meta"])
	}
	resp := e.request(e.admin, "GET", "/api/v1/audit/logs/export", nil)
	export, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if bytes.Contains(export, []byte(tok)) || bytes.Contains(export, []byte(adminPassword)) {
		t.Fatal("secrets in the audit log")
	}
	if got := e.call(e.admin, "DELETE", "/api/v1/audit/logs", nil, 400); got["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("%v", got)
	}
	e.call(e.admin, "DELETE", "/api/v1/audit/logs", `{"confirm":true}`, 200)
	got = e.call(e.admin, "GET", "/api/v1/audit/logs", nil, 200)
	if items := got["items"].([]any); len(items) != 1 || items[0].(map[string]any)["action"] != "clear" {
		t.Fatalf("clearing left no trace: %v", got)
	}
	res := e.call(e.admin, "POST", "/api/v1/audit/logs/import", bytes.NewReader(export), 200)
	if n := bytes.Count(export, []byte("\n")); res["imported"] != float64(n) {
		t.Fatalf("%v, exported %d", res, n)
	}
}

func TestAllContractRoutesAreWired(t *testing.T) {
	spec, err := os.ReadFile("../../../docs/openapi.yaml")
	if err != nil {
		t.Skip("docs/openapi.yaml is not available")
	}
	e := newEnv(t, nil)
	e.setup()
	params := regexp.MustCompile(`\{[^}]+\}`)
	path, n := "", 0
	for _, line := range strings.Split(string(spec), "\n") {
		if strings.HasPrefix(line, "  /") {
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
			continue
		}
		m := regexp.MustCompile(`^    (get|post|put|patch|delete):$`).FindStringSubmatch(line)
		if path == "" || m == nil {
			continue
		}
		n++
		resp := e.request(anon, strings.ToUpper(m[1]), params.ReplaceAllString(path, "1"), nil)
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == 405 || bytes.Contains(raw, []byte("no such API endpoint")) {
			t.Errorf("%s %s is not wired: %d %s", m[1], path, resp.StatusCode, raw)
		}
	}
	if n < 80 {
		t.Fatalf("parsed only %d operations", n)
	}
}

func TestSPAFallback(t *testing.T) {
	h := spaHandler(fstest.MapFS{
		"index.html": {Data: []byte("<html>app")}, "assets/app-1a2b.js": {Data: []byte("js")}, "embed.go": {Data: []byte("package")},
	})
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"/": {200, "<html>app"}, "/cli-auth?code=ABCD-1234": {200, "<html>app"}, "/ops/pvf": {200, "<html>app"}, "/index.html": {301, ""},
		"/assets/app-1a2b.js": {200, "js"}, "/assets/old.js": {404, ""}, "/embed.go": {404, ""}, "/assets": {200, "<html>app"},
	} {
		rec := httptest.NewRecorder()
		u, _ := url.Parse(path)
		h.ServeHTTP(rec, &http.Request{Method: "GET", URL: u, Header: http.Header{}})
		if rec.Code != want.status || (want.body != "" && rec.Body.String() != want.body) {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Body)
		}
	}
	e := newEnv(t, nil)
	resp := e.request(anon, "GET", "/cli-auth", nil)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Contains(body, []byte("<html")) || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("embedded UI: %d", resp.StatusCode)
	}
}

func TestClientIPIgnoresSpoofedHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.5:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.2")
	if got := clientIP(r, false); got != "203.0.113.5" {
		t.Errorf("untrusted: %s", got)
	}
	if got := clientIP(r, true); got != "198.51.100.2" {
		t.Errorf("trusted: %s", got)
	}
}

func TestPVFPlaintextDownload(t *testing.T) {
	e := newEnv(t, nil)
	e.setup()
	const base = "/api/v1/ops/pvf/versions/"
	if got := e.call(e.admin, "GET", base+"live/download", nil, 404); got["code"] != "PVF_NOT_FOUND" {
		t.Fatalf("%v", got)
	}
	const live, archived = "the live script", "an archived script"
	_ = os.WriteFile(e.cfg.GamePVFPath, []byte(live), 0o644)
	id := e.uploadPVF(archived)
	e.call(anon, "GET", base+"live/download", nil, 401)
	e.call(anon, "GET", base+id+"/download", nil, 401)
	reader, _ := e.token("gm:read")
	if got := e.call(anon, "GET", base+"live/download", nil, 403, "Authorization", "Bearer "+reader); got["code"] != "INSUFFICIENT_SCOPE" {
		t.Fatalf("%v", got)
	}
	tok, _ := e.token("ops:pvf")
	bearer := []string{"Authorization", "Bearer " + tok}

	for _, tc := range []struct{ id, content, filename string }{{"live", live, "Script.pvf"}, {id, archived, "Script-" + id + ".pvf"}} {
		path, etag := base+tc.id+"/download", `"`+sum(tc.content)+`"`
		for name, header := range map[string][]string{"session": nil, "token": bearer} {
			client := anon
			if header == nil {
				client = e.admin
			}
			body, resp := e.download(client, path, header...)
			if resp.StatusCode != 200 || body != tc.content || resp.ContentLength != int64(len(tc.content)) {
				t.Fatalf("%s %s: %d %q", name, tc.id, resp.StatusCode, body)
			}
			for k, want := range map[string]string{
				"ETag": etag, "Content-Type": "application/octet-stream", "Accept-Ranges": "bytes", "Cache-Control": "no-store",
				"Content-Disposition": `attachment; filename="` + tc.filename + `"`,
			} {
				if got := resp.Header.Get(k); got != want {
					t.Errorf("%s: %s = %q, want %q", tc.id, k, got, want)
				}
			}
		}
		body, resp := e.download(anon, path, append([]string{"Range", "bytes=4-", "If-Range", etag}, bearer...)...)
		if resp.StatusCode != 206 || body != tc.content[4:] || resp.Header.Get("ETag") != etag {
			t.Errorf("%s: range: %d %q %v", tc.id, resp.StatusCode, body, resp.Header)
		}
		if body, resp = e.download(anon, path, append([]string{"Range", "bytes=4-", "If-Range", `"stale"`}, bearer...)...); resp.StatusCode != 200 || body != tc.content {
			t.Errorf("%s: stale If-Range: %d %q", tc.id, resp.StatusCode, body)
		}
	}

	for _, bad := range []string{"20260101-000000-00000000", "..%2Fetc%2Fpasswd", "..%2F..%2Fmaster.key", "%2e%2e", "%2e%2e%2f" + id, "..%5C" + id, id + "%00"} {
		if got := e.call(e.admin, "GET", base+bad+"/download", nil, 404); got["code"] != "PVF_NOT_FOUND" {
			t.Errorf("%s: %v", bad, got)
		}
	}
	if body, resp := e.download(e.admin, base+"../etc/passwd/download"); resp.StatusCode != 404 {
		t.Errorf("%d %q", resp.StatusCode, body)
	}

	entries := func(status string) (out []map[string]any) {
		for _, it := range e.call(e.admin, "GET", "/api/v1/audit/logs?module=ops&page_size=100", nil, 200)["items"].([]any) {
			if entry := it.(map[string]any); entry["action"] == "pvf.download" && entry["status"] == status {
				out = append(out, entry)
			}
		}
		return out
	}
	ok := entries("success")
	if len(ok) != 8 || len(entries("failed")) != 8 {
		t.Fatalf("%d successful and %d failed downloads recorded", len(ok), len(entries("failed")))
	}
	last, _ := json.Marshal(ok[0])
	for _, want := range []string{`"target":"` + id + `"`, sum(archived), "size_bytes", "Script-" + id + ".pvf"} {
		if !bytes.Contains(bytes.ReplaceAll(last, []byte(`\"`), []byte(`"`)), []byte(want)) {
			t.Errorf("audit entry lacks %s: %s", want, last)
		}
	}
	resp := e.request(e.admin, "HEAD", base+"live/download", nil)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("ETag") != `"`+sum(live)+`"` || len(entries("success")) != len(ok) {
		t.Errorf("HEAD: %d %v", resp.StatusCode, resp.Header)
	}
}
