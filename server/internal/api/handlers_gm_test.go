package api

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	driverpkg "github.com/go-sql-driver/mysql"

	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/pvf/pvftest"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

type gmEnv struct {
	*env
	mock    sqlmock.Sqlmock
	players sqlmock.Sqlmock
}

type m = map[string]any

func newGMEnv(t *testing.T) *gmEnv {
	t.Helper()
	t.Parallel()
	e := newEnv(t, nil)
	if err := os.WriteFile(e.cfg.GamePVFPath, pvftest.Sample().Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	e.server.gm.Close()
	e.server.gm = gm.NewService(mysql.New(db), e.server.store, e.server.items)
	e.server.gm.SetOnlineRewardHook(e.server.recordOnlineRewardRun())
	e.setup()
	e.indexItems()
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil && !t.Failed() {
			t.Error(err)
		}
	})
	return &gmEnv{env: e, mock: mock}
}

func (e *gmEnv) api(method, path string, body any, status int) map[string]any {
	e.t.Helper()
	return e.call(e.admin, method, "/api/v1/gm"+path, body, status)
}

func (e *gmEnv) check(v any, want string, path ...string) {
	e.t.Helper()
	if got := fmt.Sprint(obj(v, path...)); got != want {
		e.t.Fatalf("%s: got %q, want %q", strings.Join(path, "."), got, want)
	}
}

func (e *gmEnv) audited(action, status string) map[string]any {
	e.t.Helper()
	entry := obj(e.call(e.admin, "GET", "/api/v1/audit/logs?module=gm&page_size=1", nil, 200), "items", "0")
	e.check(entry, action, "action")
	e.check(entry, status, "status")
	return entry.(map[string]any)
}

func (e *gmEnv) query(sql string, args ...driver.Value) *sqlmock.ExpectedQuery {
	q := e.mock.ExpectQuery(regexp.QuoteMeta(sql))
	if len(args) > 0 {
		q.WithArgs(args...)
	}
	return q
}

func (e *gmEnv) exec(sql string, args ...driver.Value) *sqlmock.ExpectedExec {
	x := e.mock.ExpectExec(regexp.QuoteMeta(sql))
	if len(args) > 0 {
		x.WithArgs(args...)
	}
	return x.WillReturnResult(sqlmock.NewResult(1, 1))
}

func rows(n int, vals ...driver.Value) *sqlmock.Rows {
	cols := make([]string, n)
	for i := range cols {
		cols[i] = fmt.Sprintf("c%d", i)
	}
	r := sqlmock.NewRows(cols)
	for i := 0; i+n <= len(vals); i += n {
		r.AddRow(vals[i : i+n]...)
	}
	return r
}

const (
	testUID = int64(18000001)
	testCID = int64(101)
)

func accountRow(online bool) *sqlmock.Rows {
	return rows(8, testUID, []byte("alice"), "123", online, int64(11), "203.0.113.7", "2026-01-02 03:04:05", false)
}

func characterRow(online bool) *sqlmock.Rows {
	return rows(13, testCID, []byte("剑圣"), testUID, []byte("alice"), int64(60), int64(0), int64(17), int64(0), int64(5), online, int64(11), "2026-01-01 00:00:00", "0000-00-00 00:00:00")
}

func (e *gmEnv) expectAccount(online bool) {
	e.query("FROM d_taiwan.accounts a", testUID).WillReturnRows(accountRow(online))
}

func (e *gmEnv) expectCharacter(online, guarded bool) {
	e.query("FROM taiwan_cain.charac_info c", testCID).WillReturnRows(characterRow(online))
	if guarded {
		r := rows(3)
		if online {
			r = rows(3, int64(11), "2026-01-02 03:04:05", "203.0.113.7")
		}
		e.query("FROM taiwan_login.login_account_3 WHERE m_id = ? AND login_status = 1", testUID).WillReturnRows(r)
	}
}

func TestItemIndexAndSearch(t *testing.T) {
	e := newGMEnv(t)
	st := e.api("GET", "/items/index", nil, 200)
	e.check(st, "8", "total")
	e.check(st, "8", "added")
	e.check(st, "manual", "trigger")
	for path, want := range map[string]string{
		"q=10001": "10001", "q=" + "%E6%97%A0%E5%BD%B1%E5%89%91": "10001", "q=party": "20001", "category=material": "3037", "category=weapon": "10001",
		"category=creature_equip": "30003", "q=10001&category=avatar": "<nil>",
	} {
		e.check(e.api("GET", "/items/search?"+path, nil, 200), want, "items", "0", "item_id")
	}
	page := e.api("GET", "/items/search?page=2&page_size=3", nil, 200)
	e.check(page, "map[page:2 page_size:3 total:7]", "meta")
	e.api("GET", "/items/search?page=x", nil, 400)
	e.audited("items.index", "success")
}

func TestDeployAndRollbackReindex(t *testing.T) {
	e := newGMEnv(t)
	b := pvftest.Sample()
	b.Script("stackable/stackable.lst", 9999, "new.stk")
	b.Script("stackable/new.stk", pvftest.Label("[name]"), "Brand New Thing")
	id := e.uploadPVF(string(b.Bytes()))
	res := e.call(e.admin, "POST", "/api/v1/ops/pvf/versions/"+id+"/deploy", nil, 200)
	finished := func(added string) func(map[string]any) bool {
		return func(st map[string]any) bool {
			return st["status"] == "completed" && st["trigger"] == "deploy" && fmt.Sprint(st["added"]) == added
		}
	}
	e.waitIndex(finished("1"))
	e.check(e.api("GET", "/items/search?q=brand", nil, 200), "9999", "items", "0", "item_id")
	e.check(e.api("GET", "/items/search?q=3037", nil, 200), "0", "meta", "total")
	e.call(e.admin, "POST", "/api/v1/ops/pvf/versions/"+res["backup_version_id"].(string)+"/rollback", nil, 200)
	e.waitIndex(finished("2"))
	e.check(e.api("GET", "/items/search?q=9999", nil, 200), "0", "meta", "total")
}

func TestGMScopesAndDatabaseDown(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setup()
	read, _ := e.token("gm:read")
	for _, p := range []string{"POST /mail/send", "POST /items/index", "PUT /cera/ratio", "PUT /cera/online-reward", "POST /cera/online-reward/run", "DELETE /events/1", "PUT /characters/1/bag/equip"} {
		method, path, _ := strings.Cut(p, " ")
		e.call(anon, method, "/api/v1/gm"+path, `{}`, 403, "Authorization", "Bearer "+read)
	}
	presets := e.call(anon, "GET", "/api/v1/gm/events/presets", nil, 200, "Authorization", "Bearer "+read)
	if len(presets["items"].([]any)) < 15 || len(presets["catalog"].([]any)) != 0 {
		t.Fatalf("%v", presets)
	}
	ratio := e.call(e.admin, "GET", "/api/v1/gm/cera/ratio", nil, 200)
	if v, ok := ratio["cera_per_unit"]; !ok || v != nil {
		t.Fatalf("%v", ratio)
	}
	if st := e.call(e.admin, "GET", "/api/v1/gm/items/index", nil, 200); st["status"] != "idle" {
		t.Fatalf("%v", st)
	}
	for _, p := range []string{"GET /accounts", "GET /accounts/1", "GET /characters?mode=online", "GET /mail", "GET /events", "GET /characters/1/bag/equip", "GET /characters/1/bag/export",
		"POST /accounts/1/unlock-nightmare", "POST /characters/1/actions/infinite-weight", "POST /mail/prune-claimed"} {
		method, path, _ := strings.Cut(p, " ")
		if got := e.call(e.admin, method, "/api/v1/gm"+path, nil, 503); got["code"] != "GAME_DB_UNAVAILABLE" {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestAccountEndpoints(t *testing.T) {
	e := newGMEnv(t)
	if _, err := e.server.store.DB().Exec("INSERT INTO bot_registry (uid, charac_no, created_at) VALUES (?, 1, 0)", testUID); err != nil {
		t.Fatal(err)
	}
	e.query("SELECT COUNT(*)", "%al||i%", testUID).WillReturnRows(rows(1, 1))
	e.query("AND NOT (a.UID IN (?))", "%al||i%", testUID, "al|i", 50, 0).WillReturnRows(accountRow(true))
	list := e.api("GET", "/accounts?q=al%7Ci", nil, 200)
	e.check(list, "alice", "items", "0", "account_name")
	e.check(list, "true", "items", "0", "is_bot")
	e.check(list, "true", "items", "0", "is_online")

	e.expectAccount(false)
	e.query("SELECT cera", "18000001").WillReturnRows(rows(2, int64(500), "2025-01-01 00:00:00"))
	e.query("SELECT cera_point", "18000001").WillReturnRows(rows(1))
	e.query("FROM d_taiwan.member_punish_info", testUID).WillReturnRows(rows(3, "2026-01-01 00:00:00", "9999-12-31 23:59:59", []byte("cheat")))
	e.query("SELECT count FROM d_taiwan.limit_create_character", testUID).WillReturnRows(rows(1, 2))
	e.query("SELECT COUNT(*) FROM taiwan_cain.charac_info c", testUID).WillReturnRows(rows(1, 1))
	e.query("ORDER BY c.charac_no DESC", testUID, 200, 0).WillReturnRows(characterRow(false))
	d := e.api("GET", "/accounts/18000001", nil, 200)
	e.check(d, "500", "cera")
	e.check(d, "0", "cera_point")
	e.check(d, "0", "channel_no")
	e.check(d, "map[banned:true end_time:9999-12-31 23:59:59 permanent:true reason:cheat start_time:2026-01-01 00:00:00]", "ban")
	e.check(d, "剑魂·一次觉醒", "characters", "0", "job_name")
	e.check(d, "<nil>", "characters", "0", "last_play_at")

	e.expectAccount(false)
	e.exec("UPDATE d_taiwan.accounts SET password = ? WHERE UID = ?", gateway.HashPassword("secret99"), testUID)
	e.api("POST", "/accounts/18000001/password", m{"password": "secret99"}, 200)
	if raw, _ := json.Marshal(e.audited("account.password", "success")); strings.Contains(string(raw), "secret99") {
		t.Fatalf("the password is in the audit log: %s", raw)
	}
	e.api("POST", "/accounts/18000001/password", m{"password": "short"}, 400)
	e.audited("account.password", "failed")

	e.expectAccount(true)
	e.exec("INSERT INTO d_taiwan.member_punish_info", testUID, int64(49), "cheat")
	e.query("FROM d_taiwan.member_punish_info", testUID).WillReturnRows(rows(3, "2026-01-01 00:00:00", "2026-01-03 01:00:00", []byte("cheat")))
	ban := e.api("POST", "/accounts/18000001/ban", m{"banned": true, "reason": "cheat", "duration_days": 2, "duration_hours": 1, "permanent": false}, 200)
	e.check(ban, "true", "banned")
	e.check(e.audited("account.ban", "success"), "cheat", "params", "reason")
	e.expectAccount(false)
	e.exec("SET apply_flag = 0", testUID)
	e.check(e.api("POST", "/accounts/18000001/ban", m{"banned": false}, 200), "false", "banned")
	e.audited("account.unban", "success")
	for _, body := range []m{{}, {"banned": true, "permanent": false}, {"banned": true, "duration_hours": -1}, {"banned": true, "reason": strings.Repeat("x", 101)}} {
		e.api("POST", "/accounts/18000001/ban", body, 400)
	}

	e.expectAccount(false)
	e.query("SELECT count", testUID).WillReturnRows(rows(1, 4))
	e.exec("UPDATE d_taiwan.limit_create_character SET count = 0 WHERE m_id = ?", testUID)
	e.check(e.api("POST", "/accounts/18000001/reset-create-limit", nil, 200), "4", "previous_count")
	e.audited("account.reset-create-limit", "success")

	e.expectAccount(false)
	e.query("SELECT dungeon", testUID).WillReturnRows(rows(1, "1|3"))
	e.exec("INSERT INTO taiwan_cain.member_dungeon", testUID, sqlmock.AnyArg())
	e.api("POST", "/accounts/18000001/unlock-nightmare", nil, 200)
	e.audited("account.unlock-nightmare", "success")
	e.query("FROM d_taiwan.accounts a", int64(7)).WillReturnRows(rows(8))
	e.api("POST", "/accounts/7/unlock-nightmare", nil, 404)
}

func TestCharacterListOnline(t *testing.T) {
	e := newGMEnv(t)
	hint := func() *sqlmock.ExpectedQuery { return e.query("event_1306_account_reward", testUID) }
	chars := func() {
		e.query("FROM taiwan_cain.charac_info WHERE delete_flag = 0", testUID).WillReturnRows(rows(2, testUID, int64(55), testUID, testCID))
	}
	e.query("SELECT DISTINCT m_id").WillReturnRows(rows(1, testUID))
	hint().WillReturnRows(rows(2, testUID, testCID))
	chars()
	e.query("SELECT COUNT(*)", testCID).WillReturnRows(rows(1, 1))
	e.query("FROM taiwan_cain.charac_info c", testCID, 50, 0).WillReturnRows(characterRow(true))
	hint().WillReturnError(&driverpkg.MySQLError{Number: 1146})
	chars()
	list := e.api("GET", "/characters?mode=online", nil, 200)
	e.check(list, "101", "items", "0", "charac_no")
	e.check(list, "true", "items", "0", "account_online")
	e.check(list, "false", "items", "0", "is_online")
	e.api("GET", "/characters?mode=nope", nil, 400)
}

func TestOnlineWriteProtection(t *testing.T) {
	e := newGMEnv(t)
	const action = "/characters/101/actions/"
	protected := map[string]m{
		"rename": {"name": "x"}, "clear-inventory": {}, "clear-avatar": {}, "clear-creature": {}, "infinite-weight": {}, "unlock-slots": {},
		"max-subjob": {}, "change-job": {"job": 0, "grow_type": 1}, "set-pvp-level": {"level": 1}, "set-level": {"level": 1},
	}
	for name, params := range protected {
		e.expectCharacter(true, true)
		got := e.api("POST", action+name, m{"params": params}, 409)
		e.check(got, "CHARACTER_ONLINE", "code")
		e.check(got, "11", "details", "channel_no")
		e.check(got, "require_offline", "details", "tier")
		e.check(e.audited("character."+name, "failed"), "false", "params", "force_online")
	}
	e.expectCharacter(true, true)
	e.api("PUT", "/characters/101/bag/equip", m{"items": []m{{"slot": 0, "item_id": 0}}}, 409)
	e.audited("bag.update", "failed")

	e.expectCharacter(true, true)
	e.exec("UPDATE taiwan_cain.charac_info SET lev = ?", 70, testCID)
	res := e.api("POST", action+"set-level", m{"force_online": true, "params": m{"level": 70}}, 200)
	e.check(res, "true", "force_online")
	e.check(res, "70", "after", "level")
	entry := e.audited("character.set-level", "success")
	e.check(entry, "true", "params", "force_online")
	e.check(entry, "true", "params", "was_online")

	e.expectCharacter(true, true)
	e.query("SELECT COUNT(*) FROM taiwan_cain_2nd.user_items WHERE charac_no = ? AND stat = 0 AND slot > 9", testCID).WillReturnRows(rows(1, 42))
	dry := e.api("POST", action+"clear-avatar", m{"dry_run": true}, 200)
	e.check(dry, "42", "affected_count")
	e.check(dry, "true", "dry_run")
	if n := len(dry["warnings"].([]any)); n != 2 {
		t.Fatalf("%v", dry["warnings"])
	}
	e.audited("character.set-level", "success")

	e.query("FROM taiwan_cain.charac_info c", testCID).WillReturnRows(characterRow(false))
	e.query("FROM taiwan_login.login_account_3").WillReturnError(errors.New("table is damaged"))
	e.api("POST", action+"infinite-weight", nil, 500)

	e.expectCharacter(true, false)
	e.exec("INSERT INTO taiwan_cain_2nd.letter")
	e.exec("INSERT INTO taiwan_cain_2nd.postal")
	e.api("POST", "/mail/send", m{"charac_no": 101, "title": "hi", "attachments": []m{{"kind": "gold_only", "gold": 5}}}, 200)
	e.audited("mail.send", "success")
}

func TestCharacterActions(t *testing.T) {
	e := newGMEnv(t)
	act := func(name string, params m, status int) map[string]any {
		t.Helper()
		return e.api("POST", "/characters/101/actions/"+name, m{"params": params}, status)
	}
	e.expectCharacter(false, true)
	e.query("SELECT charac_no FROM taiwan_cain.charac_info", "新名字", testCID).WillReturnRows(rows(1))
	e.exec("SET charac_name = CAST(? AS BINARY)", "新名字", testCID)
	e.check(act("rename", m{"name": "新名字"}, 200), "剑圣", "before", "charac_name")
	e.expectCharacter(false, true)
	e.query("SELECT charac_no FROM taiwan_cain.charac_info").WillReturnRows(rows(1, 7))
	e.check(act("rename", m{"name": "taken"}, 409), "NAME_EXISTS", "code")
	e.expectCharacter(false, true)
	e.query("SELECT charac_no FROM taiwan_cain.charac_info").WillReturnRows(rows(1))
	e.exec("SET charac_name").WillReturnError(&driverpkg.MySQLError{Number: 1062})
	e.check(act("rename", m{"name": "raced"}, 409), "NAME_EXISTS", "code")

	e.expectCharacter(false, true)
	e.query("SELECT inven_weight").WillReturnRows(rows(1, 48000))
	e.exec("SET inven_weight = ?", 98760000, testCID)
	act("infinite-weight", nil, 200)
	e.expectCharacter(false, true)
	e.query("SELECT add_slot_flag").WillReturnRows(rows(1, 1))
	e.exec("UPDATE taiwan_cain.charac_stat SET add_slot_flag = ?", 3, testCID)
	act("unlock-slots", nil, 200)
	e.expectCharacter(false, true)
	e.query("SELECT expert_job_exp").WillReturnRows(rows(1, 0))
	e.exec("INSERT INTO taiwan_cain.charac_expert_job", testCID, 999999999)
	e.exec("SET expert_job_exp = ?", 2054, testCID)
	e.exec("SET expert_job = ?", 2, testCID)
	act("max-subjob", m{"expert_job": 2}, 200)
	e.expectCharacter(false, true)
	e.exec("SET job = ?, grow_type = ?", 8, 34, testCID)
	e.check(act("change-job", m{"job": 8, "grow_type": 2, "awakening": 2}, 200), "冰结师·二次觉醒", "after", "job_name")
	e.expectCharacter(false, true)
	e.exec("INSERT INTO taiwan_cain.pvp_result", testCID, 34)
	act("set-pvp-level", m{"level": 34}, 200)
	e.expectCharacter(false, true)
	e.query("SELECT COUNT(*) FROM taiwan_cain_2nd.creature_items").WillReturnRows(rows(1, 6))
	e.exec("DELETE FROM taiwan_cain_2nd.creature_items WHERE charac_no = ? AND stat = 0 AND slot <> 238", testCID).WillReturnResult(sqlmock.NewResult(0, 6))
	act("clear-creature", nil, 200)
	e.check(e.audited("character.clear-creature", "success"), "6", "params", "affected_count")
}

func TestInvalidActions(t *testing.T) {
	e := newGMEnv(t)
	for _, bad := range []struct {
		name   string
		params m
	}{
		{"rename", m{"name": "a b"}}, {"rename", nil}, {"max-subjob", nil}, {"change-job", m{"job": 11, "grow_type": 0}}, {"change-job", m{"job": 6, "grow_type": 3}},
		{"change-job", m{"job": 0, "grow_type": 16}}, {"change-job", m{"job": 0}}, {"set-pvp-level", m{"level": 35}}, {"set-level", m{"level": 0}}, {"set-level", m{"lvl": 5}},
	} {
		e.expectCharacter(false, true)
		e.api("POST", "/characters/101/actions/"+bad.name, m{"params": bad.params}, 400)
	}
	e.api("POST", "/characters/101/actions/explode", nil, 404)
}

func TestCeraEndpoints(t *testing.T) {
	e := newGMEnv(t)
	balance := func(cera, point int) {
		e.query("SELECT cera", "18000001").WillReturnRows(rows(2, cera, nil))
		e.query("SELECT cera_point", "18000001").WillReturnRows(rows(1, point))
	}
	e.check(e.api("POST", "/cera/recharge", m{"uid": testUID, "units": 2}, 409), "RATIO_NOT_SET", "code")
	e.api("PUT", "/cera/ratio", m{"cera_per_unit": 0, "cera_point_per_unit": 0}, 400)
	e.api("PUT", "/cera/ratio", m{"cera_per_unit": 1000, "cera_point_per_unit": 100}, 200)
	e.audited("cera.ratio", "success")
	e.check(e.api("GET", "/cera/ratio", nil, 200), "100", "cera_point_per_unit")

	e.expectAccount(true)
	balance(10, 1)
	e.exec("INSERT INTO taiwan_billing.cash_cera (", "18000001", 2000)
	e.exec("INSERT INTO taiwan_billing.cash_cera_point", "18000001", 200)
	balance(2010, 201)
	res := e.api("POST", "/cera/recharge", m{"uid": testUID, "units": 2}, 200)
	e.check(res, "2010", "cera")
	e.check(res, "200", "added_cera_point")
	e.check(e.audited("cera.recharge", "success"), "[10 1]", "params", "balance_before")

	e.expectAccount(true)
	balance(10, 1)
	e.exec("INSERT INTO taiwan_billing.cash_cera (")
	e.exec("INSERT INTO taiwan_billing.cash_cera_point").WillReturnError(errors.New("disk full"))
	e.exec("SET cera = cera - ?", 5, "18000001", 5)
	e.api("POST", "/cera/recharge", m{"uid": testUID, "cera": 5, "cera_point": 5}, 500)
	e.audited("cera.recharge", "failed")
	for _, bad := range []m{{"uid": testUID}, {"uid": testUID, "cera": -5}, {"cera": 5}, {"uid": testUID, "cera": 5, "units": 1}, {"uid": testUID, "cera": 1_000_000_000}} {
		e.api("POST", "/cera/recharge", bad, 400)
	}

	e.expectAccount(false)
	balance(10, 1)
	dry := e.api("POST", "/cera/init", m{"uid": testUID, "dry_run": true}, 200)
	e.check(dry, "10", "preview", "previous_cera")
	e.expectAccount(false)
	balance(10, 1)
	e.exec("UPDATE cera = VALUES(cera)", "18000001", 0)
	e.exec("UPDATE cera_point = VALUES(cera_point)", "18000001", 0)
	e.check(e.api("POST", "/cera/init", m{"uid": testUID}, 200), "0", "cera")
	e.audited("cera.init", "success")
}

func TestOnlineRewardEndpoints(t *testing.T) {
	e := newGMEnv(t)
	read, _ := e.token("gm:read")

	st := e.call(anon, "GET", "/api/v1/gm/cera/online-reward", nil, 200, "Authorization", "Bearer "+read)
	e.check(st, "false", "running")
	e.check(st, "10", "config", "interval_minutes")
	e.check(st, "true", "config", "exclude_bots")

	e.api("PUT", "/cera/online-reward", m{"enabled": true}, 400)
	e.api("PUT", "/cera/online-reward", m{"interval_minutes": 0}, 400)
	e.api("POST", "/cera/online-reward/run", nil, 400)

	updated := e.api("PUT", "/cera/online-reward", m{
		"enabled":          false,
		"interval_minutes": 15,
		"cera":             120,
		"cera_point":       30,
		"exclude_bots":     true,
	}, 200)
	e.check(updated, "true", "ok")
	e.check(updated, "false", "running")
	e.check(updated, "15", "config", "interval_minutes")
	e.check(updated, "120", "config", "cera")
	e.audited("cera.online-reward.config", "success")

	e.query("SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l").WillReturnRows(rows(1, testUID))
	dry := e.api("POST", "/cera/online-reward/run", m{"dry_run": true}, 200)
	e.check(dry, "true", "dry_run")
	e.check(dry, "1", "affected_count")

	e.query("SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l").WillReturnRows(rows(1, testUID))
	e.exec("INSERT INTO taiwan_billing.cash_cera", "18000001", int64(120), int64(999999999), int64(999999999), int64(999999999), int64(999999999))
	e.exec("INSERT INTO taiwan_billing.cash_cera_point", "18000001", int64(30), int64(999999999), int64(999999999), int64(999999999), int64(999999999))
	run := e.api("POST", "/cera/online-reward/run", nil, 200)
	e.check(run, "true", "ok")
	e.check(run, "1", "awarded")
	e.check(run, "0", "failed")
	e.audited("cera.online-reward.run", "success")

	after := e.api("GET", "/cera/online-reward", nil, 200)
	e.check(after, "1", "total_runs")
	e.check(after, "1", "total_awards")
	e.check(after, "120", "total_cera")
	e.check(after, "30", "total_cera_point")
}

func TestMailSendUndoesPartialDelivery(t *testing.T) {
	e := newGMEnv(t)
	e.expectCharacter(false, false)
	e.exec("INSERT INTO taiwan_cain_2nd.user_items", testCID, 20001, "9999-12-31 23:59:59").WillReturnResult(sqlmock.NewResult(501, 1))
	e.exec("INSERT INTO taiwan_cain_2nd.creature_items", testCID, 30002, "9999-12-31 23:59:59", 1).WillReturnResult(sqlmock.NewResult(601, 1))
	e.exec("INSERT INTO taiwan_cain_2nd.letter", testCID, "hi", "text").WillReturnResult(sqlmock.NewResult(701, 1))
	e.exec("INSERT INTO taiwan_cain_2nd.postal", "hi", testCID, 20001, 501, 0, 0, 0, 0, "0000-00-00 00:00:00", 1, 0, 0, 701, 0, 0).WillReturnResult(sqlmock.NewResult(801, 1))
	e.exec("INSERT INTO taiwan_cain_2nd.postal", "hi", testCID, 30002, 601, 0, 0, 0, 0, "0000-00-00 00:00:00", 0, 0, 1, 701, 0, 0).WillReturnError(errors.New("table is full"))
	e.exec("DELETE FROM taiwan_cain_2nd.postal WHERE postal_id IN (?)", 801)
	e.exec("DELETE FROM taiwan_cain_2nd.letter WHERE letter_id IN (?)", 701)
	e.exec("DELETE FROM taiwan_cain_2nd.user_items WHERE ui_id IN (?)", 501)
	e.exec("DELETE FROM taiwan_cain_2nd.creature_items WHERE ui_id IN (?)", 601)
	e.api("POST", "/mail/send", m{"charac_no": 101, "title": "hi", "body": "text", "attachments": []m{{"kind": "avatar", "item_id": 20001}, {"kind": "creature", "item_id": 30002}}}, 500)
	e.audited("mail.send", "failed")

	e.check(e.api("POST", "/mail/send", m{"charac_no": 101, "title": "hi", "attachments": []m{{"kind": "basic", "item_id": 20001}}}, 400), "KIND_MISMATCH", "code")
	e.check(e.api("POST", "/mail/send", m{"charac_no": 101, "title": "hi", "attachments": []m{{"kind": "basic", "item_id": 4}}}, 400), "UNKNOWN_ITEM", "code")
	for _, bad := range []m{
		{"charac_no": 101, "title": "hi"}, {"charac_no": 101, "title": " ", "attachments": []m{{"kind": "gold_only", "gold": 1}}},
		{"title": "hi", "attachments": []m{{"kind": "gold_only", "gold": 1}}}, {"charac_no": 101, "title": "😀", "attachments": []m{{"kind": "gold_only", "gold": 1}}},
		{"charac_no": 101, "title": "hi", "body": strings.Repeat("长", 86), "attachments": []m{{"kind": "gold_only", "gold": 1}}},
	} {
		e.api("POST", "/mail/send", bad, 400)
	}
}

func TestMailBatch(t *testing.T) {
	e := newGMEnv(t)
	if _, err := e.server.store.DB().Exec("INSERT INTO bot_registry (uid, charac_no, created_at) VALUES (9, 103, 0)"); err != nil {
		t.Fatal(err)
	}
	e.mock.MatchExpectationsInOrder(false)
	receivers := func() *sqlmock.Rows {
		return rows(3, int64(101), int64(1), []byte("a"), int64(102), int64(2), []byte("b"), int64(103), int64(9), []byte("bot"))
	}
	body := m{"target_mode": "all", "title": "hi", "attachments": []m{{"kind": "basic", "item_id": 10001, "count": 3}}}
	e.query("SELECT charac_no, m_id").WillReturnRows(receivers())
	body["dry_run"] = true
	dry := e.api("POST", "/mail/batch", body, 200)
	e.check(dry, "2", "affected_count")
	e.check(dry, "6", "preview", "mail_count")

	delete(body, "dry_run")
	e.query("SELECT charac_no, m_id").WillReturnRows(receivers())
	e.exec("INSERT INTO taiwan_cain_2nd.letter", 101, "hi", "").WillReturnResult(sqlmock.NewResult(5, 1))
	for range 3 {
		e.exec("INSERT INTO taiwan_cain_2nd.postal")
	}
	e.exec("INSERT INTO taiwan_cain_2nd.letter", 102, "hi", "").WillReturnError(errors.New("boom"))
	job := e.api("POST", "/mail/batch", body, 200)
	e.check(job, "completed", "status")
	e.check(job, "1", "sent")
	e.check(job, "1", "failed_count")
	e.check(job, "map[charac_name:b charac_no:102 error:boom]", "failures", "0")
	e.check(e.api("GET", "/mail/batch/"+job["job_id"].(string), nil, 200), "2", "processed")
	e.api("GET", "/mail/batch/nope", nil, 404)
	e.check(e.audited("mail.batch", "failed"), "1", "params", "sent")
	for _, bad := range []m{{"target_mode": "x"}, {"target_mode": "selected"}, {"target_mode": "all", "charac_nos": []int{1}}} {
		bad["title"], bad["attachments"] = "hi", body["attachments"]
		e.api("POST", "/mail/batch", bad, 400)
	}
}

func TestMailListAndPrune(t *testing.T) {
	e := newGMEnv(t)
	e.query("SELECT COUNT(*) FROM taiwan_cain_2nd.postal p WHERE NOT (p.receive_time >", testCID).WillReturnRows(rows(1, 12))
	e.query("LEFT JOIN taiwan_cain_2nd.letter l", testCID, 5, 5).WillReturnRows(rows(20,
		int64(9), testCID, []byte("剑圣"), []byte("GM"), int64(0), nil, int64(3037), int64(40), 0, 0, 0, 0, 0, false, 0, false, false, false, "2026-01-01 00:00:00", "0000-00-00 00:00:00"))
	list := e.api("GET", "/mail?filter=unread&charac_no=101&page=2&page_size=5", nil, 200)
	e.check(list, "map[page:2 page_size:5 total:12]", "meta")
	e.check(list, "無色小晶塊", "items", "0", "item_name")
	e.check(list, "40", "items", "0", "count")
	e.check(list, "<nil>", "items", "0", "received_at")
	e.api("GET", "/mail?filter=x", nil, 400)

	e.query("SELECT COUNT(*) FROM taiwan_cain_2nd.postal WHERE (receive_time >").WillReturnRows(rows(1, 5003))
	e.check(e.api("POST", "/mail/prune-claimed", m{"dry_run": true}, 200), "5003", "affected_count")
	e.exec("DELETE FROM taiwan_cain_2nd.postal WHERE (receive_time >", 5000).WillReturnResult(sqlmock.NewResult(0, 5000))
	e.exec("DELETE FROM taiwan_cain_2nd.postal WHERE (receive_time >", 5000).WillReturnResult(sqlmock.NewResult(0, 3))
	e.check(e.api("POST", "/mail/prune-claimed", nil, 200), "5003", "deleted_count")
	e.audited("mail.prune-claimed", "success")
}

func TestEventEndpoints(t *testing.T) {
	e := newGMEnv(t)
	now := time.Now().Unix()
	e.query("FROM d_taiwan.dnf_event_info").WillReturnRows(rows(4, 3, []byte("CExpDoubleEvent"), []byte(""), 1))
	presets := e.api("GET", "/events/presets", nil, 200)
	e.check(presets, "CExpDoubleEvent", "items", "0", "server_name")
	e.check(presets, "1", "catalog", "0", "parameter_count")

	e.query("FROM d_taiwan.dnf_event_log ORDER BY log_id DESC").WillReturnRows(rows(10,
		3, 3, 200, 0, 0, 0, 0, 0, []byte(""), now, 2, 200, 1, 0, 0, 0, now-5, 0, []byte("x"), now, 1, 7, 1, 0, 0, now+50, 0, 0, []byte(""), now))
	e.query("FROM d_taiwan.dnf_event_info").WillReturnRows(rows(4, 200, []byte("Custom"), []byte(""), 0))
	list := e.api("GET", "/events", nil, 200)
	for i, want := range []string{"双倍经验 true false", "Custom false true", "双倍爆率 false false"} {
		it := obj(list, "items", fmt.Sprint(i))
		if got := fmt.Sprintf("%v %v %v", obj(it, "name"), obj(it, "active"), obj(it, "finished")); got != want {
			t.Errorf("event %d: %s, want %s", i, got, want)
		}
	}

	e.exec("INSERT INTO d_taiwan.dnf_event_log", 3, 300, 0, 0, 0, 0, "双倍经验").WillReturnResult(sqlmock.NewResult(77, 1))
	added := e.api("POST", "/events", m{"preset": "double_exp", "parameter1": 300}, 201)
	e.check(added, "77", "log_id")
	e.check(added, "true", "restart_required")
	e.audited("event.add", "success")
	e.exec("INSERT INTO d_taiwan.dnf_event_log", 200, 1, 2, 1, 0, 0, "custom")
	e.api("POST", "/events", m{"event_type": 200, "parameter1": 1, "parameter2": 2, "server_id": 1, "expl": "custom"}, 201)
	for _, bad := range []m{{}, {"event_type": 256}, {"event_type": 3, "parameter1": -1}, {"preset": "x"}, {"event_type": 3, "start_time": 9, "end_time": 8}} {
		e.api("POST", "/events", bad, 400)
	}
	e.query("WHERE log_id = ?", 77).WillReturnRows(rows(10, 77, 3, 200, 0, 0, 0, 0, 0, []byte(""), now))
	e.exec("DELETE FROM d_taiwan.dnf_event_log WHERE log_id = ?", 77)
	e.api("DELETE", "/events/77", nil, 200)
	e.check(e.audited("event.remove", "success"), "3", "params", "event_type")
	e.query("WHERE log_id = ?", 78).WillReturnRows(rows(10))
	e.api("DELETE", "/events/78", nil, 404)
}

func TestBagEndpoints(t *testing.T) {
	e := newGMEnv(t)
	blob := gm.NewBlob(12)
	copy(blob.Slots[2:], testSlots())
	raw := blob.Encode()
	load := func(online, guarded bool) {
		e.expectCharacter(online, guarded)
		e.query("SELECT equipslot FROM taiwan_cain_2nd.inventory WHERE charac_no = ?", testCID).WillReturnRows(rows(1, raw))
	}
	load(true, false)
	bag := e.api("GET", "/characters/101/bag/equip", nil, 200)
	e.check(bag, "12", "capacity")
	e.check(bag, "無影劍-艾雷諾", "items", "0", "item_name")
	e.check(bag, "12345", "items", "0", "grade")
	e.check(bag, "200", "items", "1", "count")
	e.api("GET", "/characters/101/bag/pocket", nil, 404)

	written := &capture{}
	load(false, true)
	e.exec("UPDATE taiwan_cain_2nd.inventory SET equipslot = ? WHERE charac_no = ? AND MD5(COALESCE(equipslot, '')) = ?", written, testCID, sqlmock.AnyArg())
	res := e.api("PUT", "/characters/101/bag/equip", m{"items": []m{{"slot": 2, "upgrade": 15, "raw_hex": blob.Slots[2].Hex()}, {"slot": 3, "item_id": 0, "count": 0}}}, 200)
	e.check(res, "2", "affected_count")
	got, err := gm.DecodeBlob(written.blob)
	if err != nil {
		t.Fatal(err)
	}
	want := blob.Slots[2]
	want[6] = 15
	if len(got.Slots) != 12 || got.Slots[2] != want || got.Slots[3] != (gm.Slot{}) {
		t.Fatalf("wrote %x", got.Bytes())
	}
	e.check(e.audited("bag.update", "success"), blob.Slots[2].Hex(), "params", "before", "slots", "0", "raw_hex")

	load(false, true)
	e.exec("UPDATE taiwan_cain_2nd.inventory").WillReturnResult(sqlmock.NewResult(0, 0))
	e.check(e.api("PUT", "/characters/101/bag/equip", m{"delete_slots": []int{2}}, 409), "CONTAINER_CHANGED", "code")
	load(false, true)
	e.api("PUT", "/characters/101/bag/equip", m{"items": []m{{"slot": 12, "item_id": 0}}}, 400)
	load(false, true)
	e.check(e.api("PUT", "/characters/101/bag/equip", m{"items": []m{{"slot": 0, "item_id": 4}}}, 400), "UNKNOWN_ITEM", "code")

	load(false, false)
	bundle := e.api("GET", "/characters/101/bag/export?container=equip", nil, 200)
	e.check(bundle, "aradgate.bag.v1", "schema")
	e.api("GET", "/characters/101/bag/export?container=x", nil, 404)

	raw = gm.NewBlob(12).Encode()
	load(false, true)
	dry := e.api("POST", "/characters/101/bag/import", m{"bundle": bundle, "dry_run": true}, 200)
	e.check(dry, "2", "affected_count")
	e.expectCharacter(true, true)
	e.check(e.api("POST", "/characters/101/bag/import", m{"bundle": bundle}, 409), "CHARACTER_ONLINE", "code")
	load(true, true)
	e.exec("UPDATE taiwan_cain_2nd.inventory SET equipslot = ?", written, testCID, sqlmock.AnyArg())
	e.api("POST", "/characters/101/bag/import", m{"bundle": bundle, "force_online": true}, 200)
	if got, err = gm.DecodeBlob(written.blob); err != nil || got.Slots[2] != blob.Slots[2] || got.Slots[3] != blob.Slots[3] {
		t.Fatalf("the import wrote %v %x", err, got.Bytes())
	}
	e.check(e.audited("bag.import", "success"), "true", "params", "force_online")
	bundle["character"].(map[string]any)["level"] = 1
	e.check(e.api("POST", "/characters/101/bag/import", m{"bundle": bundle}, 400), "CHECKSUM_MISMATCH", "code")
	e.audited("bag.import", "failed")
	e.api("POST", "/characters/101/bag/import", m{}, 400)
}

func TestAvatarRows(t *testing.T) {
	e := newGMEnv(t)
	const path = "/characters/101/bag/"
	view := func() {
		e.query("SELECT ui_id, slot, it_id, CAST(expire_date AS CHAR), NOT (slot > 9)", testCID).WillReturnRows(rows(8,
			501, 0, 20001, "9999-12-31 23:59:59", true, nil, nil, nil, 502, 12, 20001, "9999-12-31 23:59:59", false, nil, nil, nil))
	}
	e.expectCharacter(false, false)
	view()
	bag := e.api("GET", path+"avatars", nil, 200)
	e.check(bag, "true", "items", "0", "equipped")
	e.check(bag, "Party Hat [A Type]", "items", "1", "item_name")

	e.expectCharacter(false, true)
	view()
	e.exec("UPDATE taiwan_cain_2nd.user_items SET expire_date = ? WHERE ui_id = ? AND charac_no = ? AND stat = 0", "2030-01-01 00:00:00", 501, testCID)
	e.exec("DELETE FROM taiwan_cain_2nd.user_items WHERE ui_id = ? AND charac_no = ? AND stat = 0", 502, testCID)
	e.check(e.api("PUT", path+"avatars", m{"items": []m{{"ui_id": 501, "expire_at": "2030-01-01 00:00:00"}, {"ui_id": 502, "slot": 12, "item_id": 0}}}, 200), "2", "affected_count")
	for _, bad := range []struct {
		edit   m
		status int
	}{
		{m{"slot": 0, "item_id": 0}, 400}, {m{"ui_id": 999, "item_id": 0}, 404}, {m{"ui_id": 501, "slot": 5}, 400},
		{m{"ui_id": 501, "item_id": 10001}, 400}, {m{"ui_id": 501, "expire_at": "tomorrow"}, 400},
	} {
		e.expectCharacter(false, true)
		view()
		e.api("PUT", path+"avatars", m{"items": []m{bad.edit}}, bad.status)
	}

	layout := func() {
		e.query("SHOW COLUMNS FROM taiwan_cain_2nd.user_items").WillReturnRows(rows(6,
			"ui_id", "int(11)", "NO", "PRI", nil, "auto_increment", "charac_no", "int(11)", "NO", "", "0", "", "slot", "int(11)", "NO", "", "0", "",
			"it_id", "int(11)", "NO", "", "0", "", "expire_date", "datetime", "NO", "", nil, "", "stat", "tinyint(4)", "NO", "", "0", "", "jewel_socket", "blob", "NO", "", nil, ""))
	}
	const export = "SELECT `ui_id`, `charac_no`, `slot`, `it_id`, CAST(`expire_date` AS CHAR), `stat`, `jewel_socket` FROM taiwan_cain_2nd.user_items"
	far := []byte("9999-12-31 23:59:59")
	e.expectCharacter(false, false)
	layout()
	e.query(export, testCID).WillReturnRows(rows(7, int64(501), testCID, int64(0), int64(20001), far, int64(0), []byte{0, 255}, int64(502), testCID, int64(12), int64(20001), far, int64(0), []byte{}))
	bundle := e.api("GET", path+"export?container=avatars", nil, 200)
	e.check(bundle, "00ff", "containers", "avatars", "rows", "0", "jewel_socket", "hex")

	plan := func() {
		e.expectCharacter(false, true)
		layout()
		e.query(export, testCID).WillReturnRows(rows(7, int64(600), testCID, int64(0), int64(20001), far, int64(0), []byte{}))
		e.query("SELECT ui_id FROM taiwan_cain_2nd.user_items WHERE ui_id IN (?,?)", 501, 502).WillReturnRows(rows(1, 502))
	}
	first := func() {
		e.exec("INSERT INTO taiwan_cain_2nd.user_items (`ui_id`, `charac_no`, `slot`, `it_id`, `expire_date`, `stat`, `jewel_socket`)",
			501, testCID, 0, 20001, string(far), 0, []byte{0, 255}).WillReturnResult(sqlmock.NewResult(501, 1))
	}
	plan()
	first()
	e.exec("INSERT INTO taiwan_cain_2nd.user_items (`charac_no`, `slot`, `it_id`, `expire_date`, `stat`, `jewel_socket`)", testCID, 12, 20001, string(far), 0, []byte{}).
		WillReturnResult(sqlmock.NewResult(700, 1))
	e.exec("DELETE FROM taiwan_cain_2nd.user_items WHERE charac_no = ? AND ui_id IN (?)", testCID, 600)
	res := e.api("POST", path+"import", m{"bundle": bundle}, 200)
	e.check(res, "map[added:2 changed:0 container:avatars items_after:2 items_before:1 removed:1]", "containers", "0")

	plan()
	first()
	e.exec("INSERT INTO taiwan_cain_2nd.user_items").WillReturnError(errors.New("disk full"))
	e.exec("DELETE FROM taiwan_cain_2nd.user_items WHERE ui_id IN (?)", 501)
	e.api("POST", path+"import", m{"bundle": bundle}, 500)
	e.audited("bag.import", "failed")
}

type capture struct{ blob []byte }

func (c *capture) Match(v driver.Value) bool {
	b, ok := v.([]byte)
	c.blob = b
	return ok
}
