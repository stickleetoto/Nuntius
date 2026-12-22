// Package update replaces the installed program with one from local release
// files and can bring the previous one back. It never uses the network.
package update

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"nuntius/internal/osservice"
	"nuntius/internal/release"
)

// spaceReserve keeps a nearly full disk from failing in the middle.
const spaceReserve = 16 << 20

type Updater struct {
	Version  string
	OS, Arch string
	// Executable is the installed program with links resolved.
	Executable string
	// Home is the state root of this user. Backups go below it.
	Home     string
	Managers []osservice.Manager
	// HealthWait is how long a restarted service must keep running.
	HealthWait time.Duration
	FreeSpace  func(dir string) (uint64, error)
	Log        func(message string)
}

type Options struct {
	AllowUnsigned  bool
	AllowDowngrade bool
	// AllowedSigners replaces the release keys built into this program.
	AllowedSigners string
}

// Service is a registration that runs the installed program.
type Service struct {
	Role    string `json:"role"`
	System  bool   `json:"system"`
	Running bool   `json:"running"`
	manager osservice.Manager
	home    string
}

func (s Service) in(list []backupService) bool {
	return slices.Contains(list, backupService{s.Role, s.System})
}

func (s Service) String() string {
	if s.System {
		return s.Role + " (system)"
	}
	return s.Role
}

// Report is the result of a check. The update fits when Problems is empty.
type Report struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Commit string `json:"commit"`
	// Modified means that the release was built with uncommitted changes.
	Modified    bool           `json:"modified"`
	Archive     string         `json:"archive,omitempty"`
	Signature   string         `json:"signature"`
	Key         string         `json:"key,omitempty"`
	State       map[string]int `json:"state_schemas"`
	SpaceNeeded uint64         `json:"space_needed"`
	SpaceFree   uint64         `json:"space_free"`
	Services    []Service      `json:"services"`
	Problems    []string       `json:"problems"`
	// Notes are worth knowing but do not stop an update.
	Notes []string `json:"notes"`
}

type plan struct {
	Report
	program []byte
	// installed is the hash of the present program.
	installed string
	homes     []string
}

// Check reads the release files and this installation and changes nothing. It
// fails when the files are damaged or not what they claim to be.
func (u Updater) Check(ctx context.Context, source string, opts Options) (Report, error) {
	p, err := u.check(ctx, source, opts)
	return p.Report, err
}

func (u Updater) check(ctx context.Context, source string, opts Options) (plan, error) {
	p := plan{Report: Report{From: u.Version, Signature: release.Unsigned, Services: []Service{}, Problems: []string{}, Notes: []string{}}}
	if err := u.checkInstallation(&p); err != nil {
		return p, err
	}
	info, err := os.Stat(source)
	if err != nil {
		return p, err
	}
	dir, archive := source, ""
	if !info.IsDir() {
		dir, archive = filepath.Dir(source), filepath.Base(source)
	}
	r, err := release.Open(dir, opts.AllowedSigners)
	if err != nil {
		return p, err
	}
	order, err := release.CompareVersions(r.Version, u.Version)
	if err != nil {
		return p, err
	}
	// Without a signature anybody can choose this text.
	if !commitFormat.MatchString(r.Commit) {
		return p, fmt.Errorf("%s has an invalid commit %q", release.ProvenanceFile, r.Commit)
	}
	p.To, p.Commit, p.Modified = r.Version, r.Commit, r.Modified
	if r.Modified {
		p.note("the release was built with uncommitted changes, so commit %s is not its exact source", r.Commit)
	}
	if r.Key != "" {
		p.Signature, p.Key = release.Signed, r.Key
	} else if !opts.AllowUnsigned {
		p.problem("the release is not signed: add --allow-unsigned if you trust its origin")
	}

	binary, ok := r.Binary(u.OS, u.Arch)
	if archive != "" && (!ok || binary.Archive != archive) {
		p.problem("%s is not the archive for %s/%s", archive, u.OS, u.Arch)
		return p, nil
	}
	if !ok {
		p.problem("the release has no program for %s/%s", u.OS, u.Arch)
		return p, nil
	}
	if name := release.ArchiveName(r.Version, u.OS, u.Arch); binary.Archive != name {
		return p, fmt.Errorf("%s names %q instead of %s", release.ProvenanceFile, binary.Archive, name)
	}
	p.Archive = binary.Archive
	if p.program, err = u.program(r, binary); err != nil {
		return p, err
	}

	if order <= 0 && !opts.AllowDowngrade {
		p.problem("version %s is not newer than the installed %s: add --allow-downgrade to install it anyway", r.Version, u.Version)
	}
	if owner := packageOwner(u.Executable); owner != "" {
		p.problem("%s belongs to %s: update it there", u.Executable, owner)
	}
	if p.Services, err = u.services(ctx); err != nil {
		return p, err
	}
	if err := u.checkState(&p, r.StateSchemas); err != nil {
		return p, err
	}
	return p, u.checkSpace(&p)
}

var commitFormat = regexp.MustCompile(`^[0-9A-Za-z._-]{0,64}$`)

// checkInstallation looks for reasons that no release can solve.
func (u Updater) checkInstallation(p *plan) error {
	var err error
	if p.installed, err = sumFile(u.Executable); err != nil {
		return err
	}
	open, err := u.openJournal()
	switch {
	case err != nil:
		return err
	case open == nil:
	case p.installed != "" && p.installed != open.SHA256 && p.installed != open.Installed:
		p.note("%s. Another program was installed since then, so check the services yourself", open)
	case open.Home != u.Home:
		p.problem("%v", u.otherHome(*open))
	default:
		p.problem("%s. Finish it first: nuntius update rollback", open)
	}
	// Whoever can change the directory of the backup could choose the program
	// that a later rollback installs. On Windows the backup has its own rights.
	if elevated() && u.OS != "windows" {
		if err := onlyAdministrators(existing(u.Home)); err != nil {
			p.problem("the backup is not safe: %v. With sudo, use sudo -H", err)
		}
	}
	return nil
}

func (u Updater) otherHome(j journal) error {
	return fmt.Errorf("%s. It used the state directory %s: run nuntius update rollback as the same user", j, j.Home)
}

func (p *plan) note(format string, args ...any) {
	p.Notes = append(p.Notes, fmt.Sprintf(format, args...))
}

func (p *plan) problem(format string, args ...any) {
	p.Problems = append(p.Problems, fmt.Sprintf(format, args...))
}

// program checks the archive against the provenance and the program inside
// against both. It reads the build record and does not run the program.
func (u Updater) program(r release.Release, binary release.Binary) ([]byte, error) {
	data, err := r.File(binary.Archive)
	if err != nil {
		return nil, err
	}
	if release.Sum(data) != binary.ArchiveSHA256 {
		return nil, fmt.Errorf("%s does not match %s", binary.Archive, release.ProvenanceFile)
	}
	name := release.Folder(r.Version, u.OS, u.Arch) + "/" + release.BinaryName(u.OS)
	program, err := release.Extract(binary.Archive, data, name)
	if err != nil {
		return nil, err
	}
	if release.Sum(program) != binary.SHA256 {
		return nil, fmt.Errorf("the program in %s does not match %s", binary.Archive, release.ProvenanceFile)
	}
	build, err := buildinfo.Read(bytes.NewReader(program))
	if err != nil {
		return nil, fmt.Errorf("the program in %s has no build record: %w", binary.Archive, err)
	}
	settings := map[string]string{}
	for _, setting := range build.Settings {
		settings[setting.Key] = setting.Value
	}
	if goos, arch := settings["GOOS"], settings["GOARCH"]; goos != u.OS || arch != u.Arch {
		return nil, fmt.Errorf("the program in %s was built for %q/%q", binary.Archive, goos, arch)
	}
	return program, nil
}

// services returns the registrations of the installed program. A definition
// that the user edited names no program. It probably starts this one.
func (u Updater) services(ctx context.Context) ([]Service, error) {
	found := []Service{}
	for _, manager := range u.Managers {
		for _, role := range osservice.Roles {
			status, err := manager.Status(ctx, role)
			if err != nil {
				return nil, fmt.Errorf("cannot read the state of the %s service: %w", role, err)
			}
			if status.Registered && (status.Executable == "" || sameFile(status.Executable, u.Executable)) {
				found = append(found, Service{Role: role, System: status.System, Running: status.Running, manager: manager, home: status.Home})
			}
		}
	}
	return found, nil
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	left, errA := os.Stat(a)
	right, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(left, right)
}

// homes returns the state directories of this user and of the services.
func (u Updater) homes(services []Service) []string {
	homes := []string{u.Home}
	for _, service := range services {
		if service.home != "" && !slices.Contains(homes, service.home) {
			homes = append(homes, service.home)
		}
	}
	return homes
}

func (u Updater) checkState(p *plan, supported map[string]int) error {
	p.homes = u.homes(p.Services)
	for _, service := range p.Services {
		if service.home == "" {
			p.note("the definition of the service %s was edited, so its settings are neither checked nor saved", service)
		}
	}
	p.State = map[string]int{}
	for _, home := range p.homes {
		found, err := scanState(home)
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("the state of a service in %s needs more rights to read: %w", home, err)
		}
		if err != nil {
			return err
		}
		for dir, schema := range found {
			p.State[dir] = max(p.State[dir], schema)
		}
		damaged, err := damagedFiles(home)
		if err != nil {
			return err
		}
		for _, name := range damaged {
			p.note("%s is damaged", filepath.Join(home, filepath.FromSlash(name)))
		}
	}
	for _, problem := range unreadable(p.State, supported) {
		p.problem("version %s does not fit: %s", p.To, problem)
	}
	return nil
}

// checkSpace asks for the full amount in both places, because the program and
// the backup may share a disk.
func (u Updater) checkSpace(p *plan) error {
	p.SpaceNeeded = uint64(len(p.program)) + spaceReserve
	if installed, err := os.Stat(u.Executable); err != nil {
		return err
	} else {
		p.SpaceNeeded += uint64(installed.Size())
	}
	for _, home := range p.homes {
		files, err := configFiles(home)
		if err != nil {
			return err
		}
		for _, name := range files {
			info, err := os.Stat(filepath.Join(home, filepath.FromSlash(name)))
			if err != nil {
				return err
			}
			p.SpaceNeeded += uint64(info.Size())
		}
	}
	for i, dir := range append([]string{filepath.Dir(u.Executable)}, p.homes...) {
		free, err := u.FreeSpace(existing(dir))
		if err != nil {
			return fmt.Errorf("free space of %s: %w", dir, err)
		}
		if i == 0 || free < p.SpaceFree {
			p.SpaceFree = free
		}
		if free < p.SpaceNeeded {
			p.problem("%s has %d MiB free, but the update needs %d MiB", dir, free>>20, p.SpaceNeeded>>20)
		}
	}
	return nil
}

func existing(dir string) string {
	for {
		if _, err := os.Stat(dir); err == nil || filepath.Dir(dir) == dir {
			return dir
		}
		dir = filepath.Dir(dir)
	}
}

var wingetPath = regexp.MustCompile(`(?i)[\\/]WinGet[\\/](Packages|Links)[\\/]`)

// packageOwner names the package manager that owns a program. Replacing its
// file would leave a wrong record there.
func packageOwner(executable string) string {
	switch {
	case strings.Contains(executable, "/Cellar/"):
		return "Homebrew"
	case wingetPath.MatchString(executable):
		return "WinGet"
	case strings.HasPrefix(executable, "/usr/bin/"):
		return "a system package"
	}
	return ""
}
