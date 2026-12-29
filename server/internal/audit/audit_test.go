package audit

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func newLogger(t *testing.T) *Logger {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store)
}

func TestParamsRedactsSecrets(t *testing.T) {
	got := string(Params(map[string]any{"password": "p1", "nested": map[string]any{"rsa_token": "t1", "list": []any{map[string]any{"totp_code": "c1"}}}, "token_id": "tok_1", "note": "ok"}))
	for _, leak := range []string{"p1", "t1", "c1"} {
		if strings.Contains(got, leak) {
			t.Errorf("%s leaked in %s", leak, got)
		}
	}
	if !strings.Contains(got, "tok_1") || !strings.Contains(got, "ok") {
		t.Errorf("harmless values lost: %s", got)
	}
	if string(Params(nil)) != "{}" {
		t.Error("nil params")
	}
}

func TestListExportImportClear(t *testing.T) {
	ctx := context.Background()
	l := newLogger(t)
	base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, e := range []Entry{
		{Module: "ops", Action: "pvf.deploy", Target: "v1", ActorType: "admin", ActorName: "root", Params: Params(map[string]any{"n": 1})},
		{Module: "ops", Action: "channel.restart", Target: "100%_x", ActorType: "api_token", ActorName: "ci", ErrorMsg: "boom"},
		{Module: "auth", Action: "login", Target: "root", ActorType: "admin", ActorName: "root"},
	} {
		e.CreatedAt = base.Add(time.Duration(i) * time.Minute)
		if err := l.Log(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		f    Filter
		want int
	}{
		"all": {Filter{}, 3}, "module": {Filter{Module: "ops"}, 2}, "failed": {Filter{Status: StatusFailed}, 1},
		"literal wildcard": {Filter{Query: "%_x"}, 1}, "no match": {Filter{Query: "%zz"}, 0},
		"range": {Filter{From: base.Add(time.Minute), To: base.Add(time.Minute)}, 1},
	} {
		if _, n, err := l.List(ctx, tc.f, 1, 10); err != nil || n != tc.want {
			t.Errorf("%s: %d, %v; want %d", name, n, err, tc.want)
		}
	}
	page, total, err := l.List(ctx, Filter{}, 2, 2)
	if err != nil || total != 3 || len(page) != 1 || page[0].Action != "pvf.deploy" {
		t.Fatalf("page 2: %+v %d %v", page, total, err)
	}

	for _, asArray := range []bool{false, true} {
		var buf bytes.Buffer
		if err := l.Export(ctx, &buf, Filter{}, asArray); err != nil {
			t.Fatal(err)
		}
		if in, skip, err := l.Import(ctx, bytes.NewReader(buf.Bytes())); err != nil || in != 0 || skip != 3 {
			t.Errorf("re-import into the same log: %d/%d %v", in, skip, err)
		}
		other := newLogger(t)
		if in, _, err := other.Import(ctx, &buf); err != nil || in != 3 {
			t.Fatalf("import: %d %v", in, err)
		}
		if got, _, _ := other.List(ctx, Filter{}, 1, 10); !got[0].Imported || got[1].ErrorMsg != "boom" || !got[2].CreatedAt.Equal(base) {
			t.Errorf("imported rows: %+v", got)
		}
	}
	for _, bad := range []string{"", "nonsense", `{"module":"x"}`, `[{"created_at":"2030-01-01T00:00:00Z","module":"m","action":"new"}`} {
		if _, _, err := l.Import(ctx, strings.NewReader(bad)); err == nil || apperr.Code(err) == "INTERNAL" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if n, _ := l.Count(ctx, Filter{}); n != 3 {
		t.Fatalf("a rejected archive left rows behind: %d", n)
	}
	if n, err := l.Clear(ctx); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}

func TestExactTargetFilter(t *testing.T) {
	ctx := context.Background()
	l := newLogger(t)
	for _, target := range []string{"uid:100", "uid:100 player00", "uid:1001 player01", "cid:100 sword"} {
		if err := l.Log(ctx, Entry{Module: "gm", Action: "cera.recharge", Target: target, ActorType: "admin", ActorName: "root"}); err != nil {
			t.Fatal(err)
		}
	}
	items, total, err := l.List(ctx, Filter{Target: "uid:100"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("expected 2 exact matches for uid:100, got %d (%+v)", total, items)
	}
	for _, it := range items {
		if it.Target == "uid:1001 player01" {
			t.Fatalf("prefix leak: matched %q for Target=uid:100", it.Target)
		}
	}
}
