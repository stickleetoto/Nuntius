package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/agent"
	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/osservice"
	"nuntius/internal/release"
	"nuntius/internal/storage/hubstore"
	"nuntius/internal/storage/jsonstore"
	"nuntius/internal/storage/nodestore"
)

var fakePrograms = map[[4]string][]byte{}

// fakeProgram builds the stand-in for one Nuntius version.
func fakeProgram(t *testing.T, version, mode, goos, arch string) []byte {
	t.Helper()
	key := [4]string{version, mode, goos, arch}
	if program, ok := fakePrograms[key]; ok {
		return program
	}
	path := filepath.Join(t.TempDir(), "fake")
	command := exec.Command("go", "build", "-buildvcs=false", "-ldflags=-s -w -X main.version="+version+" -X main.mode="+mode, "-o", path, "./testdata/fake")
	command.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED=0")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fakePrograms[key] = data
	return data
}

type releaseOptions struct {
	version, os, arch string
	schemas           map[string]int
}

// Compressing is slow with the race detector.
var packed = map[string][]byte{}

// writeRelease creates unsigned release files around a program.
func writeRelease(t *testing.T, program []byte, o releaseOptions) string {
	t.Helper()
	if o.os == "" {
		o.os, o.arch = runtime.GOOS, runtime.GOARCH
	}
	if o.schemas == nil {
		o.schemas = StateSchemas
	}
	name := release.ArchiveName(o.version, o.os, o.arch)
	key := name + release.Sum(program)
	archive, ok := packed[key]
	if !ok {
		var err error
		archive, err = release.Pack(o.os, release.Folder(o.version, o.os, o.arch), []release.Entry{{Name: release.BinaryName(o.os), Data: program, Executable: true}}, time.Unix(1_700_000_000, 0))
		if err != nil {
			t.Fatal(err)
		}
		packed[key] = archive
	}
	dir := t.TempDir()
	provenance := release.Provenance{
		Version: o.version, Commit: strings.Repeat("a", 40), StateSchemas: o.schemas,
		Binaries: []release.Binary{{OS: o.os, Arch: o.arch, SHA256: release.Sum(program), Size: int64(len(program)), Archive: name, ArchiveSHA256: release.Sum(archive)}},
	}
	if err := release.Write(dir, provenance, map[string][]byte{name: archive}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func healthyRelease(t *testing.T, version string) string {
	t.Helper()
	return writeRelease(t, fakeProgram(t, version, "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: version})
}

var unsigned = Options{AllowUnsigned: true}

// install places version 0.9.0 with some user data.
func install(t *testing.T, program []byte) Updater {
	t.Helper()
	u := Updater{
		Version: "0.9.0", OS: runtime.GOOS, Arch: runtime.GOARCH,
		Executable: filepath.Join(t.TempDir(), "bin", release.BinaryName(runtime.GOOS)), Home: filepath.Join(t.TempDir(), "home"),
		HealthWait: time.Second,
		FreeSpace:  func(string) (uint64, error) { return 1 << 40, nil },
		Log:        func(message string) { t.Log(message) },
	}
	writeFile(t, u.Executable, program, 0o755)
	writeFile(t, filepath.Join(u.Home, "node", "identity.json"), []byte(`{"schema_version": 1, "id": "old"}`), 0o600)
	writeFile(t, filepath.Join(u.Home, "agent", "credentials.json"), []byte(`{"hub": "old"}`), 0o600)
	writeFile(t, filepath.Join(u.Home, "hub", "authority.pem"), []byte("old key"), 0o600)
	writeFile(t, filepath.Join(u.Home, "snapshots", "before.json"), []byte(`{"schema_version": 1}`), 0o600)
	return u
}

// logged collects the messages of u.
func logged(u *Updater) *[]string {
	var messages []string
	log := u.Log
	u.Log = func(message string) { log(message); messages = append(messages, message) }
	return &messages
}

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

// files returns the contents of a tree, except the lock file.
func files(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || strings.HasSuffix(path, ".lock") {
				return err
			}
			data, err := os.ReadFile(path)
			out[path] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func installedVersion(t *testing.T, u Updater) string {
	t.Helper()
	output, err := exec.Command(u.Executable, "version", "--json").Output()
	if err != nil {
		return "broken"
	}
	var info struct{ Version string }
	if err := json.Unmarshal(output, &info); err != nil {
		t.Fatal(err)
	}
	return info.Version
}

// TestIncompatibleReleaseChangesNothing covers every reason to stop before the
// installed program is replaced.
func TestIncompatibleReleaseChangesNothing(t *testing.T) {
	program := fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH)
	dead := fakeProgram(t, "1.0.0", "dead", runtime.GOOS, runtime.GOARCH)
	otherOS, otherArch := "linux", "arm64"
	if runtime.GOOS == otherOS && runtime.GOARCH == otherArch {
		otherArch = "amd64"
	}
	foreign := fakeProgram(t, "1.0.0", "healthy", otherOS, otherArch)

	good := func(t *testing.T) string { return writeRelease(t, program, releaseOptions{version: "1.0.0"}) }
	for name, test := range map[string]struct {
		source func(t *testing.T) string
		opts   Options
		change func(u *Updater)
		want   string
	}{
		"unsigned": {good, Options{}, nil, "not signed"},
		"older version": {func(t *testing.T) string {
			return writeRelease(t, program, releaseOptions{version: "0.8.0"})
		}, unsigned, nil, "not newer"},
		"same version": {good, unsigned, func(u *Updater) { u.Version = "1.0.0" }, "not newer"},
		"other platform": {func(t *testing.T) string {
			return writeRelease(t, foreign, releaseOptions{version: "1.0.0", os: otherOS, arch: otherArch})
		}, unsigned, nil, "no program for"},
		"other platform archive": {func(t *testing.T) string {
			dir := writeRelease(t, foreign, releaseOptions{version: "1.0.0", os: otherOS, arch: otherArch})
			return filepath.Join(dir, release.ArchiveName("1.0.0", otherOS, otherArch))
		}, unsigned, nil, "is not the archive for"},
		"mislabeled program": {func(t *testing.T) string {
			return writeRelease(t, foreign, releaseOptions{version: "1.0.0"})
		}, unsigned, nil, "was built for"},
		"unknown state": {func(t *testing.T) string {
			return writeRelease(t, program, releaseOptions{version: "1.0.0", schemas: map[string]int{"snapshots": 1, "node": 1}})
		}, unsigned, func(u *Updater) {
			writeFile(t, filepath.Join(u.Home, "hub", "state.json"), []byte(`{"schema_version": 1}`), 0o600)
		}, "does not know the existing hub data"},
		"newer state": {good, unsigned, func(u *Updater) {
			writeFile(t, filepath.Join(u.Home, "node", "registry.json"), []byte(`{"schema_version": 2}`), 0o600)
		}, "format 2 is in use"},
		"full disk": {good, unsigned, func(u *Updater) {
			u.FreeSpace = func(string) (uint64, error) { return 1 << 20, nil }
		}, "1 MiB free"},
		"changed archive": {func(t *testing.T) string {
			dir := good(t)
			path := filepath.Join(dir, release.ArchiveName("1.0.0", runtime.GOOS, runtime.GOARCH))
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)/2] ^= 1
			writeFile(t, path, data, 0o644)
			return path
		}, unsigned, nil, "checksum mismatch"},
		"no checksums": {func(t *testing.T) string {
			dir := good(t)
			if err := os.Remove(filepath.Join(dir, release.SumsFile)); err != nil {
				t.Fatal(err)
			}
			return dir
		}, unsigned, nil, "without its checksum list"},
		"program that does not run": {func(t *testing.T) string {
			return writeRelease(t, dead, releaseOptions{version: "1.0.0"})
		}, unsigned, nil, "does not run here"},
		"program of another version": {func(t *testing.T) string {
			return writeRelease(t, program, releaseOptions{version: "1.1.0"})
		}, unsigned, nil, "does not report version 1.1.0"},
	} {
		t.Run(name, func(t *testing.T) {
			u := install(t, []byte("installed program"))
			if test.change != nil {
				test.change(&u)
			}
			before := files(t, filepath.Dir(u.Executable), u.Home)
			_, err := u.Apply(context.Background(), test.source(t), test.opts)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error containing %q", err, test.want)
			}
			if after := files(t, filepath.Dir(u.Executable), u.Home); !maps.Equal(before, after) {
				t.Fatalf("something changed: %v", slices.Sorted(maps.Keys(after)))
			}
		})
	}
}

func TestCheckReportsWithoutChanging(t *testing.T) {
	u := install(t, []byte("installed program"))
	dir := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	before := files(t, filepath.Dir(u.Executable), u.Home, dir)
	r, err := u.Check(context.Background(), filepath.Join(dir, release.ArchiveName("1.0.0", runtime.GOOS, runtime.GOARCH)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.From != "0.9.0" || r.To != "1.0.0" || r.Signature != release.Unsigned || r.Key != "" || r.State["node"] != 1 || r.SpaceNeeded <= spaceReserve {
		t.Fatalf("unexpected report: %+v", r)
	}
	if len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "not signed") {
		t.Fatalf("an unsigned release must be the only problem: %q", r.Problems)
	}
	if !maps.Equal(before, files(t, filepath.Dir(u.Executable), u.Home, dir)) {
		t.Fatal("check changed something")
	}
}

func TestPackageOwner(t *testing.T) {
	for path, managed := range map[string]bool{
		"/opt/homebrew/Cellar/nuntius/0.9.0/bin/nuntius":                      true,
		`C:\Users\user\AppData\Local\Microsoft\WinGet\Packages\x\nuntius.exe`: true,
		"/usr/bin/nuntius":       true,
		"/usr/local/bin/nuntius": false,
		`C:\Tools\nuntius.exe`:   false,
	} {
		if (packageOwner(path) != "") != managed {
			t.Errorf("%s: managed by %q", path, packageOwner(path))
		}
	}
}

func TestApplyThenRollback(t *testing.T) {
	ctx := context.Background()
	u := install(t, fakeProgram(t, "0.9.0", "healthy", runtime.GOOS, runtime.GOARCH))
	source := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	if _, _, err := u.Rollback(ctx, false); !errors.Is(err, ErrNoBackup) {
		t.Fatalf("rollback without a backup: %v", err)
	}
	if _, err := u.Apply(ctx, source, unsigned); err != nil {
		t.Fatal(err)
	}
	if v := installedVersion(t, u); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}

	// The new version changed one format, lost one file and wrote newer data.
	identity, credentials, key := filepath.Join(u.Home, "node", "identity.json"), filepath.Join(u.Home, "agent", "credentials.json"), filepath.Join(u.Home, "hub", "authority.pem")
	writeFile(t, identity, []byte(`{"schema_version": 2, "id": "new"}`), 0o600)
	writeFile(t, credentials, []byte(`{"hub": "renewed"}`), 0o600)
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(u.Home, "snapshots", "after.json"), []byte(`{"schema_version": 1}`), 0o600)

	from, to, err := u.Rollback(ctx, false)
	if err != nil || from != "1.0.0" || to != "0.9.0" {
		t.Fatalf("%s to %s: %v", from, to, err)
	}
	if v := installedVersion(t, u); v != "0.9.0" {
		t.Fatalf("installed %s", v)
	}
	got := files(t, u.Home)
	if !strings.Contains(got[identity], "old") || got[key] != "old key" {
		t.Error("unreadable or missing settings were not restored")
	}
	if !strings.Contains(got[credentials], "renewed") {
		t.Error("a renewed certificate was replaced by an old one")
	}
	if _, ok := got[filepath.Join(u.Home, "snapshots", "after.json")]; !ok {
		t.Error("a user record is gone")
	}
	if _, _, err := u.Rollback(ctx, false); !errors.Is(err, ErrNoBackup) {
		t.Fatalf("a second rollback: %v", err)
	}
}

func TestRollbackRestoresAllSettingsOnRequest(t *testing.T) {
	ctx := context.Background()
	program := fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH)
	u := install(t, []byte("installed program"))
	if _, err := u.Apply(ctx, writeRelease(t, program, releaseOptions{version: "1.0.0"}), unsigned); err != nil {
		t.Fatal(err)
	}
	credentials := filepath.Join(u.Home, "agent", "credentials.json")
	writeFile(t, credentials, []byte(`{"hub": "new"}`), 0o600)
	if _, _, err := u.Rollback(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := files(t, u.Home)[credentials]; got != `{"hub": "old"}` {
		t.Fatalf("got %s", got)
	}
}

func TestRollbackRefusesDamagedBackup(t *testing.T) {
	ctx := context.Background()
	u := install(t, []byte("installed program"))
	source := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	if _, err := u.Apply(ctx, source, unsigned); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(u.backupDir(), release.BinaryName(u.OS)), []byte("changed"), 0o700)
	if _, _, err := u.Rollback(ctx, false); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("got %v", err)
	}
	if v := installedVersion(t, u); v != "1.0.0" {
		t.Fatalf("installed %s", v)
	}
}

// processes runs one role as a plain child process, so that the update steps
// meet a real program without a service manager.
type processes struct {
	executable, home string
	role             string
	// edited hides the program and the home, as for a definition that the user changed.
	edited  bool
	command *exec.Cmd
	exited  chan struct{}
	starts  int
	// failStop makes Stop fail without stopping anything.
	failStop bool
	// failStart makes Start fail, as when the service manager is not available.
	failStart bool
}

func (p *processes) Install(context.Context, osservice.Definition) error { return nil }
func (p *processes) Uninstall(context.Context, string) error             { return nil }

func (p *processes) running() bool {
	if p.command == nil {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

func (p *processes) Start(context.Context, string) error {
	if p.running() {
		return nil
	}
	if p.failStart {
		return errors.New("the service manager does not answer")
	}
	p.starts++
	p.command = exec.Command(p.executable, map[string][]string{osservice.Agent: {"agent", "run"}, osservice.Hub: {"hub", "serve"}}[p.role]...)
	p.command.Env = append(os.Environ(), "NUNTIUS_HOME="+p.home)
	p.exited = make(chan struct{})
	if err := p.command.Start(); err != nil {
		p.command = nil
		return err
	}
	go func(command *exec.Cmd, exited chan struct{}) {
		command.Wait()
		close(exited)
	}(p.command, p.exited)
	return nil
}

func (p *processes) Stop(context.Context, string) error {
	if p.failStop {
		return errors.New("access denied")
	}
	if p.running() {
		p.command.Process.Kill()
		<-p.exited
	}
	return nil
}

func (p *processes) Status(_ context.Context, role string) (osservice.Status, error) {
	status := osservice.Status{Role: role}
	if role != p.role {
		return status, nil
	}
	status.Registered = true
	if !p.edited {
		status.Executable, status.Home = p.executable, p.home
	}
	if status.Running = p.running(); status.Running {
		status.PID = p.command.Process.Pid
	} else if p.command != nil {
		status.ExitCode = p.command.ProcessState.ExitCode()
	}
	return status, nil
}

func reports(t *testing.T, home string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "agent", "reports"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func withService(t *testing.T) (Updater, *processes) {
	t.Helper()
	u := install(t, fakeProgram(t, "0.9.0", "healthy", runtime.GOOS, runtime.GOARCH))
	service := &processes{executable: u.Executable, home: u.Home, role: osservice.Agent}
	t.Cleanup(func() { service.failStop = false; service.Stop(context.Background(), osservice.Agent) })
	u.Managers = []osservice.Manager{service}
	if err := service.Start(context.Background(), osservice.Agent); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(u.Home, "agent", "reports")); err == nil {
			return u, service
		}
		if time.Now().After(deadline) {
			t.Fatal("the service did not report")
		}
	}
}

func TestApplyRestartsRunningService(t *testing.T) {
	u, service := withService(t)
	source := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	if _, err := u.Apply(context.Background(), source, unsigned); err != nil {
		t.Fatal(err)
	}
	if got := reports(t, u.Home); !service.running() || !slices.Equal(got, []string{"report from 0.9.0", "report from 1.0.0"}) {
		t.Fatalf("running %v, reports %q", service.running(), got)
	}
	if _, _, err := u.Rollback(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := reports(t, u.Home); !service.running() || got[len(got)-1] != "report from 0.9.0" {
		t.Fatalf("running %v, reports %q", service.running(), got)
	}
}

// TestFailedStartReturnsToPreviousVersion is the acceptance test of 0.9-10:
// the new program passes every check but cannot run as a service.
func TestFailedStartReturnsToPreviousVersion(t *testing.T) {
	u, service := withService(t)
	source := writeRelease(t, fakeProgram(t, "1.0.0", "no-service", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	_, err := u.Apply(context.Background(), source, unsigned)
	if err == nil || !strings.Contains(err.Error(), "version 0.9.0 is back in place and running") {
		t.Fatalf("got %v", err)
	}
	if v := installedVersion(t, u); v != "0.9.0" {
		t.Fatalf("installed %s", v)
	}
	if got := reports(t, u.Home); !service.running() || !slices.Equal(got, []string{"report from 0.9.0", "report from 0.9.0"}) {
		t.Fatalf("running %v, reports %q", service.running(), got)
	}
}

func TestStoppedServiceStaysStopped(t *testing.T) {
	u, service := withService(t)
	service.Stop(context.Background(), osservice.Agent)
	source := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	r, err := u.Apply(context.Background(), source, unsigned)
	if err != nil {
		t.Fatal(err)
	}
	if service.running() || service.starts != 1 || len(r.Services) != 1 || r.Services[0].Running {
		t.Fatalf("starts %d, services %+v", service.starts, r.Services)
	}
}

func TestFailedStopChangesNothing(t *testing.T) {
	u, service := withService(t)
	service.failStop = true
	source := writeRelease(t, fakeProgram(t, "1.0.0", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	if _, err := u.Apply(context.Background(), source, unsigned); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("got %v", err)
	}
	if v := installedVersion(t, u); v != "0.9.0" || !service.running() {
		t.Fatalf("installed %s, running %v", v, service.running())
	}
}

type noNetwork struct{}

func (noNetwork) Collect(context.Context) (model.NetworkState, error) {
	return model.NetworkState{}, nil
}

// TestStateSchemasMatchTheStores fails when a store changes its format and
// StateSchemas was forgotten.
func TestStateSchemasMatchTheStores(t *testing.T) {
	ctx, home := context.Background(), t.TempDir()
	if _, err := nodestore.New(home).EnsureIdentity(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := (service.SnapshotService{Collector: noNetwork{}, Storage: jsonstore.New(home)}).Create(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	checks := nodestore.NewChecks(home)
	if err := checks.UpdateTargets(ctx, func(targets []model.TargetProfile) ([]model.TargetProfile, error) { return targets, nil }); err != nil {
		t.Fatal(err)
	}
	if err := checks.SaveTrace(ctx, model.SavedTrace{Version: service.SavedTraceVersion, ID: "trace-" + strings.Repeat("0", 32), SavedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := jsonstore.New(home).Record(ctx, model.WatchBatch{ObservedAt: time.Now(), Events: make([]model.WatchEvent, 1)}); err != nil {
		t.Fatal(err)
	}
	if err := agent.NewStore(home).SaveSettings(ctx, agent.Settings{IntervalSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	hub := hubstore.New(home)
	if _, err := hub.Init(ctx, hubstore.Config{CertificateDays: 1}); err != nil {
		t.Fatal(err)
	}
	if err := hub.Update(ctx, func(*hubstore.State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	found, err := scanState(home)
	if err != nil {
		t.Fatal(err)
	}
	if want := StateSchemas; !maps.Equal(found, want) {
		t.Fatalf("the stores write %v, StateSchemas says %v", found, want)
	}
}

func TestFreeSpaceOfThisDisk(t *testing.T) {
	free, err := FreeSpace(t.TempDir())
	if err != nil || free == 0 {
		t.Fatalf("%d, %v", free, err)
	}
	if _, err := FreeSpace(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("got free space of a missing directory")
	}
}

// TestRealServiceUpdate repeats the acceptance test with the service manager of
// the system. It registers a service, so only disposable CI machines run it.
func TestRealServiceUpdate(t *testing.T) {
	scope := os.Getenv("NUNTIUS_SERVICE_TEST")
	if scope == "" {
		t.Skip("registers a real service; set NUNTIUS_SERVICE_TEST=user or system on a disposable machine")
	}
	system := scope == "system"
	ctx := context.Background()
	u := install(t, fakeProgram(t, "0.9.0", "healthy", runtime.GOOS, runtime.GOARCH))
	home := u.Home
	if system {
		old := u.Executable
		home = osservice.SystemHome()
		bin := "/usr/local/lib/nuntius-test"
		if runtime.GOOS == "windows" {
			bin = `C:\Program Files\NuntiusTest`
		}
		u.Executable = filepath.Join(bin, filepath.Base(old))
		data, err := os.ReadFile(old)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, u.Executable, data, 0o755)
		t.Cleanup(func() { os.RemoveAll(bin); os.RemoveAll(home) })
	}
	resolved, err := filepath.EvalSymlinks(u.Executable)
	if err != nil {
		t.Fatal(err)
	}
	u.Executable = resolved
	u.HealthWait = 5 * time.Second
	u.FreeSpace = FreeSpace
	manager, err := osservice.New(system)
	if err != nil {
		t.Fatal(err)
	}
	u.Managers = []osservice.Manager{manager}
	if err := manager.Install(ctx, osservice.Definition{Role: osservice.Agent, Executable: u.Executable, Home: home, System: system}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Uninstall(ctx, osservice.Agent) })
	if err := manager.Start(ctx, osservice.Agent); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)

	broken := writeRelease(t, fakeProgram(t, "1.0.0", "no-service", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.0"})
	if _, err := u.Apply(ctx, broken, unsigned); err == nil || !strings.Contains(err.Error(), "is back in place and running") {
		t.Fatalf("got %v", err)
	}
	check := func(version string, count int) {
		t.Helper()
		status, err := manager.Status(ctx, osservice.Agent)
		got := reports(t, home)
		t.Logf("%+v, reports %q", status, got)
		if err != nil || !status.Running || installedVersion(t, u) != version || len(got) != count || got[count-1] != "report from "+version {
			t.Fatalf("want version %s running after %d reports: %v", version, count, err)
		}
	}
	check("0.9.0", 2)

	healthy := writeRelease(t, fakeProgram(t, "1.0.1", "healthy", runtime.GOOS, runtime.GOARCH), releaseOptions{version: "1.0.1"})
	if _, err := u.Apply(ctx, healthy, unsigned); err != nil {
		t.Fatal(err)
	}
	check("1.0.1", 3)
	if _, _, err := u.Rollback(ctx, false); err != nil {
		t.Fatal(err)
	}
	check("0.9.0", 4)
	fmt.Println("real service update, failed start and rollback passed for scope", scope)
}
