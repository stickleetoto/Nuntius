package daylog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/port"
)

var (
	ctx   = context.Background()
	start = time.Date(2026, 3, 1, 22, 0, 0, 0, time.UTC)
)

func entry(n int, at time.Time) Entry {
	return Entry{At: at, ID: fmt.Sprintf("rec-%032x", n), Data: json.RawMessage(fmt.Sprintf(`{"n":%d}`, n))}
}

func must(t *testing.T, d Dir, entries ...Entry) []bool {
	t.Helper()
	added, err := d.Append(ctx, entries)
	if err != nil {
		t.Fatal(err)
	}
	return added
}

func readAll(t *testing.T, dirs []Dir, r Range, limit int) []Entry {
	t.Helper()
	var out []Entry
	q := Query{Range: r, Limit: limit}
	for {
		page, err := Read(ctx, dirs, q)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, page.Entries...)
		if page.Next == nil {
			return out
		}
		// Clients see the cursor as text.
		next, err := ParseCursor(page.Next.String())
		if err != nil {
			t.Fatal(err)
		}
		q.After = &next
	}
}

func ids(entries []Entry) (out []string) {
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

func TestRepeatedBatchIsStoredOnce(t *testing.T) {
	d := Dir{t.TempDir()}
	a, b, c := entry(1, start), entry(2, start.Add(3*time.Hour)), entry(3, start)
	if added := must(t, d, a, b, a); !slices.Equal(added, []bool{true, true, false}) {
		t.Fatal(added)
	}
	if added := must(t, d, a, b, c); !slices.Equal(added, []bool{false, false, true}) {
		t.Fatal(added)
	}
	changed := a
	changed.Data = json.RawMessage(`{"n":9}`)
	if _, err := d.Append(ctx, []Entry{changed}); !errors.Is(err, port.ErrConflict) {
		t.Fatal(err)
	}
	if days, err := d.Days(); err != nil || len(days) != 2 {
		t.Fatal(days, err)
	}
	if got := readAll(t, []Dir{d}, Range{start, start.Add(24 * time.Hour)}, 10); !slices.Equal(ids(got), []string{a.ID, c.ID, b.ID}) {
		t.Fatal(ids(got))
	}
}

// A crash can stop a write after any byte. Confirmed entries must stay, and
// repeating the unconfirmed batch must complete it exactly once.
func TestCutAtEveryByte(t *testing.T) {
	d := Dir{t.TempDir()}
	must(t, d, entry(1, start), entry(2, start.Add(time.Second)))
	path := d.file(Day(start))
	confirmed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	batch := []Entry{entry(3, start.Add(2*time.Second)), entry(4, start.Add(3*time.Second))}
	must(t, d, batch...)
	full, _ := os.ReadFile(path)
	want := []string{entry(1, start).ID, entry(2, start).ID, batch[0].ID, batch[1].ID}
	for cut := len(confirmed); cut <= len(full); cut++ {
		if err := os.WriteFile(path, full[:cut], 0o600); err != nil {
			t.Fatal(err)
		}
		before := readAll(t, []Dir{d}, Range{start, start.Add(time.Hour)}, 10)
		if !slices.Equal(ids(before), want[:len(before)]) || len(before) < 2 {
			t.Fatalf("cut at %d: %v", cut, ids(before))
		}
		must(t, d, batch...)
		if got := ids(readAll(t, []Dir{d}, Range{start, start.Add(time.Hour)}, 10)); !slices.Equal(got, want) {
			t.Fatalf("cut at %d after repeating: %v", cut, got)
		}
	}
}

func TestDamageIsCountedAndKept(t *testing.T) {
	d := Dir{t.TempDir()}
	must(t, d, entry(1, start), entry(2, start), entry(3, start))
	path := d.file(Day(start))
	data, _ := os.ReadFile(path)
	data[len(data)/2] ^= 1
	// A power loss can also leave a block of zeros at the end.
	data = append(data, make([]byte, 5000)...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	must(t, d, entry(4, start))
	page, err := Read(ctx, []Dir{d}, Query{Range: Range{start, start.Add(time.Hour)}, Limit: 10})
	if err != nil || page.Damaged != 2 || len(page.Entries) != 3 {
		t.Fatal(page.Damaged, ids(page.Entries), err)
	}
	after, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(after), string(data)) {
		t.Fatal("damaged bytes were changed")
	}
}

func TestPagesAtOneInstant(t *testing.T) {
	var dirs []Dir
	want := []string{}
	for i := range 3 {
		dirs = append(dirs, Dir{t.TempDir()})
		var batch []Entry
		for n := range 500 {
			batch = append(batch, entry(n*3+i, start))
		}
		rand.Shuffle(len(batch), func(a, b int) { batch[a], batch[b] = batch[b], batch[a] })
		must(t, dirs[i], batch...)
		want = append(want, ids(batch)...)
	}
	slices.Sort(want)
	for _, limit := range []int{1500, 1499, 97} {
		if got := ids(readAll(t, dirs, Range{start, start.Add(1)}, limit)); !slices.Equal(got, want) {
			t.Fatalf("limit %d: %d of %d entries", limit, len(got), len(want))
		}
	}
}

func TestAdjacentRangesAddUp(t *testing.T) {
	d := Dir{t.TempDir()}
	var batch []Entry
	for n := range 300 {
		batch = append(batch, entry(n, start.Add(time.Duration(n)*20*time.Minute)))
	}
	rand.Shuffle(len(batch), func(a, b int) { batch[a], batch[b] = batch[b], batch[a] })
	must(t, d, batch...)
	end := start.Add(300 * 20 * time.Minute)
	all := ids(readAll(t, []Dir{d}, Range{start, end}, 50))
	if len(all) != 300 {
		t.Fatal(len(all))
	}
	seoul := time.FixedZone("KST", 9*3600)
	for _, split := range []time.Time{start, start.Add(20 * time.Minute), Day(start).Add(24 * time.Hour), start.Add(50 * time.Hour).In(seoul), end} {
		parts := append(ids(readAll(t, []Dir{d}, Range{start, split}, 50)), ids(readAll(t, []Dir{d}, Range{split, end}, 50))...)
		if !slices.Equal(parts, all) {
			t.Fatal(split, len(parts))
		}
	}
}

func TestInvalidInput(t *testing.T) {
	d := Dir{t.TempDir()}
	for name, e := range map[string]Entry{
		"id":   {At: start, ID: "../x", Data: json.RawMessage(`{}`)},
		"json": {At: start, ID: entry(1, start).ID, Data: json.RawMessage(`{`)},
		"time": {ID: entry(1, start).ID, Data: json.RawMessage(`{}`)},
		"size": {At: start, ID: entry(1, start).ID, Data: json.RawMessage(`"` + strings.Repeat("x", MaxEntry) + `"`)},
	} {
		if _, err := d.Append(ctx, []Entry{e}); err == nil {
			t.Error(name)
		}
	}
	for _, text := range []string{"", "x", "!!", (Cursor{At: start, ID: "../x"}).String()} {
		if _, err := ParseCursor(text); err == nil {
			t.Error(text)
		}
	}
	if _, err := Read(ctx, []Dir{d}, Query{}); err == nil {
		t.Error("limit 0")
	}
}

func FuzzDecode(f *testing.F) {
	line, _ := encode(entry(1, start))
	f.Add(line[:len(line)-1])
	f.Add([]byte("00000000 x"))
	f.Fuzz(func(t *testing.T, line []byte) {
		if e, ok := decode(line); ok {
			if again, err := encode(e); err == nil && len(again) > len(line)+1 {
				t.Fatalf("%q became %q", line, again)
			}
		}
	})
}
