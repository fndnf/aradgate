package gm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
	"github.com/aradgate/aradgate/internal/store/mysql"
	"github.com/aradgate/aradgate/internal/store/sqlite"

	driverpkg "github.com/go-sql-driver/mysql"
)

const queryTimeout = 30 * time.Second

const neverExpires = "9999-12-31 23:59:59"

type Service struct {
	db    *sql.DB
	store *sqlite.Store
	items *pvf.Indexer

	jobs   batchJobs
	reward *onlineReward
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewService(game *mysql.Store, store *sqlite.Store, items *pvf.Indexer) *Service {
	s := &Service{db: game.DB(), store: store, items: items}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.initOnlineReward()
	return s
}

func (s *Service) Close() {
	s.cancel()
	s.wg.Wait()
}

func readCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, queryTimeout)
}

// MyISAM has no rollback, so a disconnecting client must not cancel a write half-way.
func writeCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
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

func (s *Service) exec(ctx context.Context, query string, args ...any) (affected int64, err error) {
	res, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func tableMissingOrDenied(err error) bool {
	var e *driverpkg.MySQLError
	if !errors.As(err, &e) {
		return false
	}
	switch e.Number {
	case 1044, 1049, 1142, 1146:
		return true
	}
	return false
}

// Text columns such as charac_name hold raw UTF-8 bytes but are often declared latin1;
// BINARY keeps MySQL from converting them a second time.
func rawText(col string) string  { return "CAST(" + col + " AS BINARY)" }
func utf8Text(col string) string { return "CONVERT(CAST(" + col + " AS BINARY) USING utf8)" }

const textParam = "CAST(? AS BINARY)"

// '|' because the meaning of a backslash depends on sql_mode (NO_BACKSLASH_ESCAPES).
var likeEscaper = strings.NewReplacer("|", "||", "%", "|%", "_", "|_")

func contains(col string) string { return utf8Text(col) + " LIKE ? ESCAPE '|'" }
func containsArg(q string) string {
	return "%" + likeEscaper.Replace(q) + "%"
}

func in[T any](col string, vals []T) (string, []any) {
	if len(vals) == 0 {
		return "0 = 1", nil
	}
	args := make([]any, len(vals))
	for i, v := range vals {
		args[i] = v
	}
	return col + " IN (?" + strings.Repeat(",?", len(vals)-1) + ")", args
}

type filter struct {
	conds []string
	args  []any
}

func (f *filter) add(cond string, args ...any) {
	f.conds = append(f.conds, cond)
	f.args = append(f.args, args...)
}

func (f *filter) where() string {
	if len(f.conds) == 0 {
		return "1 = 1"
	}
	return strings.Join(f.conds, " AND ")
}

type Page struct{ Number, Size int }

func (p Page) args() []any { return []any{p.Size, (p.Number - 1) * p.Size} }

type List[T any] struct {
	Items []T
	Total int
}

type timestamp struct{ sql.NullString }

func (t timestamp) MarshalJSON() ([]byte, error) {
	if !t.set() {
		return []byte("null"), nil
	}
	return []byte(strconv.Quote(t.String)), nil
}

func (t timestamp) set() bool {
	return t.Valid && t.String != "" && !strings.HasPrefix(t.String, "0000-")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func inRange(name string, v, low, high int64) error {
	if v < low || v > high {
		return apperr.BadRequest(fmt.Sprintf("%s must be between %d and %d", name, low, high))
	}
	return nil
}

func chunks[T any](all []T, size int, fn func([]T) error) error {
	for start := 0; start < len(all); start += size {
		if err := fn(all[start:min(start+size, len(all))]); err != nil {
			return err
		}
	}
	return nil
}
