//go:build !windows

package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyAdministratorsChecksEveryDirectory(t *testing.T) {
	if err := onlyAdministrators("/"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "update")
	path := filepath.Join(dir, "backup.json")
	writeFile(t, path, nil, 0o600)
	if err := onlyAdministrators(path); (err == nil) != elevated() {
		t.Fatalf("elevated %v: %v", elevated(), err)
	}
	if !elevated() {
		return
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := onlyAdministrators(path); err == nil {
		t.Fatal("a directory that everybody can change was accepted")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(dir, 12345, 0); err != nil {
		t.Fatal(err)
	}
	if err := onlyAdministrators(path); err == nil {
		t.Fatal("a directory of another account was accepted")
	}
}
