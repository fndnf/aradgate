package ops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func shaOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func newManager(t *testing.T, maxBytes int64) (*PVFManager, string, string) {
	t.Helper()
	data := t.TempDir()
	store, err := sqlite.Open(filepath.Join(data, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	live := filepath.Join(t.TempDir(), "Script.pvf")
	m, err := NewPVFManager(store, data, live, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return m, data, live
}

type formPart struct{ field, filename, content string }

func form(t *testing.T, parts ...formPart) *multipart.Reader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range parts {
		var dst io.Writer
		if p.filename != "" {
			dst, _ = w.CreateFormFile(p.field, p.filename)
		} else {
			dst, _ = w.CreateFormField(p.field)
		}
		_, _ = io.WriteString(dst, p.content)
	}
	_ = w.Close()
	return multipart.NewReader(&buf, w.Boundary())
}

func upload(t *testing.T, m *PVFManager, content, note string) *Version {
	t.Helper()
	v, err := m.Upload(context.Background(), form(t, formPart{"file", "Script.pvf", content}, formPart{"note", "", note}))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertNoTemps(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
			t.Errorf("temp files left: %v", left)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".*.tmp")); len(left) > 0 {
			t.Errorf("temp files left: %v", left)
		}
	}
}

func TestUpload(t *testing.T) {
	m, data, _ := newManager(t, 1<<20)
	ctx := context.Background()
	content := strings.Repeat("pvf", 100_000)
	v, err := m.Upload(ctx, form(t, formPart{"sha256", "", shaOf([]byte(content))}, formPart{"file", `..\..\etc/../evil.pvf`, content}, formPart{"note", "", " first "}))
	if err != nil {
		t.Fatal(err)
	}
	if v.SHA256 != shaOf([]byte(content)) || v.SizeBytes != int64(len(content)) || v.Note != "first" || v.Filename != "evil.pvf" {
		t.Fatalf("%+v", v)
	}
	if read(t, filepath.Join(data, "pvf", "versions", v.ID+".pvf")) != content {
		t.Fatal("archived content differs")
	}
	for name, tc := range map[string]struct {
		form *multipart.Reader
		code string
	}{
		"no file":        {form(t, formPart{"note", "", "x"}), "INVALID_REQUEST"},
		"empty":          {form(t, formPart{"file", "a.pvf", ""}), "INVALID_REQUEST"},
		"two files":      {form(t, formPart{"file", "a.pvf", "a"}, formPart{"file", "b.pvf", "b"}), "INVALID_REQUEST"},
		"wrong checksum": {form(t, formPart{"file", "a.pvf", "a"}, formPart{"sha256", "", "00"}), "CHECKSUM_MISMATCH"},
		"too large":      {form(t, formPart{"file", "a.pvf", strings.Repeat("x", 1<<20+1)}), "PVF_TOO_LARGE"},
		"cut off":        {multipart.NewReader(strings.NewReader("--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\npart"), "b"), ""},
	} {
		if _, err := m.Upload(ctx, tc.form); err == nil || (tc.code != "" && apperr.Code(err) != tc.code) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if vs, _ := m.List(ctx); len(vs) != 1 {
		t.Fatalf("rejected uploads were archived: %d versions", len(vs))
	}
	assertNoTemps(t, filepath.Join(data, "pvf", "tmp"))
}

func TestDeployBackupRollback(t *testing.T) {
	m, data, live := newManager(t, 1<<20)
	ctx := context.Background()
	if err := os.WriteFile(live, []byte("original"), 0o640); err != nil {
		t.Fatal(err)
	}
	events := make(chan DeployEvent, 4)
	m.SetDeployHook(func(_ context.Context, e DeployEvent) { events <- e })
	waitHook := func(id string) {
		t.Helper()
		select {
		case e := <-events:
			if e.Version.ID != id || e.PVFPath != live {
				t.Fatalf("hook got %+v", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("deploy hook did not run")
		}
	}

	v1 := upload(t, m, "version one", "")
	plan, err := m.Plan(ctx, v1.ID)
	if err != nil || !plan.BackupRequired || plan.Previous.SHA256 != shaOf([]byte("original")) {
		t.Fatalf("%+v %v", plan, err)
	}
	if vs, _ := m.List(ctx); read(t, live) != "original" || len(vs) != 1 {
		t.Fatal("dry run changed something")
	}

	res, err := m.Deploy(ctx, v1.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitHook(v1.ID)
	if read(t, live) != "version one" || !res.BackupCreated || !res.IndexTriggered || res.LiveSHA256 != v1.SHA256 {
		t.Fatalf("%+v", res)
	}
	if info, _ := os.Stat(live); runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Errorf("file mode not preserved: %v", info.Mode())
	}
	if got := read(t, filepath.Join(data, "pvf", "versions", res.BackupVersionID+".pvf")); got != "original" {
		t.Fatalf("backup contains %q", got)
	}
	if a, _ := m.Active(ctx); a == nil || a.ID != v1.ID {
		t.Fatalf("active = %+v", a)
	}

	v2 := upload(t, m, "version two", "")
	res2, err := m.Deploy(ctx, v2.ID)
	if err != nil || res2.BackupCreated || res2.BackupVersionID != v1.ID {
		t.Fatalf("%+v %v", res2, err)
	}
	waitHook(v2.ID)

	if _, err := m.Deploy(ctx, res.BackupVersionID); err != nil {
		t.Fatal(err)
	}
	waitHook(res.BackupVersionID)
	l, err := m.Live(ctx)
	if err != nil || read(t, live) != "original" || l.VersionID != res.BackupVersionID {
		t.Fatalf("%+v %v", l, err)
	}
	if vs, _ := m.List(ctx); len(vs) != 3 {
		t.Fatalf("%d versions, want 3", len(vs))
	}
	assertNoTemps(t, filepath.Dir(live), filepath.Join(data, "pvf", "tmp"))
}

func TestDeployFailuresLeaveLiveFileAlone(t *testing.T) {
	m, data, live := newManager(t, 1<<20)
	ctx := context.Background()
	_ = os.WriteFile(live, []byte("original"), 0o644)
	v := upload(t, m, "good content", "")
	archived := filepath.Join(data, "pvf", "versions", v.ID+".pvf")

	_ = os.WriteFile(archived, []byte("BAD! content"), 0o600)
	_, err := m.Deploy(ctx, v.ID)
	if apperr.Code(err) != "ARCHIVE_CORRUPTED" {
		t.Fatalf("got %v", err)
	}
	_ = os.Remove(archived)
	if _, err = m.Deploy(ctx, v.ID); apperr.Code(err) != "ARCHIVE_MISSING" {
		t.Fatalf("got %v", err)
	}
	if _, err = m.Deploy(ctx, "../../a"); apperr.Code(err) != "NOT_FOUND" {
		t.Fatalf("got %v", err)
	}
	if read(t, live) != "original" {
		t.Fatal("live PVF was changed by a failed deployment")
	}
	if a, _ := m.Active(ctx); a != nil {
		t.Fatal("failed deployment marked active")
	}
	assertNoTemps(t, filepath.Dir(live))
}

func TestFirstDeployAndSymlinkedTarget(t *testing.T) {
	m, _, live := newManager(t, 1<<20)
	ctx := context.Background()
	v := upload(t, m, "one", "")
	if res, err := m.Deploy(ctx, v.ID); err != nil || res.BackupVersionID != "" || read(t, live) != "one" {
		t.Fatalf("%+v %v", res, err)
	}
	real := filepath.Join(t.TempDir(), "real.pvf")
	if err := os.Rename(live, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, live); err != nil {
		t.Skip("symlinks unavailable")
	}
	v2 := upload(t, m, "two", "")
	if _, err := m.Deploy(ctx, v2.ID); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(live); info.Mode()&os.ModeSymlink == 0 || read(t, real) != "two" {
		t.Fatal("the symlink was replaced instead of its target")
	}
}

func TestUpdates(t *testing.T) {
	m, data, _ := newManager(t, 1<<20)
	ctx := context.Background()
	u, err := NewUpdates(data, m, newCrypto(t, m, data))
	if err != nil {
		t.Fatal(err)
	}
	v := upload(t, m, "pvf", "")
	if _, err := m.Deploy(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(u.dir, "patch 1.npk"), []byte("patch"), 0o600)
	_ = os.WriteFile(filepath.Join(u.dir, ".hidden"), []byte("x"), 0o600)
	_ = os.Symlink(filepath.Join(data, "a.db"), filepath.Join(u.dir, "leak.db"))
	man, err := u.Manifest(ctx, PVFPlain)
	if err != nil || len(man.Files) != 2 || man.Files[0].SHA256 != v.SHA256 ||
		man.Files[1].SHA256 != shaOf([]byte("patch")) || man.Files[1].URL != "/api/v1/updates/files/patch%201.npk" {
		t.Fatalf("%+v %v", man, err)
	}
	for name, ok := range map[string]bool{
		"Script.pvf": true, "patch 1.npk": true, ".hidden": false, "leak.db": false, "../a.db": false,
		`..\a.db`: false, "..": false, "": false, "missing": false, "/etc/hosts": false,
	} {
		f, err := u.Open(ctx, name, PVFPlain)
		if (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", name, err, ok)
		}
		if err == nil {
			_ = f.Close()
		}
	}
	if _, err := u.Open(ctx, "Script.pvf", PVFOmitted); err == nil {
		t.Error("PVF served although excluded")
	}
}

func TestOpenPlain(t *testing.T) {
	m, data, live := newManager(t, 1<<20)
	ctx := context.Background()
	open := func(id string) (string, PlainFileInfo) {
		t.Helper()
		f, info, err := m.OpenPlain(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		if err != nil || int64(len(b)) != info.SizeBytes {
			t.Fatalf("%+v: read %d bytes, %v", info, len(b), err)
		}
		return string(b), info
	}
	fails := func(id, code string) {
		t.Helper()
		if f, _, err := m.OpenPlain(ctx, id); apperr.Code(err) != code || f != nil {
			t.Errorf("%q: got %v, want %s", id, err, code)
		}
	}

	fails(LivePVFID, "PVF_NOT_FOUND")
	_ = os.WriteFile(live, []byte("original"), 0o644)
	if got, info := open(LivePVFID); got != "original" || info.SHA256 != shaOf([]byte(got)) || info.Filename != "Script.pvf" {
		t.Fatalf("%q %+v", got, info)
	}
	if err := m.hashes.put(live, "cached"); err != nil {
		t.Fatal(err)
	}
	if _, info := open(LivePVFID); info.SHA256 != "cached" {
		t.Errorf("the live PVF was hashed again: %+v", info)
	}
	_ = os.WriteFile(live, []byte("replaced content"), 0o644)
	if got, info := open(LivePVFID); info.SHA256 != shaOf([]byte("replaced content")) {
		t.Errorf("stale hash: %q %+v", got, info)
	}

	v := upload(t, m, "archived", "")
	if got, info := open(v.ID); got != "archived" || info.SHA256 != v.SHA256 || info.Filename != "Script-"+v.ID+".pvf" {
		t.Errorf("%q %+v", got, info)
	}
	for _, id := range []string{"", ".", "..", "../etc/passwd", "../versions/" + v.ID, v.ID + ".pvf", v.ID + "\n", "LIVE", "20260101-000000-00000000"} {
		fails(id, "PVF_NOT_FOUND")
	}
	archived := filepath.Join(data, "pvf", "versions", v.ID+".pvf")
	_ = os.WriteFile(archived, []byte("truncated"), 0o600)
	fails(v.ID, "ARCHIVE_CORRUPTED")
	_ = os.Remove(archived)
	fails(v.ID, "PVF_NOT_FOUND")
}
