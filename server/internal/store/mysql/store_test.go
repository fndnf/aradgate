package mysql

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/config"
)

func TestBuildDSN(t *testing.T) {
	cfg := config.Config{MySQLHost: "db.example.com", MySQLPort: 3307, MySQLUser: "game", MySQLPassword: "p@ss/w?rd:x"}
	for _, params := range []string{"", "allowOldPasswords=true"} {
		cfg.MySQLParams = params
		c, err := buildDSN(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if c.Addr != "db.example.com:3307" || c.Passwd != cfg.MySQLPassword || c.Collation != "utf8_general_ci" {
			t.Fatalf("params %q: unexpected DSN %+v", params, c)
		}
		if c.AllowOldPasswords != (params != "") {
			t.Fatalf("params %q not applied", params)
		}
	}
	cfg.MySQLParams = "timeout=nonsense"
	if _, err := buildDSN(cfg); err == nil {
		t.Fatal("invalid extra params accepted")
	}
}

func TestUnreachableServerDegradesGracefully(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	s, err := Open(config.Config{MySQLHost: "127.0.0.1", MySQLPort: port, MySQLUser: "game"})
	if err != nil {
		t.Fatalf("Open must not require a reachable server: %v", err)
	}
	defer s.Close()
	_, err = s.Ping(context.Background())
	if err == nil {
		t.Fatal("ping succeeded against a closed port")
	}
	var ae *apperr.Error
	if !errors.As(ClassifyError(err), &ae) || ae.Status != 503 {
		t.Fatalf("got %v, want a 503", ClassifyError(err))
	}
}
