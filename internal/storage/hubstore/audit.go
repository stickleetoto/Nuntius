package hubstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/atomicfile"
)

const (
	auditMaxBytes = 4 << 20
	auditBackups  = 4

	auditFile = "audit.jsonl"
)

// Full files keep their number for good, so rotating is a single rename.
func auditBackup(n int) string { return fmt.Sprintf("audit.%d.jsonl", n) }

// AppendAudit writes one line and flushes it. Older files are deleted after
// about 20 MiB in total.
func (s *Store) AppendAudit(ctx context.Context, entry model.AuditEntry) error {
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if info, err := os.Stat(s.path(auditFile)); err == nil && info.Size() >= auditMaxBytes {
		// Windows cannot rename a file that is being read. The file then grows
		// a little more and the next entry tries again.
		_ = s.rotateAudit()
	}
	f, err := os.OpenFile(s.path(auditFile), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			// End a line that a power loss cut off, so it cannot swallow this one.
			line = append([]byte{'\n'}, line...)
		}
	}
	_, err = f.Write(append(line, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (s *Store) rotateAudit() error {
	numbers, err := s.auditNumbers()
	if err != nil {
		return err
	}
	next := 1
	if len(numbers) > 0 {
		next = numbers[0] + 1
	}
	if err := os.Rename(s.path(auditFile), s.path(auditBackup(next))); err != nil {
		return err
	}
	for _, n := range numbers[min(len(numbers), auditBackups-1):] {
		if err := os.Remove(s.path(auditBackup(n))); err != nil {
			return err
		}
	}
	return nil
}

// auditNumbers returns the numbers of the full files, newest first.
func (s *Store) auditNumbers() ([]int, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []int
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "audit.%d.jsonl", &n); err == nil && n > 0 && e.Name() == auditBackup(n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out, nil
}

// Audit returns the newest entries first. Damaged lines are skipped instead of
// hiding the rest.
func (s *Store) Audit(ctx context.Context, limit int) ([]model.AuditEntry, error) {
	out := []model.AuditEntry{}
	if _, err := os.Stat(s.dir); errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	// A rotation in between would show entries twice.
	release, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	numbers, err := s.auditNumbers()
	if err != nil {
		return nil, err
	}
	names := []string{auditFile}
	for _, n := range numbers {
		names = append(names, auditBackup(n))
	}
	for _, name := range names {
		if len(out) >= limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := atomicfile.Read(s.path(name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries := parseAudit(data)
		slices.Reverse(entries)
		out = append(out, entries[:min(len(entries), limit-len(out))]...)
	}
	return out, nil
}

func parseAudit(data []byte) []model.AuditEntry {
	var out []model.AuditEntry
	for len(data) > 0 {
		var line []byte
		line, data, _ = bytes.Cut(data, []byte{'\n'})
		var entry model.AuditEntry
		if json.Unmarshal(line, &entry) == nil {
			out = append(out, entry)
		}
	}
	return out
}
