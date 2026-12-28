package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const cdk = gm + "/cdk"

func parseRewardItem(s string) (*attachment, error) {
	parts := strings.Split(s, ":")
	a := &attachment{Kind: "basic", Count: 1}
	var err error
	if a.ItemID, err = strconv.ParseInt(parts[0], 10, 64); err != nil || len(parts) > 3 {
		return nil, fmt.Errorf("want ID:COUNT or ID:COUNT:KIND")
	}
	if len(parts) > 1 {
		if a.Count, err = strconv.Atoi(parts[1]); err != nil {
			return nil, fmt.Errorf("invalid count %q", parts[1])
		}
	}
	if len(parts) > 2 {
		a.Kind = parts[2]
	}
	if a.Kind == "gold_only" {
		return nil, fmt.Errorf("use --gold for gold")
	}
	return a, a.validate()
}

func cdkCommands() *command {
	return group("cdk", "redemption codes",
		leaf("batches", "", "list the batches with their statistics", func(fs *flag.FlagSet) runFunc {
			page := fs.Int("page", 1, "page number")
			limit := fs.Int("limit", 20, "results per page")
			return func(c *call) error {
				q, err := pageQuery(*page, *limit)
				if err != nil {
					return err
				}
				return c.show(cdk+"/batches", q)
			}
		}),
		leaf("create", "", "create a batch of codes", createBatch),
		leaf("generate", "<batch_id>", "add codes to a single_use batch", func(fs *flag.FlagSet) runFunc {
			count := fs.Int("count", 0, "number of codes, at most 5000")
			prefix := fs.String("prefix", "", "code prefix; that of the batch if omitted")
			return func(c *call) error {
				id, err := c.id(0, "batch_id")
				if err != nil {
					return err
				}
				if err := atLeast(1, map[string]int{"count": *count}); err != nil {
					return err
				}
				body := map[string]any{"count": *count}
				if *prefix != "" {
					body["prefix"] = *prefix
				}
				return c.apply(write{action: "cdk.generate", path: cdk + "/batches/" + itoa(id) + "/codes/generate", body: body})
			}
		}),
		leaf("export", "<batch_id>", "export the codes of a batch", func(fs *flag.FlagSet) runFunc {
			format := fs.String("format", "txt", "txt or csv")
			status := fs.String("status", "active", "active or all")
			out := fs.String("out", "", "output `file`; stdout if omitted")
			return func(c *call) error {
				id, err := c.id(0, "batch_id")
				if err != nil {
					return err
				}
				if err := oneOf("--format", *format, "txt", "csv"); err != nil {
					return err
				}
				if err := oneOf("--status", *status, "active", "all"); err != nil {
					return err
				}
				return c.exportCodes(id, *format, *status, *out)
			}
		}),
		leaf("revoke", "<code>", "make an unused code worthless", plain(func(c *call) error {
			code := strings.TrimSpace(c.args[0])
			if code == "" {
				return usagef("the code must not be empty")
			}
			return c.apply(write{action: "cdk.revoke", path: cdk + "/codes/" + url.PathEscape(code) + "/revoke"})
		})),
		leaf("redemptions", "", "show who redeemed what", func(fs *flag.FlagSet) runFunc {
			batch := fs.Int64("batch-id", 0, "only this batch")
			uid := fs.Int64("uid", 0, "only this account")
			code := fs.String("code", "", "only this code")
			page := fs.Int("page", 1, "page number")
			limit := fs.Int("limit", 20, "results per page")
			return func(c *call) error {
				q, err := pageQuery(*page, *limit)
				if err != nil {
					return err
				}
				for name, f := range map[string]struct {
					flag string
					v    int64
				}{"batch_id": {"batch-id", *batch}, "uid": {"uid", *uid}} {
					if !c.isSet(f.flag) {
						continue
					}
					if f.v <= 0 {
						return usagef("--%s must be a positive integer", f.flag)
					}
					q.Set(name, itoa(f.v))
				}
				setIf(q, "code", *code)
				return c.show(cdk+"/redemptions", q)
			}
		}),
	)
}

func createBatch(fs *flag.FlagSet) runFunc {
	name := fs.String("name", "", "batch name")
	description := fs.String("description", "", "internal note")
	mode := fs.String("mode", "single_use", "single_use (many codes) or shared (one code for everybody)")
	count := fs.Int("count", 0, "codes to generate, at most 5000 (single_use)")
	prefix := fs.String("prefix", "", "code prefix (default \"AG\")")
	code := fs.String("code", "", "the shared `code`; random if omitted")
	gold := fs.Int64("gold", 0, "gold, sent by mail")
	cera := fs.Int64("cera", 0, "cera")
	point := fs.Int64("cera-point", 0, "cera points")
	items := []*attachment{}
	fs.Func("item", "item as `ID:COUNT[:KIND]`, repeatable; KIND is basic, avatar, creature or creature_equip", func(s string) error {
		a, err := parseRewardItem(s)
		items = append(items, a)
		return err
	})
	title := fs.String("mail-title", "", "title of the reward mail")
	body := fs.String("mail-body", "", "text of the reward mail")
	expires := fs.String("expires", "", "RFC 3339 `time`, such as 2026-12-31T23:59:59+08:00; never if omitted")
	perAccount := fs.Int("max-per-account", 1, "redemptions per account")
	limit := fs.Int("total-limit", 0, "redemptions of the whole batch, 0 for unlimited")
	return func(c *call) error {
		if strings.TrimSpace(*name) == "" {
			return usagef("--name is required")
		}
		if err := oneOf("--mode", *mode, "single_use", "shared"); err != nil {
			return err
		}
		if *mode == "shared" && c.isSet("count") {
			return usagef("--count is only possible with --mode single_use")
		}
		if *mode == "single_use" && c.isSet("code") {
			return usagef("--code is only possible with --mode shared")
		}
		if err := atLeast(0, map[string]int{"count": *count, "total-limit": *limit}); err != nil {
			return err
		}
		if err := atLeast(1, map[string]int{"max-per-account": *perAccount}); err != nil {
			return err
		}
		if *gold < 0 || *cera < 0 || *point < 0 {
			return usagef("--gold, --cera and --cera-point must not be negative")
		}
		if *gold == 0 && *cera == 0 && *point == 0 && len(items) == 0 {
			return usagef("the reward is empty: give --gold, --cera, --cera-point or --item")
		}
		reward := map[string]any{"gold": *gold, "cera": *cera, "cera_point": *point, "items": items}
		req := map[string]any{"name": *name, "code_mode": *mode, "reward": reward, "max_uses_per_account": *perAccount, "total_uses_limit": *limit}
		for _, f := range []struct {
			body     map[string]any
			key, val string
		}{
			{req, "description", *description}, {req, "prefix", *prefix}, {req, "custom_code", *code},
			{reward, "mail_title", *title}, {reward, "mail_body", *body},
		} {
			if f.val != "" {
				f.body[f.key] = f.val
			}
		}
		if *mode == "single_use" {
			req["count"] = *count
		}
		if *expires != "" {
			if _, err := time.Parse(time.RFC3339, *expires); err != nil {
				return usagef("--expires must be an RFC 3339 time such as 2026-12-31T23:59:59+08:00")
			}
			req["expires_at"] = *expires
		}
		return c.apply(write{action: "cdk.create", path: cdk + "/batches", body: req})
	}
}

func (c *call) exportCodes(id int64, format, status, out string) error {
	resp, err := c.send(request{method: http.MethodGet, path: cdk + "/batches/" + itoa(id) + "/codes/export",
		query: url.Values{"format": {format}, "status": {status}}, header: map[string]string{"Accept": "text/plain, text/csv"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	download := func(w io.Writer) error {
		if _, err := io.Copy(w, resp.Body); err != nil {
			return fmt.Errorf("the export was interrupted: %w", err)
		}
		return nil
	}
	if out != "" {
		n, err := saveFile(out, 0o600, download, nil)
		if err != nil {
			return err
		}
		return c.printValue(object{{"path", out}, {"batch_id", id}, {"format", format}, {"status", status}, {"size_bytes", n}})
	}
	if !c.g.JSON {
		return download(c.app.Stdout)
	}
	var text strings.Builder
	if err := download(&text); err != nil {
		return err
	}
	raw, err := json.Marshal(text.String())
	if err != nil {
		return err
	}
	return c.printValue(object{{"batch_id", id}, {"format", format}, {"status", status}, {"content", json.RawMessage(raw)}})
}
