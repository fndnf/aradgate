package ops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/aradgate/aradgate/internal/apperr"
	"github.com/aradgate/aradgate/internal/fsutil"
	"github.com/aradgate/aradgate/internal/store/sqlite"
)

type Version struct {
	ID        string    `json:"id"`
	Filename  string    `json:"filename"`
	SHA256    string    `json:"sha256"`
	SizeBytes int64     `json:"size_bytes"`
	Note      string    `json:"note"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`

	storage string
}

type LivePVF struct {
	Exists     bool       `json:"exists"`
	Path       string     `json:"path"`
	SHA256     string     `json:"sha256,omitempty"`
	SizeBytes  int64      `json:"size_bytes,omitempty"`
	ModifiedAt *time.Time `json:"modified_at,omitempty"`
	VersionID  string     `json:"version_id,omitempty"`
	Error      string     `json:"error,omitempty"`
}

type DeployEvent struct {
	Version Version
	PVFPath string
}

type DeployPlan struct {
	Version        *Version `json:"version"`
	Previous       *LivePVF `json:"previous"`
	BackupRequired bool     `json:"backup_required"`
	Warnings       []string `json:"-"`
}

type DeployResult struct {
	Version         *Version `json:"version"`
	BackupVersionID string   `json:"backup_version_id,omitempty"`
	BackupCreated   bool     `json:"backup_created"`
	PreviousSHA256  string   `json:"previous_sha256,omitempty"`
	LiveSHA256      string   `json:"live_sha256"`
	IndexTriggered  bool     `json:"index_triggered"`
}

type PVFManager struct {
	store       *sqlite.Store
	db          *sql.DB
	versionsDir string
	tmpDir      string
	livePath    string
	maxBytes    int64
	hashes      hashCache

	deployMu sync.Mutex
	hookMu   sync.RWMutex
	hook     func(context.Context, DeployEvent)
}

func NewPVFManager(store *sqlite.Store, dataDir, livePath string, maxBytes int64) (*PVFManager, error) {
	m := &PVFManager{
		store: store, db: store.DB(), livePath: livePath, maxBytes: maxBytes,
		versionsDir: filepath.Join(dataDir, "pvf", "versions"),
		tmpDir:      filepath.Join(dataDir, "pvf", "tmp"),
	}
	for _, dir := range []string{m.versionsDir, m.tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	uploads, _ := filepath.Glob(filepath.Join(m.tmpDir, "*.tmp"))
	for _, f := range uploads {
		_ = os.Remove(f)
	}
	return m, nil
}

func (m *PVFManager) SetDeployHook(hook func(context.Context, DeployEvent)) {
	m.hookMu.Lock()
	defer m.hookMu.Unlock()
	m.hook = hook
}

func cleanFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 128 {
		name = string(r[:128])
	}
	if name == "" || name == "." || name == ".." || name == "/" {
		return "Script.pvf"
	}
	return name
}

func cleanNote(note string) string {
	note = strings.TrimSpace(strings.ToValidUTF8(note, ""))
	if r := []rune(note); len(r) > 500 {
		note = string(r[:500])
	}
	return note
}

func newVersionID(now time.Time) string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return now.UTC().Format("20060102-150405-") + hex.EncodeToString(b[:])
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (m *PVFManager) Upload(ctx context.Context, form *multipart.Reader) (*Version, error) {
	var staged *stagedFile
	defer func() {
		if staged != nil {
			staged.discard()
		}
	}()
	var filename, note, wantSHA string
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, apperr.New(400, "UPLOAD_INCOMPLETE", "the upload was interrupted or is not valid multipart data").Wrap(err)
		}
		if part.FileName() == "" {
			value, err := io.ReadAll(io.LimitReader(part, 4096))
			if err != nil {
				return nil, apperr.New(400, "UPLOAD_INCOMPLETE", "the upload was interrupted").Wrap(err)
			}
			switch part.FormName() {
			case "note":
				note = string(value)
			case "sha256":
				wantSHA = strings.ToLower(strings.TrimSpace(string(value)))
			}
			continue
		}
		if staged != nil {
			return nil, apperr.BadRequest("upload exactly one file")
		}
		filename = cleanFilename(part.FileName())
		if staged, err = m.stage(m.tmpDir, "upload-*.tmp", ctxReader{ctx, part}); err != nil {
			return nil, err
		}
	}
	if staged == nil {
		return nil, apperr.BadRequest(`missing the PVF in form field "file"`)
	}
	if staged.size == 0 {
		return nil, apperr.BadRequest("the uploaded file is empty")
	}
	if wantSHA != "" && wantSHA != staged.sha {
		return nil, apperr.New(400, "CHECKSUM_MISMATCH", "the uploaded file does not match the given sha256").
			With(map[string]any{"expected": wantSHA, "actual": staged.sha})
	}
	return m.archive(ctx, staged, filename, note)
}

type stagedFile struct {
	path, sha string
	size      int64
}

func (s *stagedFile) discard() { _ = os.Remove(s.path) }

func (m *PVFManager) stage(dir, pattern string, r io.Reader) (_ *stagedFile, err error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	s := &stagedFile{path: f.Name()}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			s.discard()
		}
	}()
	h := sha256.New()
	s.size, err = io.CopyBuffer(io.MultiWriter(f, h), io.LimitReader(r, m.maxBytes+1), make([]byte, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("write %s: %w", filepath.Base(s.path), err)
	}
	if s.size > m.maxBytes {
		return nil, apperr.New(413, "PVF_TOO_LARGE", fmt.Sprintf("the file exceeds the limit of %d bytes", m.maxBytes))
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	s.sha = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

func (m *PVFManager) archive(ctx context.Context, s *stagedFile, filename, note string) (*Version, error) {
	now := time.Now()
	v := &Version{ID: newVersionID(now), Filename: filename, SHA256: s.sha, SizeBytes: s.size, Note: cleanNote(note), CreatedAt: now.UTC()}
	v.storage = v.ID + ".pvf"
	dst := filepath.Join(m.versionsDir, v.storage)
	if err := fsutil.Replace(s.path, dst); err != nil {
		return nil, err
	}
	_, err := m.db.ExecContext(ctx, `INSERT INTO pvf_versions(id, filename, sha256, size_bytes, note, storage_path, is_active, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?)`, v.ID, v.Filename, v.SHA256, v.SizeBytes, v.Note, v.storage, now.UnixMilli())
	if err != nil {
		_ = os.Remove(dst)
		return nil, err
	}
	return v, nil
}

const versionColumns = "id, filename, sha256, size_bytes, note, storage_path, is_active, created_at"

func scanVersion(row interface{ Scan(...any) error }) (*Version, error) {
	var v Version
	var created int64
	if err := row.Scan(&v.ID, &v.Filename, &v.SHA256, &v.SizeBytes, &v.Note, &v.storage, &v.IsActive, &created); err != nil {
		return nil, err
	}
	v.CreatedAt = time.UnixMilli(created).UTC()
	return &v, nil
}

func (m *PVFManager) List(ctx context.Context) ([]*Version, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+versionColumns+" FROM pvf_versions ORDER BY created_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (m *PVFManager) get(ctx context.Context, id string) (*Version, error) {
	v, err := scanVersion(m.db.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM pvf_versions WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, apperr.NotFound("no such PVF version")
	}
	return v, err
}

func (m *PVFManager) Active(ctx context.Context) (*Version, error) {
	v, err := scanVersion(m.db.QueryRowContext(ctx, "SELECT "+versionColumns+" FROM pvf_versions WHERE is_active = 1"))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (m *PVFManager) file(v *Version) string {
	return filepath.Join(m.versionsDir, filepath.Base(v.storage))
}

func (m *PVFManager) Live(ctx context.Context) (*LivePVF, error) {
	live := &LivePVF{Path: m.livePath}
	info, err := os.Stat(m.livePath)
	if errors.Is(err, os.ErrNotExist) {
		return live, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", m.livePath)
	}
	sum, err := m.hashes.sum(ctx, m.livePath)
	if err != nil {
		return nil, err
	}
	mod := info.ModTime().UTC()
	live.Exists, live.SHA256, live.SizeBytes, live.ModifiedAt = true, sum, info.Size(), &mod
	v, err := m.archivedAs(ctx, sum)
	if err != nil {
		return nil, err
	}
	if v != nil {
		live.VersionID = v.ID
	}
	return live, nil
}

const LivePVFID = "live"

var (
	versionIDPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{8}$`)
	errPVFNotFound   = apperr.New(404, "PVF_NOT_FOUND", "no such PVF")
)

type PlainFileInfo struct {
	Filename  string
	SHA256    string
	SizeBytes int64
	ModTime   time.Time
}

func (m *PVFManager) OpenPlain(ctx context.Context, id string) (*os.File, PlainFileInfo, error) {
	if id == LivePVFID {
		return m.openLive(ctx)
	}
	if !versionIDPattern.MatchString(id) {
		return nil, PlainFileInfo{}, errPVFNotFound
	}
	v, err := m.get(ctx, id)
	if apperr.Code(err) == "NOT_FOUND" {
		err = errPVFNotFound
	}
	if err != nil {
		return nil, PlainFileInfo{}, err
	}
	f, info, err := openRegular(m.file(v))
	if err != nil {
		return nil, PlainFileInfo{}, err
	}
	if info.Size() != v.SizeBytes {
		_ = f.Close()
		return nil, PlainFileInfo{}, apperr.New(409, "ARCHIVE_CORRUPTED", "the archived file no longer matches its recorded size")
	}
	return f, PlainFileInfo{Filename: "Script-" + v.ID + ".pvf", SHA256: v.SHA256, SizeBytes: v.SizeBytes, ModTime: v.CreatedAt}, nil
}

func (m *PVFManager) openLive(ctx context.Context) (*os.File, PlainFileInfo, error) {
	f, info, err := openRegular(m.livePath)
	if err != nil {
		return nil, PlainFileInfo{}, err
	}
	sum, err := m.hashes.sum(ctx, m.livePath)
	if err == nil {
		var now os.FileInfo
		if now, err = os.Stat(m.livePath); err == nil && !sameFileState(info, now) {
			err = apperr.New(409, "LIVE_PVF_CHANGED", "the live PVF was changed by another program, try again")
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, PlainFileInfo{}, err
	}
	return f, PlainFileInfo{Filename: "Script.pvf", SHA256: sum, SizeBytes: info.Size(), ModTime: info.ModTime()}, nil
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, errPVFNotFound.Wrap(err)
	}
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func sameFileState(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (m *PVFManager) archivedAs(ctx context.Context, sum string) (*Version, error) {
	versions, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	var found *Version
	for _, v := range versions {
		if v.SHA256 != sum {
			continue
		}
		if info, err := os.Stat(m.file(v)); err != nil || info.Size() != v.SizeBytes {
			continue
		}
		if found == nil || v.IsActive {
			found = v
		}
	}
	return found, nil
}

func (m *PVFManager) Plan(ctx context.Context, id string) (*DeployPlan, error) {
	v, err := m.get(ctx, id)
	if err != nil {
		return nil, err
	}
	plan := &DeployPlan{Version: v, Warnings: []string{}}
	if info, err := os.Stat(m.file(v)); err != nil || info.Size() != v.SizeBytes {
		plan.Warnings = append(plan.Warnings, "the archived file of this version is missing or damaged; deployment would fail")
	}
	if plan.Previous, err = m.Live(ctx); err != nil {
		return nil, err
	}
	switch {
	case !plan.Previous.Exists:
		plan.Warnings = append(plan.Warnings, "there is no live PVF yet, so there is nothing to back up")
	case plan.Previous.SHA256 == v.SHA256:
		plan.Warnings = append(plan.Warnings, "this version is identical to the live PVF")
	case plan.Previous.VersionID == "":
		plan.BackupRequired = true
		plan.Warnings = append(plan.Warnings, "the live PVF is not archived yet and will be backed up first")
	}
	return plan, nil
}

func (m *PVFManager) Deploy(ctx context.Context, id string) (*DeployResult, error) {
	if !m.deployMu.TryLock() {
		return nil, apperr.New(409, "DEPLOY_IN_PROGRESS", "another PVF deployment is running")
	}
	defer m.deployMu.Unlock()

	v, err := m.get(ctx, id)
	if err != nil {
		return nil, err
	}
	target := m.livePath
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	res := &DeployResult{Version: v}

	before, err := os.Stat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if before != nil {
		live, err := m.Live(ctx)
		if err != nil {
			return nil, fmt.Errorf("inspect live PVF: %w", err)
		}
		res.PreviousSHA256, res.BackupVersionID = live.SHA256, live.VersionID
		if live.VersionID == "" {
			backup, err := m.backup(ctx, target, live.SHA256)
			if err != nil {
				return nil, fmt.Errorf("back up live PVF: %w", err)
			}
			res.BackupVersionID, res.BackupCreated = backup.ID, true
		}
	}

	stale, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".aradgate-pvf-*.tmp"))
	for _, f := range stale {
		_ = os.Remove(f)
	}
	src, err := os.Open(m.file(v))
	if err != nil {
		return nil, apperr.New(409, "ARCHIVE_MISSING", "the archived file of this version is missing").Wrap(err)
	}
	defer src.Close()
	staged, err := m.stage(filepath.Dir(target), ".aradgate-pvf-*.tmp", ctxReader{ctx, src})
	if err != nil {
		return nil, fmt.Errorf("stage PVF next to the live file: %w", err)
	}
	defer staged.discard()
	mode := os.FileMode(0o644)
	if before != nil {
		mode = before.Mode().Perm()
		if err := fsutil.CopyOwner(staged.path, before); err != nil {
			return nil, fmt.Errorf("preserve PVF ownership: %w", err)
		}
	}
	if err := os.Chmod(staged.path, mode); err != nil {
		return nil, err
	}
	if res.LiveSHA256, err = hashFile(ctx, staged.path); err != nil {
		return nil, err
	}
	if res.LiveSHA256 != v.SHA256 || staged.sha != v.SHA256 {
		return nil, apperr.New(409, "ARCHIVE_CORRUPTED", "the archived file no longer matches its SHA-256; the live PVF was not changed").
			With(map[string]any{"expected": v.SHA256, "actual": staged.sha})
	}
	if before != nil {
		now, err := os.Stat(target)
		if err != nil || !sameFileState(before, now) {
			return nil, apperr.New(409, "LIVE_PVF_CHANGED", "the live PVF was changed by another program during the deployment, try again")
		}
	}
	if err := fsutil.Replace(staged.path, target); err != nil {
		return nil, fmt.Errorf("replace live PVF: %w", err)
	}

	err = m.store.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE pvf_versions SET is_active = 0 WHERE is_active = 1"); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "UPDATE pvf_versions SET is_active = 1 WHERE id = ?", v.ID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("the PVF is live but could not be marked active: %w", err)
	}
	v.IsActive = true

	m.hookMu.RLock()
	hook := m.hook
	m.hookMu.RUnlock()
	if hook != nil {
		res.IndexTriggered = true
		go func() {
			defer func() {
				if p := recover(); p != nil {
					log.Printf("ops: PVF deploy hook panicked: %v", p)
				}
			}()
			hook(context.Background(), DeployEvent{Version: *v, PVFPath: m.livePath})
		}()
	}
	return res, nil
}

func (m *PVFManager) backup(ctx context.Context, target, wantSHA string) (*Version, error) {
	f, err := os.Open(target)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	staged, err := m.stage(m.tmpDir, "backup-*.tmp", ctxReader{ctx, f})
	if err != nil {
		return nil, err
	}
	defer staged.discard()
	if staged.sha != wantSHA {
		return nil, apperr.New(409, "LIVE_PVF_CHANGED", "the live PVF is being modified by another program, try again")
	}
	return m.archive(ctx, staged, filepath.Base(m.livePath), "Automatic backup of the live PVF before deployment")
}

func hashFile(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(struct{ io.Writer }{h}, ctxReader{ctx, f}, make([]byte, 1<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type hashCache struct {
	mu      sync.Mutex
	entries map[string]hashEntry
}

type hashEntry struct {
	info os.FileInfo
	sum  string
}

func (c *hashCache) sum(ctx context.Context, path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	e, ok := c.entries[path]
	c.mu.Unlock()
	if ok && sameFileState(e.info, info) {
		return e.sum, nil
	}
	sum, err := hashFile(ctx, path)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]hashEntry{}
	}
	c.entries[path] = hashEntry{info, sum}
	return sum, nil
}

func (c *hashCache) put(path, sum string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]hashEntry{}
	}
	c.entries[path] = hashEntry{info, sum}
	return nil
}
