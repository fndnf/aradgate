package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const defaultScopes = "gm:read,gm:write,ops:pvf,ops:channel,ops:launcher,bot:manage,audit:manage"

func loginCommand() *command {
	return leaf("login", "[server_url]", "authorize this device in the browser (password + TOTP)", func(fs *flag.FlagSet) runFunc {
		scopes := fs.String("scopes", defaultScopes, "comma separated `scopes` to request")
		noBrowser := fs.Bool("no-browser", false, "only print the authorization link")
		return func(c *call) error { return c.login(splitList(*scopes), !*noBrowser) }
	})
}

func splitList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
}

func (c *call) login(scopes []string, browser bool) error {
	base, err := c.loginURL()
	if err != nil {
		return err
	}
	cfg, err := c.app.loadConfig()
	if err != nil {
		return err
	}
	if err := c.app.saveConfig(cfg); err != nil {
		return err
	}
	if u, err := url.Parse(base); err == nil && u.Scheme == "http" && !isLocal(u.Hostname()) {
		c.notef("warning: %s is not encrypted; prefer https:// outside a trusted network", base)
	}

	conn := &connection{base: base}
	host, _ := os.Hostname()
	raw, err := c.app.post(c.ctx, conn, "/api/v1/cli-auth/start", map[string]any{
		"device_name":      strings.TrimSpace(host + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"),
		"requested_scopes": scopes,
	})
	if err != nil {
		return err
	}
	var dev struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURL string `json:"verification_url"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.Unmarshal(raw, &dev); err != nil || dev.DeviceCode == "" || dev.UserCode == "" {
		return &Error{Exit: ExitError, Code: "INVALID_RESPONSE", Message: "the server sent an invalid device authorization"}
	}
	if dev.ExpiresIn <= 0 {
		dev.ExpiresIn = 600
	}
	if dev.Interval <= 0 {
		dev.Interval = 2
	}
	c.notef("\nConfirmation code:  %s\nOpen this link:     %s\n", dev.UserCode, dev.VerificationURL)
	c.notef("Log in with password and TOTP, compare the code, then approve. The code expires in %d minutes.", (dev.ExpiresIn+59)/60)
	if u, err := url.Parse(dev.VerificationURL); browser && err == nil && (u.Scheme == "http" || u.Scheme == "https") && c.app.hasDesktop() {
		if err := c.app.OpenBrowser(u.String()); err != nil {
			c.notef("The browser could not be started; open the link yourself.")
		}
	}
	c.notef("Waiting for approval...")

	res, err := c.awaitApproval(conn, dev.DeviceCode, time.Duration(dev.Interval)*time.Second, time.Duration(dev.ExpiresIn)*time.Second)
	if err != nil {
		return err
	}
	if cfg, err = c.app.loadConfig(); err == nil {
		cfg.Profiles[c.g.Profile] = &Profile{ServerURL: base, Token: res.Token, TokenName: res.Name, Scopes: res.Scopes, ExpiresAt: res.ExpiresAt}
		err = c.app.saveConfig(cfg)
	}
	if err != nil {
		return fmt.Errorf("approved, but the token could not be saved (revoke %q in the Web console and log in again): %w", res.Name, err)
	}
	if !c.g.profileSet && (c.app.Getenv(envToken) != "" || c.app.Getenv(envURL) != "") {
		c.notef("note: %s/%s are set and take precedence over this login", envURL, envToken)
	}
	return c.printValue(object{
		{"status", "approved"}, {"profile", c.g.Profile}, {"server_url", base},
		{"token_name", res.Name}, {"scopes", res.Scopes}, {"expires_at", res.ExpiresAt},
	})
}

type approval struct {
	Status    string     `json:"status"`
	Token     string     `json:"token"`
	Name      string     `json:"name"`
	Scopes    []string   `json:"scopes"`
	ExpiresAt *time.Time `json:"expires_at"`
}

func (c *call) awaitApproval(conn *connection, deviceCode string, interval, lifetime time.Duration) (*approval, error) {
	expired := &Error{Exit: ExitAuth, Code: "LOGIN_EXPIRED", Message: "the confirmation code expired", Hint: loginHint(c.g, conn.base)}
	for waited := time.Duration(0); waited <= lifetime; waited += interval {
		if err := c.app.Sleep(c.ctx, interval); err != nil {
			return nil, err
		}
		raw, err := c.app.post(c.ctx, conn, "/api/v1/cli-auth/poll", map[string]any{"device_code": deviceCode})
		if err != nil {
			var e *Error
			if c.ctx.Err() == nil && errors.As(err, &e) && (e.Status == 0 || e.Status == http.StatusTooManyRequests || e.Status >= 500) {
				continue
			}
			return nil, err
		}
		var res approval
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, &Error{Exit: ExitError, Code: "INVALID_RESPONSE", Message: "the server sent an invalid login status"}
		}
		switch res.Status {
		case "pending":
		case "approved":
			if res.Token == "" {
				return nil, expired
			}
			return &res, nil
		case "denied":
			return nil, &Error{Exit: ExitAuth, Code: "LOGIN_DENIED", Message: "the administrator denied this login"}
		default:
			return nil, expired
		}
	}
	return nil, expired
}

func (a *App) post(ctx context.Context, conn *connection, path string, body any) ([]byte, error) {
	c := &call{app: a, ctx: ctx, g: &globals{}, conn: conn}
	return c.request(http.MethodPost, path, nil, body)
}

func (c *call) loginURL() (string, error) {
	if len(c.args) > 0 {
		return parseServerURL(c.args[0])
	}
	conn, err := c.app.resolveConnection(c.g)
	if err != nil {
		return "", err
	}
	if conn.base != "" {
		c.notef("Using server %s", conn.base)
		return conn.base, nil
	}
	missing := usagef("no server URL given")
	missing.Hint = loginHint(c.g, "")
	if f, ok := c.app.Stdin.(*os.File); ok {
		if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return "", missing
		}
	}
	fmt.Fprint(c.app.Stderr, "AradGate server URL (e.g. http://gate.example.com:8080): ")
	line, _ := bufio.NewReader(c.app.Stdin).ReadString('\n')
	if strings.TrimSpace(line) == "" {
		return "", missing
	}
	return parseServerURL(line)
}

func isLocal(host string) bool {
	return host == "localhost" || host == "::1" || strings.HasPrefix(host, "127.")
}

func (a *App) hasDesktop() bool {
	return desktopAvailable(runtime.GOOS, a.Getenv)
}

func desktopAvailable(goos string, getenv func(string) string) bool {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return false
	}
	return goos == "darwin" || goos == "windows" || getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

func openBrowser(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func logoutCommand() *command {
	return leaf("logout", "", "forget the saved token of a profile", plain(func(c *call) error {
		cfg, err := c.app.loadConfig()
		if err != nil {
			return err
		}
		p := cfg.Profiles[c.g.Profile]
		loggedIn := p != nil && p.Token != ""
		out := object{{"profile", c.g.Profile}, {"logged_out", loggedIn}}
		if loggedIn {
			cfg.Profiles[c.g.Profile] = &Profile{ServerURL: p.ServerURL}
			if err := c.app.saveConfig(cfg); err != nil {
				return err
			}
			out = append(out, field{"server_url", p.ServerURL})
			c.notef("The token was removed from this device. Revoke %q in the Web console to invalidate it on the server.", p.TokenName)
		}
		if c.app.Getenv(envToken) != "" {
			c.notef("note: %s is still set and keeps this shell authenticated", envToken)
		}
		return c.printValue(out)
	}))
}

func statusCommand() *command {
	return leaf("status", "", "check the login and the server", plain(func(c *call) error {
		conn, err := c.app.resolveConnection(c.g)
		if err != nil {
			return err
		}
		out := object{{"authenticated", false}, {"profile", c.g.Profile}, {"server_url", conn.base}, {"cli_version", Version}}
		unauthenticated := func(e *Error) error {
			if c.g.JSON {
				if err := c.printValue(append(out, field{"code", e.Code}, field{"message", e.Message}, field{"hint", e.Hint})); err != nil {
					return err
				}
			}
			return e
		}
		if conn.base == "" {
			return unauthenticated(notLoggedIn(c.g, ""))
		}
		ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
		defer cancel()
		get := func(conn *connection, path string) (any, error) {
			resp, err := c.app.send(ctx, conn, request{method: http.MethodGet, path: path})
			if err != nil {
				return nil, authHint(c.g, conn, err)
			}
			raw, err := readJSON(resp)
			if err != nil {
				return nil, err
			}
			return decodeOrdered(raw)
		}
		server, err := get(&connection{base: conn.base}, "/api/v1/public/status")
		if err != nil {
			if conn.token == "" {
				return unauthenticated(notLoggedIn(c.g, conn.base))
			}
			return err
		}
		out = append(out, field{"server", server})
		if conn.token == "" {
			return unauthenticated(notLoggedIn(c.g, conn.base))
		}
		actor, err := get(conn, "/api/v1/auth/me")
		if err != nil {
			var e *Error
			if errors.As(err, &e) && e.Exit == ExitAuth {
				return unauthenticated(e)
			}
			return err
		}
		out[0].val = true
		return c.printValue(append(out, field{"token_source", conn.tokenFrom}, field{"actor", actor}))
	}))
}
