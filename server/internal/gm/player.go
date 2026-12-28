package gm

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/aradgate/aradgate/internal/pvf"
)

const (
	MaxCera = maxCera
	MaxGold = maxGold
)

type PlayerCharacter struct {
	CharacNo int64  `json:"charac_no"`
	Name     string `json:"charac_name"`
	Level    int64  `json:"level"`
	Job      int64  `json:"job"`
	JobName  string `json:"job_name"`
}

func (s *Service) PlayerCharacters(ctx context.Context, uid int64) ([]PlayerCharacter, error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	out := []PlayerCharacter{}
	err := s.rows(ctx, func(r *sql.Rows) error {
		var c PlayerCharacter
		var name []byte
		var growType int64
		if err := r.Scan(&c.CharacNo, &name, &c.Level, &c.Job, &growType); err != nil {
			return err
		}
		c.Name, c.JobName = pvf.DecodeText(name), jobName(c.Job, growType)
		out = append(out, c)
		return nil
	}, "SELECT charac_no, "+rawText("charac_name")+", lev, job, grow_type FROM taiwan_cain.charac_info WHERE m_id = ? AND delete_flag = 0 ORDER BY charac_no", uid)
	return out, err
}

func (s *Service) CheckMail(ctx context.Context, m Mail) (warnings []string, err error) {
	p, err := s.prepareMail(ctx, m)
	if err != nil {
		return nil, err
	}
	return p.warnings, nil
}

func (s *Service) RevertRecharge(ctx context.Context, uid, cera, ceraPoint int64) error {
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	key := strconv.FormatInt(uid, 10)
	for _, u := range []struct {
		table, column string
		amount        int64
	}{{"cash_cera", "cera", cera}, {"cash_cera_point", "cera_point", ceraPoint}} {
		if u.amount == 0 {
			continue
		}
		n, err := s.exec(ctx, fmt.Sprintf("UPDATE taiwan_billing.%s SET %s = %s - ? WHERE account = ? AND %s >= ?", u.table, u.column, u.column, u.column), u.amount, key, u.amount)
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%d %s of UID %d have been spent already", u.amount, u.column, uid)
		}
	}
	return nil
}
