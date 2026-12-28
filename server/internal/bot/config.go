package bot

import (
	"fmt"
	"math/rand/v2"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
)

type Config struct {
	Enabled             bool   `json:"enabled"`
	AutoOnlineOnRestart bool   `json:"auto_online_on_restart"`
	AutoOnlineCount     int    `json:"auto_online_count"`
	ChannelHost         string `json:"channel_host"`
	ChannelPort         int    `json:"channel_port"`
	RampPerSec          int    `json:"ramp_per_sec"`
	Zones               []Zone `json:"zones"`

	WalkEnabled        bool     `json:"walk_enabled"`
	WalkIntervalMinSec int      `json:"walk_interval_min_sec"`
	WalkIntervalMaxSec int      `json:"walk_interval_max_sec"`
	ChatEnabled        bool     `json:"chat_enabled"`
	ChatIntervalMinSec int      `json:"chat_interval_min_sec"`
	ChatIntervalMaxSec int      `json:"chat_interval_max_sec"`
	Phrases            []string `json:"phrases"`
}

type Zone struct {
	Name    string `json:"name"`
	Village uint8  `json:"village"`
	Area    uint8  `json:"area"`
	XMin    uint16 `json:"x_min"`
	XMax    uint16 `json:"x_max"`
	YMin    uint16 `json:"y_min"`
	YMax    uint16 `json:"y_max"`
}

func DefaultConfig() Config {
	return Config{
		ChannelHost: "127.0.0.1", ChannelPort: 10011, RampPerSec: 2,
		Zones:       []Zone{{Name: "默认城镇", Village: 1, Area: 0, XMin: 474, XMax: 785, YMin: 158, YMax: 256}},
		WalkEnabled: true, WalkIntervalMinSec: 5, WalkIntervalMaxSec: 20,
		ChatEnabled: true, ChatIntervalMinSec: 60, ChatIntervalMaxSec: 300,
		Phrases: []string{},
	}
}

type ConfigPatch struct {
	Enabled             *bool     `json:"enabled,omitempty"`
	AutoOnlineOnRestart *bool     `json:"auto_online_on_restart,omitempty"`
	AutoOnlineCount     *int      `json:"auto_online_count,omitempty"`
	ChannelHost         *string   `json:"channel_host,omitempty"`
	ChannelPort         *int      `json:"channel_port,omitempty"`
	RampPerSec          *int      `json:"ramp_per_sec,omitempty"`
	Zones               *[]Zone   `json:"zones,omitempty"`
	WalkEnabled         *bool     `json:"walk_enabled,omitempty"`
	WalkIntervalMinSec  *int      `json:"walk_interval_min_sec,omitempty"`
	WalkIntervalMaxSec  *int      `json:"walk_interval_max_sec,omitempty"`
	ChatEnabled         *bool     `json:"chat_enabled,omitempty"`
	ChatIntervalMinSec  *int      `json:"chat_interval_min_sec,omitempty"`
	ChatIntervalMaxSec  *int      `json:"chat_interval_max_sec,omitempty"`
	Phrases             *[]string `json:"phrases,omitempty"`
}

func set[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

func (p ConfigPatch) apply(c Config) Config {
	set(&c.Enabled, p.Enabled)
	set(&c.AutoOnlineOnRestart, p.AutoOnlineOnRestart)
	set(&c.AutoOnlineCount, p.AutoOnlineCount)
	set(&c.ChannelHost, p.ChannelHost)
	set(&c.ChannelPort, p.ChannelPort)
	set(&c.RampPerSec, p.RampPerSec)
	set(&c.Zones, p.Zones)
	set(&c.WalkEnabled, p.WalkEnabled)
	set(&c.WalkIntervalMinSec, p.WalkIntervalMinSec)
	set(&c.WalkIntervalMaxSec, p.WalkIntervalMaxSec)
	set(&c.ChatEnabled, p.ChatEnabled)
	set(&c.ChatIntervalMinSec, p.ChatIntervalMinSec)
	set(&c.ChatIntervalMaxSec, p.ChatIntervalMaxSec)
	set(&c.Phrases, p.Phrases)
	return c
}

const (
	maxRamp      = 50
	maxInterval  = 24 * 60 * 60
	maxZones     = 50
	maxPhrases   = 500
	MaxChatRunes = 100
)

var hostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

func (c *Config) normalize() error {
	bad := func(format string, args ...any) error { return apperr.BadRequest(fmt.Sprintf(format, args...)) }
	c.ChannelHost = strings.TrimSpace(c.ChannelHost)
	if net.ParseIP(c.ChannelHost) == nil && !hostname.MatchString(c.ChannelHost) {
		return bad("channel_host must be an IP address or host name")
	}
	for _, f := range []struct {
		name         string
		v, low, high int
	}{
		{"channel_port", c.ChannelPort, 1, 65535},
		{"ramp_per_sec", c.RampPerSec, 1, maxRamp},
		{"auto_online_count", c.AutoOnlineCount, 0, 100000},
		{"walk_interval_min_sec", c.WalkIntervalMinSec, 1, maxInterval},
		{"walk_interval_max_sec", c.WalkIntervalMaxSec, c.WalkIntervalMinSec, maxInterval},
		{"chat_interval_min_sec", c.ChatIntervalMinSec, 5, maxInterval},
		{"chat_interval_max_sec", c.ChatIntervalMaxSec, c.ChatIntervalMinSec, maxInterval},
	} {
		if f.v < f.low || f.v > f.high {
			return bad("%s must be between %d and %d", f.name, f.low, f.high)
		}
	}
	if len(c.Zones) == 0 || len(c.Zones) > maxZones {
		return bad("between 1 and %d zones are required", maxZones)
	}
	c.Zones = slices.Clone(c.Zones)
	for i := range c.Zones {
		z := &c.Zones[i]
		z.Name = strings.TrimSpace(z.Name)
		if z.XMin > z.XMax || z.YMin > z.YMax {
			return bad("zone %d: the minimum of x and y must not exceed the maximum", i+1)
		}
		if utf8.RuneCountInString(z.Name) > 40 {
			return bad("zone %d: the name is longer than 40 characters", i+1)
		}
	}
	phrases := []string{}
	for i, p := range c.Phrases {
		if strings.TrimSpace(p) == "" {
			continue
		}
		text, err := cleanChat(p)
		if err != nil {
			return bad("phrase %d: %s", i+1, err.(*apperr.Error).Message)
		}
		phrases = append(phrases, text)
	}
	if len(phrases) > maxPhrases {
		return bad("at most %d phrases are supported", maxPhrases)
	}
	c.Phrases = phrases
	return nil
}

func cleanChat(text string) (string, error) {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text))
	if text == "" {
		return "", apperr.BadRequest("the text must not be empty")
	}
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > MaxChatRunes {
		return "", apperr.BadRequest(fmt.Sprintf("the text must not exceed %d characters", MaxChatRunes))
	}
	return text, nil
}

func (c *Config) addr() string { return net.JoinHostPort(c.ChannelHost, strconv.Itoa(c.ChannelPort)) }

func randBetween(low, high int) int { return low + rand.IntN(high-low+1) }

const maxStep = 150

func (z Zone) spawn() Position {
	return Position{z.Village, z.Area, uint16(randBetween(int(z.XMin), int(z.XMax))), uint16(randBetween(int(z.YMin), int(z.YMax)))}
}

func (z Zone) contains(p Position) bool {
	return p.Village == z.Village && p.Area == z.Area && p.X >= z.XMin && p.X <= z.XMax && p.Y >= z.YMin && p.Y <= z.YMax
}

func (z Zone) step(p Position) (x, y uint16) {
	near := func(v, low, high uint16) uint16 {
		return uint16(randBetween(max(int(low), int(v)-maxStep), min(int(high), int(v)+maxStep)))
	}
	return near(p.X, z.XMin, z.XMax), near(p.Y, z.YMin, z.YMax)
}
