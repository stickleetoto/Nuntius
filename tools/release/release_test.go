package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/osservice"
	"nuntius/internal/release"
	"nuntius/pkg/version"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

const root = "../.."

var commitDate = time.Unix(1_700_000_000, 0).UTC()

// copyTree copies what a build reads to another directory.
func copyTree(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "another place")
	for _, name := range []string{"cmd", "internal", "pkg", "packaging"} {
		if err := os.CopyFS(filepath.Join(dir, name), os.DirFS(filepath.Join(root, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "README.md", "CHANGELOG.md"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = string(data)
	}
	return out
}

func TestBuildIsReproducible(t *testing.T) {
	host := target{runtime.GOOS, runtime.GOARCH}
	other := target{"windows", "arm64"}
	if host.os == "windows" {
		other = target{"linux", "arm64"}
	}
	first := source{dir: root, commit: strings.Repeat("c", 40), date: commitDate}
	second := first
	second.dir = copyTree(t)
	// Settings of the user must not reach the compiler.
	t.Setenv("GOFLAGS", "-tags=unused")
	t.Setenv("GOAMD64", "v3")
	a, b := t.TempDir(), t.TempDir()
	if err := first.build(a, []target{host, other}); err != nil {
		t.Fatal(err)
	}
	if err := second.build(b, []target{host, other}); err != nil {
		t.Fatal(err)
	}
	got, want := readDir(t, b), readDir(t, a)
	if !maps.Equal(got, want) {
		t.Fatalf("two directories gave different files:\n%s\n%s", want[release.SumsFile], got[release.SumsFile])
	}
	if err := first.build(a, []target{host}); err == nil {
		t.Fatal("wrote into a directory that was not empty")
	}

	r, err := release.Open(a, "")
	if err != nil {
		t.Fatal(err)
	}
	binary, ok := r.Binary(host.os, host.arch)
	if !ok || len(r.Binaries) != 2 {
		t.Fatalf("binaries: %+v", r.Binaries)
	}
	program, err := release.Extract(binary.Archive, []byte(want[binary.Archive]), release.Folder(version.Version, host.os, host.arch)+"/"+release.BinaryName(host.os))
	if err != nil {
		t.Fatal(err)
	}
	if release.Sum(program) != binary.SHA256 {
		t.Fatal("the provenance has another hash than the program")
	}
	if local, err := os.Getwd(); err != nil || bytes.Contains(program, []byte(filepath.Dir(filepath.Dir(local)))) {
		t.Fatalf("the program contains a path of the build machine: %v", err)
	}
	path := filepath.Join(t.TempDir(), release.BinaryName(host.os))
	if err := os.WriteFile(path, program, 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(path, "version", "--json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var info version.Info
	if err := json.Unmarshal(output, &info); err != nil {
		t.Fatal(err)
	}
	if info.Commit != first.commit || info.CommitDate != "2023-11-14T22:13:20Z" || info.Version != version.Version || info.Platform != host.String() {
		t.Fatalf("the program does not name its source: %+v", info)
	}
}

func TestReadSource(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", dir}, args...)...)
		command.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_AUTHOR_DATE=1700000000 +0900",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid", "GIT_COMMITTER_DATE=1700000000 +0900")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "a")
	git("commit", "-q", "--no-gpg-sign", "-m", "x")
	s, err := readSource(dir, false)
	if err != nil || s.modified || !s.date.Equal(commitDate) || s.commit != git("rev-parse", "HEAD") {
		t.Fatalf("%+v, %v", s, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSource(dir, false); err == nil {
		t.Fatal("accepted a modified tree")
	}
	git("add", "b")
	git("commit", "-q", "--no-gpg-sign", "-m", "y")
	// Results of earlier builds and notes do not matter, code does.
	exclude := filepath.Join(dir, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte("/dist/\nlocal*\n_*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dist/nuntius.zip", "local.txt", "local_test.go", "_old/a.go"} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := readSource(dir, false); err != nil || s.modified {
		t.Fatalf("harmless ignored files count as changes: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "local.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readSource(dir, false); err == nil || !strings.Contains(err.Error(), "local.go") {
		t.Fatalf("an ignored source file was not noticed: %v", err)
	}
	if s, err := readSource(dir, true); err != nil || !s.modified || !strings.Contains(strings.Join(s.flags(), " "), s.commit+"-modified") {
		t.Fatalf("a modified build is not marked: %+v, %v", s, err)
	}
}

func TestComponentList(t *testing.T) {
	p := release.Provenance{Version: "0.9.0", Commit: "abc", GoVersion: "go1.27.5", CommitDate: commitDate, Binaries: []release.Binary{{OS: "linux", Arch: "arm64", SHA256: "00ff", Archive: "a.tar.gz"}}}
	data, err := componentList(p, &debug.BuildInfo{Deps: []*debug.Module{{Path: "example.com/x", Version: "v1.2.3"}}})
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Format     string `json:"bomFormat"`
		Components []component
		Metadata   struct {
			Component component
			Timestamp string
		}
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if list.Format != "CycloneDX" || list.Metadata.Component.Version != "0.9.0" || list.Metadata.Timestamp != "2023-11-14T22:13:20Z" || !slices.Contains(list.Metadata.Component.Properties, property{"nuntius:commit", "abc"}) {
		t.Fatalf("unexpected description: %+v", list)
	}
	if c := list.Components; len(c) != 3 || c[0].PURL != "pkg:golang/stdlib@v1.27.5" || c[1].PURL != "pkg:golang/example.com/x@v1.2.3" || !slices.Equal(c[2].Hashes, []hash{{"SHA-256", "00ff"}}) {
		t.Fatalf("unexpected components: %+v", c)
	}
}

// fakeRelease has small programs for all targets.
func fakeRelease(t *testing.T) string {
	t.Helper()
	p := release.Provenance{Version: "0.9.0", Commit: strings.Repeat("c", 40), CommitDate: commitDate, GoVersion: goVersion}
	files := map[string][]byte{}
	for _, target := range allTargets {
		program := []byte("program for " + target.String())
		archive, err := release.Pack(target.os, release.Folder(p.Version, target.os, target.arch), []release.Entry{
			{Name: release.BinaryName(target.os), Data: program, Executable: true},
			{Name: "README.md", Data: []byte("readme")}, {Name: "CHANGELOG.md", Data: []byte("changes")}, {Name: "nuntius.1", Data: []byte("manual")},
		}, p.CommitDate)
		if err != nil {
			t.Fatal(err)
		}
		name := release.ArchiveName(p.Version, target.os, target.arch)
		files[name] = archive
		p.Binaries = append(p.Binaries, release.Binary{OS: target.os, Arch: target.arch, SHA256: release.Sum(program), Archive: name, ArchiveSHA256: release.Sum(archive)})
	}
	dir := t.TempDir()
	if err := release.Write(dir, p, files); err != nil {
		t.Fatal(err)
	}
	return dir
}

func openFake(t *testing.T, dir string) release.Release {
	t.Helper()
	r, err := release.Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func checkGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs:\n%s", name, got)
	}
}

func TestCatalogs(t *testing.T) {
	r := openFake(t, fakeRelease(t))
	// The compressor may change between Go versions, so the golden files name
	// the archive whose hash belongs there.
	named := func(text string) string {
		for _, b := range r.Binaries {
			text = strings.ReplaceAll(text, b.ArchiveSHA256, "<hash of "+b.Archive+">")
			text = strings.ReplaceAll(text, strings.ToUpper(b.ArchiveSHA256), "<HASH OF "+b.Archive+">")
		}
		return text
	}
	formula, err := homebrewFormula(r, "")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "nuntius.rb", named(formula))
	manifests, err := wingetManifests(r, "http://localhost:8000/")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range manifests {
		checkGolden(t, name, named(text))
	}
}

func TestDebControl(t *testing.T) {
	control := debControl("1.0.0-rc.1", "arm64", []installedFile{{data: make([]byte, 2000)}})
	for _, want := range []string{"Version: 1.0.0~rc.1-1\n", "Architecture: arm64\n", "Installed-Size: 2\n"} {
		if !strings.Contains(control, want) {
			t.Errorf("no %q in\n%s", want, control)
		}
	}
}

// TestPackagesStartNothing reads the scripts, because the effect needs a
// machine where a package may be installed. CI covers that.
func TestPackagesStartNothing(t *testing.T) {
	for _, name := range []string{"deb/postinst", "deb/prerm", "deb/postrm", "rpm/nuntius.spec"} {
		data, err := os.ReadFile(filepath.Join(root, "packaging", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			_, command, ok := strings.Cut(line, "systemctl ")
			if ok && !strings.HasPrefix(command, "daemon-reload") && !strings.HasPrefix(command, "try-restart ") && !strings.HasPrefix(command, "disable --now ") {
				t.Errorf("%s runs %q", name, line)
			}
		}
	}
}

func TestDebPackages(t *testing.T) {
	if _, err := exec.LookPath("dpkg-deb"); err != nil {
		t.Skip("needs dpkg-deb")
	}
	first, second := fakeRelease(t), fakeRelease(t)
	for _, dist := range []string{first, second} {
		if err := addPackages(dist, root, "amd64,arm64", buildDeb); err != nil {
			t.Fatal(err)
		}
	}
	if !maps.Equal(readDir(t, first), readDir(t, second)) {
		t.Fatal("two builds gave different packages")
	}
	if err := openFake(t, first).Verify(); err != nil {
		t.Fatal(err)
	}
	deb := func(args ...string) string {
		t.Helper()
		output, err := exec.Command("dpkg-deb", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("dpkg-deb %v: %v\n%s", args, err, output)
		}
		return string(output)
	}
	path := filepath.Join(first, debName("0.9.0", "arm64"))
	if got := deb("--field", path, "Architecture"); strings.TrimSpace(got) != "arm64" {
		t.Fatalf("architecture %q", got)
	}
	unpacked := t.TempDir()
	deb("--raw-extract", path, unpacked)
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(unpacked, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if read("usr/bin/nuntius") != "program for linux/arm64" {
		t.Fatal("wrong program inside")
	}
	if read("DEBIAN/conffiles") != "/etc/nuntius/nuntius.env\n" || !strings.Contains(read("etc/nuntius/nuntius.env"), "NUNTIUS_TIMEOUT") {
		t.Fatal("the configuration file is missing")
	}
	for _, role := range osservice.Roles {
		want, err := osservice.SystemdUnit(osservice.Definition{Role: role, Executable: "/usr/bin/nuntius", Home: "/var/lib/nuntius", System: true})
		if err != nil || read("usr/lib/systemd/system/nuntius-"+role+".service") != want {
			t.Fatalf("wrong unit for %s: %v", role, err)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(deb("--contents", path)), "\n") {
		if !strings.Contains(line, " root/root ") {
			t.Errorf("wrong owner: %s", line)
		}
		// An enabled unit would be a link in a .wants directory.
		if strings.Contains(line, ".wants") || strings.HasPrefix(line, "l") {
			t.Errorf("the package enables a service: %s", line)
		}
	}
	for _, script := range []string{"postinst", "prerm", "postrm"} {
		if output, err := exec.Command("sh", "-n", filepath.Join(unpacked, "DEBIAN", script)).CombinedOutput(); err != nil {
			t.Errorf("%s: %s", script, output)
		}
	}
}

func TestRPMPackages(t *testing.T) {
	if _, err := exec.LookPath("rpmbuild"); err != nil {
		t.Skip("needs rpmbuild")
	}
	first, second := fakeRelease(t), fakeRelease(t)
	for _, dist := range []string{first, second} {
		if err := addPackages(dist, root, "amd64,arm64", buildRPM); err != nil {
			t.Fatal(err)
		}
	}
	if !maps.Equal(readDir(t, first), readDir(t, second)) {
		t.Error("two builds gave different packages")
	}
	output, err := exec.Command("rpm", "-qp", "--qf", "[%{FILENAMES} %{FILEDIGESTS}\n]", filepath.Join(first, rpmName("0.9.0", "arm64"))).CombinedOutput()
	if want := "/usr/bin/nuntius " + release.Sum([]byte("program for linux/arm64")); err != nil || !strings.Contains(string(output), want) {
		t.Fatalf("%v, want %s in\n%s", err, want, output)
	}
}

// The tests with real services skip themselves without their variable, and sudo
// does not pass it on by itself. Such a job is green and tested nothing.
func TestServiceJobsCannotSkip(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "package.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "sudo -E") || !strings.Contains(text, "sudo env PATH=$PATH NUNTIUS_SERVICE_TEST=$SCOPE") {
		t.Error("the system service job depends on the environment of sudo")
	}
	for _, name := range []string{"TestRealServiceCycle", "TestRealServiceUpdate"} {
		if !strings.Contains(text, "real-test.sh "+name+" ") {
			t.Errorf("nothing checks that %s ran", name)
		}
	}
}

func TestVerifyNamesUnlistedFiles(t *testing.T) {
	dir := fakeRelease(t)
	if err := run([]string{"verify", "-dist", dir}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nuntius_0.9.0-1_amd64.deb"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"verify", "-dist", dir}); err == nil || !strings.Contains(err.Error(), "nuntius_0.9.0-1_amd64.deb") {
		t.Fatalf("an unlisted file passed: %v", err)
	}
}

func TestArguments(t *testing.T) {
	for _, args := range []string{"", "publish", "build -targets linux/386", "sign -dist x", "formula -dist x", "verify extra", "deb -dist " + t.TempDir()} {
		if err := run(strings.Fields(args)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
