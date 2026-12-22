package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"nuntius/internal/release"
	"nuntius/internal/storage/atomicfile"
)

const (
	backupSchema = 1
	backupRecord = "backup.json"
)

// ErrNoBackup means that no update can be undone.
var ErrNoBackup = errors.New("there is no previous version to return to")

type backup struct {
	SchemaVersion int             `json:"schema_version"`
	CreatedAt     time.Time       `json:"created_at"`
	From          string          `json:"from"`
	To            string          `json:"to"`
	Executable    string          `json:"executable"`
	Program       string          `json:"program"`
	SHA256        string          `json:"sha256"`
	Services      []backupService `json:"services"`
	Homes         []backupHome    `json:"homes"`
	dir           string
}

// backupService was running before the update.
type backupService struct {
	Role   string `json:"role"`
	System bool   `json:"system"`
}

type backupHome struct {
	Path  string   `json:"path"`
	Files []string `json:"files"`
}

func (u Updater) backupDir() string { return filepath.Join(u.Home, "update", "previous") }

// saveBackup keeps exactly one previous version. The copies include private
// keys, so only this user may read them.
func (u Updater) saveBackup(p plan, running []Service) (backup, error) {
	b := backup{SchemaVersion: backupSchema, CreatedAt: time.Now().UTC(), From: p.From, To: p.To, Executable: u.Executable, Program: release.BinaryName(u.OS), Services: []backupService{}, dir: u.backupDir()}
	for _, service := range running {
		b.Services = append(b.Services, backupService{service.Role, service.System})
	}
	parent := filepath.Dir(b.dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return b, err
	}
	work, err := os.MkdirTemp(parent, "next-*")
	if err != nil {
		return b, err
	}
	defer os.RemoveAll(work)

	program, err := os.ReadFile(u.Executable)
	if err != nil {
		return b, err
	}
	b.SHA256 = release.Sum(program)
	if err := atomicfile.Write(filepath.Join(work, b.Program), program, 0o700); err != nil {
		return b, err
	}
	for i, home := range p.homes {
		files, err := configFiles(home)
		if err != nil {
			return b, err
		}
		for _, name := range files {
			data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
			if err != nil {
				return b, err
			}
			target := filepath.Join(work, "state", strconv.Itoa(i), filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return b, err
			}
			if err := atomicfile.Write(target, data, 0o600); err != nil {
				return b, err
			}
		}
		b.Homes = append(b.Homes, backupHome{home, files})
	}
	record, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return b, err
	}
	if err := atomicfile.Write(filepath.Join(work, backupRecord), append(record, '\n'), 0o600); err != nil {
		return b, err
	}
	if err := os.RemoveAll(b.dir); err != nil {
		return b, err
	}
	return b, os.Rename(work, b.dir)
}

func (u Updater) loadBackup() (backup, error) {
	b := backup{dir: u.backupDir()}
	data, err := os.ReadFile(filepath.Join(b.dir, backupRecord))
	if errors.Is(err, os.ErrNotExist) {
		return b, ErrNoBackup
	}
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, fmt.Errorf("%s is damaged: %w", backupRecord, err)
	}
	if b.SchemaVersion != backupSchema || b.Program != release.BinaryName(u.OS) {
		return b, fmt.Errorf("%s has an unsupported format", backupRecord)
	}
	return b, nil
}

// program returns the previous program after checking that it is intact.
func (b backup) program() ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(b.dir, b.Program))
	if err != nil {
		return nil, err
	}
	if release.Sum(data) != b.SHA256 {
		return nil, errors.New("the saved previous program is damaged")
	}
	return data, nil
}

// close keeps the files but stops a second rollback to the same version.
func (b backup) close() error {
	return os.Rename(filepath.Join(b.dir, backupRecord), filepath.Join(b.dir, "restored.json"))
}

// restoreState brings back files that are missing, damaged or in another
// format. A file that the previous version can read stays, because it may hold
// newer registrations, revocations and certificates. all restores every file.
func (b backup) restoreState(all bool) ([]string, error) {
	var restored []string
	for i, home := range b.Homes {
		for _, name := range home.Files {
			if !filepath.IsLocal(filepath.FromSlash(name)) {
				return restored, fmt.Errorf("%s names a file outside the state directory", backupRecord)
			}
			saved, err := os.ReadFile(filepath.Join(b.dir, "state", strconv.Itoa(i), filepath.FromSlash(name)))
			if err != nil {
				return restored, err
			}
			target := filepath.Join(home.Path, filepath.FromSlash(name))
			current, err := os.ReadFile(target)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return restored, err
			}
			if !all && err == nil && sameFormat(name, saved, current) {
				continue
			}
			dir := filepath.Dir(target)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return restored, err
			}
			if err := atomicfile.Write(target, saved, 0o600); err != nil {
				return restored, err
			}
			if err := matchOwner(target, dir); err != nil {
				return restored, err
			}
			restored = append(restored, name)
		}
	}
	return restored, nil
}

func sameFormat(name string, saved, current []byte) bool {
	if path.Ext(name) != ".json" {
		return len(current) > 0
	}
	before, errSaved := schemaOf(saved)
	now, errCurrent := schemaOf(current)
	return errSaved == nil && errCurrent == nil && before == now
}
