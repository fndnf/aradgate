package launcher

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func newService(t *testing.T) (*Service, string) {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	bins := t.TempDir()
	return NewService(store, bins, "http://localhost:8080", func() string { return "PEM" }), bins
}

func build(t *testing.T, s *Service, reqJSON string) map[string]string {
	t.Helper()
	var req BuildRequest
	if err := json.Unmarshal([]byte(reqJSON), &req); err != nil {
		t.Fatal(err)
	}
	pkg, err := s.Prepare(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer pkg.Close()
	var buf bytes.Buffer
	if err := pkg.WriteZIP(&buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range zr.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(b)
	}
	return files
}

func TestBuildZIP(t *testing.T) {
	s, bins := newService(t)
	amd, arm := "MZ\x00amd64\xff\x00", "MZ\x00arm64\xfe\x00"
	_ = os.WriteFile(filepath.Join(bins, "aradgate-launcher-windows-amd64.exe"), []byte(amd), 0o600)
	_ = os.WriteFile(filepath.Join(bins, "aradgate-launcher-windows-arm64.exe"), []byte(arm), 0o600)

	files := build(t, s, `{"arch":"amd64","server_name":"阿拉德","gateway_url":"http://gate.example.com:8080/","announcement":"hi","assist_defaults":{"sell":false}}`)
	if files["aradgate-launcher.exe"] != amd {
		t.Fatal("the executable was modified")
	}
	var c map[string]any
	if err := json.Unmarshal([]byte(files["aradgate/launcher.json"]), &c); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{
		"version": 1.0, "server_name": "阿拉德", "gateway_url": "http://gate.example.com:8080", "announcement": "hi",
		"announcement_enabled": true, "hot_update_enabled": false, "assist_enabled": true, "dnf_executable": "DNF.exe", "pvf_protection": "none",
	} {
		if c[k] != want {
			t.Errorf("launcher.json %s = %v, want %v", k, c[k], want)
		}
	}
	ini := files["aradgate/aradgate_assist.ini"]
	if !strings.Contains(ini, "[features]\r\nskip_room=1\r\n") || !strings.Contains(ini, "\r\nsell=0\r\n") || !strings.Contains(ini, "[hotkeys]") {
		t.Errorf("unexpected ini:\n%s", ini)
	}
	expectFiles(t, files, "aradgate-launcher.exe", "aradgate/launcher.json", "aradgate/aradgate_assist.ini")

	const dll = "MZdll\x00\xff"
	_ = os.WriteFile(filepath.Join(bins, "ijl15-x86.dll"), []byte(dll), 0o600)
	files = build(t, s, `{"arch":"arm64","server_name":"x","gateway_url":"https://gate.example.com"}`)
	expectFiles(t, files, "aradgate-launcher.exe", "aradgate/launcher.json", "aradgate/aradgate_assist.ini", "aradgate/assist_x86.dll")
	if files["aradgate-launcher.exe"] != arm || files["aradgate/assist_x86.dll"] != dll {
		t.Error("a binary was modified")
	}

	files = build(t, s, `{"arch":"arm64","server_name":"x","gateway_url":"https://gate.example.com","include_assist":false,"pvf_protection":"verify"}`)
	expectFiles(t, files, "aradgate-launcher.exe", "aradgate/launcher.json")
	if !strings.Contains(files["aradgate/launcher.json"], `"pvf_protection": "verify"`) {
		t.Error(files["aradgate/launcher.json"])
	}

	files = build(t, s, `{"arch":"arm64","server_name":"x","gateway_url":"https://gate.example.com","include_publickey":true,"include_assist":false,"launcher_exe_name":"阿拉德登录器.EXE"}`)
	expectFiles(t, files, "阿拉德登录器.EXE", "aradgate/launcher.json", "publickey.pem")
	if files["publickey.pem"] != "PEM" || files["阿拉德登录器.EXE"] != arm {
		t.Error("wrong key or executable")
	}
}

func expectFiles(t *testing.T, files map[string]string, want ...string) {
	t.Helper()
	got := slices.Sorted(maps.Keys(files))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("package contains %q, want %q", got, want)
	}
}

func TestBuildEncryptWithoutAssist(t *testing.T) {
	s, bins := newService(t)
	_ = os.WriteFile(filepath.Join(bins, "aradgate-launcher-windows-amd64.exe"), []byte("MZ"), 0o600)
	encrypt := PVFEncrypt
	off := false
	req := BuildRequest{Arch: "amd64", ServerName: "x", GatewayURL: "http://a", PVFProtection: &encrypt, IncludeAssist: &off}
	if _, err := s.Prepare(context.Background(), req); apperr.Code(err) != "ASSIST_BINARY_MISSING" {
		t.Fatalf("a package that cannot decrypt was built: %v", err)
	}
	_ = os.WriteFile(filepath.Join(bins, "ijl15-x86.dll"), []byte("MZdll"), 0o600)
	if _, err := s.UpdateConfig(context.Background(), []byte(`{"pvf_protection":"encrypt","launcher_exe_name":"Play.exe"}`)); err != nil {
		t.Fatal(err)
	}
	files := build(t, s, `{"arch":"amd64","server_name":"x","gateway_url":"http://a","include_assist":false}`)
	expectFiles(t, files, "Play.exe", "aradgate/launcher.json", "aradgate/aradgate_assist.ini", "aradgate/assist_x86.dll")
	if ini := files["aradgate/aradgate_assist.ini"]; !strings.HasPrefix(ini, "[general]\r\nenabled=0\r\nallow_hotkeys=0\r\n") || strings.Contains(ini, "skip_room=1") {
		t.Errorf("assist features are on:\n%s", ini)
	}
	if cfg := files["aradgate/launcher.json"]; !strings.Contains(cfg, `"assist_enabled": false`) || !strings.Contains(cfg, `"pvf_protection": "encrypt"`) {
		t.Error(cfg)
	}
	if ini := build(t, s, `{"arch":"amd64","server_name":"x","gateway_url":"http://a"}`)["aradgate/aradgate_assist.ini"]; !strings.Contains(ini, "enabled=1\r\n") {
		t.Errorf("assist features are off:\n%s", ini)
	}
}

func TestExeName(t *testing.T) {
	for name, want := range map[string]bool{
		"a.exe": true, "阿拉德 70.exe": true, strings.Repeat("x", 60) + ".exe": true, "v1.1.exe": true,
		"": false, ".exe": false, " .exe": false, "...exe": false, "a.dll": false, "a": false, strings.Repeat("x", 61) + ".exe": false,
		"../a.exe": false, `b\a.exe`: false, "c:a.exe": false, "a?.exe": false, "a\n.exe": false, "NUL.exe": false, "com1.x.exe": false, "\xff.exe": false,
	} {
		if validExeName(name) != want {
			t.Errorf("%q: want %v", name, want)
		}
	}
	s, _ := newService(t)
	for _, bad := range []string{`{"launcher_exe_name":"dnf.exe"}`, `{"launcher_exe_name":"x/y.exe"}`, `{"pvf_protection":"rot13"}`} {
		if _, err := s.UpdateConfig(context.Background(), []byte(bad)); apperr.Code(err) != "INVALID_REQUEST" {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if err := s.store.SetSetting(context.Background(), settingsKey, map[string]any{"server_name": "old"}); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Config(context.Background()); err != nil || c.IncludePublicKey || c.LauncherExeName != "aradgate-launcher.exe" || c.PVFProtection != "none" {
		t.Errorf("%+v %v", c, err)
	}
	if c, err := s.UpdateConfig(context.Background(), []byte(`{"launcher_exe_name":"","pvf_protection":""}`)); err != nil || c.LauncherExeName != "aradgate-launcher.exe" || c.PVFProtection != "none" {
		t.Errorf("%+v %v", c, err)
	}
}

func TestBuildErrors(t *testing.T) {
	s, _ := newService(t)
	for _, tc := range []struct {
		req  BuildRequest
		code string
	}{
		{BuildRequest{Arch: "../x", ServerName: "x", GatewayURL: "http://a"}, "INVALID_REQUEST"},
		{BuildRequest{Arch: "amd64", ServerName: "x", GatewayURL: "javascript:alert(1)"}, "INVALID_REQUEST"},
		{BuildRequest{Arch: "amd64", GatewayURL: "http://a"}, "INVALID_REQUEST"},
		{BuildRequest{Arch: "amd64", ServerName: "x", GatewayURL: "http://a"}, "LAUNCHER_BINARY_MISSING"},
	} {
		if _, err := s.Prepare(context.Background(), tc.req); apperr.Code(err) != tc.code {
			t.Errorf("%+v: %v", tc.req, err)
		}
	}
}

func TestConfigMergesAndPersists(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	c, err := s.Config(ctx)
	if err != nil || c.HotUpdateEnabled || !c.IncludeAssist {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	if _, err := s.UpdateConfig(ctx, []byte(`{"server_name":"A","hot_update_enabled":true,"assist_defaults":{"sell":false}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateConfig(ctx, []byte(`{"gateway_url":"ftp://x"}`)); err == nil {
		t.Fatal("invalid URL saved")
	}
	c, err = s.Config(ctx)
	if err != nil || c.ServerName != "A" || !c.HotUpdateEnabled || c.AssistDefaults.Sell || !c.AssistDefaults.SkipRoom || c.GatewayURL != "http://localhost:8080" {
		t.Fatalf("%+v %v", c, err)
	}
}
