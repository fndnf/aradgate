package cdk

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/gm"
)

const MaxGenerate = 5000

const (
	defaultPrefix       = "AG"
	unambiguousAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeGroups          = 3
	groupSize           = 4
)

var (
	prefixPattern = regexp.MustCompile(`^[A-Z0-9]{1,12}$`)
	customCode    = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{2,30}[A-Z0-9]$`)
)

func NormalizeCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

func cleanPrefix(prefix, fallback string) (string, error) {
	if prefix = NormalizeCode(prefix); prefix == "" {
		return fallback, nil
	}
	if !prefixPattern.MatchString(prefix) {
		return "", apperr.BadRequest("prefix must have 1-12 letters or digits")
	}
	return prefix, nil
}

func randomCode(prefix string) (string, error) {
	var raw [codeGroups * groupSize]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(prefix)
	for i, v := range raw {
		if i%groupSize == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(unambiguousAlphabet[int(v)%len(unambiguousAlphabet)])
	}
	return b.String(), nil
}

func (s *Service) insertCode(ctx context.Context, tx *sql.Tx, code string, batchID, maxUses int64) (bool, error) {
	res, err := tx.ExecContext(ctx, "INSERT INTO cdk_codes(code, batch_id, max_uses, created_at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		code, batchID, maxUses, s.now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Service) insertCodes(ctx context.Context, tx *sql.Tx, batchID int64, prefix string, n int, maxUses int64) ([]string, error) {
	codes := make([]string, 0, n)
	for len(codes) < n {
		code, err := randomCode(prefix)
		if err != nil {
			return nil, err
		}
		added, err := s.insertCode(ctx, tx, code, batchID, maxUses)
		if err != nil {
			return nil, err
		}
		if added {
			codes = append(codes, code)
		}
	}
	return codes, nil
}

func (s *Service) Generate(ctx context.Context, batchID int64, n int, prefix string) (codes []string, err error) {
	if n < 1 || n > MaxGenerate {
		return nil, apperr.BadRequest(fmt.Sprintf("count must be between 1 and %d", MaxGenerate))
	}
	err = s.store.WithTx(ctx, func(tx *sql.Tx) error {
		b, err := batch(ctx, tx, batchID)
		if err != nil {
			return err
		}
		if b.CodeMode != SingleUse {
			return apperr.BadRequest("a shared batch has exactly one code; create a single_use batch to generate codes")
		}
		if prefix, err = cleanPrefix(prefix, b.Prefix); err != nil {
			return err
		}
		codes, err = s.insertCodes(ctx, tx, batchID, prefix, n, 1)
		return err
	})
	return codes, err
}

type Code struct {
	Code      string    `json:"code"`
	BatchID   int64     `json:"batch_id"`
	Status    string    `json:"status"`
	MaxUses   int64     `json:"max_uses"`
	UsedCount int64     `json:"used_count"`
	CreatedAt time.Time `json:"created_at"`
}

const codeColumns = "code, batch_id, status, max_uses, used_count, created_at"

func scanCode(row interface{ Scan(...any) error }) (c Code, err error) {
	var created int64
	err = row.Scan(&c.Code, &c.BatchID, &c.Status, &c.MaxUses, &c.UsedCount, &created)
	c.CreatedAt = fromMillis(created)
	return c, err
}

type CodeQuery struct {
	Status string
	Text   string
	Page   gm.Page
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (s *Service) Codes(ctx context.Context, batchID int64, q CodeQuery) (*gm.List[Code], error) {
	where, args := "batch_id = ?", []any{batchID}
	switch q.Status {
	case "all":
	case "active", "used", "revoked":
		where, args = where+" AND status = ?", append(args, q.Status)
	default:
		return nil, apperr.BadRequest("status must be all, active, used or revoked")
	}
	if text := NormalizeCode(q.Text); text != "" {
		where, args = where+` AND code LIKE ? ESCAPE '\'`, append(args, "%"+likeEscaper.Replace(text)+"%")
	}
	if _, err := s.Batch(ctx, batchID); err != nil {
		return nil, err
	}
	out := &gm.List[Code]{Items: []Code{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM cdk_codes WHERE "+where, args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	err := s.rows(ctx, func(r *sql.Rows) error {
		c, err := scanCode(r)
		out.Items = append(out.Items, c)
		return err
	}, "SELECT "+codeColumns+" FROM cdk_codes WHERE "+where+" ORDER BY rowid LIMIT ? OFFSET ?", append(args, q.Page.Size, (q.Page.Number-1)*q.Page.Size)...)
	return out, err
}

func (s *Service) Export(ctx context.Context, w io.Writer, batchID int64, format, status string) error {
	cond := ""
	if status == "active" {
		cond = " AND status = 'active'"
	}
	cw := csv.NewWriter(w)
	if format == "csv" {
		_ = cw.Write([]string{"code", "status", "max_uses", "used_count", "created_at"})
	}
	err := s.rows(ctx, func(r *sql.Rows) error {
		c, err := scanCode(r)
		if err != nil {
			return err
		}
		if format == "csv" {
			return cw.Write([]string{c.Code, c.Status, strconv.FormatInt(c.MaxUses, 10), strconv.FormatInt(c.UsedCount, 10), c.CreatedAt.Format(time.RFC3339)})
		}
		_, err = io.WriteString(w, c.Code+"\n")
		return err
	}, "SELECT "+codeColumns+" FROM cdk_codes WHERE batch_id = ?"+cond+" ORDER BY rowid", batchID)
	cw.Flush()
	return errors.Join(err, cw.Error())
}

func (s *Service) Revoke(ctx context.Context, code string) (*Code, error) {
	code = NormalizeCode(code)
	var out Code
	err := s.store.WithTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = scanCode(tx.QueryRowContext(ctx, "SELECT "+codeColumns+" FROM cdk_codes WHERE code = ?", code))
		if errors.Is(err, sql.ErrNoRows) {
			return apperr.NotFound("no such CDK code")
		}
		if err != nil {
			return err
		}
		if out.Status == "used" {
			return apperr.New(409, "CDK_ALREADY_USED", "the code has been used up and cannot be revoked")
		}
		out.Status = "revoked"
		_, err = tx.ExecContext(ctx, "UPDATE cdk_codes SET status = 'revoked' WHERE code = ?", code)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
