package launcher

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

const settingsKey = "launcher.config"

const (
	PVFNone    = "none"
	PVFVerify  = "verify"
	PVFEncrypt = "encrypt"
)

const (
	defaultExeName = "aradgate-launcher.exe"
	maxExeName     = 64
	clientDir      = "aradgate/"
	assistBinary   = "ijl15-x86.dll"
	gameLoginHost  = "start.dnf.tw"
	maxHostname    = 253
)

type AssistDefaults struct {
	Enabled        bool `json:"enabled"`
	AllowHotkeys   bool `json:"allow_hotkeys"`
	SkipRoom       bool `json:"skip_room"`
	AutoPickup     bool `json:"auto_pickup"`
	OpenWarehouse  bool `json:"open_warehouse"`
	RepairAll      bool `json:"repair_all"`
	RepairEquipped bool `json:"repair_equipped"`
	Disassemble    bool `json:"disassemble"`
	Sell           bool `json:"sell"`
	EpicNoConfirm  bool `json:"epic_no_confirm"`
	SSSRating      bool `json:"sss_rating"`
}

type ChannelEntry struct {
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port"`
}

type Config struct {
	ServerName          string         `json:"server_name"`
	GatewayURL          string         `json:"gateway_url"`
	GameHost            string         `json:"game_host"`
	Announcement        string         `json:"announcement"`
	AnnouncementEnabled bool           `json:"announcement_enabled"`
	HotUpdateEnabled    bool           `json:"hot_update_enabled"`
	HotUpdatePVF        bool           `json:"hot_update_pvf"`
	IncludeAssist       bool           `json:"include_assist"`
	AssistDefaults      AssistDefaults `json:"assist_defaults"`
	Channels            []ChannelEntry `json:"channels"`
	DNFExecutable       string         `json:"dnf_executable"`
	IncludePublicKey    bool           `json:"include_publickey"`
	LauncherExeName     string         `json:"launcher_exe_name"`
	PVFProtection       string         `json:"pvf_protection"`
}

func defaultConfig(publicURL string) Config {
	return Config{
		ServerName: "AradGate 70", GatewayURL: publicURL, AnnouncementEnabled: true,
		HotUpdatePVF: true, IncludeAssist: true,
		AssistDefaults: AssistDefaults{true, true, true, true, true, true, true, true, true, true, true},
		Channels:       []ChannelEntry{}, DNFExecutable: "DNF.exe",
		LauncherExeName: defaultExeName, PVFProtection: PVFNone,
	}
}

func (c *Config) validate() error {
	c.ServerName = strings.TrimSpace(c.ServerName)
	if n := len([]rune(c.ServerName)); n == 0 || n > 64 {
		return apperr.BadRequest("server_name must have 1-64 characters")
	}
	c.GatewayURL = strings.TrimRight(strings.TrimSpace(c.GatewayURL), "/")
	u, err := url.Parse(c.GatewayURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return apperr.BadRequest("gateway_url must be an http(s) URL such as http://gate.example.com:8080")
	}
	c.GameHost = strings.TrimSuffix(strings.TrimSpace(c.GameHost), ".")
	if strings.EqualFold(c.GameHost, gameLoginHost) {
		return apperr.BadRequest("game_host must not be " + gameLoginHost + ", the name being redirected")
	}
	if c.GameHost != "" && !validGameHost(c.GameHost) {
		return apperr.BadRequest("game_host must be a plain host name or IPv4 address such as game.example.com, without scheme, port or path")
	}
	if len(c.Announcement) > 16<<10 {
		return apperr.BadRequest("announcement is too long")
	}
	if c.DNFExecutable == "" {
		c.DNFExecutable = "DNF.exe"
	}
	if strings.ContainsAny(c.DNFExecutable, windowsReservedChars) || !strings.HasSuffix(strings.ToLower(c.DNFExecutable), ".exe") {
		return apperr.BadRequest("dnf_executable must be a plain .exe file name")
	}
	if c.LauncherExeName = strings.TrimSpace(c.LauncherExeName); c.LauncherExeName == "" {
		c.LauncherExeName = defaultExeName
	}
	if !validExeName(c.LauncherExeName) {
		return apperr.BadRequest("launcher_exe_name must be a plain .exe file name of at most 64 characters")
	}
	if strings.EqualFold(c.LauncherExeName, c.DNFExecutable) {
		return apperr.BadRequest("launcher_exe_name must differ from dnf_executable, or the launcher would replace the game")
	}
	switch c.PVFProtection {
	case "":
		c.PVFProtection = PVFNone
	case PVFNone, PVFVerify, PVFEncrypt:
	default:
		return apperr.BadRequest(`pvf_protection must be "none", "verify" or "encrypt"`)
	}
	if c.Channels == nil {
		c.Channels = []ChannelEntry{}
	}
	for _, ch := range c.Channels {
		if ch.Name == "" || ch.Host == "" || ch.Port < 1 || ch.Port > 65535 {
			return apperr.BadRequest("every channel needs a name, host and port")
		}
	}
	return nil
}

const windowsReservedChars = `/\:*?"<>|`

var windowsReservedNames = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])$`)

func validExeName(name string) bool {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxExeName ||
		strings.ContainsAny(name, windowsReservedChars) || strings.ContainsFunc(name, unicode.IsControl) || !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return false
	}
	base := strings.TrimSpace(name[:len(name)-len(".exe")])
	device, _, _ := strings.Cut(base, ".")
	return strings.Trim(base, ".") != "" && !windowsReservedNames.MatchString(strings.TrimSpace(device))
}

var (
	hostnamePattern = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.|$))+$`)
	numericTLD      = regexp.MustCompile(`(^|\.)[0-9]+$`)
)

func validGameHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Is4()
	}
	return len(host) <= maxHostname && !strings.HasSuffix(host, ".") && hostnamePattern.MatchString(host) && !numericTLD.MatchString(host)
}

type Service struct {
	mu        sync.Mutex
	store     *sqlite.Store
	binsDir   string
	publicURL string
	publicPEM func() string

	backgrounds *BackgroundStore
}

func NewService(store *sqlite.Store, backgrounds *BackgroundStore, binsDir, publicURL string, publicPEM func() string) *Service {
	return &Service{store: store, backgrounds: backgrounds, binsDir: binsDir, publicURL: publicURL, publicPEM: publicPEM}
}

func (s *Service) Backgrounds() *BackgroundStore { return s.backgrounds }

func (s *Service) Config(ctx context.Context) (Config, error) {
	c := defaultConfig(s.publicURL)
	_, err := s.store.GetSetting(ctx, settingsKey, &c)
	return c, err
}

func (s *Service) UpdateConfig(ctx context.Context, patch []byte) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.Config(ctx)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(patch, &c); err != nil {
		return c, apperr.BadRequest("invalid launcher configuration: " + err.Error())
	}
	if err := c.validate(); err != nil {
		return c, err
	}
	return c, s.store.SetSetting(ctx, settingsKey, c)
}

type BuildRequest struct {
	Arch             string          `json:"arch"`
	ServerName       string          `json:"server_name"`
	GatewayURL       string          `json:"gateway_url"`
	GameHost         *string         `json:"game_host"`
	Announcement     *string         `json:"announcement"`
	HotUpdateEnabled bool            `json:"hot_update_enabled"`
	IncludeAssist    *bool           `json:"include_assist"`
	AssistDefaults   json.RawMessage `json:"assist_defaults"`
	IncludePublicKey *bool           `json:"include_publickey"`
	LauncherExeName  *string         `json:"launcher_exe_name"`
	PVFProtection    *string         `json:"pvf_protection"`
}

type clientConfig struct {
	Version             int            `json:"version"`
	ServerName          string         `json:"server_name"`
	GatewayURL          string         `json:"gateway_url"`
	GameHost            string         `json:"game_host"`
	Announcement        string         `json:"announcement"`
	AnnouncementEnabled bool           `json:"announcement_enabled"`
	HotUpdateEnabled    bool           `json:"hot_update_enabled"`
	AssistEnabled       bool           `json:"assist_enabled"`
	DNFExecutable       string         `json:"dnf_executable"`
	PVFProtection       string         `json:"pvf_protection"`
	Channels            []ChannelEntry `json:"channels"`
}

type zipEntry struct {
	name string
	file *os.File
	data []byte
}

type Package struct {
	Filename string
	entries  []zipEntry
}

func (p *Package) Close() {
	for _, e := range p.entries {
		if e.file != nil {
			_ = e.file.Close()
		}
	}
}

func (s *Service) Prepare(ctx context.Context, req BuildRequest) (*Package, error) {
	if req.Arch != "amd64" && req.Arch != "arm64" {
		return nil, apperr.BadRequest(`arch must be "amd64" or "arm64"`)
	}
	c, err := s.Config(ctx)
	if err != nil {
		return nil, err
	}
	c.ServerName, c.GatewayURL, c.HotUpdateEnabled = req.ServerName, req.GatewayURL, req.HotUpdateEnabled
	if req.GameHost != nil {
		c.GameHost = *req.GameHost
	}
	if req.Announcement != nil {
		c.Announcement = *req.Announcement
	}
	if req.IncludeAssist != nil {
		c.IncludeAssist = *req.IncludeAssist
	}
	if len(req.AssistDefaults) > 0 {
		if err := json.Unmarshal(req.AssistDefaults, &c.AssistDefaults); err != nil {
			return nil, apperr.BadRequest("invalid assist_defaults: " + err.Error())
		}
	}
	if req.IncludePublicKey != nil {
		c.IncludePublicKey = *req.IncludePublicKey
	}
	if req.LauncherExeName != nil {
		c.LauncherExeName = *req.LauncherExeName
	}
	if req.PVFProtection != nil {
		c.PVFProtection = *req.PVFProtection
	}
	if err := c.validate(); err != nil {
		return nil, err
	}

	pkg := &Package{Filename: "aradgate-launcher-windows-" + req.Arch + ".zip"}
	if err := s.collect(pkg, c, req.Arch); err != nil {
		pkg.Close()
		return nil, err
	}
	return pkg, nil
}

func (s *Service) collect(pkg *Package, c Config, arch string) error {
	binary := "aradgate-launcher-windows-" + arch + ".exe"
	exe, err := os.Open(filepath.Join(s.binsDir, binary))
	if errors.Is(err, os.ErrNotExist) {
		return apperr.New(503, "LAUNCHER_BINARY_MISSING", binary+" is not bundled with this server build")
	}
	if err != nil {
		return err
	}
	pkg.entries = append(pkg.entries, zipEntry{name: c.LauncherExeName, file: exe})

	launcherJSON, err := json.MarshalIndent(clientConfig{
		Version: 1, ServerName: c.ServerName, GatewayURL: c.GatewayURL, GameHost: c.GameHost,
		Announcement: c.Announcement, AnnouncementEnabled: c.AnnouncementEnabled,
		HotUpdateEnabled: c.HotUpdateEnabled, AssistEnabled: c.IncludeAssist,
		DNFExecutable: c.DNFExecutable, PVFProtection: c.PVFProtection, Channels: c.Channels,
	}, "", "  ")
	if err != nil {
		return err
	}
	pkg.entries = append(pkg.entries, zipEntry{name: clientDir + "launcher.json", data: append(launcherJSON, '\n')})

	if b := s.backgrounds.Get(); b.SHA256 != "" {
		pkg.entries = append(pkg.entries, zipEntry{name: clientDir + "background.img", data: b.Data})
	}

	dllRequired := c.PVFProtection == PVFEncrypt || c.GameHost != ""
	if c.IncludeAssist || dllRequired {
		var features AssistDefaults
		if c.IncludeAssist {
			features = c.AssistDefaults
		}
		pkg.entries = append(pkg.entries, zipEntry{name: clientDir + "aradgate_assist.ini", data: []byte(assistINI(features, c.GameHost))})
		dll, err := os.Open(filepath.Join(s.binsDir, assistBinary))
		switch {
		case err == nil:
			pkg.entries = append(pkg.entries, zipEntry{name: clientDir + "assist_x86.dll", file: dll})
		case !errors.Is(err, os.ErrNotExist):
			return err
		case dllRequired:
			return apperr.New(503, "ASSIST_BINARY_MISSING", assistBinary+" is not bundled with this server build, so clients could not read an encrypted PVF or redirect to game_host")
		}
	}
	if c.IncludePublicKey {
		pkg.entries = append(pkg.entries, zipEntry{name: "publickey.pem", data: []byte(s.publicPEM())})
	}
	return nil
}

func (p *Package) WriteZIP(w io.Writer) error {
	zw := zip.NewWriter(w)
	now := time.Now()
	for _, e := range p.entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: now}
		h.SetMode(0o644)
		dst, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if e.file != nil {
			_, err = io.Copy(dst, e.file)
		} else {
			_, err = dst.Write(e.data)
		}
		if err != nil {
			return fmt.Errorf("add %s: %w", e.name, err)
		}
	}
	return zw.Close()
}

func assistINI(a AssistDefaults, gameHost string) string {
	b := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	ini := fmt.Sprintf(`[general]
enabled=%d
allow_hotkeys=%d
config_reload_ms=1000

[features]
skip_room=%d
auto_pickup=%d
open_warehouse=%d
repair_all=%d
repair_equipped=%d
disassemble=%d
sell=%d
epic_no_confirm=%d
sss_rating=%d

[hotkeys]
; Windows Virtual-Key codes (e.g. VK_F1=112 .. VK_F8=119)
open_warehouse=113
repair_all=114
repair_equipped=115
disassemble=116
sell=117
auto_pickup_toggle=118
; skip_room uses ALT + Arrow keys (Up/Down/Left/Right) inside dungeon
`, b(a.Enabled), b(a.AllowHotkeys), b(a.SkipRoom), b(a.AutoPickup), b(a.OpenWarehouse), b(a.RepairAll),
		b(a.RepairEquipped), b(a.Disassemble), b(a.Sell), b(a.EpicNoConfirm), b(a.SSSRating))
	if gameHost != "" {
		ini += "\n[network]\ngame_host=" + gameHost + "\n"
	}
	return strings.ReplaceAll(ini, "\n", "\r\n")
}
