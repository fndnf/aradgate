package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
)

type EventPreset struct {
	ID         string `json:"id"`
	Category   string `json:"category"`
	Name       string `json:"name"`
	EventType  int64  `json:"event_type"`
	Parameter1 int64  `json:"parameter1"`
	Parameter2 int64  `json:"parameter2"`
	Expl       string `json:"expl"`
	ServerName string `json:"server_name,omitempty"`
}

var eventPresets = []EventPreset{
	{ID: "double_exp", Category: "exp", Name: "双倍经验", EventType: 3, Parameter1: 200, Expl: "参数1：经验倍率（%），200 为双倍"},
	{ID: "triple_exp", Category: "exp", Name: "三倍经验", EventType: 3, Parameter1: 300, Expl: "参数1：经验倍率（%），300 为三倍"},
	{ID: "party_exp", Category: "exp", Name: "组队经验加成", EventType: 24, Parameter1: 100, Expl: "参数1：组队额外经验（%）"},
	{ID: "double_drop", Category: "drop", Name: "双倍爆率", EventType: 7, Parameter1: 200, Expl: "参数1：物品掉落率（%），200 为双倍"},
	{ID: "burning_gold", Category: "drop", Name: "燃烧金币怪", EventType: 36, Expl: "副本出现大量掉落金币的怪物"},
	{ID: "secret_shop", Category: "drop", Name: "神秘商店", EventType: 58, Expl: "副本内神秘商店活动"},
	{ID: "gold_card", Category: "drop", Name: "金牌翻牌", EventType: 19, Expl: "通关翻牌活动"},
	{ID: "double_gold_card", Category: "drop", Name: "双倍金牌", EventType: 64, Expl: "通关可翻两张金牌"},
	{ID: "clear_reward_card", Category: "drop", Name: "通关奖励翻牌", EventType: 16, Expl: "通关额外奖励翻牌"},
	{ID: "burning_fatigue", Category: "fatigue", Name: "疲劳燃烧", EventType: 15, Expl: "疲劳燃烧活动"},
	{ID: "no_fatigue", Category: "fatigue", Name: "无限疲劳", EventType: 1, Expl: "进入副本不消耗疲劳值"},
	{ID: "more_fatigue", Category: "fatigue", Name: "疲劳上限提升", EventType: 2, Parameter1: 200, Expl: "参数1：疲劳上限倍率（%）"},
	{ID: "fatigue_attendance", Category: "fatigue", Name: "疲劳签到", EventType: 86, Expl: "消耗疲劳领取签到奖励"},
	{ID: "cheap_upgrade", Category: "upgrade", Name: "强化费用减免", EventType: 50, Parameter1: 50, Expl: "参数1：强化费用减免比例（1-100%）"},
	{ID: "coins_on_create", Category: "newcomer", Name: "建角赠送复活币", EventType: 5, Parameter1: 10, Expl: "参数1：新角色获得的复活币数量"},
	{ID: "growth_equip", Category: "newcomer", Name: "成长装备支援", EventType: 100, Expl: "升级过程中发放成长装备"},
	{ID: "levelup_support", Category: "newcomer", Name: "升级支援", EventType: 158, Expl: "达到指定等级发放奖励"},
	{ID: "levelup_support_2", Category: "newcomer", Name: "升级支援（二）", EventType: 163, Expl: "达到指定等级发放奖励"},
	{ID: "new_character", Category: "newcomer", Name: "新角色特权", EventType: 162, Parameter1: 9, Parameter2: 100, Expl: "参数1：职业编号，参数2：经验加成（%）"},
	{ID: "weekend_bonus", Category: "daily", Name: "周末奖励", EventType: 87, Expl: "周末疲劳与经验加成，数值由 PVF 决定"},
	{ID: "one_a_day_shop", Category: "daily", Name: "每日一物商店", EventType: 109, Expl: "每日限购商店"},
	{ID: "altar", Category: "dungeon", Name: "祭坛开放活动", EventType: 119, Expl: "祭坛副本活动"},
	{ID: "hero_mission", Category: "dungeon", Name: "英雄任务", EventType: 164, Expl: "限时任务活动"},
}

type CatalogEvent struct {
	EventType  int64  `json:"event_type"`
	Name       string `json:"name"`
	Explain    string `json:"explain"`
	Parameters int64  `json:"parameter_count"`
}

func (s *Service) eventCatalog(ctx context.Context) ([]CatalogEvent, error) {
	out := []CatalogEvent{}
	err := s.rows(ctx, func(r *sql.Rows) error {
		var e CatalogEvent
		var name, explain []byte
		err := r.Scan(&e.EventType, &name, &explain, &e.Parameters)
		e.Name, e.Explain = pvf.DecodeText(name), pvf.DecodeText(explain)
		out = append(out, e)
		return err
	}, "SELECT event_id, CAST(event_name AS BINARY), CAST(event_explain AS BINARY), apply_type FROM d_taiwan.dnf_event_info ORDER BY event_id")
	return out, err
}

func (s *Service) EventPresets(ctx context.Context) ([]EventPreset, []CatalogEvent) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	presets := append([]EventPreset(nil), eventPresets...)
	catalog, err := s.eventCatalog(ctx)
	if err != nil {
		log.Printf("gm: event catalog unavailable: %v", err)
		return presets, []CatalogEvent{}
	}
	names := map[int64]string{}
	for _, e := range catalog {
		names[e.EventType] = e.Name
	}
	for i := range presets {
		presets[i].ServerName = names[presets[i].EventType]
	}
	return presets, catalog
}

type Event struct {
	LogID      int64  `json:"log_id"`
	EventType  int64  `json:"event_type"`
	Name       string `json:"name"`
	Parameter1 int64  `json:"parameter1"`
	Parameter2 int64  `json:"parameter2"`
	ServerID   int64  `json:"server_id"`
	Start      int64  `json:"start_time"`
	End        int64  `json:"end_time"`
	Created    int64  `json:"occ_time"`
	Expl       string `json:"expl"`
	Active     bool   `json:"active"`
	Finished   bool   `json:"finished"`
}

func presetName(eventType int64) string {
	for _, p := range eventPresets {
		if p.EventType == eventType {
			return p.Name
		}
	}
	return ""
}

const eventSelect = `SELECT log_id, event_type, parameter1, parameter2, server_id, COALESCE(start_time, 0), COALESCE(end_time, 0),
	COALESCE(occ_time, 0), CAST(expl AS BINARY), UNIX_TIMESTAMP() FROM d_taiwan.dnf_event_log`

func scanEvent(row interface{ Scan(...any) error }) (e Event, err error) {
	var expl []byte
	var now int64
	if err := row.Scan(&e.LogID, &e.EventType, &e.Parameter1, &e.Parameter2, &e.ServerID, &e.Start, &e.End, &e.Created, &expl, &now); err != nil {
		return e, err
	}
	e.Expl = pvf.DecodeText(expl)
	e.Finished = e.End > 0 && e.End <= now
	e.Active = !e.Finished && e.Start <= now
	return e, nil
}

func (s *Service) Events(ctx context.Context) ([]Event, error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	out := []Event{}
	err := s.rows(ctx, func(r *sql.Rows) error {
		e, err := scanEvent(r)
		out = append(out, e)
		return err
	}, eventSelect+" ORDER BY log_id DESC LIMIT 1000")
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	if catalog, err := s.eventCatalog(ctx); err == nil {
		for _, c := range catalog {
			names[c.EventType] = c.Name
		}
	} else if !tableMissingOrDenied(err) {
		return nil, err
	}
	for i := range out {
		if out[i].Name = presetName(out[i].EventType); out[i].Name == "" {
			out[i].Name = names[out[i].EventType]
		}
	}
	return out, nil
}

type EventRequest struct {
	Preset     string  `json:"preset"`
	EventType  int64   `json:"event_type"`
	Parameter1 *int64  `json:"parameter1"`
	Parameter2 *int64  `json:"parameter2"`
	ServerID   int64   `json:"server_id"`
	Start      int64   `json:"start_time"`
	End        int64   `json:"end_time"`
	Expl       *string `json:"expl"`
}

const maxExplBytes = 200

func (s *Service) AddEvent(ctx context.Context, req EventRequest) (*Event, error) {
	e := Event{EventType: req.EventType, ServerID: req.ServerID, Start: req.Start, End: req.End}
	if req.Preset != "" {
		found := false
		for _, p := range eventPresets {
			if p.ID == req.Preset {
				if req.EventType != 0 && req.EventType != p.EventType {
					return nil, apperr.BadRequest("event_type contradicts the preset")
				}
				e.EventType, e.Parameter1, e.Parameter2, e.Expl, found = p.EventType, p.Parameter1, p.Parameter2, p.Name, true
			}
		}
		if !found {
			return nil, apperr.BadRequest(fmt.Sprintf("unknown preset %q", req.Preset))
		}
	}
	if req.Parameter1 != nil {
		e.Parameter1 = *req.Parameter1
	}
	if req.Parameter2 != nil {
		e.Parameter2 = *req.Parameter2
	}
	if req.Expl != nil {
		e.Expl = *req.Expl
	}
	for _, f := range []struct {
		name         string
		v, low, high int64
	}{
		{"event_type", e.EventType, 1, math.MaxUint8},
		{"parameter1", e.Parameter1, 0, 1<<32 - 1},
		{"parameter2", e.Parameter2, 0, 1<<32 - 1},
		{"server_id", e.ServerID, 0, 127},
		{"start_time", e.Start, 0, 1<<31 - 1},
		{"end_time", e.End, 0, 1<<31 - 1},
	} {
		if err := inRange(f.name, f.v, f.low, f.high); err != nil {
			return nil, err
		}
	}
	if e.End > 0 && e.End <= e.Start {
		return nil, apperr.BadRequest("end_time must be later than start_time")
	}
	if len(e.Expl) > maxExplBytes {
		return nil, apperr.BadRequest(fmt.Sprintf("expl must not exceed %d bytes", maxExplBytes))
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	res, err := s.db.ExecContext(ctx, `INSERT INTO d_taiwan.dnf_event_log
		(occ_time, event_type, parameter1, parameter2, server_id, event_flag, start_time, end_time, expl)
		VALUES (UNIX_TIMESTAMP(), ?, ?, ?, ?, 0, ?, ?, `+textParam+`)`,
		e.EventType, e.Parameter1, e.Parameter2, e.ServerID, e.Start, e.End, e.Expl)
	if err != nil {
		return nil, err
	}
	if e.LogID, err = res.LastInsertId(); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	e.Name, e.Created = presetName(e.EventType), now
	e.Finished = e.End > 0 && e.End <= now
	e.Active = !e.Finished && e.Start <= now
	return &e, nil
}

func (s *Service) RemoveEvent(ctx context.Context, logID int64) (*Event, error) {
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	e, err := scanEvent(s.db.QueryRowContext(ctx, eventSelect+" WHERE log_id = ?", logID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no such event")
	}
	if err != nil {
		return nil, err
	}
	e.Name = presetName(e.EventType)
	_, err = s.exec(ctx, "DELETE FROM d_taiwan.dnf_event_log WHERE log_id = ?", logID)
	return &e, err
}
