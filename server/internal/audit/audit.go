package audit

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const (
	StatusSuccess = "success"
	StatusFailed  = "failed"
)

type Entry struct {
	ID        int64           `json:"id"`
	CreatedAt time.Time       `json:"created_at"`
	ActorType string          `json:"actor_type"`
	ActorName string          `json:"actor_name"`
	Module    string          `json:"module"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Params    json.RawMessage `json:"params"`
	Status    string          `json:"status"`
	ErrorMsg  string          `json:"error_msg"`
	Imported  bool            `json:"imported"`
}

type Filter struct {
	Module, Action, Actor, Status, Target, Query string
	From, To                                     time.Time
}

type Logger struct {
	store *sqlite.Store
	db    *sql.DB
}

func New(store *sqlite.Store) *Logger { return &Logger{store: store, db: store.DB()} }

var sensitiveKeys = []string{"password", "passwd", "secret", "token", "totp", "private", "device_code"}

func Params(params map[string]any) json.RawMessage {
	raw, err := json.Marshal(params)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil || generic == nil {
		return json.RawMessage(`{}`)
	}
	raw, _ = json.Marshal(redact(generic))
	return raw
}

func redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, item := range v {
			v[k] = redact(item)
			for _, s := range sensitiveKeys {
				if _, isString := item.(string); isString && strings.Contains(strings.ToLower(k), s) && !strings.HasSuffix(k, "_id") {
					v[k] = "***"
				}
			}
		}
	case []any:
		for i := range v {
			v[i] = redact(v[i])
		}
	}
	return v
}

const insertSQL = `INSERT INTO audit_logs(created_at, actor_type, actor_name, module, action, target, params_json, status, error_msg, imported)`

func (l *Logger) Log(ctx context.Context, e Entry) error {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	if e.Status == "" {
		e.Status = StatusSuccess
		if e.ErrorMsg != "" {
			e.Status = StatusFailed
		}
	}
	if len(e.Params) == 0 {
		e.Params = json.RawMessage(`{}`)
	}
	_, err := l.db.ExecContext(ctx, insertSQL+" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)",
		e.CreatedAt.UnixMilli(), e.ActorType, e.ActorName, e.Module, e.Action, e.Target, string(e.Params), e.Status, e.ErrorMsg)
	return err
}

func (f Filter) where() (string, []any) {
	conds, args := []string{"1=1"}, []any{}
	add := func(cond string, vals ...any) {
		conds = append(conds, cond)
		args = append(args, vals...)
	}
	for _, c := range []struct{ col, val string }{{"module", f.Module}, {"action", f.Action}, {"actor_name", f.Actor}, {"status", f.Status}} {
		if c.val != "" {
			add(c.col+" = ?", c.val)
		}
	}
	if f.Target != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Target)
		add(`(target = ? OR target LIKE ? ESCAPE '\')`, f.Target, esc+" %")
	}
	if f.Query != "" {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query) + "%"
		add(`(target LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR actor_name LIKE ? ESCAPE '\' OR params_json LIKE ? ESCAPE '\' OR error_msg LIKE ? ESCAPE '\')`,
			like, like, like, like, like)
	}
	if !f.From.IsZero() {
		add("created_at >= ?", f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		add("created_at <= ?", f.To.UnixMilli())
	}
	return strings.Join(conds, " AND "), args
}

const selectSQL = "SELECT id, created_at, actor_type, actor_name, module, action, target, params_json, status, error_msg, imported FROM audit_logs WHERE "

func (l *Logger) each(ctx context.Context, query string, args []any, fn func(Entry) error) error {
	rows, err := l.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		var created int64
		var params string
		if err := rows.Scan(&e.ID, &created, &e.ActorType, &e.ActorName, &e.Module, &e.Action, &e.Target, &params, &e.Status, &e.ErrorMsg, &e.Imported); err != nil {
			return err
		}
		e.CreatedAt, e.Params = time.UnixMilli(created).UTC(), json.RawMessage(params)
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (l *Logger) List(ctx context.Context, f Filter, page, pageSize int) ([]Entry, int, error) {
	where, args := f.where()
	total, err := l.Count(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	out := []Entry{}
	err = l.each(ctx, selectSQL+where+" ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?",
		append(args, pageSize, (page-1)*pageSize), func(e Entry) error {
			out = append(out, e)
			return nil
		})
	return out, total, err
}

func (l *Logger) Count(ctx context.Context, f Filter) (n int, err error) {
	where, args := f.where()
	err = l.db.QueryRowContext(ctx, "SELECT count(*) FROM audit_logs WHERE "+where, args...).Scan(&n)
	return n, err
}

func (l *Logger) Export(ctx context.Context, w io.Writer, f Filter, asArray bool) error {
	where, args := f.where()
	bw := bufio.NewWriter(w)
	first := true
	if asArray {
		_, _ = bw.WriteString("[\n")
	}
	err := l.each(ctx, selectSQL+where+" ORDER BY created_at, id", args, func(e Entry) error {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if asArray && !first {
			_, _ = bw.WriteString(",\n")
		}
		first = false
		_, _ = bw.Write(raw)
		if !asArray {
			_ = bw.WriteByte('\n')
		}
		return bw.Flush()
	})
	if err != nil {
		return err
	}
	if asArray {
		_, _ = bw.WriteString("\n]\n")
	}
	return bw.Flush()
}

func (l *Logger) Import(ctx context.Context, r io.Reader) (imported, skipped int, err error) {
	br := bufio.NewReader(r)
	if bom, _ := br.Peek(3); bytes.Equal(bom, []byte("\xef\xbb\xbf")) {
		_, _ = br.Discard(3)
	}
	dec := json.NewDecoder(br)
	isArray := false
	for {
		c, err := br.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return 0, 0, apperr.BadRequest("the log archive is empty")
			}
			return 0, 0, err
		}
		if strings.IndexByte(" \t\r\n", c) < 0 {
			isArray = c == '['
			_ = br.UnreadByte()
			break
		}
	}
	bad := func(n int, err error) error {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return apperr.New(413, "PAYLOAD_TOO_LARGE", "the log archive is too large")
		}
		return apperr.New(400, "INVALID_LOG_ARCHIVE", fmt.Sprintf("record %d: %v", n, err))
	}
	if isArray {
		if _, err := dec.Token(); err != nil {
			return 0, 0, bad(1, err)
		}
	}
	err = l.store.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, insertSQL+` SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, 1 WHERE NOT EXISTS (
			SELECT 1 FROM audit_logs WHERE created_at = ?1 AND actor_type = ?2 AND actor_name = ?3 AND module = ?4
			AND action = ?5 AND target = ?6 AND params_json = ?7 AND status = ?8 AND error_msg = ?9)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for n := 1; ; n++ {
			if isArray && !dec.More() {
				if _, err := dec.Token(); err != nil {
					return bad(n, err)
				}
				return nil
			}
			var e Entry
			if err := dec.Decode(&e); errors.Is(err, io.EOF) && !isArray {
				return nil
			} else if err != nil {
				return bad(n, err)
			}
			if e.CreatedAt.IsZero() || e.Module == "" || e.Action == "" {
				return bad(n, errors.New("created_at, module and action are required"))
			}
			params := bytes.TrimSpace(e.Params)
			if len(params) == 0 || params[0] != '{' {
				params = []byte("{}")
			}
			res, err := stmt.ExecContext(ctx, e.CreatedAt.UnixMilli(), e.ActorType, e.ActorName, e.Module, e.Action, e.Target, string(params), e.Status, e.ErrorMsg)
			if err != nil {
				return err
			}
			if c, err := res.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				imported++
			} else {
				skipped++
			}
		}
	})
	if err != nil {
		return 0, 0, err
	}
	return imported, skipped, nil
}

func (l *Logger) Clear(ctx context.Context) (int64, error) {
	res, err := l.db.ExecContext(ctx, "DELETE FROM audit_logs")
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
