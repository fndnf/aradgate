package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/bot"
	"github.com/aradgate/aradgate/internal/gm"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

func (s *Server) newBots() (*bot.Manager, error) {
	return bot.NewManager(bot.Options{
		Store: s.store,
		Token: func(uid int64) (string, error) {
			if uid <= 0 || uid > math.MaxInt32 {
				return "", fmt.Errorf("invalid UID %d", uid)
			}
			return s.gateway.Keys().Sign(uint32(uid))
		},
		OnAutoOnline: func(started int, err error) {
			e := audit.Entry{
				ActorType: "system", ActorName: "aradgate-server", Module: "bot", Action: "auto_online", Target: "restart",
				Params: audit.Params(map[string]any{"started": started}),
			}
			if err != nil {
				e.Status, e.ErrorMsg = audit.StatusFailed, err.Error()
			}
			if err := s.audit.Log(context.Background(), e); err != nil {
				log.Printf("audit: %s.%s could not be recorded: %v", e.Module, e.Action, err)
			}
		},
	})
}

func (s *Server) botStatus(w http.ResponseWriter, r *http.Request) error {
	st, err := s.bots.Status(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, st)
}

func (s *Server) botConfigUpdate(w http.ResponseWriter, r *http.Request) error {
	var patch bot.ConfigPatch
	if err := readJSON(w, r, &patch, false); err != nil {
		return err
	}
	cfg, err := s.bots.UpdateConfig(r.Context(), patch)
	s.record(r, "bot", "config.update", "bot_config", map[string]any{"changes": patch}, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"config": cfg})
}

func (s *Server) botStart(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Count int    `json:"count"`
		Group string `json:"group"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	uids, err := s.bots.Start(r.Context(), req.Count, req.Group)
	s.record(r, "bot", "start", botTarget(req.Group), map[string]any{"count": req.Count, "group": req.Group, "started": len(uids)}, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"started": len(uids), "uids": uids})
}

func (s *Server) botStop(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		All   bool   `json:"all"`
		Count int    `json:"count"`
		Group string `json:"group"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	uids, err := s.bots.Stop(r.Context(), req.All, req.Count, req.Group)
	s.record(r, "bot", "stop", botTarget(req.Group), map[string]any{"all": req.All, "count": req.Count, "group": req.Group, "stopped": len(uids)}, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"stopped": len(uids), "uids": uids})
}

func botTarget(group string) string {
	if group = strings.TrimSpace(group); group != "" {
		return "group:" + group
	}
	return "bots"
}

func (s *Server) botSay(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Text string  `json:"text"`
		UIDs []int64 `json:"bot_uids"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	res, err := s.bots.Say(req.Text, req.UIDs)
	params := map[string]any{"text": req.Text, "bot_uids": req.UIDs}
	if res != nil {
		params["sent"], params["failed"] = len(res.Sent), len(res.Failed)
	}
	s.record(r, "bot", "say", "bots", params, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"sent": len(res.Sent), "uids": res.Sent, "failed": res.Failed})
}

func (s *Server) botRoster(w http.ResponseWriter, r *http.Request) error {
	items, err := s.bots.Roster(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"items": items, "meta": map[string]int{"total": len(items)}})
}

func (s *Server) botRosterSave(w http.ResponseWriter, r *http.Request) error {
	var patch bot.EntryPatch
	if err := readJSON(w, r, &patch, false); err != nil {
		return err
	}
	saved, warning, err := s.saveBot(r.Context(), patch)
	params := map[string]any{"changes": patch}
	if warning != "" {
		params["warning"] = warning
	}
	s.record(r, "bot", "roster.save", fmt.Sprintf("uid:%d", patch.UID), params, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"bot": saved, "warning": warning})
}

func (s *Server) saveBot(ctx context.Context, patch bot.EntryPatch) (*bot.BotStatus, string, error) {
	e, known, err := s.bots.Merged(ctx, patch)
	if err != nil {
		return nil, "", err
	}
	warning := ""
	if !known || patch.CharacNo != nil || e.CharacName == "" {
		list, err := s.gm.Characters(ctx, gm.Search{Mode: "uid", Text: strconv.FormatInt(e.UID, 10), Page: gm.Page{Number: 1, Size: 200}})
		err = mysql.ClassifyError(err)
		var ae *apperr.Error
		switch {
		case err == nil:
			i := slices.IndexFunc(list.Items, func(c gm.Character) bool { return c.CharacNo == e.CharacNo })
			if i < 0 {
				return nil, "", apperr.BadRequest(fmt.Sprintf("account %d has no character %d", e.UID, e.CharacNo))
			}
			patch.CharacName, patch.AccountName = &list.Items[i].Name, &list.Items[i].Account
		case errors.As(err, &ae) && ae.Status == http.StatusServiceUnavailable:
			warning = "the game database is not reachable, so the character was not verified"
		default:
			return nil, "", err
		}
	}
	saved, err := s.bots.SaveEntry(ctx, patch)
	return saved, warning, err
}

func (s *Server) botRosterRemove(w http.ResponseWriter, r *http.Request) error {
	uid, err := pathID(r, "uid")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	e, err := s.bots.RemoveEntry(ctx, uid)
	params := map[string]any{}
	if e != nil {
		params["charac_no"], params["charac_name"] = e.CharacNo, e.CharacName
	}
	s.record(r, "bot", "roster.remove", fmt.Sprintf("uid:%d", uid), params, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, map[string]any{"uid": uid})
}
