package cdk

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const (
	SingleUse = "single_use"
	Shared    = "shared"
)

const (
	defaultTitle = "CDK 礼包兑换"
	defaultBody  = "感谢游玩，请查收您的兑换奖励。"

	maxName        = 100
	maxDescription = 500
	maxLimit       = 1_000_000_000
)

type Reward struct {
	MailTitle string          `json:"mail_title"`
	MailBody  string          `json:"mail_body"`
	Gold      int64           `json:"gold"`
	Cera      int64           `json:"cera"`
	CeraPoint int64           `json:"cera_point"`
	Items     []gm.Attachment `json:"items"`
}

func (r *Reward) needsCharacter() bool { return r.Gold > 0 || len(r.Items) > 0 }

func (r *Reward) mail() gm.Mail {
	m := gm.Mail{Title: r.MailTitle, Body: r.MailBody, Attachments: append([]gm.Attachment{}, r.Items...)}
	if r.Gold > 0 {
		m.Attachments = append(m.Attachments, gm.Attachment{Kind: "gold_only", Gold: r.Gold})
	}
	return m
}

func (r *Reward) normalize() error {
	if r.MailTitle = strings.TrimSpace(r.MailTitle); r.MailTitle == "" {
		r.MailTitle = defaultTitle
	}
	if r.MailBody = strings.TrimSpace(r.MailBody); r.MailBody == "" {
		r.MailBody = defaultBody
	}
	if r.Items == nil {
		r.Items = []gm.Attachment{}
	}
	for i := range r.Items {
		if one := int64(1); r.Items[i].Count == nil {
			r.Items[i].Count = &one
		}
	}
	for _, f := range []struct {
		name      string
		v, atMost int64
	}{{"gold", r.Gold, gm.MaxGold}, {"cera", r.Cera, gm.MaxCera}, {"cera_point", r.CeraPoint, gm.MaxCera}} {
		if f.v < 0 || f.v > f.atMost {
			return apperr.BadRequest(fmt.Sprintf("reward.%s must be between 0 and %d", f.name, f.atMost))
		}
	}
	if !r.needsCharacter() && r.Cera == 0 && r.CeraPoint == 0 {
		return apperr.BadRequest("the reward is empty: give gold, cera, cera_point or items")
	}
	return nil
}

type Settings struct {
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	Enabled           bool       `json:"enabled"`
	ExpiresAt         *time.Time `json:"expires_at"`
	MaxUsesPerAccount int64      `json:"max_uses_per_account"`
	TotalUsesLimit    int64      `json:"total_uses_limit"`
}

func (s *Settings) validate() error {
	s.Name, s.Description = strings.TrimSpace(s.Name), strings.TrimSpace(s.Description)
	switch {
	case s.Name == "" || utf8.RuneCountInString(s.Name) > maxName:
		return apperr.BadRequest(fmt.Sprintf("name must have 1-%d characters", maxName))
	case utf8.RuneCountInString(s.Description) > maxDescription:
		return apperr.BadRequest(fmt.Sprintf("description must have at most %d characters", maxDescription))
	case s.MaxUsesPerAccount < 1 || s.MaxUsesPerAccount > maxLimit:
		return apperr.BadRequest("max_uses_per_account must be at least 1")
	case s.TotalUsesLimit < 0 || s.TotalUsesLimit > maxLimit:
		return apperr.BadRequest("total_uses_limit must not be negative")
	}
	return nil
}

type Batch struct {
	ID int64 `json:"id"`
	Settings
	CodeMode  string    `json:"code_mode"`
	Prefix    string    `json:"prefix"`
	Reward    Reward    `json:"reward"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	TotalCodes      int64 `json:"total_codes"`
	ActiveCodes     int64 `json:"active_codes"`
	UsedCodes       int64 `json:"used_codes"`
	RevokedCodes    int64 `json:"revoked_codes"`
	RedemptionCount int64 `json:"redemption_count"`
}

type NewBatch struct {
	Name              string     `json:"name"`
	Description       string     `json:"description"`
	CodeMode          string     `json:"code_mode"`
	Reward            Reward     `json:"reward"`
	MaxUsesPerAccount *int64     `json:"max_uses_per_account"`
	TotalUsesLimit    int64      `json:"total_uses_limit"`
	ExpiresAt         *time.Time `json:"expires_at"`
	Count             int        `json:"count"`
	Prefix            string     `json:"prefix"`
	CustomCode        string     `json:"custom_code"`
}

type Created struct {
	Batch    *Batch   `json:"batch"`
	Codes    []string `json:"codes"`
	Warnings []string `json:"warnings"`
}

type Players interface {
	Authenticate(ctx context.Context, username, password, ip string) (*gateway.Player, error)
}

type Game interface {
	PlayerCharacters(ctx context.Context, uid int64) ([]gm.PlayerCharacter, error)
	CheckMail(ctx context.Context, m gm.Mail) ([]string, error)
	SendMail(ctx context.Context, cid int64, m gm.Mail) (*gm.SendResult, error)
	Recharge(ctx context.Context, req gm.CeraRequest) (*gm.CeraResult, error)
	RevertRecharge(ctx context.Context, uid, cera, ceraPoint int64) error
}

type Service struct {
	store   *sqlite.Store
	db      *sql.DB
	players Players
	game    Game
	now     func() time.Time
	limiter *auth.Limiter
}

func NewService(store *sqlite.Store, players Players, game Game, now func() time.Time) *Service {
	return &Service{store: store, db: store.DB(), players: players, game: game, now: now, limiter: auth.NewLimiter(10, time.Minute, now)}
}

var errNoBatch = apperr.NotFound("no such CDK batch")

func (s *Service) Create(ctx context.Context, req NewBatch) (*Created, error) {
	set := Settings{Name: req.Name, Description: req.Description, Enabled: true, ExpiresAt: req.ExpiresAt, MaxUsesPerAccount: 1, TotalUsesLimit: req.TotalUsesLimit}
	if req.MaxUsesPerAccount != nil {
		set.MaxUsesPerAccount = *req.MaxUsesPerAccount
	}
	if err := set.validate(); err != nil {
		return nil, err
	}
	if set.ExpiresAt != nil && !set.ExpiresAt.After(s.now()) {
		return nil, apperr.BadRequest("expires_at must be in the future")
	}
	prefix, err := cleanPrefix(req.Prefix, defaultPrefix)
	if err != nil {
		return nil, err
	}
	custom := NormalizeCode(req.CustomCode)
	switch req.CodeMode {
	case SingleUse:
		if custom != "" {
			return nil, apperr.BadRequest("custom_code is only possible with code_mode shared")
		}
		if req.Count < 0 || req.Count > MaxGenerate {
			return nil, apperr.BadRequest(fmt.Sprintf("count must be between 0 and %d", MaxGenerate))
		}
	case Shared:
		if custom != "" && !customCode.MatchString(custom) {
			return nil, apperr.BadRequest("custom_code must have 4-32 letters, digits or hyphens and start and end with a letter or digit")
		}
		if req.Count < 0 || req.Count > 1 {
			return nil, apperr.BadRequest("a shared batch has exactly one code, so count cannot be used")
		}
	default:
		return nil, apperr.BadRequest("code_mode must be single_use or shared")
	}
	if err := req.Reward.normalize(); err != nil {
		return nil, err
	}
	out := &Created{Codes: []string{}, Warnings: []string{}}
	if req.Reward.needsCharacter() {
		if out.Warnings, err = s.game.CheckMail(ctx, req.Reward.mail()); err != nil {
			return nil, err
		}
	}
	reward, err := json.Marshal(req.Reward)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.store.WithTx(ctx, func(tx *sql.Tx) error {
		now := s.now().UnixMilli()
		res, err := tx.ExecContext(ctx, `INSERT INTO cdk_batches(name, description, code_mode, prefix, reward_json, max_uses_per_account, total_uses_limit, enabled, expires_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`, set.Name, set.Description, req.CodeMode, prefix, string(reward), set.MaxUsesPerAccount, set.TotalUsesLimit, millis(set.ExpiresAt), now, now)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		switch {
		case req.CodeMode == SingleUse:
			out.Codes, err = s.insertCodes(ctx, tx, id, prefix, req.Count, 1)
			return err
		case custom == "":
			out.Codes, err = s.insertCodes(ctx, tx, id, prefix, 1, set.TotalUsesLimit)
			return err
		}
		out.Codes = []string{custom}
		added, err := s.insertCode(ctx, tx, custom, id, set.TotalUsesLimit)
		if err == nil && !added {
			err = apperr.New(409, "CDK_CODE_EXISTS", "this code is already in use")
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out.Batch, err = s.Batch(ctx, id)
	return out, err
}

func millis(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

func fromMillis(ms int64) time.Time { return time.UnixMilli(ms).UTC() }

func optionalTime(ms sql.NullInt64) *time.Time {
	if !ms.Valid {
		return nil
	}
	t := fromMillis(ms.Int64)
	return &t
}

const batchSelect = `SELECT b.id, b.name, b.description, b.enabled, b.expires_at, b.max_uses_per_account, b.total_uses_limit,
	b.code_mode, b.prefix, b.reward_json, b.created_at, b.updated_at,
	(SELECT COUNT(*) FROM cdk_codes c WHERE c.batch_id = b.id),
	(SELECT COUNT(*) FROM cdk_codes c WHERE c.batch_id = b.id AND c.status = 'active'),
	(SELECT COUNT(*) FROM cdk_codes c WHERE c.batch_id = b.id AND c.status = 'used'),
	(SELECT COUNT(*) FROM cdk_codes c WHERE c.batch_id = b.id AND c.status = 'revoked'),
	(SELECT COUNT(*) FROM cdk_redemptions r WHERE r.batch_id = b.id AND r.status = 'success')
	FROM cdk_batches b `

func scanBatch(row interface{ Scan(...any) error }) (*Batch, error) {
	var b Batch
	var expires sql.NullInt64
	var created, updated int64
	var reward string
	if err := row.Scan(&b.ID, &b.Name, &b.Description, &b.Enabled, &expires, &b.MaxUsesPerAccount, &b.TotalUsesLimit,
		&b.CodeMode, &b.Prefix, &reward, &created, &updated,
		&b.TotalCodes, &b.ActiveCodes, &b.UsedCodes, &b.RevokedCodes, &b.RedemptionCount); err != nil {
		return nil, err
	}
	b.ExpiresAt, b.CreatedAt, b.UpdatedAt = optionalTime(expires), fromMillis(created), fromMillis(updated)
	return &b, json.Unmarshal([]byte(reward), &b.Reward)
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func batch(ctx context.Context, q queryer, id int64) (*Batch, error) {
	b, err := scanBatch(q.QueryRowContext(ctx, batchSelect+"WHERE b.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoBatch
	}
	return b, err
}

func (s *Service) Batch(ctx context.Context, id int64) (*Batch, error) { return batch(ctx, s.db, id) }

func (s *Service) Batches(ctx context.Context, p gm.Page) (*gm.List[*Batch], error) {
	out := &gm.List[*Batch]{Items: []*Batch{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM cdk_batches").Scan(&out.Total); err != nil {
		return nil, err
	}
	err := s.rows(ctx, func(r *sql.Rows) error {
		b, err := scanBatch(r)
		out.Items = append(out.Items, b)
		return err
	}, batchSelect+"ORDER BY b.id DESC LIMIT ? OFFSET ?", p.Size, (p.Number-1)*p.Size)
	return out, err
}

func (s *Service) rows(ctx context.Context, scan func(*sql.Rows) error, query string, args ...any) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Service) Update(ctx context.Context, id int64, patch []byte) (*Batch, error) {
	var out *Batch
	err := s.store.WithTx(ctx, func(tx *sql.Tx) error {
		b, err := batch(ctx, tx, id)
		if err != nil {
			return err
		}
		set := b.Settings
		dec := json.NewDecoder(strings.NewReader(string(patch)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&set); err != nil {
			return apperr.BadRequest("invalid batch settings: " + strings.TrimPrefix(err.Error(), "json: "))
		}
		if err := set.validate(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cdk_batches SET name = ?, description = ?, enabled = ?, expires_at = ?, max_uses_per_account = ?, total_uses_limit = ?, updated_at = ? WHERE id = ?`,
			set.Name, set.Description, set.Enabled, millis(set.ExpiresAt), set.MaxUsesPerAccount, set.TotalUsesLimit, s.now().UnixMilli(), id); err != nil {
			return err
		}
		if b.CodeMode == Shared {
			if _, err := tx.ExecContext(ctx, `UPDATE cdk_codes SET max_uses = ?1, status = CASE WHEN status = 'revoked' THEN status WHEN ?1 > 0 AND used_count >= ?1 THEN 'used' ELSE 'active' END
				WHERE batch_id = ?2`, set.TotalUsesLimit, id); err != nil {
				return err
			}
		}
		out, err = batch(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Service) Delete(ctx context.Context, id int64) (*Batch, error) {
	var out *Batch
	err := s.store.WithTx(ctx, func(tx *sql.Tx) (err error) {
		if out, err = batch(ctx, tx, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM cdk_batches WHERE id = ?", id)
		return err
	})
	return out, err
}
