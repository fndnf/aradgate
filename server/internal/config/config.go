package config

import (
	"os"
	"strconv"
)

type Config struct {
	ListenAddr      string
	PublicURL       string
	DataDir         string
	ClientBinsDir   string
	DockerHost      string
	DockerContainer string
	RestartMode     string
	RestartCmd      string
	GamePVFPath     string
	MaxPVFBytes     int64
	MySQLHost       string
	MySQLPort       int
	MySQLUser       string
	MySQLPassword   string
	MySQLParams     string
	MasterKey       string
	CookieSecure    bool
	TrustProxy      bool
}

func LoadFromEnv() Config {
	return Config{
		ListenAddr:      envOr("ARADGATE_LISTEN_ADDR", ":8080"),
		PublicURL:       envOr("ARADGATE_PUBLIC_URL", "http://localhost:8080"),
		DataDir:         envOr("ARADGATE_DATA_DIR", "./data"),
		ClientBinsDir:   envOr("ARADGATE_CLIENT_BINS_DIR", "/opt/aradgate/client-bins"),
		DockerHost:      envOr("ARADGATE_DOCKER_HOST", "unix:///var/run/docker.sock"),
		DockerContainer: envOr("ARADGATE_DOCKER_CONTAINER", "dnf70"),
		RestartMode:     envOr("ARADGATE_CHANNEL_RESTART_MODE", "exec"),
		RestartCmd:      envOr("ARADGATE_CHANNEL_RESTART_CMD", ""),
		GamePVFPath:     envOr("ARADGATE_GAME_PVF_PATH", "/game-data/Script.pvf"),
		MaxPVFBytes:     envInt64Or("ARADGATE_MAX_PVF_BYTES", 4<<30),
		MySQLHost:       envOr("ARADGATE_MYSQL_HOST", "127.0.0.1"),
		MySQLPort:       envIntOr("ARADGATE_MYSQL_PORT", 3306),
		MySQLUser:       envOr("ARADGATE_MYSQL_USER", "game"),
		MySQLPassword:   os.Getenv("ARADGATE_MYSQL_PASSWORD"),
		MySQLParams:     os.Getenv("ARADGATE_MYSQL_PARAMS"),
		MasterKey:       os.Getenv("ARADGATE_MASTER_KEY"),
		CookieSecure:    envBoolOr("ARADGATE_COOKIE_SECURE", false),
		TrustProxy:      envBoolOr("ARADGATE_TRUST_PROXY", false),
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return fallback
}

func envInt64Or(key string, fallback int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(key), 10, 64); err == nil {
		return n
	}
	return fallback
}

func envBoolOr(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
