package gm

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/pvf"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

const (
	batchWorkers   = 4
	maxFailures    = 200
	maxSelected    = 10000
	keepJobs       = 20
	previewSamples = 20
	mailTimeout    = 30 * time.Second
)

type BatchMail struct {
	TargetMode  string  `json:"target_mode"`
	CharacNos   []int64 `json:"charac_nos"`
	ExcludeBots *bool   `json:"exclude_bots"`
	DryRun      bool    `json:"dry_run"`
	Mail
}

type receiver struct {
	CharacNo int64  `json:"charac_no"`
	Name     string `json:"charac_name"`
}

type BatchFailure struct {
	CharacNo int64  `json:"charac_no"`
	Name     string `json:"charac_name"`
	Error    string `json:"error"`
}

type BatchJob struct {
	ID          string           `json:"job_id"`
	Status      string           `json:"status"`
	TargetMode  string           `json:"target_mode"`
	Title       string           `json:"title"`
	Players     int              `json:"player_count"`
	Processed   int              `json:"processed"`
	Sent        *int             `json:"sent"`
	Failed      *int             `json:"failed_count"`
	MailCount   int              `json:"mail_count"`
	Failures    []BatchFailure   `json:"failures"`
	Attachments []AttachmentInfo `json:"attachments"`
	Warnings    []string         `json:"warnings"`
	Error       string           `json:"error"`
	StartedAt   time.Time        `json:"started_at"`
	FinishedAt  *time.Time       `json:"finished_at"`

	done chan struct{}
}

type batchJobs struct {
	mu   sync.Mutex
	jobs []*BatchJob
}

func (j *BatchJob) snapshot() *BatchJob {
	c := *j
	c.Failures = slices.Clone(j.Failures)
	return &c
}

type BatchPreview struct {
	TargetMode  string           `json:"target_mode"`
	Players     int              `json:"player_count"`
	MailCount   int              `json:"mail_count"`
	Title       string           `json:"title"`
	Attachments []AttachmentInfo `json:"attachments"`
	Sample      []receiver       `json:"sample"`
	Skipped     []int64          `json:"skipped"`
	Warnings    []string         `json:"-"`
}

func (s *Service) receivers(ctx context.Context, req BatchMail) (to []receiver, skipped []int64, err error) {
	bots := map[int64]bool{}
	if req.ExcludeBots == nil || *req.ExcludeBots {
		if bots, err = s.botUIDs(ctx); err != nil {
			return nil, nil, err
		}
	}
	collect := func(cond string, args []any) error {
		return s.rows(ctx, func(r *sql.Rows) error {
			var c receiver
			var uid int64
			var name []byte
			if err := r.Scan(&c.CharacNo, &uid, &name); err != nil {
				return err
			}
			if !bots[uid] {
				c.Name = pvf.DecodeText(name)
				to = append(to, c)
			}
			return nil
		}, "SELECT charac_no, m_id, CAST(charac_name AS BINARY) FROM taiwan_cain.charac_info WHERE delete_flag = 0 AND "+cond+" ORDER BY charac_no", args...)
	}
	var ids []int64
	switch req.TargetMode {
	case "selected":
		if len(req.CharacNos) == 0 || len(req.CharacNos) > maxSelected {
			return nil, nil, apperr.BadRequest(fmt.Sprintf("charac_nos must list 1 to %d characters", maxSelected))
		}
		ids = slices.Clone(req.CharacNos)
		slices.Sort(ids)
		ids = slices.Compact(ids)
	case "online", "all":
		if len(req.CharacNos) > 0 {
			return nil, nil, apperr.BadRequest("charac_nos is only allowed with target_mode selected")
		}
		if req.TargetMode == "all" {
			return to, nil, collect("1 = 1", nil)
		}
		if ids, err = s.playing(ctx, bots); err != nil {
			return nil, nil, err
		}
	default:
		return nil, nil, apperr.BadRequest("target_mode must be selected, online or all")
	}
	err = chunks(ids, 1000, func(part []int64) error {
		cond, args := in("charac_no", part)
		return collect(cond, args)
	})
	if err != nil {
		return nil, nil, err
	}
	found := map[int64]bool{}
	for _, c := range to {
		found[c.CharacNo] = true
	}
	for _, id := range ids {
		if !found[id] {
			skipped = append(skipped, id)
		}
	}
	return to, skipped, nil
}

func (s *Service) PlanBatch(ctx context.Context, req BatchMail) (preview *BatchPreview, start func(finished func(*BatchJob)) *BatchJob, err error) {
	ctx, cancel := readCtx(ctx)
	defer cancel()
	p, err := s.prepareMail(ctx, req.Mail)
	if err != nil {
		return nil, nil, err
	}
	to, skipped, err := s.receivers(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	preview = &BatchPreview{
		TargetMode: req.TargetMode, Players: len(to), MailCount: len(to) * len(p.rows), Title: p.title, Attachments: p.attachments,
		Sample: append([]receiver{}, to[:min(len(to), previewSamples)]...), Skipped: append([]int64{}, skipped...), Warnings: slices.Clone(p.warnings),
	}
	if len(skipped) > 0 {
		preview.Warnings = append(preview.Warnings, fmt.Sprintf("%d characters are skipped because they do not exist, are deleted or are bots: %s", len(skipped), joinIDs(skipped, 10)))
	}
	if len(to) == 0 {
		preview.Warnings = append(preview.Warnings, "nobody would receive this mail")
	}
	return preview, func(finished func(*BatchJob)) *BatchJob { return s.startBatch(preview, p, to, finished) }, nil
}

func (s *Service) startBatch(preview *BatchPreview, p *parcel, to []receiver, finished func(*BatchJob)) *BatchJob {
	var id [8]byte
	_, _ = rand.Read(id[:])
	j := &BatchJob{
		ID: hex.EncodeToString(id[:]), Status: "running", TargetMode: preview.TargetMode, Title: p.title, Players: len(to),
		MailCount: preview.MailCount, Failures: []BatchFailure{}, Attachments: p.attachments, Warnings: preview.Warnings,
		StartedAt: time.Now().UTC(), done: make(chan struct{}),
	}
	s.jobs.mu.Lock()
	s.jobs.jobs = append(s.jobs.jobs, j)
	for i := 0; len(s.jobs.jobs) > keepJobs && i < len(s.jobs.jobs); {
		if s.jobs.jobs[i].FinishedAt != nil {
			s.jobs.jobs = slices.Delete(s.jobs.jobs, i, i+1)
		} else {
			i++
		}
	}
	s.jobs.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runBatch(j, p, to, finished)
	}()
	return j
}

var errStopped = errors.New("not attempted: the job was stopped")

func (s *Service) runBatch(j *BatchJob, p *parcel, to []receiver, finished func(*BatchJob)) {
	queue := make(chan receiver)
	var workers sync.WaitGroup
	sent, failed := 0, 0
	down := false
	report := func(c receiver, err error) {
		s.jobs.mu.Lock()
		defer s.jobs.mu.Unlock()
		j.Processed++
		if err == nil {
			sent++
			return
		}
		failed++
		if apperr.Code(mysql.ClassifyError(err)) == "GAME_DB_UNAVAILABLE" {
			down = true
			j.Error = "the game database became unreachable"
		}
		if len(j.Failures) < maxFailures {
			j.Failures = append(j.Failures, BatchFailure{c.CharacNo, c.Name, err.Error()})
		}
	}
	for range min(batchWorkers, max(len(to), 1)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for c := range queue {
				ctx, cancel := context.WithTimeout(context.Background(), mailTimeout)
				report(c, s.deliver(ctx, p, c.CharacNo))
				cancel()
			}
		}()
	}
	for _, c := range to {
		s.jobs.mu.Lock()
		stop := down
		s.jobs.mu.Unlock()
		if stop || s.ctx.Err() != nil {
			report(c, errStopped)
			continue
		}
		queue <- c
	}
	close(queue)
	workers.Wait()

	s.jobs.mu.Lock()
	now := time.Now().UTC()
	j.Sent, j.Failed, j.FinishedAt, j.Status = &sent, &failed, &now, "completed"
	if sent == 0 && failed > 0 {
		j.Status = "failed"
	}
	if s.ctx.Err() != nil && failed > 0 {
		j.Error = "the server was stopped while the mail was being sent"
	}
	result := j.snapshot()
	s.jobs.mu.Unlock()
	finished(result)
	close(j.done)
}

func (s *Service) Wait(ctx context.Context, j *BatchJob, d time.Duration) *BatchJob {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-j.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	return j.snapshot()
}

func (s *Service) Batch(id string) (*BatchJob, error) {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	for _, j := range s.jobs.jobs {
		if j.ID == id {
			return j.snapshot(), nil
		}
	}
	return nil, apperr.NotFound("no such mail job; finished jobs are kept until the server restarts")
}
