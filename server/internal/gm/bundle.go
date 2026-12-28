package gm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
)

const BundleSchema = "aradgate.bag.v1"

const MaxBundle = 16 << 20

const maxBundleRows = 5000

var (
	datetimePattern = regexp.MustCompile(`^\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01]) ([01]\d|2[0-3]):[0-5]\d:[0-5]\d$`)
	temporalPattern = regexp.MustCompile(`^[0-9:. -]{4,26}$`)
)

type Bundle struct {
	Schema     string                      `json:"schema"`
	ExportedAt string                      `json:"exported_at"`
	Character  BundleCharacter             `json:"character"`
	Containers map[string]*BundleContainer `json:"containers"`
	Checksum   string                      `json:"checksum"`
}

type BundleCharacter struct {
	CharacNo int64  `json:"charac_no"`
	Name     string `json:"charac_name"`
	UID      int64  `json:"uid"`
	Job      int64  `json:"job"`
	GrowType int64  `json:"grow_type"`
	Level    int64  `json:"level"`
}

type BundleContainer struct {
	SlotCount int              `json:"slot_count,omitempty"`
	Items     []BundleItem     `json:"items,omitempty"`
	Rows      []map[string]any `json:"rows,omitempty"`
}

type BundleItem struct {
	Slot     int    `json:"slot"`
	ItemID   int64  `json:"item_id"`
	ItemName string `json:"item_name"`
	ItemType uint8  `json:"item_type"`
	Count    int64  `json:"count"`
	Upgrade  uint8  `json:"upgrade"`
	RawHex   string `json:"raw_hex"`
}

func canonicalChecksum(raw []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	delete(v, "checksum")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}

func (b *Bundle) seal() error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	b.Checksum, err = canonicalChecksum(raw)
	return err
}

func ParseBundle(raw []byte) (*Bundle, error) {
	invalid := func(format string, args ...any) error {
		return apperr.New(400, "INVALID_BUNDLE", fmt.Sprintf(format, args...))
	}
	var b Bundle
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&b); err != nil {
		return nil, invalid("not a container export: %v", err)
	}
	if b.Schema != BundleSchema {
		return nil, invalid("unsupported schema %q, expected %q", b.Schema, BundleSchema)
	}
	sum, err := canonicalChecksum(raw)
	if err != nil {
		return nil, invalid("not a container export: %v", err)
	}
	if !strings.EqualFold(sum, b.Checksum) {
		return nil, apperr.New(400, "CHECKSUM_MISMATCH", "the export was modified or damaged: its SHA-256 checksum does not match")
	}
	if len(b.Containers) == 0 {
		return nil, invalid("the export holds no containers")
	}
	for name, c := range b.Containers {
		def := blobContainers[name]
		switch {
		case def == nil && rowContainers[name] == nil:
			return nil, invalid("unknown container %q", name)
		case c == nil:
			return nil, invalid("container %s is null", name)
		case def != nil && len(c.Rows) > 0, def == nil && (len(c.Items) > 0 || c.SlotCount != 0):
			return nil, invalid("container %s has the wrong kind of content", name)
		case len(c.Rows) > maxBundleRows:
			return nil, invalid("container %s has more than %d rows", name, maxBundleRows)
		}
		seen := map[int]bool{}
		for _, it := range c.Items {
			slot, err := ParseSlot(it.RawHex)
			if err != nil {
				return nil, invalid("container %s, slot %d: %v", name, it.Slot, err)
			}
			if it.Slot < 0 || it.Slot >= c.SlotCount || seen[it.Slot] {
				return nil, invalid("container %s: slot %d is out of range or listed twice", name, it.Slot)
			}
			if int64(slot.ItemID()) != it.ItemID {
				return nil, invalid("container %s, slot %d: item_id does not match raw_hex", name, it.Slot)
			}
			seen[it.Slot] = true
		}
	}
	return &b, nil
}

type columnKind int

const (
	colNumber columnKind = iota
	colText
	colBinary
	colTemporal
)

type column struct {
	name string
	kind columnKind
}

func (c column) quoted() string { return "`" + c.name + "`" }

func (s *Service) liveColumns(ctx context.Context, table string) ([]column, error) {
	var out []column
	err := s.rows(ctx, func(r *sql.Rows) error {
		var name, typ string
		var rest [4]sql.RawBytes
		if err := r.Scan(&name, &typ, &rest[0], &rest[1], &rest[2], &rest[3]); err != nil {
			return err
		}
		typ = strings.ToLower(typ)
		kind := colNumber
		switch {
		case strings.Contains(typ, "blob"), strings.HasPrefix(typ, "binary"), strings.HasPrefix(typ, "varbinary"):
			kind = colBinary
		case strings.Contains(typ, "char"), strings.Contains(typ, "text"), strings.HasPrefix(typ, "enum"), strings.HasPrefix(typ, "set"):
			kind = colText
		case strings.HasPrefix(typ, "date"), strings.HasPrefix(typ, "time"):
			kind = colTemporal
		}
		if strings.Contains(name, "`") {
			return fmt.Errorf("unusable column name %q", name)
		}
		out = append(out, column{name, kind})
		return nil
	}, "SHOW COLUMNS FROM "+table)
	return out, err
}

func (s *Service) exportRows(ctx context.Context, t *rowContainer, cols []column, cid int64) ([]map[string]any, error) {
	exprs := make([]string, len(cols))
	for i, c := range cols {
		switch c.kind {
		case colText:
			exprs[i] = rawText(c.quoted())
		case colTemporal:
			exprs[i] = "CAST(" + c.quoted() + " AS CHAR)"
		default:
			exprs[i] = c.quoted()
		}
	}
	out := []map[string]any{}
	err := s.rows(ctx, func(r *sql.Rows) error {
		vals := make([]any, len(cols))
		dst := make([]any, len(cols))
		for i := range vals {
			dst[i] = &vals[i]
		}
		if err := r.Scan(dst...); err != nil {
			return err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			raw, isBytes := vals[i].([]byte)
			switch {
			case isBytes && c.kind == colNumber:
				row[c.name] = json.Number(raw)
			case isBytes && (c.kind == colBinary || !utf8.Valid(raw)):
				row[c.name] = map[string]any{"hex": hex.EncodeToString(raw)}
			case isBytes:
				row[c.name] = string(raw)
			default:
				row[c.name] = vals[i]
			}
		}
		out = append(out, row)
		return nil
	}, "SELECT "+strings.Join(exprs, ", ")+" FROM "+t.table+" WHERE charac_no = ? AND stat = 0 ORDER BY slot, ui_id", cid)
	return out, err
}

func (s *Service) ExportBag(ctx context.Context, cid int64, container string) (*Bundle, error) {
	names := []string{container}
	switch {
	case container == "" || container == "all":
		names = Containers
	case !slices.Contains(Containers, container):
		return nil, errContainer
	}
	ctx, cancel := readCtx(ctx)
	defer cancel()
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	b := &Bundle{
		Schema: BundleSchema, ExportedAt: time.Now().UTC().Format(time.RFC3339), Containers: map[string]*BundleContainer{},
		Character: BundleCharacter{CharacNo: c.CharacNo, Name: c.Name, UID: c.UID, Job: c.Job, GrowType: c.GrowType, Level: c.Level},
	}
	for _, name := range names {
		if t := rowContainers[name]; t != nil {
			cols, err := s.liveColumns(ctx, t.table)
			if err != nil {
				return nil, err
			}
			rows, err := s.exportRows(ctx, t, cols, cid)
			if err != nil {
				return nil, err
			}
			b.Containers[name] = &BundleContainer{Rows: rows}
			continue
		}
		box, err := s.loadBlob(ctx, blobContainers[name], c)
		if err != nil {
			return nil, err
		}
		if !box.exists {
			continue
		}
		content := &BundleContainer{SlotCount: len(box.blob.Slots)}
		var views []BagItem
		for i := range box.blob.Slots {
			if box.blob.Slots[i] != (Slot{}) {
				views = append(views, box.blob.Slots[i].view(i))
			}
		}
		if err := s.nameItems(ctx, views); err != nil {
			return nil, err
		}
		for _, v := range views {
			content.Items = append(content.Items, BundleItem{v.Slot, v.ItemID, v.ItemName, v.ItemType, v.Count, v.Upgrade, v.RawHex})
		}
		b.Containers[name] = content
	}
	if len(b.Containers) == 0 {
		return nil, apperr.New(409, "CONTAINER_MISSING", "container "+container+" has not been created by the game yet")
	}
	return b, b.seal()
}

type ImportRequest struct {
	Bundle      json.RawMessage `json:"bundle"`
	DryRun      bool            `json:"dry_run"`
	ForceOnline bool            `json:"force_online"`
}

type ContainerImport struct {
	Container string `json:"container"`
	Before    int    `json:"items_before"`
	After     int    `json:"items_after"`
	Added     int    `json:"added"`
	Changed   int    `json:"changed"`
	Removed   int    `json:"removed"`
}

type ImportResult struct {
	Character  Character         `json:"character"`
	Source     BundleCharacter   `json:"source"`
	Containers []ContainerImport `json:"containers"`
	Applied    []string          `json:"applied"`
	*Outcome
}

func (s *Service) ImportBag(ctx context.Context, cid int64, req ImportRequest) (*ImportResult, error) {
	b, err := ParseBundle(req.Bundle)
	if err != nil {
		return nil, err
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	res := &ImportResult{Character: *c, Source: b.Character, Containers: []ContainerImport{}, Applied: []string{}}
	if res.Outcome, err = s.guard(ctx, c, Guard{req.ForceOnline, req.DryRun}); err != nil {
		return res, err
	}
	if b.Character.CharacNo != c.CharacNo {
		res.warn("the export belongs to character %q (%d); creatures and avatars will be copied with new IDs", b.Character.Name, b.Character.CharacNo)
	}
	if b.Character.Job != c.Job {
		res.warn("the export comes from another class; some equipment may be unusable")
	}
	var ids []int64
	type step struct {
		name  string
		write func() error
	}
	var steps []step
	for _, name := range Containers {
		content := b.Containers[name]
		if content == nil {
			continue
		}
		var sum ContainerImport
		var write func() error
		var items []int64
		if def := blobContainers[name]; def != nil {
			sum, items, write, err = s.planBlob(ctx, c, def, content)
		} else {
			sum, items, write, err = s.planRows(ctx, c, rowContainers[name], content.Rows)
		}
		if err != nil {
			return res, err
		}
		sum.Container = name
		res.Containers = append(res.Containers, sum)
		res.Affected += sum.Added + sum.Changed + sum.Removed
		ids = append(ids, items...)
		steps = append(steps, step{name, write})
	}
	known, err := s.lookupItems(ctx, ids)
	if err != nil {
		return res, err
	}
	if !known.indexed {
		res.warn(indexHint)
	} else if unknown := known.missing(ids); len(unknown) > 0 {
		res.warn("%d items are not in the server's PVF and may crash the client: %s", len(unknown), joinIDs(unknown, 10))
	}
	if req.DryRun {
		return res, nil
	}
	for _, st := range steps {
		if err := st.write(); err != nil {
			if len(res.Applied) > 0 {
				log.Printf("gm: import for character %d stopped at %s after %v", cid, st.name, res.Applied)
				return res, partialImport(err, st.name, res.Applied)
			}
			return res, err
		}
		res.Applied = append(res.Applied, st.name)
	}
	return res, nil
}

func partialImport(err error, failed string, applied []string) error {
	msg := fmt.Sprintf("importing %s failed after %s had been written; repeating the import is safe: ", failed, strings.Join(applied, ", "))
	var e *apperr.Error
	if errors.As(err, &e) {
		c := *e
		c.Message = msg + e.Message
		c.Details = map[string]any{"failed": failed, "applied": applied}
		return &c
	}
	return apperr.New(500, "IMPORT_INCOMPLETE", msg+err.Error()).Wrap(err).With(map[string]any{"failed": failed, "applied": applied})
}

func (k *itemSet) missing(ids []int64) []int64 {
	var out []int64
	for _, id := range ids {
		if _, ok := k.items[id]; !ok && id > 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func joinIDs(ids []int64, limit int) string {
	parts := make([]string, 0, limit+1)
	for i, id := range ids {
		if i == limit {
			parts = append(parts, "...")
			break
		}
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ", ")
}

func (s *Service) planBlob(ctx context.Context, c *Character, def *blobContainer, content *BundleContainer) (sum ContainerImport, ids []int64, write func() error, err error) {
	box, err := s.loadBlob(ctx, def, c)
	if err != nil {
		return sum, nil, nil, err
	}
	if err := box.checkWritable(); err != nil {
		return sum, nil, nil, err
	}
	target := make([]Slot, len(box.blob.Slots))
	for _, it := range content.Items {
		slot, _ := ParseSlot(it.RawHex)
		if it.Slot >= len(target) {
			if slot.Empty() {
				continue
			}
			return sum, nil, nil, apperr.New(409, "CONTAINER_TOO_SMALL", fmt.Sprintf("container %s has %d slots, but the export uses slot %d", def.name, len(target), it.Slot))
		}
		target[it.Slot] = slot
		ids = append(ids, it.ItemID)
	}
	for i := range target {
		was, is := !box.blob.Slots[i].Empty(), !target[i].Empty()
		if was {
			sum.Before++
		}
		if is {
			sum.After++
		}
		switch {
		case was && !is:
			sum.Removed++
		case !was && is:
			sum.Added++
		case is && target[i] != box.blob.Slots[i]:
			sum.Changed++
		}
	}
	box.blob.Slots = target
	return sum, ids, func() error { return s.saveBlob(ctx, box) }, nil
}

func (s *Service) planRows(ctx context.Context, c *Character, t *rowContainer, rows []map[string]any) (sum ContainerImport, ids []int64, write func() error, err error) {
	fail := func(err error) (ContainerImport, []int64, func() error, error) { return sum, nil, nil, err }
	cols, err := s.liveColumns(ctx, t.table)
	if err != nil {
		return fail(err)
	}
	current, err := s.exportRows(ctx, t, cols, c.CharacNo)
	if err != nil {
		return fail(err)
	}
	own := map[int64]map[string]any{}
	for _, row := range current {
		id, _ := rowInt(row["ui_id"])
		own[id] = row
	}
	var uiIDs []int64
	for i, row := range rows {
		invalid := func(msg string) error {
			return apperr.New(400, "INVALID_BUNDLE", fmt.Sprintf("container %s, row %d: %s", t.name, i+1, msg))
		}
		uiID, ok1 := rowInt(row["ui_id"])
		itemID, ok2 := rowInt(row["it_id"])
		if slot, ok := rowInt(row["slot"]); !ok1 || !ok2 || !ok || uiID <= 0 || itemID <= 0 || slot < 0 {
			return fail(invalid("ui_id, it_id and slot must be positive numbers"))
		}
		if slices.Contains(uiIDs, uiID) {
			return fail(invalid(fmt.Sprintf("ui_id %d is listed twice", uiID)))
		}
		uiIDs, ids = append(uiIDs, uiID), append(ids, itemID)
	}
	taken := map[int64]bool{}
	err = chunks(uiIDs, 500, func(part []int64) error {
		cond, args := in("ui_id", part)
		return s.rows(ctx, func(r *sql.Rows) error {
			var id int64
			err := r.Scan(&id)
			taken[id] = own[id] == nil
			return err
		}, "SELECT ui_id FROM "+t.table+" WHERE "+cond, args...)
	})
	if err != nil {
		return fail(err)
	}

	type stmt struct {
		sql    string
		args   []any
		insert bool
	}
	var stmts []stmt
	keep := map[int64]bool{}
	for i, row := range rows {
		uiID := uiIDs[i]
		var names, marks []string
		var args []any
		for _, col := range cols {
			v, ok := row[col.name]
			switch col.name {
			case "charac_no":
				v, ok = c.CharacNo, true
			case "stat":
				v, ok = int64(0), true
			case "ui_id":
				ok = !taken[uiID] && own[uiID] == nil
			case "item_lock_key":
				if taken[uiID] {
					v = int64(0)
				}
			}
			if !ok {
				continue
			}
			mark, arg, err := col.param(v)
			if err != nil {
				return fail(apperr.New(400, "INVALID_BUNDLE", fmt.Sprintf("container %s, row %d, column %s: %v", t.name, i+1, col.name, err)))
			}
			names, marks, args = append(names, col.quoted()), append(marks, mark), append(args, arg)
		}
		if old := own[uiID]; old != nil {
			keep[uiID] = true
			if sameRow(old, row) {
				continue
			}
			for j := range names {
				names[j] += " = " + marks[j]
			}
			stmts = append(stmts, stmt{"UPDATE " + t.table + " SET " + strings.Join(names, ", ") + " WHERE ui_id = ?", append(args, uiID), false})
			sum.Changed++
			continue
		}
		stmts = append(stmts, stmt{"INSERT INTO " + t.table + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(marks, ", ") + ")", args, true})
		sum.Added++
	}
	var gone []int64
	for id := range own {
		if !keep[id] {
			gone = append(gone, id)
		}
	}
	slices.Sort(gone)
	sum.Before, sum.After, sum.Removed = len(own), len(rows), len(gone)
	return sum, ids, func() error {
		var inserted []int64
		for _, st := range stmts {
			r, err := s.db.ExecContext(ctx, st.sql, st.args...)
			if err != nil {
				s.deleteRows(ctx, t.table, inserted)
				return err
			}
			if st.insert {
				if id, err := r.LastInsertId(); err == nil && id > 0 {
					inserted = append(inserted, id)
				}
			}
		}
		// MyISAM has no rollback: delete last, so that a failed insert loses no items.
		return chunks(gone, 500, func(part []int64) error {
			cond, args := in("ui_id", part)
			_, err := s.exec(ctx, "DELETE FROM "+t.table+" WHERE charac_no = ? AND "+cond, append([]any{c.CharacNo}, args...)...)
			return err
		})
	}, nil
}

func (s *Service) deleteRows(ctx context.Context, table string, ids []int64) {
	key := "ui_id"
	switch table {
	case letterTable:
		key = "letter_id"
	case postalTable:
		key = "postal_id"
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	err := chunks(ids, 500, func(part []int64) error {
		cond, args := in(key, part)
		_, err := s.exec(ctx, "DELETE FROM "+table+" WHERE "+cond, args...)
		return err
	})
	if err != nil {
		log.Printf("gm: undo inserts into %s (%s %v): %v", table, key, ids, err)
	}
}

func rowInt(v any) (int64, bool) {
	switch v := v.(type) {
	case int64:
		return v, true
	case uint64:
		return int64(v), v < 1<<63
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	}
	return 0, false
}

func sameRow(a, b map[string]any) bool {
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

func (c column) param(v any) (mark string, arg any, err error) {
	switch v := v.(type) {
	case nil:
		return "?", nil, nil
	case int64:
		return "?", v, nil
	case json.Number:
		if c.kind == colNumber {
			if n, err := v.Int64(); err == nil {
				return "?", n, nil
			}
			if _, err := v.Float64(); err == nil {
				return "?", v.String(), nil
			}
		}
	case string:
		switch {
		case c.kind == colText:
			return textParam, v, nil
		case c.kind == colTemporal && temporalPattern.MatchString(v):
			return "?", v, nil
		}
	case map[string]any:
		if raw, ok := v["hex"].(string); ok && len(v) == 1 && (c.kind == colBinary || c.kind == colText) {
			if b, err := hex.DecodeString(raw); err == nil {
				return textParam, b, nil
			}
		}
	}
	return "", nil, errors.New("the value does not fit the column")
}
