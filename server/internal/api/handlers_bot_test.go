package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/bot"
	"github.com/aradgate/aradgate/internal/bot/bottest"
)

func (e *env) bot(method, path string, body any, status int) map[string]any {
	e.t.Helper()
	return e.call(e.admin, method, "/api/v1/bot"+path, body, status)
}

func (e *env) eq(v any, want string, path ...string) {
	e.t.Helper()
	if got := fmt.Sprint(obj(v, path...)); got != want {
		e.t.Fatalf("%s: got %q, want %q", strings.Join(path, "."), got, want)
	}
}

func (e *env) waitBots(what string, ok func(st map[string]any) bool) {
	e.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		st := e.bot("GET", "/status", nil, 200)
		if ok(st) {
			return
		}
		if time.Now().After(end) {
			e.t.Fatalf("timed out waiting for %s: %v", what, st)
		}
	}
}

func online(n float64) func(map[string]any) bool {
	return func(st map[string]any) bool { return st["online"] == n }
}

func (e *env) lastBotAudit(action, status string) map[string]any {
	e.t.Helper()
	entry := obj(e.call(e.admin, "GET", "/api/v1/audit/logs?module=bot&page_size=1", nil, 200), "items", "0").(map[string]any)
	e.eq(entry, action, "action")
	e.eq(entry, status, "status")
	return entry
}

func TestBotEndpoints(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setup()
	ch := bottest.Listen(t, "")

	st := e.bot("GET", "/status", nil, 200)
	e.eq(st, "false", "enabled")
	e.eq(st, "0", "total")
	e.eq(st, "10011", "config", "channel_port")
	e.eq(e.bot("POST", "/start", m{}, 409), "BOT_ENGINE_DISABLED", "code")
	e.lastBotAudit("start", "failed")

	cfg := e.bot("PUT", "/config", m{"enabled": true, "channel_host": ch.Host(), "channel_port": ch.Port(), "ramp_per_sec": 50, "phrases": []string{"欢迎"}}, 200)
	e.eq(cfg, "true", "ok")
	e.eq(cfg, "欢迎", "config", "phrases", "0")
	e.eq(cfg, "1", "config", "zones", "0", "village")
	changes := obj(e.lastBotAudit("config.update", "success"), "params", "changes").(map[string]any)
	if _, ok := changes["zones"]; ok || len(changes) != 5 {
		t.Errorf("audited changes: %v", changes)
	}
	e.bot("PUT", "/config", m{"ramp_per_sec": 0}, 400)
	e.lastBotAudit("config.update", "failed")

	for uid := 1; uid <= 3; uid++ {
		saved := e.bot("POST", "/roster", m{"uid": uid, "charac_no": uid * 10, "group": []string{"a", "a", "b"}[uid-1], "outfit": m{"equipment": []int{101}, "pet": 7}}, 200)
		e.eq(saved, "STOP", "bot", "state")
		if saved["warning"] == "" {
			t.Error("no warning about the missing verification")
		}
	}
	e.lastBotAudit("roster.save", "success")
	e.bot("POST", "/roster", m{"uid": 4}, 400)
	e.lastBotAudit("roster.save", "failed")

	e.eq(e.bot("POST", "/start", m{"group": "a"}, 200), "2", "started")
	e.waitBots("group a", online(2))
	e.eq(e.bot("POST", "/start", m{"count": 1}, 200), "[3]", "uids")
	e.waitBots("all", online(3))
	roster := e.bot("GET", "/roster", nil, 200)
	e.eq(roster, "3", "meta", "total")
	e.eq(roster, "RUN", "items", "0", "state")
	e.eq(roster, "[101]", "items", "0", "outfit", "equipment")

	keys := e.server.gateway.Keys()
	want, err := keys.Sign(1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ch.Packets(bot.OpLogin) {
		found = found || p.Token == want
	}
	if !found {
		t.Error("no login used the token of UID 1")
	}

	e.eq(e.bot("POST", "/say", m{"text": "大家好", "bot_uids": []int{1, 9}}, 200), "1", "sent")
	e.eq(e.bot("POST", "/say", m{"text": "all"}, 200), "3", "sent")
	e.eq(e.lastBotAudit("say", "success"), "all", "params", "text")
	e.waitBots("the chat", func(map[string]any) bool { return len(ch.Packets(bot.OpChat)) == 4 })
	e.bot("POST", "/say", m{"text": " "}, 400)

	e.bot("POST", "/stop", m{}, 400)
	e.eq(e.bot("POST", "/stop", m{"count": 1}, 200), "[3]", "uids")
	e.waitBots("one gone", online(2))
	e.bot("DELETE", "/roster/1", nil, 200)
	e.eq(e.lastBotAudit("roster.remove", "success"), "uid:1", "target")
	e.bot("DELETE", "/roster/1", nil, 404)
	e.bot("DELETE", "/roster/x", nil, 400)
	e.eq(e.bot("POST", "/stop", m{"all": true}, 200), "1", "stopped")
	e.lastBotAudit("stop", "success")
	e.waitBots("nobody", online(0))
	e.eq(e.bot("POST", "/say", m{"text": "hi"}, 409), "BOT_NOT_ONLINE", "code")
	e.lastBotAudit("say", "failed")
}

func TestBotScope(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setup()
	gm, _ := e.token("gm:read", "gm:write")
	bots, _ := e.token("bot:manage")
	for _, p := range []string{"GET /status", "PUT /config", "POST /start", "POST /stop", "POST /say", "GET /roster", "POST /roster", "DELETE /roster/1"} {
		method, path, _ := strings.Cut(p, " ")
		e.call(anon, method, "/api/v1/bot"+path, `{}`, 401)
		e.call(anon, method, "/api/v1/bot"+path, `{}`, 403, "Authorization", "Bearer "+gm)
	}
	e.call(anon, "GET", "/api/v1/bot/status", nil, 200, "Authorization", "Bearer "+bots)
}

func TestBotRosterAndGMFilter(t *testing.T) {
	e := newGMEnv(t)
	owned := func() {
		e.query("SELECT COUNT(*) FROM taiwan_cain.charac_info c", testUID).WillReturnRows(rows(1, 1))
		e.query("ORDER BY c.charac_no DESC", testUID, 200, 0).WillReturnRows(characterRow(false))
	}
	search := func(want string) {
		t.Helper()
		if want == "excluded" {
			e.query("AND NOT (a.UID IN (?))", "%alice%", testUID).WillReturnRows(rows(1, 0))
			e.query("AND NOT (a.UID IN (?))", "%alice%", testUID, "alice", 50, 0).WillReturnRows(rows(8))
		} else {
			e.query("SELECT COUNT(*)", "%alice%").WillReturnRows(rows(1, 1))
			e.query("FROM d_taiwan.accounts a", "%alice%", "alice", 50, 0).WillReturnRows(accountRow(false))
		}
		e.api("GET", "/accounts?q=alice&exclude_bots=true", nil, 200)
	}
	search("listed")

	owned()
	saved := e.bot("POST", "/roster", m{"uid": testUID, "charac_no": testCID, "enabled": false}, 200)
	e.check(saved, "剑圣", "bot", "charac_name")
	e.check(saved, "alice", "bot", "account_name")
	e.check(saved, "", "warning")
	search("excluded")

	owned()
	e.bot("POST", "/roster", m{"uid": testUID, "charac_no": 999}, 400)
	e.check(e.bot("POST", "/roster", m{"uid": testUID, "group": "x"}, 200), "101", "bot", "charac_no")

	e.bot("DELETE", fmt.Sprintf("/roster/%d", testUID), nil, 200)
	search("listed")
}

func TestBotsReturnAfterRestart(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setup()
	ch := bottest.Listen(t, "")
	e.bot("PUT", "/config", m{"enabled": true, "auto_online_on_restart": true, "channel_host": ch.Host(), "channel_port": ch.Port()}, 200)
	e.bot("POST", "/roster", m{"uid": 1, "charac_no": 10}, 200)
	if err := e.server.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := newServer(e.cfg, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	e.server = s
	e.http.Config.Handler = s
	e.waitBots("the bot to return", online(1))
	entry := e.lastBotAudit("auto_online", "success")
	e.eq(entry, "system", "actor_type")
	e.eq(entry, "1", "params", "started")
}
