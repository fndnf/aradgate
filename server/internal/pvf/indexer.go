package pvf

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const (
	StatusIdle      = "idle"
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
)

const (
	statusKey              = "pvf.item_index"
	extractionRulesVersion = 1
	batchSize              = 2000
	// SQLite has no lock queue: waiting writers poll, and would starve without a pause.
	batchPause = 20 * time.Millisecond
)

type Status struct {
	Status     string         `json:"status"`
	Trigger    string         `json:"trigger,omitempty"`
	Total      int            `json:"total"`
	Indexed    int            `json:"indexed"`
	Added      int            `json:"added"`
	Updated    int            `json:"updated"`
	Removed    int            `json:"removed"`
	Skipped    bool           `json:"skipped"`
	PVFSHA256  string         `json:"pvf_sha256"`
	StartedAt  *time.Time     `json:"started_at"`
	FinishedAt *time.Time     `json:"finished_at"`
	Error      string         `json:"error"`
	Categories map[string]int `json:"categories,omitempty"`

	Version int `json:"index_version,omitempty"`
}

type Indexer struct {
	store *sqlite.Store
	db    *sql.DB
	path  string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	status  Status
	pending *request
	closed  bool
}

type request struct {
	force   bool
	trigger string
}

func NewIndexer(store *sqlite.Store, path string) (*Indexer, error) {
	x := &Indexer{store: store, db: store.DB(), path: path, status: Status{Status: StatusIdle}}
	x.ctx, x.cancel = context.WithCancel(context.Background())
	if _, err := store.GetSetting(x.ctx, statusKey, &x.status); err != nil {
		return nil, fmt.Errorf("load item index status: %w", err)
	}
	return x, nil
}

func (x *Indexer) Close() {
	x.mu.Lock()
	x.closed = true
	x.mu.Unlock()
	x.cancel()
	x.wg.Wait()
}

func (x *Indexer) Status() Status {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.status
}

func (x *Indexer) Start(force bool, trigger string) (st Status, started bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.closed {
		return x.status, false
	}
	if x.status.Status == StatusRunning {
		if trigger != "manual" {
			x.pending = &request{force, trigger}
		}
		return x.status, false
	}
	x.begin(request{force, trigger})
	return x.status, true
}

func (x *Indexer) begin(req request) {
	now := time.Now().UTC()
	previous := x.status
	x.status = Status{Status: StatusRunning, Trigger: req.trigger, StartedAt: &now}
	x.wg.Add(1)
	go func() {
		defer x.wg.Done()
		x.run(req, previous)
	}()
}

func (x *Indexer) update(fn func(*Status)) {
	x.mu.Lock()
	defer x.mu.Unlock()
	fn(&x.status)
}

func (x *Indexer) run(req request, previous Status) {
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("indexing panicked: %v", p)
			}
		}()
		return x.index(req, previous)
	}()

	x.mu.Lock()
	defer x.mu.Unlock()
	now := time.Now().UTC()
	x.status.FinishedAt = &now
	x.status.Status = StatusCompleted
	if err != nil {
		x.status.Status, x.status.Error = StatusFailed, publicError(err)
		log.Printf("pvf: item indexing failed: %v", err)
	}
	if x.ctx.Err() == nil {
		if err := x.store.SetSetting(x.ctx, statusKey, x.status); err != nil {
			log.Printf("pvf: save item index status: %v", err)
		}
	}
	if p := x.pending; p != nil && !x.closed {
		x.pending = nil
		x.begin(*p)
	}
}

func publicError(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return "Script.pvf: " + pathErr.Op + ": " + pathErr.Err.Error()
	}
	return err.Error()
}

func (x *Indexer) index(req request, previous Status) error {
	f, err := os.Open(x.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("Script.pvf is not a regular file")
	}
	h := sha256.New()
	if _, err := io.CopyBuffer(struct{ io.Writer }{h}, ctxReader{x.ctx, io.NewSectionReader(f, 0, info.Size())}, make([]byte, 1<<20)); err != nil {
		return err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	x.update(func(s *Status) { s.PVFSHA256, s.Version = sum, extractionRulesVersion })

	if !req.force && previous.Status == StatusCompleted && previous.PVFSHA256 == sum && previous.Version == extractionRulesVersion {
		counts, total, err := x.counts()
		if err != nil {
			return err
		}
		if total > 0 && total == previous.Total {
			x.update(func(s *Status) { s.Skipped, s.Total, s.Indexed, s.Categories = true, total, total, counts })
			return nil
		}
	}
	a, err := NewArchive(f, info.Size())
	if err != nil {
		return err
	}
	items, err := ReadItems(x.ctx, a, func(done, total int) {
		x.update(func(s *Status) { s.Total, s.Indexed = total, done/2 })
	})
	if err != nil {
		return err
	}
	if err := x.save(items); err != nil {
		return err
	}
	counts, total, err := x.counts()
	if err != nil {
		return err
	}
	x.update(func(s *Status) { s.Total, s.Indexed, s.Categories = total, total, counts })
	return nil
}

func (x *Indexer) counts() (map[string]int, int, error) {
	rows, err := x.db.QueryContext(x.ctx, "SELECT category, count(*) FROM pvf_items GROUP BY category")
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, total := map[string]int{}, 0
	for rows.Next() {
		var c string
		var n int
		if err := rows.Scan(&c, &n); err != nil {
			return nil, 0, err
		}
		out[c] = n
		total += n
	}
	return out, total, rows.Err()
}

type itemKey struct {
	category string
	id       int64
}

func (x *Indexer) save(items []Item) error {
	old := make(map[itemKey]Item, len(items))
	rows, err := x.db.QueryContext(x.ctx, "SELECT "+itemColumns+", norm_name FROM pvf_items i")
	if err != nil {
		return err
	}
	stale := map[itemKey]bool{}
	for rows.Next() {
		var it Item
		var norm string
		if err := rows.Scan(&it.ItemID, &it.Name, &it.Category, &it.SubCategory, &it.Rarity, &it.Level, &it.PVFPath, &norm); err != nil {
			_ = rows.Close()
			return err
		}
		k := itemKey{it.Category, it.ItemID}
		old[k] = it
		if norm != Normalize(it.Name) {
			stale[k] = true
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	half := len(items) / 2
	for start := 0; start < len(items); start += batchSize {
		batch := items[start:min(start+batchSize, len(items))]
		added, updated := 0, 0
		changed := batch[:0:0]
		for _, it := range batch {
			k := itemKey{it.Category, it.ItemID}
			prev, ok := old[k]
			delete(old, k)
			switch {
			case !ok:
				added++
			case prev != it || stale[k]:
				updated++
			default:
				continue
			}
			changed = append(changed, it)
		}
		if len(changed) > 0 {
			err := x.store.WithTx(x.ctx, func(tx *sql.Tx) error {
				stmt, err := tx.PrepareContext(x.ctx, `INSERT INTO pvf_items(item_id, name, norm_name, category, sub_category, rarity, level, pvf_path)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(category, item_id) DO UPDATE SET name = excluded.name, norm_name = excluded.norm_name,
						sub_category = excluded.sub_category, rarity = excluded.rarity, level = excluded.level, pvf_path = excluded.pvf_path`)
				if err != nil {
					return err
				}
				defer stmt.Close()
				for _, it := range changed {
					if _, err := stmt.ExecContext(x.ctx, it.ItemID, it.Name, Normalize(it.Name), it.Category, it.SubCategory, it.Rarity, it.Level, it.PVFPath); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			time.Sleep(batchPause)
		}
		x.update(func(s *Status) {
			s.Added += added
			s.Updated += updated
			s.Total, s.Indexed = len(items), half+(start+len(batch))/2
		})
	}

	gone := make([]itemKey, 0, len(old))
	for k := range old {
		gone = append(gone, k)
	}
	for start := 0; start < len(gone); start += batchSize {
		batch := gone[start:min(start+batchSize, len(gone))]
		err := x.store.WithTx(x.ctx, func(tx *sql.Tx) error {
			for _, k := range batch {
				if _, err := tx.ExecContext(x.ctx, "DELETE FROM pvf_items WHERE category = ? AND item_id = ?", k.category, k.id); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		time.Sleep(batchPause)
		x.update(func(s *Status) { s.Removed += len(batch) })
	}
	return nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

const itemColumns = "i.item_id, i.name, i.category, i.sub_category, i.rarity, i.level, i.pvf_path"

func scanItem(row interface{ Scan(...any) error }) (it Item, err error) {
	err = row.Scan(&it.ItemID, &it.Name, &it.Category, &it.SubCategory, &it.Rarity, &it.Level, &it.PVFPath)
	return it, err
}

type Query struct {
	Text        string
	Category    string
	SubCategory string
	Page        int
	PageSize    int
}

const maxTerms = 8

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (x *Indexer) Search(ctx context.Context, q Query) ([]Item, int, error) {
	conds, args := []string{}, []any{}
	add := func(cond string, vals ...any) {
		conds = append(conds, cond)
		args = append(args, vals...)
	}
	text := strings.TrimSpace(q.Text)
	id := int64(-1)
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && n >= 0 {
		id = n
	}
	if text != "" {
		terms := strings.Fields(text)
		if len(terms) > maxTerms {
			return nil, 0, apperr.BadRequest(fmt.Sprintf("search for at most %d words", maxTerms))
		}
		var names []string
		var nameArgs []any
		for _, term := range terms {
			norm := Normalize(term)
			switch n := len([]rune(norm)); {
			case n == 0:
			case n < 3:
				names = append(names, `i.norm_name LIKE ? ESCAPE '\'`)
				nameArgs = append(nameArgs, "%"+likeEscaper.Replace(norm)+"%")
			default:
				names = append(names, "i.id IN (SELECT rowid FROM pvf_items_fts WHERE pvf_items_fts MATCH ?)")
				nameArgs = append(nameArgs, `norm_name : "`+strings.ReplaceAll(norm, `"`, `""`)+`"`)
			}
		}
		byName := "0"
		if len(names) > 0 {
			byName = strings.Join(names, " AND ")
		}
		add("(i.item_id = ? OR ("+byName+"))", append([]any{id}, nameArgs...)...)
	}
	if q.Category != "" {
		add("i.category = ?", q.Category)
	} else {
		add("i.category <> ?", CategorySpecies)
	}
	if q.SubCategory != "" {
		add("i.sub_category = ?", q.SubCategory)
	}
	where := strings.Join(conds, " AND ")
	var total int
	if err := x.db.QueryRowContext(ctx, "SELECT count(*) FROM pvf_items i WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	norm := Normalize(text)
	args = append(args, id, norm, likeEscaper.Replace(norm)+"%", q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := x.db.QueryContext(ctx, "SELECT "+itemColumns+" FROM pvf_items i WHERE "+where+`
		ORDER BY i.item_id = ? DESC, i.norm_name = ? DESC, i.norm_name LIKE ? ESCAPE '\' DESC, length(i.norm_name), i.item_id, i.category
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, it)
	}
	return items, total, rows.Err()
}

func (x *Indexer) Lookup(ctx context.Context, ids []int64) (map[int64]Item, error) {
	out := map[int64]Item{}
	uniq := make([]any, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	for start := 0; start < len(uniq); start += 500 {
		batch := uniq[start:min(start+500, len(uniq))]
		rows, err := x.db.QueryContext(ctx, "SELECT "+itemColumns+" FROM pvf_items i WHERE i.category <> ? AND i.item_id IN (?"+strings.Repeat(",?", len(batch)-1)+")",
			append([]any{CategorySpecies}, batch...)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			it, err := scanItem(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[it.ItemID] = it
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (x *Indexer) Empty(ctx context.Context) (bool, error) {
	var some bool
	err := x.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pvf_items)").Scan(&some)
	return !some, err
}
