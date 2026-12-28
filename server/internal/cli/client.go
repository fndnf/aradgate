package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	readTimeout  = 5 * time.Minute
	writeTimeout = 15 * time.Minute
)

func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.ExpectContinueTimeout = 5 * time.Second
	return &http.Client{
		Transport: t,
		// net/http would replay a redirected POST as a GET.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type request struct {
	method, path string
	query        url.Values
	header       map[string]string
	body         io.Reader
}

func (a *App) send(ctx context.Context, conn *connection, r request) (*http.Response, error) {
	target := conn.base + r.path
	if len(r.query) > 0 {
		target += "?" + r.query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target, r.body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "aradgate-cli/"+Version)
	req.Header.Set("Accept", "application/json")
	if conn.token != "" {
		req.Header.Set("Authorization", "Bearer "+conn.token)
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		return nil, transportError(ctx, r.method, conn.base, err)
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	return nil, responseError(resp)
}

func transportError(ctx context.Context, method, base string, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	e := &Error{Exit: ExitError, Code: "CONNECTION_FAILED", Message: fmt.Sprintf("cannot reach %s: %v", base, err)}
	var op *net.OpError
	if dial := errors.As(err, &op) && op.Op == "dial"; !dial && method != http.MethodGet {
		e.Hint = "the server may already have applied this request; check the current state before repeating it"
	}
	return e
}

func responseError(resp *http.Response) *Error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	}
	e := &Error{Exit: ExitError, Status: resp.StatusCode}
	if json.Unmarshal(raw, &body) == nil {
		e.Code, e.Message, e.Details = body.Code, body.Message, body.Details
	}
	if e.Code == "" {
		e.Code = "HTTP_ERROR"
	}
	if e.Message == "" {
		e.Message = "unexpected response " + resp.Status
	}
	switch {
	case resp.StatusCode/100 == 3:
		e.Code = "REDIRECTED"
		e.Message = "the server redirects to " + resp.Header.Get("Location")
		e.Hint = "log in with the address the server redirects to"
	case e.Code == "CHARACTER_ONLINE":
		e.Exit = ExitOnline
		e.Hint = "ask the player to log out completely and retry; --force-online --yes overrides the protection, but the game server may overwrite the change"
	case e.Code == "SETUP_REQUIRED":
		e.Hint = "open the server in a browser and create the administrator account"
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		e.Exit = ExitAuth
	case resp.StatusCode == http.StatusBadRequest, resp.StatusCode == http.StatusUnprocessableEntity,
		resp.StatusCode == http.StatusRequestEntityTooLarge:
		e.Exit = ExitUsage
	case resp.StatusCode == http.StatusTooManyRequests:
		if after := resp.Header.Get("Retry-After"); after != "" {
			e.Hint = "retry after " + after + " seconds"
		}
	}
	return e
}

func (c *call) send(r request) (*http.Response, error) {
	return c.sendContext(c.ctx, r)
}

func (c *call) sendContext(ctx context.Context, r request) (*http.Response, error) {
	conn, err := c.connect()
	if err != nil {
		return nil, err
	}
	resp, err := c.app.send(ctx, conn, r)
	return resp, authHint(c.g, conn, err)
}

func authHint(g *globals, conn *connection, err error) error {
	var e *Error
	if !errors.As(err, &e) || e.Exit != ExitAuth || e.Hint != "" {
		return err
	}
	e.Hint = loginHint(g, conn.base)
	var d struct {
		Scopes []string `json:"required_any_of"`
	}
	if json.Unmarshal(e.Details, &d) == nil && len(d.Scopes) > 0 {
		e.Hint += " and approve the scope " + strings.Join(d.Scopes, " or ")
	}
	if conn.tokenFrom == "environment" {
		e.Hint += "; the rejected token came from " + envToken + ", which takes precedence over saved logins"
	}
	return e
}

func (c *call) request(method, path string, query url.Values, body any) ([]byte, error) {
	timeout := readTimeout
	r := request{method: method, path: path, query: query}
	if method != http.MethodGet {
		timeout = writeTimeout
	}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r.body, r.header = bytes.NewReader(raw), map[string]string{"Content-Type": "application/json"}
	}
	ctx, cancel := context.WithTimeout(c.ctx, timeout)
	defer cancel()
	resp, err := c.sendContext(ctx, r)
	if err != nil {
		return nil, err
	}
	return readJSON(resp)
}

func readJSON(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("the response was interrupted: %w", err)
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return []byte(`{"ok":true}`), nil
	}
	if !json.Valid(raw) {
		return nil, &Error{Exit: ExitError, Code: "INVALID_RESPONSE", Status: resp.StatusCode,
			Message: "the server did not answer with JSON", Hint: "check that the URL points to an AradGate server"}
	}
	return raw, nil
}

func (c *call) show(path string, query url.Values) error {
	raw, err := c.request(http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	return c.print(raw)
}

type write struct {
	action       string
	method, path string
	body         map[string]any
	confirm      bool
	offline      bool
	serverDryRun bool
	current      func() (data any, found bool, err error)
}

func (c *call) checkConfirmed(what string) error {
	if c.g.Yes || c.g.DryRun {
		return nil
	}
	return &Error{Exit: ExitNeedsConfirm, Code: "CONFIRMATION_REQUIRED",
		Message: what + " is a high-risk operation and needs --yes",
		Hint:    "run the same command with --dry-run first to preview the impact"}
}

func (c *call) execute(w write) ([]byte, error) {
	if w.method == "" {
		w.method = http.MethodPost
	}
	if w.body == nil {
		w.body = map[string]any{}
	}
	if c.g.ForceOnline {
		if w.offline {
			w.body["force_online"] = true
			w.confirm = true
		} else {
			c.notef("note: --force-online has no effect on this command")
		}
	}
	if w.confirm {
		if err := c.checkConfirmed(w.action); err != nil {
			return nil, err
		}
	}
	if c.g.DryRun && !w.serverDryRun {
		return c.localPreview(w)
	}
	if c.g.DryRun {
		w.body["dry_run"] = true
	} else if w.confirm {
		w.body["confirm"] = true
	}
	raw, err := c.request(w.method, w.path, nil, w.body)
	if err != nil {
		return nil, err
	}
	if c.g.DryRun {
		var res struct {
			DryRun bool `json:"dry_run"`
		}
		if json.Unmarshal(raw, &res) != nil || !res.DryRun {
			return nil, &Error{Exit: ExitError, Code: "DRY_RUN_NOT_CONFIRMED", Details: raw,
				Message: "the server did not confirm the dry run, so the change may have been applied",
				Hint:    "check the current state and the operation log before continuing"}
		}
	}
	return raw, nil
}

func (c *call) apply(w write) error {
	raw, err := c.execute(w)
	if err != nil {
		return err
	}
	return c.print(raw)
}

func (c *call) localPreview(w write) ([]byte, error) {
	if _, ok := w.body["password"]; ok {
		w.body["password"] = "********"
	}
	preview := map[string]any{"request": map[string]any{"method": w.method, "path": w.path, "body": w.body}}
	warnings := []string{"previewed by the CLI without sending the change; the server has not validated it"}
	if w.offline {
		warnings = append(warnings, "the online state is only checked when the change is executed")
	}
	affected := 1
	if w.current != nil {
		data, found, err := w.current()
		if err != nil {
			return nil, err
		}
		preview["current"] = data
		if !found {
			affected = 0
			warnings = append(warnings, "the target was not found")
		}
	}
	return marshal(map[string]any{
		"dry_run": true, "action": w.action, "affected_count": affected, "warnings": warnings, "preview": preview,
	})
}

func (c *call) lookup(path, key string, value int64) func() (any, bool, error) {
	return func() (any, bool, error) {
		raw, err := c.request(http.MethodGet, path, nil, nil)
		if err != nil {
			return nil, false, err
		}
		v, err := decodeOrdered(raw)
		if err != nil {
			return nil, false, err
		}
		if o := findObject(v, key, fmt.Sprint(value)); o != nil {
			return o, true, nil
		}
		return nil, false, nil
	}
}
