package osservice

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

const everyoneSID = "S-1-1-0"

func icacls(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("icacls", args...).CombinedOutput(); err != nil {
		t.Fatalf("icacls %v: %v: %s", args, err, out)
	}
}

func me(t *testing.T) string {
	t.Helper()
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

func rightsOf(t *testing.T, path string) (owner string, sids []string) {
	t.Helper()
	handle, _, err := openItself(path, readControl)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)
	owner, allowed, err := security(handle)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range allowed {
		sids = append(sids, p.sid)
	}
	slices.Sort(sids)
	return owner, sids
}

// tree returns a state directory as an attacker or an older version leaves it:
// everybody has explicit rights on every level.
func tree(t *testing.T) (home, key string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(base, "Nuntius")
	key = filepath.Join(home, "hub", "authority.pem")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{home, filepath.Dir(key)} {
		icacls(t, path, "/grant", "*"+everyoneSID+":(OI)(CI)F")
	}
	icacls(t, key, "/grant", "*"+everyoneSID+":F")
	return home, key
}

func TestServiceSID(t *testing.T) {
	if got := accountSID(`NT SERVICE\TrustedInstaller`); got != installerSID {
		t.Fatalf("got %s", got)
	}
}

// This process may not give files to the administrators unless it is elevated,
// so the owner stays the current user here. The rules are the same.
func TestStateFolderLosesForeignRights(t *testing.T) {
	home, key := tree(t)
	user := me(t)
	s := newStateFolder(home, user, user, []string{"*" + user, windowsAccount(Agent), windowsAccount(Hub)})
	s.change = "FA" // instead of the rights as an administrator
	if err := s.protect(context.Background()); err != nil {
		t.Fatal(err)
	}
	agent, hub := accountSID(windowsAccount(Agent)), accountSID(windowsAccount(Hub))
	fresh := filepath.Join(home, "hub", "new")
	secret := filepath.Join(home, "agent", "credentials.json")
	for _, path := range []string{fresh, secret} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	admins := []string{systemSID, administratorsSID, user}
	for path, services := range map[string][]string{
		home: {agent, hub}, key: {hub}, filepath.Dir(key): {hub}, fresh: {hub},
		secret: {agent}, filepath.Join(home, "node"): {agent}, filepath.Join(home, "logs"): {agent, hub},
	} {
		want := append(services, admins...)
		slices.Sort(want)
		if owner, got := rightsOf(t, path); !slices.Equal(got, want) || owner != user && owner != administratorsSID {
			t.Errorf("%s belongs to %s and is open to %q, want %q", path, owner, got, want)
		}
	}
	if data, err := os.ReadFile(key); err != nil || string(data) != "key" {
		t.Fatalf("the key changed: %q, %v", data, err)
	}
}

func TestProtectHomeRemovesForeignRights(t *testing.T) {
	home, key := tree(t)
	err := protectHome(context.Background(), home, "*"+me(t))
	if errors.Is(err, errorAccessDenied) || errors.Is(err, syscall.Errno(1307)) {
		t.Skipf("only an elevated process may give files to the administrators: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if owner, sids := rightsOf(t, key); owner != administratorsSID || slices.Contains(sids, everyoneSID) || len(sids) != 3 {
		t.Fatalf("the key belongs to %s and is open to %q", owner, sids)
	}
	// Uninstalling the last service takes the rights of its account away.
	if err := protectHome(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if _, sids := rightsOf(t, key); !slices.Equal(sids, []string{systemSID, administratorsSID}) {
		t.Fatalf("the key is open to %q", sids)
	}
}

func TestStateFolderOfAnotherUserIsRefused(t *testing.T) {
	home, _ := tree(t)
	user := me(t)
	s := newStateFolder(home, user, user, nil)
	owner, before := rightsOf(t, home)
	s.trusted = slices.DeleteFunc(s.trusted, func(sid string) bool { return sid == owner })
	if err := s.protect(context.Background()); err == nil || !strings.Contains(err.Error(), "rename") {
		t.Fatalf("got %v", err)
	}
	if _, after := rightsOf(t, home); !slices.Equal(before, after) {
		t.Fatalf("a refused folder changed from %q to %q", before, after)
	}
}

// A junction needs no special right, so any user could plant one.
func TestStateFolderDoesNotFollowLinks(t *testing.T) {
	user := me(t)
	for _, place := range []string{"", "logs", `hub\nodes`} {
		home, _ := tree(t)
		target := filepath.Join(filepath.Dir(home), "target")
		file := filepath.Join(target, "file")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(home, place)
		if place == "" {
			if err := os.RemoveAll(home); err != nil {
				t.Fatal(err)
			}
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		icacls(t, target, "/grant", "*"+everyoneSID+":(OI)(CI)F")
		_, before := rightsOf(t, file)
		s := newStateFolder(home, user, user, []string{"*" + user})
		if err := s.protect(context.Background()); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Fatalf("%q: got %v", place, err)
		}
		if _, after := rightsOf(t, file); !slices.Equal(before, after) || !slices.Contains(after, everyoneSID) {
			t.Fatalf("%q: rights behind the link changed from %q to %q", place, before, after)
		}
	}
}

func TestProgramThatOthersCanReplaceIsRefused(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "bin", "nuntius.exe")
	if err := os.Mkdir(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	// Whoever has rights on the temporary folders of this machine is accepted.
	trusted := []string{systemSID, administratorsSID, installerSID, creatorOwnerSID, ownerRightsSID}
	for path := program; path != filepath.Dir(path); path = filepath.Dir(path) {
		owner, sids := rightsOf(t, path)
		trusted = append(append(trusted, owner), sids...)
	}
	trusted = slices.DeleteFunc(trusted, func(sid string) bool { return sid == everyoneSID })
	if err := checkReplaceable(program, trusted); err != nil {
		t.Fatalf("a private folder was refused: %v", err)
	}
	for _, test := range []struct{ path, right string }{
		{program, "(M)"}, {program, "(WDAC)"},
		{filepath.Dir(program), "(DC)"}, {filepath.Dir(program), "(WD)"}, {filepath.Dir(program), "(OI)(CI)(M)"},
		{dir, "(DC)"}, {dir, "(D)"},
	} {
		icacls(t, test.path, "/grant", "*"+everyoneSID+":"+test.right)
		if err := checkReplaceable(program, trusted); err == nil || !strings.Contains(err.Error(), test.path) {
			t.Errorf("%s on %s: got %v", test.right, test.path, err)
		}
		icacls(t, test.path, "/remove", "*"+everyoneSID)
	}
	icacls(t, dir, "/grant", "*"+everyoneSID+":(RX,AD)")
	if err := checkReplaceable(program, trusted); err != nil {
		t.Fatalf("reading and adding folders above is harmless: %v", err)
	}
}
