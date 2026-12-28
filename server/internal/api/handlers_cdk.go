package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/audit"
	"github.com/aradgate/aradgate/internal/cdk"
)

func (s *Server) gatewayCharacters(w http.ResponseWriter, r *http.Request) error {
	var req struct{ Username, Password string }
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	p, err := s.gateway.Authenticate(r.Context(), req.Username, req.Password, clientIP(r, s.cfg.TrustProxy))
	if err != nil {
		return err
	}
	list, err := s.gm.PlayerCharacters(r.Context(), p.UID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"uid": p.UID, "username": p.Username, "characters": list})
}

func (s *Server) gatewayRedeem(w http.ResponseWriter, r *http.Request) error {
	var req cdk.Request
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	req.IP = clientIP(r, s.cfg.TrustProxy)
	res, err := s.cdk.Redeem(r.Context(), req)
	if res != nil {
		s.recordEntry(r, audit.Entry{
			ActorType: "player", ActorName: res.Username, Module: "cdk", Action: "redeem", Target: res.Code,
			Params: audit.Params(map[string]any{
				"uid": res.UID, "charac_no": res.CharacNo, "batch_id": res.BatchID, "redemption_id": res.RedemptionID, "ip": req.IP,
			}),
		}, err)
	}
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, res)
}

func batchTarget(id int64, b *cdk.Batch) string {
	if b == nil {
		return fmt.Sprintf("batch:%d", id)
	}
	return fmt.Sprintf("batch:%d %s", id, b.Name)
}

func (s *Server) cdkBatchList(w http.ResponseWriter, r *http.Request) error {
	page, err := queryPage(r, 50)
	if err != nil {
		return err
	}
	list, err := s.cdk.Batches(r.Context(), page)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, page, list.Total)
}

func (s *Server) cdkBatchCreate(w http.ResponseWriter, r *http.Request) error {
	var req cdk.NewBatch
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	res, err := s.cdk.Create(r.Context(), req)
	params := map[string]any{"code_mode": req.CodeMode, "reward": req.Reward, "max_uses_per_account": req.MaxUsesPerAccount, "total_uses_limit": req.TotalUsesLimit}
	target := req.Name
	if err == nil {
		target, params["codes"] = batchTarget(res.Batch.ID, res.Batch), len(res.Codes)
	}
	s.record(r, "cdk", "batch.create", target, params, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusCreated, res)
}

func (s *Server) cdkBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	b, err := s.cdk.Batch(r.Context(), id)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, b)
}

func (s *Server) cdkBatchUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var patch json.RawMessage
	if err := readJSON(w, r, &patch, false); err != nil {
		return err
	}
	b, err := s.cdk.Update(r.Context(), id, patch)
	s.record(r, "cdk", "batch.update", batchTarget(id, b), map[string]any{"changes": patch}, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, b)
}

func (s *Server) cdkBatchDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	confirm, err := queryBool(r, "confirm")
	if err != nil {
		return err
	}
	if !req.Confirm && !confirm {
		return apperr.New(http.StatusBadRequest, "CONFIRMATION_REQUIRED", `deleting a batch removes all its codes; repeat the request with "confirm": true`)
	}
	b, err := s.cdk.Delete(r.Context(), id)
	params := map[string]any{}
	if b != nil {
		params["codes"], params["active_codes"] = b.TotalCodes, b.ActiveCodes
	}
	s.record(r, "cdk", "batch.delete", batchTarget(id, b), params, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "deleted_codes": b.TotalCodes})
}

func (s *Server) cdkCodes(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	page, err := queryPage(r, 50)
	if err != nil {
		return err
	}
	q := cdk.CodeQuery{Status: r.URL.Query().Get("status"), Text: r.URL.Query().Get("q"), Page: page}
	if q.Status == "" {
		q.Status = "all"
	}
	list, err := s.cdk.Codes(r.Context(), id, q)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, page, list.Total)
}

func (s *Server) cdkGenerate(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req struct {
		Count  int    `json:"count"`
		Prefix string `json:"prefix"`
	}
	if err := readJSON(w, r, &req, false); err != nil {
		return err
	}
	codes, err := s.cdk.Generate(r.Context(), id, req.Count, req.Prefix)
	s.record(r, "cdk", "codes.generate", batchTarget(id, nil), map[string]any{"count": req.Count}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "batch_id": id, "count": len(codes), "codes": codes})
}

func (s *Server) cdkExport(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	format, status := r.URL.Query().Get("format"), r.URL.Query().Get("status")
	contentType := "text/plain; charset=utf-8"
	switch format {
	case "", "txt":
		format = "txt"
	case "csv":
		contentType = "text/csv; charset=utf-8"
	default:
		return apperr.BadRequest("format must be txt or csv")
	}
	switch status {
	case "":
		status = "active"
	case "active", "all":
	default:
		return apperr.BadRequest("status must be active or all")
	}
	b, err := s.cdk.Batch(r.Context(), id)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	err = s.cdk.Export(r.Context(), &buf, id, format, status)
	s.record(r, "cdk", "codes.export", batchTarget(id, b), map[string]any{"format": format, "status": status}, err)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="cdk-batch-%d.%s"`, id, format))
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = buf.WriteTo(w)
	return nil
}

func (s *Server) cdkRevoke(w http.ResponseWriter, r *http.Request) error {
	code := cdk.NormalizeCode(r.PathValue("code"))
	c, err := s.cdk.Revoke(r.Context(), code)
	s.record(r, "cdk", "code.revoke", code, nil, err)
	if err != nil {
		return err
	}
	return writeOK(w, http.StatusOK, c)
}

func (s *Server) cdkRedemptions(w http.ResponseWriter, r *http.Request) error {
	page, err := queryPage(r, 50)
	if err != nil {
		return err
	}
	q := cdk.RedemptionQuery{Code: r.URL.Query().Get("code"), Page: page}
	for name, dst := range map[string]*int64{"batch_id": &q.BatchID, "uid": &q.UID} {
		raw := r.URL.Query().Get(name)
		if raw == "" {
			continue
		}
		if *dst, err = strconv.ParseInt(raw, 10, 64); err != nil || *dst <= 0 {
			return apperr.BadRequest(name + " must be a positive integer")
		}
	}
	list, err := s.cdk.Redemptions(r.Context(), q)
	if err != nil {
		return err
	}
	return writeList(w, list.Items, page, list.Total)
}
