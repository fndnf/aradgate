package api

import (
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/audit"
)

const maxAuditImport = 256 << 20

func auditFilter(r *http.Request) (audit.Filter, error) {
	q := r.URL.Query()
	f := audit.Filter{Module: q.Get("module"), Action: q.Get("action"), Actor: q.Get("actor"), Status: q.Get("status"), Target: q.Get("target"), Query: q.Get("q")}
	for _, b := range []struct {
		name string
		dst  *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if raw := q.Get(b.name); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return f, apperr.BadRequest(b.name + " must be an RFC 3339 timestamp")
			}
			*b.dst = t
		}
	}
	return f, nil
}

func (s *Server) auditList(w http.ResponseWriter, r *http.Request) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	page, err := queryInt(r, "page", 1, 1, 1<<30)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "page_size", 20, 1, 200)
	if err != nil {
		return err
	}
	items, total, err := s.audit.List(r.Context(), f, page, size)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "meta": map[string]int{"page": page, "page_size": size, "total": total},
	})
}

func (s *Server) auditExport(w http.ResponseWriter, r *http.Request) error {
	f, err := auditFilter(r)
	if err != nil {
		return err
	}
	format := r.URL.Query().Get("format")
	switch format {
	case "", "jsonl":
		format = "jsonl"
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	default:
		return apperr.BadRequest(`format must be "jsonl" or "json"`)
	}
	s.record(r, "audit", "export", "", map[string]any{"format": format}, nil)
	w.Header().Set("Content-Disposition", `attachment; filename="aradgate-audit-`+time.Now().UTC().Format("20060102-150405")+"."+format+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := s.audit.Export(r.Context(), w, f, format == "json"); err != nil {
		log.Printf("audit: export aborted: %v", err)
		panic(http.ErrAbortHandler)
	}
	return nil
}

func (s *Server) auditImport(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuditImport)
	var src io.Reader = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		form, err := r.MultipartReader()
		if err != nil {
			return apperr.BadRequest("invalid multipart body")
		}
		for {
			part, err := form.NextPart()
			if errors.Is(err, io.EOF) {
				return apperr.BadRequest("missing the log archive file")
			}
			if err != nil {
				return err
			}
			if part.FileName() != "" {
				src = part
				break
			}
		}
	}
	imported, skipped, err := s.audit.Import(r.Context(), src)
	s.record(r, "audit", "import", "", map[string]any{"imported": imported, "skipped": skipped}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "skipped": skipped})
}

func (s *Server) auditClear(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Confirm bool `json:"confirm"`
		DryRun  bool `json:"dry_run"`
	}
	if err := readJSON(w, r, &req, true); err != nil {
		return err
	}
	confirm, err := queryBool(r, "confirm")
	if err != nil {
		return err
	}
	preview, err := queryBool(r, "dry_run")
	if err != nil {
		return err
	}
	if req.DryRun || preview {
		n, err := s.audit.Count(r.Context(), audit.Filter{})
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, dryRun("audit.clear", n, []string{"cleared logs cannot be restored; export them first"}, map[string]any{}))
	}
	if !req.Confirm && !confirm {
		return apperr.New(http.StatusBadRequest, "CONFIRMATION_REQUIRED", `clearing the log is irreversible; repeat the request with "confirm": true`)
	}
	n, err := s.audit.Clear(r.Context())
	s.record(r, "audit", "clear", "", map[string]any{"deleted": n}, err)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}
