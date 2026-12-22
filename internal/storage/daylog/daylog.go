// Package daylog stores small timestamped JSON entries in append-only files,
// one per UTC day. Old data is removed by deleting whole files.
//
// Every line carries its own checksum:
//
//	<crc32c> <time> <id> <json>
//
// A damaged line, for example after a power loss, is skipped and counted. It
// is never removed and never hides its neighbors.
package daylog

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/core/port"
)

const (
	dayLayout  = "20060102"
	timeLayout = "20060102T150405.000000000Z"
	extension  = ".log"

	crcLength = 8
	// MaxEntry bounds one encoded entry.
	MaxEntry = 1 << 20
)

var (
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
	idPattern  = regexp.MustCompile(`^[a-z]+-[0-9a-f]{32}$`)
	dayPattern = regexp.MustCompile(`^[0-9]{8}\.log$`)
)

// Entry is one immutable record. The ID identifies it within its day.
type Entry struct {
	At   time.Time
	ID   string
	Data json.RawMessage
}

// Compare orders entries by time, then ID.
func Compare(a, b Entry) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// Dir holds the day files of one source. Writers must serialize their calls;
// readers need no lock.
type Dir struct{ Path string }

// Day returns the start of the UTC day of t.
func Day(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }

func (d Dir) file(day time.Time) string {
	return filepath.Join(d.Path, day.UTC().Format(dayLayout)+extension)
}

func encode(e Entry) ([]byte, error) {
	if !idPattern.MatchString(e.ID) {
		return nil, fmt.Errorf("invalid entry ID %q", e.ID)
	}
	if year := e.At.UTC().Year(); year < 1970 || year > 9999 {
		return nil, fmt.Errorf("%s: time is out of range", e.ID)
	}
	var body bytes.Buffer
	body.WriteString(e.At.UTC().Format(timeLayout) + " " + e.ID + " ")
	// Compact also rejects invalid JSON and removes line breaks.
	if err := json.Compact(&body, e.Data); err != nil {
		return nil, fmt.Errorf("%s: %w", e.ID, err)
	}
	if body.Len() > MaxEntry {
		return nil, fmt.Errorf("%s: entry is larger than %d bytes", e.ID, MaxEntry)
	}
	return fmt.Appendf(nil, "%08x %s\n", crc32.Checksum(body.Bytes(), castagnoli), body.Bytes()), nil
}

func decode(line []byte) (Entry, bool) {
	if len(line) < crcLength+1 || line[crcLength] != ' ' {
		return Entry{}, false
	}
	sum, err := strconv.ParseUint(string(line[:crcLength]), 16, 32)
	body := line[crcLength+1:]
	if err != nil || crc32.Checksum(body, castagnoli) != uint32(sum) {
		return Entry{}, false
	}
	stamp, rest, ok := bytes.Cut(body, []byte(" "))
	if !ok {
		return Entry{}, false
	}
	id, data, ok := bytes.Cut(rest, []byte(" "))
	at, err := time.Parse(timeLayout, string(stamp))
	if !ok || err != nil {
		return Entry{}, false
	}
	return Entry{At: at, ID: string(id), Data: data}, true
}

// Append stores entries and returns, for each, whether it was new. When it
// returns without an error, all of them are on disk. After an error the caller
// may repeat the call: entries that were already stored count as duplicates.
func (d Dir) Append(ctx context.Context, entries []Entry) ([]bool, error) {
	added := make([]bool, len(entries))
	byDay := map[time.Time][]int{}
	for i, e := range entries {
		byDay[Day(e.At)] = append(byDay[Day(e.At)], i)
	}
	if err := os.MkdirAll(d.Path, 0o700); err != nil {
		return nil, err
	}
	for day, indexes := range byDay {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := d.appendDay(day, entries, indexes, added); err != nil {
			return nil, err
		}
	}
	return added, nil
}

func (d Dir) appendDay(day time.Time, entries []Entry, indexes []int, added []bool) (err error) {
	known := make(map[string][]byte, len(indexes))
	for _, i := range indexes {
		known[entries[i].ID] = nil
	}
	f, err := os.OpenFile(d.file(day), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	remember := func(line []byte) error {
		if e, ok := decode(line); ok {
			if _, wanted := known[e.ID]; wanted {
				known[e.ID] = append(bytes.Clone(line), '\n')
			}
		}
		return nil
	}
	tail, err := scan(f, remember)
	if err != nil {
		return err
	}
	var out []byte
	if len(tail) > 0 {
		// End a line that a crash cut off. When only its line break is missing,
		// this makes it valid again.
		out = append(out, '\n')
		_ = remember(tail)
	}
	for _, i := range indexes {
		line, err := encode(entries[i])
		if err != nil {
			return err
		}
		if stored := known[entries[i].ID]; stored != nil {
			if !bytes.Equal(stored, line) {
				return fmt.Errorf("%s: %w", entries[i].ID, port.ErrConflict)
			}
			continue
		}
		known[entries[i].ID] = line
		added[i] = true
		out = append(out, line...)
	}
	if _, err := f.Write(out); err != nil {
		return err
	}
	// Also needed when all entries are duplicates: the earlier attempt may have
	// failed at the flush.
	return f.Sync()
}

// scan calls visit for each complete line and returns what follows the last
// one. Lines longer than any valid entry are passed on truncated.
func scan(r io.Reader, visit func([]byte) error) (tail []byte, err error) {
	reader := bufio.NewReaderSize(r, 64<<10)
	const limit = MaxEntry + crcLength + 2
	var long []byte
	for {
		part, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			if len(long) < limit {
				long = append(long, part...)
			}
			continue
		}
		if err == io.EOF {
			return append(long, part...), nil
		}
		if err != nil {
			return nil, err
		}
		line := part[:len(part)-1]
		if long != nil {
			line, long = append(long, line...), nil
		}
		if err := visit(line); err != nil {
			return nil, err
		}
	}
}

// Days lists the stored days, oldest first.
func (d Dir) Days() ([]time.Time, error) {
	files, err := os.ReadDir(d.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []time.Time
	for _, f := range files {
		if !f.Type().IsRegular() || !dayPattern.MatchString(f.Name()) {
			continue
		}
		if day, err := time.Parse(dayLayout, strings.TrimSuffix(f.Name(), extension)); err == nil {
			out = append(out, day)
		}
	}
	return out, nil
}

// ReadDay calls visit for each entry of a day in file order, which is not
// always time order. Data is only valid during the call. It returns how many
// damaged lines it skipped.
func (d Dir) ReadDay(ctx context.Context, day time.Time, visit func(Entry) error) (damaged int, err error) {
	f, err := os.Open(d.file(day))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	lines := 0
	_, err = scan(f, func(line []byte) error {
		if lines++; lines%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		e, ok := decode(line)
		if !ok {
			if len(line) > 0 {
				damaged++
			}
			return nil
		}
		return visit(e)
	})
	// A line without an end is being written right now or was cut off. Either
	// way it was never confirmed.
	return damaged, err
}

// Size returns the bytes used by one day.
func (d Dir) Size(day time.Time) (int64, error) {
	info, err := os.Stat(d.file(day))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// RemoveDay deletes one day. A missing day is not an error.
func (d Dir) RemoveDay(day time.Time) error {
	if err := os.Remove(d.file(day)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
