package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/release"
	"nuntius/internal/update"
	"nuntius/pkg/version"
)

// goVersion is part of the result: another compiler gives other bytes.
const goVersion = "go1.27.5"

type target struct{ os, arch string }

func (t target) String() string { return t.os + "/" + t.arch }

var allTargets = []target{
	{"darwin", "amd64"}, {"darwin", "arm64"},
	{"linux", "amd64"}, {"linux", "arm64"},
	{"windows", "amd64"}, {"windows", "arm64"},
}

func parseTargets(list string) ([]target, error) {
	if list == "" {
		return allTargets, nil
	}
	var out []target
	for _, name := range strings.Split(list, ",") {
		i := slices.IndexFunc(allTargets, func(t target) bool { return t.String() == name })
		if i < 0 {
			return nil, fmt.Errorf("unknown target %q", name)
		}
		out = append(out, allTargets[i])
	}
	return out, nil
}

// source is a tree together with the commit it came from.
type source struct {
	dir      string
	commit   string
	date     time.Time
	modified bool
}

// readSource refuses uncommitted changes, because the result would not belong
// to its commit.
func readSource(dir string, allowModified bool) (source, error) {
	s := source{dir: dir}
	git := func(args ...string) (string, error) {
		output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		if err != nil {
			err = fmt.Errorf("git %s: %w", args[0], err)
		}
		return strings.TrimSpace(string(output)), err
	}
	var err error
	if s.commit, err = git("rev-parse", "HEAD"); err != nil {
		return s, err
	}
	seconds, err := git("show", "-s", "--format=%ct", "HEAD")
	if err != nil {
		return s, err
	}
	epoch, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return s, err
	}
	s.date = time.Unix(epoch, 0).UTC()
	changes, err := git("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return s, err
	}
	// Go compiles files that git ignores, and git status does not show them.
	ignored, err := git("ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return s, err
	}
	for _, name := range strings.Split(ignored, "\x00") {
		if compiled(name) {
			changes += "\n!! " + name + " (ignored by git, but not by Go)"
		}
	}
	if s.modified = changes != ""; s.modified && !allowModified {
		return s, fmt.Errorf("the tree has uncommitted changes:\n%s", changes)
	}
	return s, nil
}

// compiled reports whether go build could use a file without being told.
func compiled(name string) bool {
	parts := strings.Split(name, "/")
	for _, part := range parts[:len(parts)-1] {
		if part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return false
		}
	}
	file := parts[len(parts)-1]
	return slices.Contains([]string{".go", ".s", ".syso"}, path.Ext(file)) && !strings.HasSuffix(file, "_test.go") && !strings.HasPrefix(file, ".") && !strings.HasPrefix(file, "_")
}

// checkToolchain covers this program too, because its standard library
// compresses the archives.
func checkToolchain() error {
	output, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		return err
	}
	if compiler := strings.TrimSpace(string(output)); compiler != goVersion || runtime.Version() != goVersion {
		return fmt.Errorf("releases need %s, but this is %s with compiler %s", goVersion, runtime.Version(), compiler)
	}
	return nil
}

// buildSettings go into the provenance. Everything else that could change the
// result is cleared by buildEnvironment.
var buildSettings = map[string]string{"CGO_ENABLED": "0", "GOAMD64": "v1", "GOARM64": "v8.0", "GOFIPS140": "off"}

func buildEnvironment(t target) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "GO") && name != "GOCACHE" && name != "GOPATH" && name != "GOMODCACHE" || name == "CGO_ENABLED" {
			continue
		}
		env = append(env, entry)
	}
	for name, value := range buildSettings {
		env = append(env, name+"="+value)
	}
	return append(env, "GOENV=off", "GOTOOLCHAIN=local", "GOWORK=off", "GOFLAGS=", "GOEXPERIMENT=", "GOOS="+t.os, "GOARCH="+t.arch)
}

func (s source) flags() []string {
	commit := s.commit
	if s.modified {
		commit += "-modified"
	}
	ldflags := fmt.Sprintf("-s -w -buildid= -X nuntius/pkg/version.commit=%s -X nuntius/pkg/version.commitDate=%s", commit, s.date.Format(time.RFC3339))
	return []string{"-trimpath", "-buildvcs=false", "-ldflags=" + ldflags}
}

func (s source) compile(t target, dir string) ([]byte, error) {
	program := filepath.Join(dir, t.os+"-"+t.arch)
	command := exec.Command("go", append(append([]string{"build"}, s.flags()...), "-o", program, "./cmd/nuntius")...)
	command.Dir, command.Env = s.dir, buildEnvironment(t)
	if output, err := command.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("build for %s: %w\n%s", t, err, output)
	}
	return os.ReadFile(program)
}

// build writes the archives, the component list, the provenance and the
// checksum list into out, which must be new or empty.
func (s source) build(out string, targets []target) error {
	if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty", out)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	work, err := os.MkdirTemp("", "nuntius-release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	documents := []release.Entry{}
	for name, path := range map[string]string{"README.md": "README.md", "CHANGELOG.md": "CHANGELOG.md", "nuntius.1": "packaging/nuntius.1"} {
		data, err := os.ReadFile(filepath.Join(s.dir, path))
		if err != nil {
			return err
		}
		documents = append(documents, release.Entry{Name: name, Data: data})
	}

	p := release.Provenance{
		Version: version.Version, Commit: s.commit, CommitDate: s.date, Modified: s.modified,
		GoVersion: runtime.Version(), Flags: s.flags(), Environment: buildSettings, StateSchemas: update.StateSchemas,
	}
	files := map[string][]byte{}
	var info *buildinfo.BuildInfo
	for _, t := range targets {
		program, err := s.compile(t, work)
		if err != nil {
			return err
		}
		if info, err = buildinfo.Read(bytes.NewReader(program)); err != nil {
			return err
		}
		entries := append(slices.Clone(documents), release.Entry{Name: release.BinaryName(t.os), Data: program, Executable: true})
		archive, err := release.Pack(t.os, release.Folder(p.Version, t.os, t.arch), entries, s.date)
		if err != nil {
			return err
		}
		name := release.ArchiveName(p.Version, t.os, t.arch)
		files[name] = archive
		p.Binaries = append(p.Binaries, release.Binary{OS: t.os, Arch: t.arch, SHA256: release.Sum(program), Size: int64(len(program)), Archive: name, ArchiveSHA256: release.Sum(archive)})
	}
	if files[release.SBOMFile], err = componentList(p, info); err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	return release.Write(out, p, files)
}
