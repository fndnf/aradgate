package api

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

func TestComputeRestartNeeded(t *testing.T) {
	t0 := "2026-12-29T08:00:00Z"
	t1 := "2026-12-29T09:00:00Z"
	t2 := "2026-12-29T10:00:00Z"

	if computeRestartNeeded(opsLifecycleState{}, t0) {
		t.Fatal("expected restart_needed=false when never deployed")
	}
	if !computeRestartNeeded(opsLifecycleState{PVFDeployedAt: t1}, t0) {
		t.Fatal("expected restart_needed=true when deployed after container start and never restarted")
	}
	if computeRestartNeeded(opsLifecycleState{PVFDeployedAt: t1, ChannelRestartedAt: t2}, t0) {
		t.Fatal("expected restart_needed=false after exec restart recorded later than deploy")
	}
	if computeRestartNeeded(opsLifecycleState{PVFDeployedAt: t1, ChannelRestartedAt: t0}, t2) {
		t.Fatal("expected restart_needed=false when container was externally restarted after deploy")
	}
	if !computeRestartNeeded(opsLifecycleState{PVFDeployedAt: t2, ChannelRestartedAt: t1}, t0) {
		t.Fatal("expected restart_needed=true after a newer deploy")
	}
}

func TestEnrichLauncherConfigRebuildReasons(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	s := &Server{store: store, now: func() time.Time { return now }}
	ctx := context.Background()

	cfg := launcher.Config{
		ServerName:    "Test",
		GatewayURL:    "https://gate.example.com",
		PVFProtection: launcher.PVFNone,
	}

	// Never built yet: should not flag rebuild_recommended
	before := s.enrichLauncherConfig(ctx, cfg)
	if before.RebuildRecommended || before.LastBuiltAt != "" {
		t.Fatalf("unexpected before-build state: %+v", before)
	}

	// Build recorded: should be clean
	s.recordLauncherBuilt(ctx, cfg)
	after := s.enrichLauncherConfig(ctx, cfg)
	if after.RebuildRecommended || after.LastBuiltAt == "" {
		t.Fatalf("expected clean state right after build, got %+v", after)
	}

	// Config changed: should recommend rebuild with reason
	cfg2 := cfg
	cfg2.ServerName = "Renamed"
	cfg2.PVFProtection = launcher.PVFVerify
	changed := s.enrichLauncherConfig(ctx, cfg2)
	if !changed.RebuildRecommended || len(changed.RebuildReasons) < 2 {
		t.Fatalf("expected rebuild_recommended with reasons, got %+v", changed)
	}
}
