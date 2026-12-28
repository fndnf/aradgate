package ops

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newUpdates(t *testing.T) (*Updates, *PVFManager, string) {
	t.Helper()
	m, data, _ := newManager(t, 1<<20)
	u, err := NewUpdates(data, m, newCrypto(t, m, data))
	if err != nil {
		t.Fatal(err)
	}
	return u, m, data
}

func TestManifestJSON(t *testing.T) {
	off, err := json.Marshal(&Manifest{Files: []UpdateFile{}})
	if err != nil || string(off) != `{"enabled":false,"files":[]}` {
		t.Fatalf("%s %v", off, err)
	}

	u, _, _ := newUpdates(t)
	if err := os.WriteFile(filepath.Join(u.dir, "a.npk"), []byte("patch"), 0o600); err != nil {
		t.Fatal(err)
	}
	man, err := u.Manifest(context.Background(), PVFPlain)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(man)
	want := `{"enabled":true,"version":"` + man.Version + `","files":[{"name":"a.npk","size":5,"size_bytes":5,"sha256":"` +
		shaOf([]byte("patch")) + `","url":"/api/v1/updates/files/a.npk"}]}`
	if man.Version == "" || string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}

	if err := os.WriteFile(filepath.Join(u.dir, "a.npk"), []byte("patch 2"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := u.Manifest(context.Background(), PVFPlain)
	if err != nil || next.Version == man.Version || next.Files[0].SHA256 != shaOf([]byte("patch 2")) || next.Files[0].Size != 7 {
		t.Fatalf("%+v %v", next, err)
	}
}

func TestOpenRejectsTraversal(t *testing.T) {
	u, _, data := newUpdates(t)
	secret := filepath.Join(data, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(u.dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(u.dir, "sub", "x"), []byte("x"), 0o600)
	_ = os.Symlink(secret, filepath.Join(u.dir, "link"))
	for _, name := range []string{
		"", ".", "..", "/", "../secret.txt", "../updates/../secret.txt", `..\secret.txt`, secret,
		"sub", "sub/x", "sub/../../secret.txt", "./sub", "link", "C:secret.txt", `C:\secret.txt`,
		"secret.txt\x00.npk", "..%2fsecret.txt", "a:stream",
	} {
		if f, err := u.Open(context.Background(), name, PVFPlain); err == nil {
			_ = f.Close()
			t.Errorf("%q was opened", name)
		}
	}
}

func TestUpdateResume(t *testing.T) {
	u, m, _ := newUpdates(t)
	ctx := context.Background()
	const pvf, patch = "pvf-content-0123456789", "0123456789abcdef"
	v := upload(t, m, pvf, "")
	if _, err := m.Deploy(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(u.dir, "a.npk"), []byte(patch), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, err := u.Open(r.Context(), strings.TrimPrefix(r.URL.Path, "/"), PVFPlain)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		w.Header().Set("ETag", `"`+f.SHA256+`"`)
		http.ServeContent(w, r, "", f.ModTime, f)
	}))
	defer srv.Close()

	get := func(name string, header ...string) (int, string, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/"+name, nil)
		for i := 0; i < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(b), res.Header
	}
	for name, content := range map[string]string{pvfUpdateName: pvf, "a.npk": patch} {
		code, body, h := get(name)
		if code != http.StatusOK || body != content || h.Get("Accept-Ranges") != "bytes" || h.Get("ETag") != `"`+shaOf([]byte(content))+`"` {
			t.Errorf("%s: %d %q %v", name, code, body, h)
		}
		code, rest, h := get(name, "Range", "bytes=8-", "If-Range", h.Get("ETag"))
		if code != http.StatusPartialContent || content[:8]+rest != content || !strings.HasPrefix(h.Get("Content-Range"), "bytes 8-") {
			t.Errorf("%s: resume: %d %q %v", name, code, rest, h)
		}
		if code, body, _ = get(name, "Range", "bytes=8-", "If-Range", `"old"`); code != http.StatusOK || body != content {
			t.Errorf("%s: stale resume: %d %q", name, code, body)
		}
		if code, _, _ = get(name, "Range", "bytes=1000-"); code != http.StatusRequestedRangeNotSatisfiable {
			t.Errorf("%s: range past the end: %d", name, code)
		}
	}
}
