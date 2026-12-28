package cdk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type fakeGame struct {
	mu                 sync.Mutex
	mails, cera, point map[int64]int64
	sent               []gm.Mail
	checkErr           error
	mailErr, ceraErr   error
	undoErr            error
}

func (g *fakeGame) Authenticate(_ context.Context, username, password, _ string) (*gateway.Player, error) {
	var uid int64
	if _, err := fmt.Sscanf(username, "p%d", &uid); err != nil || password != "ok" {
		return nil, apperr.New(401, "INVALID_CREDENTIALS", "wrong")
	}
	return &gateway.Player{UID: uid, Username: username}, nil
}

func (g *fakeGame) PlayerCharacters(_ context.Context, uid int64) ([]gm.PlayerCharacter, error) {
	return []gm.PlayerCharacter{{CharacNo: uid * 10, Name: "c"}}, nil
}

func (g *fakeGame) CheckMail(context.Context, gm.Mail) ([]string, error) {
	return []string{}, g.checkErr
}

func (g *fakeGame) SendMail(_ context.Context, cid int64, m gm.Mail) (*gm.SendResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mailErr == nil {
		g.mails[cid]++
		g.sent = append(g.sent, m)
	}
	return nil, g.mailErr
}

func (g *fakeGame) Recharge(_ context.Context, r gm.CeraRequest) (*gm.CeraResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ceraErr == nil {
		g.cera[r.UID] += r.Cera
		g.point[r.UID] += r.CeraPoint
	}
	return nil, g.ceraErr
}

func (g *fakeGame) RevertRecharge(_ context.Context, uid, cera, point int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.undoErr == nil {
		g.cera[uid] -= cera
		g.point[uid] -= point
	}
	return g.undoErr
}

type env struct {
	*testing.T
	*Service
	game  *fakeGame
	clock atomic.Int64
	ips   atomic.Int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e := &env{T: t, game: &fakeGame{mails: map[int64]int64{}, cera: map[int64]int64{}, point: map[int64]int64{}}}
	e.clock.Store(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix())
	e.Service = NewService(store, e.game, e.game, func() time.Time { return time.Unix(e.clock.Load(), 0) })
	return e
}

func (e *env) create(b NewBatch) *Created {
	e.Helper()
	if b.Name == "" {
		b.Name = "gift"
	}
	c, err := e.Create(context.Background(), b)
	if err != nil {
		e.Fatal(err)
	}
	return c
}

func (e *env) try(uid int64, code string) string {
	_, err := e.Redeem(context.Background(), Request{Username: fmt.Sprintf("p%d", uid), Password: "ok", CharacNo: uid * 10, Code: code, IP: fmt.Sprint(e.ips.Add(1))})
	if err == nil {
		return ""
	}
	return apperr.Code(err)
}

func (e *env) expect(uid int64, code, want string) {
	e.Helper()
	if got := e.try(uid, code); got != want {
		e.Fatalf("p%d redeems %s: got %q, want %q", uid, code, got, want)
	}
}

func (e *env) code(code string) Code {
	e.Helper()
	c, err := scanCode(e.db.QueryRow("SELECT "+codeColumns+" FROM cdk_codes WHERE code = ?", code))
	if err != nil {
		e.Fatal(err)
	}
	return c
}

func (e *env) last() Redemption {
	e.Helper()
	l, err := e.Redemptions(context.Background(), RedemptionQuery{Page: gm.Page{Number: 1, Size: 1}})
	if err != nil || len(l.Items) != 1 {
		e.Fatal(l, err)
	}
	return l.Items[0]
}

var cera = Reward{Cera: 100, CeraPoint: 5}

func TestCreateAndGenerate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	c := e.create(NewBatch{CodeMode: SingleUse, Reward: cera, Count: 300, Prefix: "vip"})
	seen := map[string]bool{}
	format := regexp.MustCompile(`^VIP(-[A-HJ-NP-Z2-9]{4}){3}$`)
	for _, code := range c.Codes {
		if seen[code] || !format.MatchString(code) {
			t.Fatalf("bad code %q", code)
		}
		seen[code] = true
	}
	if b := c.Batch; len(seen) != 300 || b.TotalCodes != 300 || b.ActiveCodes != 300 || b.MaxUsesPerAccount != 1 || !b.Enabled ||
		b.Reward.MailTitle != "CDK 礼包兑换" || b.Reward.Items == nil {
		t.Fatalf("%+v", b)
	}
	if more, err := e.Generate(ctx, c.Batch.ID, 2, ""); err != nil || len(more) != 2 || !strings.HasPrefix(more[0], "VIP-") {
		t.Fatal(more, err)
	}
	shared := e.create(NewBatch{CodeMode: Shared, Reward: cera, CustomCode: " welcome-2026 ", TotalUsesLimit: 3})
	if len(shared.Codes) != 1 || shared.Codes[0] != "WELCOME-2026" || e.code("WELCOME-2026").MaxUses != 3 {
		t.Fatalf("%+v", shared)
	}
	if auto := e.create(NewBatch{CodeMode: Shared, Reward: cera}); len(auto.Codes) != 1 || !strings.HasPrefix(auto.Codes[0], "AG-") {
		t.Fatalf("%+v", auto)
	}
	if _, err := e.Create(ctx, NewBatch{Name: "x", CodeMode: Shared, Reward: cera, CustomCode: "Welcome-2026"}); apperr.Code(err) != "CDK_CODE_EXISTS" {
		t.Fatal(err)
	}
	if l, _ := e.Batches(ctx, gm.Page{Number: 1, Size: 10}); l.Total != 3 || l.Items[0].ID != 3 {
		t.Fatalf("a failed creation left a batch behind: %+v", l)
	}
	if _, err := e.Generate(ctx, shared.Batch.ID, 1, ""); apperr.Code(err) != "INVALID_REQUEST" {
		t.Fatal(err)
	}
	past, zero := time.Unix(1, 0), int64(0)
	for _, bad := range []NewBatch{
		{CodeMode: SingleUse, Reward: cera}, {Name: "x", CodeMode: "other", Reward: cera}, {Name: "x", CodeMode: SingleUse},
		{Name: "x", CodeMode: SingleUse, Reward: Reward{Gold: -1, Cera: 1}}, {Name: "x", CodeMode: SingleUse, Reward: Reward{Cera: 1 << 40}},
		{Name: "x", CodeMode: SingleUse, Reward: cera, Count: 5001}, {Name: "x", CodeMode: SingleUse, Reward: cera, CustomCode: "ABCD"},
		{Name: "x", CodeMode: Shared, Reward: cera, CustomCode: "AB"}, {Name: "x", CodeMode: Shared, Reward: cera, CustomCode: "礼包礼包"},
		{Name: "x", CodeMode: Shared, Reward: cera, CustomCode: "=CMD()"}, {Name: "x", CodeMode: Shared, Reward: cera, Count: 2},
		{Name: "x", CodeMode: SingleUse, Reward: cera, Prefix: "a b"}, {Name: "x", CodeMode: SingleUse, Reward: cera, ExpiresAt: &past},
		{Name: "x", CodeMode: SingleUse, Reward: cera, MaxUsesPerAccount: &zero}, {Name: "x", CodeMode: SingleUse, Reward: cera, TotalUsesLimit: -1},
	} {
		if _, err := e.Create(ctx, bad); apperr.Code(err) != "INVALID_REQUEST" {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	e.game.checkErr = apperr.New(400, "UNKNOWN_ITEM", "x")
	if _, err := e.Create(ctx, NewBatch{Name: "x", CodeMode: SingleUse, Reward: Reward{Items: []gm.Attachment{{Kind: "basic", ItemID: 1}}}}); apperr.Code(err) != "UNKNOWN_ITEM" {
		t.Error(err)
	}
}

func TestRedeemRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	single := e.create(NewBatch{CodeMode: SingleUse, Reward: Reward{Gold: 7, Cera: 1, Items: []gm.Attachment{{Kind: "basic", ItemID: 5}}}, Count: 4})
	c := single.Codes
	e.expect(1, "NOPE", "CDK_NOT_FOUND")
	e.expect(1, " "+strings.ToLower(c[0])+"\n", "")
	if m := e.game.sent[0]; len(m.Attachments) != 2 || m.Attachments[1].Gold != 7 || *m.Attachments[0].Count != 1 || e.game.cera[1] != 1 || e.game.mails[10] != 1 {
		t.Fatalf("%+v", e.game)
	}
	if r := e.last(); r.Status != "success" || r.CharacNo != 10 || r.UID != 1 || r.CompletedAt == nil || r.Reward.Gold != 7 {
		t.Fatalf("%+v", r)
	}
	e.expect(1, c[0], "CDK_ALREADY_REDEEMED")
	e.expect(1, c[1], "CDK_ALREADY_REDEEMED")
	e.expect(2, c[0], "CDK_EXHAUSTED")

	for cid, want := range map[int64]string{0: "CHARACTER_REQUIRED", 10: "CHARACTER_INVALID"} {
		if _, err := e.Redeem(ctx, Request{Username: "p2", Password: "ok", CharacNo: cid, Code: c[1], IP: "x"}); apperr.Code(err) != want {
			t.Errorf("character %d: %v", cid, err)
		}
	}
	if e.code(c[1]).UsedCount != 0 {
		t.Fatal("a refused redemption used the code")
	}
	if _, err := e.Revoke(ctx, strings.ToLower(c[1])); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Revoke(ctx, c[0]); apperr.Code(err) != "CDK_ALREADY_USED" {
		t.Fatal(err)
	}
	e.expect(2, c[1], "CDK_REVOKED")

	update := func(id int64, patch string) *Batch {
		t.Helper()
		b, err := e.Update(ctx, id, []byte(patch))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	update(single.Batch.ID, `{"enabled":false}`)
	e.expect(2, c[2], "CDK_DISABLED")
	update(single.Batch.ID, `{"enabled":true,"expires_at":"2026-01-02T00:00:00Z"}`)
	e.clock.Add(24 * 3600)
	e.expect(2, c[2], "CDK_EXPIRED")
	if b := update(single.Batch.ID, `{"expires_at":null,"total_uses_limit":1,"name":"新名"}`); b.ExpiresAt != nil || b.Name != "新名" || b.UsedCodes != 1 || b.RevokedCodes != 1 || b.RedemptionCount != 1 {
		t.Fatalf("%+v", b)
	}
	e.expect(2, c[2], "CDK_EXHAUSTED")
	update(single.Batch.ID, `{"total_uses_limit":0,"max_uses_per_account":2}`)
	e.expect(1, c[2], "")
	e.expect(1, c[3], "CDK_ALREADY_REDEEMED")
	for _, bad := range []string{`{"reward":{"cera":1}}`, `{"name":""}`, `{"max_uses_per_account":0}`, `[]`} {
		if _, err := e.Update(ctx, single.Batch.ID, []byte(bad)); apperr.Code(err) != "INVALID_REQUEST" {
			t.Errorf("%s: %v", bad, err)
		}
	}

	shared := e.create(NewBatch{CodeMode: Shared, Reward: cera, CustomCode: "PARTY", TotalUsesLimit: 1})
	if res, err := e.Redeem(ctx, Request{Username: "p1", Password: "ok", Code: "party", IP: "y"}); err != nil || res.CharacNo != 0 || e.game.point[1] != 5 {
		t.Fatal(res, err)
	}
	e.expect(2, "PARTY", "CDK_EXHAUSTED")
	update(shared.Batch.ID, `{"total_uses_limit":2}`)
	e.expect(1, "PARTY", "CDK_ALREADY_REDEEMED")
	e.expect(2, "PARTY", "")
	if c := e.code("PARTY"); c.Status != "used" || c.UsedCount != 2 {
		t.Fatalf("%+v", c)
	}

	if _, err := e.Delete(ctx, shared.Batch.ID); err != nil {
		t.Fatal(err)
	}
	e.expect(3, "PARTY", "CDK_NOT_FOUND")
	if l, err := e.Redemptions(ctx, RedemptionQuery{Code: "party", UID: 2, BatchID: shared.Batch.ID, Page: gm.Page{Number: 1, Size: 9}}); err != nil || l.Total != 1 {
		t.Fatal("the history was deleted with the batch", err)
	}
	if _, err := e.Delete(ctx, shared.Batch.ID); apperr.Code(err) != "NOT_FOUND" {
		t.Fatal(err)
	}
}

func TestConcurrentRedemption(t *testing.T) {
	e := newEnv(t)
	run := func(n int, uid func(i int) int64, code string) (ok int64) {
		var wg sync.WaitGroup
		var won atomic.Int64
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch got := e.try(uid(i), code); got {
				case "":
					won.Add(1)
				case "CDK_EXHAUSTED", "CDK_ALREADY_REDEEMED", "RATE_LIMITED":
				default:
					t.Errorf("unexpected %q", got)
				}
			}()
		}
		wg.Wait()
		return won.Load()
	}
	many := func(i int) int64 { return int64(100 + i) }
	single := e.create(NewBatch{CodeMode: SingleUse, Reward: cera, Count: 1}).Codes[0]
	if n := run(20, many, single); n != 1 {
		t.Fatalf("a single-use code was redeemed %d times", n)
	}
	shared := e.create(NewBatch{CodeMode: Shared, Reward: cera, TotalUsesLimit: 5}).Codes[0]
	if n := run(20, many, shared); n != 5 || e.code(shared).UsedCount != 5 {
		t.Fatalf("a code for 5 was redeemed %d times", n)
	}
	open := e.create(NewBatch{CodeMode: Shared, Reward: cera}).Codes[0]
	if n := run(9, func(int) int64 { return 7 }, open); n != 1 || e.game.cera[7] != 100 {
		t.Fatalf("one account redeemed %d times", n)
	}
}

func TestFailedDelivery(t *testing.T) {
	e := newEnv(t)
	both := Reward{Cera: 100, Gold: 5}
	code := e.create(NewBatch{CodeMode: SingleUse, Reward: both, Count: 1}).Codes[0]
	restored := func(what string) {
		t.Helper()
		if c, r := e.code(code), e.last(); c.Status != "active" || c.UsedCount != 0 || r.Status != "failed" || r.ErrorMsg == "" || e.game.cera[1] != 0 || len(e.game.mails) != 0 {
			t.Fatalf("%s: %+v %+v %+v", what, c, r, e.game)
		}
	}
	e.game.ceraErr = errors.New("connection reset")
	e.expect(1, code, "CDK_DELIVERY_FAILED")
	restored("recharge failed")

	e.game.ceraErr, e.game.mailErr = nil, errors.New("table is full")
	e.expect(1, code, "CDK_DELIVERY_FAILED")
	restored("mail failed")

	e.game.mailErr, e.game.checkErr = nil, apperr.New(400, "UNKNOWN_ITEM", "gone")
	e.expect(1, code, "CDK_DELIVERY_FAILED")
	restored("mail became invalid")

	e.game.checkErr, e.game.mailErr, e.game.undoErr = nil, errors.New("table is full"), errors.New("spent")
	e.expect(1, code, "CDK_DELIVERY_INCOMPLETE")
	if r := e.last(); e.code(code).Status != "used" || r.Status != "pending" || !strings.Contains(r.ErrorMsg, "partially delivered") {
		t.Fatalf("%+v", r)
	}
	e.game.mailErr = nil
	e.expect(1, code, "CDK_ALREADY_REDEEMED")

	code = e.create(NewBatch{CodeMode: Shared, Reward: cera}).Codes[0]
	res := &Result{Code: code, UID: 9, BatchID: 2}
	if err := e.reserve(context.Background(), res, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Revoke(context.Background(), code); err != nil {
		t.Fatal(err)
	}
	if err := e.finish(context.Background(), res, "failed", "x"); err != nil {
		t.Fatal(err)
	}
	if c := e.code(code); c.Status != "revoked" || c.UsedCount != 0 {
		t.Fatalf("%+v", c)
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t)
	good := e.create(NewBatch{CodeMode: SingleUse, Reward: cera, Count: 1}).Codes[0]
	do := func(user, password, code, ip string) string {
		_, err := e.Redeem(context.Background(), Request{Username: user, Password: password, Code: code, IP: ip})
		return apperr.Code(err)
	}
	for i := range 10 {
		if got := do(fmt.Sprintf("p%d", i+1), "ok", "GUESS", "a"); got != "CDK_NOT_FOUND" {
			t.Fatal(got)
		}
	}
	if got := do("p50", "ok", good, "a"); got != "RATE_LIMITED" {
		t.Fatal(got)
	}
	for i := range 10 {
		if got := do("p60", "ok", "GUESS", fmt.Sprint("b", i)); got != "CDK_NOT_FOUND" {
			t.Fatal(got)
		}
	}
	if got := do("p60", "ok", good, "c"); got != "RATE_LIMITED" {
		t.Fatal(got)
	}
	for i := range 12 {
		if got := do("p70", "bad", good, fmt.Sprint("d", i)); got != "INVALID_CREDENTIALS" {
			t.Fatal(got)
		}
	}
	e.expect(70, good, "")
	e.clock.Add(61)
	if got := do("p50", "ok", good, "a"); got != "CDK_EXHAUSTED" {
		t.Fatal(got)
	}
}

func TestListAndExport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	b := e.create(NewBatch{CodeMode: SingleUse, Reward: cera, Count: 5})
	e.expect(1, b.Codes[0], "")
	if _, err := e.Revoke(ctx, b.Codes[1]); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[CodeQuery]int{
		{Status: "all"}: 5, {Status: "active"}: 3, {Status: "used"}: 1, {Status: "revoked"}: 1,
		{Status: "all", Text: strings.ToLower(b.Codes[2][3:])}: 1, {Status: "all", Text: "%"}: 0,
	} {
		q.Page = gm.Page{Number: 1, Size: 2}
		l, err := e.Codes(ctx, b.Batch.ID, q)
		if err != nil || l.Total != want || len(l.Items) != min(want, 2) {
			t.Errorf("%+v: %+v %v", q, l, err)
		}
	}
	if _, err := e.Codes(ctx, 99, CodeQuery{Status: "all", Page: gm.Page{Number: 1, Size: 1}}); apperr.Code(err) != "NOT_FOUND" {
		t.Error(err)
	}
	var buf bytes.Buffer
	if err := e.Export(ctx, &buf, b.Batch.ID, "txt", "active"); err != nil || buf.String() != strings.Join(b.Codes[2:], "\n")+"\n" {
		t.Errorf("%q %v", buf.String(), err)
	}
	buf.Reset()
	if err := e.Export(ctx, &buf, b.Batch.ID, "csv", "all"); err != nil || strings.Count(buf.String(), "\n") != 6 ||
		!strings.HasPrefix(buf.String(), "code,status,max_uses,used_count,created_at\n"+b.Codes[0]+",used,1,1,2026-01-01T00:00:00Z\n") {
		t.Errorf("%q %v", buf.String(), err)
	}
}
