package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupBelongsToAdministrators(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	writeFile(t, path, []byte("{}"), 0o600)
	// Everybody may write to it.
	if err := secure(path, "D:(A;;FA;;;BA)(A;;FA;;;WD)", aclInformation); err != nil {
		t.Fatal(err)
	}
	if err := onlyAdministrators(path); err == nil {
		t.Fatal("a file that everybody can change was accepted")
	}
	if err := secure(path, administratorsOwned, aclInformation|protectedACL); err != nil {
		t.Fatal(err)
	}
	description, err := describe(path)
	if err != nil {
		t.Fatal(err)
	}
	// Only an elevated process can also change the owner.
	_, access, _ := strings.Cut(description, "D:")
	if !administratorsList.MatchString("O:BAD:" + access) {
		t.Fatalf("got %s", description)
	}
	if administratorsList.MatchString("O:S-1-5-21-1-2-3-1001D:" + access) {
		t.Fatal("a file of another owner was accepted")
	}
	if err := protect(path); err != nil {
		t.Fatal(err)
	}
	if err := onlyAdministrators(path); (err == nil) != elevated() {
		t.Fatalf("elevated %v: %v", elevated(), err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
