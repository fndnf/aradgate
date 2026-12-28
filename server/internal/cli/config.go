package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultProfile = "default"
	envURL         = "ARADGATE_URL"
	envToken       = "ARADGATE_TOKEN"
)

type Profile struct {
	ServerURL string     `json:"server_url"`
	Token     string     `json:"token,omitempty"`
	TokenName string     `json:"token_name,omitempty"`
	Scopes    []string   `json:"scopes,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type configFile struct {
	Profiles map[string]*Profile `json:"profiles"`
}

func (a *App) configPath() (string, error) {
	base := a.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		home := a.Getenv("HOME")
		if home == "" {
			var err error
			if home, err = os.UserHomeDir(); err != nil {
				return "", fmt.Errorf("cannot locate the home directory: %w", err)
			}
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "aradgate", "config.json"), nil
}

func (a *App) loadConfig() (*configFile, error) {
	cfg := &configFile{Profiles: map[string]*Profile{}}
	path, err := a.configPath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("configuration file %s is damaged: %w", path, err)
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]*Profile{}
	}
	for name, p := range cfg.Profiles {
		if p == nil {
			delete(cfg.Profiles, name)
		}
	}
	return cfg, nil
}

func (a *App) saveConfig(cfg *configFile) error {
	path, err := a.configPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create configuration directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("protect configuration directory: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "config-*.tmp")
	if err != nil {
		return fmt.Errorf("write configuration: %w", err)
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(raw, '\n'))
	if err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("write configuration: %w", err)
	}
	return nil
}

func parseServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", usagef("invalid server URL %q: use a form such as http://gate.example.com:8080", raw)
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimRight(u.String(), "/"), nil
}

type connection struct {
	base, token string
	tokenFrom   string
}

func (a *App) resolveConnection(g *globals) (*connection, error) {
	type source struct{ name, url, token string }
	sources := []source{{"flag", g.URL, g.Token}}
	if !g.profileSet {
		sources = append(sources, source{"environment", a.Getenv(envURL), a.Getenv(envToken)})
	}
	cfg, err := a.loadConfig()
	if err != nil {
		return nil, err
	}
	if p := cfg.Profiles[g.Profile]; p != nil {
		sources = append(sources, source{"profile", p.ServerURL, p.Token})
	}
	out := &connection{}
	for i := range sources {
		if sources[i].url == "" {
			continue
		}
		if sources[i].url, err = parseServerURL(sources[i].url); err != nil {
			return nil, err
		}
		if out.base == "" {
			out.base = sources[i].url
		}
	}
	for _, s := range sources {
		if s.token != "" && (s.url == "" || s.url == out.base) {
			out.token, out.tokenFrom = strings.TrimSpace(s.token), s.name
			break
		}
	}
	return out, nil
}

func loginHint(g *globals, base string) string {
	if base == "" {
		base = "<server-url>"
	}
	s := "run `aradgate login " + base
	if g.Profile != defaultProfile {
		s += " --profile " + g.Profile
	}
	return s + "`"
}

func notLoggedIn(g *globals, base string) *Error {
	msg := "not logged in"
	if g.Profile != defaultProfile {
		msg += fmt.Sprintf(" (profile %q)", g.Profile)
	}
	return &Error{Exit: ExitAuth, Code: "UNAUTHENTICATED", Message: msg, Hint: loginHint(g, base)}
}

func (c *call) connect() (*connection, error) {
	if c.conn == nil {
		conn, err := c.app.resolveConnection(c.g)
		if err != nil {
			return nil, err
		}
		if conn.base == "" || conn.token == "" {
			return nil, notLoggedIn(c.g, conn.base)
		}
		c.conn = conn
	}
	return c.conn, nil
}
