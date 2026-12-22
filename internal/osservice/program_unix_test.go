//go:build !windows

package osservice

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramThatOthersCanReplaceIsRefused(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "bin")
	program := filepath.Join(dir, "nuntius")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	user := uint32(os.Getuid())
	if err := checkReplaceable(program, user); err != nil {
		t.Skipf("the temporary folder of this machine is open to others: %v", err)
	}
	for _, path := range []string{program, dir, base} {
		if err := os.Chmod(path, 0o757); err != nil {
			t.Fatal(err)
		}
		if err := checkReplaceable(program, user); err == nil || !strings.Contains(err.Error(), "change "+path+" ") {
			t.Errorf("%s: got %v", path, err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if user != 0 {
		if err := checkProgram(program); err == nil {
			t.Error("accepted a program that belongs to an ordinary user")
		}
	}
}
