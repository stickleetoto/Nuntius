package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeRelease(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	provenance := Provenance{
		Version: "0.9.0", Commit: strings.Repeat("a", 40), CommitDate: time.Unix(1_700_000_000, 0).UTC(), GoVersion: "go1.27.5",
		Binaries: []Binary{{OS: "linux", Arch: "arm64", SHA256: Sum([]byte("binary")), Archive: "nuntius.tar.gz"}},
	}
	if err := Write(dir, provenance, map[string][]byte{"nuntius.tar.gz": []byte("archive"), "sbom.cdx.json": []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// newKey creates a throwaway key and the allowed_signers file that trusts it.
func newKey(t *testing.T) (key, signers string) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed")
	}
	dir := t.TempDir()
	key, signers = filepath.Join(dir, "key"), filepath.Join(dir, "allowed_signers")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "test", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	line := Signer + ` namespaces="` + Namespace + `" ` + string(public)
	if err := os.WriteFile(signers, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return key, signers
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func openAndVerify(dir, signers string) error {
	r, err := Open(dir, signers)
	if err != nil {
		return err
	}
	return r.Verify()
}

func TestUnsignedReleaseIsNotCalledSigned(t *testing.T) {
	r, err := Open(writeRelease(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Key != "" || r.Provenance.Signature != (Signature{Status: Unsigned}) {
		t.Fatalf("unsigned release reported as signed: %+v", r.Provenance.Signature)
	}
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
}

func TestSignedReleaseVerifies(t *testing.T) {
	key, signers := newKey(t)
	dir := writeRelease(t)
	if err := Sign(dir, key); err != nil {
		t.Fatal(err)
	}
	r, err := Open(dir, signers)
	if err != nil {
		t.Fatal(err)
	}
	if r.Key == "" || r.Provenance.Signature != (Signature{Status: Signed, Key: r.Key}) {
		t.Fatalf("signature state is wrong: key %q, %+v", r.Key, r.Provenance.Signature)
	}
	if err := r.Verify(); err != nil {
		t.Fatal(err)
	}
	if err := r.Add("sbom.cdx.json"); err == nil {
		t.Fatal("a signed release was changed")
	}
	if _, err := Open(dir, ""); err == nil || !strings.Contains(err.Error(), "no release key") {
		t.Fatalf("a signature without a trusted key must fail: %v", err)
	}
}

func TestTamperedReleaseFails(t *testing.T) {
	key, signers := newKey(t)
	_, otherSigners := newKey(t)
	for name, test := range map[string]struct {
		change  func(t *testing.T, dir string)
		signers string
		want    string
	}{
		"changed file": {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "nuntius.tar.gz"), "Archive") }, signers, "checksum mismatch"},
		"changed sums": {func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "nuntius.tar.gz"), "evil")
			path := filepath.Join(dir, SumsFile)
			sums, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			write(t, path, strings.Replace(string(sums), Sum([]byte("archive")), Sum([]byte("evil")), 1))
		}, signers, "signature is not valid"},
		"wrong key": {func(*testing.T, string) {}, otherSigners, "signature is not valid"},
		"missing signature": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, SignatureFile)); err != nil {
				t.Fatal(err)
			}
		}, signers, "SHA256SUMS.sig is missing"},
		"damaged signature": {func(t *testing.T, dir string) { write(t, filepath.Join(dir, SignatureFile), "x") }, signers, "signature is not valid"},
		"missing file": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "nuntius.tar.gz")); err != nil {
				t.Fatal(err)
			}
		}, signers, "nuntius.tar.gz"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeRelease(t)
			if err := Sign(dir, key); err != nil {
				t.Fatal(err)
			}
			if err := openAndVerify(dir, test.signers); err != nil && name != "wrong key" {
				t.Fatalf("release was invalid before the change: %v", err)
			}
			test.change(t, dir)
			if err := openAndVerify(dir, test.signers); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want an error containing %q", err, test.want)
			}
		})
	}
}

func TestSignatureForAnotherPurposeFails(t *testing.T) {
	key, signers := newKey(t)
	dir := writeRelease(t)
	if err := Sign(dir, key); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, SignatureFile)); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ssh-keygen", "-Y", "sign", "-f", key, "-n", "git", filepath.Join(dir, SumsFile)).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := openAndVerify(dir, signers); err == nil {
		t.Fatal("a signature with another namespace was accepted")
	}
}

func TestSignRefusesModifiedTreeAndBadKey(t *testing.T) {
	key, signers := newKey(t)
	dir := t.TempDir()
	if err := Write(dir, Provenance{Version: "0.9.0", Modified: true}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Sign(dir, key); err == nil {
		t.Fatal("a build from a modified tree was signed")
	}
	dir = writeRelease(t)
	write(t, filepath.Join(dir, "forgotten.deb"), "x")
	if err := Sign(dir, key); err == nil || !strings.Contains(err.Error(), "forgotten.deb") {
		t.Fatalf("signed although the list misses a file: %v", err)
	}
	dir = writeRelease(t)
	if err := Sign(dir, signers); err == nil {
		t.Fatal("signed without a private key")
	}
	if r, err := Open(dir, ""); err != nil || r.Provenance.Signature.Status != Unsigned {
		t.Fatalf("a failed signing changed the release: %v", err)
	}
}

func TestParseSumsRejects(t *testing.T) {
	sum := Sum(nil)
	for _, bad := range []string{"", "x  a\n", sum + " a\n", sum + "  ../a\n", sum + "  a/b\n", sum + "  a\n" + sum + "  a\n", sum[:60] + "  a\n"} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ordered := []string{"0.6.0", "0.9.0-alpha", "0.9.0-alpha.2", "0.9.0-alpha.10", "0.9.0-beta", "0.9.0", "0.10.0", "1.0.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			got, err := CompareVersions(a, b)
			if err != nil || (got < 0) != (i < j) || (got > 0) != (i > j) {
				t.Errorf("CompareVersions(%s, %s) = %d, %v", a, b, got, err)
			}
		}
	}
	for _, bad := range []string{"", "1.2", "v1.2.3", "01.2.3", "1.2.3-", "1.2.3 "} {
		if _, err := CompareVersions(bad, "1.0.0"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
