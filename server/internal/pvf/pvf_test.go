package pvf

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"github.com/aradgate/aradgate/internal/pvf/pvftest"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func newIndexer(t *testing.T, content []byte) (*Indexer, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Script.pvf")
	if content != nil {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := sqlite.Open(filepath.Join(dir, "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	x, err := NewIndexer(store, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close(); _ = store.Close() })
	return x, path
}

func run(t *testing.T, x *Indexer, force bool) Status {
	t.Helper()
	if _, started := x.Start(force, "manual"); !started {
		t.Fatal("job not started")
	}
	return wait(t, x)
}

func wait(t *testing.T, x *Indexer) Status {
	t.Helper()
	for range 1000 {
		if st := x.Status(); st.Status != StatusRunning {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("indexing did not finish")
	return Status{}
}

func search(t *testing.T, x *Indexer, q Query) []Item {
	t.Helper()
	if q.Page == 0 {
		q.Page, q.PageSize = 1, 20
	}
	items, total, err := x.Search(context.Background(), q)
	if err != nil {
		t.Fatalf("%+v: %v", q, err)
	}
	if q.Page == 1 && total != len(items) {
		t.Fatalf("%+v: total %d, got %d", q, total, len(items))
	}
	return items
}

func TestIndexAndSearch(t *testing.T) {
	x, _ := newIndexer(t, pvftest.Sample().Bytes())
	if st := x.Status(); st.Status != StatusIdle {
		t.Fatalf("%+v", st)
	}
	st := run(t, x, false)
	if st.Status != StatusCompleted || st.Total != 8 || st.Indexed != 8 || st.Added != 8 || st.Updated != 0 || len(st.PVFSHA256) != 64 || st.FinishedAt == nil {
		t.Fatalf("%+v", st)
	}
	sword := Item{10001, "無影劍-艾雷諾", CategoryEquipment, "weapon", 4, 50, "equipment/sword/test_sword.equ"}
	for _, q := range []string{"10001", "無影劍-艾雷諾", "无影剑", "無影劍艾雷諾", "艾雷诺", "剑", "影剑", " 无影 雷诺 ", "無影劍-艾"} {
		if got := search(t, x, Query{Text: q}); len(got) != 1 || got[0] != sword {
			t.Errorf("%q: %+v", q, got)
		}
	}
	if got := search(t, x, Query{Text: "无色小晶块"}); len(got) != 1 || got[0].ItemID != 3037 || got[0].Name != "無色小晶塊" || got[0].SubCategory != "material" {
		t.Errorf("%+v", got)
	}
	for q, want := range map[Query]string{
		{Text: "PARTY HAT"}:                 "20001 avatar/hat",
		{Text: "精灵的蛋"}:                      "30001 creature/egg",
		{Text: "30002"}:                     "30002 creature/pet",
		{Category: CategoryCreatureEquip}:   "30003 creature_equip/artifact red",
		{Category: CategorySpecies}:         "10166 creature_species/",
		{Text: "100% potion"}:               "1031 stackable/waste",
		{Category: "avatar", Text: "hat"}:   "20001 avatar/hat",
		{Text: "10166"}:                     "",
		{Text: "%"}:                         "",
		{Text: `" OR 1=1 --`}:               "",
		{Text: `norm_name : "x" NEAR("a")`}: "",
		{Category: "avatar", Text: "10001"}: "",
	} {
		got := search(t, x, q)
		if want == "" {
			if len(got) != 0 {
				t.Errorf("%+v: unexpected %+v", q, got)
			}
			continue
		}
		if len(got) != 1 || fmt.Sprintf("%d %s/%s", got[0].ItemID, got[0].Category, got[0].SubCategory) != want {
			t.Errorf("%+v: got %+v, want %s", q, got, want)
		}
	}
	p1, total, err := x.Search(context.Background(), Query{Page: 1, PageSize: 3})
	p3, _, _ := x.Search(context.Background(), Query{Page: 3, PageSize: 3})
	if err != nil || total != 7 || len(p1) != 3 || len(p3) != 1 {
		t.Fatalf("pagination: %d %d %d %v", total, len(p1), len(p3), err)
	}
	found, err := x.Lookup(context.Background(), []int64{10001, 10001, 3037, 10166, 0, 99})
	if err != nil || len(found) != 2 || found[10001] != sword {
		t.Fatalf("%v %v", found, err)
	}
}

func TestReindexAppliesDifferences(t *testing.T) {
	x, path := newIndexer(t, pvftest.Sample().Bytes())
	run(t, x, false)
	if st := run(t, x, false); !st.Skipped || st.Total != 8 || st.Added+st.Updated+st.Removed != 0 {
		t.Fatalf("unchanged PVF: %+v", st)
	}
	if st := run(t, x, true); st.Skipped || st.Added+st.Updated+st.Removed != 0 {
		t.Fatalf("forced: %+v", st)
	}

	b := &pvftest.Builder{}
	b.Script("equipment/equipment.lst", 10001, "sword/test_sword.equ", 10002, `Sword\New.EQU`, 10003, "sword/missing.equ")
	b.Script("equipment/sword/test_sword.equ", pvftest.Label("[name]"), "Renamed blade", pvftest.Label("[equipment type]"), "[weapon]")
	b.Script("equipment/sword/new.equ", pvftest.Label("[rarity]"), 2)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	st := run(t, x, false)
	if st.Added != 1 || st.Updated != 1 || st.Removed != 7 || st.Total != 2 {
		t.Fatalf("%+v", st)
	}
	if got := search(t, x, Query{Text: "renamed"}); len(got) != 1 || got[0].ItemID != 10001 {
		t.Fatalf("%+v", got)
	}
	if got := search(t, x, Query{Text: "无影剑"}); len(got) != 0 {
		t.Fatalf("the full-text index still has the old name: %+v", got)
	}
	if got := search(t, x, Query{Text: "10002"}); len(got) != 1 || got[0].Name != "new" || got[0].SubCategory != "sword" {
		t.Fatalf("unnamed item: %+v", got)
	}

	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st := run(t, x, false); st.Status != StatusFailed || st.Error == "" || strings.Contains(st.Error, path) {
		t.Fatalf("%+v", st)
	}
	if got := search(t, x, Query{}); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	_ = os.Remove(path)
	if st := run(t, x, false); st.Status != StatusFailed || strings.Contains(st.Error, filepath.Dir(path)) {
		t.Fatalf("missing file: %+v", st)
	}
	y, err := NewIndexer(x.store, path)
	if err != nil || y.Status().Status != StatusFailed {
		t.Fatalf("%+v %v", y.Status(), err)
	}
	y.Close()
}

func TestDeploymentDuringIndexingIsQueued(t *testing.T) {
	x, _ := newIndexer(t, pvftest.Sample().Bytes())
	x.mu.Lock()
	x.status.Status = StatusRunning
	x.mu.Unlock()
	if _, started := x.Start(false, "manual"); started || x.pending != nil {
		t.Fatal("a manual start must join the running job")
	}
	if _, started := x.Start(false, "deploy"); started || x.pending == nil {
		t.Fatal("deployment lost")
	}
	x.run(request{false, "manual"}, Status{})
	if st := wait(t, x); st.Trigger != "deploy" || st.Status != StatusCompleted {
		t.Fatalf("%+v", st)
	}
}

func TestLegacyEncodings(t *testing.T) {
	han := strings.Repeat("這是無影劍的說明文字與裝備屬性，可以在地下城中使用。", 6)
	for name, c := range map[string]struct {
		enc        encoding.Encoding
		filler, in string
	}{
		"big5": {traditionalchinese.Big5, han, "神之怒擊短劍"},
		"gbk":  {simplifiedchinese.GBK, strings.Repeat("这是无影剑的说明文字与装备属性，可以在地下城中使用。", 6), "无影剑"},
		"kr":   {korean.EUCKR, strings.Repeat("이것은 무영검의 설명 문구입니다 던전에서 사용할 수 있습니다", 6), "무영검"},
	} {
		b := &pvftest.Builder{Encode: func(s string) []byte {
			out, err := c.enc.NewEncoder().Bytes([]byte(s))
			if err != nil {
				t.Fatal(err)
			}
			return out
		}}
		b.Script("equipment/equipment.lst", 1, "a.equ")
		b.Script("equipment/a.equ", pvftest.Label("[name]"), c.in, pvftest.Label("[explain]"), c.filler)
		data := b.Bytes()
		a, err := NewArchive(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		items, err := ReadItems(context.Background(), a, func(int, int) {})
		if err != nil || len(items) != 1 || items[0].Name != c.in {
			t.Errorf("%s: %+v %v", name, items, err)
		}
	}
	raw, _ := simplifiedchinese.GBK.NewEncoder().String("剑魂")
	if DecodeText([]byte(raw)) != "剑魂" || DecodeText([]byte("剑魂\x00")) != "剑魂" {
		t.Error("short strings")
	}
}

func TestDamagedArchives(t *testing.T) {
	good := pvftest.Sample().Bytes()
	read := func(data []byte) error {
		a, err := NewArchive(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		_, err = ReadItems(context.Background(), a, func(int, int) {})
		return err
	}
	if err := read(good); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 200; n++ {
		if err := read(good[:n]); !errors.Is(err, ErrFormat) {
			t.Fatalf("truncated to %d bytes: %v", n, err)
		}
	}
	for i := 0; i+4 <= len(good); i++ {
		for _, v := range []uint32{0, 0x7FFFFFFF, 0xFFFFFFFF} {
			bad := bytes.Clone(good)
			binary.LittleEndian.PutUint32(bad[i:], v)
			_ = read(bad)
		}
	}
}
