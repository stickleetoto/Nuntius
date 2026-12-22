package remotemcp

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func recent(t *testing.T, l *UsageLog, limit int) []Usage {
	t.Helper()
	entries, err := l.Recent(context.Background(), limit)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestUsageGroupsRefusals(t *testing.T) {
	l := &UsageLog{Dir: t.TempDir()}
	start := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	for i := range 500 {
		if err := l.Refuse(Usage{Time: start.Add(time.Duration(i) * time.Second), Result: "unknown_token"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Refuse(Usage{Time: start, ClientID: "a", Result: "expired"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	lines, anonymous := 0, 0
	for _, u := range recent(t, l, 100) {
		lines++
		if u.ClientID == "" {
			anonymous += 1 + u.Repeated
		}
	}
	// Nine groups, the rest of the last one from Close, and the named client.
	if lines != 11 || anonymous != 500 {
		t.Fatal(lines, anonymous)
	}
}

func TestUsageRotates(t *testing.T) {
	l := &UsageLog{Dir: t.TempDir()}
	full := []byte(strings.Repeat(strings.Repeat("x", 1023)+"\n", usageMaxBytes/1024))
	for i := range usageBackups + 3 {
		if err := os.WriteFile(l.file(0), full, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := l.Add(Usage{Tool: "t", DurationMS: int64(i), Result: "ok"}); err != nil {
			t.Fatal(err)
		}
	}
	files, err := os.ReadDir(l.Dir)
	if err != nil || len(files) != 1+usageBackups+1 { // and the lock
		t.Fatal(len(files), err)
	}
	if entries := recent(t, l, 1); len(entries) != 1 || entries[0].DurationMS != usageBackups+2 {
		t.Fatal(entries)
	}
}

func TestUsageSurvivesCutLine(t *testing.T) {
	l := &UsageLog{Dir: t.TempDir()}
	if err := os.WriteFile(l.file(0), []byte("\n{\"tool\":\"a\",\"res"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(Usage{Tool: "b", Result: "ok"}); err != nil {
		t.Fatal(err)
	}
	if entries := recent(t, l, 10); len(entries) != 1 || entries[0].Tool != "b" {
		t.Fatal(entries)
	}
}
