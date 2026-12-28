package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/config"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/pvf/pvftest"
)

const gameSchema = `
CREATE DATABASE d_taiwan; CREATE DATABASE taiwan_login; CREATE DATABASE taiwan_billing;
CREATE DATABASE taiwan_cain; CREATE DATABASE taiwan_cain_2nd; CREATE DATABASE taiwan_game_event;
CREATE TABLE d_taiwan.accounts (UID int NOT NULL AUTO_INCREMENT PRIMARY KEY, accountname varchar(50) NOT NULL DEFAULT '', password varchar(255), qq varchar(255)) ENGINE=InnoDB DEFAULT CHARSET=utf8;
CREATE TABLE d_taiwan.member_punish_info (m_id int NOT NULL, punish_type int NOT NULL DEFAULT 0, occ_time datetime NOT NULL, punish_value int NOT NULL DEFAULT 0, apply_flag tinyint NOT NULL DEFAULT 0,
	start_time datetime NOT NULL, end_time datetime NOT NULL, admin_id varchar(25) NOT NULL DEFAULT '', reason varchar(100) NOT NULL DEFAULT '', PRIMARY KEY (m_id, punish_type)) ENGINE=InnoDB DEFAULT CHARSET=latin1;
CREATE TABLE d_taiwan.limit_create_character (m_id int NOT NULL PRIMARY KEY, count tinyint NOT NULL DEFAULT 0, last_access_time datetime) ENGINE=InnoDB;
CREATE TABLE d_taiwan.dnf_event_info (event_id int NOT NULL PRIMARY KEY, event_name varchar(30) NOT NULL, event_explain varchar(100) NOT NULL, apply_type int NOT NULL DEFAULT 0) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE d_taiwan.dnf_event_log (log_id int NOT NULL AUTO_INCREMENT PRIMARY KEY, occ_time int NOT NULL DEFAULT 0, event_type tinyint unsigned NOT NULL DEFAULT 0, parameter1 int unsigned NOT NULL DEFAULT 0,
	parameter2 int unsigned NOT NULL DEFAULT 0, server_id tinyint unsigned NOT NULL DEFAULT 0, event_flag tinyint NOT NULL DEFAULT 0, start_time int NOT NULL DEFAULT 0, end_time int NOT NULL DEFAULT 0,
	m_id int NOT NULL DEFAULT 0, expl varchar(200) NOT NULL DEFAULT '', etc varchar(100) NOT NULL DEFAULT '') ENGINE=InnoDB DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_login.login_account_3 (m_id int NOT NULL PRIMARY KEY, m_channel_no tinyint NOT NULL DEFAULT 0, login_status tinyint NOT NULL DEFAULT 0, last_login_date datetime NOT NULL, login_ip varchar(20)) ENGINE=InnoDB;
CREATE TABLE taiwan_billing.cash_cera (account varchar(30) NOT NULL PRIMARY KEY, cera int unsigned NOT NULL DEFAULT 0, mod_tran int unsigned NOT NULL DEFAULT 0, mod_date datetime NOT NULL, reg_date datetime NOT NULL) ENGINE=MyISAM;
CREATE TABLE taiwan_billing.cash_cera_point (account varchar(30) NOT NULL PRIMARY KEY, cera_point int unsigned NOT NULL DEFAULT 0, reg_date datetime NOT NULL, mod_date datetime NOT NULL) ENGINE=MyISAM;
CREATE TABLE taiwan_cain.charac_info (m_id int NOT NULL, charac_no int NOT NULL AUTO_INCREMENT PRIMARY KEY, charac_name varchar(20) NOT NULL, job tinyint NOT NULL DEFAULT 0, lev tinyint NOT NULL DEFAULT 1, grow_type tinyint NOT NULL DEFAULT 0,
	inven_weight int NOT NULL DEFAULT 48000, create_time datetime NOT NULL, last_play_time datetime NOT NULL, delete_flag tinyint NOT NULL DEFAULT 0, expert_job tinyint NOT NULL DEFAULT 0, UNIQUE KEY (charac_name), KEY (m_id)) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_cain.charac_stat (charac_no int NOT NULL PRIMARY KEY, expert_job_exp int NOT NULL DEFAULT 0, add_slot_flag tinyint NOT NULL DEFAULT 0) ENGINE=InnoDB;
CREATE TABLE taiwan_cain.charac_expert_job (charac_no int NOT NULL PRIMARY KEY, expert_job_giveup_cnt int NOT NULL DEFAULT 0, expert_job_info int NOT NULL DEFAULT 0, recipe blob NOT NULL) ENGINE=InnoDB;
CREATE TABLE taiwan_cain.pvp_result (charac_no int NOT NULL PRIMARY KEY, pvp_grade tinyint NOT NULL DEFAULT 0) ENGINE=InnoDB;
CREATE TABLE taiwan_cain.member_dungeon (m_id int NOT NULL PRIMARY KEY, dungeon text) ENGINE=InnoDB;
CREATE TABLE taiwan_cain.account_cargo (m_id int NOT NULL PRIMARY KEY, money int NOT NULL DEFAULT 0, capacity int NOT NULL DEFAULT 0, cargo blob, occ_time datetime) ENGINE=InnoDB;
CREATE TABLE taiwan_cain_2nd.inventory (charac_no int NOT NULL PRIMARY KEY, inventory mediumblob NOT NULL, equipslot blob NOT NULL, creature blob) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_cain_2nd.charac_inven_expand (charac_no int NOT NULL PRIMARY KEY, cargo blob, cargo_capacity int NOT NULL DEFAULT 0) ENGINE=InnoDB;
CREATE TABLE taiwan_cain_2nd.user_items (ui_id int NOT NULL AUTO_INCREMENT PRIMARY KEY, charac_no int NOT NULL, slot int NOT NULL DEFAULT 0, it_id int NOT NULL, expire_date datetime NOT NULL, obtain_from int NOT NULL DEFAULT 0,
	reg_date datetime NOT NULL, ability_no int NOT NULL DEFAULT 0, stat tinyint NOT NULL DEFAULT 0, clear_avatar_id int NOT NULL DEFAULT 0, jewel_socket blob NOT NULL, item_lock_key int NOT NULL DEFAULT 0) ENGINE=MyISAM;
CREATE TABLE taiwan_cain_2nd.creature_items (ui_id int NOT NULL AUTO_INCREMENT PRIMARY KEY, charac_no int NOT NULL, slot tinyint unsigned NOT NULL DEFAULT 0, it_id int NOT NULL, reg_date datetime NOT NULL, name varchar(20) NOT NULL DEFAULT '',
	stomach int NOT NULL DEFAULT 0, creature_type tinyint NOT NULL DEFAULT 0, stat tinyint NOT NULL DEFAULT 0, item_lock_key int NOT NULL DEFAULT 0, expire_date datetime NOT NULL) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_cain_2nd.letter (letter_id int NOT NULL AUTO_INCREMENT PRIMARY KEY, charac_no int NOT NULL, send_charac_no int NOT NULL DEFAULT 0, send_charac_name varchar(20) NOT NULL, letter_text varchar(255) NOT NULL, reg_date datetime NOT NULL, stat tinyint NOT NULL DEFAULT 0) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_cain_2nd.postal (postal_id int NOT NULL AUTO_INCREMENT PRIMARY KEY, occ_time datetime NOT NULL, send_charac_no int NOT NULL DEFAULT 0, send_charac_name varchar(20) NOT NULL, receive_charac_no int NOT NULL, item_id int NOT NULL DEFAULT 0,
	add_info int NOT NULL DEFAULT 0, endurance smallint unsigned NOT NULL DEFAULT 0, upgrade tinyint unsigned NOT NULL DEFAULT 0, amplify_option tinyint unsigned NOT NULL DEFAULT 0, amplify_value mediumint unsigned NOT NULL DEFAULT 0, gold int unsigned NOT NULL DEFAULT 0,
	receive_time datetime NOT NULL, delete_flag tinyint NOT NULL DEFAULT 0, avata_flag tinyint NOT NULL DEFAULT 0, unlimit_flag tinyint NOT NULL DEFAULT 0, seal_flag tinyint NOT NULL DEFAULT 0, creature_flag tinyint NOT NULL DEFAULT 0,
	postal int unsigned NOT NULL DEFAULT 0, letter_id int unsigned NOT NULL DEFAULT 0, extend_info int NOT NULL DEFAULT 0, random_option varbinary(14) NOT NULL, seperate_upgrade tinyint NOT NULL DEFAULT 0, item_guid varbinary(10) NOT NULL) ENGINE=MyISAM DEFAULT CHARSET=latin1;
CREATE TABLE taiwan_game_event.event_1306_account_reward (m_id int NOT NULL PRIMARY KEY, charac_no int NOT NULL, occ_date datetime) ENGINE=InnoDB;
INSERT INTO d_taiwan.accounts VALUES (18000001, 'alice', 'x', '10001'), (18000002, 'bob', 'x', NULL), (18000003, 'robot1', 'x', NULL);
INSERT INTO taiwan_login.login_account_3 VALUES (18000001, 0, 0, '2026-01-02 03:04:05', '203.0.113.7'), (18000002, 11, 1, '2026-01-03 03:04:05', '203.0.113.8'), (18000003, 11, 1, '2026-01-03 03:04:05', '203.0.113.9');
INSERT INTO taiwan_cain.charac_info (m_id, charac_no, charac_name, job, lev, create_time, last_play_time, delete_flag) VALUES
	(18000001, 101, CAST('剑圣100%' AS BINARY), 0, 60, NOW(), NOW(), 0), (18000001, 102, CAST('旧角色' AS BINARY), 1, 5, NOW(), NOW(), 1),
	(18000002, 201, 'bobby', 2, 70, NOW(), '2026-01-01', 0), (18000002, 202, 'bobby2', 2, 50, NOW(), '2026-01-02', 0), (18000003, 301, 'Bot', 0, 1, NOW(), NOW(), 0);
INSERT INTO taiwan_game_event.event_1306_account_reward VALUES (18000002, 201, NOW());
INSERT INTO taiwan_cain.charac_stat VALUES (101, 5, 0), (201, 0, 0), (202, 0, 0);
INSERT INTO taiwan_cain.member_dungeon VALUES (18000001, '1|1,2|3,7777|2');
INSERT INTO d_taiwan.limit_create_character VALUES (18000001, 3, NOW());
INSERT INTO d_taiwan.dnf_event_info VALUES (3, 'CExpDoubleEvent', '', 1), (12, 'CReformingDanjinEvent', '', 0);
INSERT INTO taiwan_cain_2nd.charac_inven_expand (charac_no) VALUES (101);
INSERT INTO taiwan_cain_2nd.user_items (charac_no, slot, it_id, expire_date, reg_date, stat, jewel_socket) VALUES
	(101, 0, 20001, '9999-12-31 23:59:59', NOW(), 0, X'00FF27'), (101, 12, 20001, '9999-12-31 23:59:59', NOW(), 0, ''), (101, 13, 20001, '9999-12-31 23:59:59', NOW(), 2, '');
INSERT INTO taiwan_cain_2nd.creature_items (charac_no, slot, it_id, reg_date, name, stomach, creature_type, expire_date) VALUES
	(101, 238, 30002, NOW(), CAST('小精灵' AS BINARY), 80, 1, '9999-12-31 23:59:59'), (101, 0, 30001, NOW(), '', 100, 0, '9999-12-31 23:59:59')`

var gameDatabases = []string{"d_taiwan", "taiwan_login", "taiwan_billing", "taiwan_cain", "taiwan_cain_2nd", "taiwan_game_event"}

func newGameDB(t *testing.T) (db *sql.DB, host string, port int) {
	t.Helper()
	addr := os.Getenv("ARADGATE_TEST_MYSQL")
	if addr == "" {
		t.Skip("set ARADGATE_TEST_MYSQL=host:port to a disposable MySQL server to run this test")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ = strconv.Atoi(portText)
	db, err = sql.Open("mysql", "root@tcp("+addr+")/?multiStatements=true&collation=utf8_general_ci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, name := range gameDatabases {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?", name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			t.Fatalf("database %s exists on the test server; refusing to touch it", name)
		}
	}
	t.Cleanup(func() {
		for _, name := range gameDatabases {
			_, _ = db.Exec("DROP DATABASE IF EXISTS " + name)
		}
	})
	if _, err := db.Exec(gameSchema); err != nil {
		t.Fatal(err)
	}
	blob := gm.NewBlob(249)
	for i, s := range testSlots() {
		blob.Slots[i+9] = s
	}
	equip := gm.NewBlob(12)
	equip.Slots[10] = testSlots()[0]
	if _, err := db.Exec("INSERT INTO taiwan_cain_2nd.inventory VALUES (101, ?, ?, NULL), (201, ?, ?, NULL)", blob.Encode(), equip.Encode(), blob.Encode(), equip.Encode()); err != nil {
		t.Fatal(err)
	}
	return db, host, port
}

func testSlots() []gm.Slot {
	sword, cube := gm.Slot{0, 1, 0x11, 0x27, 0, 0, 12, 0x39, 0x30}, gm.Slot{0, 3, 0xDD, 0x0B, 0, 0, 0, 200}
	for i := 20; i < 31; i++ {
		sword[i] = byte(i)
	}
	sword[60] = 0xEE
	return []gm.Slot{sword, cube}
}

func obj(v any, path ...string) any {
	for _, p := range path {
		switch x := v.(type) {
		case map[string]any:
			v = x[p]
		case []any:
			i, _ := strconv.Atoi(p)
			if i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

func TestGMAgainstMySQL(t *testing.T) {
	t.Parallel()
	db, host, port := newGameDB(t)
	e := newEnv(t, func(c *config.Config) {
		c.MySQLHost, c.MySQLPort, c.MySQLUser = host, port, "root"
		if err := os.WriteFile(c.GamePVFPath, pvftest.Sample().Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	e.setup()
	e.indexItems()
	if _, err := e.server.store.DB().Exec("INSERT INTO bot_registry (uid, charac_no, created_at) VALUES (18000003, 301, 0)"); err != nil {
		t.Fatal(err)
	}
	api := func(method, path string, body any, status int) map[string]any {
		t.Helper()
		return e.call(e.admin, method, "/api/v1/gm"+path, body, status)
	}
	expect := func(got any, want string) {
		t.Helper()
		if s := fmt.Sprint(got); s != want {
			t.Fatalf("got %q, want %q", s, want)
		}
	}
	query := func(q string, args ...any) string {
		t.Helper()
		var s sql.NullString
		if err := db.QueryRow(q, args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s.String
	}
	for path, want := range map[string]string{
		"/accounts": "2", "/accounts?exclude_bots=false": "3", "/accounts?mode=account&q=ALI": "1", "/accounts?mode=uid&q=18000002": "1",
		"/accounts?mode=char&q=100%25": "1", "/accounts?mode=char&q=%25%25": "0", "/accounts?mode=online": "1", "/accounts?mode=online&exclude_bots=false": "2",
		"/characters": "3", "/characters?mode=char&q=%E5%89%91": "1", "/characters?mode=uid&q=18000002": "2", "/characters?mode=account&q=bob": "2",
		"/characters?mode=online": "1", "/characters?mode=online&exclude_bots=false": "2", "/characters?mode=online&q=zzz": "0",
	} {
		if got := fmt.Sprint(obj(api("GET", path, nil, 200), "meta", "total")); got != want {
			t.Errorf("%s: %s results, want %s", path, got, want)
		}
	}
	api("GET", "/accounts?mode=uid&q=x", nil, 400)
	expect(obj(api("GET", "/characters?mode=online", nil, 200), "items", "0", "charac_no"), "201")
	expect(obj(api("GET", "/characters?q=%E5%89%91", nil, 200), "items", "0", "charac_name"), "剑圣100%")

	const alice, bob = "/accounts/18000001", "/accounts/18000002"
	api("POST", alice+"/password", m{"password": "newsecret"}, 200)
	expect(query("SELECT password FROM d_taiwan.accounts WHERE UID = 18000001"), gateway.HashPassword("newsecret"))
	api("POST", alice+"/ban", m{"banned": true, "reason": "外挂", "duration_days": 2}, 200)
	d := api("GET", alice, nil, 200)
	expect(obj(d, "ban", "reason"), "外挂")
	expect(obj(d, "banned"), "true")
	expect(obj(d, "character_count"), "1")
	expect(query("SELECT TIMESTAMPDIFF(HOUR, start_time, end_time) FROM d_taiwan.member_punish_info"), "48")
	expect(obj(api("POST", alice+"/ban", m{"banned": true}, 200), "ban", "permanent"), "true")
	api("POST", alice+"/ban", m{"banned": false}, 200)
	expect(obj(api("GET", alice, nil, 200), "ban"), "<nil>")
	expect(obj(api("POST", alice+"/reset-create-limit", nil, 200), "previous_count"), "3")
	expect(query("SELECT count FROM d_taiwan.limit_create_character"), "0")
	api("POST", bob+"/reset-create-limit", nil, 200)
	api("POST", alice+"/unlock-nightmare", nil, 200)
	api("POST", bob+"/unlock-nightmare", nil, 200)
	if s := query("SELECT dungeon FROM taiwan_cain.member_dungeon WHERE m_id = 18000001"); !strings.HasPrefix(s, "1|3,2|3,3|3,") || !strings.Contains(s, ",7777|2,") {
		t.Fatalf("dungeons %q", s)
	}
	api("GET", "/accounts/5", nil, 404)

	action := func(cid int, name string, body m, status int) map[string]any {
		t.Helper()
		return api("POST", fmt.Sprintf("/characters/%d/actions/%s", cid, name), body, status)
	}
	character := func(col string) string {
		t.Helper()
		return query("SELECT " + col + " FROM taiwan_cain.charac_info WHERE charac_no = 101")
	}
	action(101, "rename", m{"params": m{"name": "新名字"}}, 200)
	expect(character("HEX(charac_name)"), strings.ToUpper(fmt.Sprintf("%x", "新名字")))
	expect(obj(action(101, "rename", m{"params": m{"name": "BOBBY"}}, 409), "code"), "NAME_EXISTS")
	expect(obj(action(101, "rename", m{"params": m{"name": "旧角色"}}, 409), "code"), "NAME_EXISTS")
	action(101, "infinite-weight", nil, 200)
	expect(character("inven_weight"), "98760000")
	action(101, "unlock-slots", nil, 200)
	expect(query("SELECT add_slot_flag FROM taiwan_cain.charac_stat WHERE charac_no = 101"), "3")
	action(101, "max-subjob", m{"params": m{"expert_job": 3}}, 200)
	expect(character("expert_job"), "3")
	expect(query("SELECT expert_job_info FROM taiwan_cain.charac_expert_job WHERE charac_no = 101"), "999999999")
	action(101, "max-subjob", nil, 200)
	action(101, "change-job", m{"params": m{"job": 1, "grow_type": 18}}, 200)
	expect(character("CONCAT(job, '/', grow_type)"), "1/18")
	action(101, "set-pvp-level", m{"params": m{"level": 30}}, 200)
	action(101, "set-level", m{"params": m{"level": 70}}, 200)
	c := obj(api("GET", "/characters?mode=uid&q=18000001", nil, 200), "items", "0")
	expect(fmt.Sprint(obj(c, "level"), obj(c, "pvp_grade"), obj(c, "job_name")), "70 30散打·一次觉醒")
	conflict := action(201, "set-level", m{"params": m{"level": 70}}, 409)
	expect(obj(conflict, "code"), "CHARACTER_ONLINE")
	expect(obj(conflict, "details", "channel_no"), "11")
	action(202, "set-level", m{"params": m{"level": 71}}, 409)
	expect(obj(action(201, "set-level", m{"force_online": true, "params": m{"level": 71}}, 200), "force_online"), "true")
	expect(obj(action(101, "clear-avatar", m{"dry_run": true}, 200), "affected_count"), "1")

	api("PUT", "/cera/ratio", m{"cera_per_unit": 1000, "cera_point_per_unit": 100}, 200)
	expect(obj(api("POST", "/cera/recharge", m{"uid": 18000001, "units": 3}, 200), "cera"), "3000")
	expect(obj(api("POST", "/cera/recharge", m{"uid": 18000001, "cera": 5}, 200), "cera"), "3005")
	expect(obj(api("POST", "/cera/init", m{"uid": 18000001, "cera_point": 7}, 200), "cera_point"), "7")
	expect(query("SELECT CONCAT(cera, '/', cera_point) FROM taiwan_billing.cash_cera JOIN taiwan_billing.cash_cera_point USING (account)"), "0/7")

	res := api("POST", "/mail/send", m{"charac_no": 201, "title": "活动奖励发放，请查收", "body": "谢谢", "attachments": []m{
		{"kind": "basic", "item_id": 10001, "count": 2, "upgrade": 12, "amplify_option": 3, "amplify_value": 60, "seperate_upgrade": 5, "enchant_card_id": 77, "seal_flag": true, "gold": 9},
		{"kind": "basic", "item_id": 3037, "count": 500}, {"kind": "avatar", "item_id": 20001}, {"kind": "creature", "item_id": 30001},
		{"kind": "creature_equip", "item_id": 30003, "grade": 8}, {"kind": "gold_only", "item_id": 0, "gold": 1000}}}, 200)
	expect(obj(res, "mail_count"), "7")
	rows := obj(api("GET", "/mail?filter=unread&charac_no=201", nil, 200), "items").([]any)
	var got []string
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		got = append(got, fmt.Sprint(obj(r, "kind"), "/", obj(r, "item_name"), "/", obj(r, "count"), "/", obj(r, "gold"), "/", obj(r, "upgrade")))
	}
	expect(strings.Join(got, " "), "basic/無影劍-艾雷諾/1/9/12 basic/無影劍-艾雷諾/1/0/12 basic/無色小晶塊/500/0/0 avatar/Party Hat [A Type]/1/0/0 creature/精靈的蛋/1/0/0 creature_equip/石像怪的眼睛/1/0/0 gold_only//0/1000/0")
	expect(obj(rows[0], "body"), "活动奖励发放，请查收\n谢谢")
	expect(query(`SELECT COUNT(*) FROM taiwan_cain_2nd.postal p JOIN taiwan_cain_2nd.user_items u ON u.ui_id = p.add_info
		WHERE p.avata_flag = 1 AND u.stat = 2 AND u.charac_no = 201 AND u.it_id = 20001`), "1")
	expect(query(`SELECT COUNT(*) FROM taiwan_cain_2nd.postal p JOIN taiwan_cain_2nd.creature_items u ON u.ui_id = p.add_info
		WHERE p.creature_flag = 1 AND u.stat = 1 AND u.creature_type = 0 AND u.charac_no = 201`), "1")

	gold := []m{{"kind": "gold_only", "gold": 5}}
	expect(obj(api("POST", "/mail/batch", m{"target_mode": "all", "title": "hi", "attachments": gold, "dry_run": true}, 200), "affected_count"), "3")
	expect(obj(api("POST", "/mail/batch", m{"target_mode": "online", "title": "hi", "attachments": gold}, 200), "sent"), "1")
	job := api("POST", "/mail/batch", m{"target_mode": "selected", "charac_nos": []int{101, 101, 301, 999}, "title": "hi", "attachments": gold}, 200)
	expect(fmt.Sprint(obj(job, "status"), obj(job, "sent"), obj(job, "failed_count")), "completed1 0")
	expect(obj(api("GET", "/mail/batch/"+job["job_id"].(string), nil, 200), "sent"), "1")

	mustExec(t, db, "UPDATE taiwan_cain_2nd.postal SET receive_time = NOW() WHERE gold = 5")
	expect(obj(api("GET", "/mail?filter=read", nil, 200), "meta", "total"), "2")
	expect(obj(api("POST", "/mail/prune-claimed", m{"dry_run": true}, 200), "affected_count"), "2")
	expect(obj(api("POST", "/mail/prune-claimed", nil, 200), "deleted_count"), "2")
	expect(query("SELECT COUNT(*) FROM taiwan_cain_2nd.postal"), "7")

	ev := api("POST", "/events", m{"preset": "double_exp", "expl": "周末双倍"}, 201)
	list := api("GET", "/events", nil, 200)
	expect(fmt.Sprint(obj(list, "items", "0", "name"), obj(list, "items", "0", "active"), obj(list, "items", "0", "expl")), "双倍经验true周末双倍")
	expect(len(api("GET", "/events/presets", nil, 200)["catalog"].([]any)), "2")
	api("DELETE", fmt.Sprintf("/events/%v", ev["log_id"]), nil, 200)
	api("DELETE", fmt.Sprintf("/events/%v", ev["log_id"]), nil, 404)

	const bag = "/characters/101/bag/"
	inv := api("GET", bag+"inventory", nil, 200)
	expect(fmt.Sprint(obj(inv, "capacity"), obj(inv, "items", "0", "slot"), obj(inv, "items", "0", "item_name"), obj(inv, "items", "1", "count")), "249 9無影劍-艾雷諾200")
	export := func() string {
		t.Helper()
		resp := e.request(e.admin, "GET", "/api/v1/gm/characters/101/bag/export", nil)
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("export: %s", raw)
		}
		return string(raw)
	}
	contents := func(raw string) string {
		var b gm.Bundle
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal(b.Containers)
		return string(out)
	}
	before := export()
	api("PUT", bag+"inventory", m{"items": []m{{"slot": 9, "upgrade": 15}, {"slot": 10, "item_id": 0}, {"slot": 20, "item_id": 1031, "count": 7}}}, 200)
	api("PUT", bag+"cargo", m{"items": []m{{"slot": 0, "item_id": 3037, "count": 3}}}, 200)
	expect(obj(api("GET", bag+"cargo", nil, 200), "capacity"), "152")
	api("PUT", bag+"account_cargo", m{"items": []m{{"slot": 0, "item_id": 3037}}}, 409)
	pets := obj(api("GET", bag+"creatures", nil, 200), "items").([]any)
	expect(fmt.Sprint(len(pets), obj(pets[1], "creature_name"), obj(pets[1], "equipped")), "2小精灵true")
	api("PUT", bag+"creatures", m{"items": []m{{"slot": 0, "ui_id": obj(pets[0], "ui_id"), "item_id": 0}}}, 200)
	avatars := obj(api("GET", bag+"avatars", nil, 200), "items").([]any)
	api("PUT", bag+"avatars", m{"items": []m{{"ui_id": obj(avatars[1], "ui_id"), "expire_at": "2030-01-01 00:00:00"}}}, 200)
	action(101, "clear-inventory", nil, 200)
	action(101, "clear-avatar", nil, 200)
	action(101, "clear-creature", m{"params": m{"include_equipped": true}}, 200)
	expect(len(obj(api("GET", bag+"creatures", nil, 200), "items").([]any)), "0")
	expect(len(obj(api("GET", bag+"avatars", nil, 200), "items").([]any)), "1")

	preview := api("POST", bag+"import", m{"bundle": json.RawMessage(before), "dry_run": true}, 200)
	expect(len(obj(preview, "preview", "containers").([]any)), "6")
	res = api("POST", bag+"import", before, 200)
	if after := export(); contents(after) != contents(before) {
		t.Fatalf("the import does not restore the export:\n%s\n%s", contents(before), contents(after))
	}
	expect(obj(api("POST", bag+"import", before, 200), "affected_count"), "0")
	api("POST", "/characters/201/bag/import", before, 409)
	mustExec(t, db, "INSERT INTO taiwan_cain_2nd.charac_inven_expand (charac_no) VALUES (201)")
	mustExec(t, db, "UPDATE taiwan_login.login_account_3 SET login_status = 0")
	for range 2 {
		api("POST", "/characters/201/bag/import", before, 200)
		expect(query("SELECT CONCAT(SUM(stat = 0), '/', SUM(stat <> 0)) FROM taiwan_cain_2nd.user_items WHERE charac_no = 201"), "2/1")
	}
	expect(query("SELECT HEX(jewel_socket) FROM taiwan_cain_2nd.user_items WHERE charac_no = 201 AND stat = 0 AND slot = 0"), "00FF27")
	if contents(export()) != contents(before) {
		t.Fatal("copying to another character changed the original")
	}
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) indexItems() {
	e.t.Helper()
	e.call(e.admin, "POST", "/api/v1/gm/items/index", nil, 202)
	e.waitIndex(func(st map[string]any) bool { return st["status"] == "completed" })
}

func (e *env) waitIndex(done func(map[string]any) bool) map[string]any {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		st := e.call(e.admin, "GET", "/api/v1/gm/items/index", nil, 200)
		if done(st) {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("the item index job did not finish")
	return nil
}
