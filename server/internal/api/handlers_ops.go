package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/launcher"
	"github.com/aradgate/aradgate/internal/ops"
)

const (
	defaultLogTail = 200
	maxLogTail     = 5000
	sseHeartbeat   = 15 * time.Second
)

func dryRun(action string, affected int, warnings []string, preview any) map[string]any {
	return map[string]any{"dry_run": true, "action": action, "affected_count": affected, "warnings": warnings, "preview": preview}
}

func (s *Server) rsaInfo(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, s.gateway.Keys().Info())
}

func (s *Server) rsaUpdate(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Regenerate bool   `json:"regenerate"`
		PrivateKey string `json:"private_key_pem"`
		PublicKey  string `json:"public_key_pem"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if req.Regenerate == (req.PrivateKey != "") {
		return apperr.BadRequest(`send either "regenerate": true or "private_key_pem"`)
	}
	keys := s.gateway.Keys()
	old := keys.Info().Fingerprint
	action, err := "rsa.import", error(nil)
	if req.Regenerate {
		action, err = "rsa.regenerate", keys.Regenerate()
	} else {
		err = keys.Import(req.PrivateKey, req.PublicKey)
	}
	s.record(r, "ops", action, keys.Info().Fingerprint, map[string]any{"previous_fingerprint": old}, err)
	if err != nil {
		return err
	}
	return s.rsaInfo(w, r)
}

func (s *Server) pvfList(w http.ResponseWriter, r *http.Request) error {
	versions, err := s.pvf.List(r.Context())
	if err != nil {
		return err
	}
	live, err := s.pvf.Live(r.Context())
	if err != nil {
		live = &ops.LivePVF{Path: s.cfg.GamePVFPath, Error: err.Error()}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"versions": versions, "live": live})
}

func (s *Server) pvfUpload(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxPVFBytes+1<<20)
	form, err := r.MultipartReader()
	if err != nil {
		return apperr.BadRequest(`send the PVF as multipart/form-data in the field "file"`)
	}
	v, err := s.pvf.Upload(r.Context(), form)
	if err != nil {
		s.record(r, "ops", "pvf.upload", "", nil, err)
		return err
	}
	s.record(r, "ops", "pvf.upload", v.ID, map[string]any{"filename": v.Filename, "sha256": v.SHA256, "size_bytes": v.SizeBytes, "note": v.Note}, nil)
	return writeJSON(w, http.StatusCreated, v)
}

func (s *Server) pvfDownload(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	f, info, err := s.pvf.OpenPlain(r.Context(), id)
	if r.Method != http.MethodHead {
		var params map[string]any
		if err == nil {
			params = map[string]any{"sha256": info.SHA256, "size_bytes": info.SizeBytes, "filename": info.Filename}
		}
		s.record(r, "ops", "pvf.download", id, params, err)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-store")
	serveUpdate(w, r, &ops.UpdateContent{ReadSeekCloser: f, ModTime: info.ModTime, SHA256: info.SHA256}, `attachment; filename="`+info.Filename+`"`)
	return nil
}

func (s *Server) pvfDeploy(action string) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var req struct {
			RestartChannel bool `json:"restart_channel"`
			DryRun         bool `json:"dry_run"`
		}
		if err := readJSON(w, r, &req, true); err != nil {
			return err
		}
		id := r.PathValue("id")
		if req.DryRun {
			plan, err := s.pvf.Plan(r.Context(), id)
			if err != nil {
				return err
			}
			if req.RestartChannel {
				if _, warnings, err := s.channel.PlanRestart(r.Context(), ""); err != nil {
					plan.Warnings = append(plan.Warnings, "the channel restart would fail: "+err.Error())
				} else {
					plan.Warnings = append(plan.Warnings, warnings...)
				}
			}
			return writeJSON(w, http.StatusOK, dryRun("pvf."+action, 1, plan.Warnings, struct {
				*ops.DeployPlan
				RestartChannel bool `json:"restart_channel"`
			}{plan, req.RestartChannel}))
		}

		ctx := context.WithoutCancel(r.Context())
		res, err := s.pvf.Deploy(ctx, id)
		params := map[string]any{"restart_channel": req.RestartChannel}
		if res != nil {
			params["sha256"], params["previous_sha256"], params["backup_version_id"] = res.LiveSHA256, res.PreviousSHA256, res.BackupVersionID
		}
		s.record(r, "ops", "pvf."+action, id, params, err)
		if err != nil {
			return err
		}
		s.recordPVFDeployed(ctx)
		out := struct {
			*ops.DeployResult
			Action  string         `json:"action"`
			Restart *restartReport `json:"restart,omitempty"`
		}{DeployResult: res, Action: action}
		if req.RestartChannel {
			out.Restart = s.restartChannel(ctx, r, "")
		}
		return writeJSON(w, http.StatusOK, out)
	}
}

type restartReport struct {
	OK bool `json:"ok"`
	*ops.RestartResult
	Code    string         `json:"code,omitempty"`
	Error   string         `json:"error,omitempty"`
	Details map[string]any `json:"details,omitempty"`
	err     error
}

func (s *Server) restartChannel(ctx context.Context, r *http.Request, mode string) *restartReport {
	res, err := s.channel.Restart(ctx, mode)
	params := map[string]any{"mode": mode}
	if res != nil {
		params["mode"], params["completed"] = res.Mode, res.Completed
	}
	s.record(r, "ops", "channel.restart", s.cfg.DockerContainer, params, err)
	if err == nil {
		s.recordChannelRestarted(ctx)
	}
	rep := &restartReport{OK: err == nil, RestartResult: res, err: err}
	if err != nil {
		rep.Code, rep.Error = apperr.Code(err), err.Error()
		if e, ok := err.(*apperr.Error); ok {
			rep.Error, rep.Details = e.Message, e.Details
		}
	}
	return rep
}

func (s *Server) channelStatus(w http.ResponseWriter, r *http.Request) error {
	base := s.channel.Status(r.Context())
	return writeJSON(w, http.StatusOK, s.enrichChannelStatus(r.Context(), base))
}

func (s *Server) channelRestart(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Mode   string `json:"mode"`
		DryRun bool   `json:"dry_run"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	if req.DryRun {
		mode, warnings, err := s.channel.PlanRestart(r.Context(), req.Mode)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("channel.restart", 1, warnings, map[string]any{"mode": mode, "container": s.cfg.DockerContainer}))
	}
	rep := s.restartChannel(context.WithoutCancel(r.Context()), r, req.Mode)
	if rep.err != nil {
		return rep.err
	}
	return writeJSON(w, http.StatusOK, rep)
}

func (s *Server) channelLogs(w http.ResponseWriter, r *http.Request) error {
	tail, err := queryInt(r, "tail", defaultLogTail, 0, maxLogTail)
	if err != nil {
		return err
	}
	follow, err := queryBool(r, "follow")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if !follow {
		timeout := time.AfterFunc(30*time.Second, cancel)
		defer timeout.Stop()
	}
	stream, err := s.channel.Logs(ctx, tail, follow)
	if err != nil {
		return err
	}
	defer stream.Close()
	if follow {
		return s.streamLogs(ctx, cancel, w, r, stream)
	}
	lines := []ops.LogLine{}
	if err := stream.Each(func(l ops.LogLine) error {
		lines = append(lines, l)
		return nil
	}); err != nil {
		return apperr.New(http.StatusBadGateway, "DOCKER_ERROR", "could not read the container log").Wrap(err)
	}
	return writeJSON(w, http.StatusOK, map[string]any{"container": s.cfg.DockerContainer, "tail": tail, "lines": lines})
}

func (s *Server) streamLogs(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, r *http.Request, stream *ops.LogStream) error {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	lines := make(chan ops.LogLine, 256)
	var readErr error
	go func() {
		defer close(lines)
		readErr = stream.Each(func(l ops.LogLine) error {
			select {
			case lines <- l:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() {
		cancel()
		_ = stream.Close()
		for range lines {
		}
	}()

	send := func(event string, v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if event != "" {
			event = "event: " + event + "\n"
		}
		_, err = fmt.Fprintf(w, "%sdata: %s\n\n", event, raw)
		return err
	}
	heartbeat := time.NewTicker(sseHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.streams.Done():
			return nil
		case <-heartbeat.C:
			if _, err := s.authenticate(r); err != nil {
				return nil
			}
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return nil
			}
		case l, ok := <-lines:
			if !ok {
				if readErr != nil {
					_ = send("stream-error", map[string]any{"message": readErr.Error()})
				} else {
					_ = send("end", map[string]any{"message": "log stream ended"})
				}
				_ = rc.Flush()
				return nil
			}
			if err := send("", l); err != nil {
				return nil
			}
			if len(lines) == 0 && rc.Flush() != nil {
				return nil
			}
		}
	}
}

func (s *Server) launcherConfig(w http.ResponseWriter, r *http.Request) error {
	c, err := s.launcher.Config(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, s.enrichLauncherConfig(r.Context(), c))
}

func (s *Server) launcherConfigUpdate(w http.ResponseWriter, r *http.Request) error {
	var patch json.RawMessage
	if err := readJSON(w, r, &patch, false); err != nil {
		return err
	}
	c, err := s.launcher.UpdateConfig(r.Context(), patch)
	if err == nil && c.PVFProtection == launcher.PVFEncrypt {
		err = s.ensurePVFKey(r)
	}
	s.record(r, "ops", "launcher.config", c.ServerName, map[string]any{
		"gateway_url": c.GatewayURL, "game_host": c.GameHost, "hot_update_enabled": c.HotUpdateEnabled, "hot_update_pvf": c.HotUpdatePVF, "include_assist": c.IncludeAssist,
		"include_publickey": c.IncludePublicKey, "launcher_exe_name": c.LauncherExeName, "pvf_protection": c.PVFProtection,
	}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, c)
}

func (s *Server) launcherBackgroundUpdate(w http.ResponseWriter, r *http.Request) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, launcher.MaxBackgroundBytes))
	if err != nil {
		return err
	}
	b, err := s.launcher.Backgrounds().Set(data)
	s.record(r, "ops", "launcher.background", "custom", map[string]any{"sha256": b.SHA256, "size_bytes": len(data)}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"background_sha256": b.SHA256, "size_bytes": len(b.Data), "width": b.Width, "height": b.Height,
	})
}

func (s *Server) launcherBackgroundReset(w http.ResponseWriter, r *http.Request) error {
	err := s.launcher.Backgrounds().Clear()
	s.record(r, "ops", "launcher.background", "default", nil, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"background_sha256": ""})
}

func (s *Server) launcherBuild(w http.ResponseWriter, r *http.Request) error {
	var req launcher.BuildRequest
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	pkg, err := s.launcher.Prepare(r.Context(), req)
	s.record(r, "ops", "launcher.build", req.Arch, map[string]any{
		"server_name": req.ServerName, "gateway_url": req.GatewayURL, "game_host": req.GameHost, "hot_update_enabled": req.HotUpdateEnabled,
		"include_publickey": req.IncludePublicKey, "launcher_exe_name": req.LauncherExeName, "pvf_protection": req.PVFProtection,
	}, err)
	if err != nil {
		return err
	}
	defer pkg.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+pkg.Filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := pkg.WriteZIP(w); err != nil {
		log.Printf("launcher: build aborted: %v", err)
		panic(http.ErrAbortHandler)
	}
	if saved, cfgErr := s.launcher.Config(r.Context()); cfgErr == nil {
		s.recordLauncherBuilt(r.Context(), saved)
	}
	return nil
}
