package gm

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"github.com/aradgate/aradgate/internal/store/mysql"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func newTestOnlineRewardService(t *testing.T) (*Service, sqlmock.Sqlmock, *sqlite.Store) {
	t.Helper()
	st, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(mysql.New(db), st, nil)
	t.Cleanup(func() {
		svc.Close()
		_ = db.Close()
	})
	return svc, mock, st
}

func ptr[T any](v T) *T { return &v }

func TestOnlineRewardConfigValidationAndPersistence(t *testing.T) {
	t.Parallel()
	svc, _, st := newTestOnlineRewardService(t)
	ctx := context.Background()

	got := svc.OnlineRewardStatus()
	if got.Config.Enabled || got.Config.IntervalMinutes != 10 || !got.Config.ExcludeBots || got.Running || got.NextRunAt != nil {
		t.Fatalf("unexpected default status: %+v", got)
	}

	for _, bad := range []OnlineRewardPatch{
		{Enabled: ptr(true)},
		{IntervalMinutes: ptr(int64(0))},
		{IntervalMinutes: ptr(int64(1441))},
		{Cera: ptr(int64(-1))},
		{CeraPoint: ptr(int64(maxCera + 1))},
	} {
		if _, err := svc.SetOnlineReward(ctx, bad); err == nil {
			t.Errorf("expected validation error for %+v", bad)
		}
	}

	// Saving amounts while disabled is allowed.
	st1, err := svc.SetOnlineReward(ctx, OnlineRewardPatch{
		IntervalMinutes: ptr(int64(5)),
		Cera:            ptr(int64(100)),
		CeraPoint:       ptr(int64(25)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if st1.Running || st1.NextRunAt != nil || st1.Config.IntervalMinutes != 5 || st1.Config.Cera != 100 || st1.Config.CeraPoint != 25 {
		t.Fatalf("unexpected status after disabled save: %+v", st1)
	}

	// Enabling schedules a next run immediately and persists across restarts.
	st2, err := svc.SetOnlineReward(ctx, OnlineRewardPatch{Enabled: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if !st2.Running || st2.NextRunAt == nil {
		t.Fatalf("expected running status with next_run_at: %+v", st2)
	}

	// Simulate server restart against the same SQLite store.
	db2, _, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	svc2 := NewService(mysql.New(db2), st, nil)
	defer func() {
		svc2.Close()
		_ = db2.Close()
	}()
	reloaded := svc2.OnlineRewardStatus()
	if !reloaded.Config.Enabled || !reloaded.Running || reloaded.Config.IntervalMinutes != 5 || reloaded.Config.Cera != 100 || reloaded.Config.CeraPoint != 25 || reloaded.NextRunAt == nil {
		t.Fatalf("unexpected reloaded status: %+v", reloaded)
	}
}

func TestOnlineRewardSchedulerExcludesBotsAndGrants(t *testing.T) {
	t.Parallel()
	svc, mock, st := newTestOnlineRewardService(t)
	ctx := context.Background()

	if _, err := st.DB().Exec("INSERT INTO bot_registry (uid, charac_no, created_at) VALUES (18000003, 301, 0)"); err != nil {
		t.Fatal(err)
	}

	mock.ExpectQuery(regexp.QuoteMeta("SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l")).
		WillReturnRows(sqlmock.NewRows([]string{"m_id"}).AddRow(int64(18000002)).AddRow(int64(18000003)))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO taiwan_billing.cash_cera")).
		WithArgs("18000002", int64(50), int64(maxCera), int64(maxCera), int64(maxCera), int64(maxCera)).
		WillReturnResult(sqlmock.NewResult(1, 2))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO taiwan_billing.cash_cera_point")).
		WithArgs("18000002", int64(10), int64(maxCera), int64(maxCera), int64(maxCera), int64(maxCera)).
		WillReturnResult(sqlmock.NewResult(1, 2))

	done := make(chan OnlineRewardRun, 1)
	svc.SetOnlineRewardHook(func(run OnlineRewardRun) {
		select {
		case done <- run:
		default:
		}
	})
	svc.SetOnlineRewardUnit(15 * time.Millisecond)

	if _, err := svc.SetOnlineReward(ctx, OnlineRewardPatch{
		Enabled:         ptr(true),
		IntervalMinutes: ptr(int64(1)),
		Cera:            ptr(int64(50)),
		CeraPoint:       ptr(int64(10)),
		ExcludeBots:     ptr(true),
	}); err != nil {
		t.Fatal(err)
	}

	var run OnlineRewardRun
	select {
	case run = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduled online reward run")
	}

	// Disable immediately so no second tick runs against sqlmock.
	if _, err := svc.SetOnlineReward(ctx, OnlineRewardPatch{Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}

	if run.OnlineAccounts != 1 || run.Awarded != 1 || run.Failed != 0 || run.Cera != 50 || run.CeraPoint != 10 || run.Error != "" {
		t.Fatalf("unexpected run result: %+v", run)
	}
	status := svc.OnlineRewardStatus()
	if status.Running || status.TotalRuns < 1 || status.TotalAwards != 1 || status.TotalCera != 50 || status.TotalCeraPoint != 10 {
		t.Fatalf("unexpected status after run: %+v", status)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOnlineRewardRunNowDryRunAndPartialFailure(t *testing.T) {
	t.Parallel()
	svc, mock, _ := newTestOnlineRewardService(t)
	ctx := context.Background()

	if _, err := svc.RunOnlineRewardNow(ctx, false); err == nil {
		t.Fatal("expected error when reward amounts are both zero")
	}
	if _, err := svc.SetOnlineReward(ctx, OnlineRewardPatch{
		Cera:        ptr(int64(200)),
		ExcludeBots: ptr(false),
	}); err != nil {
		t.Fatal(err)
	}

	// Dry run returns eligible count without executing inserts.
	mock.ExpectQuery(regexp.QuoteMeta("SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l")).
		WillReturnRows(sqlmock.NewRows([]string{"m_id"}).AddRow(int64(18000001)).AddRow(int64(18000002)))
	dry, err := svc.RunOnlineRewardNow(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.OnlineAccounts != 2 || dry.Awarded != 0 || dry.Cera != 200 {
		t.Fatalf("unexpected dry run: %+v", dry)
	}

	// Live run continues even if one account fails.
	mock.ExpectQuery(regexp.QuoteMeta("SELECT DISTINCT l.m_id FROM taiwan_login.login_account_3 l")).
		WillReturnRows(sqlmock.NewRows([]string{"m_id"}).AddRow(int64(18000001)).AddRow(int64(18000002)))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO taiwan_billing.cash_cera")).
		WithArgs("18000001", int64(200), int64(maxCera), int64(maxCera), int64(maxCera), int64(maxCera)).
		WillReturnError(errors.New("table locked"))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO taiwan_billing.cash_cera")).
		WithArgs("18000002", int64(200), int64(maxCera), int64(maxCera), int64(maxCera), int64(maxCera)).
		WillReturnResult(sqlmock.NewResult(1, 2))

	live, err := svc.RunOnlineRewardNow(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if live.OnlineAccounts != 2 || live.Awarded != 1 || live.Failed != 1 || live.Error == "" {
		t.Fatalf("unexpected live run: %+v", live)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
