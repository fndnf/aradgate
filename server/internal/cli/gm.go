package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

const gm = "/api/v1/gm"

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func oneOf(name, value string, allowed ...string) error {
	if !slices.Contains(allowed, value) {
		return usagef("%s must be one of %s, got %q", name, strings.Join(allowed, ", "), value)
	}
	return nil
}

func atLeast(low int, flags map[string]int) error {
	for name, v := range flags {
		if v < low {
			return usagef("--%s must be at least %d", name, low)
		}
	}
	return nil
}

func pageQuery(page, limit int) (url.Values, error) {
	if err := atLeast(1, map[string]int{"page": page, "limit": limit}); err != nil {
		return nil, err
	}
	return url.Values{"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(limit)}}, nil
}

func setIf(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}

func itemCommands() *command {
	return group("item", "item codes",
		leaf("index", "", "index the item codes of the live Script.pvf", func(fs *flag.FlagSet) runFunc {
			force := fs.Bool("force", false, "rebuild even if the PVF did not change")
			return func(c *call) error {
				return c.apply(write{action: "items.index", path: gm + "/items/index", body: map[string]any{"force": *force}})
			}
		}),
		leaf("index-status", "", "show the indexing progress", plain(func(c *call) error {
			return c.show(gm+"/items/index", nil)
		})),
		leaf("search", "<query>...", "find items by code or name", func(fs *flag.FlagSet) runFunc {
			category := fs.String("category", "", "only this item `category`")
			page := fs.Int("page", 1, "page number")
			limit := fs.Int("limit", 20, "results per page")
			return func(c *call) error {
				q, err := pageQuery(*page, *limit)
				if err != nil {
					return err
				}
				q.Set("q", strings.Join(c.args, " "))
				setIf(q, "category", *category)
				return c.show(gm+"/items/search", q)
			}
		}),
	)
}

func searchCommands(path string, modes ...string) (get, online *command) {
	run := func(c *call, q, mode string, includeBots bool) error {
		v := url.Values{"mode": {mode}, "exclude_bots": {strconv.FormatBool(!includeBots)}}
		setIf(v, "q", q)
		return c.show(path, v)
	}
	get = leaf("get", "<query>", "search by "+strings.Join(modes, ", "), func(fs *flag.FlagSet) runFunc {
		mode := fs.String("mode", modes[0], "what the query is: "+strings.Join(modes, ", "))
		bots := fs.Bool("include-bots", false, "include bots")
		return func(c *call) error {
			if err := oneOf("--mode", *mode, modes...); err != nil {
				return err
			}
			return run(c, c.args[0], *mode, *bots)
		}
	})
	online = leaf("online", "", "list who is online", func(fs *flag.FlagSet) runFunc {
		bots := fs.Bool("include-bots", false, "include bots")
		return func(c *call) error { return run(c, "", "online", *bots) }
	})
	return get, online
}

func accountCommands() *command {
	action := func(endpoint, label string, build func(*call, map[string]any) error) runFunc {
		return func(c *call) error {
			uid, err := c.id(0, "uid")
			if err != nil {
				return err
			}
			body := map[string]any{}
			if build != nil {
				if err := build(c, body); err != nil {
					return err
				}
			}
			return c.apply(write{action: "account." + label, path: gm + "/accounts/" + itoa(uid) + "/" + endpoint, body: body})
		}
	}
	get, online := searchCommands(gm+"/accounts", "account", "uid", "char")
	return group("account", "player accounts",
		get, online,
		leaf("detail", "<uid>", "show balance, bans, login IP and characters", plain(func(c *call) error {
			uid, err := c.id(0, "uid")
			if err != nil {
				return err
			}
			return c.show(gm+"/accounts/"+itoa(uid), nil)
		})),
		leaf("ban", "<uid>", "ban an account", func(fs *flag.FlagSet) runFunc {
			reason := fs.String("reason", "", "reason shown in the records")
			hours := fs.Int("hours", 0, "ban duration in hours")
			permanent := fs.Bool("permanent", false, "ban without end")
			return action("ban", "ban", func(c *call, body map[string]any) error {
				if c.isSet("hours") == *permanent {
					return usagef("give either --hours or --permanent")
				}
				body["banned"], body["reason"], body["permanent"] = true, *reason, *permanent
				if !*permanent {
					body["duration_hours"] = *hours
					return atLeast(1, map[string]int{"hours": *hours})
				}
				return nil
			})
		}),
		leaf("unban", "<uid>", "lift a ban", plain(action("ban", "unban", func(_ *call, body map[string]any) error {
			body["banned"] = false
			return nil
		}))),
		leaf("passwd", "<uid> <new_password>", `set a new password ("-" reads it from stdin)`, plain(action("password", "password", func(c *call, body map[string]any) error {
			password := c.args[1]
			if password == "-" {
				raw, err := io.ReadAll(io.LimitReader(c.app.Stdin, 4096))
				if err != nil {
					return err
				}
				password = strings.TrimRight(string(raw), "\r\n")
			}
			if password == "" {
				return usagef("the new password must not be empty")
			}
			body["password"] = password
			return nil
		}))),
		leaf("reset-create", "<uid>", "reset the daily character creation limit", plain(action("reset-create-limit", "reset-create-limit", nil))),
		leaf("unlock-nightmare", "<uid>", "unlock the highest difficulty of all dungeons", plain(action("unlock-nightmare", "unlock-nightmare", nil))),
	)
}

func charAction(c *call, action string, confirm bool, params map[string]any) error {
	cid, err := c.id(0, "cid")
	if err != nil {
		return err
	}
	if params == nil {
		params = map[string]any{}
	}
	return c.apply(write{
		action: "character." + action, path: gm + "/characters/" + itoa(cid) + "/actions/" + action,
		body: map[string]any{"params": params}, confirm: confirm, offline: true, serverDryRun: true,
	})
}

func (c *call) number(i int, name string, low int) (int, error) {
	n, err := strconv.Atoi(c.args[i])
	if err != nil || n < low {
		return 0, usagef("%s must be an integer of at least %d, got %q", name, low, c.args[i])
	}
	return n, nil
}

func charCommands() *command {
	numeric := func(action, param string, low int) func(*flag.FlagSet) runFunc {
		return plain(func(c *call) error {
			n, err := c.number(1, param, low)
			if err != nil {
				return err
			}
			return charAction(c, action, false, map[string]any{param: n})
		})
	}
	simple := func(action string) func(*flag.FlagSet) runFunc {
		return plain(func(c *call) error { return charAction(c, action, false, nil) })
	}
	get, online := searchCommands(gm+"/characters", "char", "uid", "account")
	return group("char", "characters (writes require the character to be offline)",
		get, online,
		leaf("rename", "<cid> <new_name>", "rename a character", plain(func(c *call) error {
			if strings.TrimSpace(c.args[1]) == "" {
				return usagef("the new name must not be empty")
			}
			return charAction(c, "rename", false, map[string]any{"name": c.args[1]})
		})),
		leaf("level", "<cid> <level>", "set the character level", numeric("set-level", "level", 1)),
		leaf("job", "<cid>", "change the class", func(fs *flag.FlagSet) runFunc {
			job := fs.Int("job", 0, "base class number")
			grow := fs.Int("grow", 0, "advancement/awakening number")
			return func(c *call) error {
				if !c.isSet("job") || !c.isSet("grow") {
					return usagef("--job and --grow are required")
				}
				if err := atLeast(0, map[string]int{"job": *job, "grow": *grow}); err != nil {
					return err
				}
				return charAction(c, "change-job", false, map[string]any{"job": *job, "grow_type": *grow})
			}
		}),
		leaf("pvp", "<cid> <grade>", "set the PVP grade", numeric("set-pvp-level", "level", 0)),
		leaf("unlock-slots", "<cid>", "unlock the left and right equipment slots", simple("unlock-slots")),
		leaf("max-subjob", "<cid>", "max out the profession", func(fs *flag.FlagSet) runFunc {
			job := fs.Int("job", 0, "profession 1-4; the server decides if omitted")
			return func(c *call) error {
				params := map[string]any{}
				if c.isSet("job") {
					if *job < 1 || *job > 4 {
						return usagef("--job must be between 1 and 4")
					}
					params["expert_job"] = *job
				}
				return charAction(c, "max-subjob", false, params)
			}
		}),
		leaf("infinite-weight", "<cid>", "remove the weight limit", simple("infinite-weight")),
		leaf("clear", "<cid> <inventory|avatar|creature>", "delete all items of one kind", plain(func(c *call) error {
			if err := oneOf("the container", c.args[1], "inventory", "avatar", "creature"); err != nil {
				return err
			}
			return charAction(c, "clear-"+c.args[1], true, nil)
		})),
	)
}

func ceraCommands() *command {
	return group("cera", "cera and cera points",
		group("ratio", "saved conversion ratio",
			leaf("get", "", "show the ratio", plain(func(c *call) error { return c.show(gm+"/cera/ratio", nil) })),
			leaf("set", "", "save the ratio", func(fs *flag.FlagSet) runFunc {
				cera := fs.Int("cera", 0, "cera per unit")
				point := fs.Int("point", 0, "cera points per unit")
				return func(c *call) error {
					if !c.isSet("cera") || !c.isSet("point") {
						return usagef("--cera and --point are required")
					}
					if err := atLeast(0, map[string]int{"cera": *cera, "point": *point}); err != nil {
						return err
					}
					return c.apply(write{action: "cera.ratio", method: http.MethodPut, path: gm + "/cera/ratio",
						body: map[string]any{"cera_per_unit": *cera, "cera_point_per_unit": *point}})
				}
			}),
		),
		leaf("recharge", "<uid>", "add cera and cera points", func(fs *flag.FlagSet) runFunc {
			cera := fs.Int("cera", 0, "cera to add")
			point := fs.Int("point", 0, "cera points to add")
			amount := fs.Int("amount", 0, "units to convert with the saved ratio, instead of --cera/--point")
			return func(c *call) error {
				uid, err := c.id(0, "uid")
				if err != nil {
					return err
				}
				if c.isSet("amount") == c.isSet("cera", "point") {
					return usagef("give either --amount or --cera/--point")
				}
				body := map[string]any{"uid": uid}
				if c.isSet("amount") {
					if err = atLeast(1, map[string]int{"amount": *amount}); err == nil {
						body["cera"], body["cera_point"], err = c.convertCera(int64(*amount))
					}
				} else {
					body["cera"], body["cera_point"] = *cera, *point
					if err = atLeast(0, map[string]int{"cera": *cera, "point": *point}); err == nil && *cera+*point == 0 {
						err = usagef("nothing to recharge")
					}
				}
				if err != nil {
					return err
				}
				return c.apply(write{action: "cera.recharge", path: gm + "/cera/recharge", body: body})
			}
		}),
		leaf("init", "<uid>", "reset cera and cera points", plain(func(c *call) error {
			uid, err := c.id(0, "uid")
			if err != nil {
				return err
			}
			return c.apply(write{action: "cera.init", path: gm + "/cera/init", body: map[string]any{"uid": uid}, confirm: true,
				current: func() (any, bool, error) {
					raw, err := c.request(http.MethodGet, gm+"/accounts/"+itoa(uid), nil, nil)
					return json.RawMessage(raw), err == nil, err
				}})
		})),
		group("online-reward", "periodic cera grants for online characters",
			leaf("get", "", "show the configuration and runtime status", plain(func(c *call) error {
				return c.show(gm+"/cera/online-reward", nil)
			})),
			leaf("set", "", "update the schedule and reward amounts", func(fs *flag.FlagSet) runFunc {
				enable := fs.Bool("enable", false, "enable automatic online grants")
				disable := fs.Bool("disable", false, "disable automatic online grants")
				interval := fs.Int("interval", 0, "grant interval in `minutes` (1-1440)")
				cera := fs.Int("cera", 0, "cera granted per interval")
				point := fs.Int("point", 0, "cera points granted per interval")
				excludeBots := fs.Bool("exclude-bots", false, "exclude registered bot accounts")
				includeBots := fs.Bool("include-bots", false, "include registered bot accounts")
				return func(c *call) error {
					if *enable && *disable {
						return usagef("give either --enable or --disable")
					}
					if *excludeBots && *includeBots {
						return usagef("give either --exclude-bots or --include-bots")
					}
					body := map[string]any{}
					if *enable {
						body["enabled"] = true
					}
					if *disable {
						body["enabled"] = false
					}
					if c.isSet("interval") {
						if err := atLeast(1, map[string]int{"interval": *interval}); err != nil {
							return err
						}
						body["interval_minutes"] = *interval
					}
					if c.isSet("cera") {
						if err := atLeast(0, map[string]int{"cera": *cera}); err != nil {
							return err
						}
						body["cera"] = *cera
					}
					if c.isSet("point") {
						if err := atLeast(0, map[string]int{"point": *point}); err != nil {
							return err
						}
						body["cera_point"] = *point
					}
					if *excludeBots {
						body["exclude_bots"] = true
					}
					if *includeBots {
						body["exclude_bots"] = false
					}
					if len(body) == 0 {
						return usagef("give at least one setting to change")
					}
					return c.apply(write{
						action: "cera.online-reward.config", method: http.MethodPut,
						path: gm + "/cera/online-reward", body: body,
						current: c.currentState(gm + "/cera/online-reward"),
					})
				}
			}),
			leaf("run", "", "grant one round to currently online characters now", plain(func(c *call) error {
				return c.apply(write{
					action: "cera.online-reward.run", path: gm + "/cera/online-reward/run",
					body: map[string]any{}, confirm: true, serverDryRun: true,
				})
			})),
		),
	)
}

func (c *call) convertCera(units int64) (cera, point int64, err error) {
	raw, err := c.request(http.MethodGet, gm+"/cera/ratio", nil, nil)
	if err != nil {
		return 0, 0, err
	}
	var ratio struct {
		Cera  int64 `json:"cera_per_unit"`
		Point int64 `json:"cera_point_per_unit"`
	}
	if err := json.Unmarshal(raw, &ratio); err != nil {
		return 0, 0, fmt.Errorf("invalid conversion ratio: %w", err)
	}
	if ratio.Cera <= 0 && ratio.Point <= 0 {
		return 0, 0, usagef("no conversion ratio is saved; set one with `aradgate cera ratio set`")
	}
	return units * ratio.Cera, units * ratio.Point, nil
}

func eventCommands() *command {
	return group("event", "game events",
		leaf("presets", "", "list the built-in presets", plain(func(c *call) error { return c.show(gm+"/events/presets", nil) })),
		leaf("list", "", "list configured events", plain(func(c *call) error { return c.show(gm+"/events", nil) })),
		leaf("add", "", "add a preset or custom event", func(fs *flag.FlagSet) runFunc {
			kind := fs.Int("type", 0, "event `code`, see presets")
			p1 := fs.Int("p1", 0, "parameter 1")
			p2 := fs.Int("p2", 0, "parameter 2")
			server := fs.Int("server", 0, "server `id`, 0 for all")
			expl := fs.String("expl", "", "description")
			return func(c *call) error {
				if err := atLeast(1, map[string]int{"type": *kind}); err != nil {
					return err
				}
				return c.apply(write{action: "event.add", path: gm + "/events", body: map[string]any{
					"event_type": *kind, "parameter1": *p1, "parameter2": *p2, "server_id": *server, "expl": *expl,
				}})
			}
		}),
		leaf("delete", "<log_id>", "remove an event", plain(func(c *call) error {
			id, err := c.id(0, "log_id")
			if err != nil {
				return err
			}
			return c.apply(write{action: "event.delete", method: http.MethodDelete, path: gm + "/events/" + itoa(id), confirm: true,
				current: c.lookup(gm+"/events", "log_id", id)})
		})),
	)
}

var containers = []string{"equip", "inventory", "creature_equip", "cargo", "account_cargo", "creatures", "avatars"}

func bagCommands() *command {
	bagPath := func(cid int64) string { return gm + "/characters/" + itoa(cid) + "/bag/" }
	target := func(c *call) (int64, string, error) {
		cid, err := c.id(0, "cid")
		if err == nil {
			err = oneOf("the container", c.args[1], containers...)
		}
		return cid, c.args[1], err
	}
	names := strings.Join(containers, "|")
	return group("bag", "item containers ("+names+")",
		leaf("inspect", "<cid> <container>", "show the items of a container", plain(func(c *call) error {
			cid, container, err := target(c)
			if err != nil {
				return err
			}
			return c.show(bagPath(cid)+container, nil)
		})),
		leaf("export", "<cid>", "export containers as JSON", func(fs *flag.FlagSet) runFunc {
			container := fs.String("container", "all", "all or one container")
			out := fs.String("out", "", "output `file`; stdout if omitted")
			return func(c *call) error {
				cid, err := c.id(0, "cid")
				if err != nil {
					return err
				}
				if err := oneOf("--container", *container, append([]string{"all"}, containers...)...); err != nil {
					return err
				}
				raw, err := c.request(http.MethodGet, bagPath(cid)+"export", url.Values{"container": {*container}}, nil)
				if err != nil {
					return err
				}
				raw = append(raw, '\n')
				if *out == "" {
					_, err := c.app.Stdout.Write(raw)
					return err
				}
				n, err := saveFile(*out, 0o600, func(w io.Writer) error { _, err := w.Write(raw); return err }, nil)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(raw)
				return c.printValue(object{{"path", *out}, {"container", *container}, {"size_bytes", n}, {"sha256", hex.EncodeToString(sum[:])}})
			}
		}),
		leaf("import", "<cid> <file.json>", "replace containers with an export", plain(func(c *call) error {
			cid, err := c.id(0, "cid")
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(c.args[1])
			if err != nil {
				return usagef("%v", err)
			}
			if raw = bytes.TrimSpace(raw); !json.Valid(raw) || raw[0] != '{' {
				return usagef("%s is not a bag export", c.args[1])
			}
			return c.apply(write{action: "bag.import", path: bagPath(cid) + "import", body: map[string]any{"bundle": json.RawMessage(raw)},
				confirm: true, offline: true, serverDryRun: true})
		})),
		leaf("delete-slot", "<cid> <container>", "delete the item in one slot", func(fs *flag.FlagSet) runFunc {
			slot := fs.Int64("slot", 0, "slot `number` as shown by inspect")
			return func(c *call) error {
				cid, container, err := target(c)
				if err != nil {
					return err
				}
				if !c.isSet("slot") || *slot < 0 {
					return usagef("--slot is required and must not be negative")
				}
				if err := c.checkConfirmed("bag.delete-slot"); err != nil {
					return err
				}
				path := bagPath(cid) + container
				item, found, err := c.lookup(path, "slot", *slot)()
				if err != nil {
					return err
				}
				if !found && !c.g.DryRun {
					return &Error{Exit: ExitError, Code: "SLOT_EMPTY", Message: fmt.Sprintf("slot %d of %s holds no item", *slot, container)}
				}
				empty := map[string]any{"slot": *slot, "item_id": 0, "count": 0}
				if o, ok := item.(object); ok {
					if id, ok := o.get("ui_id"); ok && id != nil {
						empty["ui_id"] = id
					}
				}
				return c.apply(write{action: "bag.delete-slot", method: http.MethodPut, path: path, body: map[string]any{"items": []any{empty}},
					confirm: true, offline: true, current: func() (any, bool, error) { return item, found, nil }})
			}
		}),
	)
}

func logCommands() *command {
	const logs = "/api/v1/audit/logs"
	return group("log", "operation log",
		leaf("list", "", "search the log", func(fs *flag.FlagSet) runFunc {
			module := fs.String("module", "", "only this `module`")
			query := fs.String("q", "", "search `text`")
			page := fs.Int("page", 1, "page number")
			limit := fs.Int("limit", 20, "results per page")
			return func(c *call) error {
				q, err := pageQuery(*page, *limit)
				if err != nil {
					return err
				}
				setIf(q, "module", *module)
				setIf(q, "q", *query)
				return c.show(logs, q)
			}
		}),
		leaf("export", "", "export the log as JSON lines (a JSON array with --json or a .json file)", func(fs *flag.FlagSet) runFunc {
			out := fs.String("out", "", "output `file`; stdout if omitted")
			return func(c *call) error {
				format := "jsonl"
				if (*out == "" && c.g.JSON) || strings.HasSuffix(strings.ToLower(*out), ".json") {
					format = "json"
				}
				resp, err := c.send(request{method: http.MethodGet, path: logs + "/export", query: url.Values{"format": {format}}})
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
				if *out == "" {
					return download(c.app.Stdout)
				}
				n, err := saveFile(*out, 0o600, download, nil)
				if err != nil {
					return err
				}
				return c.printValue(object{{"path", *out}, {"format", format}, {"size_bytes", n}})
			}
		}),
		leaf("import", "<file>", "import an exported log for viewing", plain(func(c *call) error {
			f, err := os.Open(c.args[0])
			if err != nil {
				return usagef("%v", err)
			}
			defer f.Close()
			if c.g.DryRun {
				return c.apply(write{action: "audit.import", path: logs + "/import", body: map[string]any{"file": c.args[0]}})
			}
			resp, err := c.send(request{method: http.MethodPost, path: logs + "/import", body: f,
				header: map[string]string{"Content-Type": "application/x-ndjson"}})
			if err != nil {
				return err
			}
			raw, err := readJSON(resp)
			if err != nil {
				return err
			}
			return c.print(raw)
		})),
		leaf("clear", "", "delete the whole log", plain(func(c *call) error {
			return c.apply(write{action: "audit.clear", method: http.MethodDelete, path: logs, confirm: true, serverDryRun: true})
		})),
	)
}
