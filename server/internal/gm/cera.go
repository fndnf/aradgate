package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strconv"

	"github.com/aradgate/aradgate/internal/apperr"
)

const (
	ratioKey = "gm.cera_ratio"
	maxCera  = 999_999_999
)

type Ratio struct {
	Cera      *int64 `json:"cera_per_unit"`
	CeraPoint *int64 `json:"cera_point_per_unit"`
}

func (s *Service) Ratio(ctx context.Context) (Ratio, error) {
	var r Ratio
	_, err := s.store.GetSetting(ctx, ratioKey, &r)
	return r, err
}

func (s *Service) SetRatio(ctx context.Context, r Ratio) error {
	if r.Cera == nil || r.CeraPoint == nil {
		return apperr.BadRequest("cera_per_unit and cera_point_per_unit are required")
	}
	if err := errors.Join(inRange("cera_per_unit", *r.Cera, 0, maxCera), inRange("cera_point_per_unit", *r.CeraPoint, 0, maxCera)); err != nil {
		return err
	}
	if *r.Cera == 0 && *r.CeraPoint == 0 {
		return apperr.BadRequest("at least one of the ratios must be positive")
	}
	return s.store.SetSetting(ctx, ratioKey, r)
}

type CeraRequest struct {
	UID       int64 `json:"uid"`
	Cera      int64 `json:"cera"`
	CeraPoint int64 `json:"cera_point"`
	Units     int64 `json:"units"`
	DryRun    bool  `json:"dry_run"`
}

type CeraResult struct {
	UID            int64  `json:"uid"`
	Account        string `json:"account_name"`
	Cera           int64  `json:"cera"`
	CeraPoint      int64  `json:"cera_point"`
	AddedCera      int64  `json:"added_cera"`
	AddedCeraPoint int64  `json:"added_cera_point"`
	PrevCera       int64  `json:"previous_cera"`
	PrevCeraPoint  int64  `json:"previous_cera_point"`
}

func (s *Service) balance(ctx context.Context, uid int64) (cera, point int64, since timestamp, err error) {
	key := strconv.FormatInt(uid, 10)
	err = s.db.QueryRowContext(ctx, "SELECT cera, CAST(reg_date AS CHAR) FROM taiwan_billing.cash_cera WHERE account = ?", key).Scan(&cera, &since)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, since, err
	}
	point, _, err = s.optionalInt(ctx, "SELECT cera_point FROM taiwan_billing.cash_cera_point WHERE account = ?", key)
	return cera, point, since, err
}

func (s *Service) ceraAccount(ctx context.Context, uid int64) (*CeraResult, error) {
	if uid <= 0 {
		return nil, apperr.BadRequest("uid is required")
	}
	a, err := s.account(ctx, uid)
	if err != nil {
		return nil, err
	}
	res := &CeraResult{UID: uid, Account: a.Name}
	res.PrevCera, res.PrevCeraPoint, _, err = s.balance(ctx, uid)
	res.Cera, res.CeraPoint = res.PrevCera, res.PrevCeraPoint
	return res, err
}

const (
	addCera      = "INSERT INTO taiwan_billing.cash_cera (account, cera, reg_date, mod_date) VALUES (?, ?, NOW(), NOW()) ON DUPLICATE KEY UPDATE cera = cera + VALUES(cera), mod_date = VALUES(mod_date)"
	addCeraPoint = "INSERT INTO taiwan_billing.cash_cera_point (account, cera_point, reg_date, mod_date) VALUES (?, ?, NOW(), NOW()) ON DUPLICATE KEY UPDATE cera_point = cera_point + VALUES(cera_point), mod_date = VALUES(mod_date)"
	setCera      = "INSERT INTO taiwan_billing.cash_cera (account, cera, reg_date, mod_date) VALUES (?, ?, NOW(), NOW()) ON DUPLICATE KEY UPDATE cera = VALUES(cera), mod_date = VALUES(mod_date)"
	setCeraPoint = "INSERT INTO taiwan_billing.cash_cera_point (account, cera_point, reg_date, mod_date) VALUES (?, ?, NOW(), NOW()) ON DUPLICATE KEY UPDATE cera_point = VALUES(cera_point), mod_date = VALUES(mod_date)"
)

func (s *Service) Recharge(ctx context.Context, req CeraRequest) (*CeraResult, error) {
	if req.Units != 0 {
		if req.Cera != 0 || req.CeraPoint != 0 {
			return nil, apperr.BadRequest("give either units or cera and cera_point")
		}
		if err := inRange("units", req.Units, 1, maxCera); err != nil {
			return nil, err
		}
		ratio, err := s.Ratio(ctx)
		if err != nil {
			return nil, err
		}
		if ratio.Cera == nil || ratio.CeraPoint == nil {
			return nil, apperr.New(409, "RATIO_NOT_SET", "save a conversion ratio first")
		}
		req.Cera, req.CeraPoint = req.Units**ratio.Cera, req.Units**ratio.CeraPoint
	}
	for name, v := range map[string]int64{"cera": req.Cera, "cera_point": req.CeraPoint} {
		if err := inRange(name, v, 0, maxCera); err != nil {
			return nil, err
		}
	}
	if req.Cera == 0 && req.CeraPoint == 0 {
		return nil, apperr.BadRequest("cera or cera_point must be positive")
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	res, err := s.ceraAccount(ctx, req.UID)
	if err != nil {
		return res, err
	}
	res.AddedCera, res.AddedCeraPoint = req.Cera, req.CeraPoint
	if res.PrevCera+req.Cera > maxCera || res.PrevCeraPoint+req.CeraPoint > maxCera {
		return res, apperr.BadRequest(fmt.Sprintf("the balance must not exceed %d", maxCera))
	}
	key := strconv.FormatInt(req.UID, 10)
	if req.Cera > 0 {
		if _, err := s.exec(ctx, addCera, key, req.Cera); err != nil {
			return res, err
		}
	}
	if req.CeraPoint > 0 {
		if _, err := s.exec(ctx, addCeraPoint, key, req.CeraPoint); err != nil {
			if req.Cera > 0 {
				undo, cancel := writeCtx(ctx)
				defer cancel()
				if _, undoErr := s.exec(undo, "UPDATE taiwan_billing.cash_cera SET cera = cera - ? WHERE account = ? AND cera >= ?", req.Cera, key, req.Cera); undoErr != nil {
					log.Printf("gm: undo recharge of %d cera for UID %d: %v", req.Cera, req.UID, undoErr)
					err = apperr.New(500, "RECHARGE_INCOMPLETE", fmt.Sprintf("%d cera were added, but the cera points failed; do not repeat the whole recharge", req.Cera)).Wrap(err)
				}
			}
			return res, err
		}
	}
	res.Cera, res.CeraPoint, _, err = s.balance(ctx, req.UID)
	if err != nil {
		log.Printf("gm: read balance after recharge: %v", err)
		res.Cera, res.CeraPoint = res.PrevCera+req.Cera, res.PrevCeraPoint+req.CeraPoint
	}
	return res, nil
}

func (s *Service) InitCera(ctx context.Context, req CeraRequest) (*CeraResult, error) {
	if req.Units != 0 {
		return nil, apperr.BadRequest("units cannot be used here")
	}
	for name, v := range map[string]int64{"cera": req.Cera, "cera_point": req.CeraPoint} {
		if err := inRange(name, v, 0, maxCera); err != nil {
			return nil, err
		}
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	res, err := s.ceraAccount(ctx, req.UID)
	if err != nil {
		return res, err
	}
	res.Cera, res.CeraPoint = req.Cera, req.CeraPoint
	if req.DryRun {
		return res, nil
	}
	key := strconv.FormatInt(req.UID, 10)
	if _, err := s.exec(ctx, setCera, key, req.Cera); err != nil {
		return res, err
	}
	_, err = s.exec(ctx, setCeraPoint, key, req.CeraPoint)
	return res, err
}
