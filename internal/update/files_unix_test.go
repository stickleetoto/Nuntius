//go:build !windows

package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

func TestElevatedUpdateNeedsSafeDirectories(t *testing.T) {
	if !elevated() {
		t.Skip("needs root")
	}
	u := install(t, []byte("installed program"))
	source := healthyRelease(t, "1.0.0")
	if err := os.Chown(u.Home, 12345, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Apply(context.Background(), source, unsigned); err == nil || !strings.Contains(err.Error(), "the backup is not safe") {
		t.Fatalf("got %v", err)
	}
	other := t.TempDir()
	if err := os.Symlink(other, filepath.Join(u.Home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := makeDir(u.Home, filepath.Join(u.Home, "link", "previous")); err == nil {
		t.Fatal("followed a link of another account")
	}
}
