package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/auth"
	"github.com/aradgate/aradgate/internal/bot"
	"github.com/aradgate/aradgate/internal/cdk"
	"github.com/aradgate/aradgate/internal/config"
	"github.com/aradgate/aradgate/internal/gateway"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/ops"
	"github.com/aradgate/aradgate/internal/pvf"
	"github.com/aradgate/aradgate/internal/store/mysql"
	"github.com/aradgate/aradgate/internal/store/sqlite"
	"github.com/aradgate/aradgate/webdist"
)

const Version = "1.1.0"

const DatabaseFile = "aradgate.db"

type Server struct {
	cfg       config.Config
	now       func() time.Time
	store     *sqlite.Store
	game      *mysql.Store
	auth      *auth.Service
	audit     *audit.Logger
	gateway   *gateway.Service
	pvf       *ops.PVFManager
	pvfCrypto *ops.PVFCrypto
	channel   *ops.Channel
	updates   *ops.Updates
	launcher  *launcher.Service
	items     *pvf.Indexer
	gm        *gm.Service
	cdk       *cdk.Service
	bots      *bot.Manager
	handler   http.Handler

	streams     context.Context
	stopStreams context.CancelFunc
}

func NewServer(cfg config.Config) (*Server, error) {
	return newServer(cfg, time.Now)
}

func newServer(cfg config.Config, now func() time.Time) (_ *Server, err error) {
	s := &Server{cfg: cfg, now: now}
	s.streams, s.stopStreams = context.WithCancel(context.Background())
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	if s.store, err = sqlite.Open(filepath.Join(cfg.DataDir, DatabaseFile)); err != nil {
		return nil, fmt.Errorf("open metadata store: %w", err)
	}
	if s.auth, err = OpenAuth(cfg, s.store, now); err != nil {
		return nil, err
	}
	if s.game, err = mysql.Open(cfg); err != nil {
		return nil, err
	}
	keys, err := gateway.OpenKeyStore(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("open RSA keys: %w", err)
	}
	s.audit = audit.New(s.store)
	s.gateway = gateway.NewService(s.game, keys)
	if s.pvf, err = ops.NewPVFManager(s.store, cfg.DataDir, cfg.GamePVFPath, cfg.MaxPVFBytes); err != nil {
		return nil, fmt.Errorf("prepare PVF storage: %w", err)
	}
	if s.pvfCrypto, err = ops.NewPVFCrypto(s.store, s.auth.Cipher(), cfg.DataDir, s.pvf); err != nil {
		return nil, fmt.Errorf("prepare encrypted PVF storage: %w", err)
	}
	if s.updates, err = ops.NewUpdates(cfg.DataDir, s.pvf, s.pvfCrypto); err != nil {
		return nil, fmt.Errorf("prepare update storage: %w", err)
	}
	if s.items, err = pvf.NewIndexer(s.store, cfg.GamePVFPath); err != nil {
		return nil, err
	}
	s.pvf.SetDeployHook(func(context.Context, ops.DeployEvent) { s.items.Start(false, "deploy") })
	s.gm = gm.NewService(s.game, s.store, s.items)
	s.gm.SetOnlineRewardHook(s.recordOnlineRewardRun())
	s.cdk = cdk.NewService(s.store, s.gateway, s.gm, now)
	s.channel = ops.NewChannel(cfg, s.game)
	backgrounds, err := launcher.OpenBackgroundStore(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("open launcher background: %w", err)
	}
	s.launcher = launcher.NewService(s.store, backgrounds, cfg.ClientBinsDir, cfg.PublicURL, func() string { return keys.Info().PublicKey })

	if s.bots, err = s.newBots(); err != nil {
		return nil, fmt.Errorf("start bot engine: %w", err)
	}

	mux := http.NewServeMux()
	s.routes(mux)
	mux.Handle("/", spaHandler(webdist.Files))
	s.handler = securityHeaders(s.requireSetup(mux))
	return s, nil
}

func OpenAuth(cfg config.Config, store *sqlite.Store, now func() time.Time) (*auth.Service, error) {
	key, err := auth.LoadMasterKey(cfg.MasterKey, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("load master key: %w", err)
	}
	cipher, err := auth.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return auth.NewService(store, cipher, now), nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

func (s *Server) StopStreams() { s.stopStreams() }

func (s *Server) Close() error {
	s.stopStreams()
	if s.bots != nil {
		s.bots.Close()
	}
	if s.gm != nil {
		s.gm.Close()
	}
	if s.items != nil {
		s.items.Close()
	}
	if s.game != nil {
		_ = s.game.Close()
	}
	if s.store != nil {
		return s.store.Close()
	}
	return nil
}

func (s *Server) routes(mux *http.ServeMux) {
	public := func(pattern string, h handlerFunc) { mux.Handle(pattern, s.handle(h)) }
	scoped := func(pattern string, h handlerFunc, scopes ...string) {
		mux.Handle(pattern, s.handle(s.requireScope(h, scopes...)))
	}
	admin := func(pattern string, h handlerFunc) { mux.Handle(pattern, s.handle(s.requireAdmin(h))) }

	public("GET /healthz", s.health)
	public("GET /api/v1/public/status", s.publicStatus)

	public("POST /api/v1/auth/setup/begin", s.setupBegin)
	public("POST /api/v1/auth/setup/verify", s.setupVerify)
	public("POST /api/v1/auth/login", s.login)
	admin("POST /api/v1/auth/logout", s.logout)
	scoped("GET /api/v1/auth/me", s.me)

	public("POST /api/v1/cli-auth/start", s.deviceStart)
	public("POST /api/v1/cli-auth/poll", s.devicePoll)
	admin("GET /api/v1/cli-auth/inspect", s.deviceInspect)
	admin("POST /api/v1/cli-auth/approve", s.deviceApprove)

	scoped("GET /api/v1/tokens", s.tokenList, auth.ScopeTokenManage)
	admin("POST /api/v1/tokens", s.tokenCreate)
	admin("DELETE /api/v1/tokens/{id}", s.tokenRevoke)

	public("GET /api/v1/gateway/config", s.gatewayConfig)
	public("GET /api/v1/gateway/publickey", s.gatewayPublicKey)
	public("GET /api/v1/gateway/background", s.gatewayBackground)
	public("POST /api/v1/gateway/register", s.gatewayRegister)
	public("POST /api/v1/gateway/login", s.gatewayLogin)
	public("POST /api/v1/gateway/password", s.gatewayPassword)
	public("POST /api/v1/gateway/characters", gameDB(s.gatewayCharacters))
	public("POST /api/v1/gateway/cdk/redeem", gameDB(s.gatewayRedeem))

	public("GET /api/v1/updates/manifest", s.updateManifest)
	public("GET /api/v1/updates/files/{filename}", s.updateFile)

	scoped("GET /api/v1/ops/rsa", s.rsaInfo, auth.ScopeOpsLauncher)
	scoped("PUT /api/v1/ops/rsa", s.rsaUpdate, auth.ScopeOpsLauncher)
	scoped("GET /api/v1/ops/pvf/versions", s.pvfList, auth.ScopeOpsPVF)
	scoped("POST /api/v1/ops/pvf/versions", s.pvfUpload, auth.ScopeOpsPVF)
	scoped("GET /api/v1/ops/pvf/versions/{id}/download", s.pvfDownload, auth.ScopeOpsPVF)
	scoped("POST /api/v1/ops/pvf/versions/{id}/deploy", s.pvfDeploy("deploy"), auth.ScopeOpsPVF)
	scoped("POST /api/v1/ops/pvf/versions/{id}/rollback", s.pvfDeploy("rollback"), auth.ScopeOpsPVF)
	scoped("GET /api/v1/ops/pvf/protection", s.pvfProtectionStatus, auth.ScopeOpsPVF)
	scoped("PUT /api/v1/ops/pvf/protection", s.pvfProtectionUpdate, auth.ScopeOpsPVF)
	scoped("POST /api/v1/ops/pvf/protection/rotate-key", s.pvfRotateKey, auth.ScopeOpsPVF)
	scoped("GET /api/v1/ops/pvf/export-encrypted", s.pvfExportEncrypted, auth.ScopeOpsPVF)
	scoped("GET /api/v1/ops/channel/status", s.channelStatus, auth.ScopeOpsChannel)
	scoped("POST /api/v1/ops/channel/restart", s.channelRestart, auth.ScopeOpsChannel)
	scoped("GET /api/v1/ops/channel/logs", s.channelLogs, auth.ScopeOpsChannel)
	scoped("GET /api/v1/ops/launcher/config", s.launcherConfig, auth.ScopeOpsLauncher)
	scoped("PUT /api/v1/ops/launcher/config", s.launcherConfigUpdate, auth.ScopeOpsLauncher)
	scoped("PUT /api/v1/ops/launcher/background", s.launcherBackgroundUpdate, auth.ScopeOpsLauncher)
	scoped("DELETE /api/v1/ops/launcher/background", s.launcherBackgroundReset, auth.ScopeOpsLauncher)
	scoped("POST /api/v1/ops/launcher/build", s.launcherBuild, auth.ScopeOpsLauncher)

	scoped("GET /api/v1/audit/logs", s.auditList, auth.ScopeGMRead, auth.ScopeAuditManage)
	scoped("DELETE /api/v1/audit/logs", s.auditClear, auth.ScopeAuditManage)
	scoped("GET /api/v1/audit/logs/export", s.auditExport, auth.ScopeAuditManage)
	scoped("POST /api/v1/audit/logs/import", s.auditImport, auth.ScopeAuditManage)

	read := func(pattern string, h handlerFunc) { scoped(pattern, gameDB(h), auth.ScopeGMRead) }
	write := func(pattern string, h handlerFunc) { scoped(pattern, gameDB(h), auth.ScopeGMWrite) }

	write("POST /api/v1/gm/items/index", s.itemIndexStart)
	read("GET /api/v1/gm/items/index", s.itemIndexStatus)
	read("GET /api/v1/gm/items/search", s.itemSearch)

	read("GET /api/v1/gm/accounts", s.accountList)
	read("GET /api/v1/gm/accounts/{uid}", s.accountDetail)
	write("POST /api/v1/gm/accounts/{uid}/password", s.accountPassword)
	write("POST /api/v1/gm/accounts/{uid}/ban", s.accountBan)
	write("POST /api/v1/gm/accounts/{uid}/reset-create-limit", s.accountResetCreateLimit)
	write("POST /api/v1/gm/accounts/{uid}/unlock-nightmare", s.accountUnlockNightmare)

	read("GET /api/v1/gm/characters", s.characterList)
	write("POST /api/v1/gm/characters/{cid}/actions/{action}", s.characterAction)
	read("GET /api/v1/gm/characters/{cid}/bag/{container}", s.bagView)
	write("PUT /api/v1/gm/characters/{cid}/bag/{container}", s.bagUpdate)
	read("GET /api/v1/gm/characters/{cid}/bag/export", s.bagExport)
	write("POST /api/v1/gm/characters/{cid}/bag/import", s.bagImport)

	read("GET /api/v1/gm/cera/ratio", s.ceraRatio)
	write("PUT /api/v1/gm/cera/ratio", s.ceraRatioUpdate)
	write("POST /api/v1/gm/cera/recharge", s.ceraRecharge)
	write("POST /api/v1/gm/cera/init", s.ceraInit)
	read("GET /api/v1/gm/cera/online-reward", s.ceraOnlineReward)
	write("PUT /api/v1/gm/cera/online-reward", s.ceraOnlineRewardUpdate)
	write("POST /api/v1/gm/cera/online-reward/run", s.ceraOnlineRewardRun)

	write("POST /api/v1/gm/mail/send", s.mailSend)
	write("POST /api/v1/gm/mail/batch", s.mailBatch)
	read("GET /api/v1/gm/mail/batch/{job_id}", s.mailBatchStatus)
	read("GET /api/v1/gm/mail", s.mailList)
	write("POST /api/v1/gm/mail/prune-claimed", s.mailPrune)

	read("GET /api/v1/gm/events/presets", s.eventPresets)
	read("GET /api/v1/gm/events", s.eventList)
	write("POST /api/v1/gm/events", s.eventAdd)
	write("DELETE /api/v1/gm/events/{log_id}", s.eventRemove)

	scoped("GET /api/v1/gm/cdk/batches", s.cdkBatchList, auth.ScopeGMRead)
	scoped("POST /api/v1/gm/cdk/batches", s.cdkBatchCreate, auth.ScopeGMWrite)
	scoped("GET /api/v1/gm/cdk/batches/{id}", s.cdkBatch, auth.ScopeGMRead)
	scoped("PATCH /api/v1/gm/cdk/batches/{id}", s.cdkBatchUpdate, auth.ScopeGMWrite)
	scoped("DELETE /api/v1/gm/cdk/batches/{id}", s.cdkBatchDelete, auth.ScopeGMWrite)
	scoped("GET /api/v1/gm/cdk/batches/{id}/codes", s.cdkCodes, auth.ScopeGMWrite)
	scoped("POST /api/v1/gm/cdk/batches/{id}/codes/generate", s.cdkGenerate, auth.ScopeGMWrite)
	scoped("GET /api/v1/gm/cdk/batches/{id}/codes/export", s.cdkExport, auth.ScopeGMWrite)
	scoped("POST /api/v1/gm/cdk/codes/{code}/revoke", s.cdkRevoke, auth.ScopeGMWrite)
	scoped("GET /api/v1/gm/cdk/redemptions", s.cdkRedemptions, auth.ScopeGMRead)

	scoped("GET /api/v1/bot/status", s.botStatus, auth.ScopeBotManage)
	scoped("PUT /api/v1/bot/config", s.botConfigUpdate, auth.ScopeBotManage)
	scoped("POST /api/v1/bot/start", s.botStart, auth.ScopeBotManage)
	scoped("POST /api/v1/bot/stop", s.botStop, auth.ScopeBotManage)
	scoped("POST /api/v1/bot/say", s.botSay, auth.ScopeBotManage)
	scoped("GET /api/v1/bot/roster", s.botRoster, auth.ScopeBotManage)
	scoped("POST /api/v1/bot/roster", s.botRosterSave, auth.ScopeBotManage)
	scoped("DELETE /api/v1/bot/roster/{uid}", s.botRosterRemove, auth.ScopeBotManage)

	public("/api/", s.apiNotFound)
}

func (s *Server) record(r *http.Request, module, action, target string, params map[string]any, opErr error) {
	e := audit.Entry{Module: module, Action: action, Target: target, Params: audit.Params(params)}
	if a := actorFrom(r.Context()); a != nil {
		e.ActorType, e.ActorName = a.Type, a.Name
	} else {
		e.ActorType, e.ActorName = "anonymous", clientIP(r, s.cfg.TrustProxy)
	}
	s.recordEntry(r, e, opErr)
}

func (s *Server) recordEntry(r *http.Request, e audit.Entry, opErr error) {
	if opErr != nil {
		e.Status, e.ErrorMsg = audit.StatusFailed, opErr.Error()
	}
	if err := s.audit.Log(context.WithoutCancel(r.Context()), e); err != nil {
		log.Printf("audit: %s.%s on %q could not be recorded: %v", e.Module, e.Action, e.Target, err)
	}
}
