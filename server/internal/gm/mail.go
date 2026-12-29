package gm

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
)

const (
	postalTable   = "taiwan_cain_2nd.postal"
	letterTable   = "taiwan_cain_2nd.letter"
	avatarTable   = "taiwan_cain_2nd.user_items"
	creatureTable = "taiwan_cain_2nd.creature_items"

	maxTitleBytes         = 20
	maxLetterBytes        = 255
	maxAttachments        = 50
	maxPostalsPerReceiver = 100
	postalsPerLetter      = 10
	maxGold               = 2_000_000_000
	maxStack              = 1_000_000
	noTime                = "0000-00-00 00:00:00"

	kindBasic         = "basic"
	kindAvatar        = "avatar"
	kindCreature      = "creature"
	kindCreatureEquip = "creature_equip"
	kindGold          = "gold_only"
)

type Attachment struct {
	Kind            string `json:"kind"`
	ItemID          int64  `json:"item_id"`
	Count           *int64 `json:"count"`
	Upgrade         int64  `json:"upgrade"`
	AmplifyOption   int64  `json:"amplify_option"`
	AmplifyValue    int64  `json:"amplify_value"`
	SeperateUpgrade int64  `json:"seperate_upgrade"`
	Grade           int64  `json:"grade"`
	EnchantCardID   int64  `json:"enchant_card_id"`
	SealFlag        bool   `json:"seal_flag"`
	Gold            int64  `json:"gold"`
}

type Mail struct {
	Title             string       `json:"title"`
	Body              string       `json:"body"`
	Attachments       []Attachment `json:"attachments"`
	AllowUnknownItems bool         `json:"allow_unknown_items"`
}

type postalRow struct {
	kind                                   string
	itemID                                 int64
	addInfo                                int64
	upgrade, ampOption, ampValue, seperate int64
	enchant, gold                          int64
	sealed                                 bool
	egg                                    bool
}

type AttachmentInfo struct {
	Kind     string `json:"kind"`
	ItemID   int64  `json:"item_id"`
	ItemName string `json:"item_name"`
	Count    int64  `json:"count"`
	Gold     int64  `json:"gold"`
}

type parcel struct {
	title       string
	letter      string
	rows        []postalRow
	attachments []AttachmentInfo
	warnings    []string
}

func (s *Service) prepareMail(ctx context.Context, m Mail) (*parcel, error) {
	title, body := strings.TrimSpace(m.Title), strings.TrimSpace(m.Body)
	p := &parcel{title: title, letter: body, warnings: []string{}, attachments: []AttachmentInfo{}}
	switch {
	case title == "":
		return nil, apperr.BadRequest("a title is required")
	case !utf8.ValidString(title), !utf8.ValidString(body):
		return nil, apperr.BadRequest("title and body must be valid UTF-8")
	case strings.ContainsFunc(title+body, func(r rune) bool { return r > 0xFFFF }):
		return nil, apperr.BadRequest("title and body must not contain emoji: the game database cannot store them")
	case len(m.Attachments) == 0 || len(m.Attachments) > maxAttachments:
		return nil, apperr.BadRequest(fmt.Sprintf("a mail needs 1 to %d attachments", maxAttachments))
	}
	if len(title) > maxTitleBytes {
		p.title = truncate(title, maxTitleBytes)
		p.letter = strings.TrimSpace(title + "\n" + body)
		p.warnings = append(p.warnings, fmt.Sprintf("the title is shortened to %q (%d bytes); the full title is put into the text", p.title, maxTitleBytes))
	}
	if len(p.letter) > maxLetterBytes {
		return nil, apperr.BadRequest(fmt.Sprintf("the mail text has %d bytes, but the game stores only %d (about %d Chinese characters)", len(p.letter), maxLetterBytes, maxLetterBytes/3))
	}
	ids := make([]int64, len(m.Attachments))
	for i, a := range m.Attachments {
		ids[i] = a.ItemID
	}
	known, err := s.lookupItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	known.allowUnknown = m.AllowUnknownItems
	unchecked := false
	for i, a := range m.Attachments {
		rows, info, checked, err := a.rows(known)
		if err != nil {
			return nil, atItem(err, i)
		}
		p.rows = append(p.rows, rows...)
		p.attachments = append(p.attachments, info)
		unchecked = unchecked || !checked
	}
	if len(p.rows) > maxPostalsPerReceiver {
		return nil, apperr.BadRequest(fmt.Sprintf("the mail would deliver %d separate items; at most %d are allowed", len(p.rows), maxPostalsPerReceiver))
	}
	if unchecked {
		if known.indexed {
			p.warnings = append(p.warnings, "some items are not in the server's PVF and may crash the client")
		} else {
			p.warnings = append(p.warnings, indexHint)
		}
	}
	return p, nil
}

func (a Attachment) rows(known *itemSet) (rows []postalRow, info AttachmentInfo, checked bool, err error) {
	count := int64(1)
	if a.Count != nil {
		count = *a.Count
	}
	info = AttachmentInfo{Kind: a.Kind, ItemID: a.ItemID, Count: count, Gold: a.Gold}
	fail := func(msg string, args ...any) ([]postalRow, AttachmentInfo, bool, error) {
		return nil, info, false, apperr.BadRequest(fmt.Sprintf(msg, args...))
	}
	for _, f := range []struct {
		name         string
		v, low, high int64
	}{
		{"count", count, 1, maxStack},
		{"upgrade", a.Upgrade, 0, 31},
		{"amplify_option", a.AmplifyOption, 0, 4},
		{"amplify_value", a.AmplifyValue, 0, 1<<16 - 1},
		{"seperate_upgrade", a.SeperateUpgrade, 0, 31},
		{"grade", a.Grade, 0, 1<<31 - 1},
		{"enchant_card_id", a.EnchantCardID, 0, 1<<31 - 1},
		{"gold", a.Gold, 0, maxGold},
	} {
		if err := inRange(f.name, f.v, f.low, f.high); err != nil {
			return nil, info, false, err
		}
	}
	if a.Kind == kindGold {
		if a.Gold == 0 || a.ItemID != 0 {
			return fail("gold_only needs a positive gold amount and no item_id")
		}
		info.Count = 0
		return []postalRow{{kind: kindGold, gold: a.Gold}}, info, true, nil
	}
	if !slices.Contains([]string{kindBasic, kindAvatar, kindCreature, kindCreatureEquip}, a.Kind) {
		return fail("kind must be basic, avatar, creature, creature_equip or gold_only")
	}
	if err := inRange("item_id", a.ItemID, 1, 1<<31-1); err != nil {
		return nil, info, false, err
	}
	item, ok, err := known.check(a.ItemID)
	if err != nil {
		return nil, info, false, err
	}
	info.ItemName = item.Name
	row := postalRow{
		kind: a.Kind, itemID: a.ItemID, upgrade: a.Upgrade, ampOption: a.AmplifyOption, ampValue: a.AmplifyValue,
		seperate: a.SeperateUpgrade, enchant: a.EnchantCardID, gold: a.Gold, sealed: a.SealFlag,
	}
	single := a.Kind != kindBasic
	if ok {
		want := kindBasic
		switch item.Category {
		case pvf.CategoryAvatar:
			want = kindAvatar
		case pvf.CategoryCreature:
			want = kindCreature
			row.egg = item.SubCategory == pvf.SubCategoryEgg
		case pvf.CategoryCreatureEquip:
			want = kindCreatureEquip
		}
		if want != a.Kind {
			return nil, info, false, apperr.New(400, "KIND_MISMATCH", fmt.Sprintf("item %d (%s) has to be sent with kind %q, not %q", a.ItemID, item.Name, want, a.Kind)).
				With(map[string]any{"item_id": a.ItemID, "expected_kind": want})
		}
		single = item.Category != pvf.CategoryStackable
	} else if a.Kind == kindBasic && (a.Upgrade|a.AmplifyOption|a.AmplifyValue|a.SeperateUpgrade|a.Grade) != 0 {
		single = true
	}
	if !single {
		if a.Upgrade|a.AmplifyOption|a.AmplifyValue|a.SeperateUpgrade|a.Grade|a.EnchantCardID != 0 {
			return fail("item %d is stackable and has no equipment attributes", a.ItemID)
		}
		row.addInfo = count
		return []postalRow{row}, info, ok, nil
	}
	if count > maxPostalsPerReceiver {
		return fail("at most %d copies of a non-stackable item can be sent at once", maxPostalsPerReceiver)
	}
	row.addInfo = max(a.Grade, 1)
	for range count {
		rows = append(rows, row)
		row.gold = 0
	}
	return rows, info, ok, nil
}

// MyISAM has no rollback: item rows go before the mail that refers to them, and a
// failure deletes what was inserted.
func (s *Service) deliver(ctx context.Context, p *parcel, cid int64) (err error) {
	inserted := map[string][]int64{}
	insert := func(table, query string, args ...any) (int64, error) {
		res, err := s.db.ExecContext(ctx, query, args...)
		if err != nil {
			return 0, err
		}
		id, err := res.LastInsertId()
		if err == nil && id <= 0 {
			err = fmt.Errorf("%s returned no ID", table)
		}
		if err == nil {
			inserted[table] = append(inserted[table], id)
		}
		return id, err
	}
	defer func() {
		if err == nil {
			return
		}
		for _, table := range []string{postalTable, letterTable, avatarTable, creatureTable} {
			if ids := inserted[table]; len(ids) > 0 {
				s.deleteRows(ctx, table, ids)
			}
		}
	}()

	rows := slices.Clone(p.rows)
	for i := range rows {
		r := &rows[i]
		switch r.kind {
		case kindAvatar:
			r.addInfo, err = insert(avatarTable, "INSERT INTO "+avatarTable+` (charac_no, slot, it_id, expire_date, obtain_from, reg_date, stat)
				VALUES (?, 0, ?, ?, 1, NOW(), 2)`, cid, r.itemID, neverExpires)
		case kindCreature:
			creatureType := 1
			if r.egg {
				creatureType = 0
			}
			r.addInfo, err = insert(creatureTable, "INSERT INTO "+creatureTable+` (charac_no, slot, it_id, expire_date, reg_date, stomach, creature_type, stat)
				VALUES (?, 0, ?, ?, NOW(), 100, ?, 1)`, cid, r.itemID, neverExpires, creatureType)
		}
		if err != nil {
			return err
		}
	}
	return chunks(rows, postalsPerLetter, func(part []postalRow) error {
		letter, err := insert(letterTable, "INSERT INTO "+letterTable+` (charac_no, send_charac_no, send_charac_name, letter_text, reg_date, stat)
			VALUES (?, 0, `+textParam+", "+textParam+", NOW(), 1)", cid, p.title, p.letter)
		if err != nil {
			return err
		}
		for _, r := range part {
			if _, err := insert(postalTable, "INSERT INTO "+postalTable+` (occ_time, send_charac_no, send_charac_name, receive_charac_no,
				item_id, add_info, endurance, upgrade, amplify_option, amplify_value, gold, receive_time, delete_flag,
				avata_flag, unlimit_flag, seal_flag, creature_flag, letter_id, extend_info, seperate_upgrade)
				VALUES (NOW(), 0, `+textParam+`, ?, ?, ?, 0, ?, ?, ?, ?, ?, 0, ?, 1, ?, ?, ?, ?, ?)`,
				p.title, cid, r.itemID, r.addInfo, r.upgrade, r.ampOption, r.ampValue, r.gold, noTime,
				flag(r.kind == kindAvatar), flag(r.sealed), flag(r.kind == kindCreature), letter, r.enchant, r.seperate); err != nil {
				return err
			}
		}
		return nil
	})
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

type SendResult struct {
	Character   Character        `json:"character"`
	MailCount   int              `json:"mail_count"`
	Title       string           `json:"title"`
	Attachments []AttachmentInfo `json:"attachments"`
	Warnings    []string         `json:"warnings"`
}

func (s *Service) SendMail(ctx context.Context, cid int64, m Mail) (*SendResult, error) {
	if cid <= 0 {
		return nil, apperr.BadRequest("charac_no is required")
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	p, err := s.prepareMail(ctx, m)
	if err != nil {
		return nil, err
	}
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	res := &SendResult{Character: *c, MailCount: len(p.rows), Title: p.title, Attachments: p.attachments, Warnings: p.warnings}
	return res, s.deliver(ctx, p, cid)
}

type MailRecord struct {
	PostalID        int64     `json:"postal_id"`
	CharacNo        int64     `json:"charac_no"`
	CharacName      string    `json:"charac_name"`
	Title           string    `json:"title"`
	SenderNo        int64     `json:"send_charac_no"`
	Body            string    `json:"body"`
	Kind            string    `json:"kind"`
	ItemID          int64     `json:"item_id"`
	ItemName        string    `json:"item_name"`
	ItemRarity      *int64    `json:"item_rarity,omitempty"`
	Count           int64     `json:"count"`
	Upgrade         int64     `json:"upgrade"`
	AmplifyOption   int64     `json:"amplify_option"`
	AmplifyValue    int64     `json:"amplify_value"`
	SeperateUpgrade int64     `json:"seperate_upgrade"`
	EnchantCardID   int64     `json:"enchant_card_id"`
	SealFlag        bool      `json:"seal_flag"`
	Gold            int64     `json:"gold"`
	Claimed         bool      `json:"claimed"`
	SentAt          timestamp `json:"sent_at"`
	ReceivedAt      timestamp `json:"received_at"`
}

func claimed(prefix string) string {
	return "(" + prefix + "receive_time > '1000-01-01 00:00:00' OR " + prefix + "delete_flag > 0)"
}

type MailQuery struct {
	Filter   string
	CharacNo int64
	Page     Page
}

func (s *Service) Mails(ctx context.Context, q MailQuery) (*List[MailRecord], error) {
	var f filter
	switch q.Filter {
	case "all":
	case "read":
		f.add(claimed("p."))
	case "unread":
		f.add("NOT " + claimed("p."))
	default:
		return nil, apperr.BadRequest("filter must be all, read or unread")
	}
	if q.CharacNo != 0 {
		f.add("p.receive_charac_no = ?", q.CharacNo)
	}
	ctx, cancel := readCtx(ctx)
	defer cancel()
	out := &List[MailRecord]{Items: []MailRecord{}}
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+postalTable+" p WHERE "+f.where(), f.args...).Scan(&out.Total); err != nil {
		return nil, err
	}
	var ids []int64
	var addInfo []int64
	err := s.rows(ctx, func(r *sql.Rows) error {
		var m MailRecord
		var name, title, body []byte
		var info int64
		var avatar, creature bool
		if err := r.Scan(&m.PostalID, &m.CharacNo, &name, &title, &m.SenderNo, &body, &m.ItemID, &info, &m.Upgrade, &m.AmplifyOption,
			&m.AmplifyValue, &m.SeperateUpgrade, &m.EnchantCardID, &m.SealFlag, &m.Gold, &avatar, &creature, &m.Claimed, &m.SentAt, &m.ReceivedAt); err != nil {
			return err
		}
		m.CharacName, m.Title, m.Body = pvf.DecodeText(name), pvf.DecodeText(title), pvf.DecodeText(body)
		switch {
		case avatar:
			m.Kind = kindAvatar
		case creature:
			m.Kind = kindCreature
		case m.ItemID == 0:
			m.Kind = kindGold
		default:
			m.Kind = kindBasic
		}
		out.Items = append(out.Items, m)
		ids, addInfo = append(ids, m.ItemID), append(addInfo, info)
		return nil
	}, `SELECT p.postal_id, p.receive_charac_no, CAST(c.charac_name AS BINARY), CAST(p.send_charac_name AS BINARY), p.send_charac_no,
		CAST(l.letter_text AS BINARY), p.item_id, p.add_info, p.upgrade, p.amplify_option, p.amplify_value, p.seperate_upgrade, p.extend_info,
		p.seal_flag > 0, p.gold, p.avata_flag > 0, p.creature_flag > 0, `+claimed("p.")+`, CAST(p.occ_time AS CHAR), CAST(p.receive_time AS CHAR)
		FROM `+postalTable+` p LEFT JOIN taiwan_cain.charac_info c ON c.charac_no = p.receive_charac_no
		LEFT JOIN `+letterTable+` l ON l.letter_id = p.letter_id AND p.letter_id > 0
		WHERE `+f.where()+" ORDER BY p.postal_id DESC LIMIT ? OFFSET ?", append(f.args, q.Page.args()...)...)
	if err != nil {
		return nil, err
	}
	items, err := s.items.Lookup(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out.Items {
		m := &out.Items[i]
		item, ok := items[m.ItemID]
		if ok {
			m.ItemName = item.Name
			r := item.Rarity
			m.ItemRarity = &r
		}
		switch {
		case m.Kind == kindGold:
		case m.Kind != kindBasic:
			m.Count = 1
		case ok && item.Category != pvf.CategoryStackable:
			m.Count = 1
			if item.Category == pvf.CategoryCreatureEquip {
				m.Kind = kindCreatureEquip
			}
		default:
			m.Count = addInfo[i]
		}
	}
	return out, nil
}

const (
	pruneBatch   = 5000
	pruneTimeout = 10 * time.Minute
)

// MyISAM locks the whole table, which every player's mailbox needs: delete in batches.
func (s *Service) PruneClaimed(ctx context.Context, dryRun bool) (deleted int64, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pruneTimeout)
	defer cancel()
	if dryRun {
		err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+postalTable+" WHERE "+claimed("")).Scan(&deleted)
		return deleted, err
	}
	for {
		n, err := s.exec(ctx, "DELETE FROM "+postalTable+" WHERE "+claimed("")+" LIMIT ?", pruneBatch)
		deleted += n
		if err != nil || n < pruneBatch {
			return deleted, err
		}
	}
}
