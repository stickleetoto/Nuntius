package remotemcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"nuntius/internal/storage/filelock"
)

const (
	usageMaxBytes = 4 << 20
	usageBackups  = 4
	// groupTime joins equal refusals, so a client that retries cannot push
	// everything else out of the files.
	groupTime = time.Minute
	maxGroups = 1000
)

// Usage is one line of the usage record. It has no field for arguments,
// addresses or tokens.
type Usage struct {
	Time     time.Time `json:"time"`
	ClientID string    `json:"client_id,omitempty"`
	Client   string    `json:"client,omitempty"`
	// Tool is empty when a request was refused before a tool was known.
	Tool       string `json:"tool,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	Result     string `json:"result"`
	// Repeated counts equal refusals that were not written separately.
	Repeated int `json:"repeated,omitempty"`
}

// UsageLog keeps about 20 MiB in rotating files. Lines are not flushed to disk
// one by one: a power loss can cost the last ones.
type UsageLog struct {
	Dir string

	mu     sync.Mutex
	groups map[groupKey]*group
}

type groupKey struct{ client, tool, result string }

type group struct {
	written time.Time
	repeats int
	last    Usage
}

func (l *UsageLog) file(n int) string {
	if n == 0 {
		return filepath.Join(l.Dir, "usage.jsonl")
	}
	return filepath.Join(l.Dir, fmt.Sprintf("usage.%d.jsonl", n))
}

func (l *UsageLog) Add(u Usage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.write(u)
}

// Refuse records a refusal. Equal ones within a minute become one line.
func (l *UsageLog) Refuse(u Usage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := groupKey{u.ClientID, u.Tool, u.Result}
	g := l.groups[key]
	if g != nil && u.Time.Sub(g.written).Abs() < groupTime {
		g.repeats++
		g.last = u
		return nil
	}
	if g != nil {
		u.Repeated = g.repeats
	} else if len(l.groups) >= maxGroups {
		if err := l.flush(); err != nil {
			return err
		}
	}
	if l.groups == nil {
		l.groups = map[groupKey]*group{}
	}
	l.groups[key] = &group{written: u.Time}
	return l.write(u)
}

// Close writes the refusals that are still counted.
func (l *UsageLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.flush()
}

func (l *UsageLog) flush() error {
	var errs []error
	for _, g := range l.groups {
		if g.repeats > 0 {
			g.last.Repeated = g.repeats - 1 // the line itself is one of them
			errs = append(errs, l.write(g.last))
		}
	}
	clear(l.groups)
	return errors.Join(errs...)
}

func (l *UsageLog) write(u Usage) error {
	line, err := json.Marshal(u)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := filelock.Acquire(ctx, filepath.Join(l.Dir, "usage.lock"))
	if err != nil {
		return err
	}
	defer release()
	if info, err := os.Stat(l.file(0)); err == nil && info.Size() >= usageMaxBytes {
		for n := usageBackups; n > 0; n-- {
			if err := os.Rename(l.file(n-1), l.file(n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	f, err := os.OpenFile(l.file(0), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	// The line break comes first, so a line cut off by a power loss cannot
	// swallow this one.
	_, err = f.Write(append([]byte{'\n'}, line...))
	return errors.Join(err, f.Close())
}

// Recent returns the newest entries first.
func (l *UsageLog) Recent(ctx context.Context, limit int) ([]Usage, error) {
	out := []Usage{}
	for n := 0; n <= usageBackups && len(out) < limit; n++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := readUsage(l.file(n))
		if err != nil {
			return nil, err
		}
		slices.Reverse(entries)
		out = append(out, entries[:min(len(entries), limit-len(out))]...)
	}
	return out, nil
}

func readUsage(path string) ([]Usage, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Usage
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var u Usage
		if json.Unmarshal(scanner.Bytes(), &u) == nil {
			out = append(out, u)
		}
	}
	return out, scanner.Err()
}
