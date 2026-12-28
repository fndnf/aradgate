package bot_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/bot"
	"github.com/aradgate/aradgate/internal/bot/bottest"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type env struct {
	*testing.T
	store *sqlite.Store
	opts  bot.Options
	m     *bot.Manager
}

var ctx = context.Background()

func newEnv(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e := &env{T: t, store: store, opts: bot.Options{
		Store: store,
		Token: func(uid int64) (string, error) { return fmt.Sprintf("token-%d", uid), nil },
		Timing: bot.Timing{
			DialTimeout: 2 * time.Second, LoginTimeout: 5 * time.Second, RetryBase: 20 * time.Millisecond, RetryMax: 100 * time.Millisecond,
			StableAfter: time.Hour, ProbeInterval: 20 * time.Millisecond, Unit: 10 * time.Millisecond,
		},
	}}
	return e.restart()
}

func (e *env) restart() *env {
	e.Helper()
	if e.m != nil {
		e.m.Close()
	}
	m, err := bot.NewManager(e.opts)
	if err != nil {
		e.Fatal(err)
	}
	e.m = m
	e.Cleanup(m.Close)
	return e
}

func p[T any](v T) *T { return &v }

func (e *env) enable(host string, port int, patch bot.ConfigPatch) {
	e.Helper()
	patch.Enabled, patch.ChannelHost, patch.ChannelPort = p(true), &host, &port
	if patch.RampPerSec == nil {
		patch.RampPerSec = p(50)
	}
	if patch.WalkEnabled == nil {
		patch.WalkEnabled = p(false)
	}
	if _, err := e.m.UpdateConfig(ctx, patch); err != nil {
		e.Fatal(err)
	}
}

func (e *env) add(group string, uids ...int64) {
	e.Helper()
	for _, uid := range uids {
		if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: uid, CharacNo: p(uid * 10), Group: &group, CharacSlot: p(uint8(uid % 5))}); err != nil {
			e.Fatal(err)
		}
	}
}

func (e *env) start(count int, group string) []int64 {
	e.Helper()
	uids, err := e.m.Start(ctx, count, group)
	if err != nil {
		e.Fatal(err)
	}
	return uids
}

func (e *env) stop(all bool, count int, group string) []int64 {
	e.Helper()
	uids, err := e.m.Stop(ctx, all, count, group)
	if err != nil {
		e.Fatal(err)
	}
	return uids
}

func (e *env) status() *bot.Status {
	e.Helper()
	st, err := e.m.Status(ctx)
	if err != nil {
		e.Fatal(err)
	}
	return st
}

func (e *env) bot(uid int64) bot.BotStatus {
	e.Helper()
	for _, b := range e.status().Bots {
		if b.UID == uid {
			return b
		}
	}
	e.Fatalf("bot %d is missing", uid)
	return bot.BotStatus{}
}

func (e *env) eventually(what string, ok func() bool) {
	e.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			e.Fatalf("timed out waiting for: %s\nbots: %+v", what, e.status().Bots)
		}
	}
}

func (e *env) online(n int) {
	e.Helper()
	e.eventually(fmt.Sprintf("%d bots online", n), func() bool { return e.status().Online == n })
}

func code(err error) string { return apperr.Code(err) }

func want[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestHandshake(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{Zones: &[]bot.Zone{{Village: 3, Area: 2, XMin: 500, XMax: 600, YMin: 160, YMax: 200}}})
	e.add("", 7)
	e.start(0, "")
	e.online(1)
	if _, err := e.m.Say(" 大家好 ", nil); err != nil {
		t.Fatal(err)
	}
	e.eventually("the chat packet", func() bool { return len(ch.Packets(bot.OpChat)) == 1 })

	types, indexes := []uint16{}, []uint16{}
	for _, p := range ch.Packets() {
		if p.Type != bot.OpHeartbeat {
			types, indexes = append(types, p.Type), append(indexes, p.Index)
		}
		want(t, "token", p.Token, "token-7")
	}
	if !slices.Equal(types, []uint16{1, 4, 38, 37, 17}) || !slices.Equal(indexes, []uint16{0, 12, 26, 27, 29}) {
		t.Errorf("packets %v with indexes %v", types, indexes)
	}
	want(t, "heartbeat replies", len(ch.Packets(bot.OpHeartbeat)), 1)
	want(t, "slot", ch.Packets(bot.OpSelect)[0].Payload[0], 7%5)
	area, chat := ch.Packets(bot.OpSetArea)[0].Payload, ch.Packets(bot.OpChat)[0].Payload
	want(t, "village", area[0], 3)
	want(t, "area", area[1], 2)
	if x, y := binary.LittleEndian.Uint16(area[2:]), binary.LittleEndian.Uint16(area[4:]); x < 500 || x > 600 || y < 160 || y > 200 {
		t.Errorf("spawned at %d,%d", x, y)
	}
	want(t, "chat length", binary.LittleEndian.Uint32(chat[7:]), 9)
	want(t, "chat", string(chat[11:20]), "大家好")

	ch.Heartbeat()
	e.eventually("the heartbeat reply", func() bool { return len(ch.Packets(bot.OpHeartbeat)) == 2 })
	b := e.bot(7)
	if b.State != bot.StateRun || b.OnlineSince == nil || b.Position == nil || b.Position.Village != 3 || b.LastError != "" {
		t.Errorf("status %+v", b)
	}
	e.eventually("the probe", func() bool { return e.status().Channel.Reachable })
}

func TestSmoothStartAndStop(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{RampPerSec: p(20)})
	e.add("a", 1, 2, 3, 4)
	e.add("b", 5, 6)

	if got := e.start(0, "a"); !slices.Equal(got, []int64{1, 2, 3, 4}) {
		t.Fatalf("started %v", got)
	}
	st := e.status()
	if st.Total != 6 || st.States[bot.StateInit] == 0 {
		t.Errorf("right after the start: %+v", st.States)
	}
	want(t, "groups", strings.Join(st.Groups, ","), "a,b")
	e.online(4)
	entered := ch.Entered()
	if d := entered[3].Sub(entered[0]); d < 100*time.Millisecond {
		t.Errorf("four logins within %v", d)
	}
	want(t, "started again", len(e.start(0, "a")), 0)
	if got := e.start(1, ""); !slices.Equal(got, []int64{5}) {
		t.Errorf("one more: %v", got)
	}
	e.online(5)

	begin := time.Now()
	if got := e.stop(false, 0, "a"); !slices.Equal(got, []int64{4, 3, 2, 1}) {
		t.Fatalf("stopped %v", got)
	}
	want(t, "stopped again", len(e.stop(false, 0, "a")), 0)
	e.online(1)
	if d := time.Since(begin); d < 100*time.Millisecond {
		t.Errorf("four logouts within %v", d)
	}
	want(t, "state", e.bot(1).State, bot.StateStop)
	e.start(0, "")
	e.online(6)
	want(t, "count", len(e.stop(false, 2, "")), 2)
	e.online(4)
	want(t, "all", len(e.stop(true, 0, "")), 4)
	e.eventually("an empty town", func() bool { return e.status().States[bot.StateStop] == 6 && ch.Online() == 0 })
	want(t, "peak", ch.Peak(), 6)

	for name, err := range map[string]error{
		"nothing":  second(e.m.Stop(ctx, false, 0, "")),
		"both":     second(e.m.Stop(ctx, true, 1, "")),
		"negative": second(e.m.Stop(ctx, false, -1, "")),
		"start":    second(e.m.Start(ctx, -1, "")),
	} {
		want(t, name, code(err), "INVALID_REQUEST")
	}
	want(t, "unknown group", code(second(e.m.Start(ctx, 0, "zzz"))), "BOT_NONE_AVAILABLE")
	want(t, "say to nobody", code(second(e.m.Say("hi", nil))), "BOT_NOT_ONLINE")
}

func second[T any](_ T, err error) error { return err }

func TestStartRevokesPendingStop(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
	e.add("", 1, 2, 3)
	e.start(0, "")
	e.online(3)
	if _, err := e.m.UpdateConfig(ctx, bot.ConfigPatch{RampPerSec: p(1)}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	e.stop(true, 0, "")
	stopping := 0
	for _, b := range e.status().Bots {
		if b.Stopping {
			stopping++
		}
	}
	if stopping == 0 {
		t.Error("no bot waits for its turn to leave")
	}
	e.start(0, "")
	e.online(3)
	if n := len(ch.Entered()); n > 5 {
		t.Errorf("%d logins: the waiting bots did not just stay", n)
	}
}

func TestDisable(t *testing.T) {
	e := newEnv(t)
	e.add("", 1)
	want(t, "off by default", code(second(e.m.Start(ctx, 0, ""))), "BOT_ENGINE_DISABLED")
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
	e.start(0, "")
	e.online(1)
	if _, err := e.m.UpdateConfig(ctx, bot.ConfigPatch{Enabled: p(false)}); err != nil {
		t.Fatal(err)
	}
	e.eventually("the bot to leave", func() bool { return e.bot(1).State == bot.StateStop && ch.Online() == 0 })
}

func TestTownLife(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	zone := bot.Zone{Village: 1, XMin: 474, XMax: 785, YMin: 158, YMax: 256}
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{
		Zones: &[]bot.Zone{zone}, WalkEnabled: p(true), WalkIntervalMinSec: p(1), WalkIntervalMaxSec: p(2),
		ChatIntervalMinSec: p(5), ChatIntervalMaxSec: p(6), Phrases: &[]string{"组队吗", "收材料"},
	})
	e.add("", 1)
	e.start(0, "")
	e.eventually("walks and chats", func() bool { return len(ch.Packets(bot.OpSetPosition)) > 10 && len(ch.Packets(bot.OpChat)) > 3 })
	for _, p := range ch.Packets(bot.OpSetPosition) {
		if x, y := binary.LittleEndian.Uint16(p.Payload), binary.LittleEndian.Uint16(p.Payload[2:]); x < 474 || x > 785 || y < 158 || y > 256 {
			t.Fatalf("walked to %d,%d", x, y)
		}
	}
	for _, p := range ch.Packets(bot.OpChat) {
		if text := string(p.Payload[11 : 11+9]); text != "组队吗" && text != "收材料" {
			t.Fatalf("said %q", text)
		}
	}
	if _, err := e.m.UpdateConfig(ctx, bot.ConfigPatch{Zones: &[]bot.Zone{{Village: 2, Area: 1, XMin: 10, XMax: 20, YMin: 30, YMax: 40}}}); err != nil {
		t.Fatal(err)
	}
	e.eventually("the move", func() bool { pos := e.bot(1).Position; return pos != nil && pos.Village == 2 && pos.Area == 1 })
	e.eventually("the area packet", func() bool { return len(ch.Packets(bot.OpSetArea)) == 2 })
	if b := ch.Packets(bot.OpSetArea)[1].Payload; b[0] != 2 || b[1] != 1 || b[7] != 1 || b[9] != 0 {
		t.Errorf("area packet %x", b)
	}
	want(t, "logins", len(ch.Packets(bot.OpLogin)), 1)
}

func TestReconnect(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
	e.add("", 1, 2)
	e.start(0, "")
	e.online(2)
	addr := ch.Addr()
	ch.Close()
	e.eventually("retries", func() bool { b := e.bot(1); return b.Attempts >= 2 && b.LastError != "" })
	ch = bottest.Listen(t, addr)
	e.online(2)
	want(t, "error after recovery", e.bot(1).LastError, "")
	ch.Kick(12)
	e.eventually("both again", func() bool { return len(ch.Entered()) == 4 })
	e.online(2)
}

func TestUnreachableChannel(t *testing.T) {
	e := newEnv(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	e.enable("127.0.0.1", port, bot.ConfigPatch{})
	e.add("", 1)
	begin := time.Now()
	e.start(0, "")
	st := e.status()
	if d := time.Since(begin); d > time.Second {
		t.Errorf("start and status took %v", d)
	}
	want(t, "online", st.Online, 0)
	e.eventually("a retry", func() bool {
		b := e.bot(1)
		return b.State == bot.StateWrong && b.RetryAt != nil && b.Attempts > 1 && strings.Contains(b.LastError, "not reachable")
	})
	e.eventually("the probe", func() bool { c := e.status().Channel; return c.CheckedAt != nil && !c.Reachable && c.Error != "" })
	want(t, "stopped", len(e.stop(true, 0, "")), 1)
	e.eventually("the stop", func() bool { return e.bot(1).State == bot.StateStop })
}

func TestLoginFailures(t *testing.T) {
	for name, c := range map[string]struct {
		setup func(*env, *bottest.Channel)
		want  string
		final bool
	}{
		"rejected":  {func(_ *env, ch *bottest.Channel) { ch.Reject = func(string) uint32 { return 10 } }, "reason 10", true},
		"banned":    {func(_ *env, ch *bottest.Channel) { ch.Reject = func(string) uint32 { return 26 } }, "reason 26", true},
		"unknown":   {func(_ *env, ch *bottest.Channel) { ch.Reject = func(string) uint32 { return 99 } }, "reason 99", false},
		"silent":    {func(_ *env, ch *bottest.Channel) { ch.Silent = true }, "did not accept the token", false},
		"enveloped": {func(_ *env, ch *bottest.Channel) { ch.Enveloped = true }, "anti-cheat", false},
		"signing": {func(e *env, _ *bottest.Channel) {
			e.opts.Token = func(int64) (string, error) { return "", errors.New("no key") }
		}, "no key", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			ch := bottest.Listen(t, "")
			c.setup(e, ch)
			e.opts.Timing.LoginTimeout = 100 * time.Millisecond
			if c.final {
				e.opts.Timing.LoginTimeout = 5 * time.Second
			}
			e.restart().enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
			e.add("", 1)
			e.start(0, "")
			e.eventually("the error", func() bool {
				b := e.bot(1)
				return b.State == bot.StateWrong && strings.Contains(b.LastError, c.want) && (b.RetryAt == nil) == c.final
			})
			if !c.final {
				return
			}
			time.Sleep(100 * time.Millisecond)
			want(t, "logins", len(ch.Packets(bot.OpLogin)), 1)
			want(t, "manual retry", len(e.start(0, "")), 1)
			e.eventually("the second login", func() bool { return len(ch.Packets(bot.OpLogin)) == 2 })
			e.eventually("the second error", func() bool { return e.bot(1).State == bot.StateWrong })
			e.stop(true, 0, "")
			want(t, "error cleared", e.bot(1).State, bot.StateStop)
		})
	}
}

func TestAutoOnlineAfterRestart(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	addr := ch.Addr()
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{AutoOnlineOnRestart: p(true), AutoOnlineCount: p(2)})
	e.add("", 1, 2, 3)
	if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 1, Enabled: p(false)}); err != nil {
		t.Fatal(err)
	}
	ch.Close()

	started := make(chan int, 1)
	e.opts.OnAutoOnline = func(n int, err error) {
		if err != nil {
			t.Error(err)
		}
		started <- n
	}
	e.restart()
	time.Sleep(100 * time.Millisecond)
	st := e.status()
	if st.RecoveringSince == nil || st.States[bot.StateStop] != 3 {
		t.Fatalf("the channel is down, but: %+v", st)
	}
	bottest.Listen(t, addr)
	e.online(2)
	want(t, "reported", <-started, 2)
	want(t, "disabled bot", e.bot(1).State, bot.StateStop)
	if e.status().RecoveringSince != nil {
		t.Error("still recovering")
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	e.enable("127.0.0.1", l.Addr().(*net.TCPAddr).Port, bot.ConfigPatch{})
	e.restart()
	e.eventually("the probe", func() bool { return strings.Contains(e.status().Channel.Error, "no game channel") })
	if e.status().RecoveringSince == nil {
		t.Error("does not wait for the channel")
	}
	e.stop(true, 0, "")
	if e.status().RecoveringSince != nil {
		t.Error("still waiting after the stop")
	}
}

func TestRoster(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
	outfit := bot.Outfit{Equipment: []int64{101, 102}, Avatars: []int64{39000}, Pet: 63000}
	saved, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 5, CharacNo: p(int64(50)), CharacName: p("甲"), Group: p(" 城镇 "), Outfit: &outfit})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.Group != "城镇" || saved.State != bot.StateStop {
		t.Errorf("saved %+v", saved)
	}
	e.start(0, "")
	e.online(1)

	if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 5, Group: p("b")}); err != nil {
		t.Fatal(err)
	}
	b := e.bot(5)
	if b.State != bot.StateRun || b.Group != "b" || b.Outfit.Pet != 63000 || len(b.Outfit.Equipment) != 2 || b.CharacName != "甲" {
		t.Errorf("after the change: %+v", b)
	}
	if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 5, CharacNo: p(int64(51)), CharacSlot: p(uint8(4))}); err != nil {
		t.Fatal(err)
	}
	e.eventually("the new login", func() bool { return len(ch.Entered()) == 2 })
	e.online(1)
	want(t, "slot", ch.Packets(bot.OpSelect)[1].Payload[0], 4)
	want(t, "name of the old character", e.bot(5).CharacName, "")
	var rows int
	if err := e.store.DB().QueryRow("SELECT COUNT(*) FROM bot_registry").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d rows, %v", rows, err)
	}

	if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 5, Enabled: p(false)}); err != nil {
		t.Fatal(err)
	}
	want(t, "disabled", e.bot(5).State, bot.StateStop)
	want(t, "start of a disabled bot", code(second(e.m.Start(ctx, 0, ""))), "BOT_NONE_AVAILABLE")

	e.restart()
	if _, err := e.m.SaveEntry(ctx, bot.EntryPatch{UID: 5, Enabled: p(true)}); err != nil {
		t.Fatal(err)
	}
	want(t, "slot after the restart", e.bot(5).CharacSlot, 4)
	e.start(0, "")
	e.online(1)
	if _, err := e.m.RemoveEntry(ctx, 5); err != nil {
		t.Fatal(err)
	}
	want(t, "total", e.status().Total, 0)
	e.eventually("the logout", func() bool { return ch.Online() == 0 })
	want(t, "removed twice", code(second(e.m.RemoveEntry(ctx, 5))), "NOT_FOUND")

	for name, patch := range map[string]bot.EntryPatch{
		"no character": {UID: 6},
		"no uid":       {CharacNo: p(int64(1))},
		"slot":         {UID: 6, CharacNo: p(int64(1)), CharacSlot: p(uint8(24))},
		"item":         {UID: 6, CharacNo: p(int64(1)), Outfit: &bot.Outfit{Avatars: []int64{-1}}},
		"group":        {UID: 6, CharacNo: p(int64(1)), Group: p(strings.Repeat("g", 51))},
	} {
		want(t, name, code(second(e.m.SaveEntry(ctx, patch))), "INVALID_REQUEST")
	}
}

func TestSayTargets(t *testing.T) {
	e := newEnv(t)
	ch := bottest.Listen(t, "")
	e.enable(ch.Host(), ch.Port(), bot.ConfigPatch{})
	e.add("", 1, 2, 3)
	e.start(2, "")
	e.online(2)
	res, err := e.m.Say("hi", []int64{2, 3, 3})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Sent, []int64{2}) || len(res.Failed) != 1 || res.Failed[0].UID != 3 {
		t.Errorf("result %+v", res)
	}
	res, err = e.m.Say("all", nil)
	if err != nil || len(res.Sent) != 2 {
		t.Errorf("result %+v, %v", res, err)
	}
	e.eventually("three lines", func() bool { return len(ch.Packets(bot.OpChat)) == 3 })
	for _, text := range []string{"", " \n", strings.Repeat("x", 101)} {
		want(t, "text", code(second(e.m.Say(text, nil))), "INVALID_REQUEST")
	}
}

func TestBrokenConfiguration(t *testing.T) {
	e := newEnv(t)
	if err := e.store.SetSetting(ctx, "bot_config", map[string]any{"enabled": true, "ramp_per_sec": 0}); err != nil {
		t.Fatal(err)
	}
	e.restart()
	if st := e.status(); st.Enabled || st.Config.RampPerSec != 2 {
		t.Errorf("config %+v", st.Config)
	}
}
