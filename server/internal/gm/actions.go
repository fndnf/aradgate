package gm

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/store/mysql"
)

const (
	infiniteWeight         = 98760000
	bothSpecialEquipSlots  = 3
	maxExpertJobExp        = 2054
	maxExpertInfo          = 999999999
	maxLevel               = 86
	maxPvPGrade            = 34
	maxNameBytes           = 20
	lastEquippedAvatarSlot = 9
	equippedCreatureSlot   = 238
)

type ActionRequest struct {
	ForceOnline bool            `json:"force_online"`
	DryRun      bool            `json:"dry_run"`
	Params      json.RawMessage `json:"params"`
}

type ActionResult struct {
	Action    string    `json:"action"`
	Character Character `json:"character"`
	*Outcome
}

type action func(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (write func() error, err error)

var actions = map[string]action{
	"rename":          rename,
	"clear-inventory": clearInventory,
	"clear-avatar":    clearRows(containerAvatars),
	"clear-creature":  clearRows(containerCreatures),
	"infinite-weight": infiniteWeightAction,
	"unlock-slots":    unlockSlots,
	"max-subjob":      maxSubjob,
	"change-job":      changeJob,
	"set-pvp-level":   setPvPLevel,
	"set-level":       setLevel,
}

func (s *Service) CharacterAction(ctx context.Context, cid int64, name string, req ActionRequest) (*ActionResult, error) {
	act, ok := actions[name]
	if !ok {
		return nil, apperr.NotFound("no such character action")
	}
	ctx, cancel := writeCtx(ctx)
	defer cancel()
	c, err := s.character(ctx, cid)
	if err != nil {
		return nil, err
	}
	res := &ActionResult{Action: name, Character: *c}
	if res.Outcome, err = s.guard(ctx, c, Guard{req.ForceOnline, req.DryRun}); err != nil {
		return res, err
	}
	res.Affected = 1
	write, err := act(ctx, s, c, req.Params, res.Outcome)
	if err != nil || req.DryRun {
		return res, err
	}
	return res, write()
}

func decodeParams(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return apperr.BadRequest("invalid params: " + err.Error())
	}
	return nil
}

func (s *Service) set(ctx context.Context, query string, args ...any) func() error {
	return func() error {
		_, err := s.exec(ctx, query, args...)
		return err
	}
}

func checkName(name string) error {
	invalid := func(why string) error { return apperr.New(400, "INVALID_NAME", "the character name "+why) }
	switch {
	case name == "":
		return invalid("must not be empty")
	case !utf8.ValidString(name):
		return invalid("is not valid UTF-8")
	case len(name) > maxNameBytes:
		return invalid(fmt.Sprintf("must not exceed %d bytes (6 Chinese characters or 20 letters)", maxNameBytes))
	}
	for _, r := range name {
		if r > 0xFFFF || !unicode.IsPrint(r) || unicode.IsSpace(r) || strings.ContainsRune("'\"`\\%;<>&", r) || r == '\uFFFD' {
			return invalid(fmt.Sprintf("must not contain %q", r))
		}
	}
	return nil
}

var errNameTaken = apperr.New(409, "NAME_EXISTS", "another character already has this name")

func rename(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	var p struct {
		Name       string `json:"name"`
		CharacName string `json:"charac_name"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	name := p.Name
	if name == "" {
		name = p.CharacName
	}
	if err := checkName(name); err != nil {
		return nil, err
	}
	out.Before, out.After = map[string]any{"charac_name": c.Name}, map[string]any{"charac_name": name}
	var owner int64
	err := s.db.QueryRowContext(ctx, "SELECT charac_no FROM taiwan_cain.charac_info WHERE "+utf8Text("charac_name")+" = ? AND charac_no <> ? LIMIT 1", name, c.CharacNo).Scan(&owner)
	if err == nil {
		return nil, errNameTaken.With(map[string]any{"charac_no": owner})
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return func() error {
		_, err := s.exec(ctx, "UPDATE taiwan_cain.charac_info SET charac_name = "+textParam+" WHERE charac_no = ?", name, c.CharacNo)
		if mysql.IsDuplicate(err) {
			return errNameTaken
		}
		return err
	}, nil
}

func clearInventory(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	if err := decodeParams(params, &struct{}{}); err != nil {
		return nil, err
	}
	box, err := s.loadBlob(ctx, blobContainers[containerInventory], c)
	if err != nil {
		return nil, err
	}
	out.Affected = 0
	for i := range box.blob.Slots {
		if !box.blob.Slots[i].Empty() {
			out.Affected++
		}
		box.blob.Slots[i] = Slot{}
	}
	out.Before, out.After = map[string]any{"items": out.Affected}, map[string]any{"items": 0}
	out.warn("equipped items, gold and the storage are not touched")
	return func() error { return s.saveBlob(ctx, box) }, nil
}

func clearRows(name string) action {
	return func(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
		var p struct {
			IncludeEquipped bool `json:"include_equipped"`
		}
		if err := decodeParams(params, &p); err != nil {
			return nil, err
		}
		t := rowContainers[name]
		where := "charac_no = ? AND stat = 0"
		if !p.IncludeEquipped {
			where += " AND " + t.notEquippedCond
			out.warn("equipped ones are kept; pass include_equipped to remove them as well")
		}
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+t.table+" WHERE "+where, c.CharacNo).Scan(&out.Affected); err != nil {
			return nil, err
		}
		return func() error {
			n, err := s.exec(ctx, "DELETE FROM "+t.table+" WHERE "+where, c.CharacNo)
			out.Affected = int(n)
			return err
		}, nil
	}
}

func infiniteWeightAction(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	if err := decodeParams(params, &struct{}{}); err != nil {
		return nil, err
	}
	var old int64
	if err := s.db.QueryRowContext(ctx, "SELECT inven_weight FROM taiwan_cain.charac_info WHERE charac_no = ?", c.CharacNo).Scan(&old); err != nil {
		return nil, err
	}
	out.Before, out.After = map[string]any{"inven_weight": old}, map[string]any{"inven_weight": infiniteWeight}
	return s.set(ctx, "UPDATE taiwan_cain.charac_info SET inven_weight = ? WHERE charac_no = ?", infiniteWeight, c.CharacNo), nil
}

func (s *Service) optionalInt(ctx context.Context, query string, args ...any) (value int64, exists bool, err error) {
	var v sql.NullInt64
	err = s.db.QueryRowContext(ctx, query, args...).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return v.Int64, err == nil, err
}

func unlockSlots(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	if err := decodeParams(params, &struct{}{}); err != nil {
		return nil, err
	}
	old, exists, err := s.optionalInt(ctx, "SELECT add_slot_flag FROM taiwan_cain.charac_stat WHERE charac_no = ?", c.CharacNo)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errNoCharacStat
	}
	out.Before, out.After = map[string]any{"add_slot_flag": old}, map[string]any{"add_slot_flag": bothSpecialEquipSlots}
	return s.set(ctx, "UPDATE taiwan_cain.charac_stat SET add_slot_flag = ? WHERE charac_no = ?", bothSpecialEquipSlots, c.CharacNo), nil
}

var errNoCharacStat = apperr.New(409, "CHARACTER_INCOMPLETE", "the character has no charac_stat record; it has to enter the game once")

var expertJobs = []string{"", "附魔师", "炼金术士", "分解师", "控偶师"}

func maxSubjob(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	var p struct {
		ExpertJob int64 `json:"expert_job"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	job := p.ExpertJob
	if job == 0 {
		job = c.ExpertJob
	}
	if job < 1 || job >= int64(len(expertJobs)) {
		return nil, apperr.BadRequest("the character has no expert job; choose one with expert_job 1-4 (1 enchanter, 2 alchemist, 3 disjointer, 4 doll master)")
	}
	exp, exists, err := s.optionalInt(ctx, "SELECT expert_job_exp FROM taiwan_cain.charac_stat WHERE charac_no = ?", c.CharacNo)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errNoCharacStat
	}
	out.Before = map[string]any{"expert_job": c.ExpertJob, "expert_job_exp": exp}
	out.After = map[string]any{"expert_job": job, "expert_job_exp": maxExpertJobExp, "expert_job_name": expertJobs[job]}
	return func() error {
		if _, err := s.exec(ctx, `INSERT INTO taiwan_cain.charac_expert_job (charac_no, expert_job_info, recipe) VALUES (?, ?, '')
			ON DUPLICATE KEY UPDATE expert_job_info = VALUES(expert_job_info)`, c.CharacNo, maxExpertInfo); err != nil {
			return err
		}
		if _, err := s.exec(ctx, "UPDATE taiwan_cain.charac_stat SET expert_job_exp = ? WHERE charac_no = ?", maxExpertJobExp, c.CharacNo); err != nil {
			return err
		}
		_, err := s.exec(ctx, "UPDATE taiwan_cain.charac_info SET expert_job = ? WHERE charac_no = ?", job, c.CharacNo)
		return err
	}, nil
}

func changeJob(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	var p struct {
		Job       *int64 `json:"job"`
		GrowType  *int64 `json:"grow_type"`
		Awakening *int64 `json:"awakening"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.Job == nil || p.GrowType == nil {
		return nil, apperr.BadRequest("job and grow_type are required")
	}
	if err := inRange("job", *p.Job, 0, int64(len(jobs)-1)); err != nil {
		return nil, err
	}
	grow := *p.GrowType
	if p.Awakening != nil {
		if grow >= awakeningStep {
			return nil, apperr.BadRequest("give either awakening or a grow_type that includes it")
		}
		if err := inRange("awakening", *p.Awakening, 0, 2); err != nil {
			return nil, err
		}
		grow += *p.Awakening * awakeningStep
	}
	if err := inRange("grow_type", grow, 0, 3*awakeningStep-1); err != nil {
		return nil, err
	}
	sub, subclasses := grow%awakeningStep, jobs[*p.Job].subclasses
	if sub > int64(len(subclasses)) {
		return nil, apperr.BadRequest(fmt.Sprintf("job %d has only %d subclasses", *p.Job, len(subclasses)))
	}
	if sub == 0 && grow > 0 && len(subclasses) > 0 {
		return nil, apperr.BadRequest("only a subclass can awaken")
	}
	out.Before = map[string]any{"job": c.Job, "grow_type": c.GrowType, "job_name": c.JobName}
	out.After = map[string]any{"job": *p.Job, "grow_type": grow, "job_name": jobName(*p.Job, grow)}
	if *p.Job != c.Job {
		out.warn("the base class changes: learned skills and equipped gear of the old class stay behind and should be reset")
	}
	return s.set(ctx, "UPDATE taiwan_cain.charac_info SET job = ?, grow_type = ? WHERE charac_no = ?", *p.Job, grow, c.CharacNo), nil
}

func setPvPLevel(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	var p struct {
		Level *int64 `json:"level"`
		Grade *int64 `json:"pvp_grade"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.Level == nil {
		p.Level = p.Grade
	}
	if p.Level == nil {
		return nil, apperr.BadRequest("level is required")
	}
	if err := inRange("level", *p.Level, 0, maxPvPGrade); err != nil {
		return nil, err
	}
	out.Before, out.After = map[string]any{"pvp_grade": c.PvPGrade}, map[string]any{"pvp_grade": *p.Level}
	return s.set(ctx, "INSERT INTO taiwan_cain.pvp_result (charac_no, pvp_grade) VALUES (?, ?) ON DUPLICATE KEY UPDATE pvp_grade = VALUES(pvp_grade)", c.CharacNo, *p.Level), nil
}

func setLevel(ctx context.Context, s *Service, c *Character, params json.RawMessage, out *Outcome) (func() error, error) {
	var p struct {
		Level *int64 `json:"level"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.Level == nil {
		return nil, apperr.BadRequest("level is required")
	}
	if err := inRange("level", *p.Level, 1, maxLevel); err != nil {
		return nil, err
	}
	out.Before, out.After = map[string]any{"level": c.Level}, map[string]any{"level": *p.Level}
	return s.set(ctx, "UPDATE taiwan_cain.charac_info SET lev = ? WHERE charac_no = ?", *p.Level, c.CharacNo), nil
}
