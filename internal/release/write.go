package release

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Write stores files with an unsigned provenance and a checksum list in dir.
func Write(dir string, provenance Provenance, files map[string][]byte) error {
	provenance.Name = "nuntius"
	provenance.Signature = Signature{Status: Unsigned}
	data, err := provenance.Encode()
	if err != nil {
		return err
	}
	sums := Sums{ProvenanceFile: Sum(data)}
	for name, contents := range files {
		if name == ProvenanceFile || !safeFile.MatchString(name) {
			return fmt.Errorf("invalid release file name %q", name)
		}
		sums[name] = Sum(contents)
		if err := os.WriteFile(filepath.Join(dir, name), contents, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ProvenanceFile), data, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, SumsFile), sums.Encode(), 0o644)
}

// Add lists more files in the checksum list of an unsigned release. They must
// already be in its directory.
func (r Release) Add(names ...string) error {
	if r.Key != "" {
		return errors.New("a signed release cannot change")
	}
	for _, name := range names {
		if !safeFile.MatchString(name) {
			return fmt.Errorf("invalid release file name %q", name)
		}
		data, err := readFile(filepath.Join(r.dir, name))
		if err != nil {
			return err
		}
		r.Sums[name] = Sum(data)
	}
	return os.WriteFile(filepath.Join(r.dir, SumsFile), r.Sums.Encode(), 0o644)
}

// Sign turns an unsigned release into a signed one with an OpenSSH key. The
// directory keeps its unsigned state when signing fails.
func Sign(dir, key string) error {
	r, err := Open(dir, "")
	if err != nil {
		return err
	}
	if r.Key != "" {
		return errors.New("the release is already signed")
	}
	if r.Modified {
		return errors.New("a build from a modified tree must not be signed")
	}
	if err := r.Verify(); err != nil {
		return err
	}
	if err := r.Complete(); err != nil {
		return err
	}
	output, err := exec.Command("ssh-keygen", "-l", "-f", key).CombinedOutput()
	name := fingerprint.Find(output)
	if err != nil || name == nil {
		return fmt.Errorf("cannot read the signing key: %s", strings.TrimSpace(string(output)))
	}
	r.Provenance.Signature = Signature{Status: Signed, Key: string(name)}
	provenance, err := r.Provenance.Encode()
	if err != nil {
		return err
	}
	r.Sums[ProvenanceFile] = Sum(provenance)

	work, err := os.MkdirTemp("", "nuntius-sign-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	sums := filepath.Join(work, SumsFile)
	if err := os.WriteFile(sums, r.Sums.Encode(), 0o600); err != nil {
		return err
	}
	// ssh-keygen may ask for a passphrase or a touch of a hardware key.
	command := exec.Command("ssh-keygen", "-Y", "sign", "-f", key, "-n", Namespace, sums)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stderr, os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("ssh-keygen could not sign: %w", err)
	}
	signature, err := os.ReadFile(sums + ".sig")
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{ProvenanceFile: provenance, SumsFile: r.Sums.Encode(), SignatureFile: signature} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
