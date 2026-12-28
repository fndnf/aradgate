package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

var attachmentKinds = []string{"basic", "avatar", "creature", "creature_equip", "gold_only"}

type attachment struct {
	Kind            string `json:"kind"`
	ItemID          int64  `json:"item_id"`
	Count           int    `json:"count"`
	Upgrade         int    `json:"upgrade"`
	AmplifyOption   int    `json:"amplify_option"`
	AmplifyValue    int    `json:"amplify_value"`
	SeperateUpgrade int    `json:"seperate_upgrade"`
	Grade           int    `json:"grade"`
	EnchantCardID   int64  `json:"enchant_card_id"`
	SealFlag        bool   `json:"seal_flag"`
	Gold            int64  `json:"gold"`
}

func (a *attachment) UnmarshalJSON(raw []byte) error {
	type plain attachment
	v := plain{Kind: "basic", Count: 1}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	*a = attachment(v)
	return nil
}

func (a *attachment) validate() error {
	if err := oneOf("the attachment kind", a.Kind, attachmentKinds...); err != nil {
		return err
	}
	switch {
	case a.Kind == "gold_only" && a.Gold <= 0:
		return usagef("a gold_only attachment needs a positive gold amount")
	case a.Kind == "gold_only" && a.ItemID != 0:
		return usagef("a gold_only attachment cannot carry an item")
	case a.Kind != "gold_only" && a.ItemID <= 0:
		return usagef("a positive item id is required; find it with `aradgate item search`")
	case a.Count < 1:
		return usagef("the item count must be at least 1")
	case a.AmplifyOption < 0 || a.AmplifyOption > 4:
		return usagef("the amplify option must be 0 (none), 1 (VIT), 2 (SPR), 3 (STR) or 4 (INT)")
	case a.Upgrade < 0 || a.AmplifyValue < 0 || a.SeperateUpgrade < 0 || a.Grade < 0 || a.EnchantCardID < 0 || a.Gold < 0:
		return usagef("attachment values must not be negative")
	}
	return nil
}

var attachmentFlags = []string{"item-id", "kind", "count", "upgrade", "amp-opt", "amp-val", "forge", "grade", "enchant", "seal", "gold"}

func bindAttachment(fs *flag.FlagSet) *attachment {
	a := &attachment{}
	fs.Int64Var(&a.ItemID, "item-id", 0, "item `code` from item search")
	fs.StringVar(&a.Kind, "kind", "basic", strings.Join(attachmentKinds, ", "))
	fs.IntVar(&a.Count, "count", 1, "number of items")
	fs.IntVar(&a.Upgrade, "upgrade", 0, "reinforcement `level`")
	fs.IntVar(&a.AmplifyOption, "amp-opt", 0, "amplify `stat`: 1 VIT, 2 SPR, 3 STR, 4 INT")
	fs.IntVar(&a.AmplifyValue, "amp-val", 0, "amplify `value`")
	fs.IntVar(&a.SeperateUpgrade, "forge", 0, "forge `level`")
	fs.IntVar(&a.Grade, "grade", 0, "item grade")
	fs.Int64Var(&a.EnchantCardID, "enchant", 0, "enchant card item `code`")
	fs.BoolVar(&a.SealFlag, "seal", false, "send the item sealed")
	fs.Int64Var(&a.Gold, "gold", 0, "gold to attach")
	return a
}

func readAttachments(c *call, file string) ([]*attachment, error) {
	var raw []byte
	var err error
	if file == "-" {
		raw, err = io.ReadAll(c.app.Stdin)
	} else {
		raw, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, usagef("%v", err)
	}
	var list []*attachment
	if raw = bytes.TrimSpace(raw); bytes.HasPrefix(raw, []byte("{")) {
		var wrapper struct {
			Attachments []*attachment `json:"attachments"`
		}
		err = json.Unmarshal(raw, &wrapper)
		list = wrapper.Attachments
	} else {
		err = json.Unmarshal(raw, &list)
	}
	if err != nil {
		return nil, usagef("invalid items file: %v", err)
	}
	if len(list) == 0 {
		return nil, usagef("the items file contains no attachments")
	}
	for i, a := range list {
		if a == nil {
			return nil, usagef("item %d is empty", i+1)
		}
		if err := a.validate(); err != nil {
			var e *Error
			errors.As(err, &e)
			return nil, usagef("item %d: %s", i+1, e.Message)
		}
	}
	return list, nil
}

func mailCommands() *command {
	return group("mail", "in-game mail",
		leaf("send", "", "send a mail to one character", func(fs *flag.FlagSet) runFunc {
			cid := fs.Int64("cid", 0, "receiving character")
			title := fs.String("title", "", "mail title")
			body := fs.String("body", "", "mail text")
			item := bindAttachment(fs)
			return func(c *call) error {
				if *cid <= 0 {
					return usagef("--cid is required")
				}
				if strings.TrimSpace(*title) == "" {
					return usagef("--title is required")
				}
				if err := item.validate(); err != nil {
					return err
				}
				return c.apply(write{action: "mail.send", path: gm + "/mail/send", body: map[string]any{
					"charac_no": *cid, "title": *title, "body": *body, "attachments": []*attachment{item},
				}})
			}
		}),
		leaf("batch", "", "send mail to many characters; bots are excluded by default", func(fs *flag.FlagSet) runFunc {
			target := fs.String("target", "", "receivers: selected, online or all")
			cids := fs.String("cids", "", "comma separated character `ids` for --target selected")
			bots := fs.Bool("include-bots", false, "also send to bots")
			title := fs.String("title", "", "mail title")
			body := fs.String("body", "", "mail text")
			file := fs.String("items-file", "", "JSON `file` with a list of attachments (\"-\" for stdin)")
			item := bindAttachment(fs)
			return func(c *call) error {
				if err := oneOf("--target", *target, "selected", "online", "all"); err != nil {
					return err
				}
				if strings.TrimSpace(*title) == "" {
					return usagef("--title is required")
				}
				req := map[string]any{"target_mode": *target, "exclude_bots": !*bots, "title": *title, "body": *body}
				if (*target == "selected") != c.isSet("cids") {
					return usagef("--cids is required for --target selected and not allowed otherwise")
				}
				if *target == "selected" {
					ids := []int64{}
					for _, s := range splitList(*cids) {
						id, err := strconv.ParseInt(s, 10, 64)
						if err != nil || id <= 0 {
							return usagef("invalid character id %q in --cids", s)
						}
						ids = append(ids, id)
					}
					if len(ids) == 0 {
						return usagef("--cids is empty")
					}
					req["charac_nos"] = ids
				}
				if c.isSet("items-file") {
					if c.isSet(attachmentFlags...) {
						return usagef("give either --items-file or the flags of a single item")
					}
					list, err := readAttachments(c, *file)
					if err != nil {
						return err
					}
					req["attachments"] = list
				} else if err := item.validate(); err != nil {
					return err
				} else {
					req["attachments"] = []*attachment{item}
				}
				return c.apply(write{action: "mail.batch", path: gm + "/mail/batch", body: req, confirm: true, serverDryRun: true})
			}
		}),
		leaf("list", "", "list mails", func(fs *flag.FlagSet) runFunc {
			filter := fs.String("filter", "all", "all, read or unread")
			cid := fs.Int64("cid", 0, "only this character")
			page := fs.Int("page", 1, "page number")
			limit := fs.Int("limit", 20, "results per page")
			return func(c *call) error {
				if err := oneOf("--filter", *filter, "all", "read", "unread"); err != nil {
					return err
				}
				q, err := pageQuery(*page, *limit)
				if err != nil {
					return err
				}
				q.Set("filter", *filter)
				if c.isSet("cid") {
					if *cid <= 0 {
						return usagef("--cid must be a positive integer")
					}
					q.Set("charac_no", itoa(*cid))
				}
				return c.show(gm+"/mail", url.Values(q))
			}
		}),
		leaf("prune-claimed", "", "delete all claimed mails", plain(func(c *call) error {
			return c.apply(write{action: "mail.prune-claimed", path: gm + "/mail/prune-claimed", confirm: true, serverDryRun: true})
		})),
	)
}
