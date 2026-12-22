package update

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEveryConfigDirectoryHasAFormat(t *testing.T) {
	for _, dir := range configDirs {
		if StateSchemas[dir] == 0 {
			t.Errorf("no declared format for %s", dir)
		}
	}
}

// Records are read until one has a known format, not all of them.
func TestScanFindsNewestRecordFormat(t *testing.T) {
	home := t.TempDir()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, content := range []string{"{}", `{"schema_version": 1}`, "damaged", `{"schema_version": 2}`} {
		name := at.AddDate(0, 0, i).Format("20060102T150405.000000000Z") + "-report-" + strings.Repeat("a", 32) + ".json"
		writeFile(t, filepath.Join(home, "hub", "reports", "node-a", name), []byte(content), 0o600)
	}
	found, err := scanState(home)
	if err != nil || found["hub"] != 2 {
		t.Fatalf("%v: %v", found, err)
	}
	if newer, err := newerFiles(home, StateSchemas); err != nil || len(newer) != 1 || !strings.Contains(newer[0], "20260104") {
		t.Fatalf("%q: %v", newer, err)
	}
}
