package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/pvf"
)

type Account struct {
	UID         int64     `json:"uid"`
	Name        string    `json:"account_name"`
	QQ          string    `json:"qq"`
	Bot         bool      `json:"is_bot"`
	Online      bool      `json:"is_online"`
	Channel     int64     `json:"channel_no"`
	LastLoginIP string    `json:"last_login_ip"`
	LastLoginAt timestamp `json:"last_login_at"`
	Banned      bool      `json:"banned"`
}

type Ban struct {
	Banned    bool      `json:"banned"`
	Reason    string    `json:"reason"`
	StartTime timestamp `json:"start_time"`
	EndTime   timestamp `json:"end_time"`
	Permanent bool      `json:"permanent"`
}

type AccountDetail struct {
	Account
	Cera           int64       `json:"cera"`
	CeraPoint      int64       `json:"cera_point"`
	CreatedAt      timestamp   `json:"created_at"`
	CreateCount    int64       `json:"create_count"`
	Ban            *Ban        `json:"ban"`
	CharacterCount int         `json:"character_count"`
	Characters     []Character `json:"characters"`
}

type Search struct {
	Mode        string
	Text        string
	ExcludeBots bool
	Page        Page
}

func (q Search) uid(f *filter, col string) error {
	if q.Text == "" {
		return nil
	}
	n, err := strconv.ParseInt(q.Text, 10, 64)
	if err != nil || n <= 0 {
		return apperr.BadRequest("q must be a UID in uid mode")
	}
	f.add(col+" = ?", n)
	return nil
}

const accountSelect = `SELECT a.UID, CAST(a.accountname AS BINARY), a.qq, COALESCE(l.login_status = 1, 0), COALESCE(l.m_channel_no, 0),
	COALESCE(l.login_ip, ''), CAST(l.last_login_date AS CHAR),
	EXISTS (SELECT 1 FROM d_taiwan.member_punish_info p WHERE p.m_id = a.UID AND p.apply_flag > 0 AND p.end_time > NOW())
	FROM d_taiwan.accounts a LEFT JOIN taiwan_login.login_account_3 l ON l.m_id = a.UID WHERE `

func scanAccount(row interface{ Scan(...any) error }, bots map[int64]bool) (a Account, err error) {
	var name []byte
	var qq sql.NullString
	if err := row.Scan(&a.UID, &name, &qq, &a.Online, &a.Channel, &a.LastLoginIP, &a.LastLoginAt, &a.Banned); err != nil {
		return a, err
	}
	a.Name, a.QQ, a.Bot = pvf.DecodeText(name), qq.String, bots[a.UID]
	if !a.Online {
		a.Channel = 0
	}
	return a, nil
}

func (s *Service) Accounts(ctx context.Context, q Search) (*List[Account], error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	bots, err := s.botUIDs(ctx)
	if err != nil {
		return nil, err
	}
	var f filter
	order, orderArgs := "a.UID DESC", []any{}
	switch q.Mode {
	case "account", "online":
		if q.Mode == "online" {
			f.add("l.login_status = 1")
		}
		if q.Text != "" {
			f.add(contains("a.accountname"), containsArg(q.Text))
			order, orderArgs = utf8Text("a.accountname")+" = ? DESC, a.UID DESC", []any{q.Text}
		}
	case "uid":
		if err := q.uid(&f, "a.UID"); err != nil {
			return nil, err
		}
	case "char":
		if q.Text != "" {
			f.add("a.UID IN (SELECT m_id FROM (SELECT DISTINCT c.m_id FROM taiwan_cain.charac_info c WHERE c.delete_flag = 0 AND "+
				contains("c.charac_name")+") owners)", containsArg(q.Text))
		}
	default:
		return nil, apperr.BadRequest("mode must be account, uid, char or online")
	}
	if q.ExcludeBots {
		excludeBots(&f, "a.UID", bots)
	}
	out := &List[Account]{Items: []Account{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM d_taiwan.accounts a LEFT JOIN taiwan_login.login_account_3 l ON l.m_id = a.UID WHERE "+f.where(), f.args...).
		Scan(&out.Total); err != nil {
		return nil, err
	}
	args := slices.Concat(f.args, orderArgs, q.Page.args())
	err = s.rows(ctx, func(r *sql.Rows) error {
		a, err := scanAccount(r, bots)
		out.Items = append(out.Items, a)
		return err
	}, accountSelect+f.where()+" ORDER BY "+order+" LIMIT ? OFFSET ?", args...)
	return out, err
}

func (s *Service) account(ctx context.Context, uid int64) (*Account, error) {
	bots, err := s.botUIDs(ctx)
	if err != nil {
		return nil, err
	}
	a, err := scanAccount(s.db.QueryRowContext(ctx, accountSelect+"a.UID = ?", uid), bots)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no such account")
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Service) Account(ctx context.Context, uid int64) (*AccountDetail, error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	a, err := s.account(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := &AccountDetail{Account: *a}
	if out.Cera, out.CeraPoint, out.CreatedAt, err = s.balance(ctx, uid); err != nil {
		return nil, err
	}
	if out.Ban, err = s.activeBan(ctx, uid); err != nil {
		return nil, err
	}
	err = s.db.QueryRowContext(ctx, "SELECT count FROM d_taiwan.limit_create_character WHERE m_id = ?", uid).Scan(&out.CreateCount)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	chars, err := s.Characters(ctx, Search{Mode: "uid", Text: strconv.FormatInt(uid, 10), Page: Page{1, 200}})
	if err != nil {
		return nil, err
	}
	out.Characters, out.CharacterCount = chars.Items, chars.Total
	return out, nil
}

func (s *Service) activeBan(ctx context.Context, uid int64) (*Ban, error) {
	b := Ban{Banned: true}
	var reason []byte
	err := s.db.QueryRowContext(ctx, `SELECT CAST(start_time AS CHAR), CAST(end_time AS CHAR), CAST(reason AS BINARY) FROM d_taiwan.member_punish_info
		WHERE m_id = ? AND apply_flag > 0 AND end_time > NOW() ORDER BY end_time DESC LIMIT 1`, uid).Scan(&b.StartTime, &b.EndTime, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.Reason = pvf.DecodeText(reason)
	b.Permanent = strings.HasPrefix(b.EndTime.String, "9999-")
	return &b, nil
}

func (s *Service) SetPassword(ctx context.Context, uid int64, password string) (*Account, error) {
	if err := gateway.CheckNewPassword(password); err != nil {
		return nil, err
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	a, err := s.account(ctx, uid)
	if err != nil {
		return nil, err
	}
	_, err = s.exec(ctx, "UPDATE d_taiwan.accounts SET password = ? WHERE UID = ?", gateway.HashPassword(password), uid)
	return a, err
}

type BanRequest struct {
	Banned        *bool  `json:"banned"`
	Reason        string `json:"reason"`
	DurationHours int64  `json:"duration_hours"`
	DurationDays  int64  `json:"duration_days"`
	Permanent     *bool  `json:"permanent"`
}

const (
	maxBanReasonBytes = 100
	maxBanHours       = 100 * 365 * 24
)

func (b *BanRequest) hours() (int64, error) {
	if b.DurationHours < 0 || b.DurationDays < 0 || b.DurationHours > maxBanHours || b.DurationDays > maxBanHours/24 {
		return 0, apperr.BadRequest("the ban duration must be between 0 and 100 years")
	}
	hours := b.DurationHours + 24*b.DurationDays
	switch {
	case b.Permanent != nil && *b.Permanent:
		if hours > 0 {
			return 0, apperr.BadRequest("a permanent ban takes no duration")
		}
	case b.Permanent != nil && hours == 0:
		return 0, apperr.BadRequest("a temporary ban needs duration_hours or duration_days")
	}
	return hours, nil
}

func (s *Service) SetBan(ctx context.Context, uid int64, req BanRequest) (*Ban, *Account, error) {
	if req.Banned == nil {
		return nil, nil, apperr.BadRequest(`"banned" must be true or false`)
	}
	hours, err := req.hours()
	if err != nil {
		return nil, nil, err
	}
	if len(req.Reason) > maxBanReasonBytes {
		return nil, nil, apperr.BadRequest(fmt.Sprintf("the reason must not exceed %d bytes", maxBanReasonBytes))
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	a, err := s.account(ctx, uid)
	if err != nil {
		return nil, nil, err
	}
	if !*req.Banned {
		if _, err := s.exec(ctx, "UPDATE d_taiwan.member_punish_info SET apply_flag = 0 WHERE m_id = ? AND apply_flag > 0", uid); err != nil {
			return nil, a, err
		}
		return &Ban{}, a, nil
	}
	end, args := "?", []any{uid, neverExpires}
	if hours > 0 {
		end, args = "DATE_ADD(NOW(), INTERVAL ? HOUR)", []any{uid, hours}
	}
	if _, err := s.exec(ctx, `INSERT INTO d_taiwan.member_punish_info
		(m_id, punish_type, occ_time, punish_value, apply_flag, start_time, end_time, admin_id, reason)
		VALUES (?, 1, NOW(), 101, 1, NOW(), `+end+`, 'aradgate', `+textParam+`)
		ON DUPLICATE KEY UPDATE occ_time = VALUES(occ_time), punish_value = VALUES(punish_value), apply_flag = 1,
			start_time = VALUES(start_time), end_time = VALUES(end_time), admin_id = VALUES(admin_id), reason = VALUES(reason)`,
		append(args, req.Reason)...); err != nil {
		return nil, a, err
	}
	b, err := s.activeBan(ctx, uid)
	if err == nil && b == nil {
		err = errors.New("the ban was written but is not active; check the clock of the game database")
	}
	return b, a, err
}

func (s *Service) ResetCreateLimit(ctx context.Context, uid int64) (previous int64, a *Account, err error) {
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	if a, err = s.account(ctx, uid); err != nil {
		return 0, nil, err
	}
	err = s.db.QueryRowContext(ctx, "SELECT count FROM d_taiwan.limit_create_character WHERE m_id = ?", uid).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, a, nil
	}
	if err != nil {
		return 0, a, err
	}
	_, err = s.exec(ctx, "UPDATE d_taiwan.limit_create_character SET count = 0 WHERE m_id = ?", uid)
	return previous, a, err
}

// "dungeon|highest difficulty" as the game defines them; dungeon 91 has only 2.
const nightmareDungeons = "1|3,2|3,3|3,4|3,5|3,6|3,7|3,8|3,9|3,11|3,12|3,13|3,14|3,15|3,17|3,21|3,22|3,23|3,24|3,25|3,26|3,27|3," +
	"31|3,32|3,33|3,34|3,35|3,36|3,37|3,40|3,41|3,42|3,43|3,44|3,45|3,50|3,51|3,52|3,53|3,60|3,61|3,62|3,63|3,64|3,65|3,66|3,67|3," +
	"70|3,71|3,72|3,73|3,74|3,75|3,76|3,77|3,80|3,81|3,82|3,83|3,84|3,85|3,86|3,87|3,88|3,89|3,90|3,91|2,92|3,93|3," +
	"100|3,101|3,102|3,103|3,104|3,110|3,111|3,112|3,140|3,141|3,502|3,511|3,521|3,1000|3," +
	"1500|3,1501|3,1502|3,1504|3,1506|3,1507|3,3506|3,10000|3"

var dungeonEntry = regexp.MustCompile(`^(\d{1,9})\|(\d{1,3})$`)

func mergeDungeons(current string) (merged string, raised int) {
	level := map[int]int{}
	parse := func(list string, each func(id, diff int)) {
		for _, e := range strings.Split(list, ",") {
			if m := dungeonEntry.FindStringSubmatch(strings.TrimSpace(e)); m != nil {
				id, _ := strconv.Atoi(m[1])
				diff, _ := strconv.Atoi(m[2])
				each(id, diff)
			}
		}
	}
	parse(current, func(id, diff int) { level[id] = max(level[id], diff) })
	parse(nightmareDungeons, func(id, diff int) {
		if old, ok := level[id]; !ok || old < diff {
			level[id] = diff
			raised++
		}
	})
	ids := slices.Collect(maps.Keys(level))
	sort.Ints(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("%d|%d", id, level[id])
	}
	return strings.Join(parts, ","), raised
}

func (s *Service) UnlockNightmare(ctx context.Context, uid int64) (raised int, a *Account, err error) {
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	if a, err = s.account(ctx, uid); err != nil {
		return 0, nil, err
	}
	var current sql.NullString
	err = s.db.QueryRowContext(ctx, "SELECT dungeon FROM taiwan_cain.member_dungeon WHERE m_id = ?", uid).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, a, err
	}
	merged, raised := mergeDungeons(current.String)
	if raised == 0 {
		return 0, a, nil
	}
	_, err = s.exec(ctx, "INSERT INTO taiwan_cain.member_dungeon (m_id, dungeon) VALUES (?, ?) ON DUPLICATE KEY UPDATE dungeon = VALUES(dungeon)", uid, merged)
	return raised, a, err
}
