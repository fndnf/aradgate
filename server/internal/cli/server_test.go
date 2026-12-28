package cli

import (
	"archive/zip"
	"bytes"
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/api"
	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/config"
)

func TestAgainstRealServer(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		PublicURL: "http://localhost:8080", DataDir: filepath.Join(dir, "data"), ClientBinsDir: filepath.Join(dir, "bins"),
		DockerHost: "http://127.0.0.1:1", DockerContainer: "dnf70", RestartMode: "exec", RestartCmd: "true",
		GamePVFPath: filepath.Join(dir, "Script.pvf"), MaxPVFBytes: 64 << 20,
		MySQLHost: "127.0.0.1", MySQLPort: 1, MySQLUser: "game",
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(cfg.GamePVFPath, "original pvf")
	write(filepath.Join(cfg.ClientBinsDir, "aradgate-launcher-windows-amd64.exe"), "MZ launcher")
	server, err := api.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server)
	t.Cleanup(func() { server.StopStreams(); srv.Close(); _ = server.Close() })

	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	post := func(path string, body map[string]any) map[string]any {
		t.Helper()
		resp, err := browser.Post(srv.URL+path, "application/json", strings.NewReader(compact(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %d %v %v", path, resp.StatusCode, out, err)
		}
		return out
	}
	h := newHarness(t)
	if _, stderr := h.run(ExitError, "login", srv.URL); !strings.Contains(stderr, "administrator account") {
		t.Errorf("login before setup: %q", stderr)
	}
	setup := post("/api/v1/auth/setup/begin", map[string]any{"username": "admin", "password": "a-long-admin-password"})
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(setup["totp_secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	post("/api/v1/auth/setup/verify", map[string]any{"setup_token": setup["setup_token"], "totp_code": auth.TOTPCode(secret, auth.TOTPStep(time.Now()))})

	login := func(profile string, approve bool, scopes ...string) (int, string) {
		t.Helper()
		h.env["DISPLAY"] = ":0"
		h.opened = nil
		h.onSleep = func() {
			h.onSleep = nil
			_, code, _ := strings.Cut(h.opened[0], "?code=")
			post("/api/v1/cli-auth/approve", map[string]any{"user_code": code, "approve": approve, "token_name": profile, "scopes": scopes, "expires_in_days": 7})
		}
		code, _, stderr := h.runContext(t.Context(), "login", srv.URL, "--profile", profile)
		return code, stderr
	}
	if code, stderr := login("denied", false); code != ExitAuth {
		t.Fatalf("denied login: exit %d %s", code, stderr)
	}
	if code, stderr := login("default", true, "ops:pvf", "ops:channel", "ops:launcher", "gm:read", "gm:write", "audit:manage"); code != ExitOK {
		t.Fatalf("login: exit %d %s", code, stderr)
	}
	if st := h.json(ExitOK, "status"); st["actor"].(map[string]any)["name"] != "default" || st["actor"].(map[string]any)["expires_at"] == nil {
		t.Errorf("status %v", st)
	}

	live := func() string { raw, _ := os.ReadFile(cfg.GamePVFPath); return string(raw) }
	upload := filepath.Join(dir, "new.pvf")
	content := strings.Repeat("new pvf ", 1<<20)
	write(upload, content)
	v := h.json(ExitOK, "pvf", "upload", upload, "--note", "第一版")
	if v["note"] != "第一版" || v["filename"] != "new.pvf" || v["size_bytes"] != float64(len(content)) {
		t.Fatalf("upload %v", v)
	}
	id := v["id"].(string)
	h.run(ExitNeedsConfirm, "pvf", "deploy", id)
	if v := h.json(ExitOK, "pvf", "deploy", id, "--restart", "--dry-run"); v["action"] != "pvf.deploy" || live() != "original pvf" {
		t.Errorf("dry run %v", v)
	}
	res := h.json(ExitOK, "pvf", "deploy", id, "--yes")
	if live() != content {
		t.Error("the version was not deployed")
	}
	h.run(ExitOK, "pvf", "rollback", res["backup_version_id"].(string), "--yes")
	if live() != "original pvf" {
		t.Error("the version was not rolled back")
	}
	if stdout, _ := h.run(ExitOK, "pvf", "list"); !strings.Contains(stdout, id) || !strings.Contains(stdout, "第一版") {
		t.Errorf("list:\n%s", stdout)
	}
	h.run(ExitError, "pvf", "deploy", "missing", "--yes")
	h.run(ExitError, "channel", "restart", "--dry-run")
	if v := h.json(ExitOK, "channel", "status"); v["container"].(map[string]any)["available"] != false {
		t.Errorf("channel status %v", v)
	}

	out := filepath.Join(dir, "launcher.zip")
	h.json(ExitOK, "launcher", "build", "--arch", "amd64", "--out", out, "--server-name", "测试服", "--gateway-url", "http://gate.example.com:8080")
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	f, err := zr.Open("aradgate/launcher.json")
	if err != nil {
		t.Fatal(err)
	}
	var lc map[string]any
	if err := json.NewDecoder(f).Decode(&lc); err != nil || lc["server_name"] != "测试服" || lc["gateway_url"] != "http://gate.example.com:8080" {
		t.Errorf("launcher.json %v %v", lc, err)
	}

	plaintext := filepath.Join(dir, "plain.pvf")
	if v := h.json(ExitOK, "pvf", "download", "live", "-o", plaintext); v["version_id"] != "live" {
		t.Errorf("download %v", v)
	}
	if raw, _ := os.ReadFile(plaintext); string(raw) != live() {
		t.Errorf("downloaded %d bytes", len(raw))
	}

	if v := h.json(ExitOK, "ops", "pvf", "protection", "get"); v["mode"] != "none" || v["has_key"] != false {
		t.Errorf("protection %v", v)
	}
	st := h.json(ExitOK, "ops", "pvf", "protection", "set", "--mode", "encrypt")
	encrypted := filepath.Join(dir, "Script.pvf.enc")
	if v := h.json(ExitOK, "ops", "pvf", "protection", "export", "-o", encrypted); v["sha256"] != st["live_encrypted_sha256"] {
		t.Errorf("export %v, status %v", v, st)
	}
	if raw, _ := os.ReadFile(encrypted); len(raw) != len(live()) || string(raw) == live() {
		t.Errorf("exported %d bytes", len(raw))
	}
	if v := h.json(ExitOK, "ops", "pvf", "protection", "rotate-key", "--yes"); v["key_fingerprint"] == st["key_fingerprint"] {
		t.Errorf("rotate %v", v)
	}

	batch := h.json(ExitOK, "gm", "cdk", "create", "--name", "礼包", "--count", "3", "--cera", "10")
	codes := batch["codes"].([]any)
	h.run(ExitOK, "gm", "cdk", "generate", "1", "--count", "2")
	h.run(ExitOK, "gm", "cdk", "revoke", codes[0].(string))
	if stdout, _ := h.run(ExitOK, "gm", "cdk", "export", "1"); strings.Count(stdout, "\n") != 4 || strings.Contains(stdout, codes[0].(string)) {
		t.Errorf("export %q", stdout)
	}
	if v := h.json(ExitOK, "gm", "cdk", "export", "1", "--format", "csv", "--status", "all"); strings.Count(v["content"].(string), "\n") != 6 {
		t.Errorf("export %v", v)
	}
	if v := h.json(ExitOK, "gm", "cdk", "export", "1", "--out", filepath.Join(dir, "codes.txt")); v["size_bytes"] != 4.0*18 {
		t.Errorf("export %v", v)
	}
	if v := h.json(ExitOK, "gm", "cdk", "batches"); v["items"].([]any)[0].(map[string]any)["revoked_codes"] != 1.0 {
		t.Errorf("batches %v", v)
	}
	if stdout, _ := h.run(ExitOK, "gm", "cdk", "redemptions"); stdout == "" {
		t.Error("no output for an empty history")
	}

	archive := filepath.Join(dir, "audit.jsonl")
	h.run(ExitOK, "log", "export", "--out", archive)
	if raw, _ := os.ReadFile(archive); !bytes.Contains(raw, []byte("pvf.deploy")) {
		t.Errorf("export %s", raw)
	}
	if v := h.json(ExitOK, "log", "clear", "--dry-run"); v["affected_count"].(float64) < 5 {
		t.Errorf("clear preview %v", v)
	}
	h.run(ExitOK, "log", "clear", "--yes")
	if v := h.json(ExitOK, "log", "import", archive); v["imported"].(float64) < 5 {
		t.Errorf("import %v", v)
	}
	if v := h.json(ExitOK, "log", "list", "--module", "ops", "--q", "pvf.rollback"); len(v["items"].([]any)) != 1 {
		t.Errorf("list %v", v)
	}

	if code, stderr := login("reader", true, "gm:read"); code != ExitOK {
		t.Fatalf("login: exit %d %s", code, stderr)
	}
	if _, stderr := h.run(ExitAuth, "pvf", "upload", upload, "--profile", "reader"); !strings.Contains(stderr, "approve the scope ops:pvf") || strings.Contains(stderr, "uploaded") {
		t.Errorf("scope error %q", stderr)
	}
	if v := h.json(ExitAuth, "status", "--token", "ag_pat_wrong", "--url", srv.URL); v["authenticated"] != false {
		t.Errorf("status %v", v)
	}
}
