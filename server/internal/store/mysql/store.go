package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	driverpkg "github.com/go-sql-driver/mysql"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/config"
)

const pingTimeout = 3 * time.Second

const (
	errTooManyConnections   = 1040
	errDatabaseAccessDenied = 1044
	errAccessDenied         = 1045
	errServerShutdown       = 1053
	errHostBlocked          = 1129
	errHostNotAllowed       = 1130
)

type Store struct {
	db *sql.DB
}

func Open(cfg config.Config) (*Store, error) {
	dsn, err := buildDSN(cfg)
	if err != nil {
		return nil, err
	}
	connector, err := driverpkg.NewConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql config: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(16)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(3 * time.Minute)
	return New(db), nil
}

func New(db *sql.DB) *Store { return &Store{db: db} }

func buildDSN(cfg config.Config) (*driverpkg.Config, error) {
	c := driverpkg.NewConfig()
	c.User = cfg.MySQLUser
	c.Passwd = cfg.MySQLPassword
	c.Net = "tcp"
	c.Addr = net.JoinHostPort(cfg.MySQLHost, strconv.Itoa(cfg.MySQLPort))
	c.Timeout = pingTimeout
	c.ReadTimeout = 30 * time.Second
	c.WriteTimeout = 30 * time.Second
	// DNF 70 servers ship MySQL 5.0, which predates the driver's utf8mb4 default.
	c.Collation = "utf8_general_ci"
	if cfg.MySQLParams == "" {
		return c, nil
	}
	dsn := c.FormatDSN()
	sep := "?"
	if strings.Contains(dsn[strings.LastIndex(dsn, "/"):], "?") {
		sep = "&"
	}
	parsed, err := driverpkg.ParseDSN(dsn + sep + cfg.MySQLParams)
	if err != nil {
		return nil, fmt.Errorf("ARADGATE_MYSQL_PARAMS: %w", err)
	}
	return parsed, nil
}

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	start := time.Now()
	err := s.db.PingContext(ctx)
	return time.Since(start), err
}

func ClassifyError(err error) error {
	if err == nil {
		return nil
	}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return err
	}
	var netErr net.Error
	var myErr *driverpkg.MySQLError
	unavailable := errors.Is(err, driver.ErrBadConn) || errors.Is(err, driverpkg.ErrInvalidConn) ||
		errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr)
	if errors.As(err, &myErr) {
		switch myErr.Number {
		case errTooManyConnections, errDatabaseAccessDenied, errAccessDenied, errServerShutdown, errHostBlocked, errHostNotAllowed:
			unavailable = true
		}
	}
	if unavailable {
		return apperr.New(503, "GAME_DB_UNAVAILABLE", "the game database is currently unreachable").Wrap(err)
	}
	return err
}

func IsDuplicate(err error) bool {
	var myErr *driverpkg.MySQLError
	return errors.As(err, &myErr) && myErr.Number == 1062
}
