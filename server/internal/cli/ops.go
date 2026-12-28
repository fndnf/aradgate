package cli

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const ops = "/api/v1/ops"

func pvfCommands() *command {
	deploy := func(action, summary string) *command {
		return leaf(action, "<version_id>", summary, func(fs *flag.FlagSet) runFunc {
			restart := fs.Bool("restart", false, "restart the game channel afterwards")
			return func(c *call) error { return c.deployPVF(action, *restart) }
		})
	}
	return group("pvf", "Script.pvf versions",
		leaf("list", "", "list archived versions and the live file", plain(func(c *call) error {
			return c.show(ops+"/pvf/versions", nil)
		})),
		leaf("upload", "<file>", "archive a PVF without deploying it", func(fs *flag.FlagSet) runFunc {
			note := fs.String("note", "", "version note")
			return func(c *call) error { return c.uploadPVF(c.args[0], *note) }
		}),
		leaf("download", "<version_id|live>", "save the plaintext PVF of a version or the live file", func(fs *flag.FlagSet) runFunc {
			var out string
			fs.StringVar(&out, "out", "", "output `file`")
			fs.StringVar(&out, "o", "", "short for --out `file`")
			return func(c *call) error {
				if out == "" {
					return usagef("--out is required")
				}
				return c.downloadPVF(c.args[0], out)
			}
		}),
		deploy("deploy", "back up the live PVF and deploy a version"),
		deploy("rollback", "put an earlier version live again"),
		protectionCommands(),
	)
}

func protectionCommands() *command {
	const path = ops + "/pvf/protection"
	return group("protection", "optional protection of the clients' Script.pvf",
		leaf("get", "", "show the mode, key fingerprint and hashes", plain(func(c *call) error { return c.show(path, nil) })),
		leaf("set", "", "change the mode", func(fs *flag.FlagSet) runFunc {
			mode := fs.String("mode", "", "none, verify (compare hashes) or encrypt (distribute it encrypted)")
			return func(c *call) error {
				if err := oneOf("--mode", *mode, "none", "verify", "encrypt"); err != nil {
					return err
				}
				return c.apply(write{action: "pvf.protection", method: http.MethodPut, path: path, body: map[string]any{"mode": *mode}, current: c.currentState(path)})
			}
		}),
		leaf("rotate-key", "", "replace the key; players have to download the PVF again", plain(func(c *call) error {
			return c.apply(write{action: "pvf.rotate-key", path: path + "/rotate-key", confirm: true, current: c.currentState(path)})
		})),
		leaf("export", "", "save the encrypted Script.pvf for distribution", func(fs *flag.FlagSet) runFunc {
			var out string
			fs.StringVar(&out, "out", "", "output `file`")
			fs.StringVar(&out, "o", "", "short for --out `file`")
			return func(c *call) error {
				if out == "" {
					return usagef("--out is required")
				}
				return c.exportPVF(out)
			}
		}),
	)
}

func (c *call) currentState(path string) func() (any, bool, error) {
	return func() (any, bool, error) {
		raw, err := c.request(http.MethodGet, path, nil, nil)
		return json.RawMessage(raw), err == nil, err
	}
}

func (c *call) exportPVF(out string) error {
	resp, err := c.send(request{method: http.MethodGet, path: ops + "/pvf/export-encrypted", header: map[string]string{"Accept": "application/octet-stream"}})
	if err != nil {
		return err
	}
	return c.savePVF(resp, out, io.Discard, nil)
}

func (c *call) downloadPVF(id, out string) error {
	resp, err := c.send(request{method: http.MethodGet, path: ops + "/pvf/versions/" + url.PathEscape(id) + "/download", header: map[string]string{"Accept": "application/octet-stream"}})
	if err != nil {
		return err
	}
	return c.savePVF(resp, out, &progressWriter{c: c, verb: "downloaded", total: resp.ContentLength}, object{{"version_id", id}})
}

func (c *call) savePVF(resp *http.Response, out string, progress io.Writer, result object) error {
	defer resp.Body.Close()
	h := sha256.New()
	n, err := saveFile(out, 0o644, func(w io.Writer) error {
		if _, err := io.Copy(io.MultiWriter(w, h, progress), resp.Body); err != nil {
			return fmt.Errorf("the download was interrupted: %w", err)
		}
		sum := hex.EncodeToString(h.Sum(nil))
		if want := strings.Trim(resp.Header.Get("ETag"), `"`); want != sum {
			return fmt.Errorf("the download is damaged: SHA-256 %s, expected %q", sum, want)
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	return c.printValue(append(result, object{{"path", out}, {"size_bytes", n}, {"sha256", hex.EncodeToString(h.Sum(nil))}}...))
}

func (c *call) uploadPVF(path, note string) error {
	f, err := os.Open(path)
	if err != nil {
		return usagef("%v", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return usagef("%s is not a regular, non-empty file", path)
	}
	if c.g.DryRun {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return err
		}
		return c.apply(write{action: "pvf.upload", path: ops + "/pvf/versions", body: map[string]any{
			"file": filepath.Base(path), "size_bytes": info.Size(), "sha256": hex.EncodeToString(h.Sum(nil)), "note": note,
		}})
	}

	pr, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	done := make(chan struct{})
	defer func() {
		pr.Close()
		<-done
	}()
	go func() {
		defer close(done)
		pw.CloseWithError(func() error {
			if err := form.WriteField("note", note); err != nil {
				return err
			}
			part, err := form.CreateFormFile("file", filepath.Base(path))
			if err != nil {
				return err
			}
			h := sha256.New()
			progress := &progressWriter{c: c, verb: "uploaded", total: info.Size()}
			if _, err := io.Copy(io.MultiWriter(part, h, progress), f); err != nil {
				return err
			}
			if err := form.WriteField("sha256", hex.EncodeToString(h.Sum(nil))); err != nil {
				return err
			}
			return form.Close()
		}())
	}()
	resp, err := c.send(request{method: http.MethodPost, path: ops + "/pvf/versions", body: pr, header: map[string]string{
		"Content-Type": form.FormDataContentType(),
		"Expect":       "100-continue",
	}})
	if err != nil {
		return err
	}
	raw, err := readJSON(resp)
	if err != nil {
		return err
	}
	return c.print(raw)
}

type progressWriter struct {
	c           *call
	verb        string
	total, done int64
	step        int64
}

func (p *progressWriter) Write(b []byte) (int, error) {
	if p.total <= 0 {
		return len(b), nil
	}
	p.done += int64(len(b))
	if step := p.done * 10 / p.total; step > p.step {
		p.step = step
		p.c.notef("%s %d%% (%d of %d MiB)", p.verb, step*10, p.done>>20, p.total>>20)
	}
	return len(b), nil
}

func (c *call) deployPVF(action string, restart bool) error {
	raw, err := c.execute(write{
		action: "pvf." + action, path: ops + "/pvf/versions/" + url.PathEscape(c.args[0]) + "/" + action,
		body: map[string]any{"restart_channel": restart}, confirm: true, serverDryRun: true,
	})
	if err != nil {
		return err
	}
	if err := c.print(raw); err != nil || c.g.DryRun {
		return err
	}
	var res struct {
		Restart *struct {
			OK      bool            `json:"ok"`
			Code    string          `json:"code"`
			Error   string          `json:"error"`
			Details json.RawMessage `json:"details"`
		} `json:"restart"`
	}
	if json.Unmarshal(raw, &res) == nil && res.Restart != nil && !res.Restart.OK {
		return &Error{Exit: ExitError, Code: res.Restart.Code, Details: res.Restart.Details,
			Message: "the PVF is live, but the channel restart failed: " + res.Restart.Error,
			Hint:    "do not deploy again; check `aradgate channel status`, then run `aradgate channel restart --yes`"}
	}
	c.notef("Next: check the channel startup with `aradgate channel logs`; undo with `aradgate pvf rollback <version_id>`.")
	return nil
}

func channelCommands() *command {
	return group("channel", "game channel container",
		leaf("status", "", "show container and database health", plain(func(c *call) error {
			return c.show(ops+"/channel/status", nil)
		})),
		leaf("restart", "", "restart the game channel", func(fs *flag.FlagSet) runFunc {
			mode := fs.String("mode", "", "exec or restart; the server setting if omitted")
			return func(c *call) error {
				body := map[string]any{}
				if *mode != "" {
					if err := oneOf("--mode", *mode, "exec", "restart"); err != nil {
						return err
					}
					body["mode"] = *mode
				}
				return c.apply(write{action: "channel.restart", path: ops + "/channel/restart", body: body, confirm: true, serverDryRun: true})
			}
		}),
		leaf("logs", "", "show the container log", func(fs *flag.FlagSet) runFunc {
			tail := fs.Int("tail", 200, "number of latest lines")
			follow := fs.Bool("follow", false, "keep streaming until interrupted (one JSON object per line with --json)")
			return func(c *call) error {
				if err := atLeast(0, map[string]int{"tail": *tail}); err != nil {
					return err
				}
				q := url.Values{"tail": {strconv.Itoa(*tail)}}
				if *follow {
					q.Set("follow", "true")
					return c.followLogs(q)
				}
				raw, err := c.request(http.MethodGet, ops+"/channel/logs", q, nil)
				if err != nil || c.g.JSON {
					if err == nil {
						err = c.print(raw)
					}
					return err
				}
				var res struct {
					Lines []logLine `json:"lines"`
				}
				if err := json.Unmarshal(raw, &res); err != nil {
					return err
				}
				w := bufio.NewWriter(c.app.Stdout)
				for _, l := range res.Lines {
					fmt.Fprintln(w, stripTerminalControls(l.Line))
				}
				return w.Flush()
			}
		}),
	)
}

type logLine struct {
	Stream string `json:"stream"`
	Line   string `json:"line"`
}

func (c *call) followLogs(q url.Values) error {
	err := c.streamLogs(q)
	if errors.Is(c.ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}

func (c *call) streamLogs(q url.Values) error {
	resp, err := c.send(request{method: http.MethodGet, path: ops + "/channel/logs", query: q,
		header: map[string]string{"Accept": "text/event-stream"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		return &Error{Exit: ExitError, Code: "INVALID_RESPONSE", Status: resp.StatusCode, Message: "the server did not start a log stream"}
	}
	ended := false
	err = readEvents(resp.Body, func(event string, data []byte) error {
		switch event {
		case "", "message":
			if c.g.JSON {
				_, err := fmt.Fprintf(c.app.Stdout, "%s\n", data)
				return err
			}
			var l logLine
			if err := json.Unmarshal(data, &l); err != nil {
				return fmt.Errorf("invalid log event: %w", err)
			}
			_, err := fmt.Fprintln(c.app.Stdout, stripTerminalControls(l.Line))
			return err
		case "end":
			ended = true
		case "stream-error":
			var m struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &m)
			return &Error{Exit: ExitError, Code: "LOG_STREAM_FAILED", Message: "the log stream failed: " + m.Message}
		}
		return nil
	})
	if err == nil && !ended {
		err = &Error{Exit: ExitError, Code: "LOG_STREAM_CLOSED", Message: "the server closed the log stream",
			Hint: "the server may be restarting or the token was revoked; check `aradgate status`"}
	}
	if err == nil {
		c.notef("The log stream ended: the container stopped or was restarted.")
	}
	return err
}

func readEvents(r io.Reader, handle func(event string, data []byte) error) error {
	br := bufio.NewReader(r)
	var event string
	var data []byte
	hasData := false
	for {
		line, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the stream was interrupted: %w", err)
		}
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 0 {
			if hasData {
				if err := handle(event, data); err != nil {
					return err
				}
			}
			event, data, hasData = "", nil, false
			continue
		}
		name, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(name) {
		case "event":
			event = string(value)
		case "data":
			if hasData {
				data = append(data, '\n')
			}
			data, hasData = append(data, value...), true
		}
	}
}

func launcherCommands() *command {
	return group("launcher", "Windows launcher packages",
		leaf("config", "", "show the saved launcher settings", plain(func(c *call) error {
			return c.show(ops+"/launcher/config", nil)
		})),
		leaf("build", "", "build a launcher ZIP for players", func(fs *flag.FlagSet) runFunc {
			arch := fs.String("arch", "", "amd64 (Windows x64) or arm64")
			out := fs.String("out", "", "output ZIP `path`")
			name := fs.String("server-name", "", "server name; the saved setting if omitted")
			gateway := fs.String("gateway-url", "", "gateway `URL` players connect to; the saved setting if omitted")
			gameHost := fs.String("game-host", "", "game server `host` or IPv4 that start.dnf.tw is redirected to, empty for none; the saved setting if omitted")
			noAssist := fs.Bool("no-assist", false, "leave out the client assist features")
			publicKey := fs.Bool("include-publickey", false, "pack publickey.pem; the saved setting if omitted")
			exeName := fs.String("exe-name", "", "`name` of the launcher .exe; the saved setting if omitted")
			protection := fs.String("pvf-protection", "", "none, verify or encrypt; the saved setting if omitted")
			return func(c *call) error {
				if err := oneOf("--arch", *arch, "amd64", "arm64"); err != nil {
					return err
				}
				if *out == "" {
					return usagef("--out is required")
				}
				extra := map[string]any{}
				if c.isSet("game-host") {
					extra["game_host"] = *gameHost
				}
				if c.isSet("include-publickey") {
					extra["include_publickey"] = *publicKey
				}
				if *exeName != "" {
					extra["launcher_exe_name"] = *exeName
				}
				if *protection != "" {
					if err := oneOf("--pvf-protection", *protection, "none", "verify", "encrypt"); err != nil {
						return err
					}
					extra["pvf_protection"] = *protection
				}
				return c.buildLauncher(*arch, *out, *name, *gateway, *noAssist, extra)
			}
		}),
	)
}

func (c *call) buildLauncher(arch, out, name, gateway string, noAssist bool, extra map[string]any) error {
	raw, err := c.request(http.MethodGet, ops+"/launcher/config", nil, nil)
	if err != nil {
		return err
	}
	var saved struct {
		ServerName       string `json:"server_name"`
		GatewayURL       string `json:"gateway_url"`
		HotUpdateEnabled bool   `json:"hot_update_enabled"`
		IncludeAssist    bool   `json:"include_assist"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	if name == "" {
		name = saved.ServerName
	}
	if gateway == "" {
		gateway = saved.GatewayURL
	}
	if gateway, err = parseServerURL(gateway); err != nil {
		return err
	}
	if u, err := url.Parse(gateway); err == nil && isLocal(u.Hostname()) {
		c.notef("warning: the gateway URL %s only works on the server itself; set --gateway-url to the address players use", gateway)
	}
	req := map[string]any{
		"arch": arch, "server_name": name, "gateway_url": gateway,
		"hot_update_enabled": saved.HotUpdateEnabled, "include_assist": saved.IncludeAssist && !noAssist,
	}
	maps.Copy(req, extra)
	path := ops + "/launcher/build"
	if c.g.DryRun {
		return c.apply(write{action: "launcher.build", path: path, body: req})
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
	defer cancel()
	resp, err := c.sendContext(ctx, request{method: http.MethodPost, path: path, body: bytes.NewReader(body),
		header: map[string]string{"Content-Type": "application/json", "Accept": "application/zip"}})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h := sha256.New()
	files := []string{}
	n, err := saveFile(out, 0o644, func(w io.Writer) error {
		if _, err := io.Copy(io.MultiWriter(w, h), resp.Body); err != nil {
			return fmt.Errorf("the download was interrupted: %w", err)
		}
		return nil
	}, func(tmp string) error {
		zr, err := zip.OpenReader(tmp)
		if err != nil {
			return fmt.Errorf("the server did not return a valid ZIP: %w", err)
		}
		for _, f := range zr.File {
			files = append(files, f.Name)
		}
		return zr.Close()
	})
	if err != nil {
		return err
	}
	return c.printValue(object{
		{"path", out}, {"arch", arch}, {"server_name", name}, {"gateway_url", gateway}, {"include_assist", req["include_assist"]},
		{"size_bytes", n}, {"sha256", hex.EncodeToString(h.Sum(nil))}, {"files", files},
	})
}

func botCommands() *command {
	const bot = "/api/v1/bot"
	return group("bot", "town bots",
		leaf("status", "", "show the engine status and bot list", plain(func(c *call) error { return c.show(bot+"/status", nil) })),
		leaf("start", "", "bring bots online", func(fs *flag.FlagSet) runFunc {
			count := fs.Int("count", 0, "number of bots")
			groupName := fs.String("group", "", "only bots of this `group`")
			return func(c *call) error {
				if err := atLeast(1, map[string]int{"count": *count}); err != nil {
					return err
				}
				body := map[string]any{"count": *count}
				if *groupName != "" {
					body["group"] = *groupName
				}
				return c.apply(write{action: "bot.start", path: bot + "/start", body: body})
			}
		}),
		leaf("stop", "", "take bots offline", func(fs *flag.FlagSet) runFunc {
			all := fs.Bool("all", false, "stop every bot")
			count := fs.Int("count", 0, "number of bots")
			return func(c *call) error {
				if *all == c.isSet("count") {
					return usagef("give either --all or --count")
				}
				if *all {
					return c.apply(write{action: "bot.stop", path: bot + "/stop", body: map[string]any{"all": true}})
				}
				if err := atLeast(1, map[string]int{"count": *count}); err != nil {
					return err
				}
				return c.apply(write{action: "bot.stop", path: bot + "/stop", body: map[string]any{"count": *count}})
			}
		}),
		leaf("say", "<text>...", "let online bots speak in town", plain(func(c *call) error {
			text := strings.Join(c.args, " ")
			if strings.TrimSpace(text) == "" {
				return usagef("the text must not be empty")
			}
			return c.apply(write{action: "bot.say", path: bot + "/say", body: map[string]any{"text": text}})
		})),
	)
}
