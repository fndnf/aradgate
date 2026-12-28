package gm

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
)

func compress(header []byte, data []byte) []byte {
	var b bytes.Buffer
	b.Write(header)
	w := zlib.NewWriter(&b)
	_, _ = w.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func uncompress(t *testing.T, blob []byte) []byte {
	t.Helper()
	b, err := DecodeBlob(blob)
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func randomSlots(n int) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	data := make([]byte, n*SlotSize)
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	return data
}

func TestBlobRoundTripIsByteExact(t *testing.T) {
	for _, slots := range []int{0, 1, 12, 56, 102, 152, 249} {
		data := randomSlots(slots)
		length := binary.LittleEndian.AppendUint32(nil, uint32(len(data)))
		for name, header := range map[string][]byte{"length": length, "constant": {4, 0, 0, 0}, "unusual": {1, 2, 3, 4}} {
			raw := compress(header, data)
			b, err := DecodeBlob(raw)
			if err != nil {
				t.Fatalf("%d slots, %s header: %v", slots, name, err)
			}
			if b.Changed() || !bytes.Equal(b.Encode(), raw) {
				t.Fatalf("%d slots, %s header: unchanged contents were rewritten", slots, name)
			}
			if slots == 0 {
				continue
			}
			b.Slots[0][60] ^= 0xFF
			once, err := DecodeBlob(b.Encode())
			if err != nil {
				t.Fatal(err)
			}
			once.Slots[0][60] ^= 0xFF
			enc := once.Encode()
			if !bytes.Equal(enc[:4], header) {
				t.Fatalf("%s header became %x", name, enc[:4])
			}
			if !bytes.Equal(uncompress(t, enc), data) {
				t.Fatalf("%d slots, %s header: contents changed", slots, name)
			}
		}
	}
}

func TestNewBlobHasLengthHeader(t *testing.T) {
	enc := NewBlob(12).Encode()
	if !bytes.Equal(enc[:4], []byte{0xDC, 0x02, 0, 0}) || !bytes.Equal(uncompress(t, enc), make([]byte, 732)) {
		t.Fatalf("%x", enc)
	}
}

func TestDecodeBlobRejectsDamage(t *testing.T) {
	good := compress([]byte{122, 0, 0, 0}, randomSlots(2))
	flipped := bytes.Clone(good)
	flipped[len(flipped)-1] ^= 1
	for name, raw := range map[string][]byte{
		"empty": {}, "header only": good[:4], "truncated": good[:len(good)-6], "checksum": flipped,
		"partial slot": compress([]byte{4, 0, 0, 0}, make([]byte, 60)), "not zlib": []byte("\x04\x00\x00\x00plain text"),
		"zip bomb": compress([]byte{4, 0, 0, 0}, make([]byte, maxBlob+SlotSize)),
	} {
		if _, err := DecodeBlob(raw); !errors.Is(err, errBlob) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func p[T any](v T) *T { return &v }

func testItems(allowUnknown bool) *itemSet {
	k := &itemSet{items: map[int64]pvf.Item{}, indexed: true, allowUnknown: allowUnknown}
	for _, it := range []pvf.Item{
		{ItemID: 10001, Category: pvf.CategoryEquipment}, {ItemID: 20001, Category: pvf.CategoryAvatar},
		{ItemID: 3037, Category: pvf.CategoryStackable, SubCategory: "material"}, {ItemID: 1031, Category: pvf.CategoryStackable, SubCategory: "waste"},
		{ItemID: 5000, Category: pvf.CategoryStackable, SubCategory: "booster"}, {ItemID: 30003, Category: pvf.CategoryCreatureEquip},
	} {
		k.items[it.ItemID] = it
	}
	return k
}

func TestEditChangesOnlyNamedFields(t *testing.T) {
	var old Slot
	copy(old[:], randomSlots(1))
	old[offType], old[offAmpOption] = ItemEquipment, 1
	fields := []struct {
		name string
		edit BagEdit
		at   int
		want []byte
	}{
		{"seal", BagEdit{SealFlag: p(false)}, 0, []byte{0}},
		{"upgrade", BagEdit{Upgrade: p(int64(13))}, 6, []byte{13}},
		{"grade", BagEdit{Grade: p(int64(0x01020304))}, 7, []byte{4, 3, 2, 1}},
		{"endurance", BagEdit{Endurance: p(int64(0x0102))}, 11, []byte{2, 1}},
		{"enchant", BagEdit{EnchantCardID: p(int64(0x0A0B0C0D))}, 13, []byte{0xD, 0xC, 0xB, 0xA}},
		{"amplify option", BagEdit{AmplifyOption: p(int64(3))}, 17, []byte{3}},
		{"amplify value", BagEdit{AmplifyValue: p(int64(300))}, 18, []byte{0x2C, 1}},
		{"aura", BagEdit{OtherworldAura: p(int64(5))}, 31, []byte{5, 0}},
		{"magic seal", BagEdit{MagicSeal: p("0102030405060708090a0b0c0d0e")}, 37, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}},
		{"forge", BagEdit{SeperateUpgrade: p(int64(7))}, 51, []byte{7}},
	}
	for _, f := range fields {
		want := old
		copy(want[f.at:], f.want)
		got, err := f.edit.apply(old, testItems(false))
		if err != nil || got != want {
			t.Errorf("%s: %v\n got %x\nwant %x", f.name, err, got, want)
		}
	}
	v := old.view(3)
	same := BagEdit{
		Slot: p(3), ItemID: &v.ItemID, ItemType: p(int64(v.ItemType)), Count: &v.Count, Grade: &v.Grade, Upgrade: p(int64(v.Upgrade)),
		AmplifyOption: p(int64(v.AmplifyOption)), AmplifyValue: p(int64(v.AmplifyValue)), SeperateUpgrade: p(int64(v.SeperateUpgrade)),
		Endurance: p(int64(v.Endurance)), EnchantCardID: p(int64(v.EnchantCardID)), SealFlag: &v.SealFlag, RawHex: &v.RawHex, MagicSeal: &v.MagicSeal,
	}
	if got, err := same.apply(old, testItems(false)); err != nil || got != old {
		t.Errorf("unchanged edit: %v\n got %x\nwant %x", err, got, old)
	}
	if got, err := (&BagEdit{RawHex: p(old.Hex()), Upgrade: p(int64(1))}).apply(Slot{}, testItems(true)); err != nil || got[60] != old[60] || got[6] != 1 {
		t.Errorf("raw_hex base: %v %x", err, got)
	}
}

func TestEditItems(t *testing.T) {
	sword := Slot{0: 1, offType: ItemEquipment, offItemID: 9, offUpgrade: 12, 25: 0xAA}
	sword.putU32(offItemID, 9)
	for _, c := range []struct {
		name string
		edit BagEdit
		code string
		want Slot
	}{
		{"empty", BagEdit{ItemID: p(int64(0)), Count: p(int64(0))}, "", Slot{}},
		{"stack", BagEdit{ItemID: p(int64(3037)), Count: p(int64(258))}, "", Slot{1: 3, 2: 0xDD, 3: 0x0B, 7: 2, 8: 1}},
		{"stack without a count", BagEdit{ItemID: p(int64(1031))}, "", Slot{1: 2, 2: 7, 3: 4, 7: 1}},
		{"stale type", BagEdit{ItemID: p(int64(3037)), ItemType: p(int64(1))}, "", Slot{1: 3, 2: 0xDD, 3: 0x0B, 7: 1}},
		{"creature equipment", BagEdit{ItemID: p(int64(30003))}, "", Slot{1: 10, 2: 0x33, 3: 0x75}},
		{"avatar", BagEdit{ItemID: p(int64(20001))}, "WRONG_CONTAINER", Slot{}},
		{"unknown item", BagEdit{ItemID: p(int64(4))}, "UNKNOWN_ITEM", Slot{}},
		{"unknown item in raw_hex", BagEdit{RawHex: p("00010400" + strings.Repeat("00", 57))}, "UNKNOWN_ITEM", Slot{}},
		{"unknown type", BagEdit{ItemID: p(int64(5000))}, "ITEM_TYPE_REQUIRED", Slot{}},
		{"short raw_hex", BagEdit{RawHex: p("0001")}, "INVALID_REQUEST", Slot{}},
		{"range", BagEdit{Upgrade: p(int64(32))}, "INVALID_REQUEST", Slot{}},
		{"negative", BagEdit{Endurance: p(int64(-1))}, "INVALID_REQUEST", Slot{}},
		{"stack of zero", BagEdit{ItemID: p(int64(3037)), Count: p(int64(-1))}, "INVALID_REQUEST", Slot{}},
	} {
		got, err := c.edit.apply(sword, testItems(false))
		if c.code != "" {
			if apperr.Code(err) != c.code || err == nil {
				t.Errorf("%s: %v, want %s", c.name, err, c.code)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%s: %v\n got %x\nwant %x", c.name, err, got, c.want)
		}
	}
	if _, err := (&BagEdit{Upgrade: p(int64(3))}).apply(Slot{}, testItems(false)); err == nil {
		t.Error("an attribute was set on an empty slot")
	}
}

func TestBundleChecksum(t *testing.T) {
	slot := Slot{1: 3, 2: 0xDD, 3: 0x0B, 7: 5}
	b := &Bundle{Schema: BundleSchema, Character: BundleCharacter{CharacNo: 1, Name: "剑<&>圣"}, Containers: map[string]*BundleContainer{
		"cargo":   {SlotCount: 4, Items: []BundleItem{{Slot: 1, ItemID: 3037, ItemName: "无色", RawHex: slot.Hex()}}},
		"avatars": {Rows: []map[string]any{{"ui_id": 1, "it_id": 2, "slot": 0, "jewel_socket": map[string]any{"hex": "00ff"}}}},
	}}
	if err := b.seal(); err != nil {
		t.Fatal(err)
	}
	encode := func(b *Bundle) []byte {
		raw, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	raw := encode(b)
	if _, err := ParseBundle(raw); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"count": {`"count": 0`, `"count": 9`}, "name": {"剑", "刀"}, "row": {`"it_id": 2`, `"it_id": 3`}, "raw": {`"00ff"`, `"00fe"`},
	} {
		changed := bytes.Replace(raw, []byte(change[0]), []byte(change[1]), 1)
		if _, err := ParseBundle(changed); bytes.Equal(changed, raw) || apperr.Code(err) != "CHECKSUM_MISMATCH" {
			t.Errorf("changed %s: %v", name, err)
		}
	}
	for name, change := range map[string]func(b *Bundle){
		"schema":         func(b *Bundle) { b.Schema = "aradgate.bag.v2" },
		"no containers":  func(b *Bundle) { b.Containers = nil },
		"container name": func(b *Bundle) { b.Containers["bank"] = &BundleContainer{} },
		"kind":           func(b *Bundle) { b.Containers["creatures"] = &BundleContainer{SlotCount: 3} },
		"slot range":     func(b *Bundle) { b.Containers["cargo"].Items[0].Slot = 4 },
		"item id":        func(b *Bundle) { b.Containers["cargo"].Items[0].ItemID = 1 },
		"raw_hex":        func(b *Bundle) { b.Containers["cargo"].Items[0].RawHex = hex.EncodeToString(make([]byte, 60)) },
		"twice": func(b *Bundle) {
			b.Containers["cargo"].Items = append(b.Containers["cargo"].Items, b.Containers["cargo"].Items[0])
		},
	} {
		c, err := ParseBundle(raw)
		if err != nil {
			t.Fatal(err)
		}
		change(c)
		_ = c.seal()
		if _, err := ParseBundle(encode(c)); apperr.Code(err) != "INVALID_BUNDLE" {
			t.Errorf("invalid %s: %v", name, err)
		}
	}
}

func TestNamesAndTemplates(t *testing.T) {
	for name, ok := range map[string]bool{
		"剑圣": true, "Player_1": true, "ÀÉ한글": true, "": false, "a b": false, "a\x00b": false, "a'b": false, "a%b": false, "a\\b": false,
		"六个中文字符": true, "七个中文字符啊": false, "abcdefghijklmnopqrstu": false, "a\u200bb": false, "😀": false, "a\xffb": false,
	} {
		if err := checkName(name); (err == nil) != ok {
			t.Errorf("%q: %v", name, err)
		}
	}
	merged, raised := mergeDungeons("1|3, 2|1,9999|2,broken")
	if !strings.HasPrefix(merged, "1|3,2|3,3|3,") || !strings.Contains(merged, ",9999|2,") || strings.Contains(merged, "broken") {
		t.Errorf("merged %s", merged)
	}
	if again, n := mergeDungeons(merged); again != merged || n != 0 || raised == 0 {
		t.Errorf("merging twice raised %d", n)
	}
	if got := truncate("活动奖励发放，请查收", maxTitleBytes); got != "活动奖励发放" {
		t.Errorf("%q", got)
	}
	for _, c := range []struct {
		job, grow int64
		want      string
	}{{0, 0, "鬼剑士"}, {0, 1, "剑魂"}, {1, 34, "散打·二次觉醒"}, {9, 16, "黑暗武士·一次觉醒"}, {42, 0, ""}} {
		if got := jobName(c.job, c.grow); got != c.want {
			t.Errorf("job %d/%d: %q", c.job, c.grow, got)
		}
	}
}

func TestAttachmentRows(t *testing.T) {
	for _, c := range []struct {
		name string
		a    Attachment
		code string
		rows int
		info int64
	}{
		{"stack", Attachment{Kind: "basic", ItemID: 3037, Count: p(int64(50))}, "", 1, 50},
		{"equipment", Attachment{Kind: "basic", ItemID: 10001, Count: p(int64(3)), Upgrade: 10, Grade: 7}, "", 3, 7},
		{"default grade", Attachment{Kind: "basic", ItemID: 10001}, "", 1, 1},
		{"gold", Attachment{Kind: "gold_only", Gold: 5}, "", 1, 0},
		{"no gold", Attachment{Kind: "gold_only"}, "INVALID_REQUEST", 0, 0},
		{"avatar as basic", Attachment{Kind: "basic", ItemID: 20001}, "KIND_MISMATCH", 0, 0},
		{"equipment as avatar", Attachment{Kind: "avatar", ItemID: 10001}, "KIND_MISMATCH", 0, 0},
		{"unknown", Attachment{Kind: "basic", ItemID: 1}, "UNKNOWN_ITEM", 0, 0},
		{"upgraded stack", Attachment{Kind: "basic", ItemID: 3037, Upgrade: 1}, "INVALID_REQUEST", 0, 0},
		{"no count", Attachment{Kind: "basic", ItemID: 3037, Count: p(int64(0))}, "INVALID_REQUEST", 0, 0},
		{"too many", Attachment{Kind: "avatar", ItemID: 20001, Count: p(int64(101))}, "INVALID_REQUEST", 0, 0},
		{"kind", Attachment{Kind: "x", ItemID: 1}, "INVALID_REQUEST", 0, 0},
	} {
		rows, _, _, err := c.a.rows(testItems(false))
		if c.code != "" {
			if err == nil || apperr.Code(err) != c.code {
				t.Errorf("%s: %v, want %s", c.name, err, c.code)
			}
		} else if err != nil || len(rows) != c.rows || rows[0].addInfo != c.info {
			t.Errorf("%s: %v %+v", c.name, err, rows)
		}
	}
}
