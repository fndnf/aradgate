package gm

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
)

type Character struct {
	CharacNo   int64     `json:"charac_no"`
	Name       string    `json:"charac_name"`
	UID        int64     `json:"uid"`
	Account    string    `json:"account_name"`
	Level      int64     `json:"level"`
	Job        int64     `json:"job"`
	JobName    string    `json:"job_name"`
	GrowType   int64     `json:"grow_type"`
	ExpertJob  int64     `json:"expert_job"`
	PvPGrade   int64     `json:"pvp_grade"`
	Bot        bool      `json:"is_bot"`
	Online     bool      `json:"is_online"`
	AccountOn  bool      `json:"account_online"`
	Channel    int64     `json:"channel_no"`
	CreatedAt  timestamp `json:"created_at"`
	LastPlayAt timestamp `json:"last_play_at"`
}

const (
	characterFrom = ` FROM taiwan_cain.charac_info c
	LEFT JOIN d_taiwan.accounts a ON a.UID = c.m_id
	LEFT JOIN taiwan_login.login_account_3 l ON l.m_id = c.m_id
	LEFT JOIN taiwan_cain.pvp_result p ON p.charac_no = c.charac_no WHERE `
	characterSelect = `SELECT c.charac_no, CAST(c.charac_name AS BINARY), c.m_id, CAST(a.accountname AS BINARY), c.lev, c.job, c.grow_type, c.expert_job,
	COALESCE(p.pvp_grade, 0), COALESCE(l.login_status = 1, 0), COALESCE(l.m_channel_no, 0),
	CAST(c.create_time AS CHAR), CAST(c.last_play_time AS CHAR)` + characterFrom
)

func scanCharacter(row interface{ Scan(...any) error }, bots map[int64]bool) (c Character, err error) {
	var name, account []byte
	if err := row.Scan(&c.CharacNo, &name, &c.UID, &account, &c.Level, &c.Job, &c.GrowType, &c.ExpertJob,
		&c.PvPGrade, &c.AccountOn, &c.Channel, &c.CreatedAt, &c.LastPlayAt); err != nil {
		return c, err
	}
	c.Name, c.Account = pvf.DecodeText(name), pvf.DecodeText(account)
	c.JobName, c.Bot = jobName(c.Job, c.GrowType), bots[c.UID]
	if !c.AccountOn {
		c.Channel = 0
	}
	return c, nil
}

func (s *Service) Characters(ctx context.Context, q Search) (*List[Character], error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	bots, err := s.botUIDs(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	f.add("c.delete_flag = 0")
	order, orderArgs := "c.charac_no DESC", []any{}
	byName := func() {
		if q.Text != "" {
			f.add(contains("c.charac_name"), containsArg(q.Text))
			order, orderArgs = utf8Text("c.charac_name")+" = ? DESC, c.charac_no DESC", []any{q.Text}
		}
	}
	switch q.Mode {
	case "char":
		byName()
	case "uid":
		if err := q.uid(&f, "c.m_id"); err != nil {
			return nil, err
		}
	case "account":
		if q.Text != "" {
			f.add(contains("a.accountname"), containsArg(q.Text))
			order, orderArgs = utf8Text("a.accountname")+" = ? DESC, c.m_id DESC, c.charac_no DESC", []any{q.Text}
		}
	case "online":
		playing, err := s.playing(ctx, nil)
		if err != nil {
			return nil, err
		}
		cond, args := in("c.charac_no", playing)
		f.add(cond, args...)
		byName()
	default:
		return nil, apperr.BadRequest("mode must be char, uid, account or online")
	}
	if q.ExcludeBots {
		excludeBots(&f, "c.m_id", bots)
	}
	out := &List[Character]{Items: []Character{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*)"+characterFrom+f.where(), f.args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	var online []int64
	err = s.rows(ctx, func(r *sql.Rows) error {
		c, err := scanCharacter(r, bots)
		out.Items = append(out.Items, c)
		if c.AccountOn && !slices.Contains(online, c.UID) {
			online = append(online, c.UID)
		}
		return err
	}, characterSelect+f.where()+" ORDER BY "+order+" LIMIT ? OFFSET ?", slices.Concat(f.args, orderArgs, q.Page.args())...)
	if err != nil || len(online) == 0 {
		return out, err
	}
	active, err := s.activeCharacters(ctx, online)
	if err != nil {
		return nil, err
	}
	for i := range out.Items {
		c := &out.Items[i]
		c.Online = c.AccountOn && active[c.UID] == c.CharacNo
	}
	return out, nil
}

func (s *Service) playing(ctx context.Context, skip map[int64]bool) ([]int64, error) {
	uids, err := s.onlineUIDs(ctx)
	if err != nil {
		return nil, err
	}
	uids = slices.DeleteFunc(uids, func(uid int64) bool { return skip[uid] })
	active, err := s.activeCharacters(ctx, uids)
	if err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(active))
	for _, cid := range active {
		out = append(out, cid)
	}
	slices.Sort(out)
	return out, nil
}

func (s *Service) character(ctx context.Context, cid int64) (*Character, error) {
	bots, err := s.botUIDs(ctx)
	if err != nil {
		return nil, err
	}
	c, err := scanCharacter(s.db.QueryRowContext(ctx, characterSelect+"c.charac_no = ? AND c.delete_flag = 0", cid), bots)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no such character")
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

var jobs = []struct {
	name       string
	subclasses []string
}{
	{"鬼剑士", []string{"剑魂", "鬼泣", "狂战士", "阿修罗"}},
	{"格斗家(女)", []string{"气功师", "散打", "街霸", "柔道家"}},
	{"神枪手(男)", []string{"漫游枪手", "枪炮师", "机械师", "弹药专家"}},
	{"魔法师(女)", []string{"元素师", "召唤师", "战斗法师", "魔道学者"}},
	{"圣职者", []string{"圣骑士", "蓝拳圣使", "驱魔师", "复仇者"}},
	{"神枪手(女)", []string{"漫游枪手", "枪炮师", "机械师", "弹药专家"}},
	{"暗夜使者", []string{"刺客", "死灵术士"}},
	{"格斗家(男)", []string{"气功师", "散打", "街霸", "柔道家"}},
	{"魔法师(男)", []string{"元素爆破师", "冰结师"}},
	{"黑暗武士", nil},
	{"缔造者", nil},
}

const awakeningStep = 16

func jobName(job, growType int64) string {
	if job < 0 || job >= int64(len(jobs)) {
		return ""
	}
	j := jobs[job]
	name := j.name
	if sub := growType % awakeningStep; sub > 0 && sub <= int64(len(j.subclasses)) {
		name = j.subclasses[sub-1]
	}
	switch growType / awakeningStep {
	case 1:
		name += "·一次觉醒"
	case 2:
		name += "·二次觉醒"
	}
	return name
}
