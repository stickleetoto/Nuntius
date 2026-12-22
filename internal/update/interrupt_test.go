package update

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nuntius/internal/release"
)

// interrupt ends run at the first message that starts with point, as a kill or
// a power failure would.
func interrupt(t *testing.T, u Updater, point string, run func(Updater)) {
	t.Helper()
	log := u.Log
	u.Log = func(message string) {
		log(message)
		if strings.HasPrefix(message, point) {
			panic("interrupted")
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatalf("no message starts with %q", point)
		}
	}()
	run(u)
}

// TestInterruptedUpdateIsReportedAndFinished stops an update at every step.
func TestInterruptedUpdateIsReportedAndFinished(t *testing.T) {
	ctx := context.Background()
	source, again := healthyRelease(t, "1.0.0"), Options{AllowUnsigned: true, AllowDowngrade: true}
	for _, point := range []string{"Stopping", "Installed version", "Starting"} {
		t.Run(point, func(t *testing.T) {
			u, service := withService(t)
			u.HealthWait = 200 * time.Millisecond
			interrupt(t, u, point, func(u Updater) { u.Apply(ctx, source, unsigned) })
			if point == "Stopping" {
				service.Stop(ctx, service.role) // the service manager finished this part
			}
			before := files(t, u.Home, filepath.Dir(u.Executable))

			other := u
			other.Home = filepath.Join(t.TempDir(), "other home")
			for _, u := range []Updater{u, other} {
				r, err := u.Check(ctx, source, again)
				if err != nil || len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "interrupted, and these services may be off: agent") {
					t.Fatalf("got %v, %q", err, r.Problems)
				}
				if _, err := u.Apply(ctx, source, again); err == nil || !strings.Contains(err.Error(), "interrupted") {
					t.Fatalf("got %v", err)
				}
			}
			if _, _, err := other.Rollback(ctx, false); err == nil || !strings.Contains(err.Error(), u.Home) {
				t.Fatalf("rollback with another state directory: %v", err)
			}
			if !maps.Equal(before, files(t, u.Home, filepath.Dir(u.Executable))) {
				t.Fatal("a refused command changed something")
			}

			if from, to, err := u.Rollback(ctx, false); err != nil || from != "1.0.0" || to != "0.9.0" {
				t.Fatalf("%s to %s: %v", from, to, err)
			}
			if v := installedVersion(t, u); v != "0.9.0" || !service.running() {
				t.Fatalf("installed %s, running %v", v, service.running())
			}
			if _, err := u.Apply(ctx, source, unsigned); err != nil {
				t.Fatalf("the next update: %v", err)
			}
			if v := installedVersion(t, u); v != "1.0.0" || !service.running() {
				t.Fatalf("installed %s, running %v", v, service.running())
			}
		})
	}
}

func TestInterruptedRollbackIsFinished(t *testing.T) {
	ctx := context.Background()
	for _, point := range []string{"Restored", "Starting"} {
		t.Run(point, func(t *testing.T) {
			u, service := withService(t)
			u.HealthWait = 200 * time.Millisecond
			if _, err := u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned); err != nil {
				t.Fatal(err)
			}
			identity := filepath.Join(u.Home, "node", "identity.json")
			writeFile(t, identity, []byte(`{"schema_version": 2, "id": "new"}`), 0o600)
			interrupt(t, u, point, func(u Updater) { u.Rollback(ctx, false) })
			if r, err := u.Check(ctx, healthyRelease(t, "1.0.0"), unsigned); err != nil || !strings.Contains(strings.Join(r.Problems, " "), "the return from 1.0.0 to 0.9.0 was interrupted") {
				t.Fatalf("got %v, %q", err, r.Problems)
			}
			if _, to, err := u.Rollback(ctx, false); err != nil || to != "0.9.0" {
				t.Fatalf("to %q: %v", to, err)
			}
			if v := installedVersion(t, u); v != "0.9.0" || !service.running() || !strings.Contains(files(t, u.Home)[identity], "old") {
				t.Fatalf("installed %s, running %v", v, service.running())
			}
		})
	}
}

// A return is finished when the services run, not when the files are back.
func TestRollbackStaysOpenUntilServicesRun(t *testing.T) {
	ctx := context.Background()
	for _, point := range []string{"", "Stopping"} {
		u, service := withService(t)
		u.HealthWait = 200 * time.Millisecond
		if point == "" {
			if _, err := u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned); err != nil {
				t.Fatal(err)
			}
		} else {
			interrupt(t, u, point, func(u Updater) { u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned) })
			service.Stop(ctx, service.role)
		}
		service.failStart = true
		for range 2 {
			if _, _, err := u.Rollback(ctx, false); err == nil || !strings.Contains(err.Error(), "repeat nuntius update rollback") {
				t.Fatalf("%q: got %v", point, err)
			}
			if r, err := u.Check(ctx, healthyRelease(t, "1.0.0"), unsigned); err != nil || !strings.Contains(strings.Join(r.Problems, " "), "these services may be off: agent") {
				t.Fatalf("%q: got %v, %q", point, err, r.Problems)
			}
		}
		service.failStart = false
		if _, to, err := u.Rollback(ctx, false); err != nil || to != "0.9.0" {
			t.Fatalf("%q: to %q: %v", point, to, err)
		}
		if v := installedVersion(t, u); v != "0.9.0" || !service.running() {
			t.Fatalf("%q: installed %s, running %v", point, v, service.running())
		}
	}
}

// Windows has no installed program between the two renames of replace.
func TestRollbackWithoutInstalledProgram(t *testing.T) {
	ctx := context.Background()
	u, service := withService(t)
	interrupt(t, u, "Installed version", func(u Updater) { u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned) })
	if err := os.Remove(u.Executable); err != nil {
		t.Fatal(err)
	}
	saved := u
	saved.Executable = filepath.Join(u.backupDir(), release.BinaryName(u.OS)) // the user starts the saved copy
	if _, _, err := saved.Rollback(ctx, false); err != nil {
		t.Fatal(err)
	}
	if v := installedVersion(t, u); v != "0.9.0" || !service.running() {
		t.Fatalf("installed %s, running %v", v, service.running())
	}
}

// After an interruption the user may install a program by hand. That ends the
// open update, because nothing is left to return to.
func TestProgramInstalledByHandEndsInterruptedUpdate(t *testing.T) {
	ctx := context.Background()
	u, _ := withService(t)
	interrupt(t, u, "Installed version", func(u Updater) { u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned) })
	writeFile(t, u.Executable, []byte("installed by hand"), 0o755)
	if _, _, err := u.Rollback(ctx, false); err == nil || !strings.Contains(err.Error(), "so it stays") {
		t.Fatalf("got %v", err)
	}
	r, err := u.Apply(ctx, healthyRelease(t, "1.0.0"), unsigned)
	if err != nil || !strings.Contains(strings.Join(r.Notes, " "), "check the services yourself") {
		t.Fatalf("got %v, %q", err, r.Notes)
	}
}

// sudo and a normal user have different state directories but one program.
func TestOneUpdatePerProgram(t *testing.T) {
	ctx := context.Background()
	first := install(t, []byte("installed program"))
	second := first
	second.Home = filepath.Join(t.TempDir(), "other home")
	source, other := healthyRelease(t, "1.0.0"), healthyRelease(t, "1.1.0")
	var during error
	first.Log = func(message string) {
		if strings.HasPrefix(message, "Installed version") {
			_, during = second.Apply(ctx, other, unsigned)
		}
	}
	if _, err := first.Apply(ctx, source, unsigned); err != nil {
		t.Fatal(err)
	}
	if v := installedVersion(t, first); during == nil || v != "1.0.0" {
		t.Fatalf("the second update returned %v, installed %s", during, v)
	}
	release, err := first.lockProgram(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	second.Version = "1.0.0"
	if _, err := second.Apply(ctx, other, unsigned); err == nil || !strings.Contains(err.Error(), "another Nuntius process") {
		t.Fatalf("got %v", err)
	}
}
