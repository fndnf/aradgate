package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/ops"
)

const opsLifecycleKey = "ops.lifecycle"

type opsLifecycleState struct {
	PVFDeployedAt       string `json:"pvf_deployed_at,omitempty"`
	ChannelRestartedAt  string `json:"channel_restarted_at,omitempty"`
	LauncherBuiltAt     string `json:"launcher_built_at,omitempty"`
	LauncherBuiltConfig string `json:"launcher_built_config_hash,omitempty"`
	LauncherBuiltRSA    string `json:"launcher_built_rsa_fp,omitempty"`
	LauncherBuiltPVF    string `json:"launcher_built_pvf_mode,omitempty"`
	LauncherBuiltPVFKey string `json:"launcher_built_pvf_key_fp,omitempty"`
}

func (s *Server) loadOpsLifecycle(ctx context.Context) opsLifecycleState {
	var st opsLifecycleState
	_, _ = s.store.GetSetting(ctx, opsLifecycleKey, &st)
	return st
}

func (s *Server) updateOpsLifecycle(ctx context.Context, mutate func(*opsLifecycleState)) {
	st := s.loadOpsLifecycle(ctx)
	mutate(&st)
	_ = s.store.SetSetting(ctx, opsLifecycleKey, st)
}

func (s *Server) nowRFC3339() string {
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	return nowFn().UTC().Format(time.RFC3339)
}

func (s *Server) recordPVFDeployed(ctx context.Context) {
	ts := s.nowRFC3339()
	s.updateOpsLifecycle(ctx, func(st *opsLifecycleState) {
		st.PVFDeployedAt = ts
	})
}

func (s *Server) recordChannelRestarted(ctx context.Context) {
	ts := s.nowRFC3339()
	s.updateOpsLifecycle(ctx, func(st *opsLifecycleState) {
		st.ChannelRestartedAt = ts
	})
}

func launcherConfigFingerprint(c launcher.Config) string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

func (s *Server) currentLauncherBuildContext(ctx context.Context, c launcher.Config) (cfgHash, rsaFP, pvfMode, pvfKeyFP string) {
	cfgHash = launcherConfigFingerprint(c)
	if s.gateway != nil {
		rsaFP = s.gateway.Keys().Info().Fingerprint
	}
	pvfMode = c.PVFProtection
	if pvfMode == "" {
		pvfMode = launcher.PVFNone
	}
	if s.pvfCrypto != nil {
		if info, err := s.pvfCrypto.Status(ctx, pvfMode, false); err == nil && info.HasKey {
			pvfKeyFP = info.KeyFingerprint
		}
	}
	return cfgHash, rsaFP, pvfMode, pvfKeyFP
}

func (s *Server) recordLauncherBuilt(ctx context.Context, c launcher.Config) {
	cfgHash, rsaFP, pvfMode, pvfKeyFP := s.currentLauncherBuildContext(ctx, c)
	ts := s.nowRFC3339()
	s.updateOpsLifecycle(ctx, func(st *opsLifecycleState) {
		st.LauncherBuiltAt = ts
		st.LauncherBuiltConfig = cfgHash
		st.LauncherBuiltRSA = rsaFP
		st.LauncherBuiltPVF = pvfMode
		st.LauncherBuiltPVFKey = pvfKeyFP
	})
}

type channelStatusResponse struct {
	*ops.ChannelStatus
	PVFDeployedAt      string `json:"pvf_deployed_at,omitempty"`
	ChannelRestartedAt string `json:"channel_restarted_at,omitempty"`
	RestartNeeded      bool   `json:"restart_needed"`
}

func parseTimeOptional(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func computeRestartNeeded(st opsLifecycleState, containerStartedAt string) bool {
	deployedAt, ok := parseTimeOptional(st.PVFDeployedAt)
	if !ok {
		return false
	}
	var latestRestart time.Time
	if t, ok := parseTimeOptional(st.ChannelRestartedAt); ok && t.After(latestRestart) {
		latestRestart = t
	}
	if t, ok := parseTimeOptional(containerStartedAt); ok && t.After(latestRestart) {
		latestRestart = t
	}
	return latestRestart.IsZero() || deployedAt.After(latestRestart)
}

func (s *Server) enrichChannelStatus(ctx context.Context, base *ops.ChannelStatus) channelStatusResponse {
	st := s.loadOpsLifecycle(ctx)
	return channelStatusResponse{
		ChannelStatus:      base,
		PVFDeployedAt:      st.PVFDeployedAt,
		ChannelRestartedAt: st.ChannelRestartedAt,
		RestartNeeded:      computeRestartNeeded(st, base.Container.StartedAt),
	}
}

type launcherConfigResponse struct {
	launcher.Config
	LastBuiltAt        string   `json:"last_built_at,omitempty"`
	RebuildRecommended bool     `json:"rebuild_recommended"`
	RebuildReasons     []string `json:"rebuild_reasons,omitempty"`
}

func (s *Server) enrichLauncherConfig(ctx context.Context, c launcher.Config) launcherConfigResponse {
	st := s.loadOpsLifecycle(ctx)
	resp := launcherConfigResponse{
		Config:      c,
		LastBuiltAt: st.LauncherBuiltAt,
	}
	if st.LauncherBuiltAt == "" {
		return resp
	}
	cfgHash, rsaFP, pvfMode, pvfKeyFP := s.currentLauncherBuildContext(ctx, c)
	var reasons []string
	if st.LauncherBuiltConfig != "" && st.LauncherBuiltConfig != cfgHash {
		reasons = append(reasons, "登录器配置已修改")
	}
	if st.LauncherBuiltRSA != rsaFP {
		reasons = append(reasons, "RSA 登录密钥已更换")
	}
	if st.LauncherBuiltPVF != "" && st.LauncherBuiltPVF != pvfMode {
		reasons = append(reasons, "PVF 保护模式已变更")
	}
	if pvfMode == launcher.PVFEncrypt && st.LauncherBuiltPVFKey != pvfKeyFP {
		reasons = append(reasons, "PVF 加密密钥已轮换")
	}
	if len(reasons) > 0 {
		resp.RebuildRecommended = true
		resp.RebuildReasons = reasons
	}
	return resp
}
