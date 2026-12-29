package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
)

const (
	onlineRewardKey         = "gm.online_cera"
	defaultOnlineInterval   = 10
	minOnlineIntervalMinute = 1
	maxOnlineIntervalMinute = 1440
)

type OnlineRewardConfig struct {
	Enabled         bool  `json:"enabled"`
	IntervalMinutes int64 `json:"interval_minutes"`
	Cera            int64 `json:"cera"`
	CeraPoint       int64 `json:"cera_point"`
	ExcludeBots     bool  `json:"exclude_bots"`
}

func DefaultOnlineRewardConfig() OnlineRewardConfig {
	return OnlineRewardConfig{
		Enabled:         false,
		IntervalMinutes: defaultOnlineInterval,
		Cera:            0,
		CeraPoint:       0,
		ExcludeBots:     true,
	}
}

type OnlineRewardPatch struct {
	Enabled         *bool  `json:"enabled,omitempty"`
	IntervalMinutes *int64 `json:"interval_minutes,omitempty"`
	Cera            *int64 `json:"cera,omitempty"`
	CeraPoint       *int64 `json:"cera_point,omitempty"`
	ExcludeBots     *bool  `json:"exclude_bots,omitempty"`
}

func (p OnlineRewardPatch) apply(c OnlineRewardConfig) OnlineRewardConfig {
	if p.Enabled != nil {
		c.Enabled = *p.Enabled
	}
	if p.IntervalMinutes != nil {
		c.IntervalMinutes = *p.IntervalMinutes
	}
	if p.Cera != nil {
		c.Cera = *p.Cera
	}
	if p.CeraPoint != nil {
		c.CeraPoint = *p.CeraPoint
	}
	if p.ExcludeBots != nil {
		c.ExcludeBots = *p.ExcludeBots
	}
	return c
}

func (c OnlineRewardConfig) validate() error {
	if err := errors.Join(
		inRange("interval_minutes", c.IntervalMinutes, minOnlineIntervalMinute, maxOnlineIntervalMinute),
		inRange("cera", c.Cera, 0, maxCera),
		inRange("cera_point", c.CeraPoint, 0, maxCera),
	); err != nil {
		return err
	}
	if c.Enabled && c.Cera == 0 && c.CeraPoint == 0 {
		return apperr.BadRequest("cera or cera_point must be positive when enabled")
	}
	return nil
}

type OnlineRewardRun struct {
	RanAt          time.Time `json:"ran_at"`
	OnlineAccounts int       `json:"online_accounts"`
	Awarded        int       `json:"awarded"`
	Failed         int       `json:"failed"`
	Cera           int64     `json:"cera"`
	CeraPoint      int64     `json:"cera_point"`
	Error          string    `json:"error,omitempty"`
}

type OnlineRewardStatus struct {
	Config         OnlineRewardConfig `json:"config"`
	Running        bool               `json:"running"`
	NextRunAt      *time.Time         `json:"next_run_at"`
	LastRun        *OnlineRewardRun   `json:"last_run"`
	TotalRuns      int64              `json:"total_runs"`
	TotalAwards    int64              `json:"total_awards"`
	TotalCera      int64              `json:"total_cera"`
	TotalCeraPoint int64              `json:"total_cera_point"`
}

type onlineReward struct {
	mu    sync.Mutex
	runMu sync.Mutex
	wake  chan struct{}

	cfg            OnlineRewardConfig
	unit           time.Duration
	hook           func(OnlineRewardRun)
	gen            uint64
	nextRun        *time.Time
	lastRun        *OnlineRewardRun
	totalRuns      int64
	totalAwards    int64
	totalCera      int64
	totalCeraPoint int64
}

func (s *Service) initOnlineReward() {
	r := &onlineReward{
		wake: make(chan struct{}, 1),
		cfg:  DefaultOnlineRewardConfig(),
		unit: time.Minute,
	}
	stored := DefaultOnlineRewardConfig()
	found, err := s.store.GetSetting(s.ctx, onlineRewardKey, &stored)
	if err == nil && found {
		err = stored.validate()
	}
	switch {
	case err != nil:
		log.Printf("gm: stored online cera reward config is unusable, staying disabled: %v", err)
	case found:
		r.cfg = stored
		if r.cfg.Enabled {
			next := time.Now().UTC().Add(time.Duration(r.cfg.IntervalMinutes) * r.unit)
			r.nextRun = &next
		}
	}
	s.reward = r
	s.wg.Add(1)
	go s.onlineRewardLoop()
}

func (s *Service) SetOnlineRewardHook(fn func(OnlineRewardRun)) {
	s.reward.mu.Lock()
	s.reward.hook = fn
	s.reward.mu.Unlock()
}

// SetOnlineRewardUnit overrides the duration of one interval minute (intended for tests).
func (s *Service) SetOnlineRewardUnit(unit time.Duration) {
	if unit <= 0 {
		return
	}
	r := s.reward
	r.mu.Lock()
	r.unit = unit
	r.gen++
	if r.cfg.Enabled {
		next := time.Now().UTC().Add(time.Duration(r.cfg.IntervalMinutes) * r.unit)
		r.nextRun = &next
	}
	r.mu.Unlock()
	r.notify()
}

func (r *onlineReward) notify() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (s *Service) OnlineRewardStatus() OnlineRewardStatus {
	r := s.reward
	r.mu.Lock()
	defer r.mu.Unlock()
	st := OnlineRewardStatus{
		Config:         r.cfg,
		Running:        r.cfg.Enabled && s.ctx.Err() == nil,
		TotalRuns:      r.totalRuns,
		TotalAwards:    r.totalAwards,
		TotalCera:      r.totalCera,
		TotalCeraPoint: r.totalCeraPoint,
	}
	if r.nextRun != nil {
		t := *r.nextRun
		st.NextRunAt = &t
	}
	if r.lastRun != nil {
		last := *r.lastRun
		st.LastRun = &last
	}
	return st
}

func (s *Service) SetOnlineReward(ctx context.Context, patch OnlineRewardPatch) (OnlineRewardStatus, error) {
	r := s.reward
	r.mu.Lock()
	next := patch.apply(r.cfg)
	if err := next.validate(); err != nil {
		r.mu.Unlock()
		return OnlineRewardStatus{}, err
	}
	if err := s.store.SetSetting(ctx, onlineRewardKey, next); err != nil {
		r.mu.Unlock()
		return OnlineRewardStatus{}, err
	}
	prev := r.cfg
	r.cfg = next
	reschedule := prev.Enabled != next.Enabled || prev.IntervalMinutes != next.IntervalMinutes
	if !next.Enabled {
		r.gen++
		r.nextRun = nil
	} else if reschedule || r.nextRun == nil {
		r.gen++
		t := time.Now().UTC().Add(time.Duration(next.IntervalMinutes) * r.unit)
		r.nextRun = &t
	}
	r.mu.Unlock()
	if reschedule {
		r.notify()
	}
	return s.OnlineRewardStatus(), nil
}

func (s *Service) onlineRewardLoop() {
	defer s.wg.Done()
	r := s.reward
	for {
		r.mu.Lock()
		enabled := r.cfg.Enabled
		gen := r.gen
		unit := r.unit
		interval := time.Duration(r.cfg.IntervalMinutes) * unit
		var wait time.Duration
		if enabled {
			if r.nextRun == nil {
				t := time.Now().UTC().Add(interval)
				r.nextRun = &t
			}
			wait = time.Until(*r.nextRun)
			if wait < 0 {
				wait = 0
			}
		} else {
			r.nextRun = nil
		}
		r.mu.Unlock()

		if !enabled {
			select {
			case <-s.ctx.Done():
				return
			case <-r.wake:
				continue
			}
		}

		timer := time.NewTimer(wait)
		fired := false
		for !fired {
			select {
			case <-s.ctx.Done():
				timer.Stop()
				r.mu.Lock()
				r.nextRun = nil
				r.mu.Unlock()
				return
			case <-r.wake:
				r.mu.Lock()
				changed := !r.cfg.Enabled || r.gen != gen
				r.mu.Unlock()
				if changed {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					goto nextCycle
				}
			case <-timer.C:
				fired = true
			}
		}

		s.runScheduledOnlineReward()

		r.mu.Lock()
		if r.cfg.Enabled && r.gen == gen {
			t := time.Now().UTC().Add(time.Duration(r.cfg.IntervalMinutes) * r.unit)
			r.nextRun = &t
		}
		r.mu.Unlock()

	nextCycle:
	}
}

func (s *Service) runScheduledOnlineReward() {
	r := s.reward
	r.mu.Lock()
	cfg := r.cfg
	hook := r.hook
	r.mu.Unlock()
	if !cfg.Enabled || (cfg.Cera == 0 && cfg.CeraPoint == 0) {
		return
	}
	run, err := s.executeOnlineReward(s.ctx, cfg)
	if err != nil {
		run.Error = err.Error()
		log.Printf("gm: online cera reward failed: %v", err)
	}
	r.recordRun(run)
	if hook != nil {
		hook(run)
	}
}

func (r *onlineReward) recordRun(run OnlineRewardRun) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := run
	r.lastRun = &cp
	r.totalRuns++
	r.totalAwards += int64(run.Awarded)
	r.totalCera += int64(run.Awarded) * run.Cera
	r.totalCeraPoint += int64(run.Awarded) * run.CeraPoint
}

func (s *Service) RunOnlineRewardNow(ctx context.Context, dryRun bool) (OnlineRewardRun, error) {
	r := s.reward
	r.mu.Lock()
	cfg := r.cfg
	r.mu.Unlock()
	if cfg.Cera == 0 && cfg.CeraPoint == 0 {
		return OnlineRewardRun{}, apperr.BadRequest("configure a positive cera or cera_point amount first")
	}
	if dryRun {
		read, cancel := readCtx(ctx)
		defer cancel()
		uids, err := s.onlineRewardTargets(read, cfg.ExcludeBots)
		if err != nil {
			return OnlineRewardRun{}, err
		}
		return OnlineRewardRun{
			RanAt:          time.Now().UTC(),
			OnlineAccounts: len(uids),
			Cera:           cfg.Cera,
			CeraPoint:      cfg.CeraPoint,
		}, nil
	}
	run, err := s.executeOnlineReward(ctx, cfg)
	if err != nil {
		run.Error = err.Error()
		r.recordRun(run)
		return run, err
	}
	r.recordRun(run)
	return run, nil
}

const (
	addCeraCapped = `INSERT INTO taiwan_billing.cash_cera (account, cera, reg_date, mod_date)
VALUES (?, ?, NOW(), NOW())
ON DUPLICATE KEY UPDATE
	mod_date = CASE WHEN cera >= ? THEN mod_date ELSE VALUES(mod_date) END,
	cera = CASE WHEN cera >= ? THEN cera WHEN ? - cera < VALUES(cera) THEN ? ELSE cera + VALUES(cera) END`
	addCeraPointCapped = `INSERT INTO taiwan_billing.cash_cera_point (account, cera_point, reg_date, mod_date)
VALUES (?, ?, NOW(), NOW())
ON DUPLICATE KEY UPDATE
	mod_date = CASE WHEN cera_point >= ? THEN mod_date ELSE VALUES(mod_date) END,
	cera_point = CASE WHEN cera_point >= ? THEN cera_point WHEN ? - cera_point < VALUES(cera_point) THEN ? ELSE cera_point + VALUES(cera_point) END`
)

func (s *Service) onlineRewardTargets(ctx context.Context, excludeBots bool) ([]int64, error) {
	var uids []int64
	err := s.rows(ctx, func(r *sql.Rows) error {
		var uid int64
		if err := r.Scan(&uid); err != nil {
			return err
		}
		uids = append(uids, uid)
		return nil
	}, `SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l
		WHERE l.login_status = 1
		AND EXISTS (SELECT 1 FROM taiwan_cain.charac_info c WHERE c.m_id = l.m_id AND c.delete_flag = 0)
		ORDER BY l.m_id`)
	if err != nil {
		return nil, err
	}
	if !excludeBots || len(uids) == 0 {
		return uids, nil
	}
	bots, err := s.botUIDs(ctx)
	if err != nil {
		return nil, err
	}
	if len(bots) == 0 {
		return uids, nil
	}
	return slices.DeleteFunc(uids, func(uid int64) bool { return bots[uid] }), nil
}

func (s *Service) executeOnlineReward(ctx context.Context, cfg OnlineRewardConfig) (OnlineRewardRun, error) {
	s.reward.runMu.Lock()
	defer s.reward.runMu.Unlock()

	run := OnlineRewardRun{
		RanAt:     time.Now().UTC(),
		Cera:      cfg.Cera,
		CeraPoint: cfg.CeraPoint,
	}
	read, cancel := readCtx(ctx)
	uids, err := s.onlineRewardTargets(read, cfg.ExcludeBots)
	cancel()
	if err != nil {
		return run, err
	}
	run.OnlineAccounts = len(uids)
	if len(uids) == 0 {
		return run, nil
	}
	var firstErr error
	for _, uid := range uids {
		if err := s.grantOnlineCera(ctx, uid, cfg.Cera, cfg.CeraPoint); err != nil {
			run.Failed++
			if firstErr == nil {
				firstErr = fmt.Errorf("uid %d: %w", uid, err)
			}
			continue
		}
		run.Awarded++
	}
	if firstErr != nil {
		run.Error = firstErr.Error()
	}
	return run, nil
}

func (s *Service) grantOnlineCera(ctx context.Context, uid, cera, ceraPoint int64) error {
	wctx, cancel := writeCtx(ctx)
	defer cancel()
	key := strconv.FormatInt(uid, 10)
	if cera > 0 {
		if _, err := s.exec(wctx, addCeraCapped, key, cera, maxCera, maxCera, maxCera, maxCera); err != nil {
			return err
		}
	}
	if ceraPoint > 0 {
		if _, err := s.exec(wctx, addCeraPointCapped, key, ceraPoint, maxCera, maxCera, maxCera, maxCera); err != nil {
			return err
		}
	}
	return nil
}
