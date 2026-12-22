// Package release describes the files of one published Nuntius version. The
// release tool writes them, and the update commands check them.
package release

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	SumsFile       = "SHA256SUMS"
	SignatureFile  = "SHA256SUMS.sig"
	ProvenanceFile = "provenance.json"
	SBOMFile       = "sbom.cdx.json"

	schemaVersion = 1
	// No release file comes near this size. It bounds memory for a wrong file.
	maxFileSize = 256 << 20
)

const (
	Signed   = "signed"
	Unsigned = "unsigned"
)

// Provenance links every binary of a release to its source and build settings.
type Provenance struct {
	SchemaVersion int       `json:"schema_version"`
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	Commit        string    `json:"commit"`
	CommitDate    time.Time `json:"commit_date"`
	// Modified marks a build from a tree with uncommitted changes.
	Modified    bool              `json:"modified"`
	GoVersion   string            `json:"go_version"`
	Flags       []string          `json:"build_flags"`
	Environment map[string]string `json:"build_environment"`
	Signature   Signature         `json:"signature"`
	// StateSchemas holds the newest state format this version reads, by component.
	StateSchemas map[string]int `json:"state_schemas"`
	Binaries     []Binary       `json:"binaries"`
}

// Signature is what the release claims about itself. Only a successful check
// against a trusted key proves it.
type Signature struct {
	Status string `json:"status"`
	Key    string `json:"key,omitempty"`
}

type Binary struct {
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	SHA256        string `json:"sha256"`
	Size          int64  `json:"size"`
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
}

// Binary returns the build for one platform.
func (p Provenance) Binary(goos, arch string) (Binary, bool) {
	for _, b := range p.Binaries {
		if b.OS == goos && b.Arch == arch {
			return b, true
		}
	}
	return Binary{}, false
}

func (p Provenance) Encode() ([]byte, error) {
	p.SchemaVersion = schemaVersion
	data, err := json.MarshalIndent(p, "", "  ")
	return append(data, '\n'), err
}

func decodeProvenance(data []byte) (Provenance, error) {
	var p Provenance
	if err := json.Unmarshal(data, &p); err != nil {
		return p, fmt.Errorf("%s: %w", ProvenanceFile, err)
	}
	if p.SchemaVersion != schemaVersion || p.Name != "nuntius" {
		return p, fmt.Errorf("%s has an unsupported format", ProvenanceFile)
	}
	if p.Signature.Status != Signed && p.Signature.Status != Unsigned {
		return p, fmt.Errorf("%s does not state whether the release is signed", ProvenanceFile)
	}
	return p, nil
}

var safeFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~+-]*$`)

// Sums maps file names to lower-case SHA-256 values.
type Sums map[string]string

func ParseSums(data []byte) (Sums, error) {
	sums := Sums{}
	lines := bufio.NewScanner(bytes.NewReader(data))
	for lines.Scan() {
		sum, name, ok := strings.Cut(lines.Text(), "  ")
		raw, err := hex.DecodeString(sum)
		if !ok || err != nil || len(raw) != sha256.Size || !safeFile.MatchString(name) {
			return nil, fmt.Errorf("%s has an invalid line %q", SumsFile, lines.Text())
		}
		if _, repeated := sums[name]; repeated {
			return nil, fmt.Errorf("%s lists %s twice", SumsFile, name)
		}
		sums[name] = strings.ToLower(sum)
	}
	if len(sums) == 0 && lines.Err() == nil {
		return nil, fmt.Errorf("%s is empty", SumsFile)
	}
	return sums, lines.Err()
}

func (s Sums) Names() []string {
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s Sums) Encode() []byte {
	var out bytes.Buffer
	for _, name := range s.Names() {
		fmt.Fprintf(&out, "%s  %s\n", s[name], name)
	}
	return out.Bytes()
}

func Sum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Release is a directory of release files whose checksum list was accepted.
type Release struct {
	Provenance
	Sums Sums
	// Key is the fingerprint of the trusted key, or empty for an unsigned release.
	Key string
	dir string
}

// Open checks the signature state and the provenance. allowedSigners names an
// OpenSSH allowed_signers file. Empty means the keys built into this binary.
// An absent signature is reported through an empty Key. A bad one is an error.
func Open(dir, allowedSigners string) (Release, error) {
	r := Release{dir: dir}
	raw, err := readFile(filepath.Join(dir, SumsFile))
	if err != nil {
		return r, fmt.Errorf("cannot verify this release without its checksum list: %w", err)
	}
	if r.Sums, err = ParseSums(raw); err != nil {
		return r, err
	}
	signature := filepath.Join(dir, SignatureFile)
	if _, err := os.Lstat(signature); err == nil {
		if r.Key, err = verifySignature(raw, signature, allowedSigners); err != nil {
			return r, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	data, err := r.File(ProvenanceFile)
	if err != nil {
		return r, err
	}
	if r.Provenance, err = decodeProvenance(data); err != nil {
		return r, err
	}
	switch claim := r.Provenance.Signature; {
	case claim.Status == Signed && r.Key == "":
		return r, fmt.Errorf("this release was signed, but %s is missing", SignatureFile)
	case claim.Status == Unsigned && r.Key != "":
		return r, fmt.Errorf("%s calls the release unsigned, but a signature exists", ProvenanceFile)
	case claim.Key != r.Key:
		return r, fmt.Errorf("%s names another key than the one that signed", ProvenanceFile)
	}
	return r, nil
}

// File returns the contents of a listed file after checking its hash.
func (r Release) File(name string) ([]byte, error) {
	want, ok := r.Sums[name]
	if !ok {
		return nil, fmt.Errorf("%s is not listed in %s", name, SumsFile)
	}
	data, err := readFile(filepath.Join(r.dir, name))
	if err != nil {
		return nil, err
	}
	if got := Sum(data); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s: got %s, want %s", name, got, want)
	}
	return data, nil
}

// Verify checks every listed file.
func (r Release) Verify() error {
	for _, name := range r.Sums.Names() {
		if _, err := r.File(name); err != nil {
			return err
		}
	}
	return nil
}

// Complete fails when the directory holds a file that the checksum list does
// not cover, because a successful check would seem to include it.
func (r Release) Complete() error {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return err
	}
	var extra []string
	for _, entry := range entries {
		if _, listed := r.Sums[entry.Name()]; !listed && entry.Name() != SumsFile && entry.Name() != SignatureFile {
			extra = append(extra, entry.Name())
		}
	}
	if len(extra) > 0 {
		return fmt.Errorf("%s does not cover %s: nothing is known about it", SumsFile, strings.Join(extra, ", "))
	}
	return nil
}

func readFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFileSize {
		return nil, fmt.Errorf("%s is not a release file", filepath.Base(path))
	}
	return os.ReadFile(path)
}
