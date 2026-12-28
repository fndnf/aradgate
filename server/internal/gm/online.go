package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/aradgate/aradgate/internal/apperr"
)

// The game keeps logged-in accounts in memory and writes them back later, silently
// undoing direct changes to the database.
const tierOffline = "require_offline"

type Session struct {
	Channel     int64
	LastLoginAt timestamp
	IP          string
}

func (s *Service) session(ctx context.Context, uid int64) (*Session, error) {
	var v Session
	var ip sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT m_channel_no, CAST(last_login_date AS CHAR), login_ip
		FROM taiwan_login.login_account_3 WHERE m_id = ? AND login_status = 1 LIMIT 1`, uid).Scan(&v.Channel, &v.LastLoginAt, &ip)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.IP = ip.String
	return &v, nil
}

type Guard struct {
	ForceOnline bool
	DryRun      bool
}

type Outcome struct {
	Online   bool           `json:"was_online"`
	Forced   bool           `json:"force_online"`
	DryRun   bool           `json:"-"`
	Affected int            `json:"affected_count"`
	Warnings []string       `json:"warnings"`
	Before   map[string]any `json:"before,omitempty"`
	After    map[string]any `json:"after,omitempty"`
}

func (o *Outcome) warn(format string, args ...any) {
	o.Warnings = append(o.Warnings, fmt.Sprintf(format, args...))
}

func (s *Service) guard(ctx context.Context, c *Character, g Guard) (*Outcome, error) {
	out := &Outcome{Warnings: []string{}, DryRun: g.DryRun}
	ses, err := s.session(ctx, c.UID)
	if err != nil {
		return nil, err
	}
	if ses == nil {
		return out, nil
	}
	out.Online = true
	switch {
	case g.ForceOnline:
		out.Forced = true
		out.warn("the account is online on channel %d: the game may overwrite this change or crash the client", ses.Channel)
	case g.DryRun:
		out.warn("the account is online on channel %d: the operation will be refused unless force_online is set", ses.Channel)
	default:
		return nil, apperr.New(409, "CHARACTER_ONLINE", fmt.Sprintf("the account is online on channel %d; log it out first or pass force_online", ses.Channel)).
			With(map[string]any{
				"online": true, "tier": tierOffline, "uid": c.UID, "charac_no": c.CharacNo, "charac_name": c.Name,
				"channel_no": ses.Channel, "last_login_at": ses.LastLoginAt,
				"suggestion": "wait until the player has logged out, or repeat the request with force_online=true",
			})
	}
	return out, nil
}

// The game database does not record who is being played: use the character noted for a
// login event, else the most recently played one.
func (s *Service) activeCharacters(ctx context.Context, uids []int64) (map[int64]int64, error) {
	active := map[int64]int64{}
	err := chunks(uids, 500, func(part []int64) error {
		cond, args := in("m_id", part)
		hints := map[int64]int64{}
		err := s.rows(ctx, func(r *sql.Rows) error {
			var uid, cid int64
			err := r.Scan(&uid, &cid)
			hints[uid] = cid
			return err
		}, "SELECT m_id, charac_no FROM taiwan_game_event.event_1306_account_reward WHERE "+cond, args...)
		if err != nil && !tableMissingOrDenied(err) {
			return err
		}
		return s.rows(ctx, func(r *sql.Rows) error {
			var uid, cid int64
			if err := r.Scan(&uid, &cid); err != nil {
				return err
			}
			if _, ok := active[uid]; !ok || hints[uid] == cid {
				active[uid] = cid
			}
			return nil
		}, "SELECT m_id, charac_no FROM taiwan_cain.charac_info WHERE delete_flag = 0 AND "+cond+
			" ORDER BY m_id, last_play_time DESC, charac_no DESC", args...)
	})
	return active, err
}

func (s *Service) onlineUIDs(ctx context.Context) ([]int64, error) {
	var uids []int64
	err := s.rows(ctx, func(r *sql.Rows) error {
		var uid int64
		err := r.Scan(&uid)
		uids = append(uids, uid)
		return err
	}, "SELECT DISTINCT m_id FROM taiwan_login.login_account_3 WHERE login_status = 1")
	return uids, err
}

func (s *Service) botUIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.store.DB().QueryContext(ctx, "SELECT DISTINCT uid FROM bot_registry")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bots := map[int64]bool{}
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		bots[uid] = true
	}
	return bots, rows.Err()
}

func excludeBots(f *filter, col string, bots map[int64]bool) {
	if len(bots) == 0 {
		return
	}
	cond, args := in(col, slices.Sorted(maps.Keys(bots)))
	f.add("NOT ("+cond+")", args...)
}
