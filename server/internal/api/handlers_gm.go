package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/pvf"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

const batchWait = 20 * time.Second

func gameDB(h handlerFunc) handlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error { return mysql.ClassifyError(h(w, r)) }
}

func (s *Server) gmDone(r *http.Request, action, target string, params map[string]any, err error) error {
	err = mysql.ClassifyError(err)
	s.record(r, "gm", action, target, params, err)
	return err
}

func writeOK(w http.ResponseWriter, status int, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	fields["ok"] = json.RawMessage("true")
	return writeJSON(w, status, fields)
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.BadRequest(name + " must be a positive integer")
	}
	return id, nil
}

func queryPage(r *http.Request, size int) (gm.Page, error) {
	page, err := queryInt(r, "page", 1, 1, 1_000_000)
	if err != nil {
		return gm.Page{}, err
	}
	size, err = queryInt(r, "page_size", size, 1, 200)
	return gm.Page{Number: page, Size: size}, err
}

func writeList(w http.ResponseWriter, items any, p gm.Page, total int) error {
	return writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "meta": map[string]int{"page": p.Number, "page_size": p.Size, "total": total},
	})
}

func accountTarget(uid int64, a *gm.Account) string {
	if a == nil {
		return fmt.Sprintf("uid:%d", uid)
	}
	return fmt.Sprintf("uid:%d %s", uid, a.Name)
}

func characterTarget(cid int64, name string) string {
	return strings.TrimSpace(fmt.Sprintf("cid:%d %s", cid, name))
}

func (s *Server) itemIndexStart(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Force bool `json:"force"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	st, started := s.items.Start(req.Force, "manual")
	if started {
		s.record(r, "gm", "items.index", "Script.pvf", map[string]any{"force": req.Force}, nil)
	}
	return writeJSON(w, http.StatusAccepted, struct {
		pvf.Status
		Started bool `json:"started"`
	}{st, started})
}

func (s *Server) itemIndexStatus(w http.ResponseWriter, _ *http.Request) error {
	st := s.items.Status()
	var progress *float64
	if st.Total > 0 {
		v := float64(st.Indexed) / float64(st.Total)
		progress = &v
	}
	return writeJSON(w, http.StatusOK, struct {
		pvf.Status
		Progress *float64 `json:"progress"`
	}{st, progress})
}

func (s *Server) itemSearch(w http.ResponseWriter, r *http.Request) error {
	page, err := queryPage(r, 20)
	if err != nil {
		return err
	}
	v := r.URL.Query()
	q := pvf.Query{Text: v.Get("q"), Category: v.Get("category"), SubCategory: v.Get("sub_category"), Page: page.Number, PageSize: page.Size}
	if q.SubCategory == "" && !slices.Contains(pvf.Categories, q.Category) {
		q.Category, q.SubCategory = "", q.Category
	}
	items, total, err := s.items.Search(r.Context(), q)
	if err != nil {
		return err
	}
	return writeList(w, items, page, total)
}

func gmSearch(r *http.Request, mode string) (gm.Search, error) {
	v := r.URL.Query()
	q := gm.Search{Mode: v.Get("mode"), Text: strings.TrimSpace(v.Get("q")), ExcludeBots: true}
	if q.Mode == "" {
		q.Mode = mode
	}
	var err error
	if v.Get("exclude_bots") != "" {
		if q.ExcludeBots, err = queryBool(r, "exclude_bots"); err != nil {
			return q, err
		}
	}
	q.Page, err = queryPage(r, 50)
	return q, err
}

func (s *Server) accountList(w http.ResponseWriter, r *http.Request) error {
	q, err := gmSearch(r, "account")
	if err != nil {
		return err
	}
	list, err := s.gm.Accounts(r.Context(), q)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, q.Page, list.Total)
}

func (s *Server) accountDetail(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	a, err := s.gm.Account(r.Context(), uid)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, a)
}

func (s *Server) accountPassword(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	var req struct {
		Password    string `json:"password"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if req.Password == "" {
		req.Password = req.NewPassword
	}
	a, err := s.gm.SetPassword(r.Context(), uid, req.Password)
	if err := s.gmDone(r, "account.password", accountTarget(uid, a), nil, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"uid": uid, "account_name": a.Name})
}

func (s *Server) accountBan(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	var req gm.BanRequest
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	ban, a, err := s.gm.SetBan(r.Context(), uid, req)
	action, params := "account.unban", map[string]any{}
	if req.Banned != nil && *req.Banned {
		action, params = "account.ban", map[string]any{"reason": req.Reason, "duration_hours": req.DurationHours + 24*req.DurationDays}
		if ban != nil {
			params["end_time"] = ban.EndTime
		}
	}
	if err := s.gmDone(r, action, accountTarget(uid, a), params, err); err != nil {
		return err
	}
	warnings := []string{}
	if ban.Banned && a.Online {
		warnings = append(warnings, "the account is online; the ban takes effect at the next login")
	}
	return writeOK(w, http.StatusOK, map[string]any{
		"uid": uid, "account_name": a.Name, "banned": ban.Banned, "ban": ban, "is_online": a.Online, "warnings": warnings,
	})
}

func (s *Server) accountResetCreateLimit(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	previous, a, err := s.gm.ResetCreateLimit(r.Context(), uid)
	if err := s.gmDone(r, "account.reset-create-limit", accountTarget(uid, a), map[string]any{"previous_count": previous}, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"uid": uid, "account_name": a.Name, "previous_count": previous, "create_count": 0})
}

func (s *Server) accountUnlockNightmare(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	raised, a, err := s.gm.UnlockNightmare(r.Context(), uid)
	if err := s.gmDone(r, "account.unlock-nightmare", accountTarget(uid, a), map[string]any{"unlocked": raised}, err); err != nil {
		return err
	}
	warnings := []string{}
	if a.Online {
		warnings = append(warnings, "the account is online; it has to log in again, and the game may overwrite the change until then")
	}
	return writeOK(w, http.StatusOK, map[string]any{"uid": uid, "account_name": a.Name, "unlocked": raised, "is_online": a.Online, "warnings": warnings})
}

func (s *Server) characterList(w http.ResponseWriter, r *http.Request) error {
	q, err := gmSearch(r, "char")
	if err != nil {
		return err
	}
	list, err := s.gm.Characters(r.Context(), q)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, q.Page, list.Total)
}

func outcomeParams(params map[string]any, o *gm.Outcome) map[string]any {
	if o != nil {
		params["was_online"], params["affected_count"] = o.Online, o.Affected
		if o.Before != nil {
			params["before"], params["after"] = o.Before, o.After
		}
	}
	return params
}

func (s *Server) characterAction(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	var req gm.ActionRequest
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	name := r.PathValue("action")
	res, err := s.gm.CharacterAction(r.Context(), cid, name, req)
	if err == nil && req.DryRun {
		return writeJSON(w, http.StatusOK, dryRun("character."+name, res.Affected, res.Warnings,
			map[string]any{"character": res.Character, "before": res.Before, "after": res.After, "was_online": res.Online}))
	}
	if !req.DryRun {
		params, target := map[string]any{"force_online": req.ForceOnline, "params": req.Params}, characterTarget(cid, "")
		if res != nil {
			params, target = outcomeParams(params, res.Outcome), characterTarget(cid, res.Character.Name)
		}
		err = s.gmDone(r, "character."+name, target, params, err)
	}
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}

func (s *Server) ceraRatio(w http.ResponseWriter, r *http.Request) error {
	ratio, err := s.gm.Ratio(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, ratio)
}

func (s *Server) ceraRatioUpdate(w http.ResponseWriter, r *http.Request) error {
	var req gm.Ratio
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if err := s.gmDone(r, "cera.ratio", "", map[string]any{"ratio": req}, s.gm.SetRatio(r.Context(), req)); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, req)
}

func (s *Server) ceraRecharge(w http.ResponseWriter, r *http.Request) error {
	var req gm.CeraRequest
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	if req.DryRun {
		return apperr.BadRequest("recharges have no dry run")
	}
	return s.ceraWrite(w, r, "cera.recharge", req, s.gm.Recharge)
}

func (s *Server) ceraInit(w http.ResponseWriter, r *http.Request) error {
	var req gm.CeraRequest
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	return s.ceraWrite(w, r, "cera.init", req, s.gm.InitCera)
}

func (s *Server) recordOnlineRewardRun() func(gm.OnlineRewardRun) {
	var lastOutage atomic.Bool
	return func(run gm.OnlineRewardRun) {
		hasErr := run.Error != "" || run.Failed > 0
		if run.Awarded == 0 && !hasErr {
			lastOutage.Store(false)
			return
		}
		if run.Awarded == 0 && run.Error != "" {
			if lastOutage.Swap(true) {
				return
			}
		} else {
			lastOutage.Store(false)
		}
		e := audit.Entry{
			ActorType: "system",
			ActorName: "aradgate-server",
			Module:    "gm",
			Action:    "cera.online-reward.grant",
			Target:    fmt.Sprintf("online:%d", run.OnlineAccounts),
			Params: audit.Params(map[string]any{
				"online_accounts": run.OnlineAccounts,
				"awarded":         run.Awarded,
				"failed":          run.Failed,
				"cera":            run.Cera,
				"cera_point":      run.CeraPoint,
			}),
		}
		if hasErr {
			e.Status = audit.StatusFailed
			if run.Error != "" {
				e.ErrorMsg = run.Error
			} else {
				e.ErrorMsg = fmt.Sprintf("%d of %d online accounts failed", run.Failed, run.OnlineAccounts)
			}
		}
		if err := s.audit.Log(context.Background(), e); err != nil {
			log.Printf("audit: %s.%s could not be recorded: %v", e.Module, e.Action, err)
		}
	}
}

func (s *Server) ceraOnlineReward(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, s.gm.OnlineRewardStatus())
}

func (s *Server) ceraOnlineRewardUpdate(w http.ResponseWriter, r *http.Request) error {
	var req gm.OnlineRewardPatch
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	st, err := s.gm.SetOnlineReward(r.Context(), req)
	params := map[string]any{"changes": req}
	if err == nil {
		params["config"] = st.Config
	}
	if err := s.gmDone(r, "cera.online-reward.config", "gm.online_cera", params, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, st)
}

func (s *Server) ceraOnlineRewardRun(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	run, err := s.gm.RunOnlineRewardNow(r.Context(), req.DryRun)
	if req.DryRun {
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("cera.online-reward.run", run.OnlineAccounts, []string{}, run))
	}
	params := map[string]any{
		"online_accounts": run.OnlineAccounts,
		"awarded":         run.Awarded,
		"failed":          run.Failed,
		"cera":            run.Cera,
		"cera_point":      run.CeraPoint,
	}
	auditErr := err
	if auditErr == nil && run.Failed > 0 {
		auditErr = fmt.Errorf("%d of %d online accounts failed: %s", run.Failed, run.OnlineAccounts, run.Error)
	}
	s.record(r, "gm", "cera.online-reward.run", fmt.Sprintf("online:%d", run.OnlineAccounts), params, mysql.ClassifyError(auditErr))
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, run)
}

func (s *Server) ceraWrite(w http.ResponseWriter, r *http.Request, action string, req gm.CeraRequest,
	write func(context.Context, gm.CeraRequest) (*gm.CeraResult, error)) error {
	res, err := write(r.Context(), req)
	if req.DryRun {
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun(action, 1, []string{"the current balances are overwritten"}, res))
	}
	params, target := map[string]any{"cera": req.Cera, "cera_point": req.CeraPoint}, fmt.Sprintf("uid:%d", req.UID)
	if req.Units != 0 {
		params["units"] = req.Units
	}
	if res != nil {
		target = strings.TrimSpace(target + " " + res.Account)
		params["balance_before"], params["balance_after"] = [2]int64{res.PrevCera, res.PrevCeraPoint}, [2]int64{res.Cera, res.CeraPoint}
	}
	if err := s.gmDone(r, action, target, params, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}

func (s *Server) mailSend(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		CharacNo int64 `json:"charac_no"`
		gm.Mail
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	res, err := s.gm.SendMail(r.Context(), req.CharacNo, req.Mail)
	target := characterTarget(req.CharacNo, "")
	if res != nil {
		target = characterTarget(req.CharacNo, res.Character.Name)
	}
	if err := s.gmDone(r, "mail.send", target, map[string]any{"title": req.Title, "attachments": req.Attachments}, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}

func (s *Server) mailBatch(w http.ResponseWriter, r *http.Request) error {
	var req gm.BatchMail
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	target := req.TargetMode
	params := map[string]any{
		"title": req.Title, "attachments": req.Attachments, "exclude_bots": req.ExcludeBots == nil || *req.ExcludeBots,
	}
	preview, start, err := s.gm.PlanBatch(r.Context(), req)
	if err != nil {
		if req.DryRun {
			return err
		}
		return s.gmDone(r, "mail.batch", target, params, err)
	}
	if req.DryRun {
		return writeJSON(w, http.StatusOK, dryRun("mail.batch", preview.Players, preview.Warnings, preview))
	}
	params["player_count"] = preview.Players
	s.record(r, "gm", "mail.batch.start", target, params, nil)
	job := start(func(j *gm.BatchJob) {
		done := map[string]any{"job_id": j.ID, "title": req.Title, "player_count": j.Players, "sent": j.Sent, "failed": j.Failed, "failures": j.Failures[:min(len(j.Failures), 20)]}
		var err error
		if *j.Failed > 0 {
			err = fmt.Errorf("%d of %d characters did not get the mail", *j.Failed, j.Players)
		}
		s.record(r, "gm", "mail.batch", target, done, err)
	})
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	defer context.AfterFunc(s.streams, stop)()
	return writeOK(w, http.StatusOK, s.gm.Wait(ctx, job, batchWait))
}

func (s *Server) mailBatchStatus(w http.ResponseWriter, r *http.Request) error {
	job, err := s.gm.Batch(r.PathValue("job_id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, job)
}

func (s *Server) mailList(w http.ResponseWriter, r *http.Request) error {
	page, err := queryPage(r, 20)
	if err != nil {
		return err
	}
	q := gm.MailQuery{Filter: r.URL.Query().Get("filter"), Page: page}
	if q.Filter == "" {
		q.Filter = "all"
	}
	if raw := r.URL.Query().Get("charac_no"); raw != "" {
		if q.CharacNo, err = strconv.ParseInt(raw, 10, 64); err != nil || q.CharacNo <= 0 {
			return apperr.BadRequest("charac_no must be a positive integer")
		}
	}
	list, err := s.gm.Mails(r.Context(), q)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, page, list.Total)
}

func (s *Server) mailPrune(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	n, err := s.gm.PruneClaimed(r.Context(), req.DryRun)
	if req.DryRun {
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("mail.prune-claimed", int(n), []string{"deleted mail records cannot be restored"}, map[string]any{}))
	}
	if err := s.gmDone(r, "mail.prune-claimed", "", map[string]any{"deleted": n}, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"deleted_count": n})
}

const eventHint = "the channels read events when they start: restart the channel to apply the change"

func (s *Server) eventPresets(w http.ResponseWriter, r *http.Request) error {
	presets, catalog := s.gm.EventPresets(r.Context())
	return writeJSON(w, http.StatusOK, map[string]any{"items": presets, "catalog": catalog})
}

func (s *Server) eventList(w http.ResponseWriter, r *http.Request) error {
	events, err := s.gm.Events(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"items": events})
}

func eventParams(e *gm.Event) map[string]any {
	if e == nil {
		return nil
	}
	return map[string]any{"event_type": e.EventType, "parameter1": e.Parameter1, "parameter2": e.Parameter2, "server_id": e.ServerID,
		"start_time": e.Start, "end_time": e.End, "expl": e.Expl}
}

func (s *Server) eventAdd(w http.ResponseWriter, r *http.Request) error {
	var req gm.EventRequest
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	e, err := s.gm.AddEvent(r.Context(), req)
	params, target := eventParams(e), ""
	if e != nil {
		target = fmt.Sprintf("log_id:%d", e.LogID)
	} else {
		params = map[string]any{"request": req}
	}
	if err := s.gmDone(r, "event.add", target, params, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusCreated, struct {
		*gm.Event
		Restart bool   `json:"restart_required"`
		Hint    string `json:"hint"`
	}{e, true, eventHint})
}

func (s *Server) eventRemove(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "log_id")
	if err != nil {
		return err
	}
	e, err := s.gm.RemoveEvent(r.Context(), id)
	if err := s.gmDone(r, "event.remove", fmt.Sprintf("log_id:%d", id), eventParams(e), err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"log_id": id, "restart_required": true, "hint": eventHint})
}

func (s *Server) bagView(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	bag, err := s.gm.Bag(r.Context(), cid, r.PathValue("container"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, bag)
}

func (s *Server) bagUpdate(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	var req gm.BagUpdate
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	container := r.PathValue("container")
	res, err := s.gm.UpdateBag(r.Context(), cid, container, req)
	if req.DryRun {
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("bag.update", res.Affected, res.Warnings,
			map[string]any{"container": container, "before": res.Before, "after": res.After, "was_online": res.Online}))
	}
	params, target := map[string]any{"container": container, "force_online": req.ForceOnline}, characterTarget(cid, "")
	if res != nil {
		params, target = outcomeParams(params, res.Outcome), characterTarget(cid, res.Character.Name)
	}
	if err := s.gmDone(r, "bag.update", target, params, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}

func (s *Server) bagExport(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	container := r.URL.Query().Get("container")
	if container == "" {
		container = "all"
	}
	bundle, err := s.gm.ExportBag(r.Context(), cid, container)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="aradgate-bag-%d-%s-%s.json"`, cid, container, time.Now().UTC().Format("20060102-150405")))
	return writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) bagImport(w http.ResponseWriter, r *http.Request) error {
	cid, err := pathID(r, "cid")
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gm.MaxBundle))
	if err != nil {
		return err
	}
	var body struct {
		Schema string `json:"schema"`
		gm.ImportRequest
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return apperr.BadRequest("invalid JSON body: " + err.Error())
	}
	req := body.ImportRequest
	if body.Schema != "" && len(req.Bundle) == 0 {
		req.Bundle = raw
	}
	if len(req.Bundle) == 0 || bytes.Equal(req.Bundle, []byte("null")) {
		return apperr.BadRequest("bundle is required")
	}
	for name, dst := range map[string]*bool{"dry_run": &req.DryRun, "force_online": &req.ForceOnline} {
		v, err := queryBool(r, name)
		if err != nil {
			return err
		}
		*dst = *dst || v
	}
	res, err := s.gm.ImportBag(r.Context(), cid, req)
	if req.DryRun {
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("bag.import", res.Affected, res.Warnings,
			map[string]any{"character": res.Character, "source": res.Source, "containers": res.Containers, "was_online": res.Online}))
	}
	params, target := map[string]any{"force_online": req.ForceOnline}, characterTarget(cid, "")
	if res != nil {
		params, target = outcomeParams(params, res.Outcome), characterTarget(cid, res.Character.Name)
		params["source"], params["containers"], params["applied"] = res.Source, res.Containers, res.Applied
	}
	if err := s.gmDone(r, "bag.import", target, params, err); err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}
