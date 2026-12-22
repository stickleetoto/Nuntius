package update

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nuntius/internal/release"
	"nuntius/internal/storage/atomicfile"
)

const (
	backupSchema = 1
	backupRecord = "backup.json"
	hubState     = "hub/state.json"
)

// ErrNoBackup means that no update can be undone.
var ErrNoBackup = errors.New("there is no previous version to return to")

type backup struct {
	SchemaVersion int       `json:"schema_version"`
	CreatedAt     time.Time `json:"created_at"`
	From          string    `json:"from"`
	To            string    `json:"to"`
	Executable    string    `json:"executable"`
	Program       string    `json:"program"`
	SHA256        string    `json:"sha256"`
	// Installed is the hash of the program that replaced the saved one.
	Installed string `json:"installed_sha256"`
	// StateSchemas are the formats that the saved program reads.
	StateSchemas map[string]int  `json:"state_schemas"`
	Services     []backupService `json:"services"`
	Homes        []backupHome    `json:"homes"`
	dir          string
}

// backupService was running before the update.
type backupService struct {
	Role   string `json:"role"`
	System bool   `json:"system"`
}

func recorded(services []Service) []backupService {
	out := []backupService{}
	for _, service := range services {
		out = append(out, backupService{service.Role, service.System})
	}
	return out
}

// backupHome lists the hashes of the settings saved for one state directory.
type backupHome struct {
	Path string `json:"path"`
	// Copy is the directory below stateDir that holds the files.
	Copy  string            `json:"copy"`
	Files map[string]string `json:"files"`
}

func (u Updater) backupDir() string { return filepath.Join(u.Home, "update", "previous") }

// copyPrefix starts the name of every directory in stateDir.
const copyPrefix = "copy-"

// stateDir keeps settings below their own state directory. The key of a hub
// that runs as a service must not end up in the profile of an administrator.
func stateDir(home string) string { return filepath.Join(home, "update", "previous-state") }

// saveBackup keeps exactly one previous version. The copies include private
// keys, so only this user may read them. The earlier backup stays usable until
// the record of the new one replaces its record.
func (u Updater) saveBackup(p plan, running []Service) (b backup, err error) {
	b = backup{
		SchemaVersion: backupSchema, CreatedAt: time.Now().UTC(), From: p.From, To: p.To,
		Executable: u.Executable, Program: release.BinaryName(u.OS), SHA256: p.installed, Installed: release.Sum(p.program),
		StateSchemas: StateSchemas, Services: recorded(running), dir: u.backupDir(),
	}
	program, err := os.ReadFile(u.Executable)
	if err != nil {
		return b, err
	}
	defer func() {
		for _, home := range b.Homes {
			removeCopies(home.Path, func(name string) bool { return (name == home.Copy) == (err != nil) })
		}
	}()
	for _, home := range p.homes {
		saved, err := saveState(home)
		b.Homes = append(b.Homes, saved)
		if err != nil {
			return b, err
		}
	}
	record, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return b, err
	}
	return b, replaceDir(u.Home, b.dir, func(work string) error {
		if err := atomicfile.Write(filepath.Join(work, b.Program), program, 0o700); err != nil {
			return err
		}
		path := filepath.Join(work, backupRecord)
		if err := atomicfile.Write(path, append(record, '\n'), 0o600); err != nil {
			return err
		}
		return protect(path)
	})
}

func saveState(home string) (backupHome, error) {
	saved := backupHome{Path: home, Files: map[string]string{}}
	files, err := configFiles(home)
	if err != nil {
		return saved, err
	}
	if err := makeDir(home, stateDir(home)); err != nil {
		return saved, err
	}
	work, err := os.MkdirTemp(stateDir(home), copyPrefix+"*")
	if err != nil {
		return saved, err
	}
	saved.Copy = filepath.Base(work)
	if err := protect(work); err != nil {
		return saved, err
	}
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if err != nil {
			return saved, err
		}
		saved.Files[name] = release.Sum(data)
		target := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return saved, err
		}
		if err := atomicfile.Write(target, data, 0o600); err != nil {
			return saved, err
		}
	}
	return saved, nil
}

// removeCopies deletes the copies of settings that match. A copy that stays by
// mistake does no harm, and the next update tries again.
func removeCopies(home string, match func(name string) bool) {
	if makeDir(home, stateDir(home)) != nil {
		return
	}
	entries, _ := os.ReadDir(stateDir(home))
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, copyPrefix) && match(name) {
			os.RemoveAll(filepath.Join(stateDir(home), name))
		}
	}
}

// replaceDir fills a new directory before it takes the place of dir.
func replaceDir(home, dir string, fill func(work string) error) error {
	if err := makeDir(home, filepath.Dir(dir)); err != nil {
		return err
	}
	work, err := os.MkdirTemp(filepath.Dir(dir), "next-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := protect(work); err != nil {
		return err
	}
	if err := fill(work); err != nil {
		return err
	}
	old := work + "-old"
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(work, dir); err != nil {
		if back := os.Rename(old, dir); !errors.Is(back, os.ErrNotExist) {
			err = errors.Join(err, back)
		}
		return err
	}
	_ = os.RemoveAll(old) // the new directory is complete
	return nil
}

// makeDir creates dir below home. An elevated update follows no links there,
// because the account of a service could point them at any directory.
func makeDir(home, dir string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	below, err := filepath.Rel(home, dir)
	if err != nil || !filepath.IsLocal(below) {
		return fmt.Errorf("%s is not below %s", dir, home)
	}
	current := home
	for _, part := range strings.Split(below, string(filepath.Separator)) {
		parent := current
		current = filepath.Join(current, part)
		if info, err := os.Lstat(current); err == nil {
			if !info.IsDir() && elevated() {
				return fmt.Errorf("%s is a link or a file, not a directory", current)
			}
			continue
		}
		if err := os.Mkdir(current, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		if err := matchOwner(current, parent); err != nil {
			return err
		}
	}
	return nil
}

func (u Updater) loadBackup() (backup, error) {
	b := backup{dir: u.backupDir()}
	record := filepath.Join(b.dir, backupRecord)
	data, err := os.ReadFile(record)
	if errors.Is(err, os.ErrNotExist) {
		return b, ErrNoBackup
	}
	if err != nil {
		return b, err
	}
	// The record decides what an administrator installs and starts.
	if elevated() {
		for _, path := range []string{b.dir, record} {
			if err := onlyAdministrators(path); err != nil {
				return b, fmt.Errorf("the backup is not used: %w", err)
			}
		}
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

// settings returns the saved files of one state directory after checking that
// they are intact.
func (b backup) settings(home string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, saved := range b.Homes {
		if saved.Path != home {
			continue
		}
		if !strings.HasPrefix(saved.Copy, copyPrefix) || filepath.Base(saved.Copy) != saved.Copy {
			return nil, fmt.Errorf("%s names no saved settings of %s", backupRecord, home)
		}
		for name, sum := range saved.Files {
			local := filepath.FromSlash(name)
			if !filepath.IsLocal(local) {
				return nil, fmt.Errorf("%s names a file outside the state directory", backupRecord)
			}
			data, err := os.ReadFile(filepath.Join(stateDir(home), saved.Copy, local))
			if err != nil {
				return nil, err
			}
			if release.Sum(data) != sum {
				return nil, fmt.Errorf("the saved copy of %s is damaged", name)
			}
			out[name] = data
		}
	}
	return out, nil
}

// restoreState brings back settings that are missing or damaged, or every one
// that changed. Other settings stay, because they may hold newer
// registrations, revocations and certificates. Files in a format that the
// previous version cannot read, and replaced ones, move to a directory of
// their own.
func (u Updater) restoreState(home string, saved map[string][]byte, supported map[string]int, all bool) error {
	aside := filepath.Join(home, "update", "aside-"+time.Now().UTC().Format("20060102T150405Z"))
	move := func(name string) error {
		target := filepath.Join(aside, filepath.FromSlash(name))
		if err := makeDir(home, filepath.Dir(target)); err != nil {
			return err
		}
		return os.Rename(filepath.Join(home, filepath.FromSlash(name)), target)
	}

	state := filepath.Join(home, filepath.FromSlash(hubState))
	before, err := os.ReadFile(state)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	newer, err := newerFiles(home, supported)
	if err != nil {
		return err
	}
	for _, name := range newer {
		if err := move(name); err != nil {
			return err
		}
		u.log("Moved %s to %s, because the previous version cannot read it", name, aside)
	}
	for _, name := range slices.Sorted(maps.Keys(saved)) {
		data, target := saved[name], filepath.Join(home, filepath.FromSlash(name))
		current, err := os.ReadFile(target)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil {
			if bytes.Equal(current, data) || !all && usable(name, data, current) {
				continue
			}
			if err := move(name); err != nil {
				return err
			}
		}
		if err := makeDir(home, filepath.Dir(target)); err != nil {
			return err
		}
		if err := atomicfile.Write(target, data, 0o600); err != nil {
			return err
		}
		if err := matchOwner(target, filepath.Dir(target)); err != nil {
			return err
		}
		u.log("Restored %s", name)
		if name == hubState {
			u.log("Warning: %s", revocationWarning(data, before))
		}
	}
	return nil
}

func usable(name string, saved, current []byte) bool {
	if path.Ext(name) != ".json" {
		return len(current) > 0
	}
	_, errSaved := schemaOf(saved)
	_, errCurrent := schemaOf(current)
	return errCurrent == nil || errSaved != nil
}

// revocationWarning names the devices when the replaced file still shows them.
func revocationWarning(restored, replaced []byte) string {
	old := revoked(restored)
	var names []string
	for id, alias := range revoked(replaced) {
		if _, ok := old[id]; !ok {
			names = append(names, fmt.Sprintf("%q", alias))
		}
	}
	slices.Sort(names)
	text := "the list of devices is from the time of the update. Every device that was revoked since then can report again"
	if len(names) > 0 {
		text += ", at least " + strings.Join(names, ", ")
	}
	return text + ". Compare nuntius hub nodes with nuntius hub audit, and revoke them again"
}

func revoked(state []byte) map[string]string {
	var content struct {
		Nodes []struct {
			ID    string `json:"node_id"`
			Alias string `json:"alias"`
			State string `json:"state"`
		} `json:"nodes"`
	}
	_ = json.Unmarshal(state, &content) // the names are only a help
	out := map[string]string{}
	for _, node := range content.Nodes {
		if node.State == "revoked" {
			out[node.ID] = node.Alias
		}
	}
	return out
}
