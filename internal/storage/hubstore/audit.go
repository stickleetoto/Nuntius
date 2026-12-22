package hubstore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"nuntius/internal/core/model"
)

const (
	auditMaxBytes = 4 << 20
	auditBackups  = 4
)

func auditFile(n int) string {
	if n == 0 {
		return "audit.jsonl"
	}
	return fmt.Sprintf("audit.%d.jsonl", n)
}

// AppendAudit writes one line and flushes it. Older files rotate away after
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
	if info, err := os.Stat(s.path(auditFile(0))); err == nil && info.Size() >= auditMaxBytes {
		for n := auditBackups; n > 0; n-- {
			if err := os.Rename(s.path(auditFile(n-1)), s.path(auditFile(n))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	f, err := os.OpenFile(s.path(auditFile(0)), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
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

// Audit returns the newest entries first. A line cut off by a power loss is
// skipped instead of hiding the rest.
func (s *Store) Audit(ctx context.Context, limit int) ([]model.AuditEntry, error) {
	out := []model.AuditEntry{}
	for n := 0; n <= auditBackups && len(out) < limit; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := s.readAudit(auditFile(n))
		if err != nil {
			return nil, err
		}
		slices.Reverse(entries)
		out = append(out, entries[:min(len(entries), limit-len(out))]...)
	}
	return out, nil
}

func (s *Store) readAudit(name string) ([]model.AuditEntry, error) {
	f, err := os.Open(s.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []model.AuditEntry
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 8<<10), 64<<10)
	for scanner.Scan() {
		var entry model.AuditEntry
		if json.Unmarshal(scanner.Bytes(), &entry) == nil {
			out = append(out, entry)
		}
	}
	return out, scanner.Err()
}
