package main

import (
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nuntius/internal/osservice"
	"nuntius/internal/release"
)

const (
	maintainer = "Nuntius contributors <177337355+stickleetoto@users.noreply.github.com>"
	homepage   = "https://github.com/stickleetoto/Nuntius"
	// packageRevision counts packages of one version.
	packageRevision = "1"
	configFile      = "etc/nuntius/nuntius.env"
)

// installedFile is a file of a deb or rpm, with its path below the root.
type installedFile struct {
	path string
	data []byte
	mode os.FileMode
}

// linuxFiles lists what both package formats install. The program comes from
// the checked archive, so its hash stays the one in the provenance.
func linuxFiles(r release.Release, root, arch string) ([]installedFile, error) {
	binary, ok := r.Binary("linux", arch)
	if !ok {
		return nil, fmt.Errorf("the release has no program for linux/%s", arch)
	}
	archive, err := r.File(binary.Archive)
	if err != nil {
		return nil, err
	}
	folder := release.Folder(r.Version, "linux", arch) + "/"
	contents := map[string][]byte{}
	for _, name := range []string{"nuntius", "README.md", "CHANGELOG.md", "nuntius.1"} {
		if contents[name], err = release.Extract(binary.Archive, archive, folder+name); err != nil {
			return nil, err
		}
	}
	if release.Sum(contents["nuntius"]) != binary.SHA256 {
		return nil, fmt.Errorf("the program in %s does not match %s", binary.Archive, release.ProvenanceFile)
	}
	environment, err := os.ReadFile(filepath.Join(root, "packaging", "nuntius.env"))
	if err != nil {
		return nil, err
	}
	files := []installedFile{
		{"usr/bin/nuntius", contents["nuntius"], 0o755},
		{configFile, environment, 0o644},
		{"usr/share/man/man1/nuntius.1.gz", compress(contents["nuntius.1"]), 0o644},
		{"usr/share/doc/nuntius/README.md", contents["README.md"], 0o644},
		{"usr/share/doc/nuntius/changelog.gz", compress(contents["CHANGELOG.md"]), 0o644},
	}
	for _, role := range osservice.Roles {
		unit, err := osservice.SystemdUnit(osservice.Definition{Role: role, Executable: "/usr/bin/nuntius", Home: "/var/lib/nuntius", System: true})
		if err != nil {
			return nil, err
		}
		files = append(files, installedFile{"usr/lib/systemd/system/nuntius-" + role + ".service", []byte(unit), 0o644})
	}
	return files, nil
}

// compress leaves out the time and name that gzip normally stores.
func compress(data []byte) []byte {
	var out bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&out, gzip.BestCompression)
	writer.Write(data)
	writer.Close()
	return out.Bytes()
}

// writeTree creates files with fixed modes and times, whatever the umask is.
func writeTree(root string, files []installedFile, date time.Time) error {
	for _, file := range files {
		path := filepath.Join(root, filepath.FromSlash(file.path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, file.data, file.mode); err != nil {
			return err
		}
		if err := os.Chmod(path, file.mode); err != nil {
			return err
		}
	}
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			err = os.Chmod(path, 0o755)
		}
		paths = append(paths, path)
		return err
	})
	if err != nil {
		return err
	}
	// Children first, because writing into a directory changes its time.
	slices.Reverse(paths)
	for _, path := range paths {
		if err := os.Chtimes(path, date, date); err != nil {
			return err
		}
	}
	return nil
}

// packageVersion sorts pre-releases before the release in dpkg and rpm.
func packageVersion(version string) string { return strings.Replace(version, "-", "~", 1) }

func debName(version, arch string) string {
	return fmt.Sprintf("nuntius_%s-%s_%s.deb", packageVersion(version), packageRevision, arch)
}

func debControl(version, arch string, files []installedFile) string {
	size := 0
	for _, file := range files {
		size += len(file.data)
	}
	return fmt.Sprintf(`Package: nuntius
Version: %s-%s
Architecture: %s
Maintainer: %s
Installed-Size: %d
Depends: passwd
Recommends: iproute2, iputils-ping
Suggests: traceroute, iw, openssh-client
Section: net
Priority: optional
Homepage: %s
Description: network inspection, comparison and diagnosis
 Nuntius shows the network state of a device, stores and compares snapshots,
 diagnoses a target layer by layer and offers the same data to local MCP
 clients. It contains systemd units for the optional device agent and hub.
 Installing the package starts neither of them.
`, packageVersion(version), packageRevision, arch, maintainer, (size+1023)/1024, homepage)
}

const debCopyright = `Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: nuntius
Upstream-Contact: ` + maintainer + `
Source: ` + homepage + `

Files: *
Copyright: Nuntius contributors
License: not-specified
 The source repository does not contain a license file yet.
`

func buildDeb(r release.Release, dist, root, arch string) (string, error) {
	files, err := linuxFiles(r, root, arch)
	if err != nil {
		return "", err
	}
	files = append(files, installedFile{"usr/share/doc/nuntius/copyright", []byte(debCopyright), 0o644})
	slices.SortFunc(files, func(a, b installedFile) int { return strings.Compare(a.path, b.path) })
	var sums strings.Builder
	for _, file := range files {
		if file.path != configFile {
			fmt.Fprintf(&sums, "%x  %s\n", md5.Sum(file.data), file.path)
		}
	}
	control := []installedFile{
		{"DEBIAN/control", []byte(debControl(r.Version, arch, files)), 0o644},
		{"DEBIAN/conffiles", []byte("/" + configFile + "\n"), 0o644},
		{"DEBIAN/md5sums", []byte(sums.String()), 0o644},
	}
	for _, name := range []string{"postinst", "prerm", "postrm"} {
		script, err := os.ReadFile(filepath.Join(root, "packaging", "deb", name))
		if err != nil {
			return "", err
		}
		control = append(control, installedFile{"DEBIAN/" + name, script, 0o755})
	}
	work, err := os.MkdirTemp("", "nuntius-deb-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if err := writeTree(work, append(files, control...), r.CommitDate); err != nil {
		return "", err
	}
	name := debName(r.Version, arch)
	command := exec.Command("dpkg-deb", "--root-owner-group", "-Zxz", "--build", work, filepath.Join(dist, name))
	command.Env = append(os.Environ(), fmt.Sprintf("SOURCE_DATE_EPOCH=%d", r.CommitDate.Unix()))
	if output, err := command.CombinedOutput(); err != nil {
		return "", fmt.Errorf("dpkg-deb: %w\n%s", err, output)
	}
	return name, nil
}

var rpmArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64"}

func rpmName(version, arch string) string {
	return fmt.Sprintf("nuntius-%s-%s.%s.rpm", packageVersion(version), packageRevision, rpmArch[arch])
}

func buildRPM(r release.Release, dist, root, arch string) (string, error) {
	files, err := linuxFiles(r, root, arch)
	if err != nil {
		return "", err
	}
	work, err := os.MkdirTemp("", "nuntius-rpm-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	tree := filepath.Join(work, "tree")
	if err := writeTree(tree, files, r.CommitDate); err != nil {
		return "", err
	}
	defines := [][2]string{
		{"_topdir", filepath.Join(work, "top")},
		{"_rpmdir", filepath.Join(work, "out")},
		{"nuntius_tree", tree},
		{"nuntius_version", packageVersion(r.Version)},
		{"nuntius_revision", packageRevision},
	}
	args := []string{"-bb", "--target", rpmArch[arch] + "-linux"}
	for _, define := range defines {
		args = append(args, "--define", define[0]+" "+define[1])
	}
	command := exec.Command("rpmbuild", append(args, filepath.Join(root, "packaging", "rpm", "nuntius.spec"))...)
	command.Env = append(os.Environ(), fmt.Sprintf("SOURCE_DATE_EPOCH=%d", r.CommitDate.Unix()))
	if output, err := command.CombinedOutput(); err != nil {
		return "", fmt.Errorf("rpmbuild: %w\n%s", err, output)
	}
	name := rpmName(r.Version, arch)
	data, err := os.ReadFile(filepath.Join(work, "out", rpmArch[arch], name))
	if err != nil {
		return "", err
	}
	return name, os.WriteFile(filepath.Join(dist, name), data, 0o644)
}

// addPackages builds one package per architecture and lists it in the
// checksum file. Building before listing keeps a failure from changing it.
func addPackages(dist, root, architectures string, build func(release.Release, string, string, string) (string, error)) error {
	r, err := release.Open(dist, "")
	if err != nil {
		return err
	}
	if r.Key != "" {
		return errors.New("a signed release cannot get new packages")
	}
	if err := r.Verify(); err != nil {
		return err
	}
	var names []string
	for _, arch := range strings.Split(architectures, ",") {
		if _, ok := rpmArch[arch]; !ok {
			return fmt.Errorf("unknown architecture %q", arch)
		}
		name, err := build(r, dist, root, arch)
		if err != nil {
			return err
		}
		fmt.Println("built", name)
		names = append(names, name)
	}
	return r.Add(names...)
}
