package daylog

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
)

// Range covers From inclusive to To exclusive, so adjacent ranges never share
// or miss an entry.
type Range struct{ From, To time.Time }

func (r Range) Contains(t time.Time) bool { return !t.Before(r.From) && t.Before(r.To) }

// Cursor marks the last entry of a page.
type Cursor struct {
	At time.Time
	ID string
}

func (c Cursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.At.UTC().Format(timeLayout) + " " + c.ID))
}

func ParseCursor(text string) (Cursor, error) {
	invalid := errors.New("cursor is invalid")
	raw, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return Cursor{}, invalid
	}
	stamp, id, ok := strings.Cut(string(raw), " ")
	at, err := time.Parse(timeLayout, stamp)
	if !ok || err != nil || !idPattern.MatchString(id) {
		return Cursor{}, invalid
	}
	return Cursor{At: at, ID: id}, nil
}

// Query reads one page across several directories in time order.
type Query struct {
	Range Range
	After *Cursor
	Limit int
	// Keep filters entries before they count towards Limit. Nil keeps all.
	Keep func(Entry) bool
}

type Page struct {
	Entries []Entry
	// Next is nil on the last page.
	Next *Cursor
	// Damaged counts unreadable lines in the days that were read.
	Damaged int
}

// Read needs memory for one page, however large the directories are.
func Read(ctx context.Context, dirs []Dir, q Query) (Page, error) {
	var page Page
	if q.Limit < 1 {
		return page, errors.New("limit must be at least 1")
	}
	from := q.Range.From
	if q.After != nil && q.After.At.After(from) {
		from = q.After.At
	}
	days, err := unionDays(dirs, Range{Day(from), q.Range.To})
	if err != nil {
		return page, err
	}
	for _, day := range days {
		// One more than needed tells whether another page follows.
		want := q.Limit + 1 - len(page.Entries)
		smallest := &largestFirst{}
		for _, d := range dirs {
			damaged, err := d.ReadDay(ctx, day, func(e Entry) error {
				if !q.Range.Contains(e.At) || q.After != nil && Compare(e, Entry{At: q.After.At, ID: q.After.ID}) <= 0 {
					return nil
				}
				if smallest.Len() == want && Compare(e, (*smallest)[0]) >= 0 || q.Keep != nil && !q.Keep(e) {
					return nil
				}
				e.Data = bytes.Clone(e.Data)
				heap.Push(smallest, e)
				if smallest.Len() > want {
					heap.Pop(smallest)
				}
				return nil
			})
			if err != nil {
				return page, err
			}
			page.Damaged += damaged
		}
		found := []Entry(*smallest)
		slices.SortFunc(found, Compare)
		page.Entries = append(page.Entries, found...)
		if len(page.Entries) > q.Limit {
			page.Entries = page.Entries[:q.Limit]
			last := page.Entries[q.Limit-1]
			page.Next = &Cursor{At: last.At, ID: last.ID}
			break
		}
	}
	return page, nil
}

func unionDays(dirs []Dir, r Range) ([]time.Time, error) {
	var out []time.Time
	for _, d := range dirs {
		days, err := d.Days()
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			if r.Contains(day) {
				out = append(out, day)
			}
		}
	}
	slices.SortFunc(out, time.Time.Compare)
	return slices.CompactFunc(out, time.Time.Equal), nil
}

type largestFirst []Entry

func (h largestFirst) Len() int           { return len(h) }
func (h largestFirst) Less(i, j int) bool { return Compare(h[i], h[j]) > 0 }
func (h largestFirst) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *largestFirst) Push(e any)        { *h = append(*h, e.(Entry)) }
func (h *largestFirst) Pop() any {
	old := *h
	e := old[len(old)-1]
	*h = old[:len(old)-1]
	return e
}
