package cdk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/gm"
)

var (
	errNotFound  = apperr.New(400, "CDK_NOT_FOUND", "this code does not exist")
	errDisabled  = apperr.New(400, "CDK_DISABLED", "this code is currently disabled")
	errExpired   = apperr.New(400, "CDK_EXPIRED", "this code has expired")
	errRevoked   = apperr.New(400, "CDK_REVOKED", "this code has been revoked")
	errExhausted = apperr.New(409, "CDK_EXHAUSTED", "this code has been used up")
	errRedeemed  = apperr.New(409, "CDK_ALREADY_REDEEMED", "this account has already redeemed this gift")
	errCharacter = apperr.New(400, "CHARACTER_REQUIRED", "choose the character that receives the reward")
	errForeign   = apperr.New(400, "CHARACTER_INVALID", "this character does not belong to the account")
	errDelivery  = apperr.New(503, "CDK_DELIVERY_FAILED", "the reward could not be delivered; the code was not used, try again later")
	errPartial   = apperr.New(500, "CDK_DELIVERY_INCOMPLETE", "only a part of the reward could be delivered; please contact a game master")
)

type Request struct {
	Username string `json:"username"`
	Password string `json:"password"`
	CharacNo int64  `json:"charac_no"`
	Code     string `json:"code"`
	IP       string `json:"-"`
}

type Result struct {
	RedemptionID int64  `json:"redemption_id"`
	BatchID      int64  `json:"batch_id"`
	BatchName    string `json:"batch_name"`
	Code         string `json:"code"`
	UID          int64  `json:"uid"`
	Username     string `json:"username"`
	CharacNo     int64  `json:"charac_no"`
	CharacName   string `json:"charac_name"`
	Reward       Reward `json:"reward"`
}

type ticket struct {
	batchID                 int64
	name, mode, reward      string
	perAccount, totalLimit  int64
	status                  string
	maxUses, used, redeemed int64
}

func (s *Service) lookup(ctx context.Context, q queryer, code string) (*ticket, error) {
	var t ticket
	var enabled bool
	var expires sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT b.id, b.name, b.code_mode, b.reward_json, b.max_uses_per_account, b.total_uses_limit, b.enabled, b.expires_at, c.status, c.max_uses, c.used_count
		FROM cdk_codes c JOIN cdk_batches b ON b.id = c.batch_id WHERE c.code = ?`, code).
		Scan(&t.batchID, &t.name, &t.mode, &t.reward, &t.perAccount, &t.totalLimit, &enabled, &expires, &t.status, &t.maxUses, &t.used)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, errNotFound
	case err != nil:
		return nil, err
	case !enabled:
		return nil, errDisabled
	case expires.Valid && s.now().UnixMilli() >= expires.Int64:
		return nil, errExpired
	case t.status == "revoked":
		return nil, errRevoked
	}
	return &t, nil
}

func (s *Service) Redeem(ctx context.Context, req Request) (*Result, error) {
	ipKey := "ip|" + req.IP
	if wait := s.limiter.Attempt(ipKey); wait > 0 {
		return nil, tooMany(wait)
	}
	p, err := s.players.Authenticate(ctx, req.Username, req.Password, req.IP)
	if err != nil {
		return nil, err
	}
	res := &Result{Code: NormalizeCode(req.Code), UID: p.UID, Username: p.Username}
	accountKey := fmt.Sprintf("uid|%d", p.UID)
	if wait := s.limiter.Attempt(accountKey); wait > 0 {
		return res, tooMany(wait)
	}
	if err := s.redeem(ctx, req, res); err != nil {
		return res, err
	}
	s.limiter.Success(ipKey)
	s.limiter.Success(accountKey)
	return res, nil
}

func tooMany(wait time.Duration) error {
	e := apperr.RateLimited(wait)
	e.Message = "too many redemption attempts, try again later"
	return e
}

func (s *Service) redeem(ctx context.Context, req Request, res *Result) error {
	if len(res.Code) > 64 {
		res.Code = ""
		return errNotFound
	}
	t, err := s.lookup(ctx, s.db, res.Code)
	if err != nil {
		return err
	}
	res.BatchID, res.BatchName = t.batchID, t.name
	if err := json.Unmarshal([]byte(t.reward), &res.Reward); err != nil {
		return err
	}
	if res.Reward.needsCharacter() {
		if req.CharacNo <= 0 {
			return errCharacter
		}
		own, err := s.game.PlayerCharacters(ctx, res.UID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(own, func(c gm.PlayerCharacter) bool { return c.CharacNo == req.CharacNo })
		if i < 0 {
			return errForeign
		}
		res.CharacNo, res.CharacName = own[i].CharacNo, own[i].Name
	}
	if err := s.reserve(ctx, res, req.IP); err != nil {
		return err
	}

	ctx = context.WithoutCancel(ctx)
	partial, err := s.deliver(ctx, res)
	if err == nil {
		if err := s.finish(ctx, res, "success", ""); err != nil {
			log.Printf("cdk: redemption %d was delivered but stays pending: %v", res.RedemptionID, err)
		}
		return nil
	}
	if partial {
		if err := s.finish(ctx, res, "pending", "partially delivered: "+err.Error()); err != nil {
			log.Printf("cdk: record redemption %d: %v", res.RedemptionID, err)
		}
		return errPartial.Wrap(err).With(map[string]any{"redemption_id": res.RedemptionID})
	}
	if undo := s.finish(ctx, res, "failed", err.Error()); undo != nil {
		log.Printf("cdk: the code of redemption %d could not be given back: %v", res.RedemptionID, undo)
		return errPartial.Wrap(errors.Join(err, undo)).With(map[string]any{"redemption_id": res.RedemptionID})
	}
	fail := errDelivery.Wrap(err)
	var cause *apperr.Error
	if errors.As(err, &cause) {
		fail.Details = map[string]any{"reason": cause.Message}
	}
	return fail
}

func (s *Service) reserve(ctx context.Context, res *Result, ip string) error {
	return s.store.WithTx(ctx, func(tx *sql.Tx) error {
		t, err := s.lookup(ctx, tx, res.Code)
		if err != nil {
			return err
		}
		if t.batchID != res.BatchID {
			return errNotFound
		}
		var mine, all int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN uid = ? THEN 1 END), COUNT(*) FROM cdk_redemptions
			WHERE batch_id = ? AND status IN ('pending','success')`, res.UID, t.batchID).Scan(&mine, &all); err != nil {
			return err
		}
		switch {
		case mine >= t.perAccount:
			return errRedeemed
		case t.status != "active",
			t.mode == SingleUse && t.used != 0,
			t.maxUses > 0 && t.used >= t.maxUses,
			t.totalLimit > 0 && all >= t.totalLimit:
			return errExhausted
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cdk_codes SET used_count = used_count + 1,
			status = CASE WHEN max_uses > 0 AND used_count + 1 >= max_uses THEN 'used' ELSE status END WHERE code = ?`, res.Code); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO cdk_redemptions(batch_id, batch_name, code, uid, username, charac_no, charac_name, ip, reward_json, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?)`, t.batchID, t.name, res.Code, res.UID, res.Username, res.CharacNo, res.CharacName, ip, t.reward, s.now().UnixMilli())
		if err != nil {
			return err
		}
		res.RedemptionID, err = r.LastInsertId()
		return err
	})
}

func (s *Service) deliver(ctx context.Context, res *Result) (partial bool, err error) {
	r := &res.Reward
	if r.needsCharacter() {
		if _, err := s.game.CheckMail(ctx, r.mail()); err != nil {
			return false, err
		}
	}
	recharged := r.Cera > 0 || r.CeraPoint > 0
	if recharged {
		if _, err := s.game.Recharge(ctx, gm.CeraRequest{UID: res.UID, Cera: r.Cera, CeraPoint: r.CeraPoint}); err != nil {
			return apperr.Code(err) == "RECHARGE_INCOMPLETE", err
		}
	}
	if !r.needsCharacter() {
		return false, nil
	}
	if _, err := s.game.SendMail(ctx, res.CharacNo, r.mail()); err != nil {
		if recharged {
			if undo := s.game.RevertRecharge(ctx, res.UID, r.Cera, r.CeraPoint); undo != nil {
				return true, errors.Join(err, undo)
			}
		}
		return false, err
	}
	return false, nil
}

func (s *Service) finish(ctx context.Context, res *Result, status, msg string) error {
	return s.store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE cdk_redemptions SET status = ?, error_msg = ?, completed_at = ? WHERE id = ?",
			status, msg, s.now().UnixMilli(), res.RedemptionID); err != nil || status != "failed" {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE cdk_codes SET used_count = MAX(used_count - 1, 0), status = CASE status WHEN 'used' THEN 'active' ELSE status END
			WHERE code = ? AND batch_id = ?`, res.Code, res.BatchID)
		return err
	})
}

type Redemption struct {
	ID          int64      `json:"id"`
	BatchID     int64      `json:"batch_id"`
	BatchName   string     `json:"batch_name"`
	Code        string     `json:"code"`
	UID         int64      `json:"uid"`
	Username    string     `json:"username"`
	CharacNo    int64      `json:"charac_no"`
	CharacName  string     `json:"charac_name"`
	IP          string     `json:"ip"`
	Reward      Reward     `json:"reward"`
	Status      string     `json:"status"`
	ErrorMsg    string     `json:"error_msg"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type RedemptionQuery struct {
	BatchID, UID int64
	Code         string
	Page         gm.Page
}

func (s *Service) Redemptions(ctx context.Context, q RedemptionQuery) (*gm.List[Redemption], error) {
	conds, args := []string{"1 = 1"}, []any{}
	add := func(cond string, v any) { conds, args = append(conds, cond), append(args, v) }
	if q.BatchID != 0 {
		add("batch_id = ?", q.BatchID)
	}
	if q.UID != 0 {
		add("uid = ?", q.UID)
	}
	if code := NormalizeCode(q.Code); code != "" {
		add("code = ?", code)
	}
	where := strings.Join(conds, " AND ")
	out := &gm.List[Redemption]{Items: []Redemption{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM cdk_redemptions WHERE "+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	err := s.rows(ctx, func(r *sql.Rows) error {
		var v Redemption
		var reward string
		var created int64
		var completed sql.NullInt64
		if err := r.Scan(&v.ID, &v.BatchID, &v.BatchName, &v.Code, &v.UID, &v.Username, &v.CharacNo, &v.CharacName, &v.IP,
			&reward, &v.Status, &v.ErrorMsg, &created, &completed); err != nil {
			return err
		}
		v.CreatedAt, v.CompletedAt = fromMillis(created), optionalTime(completed)
		err := json.Unmarshal([]byte(reward), &v.Reward)
		out.Items = append(out.Items, v)
		return err
	}, `SELECT id, batch_id, batch_name, code, uid, username, charac_no, charac_name, ip, reward_json, status, error_msg, created_at, completed_at
		FROM cdk_redemptions WHERE `+where+" ORDER BY id DESC LIMIT ? OFFSET ?", append(args, q.Page.Size, (q.Page.Number-1)*q.Page.Size)...)
	return out, err
}
