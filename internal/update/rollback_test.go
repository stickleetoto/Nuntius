package update

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nuntius/internal/osservice"
	"nuntius/internal/release"
)

// updated returns an installation after an update from 0.9.0 to 1.0.0.
func updated(t *testing.T) Updater {
	t.Helper()
	u := install(t, []byte("installed program"))
	if _, err := u.Apply(context.Background(), healthyRelease(t, "1.0.0"), unsigned); err != nil {
		t.Fatal(err)
	}
	return u
}

// The backup does not know files that only the new version created.
func TestRollbackMovesUnreadableFilesAside(t *testing.T) {
	u := updated(t)
	trace := "checks/traces/20260102T000000.000000000Z-trace-" + strings.Repeat("a", 32) + ".json"
	created := map[string]string{
		"node/registry.json": `{"schema_version": 2, "nodes": []}`,
		"agent/plan.json":    `{"schema_version": 3}`,
		trace:                `{"schema_version": 2}`,
	}
	for name, content := range created {
		writeFile(t, filepath.Join(u.Home, filepath.FromSlash(name)), []byte(content), 0o600)
	}
	readable := filepath.Join(u.Home, "checks", "targets.json")
	writeFile(t, readable, []byte(`{"schema_version": 1}`), 0o600)
	messages := logged(&u)
	if _, _, err := u.Rollback(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	found, err := scanState(u.Home)
	if err != nil || len(unreadable(found, StateSchemas)) > 0 {
		t.Fatalf("%v: %v", found, err)
	}
	if _, err := os.Stat(readable); err != nil {
		t.Error("a file that the old version can read is gone")
	}
	for name, content := range created {
		kept, _ := filepath.Glob(filepath.Join(u.Home, "update", "aside-*", filepath.FromSlash(name)))
		if len(kept) != 1 || files(t, u.Home)[kept[0]] != content {
			t.Errorf("%s was not kept: %q", name, kept)
		}
		if !strings.Contains(strings.Join(*messages, "\n"), "Moved "+name) {
			t.Errorf("%s was not named: %q", name, *messages)
		}
	}
}

// The record decides which file becomes the program and where settings go.
func TestRollbackChecksRecordedPaths(t *testing.T) {
	for what, change := range map[string]func(b *backup, victim, home string){
		"program": func(b *backup, victim, _ string) { b.Executable = victim },
		"home":    func(b *backup, _, home string) { b.Homes[0].Path = home },
		"copy":    func(b *backup, _, _ string) { b.Homes[0].Copy = copyPrefix + "/../../.." },
		"escape":  func(b *backup, _, _ string) { b.Homes[0].Files["../escaped.json"] = release.Sum(nil) },
	} {
		t.Run(what, func(t *testing.T) {
			u := updated(t)
			b, err := u.loadBackup()
			if err != nil {
				t.Fatal(err)
			}
			victim, home := filepath.Join(t.TempDir(), "other-program"), t.TempDir()
			writeFile(t, victim, []byte("unrelated program"), 0o755)
			change(&b, victim, home)
			record, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(b.dir, backupRecord), record, 0o600)
			_, _, err = u.Rollback(context.Background(), true)
			if err == nil && what != "home" {
				t.Error("the changed record was accepted")
			}
			if got := files(t, filepath.Dir(victim), home); len(got) != 1 || got[victim] != "unrelated program" {
				t.Fatalf("rollback wrote to unrelated paths: %q", got)
			}
		})
	}
}

func TestRollbackRefusesChangedSettingsCopy(t *testing.T) {
	u := updated(t)
	saved, err := u.loadBackup()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stateDir(u.Home), saved.Homes[0].Copy, "hub", "authority.pem"), []byte("planted key"), 0o600)
	if _, _, err := u.Rollback(context.Background(), true); err == nil || !strings.Contains(err.Error(), "hub/authority.pem is damaged") {
		t.Fatalf("got %v", err)
	}
	if v := installedVersion(t, u); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}
}

func TestRollbackKeepsProgramOfAnotherOrigin(t *testing.T) {
	u := updated(t)
	writeFile(t, u.Executable, []byte("version 2.0.0, installed by hand"), 0o755)
	if _, _, err := u.Rollback(context.Background(), false); err == nil || !strings.Contains(err.Error(), "so it stays") {
		t.Fatalf("got %v", err)
	}
	if data, _ := os.ReadFile(u.Executable); string(data) != "version 2.0.0, installed by hand" {
		t.Fatalf("installed %q", data)
	}
}

func TestRollbackWarnsAboutRevokedDevices(t *testing.T) {
	u := install(t, []byte("installed program"))
	state := filepath.Join(u.Home, "hub", "state.json")
	writeFile(t, state, []byte(`{"schema_version": 1, "nodes": [{"node_id": "a", "alias": "lost", "state": "active"}, {"node_id": "b", "alias": "old", "state": "revoked"}]}`), 0o600)
	if _, err := u.Apply(context.Background(), healthyRelease(t, "1.0.0"), unsigned); err != nil {
		t.Fatal(err)
	}
	writeFile(t, state, []byte(`{"schema_version": 2, "nodes": [{"node_id": "a", "alias": "lost", "state": "revoked"}, {"node_id": "b", "alias": "old", "state": "revoked"}]}`), 0o600)
	messages := logged(&u)
	if _, _, err := u.Rollback(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(*messages, "\n"); !strings.Contains(text, `can report again, at least "lost".`) || strings.Contains(text, `"old"`) {
		t.Fatalf("got %s", text)
	}
}

// The key of a hub that runs as a service stays with the service.
func TestSettingsOfServiceStayInItsDirectory(t *testing.T) {
	ctx := context.Background()
	u := install(t, fakeProgram(t, "0.9.0", "healthy", runtime.GOOS, runtime.GOARCH))
	home := filepath.Join(t.TempDir(), "service")
	key := filepath.Join(home, "hub", "authority.pem")
	writeFile(t, key, []byte("service key"), 0o600)
	service := &processes{executable: u.Executable, home: home, role: osservice.Agent}
	t.Cleanup(func() { service.Stop(ctx, osservice.Agent) })
	u.Managers = []osservice.Manager{service}
	if _, err := u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned); err != nil {
		t.Fatal(err)
	}
	for path, content := range files(t, u.Home) {
		if strings.Contains(content, "service key") {
			t.Errorf("the key of the service was copied to %s", path)
		}
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := u.Rollback(ctx, false); err != nil {
		t.Fatal(err)
	}
	if files(t, home)[key] != "service key" {
		t.Fatal("the key of the service was not restored")
	}
}

// The settings of the first home are copied before the second one fails.
func TestFailedBackupKeepsTheEarlierOne(t *testing.T) {
	ctx := context.Background()
	u := updated(t)
	key := filepath.Join(u.Home, "hub", "authority.pem")
	writeFile(t, key, []byte("newer key"), 0o600)
	home := filepath.Join(t.TempDir(), "service")
	writeFile(t, filepath.Join(home, "update"), []byte("not a directory"), 0o600)
	u.Managers = []osservice.Manager{&processes{executable: u.Executable, home: home, role: osservice.Agent}}
	if _, err := u.Apply(ctx, healthyRelease(t, "1.1.0"), unsigned); err == nil || !strings.Contains(err.Error(), "the backup failed") {
		t.Fatalf("got %v", err)
	}
	if v := installedVersion(t, u); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}
	if copies, _ := os.ReadDir(stateDir(u.Home)); len(copies) != 1 {
		t.Errorf("%d copies of the settings", len(copies))
	}
	u.Managers = nil
	if _, _, err := u.Rollback(ctx, true); err != nil {
		t.Fatal(err)
	}
	if files(t, u.Home)[key] != "old key" {
		t.Error("the settings of the earlier backup are gone")
	}
}

func TestOnlyOneCopyOfTheSettingsStays(t *testing.T) {
	u := updated(t)
	if _, err := u.Apply(context.Background(), healthyRelease(t, "1.1.0"), unsigned); err != nil {
		t.Fatal(err)
	}
	copies, err := os.ReadDir(stateDir(u.Home))
	previous, _ := filepath.Glob(filepath.Join(u.Home, "update", "next-*"))
	if err != nil || len(copies) != 1 || len(previous) != 0 {
		t.Fatalf("%v %v %v", err, copies, previous)
	}
}

func TestDamagedFileDoesNotStopUpdate(t *testing.T) {
	ctx := context.Background()
	u := install(t, []byte("installed program"))
	status := filepath.Join(u.Home, "agent", "status.json")
	writeFile(t, status, []byte(`{"updated_at": `), 0o600)
	r, err := u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned)
	if err != nil || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "status.json is damaged") {
		t.Fatalf("got %v, notes %q", err, r.Notes)
	}
	writeFile(t, status, []byte(`{"updated_at": "2026-01-01T00:00:00Z"}`), 0o600)
	if _, _, err := u.Rollback(ctx, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(files(t, u.Home)[status], "2026") {
		t.Fatal("a damaged copy replaced a good file")
	}
}

func TestEditedServiceIsRestarted(t *testing.T) {
	u, service := withService(t)
	service.edited = true
	r, err := u.Apply(context.Background(), healthyRelease(t, "1.0.0"), unsigned)
	if err != nil || len(r.Services) != 1 || !strings.Contains(strings.Join(r.Notes, " "), "was edited") {
		t.Fatalf("got %v, %+v", err, r)
	}
	if got := reports(t, u.Home); !service.running() || got[len(got)-1] != "report from 1.0.0" {
		t.Fatalf("running %v, reports %q", service.running(), got)
	}
}
