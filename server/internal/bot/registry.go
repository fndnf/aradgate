package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type Outfit struct {
	Equipment []int64 `json:"equipment"`
	Avatars   []int64 `json:"avatars"`
	Pet       int64   `json:"pet"`
}

type Entry struct {
	UID         int64     `json:"uid"`
	CharacNo    int64     `json:"charac_no"`
	AccountName string    `json:"account_name"`
	CharacName  string    `json:"charac_name"`
	Group       string    `json:"group"`
	CharacSlot  uint8     `json:"charac_slot"`
	Enabled     bool      `json:"enabled"`
	Outfit      Outfit    `json:"outfit"`
	CreatedAt   time.Time `json:"created_at"`
}

type profile struct {
	Outfit
	CharacSlot uint8 `json:"charac_slot"`
}

const (
	maxSlot       = 23
	maxOutfitList = 24
)

func (e *Entry) normalize() error {
	e.AccountName, e.CharacName, e.Group = strings.TrimSpace(e.AccountName), strings.TrimSpace(e.CharacName), strings.TrimSpace(e.Group)
	if e.UID <= 0 || e.UID > math.MaxInt32 {
		return apperr.BadRequest("uid must be a positive account UID")
	}
	if e.CharacNo <= 0 || e.CharacNo > math.MaxInt32 {
		return apperr.BadRequest("charac_no must be a positive character ID")
	}
	if e.CharacSlot > maxSlot {
		return apperr.BadRequest(fmt.Sprintf("charac_slot must be between 0 and %d", maxSlot))
	}
	for _, s := range []string{e.AccountName, e.CharacName, e.Group} {
		if utf8.RuneCountInString(s) > 50 {
			return apperr.BadRequest("names and groups must not exceed 50 characters")
		}
	}
	for _, ids := range []*[]int64{&e.Outfit.Equipment, &e.Outfit.Avatars} {
		if *ids == nil {
			*ids = []int64{}
		}
		if len(*ids) > maxOutfitList {
			return apperr.BadRequest(fmt.Sprintf("an outfit has at most %d items of a kind", maxOutfitList))
		}
		for _, id := range *ids {
			if id <= 0 || id > math.MaxInt32 {
				return apperr.BadRequest("outfit items must be positive item codes")
			}
		}
	}
	if e.Outfit.Pet < 0 || e.Outfit.Pet > math.MaxInt32 {
		return apperr.BadRequest("the pet must be an item code or 0")
	}
	return nil
}

type Registry struct{ store *sqlite.Store }

const entrySelect = `SELECT uid, charac_no, account_name, charac_name, group_name, outfit_json, enabled, created_at FROM bot_registry `

func scanEntry(row interface{ Scan(...any) error }) (e Entry, err error) {
	var raw string
	var created int64
	if err := row.Scan(&e.UID, &e.CharacNo, &e.AccountName, &e.CharacName, &e.Group, &raw, &e.Enabled, &created); err != nil {
		return e, err
	}
	p := profile{}
	_ = json.Unmarshal([]byte(raw), &p)
	if p.Equipment == nil {
		p.Equipment = []int64{}
	}
	if p.Avatars == nil {
		p.Avatars = []int64{}
	}
	e.Outfit, e.CharacSlot, e.CreatedAt = p.Outfit, p.CharacSlot, time.UnixMilli(created).UTC()
	return e, nil
}

func (r *Registry) List(ctx context.Context) ([]Entry, error) {
	rows, err := r.store.DB().QueryContext(ctx, entrySelect+"ORDER BY created_at, uid, charac_no")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, seen := []Entry{}, map[int64]bool{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		if !seen[e.UID] {
			seen[e.UID] = true
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

func (r *Registry) Get(ctx context.Context, uid int64) (*Entry, error) {
	e, err := scanEntry(r.store.DB().QueryRowContext(ctx, entrySelect+"WHERE uid = ? ORDER BY created_at, charac_no LIMIT 1", uid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (r *Registry) Save(ctx context.Context, e *Entry) error {
	if err := e.normalize(); err != nil {
		return err
	}
	raw, err := json.Marshal(profile{e.Outfit, e.CharacSlot})
	if err != nil {
		return err
	}
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC().Truncate(time.Millisecond)
	}
	return r.store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM bot_registry WHERE uid = ?", e.UID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO bot_registry(uid, charac_no, account_name, charac_name, group_name, outfit_json, enabled, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, e.UID, e.CharacNo, e.AccountName, e.CharacName, e.Group, string(raw), e.Enabled, e.CreatedAt.UnixMilli())
		return err
	})
}

func (r *Registry) Remove(ctx context.Context, uid int64) error {
	_, err := r.store.DB().ExecContext(ctx, "DELETE FROM bot_registry WHERE uid = ?", uid)
	return err
}
