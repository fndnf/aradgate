package gm

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
)

const (
	containerEquip         = "equip"
	containerInventory     = "inventory"
	containerCreatureEquip = "creature_equip"
	containerCargo         = "cargo"
	containerAccountCargo  = "account_cargo"
	containerCreatures     = "creatures"
	containerAvatars       = "avatars"
)

var Containers = []string{containerEquip, containerInventory, containerCreatureEquip, containerCargo, containerAccountCargo, containerCreatures, containerAvatars}

type blobContainer struct {
	name, table, column, key string
	perAccount               bool
	slots                    int
}

var blobContainers = map[string]*blobContainer{
	containerEquip:         {containerEquip, "taiwan_cain_2nd.inventory", "equipslot", "charac_no", false, 12},
	containerInventory:     {containerInventory, "taiwan_cain_2nd.inventory", "inventory", "charac_no", false, 249},
	containerCreatureEquip: {containerCreatureEquip, "taiwan_cain_2nd.inventory", "creature", "charac_no", false, 102},
	containerCargo:         {containerCargo, "taiwan_cain_2nd.charac_inven_expand", "cargo", "charac_no", false, 152},
	containerAccountCargo:  {containerAccountCargo, "taiwan_cain.account_cargo", "cargo", "m_id", true, 56},
}

type rowContainer struct {
	name, table     string
	notEquippedCond string
	extraColumns    string
	category        string
}

// The game marks owned rows with stat = 0; other rows are attached to unclaimed mail
// (avatars 2, creatures 1) or deleted.
var rowContainers = map[string]*rowContainer{
	containerCreatures: {containerCreatures, "taiwan_cain_2nd.creature_items", fmt.Sprintf("slot <> %d", equippedCreatureSlot),
		"CAST(name AS BINARY), stomach, creature_type", pvf.CategoryCreature},
	containerAvatars: {containerAvatars, "taiwan_cain_2nd.user_items", fmt.Sprintf("slot > %d", lastEquippedAvatarSlot),
		"NULL, NULL, NULL", pvf.CategoryAvatar},
}

var (
	errContainer = apperr.NotFound("no such container; use one of " + strings.Join(Containers, ", "))
	errChanged   = apperr.New(409, "CONTAINER_CHANGED", "the container was changed by the game in the meantime; load it again")
)

type blobBox struct {
	def    *blobContainer
	key    int64
	raw    []byte
	exists bool
	blob   *Blob
}

func (s *Service) loadBlob(ctx context.Context, def *blobContainer, c *Character) (*blobBox, error) {
	b := &blobBox{def: def, key: c.CharacNo}
	if def.perAccount {
		b.key = c.UID
	}
	err := s.db.QueryRowContext(ctx, "SELECT "+def.column+" FROM "+def.table+" WHERE "+def.key+" = ?", b.key).Scan(&b.raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	b.exists = err == nil
	if len(b.raw) == 0 {
		b.blob = NewBlob(def.slots)
		return b, nil
	}
	if b.blob, err = DecodeBlob(b.raw); err != nil {
		return nil, apperr.New(422, "CONTAINER_DAMAGED", fmt.Sprintf("container %s cannot be decoded: %v", def.name, err))
	}
	return b, nil
}

func (b *blobBox) checkWritable() error {
	if b.exists {
		return nil
	}
	return apperr.New(409, "CONTAINER_MISSING", "container "+b.def.name+" has not been created by the game yet")
}

func (b *blobBox) changed() bool {
	return b.blob.Changed() && (len(b.raw) > 0 || slices.ContainsFunc(b.blob.Slots, func(s Slot) bool { return s != Slot{} }))
}

func (s *Service) saveBlob(ctx context.Context, b *blobBox) error {
	if err := b.checkWritable(); err != nil {
		return err
	}
	if !b.changed() {
		return nil
	}
	// MySQL may apply character set conversion to a blob parameter; its digest is immune.
	sum := md5.Sum(b.raw)
	n, err := s.exec(ctx, "UPDATE "+b.def.table+" SET "+b.def.column+" = ? WHERE "+b.def.key+" = ? AND MD5(COALESCE("+b.def.column+", '')) = ?",
		b.blob.Encode(), b.key, hex.EncodeToString(sum[:]))
	if err != nil {
		return err
	}
	if n == 0 {
		return errChanged
	}
	return nil
}

type BagItem struct {
	Slot            int    `json:"slot"`
	UIID            int64  `json:"ui_id,omitempty"`
	ItemID          int64  `json:"item_id"`
	ItemName        string `json:"item_name"`
	ItemRarity      *int64 `json:"item_rarity,omitempty"`
	ItemType        uint8  `json:"item_type"`
	Count           int64  `json:"count"`
	Grade           int64  `json:"grade"`
	Upgrade         uint8  `json:"upgrade"`
	AmplifyOption   uint8  `json:"amplify_option"`
	AmplifyValue    uint16 `json:"amplify_value"`
	SeperateUpgrade uint8  `json:"seperate_upgrade"`
	Endurance       uint16 `json:"endurance"`
	EnchantCardID   uint32 `json:"enchant_card_id"`
	OtherworldAura  uint16 `json:"otherworld_aura"`
	MagicSeal       string `json:"magic_seal,omitempty"`
	SealFlag        bool   `json:"seal_flag"`
	RawHex          string `json:"raw_hex,omitempty"`

	Equipped     *bool      `json:"equipped,omitempty"`
	ExpireAt     *timestamp `json:"expire_at,omitempty"`
	Name         string     `json:"creature_name,omitempty"`
	Stomach      *int64     `json:"stomach,omitempty"`
	CreatureType *int64     `json:"creature_type,omitempty"`
}

func isStackable(itemType uint8) bool {
	return itemType != ItemEquipment && itemType != ItemCreatureEquip
}

func (s *Slot) view(slot int) BagItem {
	it := BagItem{
		Slot: slot, ItemID: int64(s.ItemID()), ItemType: s.Type(), Count: 1, Upgrade: s[offUpgrade],
		AmplifyOption: s[offAmpOption], AmplifyValue: s.u16(offAmpValue), SeperateUpgrade: s[offSeperate],
		Endurance: s.u16(offEndurance), EnchantCardID: s.u32(offEnchant), OtherworldAura: s.u16(offAura),
		SealFlag: s[offSeal] != 0, RawHex: s.Hex(),
	}
	if isStackable(it.ItemType) {
		it.Count = int64(s.u32(offCountOrGrade))
	} else {
		it.Grade = int64(s.u32(offCountOrGrade))
	}
	if seal := s[offMagicSeal : offMagicSeal+magicSealSize]; slices.ContainsFunc(seal, func(b byte) bool { return b != 0 }) {
		it.MagicSeal = hex.EncodeToString(seal)
	}
	return it
}

type Bag struct {
	Container string    `json:"container"`
	Character Character `json:"character"`
	Capacity  int       `json:"capacity"`
	Items     []BagItem `json:"items"`
}

func (s *Service) Bag(ctx context.Context, cid int64, container string) (*Bag, error) {
	if !slices.Contains(Containers, container) {
		return nil, errContainer
	}
	ctx, cancel := readCtx(ctx)
	defer cancel()
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	return s.bag(ctx, c, container)
}

func (s *Service) bag(ctx context.Context, c *Character, container string) (*Bag, error) {
	bag := &Bag{Container: container, Character: *c, Items: []BagItem{}}
	if def := blobContainers[container]; def != nil {
		box, err := s.loadBlob(ctx, def, c)
		if err != nil {
			return nil, err
		}
		bag.Capacity = len(box.blob.Slots)
		for i := range box.blob.Slots {
			if slot := &box.blob.Slots[i]; !slot.Empty() {
				bag.Items = append(bag.Items, slot.view(i))
			}
		}
	} else {
		t := rowContainers[container]
		err := s.rows(ctx, func(r *sql.Rows) error {
			it := BagItem{Count: 1, Equipped: new(bool), ExpireAt: new(timestamp)}
			var name []byte
			err := r.Scan(&it.UIID, &it.Slot, &it.ItemID, it.ExpireAt, it.Equipped, &name, &it.Stomach, &it.CreatureType)
			it.Name = pvf.DecodeText(name)
			bag.Items = append(bag.Items, it)
			return err
		}, "SELECT ui_id, slot, it_id, CAST(expire_date AS CHAR), NOT ("+t.notEquippedCond+"), "+t.extraColumns+" FROM "+t.table+
			" WHERE charac_no = ? AND stat = 0 ORDER BY slot, ui_id", c.CharacNo)
		if err != nil {
			return nil, err
		}
	}
	return bag, s.nameItems(ctx, bag.Items)
}

func (s *Service) nameItems(ctx context.Context, items []BagItem) error {
	ids := make([]int64, len(items))
	for i := range items {
		ids[i] = items[i].ItemID
	}
	known, err := s.items.Lookup(ctx, ids)
	if err != nil {
		return err
	}
	for i := range items {
		if it, ok := known[items[i].ItemID]; ok {
			items[i].ItemName = it.Name
			r := it.Rarity
			items[i].ItemRarity = &r
		}
	}
	return nil
}

type BagEdit struct {
	Slot            *int    `json:"slot"`
	UIID            *int64  `json:"ui_id"`
	ItemID          *int64  `json:"item_id"`
	ItemType        *int64  `json:"item_type"`
	Count           *int64  `json:"count"`
	Grade           *int64  `json:"grade"`
	Upgrade         *int64  `json:"upgrade"`
	AmplifyOption   *int64  `json:"amplify_option"`
	AmplifyValue    *int64  `json:"amplify_value"`
	SeperateUpgrade *int64  `json:"seperate_upgrade"`
	Endurance       *int64  `json:"endurance"`
	EnchantCardID   *int64  `json:"enchant_card_id"`
	OtherworldAura  *int64  `json:"otherworld_aura"`
	MagicSeal       *string `json:"magic_seal"`
	SealFlag        *bool   `json:"seal_flag"`
	RawHex          *string `json:"raw_hex"`
	ExpireAt        *string `json:"expire_at"`
	Stomach         *int64  `json:"stomach"`
}

type BagUpdate struct {
	Items             []BagEdit `json:"items"`
	DeleteSlots       []int     `json:"delete_slots"`
	ForceOnline       bool      `json:"force_online"`
	DryRun            bool      `json:"dry_run"`
	AllowUnknownItems bool      `json:"allow_unknown_items"`
}

type BagResult struct {
	Container string    `json:"container"`
	Character Character `json:"character"`
	*Outcome
}

const maxBagEdits = 1000

func (s *Service) UpdateBag(ctx context.Context, cid int64, container string, req BagUpdate) (*BagResult, error) {
	def, table := blobContainers[container], rowContainers[container]
	if def == nil && table == nil {
		return nil, errContainer
	}
	for _, slot := range req.DeleteSlots {
		req.Items = append(req.Items, BagEdit{Slot: &slot, ItemID: new(int64)})
	}
	if len(req.Items) == 0 || len(req.Items) > maxBagEdits {
		return nil, apperr.BadRequest(fmt.Sprintf("items must list 1 to %d slots", maxBagEdits))
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	res := &BagResult{Container: container, Character: *c}
	if res.Outcome, err = s.guard(ctx, c, Guard{req.ForceOnline, req.DryRun}); err != nil {
		return res, err
	}
	known, err := s.lookupEdits(ctx, req.Items)
	if err != nil {
		return res, err
	}
	known.allowUnknown = req.AllowUnknownItems
	var write func() error
	if def != nil {
		write, err = s.editBlob(ctx, c, def, req.Items, known, res.Outcome)
	} else {
		write, err = s.editRows(ctx, c, table, req.Items, known, res.Outcome)
	}
	if err != nil || req.DryRun {
		return res, err
	}
	return res, write()
}

type itemSet struct {
	items        map[int64]pvf.Item
	indexed      bool
	allowUnknown bool
}

func (s *Service) lookupItems(ctx context.Context, ids []int64) (*itemSet, error) {
	empty, err := s.items.Empty(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.items.Lookup(ctx, ids)
	return &itemSet{items: items, indexed: !empty}, err
}

func (s *Service) lookupEdits(ctx context.Context, edits []BagEdit) (*itemSet, error) {
	var ids []int64
	for _, e := range edits {
		if e.ItemID != nil {
			ids = append(ids, *e.ItemID)
		}
		if e.RawHex != nil {
			if slot, err := ParseSlot(*e.RawHex); err == nil {
				ids = append(ids, int64(slot.ItemID()))
			}
		}
	}
	return s.lookupItems(ctx, ids)
}

func (k *itemSet) check(id int64) (it pvf.Item, known bool, err error) {
	it, known = k.items[id]
	if !known && k.indexed && !k.allowUnknown {
		return it, false, apperr.New(400, "UNKNOWN_ITEM", fmt.Sprintf("item %d is not in the server's PVF and would crash the client", id)).
			With(map[string]any{"item_id": id})
	}
	return it, known, nil
}

const indexHint = "the item index is empty, so item IDs could not be checked; index the PVF first"

type slotChange struct {
	Slot   int    `json:"slot"`
	ItemID int64  `json:"item_id"`
	RawHex string `json:"raw_hex"`
}

func (s *Service) editBlob(ctx context.Context, c *Character, def *blobContainer, edits []BagEdit, known *itemSet, out *Outcome) (func() error, error) {
	box, err := s.loadBlob(ctx, def, c)
	if err != nil {
		return nil, err
	}
	if err := box.checkWritable(); err != nil {
		return nil, err
	}
	seen := map[int]bool{}
	before, after := []slotChange{}, []slotChange{}
	for i, e := range edits {
		fail := func(err error) error { return atItem(err, i) }
		if e.Slot == nil {
			return nil, fail(apperr.BadRequest("slot is required"))
		}
		n := *e.Slot
		if n < 0 || n >= len(box.blob.Slots) {
			return nil, fail(apperr.BadRequest(fmt.Sprintf("slot must be between 0 and %d", len(box.blob.Slots)-1)))
		}
		if seen[n] {
			return nil, fail(apperr.BadRequest(fmt.Sprintf("slot %d is listed twice", n)))
		}
		seen[n] = true
		old := box.blob.Slots[n]
		edited, err := e.apply(old, known)
		if err != nil {
			return nil, fail(err)
		}
		if edited == old {
			continue
		}
		box.blob.Slots[n] = edited
		before = append(before, slotChange{n, int64(old.ItemID()), old.Hex()})
		after = append(after, slotChange{n, int64(edited.ItemID()), edited.Hex()})
	}
	if !known.indexed {
		out.warn(indexHint)
	}
	out.Affected = len(after)
	out.Before, out.After = map[string]any{"slots": before}, map[string]any{"slots": after}
	return func() error { return s.saveBlob(ctx, box) }, nil
}

func atItem(err error, i int) error {
	var e *apperr.Error
	if !errors.As(err, &e) {
		return err
	}
	c := *e
	c.Message = fmt.Sprintf("item %d: %s", i+1, e.Message)
	return &c
}

func (e *BagEdit) apply(old Slot, known *itemSet) (Slot, error) {
	if e.ItemID != nil && *e.ItemID == 0 {
		return Slot{}, nil
	}
	s := old
	if e.RawHex != nil && *e.RawHex != "" {
		var err error
		if s, err = ParseSlot(*e.RawHex); err != nil {
			return s, apperr.BadRequest(err.Error())
		}
	}
	if e.ItemID != nil {
		if err := inRange("item_id", *e.ItemID, 1, 1<<32-1); err != nil {
			return s, err
		}
		if uint32(*e.ItemID) != s.ItemID() {
			oldType := s.Type()
			s = Slot{}
			s.putU32(offItemID, uint32(*e.ItemID))
			item, ok, err := known.check(*e.ItemID)
			if err != nil {
				return s, err
			}
			t, err := slotType(item, ok, e.ItemType, oldType)
			if err != nil {
				return s, err
			}
			s[offType] = t
		} else if err := e.setType(&s); err != nil {
			return s, err
		}
	} else if err := e.setType(&s); err != nil {
		return s, err
	}
	if s.Empty() {
		return s, apperr.BadRequest("the slot is empty: item_id is required")
	}
	if s.ItemID() != old.ItemID() {
		if _, _, err := known.check(int64(s.ItemID())); err != nil {
			return s, err
		}
	}
	for _, f := range []struct {
		name      string
		v         *int64
		at, size  int
		low, high int64
	}{
		{"upgrade", e.Upgrade, offUpgrade, 1, 0, 31},
		{"endurance", e.Endurance, offEndurance, 2, 0, 1<<16 - 1},
		{"enchant_card_id", e.EnchantCardID, offEnchant, 4, 0, 1<<32 - 1},
		{"amplify_option", e.AmplifyOption, offAmpOption, 1, 0, 4},
		{"amplify_value", e.AmplifyValue, offAmpValue, 2, 0, 1<<16 - 1},
		{"otherworld_aura", e.OtherworldAura, offAura, 2, 0, 1<<16 - 1},
		{"seperate_upgrade", e.SeperateUpgrade, offSeperate, 1, 0, 31},
	} {
		if f.v == nil {
			continue
		}
		var old int64
		switch f.size {
		case 1:
			old = int64(s[f.at])
		case 2:
			old = int64(s.u16(f.at))
		case 4:
			old = int64(s.u32(f.at))
		}
		if *f.v == old {
			continue
		}
		if err := inRange(f.name, *f.v, f.low, f.high); err != nil {
			return s, err
		}
		switch f.size {
		case 1:
			s[f.at] = uint8(*f.v)
		case 2:
			s.putU16(f.at, uint16(*f.v))
		case 4:
			s.putU32(f.at, uint32(*f.v))
		}
	}
	name, v := "count", e.Count
	low := int64(1)
	if !isStackable(s.Type()) {
		name, v, low = "grade", e.Grade, 0
	} else if e.Grade != nil && *e.Grade != 0 {
		return s, apperr.BadRequest("only equipment has a grade")
	}
	if v != nil && *v != int64(s.u32(offCountOrGrade)) {
		if err := inRange(name, *v, low, 1<<31-1); err != nil {
			return s, err
		}
		s.putU32(offCountOrGrade, uint32(*v))
	}
	if isStackable(s.Type()) && s.u32(offCountOrGrade) == 0 && s != old {
		s.putU32(offCountOrGrade, 1)
	}
	if e.SealFlag != nil && *e.SealFlag != (s[offSeal] != 0) {
		s[offSeal] = 0
		if *e.SealFlag {
			s[offSeal] = 1
		}
	}
	if e.MagicSeal != nil {
		seal := make([]byte, magicSealSize)
		if *e.MagicSeal != "" {
			b, err := hex.DecodeString(*e.MagicSeal)
			if err != nil || len(b) != magicSealSize {
				return s, apperr.BadRequest(fmt.Sprintf("magic_seal must be %d hexadecimal bytes", magicSealSize))
			}
			seal = b
		}
		copy(s[offMagicSeal:], seal)
	}
	return s, nil
}

func (e *BagEdit) setType(s *Slot) error {
	if e.ItemType == nil || *e.ItemType == int64(s.Type()) {
		return nil
	}
	if err := inRange("item_type", *e.ItemType, 1, 10); err != nil {
		return err
	}
	s[offType] = uint8(*e.ItemType)
	return nil
}

func slotType(item pvf.Item, known bool, requested *int64, old uint8) (uint8, error) {
	var t uint8
	if known {
		switch item.Category {
		case pvf.CategoryEquipment:
			t = ItemEquipment
		case pvf.CategoryCreatureEquip:
			t = ItemCreatureEquip
		case pvf.CategoryStackable:
			switch sub := item.SubCategory; {
			case sub == "waste":
				t = ItemConsumable
			case sub == "material":
				t = ItemMaterial
			case strings.HasPrefix(sub, "quest"):
				t = ItemQuest
			}
		default:
			return 0, apperr.New(400, "WRONG_CONTAINER", fmt.Sprintf("item %d is of category %q and cannot be placed here; send it by mail", item.ItemID, item.Category))
		}
	}
	if requested != nil && (t == 0 || *requested != int64(old)) {
		return uint8(*requested), inRange("item_type", *requested, 1, 10)
	}
	if t == 0 {
		return 0, apperr.New(400, "ITEM_TYPE_REQUIRED", "the type of this item is unknown; pass item_type (1 equipment, 2 consumable, 3 material, 4 quest item, 10 creature equipment)")
	}
	return t, nil
}

type rowChange struct {
	UIID   int64  `json:"ui_id"`
	Slot   int    `json:"slot"`
	ItemID int64  `json:"item_id"`
	Expire string `json:"expire_at,omitempty"`
}

func (s *Service) editRows(ctx context.Context, c *Character, t *rowContainer, edits []BagEdit, known *itemSet, out *Outcome) (func() error, error) {
	bag, err := s.bag(ctx, c, t.name)
	if err != nil {
		return nil, err
	}
	rows := map[int64]*BagItem{}
	for i := range bag.Items {
		rows[bag.Items[i].UIID] = &bag.Items[i]
	}
	type stmt struct {
		sql  string
		args []any
	}
	var stmts []stmt
	seen := map[int64]bool{}
	before, after := []rowChange{}, []rowChange{}
	for i, e := range edits {
		fail := func(msg string) error { return atItem(apperr.BadRequest(msg), i) }
		if e.UIID == nil {
			return nil, fail("ui_id is required in this container; new items are sent by mail")
		}
		row := rows[*e.UIID]
		if row == nil {
			return nil, atItem(apperr.NotFound(fmt.Sprintf("the character has no item with ui_id %d", *e.UIID)), i)
		}
		if seen[row.UIID] {
			return nil, fail(fmt.Sprintf("ui_id %d is listed twice", row.UIID))
		}
		seen[row.UIID] = true
		if e.Slot != nil && *e.Slot != row.Slot {
			return nil, fail("items of this container cannot be moved")
		}
		old := rowChange{row.UIID, row.Slot, row.ItemID, row.ExpireAt.String}
		if e.ItemID != nil && *e.ItemID == 0 {
			stmts = append(stmts, stmt{"DELETE FROM " + t.table + " WHERE ui_id = ? AND charac_no = ? AND stat = 0", []any{row.UIID, c.CharacNo}})
			before, after = append(before, old), append(after, rowChange{UIID: row.UIID, Slot: row.Slot})
			continue
		}
		changed := old
		var set []string
		var args []any
		if e.ItemID != nil && *e.ItemID != row.ItemID {
			if err := inRange("item_id", *e.ItemID, 1, 1<<31-1); err != nil {
				return nil, atItem(err, i)
			}
			item, ok, err := known.check(*e.ItemID)
			if err != nil {
				return nil, atItem(err, i)
			}
			if ok && item.Category != t.category {
				return nil, atItem(apperr.New(400, "WRONG_CONTAINER", fmt.Sprintf("item %d is of category %q, not %q", item.ItemID, item.Category, t.category)), i)
			}
			set, args = append(set, "it_id = ?"), append(args, *e.ItemID)
			changed.ItemID = *e.ItemID
		}
		if e.ExpireAt != nil && *e.ExpireAt != row.ExpireAt.String {
			if !datetimePattern.MatchString(*e.ExpireAt) {
				return nil, fail(`expire_at must look like "2030-01-31 23:59:59"`)
			}
			set, args = append(set, "expire_date = ?"), append(args, *e.ExpireAt)
			changed.Expire = *e.ExpireAt
		}
		if e.Stomach != nil && row.Stomach != nil && *e.Stomach != *row.Stomach {
			if err := inRange("stomach", *e.Stomach, 0, 100); err != nil {
				return nil, atItem(err, i)
			}
			set, args = append(set, "stomach = ?"), append(args, *e.Stomach)
		}
		if len(set) == 0 {
			continue
		}
		stmts = append(stmts, stmt{"UPDATE " + t.table + " SET " + strings.Join(set, ", ") + " WHERE ui_id = ? AND charac_no = ? AND stat = 0", append(args, row.UIID, c.CharacNo)})
		before, after = append(before, old), append(after, changed)
	}
	if !known.indexed {
		out.warn(indexHint)
	}
	out.Affected = len(stmts)
	out.Before, out.After = map[string]any{"rows": before}, map[string]any{"rows": after}
	return func() error {
		for done, st := range stmts {
			n, err := s.exec(ctx, st.sql, st.args...)
			if err == nil && n == 0 {
				err = errChanged
			}
			if err != nil {
				out.Affected = done
				return err
			}
		}
		return nil
	}, nil
}
