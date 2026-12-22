package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nuntius/internal/release"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/filelock"
)

// journal exists while an update or a rollback changes this installation. One
// that is left over means an interruption: services may be off.
type journal struct {
	Rollback bool   `json:"rollback"`
	From     string `json:"from"`
	To       string `json:"to"`
	// SHA256 is the program of version From, Installed the one of version To.
	SHA256    string          `json:"sha256"`
	Installed string          `json:"installed_sha256"`
	Home      string          `json:"home"`
	Services  []backupService `json:"services"`
}

func (j journal) String() string {
	what := fmt.Sprintf("an update from %s to %s", j.From, j.To)
	if j.Rollback {
		what = fmt.Sprintf("the return from %s to %s", j.To, j.From)
	}
	text := what + " was interrupted"
	if len(j.Services) > 0 {
		var names []string
		for _, service := range j.Services {
			names = append(names, Service{Role: service.Role, System: service.System}.String())
		}
		text += ", and these services may be off: " + strings.Join(names, ", ")
	}
	return text
}

// besideProgram names a file next to the program, because every user of the
// program must find it, whatever the state directory is.
func (u Updater) besideProgram(suffix string) string {
	return filepath.Join(filepath.Dir(u.Executable), "."+filepath.Base(u.Executable)+suffix)
}

func (u Updater) journalPath() string { return u.besideProgram(".update.json") }

// openJournal returns nil when nothing was interrupted.
func (u Updater) openJournal() (*journal, error) {
	data, err := os.ReadFile(u.journalPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j journal
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, fmt.Errorf("an update was interrupted, and its record %s is damaged: %w", u.journalPath(), err)
	}
	return &j, nil
}

func (u Updater) writeJournal(j journal) error {
	j.Home = u.Home
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(u.journalPath(), append(data, '\n'), 0o644)
}

func (u Updater) closeJournal() error { return atomicfile.Remove(u.journalPath()) }

func lockFile(ctx context.Context, path string) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return filelock.Acquire(ctx, path)
}

// lock keeps other updates away from the backup, lockProgram those with
// another state directory away from the program.
func (u Updater) lock(ctx context.Context) (func(), error) {
	return lockFile(ctx, filepath.Join(u.Home, "update", "update.lock"))
}

func (u Updater) lockProgram(ctx context.Context) (func(), error) {
	return lockFile(ctx, u.besideProgram(".update.lock"))
}

// sumFile returns an empty hash for a missing file.
func sumFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return release.Sum(data), err
}
