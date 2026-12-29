package cli

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "ag_pat_test"

type recorded struct {
	method, path, query, auth string
	body                      map[string]any
}

type mock struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []recorded
}

func newMock(t *testing.T, routes map[string]http.HandlerFunc) *mock {
	t.Helper()
	m := &mock{}
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := recorded{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization")}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &rec.body)
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		m.mu.Lock()
		m.reqs = append(m.reqs, rec)
		m.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *mock) last(t *testing.T) recorded {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.reqs) == 0 {
		t.Fatal("no request was sent")
	}
	return m.reqs[len(m.reqs)-1]
}

func (m *mock) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reqs)
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

type harness struct {
	t       *testing.T
	home    string
	env     map[string]string
	stdin   io.Reader
	opened  []string
	onSleep func()
}

func newHarness(t *testing.T) *harness {
	home := t.TempDir()
	return &harness{t: t, home: home, env: map[string]string{"HOME": home}, stdin: strings.NewReader("")}
}

func against(t *testing.T, url string) *harness {
	h := newHarness(t)
	h.env[envURL], h.env[envToken] = url, testToken
	return h
}

func (h *harness) runContext(ctx context.Context, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	a := &App{
		Stdin: h.stdin, Stdout: &out, Stderr: &errOut, HTTP: newHTTPClient(),
		Getenv:      func(k string) string { return h.env[k] },
		OpenBrowser: func(u string) error { h.opened = append(h.opened, u); return nil },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			if h.onSleep != nil {
				h.onSleep()
			}
			return ctx.Err()
		},
	}
	defer a.HTTP.CloseIdleConnections()
	code = a.Run(ctx, args)
	return code, out.String(), errOut.String()
}

func (h *harness) run(want int, args ...string) (stdout, stderr string) {
	h.t.Helper()
	code, stdout, stderr := h.runContext(context.Background(), args...)
	if code != want {
		h.t.Fatalf("aradgate %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, want, stdout, stderr)
	}
	return stdout, stderr
}

func (h *harness) json(want int, args ...string) map[string]any {
	h.t.Helper()
	stdout, _ := h.run(want, append(args, "--json")...)
	var v map[string]any
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		h.t.Fatalf("aradgate %s: stdout is not pure JSON: %q", strings.Join(args, " "), stdout)
	}
	return v
}

func (h *harness) configFile() string {
	return filepath.Join(h.home, ".config", "aradgate", "config.json")
}

func compact(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestGlobalFlagsAtAnyPosition(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{"GET /api/v1/gm/items/search": reply(200, `{"items":[{"item_id":10001}]}`)})
	for _, line := range []string{
		"--json --url URL --token T item search 10001 --limit 5",
		"item --json --url URL search --token T --limit 5 10001",
		"item search 10001 --limit=5 --json --url=URL --token=T",
	} {
		h := newHarness(t)
		args := strings.Fields(strings.NewReplacer("URL", m.URL, "T ", testToken+" ", "=T", "="+testToken).Replace(line))
		stdout, stderr := h.run(ExitOK, args...)
		if strings.TrimSpace(stdout) != `{"items":[{"item_id":10001}]}` || stderr != "" {
			t.Errorf("%s: stdout %q stderr %q", line, stdout, stderr)
		}
		if r := m.last(t); r.query != "page=1&page_size=5&q=10001" || r.auth != "Bearer "+testToken {
			t.Errorf("%s: sent %+v", line, r)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	m := newMock(t, nil)
	h := against(t, m.URL)
	items := filepath.Join(h.home, "items.json")
	if err := os.WriteFile(items, []byte(`[{"kind":"basic","item_id":1,"upgrde":12}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"bogus", "item", "item bogus", "item search", "item search x --limit 0", "item search x --bogus",
		"account detail abc", "account get x --mode char2", "account ban 1", "account ban 1 --hours 5 --permanent", "account ban 1 --hours 0",
		"char level 5", "char level 5 x", "char clear 5 cargo --yes", "char job 5 --job 1", "char max-subjob 5 --job 9", "char rename 5 a b",
		"cera recharge 5", "cera recharge 5 --amount 1 --cera 1", "cera recharge 5 --cera -1", "cera ratio set --cera 1",
		"mail send --title x --item-id 1", "mail send --cid 1 --title x", "mail send --cid 1 --title x --kind gold_only",
		"mail send --cid 1 --title x --item-id 1 --amp-opt 5", "mail send --cid 1 --title x --item-id 1 --kind sword",
		"mail batch --title x --item-id 1", "mail batch --target selected --title x --item-id 1", "mail batch --target all --cids 1 --title x --item-id 1",
		"mail batch --target all --title x --items-file " + items, "mail batch --target all --title x --items-file " + items + " --count 2",
		"bag inspect 5 pocket", "bag delete-slot 5 cargo --yes", "bag import 5 missing.json --yes", "event add",
		"launcher build --arch x86 --out a.zip", "launcher build --arch amd64", "bot start", "bot stop", "bot stop --all --count 1",
		"gm cdk create --name x", "gm cdk create --cera 1", "gm cdk create --name x --cera 1 --code A", "gm cdk create --name x --cera 1 --mode shared --count 2",
		"gm cdk create --name x --item 1:0", "gm cdk create --name x --item 1:1:gold_only", "gm cdk create --name x --item a", "gm cdk create --name x --cera 1 --expires tomorrow",
		"gm cdk generate 1", "gm cdk export 1 --format pdf", "gm cdk redemptions --uid 0", "ops pvf protection set", "ops pvf protection export",
		"launcher build --arch amd64 --out a.zip --pvf-protection x", "channel logs --tail -1", "pvf upload missing.pvf", "pvf download live", "pvf download --out x", "--profile= status", "--url ftp://x status",
	} {
		code, stdout, stderr := h.runContext(context.Background(), strings.Fields(line)...)
		if code != ExitUsage || stdout != "" || !strings.HasPrefix(stderr, "error: ") {
			t.Errorf("%s: exit %d stdout %q stderr %q", line, code, stdout, stderr)
		}
	}
	if m.count() != 0 {
		t.Errorf("invalid command lines sent %d requests", m.count())
	}
	stdout, stderr := h.run(ExitUsage, "item", "bogus", "--json")
	var e struct {
		Error    struct{ Code, Message, Hint string }
		ExitCode int `json:"exit_code"`
	}
	if err := json.Unmarshal([]byte(stderr), &e); err != nil || stdout != "" || e.ExitCode != ExitUsage || e.Error.Code != "USAGE" || e.Error.Hint == "" {
		t.Errorf("stdout %q stderr %q", stdout, stderr)
	}
}

func TestHelpCoversEveryCommand(t *testing.T) {
	h := newHarness(t)
	var walk func(c *command, path []string)
	leaves := 0
	walk = func(c *command, path []string) {
		stdout, _ := h.run(ExitOK, append(path, "--help")...)
		if !strings.Contains(stdout, c.summary) || !strings.Contains(stdout, "--dry-run") {
			t.Errorf("help of %v: %s", path, stdout)
		}
		if c.setup != nil {
			leaves++
		}
		for _, s := range c.subs {
			walk(s, append(append([]string{}, path...), s.name))
		}
	}
	walk(commandTree(), nil)
	if leaves < 50 {
		t.Errorf("only %d commands", leaves)
	}
	if stdout, _ := h.run(ExitOK, "help", "mail", "batch"); !strings.Contains(stdout, "--include-bots") {
		t.Error(stdout)
	}
	if v := h.json(ExitOK, "version"); v["version"] != Version {
		t.Error(v)
	}
}

func TestRequestMapping(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{
		"/":                                     reply(200, `{"ok":true}`),
		"GET /api/v1/gm/cera/ratio":             reply(200, `{"ok":true,"cera_per_unit":1000,"cera_point_per_unit":100}`),
		"GET /api/v1/gm/characters/5/bag/cargo": reply(200, `{"items":[{"slot":0,"ui_id":44,"item_id":9,"count":1}]}`),
	})
	h := against(t, m.URL)
	write := func(name, content string) string {
		p := filepath.Join(h.home, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	items := write("items.json", `{"attachments":[{"item_id":10001,"upgrade":12},{"kind":"gold_only","item_id":0,"gold":500}]}`)
	bundle := write("bag.json", `{"format":"aradgate.bag.v1"}`)
	const plainItem = `"amplify_option":0,"amplify_value":0,"count":1,"enchant_card_id":0,"gold":0,"grade":0,"item_id":1,"kind":"basic","seal_flag":false,"seperate_upgrade":0,"upgrade":0`

	for _, tc := range []struct{ line, request, body string }{
		{"item index --force", "POST /gm/items/index", `{"force":true}`},
		{"item index-status", "GET /gm/items/index", ""},
		{"item search 无影剑 test --category weapon --page 2", "GET /gm/items/search?category=weapon&page=2&page_size=20&q=%E6%97%A0%E5%BD%B1%E5%89%91+test", ""},
		{"account get foo", "GET /gm/accounts?exclude_bots=true&mode=account&q=foo", ""},
		{"account get 7 --mode uid", "GET /gm/accounts?exclude_bots=true&mode=uid&q=7", ""},
		{"account online", "GET /gm/accounts?exclude_bots=true&mode=online", ""},
		{"account online --include-bots", "GET /gm/accounts?exclude_bots=false&mode=online", ""},
		{"account detail 7", "GET /gm/accounts/7", ""},
		{"account ban 7 --reason cheat --hours 24", "POST /gm/accounts/7/ban", `{"banned":true,"duration_hours":24,"permanent":false,"reason":"cheat"}`},
		{"account ban 7 --permanent", "POST /gm/accounts/7/ban", `{"banned":true,"permanent":true,"reason":""}`},
		{"account unban 7", "POST /gm/accounts/7/ban", `{"banned":false}`},
		{"account passwd 7 secret", "POST /gm/accounts/7/password", `{"password":"secret"}`},
		{"account reset-create 7", "POST /gm/accounts/7/reset-create-limit", `{}`},
		{"account unlock-nightmare 7", "POST /gm/accounts/7/unlock-nightmare", `{}`},
		{"char get foo", "GET /gm/characters?exclude_bots=true&mode=char&q=foo", ""},
		{"char online", "GET /gm/characters?exclude_bots=true&mode=online", ""},
		{"char rename 5 新名字", "POST /gm/characters/5/actions/rename", `{"params":{"name":"新名字"}}`},
		{"char level 5 70", "POST /gm/characters/5/actions/set-level", `{"params":{"level":70}}`},
		{"char job 5 --job 0 --grow 17", "POST /gm/characters/5/actions/change-job", `{"params":{"grow_type":17,"job":0}}`},
		{"char pvp 5 3", "POST /gm/characters/5/actions/set-pvp-level", `{"params":{"level":3}}`},
		{"char unlock-slots 5", "POST /gm/characters/5/actions/unlock-slots", `{"params":{}}`},
		{"char max-subjob 5 --job 2", "POST /gm/characters/5/actions/max-subjob", `{"params":{"expert_job":2}}`},
		{"char infinite-weight 5 --force-online --yes", "POST /gm/characters/5/actions/infinite-weight", `{"confirm":true,"force_online":true,"params":{}}`},
		{"char clear 5 creature --yes", "POST /gm/characters/5/actions/clear-creature", `{"confirm":true,"params":{}}`},
		{"cera ratio get", "GET /gm/cera/ratio", ""},
		{"cera ratio set --cera 1000 --point 100", "PUT /gm/cera/ratio", `{"cera_per_unit":1000,"cera_point_per_unit":100}`},
		{"cera recharge 7 --cera 100", "POST /gm/cera/recharge", `{"cera":100,"cera_point":0,"uid":7}`},
		{"cera recharge 7 --amount 3", "POST /gm/cera/recharge", `{"cera":3000,"cera_point":300,"uid":7}`},
		{"cera init 7 --yes", "POST /gm/cera/init", `{"confirm":true,"uid":7}`},
		{"mail send --cid 5 --title hi --body text --item-id 1", "POST /gm/mail/send", `{"attachments":[{` + plainItem + `}],"body":"text","charac_no":5,"title":"hi"}`},
		{"mail send --cid 5 --title hi --kind avatar --item-id 9 --count 2 --upgrade 12 --amp-opt 3 --amp-val 60 --forge 7 --grade 4 --enchant 88 --seal --gold 10", "POST /gm/mail/send",
			`{"attachments":[{"amplify_option":3,"amplify_value":60,"count":2,"enchant_card_id":88,"gold":10,"grade":4,"item_id":9,"kind":"avatar","seal_flag":true,"seperate_upgrade":7,"upgrade":12}],"body":"","charac_no":5,"title":"hi"}`},
		{"mail batch --target selected --cids 1,2 --title hi --item-id 1 --yes", "POST /gm/mail/batch",
			`{"attachments":[{` + plainItem + `}],"body":"","charac_nos":[1,2],"confirm":true,"exclude_bots":true,"target_mode":"selected","title":"hi"}`},
		{"mail batch --target all --include-bots --title hi --yes --items-file " + items, "POST /gm/mail/batch",
			`{"attachments":[{"amplify_option":0,"amplify_value":0,"count":1,"enchant_card_id":0,"gold":0,"grade":0,"item_id":10001,"kind":"basic","seal_flag":false,"seperate_upgrade":0,"upgrade":12},` +
				`{"amplify_option":0,"amplify_value":0,"count":1,"enchant_card_id":0,"gold":500,"grade":0,"item_id":0,"kind":"gold_only","seal_flag":false,"seperate_upgrade":0,"upgrade":0}],` +
				`"body":"","confirm":true,"exclude_bots":false,"target_mode":"all","title":"hi"}`},
		{"mail list --filter unread --cid 5", "GET /gm/mail?charac_no=5&filter=unread&page=1&page_size=20", ""},
		{"mail prune-claimed --yes", "POST /gm/mail/prune-claimed", `{"confirm":true}`},
		{"bag inspect 5 equip", "GET /gm/characters/5/bag/equip", ""},
		{"bag export 5", "GET /gm/characters/5/bag/export?container=all", ""},
		{"bag import 5 " + bundle + " --yes", "POST /gm/characters/5/bag/import", `{"bundle":{"format":"aradgate.bag.v1"},"confirm":true}`},
		{"bag delete-slot 5 cargo --slot 0 --yes", "PUT /gm/characters/5/bag/cargo", `{"confirm":true,"items":[{"count":0,"item_id":0,"slot":0,"ui_id":44}]}`},
		{"event presets", "GET /gm/events/presets", ""},
		{"event list", "GET /gm/events", ""},
		{"event add --type 5 --p1 2 --expl double", "POST /gm/events", `{"event_type":5,"expl":"double","parameter1":2,"parameter2":0,"server_id":0}`},
		{"event delete 3 --yes", "DELETE /gm/events/3", `{"confirm":true}`},
		{"log list --module ops --q pvf", "GET /audit/logs?module=ops&page=1&page_size=20&q=pvf", ""},
		{"log clear --yes", "DELETE /audit/logs", `{"confirm":true}`},
		{"pvf list", "GET /ops/pvf/versions", ""},
		{"channel status", "GET /ops/channel/status", ""},
		{"channel restart --yes", "POST /ops/channel/restart", `{"confirm":true}`},
		{"launcher config", "GET /ops/launcher/config", ""},
		{"gm cdk batches --page 2", "GET /gm/cdk/batches?page=2&page_size=20", ""},
		{"gm cdk create --name gift --count 5 --cera 100 --gold 7 --item 1:3 --item 9:1:avatar --expires 2027-01-01T00:00:00+08:00", "POST /gm/cdk/batches",
			`{"code_mode":"single_use","count":5,"expires_at":"2027-01-01T00:00:00+08:00","max_uses_per_account":1,"name":"gift","reward":{"cera":100,"cera_point":0,"gold":7,"items":[` +
				`{"amplify_option":0,"amplify_value":0,"count":3,"enchant_card_id":0,"gold":0,"grade":0,"item_id":1,"kind":"basic","seal_flag":false,"seperate_upgrade":0,"upgrade":0},` +
				`{"amplify_option":0,"amplify_value":0,"count":1,"enchant_card_id":0,"gold":0,"grade":0,"item_id":9,"kind":"avatar","seal_flag":false,"seperate_upgrade":0,"upgrade":0}]},"total_uses_limit":0}`},
		{"cdk create --name x --mode shared --code PARTY --cera-point 5 --total-limit 100 --mail-title hi", "POST /gm/cdk/batches",
			`{"code_mode":"shared","custom_code":"PARTY","max_uses_per_account":1,"name":"x","reward":{"cera":0,"cera_point":5,"gold":0,"items":[],"mail_title":"hi"},"total_uses_limit":100}`},
		{"gm cdk generate 3 --count 10", "POST /gm/cdk/batches/3/codes/generate", `{"count":10}`},
		{"gm cdk revoke AG-1", "POST /gm/cdk/codes/AG-1/revoke", `{}`},
		{"gm cdk redemptions --batch-id 3 --uid 7", "GET /gm/cdk/redemptions?batch_id=3&page=1&page_size=20&uid=7", ""},
		{"gm account detail 7", "GET /gm/accounts/7", ""},
		{"ops pvf protection get", "GET /ops/pvf/protection", ""},
		{"ops pvf protection set --mode encrypt", "PUT /ops/pvf/protection", `{"mode":"encrypt"}`},
		{"pvf protection rotate-key --yes", "POST /ops/pvf/protection/rotate-key", `{"confirm":true}`},
		{"bot status", "GET /bot/status", ""},
		{"bot start --count 5 --group town", "POST /bot/start", `{"count":5,"group":"town"}`},
		{"bot stop --all", "POST /bot/stop", `{"all":true}`},
		{"bot stop --count 2", "POST /bot/stop", `{"count":2}`},
		{"bot say hello world", "POST /bot/say", `{"text":"hello world"}`},
	} {
		if v := h.json(ExitOK, strings.Fields(tc.line)...); v["ok"] != true {
			t.Errorf("%s: %v", tc.line, v)
		}
		r := m.last(t)
		got := r.method + " " + strings.TrimPrefix(r.path, "/api/v1")
		if r.query != "" {
			got += "?" + r.query
		}
		body := ""
		if r.body != nil {
			body = compact(r.body)
		}
		if got != tc.request || body != tc.body {
			t.Errorf("%s:\n got %s %s\nwant %s %s", tc.line, got, body, tc.request, tc.body)
		}
	}

	before := m.count()
	if _, stderr := h.run(ExitError, strings.Fields("bag delete-slot 5 cargo --slot 1 --yes")...); !strings.Contains(stderr, "holds no item") || m.count() != before+1 {
		t.Errorf("deleting an empty slot: %q", stderr)
	}
	h.stdin = strings.NewReader("from stdin\n")
	h.run(ExitOK, "account", "passwd", "7", "-")
	if got := m.last(t).body["password"]; got != "from stdin" {
		t.Errorf("password from stdin: %q", got)
	}
}

func TestDestructiveCommandsNeedYes(t *testing.T) {
	m := newMock(t, nil)
	h := against(t, m.URL)
	bundle := filepath.Join(h.home, "bag.json")
	if err := os.WriteFile(bundle, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"char clear 5 inventory", "char clear 5 avatar", "char clear 5 creature", "char level 5 70 --force-online",
		"cera init 7", "mail batch --target all --title x --item-id 1", "mail prune-claimed", "bag import 5 " + bundle,
		"bag delete-slot 5 cargo --slot 1", "event delete 3", "log clear", "pvf deploy v1", "pvf rollback v1", "channel restart", "ops pvf protection rotate-key",
	} {
		if _, stderr := h.run(ExitNeedsConfirm, strings.Fields(line)...); !strings.Contains(stderr, "--dry-run") {
			t.Errorf("%s: no dry-run suggestion in %q", line, stderr)
		}
	}
	if m.count() != 0 {
		t.Errorf("unconfirmed commands sent %d requests", m.count())
	}
}

func TestDryRunNeverWrites(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{
		"GET /": reply(200, `{"items":[{"slot":1,"item_id":10001},{"log_id":3,"event_type":5}],"uid":7,"server_name":"S","gateway_url":"http://gate.example.com"}`),
		"/":     reply(200, `{"dry_run":true,"action":"x","affected_count":2,"warnings":[],"preview":{}}`),
	})
	h := against(t, m.URL)
	file := filepath.Join(h.home, "file.json")
	if err := os.WriteFile(file, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for line, remote := range map[string]bool{
		"char clear 5 inventory":                        true,
		"char clear 5 inventory --yes":                  true,
		"char rename 5 name":                            true,
		"char level 5 70 --force-online":                true,
		"mail batch --target all --title x --item-id 1": true,
		"mail prune-claimed":                            true,
		"bag import 5 " + file:                          true,
		"log clear":                                     true,
		"pvf deploy v1 --restart":                       true,
		"pvf rollback v1":                               true,
		"channel restart":                               true,
		"item index":                                    false,
		"account ban 7 --permanent":                     false,
		"account unban 7":                               false,
		"account passwd 7 topsecret":                    false,
		"account reset-create 7":                        false,
		"account unlock-nightmare 7":                    false,
		"cera ratio set --cera 1 --point 1":             false,
		"cera recharge 7 --cera 1":                      false,
		"cera init 7":                                   false,
		"mail send --cid 5 --title x --item-id 1":       false,
		"bag delete-slot 5 cargo --slot 1":              false,
		"event add --type 5":                            false,
		"event delete 3":                                false,
		"log import " + file:                            false,
		"pvf upload " + file:                            false,
		"launcher build --arch amd64 --out " + file:     false,
		"bot start --count 1":                           false,
		"gm cdk create --name x --cera 1":               false,
		"gm cdk generate 1 --count 1":                   false,
		"gm cdk revoke AG-1":                            false,
		"ops pvf protection set --mode none":            false,
		"ops pvf protection rotate-key":                 false,
		"bot stop --all":                                false,
		"bot say hi":                                    false,
	} {
		before := m.count()
		v := h.json(ExitOK, append(strings.Fields(line), "--dry-run")...)
		if v["dry_run"] != true || v["affected_count"] == nil || v["warnings"] == nil {
			t.Errorf("%s: %v", line, v)
		}
		if strings.Contains(compact(v), "topsecret") {
			t.Errorf("%s reveals the password: %v", line, v)
		}
		m.mu.Lock()
		sent := false
		for _, r := range m.reqs[before:] {
			if r.method == http.MethodGet {
				continue
			}
			sent = true
			if r.body["dry_run"] != true || r.body["confirm"] != nil {
				t.Errorf("%s sent a real write: %+v", line, r)
			}
		}
		m.mu.Unlock()
		if sent != remote {
			t.Errorf("%s: write request sent = %v, want %v", line, sent, remote)
		}
	}

	v := h.json(ExitOK, "bag", "delete-slot", "5", "cargo", "--slot", "1", "--dry-run")
	if cur := v["preview"].(map[string]any)["current"]; compact(cur) != `{"item_id":10001,"slot":1}` || v["affected_count"] != 1.0 {
		t.Errorf("delete-slot preview: %v", v)
	}
	if v := h.json(ExitOK, "event", "delete", "99", "--dry-run"); v["affected_count"] != 0.0 {
		t.Errorf("preview of a missing event: %v", v)
	}
}

func TestIgnoredDryRunIsReported(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{"/": reply(200, `{"ok":true,"deleted":10}`)})
	if _, stderr := against(t, m.URL).run(ExitError, "mail", "prune-claimed", "--dry-run"); !strings.Contains(stderr, "may have been applied") {
		t.Error(stderr)
	}
}

func TestCharClearLifecycle(t *testing.T) {
	online := true
	m := newMock(t, map[string]http.HandlerFunc{
		"POST /api/v1/gm/characters/{cid}/actions/clear-inventory": func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				DryRun      bool `json:"dry_run"`
				ForceOnline bool `json:"force_online"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch {
			case req.DryRun:
				reply(200, `{"dry_run":true,"action":"clear-inventory","affected_count":12,"warnings":["the character is online"],"preview":{"online":true}}`)(w, r)
			case online && !req.ForceOnline:
				reply(409, `{"code":"CHARACTER_ONLINE","message":"character 5 is online","details":{"channel":11}}`)(w, r)
			default:
				reply(200, `{"ok":true,"cleared":12}`)(w, r)
			}
		},
	})
	h := against(t, m.URL)
	h.run(ExitNeedsConfirm, "char", "clear", "5", "inventory")
	if v := h.json(ExitOK, "char", "clear", "5", "inventory", "--dry-run"); v["affected_count"] != 12.0 {
		t.Error(v)
	}
	stdout, stderr := h.run(ExitOnline, "char", "clear", "5", "inventory", "--yes", "--json")
	if stdout != "" || !strings.Contains(stderr, `"code":"CHARACTER_ONLINE"`) || !strings.Contains(stderr, `"channel":11`) || !strings.Contains(stderr, `"exit_code":4`) {
		t.Errorf("stdout %q stderr %q", stdout, stderr)
	}
	h.run(ExitNeedsConfirm, "char", "clear", "5", "inventory", "--force-online")
	h.run(ExitOK, "char", "clear", "5", "inventory", "--force-online", "--yes")
	online = false
	if v := h.json(ExitOK, "char", "clear", "5", "inventory", "--yes"); v["cleared"] != 12.0 {
		t.Error(v)
	}
}

func TestErrorExitCodes(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		exit   int
		stderr string
	}{
		{400, `{"code":"INVALID_REQUEST","message":"bad"}`, ExitUsage, "bad (INVALID_REQUEST, HTTP 400)"},
		{401, `{"code":"UNAUTHENTICATED","message":"no"}`, ExitAuth, "aradgate login http"},
		{403, `{"code":"INSUFFICIENT_SCOPE","message":"no","details":{"required_any_of":["gm:read"]}}`, ExitAuth, "approve the scope gm:read"},
		{403, `{"code":"SETUP_REQUIRED","message":"no"}`, ExitError, "administrator account"},
		{404, `{"code":"NOT_FOUND","message":"no"}`, ExitError, "NOT_FOUND"},
		{409, `{"code":"CHARACTER_ONLINE","message":"online"}`, ExitOnline, "log out"},
		{409, `{"code":"NAME_TAKEN","message":"taken"}`, ExitError, "NAME_TAKEN"},
		{501, `{"code":"NOT_IMPLEMENTED","message":"later"}`, ExitError, "later"},
		{502, `<html>proxy</html>`, ExitError, "502 Bad Gateway"},
		{200, `<html>app</html>`, ExitError, "did not answer with JSON"},
	} {
		m := newMock(t, map[string]http.HandlerFunc{"/": reply(tc.status, tc.body)})
		if stdout, stderr := against(t, m.URL).run(tc.exit, "event", "list"); !strings.Contains(stderr, tc.stderr) || stdout != "" {
			t.Errorf("%d %s: stdout %q stderr %q", tc.status, tc.body, stdout, stderr)
		}
	}
	m := newMock(t, nil)
	m.Close()
	if _, stderr := against(t, m.URL).run(ExitError, "event", "list"); !strings.Contains(stderr, "cannot reach") {
		t.Error(stderr)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	other := newMock(t, map[string]http.HandlerFunc{"/": reply(200, `{}`)})
	m := newMock(t, map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusMovedPermanently)
	}})
	_, stderr := against(t, m.URL).run(ExitError, "bot", "stop", "--all")
	if !strings.Contains(stderr, other.URL) || other.count() != 0 {
		t.Errorf("%d requests followed, stderr %q", other.count(), stderr)
	}
}

func TestTextOutputIsSafeAndReadable(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{"/": reply(200,
		`{"items":[{"cid":5,"name":"\u001b[2J\u001b]0;x\u0007Evil\u009b","is_bot":false,"note":null},{"cid":12345678901234567,"name":"剑魂","is_bot":true}],"meta":{"total":2},"tags":["a","b"]}`)})
	stdout, _ := against(t, m.URL).run(ExitOK, "char", "online")
	if strings.ContainsAny(stdout, "\x1b\x07") || strings.ContainsRune(stdout, '\u009b') {
		t.Errorf("control characters reached the terminal: %q", stdout)
	}
	for _, want := range []string{"CID ", "IS_BOT", "Evil", "剑魂", "12345678901234567", "total:", "a, b"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "NOTE") {
		t.Errorf("empty column shown:\n%s", stdout)
	}
}

func deviceRoutes(verification string, polls ...string) map[string]http.HandlerFunc {
	n := 0
	return map[string]http.HandlerFunc{
		"POST /api/v1/cli-auth/start": reply(200, `{"device_code":"dc","user_code":"K7M2-9P4Q","verification_url":"`+verification+`","expires_in":600,"interval":2}`),
		"POST /api/v1/cli-auth/poll": func(w http.ResponseWriter, r *http.Request) {
			body := polls[min(n, len(polls)-1)]
			n++
			if body == "down" {
				reply(503, `{"code":"INTERNAL","message":"down"}`)(w, r)
				return
			}
			reply(200, body)(w, r)
		},
		"GET /api/v1/public/status": reply(200, `{"name":"AradGate","version":"x","needs_setup":false}`),
		"GET /api/v1/auth/me": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer ag_pat_new" {
				reply(401, `{"code":"UNAUTHENTICATED","message":"login required"}`)(w, r)
				return
			}
			reply(200, `{"type":"api_token","name":"laptop","scopes":["gm:read"]}`)(w, r)
		},
	}
}

func TestLoginStatusLogout(t *testing.T) {
	m := newMock(t, deviceRoutes("http://gate.example.com/cli-auth?code=K7M2-9P4Q", `{"status":"pending","interval":2}`, "down",
		`{"status":"approved","token":"ag_pat_new","token_id":"1","name":"laptop","scopes":["gm:read"]}`))
	h := newHarness(t)
	h.env["DISPLAY"] = ":0"
	stdout, stderr := h.run(ExitOK, "login", m.URL+"/", "--scopes", "gm:read,ops:pvf", "--json")
	if strings.Contains(stdout+stderr, "ag_pat_new") {
		t.Error("the token was printed")
	}
	if !strings.Contains(stderr, "K7M2-9P4Q") || !strings.Contains(stderr, "http://gate.example.com/cli-auth") {
		t.Errorf("stderr %q", stderr)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(stdout), &res); err != nil || res["status"] != "approved" || res["server_url"] != m.URL {
		t.Errorf("stdout %q", stdout)
	}
	if len(h.opened) != 1 || h.opened[0] != "http://gate.example.com/cli-auth?code=K7M2-9P4Q" {
		t.Errorf("opened %q", h.opened)
	}
	if got := compact(m.reqs[0].body["requested_scopes"]); got != `["gm:read","ops:pvf"]` || m.reqs[0].body["device_name"] == "" {
		t.Errorf("start request %+v", m.reqs[0])
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{h.configFile(): 0o600, filepath.Dir(h.configFile()): 0o700} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want mode %o", path, info, err, want)
			}
		}
	}

	st := h.json(ExitOK, "status")
	if st["authenticated"] != true || st["token_source"] != "profile" || st["actor"].(map[string]any)["name"] != "laptop" || st["server"].(map[string]any)["name"] != "AradGate" {
		t.Errorf("status %v", st)
	}
	h.run(ExitOK, "status")

	h.run(ExitOK, "login", "--no-browser")
	if len(h.opened) != 1 {
		t.Error("--no-browser opened a browser")
	}

	if v := h.json(ExitOK, "logout"); v["logged_out"] != true || v["server_url"] != m.URL {
		t.Error(v)
	}
	raw, _ := os.ReadFile(h.configFile())
	if bytes.Contains(raw, []byte("ag_pat_")) || !bytes.Contains(raw, []byte(m.URL)) {
		t.Errorf("config after logout: %s", raw)
	}
	if st := h.json(ExitAuth, "status"); st["authenticated"] != false || !strings.Contains(st["hint"].(string), "aradgate login "+m.URL) {
		t.Errorf("status %v", st)
	}
	if v := h.json(ExitOK, "logout"); v["logged_out"] != false {
		t.Error(v)
	}
}

func TestLoginFailures(t *testing.T) {
	for poll, code := range map[string]string{
		`{"status":"denied"}`:   "LOGIN_DENIED",
		`{"status":"expired"}`:  "LOGIN_EXPIRED",
		`{"status":"approved"}`: "LOGIN_EXPIRED",
		`{"status":"pending"}`:  "LOGIN_EXPIRED",
	} {
		m := newMock(t, deviceRoutes("javascript:alert(1)", poll))
		h := newHarness(t)
		h.env["DISPLAY"] = ":0"
		if _, stderr := h.run(ExitAuth, "login", m.URL, "--json"); !strings.Contains(stderr, code) {
			t.Errorf("%s: %s", poll, stderr)
		}
		if len(h.opened) != 0 {
			t.Errorf("opened %q", h.opened)
		}
	}
	h := newHarness(t)
	h.run(ExitUsage, "login")
	h.run(ExitUsage, "login", "gate.example.com:8080")

	m := newMock(t, deviceRoutes("http://x/", `{"status":"pending"}`))
	ctx, cancel := context.WithCancel(context.Background())
	h.onSleep = cancel
	if code, _, stderr := h.runContext(ctx, "login", m.URL); code != ExitError || !strings.Contains(stderr, "interrupted") {
		t.Errorf("exit %d stderr %q", code, stderr)
	}
}

func TestLoginPromptsForServer(t *testing.T) {
	m := newMock(t, deviceRoutes("http://x/", `{"status":"approved","token":"ag_pat_new","name":"laptop"}`))
	h := newHarness(t)
	h.env["XDG_CONFIG_HOME"] = filepath.Join(h.home, "xdg")
	h.stdin = strings.NewReader(m.URL + "\n")
	if _, stderr := h.run(ExitOK, "login", "--profile", "test"); !strings.Contains(stderr, "server URL") {
		t.Error(stderr)
	}
	if _, err := os.Stat(filepath.Join(h.home, "xdg", "aradgate", "config.json")); err != nil {
		t.Error(err)
	}
	h.run(ExitAuth, "status")
	h.run(ExitOK, "status", "--profile", "test")
}

func TestStatusUnauthenticated(t *testing.T) {
	h := newHarness(t)
	if v := h.json(ExitAuth, "status"); v["authenticated"] != false || v["code"] != "UNAUTHENTICATED" {
		t.Error(v)
	}
	m := newMock(t, deviceRoutes("", ""))
	h = against(t, m.URL)
	v := h.json(ExitAuth, "status")
	if v["authenticated"] != false || v["server"] == nil || !strings.Contains(v["hint"].(string), envToken) {
		t.Error(v)
	}
}

func TestTokenStaysWithItsServer(t *testing.T) {
	a := newMock(t, map[string]http.HandlerFunc{"/": reply(200, `{}`)})
	b := newMock(t, map[string]http.HandlerFunc{"/": reply(200, `{}`)})
	h := newHarness(t)
	app := &App{Getenv: func(k string) string { return h.env[k] }}
	if err := app.saveConfig(&configFile{Profiles: map[string]*Profile{
		"default": {ServerURL: a.URL, Token: "token-a"}, "b": {ServerURL: b.URL, Token: "token-b"},
	}}); err != nil {
		t.Fatal(err)
	}
	h.run(ExitAuth, "event", "list", "--url", b.URL)
	if b.count() != 0 {
		t.Fatal("a request was sent with the token of another server")
	}
	h.run(ExitOK, "event", "list", "--url", a.URL+"/")
	h.run(ExitOK, "event", "list", "--profile", "b")
	if got := b.last(t).auth; got != "Bearer token-b" {
		t.Error(got)
	}
	h.env[envURL], h.env[envToken] = b.URL, "token-env"
	h.run(ExitOK, "event", "list")
	if got := b.last(t).auth; got != "Bearer token-env" {
		t.Error(got)
	}
	h.run(ExitOK, "event", "list", "--profile", "default")
	if got := a.last(t).auth; got != "Bearer token-a" {
		t.Error(got)
	}
	h.run(ExitAuth, "event", "list", "--profile", "unknown")
}

func TestDesktopDetection(t *testing.T) {
	for _, tc := range []struct {
		goos string
		env  map[string]string
		want bool
	}{
		{"darwin", nil, true}, {"windows", nil, true}, {"linux", nil, false},
		{"linux", map[string]string{"DISPLAY": ":0"}, true}, {"linux", map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, true},
		{"linux", map[string]string{"DISPLAY": ":0", "SSH_TTY": "/dev/pts/0"}, false}, {"darwin", map[string]string{"SSH_CONNECTION": "x"}, false},
	} {
		if got := desktopAvailable(tc.goos, func(k string) string { return tc.env[k] }); got != tc.want {
			t.Errorf("%s %v: %v", tc.goos, tc.env, got)
		}
	}
}

func sse(body string, block bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, body)
		w.(http.Flusher).Flush()
		if block {
			<-r.Context().Done()
		}
	}
}

func TestChannelLogs(t *testing.T) {
	const path = "GET /api/v1/ops/channel/logs"
	m := newMock(t, map[string]http.HandlerFunc{path: reply(200, `{"container":"dnf70","tail":2,"lines":[{"stream":"stdout","line":"one"},{"stream":"stderr","line":"\u001b[31mtwo"}]}`)})
	if stdout, _ := against(t, m.URL).run(ExitOK, "channel", "logs", "--tail", "2"); stdout != "one\ntwo\n" || m.last(t).query != "tail=2" {
		t.Errorf("%q %q", stdout, m.last(t).query)
	}

	const events = ": ping\n\ndata: {\"stream\":\"stdout\",\"line\":\"GeoIP Allow Country Code : CN\"}\n\n" +
		"data: {\"stream\":\"stderr\",\r\ndata: \"line\":\"failed\"}\r\n\r\n"
	const end = "event: end\ndata: {\"message\":\"log stream ended\"}\n\n"
	m = newMock(t, map[string]http.HandlerFunc{path: sse(events+end, false)})
	h := against(t, m.URL)
	if stdout, _ := h.run(ExitOK, "channel", "logs", "--follow"); stdout != "GeoIP Allow Country Code : CN\nfailed\n" {
		t.Errorf("%q", stdout)
	}
	if q := m.last(t).query; q != "follow=true&tail=200" {
		t.Error(q)
	}
	stdout, _ := h.run(ExitOK, "channel", "logs", "--follow", "--json")
	dec, n := json.NewDecoder(strings.NewReader(stdout)), 0
	for ; ; n++ {
		var l logLine
		if err := dec.Decode(&l); err == io.EOF {
			break
		} else if err != nil || l.Line == "" {
			t.Fatalf("%v in %q", err, stdout)
		}
	}
	if n != 2 {
		t.Errorf("%d lines in %q", n, stdout)
	}

	for body, code := range map[string]string{
		events: "LOG_STREAM_CLOSED",
		"event: stream-error\ndata: {\"message\":\"docker gone\"}\n\n": "docker gone",
	} {
		m := newMock(t, map[string]http.HandlerFunc{path: sse(body, false)})
		if _, stderr := against(t, m.URL).run(ExitError, "channel", "logs", "--follow", "--json"); !strings.Contains(stderr, code) {
			t.Errorf("want %s in %q", code, stderr)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m = newMock(t, map[string]http.HandlerFunc{path: func(w http.ResponseWriter, r *http.Request) {
		time.AfterFunc(50*time.Millisecond, cancel)
		sse(events, true)(w, r)
	}})
	if code, stdout, stderr := against(t, m.URL).runContext(ctx, "channel", "logs", "--follow"); code != ExitOK || !strings.Contains(stdout, "failed") {
		t.Errorf("exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

func TestLauncherBuild(t *testing.T) {
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for _, name := range []string{"aradgate-launcher.exe", "launcher.json"} {
		f, _ := zw.Create(name)
		_, _ = f.Write([]byte(name))
	}
	_ = zw.Close()
	broken := false
	m := newMock(t, map[string]http.HandlerFunc{
		"GET /api/v1/ops/launcher/config": reply(200, `{"server_name":"Saved","gateway_url":"http://gate.example.com:8080","hot_update_enabled":true,"include_assist":true}`),
		"POST /api/v1/ops/launcher/build": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", fmt.Sprint(archive.Len()))
			if broken {
				_, _ = w.Write(archive.Bytes()[:40])
				panic(http.ErrAbortHandler)
			}
			_, _ = w.Write(archive.Bytes())
		},
	})
	h := against(t, m.URL)
	out := filepath.Join(h.home, "launcher.zip")
	v := h.json(ExitOK, "launcher", "build", "--arch", "arm64", "--out", out, "--no-assist")
	if got, _ := os.ReadFile(out); !bytes.Equal(got, archive.Bytes()) || compact(v["files"]) != `["aradgate-launcher.exe","launcher.json"]` {
		t.Errorf("%d bytes, %v", len(got), v)
	}
	if got := compact(m.last(t).body); got != `{"arch":"arm64","gateway_url":"http://gate.example.com:8080","hot_update_enabled":true,"include_assist":false,"server_name":"Saved"}` {
		t.Error(got)
	}
	h.run(ExitOK, strings.Fields("ops launcher build --arch arm64 --out "+out+" --include-publickey --exe-name Play.exe --pvf-protection encrypt")...)
	if got := compact(m.last(t).body); got != `{"arch":"arm64","gateway_url":"http://gate.example.com:8080","hot_update_enabled":true,"include_assist":true,"include_publickey":true,"launcher_exe_name":"Play.exe","pvf_protection":"encrypt","server_name":"Saved"}` {
		t.Error(got)
	}
	for flag, want := range map[string]string{"--game-host=": "", "--game-host=game.example.com": "game.example.com"} {
		h.run(ExitOK, "launcher", "build", "--arch", "arm64", "--out", out, flag)
		if got := compact(m.last(t).body); !strings.Contains(got, `"game_host":"`+want+`"`) {
			t.Errorf("%s: %s", flag, got)
		}
	}
	h.run(ExitOK, "launcher", "build", "--arch", "arm64", "--out", out, "--game-host", "game.example.com")
	if got := compact(m.last(t).body); got != `{"arch":"arm64","game_host":"game.example.com","gateway_url":"http://gate.example.com:8080","hot_update_enabled":true,"include_assist":true,"server_name":"Saved"}` {
		t.Error(got)
	}
	broken = true
	h.run(ExitError, "launcher", "build", "--arch", "amd64", "--out", out)
	if got, _ := os.ReadFile(out); !bytes.Equal(got, archive.Bytes()) {
		t.Error("the previous package was destroyed")
	}
	if left, _ := filepath.Glob(filepath.Join(h.home, ".launcher.zip-*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

func TestExportsToFile(t *testing.T) {
	const bundle = `{"format":"aradgate.bag.v1","sha256":"abc"}`
	m := newMock(t, map[string]http.HandlerFunc{
		"GET /api/v1/gm/characters/5/bag/export": reply(200, bundle),
		"GET /api/v1/audit/logs/export":          reply(200, "{\"id\":1}\n{\"id\":2}\n"),
	})
	h := against(t, m.URL)
	if stdout, _ := h.run(ExitOK, "bag", "export", "5", "--container", "cargo"); stdout != bundle+"\n" {
		t.Errorf("%q", stdout)
	}
	for _, tc := range [][]string{
		{bundle + "\n", "bag", "export", "5"},
		{"{\"id\":1}\n{\"id\":2}\n", "log", "export"},
	} {
		out := filepath.Join(h.home, tc[1]+".out")
		v := h.json(ExitOK, append(tc[1:], "--out", out)...)
		if got, _ := os.ReadFile(out); string(got) != tc[0] || v["path"] != out || v["size_bytes"] != float64(len(tc[0])) {
			t.Errorf("%v: %q", v, got)
		}
	}
	h.run(ExitOK, "log", "export")
	if q := m.last(t).query; q != "format=jsonl" {
		t.Error(q)
	}
	h.run(ExitOK, "log", "export", "--json")
	if q := m.last(t).query; q != "format=json" {
		t.Error(q)
	}
}

func TestFailedRestartAfterDeploy(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{"/": reply(200, `{"action":"deploy","live_sha256":"x","restart":{"ok":false,"code":"DOCKER_UNAVAILABLE","error":"no docker"}}`)})
	stdout, stderr := against(t, m.URL).run(ExitError, "pvf", "deploy", "v1", "--restart", "--yes", "--json")
	if !strings.Contains(stdout, "live_sha256") || !strings.Contains(stderr, "DOCKER_UNAVAILABLE") || !strings.Contains(stderr, "the PVF is live") {
		t.Errorf("stdout %q stderr %q", stdout, stderr)
	}
}

func TestHelpAllAndGroupFlagSynopses(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"help", "--all"}, {"--help-all"}} {
		stdout, stderr := h.run(ExitOK, args...)
		if stderr != "" {
			t.Fatalf("%v unexpected stderr: %q", args, stderr)
		}
		for _, want := range []string{
			"aradgate pvf deploy <version_id>",
			"aradgate pvf download <version_id|live>",
			"aradgate pvf protection set",
			"--mode",
			"aradgate cdk create",
			"--cera",
			"aradgate launcher build",
			"--include-publickey",
			"--game-host",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("%v missing %q", args, want)
			}
		}
	}
	stdout, _ := h.run(ExitOK, "cdk", "--help")
	if !strings.Contains(stdout, "--cera") || !strings.Contains(stdout, "--format") {
		t.Errorf("cdk --help missing inline leaf flags:\n%s", stdout)
	}
}

func TestPVFDownload(t *testing.T) {
	const content = "plaintext pvf"
	hash := sha256.Sum256([]byte(content))
	sum := hex.EncodeToString(hash[:])
	etag, truncate := `"`+sum+`"`, false
	m := newMock(t, map[string]http.HandlerFunc{
		"GET /api/v1/ops/pvf/versions/{id}/download": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("ETag", etag)
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			if truncate {
				_, _ = io.WriteString(w, content[:4])
				_ = http.NewResponseController(w).Flush()
				panic(http.ErrAbortHandler)
			}
			_, _ = io.WriteString(w, content)
		},
	})
	h := against(t, m.URL)
	out := filepath.Join(h.home, "Script.pvf")
	for id, flag := range map[string]string{"live": "--out", "20260101-000000-0a1b2c3d": "-o"} {
		stdout, stderr := h.run(ExitOK, "pvf", "download", id, flag, out, "--json")
		var v map[string]any
		if err := json.Unmarshal([]byte(stdout), &v); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(out); string(got) != content || v["version_id"] != id || v["path"] != out || v["size_bytes"] != float64(len(content)) || v["sha256"] != sum {
			t.Errorf("%q %v", got, v)
		}
		if r := m.last(t); r.path != "/api/v1/ops/pvf/versions/"+id+"/download" || r.auth != "Bearer "+testToken {
			t.Errorf("%+v", r)
		}
		if !strings.Contains(stderr, "downloaded 100%") {
			t.Errorf("no progress: %q", stderr)
		}
	}

	_ = os.WriteFile(out, []byte("previous"), 0o600)
	for _, bad := range []string{`"` + strings.Repeat("0", 64) + `"`, ""} {
		etag = bad
		if stdout, stderr := h.run(ExitError, "pvf", "download", "live", "--out", out); stdout != "" || !strings.Contains(stderr, "the download is damaged") {
			t.Errorf("ETag %q: stdout %q stderr %q", bad, stdout, stderr)
		}
	}
	truncate = true
	if _, stderr := h.run(ExitError, "pvf", "download", "live", "--out", out); !strings.Contains(stderr, "interrupted") {
		t.Error(stderr)
	}
	if got, _ := os.ReadFile(out); string(got) != "previous" {
		t.Errorf("a failed download replaced the file with %q", got)
	}
	if left, _ := filepath.Glob(filepath.Join(h.home, ".Script.pvf-*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
}

func TestCeraOnlineRewardCLI(t *testing.T) {
	m := newMock(t, map[string]http.HandlerFunc{
		"GET /api/v1/gm/cera/online-reward": reply(200, `{"config":{"enabled":false,"interval_minutes":10,"cera":0,"cera_point":0,"exclude_bots":true},"running":false,"total_runs":0,"total_awards":0,"total_cera":0,"total_cera_point":0}`),
		"PUT /api/v1/gm/cera/online-reward": reply(200, `{"ok":true,"config":{"enabled":true,"interval_minutes":15,"cera":100,"cera_point":20,"exclude_bots":true},"running":true}`),
		"POST /api/v1/gm/cera/online-reward/run": func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["dry_run"] == true {
				reply(200, `{"dry_run":true,"action":"cera.online-reward.run","affected_count":2,"warnings":[]}`)(w, r)
				return
			}
			reply(200, `{"ok":true,"online_accounts":2,"awarded":2,"failed":0,"cera":100,"cera_point":20}`)(w, r)
		},
	})
	h := against(t, m.URL)

	h.run(ExitOK, "cera", "online-reward", "get", "--json")
	if r := m.last(t); r.method != "GET" || r.path != "/api/v1/gm/cera/online-reward" {
		t.Fatalf("unexpected get: %+v", r)
	}

	h.run(ExitUsage, "cera", "online-reward", "set")
	h.run(ExitUsage, "cera", "online-reward", "set", "--enable", "--disable")
	h.run(ExitOK, "cera", "online-reward", "set", "--enable", "--interval", "15", "--cera", "100", "--point", "20", "--json")
	if r := m.last(t); r.method != "PUT" || r.body["enabled"] != true || r.body["interval_minutes"] != float64(15) || r.body["cera"] != float64(100) || r.body["cera_point"] != float64(20) {
		t.Fatalf("unexpected set: %+v", r)
	}

	h.run(ExitNeedsConfirm, "cera", "online-reward", "run")
	h.run(ExitOK, "cera", "online-reward", "run", "--dry-run", "--json")
	h.run(ExitOK, "cera", "online-reward", "run", "--yes", "--json")
	if r := m.last(t); r.method != "POST" || r.path != "/api/v1/gm/cera/online-reward/run" {
		t.Fatalf("unexpected run: %+v", r)
	}
}
