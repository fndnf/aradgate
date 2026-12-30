package gateway

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"regexp"
	"strconv"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	driver "github.com/go-sql-driver/mysql"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

func newMock(t *testing.T) (*Service, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	ks, err := OpenKeyStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Error(err)
		}
		_ = db.Close()
	})
	return NewService(mysql.New(db), ks), mock
}

func q(s string) string { return regexp.QuoteMeta(s) }

const secretMD5 = "5d7845ac6ee7cfffafc5fe5f35cf666d"

func expectRegisterStart(mock sqlmock.Sqlmock, maxUID any) {
	mock.ExpectQuery("GET_LOCK").WillReturnRows(sqlmock.NewRows([]string{"l"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT 1 FROM d_taiwan.accounts").WithArgs("player1").WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(q("SELECT MAX(UID)")).WillReturnRows(sqlmock.NewRows([]string{"m"}).AddRow(maxUID))
}

func TestRegisterFillsAllNineTables(t *testing.T) {
	for name, tc := range map[string]struct {
		maxUID any
		auto   int
		want   int64
	}{
		"empty server":    {nil, -1, 18000001},
		"auto increment":  {int64(18000009), 1, 18000042},
		"manual sequence": {int64(18000009), 0, 18000010},
	} {
		t.Run(name, func(t *testing.T) {
			s, mock := newMock(t)
			expectRegisterStart(mock, tc.maxUID)
			if tc.auto >= 0 {
				mock.ExpectQuery("information_schema").WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(tc.auto))
			}
			if tc.auto == 1 {
				mock.ExpectExec(q("INSERT INTO d_taiwan.accounts (accountname,")).
					WithArgs("player1", secretMD5, "12345").WillReturnResult(sqlmock.NewResult(tc.want, 1))
			} else {
				mock.ExpectExec(q("INSERT INTO d_taiwan.accounts (UID,")).
					WithArgs(tc.want, "player1", secretMD5, "12345").WillReturnResult(sqlmock.NewResult(0, 1))
			}
			for _, table := range []string{"d_taiwan.limit_create_character", "d_taiwan.member_info", "d_taiwan.member_join_info",
				"d_taiwan.member_miles", "d_taiwan.member_white_account", "taiwan_login.member_login",
				"taiwan_billing.cash_cera", "taiwan_billing.cash_cera_point"} {
				e := mock.ExpectExec(q("INSERT INTO " + table + " ("))
				if table == "d_taiwan.member_info" {
					e.WithArgs(tc.want, strconv.FormatInt(tc.want, 10))
				} else {
					e.WithArgs(tc.want)
				}
				e.WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()
			mock.ExpectExec("RELEASE_LOCK").WillReturnResult(sqlmock.NewResult(0, 0))
			uid, err := s.Register(context.Background(), "player1", "secret123", "12345")
			if err != nil || uid != tc.want {
				t.Fatalf("uid=%d err=%v", uid, err)
			}
		})
	}
}

func TestRegisterFailureUndoesPartialRows(t *testing.T) {
	s, mock := newMock(t)
	expectRegisterStart(mock, nil)
	mock.ExpectExec("INSERT INTO d_taiwan.accounts").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO d_taiwan.limit_create_character").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO d_taiwan.member_info").WillReturnError(errors.New("boom"))
	mock.ExpectRollback()
	mock.ExpectQuery("SELECT accountname").WithArgs(int64(firstUID)).WillReturnRows(sqlmock.NewRows([]string{"a"}).AddRow("player1"))
	mock.ExpectExec("DELETE FROM d_taiwan.limit_create_character").WithArgs(int64(firstUID)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM d_taiwan.accounts").WithArgs(int64(firstUID), "player1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("RELEASE_LOCK").WillReturnResult(sqlmock.NewResult(0, 0))
	if _, err := s.Register(context.Background(), "player1", "secret123", ""); err == nil {
		t.Fatal("expected an error")
	}
}

func TestRegisterRejections(t *testing.T) {
	s, mock := newMock(t)
	for _, c := range [][3]string{{"a", "secret123", ""}, {"bad'name", "secret123", ""}, {"player1", "123", ""}, {"player1", "secret123", "x"}} {
		if _, err := s.Register(context.Background(), c[0], c[1], c[2]); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
	mock.ExpectQuery("GET_LOCK").WillReturnRows(sqlmock.NewRows([]string{"l"}).AddRow(1))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT 1 FROM d_taiwan.accounts").WillReturnRows(sqlmock.NewRows([]string{"1"}).AddRow(1))
	mock.ExpectRollback()
	mock.ExpectExec("RELEASE_LOCK").WillReturnResult(sqlmock.NewResult(0, 0))
	if _, err := s.Register(context.Background(), "player1", "secret123", ""); apperr.Code(err) != "USERNAME_EXISTS" {
		t.Fatalf("got %v", err)
	}
}

func expectAccount(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT UID, accountname, password").WithArgs("player1").
		WillReturnRows(sqlmock.NewRows([]string{"u", "a", "p"}).AddRow(18000001, "player1", secretMD5))
}

func TestLogin(t *testing.T) {
	s, mock := newMock(t)
	expectAccount(mock)
	mock.ExpectQuery("member_punish_info").WithArgs(int64(18000001)).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(q("UPDATE d_taiwan.limit_create_character SET count = 0")).WithArgs(int64(18000001)).WillReturnResult(sqlmock.NewResult(0, 1))
	res, err := s.Login(context.Background(), "player1", "secret123", "ip")
	if err != nil {
		t.Fatal(err)
	}
	if uid := binary.BigEndian.Uint32(rsaPublicDecrypt(t, s.keys.Info().PublicKey, res.RSAToken)); uid != 18000001 || res.UID != 18000001 {
		t.Fatalf("token uid %d, result uid %d", uid, res.UID)
	}
}

func TestLoginBannedAndWrongPassword(t *testing.T) {
	s, mock := newMock(t)
	expectAccount(mock)
	mock.ExpectQuery("member_punish_info").WillReturnRows(sqlmock.NewRows([]string{"e", "r"}).AddRow("2099-01-01 00:00:00", "cheating"))
	_, err := s.Login(context.Background(), "player1", "secret123", "ip")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Status != 403 || ae.Details["reason"] != "cheating" {
		t.Fatalf("got %v", err)
	}
	for range 10 {
		expectAccount(mock)
		if _, err := s.Login(context.Background(), "player1", "wrong", "ip"); apperr.Code(err) != "INVALID_CREDENTIALS" {
			t.Fatalf("got %v", err)
		}
	}
	if _, err := s.Login(context.Background(), "player1", "secret123", "ip"); apperr.Code(err) != "RATE_LIMITED" {
		t.Fatalf("guessing not limited: %v", err)
	}
}

func TestChangePassword(t *testing.T) {
	s, mock := newMock(t)
	expectAccount(mock)
	if err := s.ChangePassword(context.Background(), "player1", "wrong", "newsecret", "ip"); apperr.Code(err) != "INVALID_CREDENTIALS" {
		t.Fatalf("got %v", err)
	}
	expectAccount(mock)
	mock.ExpectExec(q("UPDATE d_taiwan.accounts SET password = ?")).WithArgs(HashPassword("newsecret"), int64(18000001)).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := s.ChangePassword(context.Background(), "player1", "secret123", "newsecret", "ip"); err != nil {
		t.Fatal(err)
	}
}

func TestDatabaseOutageIsReportedAs503(t *testing.T) {
	s, mock := newMock(t)
	mock.ExpectQuery("SELECT UID").WillReturnError(driver.ErrInvalidConn)
	_, err := s.Login(context.Background(), "player1", "secret123", "ip")
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("got %v", err)
	}
}
